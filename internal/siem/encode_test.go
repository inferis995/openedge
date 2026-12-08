package siem

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

func sample() Event {
	org := 3
	return Event{UID: "audit:42", OrgID: &org, OrgName: "Acme | Plant=1", Category: "auth", Severity: 5,
		Time: time.Date(2026, 12, 8, 9, 30, 15, 123000000, time.UTC),
		Payload: map[string]interface{}{"source": "audit", "event": "login_failed", "action": "login", "outcome": "failure",
			"username": `ma"rio]\ro=ssi`, "user_id": float64(7), "src_ip": "192.0.2.10", "user_agent": "curl/8",
			"details": map[string]interface{}{"reason": "bad password\nsecond line", "pipe": "a|b^c\\d"}}}
}

func TestRFC5424(t *testing.T) {
	e := sample()
	m := RFC5424(&e, &Options{Hostname: "edge 01", Version: "3.2", BOM: true})
	// <13*8+5>1 TIMESTAMP HOST APP PROCID MSGID [SD] BOM MSG
	re := regexp.MustCompile(`^<109>1 2026-12-08T09:30:15\.123000Z edge01 openedge - auth \[openedge@32473 `)
	if !re.MatchString(m) {
		t.Fatalf("header: %q", m)
	}
	if !strings.Contains(m, `user="ma\"rio\]\\ro=ssi"`) {
		t.Errorf("PARAM-VALUE escaping: %q", m)
	}
	if !strings.Contains(m, "] \ufeff"+"login_failed by ma") {
		t.Errorf("MSG with BOM: %q", m)
	}
	if strings.Count(m, "\n") != 1 { // the details' newline is in the JSON, escaped
		if strings.Contains(m, "bad password\nsecond") {
			t.Errorf("a raw newline in the message: %q", m)
		}
	}
	// Severity mapping and facility.
	e.Severity = 10
	if m := RFC5424(&e, &Options{Facility: 4}); !strings.HasPrefix(m, "<34>1 ") {
		t.Errorf("auth facility, critical: %q", m[:8])
	}
	e.Severity = 0
	if m := RFC5424(&e, &Options{}); !strings.HasPrefix(m, "<111>1 ") {
		t.Errorf("debug: %q", m[:8])
	}
	// An empty header field is the NILVALUE.
	if m := InSyslog(&e, &Options{}, "x"); !strings.Contains(m, " - auth - x") {
		t.Errorf("syslog wrapper: %q", m)
	}
}

// unescapeCEF reads an extension back the way a CEF parser does.
func parseCEF(t *testing.T, s string) ([]string, map[string]string) {
	t.Helper()
	var head []string
	var cur strings.Builder
	i := 0
	for ; i < len(s) && len(head) < 7; i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case s[i] == '|':
			head = append(head, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(s[i])
		}
	}
	ext := map[string]string{}
	rest := s[i:]
	keyRe := regexp.MustCompile(`(?:^| )([A-Za-z0-9]+)=`)
	locs := keyRe.FindAllStringSubmatchIndex(rest, -1)
	var keep [][]int
	for _, l := range locs {
		// a key is not preceded by a backslash-escaped '='
		if l[0] > 0 && rest[l[0]-1] == '\\' {
			continue
		}
		keep = append(keep, l)
	}
	for j, l := range keep {
		end := len(rest)
		if j+1 < len(keep) {
			end = keep[j+1][0]
		}
		v := rest[l[1]:end]
		v = strings.NewReplacer(`\\`, "\x00", `\=`, "=", `\n`, "\n", `\r`, "\r").Replace(v)
		ext[rest[l[2]:l[3]]] = strings.ReplaceAll(v, "\x00", `\`)
	}
	return head, ext
}

func TestCEF(t *testing.T) {
	e := sample()
	e.Payload["action"] = "login|x"
	c := CEF(&e, &Options{Version: "3.2"})
	if !strings.HasPrefix(c, `CEF:0|OpenEdge|OpenEdge|3.2|login\|x|`) {
		t.Fatalf("header: %q", c)
	}
	head, ext := parseCEF(t, c)
	if len(head) != 7 || head[6] != "5" || head[4] != "login|x" {
		t.Fatalf("header fields: %q", head)
	}
	if ext["suser"] != `ma"rio]\ro=ssi` {
		t.Errorf("suser round trip: %q", ext["suser"])
	}
	if ext["cs2"] != "Acme | Plant=1" || ext["src"] != "192.0.2.10" || ext["cat"] != "auth" || ext["outcome"] != "failure" {
		t.Errorf("extension: %v", ext)
	}
	if ext["rt"] != strconv.FormatInt(e.Time.UnixMilli(), 10) || ext["externalId"] != "audit:42" {
		t.Errorf("rt/externalId: %v", ext)
	}
	var d map[string]interface{}
	if err := json.Unmarshal([]byte(ext["cs3"]), &d); err != nil || d["reason"] != "bad password\nsecond line" {
		t.Errorf("details round trip: %q %v", ext["cs3"], err)
	}
	if strings.ContainsAny(c, "\r\n") {
		t.Errorf("a raw line break in CEF: %q", c)
	}
	// A source that is not an address is left out (a SIEM parses src as one).
	e.Payload["src_ip"] = "0.0.0.0"
	if strings.Contains(CEF(&e, &Options{}), " src=") {
		t.Error("src for a non-address")
	}
}

func TestLEEF(t *testing.T) {
	e := sample()
	l := LEEF(&e, &Options{Version: "3.2"})
	if !strings.HasPrefix(l, "LEEF:2.0|OpenEdge|OpenEdge|3.2|login|^|devTime=2026-12-08T09:30:15.123Z^") {
		t.Fatalf("header: %q", l)
	}
	body := l[strings.Index(l, "|^|")+3:]
	// Split on unescaped delimiters only.
	var attrs []string
	var cur strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' && i+1 < len(body) {
			cur.WriteByte(body[i+1])
			i++
			continue
		}
		if body[i] == '^' {
			attrs = append(attrs, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(body[i])
	}
	attrs = append(attrs, cur.String())
	m := map[string]string{}
	for _, a := range attrs {
		k, v, _ := strings.Cut(a, "=")
		m[k] = v
	}
	if m["usrName"] != `ma"rio]ro=ssi` && m["usrName"] != `ma"rio]\ro=ssi` {
		t.Errorf("usrName: %q", m["usrName"])
	}
	if m["sev"] != "5" || m["cat"] != "auth" || m["src"] != "192.0.2.10" || m["orgName"] != "Acme | Plant=1" {
		t.Errorf("attributes: %v", m)
	}
	if !strings.Contains(m["details"], "a|b^c") {
		t.Errorf("delimiter in a value: %q", m["details"])
	}
	if strings.ContainsAny(l, "\n\t") {
		t.Errorf("raw tab or newline: %q", l)
	}
}

func TestJSONFormats(t *testing.T) {
	e := sample()
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(JSON(&e, &Options{Hostname: "h"})), &doc); err != nil {
		t.Fatal(err)
	}
	ev := doc["event"].(map[string]interface{})
	if doc["@timestamp"] != "2026-12-08T09:30:15.123Z" || ev["id"] != "audit:42" || ev["outcome"] != "failure" || ev["action"] != "login_failed" {
		t.Errorf("document: %v", doc)
	}
	if doc["source"].(map[string]interface{})["ip"] != "192.0.2.10" || doc["organization"].(map[string]interface{})["id"] != "3" {
		t.Errorf("source/organization: %v", doc)
	}
	if ev["category"].([]interface{})[0] != "authentication" {
		t.Errorf("ECS category: %v", ev["category"])
	}
	lines := strings.Split(Bulk(&e, &Options{Index: "sec"}), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"_id":"audit:42"`) || !strings.Contains(lines[0], `"create"`) || !strings.Contains(lines[0], `"sec"`) {
		t.Errorf("bulk: %v", lines)
	}
	var hec map[string]interface{}
	if err := json.Unmarshal([]byte(HEC(&e, &Options{SourceType: "oe"})), &hec); err != nil || hec["sourcetype"] != "oe" || hec["time"].(float64) != 1796722215.123 {
		t.Errorf("hec: %v %v", hec, err)
	}
}

func TestBackoff(t *testing.T) {
	if b := Backoff(1, 0.5); b != 2*time.Second {
		t.Errorf("first: %v", b)
	}
	if b := Backoff(3, 0.5); b != 8*time.Second {
		t.Errorf("third: %v", b)
	}
	if b := Backoff(40, 0.5); b != 5*time.Minute {
		t.Errorf("cap: %v", b)
	}
	if lo, hi := Backoff(2, 0), Backoff(2, 0.999); lo != 3200*time.Millisecond || hi < 4790*time.Millisecond {
		t.Errorf("jitter: %v %v", lo, hi)
	}
}

// ---- transports, without a database ------------------------------------

var loopback = &netguard.Guard{Policy: func() netguard.Policy {
	return netguard.Policy{Allow: netguard.ParseAllow("127.0.0.0/8")}
}}

func events(n int) []Event {
	out := make([]Event, n)
	for i := range out {
		e := sample()
		e.UID = "audit:" + strconv.Itoa(i)
		out[i] = e
	}
	return out
}

// readOctet reads RFC 6587 octet-counted frames.
func readOctet(r *bufio.Reader) (string, error) {
	n, err := r.ReadString(' ')
	if err != nil {
		return "", err
	}
	size, err := strconv.Atoi(strings.TrimSpace(n))
	if err != nil {
		return "", err
	}
	buf := make([]byte, size)
	_, err = io.ReadFull(r, buf)
	return string(buf), err
}

func TestSyslogTCPAndTLS(t *testing.T) {
	for _, useTLS := range []bool{false, true} {
		var ln net.Listener
		var err error
		var ca string
		if useTLS {
			var cert tls.Certificate
			cert, ca = selfSigned(t)
			ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		} else {
			ln, err = (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
		}
		if err != nil {
			t.Fatal(err)
		}
		got := make(chan string, 10)
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			r := bufio.NewReader(c)
			for {
				m, err := readOctet(r)
				if err != nil {
					return
				}
				got <- m
			}
		}()
		host, port, _ := net.SplitHostPort(ln.Addr().String())
		p, _ := strconv.Atoi(port)
		d := &Destination{Transport: "syslog_tcp", Format: "cef", Host: host, Port: p, Framing: "octet"}
		if useTLS {
			d.Transport, d.TLSCA, d.TLSServer = "syslog_tls", ca, "siem.test"
		}
		c := &client{d: d, guard: loopback, opts: d.options("edge", "1")}
		if _, err := c.send(context.Background(), events(3)); err != nil {
			t.Fatalf("tls=%v: %v", useTLS, err)
		}
		for i := 0; i < 3; i++ {
			select {
			case m := <-got:
				if !strings.Contains(m, " - auth - CEF:0|OpenEdge|") || !strings.Contains(m, "externalId=audit:"+strconv.Itoa(i)) {
					t.Errorf("tls=%v frame %d: %q", useTLS, i, m)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("tls=%v: frame %d not received", useTLS, i)
			}
		}
		c.close()
		_ = ln.Close()
	}

	// A receiver that is gone: the send fails (the batch stays queued).
	ln, _ := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	addr := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()
	d := &Destination{Transport: "syslog_tcp", Format: "rfc5424", Host: "127.0.0.1", Port: addr.Port}
	if _, err := (&client{d: d, guard: loopback, opts: d.options("e", "1")}).send(context.Background(), events(1)); err == nil {
		t.Error("a closed port took the batch")
	}
	// The default policy refuses loopback.
	d.Port = 9
	if _, err := (&client{d: d, guard: &netguard.Guard{Policy: func() netguard.Policy { return netguard.Policy{} }},
		opts: d.options("e", "1")}).send(context.Background(), events(1)); !netguard.IsBlocked(err) {
		t.Errorf("loopback not refused by the outbound policy: %v", err)
	}
	// A wrong CA: the TLS handshake fails.
	cert, _ := selfSigned(t)
	tl, _ := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	defer func() { _ = tl.Close() }()
	go func() {
		c, err := tl.Accept()
		if err == nil {
			_, _ = c.Read(make([]byte, 1))
			_ = c.Close()
		}
	}()
	_, otherCA := selfSigned(t)
	d = &Destination{Transport: "syslog_tls", Format: "rfc5424", Host: "127.0.0.1", Port: tl.Addr().(*net.TCPAddr).Port, TLSCA: otherCA, TLSServer: "siem.test"}
	if _, err := (&client{d: d, guard: loopback, opts: d.options("e", "1")}).send(context.Background(), events(1)); err == nil ||
		!strings.Contains(err.Error(), "TLS") {
		t.Errorf("an unknown certificate accepted: %v", err)
	}
}

func TestSyslogUDPAndLF(t *testing.T) {
	pc, err := (&net.ListenConfig{}).ListenPacket(context.Background(), "udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()
	d := &Destination{Transport: "syslog_udp", Format: "leef", Host: "127.0.0.1", Port: pc.LocalAddr().(*net.UDPAddr).Port}
	big := events(1)
	big[0].Payload["details"] = map[string]interface{}{"blob": strings.Repeat("x", 5000)}
	if _, err = (&client{d: d, guard: loopback, opts: d.options("e", "1")}).send(context.Background(), big); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 65536)
	_ = pc.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if n != MaxUDP || !strings.Contains(string(buf[:n]), "LEEF:2.0|OpenEdge|") {
		t.Errorf("datagram of %d bytes: %q", n, buf[:80])
	}
	if f := string(frame("a\nb", "lf")); f != "a b\n" {
		t.Errorf("lf framing: %q", f)
	}
	if f := string(frame("héllo", "octet")); f != "6 héllo" {
		t.Errorf("octet framing counts bytes: %q", f)
	}
}

func TestHTTPDelivery(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	status := http.StatusOK
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, r.Header.Get("Authorization")+" "+r.Header.Get("Content-Type")+"\n"+string(b))
		st, ans := status, answer
		mu.Unlock()
		w.WriteHeader(st)
		_, _ = w.Write([]byte(ans))
	}))
	defer srv.Close()
	d := &Destination{Transport: "https", Format: "splunk_hec", URL: srv.URL + "/services/collector/event"}
	d.auth = "tok" // a stored value that does not decrypt is used as is (no ENCRYPTION_KEY in tests)
	c := &client{d: d, guard: loopback, opts: d.options("e", "1")}
	if _, err := c.send(context.Background(), events(2)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(bodies[0], "Splunk tok application/json\n{") || strings.Count(bodies[0], `"sourcetype"`) != 2 {
		t.Errorf("HEC request: %q", bodies[0])
	}
	// Server busy: retried; bad request: refused for good.
	status = http.StatusServiceUnavailable
	if _, err := c.send(context.Background(), events(1)); err == nil {
		t.Error("503 taken as delivered")
	} else if _, ok := err.(*permanentError); ok {
		t.Error("503 permanent")
	}
	status = http.StatusBadRequest
	if _, err := c.send(context.Background(), events(1)); err == nil {
		t.Error("400 taken as delivered")
	} else if _, ok := err.(*permanentError); !ok {
		t.Errorf("400 not permanent: %v", err)
	}
	status = http.StatusUnauthorized
	if _, err := c.send(context.Background(), events(1)); err == nil {
		t.Error("401 delivered")
	} else if _, ok := err.(*permanentError); ok {
		t.Error("401 should wait for the credential to be fixed, not drop the events")
	}

	// Elastic bulk: 409 (already stored) is delivered; 429 retries; 400 items rejected.
	d.Format, d.URL = "elastic_bulk", srv.URL+"/_bulk"
	c = &client{d: d, guard: loopback, opts: d.options("e", "1")}
	status = http.StatusOK
	answer = `{"errors":true,"items":[{"create":{"status":201}},{"create":{"status":409}}]}`
	if rej, err := c.send(context.Background(), events(2)); err != nil || rej != 0 {
		t.Errorf("409 is a duplicate, fine: %d %v", rej, err)
	}
	answer = `{"errors":true,"items":[{"create":{"status":201}},{"create":{"status":429}}]}`
	if _, err := c.send(context.Background(), events(2)); err == nil {
		t.Error("429 item taken as delivered")
	}
	answer = `{"errors":true,"items":[{"create":{"status":201}},{"create":{"status":400,"error":{"type":"mapper_parsing_exception","reason":"x"}}}]}`
	rej, err := c.send(context.Background(), events(2))
	if _, ok := err.(*partialError); !ok || rej != 1 {
		t.Errorf("rejected item: %d %v", rej, err)
	}
	last := bodies[len(bodies)-1]
	if !strings.Contains(last, "application/x-ndjson") || strings.Count(last, `{"create"`) != 2 {
		t.Errorf("bulk body: %q", last)
	}
}

func selfSigned(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "siem.test"},
		DNSNames: []string{"siem.test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return cert, string(certPEM)
}
