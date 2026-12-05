#!/usr/bin/env bash
# Profiles the runner during a drain: a CPU profile, an execution trace, the
# statements Postgres ran (pg_stat_statements) and the commits and row updates
# it took. Writes everything to bench/results/profile-<time>/.
#   bench/profile.sh                 # 30 000 jobs, concurrency 10
#   N=50000 C=20 bench/profile.sh
# Read the results with:
#   go tool pprof -http=: bench/results/profile-*/cpu.pprof
#   go tool trace bench/results/profile-*/trace.out
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
B="$ROOT/bench"
export N="${N:-30000}" C="${C:-10}"
PG="postgres://runner:runner@localhost:5434"
DB=bench_profile
URL="$PG/$DB?sslmode=disable"
OUT="$B/results/profile-$(date +%Y%m%d-%H%M%S)"
mkdir -p "$OUT" "$B/.bin"

for port in 8095 8096; do
  if lsof -nP -iTCP:$port -sTCP:LISTEN >/dev/null 2>&1; then echo "port $port is taken (a runner left from an earlier run?)" >&2; exit 1; fi
done
(cd "$ROOT" && docker compose up -d --wait db >/dev/null)
(cd "$B/node" && [ -d node_modules ] || npm ci --silent)
(cd "$ROOT/sdks/typescript" && [ -f dist/index.js ] || bun run build >/dev/null)
(cd "$ROOT" && go build -o "$B/.bin/runner" ./cmd/runner)

psql -q "$PG/postgres" -c "SET client_min_messages = warning" -c "DROP DATABASE IF EXISTS $DB WITH (FORCE)" -c "CREATE DATABASE $DB" >/dev/null
psql -q "$URL" -c "CREATE EXTENSION IF NOT EXISTS pg_stat_statements" >/dev/null
q() { psql -qAtX "$URL" -c "$1"; }

export DATABASE_URL="$URL${DB_PARAMS:-}" # DB_PARAMS: extra pgx settings, like &pool_max_conns=40
RUNNER_HTTP_ADDR=127.0.0.1:8095 RUNNER_PPROF_ADDR=127.0.0.1:6060 RUNNER_WORKER_CONCURRENCY="$C" \
  "$B/.bin/runner" serve >"$OUT/runner.log" 2>&1 &
RUNNER_PID=$!
trap 'kill $RUNNER_PID 2>/dev/null; wait $RUNNER_PID 2>/dev/null' EXIT
until curl -sf localhost:8095/health >/dev/null; do sleep 0.2; done
key="$("$B/.bin/runner" project create bench --endpoint http://127.0.0.1:8096/ 2>/dev/null)"
secret="$("$B/.bin/runner" project secret bench 2>/dev/null)"

PG_URL="$URL" RUNNER_URL=http://127.0.0.1:8095 RUNNER_API_KEY="$key" RUNNER_SIGNING_SECRET="$secret" \
  node "$B/node/runner.mjs" drain >"$OUT/result.json" &
DRIVER=$!

# Wait for the preload to end and the drain to begin (the first job done),
# then start counting from zero.
until [ "$(q "SELECT count(*) FROM runner.jobs WHERE state <> 'pending'")" -gt 0 ]; do sleep 0.05; done
q "SELECT pg_stat_statements_reset(0, (SELECT oid FROM pg_database WHERE datname = '$DB'), 0)" >/dev/null
q "SELECT pg_stat_reset()" >/dev/null
curl -s localhost:8095/metrics >"$OUT/metrics-before.txt"
curl -s -o "$OUT/cpu.pprof" "localhost:6060/debug/pprof/profile?seconds=4"
curl -s -o "$OUT/trace.out" "localhost:6060/debug/pprof/trace?seconds=1"
netstat -an -p tcp 2>/dev/null | grep '127.0.0.1.8096' | awk '{print $6}' | sort | uniq -c >"$OUT/tcp-states.txt" || true
wait $DRIVER
curl -s localhost:8095/metrics >"$OUT/metrics-after.txt"
sleep 1 # let the stats collector catch up

{
  echo "# result"; cat "$OUT/result.json"
  echo; echo "# database, since the drain began"
  q "SELECT 'commits: ' || xact_commit || ', rollbacks: ' || xact_rollback FROM pg_stat_database WHERE datname = current_database()"
  q "SELECT 'jobs: updates ' || n_tup_upd || ', HOT ' || n_tup_hot_upd || ' (' || round(100.0 * n_tup_hot_upd / greatest(n_tup_upd, 1)) || '%), dead ' || n_dead_tup FROM pg_stat_user_tables WHERE relname = 'jobs'"
  echo; echo "# claims (from /metrics, whole run)"
  grep -E '^runner_(claim_duration_seconds_(sum|count)|claimed_jobs_total)' "$OUT/metrics-after.txt"
  echo; echo "# TCP states toward the app (127.0.0.1:8096) during the profile"
  cat "$OUT/tcp-states.txt"
  echo; echo "# statements by calls"
  psql -qX "$URL" -c "SELECT calls, round(total_exec_time::numeric, 1) AS total_ms, round(mean_exec_time::numeric, 3) AS mean_ms, rows,
      left(regexp_replace(query, '\s+', ' ', 'g'), 110) AS query
    FROM pg_stat_statements WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
    ORDER BY calls DESC LIMIT 25"
} | tee "$OUT/summary.txt"
echo "written to $OUT" >&2
