# shellcheck shell=bash
# Shared by the operator scripts in scripts/. Sourced, never run.
#
# Needs bash, docker and the usual coreutils/awk/gzip. Everything that talks to
# the database runs inside the PostgreSQL container, so nothing else has to be
# installed on the server and core-api does not have to be up.

OE_ROOT="${OE_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
OE_TAG="${OE_TAG:-OPENEDGE}"

# Git Bash on Windows rewrites arguments that look like paths ("/backups") before
# docker sees them. With that off, git and docker have to be given C:/OpenEdge, which
# bash takes too, not /c/OpenEdge.
export MSYS_NO_PATHCONV=1
if command -v cygpath >/dev/null 2>&1; then OE_ROOT=$(cygpath -m "$OE_ROOT"); fi

log()  { printf '[%s] %s\n' "$OE_TAG" "$*"; }
warn() { printf '[%s] WARNING: %s\n' "$OE_TAG" "$*" >&2; }
# shellcheck disable=SC2034 # OE_DIED: read by the EXIT trap of update-onprem.sh
die()  { printf '[%s] ERROR: %s\n' "$OE_TAG" "$*" >&2; OE_DIED=1; exit 1; }

# usage: the comment at the top of the script is its help.
usage() { awk 'NR > 1 { if (!/^#/) exit; sub(/^# ?/, ""); print }' "$0"; }

# env_get KEY [default]: the environment first, then .env, then the default.
# .env is read, not executed: a value with a space or a $ must not stop a backup.
env_get() {
    local key=$1 line="" value
    if [ -n "${!key:-}" ]; then printf '%s' "${!key}"; return 0; fi
    if [ -f "${OE_ROOT}/.env" ]; then
        line=$(grep -E "^[[:space:]]*(export[[:space:]]+)?${key}=" "${OE_ROOT}/.env" | tail -n 1 | tr -d '\r') || line=""
    fi
    value=${line#*=}
    case $value in
        \"*) value=${value#\"}; value=${value%%\"*} ;;
        \'*) value=${value#\'}; value=${value%%\'*} ;;
        *)   value=${value%%[[:space:]]#*}
             value=${value%"${value##*[![:space:]]}"} ;;
    esac
    printf '%s' "${value:-${2:-}}"
}

require_docker() {
    command -v docker >/dev/null 2>&1 || die "docker is not installed or not in PATH."
    docker info >/dev/null 2>&1 || die "docker does not answer. Is it running, and may this user use it (sudo, or the docker group)?"
}

# service_container SERVICE [docker ps options]: the id of the container of a
# compose service of THIS installation. The compose labels are the reliable
# way; the fixed names of docker-compose.yml are the fallback.
service_container() {
    local service=$1 id=""
    shift
    id=$(docker ps -q --no-trunc "$@" \
        --filter "label=com.docker.compose.project.working_dir=${OE_ROOT}" \
        --filter "label=com.docker.compose.service=${service}" \
        --filter "label=com.docker.compose.oneoff=False" | head -n 1)
    # Anchored: a plain name filter is a substring match, and "openedge-postgres"
    # also matches openedge-postgres-exporter.
    [ -n "$id" ] || id=$(docker ps -q --no-trunc "$@" --filter "name=^/?openedge-${service}$" | head -n 1)
    printf '%s' "$id"
}

# pg_connect: sets PG (container id), PGUSER and PGDB, or stops with the reason.
pg_connect() {
    local name
    name=$(env_get POSTGRES_CONTAINER)
    if [ -n "$name" ]; then
        PG=$(docker ps -q --no-trunc --filter "name=^/?${name}$" --filter status=running | head -n 1)
        [ -n "$PG" ] || die "no running container named '${name}' (POSTGRES_CONTAINER)."
    else
        PG=$(service_container postgres --filter status=running)
        [ -n "$PG" ] || die "the PostgreSQL container is not running. Start it with: docker compose up -d postgres
       (if your deployment gives it another name, set POSTGRES_CONTAINER)"
    fi
    # What the container was created with is what the database has.
    PGUSER=$(docker exec "$PG" printenv POSTGRES_USER 2>/dev/null | tr -d '\r') || PGUSER=""
    PGDB=$(docker exec "$PG" printenv POSTGRES_DB 2>/dev/null | tr -d '\r') || PGDB=""
    [ -n "$PGUSER" ] || PGUSER=$(env_get POSTGRES_USER industrial_user)
    [ -n "$PGDB" ] || PGDB=$(env_get POSTGRES_DB industrial_edge)
    docker exec "$PG" pg_isready -q -U "$PGUSER" -d postgres ||
        die "PostgreSQL is running but does not accept connections yet. Look at: docker logs --tail 50 ${PG:0:12}"
}

# pg_sql DATABASE SQL: runs one statement in its own connection, prints bare values.
pg_sql() {
    docker exec "$PG" psql -X -q -A -t -v ON_ERROR_STOP=1 -U "$PGUSER" -d "$1" -c "$2"
}

# pg_lock: takes the lock under which core-api makes and restores backups
# (internal/backup), so that neither works on what the other is doing. A session of its
# own holds it: its input is descriptor 9 of this script, and it ends with the script,
# however that ends. Returns 1 when somebody else has it.
pg_lock() {
    local answer got="" i
    answer=$(mktemp)
    exec 9> >(docker exec -i "$PG" psql -X -q -A -t -U "$PGUSER" -d postgres > "$answer" 2>&1)
    # 57611: internal/cluster, the class of the jobs one server does for all.
    printf "SELECT pg_try_advisory_lock(57611, hashtext('backup:%s'));\n" "$PGDB" >&9
    for ((i = 0; i < 100; i++)); do
        got=$(tr -d '\r' < "$answer")
        [ -z "$got" ] || break
        sleep 0.1
    done
    rm -f "$answer"
    case $got in
        t) return 0 ;;
        f) return 1 ;;
        *) die "PostgreSQL does not say whether a backup is being made: ${got:-no answer}" ;;
    esac
}

pg_db_exists() { [ "$(pg_sql postgres "SELECT 1 FROM pg_database WHERE datname = '$1'")" = 1 ]; }

human() {
    awk -v b="$1" 'BEGIN { split("B kB MB GB TB", u, " "); i = 1
        while (b >= 1024 && i < 5) { b /= 1024; i++ }
        printf(i == 1 ? "%d %s" : "%.1f %s", b, u[i]) }'
}

free_bytes()    { df -Pk "$1" | awk 'NR == 2 { printf "%.0f", $4 * 1024 }'; }
pg_free_bytes() { docker exec "$PG" sh -c 'df -Pk "${PGDATA:-/var/lib/postgresql/data}"' | awk 'NR == 2 { printf "%.0f", $4 * 1024 }'; }
file_bytes()    { wc -c < "$1" | tr -d ' '; }

sha256_line() { # FILE: "<sum>  <basename>", the format sha256sum -c reads
    local dir base
    dir=$(dirname "$1"); base=$(basename "$1")
    if command -v sha256sum >/dev/null 2>&1; then (cd "$dir" && sha256sum "$base")
    else (cd "$dir" && shasum -a 256 "$base"); fi
}

# sha256_check FILE: against FILE.sha256. 0 = matches, 1 = does not, 2 = no sidecar.
sha256_check() {
    [ -f "$1.sha256" ] || return 2
    [ "$(sha256_line "$1" | awk '{ print $1 }')" = "$(awk 'NR == 1 { print $1 }' "$1.sha256")" ]
}

# ── age ──────────────────────────────────────────────────────────────────────
# The program on the server when there is one, otherwise the copy in the core-api
# image.
AGE_MODE=""
age_find() {
    local image
    [ -z "$AGE_MODE" ] || return 0
    if command -v age >/dev/null 2>&1; then AGE_MODE=host; return 0; fi
    image=$(docker inspect -f '{{.Image}}' "$(service_container core-api -a)" 2>/dev/null) || image=""
    [ -n "$image" ] || image="openedge-core-api:latest"
    if docker run --rm --network none --entrypoint age "$image" --version >/dev/null 2>&1; then
        AGE_MODE=$image
        return 0
    fi
    return 1
}
age_require() { # REASON
    age_find || die "$1, but 'age' was found neither on this server nor in the core-api image.
       Install it (Debian/Ubuntu: apt-get install age; RHEL: dnf install age; or
       https://github.com/FiloSottile/age/releases), then run this command again."
}

age_encrypt() { # RECIPIENT: stdin -> stdout
    if [ "$AGE_MODE" = host ]; then age -r "$1"
    else docker run --rm -i --network none --entrypoint age "$AGE_MODE" -r "$1"; fi
}
age_decrypt() { # IDENTITY_FILE INPUT_FILE: -> stdout
    if [ "$AGE_MODE" = host ]; then age -d -i "$1" "$2"
    else docker run --rm -i --network none --user 0 -v "$(abspath "$1"):/identity:ro" --entrypoint age "$AGE_MODE" -d -i /identity < "$2"; fi
}

abspath() { printf '%s/%s' "$(cd "$(dirname "$1")" && pwd)" "$(basename "$1")"; }

# ── compose ──────────────────────────────────────────────────────────────────
# compose_init: sets COMPOSE to the docker compose command this installation was
# started with (its files and project name, read from the running containers), so
# a VPS, an HA pair or a serial overlay is not brought back up as something else.
compose_init() {
    local id files f chosen only_default=1
    COMPOSE=(docker compose)
    OE_PROJECT="" OE_FILES="" # OE_FILES: the compose files, when not the default ones
    docker compose version >/dev/null 2>&1 ||
        die "the 'docker compose' v2 plugin is missing: https://docs.docker.com/compose/install/linux/"
    id=$(service_container core-api -a)
    [ -n "$id" ] || id=$(service_container postgres -a)
    [ -n "$id" ] || return 0
    OE_PROJECT=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$id")
    # COMPOSE_FILE says it, in the environment or in .env, and compose reads both.
    chosen=$(env_get COMPOSE_FILE)
    if [ -n "$chosen" ]; then
        COMPOSE=(docker compose --project-directory "$OE_ROOT" -p "$OE_PROJECT")
        [ "$chosen" = docker-compose.yml ] || OE_FILES=${chosen//:/,}
        return 0
    fi
    files=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project.config_files"}}' "$id")
    COMPOSE=(docker compose --project-directory "$OE_ROOT" -p "$OE_PROJECT")
    local -a list=() args=()
    IFS=',' read -r -a list <<< "$files"
    for f in "${list[@]}"; do
        case $(basename "$f") in
            docker-compose.yml | docker-compose.override.yml) ;;
            *) only_default=0 ;;
        esac
        if [ -f "$f" ]; then args+=(-f "$f"); else warn "compose file $f, used at the last start, does not exist any more: ignored."; fi
    done
    # The default files alone: let compose find them, so an override file added
    # since the last start counts.
    # shellcheck disable=SC2034 # OE_FILES: read by backup-full.sh
    [ "$only_default" = 1 ] || { COMPOSE+=("${args[@]}"); OE_FILES=${files//${OE_ROOT}\//}; }
}

# project_ps [docker ps options]: the containers compose made for this installation.
project_ps() { docker ps --filter "label=com.docker.compose.project=${OE_PROJECT}" --filter label=com.docker.compose.oneoff=False "$@"; }

# compose_profiles: adds to COMPOSE the profiles that have a running service.
compose_profiles() {
    local p s running base
    running=$(project_ps --format '{{.Label "com.docker.compose.service"}}' | sort -u)
    base=$("${COMPOSE[@]}" config --services 2>/dev/null) || return 0
    OE_PROFILES=()
    for p in $("${COMPOSE[@]}" config --profiles 2>/dev/null); do
        # driver-manager starts the drivers, compose only builds them.
        [ "$p" != drivers ] || continue
        for s in $("${COMPOSE[@]}" --profile "$p" config --services 2>/dev/null); do
            if ! grep -qx "$s" <<< "$base" && grep -qx "$s" <<< "$running"; then
                OE_PROFILES+=("$p")
                break
            fi
        done
    done
    for p in "${OE_PROFILES[@]}"; do COMPOSE+=(--profile "$p"); done
}

# core_ready CONTAINER: 0 when core-api answers /ready. Asked inside the container:
# on a VPS the port is not published on the host.
core_ready() {
    local port answer
    port=$(docker exec "$1" printenv PORT 2>/dev/null) || port=8081
    answer=$(docker exec "$1" wget -q -T 10 -O /dev/null "http://127.0.0.1:${port}/ready" 2>&1) && return 0
    # An OpenEdge from before /ready existed.
    [[ $answer == *" 404 "* ]] && docker exec "$1" wget -q -T 10 -O /dev/null "http://127.0.0.1:${port}/health" >/dev/null 2>&1
}

# volume_name KEY: the Docker volume behind a volume of the compose files, if it exists.
volume_name() {
    docker volume ls -q --filter "label=com.docker.compose.project=${OE_PROJECT}" --filter "label=com.docker.compose.volume=$1" | head -n 1
}

# as_root [docker run options] -- COMMAND...: runs COMMAND as root in a throwaway
# container of the database image, for files that belong to a container's user.
as_root() {
    local opts=()
    while [ "$1" != -- ]; do opts+=("$1"); shift; done
    shift
    docker run --rm -i --network none --user 0 "${opts[@]}" --entrypoint "$1" "$HELPER_IMAGE" "${@:2}"
}

# field_drivers: "id image" of the running driver containers of this installation (on
# its network, or on the host's). driver-manager starts them, not compose.
field_drivers() {
    local core id networks name image mode
    core=$(service_container core-api -a)
    [ -n "$core" ] || return 0
    networks=" $(docker inspect -f '{{range $name, $n := .NetworkSettings.Networks}}{{$name}} {{$n.NetworkID}} {{end}}' "$core")host "
    docker ps --no-trunc --filter name=driver- --format '{{.ID}} {{.Names}}' | while read -r id name; do
        [[ $name =~ ^driver-[a-z0-9]+-[0-9]+$ ]] || continue
        read -r image mode <<< "$(docker inspect -f '{{.Config.Image}} {{.HostConfig.NetworkMode}}' "$id")"
        [[ $image =~ (industrial-|openedge-)driver- && $networks == *" ${mode} "* ]] && echo "$id $image"
    done
    return 0
}
