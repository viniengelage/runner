package httpapi

import (
	"bufio"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/viniengelage/runner/internal/db/dbtest"
	"github.com/viniengelage/runner/internal/notify"
	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/queue"
)

func TestEventStream(t *testing.T) {
	pool := dbtest.NewSchema(t)
	ctx := t.Context()
	quietLog := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := notify.New(pool, "unused", quietLog)
	store := queue.NewStore(pool).WithNotify(hub)
	stop := make(chan struct{})
	srv := httptest.NewServer(NewHandler(Deps{Pool: pool, Store: store, Logger: quietLog, Hub: hub, Stop: stop}))
	defer srv.Close()
	c := signedIn(t, srv.URL, pool)
	p, _, _ := projects.Create(ctx, pool, "app", "", "")

	resp, err := c.Get(srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	if _, _, err := store.Enqueue(ctx, p.ID, "q", json.RawMessage(`{}`), queue.Options{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for got := false; !got; {
		select {
		case l := <-lines:
			got = strings.HasPrefix(l, "event: changed")
		case <-deadline:
			t.Fatal("no changed event within 2s of an enqueue")
		}
	}

	// Shutdown ends the stream instead of holding the server open.
	close(stop)
	select {
	case _, open := <-lines:
		for open {
			_, open = <-lines
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream still open after Stop")
	}

	anon, _ := http.Get(srv.URL + "/api/events")
	if anon.StatusCode != 401 {
		t.Errorf("events without a session: %d", anon.StatusCode)
	}
}
