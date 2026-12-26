package middleware

import (
	"net"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// loopback is always a trusted hop: a proxy, or a developer's Vite server, on
// the same machine.
var loopback = []string{"127.0.0.1", "::1"}

// TrustedProxies is whose X-Forwarded-For is believed: the list in
// TRUSTED_PROXIES (comma separated IPs or CIDRs) or, without one, loopback and
// the container's own networks, where the stack's proxies are (web-ui's
// nginx, Traefik, Caddy: whichever talks to core-api shares a network with it).
//
// It was every address in 10.0.0.0/8 and 172.16.0.0/12, which is also where
// many plants' LANs are: a PC there was taken for a proxy, and the address it
// wrote in the header for its own.
func TrustedProxies() []string {
	var out []string
	for _, p := range strings.Split(os.Getenv("TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) > 0 {
		return out
	}
	out = append(out, loopback...)
	if inContainer() {
		out = append(out, ownNetworks()...)
	}
	return out
}

// inContainer reports whether this process runs in a container. Outside one,
// its networks are the machine's: the LAN, not the proxies.
func inContainer() bool {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return false
}

// ownNetworks are the networks of the machine's interfaces, loopback and
// link-local left out.
func ownNetworks() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, (&net.IPNet{IP: n.IP.Mask(n.Mask), Mask: n.Mask}).String())
	}
	return out
}

// ConfigureTrustedProxies makes c.ClientIP() read X-Forwarded-For only when
// the request comes from one of the given proxies. Gin trusts every proxy by
// default, so a client could set the header itself and get a new IP — and a
// fresh login rate limit — on every request.
func ConfigureTrustedProxies(r *gin.Engine, proxies []string) error {
	return r.SetTrustedProxies(proxies)
}
