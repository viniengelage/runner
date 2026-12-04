package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/viniengelage/runner/internal/schedule"
)

// PUT /v1/schedules/{key}: declare (create or replace) a recurring job. Safe to
// repeat: syncing the same spec every minute changes nothing.
func putSchedule(store *schedule.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		if !schedule.ValidKey(key) {
			writeError(w, http.StatusBadRequest, "invalid_key", "key must be 1-255 letters, digits, '.', '_', ':' or '-'")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var spec schedule.Spec
		if err := dec.Decode(&spec); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if spec.Queue == "" {
			spec.Queue = "default"
		}
		if !queuePattern.MatchString(spec.Queue) {
			writeError(w, http.StatusBadRequest, "invalid_queue", "queue must be lowercase letters, digits, '.', '_' or '-', up to 64 characters")
			return
		}
		if spec.Cron == "" {
			writeError(w, http.StatusBadRequest, "invalid_cron", "cron is required, e.g. \"0 8 * * 1-5\"")
			return
		}
		if msg := validateOptions(optionsOf(spec)); msg != "" {
			writeError(w, http.StatusBadRequest, "invalid_options", msg)
			return
		}
		tz := spec.Timezone
		if tz == "" {
			tz = "UTC"
		}
		if _, err := schedule.Next(spec.Cron, tz, nowUTC()); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_cron", err.Error())
			return
		}

		sc, created, err := store.Upsert(r.Context(), projectID(r), key, spec)
		if err != nil {
			internalError(w, logger, err)
			return
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		writeJSON(w, status, sc)
	}
}

func getSchedule(store *schedule.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, err := store.Get(r.Context(), projectID(r), r.PathValue("key"))
		if errors.Is(err, schedule.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "schedule not found")
			return
		}
		if err != nil {
			internalError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, sc)
	}
}

func listSchedules(store *schedule.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := store.List(r.Context(), projectID(r))
		if err != nil {
			internalError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	}
}

func deleteSchedule(store *schedule.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := store.Delete(r.Context(), projectID(r), r.PathValue("key"))
		if errors.Is(err, schedule.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "schedule not found")
			return
		}
		if err != nil {
			internalError(w, logger, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
