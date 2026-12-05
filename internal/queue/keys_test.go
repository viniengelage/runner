package queue_test

import (
	"context"
	"encoding/json"
	"fmt"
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

// naiveKeyClaim honours key_concurrency the obvious way: skip a job when its
// key already has that many running. Same two holes as naiveClaim: a batch
// does not count its own rows, and concurrent claimers see the same count.
func naiveKeyClaim(ctx context.Context, pool *pgxpool.Pool, worker string, limit, perKey int) ([]queue.Job, error) {
	rows, err := pool.Query(ctx, `
		WITH next AS (
			SELECT id FROM jobs j
			WHERE state = 'pending' AND run_at <= now()
			  AND (SELECT count(*) FROM jobs r WHERE r.state = 'running' AND r.queue = j.queue
			       AND r.concurrency_key = j.concurrency_key) < $3
			ORDER BY run_at, id LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE jobs j SET state = 'running', attempts = j.attempts + 1, worker = $2,
		                  started_at = now(), lease_until = now() + interval '1 minute'
		FROM next WHERE j.id = next.id
		RETURNING j.id, j.project_id, j.queue, j.payload, j.state, j.attempts, j.last_error, j.worker,
		          j.max_attempts, j.retry_delay_ms, j.timeout_ms, j.idempotency_key, j.schedule_id, j.concurrency_key, j.dedup_key, j.step_base,
		          j.lease_until, j.run_at, j.created_at, j.started_at, j.finished_at`, limit, worker, perKey)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[queue.Job])
}

// Six workers, batches of 5, drain 4 keys × 20 jobs of a queue with
// key_concurrency 1. What is the most jobs of one key ever running at once,
// and do different keys still run side by side?
func TestKeyConcurrencyLimit(t *testing.T) {
	const perKey, keys, perKeyJobs, workers = 1, 4, 20, 6
	total := int32(keys * perKeyJobs)

	strategies := []struct {
		name  string
		claim func(ctx context.Context, pool *pgxpool.Pool, store *queue.Store, worker string) ([]queue.Job, error)
		safe  bool
	}{
		{"naive count per key in the claim", func(ctx context.Context, pool *pgxpool.Pool, _ *queue.Store, w string) ([]queue.Job, error) {
			return naiveKeyClaim(ctx, pool, w, 5, perKey)
		}, false},
		{"semaphore (lock queue row, rank per key)", func(ctx context.Context, _ *pgxpool.Pool, store *queue.Store, w string) ([]queue.Job, error) {
			return store.Claim(ctx, w, 5, time.Minute)
		}, true},
	}
	for _, st := range strategies {
		t.Run(st.name, func(t *testing.T) {
			pool := dbtest.NewSchema(t)
			ctx := t.Context()
			store := queue.NewStore(pool)
			p, _, _ := projects.Create(ctx, pool, "app", "", "")
			store.ConfigureQueue(ctx, p.ID, "sync", queue.QueueChange{KeyConcurrency: queue.To(ptr(perKey))})
			for i := range perKeyJobs * keys {
				key := fmt.Sprintf("office:%d", i%keys)
				store.Enqueue(ctx, p.ID, "sync", json.RawMessage(`{}`), queue.Options{ConcurrencyKey: &key})
			}

			var mu sync.Mutex
			running := map[string]int{}
			peakKey, peakAll, now := 0, 0, 0
			var done atomic.Int32
			var wg sync.WaitGroup
			for w := range workers {
				worker := string(rune('a' + w))
				wg.Go(func() {
					for done.Load() < total {
						claimed, err := st.claim(ctx, pool, store, worker)
						if err != nil {
							t.Error(err)
							return
						}
						var jwg sync.WaitGroup
						for _, j := range claimed {
							jwg.Go(func() {
								k := *j.ConcurrencyKey
								mu.Lock()
								running[k]++
								now++
								peakKey, peakAll = max(peakKey, running[k]), max(peakAll, now)
								mu.Unlock()
								time.Sleep(5 * time.Millisecond)
								mu.Lock()
								running[k]--
								now--
								mu.Unlock()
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

			t.Logf("key limit %d → peak of %d running for one key, %d across keys", perKey, peakKey, peakAll)
			if !st.safe {
				if peakKey <= perKey {
					t.Skip("the race did not show up this time")
				}
				return
			}
			if peakKey > perKey {
				t.Fatalf("peak %d for one key exceeds the key limit %d", peakKey, perKey)
			}
			if peakAll < 2 {
				t.Fatalf("different keys never ran side by side (peak %d)", peakAll)
			}
		})
	}
}

// A bucket of 5 per second: the first claim takes 5 of 20 waiting jobs, the
// next right after takes none, and a second later about 5 more are allowed.
// Claimers in parallel do not overspend it: the bucket lives on the locked
// queue row.
func TestRateLimit(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	store.ConfigureQueue(ctx, p.ID, "ai", queue.QueueChange{Rate: queue.To(&queue.Rate{Limit: 5, PeriodMS: 1000})})
	for range 20 {
		store.Enqueue(ctx, p.ID, "ai", json.RawMessage(`{}`), queue.Options{})
	}

	var got atomic.Int32
	var wg sync.WaitGroup
	for w := range 6 {
		wg.Go(func() {
			jobs, err := store.Claim(ctx, fmt.Sprint(w), 10, time.Minute)
			if err != nil {
				t.Error(err)
			}
			got.Add(int32(len(jobs)))
		})
	}
	wg.Wait()
	if got.Load() != 5 {
		t.Fatalf("six parallel claims took %d jobs from a full bucket of 5", got.Load())
	}
	if more, _ := store.Claim(ctx, "w", 10, time.Minute); len(more) != 0 {
		t.Fatalf("an empty bucket gave %d jobs", len(more))
	}
	time.Sleep(time.Second)
	more, _ := store.Claim(ctx, "w", 10, time.Minute)
	if len(more) < 4 || len(more) > 5 {
		t.Fatalf("a second later the bucket gave %d jobs, want about 5", len(more))
	}

	// Removing the rate frees the rest.
	store.ConfigureQueue(ctx, p.ID, "ai", queue.QueueChange{Rate: queue.To[queue.Rate](nil)})
	rest, _ := store.Claim(ctx, "w", 20, time.Minute)
	if len(rest) != 20-5-len(more) {
		t.Fatalf("without the rate claimed %d, want the %d left", len(rest), 20-5-len(more))
	}
}

// Setting one limit leaves the others as they were.
func TestConfigureQueueKeepsOtherLimits(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	store.ConfigureQueue(ctx, p.ID, "q", queue.QueueChange{
		Concurrency: queue.To(ptr(3)), KeyConcurrency: queue.To(ptr(1)),
		Rate: queue.To(&queue.Rate{Limit: 60, PeriodMS: 60000}),
	})
	q, err := store.SetQueue(ctx, p.ID, "q", ptr(8))
	if err != nil {
		t.Fatal(err)
	}
	if *q.Concurrency != 8 || q.KeyConcurrency == nil || *q.KeyConcurrency != 1 || q.RateLimit == nil || *q.RateLimit != 60 {
		t.Fatalf("after changing only concurrency: %+v", q)
	}
}

// A queue with a huge backlog must not make a small queue wait behind it.
// In "oldest first" order the first claim would be 10 bulk jobs.
func TestQueuesTakeTurns(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	other, _, _ := projects.Create(ctx, pool, "other", "", "")
	bulk := make([]json.RawMessage, 2000)
	for i := range bulk {
		bulk[i] = json.RawMessage(`{}`)
	}
	store.EnqueueBatch(ctx, p.ID, "report.bulk", bulk)
	for range 5 {
		store.Enqueue(ctx, p.ID, "email.send", json.RawMessage(`{}`), queue.Options{})
	}
	for range 5 {
		store.Enqueue(ctx, other.ID, "webhook", json.RawMessage(`{}`), queue.Options{})
	}

	claimed, err := store.Claim(ctx, "w", 12, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, j := range claimed {
		count[j.Queue]++
	}
	if count["report.bulk"] != 4 || count["email.send"] != 4 || count["webhook"] != 4 {
		t.Fatalf("first claim of 12 took %v, want 4 from each queue", count)
	}
}
