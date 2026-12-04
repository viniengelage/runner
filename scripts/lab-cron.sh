#!/usr/bin/env bash
# Phase 6 lab: three runner instances, one cron that fires every minute.
# How many jobs per minute, and who fired them?
#   scripts/lab-cron.sh [minutes]    (default 2; waits for real minute boundaries)
set -euo pipefail
cd "$(dirname "$0")/.."
MINUTES="${1:-2}"

export DATABASE_URL="${DATABASE_URL:-postgres://runner:runner@localhost:5434/runner?sslmode=disable}"
export PGTZ="${TZ:-$(readlink /etc/localtime 2>/dev/null | sed 's#.*/zoneinfo/##')}"
LOGS=$(mktemp -d)
for port in 8091 8092 8093 3999; do
  if lsof -iTCP:$port -sTCP:LISTEN >/dev/null 2>&1; then echo "port $port is busy" >&2; exit 1; fi
done
go build -o bin/runner ./cmd/runner

SLUG="lab-cron-$(date +%s)"
KEY=$(bin/runner project create "$SLUG" --endpoint http://localhost:3999/jobs 2>/dev/null)
SECRET=$(bin/runner project secret "$SLUG")
PROJECT_ID=$(psql "$DATABASE_URL" -X -tAc "SELECT id FROM runner.projects WHERE slug = '$SLUG'")
RUNNER_SIGNING_SECRET=$SECRET PORT=3999 bun scripts/receiver.ts >"$LOGS/app.log" 2>&1 &
PIDS="$!"
for i in 1 2 3; do
  RUNNER_HTTP_ADDR=:809$i bin/runner serve >"$LOGS/runner-$i.log" 2>&1 &
  PIDS="$PIDS $!"
done
# Remove the lab's schedule on the way out: left behind, it would keep firing
# every minute in the development database.
cleanup() {
  kill $PIDS 2>/dev/null; wait 2>/dev/null
  psql "$DATABASE_URL" -X -q -c "DELETE FROM runner.schedules s USING runner.projects p
    WHERE p.id = s.project_id AND p.slug = '$SLUG'" >/dev/null 2>&1
  true
}
trap cleanup EXIT
sleep 2

RESP=$(curl -sS -w '\n%{http_code}' -X PUT localhost:8091/v1/schedules/lembrete-contadora -H "Authorization: Bearer $KEY" \
  -d '{"queue":"reminders","cron":"* * * * *","timezone":"America/Sao_Paulo","payload":{"to":"contadora"}}')
if [ "$(tail -1 <<<"$RESP")" != 201 ]; then echo "PUT failed: $RESP" >&2; tail -5 "$LOGS"/runner-1.log >&2; exit 1; fi
head -1 <<<"$RESP" | grep -oE '"next_run_at":"[^"]+"'

WAIT=$(( (60 - $(date +%S | sed 's/^0//')) + 60 * (MINUTES - 1) + 5 ))
echo "3 instances running; waiting ${WAIT}s for $MINUTES minute boundaries..."
sleep "$WAIT"

echo
echo "== jobs per scheduled minute"
psql "$DATABASE_URL" -X -q -P pager=off -c "
  SELECT split_part(j.idempotency_key, ':', 3)::bigint AS due_unix,
         to_char(to_timestamp(split_part(j.idempotency_key, ':', 3)::bigint), 'HH24:MI:SS') AS due,
         count(*) AS jobs, string_agg(j.state, ',') AS states
  FROM runner.jobs j JOIN runner.projects p ON p.id = j.project_id
  WHERE p.slug = '$SLUG' GROUP BY 1 ORDER BY 1"
echo "== which instance fired each minute"
for i in 1 2 3; do
  { grep -h "schedule fired" "$LOGS/runner-$i.log" || true; } | grep "project=$PROJECT_ID" \
    | sed -E "s/^time=[^T]+T([0-9:]+)\.[^ ]+ .*due=[^T]+T([0-9:]+).*new_job=([a-z]+)/  \1 instance $i fired the \2 run (new job: \3)/" \
    || true # an instance that fired nothing is the expected case, not an error
done | sort
echo "== what the app saw"
cat "$LOGS/app.log"
