#!/usr/bin/env bash
# Phase 4 lab: a runner instance dies (or freezes) in the middle of a job.
#   scripts/lab-crash.sh kill    kill -9 instance A; instance B recovers its jobs
#   scripts/lab-crash.sh pause   freeze A (SIGSTOP) past the lease, B takes over,
#                                then A wakes up: the zombie
#
# Lease is 3s here (RUNNER_LEASE_DURATION) to keep it quick. The app is
# scripts/receiver.ts; each job takes 5s.
set -euo pipefail
cd "$(dirname "$0")/.."
MODE="${1:-kill}"

export DATABASE_URL="${DATABASE_URL:-postgres://runner:runner@localhost:5434/runner?sslmode=disable}"
# show timestamps from psql in local time
export PGTZ="${TZ:-$(readlink /etc/localtime 2>/dev/null | sed 's#.*/zoneinfo/##')}"
export RUNNER_LEASE_DURATION=3s
export RUNNER_LOG_LEVEL=debug # "job completed" is a debug line; the lab reads it
LOGS=$(mktemp -d)
for port in 8097 8098 3999; do
  if lsof -iTCP:$port -sTCP:LISTEN >/dev/null 2>&1; then
    echo "port $port is busy" >&2; exit 1
  fi
done
go build -o bin/runner ./cmd/runner

SLUG="lab-crash-$(date +%s)"
KEY=$(bin/runner project create "$SLUG" --endpoint http://localhost:3999/jobs 2>/dev/null)
SECRET=$(bin/runner project secret "$SLUG")
RUNNER_SIGNING_SECRET=$SECRET PORT=3999 bun scripts/receiver.ts >"$LOGS/app.log" 2>&1 &
APP=$!
RUNNER_HTTP_ADDR=:8097 bin/runner serve >"$LOGS/a.log" 2>&1 &
A=$!
B=""
trap 'kill -CONT $A 2>/dev/null; kill $APP $A $B 2>/dev/null; wait 2>/dev/null; true' EXIT
sleep 2

ts() { date +%H:%M:%S; }
for i in 1 2 3; do
  curl -sS --fail-with-body -X POST localhost:8097/v1/jobs -H "Authorization: Bearer $KEY" \
    -d "{\"queue\":\"job-$i\",\"payload\":{\"sleep_ms\":5000}}" -o /dev/null
done
sleep 1
echo "$(ts) A is running 3 jobs of 5s"

if [ "$MODE" = kill ]; then
  kill -9 $A
  echo "$(ts) kill -9 A"
else
  kill -STOP $A
  echo "$(ts) kill -STOP A (frozen, its jobs keep running in the app)"
fi

RUNNER_HTTP_ADDR=:8098 bin/runner serve >"$LOGS/b.log" 2>&1 &
B=$!
echo "$(ts) B started; waiting for the leases to expire..."

if [ "$MODE" = pause ]; then
  sleep 9
  kill -CONT $A
  echo "$(ts) kill -CONT A: the zombie wakes up"
  sleep 3
else
  sleep 12
fi

echo
echo "== jobs"
psql "$DATABASE_URL" -X -q -P pager=off -c "
  SELECT j.queue AS job, j.state, j.attempts FROM runner.jobs j JOIN runner.projects p ON p.id = j.project_id
  WHERE p.slug = '$SLUG' ORDER BY j.queue"
echo "== attempts"
psql "$DATABASE_URL" -X -q -P pager=off -c "
  SELECT j.queue AS job, a.attempt, right(a.worker, 6) AS worker, a.outcome,
         to_char(a.started_at, 'HH24:MI:SS') AS started, to_char(a.finished_at, 'HH24:MI:SS') AS finished,
         left(a.error, 45) AS error
  FROM runner.job_attempts a JOIN runner.jobs j ON j.id = a.job_id JOIN runner.projects p ON p.id = j.project_id
  WHERE p.slug = '$SLUG' ORDER BY j.queue, a.attempt"
echo "== instance B"
grep -E "reaped|completed" "$LOGS/b.log" | sed -E 's/^time=([^ ]+)T([0-9:]+)\.[^ ]+ /\2 /; s/ worker=[^ ]+//'
if [ "$MODE" = pause ]; then
  echo "== instance A after waking up"
  grep -E "lease lost|discarded|completed" "$LOGS/a.log" | sed -E 's/^time=([^ ]+)T([0-9:]+)\.[^ ]+ /\2 /; s/ worker=[^ ]+//'
fi
echo "== what the app saw"
cat "$LOGS/app.log"
