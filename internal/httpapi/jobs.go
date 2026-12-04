package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/viniengelage/runner/internal/queue"
)

const maxBodyBytes = 1 << 20

var queuePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

type enqueueRequest struct {
	Queue   string          `json:"queue"`
	Payload json.RawMessage `json:"payload"`
	queue.Options
}

// validateOptions mirrors the CHECK constraints in migrations/0006, so a bad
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
	}
	return ""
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
		if req.Queue == "" {
			req.Queue = "default"
		}
		if !queuePattern.MatchString(req.Queue) {
			writeError(w, http.StatusBadRequest, "invalid_queue",
				"queue must be lowercase letters, digits, '.', '_' or '-', up to 64 characters")
			return
		}
		if len(req.Payload) == 0 {
			req.Payload = json.RawMessage("{}")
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
		if msg := validateOptions(req.Options); msg != "" {
			writeError(w, http.StatusBadRequest, "invalid_options", msg)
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
		default:
			// A repeat: same answer as the first time, but 200 instead of 201
			// and a header, for clients that care to know.
			w.Header().Set("Idempotent-Replayed", "true")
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
