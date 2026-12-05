package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/viniengelage/runner/internal/docs"
	"github.com/viniengelage/runner/internal/metrics"
	"github.com/viniengelage/runner/internal/notify"
	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/schedule"
)

type Deps struct {
	Pool        *pgxpool.Pool
	Store       *queue.Store
	Schedules   *schedule.Store
	Logger      *slog.Logger
	DatabaseURL string
	WorkerID    string
	Concurrency int
	Schema      string
	Dashboard   http.Handler
	// Hub feeds the dashboard's event stream; without it the dashboard polls.
	Hub *notify.Hub
	// Stop closes when the server begins shutting down, ending open event
	// streams so the graceful shutdown does not wait on them.
	Stop <-chan struct{}

	// Metrics and Gauges are served at /metrics. With MetricsToken set, the
	// scraper must send it as a Bearer token.
	Metrics      *metrics.Jobs
	Gauges       []metrics.Gauge
	MetricsToken string

	// Docs and Version feed the MCP server at /mcp.
	Docs    *docs.Set
	Version string
}

func NewHandler(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health(d.Pool))
	mux.HandleFunc("GET /metrics", serveMetrics(d))

	auth := requireAPIKey(d.Pool, d.Logger)
	mux.Handle("POST /v1/jobs", auth(enqueueJob(d.Store, d.Logger)))
	mux.Handle("GET /v1/jobs/{id}", auth(getJob(d.Store, d.Logger)))
	mux.Handle("POST /v1/jobs/{id}/cancel", auth(transitionJob(d.Store.Cancel, d.Logger)))
	mux.Handle("POST /v1/jobs/{id}/retry", auth(transitionJob(d.Store.Requeue, d.Logger)))

	mux.Handle("GET /v1/queues", auth(listQueues(d.Store, d.Logger)))
	mux.Handle("PUT /v1/queues/{name}", auth(putQueue(d.Store, d.Logger)))

	if d.Schedules != nil {
		mux.Handle("GET /v1/schedules", auth(listSchedules(d.Schedules, d.Logger)))
		mux.Handle("GET /v1/schedules/{key}", auth(getSchedule(d.Schedules, d.Logger)))
		mux.Handle("PUT /v1/schedules/{key}", auth(putSchedule(d.Schedules, d.Logger)))
		mux.Handle("DELETE /v1/schedules/{key}", auth(deleteSchedule(d.Schedules, d.Logger)))
	}

	mcpH := mcpHandler(d)
	// GET and DELETE get the SDK's 405 (stateless), not the dashboard.
	for _, m := range []string{"POST", "GET", "DELETE"} {
		mux.Handle(m+" /mcp", mcpH)
	}

	registerManage(mux, d)
	if d.Dashboard != nil {
		mux.Handle("GET /", d.Dashboard)
	}
	return mux
}

// Serve runs the HTTP server until ctx is cancelled, then gives in-flight
// requests up to 10 seconds to finish.
func Serve(ctx context.Context, addr string, handler http.Handler, logger *slog.Logger) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()
	logger.Info("http server listening", "addr", addr)

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	logger.Info("shutting down http server")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func health(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, "database_unavailable", "database is not reachable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func serveMetrics(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d.MetricsToken != "" {
			got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(d.MetricsToken)) != 1 {
				writeError(w, http.StatusUnauthorized, "unauthorized", "metrics need the RUNNER_METRICS_TOKEN bearer token")
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if err := metrics.Write(ctx, w, d.Metrics, d.Pool, d.Gauges...); err != nil {
			// Headers are gone already; the scrape gets the process metrics and
			// misses the queue ones, which Prometheus shows as absent.
			d.Logger.Error("metrics: reading queue state", "err", err)
		}
	}
}
