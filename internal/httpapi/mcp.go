package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

// The MCP server lets agents read the docs and, with a project's API key,
// look at and operate that project: the same rights as the /v1 API, through
// tools an agent can discover. Without a key only the docs tools exist.
//
// Stateless Streamable HTTP: every POST stands alone, so any instance can
// answer it and there are no sessions to keep or expire.
func mcpHandler(d Deps) http.Handler {
	cache := mcp.NewSchemaCache()
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		pid, _ := r.Context().Value(projectIDKey).(string)
		return newMCPServer(d, pid, cache)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || key == "" {
			h.ServeHTTP(w, r)
			return
		}
		// A key that is wrong fails loudly: quietly dropping to docs-only
		// would look like a project without queues.
		pid, err := projects.ProjectIDForKey(r.Context(), d.Pool, key)
		if errors.Is(err, projects.ErrUnknownKey) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid API key")
			return
		}
		if err != nil {
			internalError(w, d.Logger, err)
			return
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), projectIDKey, pid)))
	})
}

const mcpInstructions = `runner runs background jobs for apps: queues, retries with backoff, idempotency, delayed jobs, cron schedules, per-queue limits and durable multi-step jobs. It stores jobs in Postgres and delivers each one as a signed HTTP POST to the project's endpoint.

Docs tools (search_docs, read_doc, list_docs) work without a key; pages exist in Portuguese ("pt", the default) and English ("en").
With a project's API key, the other tools see and change only that project. To investigate a problem, start with queue_stats and failure_summary, then list_jobs and get_job for the details (attempt history, errors, steps). enqueue_job, cancel_job, retry_job and configure_queue change things: confirm with the user first.`

func newMCPServer(d Deps, projectID string, cache *mcp.SchemaCache) *mcp.Server {
	opts := &mcp.ServerOptions{Instructions: mcpInstructions, SchemaCache: cache}
	if projectID != "" {
		// The tool list depends on the key: no shared cache may serve it to
		// someone else.
		opts.SetCacheable = func(_ context.Context, _ mcp.Request, c *mcp.Cacheable) { c.CacheScope = "private" }
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "runner", Version: d.Version}, opts)
	if d.Docs != nil {
		addDocsTools(s, d)
	}
	if projectID != "" {
		addProjectTools(s, d, projectID)
	}
	return s
}

// textJSON is every tool's answer: indented JSON as text, which any client
// shows and any model reads.
func textJSON(v any) (*mcp.CallToolResult, any, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
}

var (
	readOnly    = &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(false)}
	notDestroy  = new(false)
	destructive = new(true)
)

type langIn struct {
	Lang string `json:"lang,omitempty" jsonschema:"page language: pt (default) or en"`
}

func addDocsTools(s *mcp.Server, d Deps) {
	mcp.AddTool(s, &mcp.Tool{Name: "list_docs", Description: "List the runner documentation pages (path, title, description).", Annotations: readOnly},
		func(_ context.Context, _ *mcp.CallToolRequest, in langIn) (*mcp.CallToolResult, any, error) {
			return textJSON(d.Docs.List(in.Lang))
		})

	type searchIn struct {
		Query string `json:"query" jsonschema:"words to look for; accents and case are ignored"`
		Lang  string `json:"lang,omitempty" jsonschema:"page language: pt (default) or en"`
		Limit int    `json:"limit,omitempty" jsonschema:"most results, 1 to 20 (default 5)"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "search_docs", Description: "Search the runner documentation. Returns the best pages with the passage that matched; read one with read_doc.", Annotations: readOnly},
		func(_ context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
			limit := in.Limit
			if limit < 1 || limit > 20 {
				limit = 5
			}
			type hit struct {
				Path    string `json:"path"`
				Title   string `json:"title"`
				Snippet string `json:"snippet"`
			}
			out := []hit{}
			for _, h := range d.Docs.Search(in.Query, in.Lang, limit) {
				out = append(out, hit{h.Path, h.Title, h.Snippet})
			}
			return textJSON(out)
		})

	type readIn struct {
		Path string `json:"path" jsonschema:"page path from list_docs or search_docs, e.g. guias/passos; empty for the introduction"`
		Lang string `json:"lang,omitempty" jsonschema:"page language: pt (default) or en"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "read_doc", Description: "Read a whole documentation page as Markdown.", Annotations: readOnly},
		func(_ context.Context, _ *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, any, error) {
			p, ok := d.Docs.Get(in.Path, in.Lang)
			if !ok {
				return nil, nil, fmt.Errorf("no page %q; list_docs shows the paths", in.Path)
			}
			text := "# " + p.Title + "\n\n" + p.Description + "\n\n" + p.Body
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
		})
}

// jobLine is a job as a list shows it: enough to pick one for get_job.
type jobLine struct {
	ID         string     `json:"id"`
	Queue      string     `json:"queue"`
	State      string     `json:"state"`
	Attempt    string     `json:"attempt"` // "2/3": attempts of the current step, of max
	LastError  *string    `json:"last_error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	RunAt      time.Time  `json:"run_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

func lineOf(j queue.Job) jobLine {
	return jobLine{j.ID, j.Queue, j.State, fmt.Sprintf("%d/%d", j.Attempt(), j.MaxAttempts), j.LastError, j.CreatedAt, j.RunAt, j.FinishedAt}
}

func addProjectTools(s *mcp.Server, d Deps, projectID string) {
	store := d.Store

	mcp.AddTool(s, &mcp.Tool{Name: "queue_stats", Description: "This project's queues now: running, pending, retrying, final failures in the last hour, and limits (concurrency, per key, rate).", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			stats, err := store.QueueStats(ctx, projectID)
			if err != nil {
				return nil, nil, err
			}
			return textJSON(stats)
		})

	type listIn struct {
		State string `json:"state,omitempty" jsonschema:"pending, running, completed, failed or cancelled; empty for all"`
		Queue string `json:"queue,omitempty" jsonschema:"only this queue"`
		Limit int    `json:"limit,omitempty" jsonschema:"most jobs, 1 to 100 (default 20)"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "list_jobs", Description: "List this project's jobs, newest first. Failed jobs are the dead letter: they wait for retry_job.", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, any, error) {
			switch in.State {
			case "", queue.StatePending, queue.StateRunning, queue.StateCompleted, queue.StateFailed, queue.StateCancelled:
			default:
				return nil, nil, fmt.Errorf("unknown state %q", in.State)
			}
			if in.Limit < 1 || in.Limit > 100 {
				in.Limit = 20
			}
			jobs, err := store.List(ctx, projectID, queue.JobFilter{State: in.State, Queue: in.Queue, Limit: in.Limit})
			if err != nil {
				return nil, nil, err
			}
			out := make([]jobLine, len(jobs))
			for i, j := range jobs {
				out[i] = lineOf(j)
			}
			return textJSON(out)
		})

	type idIn struct {
		ID string `json:"id" jsonschema:"the job id"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "get_job", Description: "One job in full: payload, options, every attempt with its error and duration, and its durable steps.", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, any, error) {
			job, err := store.Get(ctx, projectID, in.ID)
			if err != nil {
				return nil, nil, notFound(err)
			}
			history, err := store.Attempts(ctx, job.ID)
			if err != nil {
				return nil, nil, err
			}
			steps, err := store.Steps(ctx, job.ID)
			if err != nil {
				return nil, nil, err
			}
			return textJSON(struct {
				queue.Job
				Attempt string          `json:"attempt_of_step"`
				History []queue.Attempt `json:"history"`
				Steps   []queue.Step    `json:"steps"`
			}{job, fmt.Sprintf("%d/%d", job.Attempt(), job.MaxAttempts), history, steps})
		})

	type failIn struct {
		Hours int `json:"hours,omitempty" jsonschema:"look back this many hours, 1 to 720 (default 24)"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "failure_summary", Description: "Final failures grouped by queue and error, most frequent first, with the latest job of each group. The quickest way to see what is breaking.", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in failIn) (*mcp.CallToolResult, any, error) {
			if in.Hours < 1 || in.Hours > 720 {
				in.Hours = 24
			}
			f, err := store.Failures(ctx, projectID, time.Duration(in.Hours)*time.Hour, 50)
			if err != nil {
				return nil, nil, err
			}
			return textJSON(f)
		})

	if d.Schedules != nil {
		mcp.AddTool(s, &mcp.Tool{Name: "list_schedules", Description: "This project's cron schedules: cron, time zone, next run and how the last run ended.", Annotations: readOnly},
			func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				all, err := d.Schedules.ListAll(ctx)
				if err != nil {
					return nil, nil, err
				}
				type line struct {
					Key, Queue, Cron, Timezone string
					Payload                    json.RawMessage
					Next                       []time.Time `json:"next_runs"`
					LastState                  *string     `json:"last_state"`
					LastJobID                  *string     `json:"last_job_id"`
					LastAt                     *time.Time  `json:"last_at"`
				}
				out := []line{}
				for _, f := range all {
					if f.ProjectID == projectID {
						out = append(out, line{f.Key, f.Queue, f.Cron, f.Timezone, f.Payload, f.Upcoming(3), f.LastState, f.LastJobID, f.LastAt})
					}
				}
				return textJSON(out)
			})
	}

	type enqueueIn struct {
		Queue          string  `json:"queue" jsonschema:"queue name: lowercase letters, digits, '.', '_' or '-'"`
		Payload        any     `json:"payload,omitempty" jsonschema:"the job's JSON payload (default {})"`
		RunAt          string  `json:"run_at,omitempty" jsonschema:"RFC 3339 time with offset; the job does not run before it"`
		DelayMS        *int64  `json:"delay_ms,omitempty" jsonschema:"run after this many milliseconds instead of run_at"`
		MaxAttempts    *int    `json:"max_attempts,omitempty" jsonschema:"attempts in total, 1 to 100 (default 3)"`
		RetryDelayMS   *int    `json:"retry_delay_ms,omitempty" jsonschema:"base of the exponential backoff in ms (default 1000)"`
		TimeoutMS      *int    `json:"timeout_ms,omitempty" jsonschema:"how long each attempt may take, 100 to 900000 ms"`
		IdempotencyKey *string `json:"idempotency_key,omitempty" jsonschema:"repeating with the same key returns the same job instead of a new one"`
		DedupKey       *string `json:"dedup_key,omitempty" jsonschema:"while a job of this queue with this key is unfinished, return it instead"`
		DedupWindowMS  *int64  `json:"dedup_window_ms,omitempty" jsonschema:"with dedup_key: also return a job created within this window"`
		ConcurrencyKey *string `json:"concurrency_key,omitempty" jsonschema:"groups jobs for the queue's per-key limit"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "enqueue_job", Description: "Enqueue a job in this project. The runner delivers it to the project's endpoint, now or at run_at.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: notDestroy, OpenWorldHint: new(true)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in enqueueIn) (*mcp.CallToolResult, any, error) {
			req := enqueueRequest{Queue: in.Queue, DelayMS: in.DelayMS, Options: queue.Options{
				MaxAttempts: in.MaxAttempts, RetryDelayMS: in.RetryDelayMS, TimeoutMS: in.TimeoutMS,
				IdempotencyKey: in.IdempotencyKey, DedupKey: in.DedupKey, DedupWindowMS: in.DedupWindowMS, ConcurrencyKey: in.ConcurrencyKey,
			}}
			if in.Payload != nil {
				b, err := json.Marshal(in.Payload)
				if err != nil {
					return nil, nil, err
				}
				req.Payload = b
			}
			if in.RunAt != "" {
				t, err := time.Parse(time.RFC3339, in.RunAt)
				if err != nil {
					return nil, nil, fmt.Errorf("run_at must be RFC 3339, like 2026-12-12T09:00:00-03:00")
				}
				req.RunAt = &t
			}
			if _, msg := req.check(); msg != "" {
				return nil, nil, errors.New(msg)
			}
			job, created, err := store.Enqueue(ctx, projectID, req.Queue, req.Payload, req.Options)
			if errors.Is(err, queue.ErrKeyReused) {
				return nil, nil, fmt.Errorf("this idempotency_key was already used with a different queue or payload (job %s)", job.ID)
			}
			if err != nil {
				return nil, nil, err
			}
			outcome := "created"
			if !created {
				outcome = "existing job returned (idempotency or dedup key)"
			}
			return textJSON(struct {
				Outcome string `json:"outcome"`
				jobLine
			}{outcome, lineOf(job)})
		})

	transition := func(name, desc string, op func(context.Context, string, string) (queue.Job, error), destroy *bool) {
		mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc, Annotations: &mcp.ToolAnnotations{DestructiveHint: destroy, OpenWorldHint: new(true)}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, any, error) {
				job, err := op(ctx, projectID, in.ID)
				if errors.Is(err, queue.ErrConflict) {
					return nil, nil, errors.New("cancel works on pending or running jobs; retry works on failed or cancelled jobs")
				}
				if err != nil {
					return nil, nil, notFound(err)
				}
				return textJSON(lineOf(job))
			})
	}
	transition("cancel_job", "Cancel a pending or running job. A running attempt is not interrupted, but its result is discarded and it is not retried.", store.Cancel, destructive)
	transition("retry_job", "Give a failed or cancelled job one more attempt, now.", store.Requeue, notDestroy)

	type rate struct {
		Limit    int `json:"limit" jsonschema:"jobs started per period, 1 to 1000000"`
		PeriodMS int `json:"period_ms" jsonschema:"period in ms, 1000 to 86400000"`
	}
	type configureIn struct {
		Queue          string   `json:"queue" jsonschema:"the queue name"`
		Concurrency    *int     `json:"concurrency,omitempty" jsonschema:"at most this many running at once, across all instances (1 to 10000)"`
		KeyConcurrency *int     `json:"key_concurrency,omitempty" jsonschema:"at most this many running at once per concurrency_key (1 to 10000)"`
		RateLimit      *rate    `json:"rate_limit,omitempty" jsonschema:"at most limit jobs started per period_ms (token bucket)"`
		Remove         []string `json:"remove,omitempty" jsonschema:"limits to remove: concurrency, key_concurrency, rate_limit"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "configure_queue", Description: "Change a queue's limits. Only the fields given change; list fields in remove to drop a limit. Lowering a limit does not stop running jobs.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: notDestroy, IdempotentHint: true, OpenWorldHint: new(true)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in configureIn) (*mcp.CallToolResult, any, error) {
			if !queuePattern.MatchString(in.Queue) {
				return nil, nil, errors.New("queue must be lowercase letters, digits, '.', '_' or '-', up to 64 characters")
			}
			// Built as the PUT /v1/queues body, so both take the same checks.
			body := map[string]any{}
			if in.Concurrency != nil {
				body["concurrency"] = *in.Concurrency
			}
			if in.KeyConcurrency != nil {
				body["key_concurrency"] = *in.KeyConcurrency
			}
			if in.RateLimit != nil {
				body["rate_limit"] = in.RateLimit
			}
			for _, f := range in.Remove {
				if _, set := body[f]; set {
					return nil, nil, fmt.Errorf("%s is both set and removed", f)
				}
				body[f] = nil
			}
			if len(body) == 0 {
				return nil, nil, errors.New("nothing to change")
			}
			raw, _ := json.Marshal(body)
			change, msg := decodeQueueChange(strings.NewReader(string(raw)))
			if msg != "" {
				return nil, nil, errors.New(msg)
			}
			q, err := store.ConfigureQueue(ctx, projectID, in.Queue, change)
			if err != nil {
				return nil, nil, err
			}
			return textJSON(q)
		})
}

func notFound(err error) error {
	if errors.Is(err, queue.ErrNotFound) {
		return errors.New("no job with this id in this project")
	}
	return err
}
