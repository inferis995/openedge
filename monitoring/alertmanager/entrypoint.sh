#!/bin/sh
# Builds Alertmanager's configuration from the ALERTMANAGER_* variables of .env,
# checks it with amtool, and starts Alertmanager.
#
# Alertmanager does not expand environment variables: a configuration file with
# ${...} in it stops it at start, and then no alert reaches anybody.
#
#   entrypoint.sh --render-only DIR   writes the configuration to DIR and stops
#                                     (used by monitoring/tests/run.sh and CI)
#
# A channel is on when its variables are set; with none set Alertmanager still
# starts, and says in its log that alerts are only visible in its own page.
# Secrets are written to files that only this user can read, and the
# configuration refers to the files: none is on a command line.
#
# For routing these variables cannot express, write your own configuration to
# monitoring/alertmanager/custom.yml: it is used as it is.
set -eu
umask 077

HERE=/etc/alertmanager/openedge
OUT=/tmp/openedge
RENDER_ONLY=0
if [ "${1:-}" = "--render-only" ]; then
    RENDER_ONLY=1
    OUT=$2
    HERE=$(cd "$(dirname "$0")" && pwd)
fi
CONF="$OUT/alertmanager.yml"
rm -rf "$OUT" && mkdir -p "$OUT"

say() { echo "[ALERTMANAGER-INIT] $*"; }

# get NAME: the variable without line ends (a .env saved on Windows has CRs) and
# without the spaces around it. The example values of .env.example count as
# unset: localhost inside this container is this container.
get() {
    eval "v=\${$1:-}"
    v=$(printf '%s' "$v" | tr -d '\r\n' | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')
    case "$v" in
        *CHANGE_ME* | localhost:587 | admin@openedge.local) v= ;;
    esac
    printf '%s' "$v"
}

# q TEXT: TEXT as a YAML single-quoted string.
q() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/''/g")"; }

# secret NAME TEXT: writes TEXT to a file and prints its path.
secret() {
    printf '%s' "$2" > "$OUT/$1"
    printf '%s' "$OUT/$1"
}

is_url() { case "$1" in http://?* | https://?*) return 0 ;; esac; return 1; }

CHANNELS=
RECEIVER="$OUT/receiver.part"
: > "$RECEIVER"
add_channel() {
    CHANNELS="${CHANNELS:+$CHANNELS, }$1"
    cat >> "$RECEIVER"
}

# ── Email ────────────────────────────────────────────────────────────────────
EMAIL_TO=$(get ALERTMANAGER_EMAIL_TO)
SMTP_HOST=$(get ALERTMANAGER_SMTP_HOST)
SMTP_GLOBAL=
if [ -n "$EMAIL_TO" ] && [ -z "$SMTP_HOST" ]; then
    say "WARNING: ALERTMANAGER_EMAIL_TO is set but ALERTMANAGER_SMTP_HOST is not: no email will be sent."
elif [ -n "$SMTP_HOST" ] && [ -z "$EMAIL_TO" ]; then
    say "WARNING: ALERTMANAGER_SMTP_HOST is set but ALERTMANAGER_EMAIL_TO is not: no email will be sent."
elif [ -n "$EMAIL_TO" ]; then
    case "$SMTP_HOST" in *:*) ;; *) SMTP_HOST="$SMTP_HOST:587" ;; esac
    SMTP_USER=$(get ALERTMANAGER_SMTP_USER)
    SMTP_PASS=$(get ALERTMANAGER_SMTP_PASS)
    EMAIL_FROM=$(get ALERTMANAGER_EMAIL_FROM)
    TLS=$(get ALERTMANAGER_SMTP_REQUIRE_TLS)
    if [ -z "$TLS" ]; then
        # STARTTLS, except where it does not apply: on 465 the connection is TLS
        # from the first byte, and a relay on 25 without a login often has none.
        TLS=true
        case "$SMTP_HOST" in
            *:465) TLS=false ;;
            *:25) [ -n "$SMTP_USER" ] || TLS=false ;;
        esac
    fi
    [ "$TLS" = false ] || TLS=true
    SMTP_GLOBAL="  smtp_smarthost: $(q "$SMTP_HOST")
  smtp_from: $(q "${EMAIL_FROM:-alerts@openedge.local}")
  smtp_require_tls: $TLS"
    if [ -n "$SMTP_USER" ]; then
        SMTP_GLOBAL="$SMTP_GLOBAL
  smtp_auth_username: $(q "$SMTP_USER")
  smtp_auth_password_file: $(q "$(secret smtp_password "$SMTP_PASS")")"
    fi
    SKIP=
    if [ "$(get ALERTMANAGER_SMTP_TLS_SKIP_VERIFY)" = true ]; then
        SKIP="        tls_config: {insecure_skip_verify: true}"
    fi
    add_channel email <<EOF
    email_configs:
      - to: $(q "$EMAIL_TO")
        send_resolved: true
        html: ''
        text: '{{ template "openedge.text" . }}'
        headers: {Subject: '{{ template "openedge.title" . }}'}
$SKIP
EOF
fi

# ── Slack ────────────────────────────────────────────────────────────────────
SLACK=$(get ALERTMANAGER_SLACK_WEBHOOK)
if [ -n "$SLACK" ] && ! is_url "$SLACK"; then
    say "WARNING: ALERTMANAGER_SLACK_WEBHOOK is not an http(s) address: Slack is off."
elif [ -n "$SLACK" ]; then
    SLACK_CHANNEL=$(get ALERTMANAGER_SLACK_CHANNEL)
    add_channel slack <<EOF
    slack_configs:
      - api_url_file: $(q "$(secret slack_url "$SLACK")")
        channel: $(q "$SLACK_CHANNEL")
        send_resolved: true
        title: '{{ template "openedge.title" . }}'
        title_link: ''
        text: '{{ template "openedge.text" . }}'
        fallback: '{{ template "openedge.title" . }}'
EOF
fi

# ── Microsoft Teams (a "Workflows" webhook) ──────────────────────────────────
TEAMS=$(get ALERTMANAGER_TEAMS_WEBHOOK)
if [ -n "$TEAMS" ] && ! is_url "$TEAMS"; then
    say "WARNING: ALERTMANAGER_TEAMS_WEBHOOK is not an http(s) address: Teams is off."
elif [ -n "$TEAMS" ]; then
    add_channel teams <<EOF
    msteamsv2_configs:
      - webhook_url_file: $(q "$(secret teams_url "$TEAMS")")
        send_resolved: true
        title: '{{ template "openedge.title" . }}'
        text: '{{ template "openedge.text" . }}'
EOF
fi

# ── Telegram ─────────────────────────────────────────────────────────────────
TG_TOKEN=$(get ALERTMANAGER_TELEGRAM_BOT_TOKEN)
TG_CHAT=$(get ALERTMANAGER_TELEGRAM_CHAT_ID)
if [ -n "$TG_TOKEN$TG_CHAT" ]; then
    if [ -z "$TG_TOKEN" ] || ! printf '%s' "$TG_CHAT" | grep -Eq '^-?[0-9]+$'; then
        say "WARNING: Telegram needs ALERTMANAGER_TELEGRAM_BOT_TOKEN and a numeric ALERTMANAGER_TELEGRAM_CHAT_ID: Telegram is off."
    else
        TG_API=$(get ALERTMANAGER_TELEGRAM_API_URL)
        add_channel telegram <<EOF
    telegram_configs:
      - bot_token_file: $(q "$(secret telegram_token "$TG_TOKEN")")
        chat_id: $TG_CHAT
        api_url: $(q "${TG_API:-https://api.telegram.org}")
        parse_mode: ''
        send_resolved: true
        message: '{{ template "openedge.title" . }}{{ "\n\n" }}{{ template "openedge.text" . }}'
EOF
    fi
fi

# ── Webhook (Alertmanager's JSON, for a ticketing system or a script) ────────
WEBHOOK=$(get ALERTMANAGER_WEBHOOK_URL)
if [ -n "$WEBHOOK" ] && ! is_url "$WEBHOOK"; then
    say "WARNING: ALERTMANAGER_WEBHOOK_URL is not an http(s) address: the webhook is off."
elif [ -n "$WEBHOOK" ]; then
    add_channel webhook <<EOF
    webhook_configs:
      - url_file: $(q "$(secret webhook_url "$WEBHOOK")")
        send_resolved: true
EOF
fi

# ── PagerDuty ────────────────────────────────────────────────────────────────
PD=$(get ALERTMANAGER_PAGERDUTY_KEY)
if [ -n "$PD" ]; then
    add_channel pagerduty <<EOF
    pagerduty_configs:
      - routing_key_file: $(q "$(secret pagerduty_key "$PD")")
        send_resolved: true
        description: '{{ template "openedge.title" . }}'
        severity: '{{ if eq .CommonLabels.severity "critical" }}critical{{ else }}warning{{ end }}'
EOF
fi

# ── Dead man's switch ────────────────────────────────────────────────────────
# The Watchdog alert always fires. Sent every few minutes to a service outside
# the plant that raises the alarm when the messages STOP (healthchecks.io,
# an Uptime Kuma push monitor…), it covers what no alert can: this server off.
HEARTBEAT=$(get ALERTMANAGER_HEARTBEAT_URL)
if [ -n "$HEARTBEAT" ] && ! is_url "$HEARTBEAT"; then
    say "WARNING: ALERTMANAGER_HEARTBEAT_URL is not an http(s) address: the heartbeat is off."
    HEARTBEAT=
fi

# The plant's name, in every message: whoever looks after ten sites must know
# which one is calling.
SITE=$(get ALERTMANAGER_SITE_NAME)
[ -n "$SITE" ] || SITE=$(get PUBLIC_HOST)
printf '{{ define "openedge.site" }}%s{{ end }}' "$(printf '%s' "${SITE:+ $SITE}" | tr -d '{}')" > "$OUT/site.tmpl"

{
    cat <<EOF
# Generated at every start by monitoring/alertmanager/entrypoint.sh: do not edit.
global:
  resolve_timeout: 5m
$SMTP_GLOBAL
templates:
  - $(q "$OUT/site.tmpl")
  - $(q "$HERE/openedge.tmpl")
route:
  receiver: operators
  group_by: [alertname]
  group_wait: 30s
  group_interval: 5m
  repeat_interval: 24h
  routes:
    - matchers: [alertname="Watchdog"]
      receiver: heartbeat
      group_wait: 0s
      group_interval: 1m
      repeat_interval: 4m
    - matchers: [severity="critical"]
      receiver: operators
      repeat_interval: 4h
receivers:
  - name: heartbeat
EOF
    if [ -n "$HEARTBEAT" ]; then
        cat <<EOF
    webhook_configs:
      - url_file: $(q "$(secret heartbeat_url "$HEARTBEAT")")
        send_resolved: false
EOF
    fi
    echo "  - name: operators"
    cat "$RECEIVER"
    cat <<'EOF'
# One cause, one message: what follows from it stays quiet.
inhibit_rules:
  - source_matchers: [alertname="DiskSpaceCritical"]
    target_matchers: [alertname=~"DiskSpaceLow|DiskWillFillSoon"]
    equal: [mountpoint]
  - source_matchers: [alertname="PostgresDown"]
    target_matchers: [alertname=~"HistorianDatabaseDown|HistorianStuck|HistorianQueueFilling|HistorianSilent|APIErrors|APIHighLatency|ReplicationBroken"]
  - source_matchers: [alertname="HistorianDown"]
    target_matchers: [alertname="HistorianSilent"]
  - source_matchers: [alertname="HistorianDatabaseDown"]
    target_matchers: [alertname=~"HistorianStuck|HistorianQueueFilling"]
  - source_matchers: [alertname="MQTTBrokerDown"]
    target_matchers: [alertname=~"CoreAPIDisconnectedFromBroker|HistorianDisconnectedFromBroker|HistorianSilent|AllGatewaysOffline|GatewaysOffline"]
  - source_matchers: [alertname="AllGatewaysOffline"]
    target_matchers: [alertname="GatewaysOffline"]
  - source_matchers: [alertname="BackupDisabled"]
    target_matchers: [alertname=~"BackupStale|NoBackups"]
EOF
} | sed '/^[[:space:]]*$/d' > "$CONF"
rm -f "$RECEIVER"

if [ "$RENDER_ONLY" = 0 ] && [ -s "$HERE/custom.yml" ]; then
    CONF="$HERE/custom.yml"
    CHANNELS="those of monitoring/alertmanager/custom.yml"
fi

if [ -n "$CHANNELS" ]; then
    say "alerts go to: $CHANNELS"
else
    say "WARNING: no notification channel is configured. Alerts fire but nobody is told:"
    say "WARNING: set the ALERTMANAGER_* variables in .env (docs/deploy/MONITORING.md),"
    say "WARNING: then run 'make monitoring-up' and 'make monitoring-test-alert'."
fi
printf '%s\n' "$CHANNELS" > "$OUT/channels"

[ "$RENDER_ONLY" = 0 ] || exit 0

if ! /bin/amtool check-config "$CONF" > "$OUT/check.log" 2>&1; then
    say "ERROR: the configuration is not valid, Alertmanager cannot start:"
    sed 's/^/[ALERTMANAGER-INIT]   /' "$OUT/check.log"
    say "ERROR: check the ALERTMANAGER_* variables in .env (or custom.yml), then 'make monitoring-up'."
    exit 1
fi

exec /bin/alertmanager --config.file="$CONF" "$@"
