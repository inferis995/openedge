#!/usr/bin/env bash
# keepalived notify script (docs/deploy/HIGH_AVAILABILITY.md): the server that
# takes the virtual address promotes its database, which makes it the
# active OpenEdge server. Promoting a database that is already a primary
# does nothing.
#   notify_master "/usr/local/libexec/openedge/ha-notify.sh master"
state=${1:-}
logger -t openedge-ha "keepalived: $state"
if [ "$state" = master ]; then
	# The user and the database are the container's own: keepalived does not read .env.
	docker exec openedge-postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "$1"' sh \
		"SELECT CASE WHEN pg_is_in_recovery() THEN pg_promote(true, 60)::text ELSE 'already primary' END" 2>&1 |
		logger -t openedge-ha
fi
