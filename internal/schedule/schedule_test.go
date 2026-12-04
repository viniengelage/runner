package schedule

import (
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestNext(t *testing.T) {
	cases := []struct {
		name, cron, tz string
		after, want    string
	}{
		// 9:00 in São Paulo (UTC-3): today's 8:00 has passed, so tomorrow 8:00 = 11:00 UTC.
		{"timezone", "0 8 * * *", "America/Sao_Paulo", "2026-12-04T12:00:00Z", "2026-12-05T11:00:00Z"},
		// New York springs forward on 2026-03-08: 8:00 local is 13:00 UTC the
		// day before and 12:00 UTC on the day. The local clock wins.
		{"dst before", "0 8 * * *", "America/New_York", "2026-03-06T14:00:00Z", "2026-03-07T13:00:00Z"},
		{"dst after", "0 8 * * *", "America/New_York", "2026-03-07T14:00:00Z", "2026-03-08T12:00:00Z"},
		{"weekdays", "0 9 * * 1-5", "UTC", "2026-12-04T10:00:00Z", "2026-12-07T09:00:00Z"}, // Fri → Mon
		{"descriptor", "@hourly", "UTC", "2026-12-04T10:15:00Z", "2026-12-04T11:00:00Z"},
		{"strictly after", "* * * * *", "UTC", "2026-12-04T10:15:00Z", "2026-12-04T10:16:00Z"},
	}
	for _, c := range cases {
		after, _ := time.Parse(time.RFC3339, c.after)
		got, err := Next(c.cron, c.tz, after)
		if err != nil || got.UTC().Format(time.RFC3339) != c.want {
			t.Errorf("%s: Next = %s (%v), want %s", c.name, got.UTC().Format(time.RFC3339), err, c.want)
		}
	}
	for _, bad := range [][2]string{{"0 8 * *", "UTC"}, {"0 25 * * *", "UTC"}, {"0 8 * * *", "Mars/Olympus"}, {"* * * * * *", "UTC"}} {
		if _, err := Next(bad[0], bad[1], time.Now()); err == nil {
			t.Errorf("Next(%q, %q) should fail", bad[0], bad[1])
		}
	}
}

func setup(t *testing.T) (*pgxpool.Pool, *Store, string) {
	pool := dbtest.NewSchema(t)
	p, _, err := projects.Create(t.Context(), pool, "app", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return pool, NewStore(pool), p.ID
}

func TestUpsertKeepsNextRunWhenCronIsUnchanged(t *testing.T) {
	pool, store, project := setup(t)
	ctx := t.Context()
	spec := Spec{Queue: "routines", Cron: "0 8 * * *", Timezone: "America/Sao_Paulo", Payload: json.RawMessage(`{"id":1}`)}

	first, created, err := store.Upsert(ctx, project, "routine:1", spec)
	if err != nil || !created {
		t.Fatalf("create: %v created=%v", err, created)
	}
	// Pretend it is due right now. A periodic sync (same spec) must not push
	// it to tomorrow before the scheduler fires it.
	pool.Exec(ctx, `UPDATE schedules SET next_run_at = now() - interval '1 second'`)
	spec.Payload = json.RawMessage(`{"id":1,"changed":true}`)
	again, created, err := store.Upsert(ctx, project, "routine:1", spec)
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("update: %v created=%v", err, created)
	}
	if !again.NextRunAt.Before(time.Now()) {
		t.Fatalf("next_run_at moved to %s on an unchanged cron", again.NextRunAt)
	}
	if string(again.Payload) != `{"id": 1, "changed": true}` {
		t.Fatalf("payload not updated: %s", again.Payload)
	}

	// A new cron is a new plan: next_run_at is recomputed.
	spec.Cron = "0 9 * * *"
	changed, _, _ := store.Upsert(ctx, project, "routine:1", spec)
	if !changed.NextRunAt.After(time.Now()) {
		t.Fatalf("next_run_at not recomputed after a cron change: %s", changed.NextRunAt)
	}
}

func TestTickFiresDueSchedules(t *testing.T) {
	pool, store, project := setup(t)
	ctx := t.Context()
	sc, _, _ := store.Upsert(ctx, project, "sweep", Spec{Queue: "sweeps", Cron: "* * * * *", MaxAttempts: ptr(1)})

	s := NewScheduler(pool, quiet)
	if n, _ := s.Tick(ctx); n != 0 {
		t.Fatalf("fired %d jobs before the schedule was due", n)
	}

	// Down for an hour: 60 runs were missed. One job, not a burst of 60.
	pool.Exec(ctx, `UPDATE schedules SET next_run_at = now() - interval '1 hour'`)
	if n, err := s.Tick(ctx); n != 1 || err != nil {
		t.Fatalf("fired %d (%v), want 1", n, err)
	}
	if n, _ := s.Tick(ctx); n != 0 {
		t.Fatalf("second tick fired %d, want 0", n)
	}

	var queue string
	var maxAttempts int
	var scheduleID *string
	pool.QueryRow(ctx, `SELECT queue, max_attempts, schedule_id FROM jobs`).Scan(&queue, &maxAttempts, &scheduleID)
	if queue != "sweeps" || maxAttempts != 1 || scheduleID == nil || *scheduleID != sc.ID {
		t.Fatalf("job: queue=%s max_attempts=%d schedule_id=%v", queue, maxAttempts, scheduleID)
	}
	got, _ := store.Get(ctx, project, "sweep")
	if !got.NextRunAt.After(time.Now()) || got.LastRunAt == nil {
		t.Fatalf("next_run_at=%s last_run_at=%v", got.NextRunAt, got.LastRunAt)
	}
}

// Three runner instances tick at the same moment, for the same due schedule.
// How many jobs come out?
func TestSchedulerFiresOnce(t *testing.T) {
	variants := []struct {
		name           string
		noLock, noKey  bool
		wantDuplicates bool
	}{
		{"naive: no lock, no key", true, true, true},
		{"row lock only", false, true, false},
		{"idempotency key only", true, false, false},
		{"both (production)", false, false, false},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			pool, store, project := setup(t)
			ctx := t.Context()
			store.Upsert(ctx, project, "daily-report", Spec{Queue: "reports", Cron: "0 8 * * *"})
			pool.Exec(ctx, `UPDATE schedules SET next_run_at = now() - interval '1 second'`)

			var wg sync.WaitGroup
			for range 3 {
				s := NewScheduler(pool, quiet)
				s.labNoLock, s.labNoKey, s.labDelay = v.noLock, v.noKey, 20*time.Millisecond
				wg.Go(func() {
					if _, err := s.Tick(ctx); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()

			var jobs int
			pool.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&jobs)
			t.Logf("3 instances → %d job(s) for the 8:00 run", jobs)
			if v.wantDuplicates && jobs <= 1 {
				t.Skip("the race did not show up this time")
			}
			if !v.wantDuplicates && jobs != 1 {
				t.Fatalf("%d jobs, want 1", jobs)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
