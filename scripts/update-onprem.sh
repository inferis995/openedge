#!/usr/bin/env bash
# Updates this OpenEdge installation (`make update`), and goes back to the version of
# before by itself if the new one does not work.
#
#   ./scripts/update-onprem.sh               # to the newest version, asking first
#   ./scripts/update-onprem.sh --check       # what would change; changes nothing
#   ./scripts/update-onprem.sh --yes         # no questions (cron)
#   ./scripts/update-onprem.sh --to v4.0.1   # to this version (a release or a commit)
#   ./scripts/update-onprem.sh --rollback    # back to the version of before the last update
#
#   --rollback-db      when going back, also restore the database of before the update:
#                      what was written since then is lost
#   --no-fetch         the new code (or the new images, loaded with docker load) is
#                      already on this server: for a plant without internet
#   --code ARCHIVE     the files of the new version, whose images are here already: what
#                      scripts/offline-install.sh does with a package
#   --no-backup        no backup first (NOT recommended)
#   --standby-paused   on the active server of a pair: keepalived is stopped on the
#                      standby, which would otherwise take over during the restart
#   --timeout SECONDS  how long the new version may take to be ready (default 900: a
#                      large database can need minutes for its migrations)
#
# What it does: takes a backup and stops there if that fails; downloads the new version
# and builds it (or pulls the released images, with docker-compose.ghcr.yml) while the
# current one keeps running; restarts; waits for core-api to be ready, for every service
# to be up and for new values to reach the history. If any of that fails, the images, the
# code and .env of before are put back and started. The database is put back only when you
# say so, because the plant's data since the update is in it; the previous version
# normally works on it as it is.
set -euo pipefail
export OE_TAG=UPDATE
# shellcheck source-path=SCRIPTDIR source=lib/common.sh
. "$(cd "$(dirname "$0")" && pwd)/lib/common.sh"

CHECK=0 YES=0 BACKUP=1 FETCH=1 PAUSED=0 TO="" CODE="" MODE=update ROLLBACK_DB=0 TIMEOUT=900
STATE_DIR="${OE_ROOT}/backups/.update"
STATE="${STATE_DIR}/state"
STAMP=$(date +%Y%m%d%H%M%S)
KEEP=openedge-before-update # local tags that keep the images of before from being pruned
PIN_NOTE="Set by scripts/update-onprem.sh when it went back a version: the next update removes it."

parse_args() {
    while [ $# -gt 0 ]; do
        case "$1" in
            --check)       CHECK=1; shift ;;
            --yes | -y)    YES=1; shift ;;
            --no-backup)   BACKUP=0; shift ;;
            --no-fetch)    FETCH=0; shift ;;
            --code)        CODE=$(abspath "${2:?--code needs an archive}"); FETCH=0; shift 2 ;;
            --standby-paused) PAUSED=1; shift ;;
            --to)          TO=${2:?--to needs a version}; shift 2 ;;
            --rollback)    MODE=rollback; shift ;;
            --rollback-db) ROLLBACK_DB=1; shift ;;
            --timeout)     TIMEOUT=${2:?--timeout needs a number of seconds}; shift 2 ;;
            -h | --help)   usage; exit 0 ;;
            *)             die "unknown option $1 (see --help)" ;;
        esac
    done
}

step() { printf '\n[%s] == %s\n' "$OE_TAG" "$*"; }
# safe.directory: `sudo make update` in a checkout that belongs to another user.
git_() { git -c safe.directory="$OE_ROOT" -C "$OE_ROOT" "$@"; }
is_git() { command -v git >/dev/null 2>&1 && [ -e "${OE_ROOT}/.git" ] && git_ rev-parse HEAD >/dev/null 2>&1; }
state_get() { awk -F= -v k="$1" '$1 == k { print substr($0, length(k) + 2); exit }' "$STATE" 2>/dev/null; }
ask() { # QUESTION: yes only when somebody is there to say it
    local answer
    [ -t 0 ] || return 1
    printf '[%s] %s [y/N] ' "$OE_TAG" "$1" >&2
    read -r answer
    [[ $answer =~ ^([yY]|[yY][eE][sS]|[sS][iIìÌ]?)$ ]]
}

core_version() { docker exec "$1" ./core-api --version 2>/dev/null | tail -n 1 | tr -d '\r'; }
broker_version() {
    local id
    id=$(service_container mosquitto --filter status=running)
    [ -z "$id" ] || docker exec "$id" mosquitto -h 2>/dev/null | sed -n '1s/.*version \([0-9.]*\).*/\1/p'
}
# Their WebSocket listener can be taken over without a password (CVE-2026-110486).
broker_vulnerable() { [[ $1 =~ ^2\.1\.[0-2]$ ]]; }

# edit_env PATTERN [LINE]: removes the lines of .env that begin with PATTERN and adds LINE.
edit_env() {
    local rest
    rest=$(grep -vE "^($1)" "${OE_ROOT}/.env") || true
    printf '%s\n' "$rest" ${2:+"$2"} > "${OE_ROOT}/.env" # in place: keeps owner and permissions
}

# The broker's container takes mosquitto/config for its own user, and then git, run by
# the operator, cannot replace the files of that folder that belong to the repository.
with_broker_config() { # COMMAND...
    local dir="${OE_ROOT}/mosquitto/config" owner rc=0 image files=() f
    if [ "$(id -u)" = 0 ] || [ ! -d "$dir" ] || [ -w "$dir" ]; then "$@"; return; fi
    image=$(docker inspect -f '{{.Image}}' "$(service_container postgres -a)")
    owner=$(stat -c '%u:%g' "$dir")
    while IFS= read -r f; do files+=("/config/$(basename "$f")"); done < <(
        if is_git; then git_ ls-files mosquitto/config
        else tar -tzf "$CODE" | sed -n 's|^\./||; \|^mosquitto/config/[^/][^/]*$|p'; fi)
    docker run --rm --network none --user 0 -v "${dir}:/config" --entrypoint chown "$image" "$(id -u):$(id -g)" /config "${files[@]}"
    "$@" || rc=$?
    docker run --rm --network none --user 0 -v "${dir}:/config" --entrypoint chown "$image" "$owner" /config "${files[@]}"
    return $rc
}

# ── Which version ────────────────────────────────────────────────────────────
# find_target: sets TARGET (a commit, or a release in image mode) and TARGET_NAME.
find_target() {
    local ref tag
    TARGET="" TARGET_NAME=""
    if [ "$SOURCE" = images ]; then
        if [ -n "$TO" ]; then TARGET=${TO#v}
        elif [ "$FETCH" = 0 ]; then TARGET=$(env_get OPENEDGE_IMAGE_TAG)
        else
            command -v git >/dev/null 2>&1 || die "say which version to install: --to 4.0.1 (see https://github.com/inferis995/openedge/releases)"
            ref=https://github.com/inferis995/openedge
            ! is_git || ref=$(git_ remote get-url origin 2>/dev/null) || ref=https://github.com/inferis995/openedge
            TARGET=$(git ls-remote --tags --refs "$ref" 'v*' | sed 's|.*refs/tags/v||' | grep -E '^[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n 1) || TARGET=""
            [ -n "$TARGET" ] || die "the list of releases could not be read. Is there internet? You can say the version: --to 4.0.1"
        fi
        TARGET_NAME="release ${TARGET}"
        [ "$FETCH" = 1 ] && is_git || return 0
        git_ fetch --quiet --tags origin || die "git fetch failed. Without internet, bring the new images and code here yourself and use --no-fetch."
        git_ rev-parse --verify --quiet "refs/tags/v${TARGET}^{commit}" >/dev/null || die "there is no release ${TARGET}."
        return 0
    fi
    is_git || {
        [ "$FETCH" = 0 ] || die "this folder is not a git checkout, so the new version cannot be downloaded.
       Copy the files of the new version over this folder (.env, backups/ and
       mosquitto/config/ stay as they are) and run this again with --no-fetch."
        TARGET_NAME="the files in this folder"
        return 0
    }
    if [ "$FETCH" = 1 ]; then
        log "Looking for new versions..."
        git_ fetch --quiet --tags origin || die "git fetch failed. Without internet, bring the new code here yourself and use --no-fetch."
    fi
    if [ -n "$TO" ]; then
        for ref in "refs/tags/${TO}" "refs/tags/v${TO}" "refs/remotes/origin/${TO}" "$TO"; do
            TARGET=$(git_ rev-parse --verify --quiet "${ref}^{commit}") && break
        done
        [ -n "$TARGET" ] || die "there is no version '${TO}'."
        TARGET_NAME=$TO
    elif [ "$FETCH" = 0 ]; then
        TARGET=$HEAD
        TARGET_NAME="the code in this folder"
    elif [ -n "$BRANCH" ]; then
        TARGET=$(git_ rev-parse --verify --quiet '@{upstream}^{commit}') || die "the branch '${BRANCH}' follows no remote branch. Say the version: --to v4.0.1"
        git_ merge-base --is-ancestor HEAD "$TARGET" || {
            git_ merge-base --is-ancestor "$TARGET" HEAD && TARGET=$HEAD
        } || die "the branch '${BRANCH}' has commits of its own and cannot simply move forward.
       Merge by hand (git pull), then run this again with --no-fetch."
        TARGET_NAME="the newest of '${BRANCH}'"
    else # a release was checked out: the newest release
        tag=$(git_ tag -l 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n 1) || tag=""
        [ -n "$tag" ] || die "there is no release tag. Say the version: --to <tag or commit>"
        TARGET=$(git_ rev-parse "${tag}^{commit}")
        TARGET_NAME=$tag
        # On a pre-release newer than the last release.
        if [ "$TARGET" != "$HEAD" ] && git_ merge-base --is-ancestor "$TARGET" HEAD; then TARGET=$HEAD TARGET_NAME="the current version"; fi
    fi
}

# up_to_date: the target is what already runs, third-party images included.
up_to_date() {
    local name wanted
    case $SOURCE in
        images) [ "$TARGET" = "$(env_get OPENEDGE_IMAGE_TAG)" ] && [[ $CORE_IMAGE == *":${TARGET}" ]] || return 1 ;;
        *) [ -n "$TARGET" ] && [ "$TARGET" = "$HEAD" ] && [[ $RUNNING =~ \(([0-9a-f]{7,})\)$ ]] && [[ $HEAD == "${BASH_REMATCH[1]}"* ]] || return 1 ;;
    esac
    wanted=$("${COMPOSE[@]}" config --images 2>/dev/null) || return 1
    for name in $(project_ps --format '{{.ID}}' | xargs docker inspect -f '{{.Config.Image}}'); do
        grep -qxF -- "$name" <<< "$wanted" || return 1
    done
}

show_changes() {
    local broker
    log "Running now: ${RUNNING:-unknown version}"
    broker=$(broker_version)
    if broker_vulnerable "$broker"; then
        warn "the MQTT broker is Mosquitto ${broker}, which can be taken over from the network
       without a password (CVE-2026-110486). This update replaces it."
    fi
    log "Update to:   ${TARGET_NAME}$([ "$SOURCE" = images ] || [ -z "$TARGET" ] || printf ' (%s)' "$(git_ log -1 --format='%h, %cs' "$TARGET")")"
    [ "$SOURCE" = git ] && [ "$TARGET" != "$HEAD" ] || return 0
    log "$(git_ rev-list --count "HEAD..${TARGET}") change(s), the latest:"
    git_ log --no-merges --format='    %s' -n 12 "HEAD..${TARGET}"
    git_ diff "HEAD..${TARGET}" -- 'docker-compose*.yml' | sed -n 's/^+ *image: \(.*\)/    image \1/p' | grep -v openedge- | sort -u || true
    log "What changes for you: git diff HEAD ${TARGET:0:12} -- CHANGELOG.md (look for 'action may be needed')"
}

# ── State of before ──────────────────────────────────────────────────────────
# Written as state.new, and made the one --rollback uses only when the new version is
# about to start: a build that fails must not take away the way back from the last update.
save_state() {
    local n=0 name id
    chmod 700 "$STATE_DIR"
    cp -p "${OE_ROOT}/.env" "${STATE}.new.env"
    {
        echo "DATE=$(date '+%Y-%m-%d %H:%M')"
        echo "VERSION=${RUNNING}"
        echo "SOURCE=${SOURCE}"
        echo "COMMIT=${HEAD}"
        echo "BRANCH=${BRANCH}"
        echo "BACKUP=${BACKUP_FILE}"
        # The images the containers run, and those of the field drivers.
        {
            project_ps -a --format '{{.ID}}' | xargs docker inspect -f '{{.Config.Image}} {{.Image}}'
            docker images --no-trunc --format '{{.Repository}}:{{.Tag}} {{.ID}}' | grep -E '^industrial-driver-' || true
        } | sort -u | while read -r name id; do
            n=$((n + 1))
            docker tag "$id" "${KEEP}:${STAMP}-${n}" 2>/dev/null || continue
            echo "IMAGE=${name} ${id}"
        done
    } > "${STATE}.new"
    # Without git nothing else remembers the files that the archive replaces.
    [ -z "$CODE" ] || tar -tzf "$CODE" | while IFS= read -r name; do
        [ ! -f "${OE_ROOT}/${name}" ] || printf '%s\n' "$name"
    done | tar -C "$OE_ROOT" -czf "${STATE}.new.code.tar.gz" -T -
}
# put_code ARCHIVE: its files, over those of this folder.
put_code() { CODE=$1 with_broker_config tar -C "$OE_ROOT" --no-same-owner -xzf "$1"; }
drop_kept_images() { # those kept by this run, or with -v those of the runs before
    docker images --format '{{.Repository}}:{{.Tag}}' "$KEEP" | { grep "$@" ":${STAMP}-" || true; } |
        while read -r name; do docker rmi "$name" >/dev/null 2>&1 || true; done
}
commit_state() {
    mv "${STATE}.new" "$STATE"
    mv "${STATE}.new.env" "${STATE}.env"
    rm -f "${STATE}.code.tar.gz"
    [ -z "$CODE" ] || mv "${STATE}.new.code.tar.gz" "${STATE}.code.tar.gz"
    # The images of the version before the previous one are not needed any more.
    drop_kept_images -v
}
restore_images() { # STATE_FILE: the names point again to the images of before
    local name id
    while read -r name id; do
        [[ $name != sha256:* ]] || continue
        docker tag "$id" "$name" 2>/dev/null || warn "the previous image of ${name} is no longer here."
    done < <(sed -n 's/^IMAGE=//p' "$1")
}
undo_preparation() {
    [ -z "$HEAD" ] || [ "$(git_ rev-parse HEAD)" = "$HEAD" ] || with_broker_config move_code "$HEAD" "$BRANCH" ||
        warn "the code is at the new version: go back with git checkout ${BRANCH:-$HEAD}"
    [ ! -f "${STATE}.new.code.tar.gz" ] || put_code "${STATE}.new.code.tar.gz"
    cat "${STATE}.new.env" > "${OE_ROOT}/.env"
    restore_images "${STATE}.new"
    drop_kept_images
    rm -f "${STATE}.new" "${STATE}.new.env" "${STATE}.new.code.tar.gz"
}

# timescale_of_image IMAGE: the TimescaleDB it brings.
timescale_of_image() {
    docker run --rm --network none --entrypoint sh "$1" -c \
        "sed -n \"s/^default_version *= *'\(.*\)'/\1/p\" \"\$(pg_config --sharedir)/extension/timescaledb.control\"" 2>/dev/null
}

# move_code COMMIT BRANCH: the checkout goes there. Local changes were refused before.
# shellcheck disable=SC2329 # called through with_broker_config
move_code() {
    if [ -n "$2" ]; then
        git_ checkout --quiet "$2" && git_ reset --quiet --keep "$1"
    else
        git_ -c advice.detachedHead=false checkout --quiet --detach "$1"
    fi
}

rollback() {
    local name id commit branch pg_id installed old_version pg_name backup
    [ -f "$STATE" ] || die "there is no update to go back from."
    commit=$(state_get COMMIT) branch=$(state_get BRANCH) backup=$(state_get BACKUP)
    step "Going back to $(state_get VERSION) (as of $(state_get DATE))"

    # The new database image has already updated TimescaleDB inside the database, and
    # an older image cannot open it: then the database keeps the new image.
    pg_id=$(service_container postgres -a)
    pg_name="" installed="" old_version=""
    if [ -n "$pg_id" ]; then
        pg_name=$(docker inspect -f '{{.Config.Image}}' "$pg_id")
        while read -r name id; do
            [[ $name != *timescale* ]] || old_version=$(timescale_of_image "$id")
        done < <(sed -n 's/^IMAGE=//p' "$STATE")
        installed=$( (pg_connect && pg_sql "$PGDB" "SELECT installed_version FROM pg_available_extensions WHERE name = 'timescaledb'") 2>/dev/null) || installed=""
        # Not running: what its image brings is what it may have written.
        [ -n "$installed" ] || installed=$(timescale_of_image "$(docker inspect -f '{{.Image}}' "$pg_id")") || installed=""
    fi

    if [ "$(state_get SOURCE)" = git ] || { is_git && [ -n "$commit" ]; }; then
        with_broker_config move_code "$commit" "$branch" ||
            die "git could not go back to ${commit}. Do it by hand (git checkout ${commit}) and run --rollback again."
    elif [ -f "${STATE}.code.tar.gz" ]; then
        put_code "${STATE}.code.tar.gz" || die "the files of before could not be put back: they are in ${STATE}.code.tar.gz"
    fi
    cat "${STATE}.env" > "${OE_ROOT}/.env"
    restore_images "$STATE"
    if [ -n "$old_version" ] && [ -n "$installed" ] && [ "$installed" != "$old_version" ]; then
        log "The database stays on ${pg_name}: TimescaleDB ${installed} is in it already (it was ${old_version})."
        if grep -q TIMESCALEDB_IMAGE "${OE_ROOT}/docker-compose.yml"; then
            edit_env "TIMESCALEDB_IMAGE=|# ${PIN_NOTE}" "# ${PIN_NOTE}"$'\n'"TIMESCALEDB_IMAGE=${pg_name}"
        else # a version of before the images were configurable
            while read -r name id; do
                [[ $name != *timescale* ]] || docker tag "$(docker inspect -f '{{.Image}}' "$pg_id")" "$name"
            done < <(sed -n 's/^IMAGE=//p' "$STATE")
        fi
    fi

    COMPOSE=(docker compose)
    compose_init
    compose_add_profiles
    stop_outdated
    "${COMPOSE[@]}" up -d --remove-orphans || warn "not every service started."
    wait_ready || {
        warn "the previous version is not ready either. Look at: ${COMPOSE[*]} logs --tail 100 core-api"
        [ -z "$backup" ] || warn "if it cannot work on the database as it is now, restore the one of before the update:
       ./scripts/restore.sh ${backup} --yes"
    }
    replace_drivers
    name=$(broker_version) || name=""
    ! broker_vulnerable "$name" || warn "the MQTT broker is Mosquitto ${name} again, which can be taken over from the network
       without a password (CVE-2026-110486). It can be replaced on its own, whatever the version of
       OpenEdge: docker compose pull mosquitto && docker compose up -d mosquitto"

    if [ -n "$backup" ] && { [ "$ROLLBACK_DB" = 1 ] || { [ "$YES" = 0 ] &&
        ask "Also restore the database of before the update? What was written since then is lost."; }; }; then
        "${OE_ROOT}/scripts/restore.sh" "$backup" --yes < /dev/null || die "the database was not restored; the current one is still in use."
    elif [ -n "$backup" ]; then
        log "The database was not touched. The one of before the update is in
       ${backup}
       and is restored, losing what was written since, with: ./scripts/restore.sh ${backup} --yes"
    fi
    mv "$STATE" "${STATE}.undone"
}

# ── Start and check ──────────────────────────────────────────────────────────
compose_add_profiles() { local p; for p in "${OE_PROFILES[@]}"; do COMPOSE+=(--profile "$p"); done; }

# stop_outdated: the services whose file in this folder is newer than they are. They read
# it when they start, and `up`, which looks at what the compose files say of a container,
# would leave them running with the old one; stopped, it starts them again.
stop_outdated() {
    local service files id started
    while read -r service files; do
        id=$(service_container "$service" --filter status=running)
        [ -n "$id" ] || continue
        started=$(date -d "$(docker inspect -f '{{.State.StartedAt}}' "$id")" +%s) || continue
        # shellcheck disable=SC2086 # several files
        [ -n "$(cd "$OE_ROOT" && find $files -newerct "@${started}" 2>/dev/null | head -n 1)" ] || continue
        log "${service} starts again, to read its new configuration."
        docker stop "$id" >/dev/null || true
    done <<'EOT'
postgres postgres/postgresql.conf
mosquitto mosquitto/config/mosquitto.conf mosquitto/docker-entrypoint.sh
caddy caddy/Caddyfile.onprem
EOT
}

wait_ready() { # core-api answers /ready within TIMEOUT, or stops trying to start
    local deadline=$((SECONDS + TIMEOUT)) core="" told=0
    while [ $SECONDS -lt $deadline ]; do
        core=$(service_container core-api -a)
        if [ -n "$core" ]; then
            if core_ready "$core"; then return 0; fi
            if [ "$(docker inspect -f '{{.RestartCount}}' "$core")" -ge 3 ]; then
                warn "core-api keeps stopping:"
                docker logs --tail 15 "$core" 2>&1 | sed 's/^/    /' >&2
                return 1
            fi
        fi
        [ $((SECONDS - deadline + TIMEOUT)) -lt 60 ] || [ $told = 1 ] || { log "Still starting: the migrations of a large database take a few minutes."; told=1; }
        sleep 3
    done
    warn "core-api was not ready within ${TIMEOUT} seconds."
    [ -z "$core" ] || docker logs --tail 15 "$core" 2>&1 | sed 's/^/    /' >&2
    return 1
}

# all_up SERVICE...: each is running, and stays so.
all_up() {
    local s id bad i known
    known=$("${COMPOSE[@]}" config --services)
    for ((i = 0; i < 12; i++)); do
        bad=""
        for s in "$@"; do
            grep -qx -- "$s" <<< "$known" || continue # not in the new version any more
            id=$(service_container "$s" -a)
            [ -n "$id" ] && [ "$(docker inspect -f '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' "$id" | grep -cE '^running (healthy)?$')" = 1 ] || bad="$bad $s"
        done
        [ -n "$bad" ] || return 0
        sleep 10
    done
    warn "not running, or not healthy:${bad}"
    return 1
}

# replace_drivers: driver-manager keeps the field drivers that run, also when their
# image has been rebuilt. It starts again, on the new image, the ones removed here.
replace_drivers() {
    local id image old=()
    while read -r id image; do
        [ "$(docker inspect -f '{{.Image}}' "$id")" = "$(docker image inspect -f '{{.Id}}' "$image" 2>/dev/null)" ] || old+=("$id")
    done < <(field_drivers)
    if [ ${#old[@]} -gt 0 ]; then
        log "Replacing ${#old[@]} field driver(s)..."
        docker rm -f "${old[@]}" >/dev/null
    fi
}

recent_values() { # how many values arrived after that moment
    pg_sql "$PGDB" "SELECT count(*) FROM (SELECT 1 FROM tag_history WHERE time > '$1' AND time <= now() LIMIT 1000) v" 2>/dev/null || echo 0
}
wait_values() {
    local since i
    since=$(pg_sql "$PGDB" 'SELECT now()')
    for ((i = 0; i < 60; i++)); do
        [ "$(recent_values "$since")" = 0 ] || return 0
        sleep 5
    done
    warn "values were reaching the history before the update, and none has in the last 5 minutes."
    return 1
}

update_timescale() { # core-api does it at start; this is for a core-api that could not
    local v
    v=$(pg_sql "$PGDB" "SELECT installed_version || ' ' || default_version FROM pg_available_extensions WHERE name = 'timescaledb'") || return 0
    [ "${v% *}" != "${v#* }" ] || return 0
    if pg_sql "$PGDB" 'ALTER EXTENSION timescaledb UPDATE' >/dev/null 2>&1; then log "TimescaleDB updated: ${v% *} -> ${v#* }."
    else warn "TimescaleDB is still at ${v% *} inside the database (the image has ${v#* })."; fi
}

start_and_check() {
    local rc=0
    stop_outdated
    "${COMPOSE[@]}" up -d --remove-orphans || rc=$?
    # A long migration makes core-api look unhealthy, and compose gives up on what
    # depends on it: wait for core-api first, then ask again.
    wait_ready || return 1
    [ $rc = 0 ] || "${COMPOSE[@]}" up -d --remove-orphans || return 1
    all_up "${SERVICES[@]}" || return 1
    log "core-api is ready and every service is up."
    bash "${OE_ROOT}/monitoring/reload.sh" || true
    replace_drivers
    (pg_connect) || return 1
    pg_connect
    if [ "$STANDBY" = 1 ]; then log "This server is the standby of a pair: it writes no history."
    elif [ "$FLOWING" = 0 ]; then log "No values were arriving before the update: writing to the history could not be checked."
    else
        log "Waiting for new values in the history..."
        wait_values || return 1
        log "New values are reaching the history."
    fi
}

# get_code / build: nothing here touches what is running.
get_code() {
    local key line
    if [ "$SOURCE" = images ]; then
        edit_env OPENEDGE_IMAGE_TAG= "OPENEDGE_IMAGE_TAG=${TARGET}"
        # The compose files belong to the version too.
        if [ -n "$CODE" ]; then put_code "$CODE" || return 1
        elif is_git && [ "$FETCH" = 1 ]; then
            with_broker_config move_code "refs/tags/v${TARGET}" "" || return 1
        elif [ "$FETCH" = 1 ]; then
            warn "this folder is not a git checkout: its compose files stay as they are. Copy those of
       release ${TARGET} here if its notes say they changed."
        fi
    elif [ "$SOURCE" = git ] && [ "$TARGET" != "$HEAD" ]; then
        if [ -n "$BRANCH" ] && [ -z "$TO" ]; then with_broker_config git_ merge --quiet --ff-only "$TARGET" || return 1
        else with_broker_config move_code "$TARGET" "" || return 1; fi
    fi
    # Settings a new version needs, with generated secrets.
    if [ -f "${OE_ROOT}/scripts/setup-env.sh" ]; then bash "${OE_ROOT}/scripts/setup-env.sh" || return 1
    elif command -v make >/dev/null 2>&1; then make -s -C "$OE_ROOT" setup-env || return 1; fi # an older version (--to)
    # It also replaces the example passwords, but here they are already those of the
    # database and of the broker: a new one in .env alone would lock everybody out.
    for key in POSTGRES_PASSWORD MQTT_ADMIN_PASSWORD GRAFANA_ADMIN_PASSWORD OPENEDGE_INITIAL_ADMIN_PASSWORD; do
        line=$(grep "^${key}=." "${STATE}.new.env" | tail -n 1) || line=""
        if [ -n "$line" ] && ! grep -qxF -- "$line" "${OE_ROOT}/.env"; then
            edit_env "${key}=" "$line"
            warn "${key} is still the example value that anybody can read in the source code: change it (docs/deploy/ONPREM_OPERATOR_GUIDE.md)."
        fi
    done
    if grep -q "^# ${PIN_NOTE}" "${OE_ROOT}/.env"; then edit_env "TIMESCALEDB_IMAGE=|# ${PIN_NOTE}"; fi
    "${COMPOSE[@]}" config -q
}
build() {
    local args=() image=""
    if [ "$SOURCE" = images ]; then
        [ "$FETCH" = 0 ] || "${COMPOSE[@]}" pull || return 1
        if command -v cosign >/dev/null 2>&1 && [ "$FETCH" = 1 ]; then
            for image in $("${COMPOSE[@]}" config --images | grep '^ghcr.io/inferis995/openedge-' | sort -u); do
                cosign verify "$image" --certificate-oidc-issuer https://token.actions.githubusercontent.com \
                    --certificate-identity-regexp '^https://github.com/inferis995/openedge/\.github/workflows/build\.yml@refs/tags/v' >/dev/null 2>&1 ||
                    { warn "the signature of ${image} is not valid."; return 1; }
            done
            [ -z "$image" ] || log "Signatures verified."
        fi
        return 0
    fi
    if is_git; then
        args+=(--build-arg "COMMIT=$(git_ rev-parse --short=12 HEAD)" --build-arg "BUILD_DATE=$(git_ log -1 --format=%cI)")
        # Only for a release: it also decides which images the edge boxes download.
        image=$(git_ tag --points-at HEAD | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' | sort -V | tail -n 1) || image=""
        [ -z "$image" ] || args+=(--build-arg "VERSION=${image#v}")
    fi
    "${COMPOSE[@]}" pull --ignore-buildable ||
        warn "the third-party images could not be downloaded: those on this server are used."
    "${COMPOSE[@]}" --profile drivers build "${args[@]}"
}

main() {
    parse_args "$@"
    cd "$OE_ROOT"
    require_docker
    mkdir -p "$STATE_DIR"
    if command -v flock >/dev/null 2>&1; then
        exec 9> "${STATE_DIR}/lock"
        flock -n 9 || die "another update is running."
    fi

    # Nothing below may end without a word on what is running now.
    trap '[ $? = 0 ] || [ -n "${OE_DIED:-}" ] || warn "stopped by an unexpected error. See what is running with docker compose ps; to go back: ./scripts/update-onprem.sh --rollback"' EXIT

    local core answer="" free
    core=$(service_container core-api -a)
    [ -n "$core" ] || die "there is no OpenEdge started from ${OE_ROOT}. Start it (make start, make vps-up), then update."
    [ -f .env ] || die "there is no .env in ${OE_ROOT}."
    [[ $(docker inspect -f '{{index .Config.Labels "com.docker.compose.project.config_files"}}' "$core") != *coolify* ]] ||
        die "this server is managed by Coolify: press Redeploy there."
    compose_init
    compose_profiles
    CORE_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$core")
    RUNNING=$(core_version "$core") || RUNNING=""
    HEAD="" BRANCH="" BACKUP_FILE=""
    if is_git; then
        HEAD=$(git_ rev-parse HEAD)
        BRANCH=$(git_ symbolic-ref --quiet --short HEAD) || BRANCH=""
    fi
    SOURCE=files
    if [[ $CORE_IMAGE == */* ]]; then SOURCE=images; elif [ -n "$HEAD" ]; then SOURCE=git; fi

    [ -z "$CODE" ] || { [ "$SOURCE" = images ] && [ -z "$HEAD" ]; } ||
        die "this installation was not made with a package, but from a git checkout or by building here.
       Its images are loaded; to use them, see docker-compose.ghcr.yml."

    if [ "$MODE" = rollback ]; then
        [ -f "$STATE" ] || die "there is no update to go back from."
        [ "$YES" = 1 ] || ask "Go back to $(state_get VERSION), the version of before the update of $(state_get DATE)?" || die "nothing was done (--yes to do it without asking)."
        rollback
        log "Done: $(core_version "$(service_container core-api)")"
        return 0
    fi

    if [ -n "$HEAD" ]; then
        answer=$(git_ status --porcelain --untracked-files=no) || die "git status failed in ${OE_ROOT}."
        [ -z "$answer" ] || die "files of this installation were changed by hand, and an update would overwrite them:
${answer}
       Settings belong in .env and docker-compose.override.yml, which updates never touch.
       To keep the changes aside: git stash        To see them: git diff"
    fi
    find_target
    if up_to_date; then
        log "Already up to date: ${RUNNING}."
        return 0
    fi
    show_changes
    if [ "$CHECK" = 1 ]; then
        log "Nothing was changed. To update: make update"
        return 0
    fi

    pg_connect
    STANDBY=0 FLOWING=0
    [ "$(pg_sql postgres 'SELECT pg_is_in_recovery()')" = f ] || STANDBY=1
    [ "$STANDBY" = 1 ] || [ "$(recent_values "$(pg_sql "$PGDB" "SELECT now() - interval '5 minutes'")")" = 0 ] || FLOWING=1
    mapfile -t SERVICES < <(project_ps --filter status=running --format '{{.Label "com.docker.compose.service"}}' | sort -u)
    # One that is not well today (the forecaster without its model) says nothing about the
    # new version: the update does not wait for it.
    ILL=$(project_ps --filter health=unhealthy --format '{{.Label "com.docker.compose.service"}}' | sort -u)
    if [ -n "$ILL" ]; then
        warn "already not healthy before the update: $(tr '\n' ' ' <<< "$ILL")"
        mapfile -t SERVICES < <(printf '%s\n' "${SERVICES[@]}" | grep -vxF -- "$ILL")
    fi

    free=$(free_bytes "$(docker info -f '{{.DockerRootDir}}' 2>/dev/null)" 2>/dev/null) || free=""
    if [ -z "$CODE" ] && [ -n "$free" ] && [ "$free" -lt $((6 * 1024 * 1024 * 1024)) ] && [ "${UPDATE_SKIP_SPACE_CHECK:-0}" != 1 ]; then
        die "only $(human "$free") free on Docker's disk: the new images need about 6 GB.
       Free some (docker image prune, docker builder prune), or go on with UPDATE_SKIP_SPACE_CHECK=1"
    fi
    [ "$YES" = 1 ] || ask "Update now? The web UI and the data collection stop for a minute or two." ||
        die "nothing was done (--yes to update without asking)."

    # The database is restarted, and for longer than keepalived waits.
    if [ "$STANDBY" = 0 ] && [ "$(docker exec "$(service_container core-api)" printenv OPENEDGE_HA_MODE 2>/dev/null)" = replica ] && [ "$PAUSED" = 0 ]; then
        warn "this is the active server of a pair. While it restarts, the standby would take over and
       this server would have to be rebuilt. On the standby: sudo systemctl stop keepalived
       and when this has finished: sudo systemctl start keepalived"
        ask "Is keepalived stopped on the standby?" || die "nothing was done (--standby-paused once it is stopped)."
    fi

    if [ "$BACKUP" = 0 ]; then warn "no backup taken (--no-backup)."
    elif [ "$STANDBY" = 1 ]; then log "No backup: this is the standby, the database is backed up on the active server."
    else
        step "1/4 Backup"
        "${OE_ROOT}/scripts/backup.sh" --no-rotate --path-file "${STATE_DIR}/backup" ||
            die "the backup failed, so nothing was updated. Fix it first (or --no-backup, at your own risk)."
        BACKUP_FILE=$(cat "${STATE_DIR}/backup")
    fi
    save_state

    step "2/4 Download and build, with the current version still running"
    if ! get_code || ! build; then
        undo_preparation
        die "the new version could not be prepared (see above). Nothing was restarted: ${RUNNING} is still running."
    fi

    commit_state

    step "3/4 Restart on the new version"
    if ! start_and_check; then
        warn "the update did not work."
        "${COMPOSE[@]}" logs --no-color --tail 300 > "${STATE_DIR}/failed-$(date +%Y%m%d_%H%M%S).log" 2>&1 || true
        rollback
        die "NOT UPDATED: ${RUNNING} is running again. The logs of the failed version are in ${STATE_DIR}."
    fi

    step "4/4 Done"
    [ "$STANDBY" = 1 ] || update_timescale
    answer=$(broker_version)
    ! broker_vulnerable "$answer" || warn "the MQTT broker is still Mosquitto ${answer} (CVE-2026-110486): remove MOSQUITTO_IMAGE from .env and run: docker compose up -d mosquitto"
    log "OpenEdge is now $(core_version "$(service_container core-api)") (before: ${RUNNING:-unknown})."
    [ -z "$BACKUP_FILE" ] || log "Backup of before: ${BACKUP_FILE}"
    log "If something is not right: ./scripts/update-onprem.sh --rollback"
}

# The update replaces this file while it runs: in braces, bash reads it to the end first.
{
    main "$@"
    exit 0
}
