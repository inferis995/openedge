#!/usr/bin/env bash
# make monitoring-test-alert: sends one alert through Alertmanager, the way
# Prometheus does, and reports whether each channel took it. What it proves is
# the whole path: the variables of .env, the generated configuration, the
# network from this server, the credentials.
set -euo pipefail
AM="${ALERTMANAGER_CONTAINER:-openedge-alertmanager}"

running=$(docker inspect -f '{{.State.Running}}' "$AM" 2>/dev/null || true)
if [ "$running" != true ]; then
    echo "Alertmanager is not running: start it with 'make monitoring-up'." >&2
    exit 1
fi

channels=$(docker exec "$AM" cat /tmp/openedge/channels 2>/dev/null || true)
if [ -z "$channels" ]; then
    echo "No notification channel is configured: there is nowhere to send a test." >&2
    echo "Set the ALERTMANAGER_* variables in .env (docs/deploy/MONITORING.md), then 'make monitoring-up'." >&2
    exit 1
fi

# One line per channel: name, notifications sent, notifications failed. Without
# the heartbeat's, which leave every few minutes on their own.
counters() {
    docker exec "$AM" wget -qO- http://127.0.0.1:9093/metrics | grep 'receiver_name="operators"' | awk '
        { match($0, /integration="[^"]*"/); name = substr($0, RSTART + 13, RLENGTH - 14) }
        /^alertmanager_notifications_total\{/        { sent[name] += $NF }
        /^alertmanager_notifications_failed_total\{/ { failed[name] += $NF }
        END { for (i in sent) print i, sent[i], failed[i] + 0 }' | sort
}

before=$(counters)
# The label "test" is new each time, or a second test within minutes would be
# taken as the alert already sent.
docker exec "$AM" amtool --alertmanager.url=http://127.0.0.1:9093 alert add \
    alertname=TestAlert severity=warning test="$(date +%s)" \
    --annotation='summary="Test alert"' \
    --annotation='description="Sent by hand with make monitoring-test-alert. If you read this, alerts reach you."'
echo "Test alert sent to: $channels"
echo "Waiting for Alertmanager to deliver it (it groups alerts for 30 seconds)..."

after=$before
for _ in $(seq 24); do
    sleep 5
    after=$(counters)
    if [ "$after" != "$before" ]; then break; fi
done
if [ "$after" = "$before" ]; then
    echo "Nothing left Alertmanager in 2 minutes. Its log: docker logs $AM" >&2
    exit 1
fi
# The channels are served side by side: give the slower ones time to answer.
sleep 10
after=$(counters)

bad=0
while read -r name sent failed; do
    old=$(grep "^$name " <<< "$before" || echo "$name 0 0")
    old_sent=$(cut -d' ' -f2 <<< "$old")
    old_failed=$(cut -d' ' -f3 <<< "$old")
    if [ "$failed" != "$old_failed" ]; then
        echo "  $name: FAILED"
        bad=1
    elif [ "$sent" != "$old_sent" ]; then
        echo "  $name: delivered"
    fi
done <<< "$after"

if [ "$bad" = 1 ]; then
    echo "Why, from Alertmanager's log:" >&2
    docker logs --since 5m "$AM" 2>&1 | grep -i 'level=warn\|level=error' | tail -5 | sed 's/^/  /' >&2
    exit 1
fi
