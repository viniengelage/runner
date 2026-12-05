package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/viniengelage/runner/internal/queue"
)

// PUT /v1/queues/{name} changes the queue's limits, across all runner
// instances. Only the fields sent change; null removes that limit:
//
//	{"concurrency": 2}                                  at most 2 running
//	{"key_concurrency": 1}                              at most 1 per concurrency_key
//	{"rate_limit": {"limit": 60, "period_ms": 60000}}   at most 60 started per minute
//	{"concurrency": null}                               no total limit
func putQueue(store *queue.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !queuePattern.MatchString(name) {
			writeError(w, http.StatusBadRequest, "invalid_queue", "queue must be lowercase letters, digits, '.', '_' or '-', up to 64 characters")
			return
		}
		change, msg := decodeQueueChange(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if msg != "" {
			writeError(w, http.StatusBadRequest, "invalid_options", msg)
			return
		}
		q, err := store.ConfigureQueue(r.Context(), projectID(r), name, change)
		if err != nil {
			internalError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, q)
	}
}

// decodeQueueChange reads which limits the body sets. A missing field keeps
// the current value, so an app setting the rate does not undo a concurrency
// limit someone set in the dashboard.
func decodeQueueChange(body io.Reader) (queue.QueueChange, string) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		return queue.QueueChange{}, "body must be a JSON object"
	}
	var c queue.QueueChange
	for k, v := range raw {
		null := string(v) == "null"
		switch k {
		case "concurrency", "key_concurrency":
			f := queue.Field[int]{Set: true}
			if !null {
				var n int
				if err := json.Unmarshal(v, &n); err != nil || n < 1 || n > 10000 {
					return c, k + " must be between 1 and 10000, or null for no limit"
				}
				f.Value = &n
			}
			if k == "concurrency" {
				c.Concurrency = f
			} else {
				c.KeyConcurrency = f
			}
		case "rate_limit":
			c.Rate = queue.Field[queue.Rate]{Set: true}
			if !null {
				var rate queue.Rate
				if err := json.Unmarshal(v, &rate); err != nil || rate.Limit < 1 || rate.Limit > 1_000_000 || rate.PeriodMS < 1000 || rate.PeriodMS > 86_400_000 {
					return c, "rate_limit must be {limit: 1..1000000, period_ms: 1000..86400000}, or null"
				}
				c.Rate.Value = &rate
			}
		default:
			return c, "unknown field " + k
		}
	}
	return c, ""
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
