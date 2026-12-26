#!/usr/bin/env bash
# Backup and restore, for real: takes backups of a running installation and
# restores them, with the scripts an operator runs.
#
#	OPENEDGE_DESTRUCTIVE_TEST=1 test/backup/run.sh [scenario ...]
#
# It needs the stack of this directory up (docker compose up -d) and it REPLACES ITS
# DATABASE, several times, and at the end deletes its volumes and .env to rebuild them:
# never run it on an installation somebody uses. CI runs it in
# the job "Backup and restore". Without arguments it runs every scenario.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
[ "${OPENEDGE_DESTRUCTIVE_TEST:-}" = 1 ] || {
	echo "this test replaces the database of the stack in $ROOT: set OPENEDGE_DESTRUCTIVE_TEST=1 to run it" >&2
	exit 2
}
export OE_TAG=TEST
# shellcheck source-path=SCRIPTDIR source=../../scripts/lib/common.sh
. "$ROOT/scripts/lib/common.sh"
cd "$ROOT" || exit 2
require_docker
pg_connect
CORE=$(service_container core-api)
WORK=$(mktemp -d)
export BACKUP_DIR="$WORK/backups"
mkdir -p "$BACKUP_DIR"
unset BACKUP_AGE_RECIPIENT BACKUP_AGE_IDENTITY
trap 'rm -rf "$WORK"; pg_sql postgres "DROP DATABASE IF EXISTS older_timescale WITH (FORCE)" > /dev/null 2>&1' EXIT

FAILED=0
pass() { printf '  ok    %s\n' "$1"; }
fail() { printf '  FAIL  %s\n' "$1"; FAILED=$((FAILED + 1)); [ -z "${2:-}" ] || sed 's/^/        /' "$2"; }
check() { # DESCRIPTION EXPECTED ACTUAL
	if [ "$2" = "$3" ]; then pass "$1"; else fail "$1: expected '$2', got '$3'"; fi
}
# expect ok|error DESCRIPTION COMMAND...: the output is in $WORK/out.
expect() {
	local want=$1 what=$2 rc=0
	shift 2
	"$@" > "$WORK/out" 2>&1 < /dev/null || rc=$?
	if { [ "$want" = ok ] && [ $rc = 0 ]; } || { [ "$want" = error ] && [ $rc != 0 ]; }; then pass "$what"; else fail "$what (exit $rc)" "$WORK/out"; fi
}
says() { if grep -q -- "$2" "$WORK/out"; then pass "$1"; else fail "$1: the output does not say '$2'" "$WORK/out"; fi; }

q() { pg_sql "$PGDB" "$1"; }
marker() { q "INSERT INTO organizations (name) VALUES ('$1') ON CONFLICT DO NOTHING" > /dev/null; }
has() { q "SELECT count(*) FROM organizations WHERE name = '$1'"; }
# What a restore must bring back, history included, as one line.
fingerprint() {
	q "SELECT (SELECT count(*) || '/' || COALESCE(md5(string_agg(tag_id || ' ' || time || ' ' || value, ',' ORDER BY time, tag_id)), '') FROM tag_history)
		|| ' ' || (SELECT md5(string_agg(id || alias || code, ',' ORDER BY id)) FROM tags)
		|| ' compressed:' || (SELECT count(*) > 0 FROM timescaledb_information.chunks WHERE is_compressed)"
}
newest() { find "$BACKUP_DIR" -name 'openedge_*' ! -name '*.sha256' | sort | tail -n 1; }
databases() { pg_sql postgres "SELECT string_agg(datname, ' ' ORDER BY datname) FROM pg_database WHERE datname LIKE '${PGDB}%'"; }
ready() { core_ready "$CORE" && echo ready || echo 'not ready'; }

seed() {
	[ "$(has backup-test)" = 0 ] || return 0
	docker exec -i "$PG" psql -X -q -v ON_ERROR_STOP=1 -U "$PGUSER" -d "$PGDB" > /dev/null <<-'SQL' || exit 1
		INSERT INTO organizations (name) VALUES ('backup-test');
		INSERT INTO sites (org_id, name) SELECT id, 'site' FROM organizations WHERE name = 'backup-test';
		INSERT INTO areas (site_id, name) SELECT s.id, 'area' FROM sites s JOIN organizations o ON o.id = s.org_id WHERE o.name = 'backup-test';
		INSERT INTO gateways (area_id, name, driver_type, connection_config, enabled)
			SELECT a.id, 'backup-test', 'MODBUS_TCP', '{"host": "10.0.0.1", "port": 502}', false
			FROM areas a JOIN sites s ON s.id = a.site_id JOIN organizations o ON o.id = s.org_id WHERE o.name = 'backup-test';
		-- Quotes, backslashes and accents: what a careless dump or replay breaks.
		INSERT INTO tags (gateway_id, code, alias, data_type, historize)
			SELECT g.id, '4000' || t, E'zona "' || t || E'" \\ perché ''sì''', 'REAL', true FROM gateways g, generate_series(1, 5) t WHERE g.name = 'backup-test';
		INSERT INTO tag_history (time, tag_id, value)
			SELECT ts, t.id, random() FROM generate_series(now() - interval '30 days', now(), interval '10 minutes') ts, tags t
			JOIN gateways g ON g.id = t.gateway_id WHERE g.name = 'backup-test';
		SELECT count(compress_chunk(c, if_not_compressed => true)) FROM show_chunks('tag_history', older_than => interval '14 days') c;
	SQL
}

scenario_backup() {
	expect ok "backup with the stack running" scripts/backup.sh
	local f
	f=$(newest)
	[[ $(basename "$f") =~ ^openedge_${PGDB}_[0-9]{8}_[0-9]{6}\.sql\.gz$ ]] && pass "file name" || fail "file name: $f"
	(cd "$BACKUP_DIR" && sha256sum --quiet -c "$(basename "$f").sha256") && pass "sha256sum reads the sidecar" || fail "sidecar"
	check "nothing unfinished is left" "" "$(find "$BACKUP_DIR" -name '*.partial*')"
	if zgrep -qE '^(CREATE|DROP|ALTER) DATABASE|^\\connect' "$f"; then fail "the dump names the database"; else pass "the dump does not name the database"; fi

	docker stop "$CORE" > /dev/null
	expect ok "backup with core-api stopped" scripts/backup.sh --no-rotate
	docker start "$CORE" > /dev/null

	POSTGRES_CONTAINER=does-not-exist expect error "no database container: an error" scripts/backup.sh
	expect error "unwritable directory: an error" scripts/backup.sh --output /proc/none
	touch -d '40 days ago' "$BACKUP_DIR/openedge_${PGDB}_20200101_000000.sql.gz"
	touch "$BACKUP_DIR/pre-restore_20200101_000000.sql.gz"
	expect ok "rotation" scripts/backup.sh 30
	check "the old one is gone" 0 "$(find "$BACKUP_DIR" -name '*20200101_000000.sql.gz' -name 'openedge*' | wc -l)"
	check "files that are not ours stay" 1 "$(find "$BACKUP_DIR" -name 'pre-restore*' | wc -l)"
}

scenario_restore() {
	local before f
	before=$(fingerprint)
	expect ok "backup" scripts/backup.sh
	f=$(newest)
	marker after-backup
	expect error "restore without the flag: refused" scripts/restore.sh "$f"
	expect ok "restore --test" scripts/restore.sh "$f" --test
	check "--test leaves only the live database" "$PGDB" "$(databases)"
	check "--test does not touch it" 1 "$(has after-backup)"
	expect ok "restore with the stack running" scripts/restore.sh "$f" --yes-i-have-a-recent-backup
	check "the data is that of the backup" "$before" "$(fingerprint)"
	check "what came after is gone" 0 "$(has after-backup)"
	check "core-api is" ready "$(ready)"
	check "the previous database is kept" 2 "$(databases | wc -w | tr -d ' ')"
	check "retention and compression jobs are scheduled" t "$(q "SELECT count(*) > 0 FROM timescaledb_information.jobs WHERE scheduled AND hypertable_name = 'tag_history'")"
	expect ok "undo" scripts/restore.sh --undo --yes
	check "undo brings back the replaced database" 1 "$(has after-backup)"
	check "core-api is" ready "$(ready)"
	expect ok "drop the previous database" scripts/restore.sh --drop-previous
	check "only the live database is left" "$PGDB" "$(databases)"

	docker stop "$CORE" > /dev/null
	expect ok "restore with core-api stopped" scripts/restore.sh "$(basename "$f")" --yes
	check "core-api stays as it was" false "$(docker inspect -f '{{.State.Running}}' "$CORE")"
	docker start "$CORE" > /dev/null
	check "the data is that of the backup" "$before" "$(fingerprint)"
	expect ok "drop the previous database" scripts/restore.sh --drop-previous
}

scenario_damaged() {
	local f bad size
	expect ok "backup" scripts/backup.sh
	f=$(newest) bad="$WORK/bad.sql.gz"
	marker live
	size=$(file_bytes "$f")

	head -c $((size / 2)) "$f" > "$bad"
	expect error "a file cut in half" scripts/restore.sh "$bad" --yes
	gzip -dc "$f" | head -n 2000 | gzip > "$bad"
	expect error "a dump cut in half" scripts/restore.sh "$bad" --yes
	says "it says why" "cut short"
	{ head -c $((size / 2)) "$f"; printf X; tail -c +$((size / 2 + 2)) "$f"; } > "$bad"
	awk '{ print $1 "  bad.sql.gz" }' "$f.sha256" > "$bad.sha256"
	expect error "one byte changed" scripts/restore.sh "$bad" --yes
	says "it says why" "does not match its .sha256"
	rm "$bad.sha256"
	# A dump whose replay fails half way: the last table does not exist.
	gzip -dc "$f" | sed 's/^CREATE TABLE public.tags (/CREATE TABLE public.tagz (/' | gzip > "$bad"
	expect error "an SQL error while loading" scripts/restore.sh "$bad" --yes
	# A dump that loads and is not the one that was taken.
	gzip -dc "$f" | sed 's/^COPY public.organizations (/COPY public.sites (/' | gzip > "$bad"
	expect error "a dump that is not an OpenEdge backup any more" scripts/restore.sh "$bad" --yes
	echo "SELECT 1;" | gzip > "$bad"
	expect error "some other file" scripts/restore.sh "$bad" --yes

	# The last step, the two renames, answers with an error. (The session that holds the
	# lock talks to the same database, without ON_ERROR_STOP.)
	mkdir -p "$WORK/bin"
	printf '#!/bin/bash\nif [[ "$*" == "exec -i "*" ON_ERROR_STOP=1 "*" -d postgres" ]]; then cat > /dev/null; exec %s "$@" -c "SELECT 1/0"; fi\nexec %s "$@"\n' \
		"$(command -v docker)" "$(command -v docker)" > "$WORK/bin/docker"
	chmod +x "$WORK/bin/docker"
	PATH="$WORK/bin:$PATH" expect error "a swap that fails" scripts/restore.sh "$f" --yes
	says "it says so" "is still the current database"
	check "core-api is started again, and is" ready "$(ready)"

	check "the live database never changed" 1 "$(has live)"
	check "no scratch database is left" "$PGDB" "$(databases)"
	check "core-api is" ready "$(ready)"
}

scenario_encrypted() {
	local before f
	before=$(fingerprint)
	docker run --rm --entrypoint age-keygen "$(docker inspect -f '{{.Image}}' "$CORE")" > "$WORK/key" 2> /dev/null || age-keygen > "$WORK/key" 2> /dev/null
	BACKUP_AGE_RECIPIENT=$(sed -n 's/^# public key: //p' "$WORK/key") expect ok "encrypted backup" scripts/backup.sh
	f=$(newest)
	[[ $f == *.sql.gz.age && $(head -c 21 "$f") == age-encryption.org* ]] && pass "it is an age file" || fail "not encrypted: $f"
	marker after-backup
	expect error "restore without the key" scripts/restore.sh "$f" --yes
	(age-keygen || docker run --rm --entrypoint age-keygen "$(docker inspect -f '{{.Image}}' "$CORE")") > "$WORK/wrong" 2> /dev/null
	expect error "restore with another key" scripts/restore.sh "$f" --yes --identity "$WORK/wrong"
	check "the live database did not change" 1 "$(has after-backup)"
	expect ok "restore with the key" scripts/restore.sh "$f" --yes --identity "$WORK/key"
	check "the data is that of the backup" "$before" "$(fingerprint)"
	expect ok "drop the previous database" scripts/restore.sh --drop-previous
}

# The .zip of the web UI up to 3.21, whose dump drops and recreates the database.
scenario_old_zip() {
	local before zip="$BACKUP_DIR/full-backup-2026-01-01.zip"
	before=$(fingerprint)
	docker exec "$PG" pg_dump -U "$PGUSER" -d "$PGDB" --create --clean --if-exists --no-owner --no-acl 2> /dev/null > "$WORK/full_backup.sql"
	(cd "$WORK" && zip -q - full_backup.sql) > "$zip"
	marker after-backup
	expect ok "restore of an old .zip with the stack running" scripts/restore.sh "$(basename "$zip")" --yes
	check "the data is that of the backup" "$before" "$(fingerprint)"
	check "what came after is gone" 0 "$(has after-backup)"
	expect ok "drop the previous database" scripts/restore.sh --drop-previous
	rm -f "$WORK/full_backup.sql"
}

# A backup made before the database image moved to a newer TimescaleDB, by an
# OpenEdge with the base schema only.
scenario_older_timescale() {
	local current old
	current=$(q "SELECT extversion FROM pg_extension WHERE extname = 'timescaledb'")
	old=$(pg_sql postgres "SELECT version FROM pg_available_extension_versions WHERE name = 'timescaledb' AND version ~ '^2\.[0-9]+\.[0-9]+$'
		AND string_to_array(version, '.')::int[] < string_to_array('${current}', '.')::int[] ORDER BY string_to_array(version, '.')::int[] DESC OFFSET 5 LIMIT 1")
	[ -n "$old" ] || { fail "the image has no older TimescaleDB to test with"; return; }
	pg_sql postgres "DROP DATABASE IF EXISTS older_timescale WITH (FORCE)" > /dev/null
	pg_sql postgres "CREATE DATABASE older_timescale TEMPLATE template0" > /dev/null
	pg_sql older_timescale "CREATE EXTENSION timescaledb VERSION '${old}'" > /dev/null 2>&1
	cat migrations/*.sql | docker exec -i "$PG" psql -X -q -U "$PGUSER" -d older_timescale > /dev/null 2>&1
	docker exec -i "$PG" psql -X -q -v ON_ERROR_STOP=1 -U "$PGUSER" -d older_timescale > /dev/null <<-'SQL' || fail "seeding the older database"
		INSERT INTO organizations (name) VALUES ('from-the-past') ON CONFLICT DO NOTHING;
		INSERT INTO users (username, password_hash, role) VALUES ('old-admin', 'x', 'admin') ON CONFLICT DO NOTHING;
		INSERT INTO sites (org_id, name) SELECT id, 's' FROM organizations LIMIT 1;
		INSERT INTO areas (site_id, name) SELECT id, 'a' FROM sites LIMIT 1;
		-- Disabled, like the current database's: a driver that cannot start is a gap drawn in the history
		-- of gateway 1, whichever database is there when the historian hears of it.
		INSERT INTO gateways (area_id, name, driver_type, connection_config, enabled) SELECT id, 'g', 'S7', '{}', false FROM areas LIMIT 1;
		INSERT INTO tags (gateway_id, code, alias, data_type) SELECT id, 'c', 'a', 'REAL' FROM gateways LIMIT 1;
		INSERT INTO tag_history (time, tag_id, value) SELECT ts, t.id, 1 FROM generate_series(now() - interval '20 days', now(), interval '1 hour') ts, tags t;
	SQL
	docker exec "$PG" pg_dump -U "$PGUSER" older_timescale 2> /dev/null | gzip > "$BACKUP_DIR/openedge_20260101_030000.sql.gz"
	check "the backup comes from TimescaleDB ${old}" "$old" "$(pg_sql older_timescale "SELECT extversion FROM pg_extension WHERE extname = 'timescaledb'")"

	expect ok "backup of the current database" scripts/backup.sh
	local f
	f=$(newest)
	expect ok "restore on TimescaleDB ${current}" scripts/restore.sh openedge_20260101_030000.sql.gz --yes
	check "the extension is up to date" "$current" "$(q "SELECT extversion FROM pg_extension WHERE extname = 'timescaledb'")"
	check "the history is there" 481 "$(q "SELECT count(*) FROM tag_history")"
	check "core-api brought the schema up to date and is" ready "$(ready)"
	check "with a table added later" t "$(q "SELECT to_regclass('public.alarm_definitions') IS NOT NULL")"
	expect ok "back to the current database" scripts/restore.sh "$f" --yes
	expect ok "drop the previous database" scripts/restore.sh --drop-previous
}

# The case a restore exists for: the database is gone.
scenario_database_lost() {
	local before f
	before=$(fingerprint)
	expect ok "backup" scripts/backup.sh
	f=$(newest)
	pg_sql "$PGDB" 'SELECT _timescaledb_functions.stop_background_workers()' > /dev/null
	pg_sql postgres "DROP DATABASE \"$PGDB\" WITH (FORCE)" > /dev/null
	expect error "backup without a database: an error" scripts/backup.sh
	expect ok "restore without a live database" scripts/restore.sh "$f" --yes
	check "the data is that of the backup" "$before" "$(fingerprint)"
	check "core-api is" ready "$(ready)"
}

# The server is gone: its volumes, .env and the broker's users.
scenario_server_lost() {
	local before env clients archive config="$ROOT/mosquitto/config/dynamic-security.json"
	before=$(fingerprint)
	env=$(cksum < .env)
	clients() { docker exec "$(service_container mosquitto)" sed -n 's/.*"username"[^"]*"\([^"]*\)".*/\1/p' /mosquitto/config/dynamic-security.json | sort | xargs; }
	clients=$(clients)
	expect error "full backup without a key: refused" env -u BACKUP_PASSPHRASE_FILE scripts/backup-full.sh --output "$WORK"
	echo 'correct horse battery staple' > "$WORK/pass"
	echo 'another passphrase, wrong' > "$WORK/wrong-pass"
	expect ok "full backup" scripts/backup-full.sh --output "$WORK" --passphrase-file "$WORK/pass"
	archive=$(find "$WORK" -maxdepth 1 -name 'openedge-full_*.tar.enc')
	cp -p .env "$WORK/env"
	compose_init
	compose_profiles
	expect error "a machine that has an OpenEdge: refused" scripts/restore-full.sh "$archive" --passphrase-file "$WORK/pass" --yes
	"${COMPOSE[@]}" down -v > /dev/null 2>&1
	HELPER_IMAGE=$(docker image inspect -f '{{.Id}}' "$("${COMPOSE[@]}" config --images | grep timescale)")
	rm .env
	as_root -v "$(dirname "$config"):/c" -- rm -f /c/dynamic-security.json
	expect error "the wrong passphrase: refused" scripts/restore-full.sh "$archive" --passphrase-file "$WORK/wrong-pass" --yes
	expect ok "the server is rebuilt" scripts/restore-full.sh "$archive" --passphrase-file "$WORK/pass" --yes --no-build
	[ -f .env ] || cp -p "$WORK/env" .env
	pg_connect
	CORE=$(service_container core-api)
	check "the data is that of the backup" "$before" "$(fingerprint)"
	check ".env is that of the backup" "$env" "$(cksum < .env)"
	check "the broker users are those of the backup" "$clients" "$(clients)"
	check "core-api is" ready "$(ready)"
}

ALL=(backup restore damaged encrypted old_zip older_timescale database_lost server_lost)
[ $# -gt 0 ] || set -- "${ALL[@]}"
seed
for s in "$@"; do
	echo "== $s"
	SECONDS=0
	"scenario_$s"
	echo "   ($SECONDS s)"
done
echo
if [ "$FAILED" -gt 0 ]; then echo "$FAILED check(s) FAILED"; exit 1; fi
echo "All checks passed."
