package lab

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// The experiment from docs/notes/phase-1.md, also available in the dashboard.
//
//	go test -run TestClaimExperiment -v ./internal/lab/
func TestClaimExperiment(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set; run `make db` first")
	}
	if testing.Short() {
		t.Skip("experiment skipped in -short mode")
	}

	o := ClaimOptions{Jobs: 300, Workers: 8, Batch: 5, Latency: 10 * time.Millisecond}
	results, err := RunClaimExperiment(t.Context(), url, o)
	if err != nil {
		t.Fatal(err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "\n%d jobs, %d workers, batches of %d, %s latency inside each claim\n\n", o.Jobs, o.Workers, o.Batch, o.Latency)
	fmt.Fprintf(&b, "%-24s %9s %7s %11s %12s %7s\n", "strategy", "time", "claims", "duplicates", "empty polls", "errors")
	for _, r := range results {
		fmt.Fprintf(&b, "%-24s %7.0fms %7d %11d %12d %7d\n", r.Label, r.TookMs, r.Claims, r.Duplicates, r.EmptyPolls, r.Errors)
	}
	t.Log(b.String())

	for _, r := range results {
		if r.Distinct != o.Jobs {
			t.Errorf("%s: %d distinct jobs claimed, want %d", r.Strategy, r.Distinct, o.Jobs)
		}
	}
	skip := results[2]
	if skip.Duplicates != 0 || skip.Errors != 0 {
		t.Fatalf("SKIP LOCKED: %d duplicates, %d errors; want none", skip.Duplicates, skip.Errors)
	}
}
