package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// Three pools (as if three runner instances) drain one queue. Every job must
// run exactly once, and never more than Concurrency at a time per pool.
func TestPoolsRunEachJobExactlyOnce(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, err := projects.Create(ctx, pool, "test", "", "")
	if err != nil {
		t.Fatal(err)
	}

	const total = 300
	for range total {
		if _, _, err := store.Enqueue(ctx, p.ID, "default", json.RawMessage(`{}`), queue.Options{}); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	runs := map[string]int{}
	handler := HandlerFunc(func(ctx context.Context, job queue.Job) error {
		mu.Lock()
		runs[job.ID]++
		mu.Unlock()
		time.Sleep(2 * time.Millisecond)
		return nil
	})

	runCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for range 3 {
		wp := NewPool(store, handler, Config{Concurrency: 5, PollInterval: 20 * time.Millisecond, ShutdownTimeout: time.Second}, quiet)
		wg.Go(func() { wp.Run(runCtx) })
	}

	waitFor(t, 10*time.Second, func() bool {
		var n int
		pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE state = 'completed'`).Scan(&n)
		return n == total
	})
	cancel()
	wg.Wait()

	if len(runs) != total {
		t.Fatalf("%d distinct jobs ran, want %d", len(runs), total)
	}
	for id, n := range runs {
		if n != 1 {
			t.Fatalf("job %s ran %d times", id, n)
		}
	}
}

func TestPoolRecordsFailuresAndPanics(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, err := projects.Create(ctx, pool, "test", "", "")
	if err != nil {
		t.Fatal(err)
	}

	// One attempt only: this test is about recording the outcome, not retrying.
	once := queue.Options{MaxAttempts: ptr(1)}
	ok, _, _ := store.Enqueue(ctx, p.ID, "default", json.RawMessage(`{}`), once)
	failing, _, _ := store.Enqueue(ctx, p.ID, "default", json.RawMessage(`{"fail":"boom"}`), once)
	panicking, _, _ := store.Enqueue(ctx, p.ID, "default", json.RawMessage(`{"panic":true}`), once)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	wp := NewPool(store, Simulate{}, Config{Concurrency: 3, PollInterval: 20 * time.Millisecond, ShutdownTimeout: time.Second}, quiet)
	go wp.Run(runCtx)

	want := map[string]string{ok.ID: "completed", failing.ID: "failed", panicking.ID: "failed"}
	waitFor(t, 5*time.Second, func() bool {
		for id, state := range want {
			j, _ := store.Get(ctx, p.ID, id)
			if j.State != state {
				return false
			}
		}
		return true
	})

	j, _ := store.Get(ctx, p.ID, panicking.ID)
	if j.LastError == nil || *j.LastError != "panic: simulated panic" {
		t.Fatalf("last_error = %v, want the panic message", j.LastError)
	}
}

// A job that is running when shutdown starts gets to finish.
func TestShutdownWaitsForRunningJobs(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")
	job, _, _ := store.Enqueue(ctx, p.ID, "default", json.RawMessage(`{"sleep_ms":300}`), queue.Options{})

	runCtx, cancel := context.WithCancel(ctx)
	wp := NewPool(store, Simulate{}, Config{Concurrency: 1, PollInterval: 10 * time.Millisecond, ShutdownTimeout: 2 * time.Second}, quiet)
	done := make(chan error)
	go func() { done <- wp.Run(runCtx) }()

	waitFor(t, 2*time.Second, func() bool {
		j, _ := store.Get(ctx, p.ID, job.ID)
		return j.State == queue.StateRunning
	})
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}

	j, _ := store.Get(ctx, p.ID, job.ID)
	if j.State != queue.StateCompleted {
		t.Fatalf("state after shutdown = %s, want completed", j.State)
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met before timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func ptr[T any](v T) *T { return &v }
