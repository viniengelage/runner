package queue_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

// The fencing token at the database level. A worker claims a job, stalls, the
// lease expires and the reaper takes the job back. The same worker claims it
// again (attempt 2) and then the stale attempt 1 wakes up and reports. Without
// the attempt in the WHERE, worker and state would both match, and attempt 1
// would write over attempt 2.
func TestStaleAttemptIsFencedOff(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")
	store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})

	first, err := store.Claim(ctx, "w1", 1, time.Minute)
	if err != nil || len(first) != 1 {
		t.Fatalf("claim: %v %d", err, len(first))
	}
	stale := first[0]

	// The lease runs out (no heartbeat), the reaper runs.
	pool.Exec(ctx, `UPDATE jobs SET lease_until = now() - interval '1 second'`)
	reaped, err := store.ReapExpired(ctx, 10)
	if err != nil || len(reaped) != 1 {
		t.Fatalf("reap: %v %v", err, reaped)
	}

	again, _ := store.Claim(ctx, "w1", 1, time.Minute)
	if len(again) != 1 || again[0].Attempts != 2 {
		t.Fatalf("re-claim: %+v", again)
	}

	if applied, _ := store.Fail(ctx, stale, "w1", "stale result"); applied {
		t.Fatal("stale attempt 1 was applied over attempt 2")
	}
	if applied, _ := store.Complete(ctx, again[0], "w1"); !applied {
		t.Fatal("current attempt 2 was not applied")
	}

	history, _ := store.Attempts(ctx, stale.ID)
	if len(history) != 2 || *history[0].Error != queue.LostReason || history[1].Outcome != "completed" {
		t.Fatalf("history = %+v", history)
	}
}

// The same fence when completes are written in batches: one statement for
// several jobs must still check each job's own attempt. A stale attempt 1 and
// a valid job go in the same batch; only the valid one is applied, and the
// attempt 2 that replaced the stale one stays running.
func TestBatchCompleteFencesEachJob(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")
	store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})

	first, _ := store.Claim(ctx, "w1", 1, time.Minute)
	stale := first[0]
	pool.Exec(ctx, `UPDATE jobs SET lease_until = now() - interval '1 second'`)
	store.ReapExpired(ctx, 10)
	again, _ := store.Claim(ctx, "w1", 1, time.Minute)
	if len(again) != 1 || again[0].Attempts != 2 {
		t.Fatalf("re-claim: %+v", again)
	}
	store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})
	valid, _ := store.Claim(ctx, "w1", 1, time.Minute)

	applied, err := store.CompleteMany(ctx, []queue.Job{stale, valid[0]}, "w1")
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0] != valid[0].ID {
		t.Fatalf("applied %v; want only the valid job %s", applied, valid[0].ID)
	}
	if j, _ := store.Get(ctx, p.ID, stale.ID); j.State != queue.StateRunning || j.Attempts != 2 {
		t.Fatalf("the stale result touched attempt 2: state=%s attempts=%d", j.State, j.Attempts)
	}
	if j, _ := store.Get(ctx, p.ID, valid[0].ID); j.State != queue.StateCompleted {
		t.Fatalf("valid job state=%s, want completed", j.State)
	}
}

func TestReapWithoutAttemptsLeftFails(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")
	one := 1
	job, _, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{MaxAttempts: &one})

	store.Claim(ctx, "w1", 1, time.Minute)
	pool.Exec(ctx, `UPDATE jobs SET lease_until = now() - interval '1 second'`)
	store.ReapExpired(ctx, 10)

	j, _ := store.Get(ctx, p.ID, job.ID)
	if j.State != queue.StateFailed || *j.LastError != queue.LostReason {
		t.Fatalf("state=%s err=%v, want failed with the lost reason", j.State, j.LastError)
	}
}

func TestHeartbeatReportsLostJobs(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")
	a, _, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})
	b, _, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})
	store.Claim(ctx, "w1", 2, time.Minute)

	store.Cancel(ctx, p.ID, b.ID)
	held, err := store.Heartbeat(ctx, "w1", []string{a.ID, b.ID}, time.Minute)
	if err != nil || len(held) != 1 || held[0] != a.ID {
		t.Fatalf("held = %v (%v), want only %s", held, err, a.ID)
	}
}
