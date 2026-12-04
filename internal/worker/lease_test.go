package worker

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/queue"
)

const lease = 300 * time.Millisecond

func leaseCfg() Config {
	return Config{Concurrency: 2, PollInterval: 20 * time.Millisecond, ShutdownTimeout: time.Second, LeaseDuration: lease}
}

func (e flakyEnv) start(t *testing.T, h Handler, cfg Config) {
	ctx, cancel := context.WithCancel(e.ctx)
	t.Cleanup(cancel)
	go NewPool(e.store, h, cfg, quiet).Run(ctx)
}

// kill -9: a worker claimed a job and vanished. Nobody will ever report on it.
// The reaper of a live instance gives it back and it runs again.
func TestDeadWorkersJobIsRecovered(t *testing.T) {
	e := newEnv(t)
	job, _, _ := e.store.Enqueue(e.ctx, e.proj.ID, "q", json.RawMessage(`{}`), queue.Options{})
	if _, err := e.store.Claim(e.ctx, "dead-worker", 1, lease); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	e.start(t, Simulate{}, leaseCfg())
	j := e.waitState(t, job.ID, queue.StateCompleted)

	history, _ := e.store.Attempts(e.ctx, job.ID)
	if j.Attempts != 2 || history[0].Worker != "dead-worker" || *history[0].Error != queue.LostReason {
		t.Fatalf("attempts=%d history=%+v", j.Attempts, history)
	}
	t.Logf("recovered in %s (lease %s)", time.Since(start).Round(10*time.Millisecond), lease)
}

// A job longer than the lease is fine as long as the heartbeat keeps renewing it.
func TestHeartbeatKeepsLongJobAlive(t *testing.T) {
	e := newEnv(t)
	var calls atomic.Int32
	e.start(t, HandlerFunc(func(ctx context.Context, job queue.Job) error {
		calls.Add(1)
		time.Sleep(4 * lease)
		return nil
	}), leaseCfg())
	job, _, _ := e.store.Enqueue(e.ctx, e.proj.ID, "q", json.RawMessage(`{}`), queue.Options{})

	j := e.waitState(t, job.ID, queue.StateCompleted)
	if j.Attempts != 1 || calls.Load() != 1 {
		t.Fatalf("attempts=%d calls=%d, want one of each", j.Attempts, calls.Load())
	}
}

// The zombie: a worker freezes (GC pause, SIGSTOP) longer than the lease, its
// job is reaped and run by another worker, then the zombie wakes up and tries
// to report. Its result must be thrown away. Note the job DID run twice: the
// lease bounds how long a job can be stuck, at the price of duplicates.
func TestZombieResultIsDiscarded(t *testing.T) {
	e := newEnv(t)
	var calls atomic.Int32
	zombieDone := make(chan struct{})

	frozen := leaseCfg()
	frozen.pauseHeartbeat = true
	frozen.Concurrency = 1
	e.start(t, HandlerFunc(func(ctx context.Context, job queue.Job) error {
		calls.Add(1)
		defer close(zombieDone)
		time.Sleep(5 * lease) // frozen well past the lease
		return nil
	}), frozen)

	job, _, _ := e.store.Enqueue(e.ctx, e.proj.ID, "q", json.RawMessage(`{}`), queue.Options{})
	e.waitState(t, job.ID, queue.StateRunning)

	// A healthy instance comes along: it reaps the expired lease and runs the job.
	e.start(t, HandlerFunc(func(ctx context.Context, job queue.Job) error {
		calls.Add(1)
		return nil
	}), leaseCfg())

	e.waitState(t, job.ID, queue.StateCompleted)
	<-zombieDone
	time.Sleep(100 * time.Millisecond) // let the zombie try to write

	history, _ := e.store.Attempts(e.ctx, job.ID)
	var got []string
	for _, a := range history {
		got = append(got, a.Outcome)
	}
	if strings.Join(got, ",") != "failed,completed" || calls.Load() != 2 {
		t.Fatalf("history=%v calls=%d, want the lost attempt then one completion, with 2 calls", got, calls.Load())
	}
}

// When the heartbeat finds out a job is gone (here: cancelled from the API),
// it cancels the job's context so the handler stops early.
func TestLostLeaseCancelsTheHandler(t *testing.T) {
	e := newEnv(t)
	stopped := make(chan time.Duration, 1)
	e.start(t, HandlerFunc(func(ctx context.Context, job queue.Job) error {
		start := time.Now()
		select {
		case <-ctx.Done():
			stopped <- time.Since(start)
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return nil
		}
	}), leaseCfg())
	job, _, _ := e.store.Enqueue(e.ctx, e.proj.ID, "q", json.RawMessage(`{}`), queue.Options{})
	e.waitState(t, job.ID, queue.StateRunning)

	e.store.Cancel(e.ctx, e.proj.ID, job.ID)
	select {
	case d := <-stopped:
		t.Logf("handler stopped %s after start", d.Round(10*time.Millisecond))
	case <-time.After(2 * time.Second):
		t.Fatal("handler was not stopped")
	}
}
