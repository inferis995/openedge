#!/usr/bin/env bash
# May this server hold the virtual address? For keepalived's track_script
# (docs/deploy/HIGH_AVAILABILITY.md). Exit 0 when core-api answers and the
# database does its part, whatever the role:
#   - a standby answers queries;
#   - a primary can write: a small WAL record, committed to disk.
# core-api alone is not enough: it keeps answering /health while its database is
# down or its disk is full, and the plant would stay on that server with a
# working one next to it.
set -u
CONTAINER=${POSTGRES_CONTAINER:-openedge-postgres}
API=${OPENEDGE_HEALTH_URL:-http://127.0.0.1:8081/health}
MIN_FREE_MB=${HA_MIN_FREE_MB:-200}

curl -sf -m 3 -o /dev/null "$API" || { echo "core-api does not answer"; exit 1; }

# $POSTGRES_USER and the others are those of the container.
# shellcheck disable=SC2016
timeout 6 docker exec "$CONTAINER" sh -c '
	export PGOPTIONS="-c statement_timeout=4000 -c synchronous_commit=local"
	sql() { psql -X -q -A -t -U "$POSTGRES_USER" -d "${POSTGRES_DB:-$POSTGRES_USER}" -c "$1"; }
	role=$(sql "SELECT pg_is_in_recovery()") || { echo "the database does not answer"; exit 1; }
	[ "$role" = f ] || exit 0
	free=$(df -Pm "$PGDATA" | awk "NR == 2 { print \$4 }")
	[ "$free" -ge "$1" ] || { echo "only $free MB free for the database"; exit 1; }
	sql "SELECT pg_logical_emit_message(true, '\''openedge-ha'\'', '\''check'\'')" > /dev/null || { echo "the database cannot write"; exit 1; }
' ha-check "$MIN_FREE_MB"
