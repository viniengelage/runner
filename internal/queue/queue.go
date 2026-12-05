package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/viniengelage/runner/internal/notify"
)

type Job struct {
	ID             string          `db:"id" json:"id"`
	ProjectID      string          `db:"project_id" json:"project_id"`
	Queue          string          `db:"queue" json:"queue"`
	Payload        json.RawMessage `db:"payload" json:"payload"`
	State          string          `db:"state" json:"state"`
	Attempts       int             `db:"attempts" json:"attempts"`
	LastError      *string         `db:"last_error" json:"last_error"`
	Worker         *string         `db:"worker" json:"worker"`
	MaxAttempts    int             `db:"max_attempts" json:"max_attempts"`
	RetryDelayMS   int             `db:"retry_delay_ms" json:"retry_delay_ms"`
	TimeoutMS      *int            `db:"timeout_ms" json:"timeout_ms"`
	IdempotencyKey *string         `db:"idempotency_key" json:"idempotency_key"`
	ScheduleID     *string         `db:"schedule_id" json:"schedule_id"`
	ConcurrencyKey *string         `db:"concurrency_key" json:"concurrency_key"`
	DedupKey       *string         `db:"dedup_key" json:"dedup_key"`
	// StepBase is Attempts when the job last recorded a step (Attempt).
	StepBase   int        `db:"step_base" json:"step_base"`
	LeaseUntil *time.Time `db:"lease_until" json:"lease_until"`
	RunAt      time.Time  `db:"run_at" json:"run_at"`
	CreatedAt  time.Time  `db:"created_at" json:"created_at"`
	StartedAt  *time.Time `db:"started_at" json:"started_at"`
	FinishedAt *time.Time `db:"finished_at" json:"finished_at"`
}

// Attempt is the attempt of the current step: attempts are counted per step,
// so a step that fails does not spend the attempts of the steps before it.
// Without steps it equals Attempts.
func (j Job) Attempt() int { return j.Attempts - j.StepBase }

const (
	StatePending   = "pending"
	StateRunning   = "running"
	StateCompleted = "completed"
	StateFailed    = "failed"
	StateCancelled = "cancelled"
)

var (
	ErrNotFound = errors.New("job not found")
	// ErrConflict: the job is not in a state that allows the operation (say,
	// cancelling a job that already completed).
	ErrConflict = errors.New("job state does not allow this")
	// ErrKeyReused: an idempotency key came back with a different queue or
	// payload. That is a client bug; answering with the old job would hide it.
	ErrKeyReused = errors.New("idempotency key already used for a different job")
)

const (
	DefaultMaxAttempts  = 3
	DefaultRetryDelayMS = 1000
)

// Options are per-job settings chosen at enqueue time. nil means the default.
type Options struct {
	MaxAttempts  *int `json:"max_attempts"`
	RetryDelayMS *int `json:"retry_delay_ms"`
	TimeoutMS    *int `json:"timeout_ms"`
	// IdempotencyKey makes the enqueue safe to repeat: the same key in the
	// same project returns the job created the first time.
	IdempotencyKey *string `json:"idempotency_key"`
	// RunAt delays the job: it is not claimed before this time.
	RunAt *time.Time `json:"run_at"`
	// ConcurrencyKey groups jobs inside the queue for its key_concurrency
	// limit: with a limit of 1 and key "office:42", that office's jobs run
	// one at a time while other offices' run alongside.
	ConcurrencyKey *string `json:"concurrency_key"`
	// DedupKey collapses repeated enqueues: while a job of this queue with
	// the same key is pending or running, enqueue returns it instead of
	// creating another. Unlike IdempotencyKey the payload may differ, and the
	// key is free again once the job finishes.
	DedupKey *string `json:"dedup_key"`
	// DedupWindowMS extends DedupKey to jobs created within the window,
	// finished or not (cancelled ones aside): "at most one per hour".
	DedupWindowMS *int64 `json:"dedup_window_ms"`
	// ScheduleID links a job to the schedule that fired it. Set by the
	// scheduler, never by clients.
	ScheduleID *string `json:"-"`
}

// Querier is what both a pool and a transaction can do, so the same insert
// runs standalone (API) or inside the scheduler's transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

const columns = `id, project_id, queue, payload, state, attempts, last_error, worker, max_attempts, retry_delay_ms, timeout_ms, idempotency_key, schedule_id, concurrency_key, dedup_key, step_base, lease_until, run_at, created_at, started_at, finished_at`

// columns qualified with j., for queries that alias jobs as j.
const qualifiedColumns = `j.id, j.project_id, j.queue, j.payload, j.state, j.attempts, j.last_error, j.worker, j.max_attempts, j.retry_delay_ms, j.timeout_ms, j.idempotency_key, j.schedule_id, j.concurrency_key, j.dedup_key, j.step_base, j.lease_until, j.run_at, j.created_at, j.started_at, j.finished_at`

type Store struct {
	pool *pgxpool.Pool
	hub  *notify.Hub

	// Whether any queue has a limit, as last checked (see anyManaged).
	managedMu  sync.Mutex
	managedAny bool
	managedAt  time.Time
	managedTTL time.Duration
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, managedTTL: time.Second}
}

// WithNotify makes the store announce changes: workers then claim new jobs
// right away instead of on the next poll, and the dashboard refreshes.
func (s *Store) WithNotify(hub *notify.Hub) *Store {
	s.hub = hub
	return s
}

// published runs after a write committed: ready means a job may be claimable.
func (s *Store) published(ready bool) {
	if ready {
		s.hub.Publish(notify.Ready)
	}
	s.hub.Publish(notify.Changed)
}

// Enqueue creates a job. With an idempotency key that was already used, it
// returns the existing job and created=false instead.
func (s *Store) Enqueue(ctx context.Context, projectID, queue string, payload json.RawMessage, opts Options) (job Job, created bool, err error) {
	job, created, err = EnqueueWith(ctx, s.pool, projectID, queue, payload, opts)
	if created {
		s.published(true)
		s.hub.PublishAt(notify.Ready, job.RunAt)
	}
	return job, created, err
}

// Enqueued announces jobs written by EnqueueWith in a transaction the caller
// committed (the scheduler).
func (s *Store) Enqueued() { s.published(true) }

// EnqueueWith is Enqueue on a given connection or transaction.
func EnqueueWith(ctx context.Context, db Querier, projectID, queue string, payload json.RawMessage, opts Options) (job Job, created bool, err error) {
	if opts.DedupKey != nil {
		// The lock below lasts until commit: on a bare pool that would be the
		// end of the statement, so open a transaction for it.
		if pool, ok := db.(*pgxpool.Pool); ok {
			err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
				job, created, err = EnqueueWith(ctx, tx, projectID, queue, payload, opts)
				return err
			})
			return job, created, err
		}
		existing, found, err := dedupLookup(ctx, db, projectID, queue, *opts.DedupKey, opts.DedupWindowMS)
		if err != nil || found {
			return existing, false, err
		}
	}
	maxAttempts, retryDelay := DefaultMaxAttempts, DefaultRetryDelayMS
	if opts.MaxAttempts != nil {
		maxAttempts = *opts.MaxAttempts
	}
	if opts.RetryDelayMS != nil {
		retryDelay = *opts.RetryDelayMS
	}

	// ON CONFLICT DO NOTHING: if the key exists, the INSERT returns no row
	// instead of failing. The unique index decides, atomically, who was first.
	rows, err := db.Query(ctx, `
		INSERT INTO jobs (project_id, queue, payload, max_attempts, retry_delay_ms, timeout_ms, idempotency_key, run_at, schedule_id, concurrency_key, dedup_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, coalesce($8, now()), $9, $10, $11)
		ON CONFLICT (project_id, idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
		RETURNING `+columns,
		projectID, queue, payload, maxAttempts, retryDelay, opts.TimeoutMS, opts.IdempotencyKey, opts.RunAt, opts.ScheduleID, opts.ConcurrencyKey, opts.DedupKey,
	)
	if err != nil {
		return Job{}, false, err
	}
	job, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Job])
	if err == nil {
		return job, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, err
	}

	// The key was taken. Return that job, if it is the same request. Payloads
	// are compared as jsonb, so key order and spacing do not matter.
	rows, err = db.Query(ctx, `
		SELECT `+columns+`, (queue = $3 AND payload = $4::jsonb) AS same
		FROM jobs WHERE project_id = $1 AND idempotency_key = $2`,
		projectID, opts.IdempotencyKey, queue, payload,
	)
	if err != nil {
		return Job{}, false, err
	}
	type withSame struct {
		Job
		Same bool `db:"same"`
	}
	existing, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[withSame])
	if err != nil {
		// Possible if the first job was deleted (purge) between the two
		// statements: rare enough to surface as an error the client retries.
		return Job{}, false, fmt.Errorf("idempotency key lookup: %w", err)
	}
	if !existing.Same {
		return existing.Job, false, ErrKeyReused
	}
	return existing.Job, false, nil
}

// dedupLockSpace namespaces the per-key advisory locks: the two-int form
// does not overlap the single-bigint locks the migrations take.
const dedupLockSpace = 0x52554e44 // "RUND"

// dedupLookup finds the job a new one with this dedup key would repeat. It
// first takes a lock per (project, queue, key) held until commit, then looks
// in a NEW statement: under READ COMMITTED that statement's snapshot sees a
// job another enqueue committed while we waited. Looking inside the locking
// statement would use the older snapshot and miss it
// (TestDedupCannotBeRaced). Hash collisions only make two keys wait for each
// other.
func dedupLookup(ctx context.Context, db Querier, projectID, queue, key string, windowMS *int64) (Job, bool, error) {
	rows, err := db.Query(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2 || '/' || $3 || '/' || $4))`,
		dedupLockSpace, projectID, queue, key)
	if err != nil {
		return Job{}, false, err
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Job{}, false, err
	}
	rows, err = db.Query(ctx, `
		SELECT `+columns+` FROM jobs
		WHERE project_id = $1 AND queue = $2 AND dedup_key = $3
		  AND (state IN ('pending', 'running')
		       OR ($4::bigint IS NOT NULL AND state <> 'cancelled'
		           AND created_at > now() - make_interval(secs => $4::bigint / 1000.0)))
		ORDER BY created_at DESC LIMIT 1`,
		projectID, queue, key, windowMS)
	if err != nil {
		return Job{}, false, err
	}
	job, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Job])
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, nil
	}
	return job, err == nil, err
}

// EnqueueBatch inserts many jobs in one statement: unnest turns the array
// parameter into one row per payload.
func (s *Store) EnqueueBatch(ctx context.Context, projectID, queue string, payloads []json.RawMessage) (int64, error) {
	texts := make([]string, len(payloads))
	for i, p := range payloads {
		texts[i] = string(p)
	}
	tag, err := s.pool.Exec(ctx,
		`INSERT INTO jobs (project_id, queue, payload) SELECT $1, $2, unnest($3::jsonb[])`,
		projectID, queue, texts,
	)
	if err == nil {
		s.published(true)
	}
	return tag.RowsAffected(), err
}

// BySchedule returns the latest n jobs a schedule fired, newest first.
func (s *Store) BySchedule(ctx context.Context, scheduleID string, n int) ([]Job, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+columns+` FROM jobs WHERE schedule_id::text = $1 ORDER BY id DESC LIMIT $2`, scheduleID, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Job])
}

func (s *Store) Get(ctx context.Context, projectID, id string) (Job, error) {
	var uuid pgtype.UUID
	if err := uuid.Scan(id); err != nil {
		return Job{}, ErrNotFound
	}
	rows, err := s.pool.Query(ctx,
		`SELECT `+columns+` FROM jobs WHERE id = $1 AND project_id = $2`,
		uuid, projectID,
	)
	if err != nil {
		return Job{}, err
	}
	job, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Job])
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return job, err
}

// Complete, Retry and Fail record the end of an attempt.
//
// They only touch the job if it is still running the same attempt under the
// same worker. The attempt number is a fencing token: if this worker stalled,
// lost its lease and the job was taken back (maybe even re-claimed by this
// same worker, as a new attempt), the stale attempt's result is dropped and
// applied is false. Same if the job was cancelled meanwhile.
//
// Each one also writes the attempt to job_attempts in the same statement, so
// the job and its history can never disagree.
func (s *Store) Complete(ctx context.Context, job Job, workerID string) (applied bool, err error) {
	return s.finish(ctx, job, workerID, StateCompleted, nil, 0)
}

// CompleteMany is Complete for a batch of jobs claimed by workerID, in one
// statement and one commit. The fence is still per job: a row whose attempt
// or worker no longer matches, or that is no longer running, is left alone.
// It returns the ids that were applied.
func (s *Store) CompleteMany(ctx context.Context, jobs []Job, workerID string) ([]string, error) {
	ids := make([]string, len(jobs))
	attempts := make([]int32, len(jobs))
	for i, j := range jobs {
		ids[i], attempts[i] = j.ID, int32(j.Attempts)
	}
	rows, err := s.pool.Query(ctx, `
		WITH j AS (
			UPDATE jobs SET
				state       = 'completed',
				last_error  = NULL,
				lease_until = NULL,
				finished_at = now()
			FROM unnest($1::uuid[], $2::int[]) AS done (id, attempts)
			WHERE jobs.id = done.id AND jobs.attempts = done.attempts
			  AND jobs.worker = $3 AND jobs.state = 'running'
			RETURNING jobs.id, jobs.attempts, jobs.worker, jobs.started_at
		), a AS (
			INSERT INTO job_attempts (job_id, attempt, worker, started_at, finished_at, outcome)
			SELECT id, attempts, worker, started_at, now(), 'completed' FROM j
		)
		SELECT id::text FROM j`,
		ids, attempts, workerID,
	)
	if err != nil {
		return nil, err
	}
	applied, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err == nil {
		s.published(false)
	}
	return applied, err
}

// Retry puts the job back in the queue, to be claimed again after delay.
func (s *Store) Retry(ctx context.Context, job Job, workerID, reason string, delay time.Duration) (bool, error) {
	return s.finish(ctx, job, workerID, StatePending, &reason, delay)
}

// Fail ends the job for good: out of attempts, or not worth retrying.
func (s *Store) Fail(ctx context.Context, job Job, workerID, reason string) (bool, error) {
	return s.finish(ctx, job, workerID, StateFailed, &reason, 0)
}

func (s *Store) finish(ctx context.Context, job Job, workerID, state string, reason *string, delay time.Duration) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		WITH j AS (
			UPDATE jobs SET
				state       = $3,
				last_error  = $4,
				lease_until = NULL,
				run_at      = CASE WHEN $3 = 'pending' THEN now() + make_interval(secs => $5) ELSE run_at END,
				finished_at = CASE WHEN $3 = 'pending' THEN NULL ELSE now() END
			WHERE id = $1 AND worker = $2 AND attempts = $6 AND state = 'running'
			RETURNING id, attempts, worker, started_at
		)
		INSERT INTO job_attempts (job_id, attempt, worker, started_at, finished_at, outcome, error)
		SELECT id, attempts, worker, started_at, now(),
		       CASE WHEN $4::text IS NULL THEN 'completed' ELSE 'failed' END, $4
		FROM j`,
		job.ID, workerID, state, reason, delay.Seconds(), job.Attempts,
	)
	if err == nil {
		s.published(false)
		if state == StatePending {
			s.hub.PublishAt(notify.Ready, time.Now().Add(delay))
		}
	}
	return tag.RowsAffected() == 1, err
}

// StepDone is what a handler returns when the job made progress without
// finishing: it recorded a step, or asked to sleep. It is not a failure; it
// travels as an error only so worker.Handler keeps one return value.
type StepDone struct {
	ID         string
	Result     json.RawMessage // nil for a sleep
	SleepUntil *time.Time
}

func (s *StepDone) Error() string {
	if s.SleepUntil != nil {
		return fmt.Sprintf("step %q: sleep until %s", s.ID, s.SleepUntil.Format(time.RFC3339))
	}
	return fmt.Sprintf("step %q done", s.ID)
}

// RecordStep ends an invocation that finished a step: the step is stored and
// the job goes back to the queue, due now or when the sleep ends. Fenced like
// finish, in one statement: a stale invocation records nothing
// (TestStaleInvocationRecordsNoStep). step_base moves to attempts, so the
// next step starts at attempt 1.
func (s *Store) RecordStep(ctx context.Context, job Job, workerID string, step StepDone) (bool, error) {
	var result any
	if step.SleepUntil == nil {
		result = string(step.Result)
	}
	tag, err := s.pool.Exec(ctx, `
		WITH j AS (
			UPDATE jobs SET
				state       = 'pending',
				last_error  = NULL,
				lease_until = NULL,
				run_at      = coalesce($5, now()),
				step_base   = attempts
			WHERE id = $1 AND worker = $2 AND attempts = $3 AND state = 'running'
			RETURNING id, attempts, worker, started_at
		), s AS (
			-- A step id already stored means the app reported it twice; the
			-- first result stands.
			INSERT INTO job_steps (job_id, step_id, result, completed_at)
			SELECT id, $4, $6::jsonb, coalesce($5, now()) FROM j
			ON CONFLICT (job_id, step_id) DO NOTHING
		)
		INSERT INTO job_attempts (job_id, attempt, worker, started_at, finished_at, outcome, step_id)
		SELECT id, attempts, worker, started_at, now(), 'step', $4 FROM j`,
		job.ID, workerID, job.Attempts, step.ID, step.SleepUntil, result,
	)
	if err == nil {
		s.published(step.SleepUntil == nil)
		if step.SleepUntil != nil {
			s.hub.PublishAt(notify.Ready, *step.SleepUntil)
		}
	}
	return tag.RowsAffected() == 1, err
}

// Step is a recorded step, as the dashboard shows it.
type Step struct {
	ID          string          `db:"step_id" json:"id"`
	Result      json.RawMessage `db:"result" json:"result"`
	CompletedAt time.Time       `db:"completed_at" json:"completed_at"`
	Sleep       bool            `db:"sleep" json:"sleep"`
}

// Steps lists a job's steps in the order they were recorded, sleeps that
// have not ended included.
func (s *Store) Steps(ctx context.Context, jobID string) ([]Step, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT step_id, result, completed_at, result IS NULL AS sleep FROM job_steps WHERE job_id::text = $1 ORDER BY created_at, step_id`, jobID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Step])
}

// DoneSteps returns the results of the steps that count as done now, by id:
// what the next request to the app carries.
func DoneSteps(ctx context.Context, db Querier, jobID string) (map[string]json.RawMessage, error) {
	rows, err := db.Query(ctx,
		`SELECT step_id, coalesce(result, 'null'::jsonb) FROM job_steps WHERE job_id = $1 AND completed_at <= now()`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var id string
		var result []byte
		if err := rows.Scan(&id, &result); err != nil {
			return nil, err
		}
		out[id] = result
	}
	return out, rows.Err()
}

// Heartbeat renews the lease of jobs this worker is running and returns the
// ids it still holds. An id missing from the answer was lost: reaped after the
// lease ran out, or cancelled. The worker should stop working on it.
func (s *Store) Heartbeat(ctx context.Context, workerID string, ids []string, lease time.Duration) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE jobs SET lease_until = now() + make_interval(secs => $3)
		WHERE worker = $1 AND state = 'running' AND id = ANY($2::uuid[])
		RETURNING id::text`,
		workerID, ids, lease.Seconds(),
	)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// LostReason is the error recorded for an attempt whose worker disappeared.
const LostReason = "worker lost: lease expired with no heartbeat"

// ReapExpired takes back running jobs whose lease ran out: their worker died,
// was killed or froze. Each one counts as a failed attempt and goes back to
// the queue right away (a dead worker says nothing about the app's health, so
// no backoff), or to failed if it has no attempts left. A job that keeps
// killing its worker (out of memory, say) stops after max_attempts.
//
// Every runner instance reaps; SKIP LOCKED keeps them from fighting over rows.
func (s *Store) ReapExpired(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		WITH expired AS (
			SELECT id FROM jobs
			WHERE state = 'running' AND lease_until < now()
			ORDER BY lease_until
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		), j AS (
			UPDATE jobs SET
				state       = CASE WHEN jobs.attempts - jobs.step_base < jobs.max_attempts THEN 'pending' ELSE 'failed' END,
				last_error  = $2,
				lease_until = NULL,
				run_at      = now(),
				finished_at = CASE WHEN jobs.attempts - jobs.step_base < jobs.max_attempts THEN NULL ELSE now() END
			FROM expired
			WHERE jobs.id = expired.id
			RETURNING jobs.id, jobs.attempts, jobs.worker, jobs.started_at
		)
		INSERT INTO job_attempts (job_id, attempt, worker, started_at, finished_at, outcome, error)
		SELECT id, attempts, coalesce(worker, '?'), coalesce(started_at, now()), now(), 'failed', $2
		FROM j
		RETURNING job_id::text`,
		limit, LostReason,
	)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if len(ids) > 0 {
		s.published(true)
	}
	return ids, err
}

// Cancel stops a job that has not finished. A pending job will never run; a
// running one is not interrupted (the HTTP call is already out), but its result
// is discarded and it will not be retried.
func (s *Store) Cancel(ctx context.Context, projectID, id string) (Job, error) {
	return s.transition(ctx, projectID, id, `
		UPDATE jobs SET state = 'cancelled', finished_at = now(), lease_until = NULL
		WHERE id = $1 AND project_id = $2 AND state IN ('pending', 'running')`)
}

// Requeue gives a failed or cancelled job one more attempt, right now. It is
// the way out of the dead letter: fix the cause, then requeue.
func (s *Store) Requeue(ctx context.Context, projectID, id string) (Job, error) {
	return s.transition(ctx, projectID, id, `
		UPDATE jobs SET state = 'pending', run_at = now(), finished_at = NULL,
		                max_attempts = greatest(max_attempts, attempts - step_base + 1)
		WHERE id = $1 AND project_id = $2 AND state IN ('failed', 'cancelled')`)
}

// transition runs a guarded UPDATE. When it matches nothing, a second read
// tells "no such job" (404) from "wrong state" (409) apart.
func (s *Store) transition(ctx context.Context, projectID, id, update string) (Job, error) {
	var uuid pgtype.UUID
	if err := uuid.Scan(id); err != nil {
		return Job{}, ErrNotFound
	}
	rows, err := s.pool.Query(ctx, update+` RETURNING `+columns, uuid, projectID)
	if err != nil {
		return Job{}, err
	}
	job, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Job])
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.Get(ctx, projectID, id); err != nil {
			return Job{}, err
		}
		return Job{}, ErrConflict
	}
	if err == nil {
		s.published(job.State == StatePending)
	}
	return job, err
}

type Attempt struct {
	Attempt    int       `db:"attempt" json:"attempt"`
	Worker     string    `db:"worker" json:"worker"`
	StartedAt  time.Time `db:"started_at" json:"started_at"`
	FinishedAt time.Time `db:"finished_at" json:"finished_at"`
	Outcome    string    `db:"outcome" json:"outcome"`
	Error      *string   `db:"error" json:"error"`
	StepID     *string   `db:"step_id" json:"step_id"`
}

func (s *Store) Attempts(ctx context.Context, jobID string) ([]Attempt, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT attempt, worker, started_at, finished_at, outcome, error, step_id
		FROM job_attempts WHERE job_id = $1 ORDER BY attempt`, jobID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Attempt])
}
