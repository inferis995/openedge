package netguard

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// Through the environment's proxy: a public destination goes to the proxy
// (on loopback: the operator's, allowed); a destination the policy refuses,
// or one that cannot be resolved here, never reaches it; NO_PROXY dials
// direct, under the usual check.
func TestProxyFromEnvironment(t *testing.T) {
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "via proxy "+r.URL.Host)
	}))
	defer proxy.Close()
	answers := map[string][]string{"erp.example": {"93.184.216.34"}, "meta.example": {"169.254.169.254"},
		"lan.example": {"10.1.2.3"}, "direct.example": {"127.0.0.1"}}
	g := &Guard{
		Policy:   func() Policy { return Policy{BlockPrivate: true} },
		Resolver: mapResolver(answers),
		ProxyConfig: func() *httpproxy.Config {
			return &httpproxy.Config{HTTPProxy: proxy.URL, HTTPSProxy: proxy.URL, NoProxy: "direct.example"}
		},
	}
	c := g.Client(5 * time.Second)

	resp, err := get(c, "http://erp.example/orders")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != "via proxy erp.example" {
		t.Fatalf("body %q", b)
	}
	for _, u := range []string{"http://meta.example/", "http://lan.example/", "http://unknown.example/", "http://169.254.169.254/latest",
		"http://direct.example/"} {
		if _, err := get(c, u); !IsBlocked(err) {
			t.Fatalf("%s: %v", u, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("the proxy saw %d requests, want 1", hits.Load())
	}
}

// The proxy itself is refused only on a metadata address, or on a private
// network while outbound_block_private is on (unless allowed).
func TestCheckProxy(t *testing.T) {
	for _, tc := range []struct {
		ip      string
		pol     Policy
		blocked bool
	}{
		{"127.0.0.1", Policy{BlockPrivate: true}, false},
		{"10.0.0.5", Policy{}, false},
		{"10.0.0.5", Policy{BlockPrivate: true}, true},
		{"10.0.0.5", Policy{BlockPrivate: true, Allow: ParseAllow("10.0.0.5:3128")}, false},
		{"169.254.169.254", Policy{}, true},
		{"203.0.113.7", Policy{BlockPrivate: true}, false},
	} {
		if err := tc.pol.CheckProxy(net.ParseIP(tc.ip), 3128); (err != nil) != tc.blocked {
			t.Errorf("%s %+v: %v", tc.ip, tc.pol, err)
		}
	}
}

type mapResolver map[string][]string

func (m mapResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	list, ok := m[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	out := make([]net.IPAddr, 0, len(list))
	for _, s := range list {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	return out, nil
}
