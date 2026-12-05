package queue_test

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

// naiveClaim is the obvious way to honour a limit: claim only while fewer
// than `concurrency` jobs of the queue are running. It is wrong twice: the
// count does not include the rows this same statement is claiming (a batch of
// 5 sees "0 running" five times), and two workers claiming at once both see
// the same count.
func naiveClaim(ctx context.Context, pool *pgxpool.Pool, worker string, limit int) ([]queue.Job, error) {
	rows, err := pool.Query(ctx, `
		WITH next AS (
			SELECT id FROM jobs j
			WHERE state = 'pending' AND run_at <= now()
			  AND (SELECT count(*) FROM jobs r
			       WHERE r.state = 'running' AND r.project_id = j.project_id AND r.queue = j.queue)
			    < coalesce((SELECT concurrency FROM queues q
			                WHERE q.project_id = j.project_id AND q.name = j.queue), 1000000)
			ORDER BY run_at, id LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE jobs j SET state = 'running', attempts = j.attempts + 1, worker = $2,
		                  started_at = now(), lease_until = now() + interval '1 minute'
		FROM next WHERE j.id = next.id
		RETURNING j.id, j.project_id, j.queue, j.payload, j.state, j.attempts, j.last_error, j.worker,
		          j.max_attempts, j.retry_delay_ms, j.timeout_ms, j.idempotency_key, j.schedule_id, j.concurrency_key, j.dedup_key, j.step_base,
		          j.lease_until, j.run_at, j.created_at, j.started_at, j.finished_at`, limit, worker)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[queue.Job])
}

// Six workers, batches of 5, drain 120 jobs of a queue limited to 2. What is
// the most jobs of that queue ever running at the same time?
func TestQueueConcurrencyLimit(t *testing.T) {
	const limit, jobs, workers = 2, 120, 6

	strategies := []struct {
		name  string
		claim func(ctx context.Context, pool *pgxpool.Pool, store *queue.Store, worker string) ([]queue.Job, error)
		safe  bool
	}{
		{"naive count in the claim", func(ctx context.Context, pool *pgxpool.Pool, _ *queue.Store, w string) ([]queue.Job, error) {
			return naiveClaim(ctx, pool, w, 5)
		}, false},
		{"semaphore (lock queue row, then count)", func(ctx context.Context, _ *pgxpool.Pool, store *queue.Store, w string) ([]queue.Job, error) {
			return store.Claim(ctx, w, 5, time.Minute)
		}, true},
	}

	for _, st := range strategies {
		t.Run(st.name, func(t *testing.T) {
			pool := dbtest.NewSchema(t)
			ctx := t.Context()
			store := queue.NewStore(pool)
			p, _, _ := projects.Create(ctx, pool, "app", "", "")
			store.SetQueue(ctx, p.ID, "nfse", ptr(limit))
			for range jobs {
				store.Enqueue(ctx, p.ID, "nfse", json.RawMessage(`{}`), queue.Options{})
			}

			var running, peak, done atomic.Int32
			var wg sync.WaitGroup
			for w := range workers {
				worker := string(rune('a' + w))
				wg.Go(func() {
					for done.Load() < jobs {
						claimed, err := st.claim(ctx, pool, store, worker)
						if err != nil {
							t.Error(err)
							return
						}
						var jwg sync.WaitGroup
						for _, j := range claimed {
							jwg.Go(func() {
								n := running.Add(1)
								for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
								}
								time.Sleep(5 * time.Millisecond) // the "work"
								running.Add(-1)
								store.Complete(ctx, j, worker)
								done.Add(1)
							})
						}
						jwg.Wait()
						if len(claimed) == 0 {
							time.Sleep(time.Millisecond)
						}
					}
				})
			}
			wg.Wait()

			t.Logf("limit %d → peak of %d running at once", limit, peak.Load())
			if st.safe && peak.Load() > limit {
				t.Fatalf("peak %d exceeds the limit %d", peak.Load(), limit)
			}
			if !st.safe && peak.Load() <= limit {
				t.Skip("the race did not show up this time")
			}
		})
	}
}

// A limited queue that is full must not hold back other queues.
func TestLimitedQueueDoesNotBlockOthers(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	store.SetQueue(ctx, p.ID, "slow", ptr(1))
	for range 3 {
		store.Enqueue(ctx, p.ID, "slow", json.RawMessage(`{}`), queue.Options{})
	}
	for range 3 {
		store.Enqueue(ctx, p.ID, "fast", json.RawMessage(`{}`), queue.Options{})
	}

	claimed, err := store.Claim(ctx, "w", 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, j := range claimed {
		count[j.Queue]++
	}
	if count["slow"] != 1 || count["fast"] != 3 {
		t.Fatalf("claimed %v, want slow:1 fast:3", count)
	}

	// Removing the limit frees the queue.
	store.SetQueue(ctx, p.ID, "slow", nil)
	more, _ := store.Claim(ctx, "w", 10, time.Minute)
	if len(more) != 2 {
		t.Fatalf("after removing the limit claimed %d, want the 2 left", len(more))
	}
}

func ptr[T any](v T) *T { return &v }

// TestNewLimitHoldsBeforeRecheck: with no limited queue, a store claims in
// one statement and only asks again "is any queue limited?" once its answer
// is old. A limit set meanwhile, by another instance, must hold anyway: the
// single statement leaves limited queues out by itself, so their jobs wait
// for the recheck instead of going out past the limit.
func TestNewLimitHoldsBeforeRecheck(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	a, b := queue.NewStore(pool), queue.NewStore(pool) // two instances
	a.SetManagedTTL(time.Hour)
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	for range 10 {
		a.Enqueue(ctx, p.ID, "nfse", json.RawMessage(`{}`), queue.Options{})
	}

	if got, err := a.Claim(ctx, "w", 1, time.Minute); err != nil || len(got) != 1 {
		t.Fatalf("first claim: %d jobs, %v", len(got), err)
	}
	// a now believes no queue is limited, for the next hour.
	if _, err := b.SetQueue(ctx, p.ID, "nfse", ptr(2)); err != nil {
		t.Fatal(err)
	}
	got, err := a.Claim(ctx, "w", 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("a stale store took %d jobs from a queue limited to 2 with 1 running", len(got))
	}

	a.SetManagedTTL(0) // the recheck
	got, err = a.Claim(ctx, "w", 10, time.Minute)
	if err != nil || len(got) != 1 {
		t.Fatalf("after the recheck: %d jobs, %v; want the 1 the limit allows", len(got), err)
	}
}
