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
