#!/usr/bin/env bash
# Run by `make monitoring-up` once the containers are started: says where the
# alerts go, as Alertmanager itself understood it from .env.
set -u
AM="${ALERTMANAGER_CONTAINER:-openedge-alertmanager}"

# An upgraded server still has the containers of what was replaced. Alloy took
# Promtail's place, which would send every log line a second time; core-api now
# gives the broker's metrics itself, and the exporter had not been maintained
# since 2021.
for old in openedge-promtail openedge-mosquitto-exporter; do
    if docker stop "$old" >/dev/null 2>&1; then
        echo "  $old is no longer used: the old container has been stopped."
    fi
done

bash "$(dirname "$0")/reload.sh"

ready() {
    [ "$(docker inspect -f '{{.State.Running}} {{.State.Restarting}}' "$AM" 2>/dev/null)" = "true false" ] &&
        docker exec "$AM" wget -qO- http://127.0.0.1:9093/-/ready >/dev/null 2>&1
}

for _ in $(seq 20); do
    if ready; then
        channels=$(docker exec "$AM" cat /tmp/openedge/channels 2>/dev/null)
        # A channel switched off by a wrong value says so in the log.
        docker logs "$AM" 2>&1 | grep 'INIT\] WARNING: ALERTMANAGER_\|INIT\] WARNING: Telegram' |
            sed 's/^\[ALERTMANAGER-INIT\]/ /' | sort -u
        if [ -n "$channels" ]; then
            echo "  Alerts go to: $channels (try them: make monitoring-test-alert)"
        else
            echo "  WARNING: no notification channel is configured: nobody is told when something breaks."
            echo "           Set the ALERTMANAGER_* variables in .env (docs/deploy/MONITORING.md), then run this again."
        fi
        exit 0
    fi
    sleep 1
done
echo "  ERROR: Alertmanager is not running, so no alert will be delivered. Its log:"
docker logs --tail 15 "$AM" 2>&1 | sed 's/^/    /'
exit 1
