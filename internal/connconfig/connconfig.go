// Package connconfig reads the connection_config of the gateways that reach a
// server of data (an MQTT broker, Redis): numbers, switches, and the TLS
// settings, which have the same names in all of them.
package connconfig

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
)

// Reader reads the settings one by one and keeps the first error.
type Reader struct {
	Map map[string]interface{}
	Err error
}

func (r *Reader) fail(format string, args ...interface{}) {
	if r.Err == nil {
		r.Err = fmt.Errorf(format, args...)
	}
}

// Text is a setting that is text, "" when it is not there.
func (r *Reader) Text(key string) string {
	s, ok := r.Map[key].(string)
	if !ok && r.Map[key] != nil {
		r.fail("%s must be text, not %v", key, r.Map[key])
	}
	return s
}

// Number is a setting that is a whole number, def when it is not there.
func (r *Reader) Number(key string, def, lo, hi int) int {
	v := r.Map[key]
	if v == nil || v == "" {
		return def
	}
	if f, ok := v.(float64); ok {
		v = strconv.FormatFloat(f, 'f', -1, 64) // Sprint writes a million as 1e+06
	}
	n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(v)))
	if err != nil || n < lo || n > hi {
		r.fail("%s must be a number from %d to %d, not %v", key, lo, hi, v)
	}
	return n
}

// Uint8 is a Number that fills a byte.
func (r *Reader) Uint8(key string, def, lo, hi int) uint8 {
	n := r.Number(key, def, lo, hi)
	if n < 0 || n > math.MaxUint8 {
		return 0 // refused already: it is out of lo and hi
	}
	return uint8(n)
}

// Uint16 is a Number of 16 bits.
func (r *Reader) Uint16(key string, def, lo, hi int) uint16 {
	n := r.Number(key, def, lo, hi)
	if n < 0 || n > math.MaxUint16 {
		return 0
	}
	return uint16(n)
}

// Uint32 is a Number of 32 bits.
func (r *Reader) Uint32(key string, def, lo, hi int) uint32 {
	n := int64(r.Number(key, def, lo, hi))
	if n < 0 || n > math.MaxUint32 {
		return 0
	}
	return uint32(n)
}

// Flag is a setting that is on or off, off when it is not there.
func (r *Reader) Flag(key string) bool {
	on, ok := r.Map[key].(bool)
	if !ok && r.Map[key] != nil {
		r.fail("%s must be true or false, not %v", key, r.Map[key])
	}
	return on
}

// Address is host and port, joined; "" when there is no host.
func (r *Reader) Address(port int) string {
	host := strings.TrimSpace(r.Text("host"))
	port = r.Number("port", port, 1, 65535)
	switch {
	case host == "":
		return ""
	case strings.Contains(host, "/") || strings.Count(host, ":") == 1:
		r.fail("host is only the name or the address of the server, not %q: the port goes in port, and an encrypted connection is tls", host)
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// TLS is how to encrypt the connection, nil when it is not encrypted:
//
//	tls              true: the connection is encrypted
//	tls_ca           the certificate of who signed the server's, PEM; without
//	                 it, the public authorities
//	tls_cert, tls_private_key  the certificate the driver shows, PEM
//	tls_insecure     true: the server's certificate is not checked
func (r *Reader) TLS() *tls.Config {
	ca, cert, key := r.Text("tls_ca"), r.Text("tls_cert"), r.Text("tls_private_key")
	insecure := r.Flag("tls_insecure")
	if !r.Flag("tls") {
		if ca != "" || cert != "" || key != "" || insecure {
			r.fail("the certificates are set and tls is not: set tls to true")
		}
		return nil
	}
	c := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecure} //nolint:gosec // for a server with a certificate of its own, when the plant asks for it
	if ca != "" {
		c.RootCAs = x509.NewCertPool()
		if !c.RootCAs.AppendCertsFromPEM([]byte(ca)) {
			r.fail("tls_ca is not a certificate in PEM form (-----BEGIN CERTIFICATE-----)")
		}
	}
	if (cert == "") != (key == "") {
		r.fail("tls_cert and tls_private_key go together")
	} else if cert != "" {
		pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
		if err != nil {
			r.fail("tls_cert and tls_private_key: %w", err)
		}
		c.Certificates = []tls.Certificate{pair}
	}
	return c
}

// Credentials are the username and the password.
func (r *Reader) Credentials() (username, password string) {
	return strings.TrimSpace(r.Text("username")), r.Text("password")
}

// Explain says what a TLS error means to the person who configures the
// gateway.
func Explain(err error) error {
	var unknown x509.UnknownAuthorityError
	var name x509.HostnameError
	var header tls.RecordHeaderError
	switch {
	case errors.As(err, &unknown):
		return fmt.Errorf("%w: put the certificate of who signed it in tls_ca", err)
	case errors.As(err, &name):
		return fmt.Errorf("%w: write host as the certificate names the server", err)
	case errors.As(err, &header):
		return fmt.Errorf("%w: the server does not speak TLS on this port", err)
	}
	return err
}
