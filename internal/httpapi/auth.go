package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/viniengelage/runner/internal/projects"
)

type ctxKey int

const (
	projectIDKey ctxKey = iota
	userKey
)

// requireAPIKey resolves `Authorization: Bearer <key>` to a project and stores
// its id in the request context for the handlers below.
func requireAPIKey(pool *pgxpool.Pool, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || key == "" {
				writeError(w, http.StatusUnauthorized, "unauthorized", "missing bearer API key")
				return
			}
			projectID, err := projects.ProjectIDForKey(r.Context(), pool, key)
			if errors.Is(err, projects.ErrUnknownKey) {
				writeError(w, http.StatusUnauthorized, "unauthorized", "invalid API key")
				return
			}
			if err != nil {
				internalError(w, logger, err)
				return
			}
			ctx := context.WithValue(r.Context(), projectIDKey, projectID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func projectID(r *http.Request) string {
	return r.Context().Value(projectIDKey).(string)
}
