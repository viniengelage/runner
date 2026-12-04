package projects

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Project struct {
	ID        string    `json:"id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

var (
	ErrUnknownKey = errors.New("unknown api key")
	slugPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
)

const keyPrefix = "rk_"

// SimulateEndpoint routes a project's jobs to the in-process fake handler
// instead of an HTTP call. Used by the dashboard playground and demos.
const SimulateEndpoint = "simulate://"

var ErrNotFound = errors.New("project not found")

// ValidateEndpoint accepts "" (not configured), simulate:// or an absolute
// http(s) URL.
func ValidateEndpoint(endpoint string) error {
	if endpoint == "" || endpoint == SimulateEndpoint {
		return nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("endpoint %q must be an http(s) URL or %s", endpoint, SimulateEndpoint)
	}
	return nil
}

// Create inserts a project and its first API key, returning the key in clear
// text. It is never stored, so this is the only time it can be shown.
func Create(ctx context.Context, pool *pgxpool.Pool, slug, name, endpoint string) (Project, string, error) {
	if !slugPattern.MatchString(slug) {
		return Project{}, "", fmt.Errorf("slug %q must be lowercase letters, digits and dashes", slug)
	}
	if err := ValidateEndpoint(endpoint); err != nil {
		return Project{}, "", err
	}
	if name == "" {
		name = slug
	}

	key := keyPrefix + rand.Text()
	hash := sha256.Sum256([]byte(key))

	var p Project
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO projects (slug, name, endpoint_url) VALUES ($1, $2, NULLIF($3, '')) RETURNING id, slug, name, created_at`,
			slug, name, endpoint,
		).Scan(&p.ID, &p.Slug, &p.Name, &p.CreatedAt)
		if err != nil {
			return fmt.Errorf("insert project: %w", err)
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO api_keys (project_id, key_hash, prefix) VALUES ($1, $2, $3)`,
			p.ID, hash[:], key[:len(keyPrefix)+6],
		)
		if err != nil {
			return fmt.Errorf("insert api key: %w", err)
		}
		return nil
	})
	return p, key, err
}

// ProjectIDForKey resolves an API key to its project. Keys are long random
// strings, so a fast hash is enough: there is nothing to brute-force.
func ProjectIDForKey(ctx context.Context, pool *pgxpool.Pool, key string) (string, error) {
	hash := sha256.Sum256([]byte(key))
	var projectID string
	err := pool.QueryRow(ctx, `SELECT project_id FROM api_keys WHERE key_hash = $1`, hash[:]).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnknownKey
	}
	return projectID, err
}

// Target is where and how to deliver a project's jobs.
type Target struct {
	Endpoint string // "" when not configured
	Secret   string
}

func TargetOf(ctx context.Context, pool *pgxpool.Pool, projectID string) (Target, error) {
	var t Target
	err := pool.QueryRow(ctx,
		`SELECT coalesce(endpoint_url, ''), signing_secret FROM projects WHERE id = $1`, projectID,
	).Scan(&t.Endpoint, &t.Secret)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func SetEndpoint(ctx context.Context, pool *pgxpool.Pool, slug, endpoint string) error {
	if err := ValidateEndpoint(endpoint); err != nil {
		return err
	}
	tag, err := pool.Exec(ctx, `UPDATE projects SET endpoint_url = NULLIF($2, '') WHERE slug = $1`, slug, endpoint)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Secret returns the signing secret. It can be read again at any time (it is
// not a password: the runner needs it in clear text to sign).
func Secret(ctx context.Context, pool *pgxpool.Pool, slug string) (string, error) {
	var s string
	err := pool.QueryRow(ctx, `SELECT signing_secret FROM projects WHERE slug = $1`, slug).Scan(&s)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return s, err
}

type Summary struct {
	ID        string    `db:"id" json:"id"`
	Slug      string    `db:"slug" json:"slug"`
	Name      string    `db:"name" json:"name"`
	Endpoint  *string   `db:"endpoint_url" json:"endpoint_url"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	Jobs      int       `db:"jobs" json:"jobs"`
}

func List(ctx context.Context, pool *pgxpool.Pool) ([]Summary, error) {
	rows, err := pool.Query(ctx, `
		SELECT p.id, p.slug, p.name, p.endpoint_url, p.created_at, count(j.id) AS jobs
		FROM projects p LEFT JOIN jobs j ON j.project_id = p.id
		GROUP BY p.id
		ORDER BY p.created_at DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Summary])
}
