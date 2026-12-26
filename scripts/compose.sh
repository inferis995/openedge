#!/usr/bin/env bash
# docker compose with the files and the project name this installation runs with: a
# VPS, an active/standby pair or a serial port is not started again as something else.
#
#   ./scripts/compose.sh ps
#   ./scripts/compose.sh --profile monitoring up -d
#
# On an installation not started yet: the files in COMPOSE_FILE (.env), or
# docker-compose.yml.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"
cd "$OE_ROOT"
compose_init
exec "${COMPOSE[@]}" "$@"
