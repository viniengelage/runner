package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/viniengelage/runner"
	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/docs"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/schedule"
)

type bearer struct{ key string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.key != "" {
		r.Header.Set("Authorization", "Bearer "+b.key)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func mcpConnect(t *testing.T, url, key string) (*mcp.ClientSession, error) {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	return c.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: url + "/mcp", HTTPClient: &http.Client{Transport: bearer{key}}, MaxRetries: -1,
	}, nil)
}

func toolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	res, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// mcpCall runs a tool and returns its text; failed reports a tool error.
func mcpCall(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (text string, failed bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	return text, res.IsError
}

func TestMCP(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	set, err := docs.Load(runner.Docs)
	if err != nil {
		t.Fatal(err)
	}
	_, keyA, _ := projects.Create(ctx, pool, "app-a", "", "")
	_, keyB, _ := projects.Create(ctx, pool, "app-b", "", "")
	srv := httptest.NewServer(NewHandler(Deps{
		Pool: pool, Store: queue.NewStore(pool), Schedules: schedule.NewStore(pool), Docs: set, Version: "test",
		Dashboard: http.NotFoundHandler(),
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	defer srv.Close()

	t.Run("without a key, only the docs", func(t *testing.T) {
		s, err := mcpConnect(t, srv.URL, "")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if names := toolNames(t, s); !slices.Equal(names, []string{"list_docs", "read_doc", "search_docs"}) {
			t.Fatalf("tools %v", names)
		}
		text, failed := mcpCall(t, s, "search_docs", map[string]any{"query": "durable steps sleep", "lang": "en"})
		if failed || !strings.Contains(text, "guias/passos") {
			t.Fatalf("search: %s", text)
		}
		text, failed = mcpCall(t, s, "read_doc", map[string]any{"path": "referencia/protocolo"})
		if failed || !strings.Contains(text, "Runner-Signature") {
			t.Fatalf("read_doc: %.200s", text)
		}
		if _, failed := mcpCall(t, s, "read_doc", map[string]any{"path": "nope"}); !failed {
			t.Fatal("missing page did not fail")
		}
	})

	t.Run("a key's tool list is not publicly cacheable", func(t *testing.T) {
		for key, want := range map[string]string{"": `"cacheScope":"public"`, keyA: `"cacheScope":"private"`} {
			req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if key != "" {
				req.Header.Set("Authorization", "Bearer "+key)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if !strings.Contains(string(body), want) {
				t.Errorf("key %q: want %s in %.200s", key, want, body)
			}
		}
	})

	t.Run("a wrong key is refused", func(t *testing.T) {
		if s, err := mcpConnect(t, srv.URL, "rk_wrong"); err == nil {
			s.Close()
			t.Fatal("connected with a wrong key")
		}
	})

	a, err := mcpConnect(t, srv.URL, keyA)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := mcpConnect(t, srv.URL, keyB)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	t.Run("operate a project", func(t *testing.T) {
		want := []string{"cancel_job", "configure_queue", "enqueue_job", "failure_summary", "get_job", "list_docs", "list_jobs", "list_schedules", "queue_stats", "read_doc", "retry_job", "search_docs"}
		if names := toolNames(t, a); !slices.Equal(names, want) {
			t.Fatalf("tools %v", names)
		}
		text, failed := mcpCall(t, a, "enqueue_job", map[string]any{"queue": "emails", "payload": map[string]any{"to": "ana"}, "idempotency_key": "k1", "max_attempts": 1})
		var got struct {
			Outcome string `json:"outcome"`
			ID      string `json:"id"`
		}
		if json.Unmarshal([]byte(text), &got); failed || got.Outcome != "created" {
			t.Fatalf("enqueue: %s", text)
		}
		if text, _ := mcpCall(t, a, "enqueue_job", map[string]any{"queue": "emails", "payload": map[string]any{"to": "ana"}, "idempotency_key": "k1"}); !strings.Contains(text, "existing job") {
			t.Fatalf("repeat: %s", text)
		}
		if _, failed := mcpCall(t, a, "enqueue_job", map[string]any{"queue": "Bad Name"}); !failed {
			t.Fatal("invalid queue accepted")
		}

		// Fail it for good, as a worker would, then find it the way an agent would.
		store := queue.NewStore(pool)
		jobs, err := store.Claim(ctx, "w", 1, time.Minute)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("claim: %v %d", err, len(jobs))
		}
		if ok, err := store.Fail(ctx, jobs[0], "w", "app answered 500: smtp down"); !ok || err != nil {
			t.Fatalf("fail: %v %v", ok, err)
		}

		if text, _ := mcpCall(t, a, "failure_summary", nil); !strings.Contains(text, "smtp down") || !strings.Contains(text, got.ID) {
			t.Fatalf("failure_summary: %s", text)
		}
		if text, _ := mcpCall(t, a, "list_jobs", map[string]any{"state": "failed"}); !strings.Contains(text, got.ID) {
			t.Fatalf("list_jobs: %s", text)
		}
		if text, _ := mcpCall(t, a, "get_job", map[string]any{"id": got.ID}); !strings.Contains(text, `"history"`) || !strings.Contains(text, "smtp down") {
			t.Fatalf("get_job: %s", text)
		}
		if text, failed := mcpCall(t, a, "retry_job", map[string]any{"id": got.ID}); failed || !strings.Contains(text, `"pending"`) {
			t.Fatalf("retry_job: %s", text)
		}
		if _, failed := mcpCall(t, a, "retry_job", map[string]any{"id": got.ID}); !failed {
			t.Fatal("retrying a pending job did not fail")
		}
		if text, failed := mcpCall(t, a, "configure_queue", map[string]any{"queue": "emails", "concurrency": 2, "rate_limit": map[string]any{"limit": 10, "period_ms": 60000}}); failed || !strings.Contains(text, `"concurrency": 2`) {
			t.Fatalf("configure_queue: %s", text)
		}
		if text, _ := mcpCall(t, a, "queue_stats", nil); !strings.Contains(text, `"rate_limit": 10`) {
			t.Fatalf("queue_stats: %s", text)
		}
		if text, failed := mcpCall(t, a, "configure_queue", map[string]any{"queue": "emails", "remove": []string{"concurrency"}}); failed || !strings.Contains(text, `"concurrency": null`) {
			t.Fatalf("remove: %s", text)
		}
	})

	// A key sees only its project. The store queries filter by project_id;
	// drop that filter and project B lists and touches A's jobs.
	t.Run("projects are isolated", func(t *testing.T) {
		jobs, err := queue.NewStore(pool).Recent(ctx, "", 10)
		if err != nil || len(jobs) == 0 {
			t.Fatalf("recent: %v %d", err, len(jobs))
		}
		id := jobs[0].ID
		for _, tool := range []string{"get_job", "cancel_job", "retry_job"} {
			if text, failed := mcpCall(t, b, tool, map[string]any{"id": id}); !failed {
				t.Errorf("%s on another project's job: %s", tool, text)
			}
		}
		for _, tool := range []string{"list_jobs", "failure_summary", "queue_stats"} {
			if text, _ := mcpCall(t, b, tool, nil); strings.Contains(text, id) || strings.Contains(text, "emails") {
				t.Errorf("%s shows another project's data: %s", tool, text)
			}
		}
	})
}
