#!/usr/bin/env bash
# Active/standby failover, for real: two Postgres clusters (a primary and a
# streaming replica made with pg_basebackup), core-api on each in
# OPENEDGE_HA_MODE=replica, then the primary killed and the replica
# promoted, as keepalived's notify script does on the standby server.
#
#	test/ha/run.sh            (as root: Postgres runs as the postgres user)
#
# Checks: who is active before and after, that a write on the active server
# reaches the standby, the replication state each side reports, and how long
# the standby takes to say it is active once promoted.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=${WORK:-$(mktemp -d)}
PGBIN=${PGBIN:-$(ls -d /usr/lib/postgresql/*/bin | tail -1)}
# The clusters live where the postgres user can reach them.
PGROOT=${PGROOT:-/var/lib/postgresql/openedge-ha-test}
PASS=0
FAIL=0
PIDS=()
as_pg() { runuser -u postgres -- "$@"; }
cleanup() {
	for p in "${PIDS[@]}"; do kill "$p" 2> /dev/null; done
	as_pg "$PGBIN/pg_ctl" -D "$PGROOT/pg1" stop -m immediate > /dev/null 2>&1
	as_pg "$PGBIN/pg_ctl" -D "$PGROOT/pg2" stop -m immediate > /dev/null 2>&1
	redis-cli -p 6381 shutdown nosave > /dev/null 2>&1
}
trap cleanup EXIT
check() {
	if [ "$2" == "$3" ]; then
		printf '  PASS  %s\n' "$1"
		PASS=$((PASS + 1))
	else
		printf '  FAIL  %s: expected %s, got %s\n' "$1" "$2" "$3"
		FAIL=$((FAIL + 1))
	fi
}
code() { curl -s -o "$WORK/last.json" -w '%{http_code}' "$1"; }
json() { python3 -c "import json; print(json.load(open('$WORK/last.json'))$1)"; }
q1() { as_pg "$PGBIN/psql" -h 127.0.0.1 -p 5441 -d openedge -tAc "$1"; }
q2() { as_pg "$PGBIN/psql" -h 127.0.0.1 -p 5442 -d openedge -tAc "$1"; }

cd "$ROOT"
echo "== build (in $WORK)"
mkdir -p "$WORK"
if [ -n "${CORE_API_BIN:-}" ]; then
	cp "$CORE_API_BIN" "$WORK/core-api"
else
	go build -o "$WORK/core-api" ./services/core-api || exit 1
fi
rm -rf "$PGROOT" && mkdir -p "$PGROOT" && chown postgres "$PGROOT"

echo "== the primary, and a replica streaming from it"
mkdir -p "$PGROOT/pg1" && chown postgres "$PGROOT/pg1"
as_pg "$PGBIN/initdb" -D "$PGROOT/pg1" -A trust -U postgres > "$WORK/initdb.log" 2>&1 || { cat "$WORK/initdb.log"; exit 1; }
cat >> "$PGROOT/pg1/postgresql.conf" << 'EOF'
port = 5441
listen_addresses = '127.0.0.1'
unix_socket_directories = '/tmp'
wal_level = replica
max_wal_senders = 5
hot_standby = on
EOF
echo "host replication all 127.0.0.1/32 trust" >> "$PGROOT/pg1/pg_hba.conf"
as_pg "$PGBIN/pg_ctl" -D "$PGROOT/pg1" -l "$PGROOT/pg1.log" start -w > /dev/null || exit 1
as_pg "$PGBIN/psql" -h 127.0.0.1 -p 5441 -d postgres -qc "CREATE DATABASE openedge"
python3 -I test/acceptance/plain_schema.py migrations/*.sql > "$WORK/schema.sql"
cp "$WORK/schema.sql" "$PGROOT/schema.sql" && chown postgres "$PGROOT/schema.sql"
as_pg "$PGBIN/psql" -h 127.0.0.1 -p 5441 -d openedge -q -f "$PGROOT/schema.sql" > "$WORK/schema.log" 2>&1
mkdir -p "$PGROOT/pg2" && chown postgres "$PGROOT/pg2" && chmod 700 "$PGROOT/pg2"
as_pg "$PGBIN/pg_basebackup" -h 127.0.0.1 -p 5441 -D "$PGROOT/pg2" -R -X stream > "$WORK/basebackup.log" 2>&1 || exit 1
sed -i 's/^port = 5441/port = 5442/' "$PGROOT/pg2/postgresql.conf"
as_pg "$PGBIN/pg_ctl" -D "$PGROOT/pg2" -l "$PGROOT/pg2.log" start -w > /dev/null || exit 1
check "the replica is in recovery" t "$(q2 'SELECT pg_is_in_recovery()')"

echo "== core-api on each server"
redis-server --port 6381 --daemonize yes --save '' > /dev/null
COMMON=(DB_HOST=127.0.0.1 DB_USER=postgres DB_PASSWORD=x DB_NAME=openedge REDIS_HOST=127.0.0.1 REDIS_PORT=6381
	MQTT_HOST=127.0.0.1 MQTT_PORT=1 JWT_SECRET=ha-test-secret-key-minimum-32-chars-ok FORECAST_ENABLED=false
	OPENEDGE_HA_MODE=replica OPENEDGE_INITIAL_ADMIN_PASSWORD='Ha-Test-Pass-2026!')
# Each server knows the other's database: the one promoted later wins.
PEER_A="postgres://postgres@127.0.0.1:5442/openedge?sslmode=disable"
PEER_B="postgres://postgres@127.0.0.1:5441/openedge?sslmode=disable"
env "${COMMON[@]}" DB_PORT=5441 PORT=18083 OPENEDGE_NODE_NAME=server-a OPENEDGE_HA_PEER_DSN="$PEER_A" \
	"$WORK/core-api" > "$WORK/core-a.log" 2>&1 &
PIDS+=($!)
# The standby's core-api starts against a read-only database: the
# migrations it cannot run must not stop it.
env "${COMMON[@]}" DB_PORT=5442 PORT=18084 OPENEDGE_NODE_NAME=server-b OPENEDGE_HA_PEER_DSN="$PEER_B" \
	"$WORK/core-api" > "$WORK/core-b.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 60); do curl -sf http://127.0.0.1:18083/health > /dev/null && curl -sf http://127.0.0.1:18084/health > /dev/null && break; sleep 1; done
check "server A answers /health/ha as the active one" "200 active server-a" "$(code http://127.0.0.1:18083/health/ha) $(json '["role"]') $(json '["node"]')"
check "server B answers as the standby (503: no traffic to it)" "503 standby" "$(code http://127.0.0.1:18084/health/ha) $(json '["role"]')"

q1 "INSERT INTO organizations (name) VALUES ('Written on A')" > /dev/null
for _ in $(seq 20); do [ "$(q2 "SELECT count(*) FROM organizations WHERE name = 'Written on A'")" == 1 ] && break; sleep 0.2; done
check "a write on the active server reaches the standby" 1 "$(q2 "SELECT count(*) FROM organizations WHERE name = 'Written on A'")"
check "the primary sees its replica streaming" streaming "$(q1 "SELECT state FROM pg_stat_replication LIMIT 1")"

echo "== failover: the primary dies, the replica is promoted"
as_pg "$PGBIN/pg_ctl" -D "$PGROOT/pg1" stop -m immediate > /dev/null
check "server A, its database gone, no longer claims to be active" 503 "$(code http://127.0.0.1:18083/health/ha)"
t0=$(date +%s%N)
as_pg "$PGBIN/pg_ctl" -D "$PGROOT/pg2" promote -w > /dev/null
for _ in $(seq 100); do [ "$(code http://127.0.0.1:18084/health/ha)" == 200 ] && break; sleep 0.1; done
t1=$(date +%s%N)
check "server B is active once its database is promoted" "200 active" "$(code http://127.0.0.1:18084/health/ha) $(json '["role"]')"
echo "  (server B active $(( (t1 - t0) / 1000000 )) ms after the promotion was asked)"
q2 "INSERT INTO organizations (name) VALUES ('Written on B')" > /dev/null
check "the new active server takes writes" 1 "$(q2 "SELECT count(*) FROM organizations WHERE name = 'Written on B'")"
check "and has every write of the old one" 1 "$(q2 "SELECT count(*) FROM organizations WHERE name = 'Written on A'")"

echo "== the old server comes back with its database still a primary"
# Nobody demoted it (the usual mistake after a failover): two primaries.
as_pg "$PGBIN/pg_ctl" -D "$PGROOT/pg1" -l "$PGROOT/pg1.log" start -w > /dev/null
check "its database is a primary again" f "$(q1 'SELECT pg_is_in_recovery()')"
for _ in $(seq 50); do [ "$(code http://127.0.0.1:18083/health/ha)" == 503 ] && break; sleep 0.2; done
check "server A sees B promoted after it and stays standby (no second active server)" "503 standby" \
	"$(code http://127.0.0.1:18083/health/ha) $(json '["role"]')"
check "server B stays the active one" "200 active" "$(code http://127.0.0.1:18084/health/ha) $(json '["role"]')"

echo
echo "== $PASS passed, $FAIL failed (logs in $WORK, Postgres logs in $PGROOT)"
[ "$FAIL" -eq 0 ]
