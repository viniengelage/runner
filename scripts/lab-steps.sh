#!/usr/bin/env bash
# Phase 12 lab: a durable workflow (scripts/workflow-app.ts) survives the app
# being killed and restarted in the middle of it.
#   fetch → charge (fails once) → sleep 4 s → notify
# The app is killed during the sleep and a new process takes over. Finished
# steps must not run again in either process.
#
# Starts its own runner on :8099 and app on :3998.
set -euo pipefail
cd "$(dirname "$0")/.."

export DATABASE_URL="${DATABASE_URL:-postgres://runner:runner@localhost:5434/runner?sslmode=disable}"
export PGTZ="${TZ:-$(readlink /etc/localtime 2>/dev/null | sed 's#.*/zoneinfo/##')}"
LOGS=$(mktemp -d)
for port in 8099 3998; do
  if lsof -iTCP:$port -sTCP:LISTEN >/dev/null 2>&1; then
    echo "port $port is busy; stop whatever is using it first" >&2
    exit 1
  fi
done
go build -o bin/runner ./cmd/runner

SLUG="lab-steps-$(date +%s)"
KEY=$(bin/runner project create "$SLUG" --endpoint http://localhost:3998/jobs 2>/dev/null)
SECRET=$(bin/runner project secret "$SLUG")

start_app() { RUNNER_SIGNING_SECRET=$SECRET PORT=3998 bun scripts/workflow-app.ts >>"$LOGS/app.log" 2>&1 & APP=$!; }
start_app
RUNNER_HTTP_ADDR=:8099 bin/runner serve >"$LOGS/runner.log" 2>&1 &
RUNNER=$!
trap 'kill $APP $RUNNER 2>/dev/null; wait 2>/dev/null; true' EXIT
sleep 2

JOB=$(curl -sS --fail-with-body -X POST localhost:8099/v1/jobs -H "Authorization: Bearer $KEY" \
  -d '{"queue":"report.build","payload":{"office":42},"retry_delay_ms":500}' | sed 's/.*"id":"\([^"]*\)".*/\1/')

state() { psql "$DATABASE_URL" -XAtc "SELECT state || ' ' || (run_at > now()) FROM runner.jobs WHERE id = '$JOB'"; }
sleeping() { psql "$DATABASE_URL" -XAtc "SELECT count(*) FROM runner.job_steps WHERE job_id = '$JOB' AND step_id = 'cool-down' AND completed_at > now()"; }
for _ in $(seq 100); do [ "$(sleeping)" = "1" ] && break; sleep 0.1; done
echo "job is sleeping; killing the app (pid $APP) and starting a new one"
kill $APP; wait $APP 2>/dev/null || true
start_app

for _ in $(seq 100); do [ "$(state | cut -d' ' -f1)" = "completed" ] && break; sleep 0.1; done

echo
echo "== what the app ran (one line per step body)"
cat "$LOGS/app.log"
echo
echo "== calls the runner made (attempts count per step)"
psql "$DATABASE_URL" -X -q -P pager=off -c "
  SELECT a.attempt AS call, a.outcome, coalesce(a.step_id, '') AS step,
         to_char(a.finished_at, 'HH24:MI:SS.MS') AS at, left(coalesce(a.error, ''), 40) AS error
  FROM runner.job_attempts a WHERE a.job_id = '$JOB' ORDER BY a.attempt"
echo "== stored steps"
psql "$DATABASE_URL" -X -q -P pager=off -c "
  SELECT step_id, result, to_char(completed_at, 'HH24:MI:SS.MS') AS done_at
  FROM runner.job_steps WHERE job_id = '$JOB' ORDER BY created_at"
echo "== job: $(state | cut -d' ' -f1)"
