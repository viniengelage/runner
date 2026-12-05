package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/protocol"
	"github.com/viniengelage/runner/internal/queue"
)

// setup creates a project pointing at endpoint and returns a dispatcher, the
// project's secret and a job to send.
func setup(t *testing.T, endpoint string, timeout time.Duration) (*Dispatcher, string, queue.Job) {
	t.Helper()
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	p, _, err := projects.Create(ctx, pool, "app", "", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := projects.Secret(ctx, pool, "app")
	if err != nil {
		t.Fatal(err)
	}
	job, _, err := queue.NewStore(pool).Enqueue(ctx, p.ID, "emails", json.RawMessage(`{"to":"a@b.c"}`), queue.Options{})
	if err != nil {
		t.Fatal(err)
	}
	job.Attempts = 1
	return New(pool, timeout, 10), secret, job
}

func TestDeliversSignedEnvelope(t *testing.T) {
	var gotHeader http.Header
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Clone()
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	d, secret, job := setup(t, srv.URL, time.Second)
	if err := d.Handle(t.Context(), job); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	// The receiver's side of the contract: verify, then parse.
	if err := protocol.Verify(secret, gotHeader.Get(protocol.SignatureHeader), gotBody, time.Now(), protocol.DefaultTolerance); err != nil {
		t.Fatalf("signature does not verify: %v", err)
	}
	var env protocol.Envelope
	if err := json.Unmarshal(gotBody, &env); err != nil {
		t.Fatal(err)
	}
	if env.ID != job.ID || env.Queue != "emails" || env.Attempt != 1 || string(env.Payload) != `{"to":"a@b.c"}` {
		t.Fatalf("unexpected envelope: %+v payload=%s", env, env.Payload)
	}
	if gotHeader.Get(protocol.JobIDHeader) != job.ID || gotHeader.Get(protocol.AttemptHeader) != "1" {
		t.Fatalf("missing job headers: %v", gotHeader)
	}
}

func TestNon2xxIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, strings.Repeat("x", 5000), http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	d, _, job := setup(t, srv.URL, time.Second)
	err := d.Handle(t.Context(), job)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 503 {
		t.Fatalf("err = %v, want HTTPError 503", err)
	}
	if len(httpErr.Body) > maxErrorBody {
		t.Fatalf("error body not truncated: %d bytes", len(httpErr.Body))
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer srv.Close()

	d, _, job := setup(t, srv.URL, time.Second)
	var httpErr *HTTPError
	if err := d.Handle(t.Context(), job); !errors.As(err, &httpErr) || httpErr.Status != 302 {
		t.Fatalf("err = %v, want HTTPError 302", err)
	}
}

// The app finishes the work, but after the runner gave up: the runner records a
// failure for a job that actually ran. This is the gap phase 3 and 5 deal with.
func TestTimeoutWhileAppKeepsWorking(t *testing.T) {
	appDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Ignores r.Context() on purpose, like a handler that does not watch
		// for the client hanging up.
		time.Sleep(300 * time.Millisecond)
		close(appDone)
	}))
	defer srv.Close()

	d, _, job := setup(t, srv.URL, 100*time.Millisecond)
	err := d.Handle(t.Context(), job)
	var timeout *TimeoutError
	if !errors.As(err, &timeout) {
		t.Fatalf("err = %v, want TimeoutError", err)
	}
	select {
	case <-appDone:
	case <-time.After(2 * time.Second):
		t.Fatal("app never finished")
	}
	t.Logf("runner says: %v; app says: done", err)
}

func TestNoEndpoint(t *testing.T) {
	d, _, job := setup(t, "", time.Second)
	if err := d.Handle(t.Context(), job); !errors.Is(err, ErrNoEndpoint) {
		t.Fatalf("err = %v, want ErrNoEndpoint", err)
	}
}

func TestSimulateEndpoint(t *testing.T) {
	d, _, job := setup(t, projects.SimulateEndpoint, time.Second)
	job.Payload = json.RawMessage(`{"fail":"boom"}`)
	if err := d.Handle(context.Background(), job); err == nil || err.Error() != "boom" {
		t.Fatalf("err = %v, want the simulated failure", err)
	}
}

func TestRetryableStatuses(t *testing.T) {
	for status, want := range map[int]bool{500: true, 502: true, 503: true, 408: true, 429: true, 400: false, 401: false, 404: false, 422: false, 302: false} {
		if got := (&HTTPError{Status: status}).Retryable(); got != want {
			t.Errorf("status %d retryable = %v, want %v", status, got, want)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"":                              0,
		"120":                           2 * time.Minute,
		"Fri, 04 Dec 2026 12:00:30 GMT": 30 * time.Second,
		"Fri, 04 Dec 2026 11:00:00 GMT": 0, // in the past
		"soon":                          0,
	}
	for v, want := range cases {
		if got := parseRetryAfter(v, now); got != want {
			t.Errorf("parseRetryAfter(%q) = %s, want %s", v, got, want)
		}
	}
}

func TestPerJobTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	d, _, job := setup(t, srv.URL, time.Minute)
	ms := 100
	job.TimeoutMS = &ms
	var timeout *TimeoutError
	if err := d.Handle(t.Context(), job); !errors.As(err, &timeout) || timeout.After != 100*time.Millisecond {
		t.Fatalf("err = %v, want a 100ms TimeoutError", err)
	}
}

// TestReusesConnections: with as many workers as idle connections kept, a
// steady stream of jobs opens about one connection per worker. Go's default
// transport keeps 2 per host, so 10 workers open a new one for most jobs.
func TestReusesConnections(t *testing.T) {
	var opened atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Millisecond) // keep the workers overlapping
		w.WriteHeader(http.StatusNoContent)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	const workers, jobs = 10, 300 // setup makes the dispatcher for 10 workers
	d, _, job := setup(t, srv.URL, time.Second)
	var wg sync.WaitGroup
	next := make(chan struct{}, jobs)
	for range jobs {
		next <- struct{}{}
	}
	close(next)
	for range workers {
		wg.Go(func() {
			for range next {
				if err := d.Handle(t.Context(), job); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	if n := opened.Load(); n > 2*workers {
		t.Fatalf("%d jobs opened %d connections; with %d workers it should be about %d", jobs, n, workers, workers)
	}
}
