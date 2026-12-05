package protocol

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// The vector the TypeScript SDK checks too (testdata/steps.json).
func TestStepVector(t *testing.T) {
	raw, err := os.ReadFile("testdata/steps.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Envelope Envelope `json:"envelope"`
		Response struct {
			Headers map[string]string `json:"headers"`
			Body    json.RawMessage   `json:"body"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if got := string(v.Envelope.Steps["fetch"].Result); got != `{ "rows": 3 }` {
		t.Fatalf("envelope step fetch = %s", got)
	}
	if _, ok := v.Response.Headers[strings.ToLower(StepHeader)]; !ok {
		t.Fatalf("response headers %v lack %s", v.Response.Headers, StepHeader)
	}
	r, err := ParseStepReport(v.Response.Body)
	if err != nil || r.ID != "save" || r.SleepUntil != nil {
		t.Fatalf("report %+v, %v", r, err)
	}
}

func TestParseStepReport(t *testing.T) {
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		body string
		ok   bool
	}{
		{`{"id":"a","result":{"x":1}}`, true},
		{`{"id":"a"}`, true}, // no result: null
		{`{"id":"nap","sleep_until":"` + at.Format(time.RFC3339) + `"}`, true},
		{`{"id":"","result":1}`, false},
		{`{"id":"` + strings.Repeat("x", 256) + `"}`, false},
		{`{"id":"a","result":1,"sleep_until":"` + at.Format(time.RFC3339) + `"}`, false},
		{`{"id":"a","result":"` + strings.Repeat("x", MaxStepResult) + `"}`, false},
		{`not json`, false},
	}
	for _, c := range cases {
		r, err := ParseStepReport([]byte(c.body))
		if (err == nil) != c.ok {
			t.Errorf("%.60s: err %v, want ok=%v", c.body, err, c.ok)
		}
		if err == nil && r.SleepUntil == nil && len(r.Result) == 0 {
			t.Errorf("%.60s: empty result, want null", c.body)
		}
	}
}
