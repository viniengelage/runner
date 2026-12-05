package users

import (
	"errors"
	"testing"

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

	if _, err := Create(ctx, pool, "ana@example.com", "", "short"); err == nil {
		t.Error("short password accepted")
	}
	if _, err := Create(ctx, pool, "not-an-email", "", "long enough password"); err == nil {
		t.Error("bad email accepted")
	}
	u, err := Create(ctx, pool, " Ana@Example.com ", "", "long enough password")
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "ana@example.com" || u.Name != "ana" {
		t.Errorf("created %+v, want the email lowercased and the name from it", u)
	}
	if _, err := Create(ctx, pool, "ANA@example.com", "", "long enough password"); !errors.Is(err, ErrExists) {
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
