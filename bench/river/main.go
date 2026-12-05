// River driver for the benchmark: same scenarios and JSON output as
// bench/node/lib.mjs.
package main

import (
	"context"
	"encoding/json"
	"fmt"

	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

type Args struct {
	T int64 `json:"t,omitempty"` // enqueue time, unix ns
}

func (Args) Kind() string { return "bench" }

type sink struct {
	mu          sync.Mutex
	want, count int
	first, last time.Time
	lat         []float64
	done        chan struct{}
}

func newSink(want int) *sink { return &sink{want: want, done: make(chan struct{})} }

func (s *sink) hit(a Args) {
	t := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.count == 0 {
		s.first = t
	}
	s.count++
	s.last = t
	if a.T != 0 {
		s.lat = append(s.lat, float64(t.UnixNano()-a.T)/1e6)
	}
	if s.count == s.want {
		close(s.done)
	}
}

type Worker struct {
	river.WorkerDefaults[Args]
	target atomic.Pointer[sink]
}

func (w *Worker) Work(_ context.Context, j *river.Job[Args]) error {
	w.target.Load().hit(j.Args)
	return nil
}

func env(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

func pct(xs []float64, p float64) float64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	return s[min(len(s)-1, int(p/100*float64(len(s))))]
}

func main() {
	ctx := context.Background()
	scenario := os.Args[1]
	n, c, rate, dur := env("N", 10000), env("C", 10), env("RATE", 200), env("DURATION", 20)

	pool, err := pgxpool.New(ctx, os.Getenv("PG_URL"))
	must(err)
	driver := riverpgxv5.New(pool)
	m, err := rivermigrate.New(driver, nil)
	must(err)
	_, err = m.Migrate(ctx, rivermigrate.DirectionUp, nil)
	must(err)

	// The inserting client rate-limits its insert NOTIFYs by its own FetchCooldown.
	inserter, err := river.NewClient(driver, &river.Config{FetchCooldown: time.Millisecond})
	must(err)
	enqueue := func(a Args) error { _, err := inserter.Insert(ctx, a, nil); return err }

	w := &Worker{}
	start := func(s *sink) *river.Client[pgx.Tx] {
		w.target.Store(s)
		workers := river.NewWorkers()
		river.AddWorker(workers, w)
		// FetchCooldown caps throughput (River's docs); 1ms is its minimum
		// and closest to fetching again as soon as a slot frees up.
		cl, err := river.NewClient(driver, &river.Config{
			Queues:        map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: c}},
			Workers:       workers,
			FetchCooldown: time.Millisecond,
		})
		must(err)
		must(cl.Start(ctx))
		return cl
	}

	out := map[string]any{"tool": "river", "scenario": scenario, "n": n, "c": c}
	switch scenario {
	case "enqueue":
		t0 := time.Now()
		parallel(n, c, func() { must(enqueue(Args{})) })
		s := time.Since(t0).Seconds()
		out["seconds"], out["per_sec"] = s, float64(n)/s
	case "drain":
		parallel(n, c, func() { must(enqueue(Args{})) })
		sk := newSink(n)
		cl := start(sk)
		<-sk.done
		s := sk.last.Sub(sk.first).Seconds()
		out["seconds"], out["per_sec"] = s, float64(n-1)/s
		must(cl.Stop(ctx))
	case "latency":
		warm := newSink(50)
		cl := start(warm)
		for range 50 {
			must(enqueue(Args{T: time.Now().UnixNano()}))
		}
		<-warm.done
		total := rate * dur
		sk := newSink(total)
		w.target.Store(sk)
		gap := time.Second / time.Duration(rate)
		t0 := time.Now()
		for i := range total {
			time.Sleep(time.Until(t0.Add(time.Duration(i) * gap)))
			go func() { must(enqueue(Args{T: time.Now().UnixNano()})) }()
		}
		<-sk.done
		out["rate"], out["jobs"] = rate, total
		out["p50_ms"], out["p95_ms"], out["p99_ms"] = pct(sk.lat, 50), pct(sk.lat, 95), pct(sk.lat, 99)
		out["max_ms"] = slices.Max(sk.lat)
		must(cl.Stop(ctx))
	default:
		must(fmt.Errorf("unknown scenario %q", scenario))
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))

}

func parallel(n, c int, fn func()) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range c {
		wg.Go(func() {
			for next.Add(1) <= int64(n) {
				fn()
			}
		})
	}
	wg.Wait()
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
