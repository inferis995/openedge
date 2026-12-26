package netguard

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// get is a GET with a context, through a client.
func get(c *http.Client, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	return c.Do(req)
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		ip           string
		blockPrivate bool
		blocked      bool
	}{
		{"127.0.0.1", false, true},
		{"127.10.20.30", false, true},
		{"::1", false, true},
		{"::ffff:127.0.0.1", false, true},
		{"169.254.169.254", false, true},
		{"169.254.10.1", false, true},
		{"fe80::1", false, true},
		{"fd00:ec2::254", false, true},
		{"100.100.100.200", false, true},
		{"224.0.0.1", false, true},
		{"ff02::1", false, true},
		{"0.0.0.0", false, true},
		{"0.1.2.3", false, true},
		{"::", false, true},
		{"10.1.2.3", false, false},
		{"10.1.2.3", true, true},
		{"172.16.5.4", true, true},
		{"192.168.1.10", true, true},
		{"100.64.1.1", true, true},
		{"fd12::1", true, true},
		{"fd12::1", false, false},
		{"8.8.8.8", true, false},
		{"2001:4860:4860::8888", true, false},
	} {
		got := Classify(net.ParseIP(c.ip), c.blockPrivate) != ""
		if got != c.blocked {
			t.Errorf("%s (block private %v): blocked %v, want %v", c.ip, c.blockPrivate, got, c.blocked)
		}
	}
}

func TestAllowList(t *testing.T) {
	p := Policy{Allow: ParseAllow("127.0.0.1:18093, 10.9.0.0/16, ::1, 169.254.169.254, garbage, 1.2.3.4:99999")}
	if err := p.Check(net.ParseIP("127.0.0.1"), 18093); err != nil {
		t.Errorf("allowed ip:port refused: %v", err)
	}
	if err := p.Check(net.ParseIP("127.0.0.1"), 8081); !IsBlocked(err) {
		t.Errorf("another port of an allowed ip: %v", err)
	}
	if err := p.Check(net.ParseIP("::1"), 1); err != nil {
		t.Errorf("allowed ip (any port): %v", err)
	}
	p.BlockPrivate = true
	if err := p.Check(net.ParseIP("10.9.1.1"), 443); err != nil {
		t.Errorf("allowed network: %v", err)
	}
	if err := p.Check(net.ParseIP("10.8.1.1"), 443); !IsBlocked(err) {
		t.Errorf("a private network outside the exception: %v", err)
	}
	if err := p.Check(net.ParseIP("169.254.169.254"), 80); !IsBlocked(err) {
		t.Errorf("the metadata service cannot be allowed: %v", err)
	}
}

// fakeResolver answers what it is told, in turn: the first answer for the
// first lookup, and so on (the last one repeats).
type fakeResolver struct {
	answers [][]string
	n       atomic.Int32
}

func (f *fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	i := int(f.n.Add(1)) - 1
	if i >= len(f.answers) {
		i = len(f.answers) - 1
	}
	var out []net.IPAddr
	for _, s := range f.answers[i] {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

func serverPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	p, _ := strconv.Atoi(u.Port())
	return p
}

func TestBlockedClasses(t *testing.T) {
	g := &Guard{Policy: func() Policy { return Policy{BlockPrivate: true} }}
	c := g.Client(5 * time.Second)
	for _, u := range []string{
		"http://127.0.0.1:1/", "http://[::1]:1/", "http://169.254.169.254/latest/meta-data/", "http://[fd00:ec2::254]/",
		"http://10.0.0.1:1/", "http://192.168.0.1:1/", "http://0.0.0.0:1/", "http://224.0.0.1:1/",
	} {
		_, err := get(c, u)
		if !IsBlocked(err) {
			t.Errorf("%s: %v, want refused", u, err)
		}
	}
}

func TestLocalServerOnlyWhenAllowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer srv.Close()
	port := serverPort(t, srv)
	refused := &Guard{Policy: func() Policy { return Policy{} }}
	if _, err := get(refused.Client(5*time.Second), srv.URL); !IsBlocked(err) {
		t.Fatalf("loopback reached: %v", err)
	}
	allowed := &Guard{Policy: func() Policy { return Policy{Allow: ParseAllow("127.0.0.1:" + strconv.Itoa(port))} }}
	resp, err := get(allowed.Client(5*time.Second), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != "ok" {
		t.Fatalf("body %q", b)
	}
}

// A redirect to an address the policy refuses is not followed: the next hop
// is dialed through the same check.
func TestRedirectRechecked(t *testing.T) {
	var hit atomic.Int32
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hit.Add(1) }))
	defer inner.Close()
	outer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inner.URL+"/secret", http.StatusFound)
	}))
	defer outer.Close()
	g := &Guard{Policy: func() Policy { return Policy{Allow: ParseAllow("127.0.0.1:" + strconv.Itoa(serverPort(t, outer)))} }}
	_, err := get(g.Client(5*time.Second), outer.URL)
	if !IsBlocked(err) {
		t.Fatalf("redirect to a refused address: %v", err)
	}
	if hit.Load() != 0 {
		t.Fatal("the refused server was reached")
	}
	// A redirect to a scheme that is not http(s) is refused too.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
	}))
	defer other.Close()
	g2 := &Guard{Policy: func() Policy { return Policy{Allow: ParseAllow("127.0.0.1:" + strconv.Itoa(serverPort(t, other)))} }}
	if _, err := get(g2.Client(5*time.Second), other.URL); !IsBlocked(err) {
		t.Fatalf("redirect to file: %v", err)
	}
}

// The same server answered on https, or by the port it already had, is not
// another one.
func TestARedirectToHTTPSKeepsTheKey(t *testing.T) {
	for _, c := range []struct {
		from, to string
		kept     bool
	}{
		{"http://pms.example.com/api", "https://pms.example.com/api", true},
		{"http://pms.example.com:80/api", "https://PMS.example.com:443/api", true},
		{"https://pms.example.com/api", "https://pms.example.com:443/v2", true},
		{"https://pms.example.com/api", "http://pms.example.com/api", false},
		{"http://pms.example.com:8080/api", "https://pms.example.com/api", false},
		{"https://pms.example.com/api", "https://pms.example.com:8443/api", false},
		{"https://pms.example.com/api", "https://pms.example.net/api", false},
	} {
		first, err := http.NewRequestWithContext(context.Background(), http.MethodGet, c.from, nil)
		if err != nil {
			t.Fatal(err)
		}
		next, err := http.NewRequestWithContext(context.Background(), http.MethodGet, c.to, nil)
		if err != nil {
			t.Fatal(err)
		}
		next.Header.Set("Authorization", "Bearer k3y")
		if err := checkRedirect(next, []*http.Request{first}); err != nil {
			t.Fatal(err)
		}
		if kept := next.Header.Get("Authorization") != ""; kept != c.kept {
			t.Errorf("%s to %s: key kept %v, want %v", c.from, c.to, kept, c.kept)
		}
	}
}

// A redirect to another server goes without what was for the first one: a
// key in a header of its own is not dropped by net/http.
func TestRedirectElsewhereWithoutTheSecret(t *testing.T) {
	var got http.Header
	last := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer last.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/here":
			http.Redirect(w, r, "/there", http.StatusFound)
		case "/there":
			got = r.Header.Clone()
		default:
			http.Redirect(w, r, last.URL, http.StatusFound)
		}
	}))
	defer first.Close()
	g := &Guard{Policy: func() Policy { return Policy{Allow: ParseAllow("127.0.0.1")} }}
	for path, want := range map[string]string{"/here": "k3y", "/away": ""} {
		got = nil
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, first.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Api-Key", "k3y")
		req.Header.Set("Accept", "application/json")
		resp, err := g.Client(5 * time.Second).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if got.Get("X-Api-Key") != want || got.Get("Accept") != "application/json" {
			t.Errorf("%s: key %q, accept %q, want the key %q", path, got.Get("X-Api-Key"), got.Get("Accept"), want)
		}
	}
}

// DNS rebinding: the name answered a public address when the URL was
// saved, a loopback one when it is dialed.
func TestRebinding(t *testing.T) {
	var hit atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hit.Add(1) }))
	defer srv.Close()
	port := serverPort(t, srv)
	res := &fakeResolver{answers: [][]string{{"93.184.216.34"}, {"127.0.0.1"}}}
	g := &Guard{Policy: func() Policy { return Policy{} }, Resolver: res}
	u := "http://rebind.example:" + strconv.Itoa(port) + "/"
	if err := g.ValidateURL(context.Background(), u); err != nil {
		t.Fatalf("saved while public: %v", err)
	}
	_, err := get(g.Client(5*time.Second), u)
	if !IsBlocked(err) {
		t.Fatalf("rebound to loopback: %v", err)
	}
	if hit.Load() != 0 {
		t.Fatal("the server was reached")
	}
}

// A name with several addresses is refused when any of them is.
func TestEveryAddressChecked(t *testing.T) {
	g := &Guard{Policy: func() Policy { return Policy{} }, Resolver: &fakeResolver{answers: [][]string{{"93.184.216.34", "169.254.169.254"}}}}
	_, err := g.DialContext(context.Background(), "tcp", "mixed.example:80")
	var be *BlockedError
	if !errors.As(err, &be) || be.Host != "mixed.example" {
		t.Fatalf("mixed answer: %v", err)
	}
	if err := g.ValidateURL(context.Background(), "http://mixed.example/"); !IsBlocked(err) {
		t.Fatalf("validate: %v", err)
	}
}

func TestValidateURL(t *testing.T) {
	g := &Guard{Policy: func() Policy { return Policy{} }, Resolver: &fakeResolver{answers: [][]string{nil}}}
	ctx := context.Background()
	for _, bad := range []string{"ftp://x/", "http://user:pw@erp.example/", "http:///x", "http://127.0.0.1:8081/api",
		"http://169.254.169.254/", "http://[::1]/", "https://erp.example:0/"} {
		if err := g.ValidateURL(ctx, bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	// A name that does not resolve now is accepted: the dial checks again.
	if err := g.ValidateURL(ctx, "https://erp.invalid/odata"); err != nil {
		t.Errorf("unresolved name: %v", err)
	}
	if err := g.ValidateURL(ctx, "https://10.0.0.5/odata"); err != nil {
		t.Errorf("private address allowed by default: %v", err)
	}
	strict := &Guard{Policy: func() Policy { return Policy{BlockPrivate: true} }}
	if err := strict.ValidateURL(ctx, "https://10.0.0.5/odata"); !IsBlocked(err) {
		t.Errorf("private address with outbound_block_private: %v", err)
	}
}

func TestEnvPolicy(t *testing.T) {
	t.Setenv("OPENEDGE_OUTBOUND_ALLOW", "127.0.0.1:5555")
	prev := BlockPrivate()
	defer SetBlockPrivate(prev)
	SetBlockPrivate(true)
	p := CurrentPolicy()
	if !p.BlockPrivate || p.Check(net.ParseIP("127.0.0.1"), 5555) != nil || p.Check(net.ParseIP("10.0.0.1"), 80) == nil {
		t.Fatalf("policy from the environment: %+v", p)
	}
}
