package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/viniengelage/runner/internal/metrics"
	"github.com/viniengelage/runner/internal/queue"
)

// maxBatch caps one write. Past a few hundred rows the statement stops
// getting cheaper per job and starts holding row locks for longer.
const maxBatch = 200

// completer writes successful results in batches, so a worker slot is free
// as soon as the app answers instead of after its own round trip to Postgres,
// and N results cost one commit instead of N (docs/study chapter 16, step 5).
//
// There is no timer: each write takes whatever arrived while the previous one
// was in flight. Under light load that is one job, written right away; under
// heavy load the batches grow by themselves.
//
// A result waiting here is not durable yet. If the process dies, the job is
// still running in the database, and the reaper gives it back when its lease
// expires: it runs again, as at-least-once already allows.
type completer struct {
	store   *queue.Store
	worker  string
	in      chan finished
	done    chan struct{}
	logger  *slog.Logger
	metrics *metrics.Jobs
}

type finished struct {
	job  queue.Job
	took time.Duration
}

func newCompleter(store *queue.Store, worker string, size int, logger *slog.Logger, m *metrics.Jobs) *completer {
	return &completer{
		store:   store,
		worker:  worker,
		in:      make(chan finished, size),
		done:    make(chan struct{}),
		logger:  logger,
		metrics: m,
	}
}

// run writes until in is closed and drained.
func (c *completer) run() {
	defer close(c.done)
	for first := range c.in {
		batch := []finished{first}
	fill:
		for len(batch) < maxBatch {
			select {
			case f, ok := <-c.in:
				if !ok {
					break fill
				}
				batch = append(batch, f)
			default:
				break fill
			}
		}
		c.write(batch)
	}
}

func (c *completer) write(batch []finished) {
	jobs := make([]queue.Job, len(batch))
	for i, f := range batch {
		jobs[i] = f.job
	}
	// Detached from any shutdown, like the single writes: the result must be
	// recorded even when the process is stopping.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	applied, err := c.store.CompleteMany(ctx, jobs, c.worker)
	if err != nil {
		// The jobs stay running; the reaper gives them back after the lease.
		c.logger.Error("record results", "err", err, "jobs", len(batch))
		return
	}
	ok := make(map[string]bool, len(applied))
	for _, id := range applied {
		ok[id] = true
	}
	for _, f := range batch {
		if !ok[f.job.ID] {
			c.logger.Warn("job no longer ours (cancelled or lease lost): result discarded",
				"job", f.job.ID, "queue", f.job.Queue, "attempt", f.job.Attempts, "took", f.took)
			c.metrics.Observe(f.job.Queue, metrics.Discarded, f.took)
			continue
		}
		c.logger.Debug("job completed", "job", f.job.ID, "queue", f.job.Queue, "attempt", f.job.Attempts, "took", f.took)
		c.metrics.Observe(f.job.Queue, metrics.Completed, f.took)
	}
}
