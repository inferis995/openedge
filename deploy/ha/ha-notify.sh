#!/usr/bin/env bash
# keepalived notify script (docs/deploy/HIGH_AVAILABILITY.md): the server that
# takes the virtual address promotes its database, which makes it the
# active OpenEdge server. Promoting a database that is already a primary
# does nothing.
#   notify_master "/opt/openedge/deploy/ha/ha-notify.sh master"
state=${1:-}
logger -t openedge-ha "keepalived: $state"
if [ "$state" = master ]; then
	docker exec openedge-postgres psql -U "${POSTGRES_USER:-industrial_user}" -d "${POSTGRES_DB:-industrial_edge}" -tAc \
		"SELECT CASE WHEN pg_is_in_recovery() THEN pg_promote(true, 60)::text ELSE 'already primary' END" |
		logger -t openedge-ha
fi
