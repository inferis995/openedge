#!/usr/bin/env bash
# Failures under load: does every value published reach the history, once,
# when parts of the platform stop?
#
#	test/load/outage.sh                       about three minutes, 1000 values/s
#	RATE=3000 TAGS=20000 test/load/outage.sh
#	HISTORIAN_BIN=/path/to/another/build test/load/outage.sh   to compare builds
#
# Postgres (TimescaleDB), Mosquitto and Redis run in containers with the
# configuration this repository ships (postgres/postgresql.conf,
# mosquitto/config, mosquitto/docker-entrypoint.sh) and the limits of
# docker-compose.yml; core-api (for the schema) and engine-historian run on
# this machine. test/load/loadgen -exact publishes as drivers do and, at the
# end, compares every value with the history. Meanwhile:
#
#	 10 s  Postgres stops, for PG_DOWN seconds (default 60)
#	       a third in: the historian is killed (kill -9) and started again
#	       two thirds in: the broker is restarted
#	 +5 s  after Postgres is back: the historian is stopped (SIGTERM), stays
#	       down 10 s, and is started again
#	+15 s  the historian is killed once more, Postgres up
#	+10 s  Postgres is frozen for PG_FROZEN seconds (default 40): it closes no
#	       connection, takes new ones and says nothing, like a server whose
#	       disk hangs
#
# STEPS=none runs the same load with no failure: the sustained rate.
#
# Needs Docker, Go and curl. Everything it starts is named $PREFIX-* and
# removed at the end; ports are on 127.0.0.1 (PORT_BASE, default 25700).
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=${WORK:-$(mktemp -d)}
PREFIX=${PREFIX:-openedge-outage}
PORT_BASE=${PORT_BASE:-25700}
PG_IMAGE=${PG_IMAGE:-timescale/timescaledb:latest-pg16}
MQTT_IMAGE=${MQTT_IMAGE:-eclipse-mosquitto:2}
RATE=${RATE:-1000}
TAGS=${TAGS:-5000}
DRIVERS=${DRIVERS:-8}
PG_DOWN=${PG_DOWN:-60}
PG_FROZEN=${PG_FROZEN:-40}
STEPS=${STEPS:-all}
DURATION=${DURATION:-$([ "$STEPS" = none ] && echo 60 || echo $((PG_DOWN + PG_FROZEN + 60)))}
PG_PORT=$PORT_BASE MQTT_PORT=$((PORT_BASE + 1)) REDIS_PORT=$((PORT_BASE + 2)) API_PORT=$((PORT_BASE + 3)) METRICS_PORT=$((PORT_BASE + 4))
MQTT_USER=core-api MQTT_PASS=outage-test-broker-password
CORE=0 HIST=0

cleanup() {
	[ "$HIST" != 0 ] && kill "$HIST" 2> /dev/null
	[ "$CORE" != 0 ] && kill "$CORE" 2> /dev/null
	if [ -z "${KEEP:-}" ]; then
		docker rm -fv "$PREFIX-postgres" "$PREFIX-mosquitto" "$PREFIX-redis" > /dev/null 2>&1
	fi
}
trap cleanup EXIT
fail() { echo "ERROR: $*" >&2; exit 1; }
say() { printf '  %6.1f s  %s\n' "$(awk -v a="$(date +%s.%N)" -v b="$T0" 'BEGIN { print a - b }')" "$*"; }

cd "$ROOT"
mkdir -p "$WORK" && WORK=$(cd "$WORK" && pwd) || exit 1
rm -rf "$WORK/historian-spool" "$WORK/driver-spool" "$WORK"/*.log
echo "== build (in $WORK)"
for p in core-api engine-historian; do
	over=$([ "$p" = core-api ] && echo "${CORE_API_BIN:-}" || echo "${HISTORIAN_BIN:-}")
	if [ -n "$over" ]; then cp "$over" "$WORK/$p" || exit 1; else go build -o "$WORK/$p" "./services/$p" || exit 1; fi
done
go build -o "$WORK/loadgen" ./test/load/loadgen || exit 1

echo "== stack"
docker rm -fv "$PREFIX-postgres" "$PREFIX-mosquitto" "$PREFIX-redis" > /dev/null 2>&1
docker run -d --name "$PREFIX-postgres" -m 4g -p "127.0.0.1:$PG_PORT:5432" -e POSTGRES_DB=industrial_edge \
	-e POSTGRES_USER=industrial_user -e POSTGRES_PASSWORD=x -v "$ROOT/migrations:/docker-entrypoint-initdb.d:ro" \
	-v "$ROOT/postgres/postgresql.conf:/etc/postgresql/postgresql.conf:ro" "$PG_IMAGE" \
	postgres -c config_file=/etc/postgresql/postgresql.conf -c max_connections=300 > /dev/null || exit 1
# A copy: the broker writes its accounts beside its configuration.
rm -rf "$WORK/mosquitto" && mkdir -p "$WORK/mosquitto/data" && cp "$ROOT/mosquitto/config/mosquitto.conf" "$WORK/mosquitto/"
[ -n "${MOSQUITTO_CONF:-}" ] && cp "$MOSQUITTO_CONF" "$WORK/mosquitto/mosquitto.conf"
docker run -d --name "$PREFIX-mosquitto" -m "${MOSQUITTO_MEM_LIMIT:-256m}" -p "127.0.0.1:$MQTT_PORT:1883" \
	-e MQTT_ADMIN_USER=$MQTT_USER -e MQTT_ADMIN_PASSWORD=$MQTT_PASS -v "$WORK/mosquitto:/mosquitto/config" -v /mosquitto/data \
	-v "$ROOT/mosquitto/docker-entrypoint.sh:/openedge-mosquitto-entrypoint.sh:ro" \
	--entrypoint /openedge-mosquitto-entrypoint.sh "$MQTT_IMAGE" /usr/sbin/mosquitto -c /mosquitto/config/mosquitto.conf > /dev/null || exit 1
docker run -d --name "$PREFIX-redis" -m 512m -p "127.0.0.1:$REDIS_PORT:6379" redis:7-alpine \
	redis-server --appendonly yes --maxmemory 256mb --maxmemory-policy allkeys-lru > /dev/null || exit 1
pg_ready() { docker exec "$PREFIX-postgres" pg_isready -h 127.0.0.1 -U industrial_user -d industrial_edge > /dev/null 2>&1; }
for _ in $(seq 120); do pg_ready && break; sleep 1; done
pg_ready || fail "Postgres did not start: docker logs $PREFIX-postgres"
COMMON=(DB_HOST=127.0.0.1 DB_PORT="$PG_PORT" DB_USER=industrial_user DB_PASSWORD=x DB_NAME=industrial_edge
	MQTT_HOST=127.0.0.1 MQTT_PORT="$MQTT_PORT" MQTT_USERNAME=$MQTT_USER MQTT_PASSWORD=$MQTT_PASS
	REDIS_HOST=127.0.0.1 REDIS_PORT="$REDIS_PORT")
env "${COMMON[@]}" JWT_SECRET=outage-test-secret-key-minimum-32-chars OPENEDGE_INITIAL_ADMIN_PASSWORD='Outage-Test-Pass-2026!' \
	PORT="$API_PORT" FORECAST_ENABLED=false BACKUP_PATH="$WORK/backups" "$WORK/core-api" > "$WORK/core-api.log" 2>&1 &
CORE=$!
for _ in $(seq 120); do curl -sf "http://127.0.0.1:$API_PORT/ready" > /dev/null && break; sleep 1; done
curl -sf "http://127.0.0.1:$API_PORT/ready" > /dev/null || fail "core-api is not ready: $WORK/core-api.log"

historian_start() {
	env "${COMMON[@]}" HISTORIAN_METRICS_ADDR="127.0.0.1:$METRICS_PORT" HISTORIAN_SPOOL_DIR="$WORK/historian-spool" \
		"$WORK/engine-historian" >> "$WORK/historian.log" 2>&1 &
	HIST=$!
}
historian_stop() { # signal
	kill "-$1" "$HIST" 2> /dev/null
	wait "$HIST" 2> /dev/null
	HIST=0
}
DSN="postgres://industrial_user:x@127.0.0.1:$PG_PORT/industrial_edge?sslmode=disable"
GEN=("$WORK/loadgen" -dsn "$DSN" -mqtt "127.0.0.1:$MQTT_PORT" -mqtt-user $MQTT_USER -mqtt-pass $MQTT_PASS -tags "$TAGS")
"${GEN[@]}" -setup-only 2> "$WORK/setup.log" || { cat "$WORK/setup.log"; exit 1; }
historian_start
sleep 4

echo "== $TAGS tags, $RATE values/s for $DURATION s ($([ "$STEPS" = none ] && echo "no failures" || echo "Postgres down for $PG_DOWN s, frozen for $PG_FROZEN s"))"
T0=$(date +%s.%N)
"${GEN[@]}" -exact -spool "$WORK/driver-spool" -rate "$RATE" -conns "$DRIVERS" -duration "${DURATION}s" -drain 5m \
	> "$WORK/result.json" 2> "$WORK/loadgen.log" &
GENPID=$!
if [ "$STEPS" != none ]; then
	third=$((PG_DOWN / 3))
	sleep 10
	docker stop -t 5 "$PREFIX-postgres" > /dev/null
	say "Postgres stopped"
	sleep "$third"
	historian_stop KILL
	historian_start
	say "historian killed (-9) and started again"
	sleep "$third"
	docker restart -t 10 "$PREFIX-mosquitto" > /dev/null
	say "broker restarted"
	sleep "$third"
	docker start "$PREFIX-postgres" > /dev/null
	for _ in $(seq 60); do pg_ready && break; sleep 0.5; done
	say "Postgres back"
	sleep 5
	historian_stop TERM
	say "historian stopped (SIGTERM)"
	sleep 10
	historian_start
	say "historian started"
	sleep 5
	historian_stop KILL
	historian_start
	say "historian killed (-9) and started again"
	sleep 10
	docker pause "$PREFIX-postgres" > /dev/null
	say "Postgres frozen"
	sleep "$PG_FROZEN"
	say "values on disk: $(curl -s "http://127.0.0.1:$METRICS_PORT/metrics" | awk '$1 == "openedge_historian_spool_rows" { print $2 }')"
	docker unpause "$PREFIX-postgres" > /dev/null
	say "Postgres goes on"
fi
wait "$GENPID" || { cat "$WORK/loadgen.log"; exit 1; }
curl -s "http://127.0.0.1:$METRICS_PORT/metrics" 2> /dev/null | grep '^openedge_historian' > "$WORK/metrics.txt"
python3 -I - "$WORK/result.json" << 'PY'
import json, sys
r = json.load(open(sys.argv[1]))
print(f"== published {r['published']}, stored {r['stored']}, lost {r['lost']}, stored twice {r['duplicates']}; "
      f"caught up {r['caught_up_s']:.1f} s after the last value")
if r['lost']:
    print(f"   the lost values were published between {r['lost_from_s']:.0f} s and {r['lost_to_s']:.0f} s")
sys.exit(1 if r['lost'] or r['duplicates'] else 0)
PY
code=$?
echo "(results and logs in $WORK)"
exit $code
