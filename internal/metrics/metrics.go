// Package metrics exposes the runner in the Prometheus text format, written
// by hand: the format is a few lines of text, not worth a dependency.
//
// Two kinds of numbers: what this process did (counters and a histogram that
// Prometheus sums across instances), and what the queue looks like right now
// (gauges read from Postgres at scrape time, the same for every instance).
package metrics

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Outcomes of one attempt, as the worker recorded it.
const (
	Completed = "completed"
	Retried   = "retried"
	Failed    = "failed"
	Discarded = "discarded" // lease lost or cancelled meanwhile
	Step      = "step"      // recorded a step; the job continues
)

var buckets = []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300}

// claimBuckets are finer than buckets: a claim is one or a few round trips
// to Postgres, so it lives between a fraction of a millisecond and a few.
var claimBuckets = []float64{0.0005, 0.001, 0.002, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 1}

type Jobs struct {
	mu        sync.Mutex
	runs      map[[2]string]uint64 // queue, outcome
	durations map[string]*histogram
	claims    *histogram
	claimed   uint64
}

type histogram struct {
	counts []uint64 // per bucket, not cumulative; the last one is +Inf
	sum    float64
	n      uint64
}

func New() *Jobs {
	return &Jobs{
		runs:      map[[2]string]uint64{},
		durations: map[string]*histogram{},
		claims:    &histogram{counts: make([]uint64, len(claimBuckets)+1)},
	}
}

// ObserveClaim records one call to the claim, and how many jobs it returned.
// Jobs per claim (claimed / claims) is the number that says whether the
// round trip is being wasted. Safe on a nil *Jobs.
func (m *Jobs) ObserveClaim(took time.Duration, jobs int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claims.observe(claimBuckets, took.Seconds())
	m.claimed += uint64(jobs)
}

func (h *histogram) observe(bounds []float64, s float64) {
	i, _ := slices.BinarySearch(bounds, s)
	h.counts[i]++
	h.sum += s
	h.n++
}

func (h *histogram) write(w io.Writer, name, labels string, bounds []float64) {
	sep := ""
	if labels != "" {
		sep = ","
	}
	var cum uint64
	for i, le := range bounds {
		cum += h.counts[i]
		fmt.Fprintf(w, "%s_bucket{%s%sle=\"%g\"} %d\n", name, labels, sep, le, cum)
	}
	fmt.Fprintf(w, "%s_bucket{%s%sle=\"+Inf\"} %d\n", name, labels, sep, h.n)
	if labels != "" {
		labels = "{" + labels + "}"
	}
	fmt.Fprintf(w, "%s_sum%s %g\n", name, labels, h.sum)
	fmt.Fprintf(w, "%s_count%s %d\n", name, labels, h.n)
}

// Observe records one finished attempt. Safe on a nil *Jobs.
func (m *Jobs) Observe(queue, outcome string, took time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[[2]string{queue, outcome}]++
	h := m.durations[queue]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(buckets)+1)}
		m.durations[queue] = h
	}
	h.observe(buckets, took.Seconds())
}

// Gauge is a point-in-time value of this process, read at scrape time.
type Gauge struct {
	Name, Help string
	Value      func() float64
	// Labels are constant for the process, like the version in build_info.
	Labels map[string]string
}

// Write renders everything. Queue gauges come from the database; if it does
// not answer, the process metrics are still written and the error returned.
func Write(ctx context.Context, w io.Writer, m *Jobs, pool *pgxpool.Pool, gauges ...Gauge) error {
	if m != nil {
		m.mu.Lock()
		header(w, "runner_job_attempts_total", "counter", "Attempts finished by this instance, by queue and outcome.")
		for _, k := range slices.SortedFunc(maps.Keys(m.runs), func(a, b [2]string) int { return strings.Compare(a[0]+a[1], b[0]+b[1]) }) {
			fmt.Fprintf(w, "runner_job_attempts_total{queue=%s,outcome=%s} %d\n", quote(k[0]), quote(k[1]), m.runs[k])
		}
		header(w, "runner_job_duration_seconds", "histogram", "How long attempts took, from claim to result.")
		for _, q := range slices.Sorted(maps.Keys(m.durations)) {
			m.durations[q].write(w, "runner_job_duration_seconds", "queue="+quote(q), buckets)
		}
		header(w, "runner_claim_duration_seconds", "histogram", "How long each claim took, including the ones that found nothing.")
		m.claims.write(w, "runner_claim_duration_seconds", "", claimBuckets)
		header(w, "runner_claimed_jobs_total", "counter", "Jobs taken by this instance's claims. Divided by runner_claim_duration_seconds_count, the jobs per claim.")
		fmt.Fprintf(w, "runner_claimed_jobs_total %d\n", m.claimed)
		m.mu.Unlock()
	}
	for _, g := range gauges {
		header(w, g.Name, "gauge", g.Help)
		var labels []string
		for _, k := range slices.Sorted(maps.Keys(g.Labels)) {
			labels = append(labels, k+"="+quote(g.Labels[k]))
		}
		if len(labels) > 0 {
			fmt.Fprintf(w, "%s{%s} %g\n", g.Name, strings.Join(labels, ","), g.Value())
		} else {
			fmt.Fprintf(w, "%s %g\n", g.Name, g.Value())
		}
	}
	if pool == nil {
		return nil
	}
	return writeQueue(ctx, w, pool)
}

// writeQueue reads only what partial indexes cover (pending, running,
// failed), so a scrape stays cheap however many finished jobs the table holds.
func writeQueue(ctx context.Context, w io.Writer, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, `
		SELECT p.slug, j.queue, j.state,
		       count(*) FILTER (WHERE j.state <> 'pending' OR j.run_at <= now()),
		       count(*) FILTER (WHERE j.state = 'pending' AND j.run_at > now()),
		       coalesce(extract(epoch FROM now() - min(j.run_at) FILTER (WHERE j.state = 'pending' AND j.run_at <= now())), 0)
		FROM jobs j JOIN projects p ON p.id = j.project_id
		WHERE j.state IN ('pending', 'running', 'failed')
		GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type key struct{ project, queue string }
	var jobs, delayed, oldest []string
	for rows.Next() {
		var k key
		var state string
		var now, later int64
		var age float64
		if err := rows.Scan(&k.project, &k.queue, &state, &now, &later, &age); err != nil {
			return err
		}
		labels := fmt.Sprintf("project=%s,queue=%s", quote(k.project), quote(k.queue))
		jobs = append(jobs, fmt.Sprintf("runner_jobs{%s,state=%s} %d", labels, quote(state), now))
		if state == "pending" {
			delayed = append(delayed, fmt.Sprintf("runner_jobs_scheduled{%s} %d", labels, later))
			oldest = append(oldest, fmt.Sprintf("runner_queue_oldest_ready_seconds{%s} %g", labels, age))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	header(w, "runner_jobs", "gauge", "Jobs ready to run (pending), running, and failed for good (waiting for someone to look).")
	lines(w, jobs)
	header(w, "runner_jobs_scheduled", "gauge", "Pending jobs that are not due yet: delayed, or waiting for a retry backoff.")
	lines(w, delayed)
	header(w, "runner_queue_oldest_ready_seconds", "gauge", "How long the oldest ready job has waited. Grows when workers cannot keep up.")
	lines(w, oldest)
	return nil
}

func header(w io.Writer, name, kind, help string) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
}

func lines(w io.Writer, ls []string) {
	for _, l := range ls {
		fmt.Fprintln(w, l)
	}
}

// quote escapes a label value as the text format wants: backslash, quote and newline.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}
