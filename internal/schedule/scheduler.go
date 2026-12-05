package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/viniengelage/runner/internal/queue"
)

// Scheduler turns due schedules into jobs. Every runner instance runs one;
// there is no leader. What keeps three instances from firing the 8:00 run
// three times:
//
//  1. FOR UPDATE SKIP LOCKED on the due row: one instance takes it, the
//     others skip it, and enqueueing the job and moving next_run_at commit
//     together. After the commit, the row is no longer due.
//  2. The job's idempotency key, schedule:<id>:<due unix time>. Even if (1)
//     failed somehow, a second job for the same due time cannot exist.
//
// TestSchedulerFiresOnce shows that either defense alone is enough, and that
// without both, three instances fire three jobs.
type Scheduler struct {
	pool *pgxpool.Pool
	// store, when set, announces fired jobs so workers take them at once.
	store    *queue.Store
	logger   *slog.Logger
	interval time.Duration
	now      func() time.Time

	// Lab switches for TestSchedulerFiresOnce: turn each defense off to see
	// what it protects against. Never set outside tests.
	labNoLock bool
	labNoKey  bool
	labDelay  time.Duration // pause between reading due rows and firing them
}

func NewScheduler(pool *pgxpool.Pool, logger *slog.Logger) *Scheduler {
	return &Scheduler{pool: pool, logger: logger, interval: time.Second, now: time.Now}
}

// WithStore makes fired jobs wake the workers instead of waiting for a poll.
func (s *Scheduler) WithStore(store *queue.Store) *Scheduler {
	s.store = store
	return s
}

func (s *Scheduler) Run(ctx context.Context) error {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		fired, err := s.Tick(ctx)
		if err != nil && ctx.Err() == nil {
			s.logger.Error("scheduler tick failed", "err", err)
		}
		if fired > 0 && s.store != nil {
			s.store.Enqueued()
		}
	}
}

// Tick fires every due schedule once and returns how many jobs it enqueued.
func (s *Scheduler) Tick(ctx context.Context) (int, error) {
	fired := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		lock := "FOR UPDATE SKIP LOCKED"
		if s.labNoLock {
			lock = ""
		}
		rows, err := tx.Query(ctx, `
			SELECT `+columns+` FROM schedules
			WHERE next_run_at <= now()
			ORDER BY next_run_at
			LIMIT 100 `+lock)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByName[Schedule])
		if err != nil {
			return err
		}

		if s.labDelay > 0 && len(list) > 0 {
			time.Sleep(s.labDelay)
		}

		for _, sc := range list {
			key := fmt.Sprintf("schedule:%s:%d", sc.ID, sc.NextRunAt.Unix())
			var idemKey *string
			if !s.labNoKey {
				idemKey = &key
			}
			_, created, err := queue.EnqueueWith(ctx, tx, sc.ProjectID, sc.Queue, sc.Payload, queue.Options{
				MaxAttempts:    sc.MaxAttempts,
				RetryDelayMS:   sc.RetryDelayMS,
				TimeoutMS:      sc.TimeoutMS,
				IdempotencyKey: idemKey,
				ScheduleID:     &sc.ID,
			})
			// ErrKeyReused: a job for this due time exists with an older payload
			// (the schedule changed right after firing). Already fired: move on.
			if err != nil && !errors.Is(err, queue.ErrKeyReused) {
				return fmt.Errorf("enqueue for schedule %s: %w", sc.Key, err)
			}
			if created {
				fired++
			}

			// Next run strictly after both the due time and now. "After now"
			// means runs missed while every instance was down are skipped, not
			// replayed in a burst: one job for the missed window, then back on
			// the clock. "After the due time" guards against an app clock
			// behind the database's, which would otherwise pick the same
			// due time again.
			base := s.now()
			if sc.NextRunAt.After(base) {
				base = sc.NextRunAt
			}
			next, err := Next(sc.Cron, sc.Timezone, base)
			if err != nil {
				// Validated on upsert, so this means bad data: park it for an
				// hour instead of failing the whole tick every second.
				s.logger.Error("schedule has an invalid cron, parked for 1h", "schedule", sc.Key, "err", err)
				next = base.Add(time.Hour)
			}
			if _, err := tx.Exec(ctx,
				`UPDATE schedules SET next_run_at = $2, last_run_at = now() WHERE id = $1`, sc.ID, next,
			); err != nil {
				return err
			}
			s.logger.Info("schedule fired", "project", sc.ProjectID, "schedule", sc.Key, "queue", sc.Queue, "due", sc.NextRunAt, "next", next, "new_job", created)
		}
		return nil
	})
	return fired, err
}
