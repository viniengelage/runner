package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"time"
)

type Config struct {
	DatabaseURL       string
	Schema            string
	HTTPAddr          string
	WorkerConcurrency int
	PollInterval      time.Duration
	ShutdownTimeout   time.Duration
	DispatchTimeout   time.Duration
	LeaseDuration     time.Duration
	MetricsToken      string
	// PprofAddr, when set, serves net/http/pprof there, on its own listener so
	// it never shares the API's port. Meant for localhost while profiling.
	PprofAddr string
}

var schemaName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

func Load() (Config, error) {
	c := Config{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		Schema:      envOr("RUNNER_SCHEMA", "runner"),
		HTTPAddr:    envOr("RUNNER_HTTP_ADDR", ":8080"),
		// Empty: /metrics is open, like most Prometheus targets on a private network.
		MetricsToken: os.Getenv("RUNNER_METRICS_TOKEN"),
		PprofAddr:    os.Getenv("RUNNER_PPROF_ADDR"),
	}
	var errs []error
	c.WorkerConcurrency, errs = intEnv("RUNNER_WORKER_CONCURRENCY", 10, errs)
	c.PollInterval, errs = durationEnv("RUNNER_POLL_INTERVAL", 2*time.Second, errs)
	c.ShutdownTimeout, errs = durationEnv("RUNNER_SHUTDOWN_TIMEOUT", 30*time.Second, errs)
	c.DispatchTimeout, errs = durationEnv("RUNNER_DISPATCH_TIMEOUT", 30*time.Second, errs)
	c.LeaseDuration, errs = durationEnv("RUNNER_LEASE_DURATION", 30*time.Second, errs)

	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if !schemaName.MatchString(c.Schema) {
		errs = append(errs, fmt.Errorf("RUNNER_SCHEMA %q must be a lowercase Postgres identifier", c.Schema))
	}
	if c.LeaseDuration < time.Second {
		errs = append(errs, errors.New("RUNNER_LEASE_DURATION must be at least 1s"))
	}
	if c.WorkerConcurrency < 1 {
		errs = append(errs, errors.New("RUNNER_WORKER_CONCURRENCY must be at least 1"))
	}
	return c, errors.Join(errs...)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func intEnv(key string, fallback int, errs []error) (int, []error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, errs
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback, append(errs, fmt.Errorf("%s: %q is not an integer", key, v))
	}
	return n, errs
}

func durationEnv(key string, fallback time.Duration, errs []error) (time.Duration, []error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, errs
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback, append(errs, fmt.Errorf("%s: %q is not a duration like 500ms or 30s", key, v))
	}
	return d, errs
}
