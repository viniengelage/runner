// Package schedule keeps recurring jobs: a schedule says "enqueue this job on
// this cron", and the Scheduler turns due schedules into jobs.
package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/robfig/cron/v3"
)

type Schedule struct {
	ID           string          `db:"id" json:"id"`
	ProjectID    string          `db:"project_id" json:"project_id"`
	Key          string          `db:"key" json:"key"`
	Queue        string          `db:"queue" json:"queue"`
	Cron         string          `db:"cron" json:"cron"`
	Timezone     string          `db:"timezone" json:"timezone"`
	Payload      json.RawMessage `db:"payload" json:"payload"`
	MaxAttempts  *int            `db:"max_attempts" json:"max_attempts"`
	RetryDelayMS *int            `db:"retry_delay_ms" json:"retry_delay_ms"`
	TimeoutMS    *int            `db:"timeout_ms" json:"timeout_ms"`
	NextRunAt    time.Time       `db:"next_run_at" json:"next_run_at"`
	LastRunAt    *time.Time      `db:"last_run_at" json:"last_run_at"`
	CreatedAt    time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt    time.Time       `db:"updated_at" json:"updated_at"`
}

// Spec is what a client declares for a key.
type Spec struct {
	Queue        string          `json:"queue"`
	Cron         string          `json:"cron"`
	Timezone     string          `json:"timezone"`
	Payload      json.RawMessage `json:"payload"`
	MaxAttempts  *int            `json:"max_attempts"`
	RetryDelayMS *int            `json:"retry_delay_ms"`
	TimeoutMS    *int            `json:"timeout_ms"`
}

var (
	ErrNotFound = errors.New("schedule not found")
	keyPattern  = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,255}$`)
	// Standard 5 fields (minute hour day month weekday), plus @hourly,
	// @daily... No seconds: the scheduler ticks once a second, but a job per
	// second belongs in a loop, not in a cron.
	parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
)

const columns = `id, project_id, key, queue, cron, timezone, payload, max_attempts, retry_delay_ms, timeout_ms, next_run_at, last_run_at, created_at, updated_at`

const qualified = `s.id, s.project_id, s.key, s.queue, s.cron, s.timezone, s.payload, s.max_attempts, s.retry_delay_ms, s.timeout_ms, s.next_run_at, s.last_run_at, s.created_at, s.updated_at`

// Next is the first time after `after` that the expression fires, in tz.
// Daylight saving changes are handled by the cron library: "0 8 * * *" means
// 8:00 on the local clock, whatever the UTC offset is that day.
func Next(expr, tz string, after time.Time) (time.Time, error) {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.Time{}, fmt.Errorf("timezone %q: %w", tz, err)
	}
	sched, err := parser.Parse(expr)
	if err != nil {
		return time.Time{}, fmt.Errorf("cron %q: %w", expr, err)
	}
	next := sched.Next(after.In(loc))
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("cron %q never fires", expr)
	}
	return next, nil
}

func ValidKey(key string) bool { return keyPattern.MatchString(key) }

type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Upsert creates or replaces the schedule for key. Clients call it repeatedly
// with the same spec (a periodic sync), so an unchanged cron and timezone keep
// next_run_at: recomputing it from "now" could skip a run due this very second.
func (s *Store) Upsert(ctx context.Context, projectID, key string, spec Spec) (Schedule, bool, error) {
	if spec.Timezone == "" {
		spec.Timezone = "UTC"
	}
	if len(spec.Payload) == 0 {
		spec.Payload = json.RawMessage("{}")
	}
	next, err := Next(spec.Cron, spec.Timezone, time.Now())
	if err != nil {
		return Schedule{}, false, err
	}

	// xmax = 0 only for a freshly inserted row: the usual Postgres trick to
	// tell an insert from an update in an upsert.
	rows, err := s.pool.Query(ctx, `
		INSERT INTO schedules AS s (project_id, key, queue, cron, timezone, payload, max_attempts, retry_delay_ms, timeout_ms, next_run_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (project_id, key) DO UPDATE SET
			queue          = EXCLUDED.queue,
			payload        = EXCLUDED.payload,
			max_attempts   = EXCLUDED.max_attempts,
			retry_delay_ms = EXCLUDED.retry_delay_ms,
			timeout_ms     = EXCLUDED.timeout_ms,
			cron           = EXCLUDED.cron,
			timezone       = EXCLUDED.timezone,
			next_run_at    = CASE WHEN s.cron = EXCLUDED.cron AND s.timezone = EXCLUDED.timezone
			                      THEN s.next_run_at ELSE EXCLUDED.next_run_at END,
			updated_at     = now()
		RETURNING `+columns+`, (xmax = 0) AS created`,
		projectID, key, spec.Queue, spec.Cron, spec.Timezone, spec.Payload,
		spec.MaxAttempts, spec.RetryDelayMS, spec.TimeoutMS, next,
	)
	if err != nil {
		return Schedule{}, false, err
	}
	type withCreated struct {
		Schedule
		Created bool `db:"created"`
	}
	row, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[withCreated])
	return row.Schedule, row.Created, err
}

func (s *Store) Get(ctx context.Context, projectID, key string) (Schedule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columns+` FROM schedules WHERE project_id = $1 AND key = $2`, projectID, key)
	if err != nil {
		return Schedule{}, err
	}
	sc, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Schedule])
	if errors.Is(err, pgx.ErrNoRows) {
		return Schedule{}, ErrNotFound
	}
	return sc, err
}

func (s *Store) List(ctx context.Context, projectID string) ([]Schedule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columns+` FROM schedules WHERE project_id = $1 ORDER BY key`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Schedule])
}

// Delete removes a schedule. Jobs it already enqueued stay.
func (s *Store) Delete(ctx context.Context, projectID, key string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM schedules WHERE project_id = $1 AND key = $2`, projectID, key)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Fired is a schedule with its project and the outcome of its latest job, for
// the dashboard.
type Fired struct {
	Schedule
	ProjectSlug string     `db:"project_slug" json:"project_slug"`
	LastState   *string    `db:"last_state" json:"last_state"`
	LastJobID   *string    `db:"last_job_id" json:"last_job_id"`
	LastAt      *time.Time `db:"last_at" json:"last_at"`
}

// Fired returns one schedule of any project by id, for the dashboard.
func (s *Store) Fired(ctx context.Context, id string) (Fired, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+qualified+`, p.slug AS project_slug,
		       last.state AS last_state, last.id::text AS last_job_id, last.created_at AS last_at
		FROM schedules s
		JOIN projects p ON p.id = s.project_id
		LEFT JOIN LATERAL (
			SELECT id, state, created_at FROM jobs
			WHERE schedule_id = s.id ORDER BY id DESC LIMIT 1
		) last ON true
		WHERE s.id::text = $1`, id)
	if err != nil {
		return Fired{}, err
	}
	f, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Fired])
	if errors.Is(err, pgx.ErrNoRows) {
		return Fired{}, ErrNotFound
	}
	return f, err
}

// Upcoming returns the next n fire times, starting with the stored next run.
func (f Fired) Upcoming(n int) []time.Time {
	out := []time.Time{f.NextRunAt}
	for len(out) < n {
		t, err := Next(f.Cron, f.Timezone, out[len(out)-1])
		if err != nil {
			break
		}
		out = append(out, t)
	}
	return out
}

// ListAll lists the schedules of every project, soonest first.
func (s *Store) ListAll(ctx context.Context) ([]Fired, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+qualified+`, p.slug AS project_slug,
		       last.state AS last_state, last.id::text AS last_job_id, last.created_at AS last_at
		FROM schedules s
		JOIN projects p ON p.id = s.project_id
		LEFT JOIN LATERAL (
			SELECT id, state, created_at FROM jobs
			WHERE schedule_id = s.id ORDER BY id DESC LIMIT 1
		) last ON true
		ORDER BY s.next_run_at, s.key`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Fired])
}
