package forward

import (
	"net"
	"testing"
)

func TestNormalizePrefix(t *testing.T) {
	for in, want := range map[string]string{"": "", "aeroporto/bms": "aeroporto/bms/", "/x/": "x/", "a/b/": "a/b/"} {
		if got, err := NormalizePrefix(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"a/+/b", "a/#", "$SYS/x"} {
		if _, err := NormalizePrefix(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAllowedIP(t *testing.T) {
	for ip, blocked := range map[string]bool{"127.0.0.1": true, "::1": true, "169.254.169.254": true, "0.0.0.0": true,
		"224.0.0.1": true, "8.8.8.8": false, "192.168.1.10": false} {
		if err := AllowedIP(net.ParseIP(ip), false); (err != nil) != blocked {
			t.Errorf("%s: %v", ip, err)
		}
	}
	if AllowedIP(net.ParseIP("10.0.0.5"), true) == nil {
		t.Error("a private address allowed on a shared server")
	}
}

// A forward takes only its filter's values, and each value once (the second
// copy of a dual-published value stays home).
func TestLinkFilterAndDedup(t *testing.T) {
	l := &link{def: def{sites: map[int]bool{1: true}, gateways: map[int]bool{}}, last: map[int]string{}}
	in := &Value{SiteID: 1, AreaID: 3, GatewayID: 9, TagID: 5, V: 21.5, Ts: 1000}
	if !l.matches(in) || l.matches(&Value{SiteID: 2}) {
		t.Error("site filter")
	}
	if !l.fresh(in) || l.fresh(in) {
		t.Error("the same value twice")
	}
	if !l.fresh(&Value{TagID: 5, V: 21.5, Ts: 2000}) {
		t.Error("a new time stamp is a new value")
	}
}
