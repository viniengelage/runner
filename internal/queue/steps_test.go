package queue_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

func claimOne(t *testing.T, store *queue.Store, worker string) queue.Job {
	t.Helper()
	jobs, err := store.Claim(context.Background(), worker, 1, time.Minute)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim: %v, %d jobs", err, len(jobs))
	}
	return jobs[0]
}

// A stalled invocation that finished a step must not record it after the job
// was taken back and run again: the second run may have produced a different
// result for the same step, and a step's result is final once stored.
func TestStaleInvocationRecordsNoStep(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")
	job, _, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})

	stale := claimOne(t, store, "w1")
	pool.Exec(ctx, `UPDATE jobs SET lease_until = now() - interval '1 second'`)
	store.ReapExpired(ctx, 10)
	current := claimOne(t, store, "w1")

	if applied, _ := store.RecordStep(ctx, stale, "w1", queue.StepDone{ID: "charge", Result: json.RawMessage(`{"stale":true}`)}); applied {
		t.Fatal("stale invocation recorded a step")
	}
	if applied, _ := store.RecordStep(ctx, current, "w1", queue.StepDone{ID: "charge", Result: json.RawMessage(`{"stale":false}`)}); !applied {
		t.Fatal("current invocation could not record its step")
	}
	done, _ := queue.DoneSteps(ctx, pool, job.ID)
	if string(done["charge"]) != `{"stale": false}` {
		t.Fatalf("stored result %s", done["charge"])
	}
	j, _ := store.Get(ctx, p.ID, job.ID)
	if j.State != queue.StatePending || j.Attempt() != 0 {
		t.Fatalf("after the step: state %s attempt %d, want pending and a fresh count", j.State, j.Attempt())
	}
}

// Attempts are counted per step. With max_attempts 2, a job whose first step
// needed both attempts still gets two for the next step.
func TestAttemptsCountPerStep(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")
	two := 2
	job, _, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{MaxAttempts: &two, RetryDelayMS: new(int)})

	a := claimOne(t, store, "w")
	store.Retry(ctx, a, "w", "boom", 0)
	b := claimOne(t, store, "w")
	if b.Attempt() != 2 {
		t.Fatalf("second try of step 1 is attempt %d", b.Attempt())
	}
	store.RecordStep(ctx, b, "w", queue.StepDone{ID: "one", Result: json.RawMessage(`1`)})

	c := claimOne(t, store, "w")
	if c.Attempt() != 1 || c.Attempts != 3 {
		t.Fatalf("step 2 starts at attempt %d (total %d), want 1 (3)", c.Attempt(), c.Attempts)
	}
	// The reaper counts per step too: step 2 has one attempt left.
	pool.Exec(ctx, `UPDATE jobs SET lease_until = now() - interval '1 second'`)
	store.ReapExpired(ctx, 10)
	if j, _ := store.Get(ctx, p.ID, job.ID); j.State != queue.StatePending {
		t.Fatalf("reaped with an attempt left: %s", j.State)
	}
	// Requeue after a final failure grants one more attempt of this step.
	d := claimOne(t, store, "w")
	store.Fail(ctx, d, "w", "gave up")
	j, _ := store.Requeue(ctx, p.ID, job.ID)
	if j.MaxAttempts != 3 {
		t.Fatalf("requeue max_attempts %d, want attempt-of-step + 1 = 3", j.MaxAttempts)
	}
}

// A sleep is a step with no result that only counts once its time comes; the
// job is not claimable before.
func TestSleepStep(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")
	job, _, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})

	until := time.Now().Add(time.Hour)
	store.RecordStep(ctx, claimOne(t, store, "w"), "w", queue.StepDone{ID: "nap", SleepUntil: &until})
	if jobs, _ := store.Claim(ctx, "w", 1, time.Minute); len(jobs) != 0 {
		t.Fatal("a sleeping job was claimed")
	}
	if done, _ := queue.DoneSteps(ctx, pool, job.ID); len(done) != 0 {
		t.Fatalf("an unfinished sleep counts as done: %v", done)
	}
	pool.Exec(ctx, `UPDATE jobs SET run_at = now(); UPDATE job_steps SET completed_at = now()`)
	claimOne(t, store, "w")
	done, _ := queue.DoneSteps(ctx, pool, job.ID)
	if r, ok := done["nap"]; !ok || string(r) != "null" {
		t.Fatalf("after the sleep: %v", done)
	}
	steps, _ := store.Steps(ctx, job.ID)
	if len(steps) != 1 || steps[0].ID != "nap" {
		t.Fatalf("steps %+v", steps)
	}
}
