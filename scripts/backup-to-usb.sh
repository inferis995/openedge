#!/usr/bin/env bash
# Copies the newest backup to a USB disk (or any mounted folder) and checks the copy.
#
#   ./scripts/backup-to-usb.sh                # the first writable disk under /media or /mnt
#   ./scripts/backup-to-usb.sh /media/usbkey  # this one
#
# It copies the newest database backup (openedge_*.sql.gz, or .sql.gz.age) and the
# newest full archive (openedge-full_*, scripts/backup-full.sh), and leaves what is
# already on the disk. A file is copied under a temporary name, read back from the disk
# and compared with its checksum before it gets its own name. Good for cron.
set -euo pipefail
export OE_TAG=USB
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"
case "${1:-}" in -h | --help) usage; exit 0 ;; esac
BACKUP_DIR=$(env_get BACKUP_DIR "${OE_ROOT}/backups")

DATABASE=$(find "$BACKUP_DIR" -maxdepth 1 -type f \( -name 'openedge_*.sql.gz' -o -name 'openedge_*.sql.gz.age' \) 2>/dev/null |
    awk '{ n = $0; sub(/\.sql\.gz(\.age)?$/, "", n); print substr(n, length(n) - 14) "\t" $0 }' | sort | tail -n 1 | cut -f 2-) || true
FULL=$(find "$BACKUP_DIR" -maxdepth 1 -type f -name 'openedge-full_*.tar*' ! -name '*.sha256' 2>/dev/null | sort | tail -n 1) || true
[ -n "${DATABASE}${FULL}" ] || die "there is no backup in ${BACKUP_DIR}. Make one: ./scripts/backup.sh (or make backup-full)"

USB=${1:-}
if [ -z "$USB" ]; then
    # Mounted, and not just a folder: an empty mount point is on the server's own disk.
    for candidate in /media/* /media/*/* /run/media/*/* /mnt/*; do
        if [ -d "$candidate" ] && [ -w "$candidate" ] && [ "$(df -Pk "$candidate" | awk 'NR == 2 { print $1 }')" != "$(df -Pk / | awk 'NR == 2 { print $1 }')" ]; then
            USB=$candidate
            break
        fi
    done
    [ -n "$USB" ] || die "no USB disk is mounted. Plug it in, mount it and run: $0 /media/<disk>"
fi
[ -d "$USB" ] || die "no such folder: ${USB}"
[ "$(df -Pk "$USB" | awk 'NR == 2 { print $1 }')" != "$(df -Pk "$BACKUP_DIR" | awk 'NR == 2 { print $1 }')" ] ||
    warn "${USB} is on the same disk as the backups: this copy does not survive that disk."
DEST="${USB}/openedge-backups"
mkdir -p "$DEST" || die "cannot write to ${USB}."

copy() {
    local file=$1 name tmp rc=0 need free
    name=$(basename "$file")
    sha256_check "$file" || rc=$?
    [ "$rc" != 1 ] || die "${name} does not match its .sha256: it is damaged on this server. Make a new backup."
    if [ -f "$DEST/$name" ] && [ -f "$DEST/$name.sha256" ] && sha256_check "$DEST/$name"; then
        log "${name} is already on the disk."
        return 0
    fi
    need=$(file_bytes "$file") free=$(free_bytes "$DEST")
    [ "$free" -gt "$need" ] || die "not enough space on ${USB}: $(human "$free") free, $(human "$need") needed. Delete old copies in ${DEST}."
    tmp="$DEST/.$name.partial"
    log "Copying ${name} ($(human "$need")) to ${DEST}..."
    cp "$file" "$tmp" || { rm -f "$tmp"; die "the copy failed."; }
    sync "$tmp" 2>/dev/null || sync
    if [ "$(sha256_line "$tmp" | awk '{ print $1 }')" != "$(sha256_line "$file" | awk '{ print $1 }')" ]; then
        rm -f "$tmp"
        die "what was written on ${USB} is not what was read: the disk is failing. Use another one."
    fi
    printf '%s  %s\n' "$(sha256_line "$file" | awk '{ print $1 }')" "$name" > "$DEST/$name.sha256"
    mv "$tmp" "$DEST/$name"
    case $name in
        *.age | *.enc) ;;
        *) warn "${name} is not encrypted: whoever finds the disk reads the whole database (BACKUP_AGE_RECIPIENT in .env)." ;;
    esac
}
[ -z "$DATABASE" ] || copy "$DATABASE"
[ -z "$FULL" ] || copy "$FULL"
sync
[ -n "$FULL" ] || warn "there is no full archive: without .env the database alone does not rebuild the server. make backup-full"
log "Done. To check the copies on another computer: cd openedge-backups && sha256sum -c *.sha256"
log "Before unplugging: sudo umount ${USB}"
