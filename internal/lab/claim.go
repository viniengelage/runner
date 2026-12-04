// Package lab runs experiments that show why the runner is built the way it is.
// They run in a throwaway schema, never touching real jobs.
package lab

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/viniengelage/runner/internal/db"
)

type ClaimOptions struct {
	Jobs    int           `json:"jobs"`
	Workers int           `json:"workers"`
	Batch   int           `json:"batch"`
	Latency time.Duration `json:"-"`
}

// ClaimEvent is one claim call by one worker. Waiting on a locked row shows up
// as a long event.
type ClaimEvent struct {
	Worker     int     `json:"worker"`
	StartMs    float64 `json:"start_ms"`
	EndMs      float64 `json:"end_ms"`
	Count      int     `json:"count"`
	Duplicates int     `json:"duplicates"`
	Error      string  `json:"error,omitempty"`

	ids []string
}

type ClaimResult struct {
	Strategy   string       `json:"strategy"`
	Label      string       `json:"label"`
	TookMs     float64      `json:"took_ms"`
	Claims     int          `json:"claims"`
	Distinct   int          `json:"distinct"`
	Duplicates int          `json:"duplicates"`
	EmptyPolls int          `json:"empty_polls"`
	Errors     int          `json:"errors"`
	Events     []ClaimEvent `json:"events"`
}

type claimFn func(ctx context.Context, pool *pgxpool.Pool, worker string, o ClaimOptions) ([]string, error)

type strategy struct {
	key, label string
	claim      claimFn
}

var strategies = []strategy{
	{"naive", "SELECT, depois UPDATE", naive},
	{"for_update", "FOR UPDATE", lockingClaim("FOR UPDATE")},
	{"skip_locked", "FOR UPDATE SKIP LOCKED", lockingClaim("FOR UPDATE SKIP LOCKED")},
}

// naive reads, then writes, in two separate statements. Between them, another
// worker can read the same rows.
func naive(ctx context.Context, pool *pgxpool.Pool, worker string, o ClaimOptions) ([]string, error) {
	rows, _ := pool.Query(ctx,
		`SELECT id::text FROM jobs WHERE state = 'pending' ORDER BY run_at, id LIMIT $1`, o.Batch)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	time.Sleep(o.Latency)
	_, err = pool.Exec(ctx,
		`UPDATE jobs SET state = 'running', worker = $2 WHERE id = ANY($1::uuid[])`, ids, worker)
	return ids, err
}

func lockingClaim(lockClause string) claimFn {
	query := fmt.Sprintf(`
		WITH next AS (
			SELECT id FROM jobs WHERE state = 'pending'
			ORDER BY run_at, id LIMIT $1
			%s
		)
		UPDATE jobs j SET state = 'running', worker = $2
		FROM next WHERE j.id = next.id
		RETURNING j.id::text`, lockClause)

	return func(ctx context.Context, pool *pgxpool.Pool, worker string, o ClaimOptions) ([]string, error) {
		var ids []string
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			rows, _ := tx.Query(ctx, query, o.Batch, worker)
			var err error
			if ids, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
				return err
			}
			// Row locks are held until commit, so the latency happens while holding them.
			time.Sleep(o.Latency)
			return nil
		})
		return ids, err
	}
}

const maxEvents = 4000

// RunClaimExperiment drains the same queue once per strategy and reports what
// each worker did.
func RunClaimExperiment(ctx context.Context, databaseURL string, o ClaimOptions) ([]ClaimResult, error) {
	results := make([]ClaimResult, 0, len(strategies))
	for _, s := range strategies {
		r, err := runStrategy(ctx, databaseURL, s, o)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.key, err)
		}
		results = append(results, r)
	}
	return results, nil
}

func runStrategy(ctx context.Context, databaseURL string, s strategy, o ClaimOptions) (ClaimResult, error) {
	pool, cleanup, err := scratchSchema(ctx, databaseURL, o.Workers+2)
	if err != nil {
		return ClaimResult{}, err
	}
	defer cleanup()

	_, err = pool.Exec(ctx, `
		WITH p AS (INSERT INTO projects (slug, name) VALUES ('lab', 'lab') RETURNING id)
		INSERT INTO jobs (project_id, queue, payload)
		SELECT p.id, 'lab', '{}' FROM p, generate_series(1, $1)`, o.Jobs)
	if err != nil {
		return ClaimResult{}, fmt.Errorf("seed jobs: %w", err)
	}

	var (
		mu         sync.Mutex
		events     []ClaimEvent
		emptyPolls atomic.Int64
		errCount   atomic.Int64
		wg         sync.WaitGroup
	)
	start := time.Now()
	since := func() float64 { return float64(time.Since(start).Microseconds()) / 1000 }

	for w := range o.Workers {
		wg.Go(func() {
			worker := fmt.Sprintf("w%d", w)
			for ctx.Err() == nil {
				ev := ClaimEvent{Worker: w, StartMs: since()}
				ids, err := s.claim(ctx, pool, worker, o)
				ev.EndMs, ev.Count, ev.ids = since(), len(ids), ids

				if err != nil {
					errCount.Add(1)
					ev.Error = err.Error()
				} else if len(ids) == 0 {
					var pending int
					pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE state = 'pending'`).Scan(&pending)
					if pending == 0 {
						return
					}
					emptyPolls.Add(1)
				}
				mu.Lock()
				if len(events) < maxEvents {
					events = append(events, ev)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	r := ClaimResult{
		Strategy:   s.key,
		Label:      s.label,
		TookMs:     since(),
		EmptyPolls: int(emptyPolls.Load()),
		Errors:     int(errCount.Load()),
	}

	// In completion order, a job claimed again after someone already had it is a duplicate.
	sort.Slice(events, func(i, j int) bool { return events[i].EndMs < events[j].EndMs })
	seen := map[string]bool{}
	for i := range events {
		for _, id := range events[i].ids {
			r.Claims++
			if seen[id] {
				events[i].Duplicates++
				r.Duplicates++
			}
			seen[id] = true
		}
	}
	r.Distinct = len(seen)
	r.Events = events
	return r, nil
}

func scratchSchema(ctx context.Context, url string, maxConns int) (*pgxpool.Pool, func(), error) {
	schema := fmt.Sprintf("lab_%d", time.Now().UnixNano())
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	drop := func() {
		conn, err := pgx.Connect(context.Background(), url)
		if err != nil {
			return
		}
		defer conn.Close(context.Background())
		conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
	}

	if err := db.Migrate(ctx, url, schema, quiet); err != nil {
		drop()
		return nil, nil, err
	}
	// Enough connections for every worker at once: a worker waiting for a free
	// connection would look like lock contention and spoil the comparison.
	pool, err := db.Connect(ctx, url, schema, func(c *pgxpool.Config) { c.MaxConns = int32(maxConns) })
	if err != nil {
		drop()
		return nil, nil, err
	}
	return pool, func() { pool.Close(); drop() }, nil
}
