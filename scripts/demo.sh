#!/usr/bin/env bash
# Creates a project and enqueues jobs over HTTP against a running `make dev`.
#   scripts/demo.sh [count]
set -euo pipefail

COUNT="${1:-100}"
API="${RUNNER_API:-http://localhost:8080}"
export DATABASE_URL="${DATABASE_URL:-postgres://runner:runner@localhost:5434/runner?sslmode=disable}"

KEY=$(go run ./cmd/runner project create "demo-$(date +%s)" --endpoint simulate:// 2>/dev/null | tail -1)
echo "project created, enqueueing $COUNT jobs..."

# Mostly 100-500ms jobs, about 1 in 10 fails and 1 in 50 panics.
for i in $(seq 1 "$COUNT"); do
  sleep_ms=$((100 + RANDOM % 400))
  if ((RANDOM % 50 == 0)); then
    payload="{\"sleep_ms\":$sleep_ms,\"panic\":true}"
  elif ((RANDOM % 10 == 0)); then
    payload="{\"sleep_ms\":$sleep_ms,\"fail\":\"simulated failure $i\"}"
  else
    payload="{\"sleep_ms\":$sleep_ms}"
  fi
  printf '{"queue":"demo","payload":%s}\n' "$payload"
done | tr '\n' '\0' | xargs -0 -P 20 -I@@ curl -sS --fail-with-body -o /dev/null -X POST "$API/v1/jobs" \
  -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' -d @@

echo "done. watch it drain with:"
echo "  watch -n0.5 \"psql '$DATABASE_URL' -c 'SELECT state, count(*) FROM runner.jobs GROUP BY 1'\""
