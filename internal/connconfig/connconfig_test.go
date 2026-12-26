package connconfig_test

import (
	"crypto/tls"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
	"github.com/ralph/industrial-edge-middleware/internal/connconfig/certtest"
)

// What a person reads when the connection is not encrypted as configured.
func TestExplain(t *testing.T) {
	certs := certtest.New(t)
	pair, err := tls.LoadX509KeyPair(certs.Path("server.pem"), certs.Path("server.key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		want, name string
		speaks     func(net.Conn)
		settings   map[string]interface{}
	}{
		{"", "127.0.0.1", nil, map[string]interface{}{"tls_ca": certs.Text("ca.pem")}},
		{"", "other", nil, map[string]interface{}{"tls_insecure": true}},
		{"tls_ca", "127.0.0.1", nil, map[string]interface{}{}},
		{"write host as", "other", nil, map[string]interface{}{"tls_ca": certs.Text("ca.pem")}},
		{"does not speak TLS", "127.0.0.1", func(conn net.Conn) { _, _ = io.WriteString(conn, "-ERR what is this\r\n") }, map[string]interface{}{}},
	} {
		c.settings["tls"] = true
		r := connconfig.Reader{Map: c.settings}
		config := r.TLS()
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		config.ServerName = c.name
		here, there := net.Pipe()
		go func() {
			if c.speaks != nil {
				go func() { _, _ = io.Copy(io.Discard, there) }()
				c.speaks(there)
				return
			}
			_ = tls.Server(there, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}).HandshakeContext(t.Context())
		}()
		err := connconfig.Explain(tls.Client(here, config).HandshakeContext(t.Context()))
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%v as %s: %v; the message must say %q", c.settings["tls_insecure"], c.name, err, c.want)
		}
		_, _ = here.Close(), there.Close()
	}
}

// A number of the JSON is a float64, and is whole however large.
func TestNumber(t *testing.T) {
	r := connconfig.Reader{Map: map[string]interface{}{"a": 2592000.0, "b": " 7 ", "c": 1.5}}
	if a, b := r.Number("a", 0, 0, 2592000), r.Number("b", 0, 0, 10); a != 2592000 || b != 7 || r.Err != nil {
		t.Errorf("%d and %d, %v", a, b, r.Err)
	}
	if r.Number("c", 0, 0, 10); r.Err == nil {
		t.Error("1.5 is not a whole number")
	}
}
