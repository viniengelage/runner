package worker

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/notify"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

// With polling set to an hour, a new job runs within moments only because
// the store announces it. Two cases: the enqueue happens in the worker's own
// process, and in another instance (heard through Postgres NOTIFY). Without
// a hub (the "no notify" case) the job waits for the hour.
func TestNewJobsWakeWorkers(t *testing.T) {
	for _, tc := range []struct {
		name         string
		notify       bool
		otherProcess bool
		wantQuick    bool
	}{
		{"same process", true, false, true},
		{"other instance", true, true, true},
		{"no notify", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := dbtest.NewSchema(t)
			ctx := t.Context()
			schema := pool.Config().ConnConfig.RuntimeParams["search_path"]
			p, _, _ := projects.Create(ctx, pool, "app", "", "")

			workerStore := queue.NewStore(pool)
			var wake <-chan struct{}
			producer := workerStore
			if tc.notify {
				hub := notify.New(pool, schema, quiet)
				workerStore.WithNotify(hub)
				wake, _ = hub.Subscribe(notify.Ready)
				listenCtx, stop := context.WithCancel(ctx)
				defer stop()
				go hub.Listen(listenCtx)
				if tc.otherProcess {
					other := notify.New(pool, schema, quiet)
					producer = queue.NewStore(pool).WithNotify(other)
				}
				time.Sleep(200 * time.Millisecond) // LISTEN in place
			}

			var once sync.Once
			ran := make(chan time.Time, 1)
			wp := NewPool(workerStore, HandlerFunc(func(context.Context, queue.Job) error {
				once.Do(func() { ran <- time.Now() })
				return nil
			}), Config{Concurrency: 1, PollInterval: time.Hour, ShutdownTimeout: time.Second, Wake: wake}, quiet)
			runCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			go wp.Run(runCtx)
			time.Sleep(100 * time.Millisecond) // first, empty claim done; now it sleeps

			sent := time.Now()
			if _, _, err := producer.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{}); err != nil {
				t.Fatal(err)
			}
			select {
			case at := <-ran:
				if !tc.wantQuick {
					t.Fatalf("job ran after %s without any notification", at.Sub(sent))
				}
				t.Logf("job ran %s after enqueue", at.Sub(sent).Round(time.Millisecond))
			case <-time.After(2 * time.Second):
				if tc.wantQuick {
					t.Fatal("job did not run within 2s: the worker was not woken")
				}
			}
		})
	}
}

// A retry backoff ends without any write to announce it: the store arms a
// timer when it schedules the retry. With an hour of polling, the second
// attempt still comes right after the 300 ms backoff.
func TestRetryWakesWhenDue(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	schema := pool.Config().ConnConfig.RuntimeParams["search_path"]
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	hub := notify.New(pool, schema, quiet)
	store := queue.NewStore(pool).WithNotify(hub)
	wake, _ := hub.Subscribe(notify.Ready)

	attempts := make(chan time.Time, 2)
	var n atomic.Int32
	wp := NewPool(store, HandlerFunc(func(context.Context, queue.Job) error {
		attempts <- time.Now()
		if n.Add(1) == 1 {
			return errors.New("first attempt fails")
		}
		return nil
	}), Config{Concurrency: 1, PollInterval: time.Hour, ShutdownTimeout: time.Second, Wake: wake}, quiet)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go wp.Run(runCtx)

	delay := 300
	if _, _, err := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{RetryDelayMS: &delay}); err != nil {
		t.Fatal(err)
	}
	first := <-attempts
	select {
	case second := <-attempts:
		// Backoff has jitter around the base delay; anything well under the
		// hour of polling proves the timer.
		t.Logf("second attempt %s after the first", second.Sub(first).Round(time.Millisecond))
	case <-time.After(3 * time.Second):
		t.Fatal("retry did not run within 3s: nothing woke the worker when the backoff ended")
	}
}
