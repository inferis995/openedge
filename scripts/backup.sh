#!/usr/bin/env bash
# OpenEdge database backup.
#
#   ./scripts/backup.sh [retention_days]        # default: BACKUP_RETENTION_DAYS or 30
#
#   --output DIR        write there instead of backups/ (a NAS mount, for example)
#   --no-rotate         do not delete old backups
#   --plain             not encrypted, also when BACKUP_AGE_RECIPIENT is set
#   --path-file FILE    write the path of the new backup into FILE (for scripts)
#
# Writes openedge_<database>_<YYYYmmdd_HHMMSS>.sql.gz (.sql.gz.age when
# BACKUP_AGE_RECIPIENT is set) and its .sha256. It needs only the PostgreSQL
# container, so it works with core-api stopped or broken. Restore it with
# scripts/restore.sh or from the web UI. It holds the DATABASE only: `make backup-full`
# adds .env, the broker's users and the certificates (docs/deploy/DISASTER_RECOVERY.md).
#
# What it promises:
#   * a file with a backup's name is a dump that pg_dump finished and that reads
#     back whole: it is written under a hidden name and renamed at the end;
#   * nothing uncompressed touches the disk;
#   * old backups are deleted only after a new good one exists.
set -euo pipefail
export OE_TAG=BACKUP
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"

RETENTION_DAYS="" OUT_DIR="" ROTATE=1 PATH_FILE="" PLAIN=0
while [ $# -gt 0 ]; do
    case "$1" in
        --output)    OUT_DIR=${2:?--output needs a directory}; shift 2 ;;
        --no-rotate) ROTATE=0; shift ;;
        --plain)     PLAIN=1; shift ;;
        --path-file) PATH_FILE=${2:?--path-file needs a file}; shift 2 ;;
        -h | --help) usage; exit 0 ;;
        *[!0-9]* | "") die "unknown argument: $1 (see --help)" ;;
        *) RETENTION_DAYS=$1; shift ;;
    esac
done
RETENTION_DAYS=${RETENTION_DAYS:-$(env_get BACKUP_RETENTION_DAYS 30)}
OUT_DIR=${OUT_DIR:-$(env_get BACKUP_DIR "${OE_ROOT}/backups")}
RECIPIENT=$(env_get BACKUP_AGE_RECIPIENT)
[ "$PLAIN" = 0 ] || RECIPIENT=""

# Smaller than this is not a database: even an empty OpenEdge schema is tens of kB.
MIN_BACKUP_BYTES=${MIN_BACKUP_BYTES:-1024}

require_docker
pg_connect
pg_db_exists "$PGDB" || die "the database '${PGDB}' does not exist on this server."
mkdir -p "$OUT_DIR" || die "cannot create ${OUT_DIR}."
[ -w "$OUT_DIR" ] || die "${OUT_DIR} is not writable by $(id -un)."

SUFFIX=.sql.gz
if [ -n "$RECIPIENT" ]; then
    age_require "BACKUP_AGE_RECIPIENT is set, so the backup must be encrypted"
    SUFFIX=.sql.gz.age
fi

# ── Room ─────────────────────────────────────────────────────────────────────
# A dump that fills the disk stops PostgreSQL too, when they share it. The last
# backup says best how large the next one is; without one, half the database.
list_backups() { find "$OUT_DIR" -maxdepth 1 -type f \( -name 'openedge_*.sql.gz' -o -name 'openedge_*.sql.gz.age' \) "$@"; }
DB_BYTES=$(pg_sql postgres "SELECT pg_database_size('${PGDB}')")
LAST=$(list_backups -name "openedge_${PGDB}_*" | sort | tail -n 1)
if [ -n "$LAST" ]; then NEED=$(($(file_bytes "$LAST") * 13 / 10)); else NEED=$((DB_BYTES / 2)); fi
NEED=$((NEED + 100 * 1024 * 1024))
FREE=$(free_bytes "$OUT_DIR")
[ "$FREE" -ge "$NEED" ] || die "not enough space in ${OUT_DIR}: $(human "$FREE") free, about $(human "$NEED") needed.
       Delete old backups there, or write elsewhere: ./scripts/backup.sh --output /mnt/nas"

# ── Dump ─────────────────────────────────────────────────────────────────────
STAMP=$(date +%Y%m%d_%H%M%S)
FINAL="${OUT_DIR}/openedge_${PGDB}_${STAMP}${SUFFIX}"
[ ! -e "$FINAL" ] || die "${FINAL} already exists."
TMP="${OUT_DIR}/.$(basename "$FINAL").partial"
ERRORS=$(mktemp)
umask 077
GIVE_WAY=""
HELD=$(mktemp)
trap '[ -z "$GIVE_WAY" ] || kill "$GIVE_WAY" 2>/dev/null || true; rm -f "$TMP" "$TMP.sha256" "$ERRORS" "$HELD"' EXIT
# Leftovers of a run that was killed.
find "$OUT_DIR" -maxdepth 1 -type f -name '.openedge_*.partial' -mmin +1440 -delete

log "Database '${PGDB}' ($(human "$DB_BYTES")) -> ${FINAL}"
SECONDS=0

encrypt() { if [ -n "$RECIPIENT" ]; then age_encrypt "$RECIPIENT"; else cat; fi; }
# pg_dump writes this line last. An encrypted file cannot be read back here, so the
# check that the dump is whole is made on the way.
whole() { LC_ALL=C awk '{ print } /^-- PostgreSQL database dump complete/ { ok = 1 } END { exit !ok }'; }

# Dropping an old chunk of the history needs its table, and tags it refers to, for
# itself; pg_dump reads both until its end; and every page and every new value queues
# behind who drops it. While the dump runs the jobs that are due are put off, and one
# that waits already is stopped: they run later (as internal/backup/jobs.go does).
give_way() {
    while kill -0 $$ 2>/dev/null; do
        docker exec "$PG" psql -X -q -A -t -U "$PGUSER" -d "$PGDB" \
            -c "SELECT alter_job(job_id, next_start => NOW() + INTERVAL '10 minutes') FROM timescaledb_information.jobs
                WHERE proc_name IN ('policy_retention', 'policy_compression') AND scheduled
                AND next_start > '-infinity' AND next_start < NOW() + INTERVAL '5 minutes'" \
            -c "SELECT pg_cancel_backend(w.pid) FROM pg_stat_activity w
                WHERE w.datname = current_database() AND w.wait_event_type = 'Lock'
                AND (w.backend_type <> 'client backend' OR w.query ~* '^\s*SELECT\s+drop_chunks\s*\(')
                AND EXISTS (SELECT 1 FROM pg_stat_activity d WHERE d.datname = w.datname
                    AND d.application_name = 'openedge-backup-dump' AND d.pid = ANY (pg_blocking_pids(w.pid)))" || true
        sleep 3
    done
}
give_way > /dev/null 2>&1 < /dev/null &
GIVE_WAY=$!

# hold_snapshot sets SNAPSHOT, the moment the dump shows. pg_dump alone takes its
# snapshot first and locks the tables after, and a chunk of the history that TimescaleDB
# compresses in between is in neither of its two tables for it: days missing, without an
# error. Here the tables are locked first (as internal/backup/snapshot.go does). A
# session of its own holds both until descriptor 8 is closed.
hold_snapshot() {
    local try i from="FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE c.relkind IN ('r', 'p') AND c.relpersistence <> 't'
        AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'"
    for ((try = 0; try < 20; try++)); do
        # A file for each attempt: the session of the one before may still be ending,
        # and what it writes last is not an answer to this one.
        rm -f "$HELD"
        HELD=$(mktemp)
        exec 8> >({
            docker exec -i -e PGAPPNAME=openedge-backup-dump "$PG" \
                psql -X -q -A -t -v ON_ERROR_STOP=1 -U "$PGUSER" -d "$PGDB" || true
            echo ended
        } > "$HELD" 2>&1)
        cat >&8 <<SQL
SET statement_timeout = 0;
SET lock_timeout = '10min';
SET idle_in_transaction_session_timeout = 0;
SELECT string_agg(format('ONLY %I.%I', n.nspname, c.relname), ', ' ORDER BY c.oid) AS tables, array_agg(c.oid) AS oids ${from} \gset
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
LOCK TABLE :tables IN ACCESS SHARE MODE;
SELECT 'snapshot ' || pg_export_snapshot() || CASE WHEN EXISTS (SELECT 1 ${from} AND c.oid <> ALL (:'oids'::oid[])) THEN ' again' ELSE '' END;
SQL
        for ((i = 0; i < 6200; i++)); do
            ! grep -qE '^(snapshot .*|ended)$' "$HELD" || break
            sleep 0.1
        done
        SNAPSHOT=$(sed -n 's/^snapshot \([^ ]*\)$/\1/p' "$HELD" | tr -d '\r')
        [ -z "$SNAPSHOT" ] || return 0
        exec 8>&-
        # A table that was made or dropped meanwhile: again.
        grep -qE ' again$|does not exist' "$HELD" || break
    done
    die "the tables could not be locked for the dump: $(tr '\n' ' ' < "$HELD")"
}
SNAPSHOT=""
hold_snapshot

if ! docker exec -e PGAPPNAME=openedge-backup-dump "$PG" pg_dump -U "$PGUSER" -d "$PGDB" --no-owner --no-privileges --snapshot="$SNAPSHOT" 2> "$ERRORS" |
    whole | gzip -6 | encrypt > "$TMP"; then
    cat "$ERRORS" >&2
    die "the dump did not complete. No backup was written and no old one was deleted."
fi
exec 8>&-
kill "$GIVE_WAY" 2>/dev/null || true
wait "$GIVE_WAY" 2>/dev/null || true
GIVE_WAY=""
# pg_dump always warns about the circular keys of TimescaleDB's own catalog.
grep -vE 'circular foreign-key constraints|^pg_dump: (detail|hint): |^pg_dump: warning: You might not be able' "$ERRORS" >&2 || true

[ -n "$RECIPIENT" ] || gzip -t "$TMP" || die "the file written does not read back: is the disk of ${OUT_DIR} failing?"
BYTES=$(file_bytes "$TMP")
[ "$BYTES" -ge "$MIN_BACKUP_BYTES" ] || die "the dump is only ${BYTES} bytes: treated as failed, nothing was kept or deleted."

printf '%s  %s\n' "$(sha256_line "$TMP" | awk '{ print $1 }')" "$(basename "$FINAL")" > "$TMP.sha256"
sync "$TMP" 2>/dev/null || true
mv "$TMP.sha256" "$FINAL.sha256"
mv "$TMP" "$FINAL"
log "Created $(basename "$FINAL"): $(human "$BYTES") in ${SECONDS} s$([ -z "$RECIPIENT" ] || printf ', encrypted with age')"
[ -z "$PATH_FILE" ] || printf '%s\n' "$FINAL" > "$PATH_FILE"

# ── Rotation ─────────────────────────────────────────────────────────────────
if [ "$ROTATE" = 1 ]; then
    list_backups -mtime "+${RETENTION_DAYS}" -print | while IFS= read -r old; do
        rm -f "$old" "$old.sha256"
    done
    log "$(list_backups | wc -l | tr -d ' ') backup(s) in ${OUT_DIR}, kept for ${RETENTION_DAYS} days."
fi
