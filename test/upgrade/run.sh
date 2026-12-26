#!/usr/bin/env bash
#
# Upgrade test, N-1 -> N: a database written by the previous release must come
# through this checkout's migrations with every row, and the application on top
# of it must work.
#
# 1. Pick the previous release: the newest vX.Y.Z tag reachable from HEAD that
#    is not HEAD itself (pre-releases skipped). With no such tag, the
#    merge-base with origin/master. UPGRADE_FROM=<ref> overrides both.
# 2. Build core-api from that ref (git archive, nothing checked out) and from
#    this checkout, each with its version linked in.
# 3. A fresh Postgres cluster. The previous ref's base schema
#    (migrations/*.sql, the docker-entrypoint-initdb.d path) and then the
#    previous core-api's own migrations, as a customer installed it.
# 4. Representative data through the previous release's API: an organization,
#    a site, an area, a gateway, tags, an organization user, disabled modules;
#    history rows written as the historian does, straight into tag_history;
#    an audit trail of years (AUDIT_ROWS).
# 5. Stop it. Record every table's row count and every column.
# 6. Start this checkout's core-api on the same database, while another session
#    holds what a running pg_dump holds: a read lock on every table, for longer
#    than any timeout of the application (HOLD_SECONDS). Then:
#    - it says it is alive but not ready, and waits;
#    - it is healthy and ready once the locks are gone, no statement of the
#      migrations failed, and it reports this checkout's version;
#    - the admin and the organization user still log in with their passwords;
#    - the organization, its tags, their history and its module settings read
#      back through the API as written;
#    - the audit trail written before the upgrade is sealed in the hash chain
#      and verifies, and what is done after the upgrade is audited;
#    - no table and no column disappeared, no table lost rows;
#    - a restart changes nothing (the migrations are idempotent) and takes
#      seconds;
#    - the upgraded schema has every column a FRESH install of this checkout
#      has: a column added only in migrations/*.sql never reaches an existing
#      database (CLAUDE.md, migrations/README.md), and this is where it shows.
#
# Postgres runs as the postgres user, so as root:
#
#	sudo env "PATH=$PATH" test/upgrade/run.sh
#
# Needs: Go, git (with the tags), the Postgres server binaries
# (/usr/lib/postgresql/*/bin, or PGBIN), redis-server, curl, python3. No
# Docker. Ports: 5451 (Postgres), 6383 (Redis), 18181-18182 (core-api).
#
# In CI the build runs first as the runner user (UPGRADE_BUILD_ONLY=1), so the
# Go caches stay the runner's, then the rest as root reuses the binaries in
# $WORK.
#
# Environment:
#   UPGRADE_FROM          ref to upgrade from (default: see 1.)
#   UPGRADE_ALLOW_SHRINK  tables allowed to lose rows on upgrade, space
#                         separated, each with a reason in the PR that adds it
#   UPGRADE_ALLOW_DROP    "table" (with its columns) or "table.column" allowed
#                         to disappear, space separated
#   UPGRADE_BUILD_ONLY=1  build both binaries into $WORK and stop
#   AUDIT_ROWS            audit records before the upgrade (default 120000)
#   HOLD_SECONDS          how long the read locks are held (default 35)
#   WORK                  working directory (default: a new temp dir)
#
# Exit status: 0 when every check passes.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=${WORK:-$(mktemp -d)}
mkdir -p "$WORK"
PORT_PG=5451
PORT_REDIS=6383
PORT_API=18181
PORT_FRESH=18182
API=http://127.0.0.1:$PORT_API/api
ADMIN_PASS='Upgrade-Test-Pass-2026!'
USER_PASS='Upgrade-User-Pass-2026!'
AUDIT_ROWS=${AUDIT_ROWS:-120000}
HOLD_SECONDS=${HOLD_SECONDS:-35}
JWT=upgrade-test-secret-key-minimum-32-chars-ok
ENC=upgrade-test-encryption-key-32by
# Tables a release does without on purpose. backup_settings: what was in force
# there is moved into the settings the page shows (internal/db/backup.go).
RETIRED="backup_settings"
PASS=0
FAIL=0
PIDS=()

# git refuses a checkout owned by another user ("dubious ownership"), which is
# what this is when CI runs the script with sudo.
g() { git -C "$ROOT" -c safe.directory="$ROOT" "$@"; }

check() { # check "description" expected actual
	if [ "$2" == "$3" ]; then
		printf '  PASS  %s\n' "$1"
		PASS=$((PASS + 1))
	else
		printf '  FAIL  %s: expected %s, got %s\n' "$1" "$2" "$3"
		FAIL=$((FAIL + 1))
	fi
}
fail() { printf '  FAIL  %s\n' "$1"; FAIL=$((FAIL + 1)); }

# ── 1. The previous release ───────────────────────────────────────────────────
resolve_from() {
	local head t
	head=$(g rev-parse HEAD)
	if [ -n "${UPGRADE_FROM:-}" ]; then
		g rev-parse --verify --quiet "${UPGRADE_FROM}^{commit}" > /dev/null || {
			echo "UPGRADE_FROM=$UPGRADE_FROM is not a commit here (fetch the tags: git fetch --tags)" >&2
			return 1
		}
		echo "$UPGRADE_FROM"
		return
	fi
	while read -r t; do
		[ -z "$t" ] && continue
		case "$t" in *-*) continue ;; esac # v3.21.0-rc.1: not a release a customer runs
		[ "$(g rev-parse "$t^{commit}")" == "$head" ] && continue
		echo "$t"
		return
	done < <(g tag --merged HEAD --list 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname)
	# No release tag in this history (a fork, a shallow clone without tags).
	t=$(g merge-base HEAD origin/master 2> /dev/null || true)
	if [ -n "$t" ] && [ "$t" != "$head" ]; then
		echo "$t"
		return
	fi
	g rev-parse --verify --quiet HEAD~1 || {
		echo "no previous release, no origin/master and no parent commit to upgrade from" >&2
		return 1
	}
}

build() { # build <source dir> <version> <commit> <output>
	local pkg=github.com/ralph/industrial-edge-middleware/internal/version
	(cd "$1" && CGO_ENABLED=0 go build \
		-ldflags "-X $pkg.Version=$2 -X $pkg.Commit=$3" \
		-o "$4" ./services/core-api)
}

if [ "${UPGRADE_BUILD_ONLY:-}" != 1 ] && [ -x "$WORK/core-api-prev" ] && [ -x "$WORK/core-api-new" ] && [ -s "$WORK/from-ref" ]; then
	FROM=$(cat "$WORK/from-ref")
	echo "== reusing the binaries in $WORK (upgrade from $FROM)"
else
	FROM=$(resolve_from) || exit 2
	echo "$FROM" > "$WORK/from-ref"
	FROM_COMMIT=$(g rev-parse --short=12 "$FROM^{commit}")
	FROM_VERSION=$(g describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' "$FROM" 2> /dev/null | sed 's/^v//')
	NEW_COMMIT=$(g rev-parse --short=12 HEAD)
	NEW_VERSION=$(g describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' HEAD 2> /dev/null | sed 's/^v//')
	echo "== build: $FROM ($FROM_COMMIT) -> HEAD ($NEW_COMMIT), in $WORK"
	rm -rf "$WORK/prev-src" && mkdir -p "$WORK/prev-src"
	g archive "$FROM" | tar -x -C "$WORK/prev-src" || exit 2
	build "$WORK/prev-src" "${FROM_VERSION:-$FROM_COMMIT}" "$FROM_COMMIT" "$WORK/core-api-prev" || exit 2
	build "$ROOT" "${NEW_VERSION:-dev}" "$NEW_COMMIT" "$WORK/core-api-new" || exit 2
	# The base schema each side ships, for a plain Postgres (no TimescaleDB).
	python3 -I "$ROOT/test/acceptance/plain_schema.py" "$WORK"/prev-src/migrations/*.sql > "$WORK/schema-prev.sql"
	python3 -I "$ROOT/test/acceptance/plain_schema.py" "$ROOT"/migrations/*.sql > "$WORK/schema-new.sql"
	echo "${NEW_VERSION:-dev}" > "$WORK/new-version"
	if [ "${UPGRADE_BUILD_ONLY:-}" == 1 ]; then
		echo "built; run again (as root) to test the upgrade"
		exit 0
	fi
fi
NEW_VERSION=$(cat "$WORK/new-version")

# ── Infrastructure ───────────────────────────────────────────────────────────
for port in $PORT_PG $PORT_REDIS $PORT_API $PORT_FRESH; do
	if (exec 3<> "/dev/tcp/127.0.0.1/$port") 2> /dev/null; then
		echo "port $port is already in use: stop the previous run first" >&2
		exit 2
	fi
done

PGBIN=${PGBIN:-$(ls -d /usr/lib/postgresql/*/bin 2> /dev/null | sort -V | tail -1)}
if [ ! -x "$PGBIN/initdb" ]; then
	echo "no Postgres server binaries (initdb) in '${PGBIN}': install postgresql or set PGBIN" >&2
	exit 2
fi
# initdb refuses to run as root: as root the cluster belongs to postgres.
if [ "$(id -u)" == 0 ]; then
	PGROOT=${PGROOT:-/var/lib/postgresql/openedge-upgrade-test}
	as_pg() { runuser -u postgres -- "$@"; }
else
	PGROOT=${PGROOT:-$WORK/pg}
	as_pg() { "$@"; }
fi

cleanup() {
	for p in "${PIDS[@]}"; do kill "$p" 2> /dev/null; done
	wait 2> /dev/null
	as_pg "$PGBIN/pg_ctl" -D "$PGROOT/data" stop -m immediate > /dev/null 2>&1
	redis-cli -p $PORT_REDIS shutdown nosave > /dev/null 2>&1
}
trap cleanup EXIT

q() { as_pg "$PGBIN/psql" -h 127.0.0.1 -p $PORT_PG -U postgres -d "${DB:-openedge}" -v ON_ERROR_STOP=1 -tAq -c "$1"; }

echo "== Postgres ($PGBIN) in $PGROOT"
rm -rf "$PGROOT" && mkdir -p "$PGROOT" && { [ "$(id -u)" != 0 ] || chown postgres "$PGROOT"; }
as_pg "$PGBIN/initdb" -D "$PGROOT/data" -A trust -U postgres > "$WORK/initdb.log" 2>&1 || {
	cat "$WORK/initdb.log"
	exit 2
}
{
	echo "port = $PORT_PG"
	echo "listen_addresses = '127.0.0.1'"
	echo "unix_socket_directories = '$PGROOT'"
	echo "fsync = off"
} | as_pg tee -a "$PGROOT/data/postgresql.conf" > /dev/null
as_pg "$PGBIN/pg_ctl" -D "$PGROOT/data" -l "$PGROOT/postgres.log" start -w > /dev/null || {
	cat "$PGROOT/postgres.log"
	exit 2
}
DB=postgres q "CREATE DATABASE openedge" || exit 2
DB=postgres q "CREATE DATABASE openedge_fresh" || exit 2
redis-server --port $PORT_REDIS --bind 127.0.0.1 --daemonize yes --save '' > /dev/null || exit 2

COMMON=(DB_HOST=127.0.0.1 DB_PORT="$PORT_PG" DB_USER=postgres DB_PASSWORD=unused
	REDIS_HOST=127.0.0.1 REDIS_PORT="$PORT_REDIS" MQTT_HOST=127.0.0.1 MQTT_PORT=1
	JWT_SECRET="$JWT" ENCRYPTION_KEY="$ENC" OPENEDGE_INITIAL_ADMIN_PASSWORD="$ADMIN_PASS"
	FORECAST_ENABLED=false API_RATE_LIMIT_PER_MINUTE=60000 API_RATE_LIMIT_BURST=5000)

API_PID=
launch_api() { # launch_api <binary> <db> <port> <log>
	env "${COMMON[@]}" DB_NAME="$2" PORT="$3" "$1" > "$4" 2>&1 &
	API_PID=$!
	PIDS+=("$API_PID")
}
# /health answers while the migrations run; /ready only when they are done.
wait_ready() { # wait_ready <port> <log>
	for _ in $(seq 180); do
		curl -sf "http://127.0.0.1:$1/ready" > /dev/null && return 0
		kill -0 "$API_PID" 2> /dev/null || break
		sleep 1
	done
	echo "core-api is not ready on :$1: $(curl -s "http://127.0.0.1:$1/ready"); last lines of $2:" >&2
	tail -n 30 "$2" >&2
	return 1
}
start_api() { launch_api "$@" && wait_ready "$3" "$4"; } # same arguments as launch_api
stop_api() {
	[ -n "$API_PID" ] || return 0
	kill "$API_PID" 2> /dev/null
	for _ in $(seq 30); do kill -0 "$API_PID" 2> /dev/null || break; sleep 0.5; done
	kill -9 "$API_PID" 2> /dev/null
	wait "$API_PID" 2> /dev/null
	API_PID=
}

TOKEN=
api() { # api METHOD PATH [BODY] -> HTTP status; body in $WORK/last.json
	curl -s -o "$WORK/last.json" -w '%{http_code}' -X "$1" "$API$2" \
		-H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
		${ORG:+-H "X-Organization-ID: $ORG"} ${3:+-d "$3"}
}
json() { python3 -c "import json; print(json.load(open('$WORK/last.json'))$1)" 2> /dev/null; }
disabled_modules() { # of the organization
	api GET "/organizations/$ORG/modules" > /dev/null
	python3 -c "
import json; d=json.load(open('$WORK/last.json'))
print(' '.join(sorted(m['key'] for m in d['modules'] if not m['enabled'])))" 2> /dev/null
}
login() { # login <user> <password> -> token, or empty
	curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
		-d "{\"username\":\"$1\",\"password\":\"$2\"}" |
		python3 -c 'import sys,json; print(json.load(sys.stdin).get("token",""))' 2> /dev/null
}

# The last run of the migrations: "<result> <failed statements>", and on the
# next lines the statements that failed.
last_run() {
	q "SELECT result || ' ' || jsonb_array_length(failed) FROM schema_migrations ORDER BY id DESC LIMIT 1"
	q "SELECT '        failed: ' || (f->>'statement') || ' -- ' || (f->>'error')
	   FROM (SELECT failed FROM schema_migrations ORDER BY id DESC LIMIT 1) r, jsonb_array_elements(r.failed) f"
}

# Every table and its row count; every column. The same query on both sides.
snapshot() { # snapshot <prefix>
	q "SELECT table_name || ' ' || (xpath('/row/c/text()', query_to_xml(
	     format('SELECT count(*) AS c FROM public.%I', table_name), false, true, '')))[1]::text
	   FROM information_schema.tables
	   WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY 1" > "$1.rows"
	q "SELECT table_name || '.' || column_name FROM information_schema.columns
	   WHERE table_schema = 'public' ORDER BY 1" > "$1.columns"
}

# ── 2./3. The previous release, installed ────────────────────────────────────
echo "== the previous release ($FROM) on an empty database"
as_pg "$PGBIN/psql" -h 127.0.0.1 -p $PORT_PG -U postgres -d openedge -q < "$WORK/schema-prev.sql" > "$WORK/schema-prev.log" 2>&1
start_api "$WORK/core-api-prev" openedge $PORT_API "$WORK/core-api-prev.log" || exit 1
check "the previous release is healthy" 200 "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT_API/ready")"

# ── 4. Representative data ───────────────────────────────────────────────────
echo "== data, through the previous release's API"
TOKEN=$(login admin "$ADMIN_PASS")
check "the admin logs in on the previous release" 1 "$([ -n "$TOKEN" ] && echo 1 || echo 0)"
ORG=
check "create an organization" 201 "$(api POST /organizations '{"name":"Upgrade Plant Org"}')"
ORG=$(json '["id"]')
check "create a site" 201 "$(api POST /sites "{\"name\":\"Upgrade Site\",\"org_id\":$ORG}")"
SITE=$(json '["id"]')
check "create an area" 201 "$(api POST /areas "{\"name\":\"Upgrade Line\",\"site_id\":$SITE}")"
AREA=$(json '["id"]')
# Disabled: nothing in this test answers on that address.
check "create a gateway" 201 "$(api POST /gateways "{\"name\":\"Upgrade MB\",\"area_id\":$AREA,\"driver_type\":\"MODBUS_TCP\",\"scan_rate_ms\":1000,\"enabled\":false,\"connection_config\":{\"transport\":\"tcp\",\"ip_address\":\"127.0.0.1\",\"port\":15999,\"slave_id\":1}}")"
GW=$(json '["id"]')
TAGS=()
for spec in "40001|up_setpoint|INT" "40011|up_temperature|REAL" "00001|up_running|BOOL"; do
	IFS='|' read -r code alias dt <<< "$spec"
	check "create tag $alias" 201 "$(api POST /tags "{\"gateway_id\":$GW,\"code\":\"$code\",\"alias\":\"$alias\",\"data_type\":\"$dt\",\"historize\":true}")"
	TAGS+=("$(json '["id"]')")
done
check "create an organization user" 201 "$(api POST /users "{\"username\":\"upgrade_operator\",\"password\":\"$USER_PASS\",\"role\":\"user\",\"full_name\":\"Upgrade Operator\",\"org_id\":$ORG}")"
check "disable two modules for the organization" 200 "$(api PUT "/organizations/$ORG/modules" '{"disabled":["oee","recipes"]}')"
DISABLED=$(disabled_modules) # with those that need one of the two
check "they are" 2 "$(tr ' ' '\n' <<< "$DISABLED" | grep -cxE 'oee|recipes')"
# History as the historian writes it: 2 days of one point per 10 minutes.
HIST_POINTS=288
for t in "${TAGS[@]}"; do
	q "INSERT INTO tag_history (time, tag_id, value, source)
	   SELECT now() - make_interval(mins => 10 * g), $t, g * 0.5, 'mqtt' FROM generate_series(1, $HIST_POINTS) AS g" || fail "insert history for tag $t"
done
check "history written" $((HIST_POINTS * ${#TAGS[@]})) "$(q "SELECT count(*) FROM tag_history")"
q "INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success, created_at)
   SELECT u.id, u.username, (ARRAY['login','tag.write','recipe.load','logout'])[1 + g % 4], '10.0.0.' || (g % 250), 'Mozilla/5.0',
          jsonb_build_object('tag_id', g % 200, 'value', g / 10.0), g % 20 <> 0, now() - make_interval(secs => ($AUDIT_ROWS - g) * 20)
   FROM generate_series(1, $AUDIT_ROWS) AS g
   JOIN users u ON u.username = CASE WHEN g % 2 = 0 THEN 'admin' ELSE 'upgrade_operator' END" || fail "insert the audit trail"

stop_api
snapshot "$WORK/before"

# ── 6. This checkout, on the same database ───────────────────────────────────
echo "== this checkout ($NEW_VERSION) on the previous release's database"
# What pg_dump holds while it runs, for longer than statement_timeout.
{
	echo 'BEGIN;'
	q "SELECT format('LOCK TABLE public.%I IN ACCESS SHARE MODE;', tablename) FROM pg_tables WHERE schemaname = 'public'"
	echo "SELECT pg_sleep($HOLD_SECONDS); COMMIT;"
} > "$WORK/hold.sql"
as_pg "$PGBIN/psql" -h 127.0.0.1 -p $PORT_PG -U postgres -d openedge -q < "$WORK/hold.sql" > "$WORK/hold.log" 2>&1 &
PIDS+=($!)
sleep 1
launch_api "$WORK/core-api-new" openedge $PORT_API "$WORK/core-api-new.log"
sleep 8
check "while the migrations wait for a lock it is alive" 200 "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT_API/health")"
check "and says it is not ready" 503 "$(curl -s -o "$WORK/last.json" -w '%{http_code}' "http://127.0.0.1:$PORT_API/ready")"
echo "        /ready: $(cat "$WORK/last.json")"
wait_ready $PORT_API "$WORK/core-api-new.log" || {
	fail "this checkout does not start on the previous release's database"
	echo "$PASS passed, $FAIL failed"
	exit 1
}
check "/health" 200 "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT_API/health")"
check "/ready (schema, database and Redis)" 200 "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT_API/ready")"
check "no statement of the migrations failed" "ready 0" "$(last_run)"

ORG_SAVED=$ORG
ORG=
TOKEN=$(login admin "$ADMIN_PASS")
check "the admin still logs in with the same password" 1 "$([ -n "$TOKEN" ] && echo 1 || echo 0)"
check "GET /api/system/version" 200 "$(api GET /system/version)"
check "the server reports this checkout's version" "$NEW_VERSION" "$(json '["version"]')"
USER_TOKEN=$(login upgrade_operator "$USER_PASS")
check "the organization user still logs in" 1 "$([ -n "$USER_TOKEN" ] && echo 1 || echo 0)"

ORG=$ORG_SAVED
api GET /organizations > /dev/null
check "the organization is there" 1 "$(python3 -c "
import json; d=json.load(open('$WORK/last.json')); d=d.get('organizations', d) if isinstance(d, dict) else d
print(sum(1 for o in d if o.get('id') == $ORG and o.get('name') == 'Upgrade Plant Org'))" 2> /dev/null)"
api GET "/tags?gateway_id=$GW" > /dev/null
check "its three tags, by alias" "up_running up_setpoint up_temperature" "$(python3 -c "
import json; d=json.load(open('$WORK/last.json')); d=d.get('tags', d.get('data', d)) if isinstance(d, dict) else d
print(' '.join(sorted(t['alias'] for t in d if t.get('gateway_id') == $GW)))" 2> /dev/null)"
START=$(date -u -d '-3 days' +%Y-%m-%dT%H:%M:%SZ)
END=$(date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%SZ)
for t in "${TAGS[@]}"; do
	api GET "/history/query?tag_ids=$t&start=$START&end=$END&mode=raw" > /dev/null
	check "history of tag $t through the API" $HIST_POINTS "$(json '["series"][0]["times"].__len__()')"
done
check "module settings kept (oee, recipes disabled)" "$DISABLED" "$(disabled_modules)"


echo "== the audit trail"
ORG=
check "GET /api/system/schema" 200 "$(api GET /system/schema)"
check "the administrator sees the schema is ready" ready "$(json '["schema"]["state"]')"
for _ in $(seq 120); do
	UNSEALED=$(q "SELECT count(*) FROM audit_logs WHERE hash IS NULL")
	[ "$UNSEALED" == 0 ] && break
	sleep 1
done
check "every record of before the upgrade is sealed" 0 "$UNSEALED"
check "none is missing" "$AUDIT_ROWS" "$(q "SELECT count(*) FROM audit_logs WHERE user_agent = 'Mozilla/5.0'")"
LAST_ID=$(q "SELECT max(id) FROM audit_logs")
check "a change made after the upgrade" 201 "$(api POST /organizations '{"name":"After The Upgrade"}')"
sleep 1
check "is audited, in the chain" 1 "$(q "SELECT count(*) FROM audit_logs WHERE action = 'organizations.create' AND hash IS NOT NULL AND id > $LAST_ID")"
ORG=$ORG_SAVED
check "verify the organization's chain" 200 "$(api POST /compliance/audit/verify '{}')"
check "the chain is intact" "True 0" "$(json '["result"]["ok"]') $(json '["result"]["unsealed"]')"

stop_api
snapshot "$WORK/after"

echo "== nothing lost"
python3 -I - "$WORK/before.rows" "$WORK/after.rows" "${UPGRADE_ALLOW_SHRINK:-}" << 'EOF' > "$WORK/rows.check"
import sys
def load(p):
    return {l.split()[0]: int(l.split()[1]) for l in open(p) if l.strip()}
before, after, allow = load(sys.argv[1]), load(sys.argv[2]), set(sys.argv[3].split())
for t, n in sorted(before.items()):
    if t not in after:
        print(f"DROPPED table {t} ({n} rows)")
    elif after[t] < n and t not in allow:
        print(f"SHRANK {t}: {n} -> {after[t]} rows")
EOF
grep -v '^DROPPED' "$WORK/rows.check" | sed 's/^/        /'
check "no table lost rows" 0 "$(grep -c '^SHRANK' "$WORK/rows.check")"
DROPPED_TABLES=$(sed -n 's/^DROPPED table \([^ ]*\).*/\1/p' "$WORK/rows.check")
DROPPED_COLUMNS=$(comm -23 "$WORK/before.columns" "$WORK/after.columns")
unexpected=0
for d in $DROPPED_TABLES $DROPPED_COLUMNS; do
	# With a table go its columns.
	case " $RETIRED ${UPGRADE_ALLOW_DROP:-} " in *" $d "* | *" ${d%%.*} "*) echo "        dropped, allowed: $d"; continue ;; esac
	echo "        dropped: $d"
	unexpected=$((unexpected + 1))
done
check "no table or column disappeared" 0 "$unexpected"
check "tag_history rows" $((HIST_POINTS * ${#TAGS[@]})) "$(q "SELECT count(*) FROM tag_history")"

echo "== a second start changes nothing"
start_api "$WORK/core-api-new" openedge $PORT_API "$WORK/core-api-new-2.log" || fail "this checkout does not start a second time"
check "healthy after a restart" 200 "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT_API/ready")"
check "no statement failed" "ready 0" "$(last_run)"
check "the migrations took less than 10 s" t "$(q "SELECT finished_at - started_at < interval '10 seconds' FROM schema_migrations ORDER BY id DESC LIMIT 1")"
stop_api
snapshot "$WORK/again"
check "the schema is the same after a restart" "" "$(diff "$WORK/after.columns" "$WORK/again.columns")"
check "the row counts are the same after a restart" "" "$(python3 -c "
import sys
a = dict(l.split() for l in open('$WORK/after.rows') if l.strip())
b = dict(l.split() for l in open('$WORK/again.rows') if l.strip())
print(' '.join(f'{t}:{a[t]}->{b.get(t)}' for t in sorted(a) if int(b.get(t, -1)) < int(a[t])))")"

# ── The upgraded schema against a fresh install of this checkout ─────────────
echo "== the upgraded schema has everything a fresh install has"
as_pg "$PGBIN/psql" -h 127.0.0.1 -p $PORT_PG -U postgres -d openedge_fresh -q < "$WORK/schema-new.sql" > "$WORK/schema-new.log" 2>&1
start_api "$WORK/core-api-new" openedge_fresh $PORT_FRESH "$WORK/core-api-fresh.log" || fail "this checkout does not start on an empty database"
stop_api
check "no statement of the migrations failed on a new database" "ready 0" "$(DB=openedge_fresh last_run)"
DB=openedge_fresh snapshot "$WORK/fresh"
MISSING=$(comm -13 "$WORK/after.columns" "$WORK/fresh.columns")
if [ -n "$MISSING" ]; then
	echo "        in a fresh install, not in an upgraded one (migrations/*.sql only?):"
	echo "$MISSING" | sed 's/^/          /'
fi
check "no column exists only on fresh installs" 0 "$(printf '%s' "$MISSING" | grep -c .)"

if grep -aq '^panic:' "$WORK"/core-api-*.log; then
	fail "a core-api panicked: $(grep -al '^panic:' "$WORK"/core-api-*.log | tr '\n' ' ')"
fi

echo
echo "upgrade $FROM -> $NEW_VERSION: $PASS passed, $FAIL failed (logs in $WORK)"
[ "$FAIL" -eq 0 ]
