#!/usr/bin/env bash
# On the primary, once: the replication login the standby uses, allowed from
# the peer only (docs/deploy/HIGH_AVAILABILITY.md).
set -euo pipefail
cd "$(dirname "$0")/../.."
set -a; . ./.env; set +a
: "${HA_PEER_IP:?set HA_PEER_IP in .env}" "${HA_REPLICATION_PASSWORD:?set HA_REPLICATION_PASSWORD in .env}"
docker exec -i openedge-postgres psql -U "${POSTGRES_USER:-industrial_user}" -d "${POSTGRES_DB:-industrial_edge}" -v ON_ERROR_STOP=1 \
	-v pw="$HA_REPLICATION_PASSWORD" << 'SQL'
SELECT 'CREATE ROLE replicator WITH REPLICATION LOGIN' WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'replicator')
\gexec
ALTER ROLE replicator WITH PASSWORD :'pw';
SQL
docker exec openedge-postgres sh -c "grep -q 'replicator $HA_PEER_IP/32' \"\$PGDATA/pg_hba.conf\" ||
	echo 'host replication replicator $HA_PEER_IP/32 scram-sha-256' >> \"\$PGDATA/pg_hba.conf\""
docker exec openedge-postgres psql -U "${POSTGRES_USER:-industrial_user}" -d "${POSTGRES_DB:-industrial_edge}" -c 'SELECT pg_reload_conf()' > /dev/null
echo "Replication login ready for $HA_PEER_IP."
