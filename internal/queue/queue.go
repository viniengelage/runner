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
	ID         string          `db:"id" json:"id"`
	ProjectID  string          `db:"project_id" json:"project_id"`
	Queue      string          `db:"queue" json:"queue"`
	Payload    json.RawMessage `db:"payload" json:"payload"`
	State      string          `db:"state" json:"state"`
	Attempts   int             `db:"attempts" json:"attempts"`
	LastError  *string         `db:"last_error" json:"last_error"`
	Worker     *string         `db:"worker" json:"worker"`
	RunAt      time.Time       `db:"run_at" json:"run_at"`
	CreatedAt  time.Time       `db:"created_at" json:"created_at"`
	StartedAt  *time.Time      `db:"started_at" json:"started_at"`
	FinishedAt *time.Time      `db:"finished_at" json:"finished_at"`
}

const (
	StatePending   = "pending"
	StateRunning   = "running"
	StateCompleted = "completed"
	StateFailed    = "failed"
)

var ErrNotFound = errors.New("job not found")

const columns = `id, project_id, queue, payload, state, attempts, last_error, worker, run_at, created_at, started_at, finished_at`

const claimedColumns = `j.id, j.project_id, j.queue, j.payload, j.state, j.attempts, j.last_error, j.worker, j.run_at, j.created_at, j.started_at, j.finished_at`

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) Enqueue(ctx context.Context, projectID, queue string, payload json.RawMessage) (Job, error) {
	rows, err := s.pool.Query(ctx,
		`INSERT INTO jobs (project_id, queue, payload) VALUES ($1, $2, $3) RETURNING `+columns,
		projectID, queue, payload,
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

// Complete and Fail only touch a job still running under the same worker. It
// is always true in this phase; phase 4 (leases) makes it possible for another
// worker to take over a job, and then this guard matters.
func (s *Store) Complete(ctx context.Context, id, workerID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE jobs SET state = 'completed', finished_at = now()
		WHERE id = $1 AND worker = $2 AND state = 'running'`,
		id, workerID,
	)
	return err
}

func (s *Store) Fail(ctx context.Context, id, workerID, reason string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE jobs SET state = 'failed', finished_at = now(), last_error = $3
		WHERE id = $1 AND worker = $2 AND state = 'running'`,
		id, workerID, reason,
	)
	return err
}
