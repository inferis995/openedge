#!/usr/bin/env bash
# Rebuilds this server from an archive of scripts/backup-full.sh.
#
#   ./scripts/restore-full.sh <archive>      # make restore-full BACKUP=<archive>
#
#   --identity FILE         the age private key, for a .tar.age archive
#   --passphrase-file FILE  the passphrase, for a .tar.enc archive (otherwise it is asked)
#   --yes                   no questions
#   --force                 also on a machine that already has an OpenEdge: its settings are
#                           replaced (.env is kept as .env.before-restore-full) and its
#                           database is kept aside, as scripts/restore.sh does
#   --no-build              the images are already on this machine
#
# On the new machine: install Docker, get the same version of OpenEdge (git clone, then
# git checkout of the version the archive says), copy the archive there and run this.
# Step by step, with the times measured: docs/deploy/DISASTER_RECOVERY.md
set -euo pipefail
export OE_TAG=RESTORE-FULL
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"

FILE="" IDENTITY="" PASS_FILE="" YES=0 FORCE=0 BUILD=1
while [ $# -gt 0 ]; do
    case "$1" in
        --identity)        IDENTITY=${2:?--identity needs a file}; shift 2 ;;
        --passphrase-file) PASS_FILE=${2:?--passphrase-file needs a file}; shift 2 ;;
        --yes)             YES=1; shift ;;
        --force)           FORCE=1; shift ;;
        --no-build)        BUILD=0; shift ;;
        -h | --help)       usage; exit 0 ;;
        -*)                die "unknown option $1 (see --help)" ;;
        *)                 [ -z "$FILE" ] || die "only one archive at a time."; FILE=$1; shift ;;
    esac
done
[ -n "$FILE" ] || { usage >&2; exit 1; }
[ -f "$FILE" ] || die "no such file: ${FILE}"
require_docker
docker compose version >/dev/null 2>&1 || die "the 'docker compose' v2 plugin is missing: https://docs.docker.com/compose/install/linux/"

# ── Is there something here already? ─────────────────────────────────────────
EXISTING=""
[ ! -f "${OE_ROOT}/.env" ] || EXISTING=".env"
[ -z "$(service_container postgres -a)" ] || EXISTING="${EXISTING:+$EXISTING, }the containers"
[ -z "$EXISTING" ] || [ "$FORCE" = 1 ] || die "this machine already has an OpenEdge in ${OE_ROOT} (${EXISTING}).
       To restore only the database: scripts/restore.sh
       To replace everything with the archive: repeat with --force"

# ── Open it and check it ─────────────────────────────────────────────────────
umask 077
mkdir -p "${OE_ROOT}/backups"
WORK=$(mktemp -d "${OE_ROOT}/backups/.restore-full.XXXXXX")
trap 'rm -rf "$WORK"' EXIT
trap 'exit 130' INT TERM
rc=0; sha256_check "$FILE" || rc=$?
[ "$rc" != 1 ] || die "$(basename "$FILE") does not match its .sha256: the file is damaged or incomplete. Use another copy."
open_archive() {
    case "$FILE" in
        *.age)
            [ -n "$IDENTITY" ] || die "this archive is encrypted with age. Give the private key: --identity /path/age-key.txt"
            [ -f "$IDENTITY" ] || die "no such key file: ${IDENTITY}"
            age_require "this archive is encrypted with age"
            age_decrypt "$IDENTITY" "$FILE" ;;
        *.enc) openssl enc -d -aes-256-cbc -pbkdf2 -iter 600000 -pass "file:$WORK/pass" -in "$FILE" 2>/dev/null ;;
        *.tar) cat "$FILE" ;;
        *)     die "not an archive of backup-full (.tar.age, .tar.enc, .tar): $(basename "$FILE"). A database backup is restored by scripts/restore.sh." ;;
    esac
}
if [[ $FILE == *.enc ]]; then
    command -v openssl >/dev/null 2>&1 || die "openssl is not installed, and the archive is encrypted with it."
    if [ -n "$PASS_FILE" ]; then
        [ -r "$PASS_FILE" ] || die "cannot read ${PASS_FILE}."
        head -n 1 "$PASS_FILE" | tr -d '\r' > "$WORK/pass"
    elif [ -t 0 ]; then
        printf 'Passphrase of the archive: ' >&2; read -rs one; echo >&2
        printf '%s\n' "$one" > "$WORK/pass"
    else
        die "the archive is encrypted with a passphrase: --passphrase-file FILE"
    fi
fi
A="$WORK/archive"
mkdir "$A"
log "Opening $(basename "$FILE")..."
open_archive | tar -C "$A" -xf - 2>/dev/null || die "the archive does not open: the key or the passphrase is not the right one, or the file is damaged."
[ -f "$A/MANIFEST" ] && [ -f "$A/SHA256SUMS" ] || die "this is not an archive of backup-full."
(cd "$A" && if command -v sha256sum >/dev/null 2>&1; then sha256sum --quiet -c SHA256SUMS; else shasum -a 256 -c SHA256SUMS >/dev/null; fi) ||
    die "a file in the archive is damaged. Use another copy."
from() { sed -n "s/^$1=//p" "$A/MANIFEST"; }
[ "$(from FORMAT)" = 1 ] || die "the archive was made by a newer version: use the scripts of that version."

# ── Same version? ────────────────────────────────────────────────────────────
WANT=$(from COMMIT) HAVE=""
if [ -n "$WANT" ] && command -v git >/dev/null 2>&1 && HAVE=$(git -c safe.directory="$OE_ROOT" -C "$OE_ROOT" rev-parse HEAD 2>/dev/null); then
    if [ "$HAVE" != "$WANT" ] && ! git -c safe.directory="$OE_ROOT" -C "$OE_ROOT" merge-base --is-ancestor "$WANT" HEAD 2>/dev/null; then
        [ "$FORCE" = 1 ] || die "this folder is not at the version of the archive, or at a later one: an older OpenEdge
       cannot work on the database of a newer one. Run:
         git fetch --tags && git checkout ${WANT}
       and repeat (--force goes on anyway)."
        warn "this folder is not at the version of the archive (${WANT:0:12})."
    fi
fi

cat <<EOT

  Archive of     $(from DATE), server $(from HOST)
  Version        $(from VERSION)
  Database       $(from DATABASE) ($(human "$(file_bytes "$A/database/$(from DATABASE)")"))
  Also in it     $(cd "$A" && for f in files/* volumes/*; do [ ! -f "$f" ] || printf '%s ' "$(basename "$f")"; done)
  Restored into  ${OE_ROOT}

EOT
if [ "$YES" = 0 ]; then
    [ -t 0 ] || die "nothing was done (--yes to restore without asking)."
    printf 'Rebuild this server from it? [y/N] ' >&2
    read -r answer
    [[ $answer =~ ^([yY]|[yY][eE][sS]|[sS][iIìÌ]?)$ ]] || die "nothing was done."
fi

# ── Files ────────────────────────────────────────────────────────────────────
SECONDS=0
if [ -n "$EXISTING" ]; then
    compose_init
    log "Stopping what is running here..."
    "${COMPOSE[@]}" down --remove-orphans >/dev/null 2>&1 || true
    [ ! -f "${OE_ROOT}/.env" ] || cp -p "${OE_ROOT}/.env" "${OE_ROOT}/.env.before-restore-full"
fi
# The image is needed anyway, and brings a tar that can write files of other users.
HELPER_IMAGE=$(from DATABASE_IMAGE)
docker image inspect "$HELPER_IMAGE" >/dev/null 2>&1 || docker pull -q "$HELPER_IMAGE" >/dev/null || die "the database image ${HELPER_IMAGE} cannot be downloaded."
as_root -v "${OE_ROOT}:/oe" -- tar -C /oe -xpf - < "$A/files/files.tar"
log "Settings, broker users and certificates are back in place."
if [ -f "$A/files/local-changes.patch" ]; then
    cp "$A/files/local-changes.patch" "${OE_ROOT}/backups/local-changes.patch"
    warn "files of the repository had been changed by hand on the old server. The changes are in
       backups/local-changes.patch: look at them, and if they are still wanted: git apply backups/local-changes.patch"
fi

# ── Images and volumes ───────────────────────────────────────────────────────
COMPOSE=(docker compose)
IFS=',' read -r -a list <<< "$(from COMPOSE_FILES)"
for f in "${list[@]}"; do
    [ -f "${OE_ROOT}/$f" ] || die "the server used the compose file ${f}, which is not here."
    COMPOSE+=(-f "$f")
done
read -r -a list <<< "$(from PROFILES)"
for p in "${list[@]}"; do COMPOSE+=(--profile "$p"); done
cd "$OE_ROOT"
"${COMPOSE[@]}" config -q || die "the settings do not make a valid configuration (see above)."
if [ "$BUILD" = 1 ]; then
    log "Downloading and building the images: the longest part..."
    "${COMPOSE[@]}" pull --ignore-buildable
    # Released images are pulled, everything else is built here.
    registry=$(env_get OPENEDGE_IMAGE_REGISTRY)
    [[ $("${COMPOSE[@]}" config --images) == *"${registry:-ghcr.io/inferis995/openedge-}core-api:"* ]] || "${COMPOSE[@]}" --profile drivers build
fi
"${COMPOSE[@]}" create >/dev/null
OE_PROJECT=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$(service_container postgres -a)")
for f in "$A"/volumes/*.tar; do
    [ -f "$f" ] || continue
    vol=$(volume_name "$(basename "$f" .tar)")
    [ -n "$vol" ] || { warn "$(basename "$f" .tar) is in the archive and this configuration does not use it: skipped."; continue; }
    as_root -v "${vol}:/v" -- sh -c 'find /v -mindepth 1 -delete; tar -C /v -xpf -' < "$f"
done

# ── Database ─────────────────────────────────────────────────────────────────
"${COMPOSE[@]}" up -d postgres >/dev/null 2>&1 || die "PostgreSQL does not start: ${COMPOSE[*]} logs postgres"
PG=$(service_container postgres)
# Over TCP: while it creates an empty database it answers on its socket only.
for ((i = 0; i < 100; i++)); do
    ! docker exec "$PG" pg_isready -q -h 127.0.0.1 || break
    sleep 3
done
[ "$i" -lt 100 ] || die "PostgreSQL is not ready after 5 minutes: ${COMPOSE[*]} logs postgres"
pg_connect
# A database that was here already has its own password, .env now has the archive's. As
# compose read it, for the container: in .env a $ is written $$.
NEW_PASSWORD=$(docker exec "$PG" printenv POSTGRES_PASSWORD | tr -d '\r')
printf "ALTER ROLE \"%s\" PASSWORD '%s';\n" "$PGUSER" "${NEW_PASSWORD//\'/\'\'}" |
    docker exec -i "$PG" psql -X -q -v ON_ERROR_STOP=1 -U "$PGUSER" -d postgres >/dev/null
"${OE_ROOT}/scripts/restore.sh" "$A/database/$(from DATABASE)" --yes --no-restart < /dev/null ||
    die "the database was not restored (see above)."
if [ -z "$EXISTING" ]; then
    log "On this new machine that is the empty database of the first start:"
    "${OE_ROOT}/scripts/restore.sh" --drop-previous
fi

# ── Start ────────────────────────────────────────────────────────────────────
log "Starting everything..."
"${COMPOSE[@]}" up -d >/dev/null 2>&1 || true
CORE=$(service_container core-api -a)
for ((i = 0; i < 200; i++)); do
    if core_ready "$CORE"; then break; fi
    sleep 3
done
[ "$i" -lt 200 ] || die "the data is back, but core-api is not ready after 10 minutes: ${COMPOSE[*]} logs --tail 100 core-api"
"${COMPOSE[@]}" up -d >/dev/null
log "RESTORED in ${SECONDS} s: $(docker exec "$CORE" ./core-api --version 2>/dev/null | tail -n 1 | tr -d '\r')"
cat <<EOT

Now, by hand:
  - log in and look at the last values, the gateways and the alarms;
  - give this machine the address of the old one (IP, or the DNS name in PUBLIC_HOST),
    or the edge boxes and the browsers will not find it;
  - what was outside the folder: cron jobs (backups!), systemd (make install-service),
    firewall;
  - make sure the old server cannot come back on: two servers would poll the same PLCs.
EOT
