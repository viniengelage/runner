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
// never block each other (docs/notes/phase-1.md).
//
// Queues with any limit (queues.managed: concurrency, key_concurrency or
// rate_limit) go through a semaphore first:
//
//  1. Lock the managed queues' rows, FOR UPDATE SKIP LOCKED. Holding the lock
//     means no other claimer is taking jobs from that queue right now; a queue
//     someone else holds is skipped this round.
//  2. In a NEW statement, count what is running. Under READ COMMITTED every
//     statement takes a fresh snapshot, so this count sees every claim
//     committed before we got the lock. Counting inside the locking statement
//     would use the older snapshot and could miss them.
//  3. Take at most what the limits allow: concurrency - running, the rate
//     tokens left, and per key key_concurrency - running with that key.
//
// Unlimited queues skip all that and use the single-statement claim. When no
// queue has a limit at all, so does the whole claim: one statement, no
// transaction around it, one round trip instead of four.
func (s *Store) Claim(ctx context.Context, workerID string, limit int, lease time.Duration) ([]Job, error) {
	managed, err := s.anyManaged(ctx)
	if err != nil {
		return nil, err
	}
	if !managed {
		// Safe even when the answer is stale and a queue got a limit since:
		// claimInTurns leaves managed queues out on its own, so their jobs
		// only wait until the next check (TestNewLimitHoldsBeforeRecheck).
		claimed, err := claimInTurns(ctx, s.pool, limit, workerID, lease)
		if len(claimed) > 0 {
			s.hub.Publish(notify.Changed)
		}
		return claimed, err
	}

	var claimed []Job
	var nextToken time.Time
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// 1. Lock managed queues that have something due. The check for due
		// jobs is a scalar subquery on purpose: written as EXISTS, the planner
		// turns it into a join that reads every pending job first, so each
		// claim cost grew with the backlog even with no managed queue at all.
		rows, err := tx.Query(ctx, `
			SELECT q.project_id, q.name, q.concurrency, q.key_concurrency,
			       q.rate_limit, q.rate_period_ms, q.rate_tokens,
			       extract(epoch FROM now() - q.rate_refilled_at) * 1000 AS since_refill_ms
			FROM queues q
			WHERE q.managed
			  AND (SELECT true FROM jobs j
			       WHERE j.project_id = q.project_id AND j.queue = q.name
			         AND j.state = 'pending' AND j.run_at <= now()
			       LIMIT 1)
			ORDER BY q.updated_at
			FOR UPDATE OF q SKIP LOCKED`)
		if err != nil {
			return err
		}
		queues, err := pgx.CollectRows(rows, pgx.RowToStructByName[managedQueue])
		if err != nil {
			return err
		}

		for _, q := range queues {
			if len(claimed) >= limit {
				break
			}
			free := limit - len(claimed)
			// 2. Fresh snapshot: count what is running now.
			if q.Concurrency != nil {
				var running int
				if err := tx.QueryRow(ctx,
					`SELECT count(*) FROM jobs WHERE project_id = $1 AND queue = $2 AND state = 'running'`,
					q.ProjectID, q.Name,
				).Scan(&running); err != nil {
					return err
				}
				free = min(free, *q.Concurrency-running)
			}
			tokens := q.refill()
			if q.RateLimit != nil {
				free = min(free, int(tokens))
			}
			var jobs []Job
			if free > 0 {
				// 3. Take at most that many from this queue.
				jobs, err = claimFromQueue(ctx, tx, q, free, workerID, lease)
				if err != nil {
					return err
				}
				claimed = append(claimed, jobs...)
			}
			if q.RateLimit != nil {
				tokens -= float64(len(jobs))
				if _, err := tx.Exec(ctx,
					`UPDATE queues SET rate_tokens = $3, rate_refilled_at = now() WHERE project_id = $1 AND name = $2`,
					q.ProjectID, q.Name, tokens,
				); err != nil {
					return err
				}
				// Jobs may be left waiting only for the bucket: wake the
				// workers when the next token is in, not at the next poll.
				if tokens < 1 {
					at := time.Now().Add(q.untilToken(tokens))
					if nextToken.IsZero() || at.Before(nextToken) {
						nextToken = at
					}
				}
			}
		}

		if rest := limit - len(claimed); rest > 0 {
			// Everything else: queues with no limit, taken in turns. Managed
			// queues are left out even when we did not lock them; their jobs
			// wait for whoever holds that queue's lock, or for the next round.
			jobs, err := claimInTurns(ctx, tx, rest, workerID, lease)
			if err != nil {
				return err
			}
			claimed = append(claimed, jobs...)
		}
		return nil
	})
	if err == nil && !nextToken.IsZero() {
		s.hub.PublishAt(notify.Ready, nextToken)
	}
	if len(claimed) > 0 {
		s.hub.Publish(notify.Changed)
	}
	return claimed, err
}

// anyManaged says whether any queue has a limit, asking Postgres at most once
// per managedTTL. This instance's own ConfigureQueue resets it right away;
// another instance's change is seen at the next check.
func (s *Store) anyManaged(ctx context.Context) (bool, error) {
	s.managedMu.Lock()
	defer s.managedMu.Unlock()
	if !s.managedAt.IsZero() && time.Since(s.managedAt) < s.managedTTL {
		return s.managedAny, nil
	}
	var found bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM queues WHERE managed)`).Scan(&found); err != nil {
		return false, err
	}
	s.managedAny, s.managedAt = found, time.Now()
	return found, nil
}

func (s *Store) forgetManaged() {
	s.managedMu.Lock()
	s.managedAt = time.Time{}
	s.managedMu.Unlock()
}

type managedQueue struct {
	ProjectID      string   `db:"project_id"`
	Name           string   `db:"name"`
	Concurrency    *int     `db:"concurrency"`
	KeyConcurrency *int     `db:"key_concurrency"`
	RateLimit      *int     `db:"rate_limit"`
	RatePeriodMS   *int     `db:"rate_period_ms"`
	RateTokens     *float64 `db:"rate_tokens"`
	SinceRefillMS  *float64 `db:"since_refill_ms"`
}

// refill returns the tokens in the bucket now: what was left, plus what
// accrued since, capped at the limit (the burst). A fresh bucket is full.
func (q managedQueue) refill() float64 {
	if q.RateLimit == nil {
		return 0
	}
	limit := float64(*q.RateLimit)
	if q.RateTokens == nil || q.SinceRefillMS == nil {
		return limit
	}
	perMS := limit / float64(*q.RatePeriodMS)
	return min(limit, *q.RateTokens+max(0, *q.SinceRefillMS)*perMS)
}

// untilToken is how long until the bucket holds one whole token again.
func (q managedQueue) untilToken(tokens float64) time.Duration {
	perMS := float64(*q.RateLimit) / float64(*q.RatePeriodMS)
	return time.Duration((1-tokens)/perMS*float64(time.Millisecond)) + time.Millisecond
}

// claimFromQueue takes up to n due jobs of one locked queue. With a key limit
// it skips jobs whose key already has key_concurrency running: it ranks each
// key's waiting jobs (row_number) and keeps those whose rank plus the key's
// running count stays within the limit. Only the oldest 1000 waiting jobs are
// ranked, so a key with a huge backlog ahead of the others can delay them by
// a few rounds; it cannot block them, because its own jobs drain meanwhile.
func claimFromQueue(ctx context.Context, tx pgx.Tx, q managedQueue, n int, workerID string, lease time.Duration) ([]Job, error) {
	if q.KeyConcurrency == nil {
		return claimFrom(ctx, tx, `AND project_id = $4 AND queue = $5`, n, workerID, lease, q.ProjectID, q.Name)
	}
	rows, err := tx.Query(ctx, `
		WITH running AS (
			SELECT concurrency_key, count(*) AS n FROM jobs
			WHERE project_id = $1 AND queue = $2 AND state = 'running' AND concurrency_key IS NOT NULL
			GROUP BY 1
		), waiting AS (
			SELECT id, run_at, concurrency_key,
			       row_number() OVER (PARTITION BY concurrency_key ORDER BY run_at, id) AS rank
			FROM (SELECT id, run_at, concurrency_key FROM jobs
			      WHERE project_id = $1 AND queue = $2 AND state = 'pending' AND run_at <= now()
			      ORDER BY run_at, id LIMIT 1000) oldest
		)
		SELECT w.id::text FROM waiting w LEFT JOIN running r USING (concurrency_key)
		WHERE w.concurrency_key IS NULL OR w.rank + coalesce(r.n, 0) <= $3
		ORDER BY w.run_at, w.id
		LIMIT $4`, q.ProjectID, q.Name, *q.KeyConcurrency, n)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return claimFrom(ctx, tx, `AND id = ANY($4::uuid[])`, n, workerID, lease, ids)
}

// claimInTurns takes up to n due jobs from the unlimited queues, one queue at
// a time in turns: the oldest job of each queue, then the second oldest of
// each, and so on. In plain "oldest first" order, a queue that received
// 100 000 jobs makes a queue that received 5 wait for all of them; in turns,
// those 5 go out in the first round (TestQueuesTakeTurns, docs/notes/phase-7.md).
//
//   - pairs lists the (project, queue) pairs with pending jobs by skipping
//     through jobs_pending_queue_idx, one index descent per pair, instead of
//     reading every pending row.
//   - waiting ranks the oldest jobs of each pair, 4n per pair.
//   - next locks the best ranked, SKIP LOCKED. The 4n slack lets concurrent
//     claimers, who rank the same jobs, skip each other's and still fill up.
func claimInTurns(ctx context.Context, tx Querier, n int, workerID string, lease time.Duration) ([]Job, error) {
	rows, err := tx.Query(ctx, `
		WITH RECURSIVE pairs AS (
			(SELECT project_id, queue FROM jobs WHERE state = 'pending' ORDER BY project_id, queue LIMIT 1)
			UNION ALL
			SELECT n.project_id, n.queue FROM pairs p CROSS JOIN LATERAL (
				SELECT project_id, queue FROM jobs
				WHERE state = 'pending' AND (project_id, queue) > (p.project_id, p.queue)
				ORDER BY project_id, queue LIMIT 1) n
		), waiting AS (
			SELECT w.id, w.run_at, row_number() OVER (PARTITION BY p.project_id, p.queue ORDER BY w.run_at, w.id) AS turn
			FROM pairs p CROSS JOIN LATERAL (
				SELECT id, run_at FROM jobs
				WHERE project_id = p.project_id AND queue = p.queue AND state = 'pending' AND run_at <= now()
				ORDER BY run_at, id LIMIT $1 * 4) w
			WHERE NOT EXISTS (SELECT 1 FROM queues q WHERE q.project_id = p.project_id AND q.name = p.queue AND q.managed)
		), next AS (
			SELECT j.id FROM jobs j
			JOIN (SELECT id, turn, run_at FROM waiting ORDER BY turn, run_at, id LIMIT $1 * 4) w USING (id)
			WHERE j.state = 'pending'
			ORDER BY w.turn, w.run_at, w.id
			LIMIT $1
			FOR UPDATE OF j SKIP LOCKED
		)
		UPDATE jobs j
		SET state = 'running', attempts = j.attempts + 1, worker = $2, started_at = now(),
		    lease_until = now() + make_interval(secs => $3)
		FROM next
		WHERE j.id = next.id
		RETURNING `+qualifiedColumns,
		n, workerID, lease.Seconds(),
	)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Job])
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

// Queue is a queue's settings. A nil limit means none.
type Queue struct {
	Name           string    `db:"name" json:"name"`
	Concurrency    *int      `db:"concurrency" json:"concurrency"`
	KeyConcurrency *int      `db:"key_concurrency" json:"key_concurrency"`
	RateLimit      *int      `db:"rate_limit" json:"rate_limit"`
	RatePeriodMS   *int      `db:"rate_period_ms" json:"rate_period_ms"`
	UpdatedAt      time.Time `db:"updated_at" json:"updated_at"`
}

const queueColumns = `name, concurrency, key_concurrency, rate_limit, rate_period_ms, updated_at`

// Rate is a rate limit: at most Limit claims per PeriodMS.
type Rate struct {
	Limit    int `json:"limit"`
	PeriodMS int `json:"period_ms"`
}

// QueueChange changes some settings of a queue and keeps the others: a field
// whose Set is false is left alone, and Set with a nil value removes that
// limit. Apps and the dashboard can each own a different setting.
type QueueChange struct {
	Concurrency    Field[int]
	KeyConcurrency Field[int]
	Rate           Field[Rate]
}

type Field[T any] struct {
	Set   bool
	Value *T
}

// To sets a field to v, or removes the limit when v is nil.
func To[T any](v *T) Field[T] { return Field[T]{Set: true, Value: v} }

// ConfigureQueue applies change to the queue. The queue does not need to
// exist yet: jobs and settings both just name it.
func (s *Store) ConfigureQueue(ctx context.Context, projectID, name string, c QueueChange) (Queue, error) {
	var rateLimit, ratePeriod *int
	if c.Rate.Value != nil {
		rateLimit, ratePeriod = &c.Rate.Value.Limit, &c.Rate.Value.PeriodMS
	}
	rows, err := s.pool.Query(ctx, `
		INSERT INTO queues AS q (project_id, name, concurrency, key_concurrency, rate_limit, rate_period_ms)
		VALUES ($1, $2, $4, $6, $8, $9)
		ON CONFLICT (project_id, name) DO UPDATE SET
			concurrency     = CASE WHEN $3 THEN EXCLUDED.concurrency ELSE q.concurrency END,
			key_concurrency = CASE WHEN $5 THEN EXCLUDED.key_concurrency ELSE q.key_concurrency END,
			rate_limit      = CASE WHEN $7 THEN EXCLUDED.rate_limit ELSE q.rate_limit END,
			rate_period_ms  = CASE WHEN $7 THEN EXCLUDED.rate_period_ms ELSE q.rate_period_ms END,
			-- A changed rate starts with a full bucket.
			rate_tokens     = CASE WHEN $7 THEN NULL ELSE q.rate_tokens END,
			rate_refilled_at = CASE WHEN $7 THEN NULL ELSE q.rate_refilled_at END,
			updated_at      = now()
		RETURNING `+queueColumns,
		projectID, name,
		c.Concurrency.Set, c.Concurrency.Value,
		c.KeyConcurrency.Set, c.KeyConcurrency.Value,
		c.Rate.Set, rateLimit, ratePeriod,
	)
	if err != nil {
		return Queue{}, err
	}
	q, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Queue])
	if err == nil {
		s.forgetManaged()
		// A raised limit frees slots for jobs already waiting.
		s.published(true)
	}
	return q, err
}

// SetQueue sets only the concurrency limit (nil removes it).
func (s *Store) SetQueue(ctx context.Context, projectID, name string, concurrency *int) (Queue, error) {
	return s.ConfigureQueue(ctx, projectID, name, QueueChange{Concurrency: To(concurrency)})
}

func (s *Store) Queues(ctx context.Context, projectID string) ([]Queue, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+queueColumns+` FROM queues WHERE project_id = $1 ORDER BY name`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Queue])
}
