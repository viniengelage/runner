package queue_test

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

// 20 copies of the same enqueue arrive at once (a client retrying after a
// timeout, a double click, a cron firing on several instances).
//
// naive: "if no job with this key exists, insert one". Every request checks
// before any of them inserts, so every one of them inserts: the same
// read-then-write race as the naive claim of phase 1.
//
// unique: the database decides with ON CONFLICT on a unique index. Exactly one
// INSERT wins; the others get that job back.
func TestIdempotencyRace(t *testing.T) {
	const copies = 20
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "test", "", "")

	t.Run("naive select then insert", func(t *testing.T) {
		var wg sync.WaitGroup
		for range copies {
			wg.Go(func() {
				var exists bool
				pool.QueryRow(ctx, `SELECT exists(SELECT 1 FROM jobs WHERE payload->>'key' = 'naive-1')`).Scan(&exists)
				time.Sleep(5 * time.Millisecond) // the gap between check and act
				if !exists {
					pool.Exec(ctx, `INSERT INTO jobs (project_id, queue, payload) VALUES ($1, 'q', '{"key":"naive-1"}')`, p.ID)
				}
			})
		}
		wg.Wait()
		var n int
		pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE payload->>'key' = 'naive-1'`).Scan(&n)
		t.Logf("%d requests → %d jobs", copies, n)
		if n <= 1 {
			t.Skip("the race did not show up this time")
		}
	})

	t.Run("unique index", func(t *testing.T) {
		key := "order-42"
		var wg sync.WaitGroup
		var mu sync.Mutex
		ids := map[string]int{}
		created := 0
		for range copies {
			wg.Go(func() {
				job, c, err := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{"order":42}`), queue.Options{IdempotencyKey: &key})
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				ids[job.ID]++
				if c {
					created++
				}
				mu.Unlock()
			})
		}
		wg.Wait()
		t.Logf("%d requests → %d job, %d created", copies, len(ids), created)
		if len(ids) != 1 || created != 1 {
			t.Fatalf("got %d distinct jobs and %d creations, want 1 and 1", len(ids), created)
		}
	})
}

func TestIdempotencyKeyRules(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "a", "", "")
	other, _, _ := projects.Create(ctx, pool, "b", "", "")
	key := "k1"
	opts := queue.Options{IdempotencyKey: &key}

	first, created, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{"a":1,"b":2}`), opts)
	if !created {
		t.Fatal("first enqueue should create")
	}

	// Same payload with different key order and spacing: jsonb sees it as equal.
	again, created, err := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{ "b": 2, "a": 1 }`), opts)
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("repeat: created=%v err=%v id=%s, want the first job back", created, err, again.ID)
	}

	if _, _, err := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{"a":999}`), opts); !errors.Is(err, queue.ErrKeyReused) {
		t.Fatalf("different payload: err=%v, want ErrKeyReused", err)
	}
	if _, _, err := store.Enqueue(ctx, p.ID, "other-queue", json.RawMessage(`{"a":1,"b":2}`), opts); !errors.Is(err, queue.ErrKeyReused) {
		t.Fatalf("different queue: err=%v, want ErrKeyReused", err)
	}

	// Keys are per project.
	if _, created, _ := store.Enqueue(ctx, other.ID, "q", json.RawMessage(`{}`), opts); !created {
		t.Fatal("another project should be able to use the same key")
	}
	// No key, no dedup.
	a, _, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})
	b, _, _ := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{})
	if a.ID == b.ID {
		t.Fatal("jobs without a key must not be deduplicated")
	}
}
