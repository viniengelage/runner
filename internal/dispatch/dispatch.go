// Package dispatch delivers jobs to the project's app: a signed HTTP POST to
// its endpoint (docs/protocol.md). It is the worker.Handler used in production.
package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/viniengelage/runner/internal/projects"
	"github.com/viniengelage/runner/internal/protocol"
	"github.com/viniengelage/runner/internal/queue"
	"github.com/viniengelage/runner/internal/worker"
)

var ErrNoEndpoint = errors.New("project has no endpoint configured (runner project endpoint <slug> <url>)")

// HTTPError is a response outside 2xx.
type HTTPError struct {
	Status     int
	Body       string
	retryAfter time.Duration
}

// Retryable: a 5xx, 408 or 429 may pass next time; any other 4xx (or a 3xx)
// means the request itself is wrong, and sending it again changes nothing.
// This is how the app says "don't retry": answer 4xx.
func (e *HTTPError) Retryable() bool {
	return e.Status >= 500 || e.Status == http.StatusRequestTimeout || e.Status == http.StatusTooManyRequests
}

// RetryAfter is the app's own Retry-After header, if it sent one.
func (e *HTTPError) RetryAfter() time.Duration { return e.retryAfter }

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("app answered %d", e.Status)
	}
	return fmt.Sprintf("app answered %d: %s", e.Status, e.Body)
}

// TimeoutError means the app did not answer in time. The important part: the
// app may have done the work anyway. The runner cannot tell (docs/notes/phase-2.md).
type TimeoutError struct{ After time.Duration }

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("no answer within %s (the app may still have run the job)", e.After)
}

type Dispatcher struct {
	pool     *pgxpool.Pool
	client   *http.Client
	timeout  time.Duration
	simulate worker.Handler
	now      func() time.Time

	targetsMu sync.Mutex
	targets   map[string]cachedTarget // by project id
}

type cachedTarget struct {
	projects.Target
	at time.Time
}

// targetTTL is how long a project's endpoint and secret are reused before
// being read again: a change made with `runner project endpoint` reaches
// every instance within this time.
const targetTTL = time.Second

// New makes a dispatcher for a pool of concurrency workers.
func New(pool *pgxpool.Pool, timeout time.Duration, concurrency int) *Dispatcher {
	// http.DefaultTransport keeps 2 idle connections per host. With more
	// workers than that calling the same app, every round closes the extra
	// connections and opens new ones: thousands of sockets in TIME_WAIT and a
	// TCP handshake per job (docs/study chapter 16, step 1).
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = max(concurrency, 2)
	transport.MaxIdleConns = max(concurrency, transport.MaxIdleConns)
	return &Dispatcher{
		pool: pool,
		client: &http.Client{
			Transport: transport,
			// Redirects are not followed: the signature was made for this URL, and
			// a redirect is more often a misconfigured endpoint (http→https, a
			// login page) than something the job should go through.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		timeout:  timeout,
		simulate: worker.Simulate{},
		now:      time.Now,
		targets:  map[string]cachedTarget{},
	}
}

// target reads where to deliver the project's jobs, at most once per
// targetTTL. Reading it for every job was a round trip per job that took
// longer than the query itself (docs/study chapter 16).
func (d *Dispatcher) target(ctx context.Context, projectID string) (projects.Target, error) {
	d.targetsMu.Lock()
	c, ok := d.targets[projectID]
	d.targetsMu.Unlock()
	if ok && time.Since(c.at) < targetTTL {
		return c.Target, nil
	}
	t, err := projects.TargetOf(ctx, d.pool, projectID)
	if err != nil {
		return t, err
	}
	d.targetsMu.Lock()
	d.targets[projectID] = cachedTarget{t, time.Now()}
	d.targetsMu.Unlock()
	return t, nil
}

const (
	maxErrorBody = 1 << 10  // kept in last_error
	maxDrain     = 64 << 10 // read and dropped so the connection can be reused
)

func (d *Dispatcher) Handle(ctx context.Context, job queue.Job) error {
	target, err := d.target(ctx, job.ProjectID)
	if err != nil {
		return fmt.Errorf("load project: %w", err)
	}
	switch target.Endpoint {
	case "":
		return ErrNoEndpoint
	case projects.SimulateEndpoint:
		return d.simulate.Handle(ctx, job)
	}

	// step_base only moves when a step is recorded, so 0 means no steps and
	// saves a round trip per job for the jobs that never use them.
	var done map[string]json.RawMessage
	if job.StepBase > 0 {
		done, err = queue.DoneSteps(ctx, d.pool, job.ID)
		if err != nil {
			return fmt.Errorf("load steps: %w", err)
		}
	}
	env := protocol.Envelope{
		ID:        job.ID,
		Queue:     job.Queue,
		Attempt:   job.Attempt(),
		Payload:   job.Payload,
		CreatedAt: job.CreatedAt,
	}
	if len(done) > 0 {
		env.Steps = make(map[string]protocol.StepResult, len(done))
		for id, r := range done {
			env.Steps[id] = protocol.StepResult{Result: r}
		}
	}
	body, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("encode envelope: %w", err)
	}

	timeout := d.timeout
	if job.TimeoutMS != nil {
		timeout = time.Duration(*job.TimeoutMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.Endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "runner")
	req.Header.Set(protocol.JobIDHeader, job.ID)
	req.Header.Set(protocol.AttemptHeader, strconv.Itoa(job.Attempt()))
	// Signed right before sending, so the timestamp is as fresh as possible.
	req.Header.Set(protocol.SignatureHeader, protocol.Sign(target.Secret, d.now(), body))

	resp, err := d.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return &TimeoutError{After: timeout}
		}
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 && resp.Header.Get(protocol.StepHeader) != "" {
		return readStep(resp.Body, len(done))
	}

	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrain))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return &HTTPError{
		Status:     resp.StatusCode,
		Body:       string(bytes.TrimSpace(snippet)),
		retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), d.now()),
	}
}

// readStep turns a step response into queue.StepDone. A report the runner
// cannot use fails the job for good: sending the same request again would get
// the same report back.
func readStep(body io.Reader, steps int) error {
	raw, err := io.ReadAll(io.LimitReader(body, protocol.MaxStepResult+4096))
	if err != nil {
		return fmt.Errorf("read step report: %w", err)
	}
	r, err := protocol.ParseStepReport(raw)
	if err != nil {
		return worker.Permanent(err)
	}
	if steps >= protocol.MaxSteps {
		return worker.Permanent(fmt.Errorf("job has %d steps, the most a job may keep", protocol.MaxSteps))
	}
	return &queue.StepDone{ID: r.ID, Result: r.Result, SleepUntil: r.SleepUntil}
}

// parseRetryAfter reads both forms of the header: seconds ("120") or an HTTP
// date ("Wed, 21 Oct 2026 07:28:00 GMT").
func parseRetryAfter(v string, now time.Time) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}
