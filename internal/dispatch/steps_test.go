package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/protocol"
	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/worker"
)

// A workflow end to end, through the real worker and dispatcher, against an
// app that speaks the protocol by hand: fetch → save (fails once) → sleep →
// done. Finished steps must never run again, the failure must retry only
// "save", and the sleep must hold the job back.
func TestDurableSteps(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()

	var mu sync.Mutex
	runs := map[string]int{}
	var attempts []string
	var sleptAt, finishedAt time.Time
	done := make(chan struct{})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var env protocol.Envelope
		json.Unmarshal(body, &env)
		mu.Lock()
		defer mu.Unlock()
		attempts = append(attempts, r.Header.Get(protocol.AttemptHeader))
		step := func(v any) {
			w.Header().Set(protocol.StepHeader, "1")
			json.NewEncoder(w).Encode(v)
		}
		switch _, fetched := env.Steps["fetch"]; {
		case !fetched:
			runs["fetch"]++
			step(map[string]any{"id": "fetch", "result": map[string]int{"rows": 3}})
		case env.Steps["save"].Result == nil:
			runs["save"]++
			if runs["save"] == 1 {
				http.Error(w, "database busy", http.StatusServiceUnavailable)
				return
			}
			var f struct{ Rows int }
			json.Unmarshal(env.Steps["fetch"].Result, &f)
			step(map[string]any{"id": "save", "result": map[string]int{"saved": f.Rows}})
		case !hasStep(env, "cool-down"):
			sleptAt = time.Now()
			step(map[string]any{"id": "cool-down", "sleep_until": time.Now().Add(300 * time.Millisecond)})
		default:
			finishedAt = time.Now()
			w.WriteHeader(http.StatusNoContent)
			close(done)
		}
	}))
	defer app.Close()

	p, _, _ := projects.Create(ctx, pool, "app", "", app.URL)
	store := queue.NewStore(pool)
	zero := 0
	job, _, _ := store.Enqueue(ctx, p.ID, "report", json.RawMessage(`{}`), queue.Options{RetryDelayMS: &zero})
	wp := worker.NewPool(store, New(pool, 5*time.Second, 4),
		worker.Config{Concurrency: 2, PollInterval: 20 * time.Millisecond, ShutdownTimeout: time.Second},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go wp.Run(runCtx)

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("workflow did not finish; runs %v", runs)
	}
	time.Sleep(100 * time.Millisecond) // the completion is written after the response

	mu.Lock()
	defer mu.Unlock()
	if runs["fetch"] != 1 || runs["save"] != 2 {
		t.Errorf("step bodies ran %v, want fetch once and save twice (one failure)", runs)
	}
	// fetch@1, save@1 (fails), save@2, cool-down@1, final@1.
	if want := []string{"1", "1", "2", "1", "1"}; !equal(attempts, want) {
		t.Errorf("attempt headers %v, want %v (counted per step)", attempts, want)
	}
	if slept := finishedAt.Sub(sleptAt); slept < 300*time.Millisecond {
		t.Errorf("woke after %s, before the 300 ms sleep ended", slept)
	}
	j, _ := store.Get(ctx, p.ID, job.ID)
	steps, _ := store.Steps(ctx, job.ID)
	if j.State != queue.StateCompleted || len(steps) != 3 {
		t.Fatalf("job %s with %d steps, want completed with 3", j.State, len(steps))
	}
}

func hasStep(env protocol.Envelope, id string) bool { _, ok := env.Steps[id]; return ok }

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A malformed step report fails the job for good: asking again would get the
// same answer.
func TestBadStepReportIsPermanent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(protocol.StepHeader, "1")
		w.Write([]byte(`{"id":""}`))
	}))
	defer srv.Close()
	d, _, job := setup(t, srv.URL, time.Second)
	err := d.Handle(t.Context(), job)
	var r interface{ Retryable() bool }
	if err == nil || !asRetryable(err, &r) || r.Retryable() {
		t.Fatalf("err %v, want a permanent error", err)
	}
}

func asRetryable(err error, target *interface{ Retryable() bool }) bool {
	return errors.As(err, target)
}
