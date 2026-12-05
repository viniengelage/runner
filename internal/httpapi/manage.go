package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/viniengelage/runner/internal/lab"
	"github.com/viniengelage/runner/internal/notify"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/schedule"
)

// Management API used by the dashboard. Every route needs a session cookie
// (POST /api/auth/login); CrossOriginProtection refuses state-changing
// requests that a browser says came from another site.
func registerManage(mux *http.ServeMux, d Deps) {
	m := &manage{Deps: d}
	cop := http.NewCrossOriginProtection()
	mux.Handle("POST /api/auth/login", cop.Handler(http.HandlerFunc(m.login)))
	mux.Handle("POST /api/auth/logout", cop.Handler(http.HandlerFunc(m.logout)))

	api := http.NewServeMux()
	protected := cop.Handler(m.requireSession(api))
	// One pattern per method: a method-less "/api/" would conflict with the
	// dashboard's "GET /".
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		mux.Handle(method+" /api/", protected)
	}
	api.HandleFunc("GET /api/auth/me", m.me)
	api.HandleFunc("GET /api/events", m.events)
	api.HandleFunc("GET /api/overview", m.overview)
	api.HandleFunc("GET /api/projects", m.listProjects)
	api.HandleFunc("POST /api/projects", m.createProject)
	api.HandleFunc("GET /api/jobs", m.listJobs)
	api.HandleFunc("GET /api/jobs/{id}", m.getJob)
	api.HandleFunc("POST /api/jobs/{id}/cancel", m.transition("cancel", m.Store.Cancel))
	api.HandleFunc("POST /api/jobs/{id}/retry", m.transition("retry", m.Store.Requeue))
	api.HandleFunc("POST /api/jobs/batch", m.enqueueBatch)
	api.HandleFunc("POST /api/jobs/purge", m.purge)
	api.HandleFunc("GET /api/timeline", m.timeline)
	api.HandleFunc("GET /api/queues", m.listQueues)
	api.HandleFunc("PUT /api/projects/{project}/queues/{name}", m.putQueue)
	api.HandleFunc("GET /api/schedules", m.listSchedules)
	api.HandleFunc("GET /api/schedules/{id}", m.getSchedule)
	api.HandleFunc("POST /api/lab/claim", m.claimExperiment)
}

type manage struct {
	Deps
	labRunning sync.Mutex
}

func (m *manage) overview(w http.ResponseWriter, r *http.Request) {
	// window is in seconds: 60 (the default) up to 7 days.
	secs, _ := strconv.Atoi(r.URL.Query().Get("window"))
	if secs < 60 || secs > 7*24*3600 {
		secs = 60
	}
	o, err := m.Store.Overview(r.Context(), time.Duration(secs)*time.Second)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"overview": o,
		"self":     map[string]any{"worker": m.WorkerID, "concurrency": m.Concurrency, "schema": m.Schema},
	})
}

func (m *manage) listProjects(w http.ResponseWriter, r *http.Request) {
	list, err := projects.List(r.Context(), m.Pool)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (m *manage) createProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug     string `json:"slug"`
		Name     string `json:"name"`
		Endpoint string `json:"endpoint_url"`
	}
	if !decode(w, r, &req) {
		return
	}
	p, key, err := projects.Create(r.Context(), m.Pool, req.Slug, req.Name, req.Endpoint)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_project", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"project": p, "api_key": key})
}

func (m *manage) listJobs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	jobs, err := m.Store.Recent(r.Context(), r.URL.Query().Get("state"), limit)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (m *manage) getJob(w http.ResponseWriter, r *http.Request) {
	job, err := m.Store.GetAny(r.Context(), r.PathValue("id"))
	if errors.Is(err, queue.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	history, err := m.Store.Attempts(r.Context(), job.ID)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	steps, err := m.Store.Steps(r.Context(), job.ID)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		queue.JobRow
		History []queue.Attempt `json:"history"`
		Steps   []queue.Step    `json:"steps"`
	}{job, history, steps})
}

// transition lets the dashboard cancel or retry any job: it looks up the
// job's project first, since the store methods are scoped by project.
func (m *manage) transition(name string, op func(ctx context.Context, projectID, id string) (queue.Job, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		row, err := m.Store.GetAny(r.Context(), r.PathValue("id"))
		if err != nil {
			writeTransition(w, m.Logger, queue.Job{}, err)
			return
		}
		job, err := op(r.Context(), row.ProjectID, row.ID)
		if err == nil {
			m.audit(r, "job "+name, "job", job.ID, "queue", job.Queue)
		}
		writeTransition(w, m.Logger, job, err)
	}
}

// enqueueBatch builds simulated workloads: random durations within a range,
// and a share of jobs that fail or panic.
func (m *manage) enqueueBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID  string  `json:"project_id"`
		Queue      string  `json:"queue"`
		Count      int     `json:"count"`
		SleepMinMs int     `json:"sleep_min_ms"`
		SleepMaxMs int     `json:"sleep_max_ms"`
		FailPct    float64 `json:"fail_pct"`
		PanicPct   float64 `json:"panic_pct"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Queue == "" {
		req.Queue = "default"
	}
	switch {
	case req.ProjectID == "":
		writeError(w, http.StatusBadRequest, "invalid_batch", "project_id is required")
		return
	case req.Count < 1 || req.Count > 5000:
		writeError(w, http.StatusBadRequest, "invalid_batch", "count must be between 1 and 5000")
		return
	case !queuePattern.MatchString(req.Queue):
		writeError(w, http.StatusBadRequest, "invalid_queue", "invalid queue name")
		return
	case req.SleepMinMs < 0 || req.SleepMaxMs < req.SleepMinMs:
		writeError(w, http.StatusBadRequest, "invalid_batch", "sleep range is invalid")
		return
	}

	payloads := make([]json.RawMessage, req.Count)
	for i := range payloads {
		p := map[string]any{"sleep_ms": req.SleepMinMs + rand.IntN(req.SleepMaxMs-req.SleepMinMs+1)}
		switch roll := rand.Float64() * 100; {
		case roll < req.PanicPct:
			p["panic"] = true
		case roll < req.PanicPct+req.FailPct:
			// Half the failures are transient (gone after 1 or 2 attempts, so the
			// retry saves them); the other half fail every attempt and end in
			// the dead letter.
			if rand.IntN(2) == 0 {
				p["fail_attempts"] = 1 + rand.IntN(2)
			} else {
				p["fail"] = fmt.Sprintf("simulated failure #%d", i+1)
			}
		}
		payloads[i], _ = json.Marshal(p)
	}

	n, err := m.Store.EnqueueBatch(r.Context(), req.ProjectID, req.Queue, payloads)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"enqueued": n})
}

func (m *manage) purge(w http.ResponseWriter, r *http.Request) {
	n, err := m.Store.PurgeFinished(r.Context())
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"deleted": n})
}

func (m *manage) timeline(w http.ResponseWriter, r *http.Request) {
	seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
	if seconds <= 0 || seconds > 600 {
		seconds = 30
	}
	items, err := m.Store.Timeline(r.Context(), time.Duration(seconds)*time.Second)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (m *manage) claimExperiment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Jobs      int `json:"jobs"`
		Workers   int `json:"workers"`
		Batch     int `json:"batch"`
		LatencyMs int `json:"latency_ms"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Jobs < 1 || req.Jobs > 2000 || req.Workers < 1 || req.Workers > 32 ||
		req.Batch < 1 || req.Batch > 100 || req.LatencyMs < 0 || req.LatencyMs > 200 {
		writeError(w, http.StatusBadRequest, "invalid_experiment",
			"limits: jobs 1-2000, workers 1-32, batch 1-100, latency 0-200ms")
		return
	}
	// Two experiments at once would compete for the same database and skew each other.
	if !m.labRunning.TryLock() {
		writeError(w, http.StatusConflict, "busy", "an experiment is already running")
		return
	}
	defer m.labRunning.Unlock()

	results, err := lab.RunClaimExperiment(r.Context(), m.DatabaseURL, lab.ClaimOptions{
		Jobs: req.Jobs, Workers: req.Workers, Batch: req.Batch,
		Latency: time.Duration(req.LatencyMs) * time.Millisecond,
	})
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, results)
}

func (m *manage) listQueues(w http.ResponseWriter, r *http.Request) {
	list, err := m.Store.QueueStats(r.Context(), "")
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// putQueue is PUT /v1/queues/{name} for any project, by project id.
func (m *manage) putQueue(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !queuePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, "invalid_queue", "invalid queue name")
		return
	}
	change, msg := decodeQueueChange(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if msg != "" {
		writeError(w, http.StatusBadRequest, "invalid_concurrency", msg)
		return
	}
	q, err := m.Store.ConfigureQueue(r.Context(), r.PathValue("project"), name, change)
	// 22P02: not a uuid; 23503: no such project.
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && (pgErr.Code == "22P02" || pgErr.Code == "23503") {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	m.audit(r, "queue limits set", "project", r.PathValue("project"), "queue", name,
		"concurrency", limitText(q.Concurrency), "key_concurrency", limitText(q.KeyConcurrency), "rate_limit", rateText(q))
	writeJSON(w, http.StatusOK, q)
}

func limitText(n *int) string {
	if n == nil {
		return "none"
	}
	return strconv.Itoa(*n)
}

func rateText(q queue.Queue) string {
	if q.RateLimit == nil {
		return "none"
	}
	return fmt.Sprintf("%d per %dms", *q.RateLimit, *q.RatePeriodMS)
}

func (m *manage) listSchedules(w http.ResponseWriter, r *http.Request) {
	if m.Schedules == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	list, err := m.Schedules.ListAll(r.Context())
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// getSchedule is the schedule sheet: the schedule, its next fire times and
// the jobs it fired last.
func (m *manage) getSchedule(w http.ResponseWriter, r *http.Request) {
	if m.Schedules == nil {
		writeError(w, http.StatusNotFound, "not_found", "schedule not found")
		return
	}
	f, err := m.Schedules.Fired(r.Context(), r.PathValue("id"))
	if errors.Is(err, schedule.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "schedule not found")
		return
	}
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	jobs, err := m.Store.BySchedule(r.Context(), f.ID, 5)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedule": f, "upcoming": f.Upcoming(3), "jobs": jobs})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return false
	}
	return true
}

// audit logs a change made from the dashboard with who made it.
func (m *manage) audit(r *http.Request, msg string, args ...any) {
	u, _ := currentUser(r)
	m.Logger.Info("dashboard: "+msg, append([]any{"user", u.Email}, args...)...)
}

// events streams "changed" (Server-Sent Events) whenever a job changes, at
// most every 250 ms, so the dashboard refetches only when there is news. A
// comment every 20 s keeps proxies from closing an idle stream.
func (m *manage) events(w http.ResponseWriter, r *http.Request) {
	if m.Hub == nil {
		writeError(w, http.StatusNotImplemented, "no_events", "event stream not available; poll instead")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusNotImplemented, "no_events", "streaming not supported")
		return
	}
	changed, unsubscribe := m.Hub.Subscribe(notify.Changed)
	defer unsubscribe()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	// Stops nginx from buffering the stream into nothing.
	h.Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, "retry: 2000\n\n")
	flusher.Flush()

	const minGap = 250 * time.Millisecond
	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-m.Stop:
			return
		case <-keepAlive.C:
			fmt.Fprint(w, ": ping\n\n")
		case <-changed:
			fmt.Fprint(w, "event: changed\ndata: \n\n")
		}
		flusher.Flush()
		// Under load jobs change thousands of times a second; the dashboard
		// does not need to hear about each one.
		select {
		case <-time.After(minGap):
		case <-r.Context().Done():
			return
		}
	}
}
