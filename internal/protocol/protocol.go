// Package protocol holds the wire contract between the runner and the apps it
// calls (docs/protocol.md). Anything here is visible to every client SDK, so
// changing it is a breaking change.
package protocol

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	SignatureHeader = "Runner-Signature"
	JobIDHeader     = "Runner-Job-Id"
	AttemptHeader   = "Runner-Attempt"
	// StepHeader on a 2xx response means "not finished: record this step and
	// call again" (StepReport in the body). Without it, 2xx means completed.
	StepHeader = "Runner-Step"

	// DefaultTolerance is how old a signature may be before a receiver rejects
	// it. It bounds replay attacks: a captured request stops working after this.
	DefaultTolerance = 5 * time.Minute
)

// Envelope is the JSON body the runner POSTs to the project's endpoint.
type Envelope struct {
	ID        string          `json:"id"`
	Queue     string          `json:"queue"`
	Attempt   int             `json:"attempt"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
	// Steps are the job's completed steps by id. The app returns a step's
	// result from here instead of running it again. Absent when there are none.
	Steps map[string]StepResult `json:"steps,omitempty"`
}

type StepResult struct {
	// Result is the JSON the step returned; null for a sleep.
	Result json.RawMessage `json:"result"`
}

// Limits on what one job may keep: past them, the job fails for good, since
// calling again would only hit the limit again.
const (
	MaxStepResult = 1 << 20 // one step's result, in bytes
	MaxSteps      = 1000
	MaxStepIDLen  = 255
)

// StepReport is the body of a response with StepHeader: one step finished
// (Result), or the job wants to sleep until SleepUntil.
type StepReport struct {
	ID         string          `json:"id"`
	Result     json.RawMessage `json:"result,omitempty"`
	SleepUntil *time.Time      `json:"sleep_until,omitempty"`
}

var ErrBadStep = errors.New("malformed step report")

// ParseStepReport reads and checks a step report.
func ParseStepReport(body []byte) (StepReport, error) {
	var r StepReport
	if err := json.Unmarshal(body, &r); err != nil {
		return StepReport{}, fmt.Errorf("%w: %v", ErrBadStep, err)
	}
	switch {
	case r.ID == "" || len(r.ID) > MaxStepIDLen:
		return StepReport{}, fmt.Errorf("%w: id must have 1 to %d characters", ErrBadStep, MaxStepIDLen)
	case r.SleepUntil != nil && len(r.Result) > 0:
		return StepReport{}, fmt.Errorf("%w: a step has a result or a sleep_until, not both", ErrBadStep)
	case len(r.Result) > MaxStepResult:
		return StepReport{}, fmt.Errorf("%w: result over %d bytes", ErrBadStep, MaxStepResult)
	}
	if r.SleepUntil == nil && len(r.Result) == 0 {
		r.Result = json.RawMessage("null")
	}
	return r, nil
}

var (
	ErrMalformed = errors.New("malformed signature header")
	ErrExpired   = errors.New("signature timestamp outside tolerance")
	ErrMismatch  = errors.New("signature does not match")
)

// Sign returns the header value: "t=<unix seconds>,v1=<hex HMAC-SHA256>".
//
// The signed message is "<t>.<body>". The timestamp is inside the HMAC, so an
// attacker cannot take an old request and refresh its t without the secret.
func Sign(secret string, t time.Time, body []byte) string {
	ts := t.Unix()
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(mac(secret, ts, body)))
}

// Verify checks a header produced by Sign. It accepts several v1 entries, so a
// future secret rotation can sign with the old and the new secret at once.
func Verify(secret, header string, body []byte, now time.Time, tolerance time.Duration) error {
	var ts int64
	var sigs [][]byte
	for part := range strings.SplitSeq(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return ErrMalformed
		}
		switch k {
		case "t":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return ErrMalformed
			}
			ts = n
		case "v1":
			b, err := hex.DecodeString(v)
			if err != nil {
				return ErrMalformed
			}
			sigs = append(sigs, b)
		}
	}
	if ts == 0 || len(sigs) == 0 {
		return ErrMalformed
	}
	if d := now.Sub(time.Unix(ts, 0)); d > tolerance || d < -tolerance {
		return ErrExpired
	}
	want := mac(secret, ts, body)
	for _, s := range sigs {
		// hmac.Equal takes the same time whatever the input: a plain == would
		// return earlier the sooner a byte differs, leaking the signature byte by byte.
		if hmac.Equal(s, want) {
			return nil
		}
	}
	return ErrMismatch
}

func mac(secret string, ts int64, body []byte) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(strconv.FormatInt(ts, 10)))
	h.Write([]byte("."))
	h.Write(body)
	return h.Sum(nil)
}
