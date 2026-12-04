package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/viniengelage/runner/internal/queue"
)

// PUT /v1/queues/{name} {"concurrency": 2}: at most 2 jobs of this queue run
// at once, across all runner instances. {"concurrency": null} (or {}) removes
// the limit.
func putQueue(store *queue.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !queuePattern.MatchString(name) {
			writeError(w, http.StatusBadRequest, "invalid_queue", "queue must be lowercase letters, digits, '.', '_' or '-', up to 64 characters")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var req struct {
			Concurrency *int `json:"concurrency"`
		}
		if err := dec.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if req.Concurrency != nil && (*req.Concurrency < 1 || *req.Concurrency > 10000) {
			writeError(w, http.StatusBadRequest, "invalid_options", "concurrency must be between 1 and 10000, or null for no limit")
			return
		}
		q, err := store.SetQueue(r.Context(), projectID(r), name, req.Concurrency)
		if err != nil {
			internalError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, q)
	}
}

func listQueues(store *queue.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := store.Queues(r.Context(), projectID(r))
		if err != nil {
			internalError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	}
}
