package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/viniengelage/runner/internal/users"
)

const sessionCookie = "runner_session"

func currentUser(r *http.Request) (users.User, bool) {
	u, ok := r.Context().Value(userKey).(users.User)
	return u, ok
}

// requireSession lets a request through only with a valid session cookie,
// and a request that changes something only from an operator.
func (m *manage) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var token string
		if c, err := r.Cookie(sessionCookie); err == nil {
			token = c.Value
		}
		u, err := users.ForSession(r.Context(), m.Pool, token)
		if errors.Is(err, users.ErrNoSession) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in to use the dashboard")
			return
		}
		if err != nil {
			internalError(w, m.Logger, err)
			return
		}
		if r.Method != http.MethodGet && u.Role != users.Operator {
			writeError(w, http.StatusForbidden, "forbidden", "your role can only view; ask an operator")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		// Strict: the browser never sends the cookie on a request started by
		// another site. CrossOriginProtection covers browsers that ignore it.
		SameSite: http.SameSiteStrictMode,
		// Behind a TLS-terminating proxy the request arrives as plain HTTP.
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

func (m *manage) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "expected {email, password}")
		return
	}
	key, _ := users.NormalizeEmail(body.Email)
	wait, err := users.Attempt(r.Context(), m.Pool, key)
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	if wait > 0 {
		mins := int(wait.Minutes()) + 1
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", fmt.Sprintf("too many wrong attempts; try again in %d min", mins))
		return
	}
	u, token, err := users.Login(r.Context(), m.Pool, body.Email, body.Password)
	if errors.Is(err, users.ErrBadCredentials) {
		m.Logger.Warn("dashboard sign-in failed", "email", key, "remote", r.RemoteAddr)
		writeError(w, http.StatusUnauthorized, "bad_credentials", "wrong email or password")
		return
	}
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	if err := users.ClearAttempts(r.Context(), m.Pool, key); err != nil {
		m.Logger.Warn("could not clear sign-in attempts", "email", key, "err", err)
	}
	m.Logger.Info("dashboard sign-in", "user", u.Email, "remote", r.RemoteAddr)
	setSessionCookie(w, r, token, int(users.MaxAge.Seconds()))
	writeJSON(w, http.StatusOK, u)
}

func (m *manage) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := users.Logout(r.Context(), m.Pool, c.Value); err != nil {
			internalError(w, m.Logger, err)
			return
		}
	}
	setSessionCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (m *manage) me(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	writeJSON(w, http.StatusOK, u)
}
