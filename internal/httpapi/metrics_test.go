package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/metrics"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

func TestMetrics(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	store := queue.NewStore(pool)
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	for range 2 {
		store.Enqueue(ctx, p.ID, "emails", json.RawMessage(`{}`), queue.Options{})
	}
	later := time.Now().Add(time.Hour)
	store.Enqueue(ctx, p.ID, "emails", json.RawMessage(`{}`), queue.Options{RunAt: &later})

	m := metrics.New()
	m.Observe("emails", metrics.Completed, 300*time.Millisecond)
	m.Observe("emails", metrics.Failed, 2*time.Second)
	m.ObserveClaim(1500*time.Microsecond, 5)
	m.ObserveClaim(300*time.Microsecond, 0)
	srv := httptest.NewServer(NewHandler(Deps{
		Pool: pool, Store: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Metrics: m, MetricsToken: "s3cret",
		Gauges: []metrics.Gauge{
			{Name: "runner_worker_capacity", Help: "x", Value: func() float64 { return 10 }},
			{Name: "runner_build_info", Help: "x", Value: func() float64 { return 1 }, Labels: map[string]string{"version": "v1.2.3"}},
		},
	}))
	defer srv.Close()

	if resp, _ := http.Get(srv.URL + "/metrics"); resp.StatusCode != 401 {
		t.Fatalf("without the token: %d, want 401", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/metrics", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	body := string(b)
	for _, want := range []string{
		`runner_job_attempts_total{queue="emails",outcome="completed"} 1`,
		`runner_job_attempts_total{queue="emails",outcome="failed"} 1`,
		`runner_job_duration_seconds_bucket{queue="emails",le="0.25"} 0`,
		`runner_job_duration_seconds_bucket{queue="emails",le="0.5"} 1`,
		`runner_job_duration_seconds_bucket{queue="emails",le="+Inf"} 2`,
		`runner_job_duration_seconds_count{queue="emails"} 2`,
		`runner_claim_duration_seconds_bucket{le="0.0005"} 1`,
		`runner_claim_duration_seconds_bucket{le="0.002"} 2`,
		`runner_claim_duration_seconds_bucket{le="+Inf"} 2`,
		`runner_claim_duration_seconds_count 2`,
		`runner_claimed_jobs_total 5`,
		`runner_worker_capacity 10`,
		`runner_build_info{version="v1.2.3"} 1`,
		`runner_jobs{project="app",queue="emails",state="pending"} 2`,
		`runner_jobs_scheduled{project="app",queue="emails"} 1`,
		`# TYPE runner_queue_oldest_ready_seconds gauge`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
}
