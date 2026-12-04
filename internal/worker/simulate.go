package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/viniengelage/runner/internal/queue"
)

// Simulate fakes the work of a job. It runs for projects whose endpoint is
// simulate:// (dashboard playground, demos) and in tests.
// It reads optional fields from the payload:
//
//	{"sleep_ms": 300, "fail": "reason", "panic": true}
//
// "fail" fails every attempt. "fail_attempts": 2 fails the first two attempts
// and then succeeds, like a service that comes back. "permanent": true makes
// the failure not retryable.
type Simulate struct{}

func (Simulate) Handle(ctx context.Context, job queue.Job) error {
	var p struct {
		SleepMS int    `json:"sleep_ms"`
		Fail    string `json:"fail"`
		Panic   bool   `json:"panic"`
		// Fails attempts 1..FailAttempts, then succeeds.
		FailAttempts int  `json:"fail_attempts"`
		Permanent    bool `json:"permanent"`
	}
	// Payloads are opaque: one without these fields just completes immediately.
	_ = json.Unmarshal(job.Payload, &p)

	if p.SleepMS > 0 {
		select {
		case <-time.After(time.Duration(p.SleepMS) * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if p.Panic {
		panic("simulated panic")
	}
	var err error
	switch {
	case p.Fail != "":
		err = errors.New(p.Fail)
	case job.Attempts <= p.FailAttempts:
		err = fmt.Errorf("simulated failure on attempt %d of %d failing", job.Attempts, p.FailAttempts)
	}
	if err != nil && p.Permanent {
		return Permanent(err)
	}
	return err
}
