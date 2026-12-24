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
COMPOSE="docker compose -f docker-compose.yml -f docker-compose.ha.yml"
# The image and the volume of this installation's database, not of another one's.
$COMPOSE create postgres
DB=$($COMPOSE ps -a -q postgres)
IMAGE=$(docker inspect -f '{{.Config.Image}}' "$DB")
VOL=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql/data"}}{{.Name}}{{end}}{{end}}' "$DB")
: "${VOL:?the database has no volume}"
$COMPOSE stop core-api driver-manager engine-historian postgres
# The copy is complete before the old data goes: a peer that does not answer, or a
# connection that drops half way, leaves this server as it was. Where the disk does
# not hold both, HA_DISCARD_FIRST=1 deletes the old data first.
docker run --rm -e PGCONNECT_TIMEOUT=15 -e PGPASSWORD="$HA_REPLICATION_PASSWORD" -v "$VOL":/var/lib/postgresql/data "$IMAGE" sh -ec "
	cd /var/lib/postgresql/data
	rm -rf .incoming
	[ '${HA_DISCARD_FIRST:-0}' != 1 ] || find . -mindepth 1 -delete
	pg_basebackup -h $HA_PEER_IP -U replicator -D .incoming -R -X stream -P
	find . -mindepth 1 -maxdepth 1 ! -name .incoming -exec rm -rf {} +
	find .incoming -mindepth 1 -maxdepth 1 -exec mv {} . \;
	rmdir .incoming
	chmod 700 .
	chown -R postgres:postgres ." || { echo "The copy failed: this server's database is as it was (unless HA_DISCARD_FIRST=1). Start it again with: $COMPOSE up -d" >&2; exit 1; }
$COMPOSE up -d
echo "This server is now the standby: its database follows $HA_PEER_IP's."
