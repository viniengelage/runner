package users

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/viniengelage/runner/internal/db/dbtest"
)

func TestPasswordHash(t *testing.T) {
	h := hashPassword("correct horse battery")
	if !checkPassword(h, "correct horse battery") {
		t.Fatal("right password rejected")
	}
	if checkPassword(h, "correct horse batterY") {
		t.Fatal("wrong password accepted")
	}
	if hashPassword("correct horse battery") == h {
		t.Fatal("two hashes of one password are equal: the salt is not random")
	}
	for _, bad := range []string{"", "plain", "pbkdf2-sha256$x$y$z", "md5$1$aa$bb"} {
		if checkPassword(bad, "") {
			t.Errorf("malformed hash %q accepted", bad)
		}
	}
}

func TestAccounts(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()

	if _, err := Create(ctx, pool, "ana@example.com", "", Operator, "short"); err == nil {
		t.Error("short password accepted")
	}
	if _, err := Create(ctx, pool, "not-an-email", "", Operator, "long enough password"); err == nil {
		t.Error("bad email accepted")
	}
	u, err := Create(ctx, pool, " Ana@Example.com ", "", Operator, "long enough password")
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "ana@example.com" || u.Name != "ana" {
		t.Errorf("created %+v, want the email lowercased and the name from it", u)
	}
	if _, err := Create(ctx, pool, "ANA@example.com", "", Operator, "long enough password"); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate email: %v, want ErrExists", err)
	}

	if _, _, err := Login(ctx, pool, "ana@example.com", "wrong password!!"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("wrong password: %v", err)
	}
	if _, _, err := Login(ctx, pool, "bob@example.com", "long enough password"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("unknown email: %v, want the same error as a wrong password", err)
	}
	_, token, err := Login(ctx, pool, "ANA@example.com", "long enough password")
	if err != nil {
		t.Fatal(err)
	}
	var stored int
	pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE token_hash = convert_to($1, 'UTF8')`, token).Scan(&stored)
	if stored != 0 {
		t.Error("the session token is stored in clear text")
	}
	if got, err := ForSession(ctx, pool, token); err != nil || got.ID != u.ID {
		t.Errorf("ForSession: %+v, %v", got, err)
	}

	if err := Delete(ctx, pool, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := ForSession(ctx, pool, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("session of a removed user: %v, want ErrNoSession", err)
	}
}

// naiveAttempt is the obvious limiter: is the count under the limit? Then
// check the password, and count a failure. Parallel guesses all read the same
// count before any of them writes it.
func naiveAttempt(ctx context.Context, pool *pgxpool.Pool, key string) (bool, error) {
	var count int
	err := pool.QueryRow(ctx, `SELECT coalesce((SELECT count FROM login_attempts WHERE key = $1), 0)`, key).Scan(&count)
	if err != nil || count >= MaxAttempts {
		return false, err
	}
	time.Sleep(5 * time.Millisecond) // the password check
	_, err = pool.Exec(ctx, `
		INSERT INTO login_attempts (key, count, since) VALUES ($1, 1, now())
		ON CONFLICT (key) DO UPDATE SET count = login_attempts.count + 1`, key)
	return true, err
}

// 40 wrong guesses at once, from any number of instances: how many passwords
// get checked?
func TestAttemptsCannotBeRaced(t *testing.T) {
	strategies := []struct {
		name string
		try  func(ctx context.Context, pool *pgxpool.Pool) (bool, error)
		safe bool
	}{
		{"check, then count the failure", func(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
			return naiveAttempt(ctx, pool, "ana@example.com")
		}, false},
		{"reserve the attempt first", func(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
			wait, err := Attempt(ctx, pool, "ana@example.com")
			if wait == 0 && err == nil {
				time.Sleep(5 * time.Millisecond)
			}
			return wait == 0, err
		}, true},
	}
	for _, st := range strategies {
		t.Run(st.name, func(t *testing.T) {
			pool := dbtest.NewSchema(t)
			var checked atomic.Int32
			var wg sync.WaitGroup
			for range 40 {
				wg.Go(func() {
					ok, err := st.try(t.Context(), pool)
					if err != nil {
						t.Error(err)
					}
					if ok {
						checked.Add(1)
					}
				})
			}
			wg.Wait()
			t.Logf("limit %d → %d passwords checked", MaxAttempts, checked.Load())
			if !st.safe {
				if checked.Load() <= MaxAttempts {
					t.Skip("the race did not show up this time")
				}
				return
			}
			if checked.Load() != MaxAttempts {
				t.Fatalf("%d passwords checked, want exactly %d", checked.Load(), MaxAttempts)
			}
		})
	}
}

func TestAttemptWindow(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	for range MaxAttempts {
		Attempt(ctx, pool, "x")
	}
	if wait, _ := Attempt(ctx, pool, "x"); wait <= 0 || wait > AttemptWindow {
		t.Fatalf("x after the limit: wait %v", wait)
	}
	if wait, _ := Attempt(ctx, pool, "y"); wait != 0 {
		t.Fatal("y is blocked by x's attempts")
	}
	// The window passes.
	pool.Exec(ctx, `UPDATE login_attempts SET since = since - make_interval(secs => $1)`, AttemptWindow.Seconds())
	if wait, _ := Attempt(ctx, pool, "x"); wait != 0 {
		t.Error("still blocked after the window")
	}
	var rows int
	pool.QueryRow(ctx, `SELECT count(*) FROM login_attempts`).Scan(&rows)
	if rows != 1 {
		t.Errorf("%d rows left, want y's expired row swept", rows)
	}
	// A successful sign-in clears the count.
	ClearAttempts(ctx, pool, "x")
	for range MaxAttempts {
		if wait, _ := Attempt(ctx, pool, "x"); wait != 0 {
			t.Fatal("blocked after ClearAttempts")
		}
	}
}

func TestRoles(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	if _, err := Create(ctx, pool, "a@example.com", "", "admin", "long enough password"); !errors.Is(err, ErrBadRole) {
		t.Fatalf("unknown role: %v", err)
	}
	Create(ctx, pool, "v@example.com", "", Viewer, "long enough password")
	_, token, _ := Login(ctx, pool, "v@example.com", "long enough password")
	if u, _ := ForSession(ctx, pool, token); u.Role != Viewer {
		t.Fatalf("role %q, want viewer", u.Role)
	}
	if err := SetRole(ctx, pool, "V@example.com", Operator); err != nil {
		t.Fatal(err)
	}
	// Takes effect on the open session.
	if u, _ := ForSession(ctx, pool, token); u.Role != Operator {
		t.Fatalf("after SetRole: %q, want operator", u.Role)
	}
	if err := SetRole(ctx, pool, "nobody@example.com", Viewer); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}
}
