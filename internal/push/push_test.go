package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"golang.org/x/crypto/hkdf"
)

// ── VAPID ────────────────────────────────────────────────────────────────

func TestVAPIDValidate(t *testing.T) {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	if err := (&VAPID{Public: pub, Private: priv}).Validate(); err != nil {
		t.Fatalf("a generated pair: %v", err)
	}
	priv2, _, _ := webpush.GenerateVAPIDKeys()
	if err := (&VAPID{Public: pub, Private: priv2}).Validate(); err == nil {
		t.Fatal("a private key with another pair's public key was accepted")
	}
	if err := (&VAPID{Public: pub, Private: "not-a-key"}).Validate(); err == nil {
		t.Fatal("garbage accepted as a private key")
	}
}

func TestSealOpenNeedsTheKey(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	sealed, err := seal("secret-scalar")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, sealedPrefix) || strings.Contains(sealed, "secret-scalar") {
		t.Fatalf("not sealed: %q", sealed)
	}
	got, err := open(sealed)
	if err != nil || got != "secret-scalar" {
		t.Fatalf("open = %q, %v", got, err)
	}
	// Another key: the stored value must not come back as if it were plain.
	t.Setenv("ENCRYPTION_KEY", "fedcba9876543210fedcba9876543210")
	if _, err := open(sealed); err == nil {
		t.Fatal("opened with the wrong key")
	}
	t.Setenv("ENCRYPTION_KEY", "")
	if _, err := open(sealed); err == nil {
		t.Fatal("opened with no key")
	}
	if _, err := open("plain-value"); err == nil {
		t.Fatal("an unsealed value was accepted")
	}
}

func TestEnsureVAPIDWithoutKeyIsOff(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "")
	if _, err := EnsureVAPID(t.Context(), nil); !errors.Is(err, ErrNoEncryptionKey) {
		t.Fatalf("err = %v, want ErrNoEncryptionKey", err)
	}
	s := newService(nil, nil)
	s.reason = ErrNoEncryptionKey.Error()
	if s.Enabled() || s.PublicKey() != "" || !strings.Contains(s.DisabledReason(), "ENCRYPTION_KEY") {
		t.Fatal("a service without keys must be off and say why")
	}
}

func TestSubject(t *testing.T) {
	t.Setenv("OPENEDGE_PUSH_SUBJECT", "")
	t.Setenv("OPENEDGE_PUBLIC_URL", "https://scada.example.com/app")
	if got := Subject(); got != "https://scada.example.com" {
		t.Errorf("Subject = %q", got)
	}
	t.Setenv("OPENEDGE_PUBLIC_URL", "http://127.0.0.1:8080")
	if got := Subject(); got != "push@openedge.invalid" {
		t.Errorf("Subject over http = %q", got)
	}
	t.Setenv("OPENEDGE_PUSH_SUBJECT", "mailto:ops@example.com")
	if got := Subject(); got != "ops@example.com" {
		t.Errorf("Subject = %q, want the address without mailto (webpush-go adds it)", got)
	}
}

// ── Subscriptions ────────────────────────────────────────────────────────

func TestEndpointAllowed(t *testing.T) {
	t.Setenv("OPENEDGE_PUSH_ALLOWED_ENDPOINTS", "http://127.0.0.1:18094/, http")
	for _, ok := range []string{
		"https://fcm.googleapis.com/fcm/send/abc",
		"https://updates.push.services.mozilla.com/wpush/v2/abc",
		"https://web.push.apple.com/QGx",
		"https://wns2-par02p.notify.windows.com/w/?token=x",
		"http://127.0.0.1:18094/push/1",
	} {
		if err := EndpointAllowed(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "http://fcm.googleapis.com/x", "https://evil.example.com/x", "https://fcm.googleapis.com.evil.com/x",
		"https://user@fcm.googleapis.com/x", "https://fcm.googleapis.com:8443/x", "http://10.0.0.1/plc",
		"http://127.0.0.1:18095/push", "file:///etc/passwd",
	} {
		if err := EndpointAllowed(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSubscriptionValidate(t *testing.T) {
	k := newBrowserKeys(t)
	s := Subscription{Endpoint: " https://fcm.googleapis.com/fcm/send/x ", P256dh: k.p256dh(), Auth: k.authB64(),
		DeviceName: strings.Repeat("é", 100)}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(s.DeviceName) > 80 || !strings.HasPrefix(s.Endpoint, "https://") {
		t.Fatalf("not normalized: %+v", s)
	}
	bad := s
	bad.Auth = base64.RawURLEncoding.EncodeToString(make([]byte, 8))
	if err := bad.Validate(); err == nil {
		t.Fatal("an 8-byte auth secret accepted")
	}
	bad = s
	bad.P256dh = base64.RawURLEncoding.EncodeToString(append([]byte{4}, make([]byte, 64)...))
	if err := bad.Validate(); err == nil {
		t.Fatal("a point off the curve accepted")
	}
	var ve *ValidationError
	if !errors.As(bad.Validate(), &ve) {
		t.Fatal("a refused subscription must be a ValidationError")
	}
}

// ── Preferences ──────────────────────────────────────────────────────────

func TestPreferencesAllows(t *testing.T) {
	rome, _ := time.LoadLocation("Europe/Rome")
	night := time.Date(2026, 3, 10, 23, 30, 0, 0, rome)
	day := time.Date(2026, 3, 10, 14, 0, 0, 0, rome)
	p := DefaultPreferences()
	quiet := Preferences{Enabled: true, MinSeverity: "info", QuietEnabled: true, QuietStart: "22:00", QuietEnd: "07:00",
		QuietAllowCritical: true, Timezone: "Europe/Rome"}
	type allowCase struct {
		name             string
		p                Preferences
		severity, status string
		at               time.Time
		want             bool
	}
	cases := []allowCase{
		{"default: warning passes", p, "warning", "ACTIVE", day, true},
		{"default: info filtered", p, "info", "ACTIVE", day, false},
		{"default: cleared filtered", p, "critical", "CLEARED", day, false},
		{"legacy high passes warning", p, "high", "ACTIVE", day, true},
		{"disabled", Preferences{MinSeverity: "info"}, "critical", "ACTIVE", day, false},
		{"critical only", Preferences{Enabled: true, MinSeverity: "critical"}, "warning", "ACTIVE", day, false},
		{"cleared wanted", Preferences{Enabled: true, MinSeverity: "info", IncludeCleared: true}, "info", "CLEARED", day, true},
		{"quiet hours hold a warning", quiet, "warning", "ACTIVE", night, false},
		{"quiet hours let critical through", quiet, "critical", "ACTIVE", night, true},
		{"outside quiet hours", quiet, "warning", "ACTIVE", day, true},
	}
	strict := quiet
	strict.QuietAllowCritical = false
	if strict.Allows("critical", "ACTIVE", night) {
		t.Error("quiet hours without the critical exception let a critical through")
	}
	// The window is read in the user's zone: 23:30 in Rome is 22:30 UTC.
	if !quiet.Allows("warning", "ACTIVE", time.Date(2026, 3, 10, 20, 0, 0, 0, time.UTC)) {
		t.Error("21:00 in Rome is outside 22:00-07:00")
	}
	for _, c := range cases {
		if got := c.p.Allows(c.severity, c.status, c.at); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestPreferencesValidate(t *testing.T) {
	p := Preferences{MinSeverity: "CRITICAL", QuietStart: "23:00", QuietEnd: "06:30", Timezone: "Europe/Rome"}
	if err := p.Validate(); err != nil || p.MinSeverity != "critical" {
		t.Fatalf("%v %+v", err, p)
	}
	for _, bad := range []Preferences{
		{MinSeverity: "urgent"}, {QuietStart: "25:00"}, {QuietEnd: "7"}, {Timezone: "Mars/Olympus"},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

// ── Payload ──────────────────────────────────────────────────────────────

func TestPayload(t *testing.T) {
	at := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)
	p := NewPayload(&Alert{AlarmID: 42, TagAlias: "reactor_temp", Severity: "critical", Status: "ACTIVE",
		Value: 102.3, Threshold: 95, Description: "Temperature exceeded limit", OccurredAt: at})
	if p.Title != "CRITICAL · reactor_temp" || p.URL != "/alarms/42" || p.Tag != "alarm-42" || p.AlarmID != 42 {
		t.Fatalf("%+v", p)
	}
	if p.Body != "Temperature exceeded limit (102.3 / 95)" || p.TS != at.UnixMilli() {
		t.Fatalf("body %q ts %d", p.Body, p.TS)
	}
	if NewPayload(&Alert{AlarmID: 42, TagAlias: "x", Status: "CLEARED"}).Title != "OK · x" {
		t.Error("a cleared alarm says OK")
	}
	sys := NewPayload(&Alert{TagAlias: "sistema/gateway/3", Severity: "critical", Status: "ACTIVE"})
	if sys.URL != "/alarms" || sys.Topic() != "openedge-sistema-gateway-3" {
		t.Errorf("synthetic event: %+v topic %q", sys, sys.Topic())
	}
	long := NewPayload(&Alert{AlarmID: 1, TagAlias: "t", Severity: "info", Description: strings.Repeat("ü", 5000)})
	b, err := long.Encode()
	if err != nil || len(b) > maxPayload {
		t.Fatalf("encoded %d bytes, %v", len(b), err)
	}
	var back Payload
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("not JSON after shortening: %v", err)
	}
	if Urgency("critical") != "high" || Urgency("warning") != "normal" || Urgency("info") != "low" {
		t.Error("urgency")
	}
}

// ── A fake push service ──────────────────────────────────────────────────

// browserKeys is what a browser makes when it subscribes: a P-256 key pair
// and a 16-byte auth secret.
type browserKeys struct {
	priv *ecdh.PrivateKey
	auth []byte
}

func newBrowserKeys(t *testing.T) *browserKeys {
	t.Helper()
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return &browserKeys{priv: priv, auth: auth}
}

func (k *browserKeys) p256dh() string {
	return base64.RawURLEncoding.EncodeToString(k.priv.PublicKey().Bytes())
}
func (k *browserKeys) authB64() string { return base64.RawURLEncoding.EncodeToString(k.auth) }

// decrypt undoes RFC 8291 (aes128gcm) as the browser does.
func (k *browserKeys) decrypt(body []byte) ([]byte, error) {
	if len(body) < 21 {
		return nil, errors.New("short body")
	}
	salt := body[:16]
	rs := binary.BigEndian.Uint32(body[16:20])
	idlen := int(body[20])
	if rs < 18 || len(body) < 21+idlen {
		return nil, errors.New("bad header")
	}
	asPub, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		return nil, fmt.Errorf("server key: %w", err)
	}
	shared, err := k.priv.ECDH(asPub)
	if err != nil {
		return nil, err
	}
	info := append(append([]byte("WebPush: info\x00"), k.priv.PublicKey().Bytes()...), asPub.Bytes()...)
	ikm := make([]byte, 32)
	if _, rerr := io.ReadFull(hkdf.New(sha256.New, shared, k.auth, info), ikm); rerr != nil {
		return nil, rerr
	}
	cek := make([]byte, 16)
	nonce := make([]byte, 12)
	_, _ = io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: aes128gcm\x00")), cek)
	_, _ = io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: nonce\x00")), nonce)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	i := len(plain) - 1
	for i >= 0 && plain[i] == 0 {
		i--
	}
	if i < 0 || plain[i] != 2 {
		return nil, errors.New("no final-record delimiter")
	}
	return plain[:i], nil
}

// received is one push the fake service accepted.
type received struct {
	path    string
	payload Payload
	urgency string
	topic   string
	ttl     string
}

// fakePushService records pushes after checking what a real one checks: the
// VAPID token (ES256 with the key in k=, the audience, the expiry), the
// encoding, and that the body decrypts with the subscription's keys. A path
// ending in /gone answers 410.
type fakePushService struct {
	t      *testing.T
	srv    *httptest.Server
	vapid  string // the server public key it expects
	keys   map[string]*browserKeys
	mu     sync.Mutex
	got    []received
	errors []string
}

func newFakePushService(t *testing.T, vapidPublic string) *fakePushService {
	f := &fakePushService{t: t, vapid: vapidPublic, keys: map[string]*browserKeys{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePushService) subscription(t *testing.T, name string) *Subscription {
	k := newBrowserKeys(t)
	f.mu.Lock()
	f.keys["/push/"+name] = k
	f.mu.Unlock()
	return &Subscription{Endpoint: f.srv.URL + "/push/" + name, P256dh: k.p256dh(), Auth: k.authB64(), DeviceName: name}
}

func (f *fakePushService) fail(format string, a ...interface{}) {
	f.mu.Lock()
	f.errors = append(f.errors, fmt.Sprintf(format, a...))
	f.mu.Unlock()
}

func (f *fakePushService) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if strings.HasSuffix(r.URL.Path, "/gone") {
		w.WriteHeader(http.StatusGone)
		return
	}
	if err := verifyVAPID(r.Header.Get("Authorization"), f.vapid, "http://"+r.Host); err != nil {
		f.fail("%s: VAPID: %v", r.URL.Path, err)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" {
		f.fail("%s: headers %v", r.URL.Path, r.Header)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	k := f.keys[r.URL.Path]
	f.mu.Unlock()
	if k == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	plain, err := k.decrypt(body)
	if err != nil {
		f.fail("%s: %v", r.URL.Path, err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var p Payload
	if err := json.Unmarshal(plain, &p); err != nil {
		f.fail("%s: payload %q: %v", r.URL.Path, plain, err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.got = append(f.got, received{path: r.URL.Path, payload: p, urgency: r.Header.Get("Urgency"),
		topic: r.Header.Get("Topic"), ttl: r.Header.Get("TTL")})
	f.mu.Unlock()
	w.WriteHeader(http.StatusCreated)
}

func (f *fakePushService) received() []received {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.errors) > 0 {
		f.t.Errorf("the push service refused: %v", f.errors)
	}
	return append([]received(nil), f.got...)
}

// verifyVAPID checks "vapid t=<jwt>, k=<key>" per RFC 8292.
func verifyVAPID(header, wantKey, audience string) error {
	rest, ok := strings.CutPrefix(header, "vapid ")
	if !ok {
		return errors.New("not a vapid scheme")
	}
	var token, key string
	for _, part := range strings.Split(rest, ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "t="); ok {
			token = v
		} else if v, ok := strings.CutPrefix(part, "k="); ok {
			key = v
		}
	}
	if key != wantKey {
		return errors.New("k= is not the server's public key")
	}
	pub, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil || len(pub) != 65 {
		return errors.New("bad k=")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return errors.New("not a JWT")
	}
	hdr, _ := base64.RawURLEncoding.DecodeString(parts[0])
	if !strings.Contains(string(hdr), `"ES256"`) {
		return fmt.Errorf("alg: %s", hdr)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return errors.New("bad signature encoding")
	}
	ecPub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pub)
	if err != nil {
		return errors.New("k= not on the curve")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(ecPub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return errors.New("signature does not verify")
	}
	claimsRaw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(claimsRaw, &claims); err != nil {
		return err
	}
	u, _ := url.Parse(audience)
	if claims.Aud != u.Scheme+"://"+u.Host {
		return fmt.Errorf("aud %q, want %q", claims.Aud, audience)
	}
	if exp := time.Unix(claims.Exp, 0); time.Until(exp) <= 0 || time.Until(exp) > 24*time.Hour {
		return fmt.Errorf("exp %v out of (now, now+24h]", exp)
	}
	if !strings.HasPrefix(claims.Sub, "mailto:") && !strings.HasPrefix(claims.Sub, "https:") {
		return fmt.Errorf("sub %q", claims.Sub)
	}
	return nil
}

// TestEncryptionAgainstTheFakeService checks the library's encryption and
// VAPID token against an independent implementation, without a database.
func TestEncryptionAgainstTheFakeService(t *testing.T) {
	priv, pub, _ := webpush.GenerateVAPIDKeys()
	f := newFakePushService(t, pub)
	sub := f.subscription(t, "phone")
	p := NewPayload(&Alert{AlarmID: 7, TagAlias: "pump", Severity: "warning", Status: "ACTIVE", Description: "dry run"})
	body, _ := p.Encode()
	resp, err := webpush.SendNotification(body, &webpush.Subscription{Endpoint: sub.Endpoint,
		Keys: webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth}}, &webpush.Options{
		Subscriber: Subject(), TTL: 60, VAPIDPublicKey: pub, VAPIDPrivateKey: priv, Urgency: "normal", Topic: p.Topic(),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status %d", resp.StatusCode)
	}
	got := f.received()
	if len(got) != 1 || got[0].payload.URL != "/alarms/7" || got[0].topic != "alarm-7" || got[0].urgency != "normal" {
		t.Fatalf("%+v", got)
	}
}
