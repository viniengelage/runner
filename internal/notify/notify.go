// Package notify tells the parts of the runner that something changed, so
// they stop asking the database on a timer: workers wake when a job is ready,
// and the dashboard refreshes when a job changes.
//
// Inside one process a publish reaches every subscriber at once. Other
// instances hear about it through Postgres NOTIFY, but never from inside a
// job's transaction: NOTIFY takes a global lock at commit, and a trigger on
// jobs cut enqueue throughput by 43% (docs/notes/phase-10.md). Instead each
// topic sends at most one pg_notify per interval, in its own tiny transaction.
package notify

import (
	"context"
	"crypto/rand"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Topic string

const (
	// Ready: a job may be claimable now (enqueued, retried by hand, reaped).
	Ready Topic = "ready"
	// Changed: some job changed state; the dashboard refreshes.
	Changed Topic = "changed"
)

// How often each topic may reach other instances. A worker elsewhere learns
// about a new job at most this late; the next poll is the fallback anyway.
var intervals = map[Topic]time.Duration{Ready: 25 * time.Millisecond, Changed: 250 * time.Millisecond}

const channelPrefix = "runner_"

type Hub struct {
	pool   *pgxpool.Pool
	schema string
	id     string // tells our own notifications apart when they come back
	logger *slog.Logger

	mu     sync.Mutex
	subs   map[Topic]map[chan struct{}]struct{}
	remote map[Topic]*throttle
}

type throttle struct {
	last    time.Time
	pending bool
}

func New(pool *pgxpool.Pool, schema string, logger *slog.Logger) *Hub {
	return &Hub{
		pool:   pool,
		schema: schema,
		id:     rand.Text()[:10],
		logger: logger,
		subs:   map[Topic]map[chan struct{}]struct{}{},
		remote: map[Topic]*throttle{Ready: {}, Changed: {}},
	}
}

// Subscribe returns a channel that receives after each publish of topic.
// Publishes that arrive while the subscriber is busy collapse into one.
func (h *Hub) Subscribe(topic Topic) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.subs[topic] == nil {
		h.subs[topic] = map[chan struct{}]struct{}{}
	}
	h.subs[topic][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[topic], ch)
		h.mu.Unlock()
	}
}

// Publish wakes local subscribers now and tells other instances soon. Safe on
// a nil Hub, so stores and tests can run without one.
func (h *Hub) Publish(topic Topic) {
	if h == nil {
		return
	}
	h.deliver(topic)
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.remote[topic]
	if t == nil || t.pending {
		return
	}
	t.pending = true
	wait := time.Until(t.last.Add(intervals[topic]))
	time.AfterFunc(max(wait, 0), func() { h.sendRemote(topic) })
}

// timerHorizon caps PublishAt: past it, the regular poll is soon enough, and
// a backlog of jobs delayed by days should not each hold a timer.
const timerHorizon = 10 * time.Minute

// PublishAt publishes topic when at arrives: a retry backoff ends, a delayed
// job becomes due. Nobody else would announce that moment.
func (h *Hub) PublishAt(topic Topic, at time.Time) {
	if h == nil {
		return
	}
	wait := time.Until(at)
	if wait <= 0 {
		h.Publish(topic)
		return
	}
	if wait <= timerHorizon {
		time.AfterFunc(wait, func() { h.Publish(topic) })
	}
}

func (h *Hub) deliver(topic Topic) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[topic] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (h *Hub) sendRemote(topic Topic) {
	h.mu.Lock()
	t := h.remote[topic]
	t.pending = false
	t.last = time.Now()
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := h.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, channelPrefix+string(topic), h.schema+"|"+h.id); err != nil {
		h.logger.Debug("notify failed; other instances will rely on polling", "topic", topic, "err", err)
	}
}

// Listen relays notifications from other instances until ctx ends. It holds
// one connection outside the pool and reconnects if it drops; while it is
// down, workers and the dashboard fall back to polling.
func (h *Hub) Listen(ctx context.Context) error {
	backoff := time.Second
	for ctx.Err() == nil {
		err := h.listenOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}
		h.logger.Warn("notify listener lost its connection, retrying", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
	return nil
}

func (h *Hub) listenOnce(ctx context.Context) error {
	conn, err := pgx.ConnectConfig(ctx, h.pool.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	for topic := range h.remote {
		if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{channelPrefix + string(topic)}.Sanitize()); err != nil {
			return err
		}
	}
	// Anything published while we were not listening is lost: wake everyone
	// once, so nothing waits for the next poll.
	for topic := range h.remote {
		h.deliver(topic)
	}
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		// Several runners (and the tests) can share a database, one schema
		// each: only our schema's notifications matter, and not our own.
		schema, from, _ := strings.Cut(n.Payload, "|")
		if schema != h.schema || from == h.id {
			continue
		}
		h.deliver(Topic(strings.TrimPrefix(n.Channel, channelPrefix)))
	}
}
