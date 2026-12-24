#!/usr/bin/env bash
#
# The images of others that OpenEdge asks a customer to run, one per line:
# those named in the compose files and in the edge box's generated compose.
# The nightly scan (security.yml) reads this list, so an image added there is
# scanned the day it is added. "${VAR:-image:tag}" counts as its default.
set -euo pipefail
cd "$(dirname "$0")/.."

{
    sed -nE 's/^[[:space:]]*image:[[:space:]]*"?([^"#[:space:]]+)"?.*/\1/p' docker-compose*.yml
    # The installer's compose is a Go template, and its docker run lines name
    # the broker on a line of their own.
    grep -hoE '\b(eclipse-mosquitto|timescale/timescaledb|redis|caddy):[A-Za-z0-9._-]+' internal/handlers/edge_installer.go || true
} |
    sed -E 's/^\$\{[A-Z_]+:-([^}]+)\}$/\1/' |
    grep -vE '^industrial-driver-|^(ghcr\.io/[^/]+/)?openedge|\$|\{' |
    sort -u
