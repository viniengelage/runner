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

func TestDashboardReadModels(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	p, _, _ := projects.Create(ctx, pool, "app", "", "")
	store := queue.NewStore(pool)
	srv := httptest.NewServer(NewHandler(Deps{
		Pool: pool, Store: store, Schedules: schedule.NewStore(pool),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	defer srv.Close()
	client := signedIn(t, srv.URL, pool)

	for range 3 {
		if _, _, err := store.Enqueue(ctx, p.ID, "emails", json.RawMessage(`{}`), queue.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	two := 2
	if _, err := store.SetQueue(ctx, p.ID, "invoices", &two); err != nil {
		t.Fatal(err)
	}
	if _, _, err := schedule.NewStore(pool).Upsert(ctx, p.ID, "sweep:a", schedule.Spec{Queue: "emails", Cron: "* * * * *"}); err != nil {
		t.Fatal(err)
	}

	get := func(path string, v any) {
		t.Helper()
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s: %d", path, resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatal(err)
		}
	}

	var ov struct {
		Overview queue.Overview `json:"overview"`
	}
	get("/api/overview?window=3600", &ov)
	if ov.Overview.Window.Seconds != 3600 || len(ov.Overview.Throughput) != 60 {
		t.Errorf("window %d, %d buckets; want 3600 and 60", ov.Overview.Window.Seconds, len(ov.Overview.Throughput))
	}
	if step := ov.Overview.Throughput[1].At.Sub(ov.Overview.Throughput[0].At); step.Seconds() != 60 {
		t.Errorf("bucket step %s, want 1m", step)
	}

	var qs []queue.QueueStat
	get("/api/queues", &qs)
	got := map[string]queue.QueueStat{}
	for _, q := range qs {
		got[q.Name] = q
	}
	if got["emails"].Pending != 3 || got["emails"].Concurrency != nil {
		t.Errorf("emails: %+v, want 3 pending and no limit", got["emails"])
	}
	// A limit with no jobs still shows up, so it can be seen and changed.
	if inv, ok := got["invoices"]; !ok || inv.Concurrency == nil || *inv.Concurrency != 2 {
		t.Errorf("invoices: %+v (present %v), want limit 2", inv, ok)
	}

	var ss []schedule.Fired
	get("/api/schedules", &ss)
	if len(ss) != 1 || ss[0].ProjectSlug != "app" || ss[0].LastState != nil {
		t.Errorf("schedules: %+v, want sweep:a of app, never fired", ss)
	}

	// The sheet: three upcoming runs a minute apart and the jobs it fired.
	sched := ss[0]
	queue.EnqueueWith(ctx, pool, p.ID, "emails", json.RawMessage(`{}`), queue.Options{ScheduleID: &sched.ID})
	var detail struct {
		Schedule schedule.Fired `json:"schedule"`
		Upcoming []time.Time    `json:"upcoming"`
		Jobs     []queue.Job    `json:"jobs"`
	}
	get("/api/schedules/"+sched.ID, &detail)
	if detail.Schedule.Key != "sweep:a" || len(detail.Upcoming) != 3 || detail.Upcoming[2].Sub(detail.Upcoming[1]) != time.Minute || len(detail.Jobs) != 1 {
		t.Errorf("schedule sheet: %+v", detail)
	}
	if resp, _ := client.Get(srv.URL + "/api/schedules/nope"); resp.StatusCode != 404 {
		t.Errorf("unknown schedule: %d, want 404", resp.StatusCode)
	}

	put := func(path, body string) int {
		req, _ := http.NewRequest("PUT", srv.URL+path, strings.NewReader(body))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if s := put("/api/projects/"+p.ID+"/queues/emails", `{"concurrency":5}`); s != 200 {
		t.Errorf("set limit: %d", s)
	}
	if s := put("/api/projects/nope/queues/emails", `{"concurrency":5}`); s != 404 {
		t.Errorf("unknown project: %d, want 404", s)
	}
	if s := put("/api/projects/"+p.ID+"/queues/emails", `{"concurrency":0}`); s != 400 {
		t.Errorf("zero limit: %d, want 400", s)
	}
}
