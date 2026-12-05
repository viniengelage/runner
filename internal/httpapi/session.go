package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/viniengelage/runner/internal/users"
)

const sessionCookie = "runner_session"

func currentUser(r *http.Request) (users.User, bool) {
	u, ok := r.Context().Value(userKey).(users.User)
	return u, ok
}

// requireSession lets a request through only with a valid session cookie.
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
	if wait := m.attempts.blocked(key); wait > 0 {
		mins := int(wait.Minutes()) + 1
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", fmt.Sprintf("too many wrong attempts; try again in %d min", mins))
		return
	}
	u, token, err := users.Login(r.Context(), m.Pool, body.Email, body.Password)
	if errors.Is(err, users.ErrBadCredentials) {
		m.attempts.fail(key)
		m.Logger.Warn("dashboard sign-in failed", "email", key, "remote", r.RemoteAddr)
		writeError(w, http.StatusUnauthorized, "bad_credentials", "wrong email or password")
		return
	}
	if err != nil {
		internalError(w, m.Logger, err)
		return
	}
	m.attempts.reset(key)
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

// attempts limits wrong passwords per email: after maxFails within
// failWindow, sign-in for that email is refused until the window passes.
// It lives in memory, so each instance counts on its own; with PBKDF2 at
// ~0.2 s per guess that still keeps guessing far too slow to matter.
type attempts struct {
	mu   sync.Mutex
	byID map[string]*failures
	now  func() time.Time
}

type failures struct {
	count int
	since time.Time
}

const (
	maxFails   = 10
	failWindow = 15 * time.Minute
)

func newAttempts() *attempts {
	return &attempts{byID: map[string]*failures{}, now: time.Now}
}

func (a *attempts) blocked(key string) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.byID[key]
	if f == nil || f.count < maxFails {
		return 0
	}
	if left := failWindow - a.now().Sub(f.since); left > 0 {
		return left
	}
	delete(a.byID, key)
	return 0
}

func (a *attempts) fail(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	f := a.byID[key]
	if f == nil || now.Sub(f.since) > failWindow {
		// Unknown emails are counted too, so the map is pruned before it can
		// be grown without bound by guessing addresses.
		if len(a.byID) > 10_000 {
			for k, v := range a.byID {
				if now.Sub(v.since) > failWindow {
					delete(a.byID, k)
				}
			}
		}
		f = &failures{since: now}
		a.byID[key] = f
	}
	f.count++
}

func (a *attempts) reset(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.byID, key)
}
