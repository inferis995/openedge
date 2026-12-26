#!/usr/bin/env bash
# Creates .env and generates its secrets (`make setup-env`). Values already set are
# never changed, so it runs at every start. On Windows: windows/setup-env.ps1.
#
#   ./scripts/setup-env.sh                       # from .env.example
#   ./scripts/setup-env.sh .env.cloud.example    # a VPS (deploy/cloud-init.sh)
set -euo pipefail
cd "${OE_ROOT:-$(dirname "$0")/..}"

say() { printf '[setup] %s\n' "$*"; }
hex() { od -An -v -N "$1" -tx1 /dev/urandom | tr -d ' \n'; }

# secret KEY BYTES [placeholder-only]: generated when it is still the example's value,
# and when it is missing. placeholder-only: a missing one is left alone, because it has a
# default in docker-compose.yml that a database or a broker already there may be using.
secret() {
    local rest
    if ! grep -q "^$1=" .env; then
        [ "${3:-}" != placeholder-only ] || return 0
    elif ! grep -q "^$1=CHANGE_ME" .env; then
        # Redis without a password was the default once.
        { [ "$1" = REDIS_PASSWORD ] && ! grep -q "^$1=." .env; } || return 0
    fi
    rest=$(grep -v "^$1=" .env) || rest=""
    # Written in place: the file keeps its owner and permissions.
    printf '%s\n' "$rest" "$1=$(hex "$2")" > .env
    say "Generated $1"
}

if [ ! -f .env ]; then
    cp "${1:-.env.example}" .env
    chmod 600 .env
    say "Created .env from ${1:-.env.example}"
fi
secret JWT_SECRET 32
secret POSTGRES_PASSWORD 16 placeholder-only
secret MQTT_ADMIN_PASSWORD 16 placeholder-only
secret REDIS_PASSWORD 24
secret GRAFANA_ADMIN_PASSWORD 12
secret ENCRYPTION_KEY 16 # AES-256: exactly 32 characters, core-api ignores any other length
secret OPENEDGE_INITIAL_ADMIN_PASSWORD 10
say ".env is ready"
