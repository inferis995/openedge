#!/usr/bin/env bash
# Copies the newest backup to a USB disk (or any mounted folder) and checks the copy.
#
#   ./scripts/backup-to-usb.sh                # the first writable disk under /media or /mnt
#   ./scripts/backup-to-usb.sh /media/usbkey  # this one
#
# It copies the newest database backup (openedge_*.sql.gz, or .sql.gz.age) and the
# newest full archive (openedge-full_*, scripts/backup-full.sh), and leaves what is
# already on the disk, except the copies older than BACKUP_RETENTION_DAYS (30), and only
# after a new one has been checked. A file is copied under a temporary name, read back
# from the disk and compared with its checksum before it gets its own name.
#
# Good for cron: a folder on the disk of the system or of the backups, which is what a
# NAS that is not mounted looks like, is an error (--same-disk to copy there all the same).
set -euo pipefail
export OE_TAG=USB
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"
SAME_DISK=0
case "${1:-}" in
    -h | --help) usage; exit 0 ;;
    --same-disk) SAME_DISK=1; shift ;;
esac
BACKUP_DIR=$(env_get BACKUP_DIR "${OE_ROOT}/backups")

DATABASE=$(find "$BACKUP_DIR" -maxdepth 1 -type f \( -name 'openedge_*.sql.gz' -o -name 'openedge_*.sql.gz.age' \) 2>/dev/null |
    awk '{ n = $0; sub(/\.sql\.gz(\.age)?$/, "", n); print substr(n, length(n) - 14) "\t" $0 }' | sort | tail -n 1 | cut -f 2-) || true
FULL=$(find "$BACKUP_DIR" -maxdepth 1 -type f -name 'openedge-full_*.tar*' ! -name '*.sha256' 2>/dev/null | sort | tail -n 1) || true
[ -n "${DATABASE}${FULL}" ] || die "there is no backup in ${BACKUP_DIR}. Make one: ./scripts/backup.sh (or make backup-full)"

disk_of() { df -Pk "$1" | awk 'NR == 2 { print $1 }'; }
own_disk() { [ "$(disk_of "$1")" = "$(disk_of /)" ] || [ "$(disk_of "$1")" = "$(disk_of "$BACKUP_DIR")" ]; }

USB=${1:-}
if [ -z "$USB" ]; then
    # Mounted, and not just a folder: an empty mount point is on the server's own disk.
    for candidate in /media/* /media/*/* /run/media/*/* /mnt/*; do
        if [ -d "$candidate" ] && [ -w "$candidate" ] && ! own_disk "$candidate"; then
            USB=$candidate
            break
        fi
    done
    [ -n "$USB" ] || die "no USB disk is mounted. Plug it in, mount it and run: $0 /media/<disk>"
fi
[ -d "$USB" ] || die "no such folder: ${USB}"
if own_disk "$USB"; then
    [ "$SAME_DISK" = 1 ] || die "${USB} is on this server's own disk: a copy there does not survive the server.
       Is the NAS or the USB disk mounted? (--same-disk to copy there all the same)"
    warn "${USB} is on this server's own disk: this copy does not survive the server."
fi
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
# Old copies of the same kinds. The ones just made are the newest, and stay.
DAYS=$(env_get BACKUP_RETENTION_DAYS 30)
if [[ $DAYS =~ ^[1-9][0-9]*$ ]]; then
    while IFS= read -r old; do
        name=$(basename "$old")
        [ "$name" != "$(basename "${DATABASE:-none}")" ] && [ "$name" != "$(basename "${FULL:-none}")" ] || continue
        rm -f "$old" "$old.sha256"
        log "Deleted ${name}: older than ${DAYS} days."
    done < <(find "$DEST" -maxdepth 1 -type f \( -name 'openedge_*.sql.gz' -o -name 'openedge_*.sql.gz.age' -o -name 'openedge-full_*.tar*' \) ! -name '*.sha256' -mtime "+${DAYS}")
fi
[ -n "$FULL" ] || warn "there is no full archive: without .env the database alone does not rebuild the server. make backup-full"
log "Done. To check the copies on another computer: cd openedge-backups && sha256sum -c *.sha256"
log "Before unplugging: sudo umount ${USB}"
