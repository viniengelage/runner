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
	o := Overview{Counts: map[string]int{StatePending: 0, StateRunning: 0, StateCompleted: 0, StateFailed: 0}}

	if err := s.pool.QueryRow(ctx, `SELECT now()`).Scan(&o.Now); err != nil {
		return o, err
	}

	rows, err := s.pool.Query(ctx, `SELECT state, count(*) FROM jobs GROUP BY state`)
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
		       count(*) FILTER (WHERE state = 'completed'),
		       count(*) FILTER (WHERE state = 'failed')
		FROM jobs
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
		SELECT j.id, j.project_id, j.queue, j.payload, j.state, j.attempts, j.last_error, j.worker,
		       j.run_at, j.created_at, j.started_at, j.finished_at, p.slug AS project_slug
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
		SELECT j.id, j.project_id, j.queue, j.payload, j.state, j.attempts, j.last_error, j.worker,
		       j.run_at, j.created_at, j.started_at, j.finished_at, p.slug AS project_slug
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

// Timeline returns jobs that ran (or are running) within the last window.
func (s *Store) Timeline(ctx context.Context, window time.Duration) ([]TimelineItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, worker, state, queue, started_at, finished_at
		FROM jobs
		WHERE worker IS NOT NULL AND started_at IS NOT NULL
		  AND (state = 'running' OR finished_at > now() - make_interval(secs => $1))
		ORDER BY started_at
		LIMIT 3000`, window.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[TimelineItem])
}

// PurgeFinished deletes completed and failed jobs, to start a demo from a clean slate.
func (s *Store) PurgeFinished(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM jobs WHERE state IN ('completed', 'failed')`)
	return tag.RowsAffected(), err
}
