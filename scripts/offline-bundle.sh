#!/usr/bin/env bash
# Prepares OpenEdge for a server without internet: one file with the images of a
# release, its compose files and its scripts, to carry there on a USB disk.
#
# On a PC with internet and Docker, from a checkout of OpenEdge (make offline-bundle):
#
#   ./scripts/offline-bundle.sh 4.0.0
#
#   --drivers "modbus s7"   only these field drivers (default: all of them)
#   --with "forecast"       the services of these profiles too: forecast, ot-sensor,
#                           servers (tls and monitoring are always in it)
#   --platform PLATFORM     linux/amd64 (default) or linux/arm64
#   --output FOLDER         where to write it (default: the current folder)
#
# On the server, which needs only Docker with its compose plugin:
#
#   tar -xf openedge-4.0.0-offline-amd64.tar
#   sudo openedge-4.0.0-offline-amd64/install.sh     # installs, or updates what is there
#
# The images are those of the release, from the registry in OPENEDGE_IMAGE_REGISTRY.
# With cosign on this PC their signatures are checked; an unsigned one stops here.
set -euo pipefail
export OE_TAG=OFFLINE
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"

RELEASE="" DRIVERS="" PROFILES="tls monitoring" PLATFORM=linux/amd64 OUTPUT=$PWD
OFFICIAL=ghcr.io/inferis995/openedge-
while [ $# -gt 0 ]; do
    case "$1" in
        --drivers)   DRIVERS=${2:?--drivers needs a list}; shift 2 ;;
        --with)      PROFILES="$PROFILES ${2:?--with needs a list}"; shift 2 ;;
        --platform)  PLATFORM=${2:?--platform needs a value}; shift 2 ;;
        --output)    OUTPUT=$(cd "${2:?--output needs a folder}" && pwd); shift 2 ;;
        -h | --help) usage; exit 0 ;;
        -*)          die "unknown option $1 (see --help)" ;;
        *)           RELEASE=${1#v}; shift ;;
    esac
done
require_docker
command -v git >/dev/null 2>&1 || die "git is not installed."
[ -n "$RELEASE" ] || die "say which release: ./scripts/offline-bundle.sh 4.0.0 (https://github.com/inferis995/openedge/releases)"
git -C "$OE_ROOT" rev-parse --verify --quiet "refs/tags/v${RELEASE}^{commit}" >/dev/null ||
    git -C "$OE_ROOT" fetch --quiet --tags origin || true
git -C "$OE_ROOT" rev-parse --verify --quiet "refs/tags/v${RELEASE}^{commit}" >/dev/null ||
    die "there is no release ${RELEASE} in this checkout (git fetch --tags)."

export OPENEDGE_IMAGE_TAG=$RELEASE
OPENEDGE_IMAGE_REGISTRY=$(env_get OPENEDGE_IMAGE_REGISTRY "$OFFICIAL")
export OPENEDGE_IMAGE_REGISTRY
NAME="openedge-${RELEASE}-offline-${PLATFORM#linux/}"
WORK=$(mktemp -d "${OUTPUT}/.${NAME}.XXXXXX")
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/$NAME" "$WORK/code"

# The compose files of that release say which images it needs, not those of this checkout.
git -C "$OE_ROOT" archive --format=tar "v${RELEASE}" | tar -xf - -C "$WORK/code"
images_of() { # PROFILE...
    local args=() p
    for p in "$@"; do args+=(--profile "$p"); done
    (cd "$WORK/code" && env -u COMPOSE_FILE -u COMPOSE_PROFILES docker compose --env-file .env.example \
        -f docker-compose.yml -f docker-compose.ghcr.yml "${args[@]}" config "${QUERY:---images}")
}
read -r -a profiles <<< "$PROFILES"
wanted=$(images_of "${profiles[@]}")
all_drivers=$(QUERY=--services images_of drivers | grep '^driver-' | grep -vx driver-manager | sed 's/^driver-//' | sort)
for d in ${DRIVERS:-$all_drivers}; do
    grep -qx -- "$d" <<< "$all_drivers" || die "there is no driver '$d'. There are: $(tr '\n' ' ' <<< "$all_drivers")"
    wanted+=$'\n'"${OPENEDGE_IMAGE_REGISTRY}driver-${d}:${RELEASE}"
done
mapfile -t images < <(sort -u <<< "$wanted")

log "OpenEdge ${RELEASE} for ${PLATFORM}: ${#images[@]} images."
for image in "${images[@]}"; do
    log "  ${image}"
    docker pull --quiet --platform "$PLATFORM" "$image" >/dev/null || die "${image} could not be downloaded."
    if [[ $image == "$OFFICIAL"* ]] && command -v cosign >/dev/null 2>&1; then
        cosign verify "$image" --certificate-oidc-issuer https://token.actions.githubusercontent.com \
            --certificate-identity-regexp '^https://github.com/inferis995/openedge/\.github/workflows/build\.yml@refs/tags/v' >/dev/null 2>&1 ||
            die "the signature of ${image} is not valid."
    fi
done
if command -v cosign >/dev/null 2>&1; then log "Signatures of the OpenEdge images verified."
else warn "cosign is not installed: the signatures of the images were not checked (docs/development/RELEASES.md)."; fi

log "Writing the package..."
cp "$OE_ROOT/scripts/offline-install.sh" "$WORK/$NAME/install.sh"
printf '%s\n' "RELEASE=${RELEASE}" "PLATFORM=${PLATFORM}" "REGISTRY=${OPENEDGE_IMAGE_REGISTRY}" "PROFILES=${PROFILES}" > "$WORK/$NAME/package.env"
printf '%s\n' "${images[@]}" > "$WORK/$NAME/images.txt"
tar -C "$WORK/code" --owner=0 --group=0 -czf "$WORK/$NAME/code.tar.gz" .
docker save "${images[@]}" | gzip -1 > "$WORK/$NAME/images.tar.gz"
for f in code.tar.gz images.tar.gz images.txt install.sh package.env; do sha256_line "$WORK/$NAME/$f"; done > "$WORK/$NAME/SHA256SUMS"
tar -C "$WORK" -cf "$WORK/${NAME}.tar" "$NAME"
mv "$WORK/${NAME}.tar" "$OUTPUT/${NAME}.tar"
sha256_line "$OUTPUT/${NAME}.tar" > "$OUTPUT/${NAME}.tar.sha256"

log "Done: ${OUTPUT}/${NAME}.tar ($(human "$(file_bytes "$OUTPUT/${NAME}.tar")"))"
log "On the server: tar -xf ${NAME}.tar && sudo ${NAME}/install.sh"
