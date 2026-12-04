package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

func TestEnqueueIdempotencyOverHTTP(t *testing.T) {
	pool := dbtest.NewSchema(t)
	_, key, _ := projects.Create(t.Context(), pool, "app", "", "")
	srv := httptest.NewServer(NewHandler(Deps{
		Pool: pool, Store: queue.NewStore(pool), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	defer srv.Close()

	post := func(body string, header map[string]string) *http.Response {
		req, _ := http.NewRequest("POST", srv.URL+"/v1/jobs", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	cases := []struct {
		name   string
		body   string
		header map[string]string
		status int
		replay bool
	}{
		{"first", `{"queue":"emails","payload":{"to":"a"},"idempotency_key":"k1"}`, nil, 201, false},
		{"repeat in body", `{"queue":"emails","payload":{"to":"a"},"idempotency_key":"k1"}`, nil, 200, true},
		{"repeat in header", `{"queue":"emails","payload":{"to":"a"}}`, map[string]string{"Idempotency-Key": "k1"}, 200, true},
		{"reused with other payload", `{"queue":"emails","payload":{"to":"b"},"idempotency_key":"k1"}`, nil, 409, false},
		{"header and body differ", `{"payload":{},"idempotency_key":"k1"}`, map[string]string{"Idempotency-Key": "k2"}, 400, false},
		{"empty key", `{"payload":{},"idempotency_key":""}`, nil, 400, false},
	}
	for _, c := range cases {
		resp := post(c.body, c.header)
		if resp.StatusCode != c.status || (resp.Header.Get("Idempotent-Replayed") == "true") != c.replay {
			t.Errorf("%s: status %d replayed=%q, want %d replayed=%v",
				c.name, resp.StatusCode, resp.Header.Get("Idempotent-Replayed"), c.status, c.replay)
		}
	}
}
