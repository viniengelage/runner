package queue

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Job struct {
	ID           string          `db:"id" json:"id"`
	ProjectID    string          `db:"project_id" json:"project_id"`
	Queue        string          `db:"queue" json:"queue"`
	Payload      json.RawMessage `db:"payload" json:"payload"`
	State        string          `db:"state" json:"state"`
	Attempts     int             `db:"attempts" json:"attempts"`
	LastError    *string         `db:"last_error" json:"last_error"`
	Worker       *string         `db:"worker" json:"worker"`
	MaxAttempts  int             `db:"max_attempts" json:"max_attempts"`
	RetryDelayMS int             `db:"retry_delay_ms" json:"retry_delay_ms"`
	TimeoutMS    *int            `db:"timeout_ms" json:"timeout_ms"`
	RunAt        time.Time       `db:"run_at" json:"run_at"`
	CreatedAt    time.Time       `db:"created_at" json:"created_at"`
	StartedAt    *time.Time      `db:"started_at" json:"started_at"`
	FinishedAt   *time.Time      `db:"finished_at" json:"finished_at"`
}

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
}

const columns = `id, project_id, queue, payload, state, attempts, last_error, worker, max_attempts, retry_delay_ms, timeout_ms, run_at, created_at, started_at, finished_at`

// Same columns, qualified, for queries that join or alias jobs as j.
const claimedColumns = `j.id, j.project_id, j.queue, j.payload, j.state, j.attempts, j.last_error, j.worker, j.max_attempts, j.retry_delay_ms, j.timeout_ms, j.run_at, j.created_at, j.started_at, j.finished_at`

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) Enqueue(ctx context.Context, projectID, queue string, payload json.RawMessage, opts Options) (Job, error) {
	maxAttempts, retryDelay := DefaultMaxAttempts, DefaultRetryDelayMS
	if opts.MaxAttempts != nil {
		maxAttempts = *opts.MaxAttempts
	}
	if opts.RetryDelayMS != nil {
		retryDelay = *opts.RetryDelayMS
	}
	rows, err := s.pool.Query(ctx, `
		INSERT INTO jobs (project_id, queue, payload, max_attempts, retry_delay_ms, timeout_ms)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+columns,
		projectID, queue, payload, maxAttempts, retryDelay, opts.TimeoutMS,
	)
	if err != nil {
		return Job{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Job])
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
	return tag.RowsAffected(), err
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

// Claim atomically takes up to limit pending jobs and marks them running.
//
// FOR UPDATE locks the selected rows until the statement commits; SKIP LOCKED
// makes concurrent claimers pass over rows another claimer already holds
// instead of waiting for them. Together: every job goes to exactly one worker,
// and workers never block each other (docs/notes/fase-1.md).
func (s *Store) Claim(ctx context.Context, workerID string, limit int) ([]Job, error) {
	rows, err := s.pool.Query(ctx, `
		WITH next AS (
			SELECT id FROM jobs
			WHERE state = 'pending' AND run_at <= now()
			ORDER BY run_at, id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE jobs j
		SET state = 'running', attempts = j.attempts + 1, worker = $2, started_at = now()
		FROM next
		WHERE j.id = next.id
		RETURNING `+claimedColumns,
		limit, workerID,
	)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Job])
}

// Complete, Retry and Fail record the end of an attempt. They only touch a job
// still running under the same worker: if it was cancelled meanwhile (or, in
// phase 4, taken over by another worker), nothing changes and applied is false.
//
// Each one also writes the attempt to job_attempts in the same statement, so
// the job and its history can never disagree.
func (s *Store) Complete(ctx context.Context, id, workerID string) (applied bool, err error) {
	return s.finish(ctx, id, workerID, StateCompleted, nil, 0)
}

// Retry puts the job back in the queue, to be claimed again after delay.
func (s *Store) Retry(ctx context.Context, id, workerID, reason string, delay time.Duration) (bool, error) {
	return s.finish(ctx, id, workerID, StatePending, &reason, delay)
}

// Fail ends the job for good: out of attempts, or not worth retrying.
func (s *Store) Fail(ctx context.Context, id, workerID, reason string) (bool, error) {
	return s.finish(ctx, id, workerID, StateFailed, &reason, 0)
}

func (s *Store) finish(ctx context.Context, id, workerID, state string, reason *string, delay time.Duration) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		WITH j AS (
			UPDATE jobs SET
				state       = $3,
				last_error  = $4,
				run_at      = CASE WHEN $3 = 'pending' THEN now() + make_interval(secs => $5) ELSE run_at END,
				finished_at = CASE WHEN $3 = 'pending' THEN NULL ELSE now() END
			WHERE id = $1 AND worker = $2 AND state = 'running'
			RETURNING id, attempts, worker, started_at
		)
		INSERT INTO job_attempts (job_id, attempt, worker, started_at, finished_at, outcome, error)
		SELECT id, attempts, worker, started_at, now(),
		       CASE WHEN $4::text IS NULL THEN 'completed' ELSE 'failed' END, $4
		FROM j`,
		id, workerID, state, reason, delay.Seconds(),
	)
	return tag.RowsAffected() == 1, err
}

// Cancel stops a job that has not finished. A pending job will never run; a
// running one is not interrupted (the HTTP call is already out), but its result
// is discarded and it will not be retried.
func (s *Store) Cancel(ctx context.Context, projectID, id string) (Job, error) {
	return s.transition(ctx, projectID, id, `
		UPDATE jobs SET state = 'cancelled', finished_at = now()
		WHERE id = $1 AND project_id = $2 AND state IN ('pending', 'running')`)
}

// Requeue gives a failed or cancelled job one more attempt, right now. It is
// the way out of the dead letter: fix the cause, then requeue.
func (s *Store) Requeue(ctx context.Context, projectID, id string) (Job, error) {
	return s.transition(ctx, projectID, id, `
		UPDATE jobs SET state = 'pending', run_at = now(), finished_at = NULL,
		                max_attempts = greatest(max_attempts, attempts + 1)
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
	return job, err
}

type Attempt struct {
	Attempt    int       `db:"attempt" json:"attempt"`
	Worker     string    `db:"worker" json:"worker"`
	StartedAt  time.Time `db:"started_at" json:"started_at"`
	FinishedAt time.Time `db:"finished_at" json:"finished_at"`
	Outcome    string    `db:"outcome" json:"outcome"`
	Error      *string   `db:"error" json:"error"`
}

func (s *Store) Attempts(ctx context.Context, jobID string) ([]Attempt, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT attempt, worker, started_at, finished_at, outcome, error
		FROM job_attempts WHERE job_id = $1 ORDER BY attempt`, jobID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Attempt])
}
