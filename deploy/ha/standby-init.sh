#!/usr/bin/env bash
# On the standby (or on a failed active server coming back): its database
# becomes a replica of the peer's. Everything in its database volume is
# replaced by a copy of the peer's (docs/deploy/HIGH_AVAILABILITY.md).
set -euo pipefail
cd "$(dirname "$0")/../.."
set -a; . ./.env; set +a
: "${HA_PEER_IP:?set HA_PEER_IP in .env}" "${HA_REPLICATION_PASSWORD:?set HA_REPLICATION_PASSWORD in .env}"
read -r -p "This replaces this server's database with a copy of $HA_PEER_IP's. Type yes: " ok
[ "$ok" = yes ] || exit 1
docker compose -f docker-compose.yml -f docker-compose.ha.yml stop core-api driver-manager engine-historian postgres
VOL=$(docker volume ls -q | grep -E '(^|_)pgdata$' | head -1)
docker run --rm -e PGPASSWORD="$HA_REPLICATION_PASSWORD" -v "$VOL":/var/lib/postgresql/data timescale/timescaledb:latest-pg16 \
	sh -c "rm -rf /var/lib/postgresql/data/* && pg_basebackup -h $HA_PEER_IP -U replicator -D /var/lib/postgresql/data -R -X stream -P &&
	       chown -R postgres:postgres /var/lib/postgresql/data"
docker compose -f docker-compose.yml -f docker-compose.ha.yml up -d
echo "This server is now the standby: its database follows $HA_PEER_IP's."
