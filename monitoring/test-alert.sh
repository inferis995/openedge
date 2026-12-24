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

# One line per channel: name, requests that were accepted, requests that failed.
# Requests, not alertmanager_notifications_total: that one goes up when a
# notification is started, before anybody has answered. Without the
# heartbeat's, which leave every few minutes on their own. In a custom.yml the
# receivers have the names somebody chose.
counters() {
    docker exec "$AM" wget -qO- http://127.0.0.1:9093/metrics | awk -v custom="$custom" '
        !/receiver_name="/ || /receiver_name="heartbeat"/ { next }
        !custom && !/receiver_name="operators"/ { next }
        { match($0, /integration="[^"]*"/); name = substr($0, RSTART + 13, RLENGTH - 14) }
        /^alertmanager_notification_requests_total\{/        { sent[name] += $NF }
        /^alertmanager_notification_requests_failed_total\{/ { failed[name] += $NF }
        END { for (i in sent) print i, sent[i] - failed[i], failed[i] + 0 }' | sort
}

# outcome CHANNEL: delivered, FAILED, or nothing while there is no answer yet.
outcome() {
    local old new
    old=$(grep "^$1 " <<< "$before" || echo "$1 0 0")
    new=$(grep "^$1 " <<< "$after" || echo "$1 0 0")
    if [ "$(cut -d' ' -f2 <<< "$new")" != "$(cut -d' ' -f2 <<< "$old")" ]; then
        echo delivered
    elif [ "$(cut -d' ' -f3 <<< "$new")" != "$(cut -d' ' -f3 <<< "$old")" ]; then
        echo FAILED
    fi
}

# Alertmanager's names for the channels. Those of a custom.yml are not known
# here: whatever answers is reported.
names="" custom=""
case "$channels" in
    *custom.yml*) custom=1 ;;
    *) names=$(sed 's/, */ /g; s/teams/msteamsv2/' <<< "$channels") ;;
esac

before=$(counters)
# The label "test" is new each time, or a second test within minutes would be
# taken as the alert already sent.
docker exec "$AM" amtool --alertmanager.url=http://127.0.0.1:9093 alert add \
    alertname=TestAlert severity=warning test="$(date +%s)" \
    --annotation='summary="Test alert"' \
    --annotation='description="Sent by hand with make monitoring-test-alert. If you read this, alerts reach you."'
echo "Test alert sent to: $channels"
echo "Waiting for the channels to take it (alerts are grouped for 30 seconds)..."

# A minute and a half: thirty seconds of grouping, and a channel that does not
# answer is given up after some time only.
for _ in $(seq 18); do
    sleep 5
    after=$(counters)
    waiting=0
    for name in ${names:-none-known}; do
        [ -n "$(outcome "$name")" ] || waiting=1
    done
    [ "$waiting" = 1 ] || break
done

bad=0
seen=0
for name in ${names:-$(cut -d' ' -f1 <<< "$after")}; do
    result=$(outcome "$name")
    if [ -z "$result" ] && [ -z "$names" ]; then continue; fi
    seen=1
    [ "$result" = delivered ] || bad=1
    echo "  ${name/msteamsv2/teams}: ${result:-NO ANSWER}"
done
if [ "$seen" = 0 ]; then
    bad=1
    echo "  NO ANSWER from any channel of custom.yml: its routes may send this alert nowhere, or wait longer than 90 seconds (group_wait)."
fi

if [ "$bad" = 1 ]; then
    echo "Why, from Alertmanager's log (docker logs $AM):" >&2
    docker logs --since 3m "$AM" 2>&1 | grep -iE 'level=(warn|error)' | tail -6 |
        sed 's/^/  /; s#/bot[^/]*/#/bot…/#g' >&2 # Telegram's address has the token in it
    exit 1
fi
