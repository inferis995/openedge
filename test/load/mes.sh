#!/usr/bin/env bash
# MES load test (docs/development/MES_PERFORMANCE.md): a whole stack run natively
# (Postgres, Redis, Mosquitto, core-api), test/load/mesload seeding a plant
# of 5 sites and 200 machines with a year of production — 50,000 orders and
# 250,000 operations with custom fields, 500,000 lots and a million
# genealogy links, 200,000 stops, 2 million SPC subgroups, 100,000
# non-conformities, 500,000 labor entries, 2,000 batches with their
# electronic batch record — then USERS concurrent users on the MES's lists,
# details, dashboards, reports, the operator panel and the CSV exports while
# the 200 machines' counters feed the running orders through the Unified
# Namespace. It prints p50/p95/p99 per endpoint, the scheduler's time on
# the released orders, how many of the published pieces were counted, and
# the statements that took the most time in Postgres.
#
#	PGUSER=test PGPASSWORD=test test/load/mes.sh            # seed and bench
#	SCALE=0.1 USERS=20 DURATION=1m test/load/mes.sh          # smaller
#	KEEP=1 test/load/mes.sh                                  # keep the database
#
# Needs: Go, a Postgres reachable as $PGUSER on 127.0.0.1:${PGPORT:-5432}
# with CREATEDB (pg_stat_statements in shared_preload_libraries for the
# statements' list; pg_trgm for the search indexes), redis-server,
# mosquitto. Ports 6381, 1885 and 18083. The full size takes about 3 GB of
# database and four minutes to seed on a 4-vCPU machine.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=${WORK:-$(mktemp -d)}
PGUSER=${PGUSER:-test}
PGPASSWORD=${PGPASSWORD:-test}
PGPORT=${PGPORT:-5432}
export PGPASSWORD
DB=openedge_mesload
PASS='Mes-Load-Pass-2026!'
PIDS=()
cleanup() {
	for p in "${PIDS[@]}"; do kill "$p" 2> /dev/null; done
	redis-cli -p 6381 shutdown nosave > /dev/null 2>&1
	if [ -z "${KEEP:-}" ]; then
		sleep 1
		psql -h 127.0.0.1 -p "$PGPORT" -U "$PGUSER" -d postgres -qc "DROP DATABASE IF EXISTS $DB WITH (FORCE)" > /dev/null 2>&1
	fi
}
trap cleanup EXIT

cd "$ROOT"
echo "== build (in $WORK)"
go build -o "$WORK/core-api" ./services/core-api || exit 1
go build -o "$WORK/mesload" ./test/load/mesload || exit 1

echo "== stack"
psql -h 127.0.0.1 -p "$PGPORT" -U "$PGUSER" -d postgres -qc "DROP DATABASE IF EXISTS $DB WITH (FORCE)" -c "CREATE DATABASE $DB" || exit 1
python3 -I test/acceptance/plain_schema.py migrations/*.sql > "$WORK/schema.sql"
psql -h 127.0.0.1 -p "$PGPORT" -U "$PGUSER" -d "$DB" -q -f "$WORK/schema.sql" > "$WORK/schema.log" 2>&1
psql -h 127.0.0.1 -p "$PGPORT" -U "$PGUSER" -d "$DB" -qc "CREATE EXTENSION IF NOT EXISTS pg_stat_statements" > /dev/null 2>&1
redis-server --port 6381 --daemonize yes --save '' > /dev/null
cp "$(command -v mosquitto)" "$WORK/mosquitto-bin"
printf 'listener 1885 127.0.0.1\nallow_anonymous true\nmax_queued_messages 1000000\n' > "$WORK/mosquitto.conf"
[ "$(id -u)" = 0 ] && echo "user root" >> "$WORK/mosquitto.conf"
"$WORK/mosquitto-bin" -c "$WORK/mosquitto.conf" > "$WORK/mosquitto.log" 2>&1 &
PIDS+=($!)
sleep 1
export JWT_SECRET=mes-load-secret-key-minimum-32-chars-ok
start_core() {
	env DB_HOST=127.0.0.1 DB_PORT="$PGPORT" DB_USER="$PGUSER" DB_PASSWORD="$PGPASSWORD" DB_NAME=$DB MQTT_HOST=127.0.0.1 MQTT_PORT=1885 \
		REDIS_HOST=127.0.0.1 REDIS_PORT=6381 ENCRYPTION_KEY=mes-load-encryption-key-32bytes0 \
		OPENEDGE_INITIAL_ADMIN_PASSWORD="$PASS" PORT=18083 FORECAST_ENABLED=false \
		API_RATE_LIMIT_PER_MINUTE=600000 API_RATE_LIMIT_BURST=50000 "$WORK/core-api" >> "$WORK/core-api.log" 2>&1 &
	CORE=$!
	PIDS+=($CORE)
	for _ in $(seq 300); do curl -sf http://127.0.0.1:18083/health > /dev/null && return 0; sleep 1; done
	echo "core-api did not start: $WORK/core-api.log" >&2
	exit 1
}
start_core
DSN="postgres://$PGUSER:$PGPASSWORD@127.0.0.1:$PGPORT/$DB?sslmode=disable"
LOAD=("$WORK/mesload" -dsn "$DSN" -api http://127.0.0.1:18083 -pass "$PASS" -mqtt 127.0.0.1:1885)

echo "== seed (scale ${SCALE:-1})"
"${LOAD[@]}" -scale "${SCALE:-1}" seed || exit 1
# core-api again: it reads the plant (machines, counters, detectors) at start.
kill "$CORE"
sleep 2
start_core
psql -h 127.0.0.1 -p "$PGPORT" -U "$PGUSER" -d "$DB" -qc "SELECT pg_stat_statements_reset()" > /dev/null 2>&1

echo "== bench (${USERS:-50} users, ${DURATION:-3m})"
"${LOAD[@]}" -users "${USERS:-50}" -duration "${DURATION:-3m}" -json "$WORK/mesload.json" bench
echo "== slowest statements"
"${LOAD[@]}" explain 2> /dev/null | head -25 | cut -c1-240
echo "results: $WORK/mesload.json"
