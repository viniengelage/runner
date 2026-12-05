package worker

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/viniengelage/runner/internal/metrics"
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
	// LeaseDuration is how long a claimed job is ours without a heartbeat. The
	// heartbeat renews it every third of that, and the reaper checks for
	// expired leases at the same pace. Default 30s.
	LeaseDuration time.Duration
	// Wake, when set, makes the pool look for jobs right away instead of at
	// the next poll (notify.Ready). PollInterval stays as the fallback, and is
	// what picks up delayed jobs and retries when they become due.
	Wake <-chan struct{}
	// Metrics, when set, counts attempts by outcome and times them.
	Metrics *metrics.Jobs

	// frozen stops the heartbeat and the reaper while jobs keep running, as a
	// stopped process would (GC pause, SIGSTOP). Tests only.
	frozen bool
}

// Pool claims jobs from the queue and runs each in its own goroutine, never
// more than Concurrency at once. It also keeps their leases alive (heartbeat)
// and takes back jobs whose worker vanished (reaper).
type Pool struct {
	store   *queue.Store
	handler Handler
	cfg     Config
	id      string
	logger  *slog.Logger

	// running maps each job in progress to the cancel func of its context, so
	// the heartbeat can stop work on a job whose lease was lost.
	mu      sync.Mutex
	running map[runKey]context.CancelFunc
	busy    atomic.Int64

	completer *completer // set while Run runs
}

// runKey includes the attempt: if the reaper takes a job back and this same
// pool claims it again, the stale run and the new one are different entries.
type runKey struct {
	id      string
	attempt int
}

func NewPool(store *queue.Store, handler Handler, cfg Config, logger *slog.Logger) *Pool {
	host, _ := os.Hostname()
	id := fmt.Sprintf("%s-%d-%s", host, os.Getpid(), rand.Text()[:6])
	if cfg.LeaseDuration <= 0 {
		cfg.LeaseDuration = 30 * time.Second
	}
	return &Pool{
		store:   store,
		handler: handler,
		cfg:     cfg,
		id:      id,
		logger:  logger.With("worker", id),
		running: map[runKey]context.CancelFunc{},
	}
}

func (p *Pool) ID() string { return p.id }

// Busy is how many jobs this pool is running right now.
func (p *Pool) Busy() int { return int(p.busy.Load()) }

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

	// The heartbeat must outlive ctx: during shutdown, running jobs still need
	// their leases renewed. The reaper stops with ctx, like fetching.
	bgCtx, stopBackground := context.WithCancel(context.WithoutCancel(ctx))
	var bg sync.WaitGroup
	defer func() {
		stopBackground()
		bg.Wait()
	}()
	bg.Go(func() { p.heartbeatLoop(bgCtx) })
	bg.Go(func() { p.reapLoop(ctx) })

	p.completer = newCompleter(p.store, p.id, p.cfg.Concurrency, p.logger, p.cfg.Metrics)
	go p.completer.run()

	p.logger.Info("worker started", "concurrency", p.cfg.Concurrency, "lease", p.cfg.LeaseDuration)

	// The low watermark. A slot freed while fewer than mark are free waits up
	// to batchWait for others before the claim goes out: claiming the moment
	// one slot frees makes batches of 1 or 2 that never grow back. New jobs,
	// polls and an idle pool claim right away. (docs/study chapter 16, step 4)
	mark := max(1, p.cfg.Concurrency/2)
	claimNow := true // claim whatever is free
	likely := false  // a slot freed or a batch came back full: jobs likely wait
	var batchTimer <-chan time.Time
	// Up to maxClaims claims in flight: with one, the slots freed while it
	// waits on Postgres stay idle until it returns. Each claim reserves its
	// slots before it goes out, so together they never take more jobs than
	// there are slots.
	inflight := 0
	claimDone := make(chan bool, maxClaims) // true: the batch came back full
	var claims sync.WaitGroup

loop:
	for {
		free := cap(slots) - len(slots)
		if free > 0 && inflight < maxClaims && (claimNow || likely && free >= mark) {
			claimNow, likely, batchTimer = false, false, nil
			for range free {
				slots <- struct{}{}
			}
			inflight++
			claims.Go(func() {
				began := time.Now()
				jobs, err := p.store.Claim(ctx, p.id, free, p.cfg.LeaseDuration)
				if err != nil && ctx.Err() == nil {
					p.logger.Error("claim failed", "err", err)
				}
				p.cfg.Metrics.ObserveClaim(time.Since(began), len(jobs))
				for _, job := range jobs {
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
				for range free - len(jobs) {
					<-slots
				}
				claimDone <- len(jobs) == free
			})
			continue
		}

		select {
		case <-ctx.Done():
			break loop
		case full := <-claimDone:
			inflight--
			likely = likely || full
		case <-freed:
			likely = true
			if batchTimer == nil {
				batchTimer = time.After(batchWait)
			}
		case <-batchTimer:
			batchTimer = nil
			claimNow = true
		case <-p.cfg.Wake:
			claimNow = true
		case <-time.After(p.cfg.PollInterval):
			claimNow = true
		}
	}
	// A claim still out may start jobs: wg.Go must not race with wg.Wait.
	claims.Wait()

	p.logger.Info("worker stopping, waiting for running jobs", "running", len(slots))
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// Every job has handed over its result: write what is left.
		close(p.completer.in)
		<-p.completer.done
		p.logger.Info("worker stopped")
	case <-time.After(p.cfg.ShutdownTimeout):
		// These jobs stay 'running' with nobody working on them. Once their lease
		// expires, the reaper of any other instance gives them back to the queue.
		p.logger.Warn("shutdown timeout: abandoning running jobs, the reaper will recover them", "running", len(slots))
		cancelJobs()
	}
	return nil
}

const (
	// batchWait is how long a freed slot may wait for the low watermark.
	// Short next to any real job, long next to a fast one finishing.
	batchWait = time.Millisecond
	maxClaims = 2
)

func (p *Pool) execute(ctx context.Context, job queue.Job) {
	start := time.Now()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	key := runKey{job.ID, job.Attempts}
	p.mu.Lock()
	p.running[key] = cancel
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.running, key)
		p.mu.Unlock()
	}()

	p.busy.Add(1)
	err := p.safeHandle(ctx, job)
	p.busy.Add(-1)
	took := time.Since(start)
	if err == nil {
		// Written in a batch with others; the slot is free from here on.
		p.completer.in <- finished{job, took}
		return
	}

	// The result must be recorded even if a shutdown started meanwhile.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	// Decide, write, and only then log: a result that turns out to be stale
	// (lease lost, cancelled) must not show up as recorded.
	log := p.logger.With("job", job.ID, "queue", job.Queue, "attempt", job.Attempts)
	var applied bool
	var writeErr error
	var report func()
	var outcome string
	var step *queue.StepDone
	switch {
	case errors.As(err, &step):
		applied, writeErr = p.store.RecordStep(writeCtx, job, p.id, *step)
		outcome = metrics.Step
		report = func() { log.Info("job step recorded", "step", step.ID, "sleep_until", step.SleepUntil, "took", took) }

	case job.Attempt() < job.MaxAttempts && retryable(err):
		delay := retryDelay(err, time.Duration(job.RetryDelayMS)*time.Millisecond, job.Attempt())
		applied, writeErr = p.store.Retry(writeCtx, job, p.id, err.Error(), delay)
		outcome = metrics.Retried
		report = func() {
			log.Warn("job failed, will retry", "err", err, "took", took,
				"retry_in", delay.Round(time.Millisecond), "max_attempts", job.MaxAttempts)
		}

	default:
		reason := "out of attempts"
		if !retryable(err) {
			reason = "not retryable"
		}
		applied, writeErr = p.store.Fail(writeCtx, job, p.id, err.Error())
		outcome = metrics.Failed
		report = func() { log.Error("job failed for good", "err", err, "took", took, "why", reason) }
	}

	switch {
	case writeErr != nil:
		log.Error("record result", "err", writeErr, "handler_err", err)
	case !applied:
		outcome = metrics.Discarded
		// The job is no longer this attempt's: it was cancelled, or the lease ran
		// out and the reaper took it back (and maybe another worker ran it).
		log.Warn("job no longer ours (cancelled or lease lost): result discarded", "took", took, "handler_err", err)
	default:
		report()
	}
	if writeErr == nil {
		p.cfg.Metrics.Observe(job.Queue, outcome, took)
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

// heartbeatLoop renews the leases of running jobs. If the database says a job
// is no longer ours, its context is cancelled: someone else may be running it
// now, and the sooner we stop, the less work is done twice.
func (p *Pool) heartbeatLoop(ctx context.Context) {
	t := time.NewTicker(p.cfg.LeaseDuration / 3)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if p.cfg.frozen {
			continue
		}

		p.mu.Lock()
		ids := make([]string, 0, len(p.running))
		for k := range p.running {
			ids = append(ids, k.id)
		}
		p.mu.Unlock()
		if len(ids) == 0 {
			continue
		}

		held, err := p.store.Heartbeat(ctx, p.id, ids, p.cfg.LeaseDuration)
		if err != nil {
			// Not fatal: the lease has two more beats of slack. If the database
			// stays away longer than that, the jobs get reaped, as they should.
			p.logger.Error("heartbeat failed", "err", err, "jobs", len(ids))
			continue
		}
		still := make(map[string]bool, len(held))
		for _, id := range held {
			still[id] = true
		}
		asked := make(map[string]bool, len(ids))
		for _, id := range ids {
			asked[id] = true
		}
		p.mu.Lock()
		for k, cancel := range p.running {
			// Only judge jobs we asked about: one claimed after the snapshot
			// above was not in the query, so its absence means nothing.
			if asked[k.id] && !still[k.id] {
				p.logger.Warn("lease lost, stopping job", "job", k.id, "attempt", k.attempt)
				cancel()
			}
		}
		p.mu.Unlock()
	}
}

// reapLoop gives back to the queue the jobs of workers that vanished.
func (p *Pool) reapLoop(ctx context.Context) {
	t := time.NewTicker(p.cfg.LeaseDuration / 3)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if p.cfg.frozen {
			continue
		}
		ids, err := p.store.ReapExpired(ctx, 100)
		if err != nil && ctx.Err() == nil {
			p.logger.Error("reap failed", "err", err)
		}
		if len(ids) > 0 {
			p.logger.Warn("reaped jobs with expired leases", "count", len(ids), "jobs", ids)
		}
	}
}
