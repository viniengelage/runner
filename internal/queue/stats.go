package queue

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Read models for the dashboard. They read across all projects.

type Overview struct {
	Now        time.Time      `json:"now"`
	Counts     map[string]int `json:"counts"`
	Window     WindowStats    `json:"window"`
	Throughput []Bucket       `json:"throughput"`
	Workers    []WorkerStat   `json:"workers"`
}

// WindowStats are the jobs that finished within the overview's window.
type WindowStats struct {
	Seconds   int `json:"seconds"`
	Completed int `json:"completed"`
	Failed    int `json:"failed"`
	// FirstTry is how many of the completed ones needed a single attempt.
	FirstTry int `json:"first_try"`
}

type Bucket struct {
	At        time.Time `json:"at"`
	Completed int       `json:"completed"`
	Failed    int       `json:"failed"`
}

type WorkerStat struct {
	Worker      string    `db:"worker" json:"worker"`
	Running     int       `db:"running" json:"running"`
	FinishedMin int       `db:"finished_min" json:"finished_last_minute"`
	LastSeen    time.Time `db:"last_seen" json:"last_seen"`
}

type JobRow struct {
	Job
	ProjectSlug string `db:"project_slug" json:"project_slug"`
}

type TimelineItem struct {
	ID         string     `db:"id" json:"id"`
	Worker     string     `db:"worker" json:"worker"`
	State      string     `db:"state" json:"state"`
	Queue      string     `db:"queue" json:"queue"`
	StartedAt  time.Time  `db:"started_at" json:"started_at"`
	FinishedAt *time.Time `db:"finished_at" json:"finished_at"`
}

const throughputBuckets = 60

// Overview counts jobs by state and splits the last window into 60 buckets of
// finished attempts (one second each for the default one-minute window).
func (s *Store) Overview(ctx context.Context, window time.Duration) (Overview, error) {
	o := Overview{Counts: map[string]int{StatePending: 0, StateRunning: 0, StateCompleted: 0, StateFailed: 0, StateCancelled: 0, "retrying": 0}}

	if err := s.pool.QueryRow(ctx, `SELECT now()`).Scan(&o.Now); err != nil {
		return o, err
	}

	// A pending job whose last call failed is waiting for a retry: counted
	// apart. A job between two steps also ran before, but did not fail, so it
	// is plain pending (recording a step clears last_error).
	rows, err := s.pool.Query(ctx, `
		SELECT CASE WHEN state = 'pending' AND last_error IS NOT NULL THEN 'retrying' ELSE state END, count(*)
		FROM jobs GROUP BY 1`)
	if err != nil {
		return o, err
	}
	var state string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&state, &n}, func() error {
		o.Counts[state] = n
		return nil
	})
	if err != nil {
		return o, err
	}

	// Buckets with no finished attempt don't come back from the query, so they
	// are filled with zeros here. date_bin aligns them to the same origin.
	step := window / throughputBuckets
	end := o.Now.Truncate(step)
	start := end.Add(-(throughputBuckets - 1) * step)
	o.Throughput = make([]Bucket, throughputBuckets)
	for i := range o.Throughput {
		o.Throughput[i].At = start.Add(time.Duration(i) * step)
	}
	rows, err = s.pool.Query(ctx, `
		SELECT date_bin(make_interval(secs => $2), finished_at, $1) AS t,
		       count(*) FILTER (WHERE outcome = 'completed'),
		       count(*) FILTER (WHERE outcome = 'failed')
		FROM job_attempts
		WHERE finished_at >= $1
		GROUP BY 1`, start, step.Seconds())
	if err != nil {
		return o, err
	}
	var t time.Time
	var completed, failed int
	_, err = pgx.ForEachRow(rows, []any{&t, &completed, &failed}, func() error {
		i := int(t.Sub(start) / step)
		if i >= 0 && i < len(o.Throughput) {
			o.Throughput[i].Completed, o.Throughput[i].Failed = completed, failed
		}
		return nil
	})
	if err != nil {
		return o, err
	}

	o.Window.Seconds = int(window.Seconds())
	err = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE state = 'completed'),
		       count(*) FILTER (WHERE state = 'failed'),
		       count(*) FILTER (WHERE state = 'completed' AND attempts - step_base = 1)
		FROM jobs
		WHERE finished_at > now() - make_interval(secs => $1)`, window.Seconds(),
	).Scan(&o.Window.Completed, &o.Window.Failed, &o.Window.FirstTry)
	if err != nil {
		return o, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT worker,
		       count(*) FILTER (WHERE state = 'running') AS running,
		       count(*) FILTER (WHERE finished_at > now() - interval '1 minute') AS finished_min,
		       max(coalesce(finished_at, started_at)) AS last_seen
		FROM jobs
		WHERE worker IS NOT NULL
		  AND (state = 'running' OR finished_at > now() - interval '5 minutes')
		GROUP BY worker
		ORDER BY worker`)
	if err != nil {
		return o, err
	}
	o.Workers, err = pgx.CollectRows(rows, pgx.RowToStructByName[WorkerStat])
	return o, err
}

func (s *Store) Recent(ctx context.Context, state string, limit int) ([]JobRow, error) {
	// ORDER BY id works as "newest first" because ids are UUID v7.
	rows, err := s.pool.Query(ctx, `
		SELECT `+qualifiedColumns+`, p.slug AS project_slug
		FROM jobs j JOIN projects p ON p.id = j.project_id
		WHERE $1 = '' OR j.state = $1
		ORDER BY j.id DESC
		LIMIT $2`, state, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[JobRow])
}

// JobFilter narrows List. Empty fields match everything.
type JobFilter struct {
	State string
	Queue string
	Limit int
}

// List returns one project's jobs, newest first.
func (s *Store) List(ctx context.Context, projectID string, f JobFilter) ([]Job, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+columns+`
		FROM jobs
		WHERE project_id = $1 AND ($2 = '' OR state = $2) AND ($3 = '' OR queue = $3)
		ORDER BY created_at DESC, id DESC
		LIMIT $4`, projectID, f.State, f.Queue, f.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Job])
}

// Failure is one kind of final failure: jobs of a queue that ended with the
// same error, so "300 failures" reads as "two causes".
type Failure struct {
	Queue   string    `db:"queue" json:"queue"`
	Error   string    `db:"error" json:"error"`
	Count   int       `db:"count" json:"count"`
	LastAt  time.Time `db:"last_at" json:"last_at"`
	LastJob string    `db:"last_job" json:"last_job_id"`
}

// Failures groups a project's final failures since `since` by queue and
// error. Errors are cut at 200 characters: past that, messages that differ
// only in an id still group together.
func (s *Store) Failures(ctx context.Context, projectID string, since time.Duration, limit int) ([]Failure, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT queue, left(coalesce(last_error, ''), 200) AS error, count(*)::int AS count,
		       max(finished_at) AS last_at, (array_agg(id::text ORDER BY finished_at DESC))[1] AS last_job
		FROM jobs
		WHERE project_id = $1 AND state = 'failed' AND finished_at > now() - make_interval(secs => $2)
		GROUP BY 1, 2
		ORDER BY count DESC, last_at DESC
		LIMIT $3`, projectID, since.Seconds(), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Failure])
}

func (s *Store) GetAny(ctx context.Context, id string) (JobRow, error) {
	var uuid pgtype.UUID
	if err := uuid.Scan(id); err != nil {
		return JobRow{}, ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+qualifiedColumns+`, p.slug AS project_slug
		FROM jobs j JOIN projects p ON p.id = j.project_id
		WHERE j.id = $1`, uuid)
	if err != nil {
		return JobRow{}, err
	}
	job, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[JobRow])
	if errors.Is(err, pgx.ErrNoRows) {
		return JobRow{}, ErrNotFound
	}
	return job, err
}

// Timeline returns the attempts that ran within the last window, plus the ones
// running now. It reads job_attempts so a failed attempt that went back to the
// queue for a retry still shows up.
func (s *Store) Timeline(ctx context.Context, window time.Duration) ([]TimelineItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.job_id AS id, a.worker, a.outcome AS state, j.queue, a.started_at, a.finished_at
		FROM job_attempts a JOIN jobs j ON j.id = a.job_id
		WHERE a.finished_at > now() - make_interval(secs => $1)
		UNION ALL
		SELECT id, worker, state, queue, started_at, NULL
		FROM jobs
		WHERE state = 'running'
		ORDER BY started_at
		LIMIT 3000`, window.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[TimelineItem])
}

// PurgeFinished deletes finished jobs, to start a demo from a clean slate.
func (s *Store) PurgeFinished(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM jobs WHERE state IN ('completed', 'failed', 'cancelled')`)
	return tag.RowsAffected(), err
}

// QueueStat is a queue of any project as the dashboard shows it.
type QueueStat struct {
	ProjectID   string `db:"project_id" json:"project_id"`
	ProjectSlug string `db:"project_slug" json:"project_slug"`
	Name        string `db:"name" json:"name"`
	Running     int    `db:"running" json:"running"`
	Pending     int    `db:"pending" json:"pending"`
	Retrying    int    `db:"retrying" json:"retrying"`
	FailedHour  int    `db:"failed_hour" json:"failed_last_hour"`
	Concurrency *int   `db:"concurrency" json:"concurrency"`
	// Set by the app (SDK); the dashboard shows them but edits only Concurrency.
	KeyConcurrency *int `db:"key_concurrency" json:"key_concurrency"`
	RateLimit      *int `db:"rate_limit" json:"rate_limit"`
	RatePeriodMS   *int `db:"rate_period_ms" json:"rate_period_ms"`
}

// QueueStats lists every queue that has a limit or a job that is unfinished
// or finished in the last hour. Older queues with neither drop off the list.
// An empty projectID means every project.
func (s *Store) QueueStats(ctx context.Context, projectID string) ([]QueueStat, error) {
	rows, err := s.pool.Query(ctx, `
		WITH live AS (
			SELECT project_id, queue AS name,
			       count(*) FILTER (WHERE state = 'running') AS running,
			       count(*) FILTER (WHERE state = 'pending' AND last_error IS NULL) AS pending,
			       count(*) FILTER (WHERE state = 'pending' AND last_error IS NOT NULL) AS retrying,
			       count(*) FILTER (WHERE state = 'failed' AND finished_at > now() - interval '1 hour') AS failed_hour
			FROM jobs
			WHERE (state IN ('pending', 'running') OR finished_at > now() - interval '1 hour')
			  AND ($1 = '' OR project_id::text = $1)
			GROUP BY 1, 2
		)
		SELECT p.id AS project_id, p.slug AS project_slug, coalesce(l.name, q.name) AS name,
		       coalesce(l.running, 0) AS running, coalesce(l.pending, 0) AS pending,
		       coalesce(l.retrying, 0) AS retrying, coalesce(l.failed_hour, 0) AS failed_hour,
		       q.concurrency, q.key_concurrency, q.rate_limit, q.rate_period_ms
		FROM live l
		FULL JOIN (SELECT * FROM queues WHERE $1 = '' OR project_id::text = $1) q ON q.project_id = l.project_id AND q.name = l.name
		JOIN projects p ON p.id = coalesce(l.project_id, q.project_id)
		ORDER BY p.slug, name`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[QueueStat])
}
