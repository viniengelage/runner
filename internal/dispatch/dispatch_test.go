package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
	job, err := queue.NewStore(pool).Enqueue(ctx, p.ID, "emails", json.RawMessage(`{"to":"a@b.c"}`))
	if err != nil {
		t.Fatal(err)
	}
	job.Attempts = 1
	return New(pool, timeout), secret, job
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
