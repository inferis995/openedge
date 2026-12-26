#!/bin/sh
# The parts of nginx.conf that depend on the installation. The nginx image runs
# this before starting, at every start: the networks are known only then.
#
# TRUSTED_PROXIES: whose X-Forwarded-For nginx believes ("real_ip_recursive"),
# besides the proxies that share a docker network with this container (Traefik,
# Caddy). Comma separated IPs or CIDRs: a company reverse proxy on another
# machine. Everyone else is a client, and its address is the one it connects
# from.
#
# FRAME_ANCESTORS: which other sites may show OpenEdge inside a page of theirs.
# Comma separated origins, e.g. https://intranet.example.com. Empty: none.
set -euf

out="${OPENEDGE_NGINX_DIR:-/etc/nginx/openedge.d}/settings.conf"

# An IPv4 or IPv6 address or network: this ends up in nginx's configuration,
# and nginx does not start on an address that is not one.
is_net() {
    echo "$1" | awk '
        function no() { bad = 1; exit }
        {
            n = split($0, p, "/")
            if (n > 2 || (n == 2 && p[2] !~ /^[0-9]+$/)) no()
            if (p[1] ~ /:/) {
                if (n == 2 && p[2] + 0 > 128) no()
                if (p[1] !~ /^[0-9a-fA-F:]+$/ || p[1] ~ /:::/ || gsub(/::/, "::", p[1]) > 1) no()
                short = p[1] ~ /::/
                g = split(p[1], q, ":")
                if (g > 8 || (!short && g != 8)) no()
                for (i = 1; i <= g; i++) if (length(q[i]) > 4 || (q[i] == "" && !short)) no()
            } else {
                if (n == 2 && p[2] + 0 > 32) no()
                if (split(p[1], q, ".") != 4) no()
                for (i = 1; i <= 4; i++) if (q[i] !~ /^[0-9]+$/ || q[i] + 0 > 255) no()
            }
        }
        END { exit bad }'
}

trust() {
    if is_net "$1"; then echo "set_real_ip_from $1;"; else echo "TRUSTED_PROXIES: ignoring '$1'" >&2; fi
}

ancestors="'self'"
for origin in $(echo "${FRAME_ANCESTORS:-}" | tr ',' ' '); do
    case "$origin" in
        *[!a-zA-Z0-9.:/_*-]*) echo "FRAME_ANCESTORS: ignoring '$origin'" >&2 ;;
        http://?* | https://?*) ancestors="$ancestors $origin" ;;
        *) echo "FRAME_ANCESTORS: ignoring '$origin' (write https://host)" >&2 ;;
    esac
done

{
    echo "# Written at start by $(basename "$0")."
    # On-link networks: "172.18.0.0/16 dev eth0 scope link  src 172.18.0.5".
    { ip -4 route show; ip -6 route show; } 2>/dev/null |
        awk '$1 ~ /\// && $0 !~ / via / && $1 !~ /^fe80:/ && $1 !~ /^ff00:/ { print $1 }' | sort -u |
        while read -r net; do trust "$net"; done
    echo "${TRUSTED_PROXIES:-}" | tr ', ' '\n\n' | while read -r net; do
        [ -z "$net" ] || trust "$net"
    done
    echo "set \$openedge_frame_ancestors \"$ancestors\";"
} > "$out.tmp"
mv "$out.tmp" "$out"
