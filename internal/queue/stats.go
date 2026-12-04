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
	Throughput []Bucket       `json:"throughput"`
	Workers    []WorkerStat   `json:"workers"`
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

const throughputWindow = 60

func (s *Store) Overview(ctx context.Context) (Overview, error) {
	o := Overview{Counts: map[string]int{StatePending: 0, StateRunning: 0, StateCompleted: 0, StateFailed: 0, StateCancelled: 0, "retrying": 0}}

	if err := s.pool.QueryRow(ctx, `SELECT now()`).Scan(&o.Now); err != nil {
		return o, err
	}

	// A pending job that already ran is waiting for a retry: counted apart, so
	// "na fila" means jobs that never ran.
	rows, err := s.pool.Query(ctx, `
		SELECT CASE WHEN state = 'pending' AND attempts > 0 THEN 'retrying' ELSE state END, count(*)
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

	// One bucket per second for the last minute; seconds with no finished job
	// don't come back from the query, so they are filled with zeros here.
	end := o.Now.Truncate(time.Second)
	start := end.Add(-(throughputWindow - 1) * time.Second)
	o.Throughput = make([]Bucket, throughputWindow)
	for i := range o.Throughput {
		o.Throughput[i].At = start.Add(time.Duration(i) * time.Second)
	}
	rows, err = s.pool.Query(ctx, `
		SELECT date_trunc('second', finished_at) AS t,
		       count(*) FILTER (WHERE outcome = 'completed'),
		       count(*) FILTER (WHERE outcome = 'failed')
		FROM job_attempts
		WHERE finished_at >= $1
		GROUP BY 1`, start)
	if err != nil {
		return o, err
	}
	var t time.Time
	var completed, failed int
	_, err = pgx.ForEachRow(rows, []any{&t, &completed, &failed}, func() error {
		i := int(t.Sub(start) / time.Second)
		if i >= 0 && i < len(o.Throughput) {
			o.Throughput[i].Completed, o.Throughput[i].Failed = completed, failed
		}
		return nil
	})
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
