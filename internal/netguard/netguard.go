// Package netguard is the policy of every outbound HTTP request whose
// address an organization (or an administrator) configures: the ERP and SAP
// connectors, the bookings pull, the webhooks, the Slack and Teams
// notifications, the InfluxDB export. Without it such a URL can make the
// server call itself (loopback), the cloud's metadata service
// (169.254.169.254) or, on a shared server, the LAN behind it: server-side
// request forgery.
//
// The policy (docs/modules/MES.md "Outbound connections"):
//
//   - always refused: loopback, link-local (169.254.0.0/16, fe80::/10, which
//     holds the cloud metadata service), the metadata addresses that are
//     not link-local (fd00:ec2::254, 100.100.100.200), multicast,
//     unspecified and 0.0.0.0/8;
//   - private networks (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7)
//     refused when the global setting outbound_block_private is true; by
//     default it follows OPENEDGE_OUTBOUND_BLOCK_PRIVATE (false: an on-prem
//     server talks to the ERP on its own LAN; the SaaS compose files set it
//     true);
//   - OPENEDGE_OUTBOUND_ALLOW (the server operator's, never an
//     organization's): comma-separated CIDRs or ip:port pairs allowed
//     anyway — a sidecar on the same host, a test sink. The metadata
//     addresses cannot be allowed.
//
// The check runs when the connection is dialed, on every address the name
// resolves to (all of them must pass, then only those are dialed): a name
// that answered a public address when the URL was saved and a private one
// now (DNS rebinding) is refused, and so is a redirect to a refused address,
// since every hop is dialed through the same check.
//
// Proxies: HTTP_PROXY, HTTPS_PROXY and NO_PROXY (and their lower-case
// forms) are followed, as by http.ProxyFromEnvironment. Through a proxy the
// server does not dial the destination, the proxy does: so the destination
// is checked before the request is handed to the proxy (its name resolved
// here, every address checked; a name that does not resolve here cannot be
// checked and is refused). The proxy itself is the operator's, set in the
// server's environment like OPENEDGE_OUTBOUND_ALLOW, not an organization's:
// it may be on loopback or on the LAN, and is refused only when it is on a
// private network while outbound_block_private is on (a SaaS server whose
// proxy sits on a private address lists it in OPENEDGE_OUTBOUND_ALLOW), or
// on a metadata address. The check of a name made here and the proxy's own
// lookup are two lookups: a name that rebinds between the two is the
// proxy's to stop.
package netguard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// ErrBlocked is an address the policy refuses.
var ErrBlocked = errors.New("outbound address not allowed")

// BlockedError says which address was refused and why.
type BlockedError struct {
	Host   string
	IP     net.IP
	Reason string
}

func (e *BlockedError) Error() string {
	if e.Host != "" && e.IP != nil && e.Host != e.IP.String() {
		return fmt.Sprintf("outbound connection refused: %s (%s) is %s", e.Host, e.IP, e.Reason)
	}
	if e.IP != nil {
		return fmt.Sprintf("outbound connection refused: %s is %s", e.IP, e.Reason)
	}
	return fmt.Sprintf("outbound connection refused: %s: %s", e.Host, e.Reason)
}

// Is makes errors.Is(err, ErrBlocked) true.
func (e *BlockedError) Is(target error) bool { return target == ErrBlocked }

// IsBlocked reports whether err (or what it wraps) is a refusal.
func IsBlocked(err error) bool { return errors.Is(err, ErrBlocked) }

// SettingKey is the global setting that refuses private networks.
const SettingKey = "outbound_block_private"

var blockPrivate atomic.Bool

func init() { blockPrivate.Store(envBool("OPENEDGE_OUTBOUND_BLOCK_PRIVATE")) }

func envBool(k string) bool {
	v, _ := strconv.ParseBool(strings.TrimSpace(os.Getenv(k)))
	return v
}

// SetBlockPrivate sets whether private networks are refused (the global
// setting, when an administrator changes it).
func SetBlockPrivate(v bool) { blockPrivate.Store(v) }

// BlockPrivate says whether private networks are refused now.
func BlockPrivate() bool { return blockPrivate.Load() }

// Load reads the global setting; without it the environment's default
// stays.
func Load(ctx context.Context, db *sql.DB) {
	var v string
	if err := db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = $1`, SettingKey).Scan(&v); err != nil {
		blockPrivate.Store(envBool("OPENEDGE_OUTBOUND_BLOCK_PRIVATE"))
		return
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		b = envBool("OPENEDGE_OUTBOUND_BLOCK_PRIVATE")
	}
	blockPrivate.Store(b)
}

// Watch reads the global setting every interval until ctx ends, so a
// change made on another core-api applies here too.
func Watch(ctx context.Context, db *sql.DB, interval time.Duration) {
	Load(ctx, db)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			Load(ctx, db)
		}
	}
}

// metadata are cloud metadata services outside link-local: refused even
// when private networks are allowed, and never allowed by
// OPENEDGE_OUTBOUND_ALLOW.
var metadata = []net.IP{
	net.ParseIP("169.254.169.254"),
	net.ParseIP("fd00:ec2::254"),
	net.ParseIP("100.100.100.200"),
}

var (
	thisNetwork = mustCIDR("0.0.0.0/8")
	cgnat       = mustCIDR("100.64.0.0/10")
)

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// AllowEntry is one OPENEDGE_OUTBOUND_ALLOW entry: a network, or one
// address and port.
type AllowEntry struct {
	net  *net.IPNet
	ip   net.IP
	port int
}

func (a AllowEntry) match(ip net.IP, port int) bool {
	if a.net != nil {
		return a.net.Contains(ip)
	}
	return a.ip.Equal(ip) && (a.port == 0 || a.port == port)
}

// ParseAllow reads an OPENEDGE_OUTBOUND_ALLOW list; entries it cannot read are
// ignored (and refuse nothing more).
func ParseAllow(s string) []AllowEntry {
	var out []AllowEntry
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if _, n, err := net.ParseCIDR(f); err == nil {
			out = append(out, AllowEntry{net: n})
			continue
		}
		if ip := net.ParseIP(f); ip != nil {
			out = append(out, AllowEntry{ip: ip})
			continue
		}
		if h, p, err := net.SplitHostPort(f); err == nil {
			ip := net.ParseIP(h)
			port, perr := strconv.Atoi(p)
			if ip != nil && perr == nil && port > 0 && port < 65536 {
				out = append(out, AllowEntry{ip: ip, port: port})
			}
		}
	}
	return out
}

// Policy is what a Guard refuses.
type Policy struct {
	// BlockPrivate refuses private networks.
	BlockPrivate bool
	// Allow are the operator's exceptions.
	Allow []AllowEntry
}

// CurrentPolicy is the server's policy now.
func CurrentPolicy() Policy {
	return Policy{BlockPrivate: BlockPrivate(), Allow: ParseAllow(os.Getenv("OPENEDGE_OUTBOUND_ALLOW"))}
}

// Classify says why an address is refused ("" when it is not), before the
// operator's exceptions.
func Classify(ip net.IP, blockPrivate bool) string {
	if ip == nil {
		return "not an address"
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, m := range metadata {
		if ip.Equal(m) {
			return "a cloud metadata service"
		}
	}
	switch {
	case ip.IsLoopback():
		return "a loopback address"
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast():
		return "a link-local address"
	case ip.IsUnspecified(), ip.IsMulticast(), thisNetwork.Contains(ip):
		return "not a host address"
	case blockPrivate && (ip.IsPrivate() || cgnat.Contains(ip)):
		return "a private address (outbound_block_private)"
	}
	return ""
}

// Check says whether the policy lets a connection reach ip:port.
func (p Policy) Check(ip net.IP, port int) error {
	reason := Classify(ip, p.BlockPrivate)
	if reason == "" {
		return nil
	}
	if reason != "a cloud metadata service" {
		for _, a := range p.Allow {
			if a.match(ip, port) {
				return nil
			}
		}
	}
	return &BlockedError{IP: ip, Reason: reason}
}

// Resolver resolves a host name (net.DefaultResolver; tests bring theirs).
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// Guard dials under a policy.
type Guard struct {
	// Policy returns the policy of each dial (CurrentPolicy when nil).
	Policy func() Policy
	// Resolver resolves names (net.DefaultResolver when nil).
	Resolver Resolver
	// DialTimeout bounds each connection attempt (10 s when zero).
	DialTimeout time.Duration
	// ProxyConfig returns the proxies to use (HTTP_PROXY, HTTPS_PROXY,
	// NO_PROXY from the environment when nil).
	ProxyConfig func() *httpproxy.Config
}

func (g *Guard) proxyConfig() *httpproxy.Config {
	if g.ProxyConfig != nil {
		return g.ProxyConfig()
	}
	return httpproxy.FromEnvironment()
}

// CheckProxy says whether the policy lets a connection reach a proxy of
// the environment at ip:port: refused only on a metadata address, or on a
// private network while BlockPrivate is on (the operator's exceptions
// apply).
func (p Policy) CheckProxy(ip net.IP, port int) error {
	reason := Classify(ip, p.BlockPrivate)
	switch reason {
	case "a cloud metadata service":
		return &BlockedError{IP: ip, Reason: "a proxy on " + reason}
	case "a private address (outbound_block_private)":
		for _, a := range p.Allow {
			if a.match(ip, port) {
				return nil
			}
		}
		return &BlockedError{IP: ip, Reason: "a proxy on " + reason}
	}
	return nil
}

// proxyAddrs are the host:port of the environment's proxies.
func proxyAddrs(cfg *httpproxy.Config) map[string]bool {
	out := map[string]bool{}
	for _, raw := range []string{cfg.HTTPProxy, cfg.HTTPSProxy} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			if u, err = url.Parse("http://" + raw); err != nil || u.Host == "" {
				continue
			}
		}
		out[canonicalAddr(u)] = true
	}
	return out
}

// canonicalAddr is a URL's host:port, the port its scheme's when absent.
func canonicalAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "socks5": "1080", "socks5h": "1080"}[u.Scheme]
		if port == "" {
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// proxyFor is the transport's Proxy: the environment's proxy for the
// request, after checking the request's destination, which the proxy is
// about to reach on the server's behalf.
func (g *Guard) proxyFor(req *http.Request) (*url.URL, error) {
	cfg := g.proxyConfig()
	pu, err := cfg.ProxyFunc()(req.URL)
	if err != nil {
		return nil, err
	}
	// A direct request is checked when dialed, unless its destination is a
	// proxy's address, which the dial lets through as the proxy: check it
	// here then, as a destination.
	if pu == nil && !proxyAddrs(cfg)[canonicalAddr(req.URL)] {
		return nil, nil
	}
	if err := g.checkDestination(req.Context(), req.URL); err != nil {
		return nil, err
	}
	return pu, nil
}

// checkDestination checks every address of a URL's host, which must
// resolve here.
func (g *Guard) checkDestination(ctx context.Context, u *url.URL) error {
	host := u.Hostname()
	port, _ := strconv.Atoi(strings.TrimPrefix(canonicalAddr(u), net.JoinHostPort(host, "")))
	pol := g.policy()
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := g.resolver().LookupIPAddr(ctx, host)
		if err != nil || len(addrs) == 0 {
			return &BlockedError{Host: host, Reason: "a name that does not resolve here, so the outbound policy cannot check it before the proxy reaches it"}
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	for _, ip := range ips {
		if err := pol.Check(ip, port); err != nil {
			var be *BlockedError
			if errors.As(err, &be) {
				be.Host = host
			}
			return err
		}
	}
	return nil
}

// Default is the server's guard.
var Default = &Guard{}

func (g *Guard) policy() Policy {
	if g.Policy != nil {
		return g.Policy()
	}
	return CurrentPolicy()
}

func (g *Guard) resolver() Resolver {
	if g.Resolver != nil {
		return g.Resolver
	}
	return net.DefaultResolver
}

// DialContext resolves the address, checks every address the name has
// (one refused refuses the whole name), then dials only those. The dialer's
// Control checks the address of the socket again, as a last guard. The
// address of a proxy of the environment is checked as a proxy
// (Policy.CheckProxy).
func (g *Guard) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, portS, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portS)
	if err != nil {
		return nil, fmt.Errorf("port %q: %w", portS, err)
	}
	pol := g.policy()
	check := pol.Check
	if proxyAddrs(g.proxyConfig())[addr] {
		check = pol.CheckProxy
	}
	var ips []net.IP
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, rerr := g.resolver().LookupIPAddr(ctx, host)
		if rerr != nil {
			return nil, rerr
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%s: no address", host)
	}
	for _, ip := range ips {
		if err := check(ip, port); err != nil {
			var be *BlockedError
			if errors.As(err, &be) {
				be.Host = host
			}
			return nil, err
		}
	}
	timeout := g.DialTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	d := net.Dialer{Timeout: timeout, Control: checkSocket(check)}
	var last error
	for _, ip := range ips {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), portS))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

// checkSocket checks the address a socket is about to connect to, after the
// name was resolved.
func checkSocket(check func(net.IP, int) error) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		h, p, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		pn, _ := strconv.Atoi(p)
		return check(net.ParseIP(h), pn)
	}
}

// Dialer is for a library that takes a net.Dialer and not a function: every
// address it tries is checked when its socket connects.
func (g *Guard) Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: checkSocket(g.policy().Check)}
}

// MaxRedirects is how many redirects a guarded client follows.
const MaxRedirects = 5

// Transport is an http.Transport that dials through the guard and goes
// through the environment's proxy, the destination checked first.
func (g *Guard) Transport() *http.Transport {
	return &http.Transport{
		Proxy:                 g.proxyFor,
		DialContext:           g.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
}

// Client is an http.Client under the guard: each hop of a redirect is an
// http(s) URL dialed through the same check, at most MaxRedirects.
func (g *Guard) Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: g.Transport(), CheckRedirect: checkRedirect}
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= MaxRedirects {
		return fmt.Errorf("stopped after %d redirects", MaxRedirects)
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return &BlockedError{Host: req.URL.Host, Reason: "a redirect to a URL that is not http(s)"}
	}
	if !sameServer(via[0].URL, req.URL) {
		for h := range req.Header {
			if !public[h] {
				req.Header.Del(h)
			}
		}
	}
	return nil
}

// sameServer says whether a redirect stays on the server it was asked: the
// same host and port, or the same host's https in place of its http.
func sameServer(from, to *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	if !strings.EqualFold(from.Hostname(), to.Hostname()) {
		return false
	}
	return from.Scheme == to.Scheme && port(from) == port(to) ||
		from.Scheme == "http" && port(from) == "80" && to.Scheme == "https" && port(to) == "443"
}

// public are the headers a redirect to another server keeps. Any other may
// be a key given for the first one: net/http drops Authorization and the
// cookies, not a header with a name of its own.
var public = map[string]bool{"Accept": true, "Accept-Encoding": true, "Accept-Language": true, "Content-Encoding": true, "Content-Type": true,
	"Referer": true, "User-Agent": true}

// NewClient is an http.Client under the server's policy.
func NewClient(timeout time.Duration) *http.Client { return Default.Client(timeout) }

// ValidateURL checks a URL an organization saves: http or https, a host, no
// credentials in it, and — as far as it can tell now — an allowed address:
// a literal address is checked, a name is resolved and each of its
// addresses checked. A name that does not resolve now is accepted (the
// check is repeated at every connection).
func ValidateURL(ctx context.Context, raw string) error { return Default.ValidateURL(ctx, raw) }

// ValidateURL is the package's ValidateURL under this guard.
func (g *Guard) ValidateURL(ctx context.Context, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("an http(s) URL without credentials in it")
	}
	host := u.Hostname()
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if p := u.Port(); p != "" {
		if port, err = strconv.Atoi(p); err != nil || port < 1 || port > 65535 {
			return errors.New("an invalid port")
		}
	}
	pol := g.policy()
	if ip := net.ParseIP(host); ip != nil {
		if cerr := pol.Check(ip, port); cerr != nil {
			var be *BlockedError
			if errors.As(cerr, &be) {
				be.Host = host
			}
			return cerr
		}
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := g.resolver().LookupIPAddr(rctx, host)
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if cerr := pol.Check(a.IP, port); cerr != nil {
			var be *BlockedError
			if errors.As(cerr, &be) {
				be.Host = host
			}
			return cerr
		}
	}
	return nil
}
