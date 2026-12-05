package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/schedule"
)

const maxBodyBytes = 1 << 20

var queuePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

type enqueueRequest struct {
	Queue   string          `json:"queue"`
	Payload json.RawMessage `json:"payload"`
	// DelayMS is a shortcut for run_at = now + delay.
	DelayMS *int64 `json:"delay_ms"`
	queue.Options
}

const maxDelay = 365 * 24 * time.Hour

func nowUTC() time.Time { return time.Now().UTC() }

// optionsOf lets schedules share the job option checks.
func optionsOf(s schedule.Spec) queue.Options {
	return queue.Options{MaxAttempts: s.MaxAttempts, RetryDelayMS: s.RetryDelayMS, TimeoutMS: s.TimeoutMS}
}

// validateOptions mirrors the CHECK constraints of the jobs table, so a bad
// value is a 400 with a clear message instead of a database error.
func validateOptions(o queue.Options) string {
	switch {
	case o.MaxAttempts != nil && (*o.MaxAttempts < 1 || *o.MaxAttempts > 100):
		return "max_attempts must be between 1 and 100"
	case o.RetryDelayMS != nil && (*o.RetryDelayMS < 0 || *o.RetryDelayMS > 3_600_000):
		return "retry_delay_ms must be between 0 and 3600000 (1h)"
	case o.TimeoutMS != nil && (*o.TimeoutMS < 100 || *o.TimeoutMS > 900_000):
		return "timeout_ms must be between 100 and 900000 (15min)"
	case o.IdempotencyKey != nil && (*o.IdempotencyKey == "" || len(*o.IdempotencyKey) > 255):
		return "idempotency_key must have 1 to 255 characters"
	case o.ConcurrencyKey != nil && (*o.ConcurrencyKey == "" || len(*o.ConcurrencyKey) > 255):
		return "concurrency_key must have 1 to 255 characters"
	case o.DedupKey != nil && (*o.DedupKey == "" || len(*o.DedupKey) > 255):
		return "dedup_key must have 1 to 255 characters"
	case o.DedupWindowMS != nil && o.DedupKey == nil:
		return "dedup_window_ms needs a dedup_key"
	case o.DedupWindowMS != nil && (*o.DedupWindowMS < 1000 || time.Duration(*o.DedupWindowMS)*time.Millisecond > maxDelay):
		return "dedup_window_ms must be between 1000 and one year"
	}
	return ""
}

// check fills defaults and validates an enqueue, for the API and the MCP
// server alike. It returns an error code and message, or "" when valid.
func (req *enqueueRequest) check() (code, msg string) {
	if req.Queue == "" {
		req.Queue = "default"
	}
	if !queuePattern.MatchString(req.Queue) {
		return "invalid_queue", "queue must be lowercase letters, digits, '.', '_' or '-', up to 64 characters"
	}
	if len(req.Payload) == 0 {
		req.Payload = json.RawMessage("{}")
	}
	if msg := validateOptions(req.Options); msg != "" {
		return "invalid_options", msg
	}
	switch {
	case req.DelayMS != nil && req.RunAt != nil:
		return "invalid_options", "send run_at or delay_ms, not both"
	case req.DelayMS != nil:
		if *req.DelayMS < 0 || time.Duration(*req.DelayMS)*time.Millisecond > maxDelay {
			return "invalid_options", "delay_ms must be between 0 and one year"
		}
		at := nowUTC().Add(time.Duration(*req.DelayMS) * time.Millisecond)
		req.RunAt = &at
	case req.RunAt != nil && req.RunAt.After(nowUTC().Add(maxDelay)):
		return "invalid_options", "run_at must be within one year"
	}
	// A run_at in the past is fine: the job is simply due right away.
	req.ScheduleID = nil
	return "", ""
}

func enqueueJob(store *queue.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()

		var req enqueueRequest
		if err := dec.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		// The key may come in the body or in the Idempotency-Key header (the
		// IETF draft name, also used by Stripe). Both at once must agree.
		if h := r.Header.Get("Idempotency-Key"); h != "" {
			if req.IdempotencyKey != nil && *req.IdempotencyKey != h {
				writeError(w, http.StatusBadRequest, "invalid_options", "Idempotency-Key header and idempotency_key field differ")
				return
			}
			req.IdempotencyKey = &h
		}
		if code, msg := req.check(); msg != "" {
			writeError(w, http.StatusBadRequest, code, msg)
			return
		}

		job, created, err := store.Enqueue(r.Context(), projectID(r), req.Queue, req.Payload, req.Options)
		switch {
		case errors.Is(err, queue.ErrKeyReused):
			writeError(w, http.StatusConflict, "idempotency_key_reused",
				"this idempotency_key was already used with a different queue or payload (job "+job.ID+")")
		case err != nil:
			internalError(w, logger, err)
		case created:
			writeJSON(w, http.StatusCreated, job)
		case req.IdempotencyKey != nil && job.IdempotencyKey != nil && *job.IdempotencyKey == *req.IdempotencyKey:
			// A repeat: same answer as the first time, but 200 instead of 201
			// and a header, for clients that care to know.
			w.Header().Set("Idempotent-Replayed", "true")
			writeJSON(w, http.StatusOK, job)
		default:
			// Folded into an unfinished (or recent) job with the same dedup_key.
			w.Header().Set("Deduplicated", "true")
			writeJSON(w, http.StatusOK, job)
		}
	}
}

func getJob(store *queue.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		job, err := store.Get(r.Context(), projectID(r), r.PathValue("id"))
		if errors.Is(err, queue.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "job not found")
			return
		}
		if err != nil {
			internalError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, job)
	}
}

// transitionJob serves POST /v1/jobs/{id}/cancel and /retry.
func transitionJob(op func(ctx context.Context, projectID, id string) (queue.Job, error), logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		job, err := op(r.Context(), projectID(r), r.PathValue("id"))
		writeTransition(w, logger, job, err)
	}
}

func writeTransition(w http.ResponseWriter, logger *slog.Logger, job queue.Job, err error) {
	switch {
	case errors.Is(err, queue.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "job not found")
	case errors.Is(err, queue.ErrConflict):
		writeError(w, http.StatusConflict, "invalid_state",
			"cancel works on pending or running jobs; retry works on failed or cancelled jobs")
	case err != nil:
		internalError(w, logger, err)
	default:
		writeJSON(w, http.StatusOK, job)
	}
}
