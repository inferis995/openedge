#!/usr/bin/env bash
# One encrypted archive with everything needed to rebuild this server elsewhere.
#
#   ./scripts/backup-full.sh                 # make backup-full
#
#   --output DIR            write there instead of backups/ (a USB disk, a NAS)
#   --passphrase-file FILE  encrypt with the passphrase in FILE (or BACKUP_PASSPHRASE_FILE)
#   --not-encrypted         do not encrypt: only for a disk that is itself encrypted
#
# In it: the database, .env (with ENCRYPTION_KEY, JWT_SECRET and the passwords), the
# broker's users, the certificates (Caddy, Traefik), Grafana, docker-compose.override.yml
# and the changes made by hand to the files of the repository.
# Not in it: Redis and the logs and metrics of the monitoring, which are rebuilt or lost
# without harm; the web UI's own backups; what is outside this folder (cron, systemd,
# firewall). See docs/deploy/DISASTER_RECOVERY.md.
#
# Encryption, in this order: the age recipient in BACKUP_AGE_RECIPIENT; a passphrase
# (openssl, AES-256), from the file or asked here. Whoever has the archive and the key has
# every secret of the plant, and without the key the archive is useless: keep the age
# private key, or the passphrase, away from this server and not in one place only.
#
# Restore it on an empty machine with scripts/restore-full.sh.
set -euo pipefail
export OE_TAG=BACKUP-FULL
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"

OUT_DIR="" PASS_FILE="" PLAIN=0
while [ $# -gt 0 ]; do
    case "$1" in
        --output)          OUT_DIR=${2:?--output needs a directory}; shift 2 ;;
        --passphrase-file) PASS_FILE=${2:?--passphrase-file needs a file}; shift 2 ;;
        --not-encrypted)   PLAIN=1; shift ;;
        -h | --help)       usage; exit 0 ;;
        *)                 die "unknown argument: $1 (see --help)" ;;
    esac
done
OUT_DIR=${OUT_DIR:-$(env_get BACKUP_DIR "${OE_ROOT}/backups")}
RETENTION_DAYS=$(env_get BACKUP_RETENTION_DAYS 30)
RECIPIENT=$(env_get BACKUP_AGE_RECIPIENT)
[ -n "$PASS_FILE" ] || PASS_FILE=$(env_get BACKUP_PASSPHRASE_FILE)

require_docker
pg_connect
compose_init
compose_profiles
[ -n "$OE_PROJECT" ] || die "no OpenEdge started from ${OE_ROOT} was found."
[[ $OE_FILES != *coolify* ]] || die "this server is managed by Coolify, which keeps the settings itself. Back up the
       database (scripts/backup.sh) and copy the environment variables from the Coolify UI."
[ -f "${OE_ROOT}/.env" ] || die "there is no .env in ${OE_ROOT}: an archive without the keys could not be restored."
mkdir -p "$OUT_DIR" || die "cannot create ${OUT_DIR}."
[ -w "$OUT_DIR" ] || die "${OUT_DIR} is not writable by $(id -un)."
umask 077
mkdir -p "${OE_ROOT}/backups"
# On this server's disk also when the archive goes elsewhere: it is readable meanwhile.
WORK=$(mktemp -d "${OE_ROOT}/backups/.full.XXXXXX")
PAUSED="" TMP=""
cleanup() {
    [ -z "$PAUSED" ] || docker unpause "$PAUSED" >/dev/null 2>&1 || true
    rm -rf "$WORK" ${TMP:+"$TMP" "$TMP.sha256"}
}
trap cleanup EXIT

# ── The key, before the long part ────────────────────────────────────────────
if [ "$PLAIN" = 1 ]; then
    HOW=none SUFFIX=.tar
    warn "not encrypted: whoever reads the file has every password of this plant."
elif [ -n "$RECIPIENT" ]; then
    HOW=age SUFFIX=.tar.age
    age_require "BACKUP_AGE_RECIPIENT is set, so the archive must be encrypted with it"
else
    HOW=openssl SUFFIX=.tar.enc
    command -v openssl >/dev/null 2>&1 || die "neither BACKUP_AGE_RECIPIENT is set nor openssl is installed: the archive cannot be encrypted."
    if [ -n "$PASS_FILE" ]; then
        [ -r "$PASS_FILE" ] || die "cannot read the passphrase file ${PASS_FILE}."
        head -n 1 "$PASS_FILE" | tr -d '\r' > "$WORK/pass"
    elif [ -t 0 ]; then
        printf 'Passphrase for the archive (12 characters or more): ' >&2; read -rs one; echo >&2
        printf 'Again: ' >&2; read -rs two; echo >&2
        [ "$one" = "$two" ] || die "they are not the same."
        printf '%s\n' "$one" > "$WORK/pass"
    else
        die "the archive holds every secret of the plant and there is no key to encrypt it with. One of:
       BACKUP_AGE_RECIPIENT=age1... in .env   (best: the server cannot read its own archives)
       --passphrase-file FILE, or BACKUP_PASSPHRASE_FILE in .env
       run it by hand: it asks for a passphrase
       --not-encrypted, for a disk that is itself encrypted"
    fi
    [ "$(file_bytes "$WORK/pass")" -gt 12 ] || die "the passphrase must have at least 12 characters."
fi

# ── Collect ──────────────────────────────────────────────────────────────────
SECONDS=0
HELPER_IMAGE=$(docker inspect -f '{{.Image}}' "$PG")
A="$WORK/archive"
mkdir -p "$A/database" "$A/files" "$A/volumes"

"${OE_ROOT}/scripts/backup.sh" --plain --no-rotate --output "$A/database" --path-file "$WORK/dump"

log "Settings, broker, certificates, Grafana..."
# Through a container: these files belong to the users of the containers. Relative to
# the folder of the installation, so extracting them there is the restore.
PATHS=()
for f in .env docker-compose.override.yml mosquitto/config mosquitto/data caddy; do
    [ ! -e "${OE_ROOT}/$f" ] || PATHS+=("$f")
done
as_root -v "${OE_ROOT}:/oe:ro" -- tar -C /oe -cf - "${PATHS[@]}" > "$A/files/files.tar"
if command -v git >/dev/null 2>&1 && git -c safe.directory="$OE_ROOT" -C "$OE_ROOT" rev-parse HEAD >/dev/null 2>&1; then
    COMMIT=$(git -c safe.directory="$OE_ROOT" -C "$OE_ROOT" rev-parse HEAD)
    git -c safe.directory="$OE_ROOT" -C "$OE_ROOT" diff --binary HEAD > "$A/files/local-changes.patch"
    [ -s "$A/files/local-changes.patch" ] || rm "$A/files/local-changes.patch"
fi

save_volume() { # KEY [SERVICE to pause meanwhile]
    local vol
    vol=$(volume_name "$1")
    [ -n "$vol" ] || return 0
    [ -z "${2:-}" ] || PAUSED=$(service_container "$2" --filter status=running)
    [ -z "$PAUSED" ] || docker pause "$PAUSED" >/dev/null
    as_root -v "${vol}:/v:ro" -- tar -C /v -cf - . > "$A/volumes/$1.tar"
    [ -z "$PAUSED" ] || docker unpause "$PAUSED" >/dev/null
    PAUSED=""
}
save_volume caddy-data
save_volume caddy-config
save_volume traefik-letsencrypt
save_volume grafana-data grafana # its database is one file: nobody may write to it while it is copied

CORE=$(service_container core-api -a)
{
    echo "FORMAT=1"
    echo "DATE=$(date '+%Y-%m-%d %H:%M %Z')"
    echo "HOST=$(hostname 2>/dev/null || uname -n)"
    echo "VERSION=$(docker exec "$CORE" ./core-api --version 2>/dev/null | tail -n 1 | tr -d '\r' || true)"
    echo "COMMIT=${COMMIT:-}"
    echo "COMPOSE_FILES=${OE_FILES}"
    echo "PROFILES=${OE_PROFILES[*]}"
    echo "DATABASE=$(basename "$(cat "$WORK/dump")")"
    echo "DATABASE_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$PG")"
} > "$A/MANIFEST"
(cd "$A" && find . -type f ! -name SHA256SUMS | sort | while IFS= read -r f; do
    if command -v sha256sum >/dev/null 2>&1; then sha256sum "$f"; else shasum -a 256 "$f"; fi
done > "$WORK/sums" && mv "$WORK/sums" SHA256SUMS)

# ── Write ────────────────────────────────────────────────────────────────────
NEED=$(($(du -sk "$A" | awk '{ print $1 }') * 1024 + 50 * 1024 * 1024))
FREE=$(free_bytes "$OUT_DIR")
[ "$FREE" -ge "$NEED" ] || die "not enough space in ${OUT_DIR}: $(human "$FREE") free, $(human "$NEED") needed."
FINAL="${OUT_DIR}/openedge-full_$(date +%Y%m%d_%H%M%S)${SUFFIX}"
TMP="${OUT_DIR}/.$(basename "$FINAL").partial"
seal() {
    case $HOW in
        age)     age_encrypt "$RECIPIENT" ;;
        openssl) openssl enc -aes-256-cbc -pbkdf2 -iter 600000 -salt -pass "file:$WORK/pass" ;;
        none)    cat ;;
    esac
}
tar -C "$A" -cf - . | seal > "$TMP" || die "the archive could not be written."
case $HOW in # what can be read back here, is
    openssl) openssl enc -d -aes-256-cbc -pbkdf2 -iter 600000 -pass "file:$WORK/pass" -in "$TMP" | tar -tf - >/dev/null || die "the archive does not read back." ;;
    none)    tar -tf "$TMP" >/dev/null || die "the archive does not read back." ;;
esac
printf '%s  %s\n' "$(sha256_line "$TMP" | awk '{ print $1 }')" "$(basename "$FINAL")" > "$TMP.sha256"
sync "$TMP" 2>/dev/null || true
mv "$TMP.sha256" "$FINAL.sha256"
mv "$TMP" "$FINAL"
TMP=""
log "Created ${FINAL}: $(human "$(file_bytes "$FINAL")") in ${SECONDS} s."
case $HOW in
    age)     log "Encrypted for ${RECIPIENT:0:16}...: it opens only with that age private key. Is the key stored somewhere that is not this server?" ;;
    openssl) log "Encrypted with the passphrase. Is it stored somewhere that is not this server?" ;;
esac
[ "$(cd "$OUT_DIR" && pwd)" != "${OE_ROOT}/backups" ] ||
    log "It is still on this server: copy it elsewhere (make backup-to-usb, or --output /mnt/nas)."

find "$OUT_DIR" -maxdepth 1 -type f -name 'openedge-full_*.tar*' ! -name '*.sha256' -mtime "+${RETENTION_DAYS}" -print |
    while IFS= read -r old; do rm -f "$old" "$old.sha256"; done
