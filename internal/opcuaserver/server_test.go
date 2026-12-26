package opcuaserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	gopcua "github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"

	"github.com/ralph/industrial-edge-middleware/internal/opcua"
)

type fakeBackend struct {
	mu     sync.Mutex
	values map[int]Value
	writes []string
}

func (f *fakeBackend) Value(key int) Value {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.values[key]
}

func (f *fakeBackend) Write(_ context.Context, key int, v interface{}, user string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if key == 3 && v == 99.0 {
		return errors.New("interlock")
	}
	if key == 3 && v == 98.0 {
		return fmt.Errorf("the device did not answer: %w", context.DeadlineExceeded)
	}
	f.writes = append(f.writes, fmt.Sprintf("%d=%v by %s", key, v, user))
	return nil
}

func (f *fakeBackend) set(key int, v interface{}) {
	f.mu.Lock()
	f.values[key] = Value{V: v, At: time.Now(), OK: true}
	f.mu.Unlock()
}

type fakeAuth struct{}

func (fakeAuth) Authenticate(_ context.Context, user, password string) (bool, error) {
	switch {
	case user == "bms" && password == "secret-1":
		return true, nil
	case user == "viewer" && password == "secret-2":
		return false, nil
	}
	return false, errors.New("bad credentials")
}

type fakeTrust struct {
	mu      sync.Mutex
	trusted map[string]bool
	seen    []string
}

func (f *fakeTrust) CheckClient(der []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	tp := opcua.CertThumbprint(der)
	if f.trusted[tp] {
		return nil
	}
	f.seen = append(f.seen, tp)
	return errors.New("not trusted")
}

func freePort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func identity(t *testing.T, uri string) *opcua.Identity {
	t.Helper()
	id, err := opcua.GenerateIdentity(uri, []string{"localhost", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type fixture struct {
	srv      *Server
	be       *fakeBackend
	trust    *fakeTrust
	endpoint string
	client   *opcua.Identity
}

func start(t *testing.T, allowNone bool) *fixture {
	t.Helper()
	be := &fakeBackend{values: map[int]Value{}}
	be.set(1, 21.5)
	be.set(2, true)
	be.set(3, 20.0)
	client := identity(t, opcua.ApplicationURI("bms"))
	trust := &fakeTrust{trusted: map[string]bool{client.Thumbprint(): true}}
	port := freePort(t)
	srv, err := Start(context.Background(), &Config{
		Name: "org-1", ListenHost: "127.0.0.1", Port: port, Hostnames: []string{"127.0.0.1"},
		Identity: identity(t, "urn:openedge:org-1:opcua-server"), AllowWrites: true, AllowNone: allowNone,
		Points: []Point{
			{Key: 1, Path: []string{"Plant", "Hall", "Line1", "AHU1", "SupplyTemp"}, DataType: "REAL", Unit: "°C"},
			{Key: 2, Path: []string{"Plant", "Hall", "Line1", "AHU1", "Running"}, DataType: "BOOL"},
			{Key: 3, Path: []string{"Plant", "Hall", "Line1", "AHU1", "Setpoint"}, DataType: "REAL", Writable: true},
		},
		Backend: be, Auth: fakeAuth{}, Trust: trust, Logf: t.Logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return &fixture{srv: srv, be: be, trust: trust, endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), client: client}
}

func (f *fixture) connect(t *testing.T, user, password string, id *opcua.Identity) (*opcua.Client, error) {
	t.Helper()
	if id == nil {
		id = f.client
	}
	c, err := opcua.Connect(t.Context(), &opcua.Config{Endpoint: f.endpoint, SecurityMode: opcua.ModeSignAndEncrypt, SecurityPolicy: "Basic256Sha256",
		AuthMode: "Username", Username: user, Password: password, Identity: id, ApplicationURI: opcua.ApplicationURI("bms"),
		Timeout: 10 * time.Second})
	if err == nil {
		t.Cleanup(c.Close)
	}
	return c, err
}

func points(t *testing.T, c *opcua.Client, node string) []opcua.Point {
	t.Helper()
	a, err := opcua.ParseAddress(node)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.Resolve(t.Context(), []opcua.Address{a})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func write(t *testing.T, c *opcua.Client, node string, value float64) error {
	t.Helper()
	_, err := c.Write(t.Context(), points(t, c, node)[0], value)
	return err
}

// browseTo walks the folders from Objects and returns the last one's node.
func browseTo(t *testing.T, c *opcua.Client, path ...string) string {
	t.Helper()
	node := "i=85"
	for _, want := range path {
		children, berr := c.Browse(t.Context(), node)
		if berr != nil {
			t.Fatalf("browse %s: %v", node, berr)
		}
		next := ""
		for _, ch := range children {
			if ch.BrowseName == want {
				next = ch.NodeID
			}
		}
		if next == "" {
			t.Fatalf("%s not under %s: %+v", want, node, children)
		}
		node = next
	}
	return node
}

func TestBrowseReadWrite(t *testing.T) {
	f := start(t, false)
	c, err := f.connect(t, "bms", "secret-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Objects > OpenEdge > Plant > Hall > Line1 > AHU1 > the measures.
	node := browseTo(t, c, "OpenEdge", "Plant", "Hall", "Line1", "AHU1")
	vars, err := c.Browse(t.Context(), node)
	if err != nil || len(vars) != 3 {
		t.Fatalf("AHU1: %+v %v", vars, err)
	}

	temp := f.srv.NodeID(1)
	v, err := c.Read(t.Context(), points(t, c, temp), 0)
	if err != nil || v[0].Value != 21.5 || v[0].Quality != 0 || v[0].SourceUs == 0 {
		t.Errorf("read %+v %v", v, err)
	}
	if werr := write(t, c, f.srv.NodeID(3), 22.5); werr != nil {
		t.Errorf("write: %v", werr)
	}
	if werr := write(t, c, f.srv.NodeID(1), 1.0); werr == nil {
		t.Error("a read-only point was written")
	}
	if werr := write(t, c, f.srv.NodeID(3), 99.0); werr == nil {
		t.Error("a write the platform refused was reported done")
	} else if !strings.Contains(werr.Error(), "BadUserAccessDenied") {
		t.Errorf("a refused write: %v", werr)
	}
	if werr := write(t, c, f.srv.NodeID(3), 98.0); werr == nil || !strings.Contains(werr.Error(), "BadTimeout") {
		t.Errorf("a write nobody confirmed: %v", werr)
	}
	if st := f.srv.Stats(); st.Writes != 1 || st.WritesRefused != 2 || st.WritesUnconfirmed != 1 {
		t.Errorf("%d writes, %d refused, %d not confirmed", st.Writes, st.WritesRefused, st.WritesUnconfirmed)
	}
	if got := strings.Join(f.be.writes, ","); got != "3=22.5 by bms" {
		t.Errorf("platform writes: %s", got)
	}

	// A user without write permission reads and cannot write.
	viewer, err := f.connect(t, "viewer", "secret-2", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := write(t, viewer, f.srv.NodeID(3), 23.0); err == nil {
		t.Error("a read-only user wrote")
	}
	st := f.srv.Stats()
	if len(st.Sessions) != 2 || st.Writes != 1 || st.WritesRefused < 3 {
		t.Errorf("stats: %+v", st)
	}
}

func TestRefusals(t *testing.T) {
	f := start(t, false)
	if _, err := f.connect(t, "bms", "wrong", nil); err == nil {
		t.Error("a wrong password was accepted")
	}
	stranger := identity(t, opcua.ApplicationURI("bms"))
	if _, err := f.connect(t, "bms", "secret-1", stranger); err == nil {
		t.Error("an untrusted client certificate was accepted")
	}
	if len(f.trust.seen) == 0 || f.trust.seen[0] != stranger.Thumbprint() {
		t.Errorf("the untrusted certificate was not reported: %v", f.trust.seen)
	}
	// A None channel, though no None endpoint is advertised: the channel
	// opens (the library takes any security asked), the session does not.
	ctx := context.Background()
	c, err := gopcua.NewClient(f.endpoint, gopcua.SecurityMode(ua.MessageSecurityModeNone), gopcua.AuthAnonymous())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(ctx); err == nil {
		_ = c.Close(ctx)
		t.Error("a None session was accepted")
	}
	// Lockout: after five failures the right password is refused too.
	for i := 0; i < 5; i++ {
		_, _ = f.connect(t, "viewer", "nope", nil)
	}
	if _, err := f.connect(t, "viewer", "secret-2", nil); err == nil {
		t.Error("a locked-out user got in")
	}
}

func TestSubscription(t *testing.T) {
	f := start(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	eps, err := gopcua.GetEndpoints(ctx, f.endpoint)
	if err != nil {
		t.Fatal(err)
	}
	var ep *ua.EndpointDescription
	for _, e := range eps {
		if e.SecurityMode == ua.MessageSecurityModeSignAndEncrypt {
			ep = e
		}
	}
	if ep == nil {
		t.Fatalf("no Sign and Encrypt endpoint: %+v", eps)
	}
	if len(eps) != 1 {
		t.Errorf("%d endpoints, want only Sign and Encrypt", len(eps))
	}
	c, err := gopcua.NewClient(f.endpoint,
		gopcua.Certificate(f.client.CertDER), gopcua.PrivateKey(f.client.Key),
		gopcua.ApplicationURI(opcua.ApplicationURI("bms")),
		gopcua.AuthUsername("bms", "secret-1"),
		gopcua.SecurityFromEndpoint(ep, ua.UserTokenTypeUserName))
	if err != nil {
		t.Fatal(err)
	}
	if cerr := c.Connect(ctx); cerr != nil {
		t.Fatal(cerr)
	}
	defer c.Close(context.Background())
	notes := make(chan *gopcua.PublishNotificationData, 16)
	sub, err := c.Subscribe(ctx, &gopcua.SubscriptionParameters{Interval: 100 * time.Millisecond}, notes)
	if err != nil {
		t.Fatal(err)
	}
	nid, _ := ua.ParseNodeID(f.srv.NodeID(1))
	if _, err := sub.Monitor(ctx, ua.TimestampsToReturnBoth, gopcua.NewMonitoredItemCreateRequestWithDefaults(nid, ua.AttributeIDValue, 42)); err != nil {
		t.Fatal(err)
	}
	waitFor := func(want float64) {
		t.Helper()
		for {
			select {
			case n := <-notes:
				if n.Error != nil {
					t.Fatal(n.Error)
				}
				if dc, ok := n.Value.(*ua.DataChangeNotification); ok {
					for _, item := range dc.MonitoredItems {
						if item.ClientHandle == 42 && item.Value.Value != nil && item.Value.Value.Value() == want {
							return
						}
					}
				}
			case <-ctx.Done():
				t.Fatalf("no notification of %v", want)
			}
		}
	}
	waitFor(21.5)
	f.be.set(1, 24.0)
	f.srv.Changed([]int{1})
	waitFor(24.0)
}

// The guard reads two things the library keeps unexported; this fails, and
// Start refuses to serve, the day a gopcua upgrade moves them.
func TestLibraryInternals(t *testing.T) {
	if err := checkLibrary(); err != nil {
		t.Fatal(err)
	}
	f := start(t, false)
	if f.srv.guard.sessionSvc == nil || f.srv.guard.attrSvc == nil || f.srv.guard.viewSvc == nil {
		t.Fatal("library services not bound")
	}
}
