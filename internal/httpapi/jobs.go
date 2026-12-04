package httpapi

import (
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

		job, err := store.Enqueue(r.Context(), projectID(r), req.Queue, req.Payload)
		if err != nil {
			internalError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusCreated, job)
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
