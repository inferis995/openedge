#!/usr/bin/env bash
# Installs OpenEdge on a server without internet, or updates the one that is there, from a
# package made by scripts/offline-bundle.sh. In the package this file is install.sh.
#
#   sudo ./install.sh                 # in /opt/openedge
#   sudo ./install.sh /srv/openedge
#   sudo ./install.sh --yes           # an update without questions
#
# An update takes a backup first, and goes back to the version of before if the new one
# does not work (scripts/update-onprem.sh). The server needs Docker with its compose
# plugin (2.24.4 or newer), and nothing from the internet.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)

log() { printf '[INSTALL] %s\n' "$*"; }
die() { printf '[INSTALL] ERROR: %s\n' "$*" >&2; exit 1; }
of() { sed -n "s/^$1=//p" "$HERE/package.env"; }

DIR=/opt/openedge YES=()
while [ $# -gt 0 ]; do
    case "$1" in
        --yes | -y)  YES=(--yes) ;;
        -h | --help) awk 'NR > 1 { if (!/^#/) exit; sub(/^# ?/, ""); print }' "$0"; exit 0 ;;
        /*)          DIR=${1%/} ;;
        *)           die "say the folder with its whole path (/opt/openedge); see --help" ;;
    esac
    shift
done
[ -f "$HERE/package.env" ] || die "this is not a package: make one with scripts/offline-bundle.sh"
RELEASE=$(of RELEASE)

docker info >/dev/null 2>&1 || die "docker does not answer. Is it installed and running, and may this user use it (sudo)?"
compose=$(docker compose version --short 2>/dev/null) || die "the 'docker compose' plugin is missing."
[ "$(printf '%s\n' 2.24.4 "${compose#v}" | sort -V | head -n 1)" = 2.24.4 ] || die "docker compose is ${compose}: 2.24.4 or newer is needed."
case "$(of PLATFORM) $(uname -m)" in
    "linux/amd64 x86_64" | "linux/arm64 aarch64") ;;
    *) die "this package is for $(of PLATFORM), and this server is $(uname -m)." ;;
esac

log "Checking the package..."
(cd "$HERE" && sha256sum --quiet -c SHA256SUMS) || die "the package is damaged: copy it again."
log "Loading the images of OpenEdge ${RELEASE} (a few minutes)..."
gzip -dc "$HERE/images.tar.gz" | docker load >/dev/null
while read -r image; do
    docker image inspect "$image" >/dev/null 2>&1 || die "${image} is not in the package."
done < "$HERE/images.txt"

if [ -f "$DIR/.env" ]; then
    # The script of the new version updates the old one: the one there may not know how.
    SCRIPTS=$(mktemp -d)
    trap 'rm -rf "$SCRIPTS"' EXIT
    tar -xzf "$HERE/code.tar.gz" -C "$SCRIPTS" ./scripts
    OE_ROOT=$DIR bash "$SCRIPTS/scripts/update-onprem.sh" --to "$RELEASE" --code "$HERE/code.tar.gz" "${YES[@]}"
    exit 0
fi

[ ! -e "$DIR" ] || [ -z "$(ls -A "$DIR")" ] || die "${DIR} is not empty, and there is no OpenEdge in it."
log "Installing in ${DIR}..."
mkdir -p "$DIR"
tar -xzf "$HERE/code.tar.gz" -C "$DIR"
cd "$DIR"
./scripts/setup-env.sh
cat >> .env <<EOF

# The released images, brought here with a package (scripts/offline-install.sh).
COMPOSE_FILE=docker-compose.yml:docker-compose.ghcr.yml
OPENEDGE_IMAGE_TAG=${RELEASE}
OPENEDGE_IMAGE_REGISTRY=$(of REGISTRY)
EOF
docker compose up -d --pull never || die "not every service started. Look at: cd ${DIR} && docker compose ps"

port=$(sed -n 's/^WEB_UI_PORT=//p' .env | tail -n 1)
log "OpenEdge ${RELEASE} is starting. In a minute or two, from this network:"
log "  http://$(hostname -I 2>/dev/null | awk '{ print $1 }'):${port:-3000}"
log "  admin / $(sed -n 's/^OPENEDGE_INITIAL_ADMIN_PASSWORD=//p' .env)"
log "That password was made for this server: change it at the first login."
log "Next: HTTPS, start at boot, backups (${DIR}/docs/deploy/GO-LIVE.md)."
