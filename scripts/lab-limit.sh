#!/usr/bin/env bash
# Phase 7 lab: a queue limited to 2, three runner instances with 10 slots each,
# 12 jobs of 1s. How many of them ever run at the same time?
#   scripts/lab-limit.sh [concurrency]   (default 2; "null" for no limit)
set -euo pipefail
cd "$(dirname "$0")/.."
LIMIT="${1:-2}"

export DATABASE_URL="${DATABASE_URL:-postgres://runner:runner@localhost:5434/runner?sslmode=disable}"
LOGS=$(mktemp -d)
for port in 8091 8092 8093 3999; do
  if lsof -iTCP:$port -sTCP:LISTEN >/dev/null 2>&1; then echo "port $port is busy" >&2; exit 1; fi
done
go build -o bin/runner ./cmd/runner

SLUG="lab-limit-$(date +%s)"
KEY=$(bin/runner project create "$SLUG" --endpoint http://localhost:3999/jobs 2>/dev/null)
SECRET=$(bin/runner project secret "$SLUG" 2>/dev/null)
RUNNER_SIGNING_SECRET=$SECRET PORT=3999 bun scripts/receiver.ts >"$LOGS/app.log" 2>&1 &
PIDS="$!"
for i in 1 2 3; do
  RUNNER_HTTP_ADDR=:809$i bin/runner serve >"$LOGS/runner-$i.log" 2>&1 &
  PIDS="$PIDS $!"
done
trap 'kill $PIDS 2>/dev/null; wait 2>/dev/null; true' EXIT
sleep 2

curl -sS --fail-with-body -X PUT localhost:8091/v1/queues/nfse -H "Authorization: Bearer $KEY" -d "{\"concurrency\":$LIMIT}"; echo
for i in $(seq 1 12); do
  curl -sS --fail-with-body -o /dev/null -X POST localhost:809$(( i % 3 + 1 ))/v1/jobs -H "Authorization: Bearer $KEY" \
    -d '{"queue":"nfse","payload":{"sleep_ms":1000}}'
done
echo "12 jobs of 1s enqueued across 3 instances; waiting..."
if [ "$LIMIT" = null ]; then sleep 4; else sleep $(( 12 / LIMIT + 4 )); fi

echo
echo "== peak concurrency (from job_attempts: attempts overlapping each attempt's start)"
psql "$DATABASE_URL" -X -q -P pager=off -c "
  WITH a AS (
    SELECT a.* FROM runner.job_attempts a JOIN runner.jobs j ON j.id = a.job_id
    JOIN runner.projects p ON p.id = j.project_id WHERE p.slug = '$SLUG')
  SELECT (SELECT count(*) FROM a) AS attempts,
         (SELECT count(DISTINCT right(worker, 6)) FROM a) AS instances_used,
         (SELECT max((SELECT count(*) FROM a b WHERE b.started_at <= x.started_at AND b.finished_at > x.started_at)) FROM a x) AS peak_running,
         round(extract(epoch FROM (SELECT max(finished_at) - min(started_at) FROM a))::numeric, 1) AS total_s"
