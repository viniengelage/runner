package worker

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/viniengelage/runner/internal/queue"
)

// Simulate stands in for real work until phase 2 dispatches jobs over HTTP.
// It reads optional fields from the payload:
//
//	{"sleep_ms": 300, "fail": "reason", "panic": true}
type Simulate struct{}

func (Simulate) Handle(ctx context.Context, job queue.Job) error {
	var p struct {
		SleepMS int    `json:"sleep_ms"`
		Fail    string `json:"fail"`
		Panic   bool   `json:"panic"`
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
	if p.Fail != "" {
		return errors.New(p.Fail)
	}
	return nil
}
