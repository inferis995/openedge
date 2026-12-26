// Package certtest makes the certificates of a test: an authority, a server on
// 127.0.0.1 and a client, both signed by it.
package certtest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Files are the certificates and the keys, in PEM form.
type Files struct {
	dir string
	t   testing.TB
}

// New makes ca.pem, server.pem, server.key, client.pem and client.key.
func New(t testing.TB) Files {
	t.Helper()
	f := Files{dir: t.TempDir(), t: t}
	check := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	save := func(name, kind string, der []byte) {
		check(os.WriteFile(f.Path(name), pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600))
	}
	var ca *x509.Certificate
	var caKey *ecdsa.PrivateKey
	for i, name := range []string{"ca", "server", "client"} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		check(err)
		c := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: name},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
		if ca == nil {
			c.IsCA, c.BasicConstraintsValid, c.KeyUsage = true, true, x509.KeyUsageCertSign
			ca, caKey = c, key
		}
		der, err := x509.CreateCertificate(rand.Reader, c, ca, &key.PublicKey, caKey)
		check(err)
		raw, err := x509.MarshalPKCS8PrivateKey(key)
		check(err)
		save(name+".pem", "CERTIFICATE", der)
		save(name+".key", "PRIVATE KEY", raw)
	}
	return f
}

// Path is where a file is.
func (f Files) Path(name string) string { return filepath.Join(f.dir, name) }

// Text is what is in a file.
func (f Files) Text(name string) string {
	b, err := os.ReadFile(f.Path(name))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}
