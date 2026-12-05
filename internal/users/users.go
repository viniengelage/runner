// Package users keeps the people who sign in to the dashboard and their
// sessions. Accounts are created from the terminal (runner user add); the
// dashboard only signs in and out.
package users

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type User struct {
	ID          string     `json:"id"`
	Email       string     `json:"email"`
	Name        string     `json:"name"`
	Role        string     `json:"role"`
	CreatedAt   time.Time  `json:"created_at"`
	LastLoginAt *time.Time `json:"last_login_at"`
}

var (
	ErrNotFound       = errors.New("user not found")
	ErrExists         = errors.New("a user with this email already exists")
	ErrBadCredentials = errors.New("wrong email or password")
	ErrNoSession      = errors.New("no valid session")
	ErrBadRole        = errors.New(`role must be "viewer" or "operator"`)
)

// Roles. A viewer sees everything and changes nothing; an operator can also
// retry and cancel jobs and change queue limits.
const (
	Viewer   = "viewer"
	Operator = "operator"
)

func validRole(r string) error {
	if r != Viewer && r != Operator {
		return ErrBadRole
	}
	return nil
}

const (
	// A session ends after IdleTimeout without requests, and in any case
	// MaxAge after sign-in.
	IdleTimeout = 7 * 24 * time.Hour
	MaxAge      = 30 * 24 * time.Hour

	MinPassword = 12
	maxPassword = 1024
)

// PBKDF2-SHA256 at OWASP's 2023 iteration count (~55 ms on an M1): in the
// standard library, so the runner takes no dependency for it. The count is
// stored with each hash, so raising it later only affects new passwords.
// Tests use fewer: under -race each hash takes over a second.
var iterations = func() int {
	if testing.Testing() {
		return 1_000
	}
	return 600_000
}()

func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(email, '@')
	if at < 1 || at == len(email)-1 || len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
		return "", fmt.Errorf("%q is not an email address", email)
	}
	return email, nil
}

func validPassword(pw string) error {
	if len(pw) < MinPassword {
		return fmt.Errorf("password must have at least %d characters", MinPassword)
	}
	if len(pw) > maxPassword {
		return fmt.Errorf("password must have at most %d characters", maxPassword)
	}
	return nil
}

// GeneratePassword returns 26 random base32 characters (130 bits).
func GeneratePassword() string { return rand.Text() }

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, _ := pbkdf2.Key(sha256.New, pw, salt, iterations, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, enc.EncodeToString(salt), enc.EncodeToString(key))
}

func checkPassword(encoded, pw string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err != nil || err1 != nil || err2 != nil || iter < 1 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash is checked against when the email is unknown, so a wrong email
// takes as long as a wrong password and response times do not reveal which
// accounts exist.
var dummyHash = sync.OnceValue(func() string { return hashPassword(GeneratePassword()) })

const columns = `id, email, name, role, created_at, last_login_at`

func scan(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func Create(ctx context.Context, pool *pgxpool.Pool, email, name, role, password string) (User, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	if err := validRole(role); err != nil {
		return User{}, err
	}
	if err := validPassword(password); err != nil {
		return User{}, err
	}
	if name == "" {
		name = email[:strings.IndexByte(email, '@')]
	}
	u, err := scan(pool.QueryRow(ctx,
		`INSERT INTO users (email, name, role, password_hash) VALUES ($1, $2, $3, $4) RETURNING `+columns,
		email, name, role, hashPassword(password)))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return User{}, ErrExists
	}
	return u, err
}

func List(ctx context.Context, pool *pgxpool.Pool) ([]User, error) {
	rows, err := pool.Query(ctx, `SELECT `+columns+` FROM users ORDER BY email`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (User, error) { return scan(r) })
}

// SetPassword replaces the password and ends every session of the user, so a
// reset also locks out whoever knew the old one.
func SetPassword(ctx context.Context, pool *pgxpool.Pool, email, password string) error {
	email, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	if err := validPassword(password); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `UPDATE users SET password_hash = $2 WHERE email = $1 RETURNING id`, email, hashPassword(password)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id)
		return err
	})
}

// SetRole changes what the user may do. It takes effect on their next
// request: sessions carry no role of their own.
func SetRole(ctx context.Context, pool *pgxpool.Pool, email, role string) error {
	if err := validRole(role); err != nil {
		return err
	}
	email, _ = NormalizeEmail(email)
	tag, err := pool.Exec(ctx, `UPDATE users SET role = $2 WHERE email = $1`, email, role)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Delete removes the user; their sessions go with them (ON DELETE CASCADE).
func Delete(ctx context.Context, pool *pgxpool.Pool, email string) error {
	email, _ = NormalizeEmail(email)
	tag, err := pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Login checks the password and opens a session, returning its token. The
// token is never stored, only its hash.
func Login(ctx context.Context, pool *pgxpool.Pool, email, password string) (User, string, error) {
	email, err := NormalizeEmail(email)
	if err != nil || len(password) > maxPassword {
		checkPassword(dummyHash(), password)
		return User{}, "", ErrBadCredentials
	}
	var u User
	var hash string
	err = pool.QueryRow(ctx, `SELECT `+columns+`, password_hash FROM users WHERE email = $1`, email).
		Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.CreatedAt, &u.LastLoginAt, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		checkPassword(dummyHash(), password)
		return User{}, "", ErrBadCredentials
	}
	if err != nil {
		return User{}, "", err
	}
	if !checkPassword(hash, password) {
		return User{}, "", ErrBadCredentials
	}

	token := rand.Text() + rand.Text()
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Expired sessions are swept here rather than by a background job:
		// sign-ins are rare, and a stale row is harmless until then.
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + make_interval(secs => $3))`,
			tokenHash(token), u.ID, IdleTimeout.Seconds()); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1 RETURNING last_login_at`, u.ID).Scan(&u.LastLoginAt)
	})
	if err != nil {
		return User{}, "", err
	}
	return u, token, nil
}

// ForSession resolves a session token to its user and extends the session.
// The dashboard polls every second, so the extension is written at most once
// a minute per session instead of on every request.
func ForSession(ctx context.Context, pool *pgxpool.Pool, token string) (User, error) {
	if token == "" {
		return User{}, ErrNoSession
	}
	var u User
	var lastSeen time.Time
	err := pool.QueryRow(ctx, `
		SELECT u.id, u.email, u.name, u.role, u.created_at, u.last_login_at, s.last_seen_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, tokenHash(token)).
		Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.CreatedAt, &u.LastLoginAt, &lastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNoSession
	}
	if err != nil {
		return User{}, err
	}
	if time.Since(lastSeen) > time.Minute {
		_, err = pool.Exec(ctx, `
			UPDATE sessions SET last_seen_at = now(),
				expires_at = least(created_at + make_interval(secs => $2), now() + make_interval(secs => $3))
			WHERE token_hash = $1`, tokenHash(token), MaxAge.Seconds(), IdleTimeout.Seconds())
	}
	return u, err
}

func Logout(ctx context.Context, pool *pgxpool.Pool, token string) error {
	_, err := pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash(token))
	return err
}

// Sign-in limit: at most MaxAttempts password checks per email within
// AttemptWindow, counted in Postgres so every instance shares it.
const (
	MaxAttempts   = 10
	AttemptWindow = 15 * time.Minute
)

// Attempt reserves one password check for key (the normalized email) and
// returns how long to wait if the limit is spent. The reservation comes
// before the check, in one statement: counting failures afterwards would let
// parallel guesses all pass the "fewer than 10?" test before any of them is
// counted (TestAttemptsCannotBeRaced). A successful sign-in calls
// ClearAttempts.
func Attempt(ctx context.Context, pool *pgxpool.Pool, key string) (time.Duration, error) {
	var count int
	var leftSecs float64
	err := pool.QueryRow(ctx, `
		INSERT INTO login_attempts AS a (key, count, since) VALUES ($1, 1, now())
		ON CONFLICT (key) DO UPDATE SET
			count = CASE WHEN a.since <= now() - make_interval(secs => $2) THEN 1 ELSE a.count + 1 END,
			since = CASE WHEN a.since <= now() - make_interval(secs => $2) THEN now() ELSE a.since END
		RETURNING count, extract(epoch FROM since + make_interval(secs => $2) - now())`,
		key, AttemptWindow.Seconds()).Scan(&count, &leftSecs)
	if err != nil {
		return 0, err
	}
	if count == 1 {
		// A new window: sweep the expired ones, so guessing addresses does
		// not grow the table without bound.
		_, err = pool.Exec(ctx, `DELETE FROM login_attempts WHERE since <= now() - make_interval(secs => $1)`, AttemptWindow.Seconds())
	}
	if count > MaxAttempts {
		return max(time.Second, time.Duration(leftSecs*float64(time.Second))), err
	}
	return 0, err
}

func ClearAttempts(ctx context.Context, pool *pgxpool.Pool, key string) error {
	_, err := pool.Exec(ctx, `DELETE FROM login_attempts WHERE key = $1`, key)
	return err
}
