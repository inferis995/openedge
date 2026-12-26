#!/usr/bin/env bash
# OpenEdge database restore, with the stack running.
#
#   ./scripts/restore.sh <file> --yes-i-have-a-recent-backup
#   ./scripts/restore.sh <file> --test     # restore into a scratch database, check, delete it
#   ./scripts/restore.sh --list            # the backups on this server
#   ./scripts/restore.sh --undo [database] # put back the database replaced by the last restore,
#                                          # or by an earlier one
#   ./scripts/restore.sh --drop-previous [database]
#                                          # free the space of that database, or of all of them
#
#   --identity FILE   age private key, for a .age file (or BACKUP_AGE_IDENTITY)
#   --no-restart      do not stop and start the services (you do it)
#
# <file> is a backup made by scripts/backup.sh (.sql.gz, .sql.gz.age) or by the web UI
# (.sql.gz, .sql.gz.age, and the .zip of older versions). A name without a path is
# looked up in backups/ and then among the backups of the web UI.
#
# How it works, and why the live database is safe: the backup is restored into a NEW
# database while the plant keeps running on the current one. Only when the copy is
# complete and passes the checks are the two swapped, by renaming, which takes a
# moment. Any failure before that leaves everything as it was. The previous database
# stays on the server as <name>_before_restore_<date> until --drop-previous, whatever is
# restored next: after a wrong restore and a right one, the first of them is the plant's.
set -euo pipefail
export OE_TAG=RESTORE
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"
BACKUP_DIR=$(env_get BACKUP_DIR "${OE_ROOT}/backups")

FILE="" MODE=restore CONFIRMED=0 RESTART=1 IDENTITY=$(env_get BACKUP_AGE_IDENTITY)
while [ $# -gt 0 ]; do
    case "$1" in
        --yes-i-have-a-recent-backup | --yes) CONFIRMED=1; shift ;;
        --test)          MODE=trial; shift ;;
        --list)          MODE=list; shift ;;
        --undo)          MODE=undo; shift ;;
        --drop-previous) MODE=drop; shift ;;
        --identity)      IDENTITY=${2:?--identity needs a file}; shift 2 ;;
        --no-restart)    RESTART=0; shift ;;
        -h | --help)     usage; exit 0 ;;
        -*)              die "unknown option $1 (see --help)" ;;
        *)               [ -z "$FILE" ] || die "only one file at a time."; FILE=$1; shift ;;
    esac
done

# ── Backups on this server ───────────────────────────────────────────────────
app_backups() { # those core-api makes, in its own volume (readable with core-api stopped too)
    local core
    core=$(service_container core-api -a)
    [ -n "$core" ] || return 0
    docker run --rm --network none --volumes-from "$core:ro" --entrypoint ls \
        "$(docker inspect -f '{{.Image}}' "$core")" -1 /backups 2>/dev/null | tr -d '\r' | grep -E '\.(sql\.gz|sql\.gz\.age|zip)$' || true
}
list_all() {
    echo "In ${BACKUP_DIR} (scripts/backup.sh):"
    find "$BACKUP_DIR" -maxdepth 1 -type f \( -name '*.sql.gz' -o -name '*.sql.gz.age' -o -name '*.zip' \) 2>/dev/null |
        sort | while IFS= read -r f; do printf '  %s  %s\n' "$(basename "$f")" "$(human "$(file_bytes "$f")")"; done
    echo "In the web UI (Impostazioni > Backup):"
    app_backups | sed 's/^/  /'
}

require_docker
if [ "$MODE" = list ]; then list_all; exit 0; fi
pg_connect
[ "$(pg_sql postgres 'SELECT pg_is_in_recovery()')" = f ] ||
    die "this server's database is the standby of a pair: it is a read-only copy. Run the restore on the active server."
# One at a time, with core-api too: its next restore, or restore test, would take the copy
# being loaded here for one left by an interrupted restore, and delete it. Whoever goes
# back to an earlier version (update-onprem.sh) must not find the way closed: it waits.
if [ "$MODE" != drop ] && ! pg_lock; then
    WAIT=${RESTORE_WAIT_SECONDS:-1800}
    log "OpenEdge is making or restoring a backup right now, or another restore.sh is running (the web UI
       shows it under Impostazioni > Backup). Waiting for it to end, at most $((WAIT / 60)) minutes..."
    while sleep 5 && ! pg_lock; do
        [ "$SECONDS" -lt "$WAIT" ] || die "it has not ended: nothing was done."
    done
fi

# A restore stopped by a power cut in the moment of the swap leaves it closed.
pg_sql postgres "ALTER DATABASE \"${PGDB}\" ALLOW_CONNECTIONS true" >/dev/null 2>&1 || true

STAMP=$(date +%Y%m%d_%H%M%S)
BASE=${PGDB:0:32} # PostgreSQL cuts names at 63 characters: room for the suffix
previous_databases() { pg_sql postgres "SELECT datname FROM pg_database WHERE datname LIKE '${BASE}\\_before\\_restore\\_%' ORDER BY datname"; }
print_previous() { # the databases on stdin, with their sizes
    local db
    while read -r db; do printf '  %s  %s\n' "$db" "$(human "$(pg_sql postgres "SELECT pg_database_size('${db}')" < /dev/null)")"; done
}
# asked_previous: the databases --undo and --drop-previous are about: the one they
# name, or all of them.
asked_previous() {
    if [ -z "$FILE" ]; then previous_databases; return 0; fi
    previous_databases | grep -xF -- "$FILE" || die "'${FILE}' is not a database replaced by a restore. There are:
$(previous_databases | print_previous)"
}

# ── Stop the clients, swap, start them again ─────────────────────────────────
STOPPED=()
stop_clients() {
    local s id
    [ "$RESTART" = 1 ] || return 0
    # Whatever caches ids of the old database or writes to it. The ones that were
    # not running stay as they were.
    for s in core-api engine-historian driver-manager protocol-server; do
        id=$(service_container "$s" --filter status=running --filter status=restarting)
        [ -z "$id" ] || STOPPED+=("$id")
    done
    if [ ${#STOPPED[@]} -gt 0 ]; then
        log "Stopping core-api and the services that write to the database..."
        docker stop "${STOPPED[@]}" >/dev/null
    fi
}
start_clients() {
    local core i drivers
    if [ ${#STOPPED[@]} -eq 0 ]; then return 0; fi
    log "Starting the services again..."
    docker start "${STOPPED[@]}" >/dev/null
    STOPPED=()
    core=$(service_container core-api --filter status=running)
    if [ -n "$core" ]; then
        # An older backup has an older schema: core-api brings it up to date as it starts.
        for ((i = 0; i < 100; i++)); do
            if core_ready "$core"; then log "core-api is ready."; break; fi
            sleep 3
        done
        [ "$i" -lt 100 ] || warn "core-api is not ready after 5 minutes. Look at: docker logs --tail 100 ${core:0:12}"
    fi
    # Started by driver-manager, not by compose: they hold the old gateway and tag ids.
    drivers=$(field_drivers | awk '{ print $1 }')
    if [ -n "$drivers" ]; then
        # shellcheck disable=SC2086
        docker restart $drivers >/dev/null || warn "some field drivers did not restart: docker ps --filter name=driver-"
    fi
}

# swap_in DATABASE: DATABASE becomes the live one, the live one becomes
# <name>_before_restore_<date>. The two renames are one transaction: either both
# happen or neither.
swap_in() {
    local new=$1 old="${BASE}_before_restore_${STAMP}" live=0 db rename_live=""
    if pg_db_exists "$PGDB"; then
        live=1
        rename_live="ALTER DATABASE \"${PGDB}\" RENAME TO \"${old}\";"
    fi
    for db in "$PGDB" "$new"; do
        # TimescaleDB keeps a scheduler connected to every database that has it.
        pg_sql "$db" 'SELECT _timescaledb_functions.stop_background_workers()' >/dev/null 2>&1 || true
    done
    for db in "$PGDB" "$new"; do
        pg_db_exists "$db" || continue
        pg_sql postgres "ALTER DATABASE \"${db}\" ALLOW_CONNECTIONS false" >/dev/null
        pg_sql postgres "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '${db}'" >/dev/null
    done
    local i
    for ((i = 0; i < 20; i++)); do
        [ "$(pg_sql postgres "SELECT count(*) FROM pg_stat_activity WHERE datname IN ('${PGDB}', '${new}')")" != 0 ] || break
        sleep 0.5
    done
    if ! docker exec -i "$PG" psql -X -q -v ON_ERROR_STOP=1 -U "$PGUSER" -d postgres <<SQL
BEGIN;
${rename_live}
ALTER DATABASE "${new}" RENAME TO "${PGDB}";
COMMIT;
SQL
    then
        for db in "$PGDB" "$new"; do pg_sql postgres "ALTER DATABASE \"${db}\" ALLOW_CONNECTIONS true" >/dev/null 2>&1 || true; done
        pg_sql "$PGDB" 'SELECT _timescaledb_functions.start_background_workers()' >/dev/null 2>&1 || true
        return 1
    fi
    pg_sql postgres "ALTER DATABASE \"${PGDB}\" ALLOW_CONNECTIONS true" >/dev/null
    pg_sql "$PGDB" 'SELECT _timescaledb_functions.start_background_workers()' >/dev/null 2>&1 || true
    # This database was copied during its own backup, or set aside during a restore, and
    # says so. Both ended well: core-api must not take them for interrupted ones. (The
    # table is not in the backups of older versions.)
    pg_sql "$PGDB" "UPDATE backup_runs SET status = 'ok', finished_at = started_at WHERE status = 'running'" >/dev/null 2>&1 || true
    # The replaced database stays closed to connections: otherwise TimescaleDB would go
    # on running its retention jobs there and delete from the copy we are keeping.
    [ "$live" = 0 ] || PREVIOUS=$old
}

# ── --drop-previous, --undo ──────────────────────────────────────────────────
if [ "$MODE" = drop ]; then
    found=0
    LIST=$(asked_previous)
    for db in $LIST; do
        found=1
        size=$(pg_sql postgres "SELECT pg_database_size('${db}')")
        pg_sql postgres "DROP DATABASE \"${db}\" WITH (FORCE)" >/dev/null
        log "Deleted ${db} ($(human "$size") freed)."
    done
    [ "$found" = 1 ] || log "There is no previous database to delete."
    exit 0
fi
PREVIOUS=""
if [ "$MODE" = undo ]; then
    LAST=$(asked_previous | tail -n 1)
    [ -n "$LAST" ] || die "there is no database from a previous restore on this server."
    [ "$CONFIRMED" = 1 ] || die "this puts back ${LAST}: what was written after that restore stays in the database it replaces.
       To go on: $0 --undo ${FILE:+${FILE} }--yes"
    trap 'start_clients' EXIT
    stop_clients
    swap_in "$LAST" || die "the swap failed: nothing changed."
    start_clients
    trap - EXIT
    log "'${PGDB}' is again the database of before the restore (${LAST})."
    [ -z "$PREVIOUS" ] || log "The one that was in use is kept as ${PREVIOUS}."
    exit 0
fi

# ── The file ─────────────────────────────────────────────────────────────────
if [ -z "$FILE" ]; then usage >&2; echo >&2; list_all >&2; exit 1; fi
WORK=$(mktemp -d)
cleanup() {
    rm -rf "$WORK"
    [ -z "${TARGET:-}" ] || pg_sql postgres "DROP DATABASE IF EXISTS \"${TARGET}\" WITH (FORCE)" >/dev/null 2>&1 || true
    start_clients
}
trap cleanup EXIT
trap 'exit 130' INT TERM

if [ ! -f "$FILE" ] && [ "$(basename "$FILE")" = "$FILE" ]; then
    if [ -f "${BACKUP_DIR}/${FILE}" ]; then
        FILE="${BACKUP_DIR}/${FILE}"
    elif grep -qxF -- "$FILE" <<< "$(app_backups)"; then
        log "${FILE} is one of the web UI's backups: copying it to ${BACKUP_DIR}."
        mkdir -p "$BACKUP_DIR"
        docker cp -q "$(service_container core-api -a):/backups/${FILE}" "${BACKUP_DIR}/${FILE}"
        docker cp -q "$(service_container core-api -a):/backups/${FILE}.sha256" "${BACKUP_DIR}/${FILE}.sha256" 2>/dev/null || true
        FILE="${BACKUP_DIR}/${FILE}"
    fi
fi
[ -f "$FILE" ] || { echo "No such file: ${FILE}" >&2; list_all >&2; exit 1; }

rc=0; sha256_check "$FILE" || rc=$?
case $rc in
    0) log "Checksum of $(basename "$FILE") verified." ;;
    1) die "$(basename "$FILE") does not match its .sha256: the file is damaged or incomplete. Use another copy." ;;
    2) ;; # made before checksums existed, or copied without it
esac

if [[ $FILE == *.age ]]; then
    [ -n "$IDENTITY" ] || die "this backup is encrypted. Give the age private key: --identity /path/age-key.txt"
    [ -f "$IDENTITY" ] || die "no such key file: ${IDENTITY}"
    age_require "this backup is encrypted"
fi

# read_zip FILE: the .sql inside a zip of an older version, on stdout.
read_zip() {
    if command -v unzip >/dev/null 2>&1; then
        unzip -p "$1" '*.sql'
    else # the database image has one
        docker run --rm --network none -v "$(abspath "$1"):/backup.zip:ro" --entrypoint unzip \
            "$(docker inspect -f '{{.Image}}' "$PG")" -p /backup.zip '*.sql'
    fi
}
# The backup as plain SQL, whatever it is packed in.
plain_sql() {
    case "$FILE" in
        *.sql.gz.age) age_decrypt "$IDENTITY" "$FILE" | gzip -dc ;;
        *.gz)         gzip -dc "$FILE" ;;
        *.zip)        read_zip "$FILE" ;;
        *.sql)        cat "$FILE" ;;
        *)            die "unknown kind of backup: $(basename "$FILE") (expected .sql.gz, .sql.gz.age or .zip)" ;;
    esac
}

# ── 1. Read it once, whole, before touching anything ─────────────────────────
log "Reading $(basename "$FILE") ($(human "$(file_bytes "$FILE")"))..."
SECONDS=0
plain_sql | LC_ALL=C awk -v rows="$WORK/rows" -v copies="$WORK/copies" '
    { bytes += length($0) + 1 }
    incopy {
        if ($0 == "\\.") { incopy = 0; print table, n[table] > copies; next }
        n[table]++; total++
        if (table == "_timescaledb_catalog.metadata" && $1 == "timescaledb_version") ts = $2
        next
    }
    /^COPY /                                   { table = $2; incopy = 1; n[table] += 0; next }
    /^-- Dumped from database version /        { pg = $6 }
    /^\\connect /                              { create = 1 }
    /^CREATE TABLE public\.users /             { users = 1 }
    /^-- PostgreSQL database dump complete/    { complete = 1 }
    END {
        for (t in n) if (t ~ /^public\.[a-z0-9_]+$/) print t, n[t] > rows
        printf "BYTES=%.0f\nDUMP_ROWS=%.0f\nDUMP_TS=%s\nDUMP_PG=%s\nDUMP_CREATE=%d\nDUMP_USERS=%d\nDUMP_COMPLETE=%d\n",
            bytes, total, ts, pg, create, users, complete
    }' > "$WORK/summary" || die "the backup cannot be read to the end: it is damaged$([[ $FILE != *.age ]] || printf ', or the key is not the right one')."
BYTES=0 DUMP_ROWS=0 DUMP_TS="" DUMP_PG="" DUMP_CREATE=0 DUMP_USERS=0 DUMP_COMPLETE=0
while IFS='=' read -r k v; do printf -v "$k" '%s' "$v"; done < "$WORK/summary"
touch "$WORK/rows" "$WORK/copies"
[ "$DUMP_COMPLETE" = 1 ] || die "the backup is cut short (pg_dump's last line is missing). Use another one."
[ "$DUMP_USERS" = 1 ] || die "this is not a backup of an OpenEdge database: it has no users table."

SERVER_PG=$(pg_sql postgres 'SHOW server_version')
IMAGE=$(docker inspect -f '{{.Config.Image}}' "$PG")
[ -z "$DUMP_PG" ] || [ "${DUMP_PG%%.*}" -le "${SERVER_PG%%.*}" ] ||
    die "the backup comes from PostgreSQL ${DUMP_PG}, this server runs ${SERVER_PG}: a newer database cannot be restored on an older one."

TS_DEFAULT=$(pg_sql postgres "SELECT default_version FROM pg_available_extensions WHERE name = 'timescaledb'")
[ -n "$TS_DEFAULT" ] || die "the database image ${IMAGE} has no TimescaleDB."
if [ -z "$DUMP_TS" ]; then
    warn "the backup does not say which TimescaleDB version it was made with: trying with ${TS_DEFAULT}."
    DUMP_TS=$TS_DEFAULT
fi
[ "$(pg_sql postgres "SELECT 1 FROM pg_available_extension_versions WHERE name = 'timescaledb' AND version = '${DUMP_TS}'")" = 1 ] ||
    die "the backup was made with TimescaleDB ${DUMP_TS}, which ${IMAGE} (${TS_DEFAULT}) does not contain.
       Put this line in .env, run 'docker compose up -d postgres' and repeat the restore:
         TIMESCALEDB_IMAGE=timescale/timescaledb:${DUMP_TS}-pg${SERVER_PG%%.*}"
log "  $(human "$BYTES") of SQL, ${DUMP_ROWS} rows, PostgreSQL ${DUMP_PG:-?}, TimescaleDB ${DUMP_TS}. Read in ${SECONDS} s."

# Copies left by a restore that was killed, unless somebody is using them. (openedge-backup
# is core-api, which is not restoring anything now.)
for db in $(pg_sql postgres "SELECT datname FROM pg_database d WHERE datname ~ '^${BASE}_restore(test)?_[0-9_]+$'
        AND NOT EXISTS (SELECT 1 FROM pg_stat_activity a WHERE a.datname = d.datname AND backend_type = 'client backend'
            AND application_name <> 'openedge-backup')"); do
    log "Deleting ${db}, left by an interrupted restore."
    pg_sql postgres "DROP DATABASE \"${db}\" WITH (FORCE)" >/dev/null
done

# ── 2. Room ──────────────────────────────────────────────────────────────────
# Twice the SQL: tables, indexes and the WAL written while loading. The live
# database stays, so this is on top of it.
NEED=$((BYTES * 2 + 500 * 1024 * 1024))
FREE=$(pg_free_bytes)
if [ "$FREE" -lt "$NEED" ]; then
    MSG="the database disk has $(human "$FREE") free and the restore needs about $(human "$NEED") next to the current database."
    PREV=$(previous_databases)
    [ -z "$PREV" ] || MSG="${MSG}
       Previous restores left these, which --drop-previous <database> deletes:
$(print_previous <<< "$PREV")"
    [ "${RESTORE_SKIP_SPACE_CHECK:-0}" = 1 ] || die "${MSG}
       To go on anyway: RESTORE_SKIP_SPACE_CHECK=1"
    warn "$MSG"
fi

# ── 3. Confirmation ──────────────────────────────────────────────────────────
if [ "$MODE" = restore ] && [ "$CONFIRMED" = 0 ]; then
    cat >&2 <<EOT

This replaces the database '${PGDB}' of this server with
  ${FILE}
Everything written after that backup is no longer in OpenEdge (the current database is
kept aside, and --undo puts it back). core-api stops for about a minute at the end.

  $0 ${FILE} --yes-i-have-a-recent-backup
  $0 ${FILE} --test      # only try it: the current database is not touched
EOT
    exit 1
fi
if [ "$MODE" = restore ] && [ -t 0 ]; then
    printf 'Type the database name to confirm (%s): ' "$PGDB" >&2
    # Not for ever: meanwhile core-api makes no backup.
    read -r -t 600 typed || die "no answer: nothing was done."
    [ "$typed" = "$PGDB" ] || die "'${typed}' is not '${PGDB}': nothing was done."
fi

# ── 4. Restore into a new database ───────────────────────────────────────────
NEW="${BASE}_restore_${STAMP}"
log "Restoring into '${NEW}'. The current database keeps working meanwhile."
SECONDS=0
TARGET=$NEW
# template0: the image puts the extension, at its own version, in template1.
pg_sql postgres "CREATE DATABASE \"${NEW}\" TEMPLATE template0 ENCODING 'UTF8'" >/dev/null
# The catalog rows in the dump fit only the version that wrote them. The extension is
# created at that version, filled, and then updated by its own scripts.
pg_sql "$NEW" "CREATE EXTENSION timescaledb VERSION '${DUMP_TS}'" >/dev/null 2> "$WORK/errors" || { cat "$WORK/errors" >&2; die "TimescaleDB ${DUMP_TS} could not be created."; }
pg_sql "$NEW" 'SELECT timescaledb_pre_restore()' >/dev/null

# Backups of older versions were made to recreate the database by name: those lines
# would drop, rename or reconnect to the LIVE one. They all come before the first object.
only_objects() {
    if [ "$DUMP_CREATE" = 0 ]; then cat; else
        LC_ALL=C awk 'body { print; next }
            /^(DROP|CREATE|ALTER|COMMENT ON) DATABASE / || /^\\connect / { next }
            /^(CREATE|COPY) / { body = 1 }
            { print }'
    fi
}
if ! plain_sql | only_objects | docker exec -i -e PGOPTIONS='-c synchronous_commit=off -c maintenance_work_mem=256MB' "$PG" \
    psql -X -v ON_ERROR_STOP=1 -U "$PGUSER" -d "$NEW" > "$WORK/output" 2> "$WORK/errors"; then
    # Not an error: the extension is there already, on purpose.
    grep -v 'NOTICE:  extension "timescaledb" already exists' "$WORK/errors" | head -n 20 >&2
    die "the backup did not load. The current database was not touched."
fi
pg_sql "$NEW" 'SELECT timescaledb_post_restore()' >/dev/null || die "TimescaleDB refused the restored data. The current database was not touched."
[ "$DUMP_TS" = "$TS_DEFAULT" ] || log "Updating TimescaleDB in the copy: ${DUMP_TS} -> ${TS_DEFAULT}."
# First statement of its own connection, as TimescaleDB requires.
pg_sql "$NEW" 'ALTER EXTENSION timescaledb UPDATE' >/dev/null 2>"$WORK/errors" || { cat "$WORK/errors" >&2; die "TimescaleDB could not be updated in the copy. The current database was not touched."; }
pg_sql "$NEW" 'ANALYZE' >/dev/null 2>&1 || warn "ANALYZE did not finish: the first queries will be slower."
LOAD_SECONDS=$SECONDS

# ── 5. Is the copy good? ─────────────────────────────────────────────────────
# psql answers "COPY <rows>" for each table, in the order of the dump. TimescaleDB's
# metadata does not count: a trigger there updates the rows that exist already.
awk '/^COPY [0-9]+\r?$/ { print $2 + 0 }' "$WORK/output" > "$WORK/loaded"
if ! paste -d ' ' "$WORK/copies" "$WORK/loaded" | awk '
    $1 != "_timescaledb_catalog.metadata" && $2 != $3 { print "  " $1 ": " $2 " rows in the backup, " ($3 == "" ? "none" : $3) " loaded"; bad = 1 }
    END { exit bad }' >&2; then
    die "the copy does not have all the rows of the backup. The current database was not touched."
fi
[ "$(pg_sql "$NEW" 'SELECT count(*) > 0 FROM users')" = t ] || die "the restored database has no users: nobody could log in. The current database was not touched."
[ "$(pg_sql "$NEW" "SELECT count(*) FROM timescaledb_information.hypertables WHERE hypertable_name = 'tag_history'")" = 1 ] ||
    die "tag_history is not a hypertable in the restored database. The current database was not touched."
# Every ordinary table, counted again through SQL (a hypertable's rows are in its chunks).
pg_sql "$NEW" "SELECT 'public.' || hypertable_name FROM timescaledb_information.hypertables WHERE hypertable_schema = 'public'" > "$WORK/hypertables"
grep -vwFf "$WORK/hypertables" "$WORK/rows" | sort > "$WORK/expected" || true
sed -E "s/^(public\.([a-z0-9_]+)) .*/SELECT '\1 ' || count(*) FROM ONLY public.\"\2\";/" "$WORK/expected" |
    docker exec -i "$PG" psql -X -q -A -t -v ON_ERROR_STOP=1 -U "$PGUSER" -d "$NEW" | tr -d '\r' | sort > "$WORK/found"
if ! cmp -s "$WORK/expected" "$WORK/found"; then
    diff "$WORK/expected" "$WORK/found" | head -n 20 >&2 || true
    die "some tables do not have the rows of the backup (< backup, > restored). The current database was not touched."
fi

count() { [ "$(pg_sql "$1" "SELECT to_regclass('public.$2') IS NOT NULL")" = t ] && pg_sql "$1" "SELECT count(*) FROM public.$2" || echo -; }
HISTORY=$(pg_sql "$NEW" "SELECT count(*) || ' values, ' || COALESCE(to_char(min(time), 'YYYY-MM-DD HH24:MI') || ' -> ' || to_char(max(time), 'YYYY-MM-DD HH24:MI'), 'empty') FROM tag_history")
log "The copy is complete ($(wc -l < "$WORK/expected" | tr -d ' ') tables checked, loaded in ${LOAD_SECONDS} s):"
LIVE=$PGDB; pg_db_exists "$PGDB" || LIVE=""
printf '    %-16s %12s %12s\n' table backup current
for t in organizations users gateways tags alarm_definitions; do
    printf '    %-16s %12s %12s\n' "$t" "$(count "$NEW" "$t")" "$([ -n "$LIVE" ] && count "$LIVE" "$t" || echo -)"
done
echo "    history          ${HISTORY}"

if [ "$MODE" = trial ]; then
    log "TEST PASSED: $(basename "$FILE") restores. The scratch database is deleted, the current one was not touched."
    log "For the register: $(date '+%Y-%m-%d %H:%M'), $(basename "$FILE"), ${DUMP_ROWS} rows, restored in ${LOAD_SECONDS} s, outcome OK."
    exit 0
fi

# ── 6. Swap ──────────────────────────────────────────────────────────────────
OLD_PREVIOUS=$(previous_databases)
stop_clients
swap_in "$NEW" || die "the swap failed and was undone: '${PGDB}' is still the current database."
TARGET=""
start_clients

log "RESTORED: '${PGDB}' is now $(basename "$FILE")."
if [ -n "$PREVIOUS" ]; then
    cat <<EOT

The database of before is kept as ${PREVIOUS}
($(human "$(pg_sql postgres "SELECT pg_database_size('${PREVIOUS}')")")). When you are sure the restore is right, free the space:
  ./scripts/restore.sh --drop-previous ${PREVIOUS}
To go back to it instead:
  ./scripts/restore.sh --undo --yes
EOT
    if [ -n "$OLD_PREVIOUS" ]; then
        printf '\nThose of the restores before this one are kept too:\n'
        print_previous <<< "$OLD_PREVIOUS"
    fi
fi
[ "$RESTART" = 1 ] || [ -z "$(service_container core-api --filter status=running)" ] || warn "restart the services now, they still hold data of the old database:
  docker compose restart core-api engine-historian driver-manager"
