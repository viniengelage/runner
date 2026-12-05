#!/usr/bin/env bash
# Compares the runner with pg-boss, graphile-worker, River and BullMQ on one
# machine: same Postgres, same concurrency, a fresh database for every run.
#   bench/run.sh                       # every tool, every scenario, 3 runs each
#   TOOLS="runner river" SCENARIOS=latency REPEAT=1 bench/run.sh
# Needs Docker (Postgres from compose.yml, Redis for BullMQ), Go, Node 22+ and psql.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
B="$ROOT/bench"
TOOLS="${TOOLS:-runner pg-boss graphile-worker river bullmq}"
SCENARIOS="${SCENARIOS:-enqueue drain latency}"
REPEAT="${REPEAT:-3}"
export N="${N:-10000}" C="${C:-10}" RATE="${RATE:-200}" DURATION="${DURATION:-20}"
PG="postgres://runner:runner@localhost:5434"
OUT="$B/results/$(date +%Y%m%d-%H%M%S).jsonl"

for port in 8095 8096; do
  if lsof -nP -iTCP:$port -sTCP:LISTEN >/dev/null 2>&1; then echo "port $port is taken (a runner left from an earlier run?)" >&2; exit 1; fi
done
(cd "$ROOT" && docker compose up -d --wait db >/dev/null)
if [[ " $TOOLS " == *" bullmq "* ]] && ! docker ps --format '{{.Names}}' | grep -qx runner-bench-redis; then
  docker rm -f runner-bench-redis >/dev/null 2>&1 || true
  docker run -d --name runner-bench-redis -p 127.0.0.1:6390:6379 redis:8-alpine >/dev/null
  sleep 1
fi
(cd "$B/node" && [ -d node_modules ] || npm ci --silent)
(cd "$ROOT/sdks/typescript" && [ -f dist/index.js ] || bun run build >/dev/null)
mkdir -p "$B/.bin"
(cd "$ROOT" && go build -o "$B/.bin/runner" ./cmd/runner)
(cd "$B/river" && go build -o "$B/.bin/river" .)

fresh_db() { # drop and create bench_<name>, print its URL
  local db="bench_${1//-/_}"
  psql -q "$PG/postgres" -c "SET client_min_messages = warning" -c "DROP DATABASE IF EXISTS $db WITH (FORCE)" -c "CREATE DATABASE $db" >/dev/null
  echo "$PG/$db?sslmode=disable"
}

RUNNER_PID=""
stop_runner() { [ -n "$RUNNER_PID" ] && kill "$RUNNER_PID" 2>/dev/null && wait "$RUNNER_PID" 2>/dev/null; RUNNER_PID=""; }
trap stop_runner EXIT

one() { # tool scenario
  local url=""
  if [ "$1" = bullmq ]; then docker exec runner-bench-redis redis-cli FLUSHALL >/dev/null; else url="$(fresh_db "$1")"; fi
  case "$1" in
    runner)
      export DATABASE_URL="$url"
      RUNNER_HTTP_ADDR=127.0.0.1:8095 RUNNER_WORKER_CONCURRENCY="$C" "$B/.bin/runner" serve >"$B/results/runner.log" 2>&1 &
      RUNNER_PID=$!
      until curl -sf localhost:8095/health >/dev/null; do sleep 0.2; done
      local key secret
      key="$("$B/.bin/runner" project create bench --endpoint http://127.0.0.1:8096/ 2>/dev/null)"
      secret="$("$B/.bin/runner" project secret bench 2>/dev/null)"
      PG_URL="$url" RUNNER_URL=http://127.0.0.1:8095 RUNNER_API_KEY="$key" RUNNER_SIGNING_SECRET="$secret" \
        node "$B/node/runner.mjs" "$2"
      stop_runner ;;
    pg-boss)         PG_URL="$url" node "$B/node/pgboss.mjs" "$2" ;;
    graphile-worker) PG_URL="$url" node "$B/node/graphile.mjs" "$2" ;;
    bullmq)          node "$B/node/bullmq.mjs" "$2" ;;
    river)           PG_URL="$url" "$B/.bin/river" "$2" ;;
    *) echo "unknown tool $1" >&2; exit 1 ;;
  esac
}

for r in $(seq "$REPEAT"); do
  # Rotate the order each round, so no tool always runs first (cold) or last.
  set -- $TOOLS
  for _ in $(seq $(( (r - 1) % $# ))); do set -- "${@:2}" "$1"; done
  for s in $SCENARIOS; do
    for t in "$@"; do
      echo "round $r: $t $s" >&2
      one "$t" "$s" | tail -1 | tee -a "$OUT"
    done
  done
done
python3 "$B/summarize.py" "$OUT"
