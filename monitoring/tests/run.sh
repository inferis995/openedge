#!/usr/bin/env bash
# Checks the monitoring configuration with the programs that will read it, in
# the versions docker-compose.yml ships, and runs the unit tests of the alert
# rules. Needs Docker, and nothing running. `make monitoring-check`, and CI.
set -euo pipefail
cd "$(dirname "$0")/../.."
MON="$PWD/monitoring"

image() { grep -oE "image: $1:[^ ]+" docker-compose.yml | head -1 | cut -d' ' -f2; }
step() { echo; echo "== $*"; }

PROMETHEUS=$(image prom/prometheus)
ALERTMANAGER=$(image prom/alertmanager)
LOKI=$(image grafana/loki)
ALLOY=$(image grafana/alloy)

step "Prometheus configuration ($PROMETHEUS)"
# The entrypoint writes the token file; promtool wants it to exist.
docker run --rm --entrypoint sh \
    -v "$MON/prometheus.yml:/etc/prometheus/prometheus.yml:ro" \
    -v "$MON/alert.rules.yml:/etc/prometheus/alert.rules.yml:ro" \
    "$PROMETHEUS" -c 'touch /tmp/metrics_token && promtool check config --lint=all --lint-fatal /etc/prometheus/prometheus.yml'

step "Alert rules: syntax, then behavior"
docker run --rm --entrypoint sh -v "$MON:/monitoring:ro" "$PROMETHEUS" -c '
    promtool check rules --lint=all --lint-fatal /monitoring/alert.rules.yml &&
    promtool test rules $(ls /monitoring/tests/*.yml)'

# render ENV-FILE: writes the configuration as the container does at start,
# checks it with amtool, and prints it after the list of channels.
render() {
    docker run --rm --entrypoint sh --env-file "$1" -v "$MON/alertmanager:/etc/alertmanager/openedge:ro" "$ALERTMANAGER" -c '
        sh /etc/alertmanager/openedge/entrypoint.sh --render-only /tmp/out >&2 &&
        amtool check-config /tmp/out/alertmanager.yml >&2 &&
        echo "channels: $(cat /tmp/out/channels)" && cat /tmp/out/alertmanager.yml'
}
fail() { echo "FAILED: $*" >&2; exit 1; }
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

step "Alertmanager configuration with the .env of a new installation ($ALERTMANAGER)"
grep -E '^ALERTMANAGER_' .env.example > "$TMP/example.env"
render "$TMP/example.env" > "$TMP/example.yml"
grep -qx 'channels: ' "$TMP/example.yml" || fail "the example values count as a channel"

step "Alertmanager configuration with every channel"
cat > "$TMP/all.env" <<'ENV'
ALERTMANAGER_SITE_NAME=Stabilimento d'Italia {1}
ALERTMANAGER_EMAIL_TO=a@example.com, b@example.com
ALERTMANAGER_SMTP_HOST=smtp.example.com
ALERTMANAGER_SMTP_USER=o'brien@example.com
ALERTMANAGER_SMTP_PASS=S3CRET-pass: 'x' #1 $y "z"
ALERTMANAGER_SLACK_WEBHOOK=https://hooks.example.com/S3CRET-slack
ALERTMANAGER_TEAMS_WEBHOOK=https://teams.example.com/S3CRET-teams?a=1&b=2
ALERTMANAGER_TELEGRAM_BOT_TOKEN=1:S3CRET-telegram
ALERTMANAGER_TELEGRAM_CHAT_ID=-1001234567890
ALERTMANAGER_WEBHOOK_URL=http://tickets.example.com/S3CRET-hook
ALERTMANAGER_PAGERDUTY_KEY=S3CRET-pagerduty
ALERTMANAGER_HEARTBEAT_URL=https://hc.example.com/S3CRET-beat
ENV
render "$TMP/all.env" > "$TMP/all.yml"
grep -qx 'channels: email, slack, teams, telegram, webhook, pagerduty' "$TMP/all.yml" || fail "a configured channel is missing: $(head -1 "$TMP/all.yml")"
! grep -q 'S3CRET' "$TMP/all.yml" || fail "a secret is in the configuration instead of its own file"

step "Loki configuration ($LOKI)"
docker run --rm -v "$MON/loki.yml:/etc/loki/config.yml:ro" "$LOKI" \
    -config.file=/etc/loki/config.yml -config.expand-env=true -verify-config

step "Alloy configuration ($ALLOY)"
docker run --rm -v "$MON/config.alloy:/etc/alloy/config.alloy:ro" "$ALLOY" validate /etc/alloy/config.alloy
docker run --rm -v "$MON/config.alloy:/etc/alloy/config.alloy:ro" "$ALLOY" fmt --test /etc/alloy/config.alloy

echo
echo "Monitoring configuration OK."
