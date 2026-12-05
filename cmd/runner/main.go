package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"
	// Embeds the timezone database, so schedules with a timezone work even in
	// a minimal container image with no /usr/share/zoneinfo.
	_ "time/tzdata"

	"golang.org/x/sync/errgroup"

	"github.com/viniengelage/runner"
	"github.com/viniengelage/runner/internal/config"
	"github.com/viniengelage/runner/internal/dashboard"
	"github.com/viniengelage/runner/internal/db"
	"github.com/viniengelage/runner/internal/dispatch"
	"github.com/viniengelage/runner/internal/docs"
	"github.com/viniengelage/runner/internal/httpapi"
	"github.com/viniengelage/runner/internal/metrics"
	"github.com/viniengelage/runner/internal/notify"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/schedule"
	"github.com/viniengelage/runner/internal/users"
	"github.com/viniengelage/runner/internal/worker"
)

// version is set at release build time (-ldflags "-X main.version=v1.2.3");
// other builds report the commit Go stamped into the binary.
var version = ""

func buildVersion() string {
	if version != "" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	rev, dirty := "", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	switch {
	case rev == "":
		return "dev"
	case dirty:
		return "dev-" + rev + "-dirty"
	}
	return "dev-" + rev
}

const usage = `usage: runner <command>

commands:
  serve                        apply migrations, start the HTTP API and the workers
  migrate                      apply pending database migrations and exit
  health                       exit 0 if the local server answers /health (container healthcheck)
  version                      print the version
  project create <slug> [name] [--endpoint URL]
                               create a project and print its API key
  project endpoint <slug> <url> set where the project's jobs are POSTed
                               (an http(s) URL, simulate:// or "" to unset)
  project secret <slug>        print the secret the app uses to verify requests
  user add <email> [name] [--role viewer|operator] [--password-stdin]
                               create a dashboard user (operator by default);
                               without --password-stdin a password is
                               generated and printed
  user role <email> viewer|operator
                               viewers see everything and change nothing
  user password <email> [--password-stdin]
                               set a new password and sign the user out everywhere
  user remove <email>          delete a dashboard user
  user list                    list dashboard users`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	// ctx is cancelled on Ctrl+C or SIGTERM (docker stop): every long-running
	// piece receives it and is expected to finish what it is doing and return.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Logs go to stderr, data to stdout, so `KEY=$(runner project create ...)`
	// captures only the key (docs/notes/phase-6.md).
	// Read here, not in config.Load: the logger exists before the config, so
	// a config error can be logged.
	var level slog.Level
	if v := os.Getenv("RUNNER_LOG_LEVEL"); v != "" {
		if err := level.UnmarshalText([]byte(v)); err != nil {
			fmt.Fprintf(os.Stderr, "RUNNER_LOG_LEVEL: %q is not debug, info, warn or error\n", v)
			os.Exit(2)
		}
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	if err := run(ctx, os.Args[1:], logger); err != nil {
		logger.Error("runner stopped", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, logger *slog.Logger) error {
	switch args[0] {
	case "health":
		return health()
	case "version", "--version", "-v":
		fmt.Println(buildVersion())
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	switch args[0] {
	case "migrate":
		return db.Migrate(ctx, cfg.DatabaseURL, cfg.Schema, logger)
	case "serve":
		return serve(ctx, cfg, logger)
	case "project":
		return project(ctx, cfg, args[1:], logger)
	case "user":
		return user(ctx, cfg, args[1:], logger)
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
	}
}

func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if err := db.Migrate(ctx, cfg.DatabaseURL, cfg.Schema, logger); err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL, cfg.Schema)
	if err != nil {
		return err
	}
	defer pool.Close()

	logger.Info("runner starting", "version", buildVersion(), "schema", cfg.Schema)
	hub := notify.New(pool, cfg.Schema, logger)
	store := queue.NewStore(pool).WithNotify(hub)
	wake, _ := hub.Subscribe(notify.Ready)
	jobMetrics := metrics.New()
	workers := worker.NewPool(store, dispatch.New(pool, cfg.DispatchTimeout, cfg.WorkerConcurrency), worker.Config{
		Concurrency:     cfg.WorkerConcurrency,
		PollInterval:    cfg.PollInterval,
		ShutdownTimeout: cfg.ShutdownTimeout,
		LeaseDuration:   cfg.LeaseDuration,
		Wake:            wake,
		Metrics:         jobMetrics,
	}, logger)
	docSet, err := docs.Load(runner.Docs)
	if err != nil {
		return fmt.Errorf("embedded docs: %w", err)
	}
	handler := httpapi.NewHandler(httpapi.Deps{
		Pool:        pool,
		Store:       store,
		Schedules:   schedule.NewStore(pool),
		Logger:      logger,
		DatabaseURL: cfg.DatabaseURL,
		WorkerID:    workers.ID(),
		Concurrency: cfg.WorkerConcurrency,
		Schema:      cfg.Schema,
		Dashboard:   dashboard.Handler(),
		Hub:         hub,
		Stop:        ctx.Done(),
		Metrics:     jobMetrics,
		Gauges: []metrics.Gauge{
			{Name: "runner_worker_busy", Help: "Jobs this instance is running now.", Value: func() float64 { return float64(workers.Busy()) }},
			{Name: "runner_build_info", Help: "Always 1, labelled with the running version.", Value: func() float64 { return 1 }, Labels: map[string]string{"version": buildVersion()}},
			{Name: "runner_worker_capacity", Help: "Jobs this instance can run at once (RUNNER_WORKER_CONCURRENCY).", Value: func() float64 { return float64(cfg.WorkerConcurrency) }},
		},
		MetricsToken: cfg.MetricsToken,
		Docs:         docSet,
		Version:      buildVersion(),
	})

	// errgroup runs the components and ties their fates: if one fails (say,
	// the port is taken), gctx is cancelled and the other shuts down too.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return httpapi.Serve(gctx, cfg.HTTPAddr, handler, logger) })
	g.Go(func() error { return workers.Run(gctx) })
	g.Go(func() error { return schedule.NewScheduler(pool, logger).WithStore(store).Run(gctx) })
	g.Go(func() error { return hub.Listen(gctx) })
	if cfg.PprofAddr != "" {
		g.Go(func() error { return servePprof(gctx, cfg.PprofAddr, logger) })
	}
	return g.Wait()
}

// servePprof serves the profiler on a listener of its own. The import also
// registers it on http.DefaultServeMux; the API never serves that mux, so
// keep it that way or the profiler shows up on the public port.
func servePprof(ctx context.Context, addr string, logger *slog.Logger) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	logger.Info("pprof listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("pprof: %w", err)
	}
	return nil
}

func project(ctx context.Context, cfg config.Config, args []string, logger *slog.Logger) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: runner project create|endpoint|secret ...")
	}
	if err := db.Migrate(ctx, cfg.DatabaseURL, cfg.Schema, logger); err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL, cfg.Schema)
	if err != nil {
		return err
	}
	defer pool.Close()

	switch cmd, rest := args[0], args[1:]; cmd {
	case "create":
		endpoint, rest := takeFlag(rest, "--endpoint")
		if len(rest) < 1 {
			return fmt.Errorf("usage: runner project create <slug> [name] [--endpoint URL]")
		}
		name := ""
		if len(rest) > 1 {
			name = rest[1]
		}
		p, key, err := projects.Create(ctx, pool, rest[0], name, endpoint)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "project %s created (%s)\n", p.Slug, p.ID)
		if endpoint == "" {
			fmt.Fprintf(os.Stderr, "no endpoint yet: jobs will fail until `runner project endpoint %s <url>`\n", p.Slug)
		}
		fmt.Fprintf(os.Stderr, "signing secret: `runner project secret %s`\nAPI key, shown only once:\n", p.Slug)
		// Only the key goes to stdout, so scripts can capture it with $(...).
		fmt.Println(key)
		return nil

	case "endpoint":
		if len(rest) != 2 {
			return fmt.Errorf("usage: runner project endpoint <slug> <url>")
		}
		if err := projects.SetEndpoint(ctx, pool, rest[0], rest[1]); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "project %s now delivers to %q\n", rest[0], rest[1])
		return nil

	case "secret":
		if len(rest) != 1 {
			return fmt.Errorf("usage: runner project secret <slug>")
		}
		secret, err := projects.Secret(ctx, pool, rest[0])
		if err != nil {
			return err
		}
		fmt.Println(secret)
		return nil

	default:
		return fmt.Errorf("unknown project command %q\n\n%s", cmd, usage)
	}
}

func user(ctx context.Context, cfg config.Config, args []string, logger *slog.Logger) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: runner user add|password|role|remove|list ...")
	}
	if err := db.Migrate(ctx, cfg.DatabaseURL, cfg.Schema, logger); err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL, cfg.Schema)
	if err != nil {
		return err
	}
	defer pool.Close()

	cmd, rest := args[0], args[1:]
	role, rest := takeFlag(rest, "--role")
	if role == "" {
		role = users.Operator
	}
	fromStdin := false
	if i := slices.Index(rest, "--password-stdin"); i >= 0 {
		fromStdin = true
		rest = slices.Delete(rest, i, i+1)
	}
	// password reads it from stdin, or generates one and prints it: the only
	// line on stdout, so `PASS=$(runner user add ...)` works.
	password := func() (string, error) {
		if !fromStdin {
			p := users.GeneratePassword()
			fmt.Fprintln(os.Stderr, "password, shown only once:")
			fmt.Println(p)
			return p, nil
		}
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
		return strings.TrimRight(string(b), "\r\n"), err
	}

	switch cmd {
	case "add":
		if len(rest) < 1 || len(rest) > 2 {
			return fmt.Errorf("usage: runner user add <email> [name] [--role viewer|operator] [--password-stdin]")
		}
		name := ""
		if len(rest) == 2 {
			name = rest[1]
		}
		// Validated before a generated password is printed for nothing.
		if _, err := users.NormalizeEmail(rest[0]); err != nil {
			return err
		}
		if role != users.Viewer && role != users.Operator {
			return users.ErrBadRole
		}
		pw, err := password()
		if err != nil {
			return err
		}
		u, err := users.Create(ctx, pool, rest[0], name, role, pw)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "user %s (%s) created; they can sign in to the dashboard now\n", u.Email, u.Role)
		return nil

	case "role":
		if len(rest) != 2 {
			return fmt.Errorf("usage: runner user role <email> viewer|operator")
		}
		if err := users.SetRole(ctx, pool, rest[0], rest[1]); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "%s is now %s\n", rest[0], rest[1])
		return nil

	case "password":
		if len(rest) != 1 {
			return fmt.Errorf("usage: runner user password <email> [--password-stdin]")
		}
		if _, err := users.NormalizeEmail(rest[0]); err != nil {
			return err
		}
		pw, err := password()
		if err != nil {
			return err
		}
		if err := users.SetPassword(ctx, pool, rest[0], pw); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "password of %s changed; their open sessions were ended\n", rest[0])
		return nil

	case "remove":
		if len(rest) != 1 {
			return fmt.Errorf("usage: runner user remove <email>")
		}
		if err := users.Delete(ctx, pool, rest[0]); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "user %s removed\n", rest[0])
		return nil

	case "list":
		list, err := users.List(ctx, pool)
		if err != nil {
			return err
		}
		for _, u := range list {
			last := "never signed in"
			if u.LastLoginAt != nil {
				last = "last sign-in " + u.LastLoginAt.Local().Format("2006-01-02 15:04")
			}
			fmt.Printf("%s\t%s\t%s\t%s\n", u.Email, u.Name, u.Role, last)
		}
		if len(list) == 0 {
			fmt.Fprintln(os.Stderr, "no users yet: runner user add <email>")
		}
		return nil

	default:
		return fmt.Errorf("unknown user command %q\n\n%s", cmd, usage)
	}
}

// takeFlag removes "--name value" (or "--name=value") from args, wherever it is.
func takeFlag(args []string, name string) (string, []string) {
	var value string
	var rest []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == name && i+1 < len(args):
			value = args[i+1]
			i++
		case strings.HasPrefix(args[i], name+"="):
			value = strings.TrimPrefix(args[i], name+"=")
		default:
			rest = append(rest, args[i])
		}
	}
	return value, rest
}

// health is the container healthcheck: the image has no curl. It reads only
// RUNNER_HTTP_ADDR, so it works without DATABASE_URL in the probe's env.
func health() error {
	addr := os.Getenv("RUNNER_HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/health")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", resp.Status)
	}
	return nil
}
