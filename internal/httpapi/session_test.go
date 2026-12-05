package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/users"
)

const testPassword = "correct horse battery"

// signedIn creates an operator and returns a client holding its session cookie.
func signedIn(t *testing.T, base string, pool *pgxpool.Pool) *http.Client {
	return signedInAs(t, base, pool, "Ana@Example.com", users.Operator)
}

func signedInAs(t *testing.T, base string, pool *pgxpool.Pool, email, role string) *http.Client {
	t.Helper()
	if _, err := users.Create(t.Context(), pool, email, "", role, testPassword); err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if s := post(t, c, base+"/api/auth/login", `{"email":"`+email+`","password":"`+testPassword+`"}`, nil); s != 200 {
		t.Fatalf("sign in: %d", s)
	}
	return c
}

func post(t *testing.T, c *http.Client, url, body string, header map[string]string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func status(t *testing.T, c *http.Client, url string) int {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func newDashboardServer(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	pool := dbtest.NewSchema(t)
	srv := httptest.NewServer(NewHandler(Deps{
		Pool: pool, Store: queue.NewStore(pool),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		// Mounted as in production: its "GET /" must not swallow /api.
		Dashboard: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("spa")) }),
	}))
	t.Cleanup(srv.Close)
	return srv, pool
}

func TestDashboardNeedsSession(t *testing.T) {
	srv, pool := newDashboardServer(t)
	anon := &http.Client{}

	for _, path := range []string{"/api/overview", "/api/jobs", "/api/auth/me", "/api/projects"} {
		if s := status(t, anon, srv.URL+path); s != 401 {
			t.Errorf("GET %s without a session: %d, want 401", path, s)
		}
	}
	if s := post(t, anon, srv.URL+"/api/jobs/purge", `{}`, nil); s != 401 {
		t.Errorf("POST without a session: %d, want 401", s)
	}
	// The SPA stays open: the sign-in screen must load.
	if s := status(t, anon, srv.URL+"/"); s != 200 {
		t.Errorf("GET / without a session: %d, want 200", s)
	}

	c := signedIn(t, srv.URL, pool)
	if s := status(t, c, srv.URL+"/api/auth/me"); s != 200 {
		t.Errorf("me with a session: %d", s)
	}

	// A forged cookie is not a session.
	forged, _ := cookiejar.New(nil)
	fc := &http.Client{Jar: forged}
	req, _ := http.NewRequest("GET", srv.URL+"/api/overview", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "made-up"})
	if resp, _ := fc.Do(req); resp.StatusCode != 401 {
		t.Errorf("forged cookie: %d, want 401", resp.StatusCode)
	}

	// A browser reporting a cross-site request is refused even with the cookie.
	if s := post(t, c, srv.URL+"/api/jobs/purge", `{}`, map[string]string{"Sec-Fetch-Site": "cross-site"}); s != 403 {
		t.Errorf("cross-site POST: %d, want 403", s)
	}

	if s := post(t, c, srv.URL+"/api/auth/logout", ``, nil); s != 204 {
		t.Errorf("logout: %d", s)
	}
	if s := status(t, c, srv.URL+"/api/auth/me"); s != 401 {
		t.Errorf("after logout: %d, want 401", s)
	}
}

func TestSessionEnds(t *testing.T) {
	srv, pool := newDashboardServer(t)
	c := signedIn(t, srv.URL, pool)

	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if s := status(t, c, srv.URL+"/api/auth/me"); s != 401 {
		t.Errorf("expired session: %d, want 401", s)
	}

	c = &http.Client{Jar: c.Jar}
	if s := post(t, c, srv.URL+"/api/auth/login", `{"email":"ana@example.com","password":"`+testPassword+`"}`, nil); s != 200 {
		t.Fatalf("sign in again: %d", s)
	}
	if err := users.SetPassword(t.Context(), pool, "ana@example.com", "a brand new password"); err != nil {
		t.Fatal(err)
	}
	if s := status(t, c, srv.URL+"/api/auth/me"); s != 401 {
		t.Errorf("session after a password change: %d, want 401", s)
	}
}

func TestLoginLimit(t *testing.T) {
	srv, pool := newDashboardServer(t)
	if _, err := users.Create(t.Context(), pool, "ana@example.com", "", users.Operator, testPassword); err != nil {
		t.Fatal(err)
	}
	// A second instance on the same database: the limit is shared.
	other := httptest.NewServer(NewHandler(Deps{Pool: pool, Store: queue.NewStore(pool), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}))
	t.Cleanup(other.Close)
	c := &http.Client{}
	login := func(base, pw string) int {
		return post(t, c, base+"/api/auth/login", `{"email":"ana@example.com","password":"`+pw+`"}`, nil)
	}
	for i := range users.MaxAttempts {
		base := []string{srv.URL, other.URL}[i%2]
		if s := login(base, "wrong password "+string(rune('a'+i))); s != 401 {
			t.Fatalf("attempt %d: %d, want 401", i+1, s)
		}
	}
	// Locked now on both instances, even with the right password: otherwise
	// the lock would tell a guesser which attempt was right.
	for _, base := range []string{srv.URL, other.URL} {
		if s := login(base, testPassword); s != 429 {
			t.Errorf("after %d wrong attempts: %d, want 429", users.MaxAttempts, s)
		}
	}
}

// A viewer reads everything and changes nothing.
func TestViewerCannotChange(t *testing.T) {
	srv, pool := newDashboardServer(t)
	c := signedInAs(t, srv.URL, pool, "vera@example.com", users.Viewer)
	for _, path := range []string{"/api/auth/me", "/api/overview", "/api/queues", "/api/jobs"} {
		if s := status(t, c, srv.URL+path); s != 200 {
			t.Errorf("GET %s: %d, want 200", path, s)
		}
	}
	for _, path := range []string{"/api/jobs/batch", "/api/jobs/purge", "/api/projects"} {
		if s := post(t, c, srv.URL+path, `{}`, nil); s != 403 {
			t.Errorf("POST %s: %d, want 403", path, s)
		}
	}
	req, _ := http.NewRequest("PUT", srv.URL+"/api/projects/x/queues/q", strings.NewReader(`{"concurrency":1}`))
	if resp, err := c.Do(req); err != nil || resp.StatusCode != 403 {
		t.Errorf("PUT queue limit as viewer: %v %v, want 403", resp.StatusCode, err)
	}
	// Signing out is not a change to the runner: a viewer can do it.
	if s := post(t, c, srv.URL+"/api/auth/logout", ``, nil); s != 204 {
		t.Errorf("logout: %d, want 204", s)
	}
}
