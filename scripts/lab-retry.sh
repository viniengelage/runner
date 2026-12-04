#!/usr/bin/env bash
# Phase 3 lab: retries against a real app (scripts/receiver.ts).
#   scripts/lab-retry.sh             app without idempotency: watch a job run twice
#   IDEMPOTENT=1 scripts/lab-retry.sh  same scenarios, app dedupes by job id
#
# Starts its own runner on :8099 (dispatch timeout 1s) and receiver on :3999.
set -euo pipefail
cd "$(dirname "$0")/.."

export DATABASE_URL="${DATABASE_URL:-postgres://runner:runner@localhost:5434/runner?sslmode=disable}"
# show timestamps from psql in local time
export PGTZ="${TZ:-$(readlink /etc/localtime 2>/dev/null | sed 's#.*/zoneinfo/##')}"
LOGS=$(mktemp -d)
for port in 8099 3999; do
  if lsof -iTCP:$port -sTCP:LISTEN >/dev/null 2>&1; then
    echo "port $port is busy; stop whatever is using it first" >&2
    exit 1
  fi
done
go build -o bin/runner ./cmd/runner

SLUG="lab-retry-$(date +%s)"
KEY=$(bin/runner project create "$SLUG" --endpoint http://localhost:3999/jobs 2>/dev/null)
SECRET=$(bin/runner project secret "$SLUG")

RUNNER_SIGNING_SECRET=$SECRET PORT=3999 IDEMPOTENT="${IDEMPOTENT:-0}" bun scripts/receiver.ts >"$LOGS/app.log" 2>&1 &
APP=$!
RUNNER_HTTP_ADDR=:8099 RUNNER_DISPATCH_TIMEOUT=1s bin/runner serve >"$LOGS/runner.log" 2>&1 &
RUNNER=$!
trap 'kill $APP $RUNNER 2>/dev/null; wait 2>/dev/null; true' EXIT
sleep 2

enqueue() {
  curl -sS --fail-with-body -X POST localhost:8099/v1/jobs -H "Authorization: Bearer $KEY" -d "$1" >/dev/null
}
# queue name = scenario label
enqueue '{"queue":"1-volta-sozinho",   "payload":{"fail_attempts":2},            "retry_delay_ms":1000}'
enqueue '{"queue":"2-sempre-fora",     "payload":{"fail":"smtp down"},           "retry_delay_ms":1000}'
enqueue '{"queue":"3-erro-do-pedido",  "payload":{"status":422},                 "retry_delay_ms":1000}'
enqueue '{"queue":"4-pede-para-esperar","payload":{"fail_attempts":1,"retry_after":3}, "retry_delay_ms":1000}'
enqueue '{"queue":"5-lento-demais",    "payload":{"sleep_ms":1500},              "retry_delay_ms":1000}'

echo "running scenarios (15s)..."
sleep 15

echo
echo "== jobs"
psql "$DATABASE_URL" -X -q -P pager=off -c "
  SELECT j.queue AS cenario, j.state, j.attempts, left(j.last_error, 60) AS last_error
  FROM runner.jobs j JOIN runner.projects p ON p.id = j.project_id
  WHERE p.slug = '$SLUG' ORDER BY j.queue"

echo "== attempts (gap = wait before this attempt)"
psql "$DATABASE_URL" -X -q -P pager=off -c "
  SELECT j.queue AS cenario, a.attempt, a.outcome,
         round(extract(epoch FROM a.started_at - lag(a.finished_at) OVER w)::numeric, 2) AS gap_s,
         left(a.error, 45) AS error
  FROM runner.job_attempts a JOIN runner.jobs j ON j.id = a.job_id JOIN runner.projects p ON p.id = j.project_id
  WHERE p.slug = '$SLUG'
  WINDOW w AS (PARTITION BY a.job_id ORDER BY a.attempt)
  ORDER BY j.queue, a.attempt"

echo "== what the app saw"
cat "$LOGS/app.log"
