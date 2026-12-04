package protocol

import (
	"errors"
	"testing"
	"time"
)

// The same vector is in docs/protocol.md: any SDK must produce this exact header.
func TestSignVector(t *testing.T) {
	got := Sign("rs_test", time.Unix(1733300000, 0), []byte(`{"hello":"world"}`))
	want := "t=1733300000,v1=" + vectorSig
	if got != want {
		t.Fatalf("Sign = %s\nwant  %s", got, want)
	}
}

func TestVerify(t *testing.T) {
	now := time.Unix(1733300000, 0)
	body := []byte(`{"id":"1"}`)
	header := Sign("secret", now, body)

	cases := []struct {
		name   string
		secret string
		header string
		body   string
		now    time.Time
		want   error
	}{
		{"valid", "secret", header, string(body), now, nil},
		{"tampered body", "secret", header, `{"id":"2"}`, now, ErrMismatch},
		{"wrong secret", "other", header, string(body), now, ErrMismatch},
		{"replayed 6 minutes later", "secret", header, string(body), now.Add(6 * time.Minute), ErrExpired},
		{"clock 4 minutes behind", "secret", header, string(body), now.Add(-4 * time.Minute), nil},
		{"rotation: second v1 matches", "secret", header[:len(header)] + ",v1=00", string(body), now, nil},
		{"garbage", "secret", "nope", string(body), now, ErrMalformed},
		{"no v1", "secret", "t=1733300000", string(body), now, ErrMalformed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Verify(c.secret, c.header, []byte(c.body), c.now, DefaultTolerance)
			if !errors.Is(err, c.want) {
				t.Fatalf("Verify = %v, want %v", err, c.want)
			}
		})
	}
}

// Computed outside Go, so the test checks Sign against an independent HMAC:
//
//	echo -n '1733300000.{"hello":"world"}' | openssl dgst -sha256 -hmac rs_test -hex
const vectorSig = "9b35f37294880b680ba64870b54ef94b134dbdd7d8f14cf154d88e2992b3224e"
