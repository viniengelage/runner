package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

func TestBackoff(t *testing.T) {
	low, high := func() float64 { return 0 }, func() float64 { return 0.999999 }
	cases := []struct {
		attempt  int
		min, max time.Duration
	}{
		{1, 500 * time.Millisecond, time.Second},
		{2, time.Second, 2 * time.Second},
		{3, 2 * time.Second, 4 * time.Second},
		{10, 256 * time.Second, 512 * time.Second},
		{50, MaxRetryDelay / 2, MaxRetryDelay}, // capped, no overflow
	}
	for _, c := range cases {
		lo, hi := Backoff(time.Second, c.attempt, low), Backoff(time.Second, c.attempt, high)
		if lo != c.min || hi < c.max-c.max/1000 || hi > c.max {
			t.Errorf("attempt %d: backoff in [%s, %s], want [%s, %s]", c.attempt, lo, hi, c.min, c.max)
		}
	}
	if d := Backoff(0, 3, high); d != 0 {
		t.Errorf("zero base gives %s, want 0", d)
	}
}

// 1000 jobs fail at the same instant (the app went down). When do they come
// back? Without jitter, all in the same instant: the app, just back up, takes
// the whole herd at once and falls again. With jitter they spread out.
func TestThunderingHerd(t *testing.T) {
	const jobs = 1000
	const bucket = 100 * time.Millisecond
	strategies := []struct {
		name string
		rnd  func() float64
	}{
		{"no jitter", func() float64 { return 0 }},
		{"equal jitter", rand.Float64},
	}
	for _, s := range strategies {
		for _, attempt := range []int{1, 3} {
			hist := map[time.Duration]int{}
			for range jobs {
				hist[Backoff(time.Second, attempt, s.rnd)/bucket]++
			}
			peak := 0
			for _, n := range hist {
				peak = max(peak, n)
			}
			t.Logf("%-12s after attempt %d: retries spread over %2d slots of 100ms, peak %4d jobs in one slot %s",
				s.name, attempt, len(hist), peak, strings.Repeat("█", peak/25))
			if s.name == "equal jitter" && peak > jobs/4 {
				t.Errorf("jitter should spread the herd, got a peak of %d", peak)
			}
		}
	}
}

func TestRetryableErrors(t *testing.T) {
	if !retryable(errors.New("connection refused")) {
		t.Error("plain errors should be retryable")
	}
	if retryable(fmt.Errorf("wrapped: %w", Permanent(errors.New("bad input")))) {
		t.Error("Permanent should survive wrapping")
	}
}

type flakyEnv struct {
	store *queue.Store
	proj  projects.Project
	ctx   context.Context
}

func newEnv(t *testing.T) flakyEnv {
	pool := dbtest.NewSchema(t)
	p, _, err := projects.Create(t.Context(), pool, "test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return flakyEnv{queue.NewStore(pool), p, t.Context()}
}

func (e flakyEnv) run(t *testing.T, h Handler) {
	ctx, cancel := context.WithCancel(e.ctx)
	t.Cleanup(cancel)
	wp := NewPool(e.store, h, Config{Concurrency: 2, PollInterval: 10 * time.Millisecond, ShutdownTimeout: time.Second}, quiet)
	go wp.Run(ctx)
}

func (e flakyEnv) waitState(t *testing.T, id, state string) queue.Job {
	t.Helper()
	var j queue.Job
	waitFor(t, 5*time.Second, func() bool {
		j, _ = e.store.Get(e.ctx, e.proj.ID, id)
		return j.State == state
	})
	return j
}

func TestRetriesUntilSuccess(t *testing.T) {
	e := newEnv(t)
	e.run(t, Simulate{})
	job, _, _ := e.store.Enqueue(e.ctx, e.proj.ID, "q", json.RawMessage(`{"fail_attempts":2}`),
		queue.Options{MaxAttempts: ptr(5), RetryDelayMS: ptr(20)})

	j := e.waitState(t, job.ID, queue.StateCompleted)
	if j.Attempts != 3 || j.LastError != nil {
		t.Fatalf("attempts=%d last_error=%v, want 3 attempts and no error", j.Attempts, j.LastError)
	}
	history, _ := e.store.Attempts(e.ctx, job.ID)
	var outcomes []string
	for _, a := range history {
		outcomes = append(outcomes, a.Outcome)
	}
	if got := strings.Join(outcomes, ","); got != "failed,failed,completed" {
		t.Fatalf("history = %s", got)
	}
	// Backoff really waited: attempt 2 starts at least half the base delay after attempt 1 ended.
	if gap := history[1].StartedAt.Sub(history[0].FinishedAt); gap < 10*time.Millisecond {
		t.Fatalf("retry came back after %s, before the backoff", gap)
	}
}

func TestOutOfAttemptsIsDeadLetter(t *testing.T) {
	e := newEnv(t)
	e.run(t, Simulate{})
	job, _, _ := e.store.Enqueue(e.ctx, e.proj.ID, "q", json.RawMessage(`{"fail":"still down"}`),
		queue.Options{MaxAttempts: ptr(3), RetryDelayMS: ptr(10)})

	j := e.waitState(t, job.ID, queue.StateFailed)
	if j.Attempts != 3 || *j.LastError != "still down" {
		t.Fatalf("attempts=%d last_error=%v", j.Attempts, j.LastError)
	}

	// The way out of the dead letter: one more attempt, on demand.
	if _, err := e.store.Requeue(e.ctx, e.proj.ID, job.ID); err != nil {
		t.Fatal(err)
	}
	j = e.waitState(t, job.ID, queue.StateFailed)
	if j.Attempts != 4 {
		t.Fatalf("after requeue attempts=%d, want exactly one more (4)", j.Attempts)
	}
	if _, err := e.store.Requeue(e.ctx, e.proj.ID, "01a242d7-0000-7000-8000-000000000000"); !errors.Is(err, queue.ErrNotFound) {
		t.Fatalf("requeue unknown job: %v", err)
	}
}

func TestPermanentErrorIsNotRetried(t *testing.T) {
	e := newEnv(t)
	e.run(t, Simulate{})
	job, _, _ := e.store.Enqueue(e.ctx, e.proj.ID, "q", json.RawMessage(`{"fail":"invalid cpf","permanent":true}`),
		queue.Options{MaxAttempts: ptr(5), RetryDelayMS: ptr(10)})

	if j := e.waitState(t, job.ID, queue.StateFailed); j.Attempts != 1 {
		t.Fatalf("attempts = %d, want 1", j.Attempts)
	}
}

// Cancelling a running job: the attempt is not interrupted, but its result is
// thrown away and there is no retry.
func TestCancelWhileRunning(t *testing.T) {
	e := newEnv(t)
	var calls atomic.Int32
	release := make(chan struct{})
	e.run(t, HandlerFunc(func(ctx context.Context, job queue.Job) error {
		calls.Add(1)
		<-release
		return errors.New("failed after cancel")
	}))
	job, _, _ := e.store.Enqueue(e.ctx, e.proj.ID, "q", json.RawMessage(`{}`), queue.Options{RetryDelayMS: ptr(0)})
	e.waitState(t, job.ID, queue.StateRunning)

	if _, err := e.store.Cancel(e.ctx, e.proj.ID, job.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	time.Sleep(100 * time.Millisecond)

	j, _ := e.store.Get(e.ctx, e.proj.ID, job.ID)
	if j.State != queue.StateCancelled || calls.Load() != 1 {
		t.Fatalf("state=%s calls=%d, want cancelled after a single call", j.State, calls.Load())
	}
	if _, err := e.store.Cancel(e.ctx, e.proj.ID, job.ID); !errors.Is(err, queue.ErrConflict) {
		t.Fatalf("second cancel: %v, want ErrConflict", err)
	}
}
