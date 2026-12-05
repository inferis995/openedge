package opcua

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

// A real OPC UA server, in the test: None and Basic256Sha256 Sign and
// SignAndEncrypt endpoints, anonymous and user logins, a writable variable.
func startTestServer(t *testing.T) (endpoint string, setpoint *ua.NodeID) {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	srvID, err := GenerateIdentity("urn:openedge:test:server", []string{"localhost", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	s := server.New(
		server.EnableSecurity("None", ua.MessageSecurityModeNone),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSign),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.EnableAuthMode(ua.UserTokenTypeAnonymous),
		server.EnableAuthMode(ua.UserTokenTypeUserName),
		server.EndPoint("127.0.0.1", port),
		server.PrivateKey(srvID.Key),
		server.Certificate(srvID.CertDER),
	)
	ns := server.NewNodeNameSpace(s, "openedge-test")
	node := ns.AddNewVariableStringNode("Setpoint", int32(7))
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("starting the test server: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), node.ID()
}

func clientIdentity(t *testing.T) *Identity {
	t.Helper()
	id, err := GenerateIdentity(ApplicationURI("gateway-1"), []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Every combination the driver offers connects, reads and writes.
func TestSecuredConnectionsReadAndWrite(t *testing.T) {
	endpoint, nodeID := startTestServer(t)
	identity := clientIdentity(t)
	cases := []Config{
		{SecurityMode: ModeNone, AuthMode: "Anonymous"},
		{SecurityMode: ModeSign, SecurityPolicy: "Basic256Sha256", AuthMode: "Anonymous"},
		{SecurityMode: ModeSignAndEncrypt, SecurityPolicy: "Basic256Sha256", AuthMode: "Anonymous"},
		{SecurityMode: ModeSignAndEncrypt, SecurityPolicy: "Basic256Sha256", AuthMode: "Username", Username: "operator", Password: "secret"},
		{SecurityMode: ModeNone, AuthMode: "Username", Username: "operator", Password: "secret"},
		{SecurityMode: ModeAuto, AuthMode: "Anonymous"},
	}
	for i, cfg := range cases {
		cfg := cfg
		t.Run(fmt.Sprintf("%s-%s-%s", cfg.SecurityMode, orDefault(cfg.SecurityPolicy, "x"), cfg.AuthMode), func(t *testing.T) {
			cfg.Endpoint = endpoint
			cfg.Timeout = 10 * time.Second
			if cfg.NeedsIdentity() {
				cfg.Identity, cfg.ApplicationURI = identity, ApplicationURI("gateway-1")
			}
			c := NewClient(cfg)
			if err := c.Connect(); err != nil {
				t.Fatalf("connect: %v", err)
			}
			defer c.Disconnect()
			want := int32(100 + i)
			if err := c.WriteValue(nodeID.String(), float64(want), "DINT"); err != nil {
				t.Fatalf("write: %v", err)
			}
			v, _, err := c.ReadValue(nodeID.String())
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if fmt.Sprint(v) != fmt.Sprint(want) {
				t.Errorf("read back %v (%T), want %d", v, v, want)
			}
		})
	}
}

// A secured mode without a client certificate, or a policy the server does
// not offer, fails with a reason instead of falling back to None.
func TestSecurityMisconfigurationIsReported(t *testing.T) {
	endpoint, _ := startTestServer(t)
	c := NewClient(Config{Endpoint: endpoint, SecurityMode: ModeSignAndEncrypt, SecurityPolicy: "Basic256Sha256"})
	if err := c.Connect(); err == nil || !strings.Contains(err.Error(), "client certificate") {
		t.Errorf("no certificate: %v", err)
	}
	c = NewClient(Config{Endpoint: endpoint, SecurityMode: ModeSignAndEncrypt, SecurityPolicy: "Aes256_Sha256_RsaPss",
		Identity: clientIdentity(t)})
	if err := c.Connect(); err == nil || !strings.Contains(err.Error(), "offers no endpoint") {
		t.Errorf("policy not offered: %v", err)
	}
	c = NewClient(Config{Endpoint: endpoint, SecurityMode: "Encrypt"})
	if err := c.Connect(); err == nil || !strings.Contains(err.Error(), "unknown security mode") {
		t.Errorf("bad mode: %v", err)
	}
}

func TestIdentityRoundTrip(t *testing.T) {
	id := clientIdentity(t)
	back, err := ParseIdentityPEM(id.CertPEM(), id.KeyPEM())
	if err != nil {
		t.Fatal(err)
	}
	if back.Thumbprint() != id.Thumbprint() || len(id.Thumbprint()) != 40 {
		t.Errorf("thumbprint %s vs %s", back.Thumbprint(), id.Thumbprint())
	}
}

// A secured channel goes only to the server whose certificate the gateway
// trusts: a pinned thumbprint must match, and a trust-on-first-use gateway
// refuses a server whose certificate changed.
func TestServerCertificateIsChecked(t *testing.T) {
	endpoint, _ := startTestServer(t)
	identity := clientIdentity(t)
	secured := func() Config {
		return Config{Endpoint: endpoint, SecurityMode: ModeSignAndEncrypt, SecurityPolicy: "Basic256Sha256",
			Identity: identity, ApplicationURI: ApplicationURI("gateway-1"), Timeout: 10 * time.Second}
	}

	cfg := secured()
	cfg.ServerThumbprint = "00:11:22"
	if err := NewClient(cfg).Connect(); err == nil || !strings.Contains(err.Error(), "not trusted") {
		t.Fatalf("a wrong pinned thumbprint was accepted: %v", err)
	}

	var seen []string
	trusted := ""
	tofu := func(thumb string) error {
		seen = append(seen, thumb)
		if trusted == "" {
			trusted = thumb
		}
		if thumb != trusted {
			return ErrServerCertificate
		}
		return nil
	}
	cfg = secured()
	cfg.TrustServer = tofu
	c := NewClient(cfg)
	if err := c.Connect(); err != nil {
		t.Fatalf("first connection: %v", err)
	}
	c.Disconnect()
	cfg = secured()
	cfg.ServerThumbprint = trusted // pinning the one seen works too
	c = NewClient(cfg)
	if err := c.Connect(); err != nil {
		t.Fatalf("pinned to the right thumbprint: %v", err)
	}
	c.Disconnect()

	// A different server (new certificate) at the same address.
	other, _ := startTestServer(t)
	cfg = secured()
	cfg.Endpoint = other
	cfg.TrustServer = tofu
	if err := NewClient(cfg).Connect(); err == nil {
		t.Fatal("a server with another certificate was trusted")
	}
	if len(seen) != 2 || seen[0] == seen[1] {
		t.Errorf("thumbprints seen: %v", seen)
	}

	// None/None has nothing to check.
	if err := CheckServerCertificate(&Config{ServerThumbprint: "x"}, &ua.EndpointDescription{SecurityMode: ua.MessageSecurityModeNone}); err != nil {
		t.Errorf("None/None: %v", err)
	}
}
