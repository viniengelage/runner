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
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/schedule"
)

func TestEnqueueIdempotencyOverHTTP(t *testing.T) {
	pool := dbtest.NewSchema(t)
	_, key, _ := projects.Create(t.Context(), pool, "app", "", "")
	srv := httptest.NewServer(NewHandler(Deps{
		Pool: pool, Store: queue.NewStore(pool), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	defer srv.Close()

	post := func(body string, header map[string]string) *http.Response {
		req, _ := http.NewRequest("POST", srv.URL+"/v1/jobs", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	cases := []struct {
		name   string
		body   string
		header map[string]string
		status int
		replay bool
	}{
		{"first", `{"queue":"emails","payload":{"to":"a"},"idempotency_key":"k1"}`, nil, 201, false},
		{"repeat in body", `{"queue":"emails","payload":{"to":"a"},"idempotency_key":"k1"}`, nil, 200, true},
		{"repeat in header", `{"queue":"emails","payload":{"to":"a"}}`, map[string]string{"Idempotency-Key": "k1"}, 200, true},
		{"reused with other payload", `{"queue":"emails","payload":{"to":"b"},"idempotency_key":"k1"}`, nil, 409, false},
		{"header and body differ", `{"payload":{},"idempotency_key":"k1"}`, map[string]string{"Idempotency-Key": "k2"}, 400, false},
		{"empty key", `{"payload":{},"idempotency_key":""}`, nil, 400, false},
	}
	for _, c := range cases {
		resp := post(c.body, c.header)
		if resp.StatusCode != c.status || (resp.Header.Get("Idempotent-Replayed") == "true") != c.replay {
			t.Errorf("%s: status %d replayed=%q, want %d replayed=%v",
				c.name, resp.StatusCode, resp.Header.Get("Idempotent-Replayed"), c.status, c.replay)
		}
	}
}

func newTestServer(t *testing.T) (*httptest.Server, string) {
	pool := dbtest.NewSchema(t)
	_, key, _ := projects.Create(t.Context(), pool, "app", "", "")
	srv := httptest.NewServer(NewHandler(Deps{
		Pool: pool, Store: queue.NewStore(pool), Schedules: schedule.NewStore(pool),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	t.Cleanup(srv.Close)
	return srv, key
}

func call(t *testing.T, srv *httptest.Server, key, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestDelayedJobs(t *testing.T) {
	srv, key := newTestServer(t)
	status, job := call(t, srv, key, "POST", "/v1/jobs", `{"payload":{},"delay_ms":60000}`)
	runAt, _ := time.Parse(time.RFC3339Nano, job["run_at"].(string))
	if status != 201 || time.Until(runAt) < 59*time.Second {
		t.Fatalf("delay_ms: status %d run_at %s", status, runAt)
	}
	for body, want := range map[string]int{
		`{"payload":{},"run_at":"2030-01-01T00:00:00Z"}`:              400, // more than a year away
		`{"payload":{},"run_at":"2020-01-01T00:00:00Z"}`:              201, // in the past: due now
		`{"payload":{},"delay_ms":1,"run_at":"2026-12-04T00:00:00Z"}`: 400,
		`{"payload":{},"delay_ms":-5}`:                                400,
	} {
		if status, _ := call(t, srv, key, "POST", "/v1/jobs", body); status != want {
			t.Errorf("%s: status %d, want %d", body, status, want)
		}
	}
}

func TestScheduleAPI(t *testing.T) {
	srv, key := newTestServer(t)
	spec := `{"queue":"routines","cron":"0 8 * * 1-5","timezone":"America/Sao_Paulo","payload":{"routine":1}}`

	if status, sc := call(t, srv, key, "PUT", "/v1/schedules/routine:1", spec); status != 201 || sc["next_run_at"] == nil {
		t.Fatalf("create: %d %v", status, sc)
	}
	if status, _ := call(t, srv, key, "PUT", "/v1/schedules/routine:1", spec); status != 200 {
		t.Fatalf("repeat: %d, want 200", status)
	}
	if status, sc := call(t, srv, key, "GET", "/v1/schedules/routine:1", ""); status != 200 || sc["cron"] != "0 8 * * 1-5" {
		t.Fatalf("get: %d %v", status, sc)
	}
	for body, code := range map[string]string{
		`{"cron":"every day"}`:                      "invalid_cron",
		`{"cron":"0 8 * * *","timezone":"Nowhere"}`: "invalid_cron",
		`{"payload":{}}`:                            "invalid_cron",
		`{"cron":"0 8 * * *","max_attempts":0}`:     "invalid_options",
	} {
		status, out := call(t, srv, key, "PUT", "/v1/schedules/x", body)
		if status != 400 || out["error"].(map[string]any)["code"] != code {
			t.Errorf("%s: %d %v, want 400 %s", body, status, out, code)
		}
	}
	if status, _ := call(t, srv, key, "DELETE", "/v1/schedules/routine:1", ""); status != 204 {
		t.Fatalf("delete: %d", status)
	}
	if status, _ := call(t, srv, key, "DELETE", "/v1/schedules/routine:1", ""); status != 404 {
		t.Fatalf("delete again: %d, want 404", status)
	}
}

func TestQueueAPI(t *testing.T) {
	srv, key := newTestServer(t)
	if status, q := call(t, srv, key, "PUT", "/v1/queues/ai.task", `{"concurrency":2}`); status != 200 || q["concurrency"] != float64(2) {
		t.Fatalf("set: %d %v", status, q)
	}
	if status, q := call(t, srv, key, "PUT", "/v1/queues/ai.task", `{"concurrency":null}`); status != 200 || q["concurrency"] != nil {
		t.Fatalf("unset: %d %v", status, q)
	}
	if status, j := call(t, srv, key, "POST", "/v1/jobs", `{"queue":"ai.task","payload":{},"concurrency_key":"office:1"}`); status != 201 || j["concurrency_key"] != "office:1" {
		t.Fatalf("enqueue with key: %d %v", status, j)
	}
	if status, _ := call(t, srv, key, "POST", "/v1/jobs", `{"queue":"ai.task","payload":{},"concurrency_key":""}`); status != 400 {
		t.Fatalf("empty key: %d, want 400", status)
	}
}

func TestDedupAPI(t *testing.T) {
	srv, key := newTestServer(t)
	status, first := call(t, srv, key, "POST", "/v1/jobs", `{"queue":"report","payload":{"v":1},"dedup_key":"office:42"}`)
	if status != 201 || first["dedup_key"] != "office:42" {
		t.Fatalf("first: %d %v", status, first)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/v1/jobs", strings.NewReader(`{"queue":"report","payload":{"v":2},"dedup_key":"office:42","dedup_window_ms":60000}`))
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Deduplicated") != "true" || resp.Header.Get("Idempotent-Replayed") != "" {
		t.Fatalf("second: %d, headers %v", resp.StatusCode, resp.Header)
	}
	for body, want := range map[string]int{
		`{"queue":"report","dedup_key":""}`:                       400,
		`{"queue":"report","dedup_window_ms":60000}`:              400,
		`{"queue":"report","dedup_key":"k","dedup_window_ms":10}`: 400,
	} {
		if status, _ := call(t, srv, key, "POST", "/v1/jobs", body); status != want {
			t.Errorf("%s: %d, want %d", body, status, want)
		}
	}
	// Each field changes alone; the others stay.
	call(t, srv, key, "PUT", "/v1/queues/ai.task", `{"key_concurrency":1,"rate_limit":{"limit":60,"period_ms":60000}}`)
	if status, q := call(t, srv, key, "PUT", "/v1/queues/ai.task", `{"concurrency":3}`); status != 200 ||
		q["concurrency"] != float64(3) || q["key_concurrency"] != float64(1) || q["rate_limit"] != float64(60) || q["rate_period_ms"] != float64(60000) {
		t.Fatalf("partial change: %d %v", status, q)
	}
	if _, q := call(t, srv, key, "PUT", "/v1/queues/ai.task", `{"rate_limit":null}`); q["rate_limit"] != nil || q["key_concurrency"] != float64(1) {
		t.Fatalf("remove rate: %v", q)
	}
	for body, want := range map[string]int{
		`{"concurrency":0}`: 400, `{"limit":2}`: 400, `[]`: 400,
		`{"key_concurrency":"1"}`: 400, `{"rate_limit":{"limit":5,"period_ms":10}}`: 400, `{"rate_limit":5}`: 400,
	} {
		if status, _ := call(t, srv, key, "PUT", "/v1/queues/ai.task", body); status != want {
			t.Errorf("%s: %d, want %d", body, status, want)
		}
	}
	if status, _ := call(t, srv, key, "PUT", "/v1/queues/Bad Name", `{}`); status != 400 && status != 404 {
		t.Errorf("bad name: %d", status)
	}
}
