package queue_test

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

// naiveDedup looks for an unfinished job with the key and inserts if there is
// none. Parallel enqueues all look before any of them inserts.
func naiveDedup(ctx context.Context, pool *pgxpool.Pool, projectID, key string) (bool, error) {
	var exists bool
	err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM jobs WHERE project_id = $1 AND queue = 'report'
		AND dedup_key = $2 AND state IN ('pending', 'running'))`, projectID, key).Scan(&exists)
	if err != nil || exists {
		return false, err
	}
	time.Sleep(time.Millisecond)
	_, err = pool.Exec(ctx, `INSERT INTO jobs (project_id, queue, payload, dedup_key) VALUES ($1, 'report', '{}', $2)`, projectID, key)
	return err == nil, err
}

// 30 enqueues of "rebuild the report of office 42" at once: how many jobs?
func TestDedupCannotBeRaced(t *testing.T) {
	strategies := []struct {
		name    string
		enqueue func(ctx context.Context, pool *pgxpool.Pool, store *queue.Store, projectID string) (bool, error)
		safe    bool
	}{
		{"look, then insert", func(ctx context.Context, pool *pgxpool.Pool, _ *queue.Store, p string) (bool, error) {
			return naiveDedup(ctx, pool, p, "office:42")
		}, false},
		{"lock the key, then look", func(ctx context.Context, _ *pgxpool.Pool, store *queue.Store, p string) (bool, error) {
			key := "office:42"
			_, created, err := store.Enqueue(ctx, p, "report", json.RawMessage(`{}`), queue.Options{DedupKey: &key})
			return created, err
		}, true},
	}
	for _, st := range strategies {
		t.Run(st.name, func(t *testing.T) {
			pool := dbtest.NewSchema(t)
			ctx := t.Context()
			store := queue.NewStore(pool)
			p, _, _ := projects.Create(ctx, pool, "app", "", "")
			var created atomic.Int32
			var wg sync.WaitGroup
			for range 30 {
				wg.Go(func() {
					ok, err := st.enqueue(ctx, pool, store, p.ID)
					if err != nil {
						t.Error(err)
					}
					if ok {
						created.Add(1)
					}
				})
			}
			wg.Wait()
			t.Logf("30 parallel enqueues → %d jobs", created.Load())
			if !st.safe {
				if created.Load() <= 1 {
					t.Skip("the race did not show up this time")
				}
				return
			}
			if created.Load() != 1 {
				t.Fatalf("%d jobs created, want 1", created.Load())
			}
		})
	}
}

func TestDedupSemantics(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	key := "office:42"
	enqueue := func(q, payload string, window *int64) (queue.Job, bool) {
		t.Helper()
		j, created, err := store.Enqueue(ctx, p.ID, q, json.RawMessage(payload), queue.Options{DedupKey: &key, DedupWindowMS: window})
		if err != nil {
			t.Fatal(err)
		}
		return j, created
	}

	first, created := enqueue("report", `{"v":1}`, nil)
	if !created {
		t.Fatal("first enqueue was not created")
	}
	// A different payload is fine: it collapses into the waiting job.
	if j, created := enqueue("report", `{"v":2}`, nil); created || j.ID != first.ID {
		t.Fatalf("second enqueue: created=%v id=%s, want the first job", created, j.ID)
	}
	// Another queue is another key space.
	if _, created := enqueue("email", `{}`, nil); !created {
		t.Fatal("same key in another queue was deduplicated")
	}
	// Running still counts.
	claimed, _ := store.Claim(ctx, "w", 10, time.Minute)
	var running queue.Job
	for _, j := range claimed {
		if j.ID == first.ID {
			running = j
		}
	}
	if _, created := enqueue("report", `{}`, nil); created {
		t.Fatal("deduplication ignored a running job")
	}
	// Finished frees the key...
	store.Complete(ctx, running, "w")
	second, created := enqueue("report", `{}`, nil)
	if !created {
		t.Fatal("key not free after the job completed")
	}
	// ...unless a window says otherwise: the completed job is within an hour.
	store.Cancel(ctx, p.ID, second.ID)
	hour := int64(time.Hour / time.Millisecond)
	if j, created := enqueue("report", `{}`, &hour); created || j.ID != first.ID {
		t.Fatalf("within the window: created=%v id=%s, want the completed first job", created, j.ID)
	}
	// The cancelled one did not count; with a short window, the completed one is out of it.
	pool.Exec(ctx, `UPDATE jobs SET created_at = created_at - interval '2 hours' WHERE id = $1`, first.ID)
	if _, created := enqueue("report", `{}`, &hour); !created {
		t.Fatal("deduplicated against a job outside the window")
	}
}
