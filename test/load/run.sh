#!/usr/bin/env bash
# Load test: a whole stack (Postgres, Redis, Mosquitto, core-api,
# engine-historian) run natively, and test/load/loadgen publishing the
# values of tens of thousands of tags as drivers do. It prints, per
# scenario, what was published, what reached tag_history, the backlog,
# the time to catch up, the publish-to-history latency (p50/p95/p99), and
# the CPU and memory each process used.
#
#	PGUSER=test PGPASSWORD=test test/load/run.sh [scenario ...]
#
# A scenario is tags:rate:seconds[:calc] (default: 50000:1000:60 100000:2000:60
# 100000:5000:60 100000:10000:60). calc is the number of calculated tags
# (internal/calc) reading the first tags, made before the run (default 0:
# none, and those of an earlier scenario removed). Ports 6380, 1884, 18082 and
# 19464, so it can run beside the acceptance suite. With everything running:
# test/load/outage.sh is the one that stops things.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=${WORK:-$(mktemp -d)}
PGUSER=${PGUSER:-test}
PGPASSWORD=${PGPASSWORD:-test}
export PGPASSWORD
DB=openedge_load
PIDS=()
cleanup() {
	for p in "${PIDS[@]}"; do kill "$p" 2> /dev/null; done
	redis-cli -p 6380 shutdown nosave > /dev/null 2>&1
}
trap cleanup EXIT
SCENARIOS=("$@")
[ ${#SCENARIOS[@]} -eq 0 ] && SCENARIOS=(50000:1000:60 100000:2000:60 100000:5000:60 100000:10000:60)

cd "$ROOT"
echo "== build (in $WORK)"
for p in core-api engine-historian; do go build -o "$WORK/$p" "./services/$p" || exit 1; done
# HISTORIAN_BIN: another build of the historian, to compare (before/after).
[ -n "${HISTORIAN_BIN:-}" ] && cp "$HISTORIAN_BIN" "$WORK/engine-historian"
go build -o "$WORK/loadgen" ./test/load/loadgen || exit 1

echo "== stack"
psql -h 127.0.0.1 -U "$PGUSER" -d postgres -qc "DROP DATABASE IF EXISTS $DB" -c "CREATE DATABASE $DB" || exit 1
python3 -I test/acceptance/plain_schema.py migrations/*.sql > "$WORK/schema.sql"
psql -h 127.0.0.1 -U "$PGUSER" -d "$DB" -q -f "$WORK/schema.sql" > "$WORK/schema.log" 2>&1
redis-server --port 6380 --daemonize yes --save '' > /dev/null
cp "$(command -v mosquitto)" "$WORK/mosquitto-bin"
printf 'listener 1884 127.0.0.1\nallow_anonymous true\nmax_queued_messages 1000000\nmax_inflight_messages 5000\n' > "$WORK/mosquitto.conf"
[ "$(id -u)" = 0 ] && echo "user root" >> "$WORK/mosquitto.conf"
"$WORK/mosquitto-bin" -c "$WORK/mosquitto.conf" > "$WORK/mosquitto.log" 2>&1 &
MOSQ=$!
PIDS+=($MOSQ)
sleep 1
COMMON=(DB_HOST=127.0.0.1 DB_USER="$PGUSER" DB_PASSWORD="$PGPASSWORD" DB_NAME=$DB MQTT_HOST=127.0.0.1 MQTT_PORT=1884
	REDIS_HOST=127.0.0.1 REDIS_PORT=6380 HISTORIAN_SPOOL_DIR="$WORK/historian-spool" HISTORIAN_METRICS_ADDR=127.0.0.1:19464)
env "${COMMON[@]}" JWT_SECRET=load-test-secret-key-minimum-32-chars-ok OPENEDGE_INITIAL_ADMIN_PASSWORD='Load-Test-Pass-2026!' \
	PORT=18082 FORECAST_ENABLED=false "$WORK/core-api" > "$WORK/core-api.log" 2>&1 &
CORE=$!
PIDS+=($CORE)
for _ in $(seq 60); do curl -sf http://127.0.0.1:18082/health > /dev/null && break; sleep 1; done
env "${COMMON[@]}" "$WORK/engine-historian" > "$WORK/historian.log" 2>&1 &
HIST=$!
PIDS+=($HIST)
sleep 3
DSN="postgres://$PGUSER:$PGPASSWORD@127.0.0.1:5432/$DB?sslmode=disable"

# cpu_ms PID: user+system CPU the process has used, in milliseconds.
cpu_ms() { awk '{print ($14+$15)*10}' "/proc/$1/stat" 2> /dev/null || echo 0; }
# Postgres runs a process per connection: a snapshot of each one's CPU, and
# the difference between two snapshots (a process born in between counts
# whole).
pg_snap() { for p in $(pgrep -u postgres); do echo "$p $(cpu_ms "$p")"; done; }
pg_delta() { awk 'NR==FNR {a[$1]=$2; next} {d += $2 - ($1 in a ? a[$1] : 0)} END {print d+0}' "$1" "$2"; }
rss_mb() { awk '/VmRSS/ {printf "%d", $2/1024}' "/proc/$1/status" 2> /dev/null || echo 0; }

echo "== scenarios"
for sc in "${SCENARIOS[@]}"; do
	IFS=: read -r tags rate secs calc <<< "$sc"
	calc=${calc:-0}
	"$WORK/loadgen" -dsn "$DSN" -mqtt 127.0.0.1:1884 -tags "$tags" -calc "$calc" -setup-only > /dev/null 2>&1
	# The engine reloads the definitions and warms the windows up.
	[ "$calc" != 0 ] && sleep 10
	# A restart of the services would hide a leak: they keep running across
	# scenarios. They hear about the new tags as they would in production
	# (core-api and the historian cache tag lookups).
	c0=$(cpu_ms $CORE) h0=$(cpu_ms $HIST) m0=$(cpu_ms $MOSQ)
	pg_snap > "$WORK/pg0"
	t0=$(date +%s%N)
	"$WORK/loadgen" -dsn "$DSN" -mqtt 127.0.0.1:1884 -tags "$tags" -calc "$calc" -rate "$rate" -duration "${secs}s" -drain 3m \
		> "$WORK/result-$sc.json" 2> "$WORK/loadgen-$sc.log"
	t1=$(date +%s%N)
	wall=$(( (t1 - t0) / 1000000 ))
	c1=$(cpu_ms $CORE) h1=$(cpu_ms $HIST) m1=$(cpu_ms $MOSQ)
	pg_snap > "$WORK/pg1"
	python3 - "$WORK/result-$sc.json" "$wall" $((c1 - c0)) $((h1 - h0)) $((m1 - m0)) "$(pg_delta "$WORK/pg0" "$WORK/pg1")" \
		"$(rss_mb $CORE)" "$(rss_mb $HIST)" << 'PY'
import json, sys
r = json.load(open(sys.argv[1]))
wall, core, hist, mosq, pg, core_mb, hist_mb = (float(x) for x in sys.argv[2:9])
cpu = lambda ms: f"{100 * ms / wall:.0f}%"
print(f"  {r['tags']:>6} tags {r['rate_per_s']:>5}/s for {r['duration_s']:.0f}s: published {r['published_per_s']:.0f}/s, "
      f"stored {r['stored']}/{r['published']} (lost {r['lost']}), max backlog {r['max_backlog_rows']}, "
      f"caught up in {r['drain_s']:.1f}s, latency p50 {r['latency_p50_ms']:.0f} ms p95 {r['latency_p95_ms']:.0f} ms "
      f"p99 {r['latency_p99_ms']:.0f} ms")
print(f"         CPU (of one core) core-api {cpu(core)}, historian {cpu(hist)}, mosquitto {cpu(mosq)}, "
      f"postgres {cpu(pg)}; RSS core-api {core_mb:.0f} MB, historian {hist_mb:.0f} MB")
if r.get('calc_tags'):
    print(f"         {r['calc_tags']} calculated tags: {r['calc_evaluations']} evaluations, "
          f"{r['calc_stored']} calculated values stored")
PY
done
echo "(results and logs in $WORK)"
