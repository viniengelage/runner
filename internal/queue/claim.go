package queue

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/viniengelage/runner/internal/notify"
)

// Claim atomically takes up to limit pending jobs and marks them running,
// leased until now() + lease (the reaper takes them back after that unless a
// heartbeat renews it).
//
// FOR UPDATE locks the selected rows until the transaction commits; SKIP
// LOCKED makes concurrent claimers pass over rows another claimer already
// holds instead of waiting. Every job goes to exactly one worker, and workers
// never block each other (docs/notes/fase-1.md).
//
// Queues with a concurrency limit (table queues) go through a semaphore first:
//
//  1. Lock the limited queues' rows, FOR UPDATE SKIP LOCKED. Holding the lock
//     means no other claimer is taking jobs from that queue right now; a queue
//     someone else holds is skipped this round.
//  2. In a NEW statement, count what is running in each locked queue. Under
//     READ COMMITTED every statement takes a fresh snapshot, so this count
//     sees every claim committed before we got the lock. Counting inside the
//     locking statement would use the older snapshot and could miss them.
//  3. Take at most limit - running from each.
//
// Unlimited queues skip all that and use the single-statement claim.
func (s *Store) Claim(ctx context.Context, workerID string, limit int, lease time.Duration) ([]Job, error) {
	var claimed []Job
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// 1. Lock limited queues that have something due.
		rows, err := tx.Query(ctx, `
			SELECT q.project_id, q.name, q.concurrency
			FROM queues q
			WHERE q.concurrency IS NOT NULL
			  AND EXISTS (SELECT 1 FROM jobs j
			              WHERE j.project_id = q.project_id AND j.queue = q.name
			                AND j.state = 'pending' AND j.run_at <= now())
			ORDER BY q.updated_at
			FOR UPDATE OF q SKIP LOCKED`)
		if err != nil {
			return err
		}
		type limited struct {
			ProjectID   string `db:"project_id"`
			Name        string `db:"name"`
			Concurrency int    `db:"concurrency"`
		}
		queues, err := pgx.CollectRows(rows, pgx.RowToStructByName[limited])
		if err != nil {
			return err
		}

		for _, q := range queues {
			if len(claimed) >= limit {
				break
			}
			// 2. Fresh snapshot: count what is running now.
			var running int
			if err := tx.QueryRow(ctx,
				`SELECT count(*) FROM jobs WHERE project_id = $1 AND queue = $2 AND state = 'running'`,
				q.ProjectID, q.Name,
			).Scan(&running); err != nil {
				return err
			}
			free := min(q.Concurrency-running, limit-len(claimed))
			if free <= 0 {
				continue
			}
			// 3. Take at most that many from this queue.
			jobs, err := claimFrom(ctx, tx, `AND project_id = $4 AND queue = $5`, free, workerID, lease, q.ProjectID, q.Name)
			if err != nil {
				return err
			}
			claimed = append(claimed, jobs...)
		}

		if rest := limit - len(claimed); rest > 0 {
			// Everything else: queues with no limit. Limited queues are left out
			// even when we did not lock them; their jobs wait for whoever holds
			// that queue's lock, or for the next round.
			jobs, err := claimFrom(ctx, tx, `
				AND NOT EXISTS (SELECT 1 FROM queues q
				                WHERE q.project_id = jobs.project_id AND q.name = jobs.queue
				                  AND q.concurrency IS NOT NULL)`,
				rest, workerID, lease)
			if err != nil {
				return err
			}
			claimed = append(claimed, jobs...)
		}
		return nil
	})
	if len(claimed) > 0 {
		s.hub.Publish(notify.Changed)
	}
	return claimed, err
}

// claimFrom is the claim statement with an extra filter. $1..$3 are limit,
// worker and lease; the filter may use $4 onwards.
func claimFrom(ctx context.Context, tx pgx.Tx, filter string, limit int, workerID string, lease time.Duration, args ...any) ([]Job, error) {
	rows, err := tx.Query(ctx, `
		WITH next AS (
			SELECT id FROM jobs
			WHERE state = 'pending' AND run_at <= now() `+filter+`
			ORDER BY run_at, id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE jobs j
		SET state = 'running', attempts = j.attempts + 1, worker = $2, started_at = now(),
		    lease_until = now() + make_interval(secs => $3)
		FROM next
		WHERE j.id = next.id
		RETURNING `+qualifiedColumns,
		append([]any{limit, workerID, lease.Seconds()}, args...)...,
	)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Job])
}

// Queue is a queue's settings. Concurrency nil means unlimited.
type Queue struct {
	Name        string    `db:"name" json:"name"`
	Concurrency *int      `db:"concurrency" json:"concurrency"`
	UpdatedAt   time.Time `db:"updated_at" json:"updated_at"`
}

// SetQueue sets a queue's concurrency limit (nil removes it). The queue does
// not need to exist yet: jobs and settings both just name it.
func (s *Store) SetQueue(ctx context.Context, projectID, name string, concurrency *int) (Queue, error) {
	rows, err := s.pool.Query(ctx, `
		INSERT INTO queues (project_id, name, concurrency) VALUES ($1, $2, $3)
		ON CONFLICT (project_id, name) DO UPDATE SET concurrency = EXCLUDED.concurrency, updated_at = now()
		RETURNING name, concurrency, updated_at`,
		projectID, name, concurrency,
	)
	if err != nil {
		return Queue{}, err
	}
	q, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Queue])
	if err == nil {
		// A raised limit frees slots for jobs already waiting.
		s.published(true)
	}
	return q, err
}

func (s *Store) Queues(ctx context.Context, projectID string) ([]Queue, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT name, concurrency, updated_at FROM queues WHERE project_id = $1 ORDER BY name`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Queue])
}
