package worker

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"github.com/viniengelage/runner/internal/queue"
)

// Handler does the actual work of a job. Returning an error fails the attempt:
// the job is retried with backoff unless it is out of attempts or the error
// says it is not retryable (see Permanent).
type Handler interface {
	Handle(ctx context.Context, job queue.Job) error
}

type HandlerFunc func(ctx context.Context, job queue.Job) error

func (f HandlerFunc) Handle(ctx context.Context, job queue.Job) error { return f(ctx, job) }

type Config struct {
	Concurrency     int
	PollInterval    time.Duration
	ShutdownTimeout time.Duration
}

// Pool claims jobs from the queue and runs each in its own goroutine, never
// more than Concurrency at once.
type Pool struct {
	store   *queue.Store
	handler Handler
	cfg     Config
	id      string
	logger  *slog.Logger
}

func NewPool(store *queue.Store, handler Handler, cfg Config, logger *slog.Logger) *Pool {
	host, _ := os.Hostname()
	id := fmt.Sprintf("%s-%d-%s", host, os.Getpid(), rand.Text()[:6])
	return &Pool{
		store:   store,
		handler: handler,
		cfg:     cfg,
		id:      id,
		logger:  logger.With("worker", id),
	}
}

func (p *Pool) ID() string { return p.id }

// Run fetches and executes jobs until ctx is cancelled, then waits up to
// ShutdownTimeout for running jobs to finish.
func (p *Pool) Run(ctx context.Context) error {
	// Jobs get their own context, detached from ctx: a shutdown request stops
	// fetching new jobs, but lets the running ones finish instead of killing them.
	jobCtx, cancelJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelJobs()

	// slots is a semaphore: a full channel means every slot is busy.
	slots := make(chan struct{}, p.cfg.Concurrency)
	// freed wakes the fetch loop as soon as a job ends, instead of waiting for the next poll.
	freed := make(chan struct{}, 1)
	var wg sync.WaitGroup

	p.logger.Info("worker started", "concurrency", p.cfg.Concurrency)

loop:
	for {
		free := cap(slots) - len(slots)
		if free > 0 {
			jobs, err := p.store.Claim(ctx, p.id, free)
			if err != nil && ctx.Err() == nil {
				p.logger.Error("claim failed", "err", err)
			}
			for _, job := range jobs {
				slots <- struct{}{}
				wg.Go(func() {
					defer func() {
						<-slots
						select {
						case freed <- struct{}{}:
						default:
						}
					}()
					p.execute(jobCtx, job)
				})
			}
			// A full batch means more jobs are probably waiting: look again right away.
			if len(jobs) == free {
				continue
			}
		}

		select {
		case <-ctx.Done():
			break loop
		case <-freed:
		case <-time.After(p.cfg.PollInterval):
		}
	}

	p.logger.Info("worker stopping, waiting for running jobs", "running", len(slots))
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		p.logger.Info("worker stopped")
	case <-time.After(p.cfg.ShutdownTimeout):
		// These jobs stay 'running' in the database with nobody working on them.
		// Phase 4 (leases + reaper) is what recovers them.
		p.logger.Warn("shutdown timeout: abandoning running jobs", "running", len(slots))
		cancelJobs()
	}
	return nil
}

func (p *Pool) execute(ctx context.Context, job queue.Job) {
	log := p.logger.With("job", job.ID, "queue", job.Queue, "attempt", job.Attempts)
	start := time.Now()

	err := p.safeHandle(ctx, job)

	// The result must be recorded even if a shutdown started meanwhile.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	var applied bool
	var writeErr error
	switch {
	case err == nil:
		log.Info("job completed", "took", time.Since(start))
		applied, writeErr = p.store.Complete(writeCtx, job.ID, p.id)

	case job.Attempts < job.MaxAttempts && retryable(err):
		delay := retryDelay(err, time.Duration(job.RetryDelayMS)*time.Millisecond, job.Attempts)
		log.Warn("job failed, will retry", "err", err, "took", time.Since(start),
			"retry_in", delay.Round(time.Millisecond), "max_attempts", job.MaxAttempts)
		applied, writeErr = p.store.Retry(writeCtx, job.ID, p.id, err.Error(), delay)

	default:
		reason := "out of attempts"
		if !retryable(err) {
			reason = "not retryable"
		}
		log.Error("job failed for good", "err", err, "took", time.Since(start), "why", reason)
		applied, writeErr = p.store.Fail(writeCtx, job.ID, p.id, err.Error())
	}

	if writeErr != nil {
		log.Error("record result", "err", writeErr)
	} else if !applied {
		// Someone changed the job while it ran: today only a cancel does that.
		log.Warn("job changed while running (cancelled?): result discarded")
	}
}

// safeHandle turns a panic into an error. An unrecovered panic in any
// goroutine crashes the whole process, taking every other running job with it.
func (p *Pool) safeHandle(ctx context.Context, job queue.Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			p.logger.Error("job panicked", "job", job.ID, "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return p.handler.Handle(ctx, job)
}
