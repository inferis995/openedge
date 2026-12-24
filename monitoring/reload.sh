#!/usr/bin/env bash
# Restarts the monitoring services whose configuration in this folder is newer
# than they are. compose recreates a container when its own definition changes,
# not when a file it reads does; and a file mounted by itself stays the old one
# in the container until it starts again (git writes a new file).
# Run by make monitoring-up and by the update.
set -u
cd "$(dirname "$0")" || exit 1

while read -r service files; do
    id=$(docker ps -q --filter "name=^/?openedge-${service}$")
    [ -n "$id" ] || continue
    started=$(date -d "$(docker inspect -f '{{.State.StartedAt}}' "$id")" +%s) || continue
    # shellcheck disable=SC2086 # several files
    if [ -n "$(find $files -newerct "@${started}" 2>/dev/null | head -n 1)" ]; then
        echo "  ${service}: its configuration has changed, starting it again."
        docker restart "$id" >/dev/null
    fi
done <<'EOT'
prometheus prometheus.yml alert.rules.yml
alertmanager alertmanager
grafana grafana/provisioning grafana/dashboards
loki loki.yml
alloy config.alloy
postgres-exporter postgres-queries.yml
EOT
