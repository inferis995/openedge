package push

import (
	"crypto/ecdh"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Subscription is what PushSubscription.toJSON() gives in a browser, plus
// the name the user gave the device.
type Subscription struct {
	Endpoint   string `json:"endpoint"`
	P256dh     string `json:"p256dh"`
	Auth       string `json:"auth"`
	DeviceName string `json:"device_name"`
	UserAgent  string `json:"user_agent"`
}

// knownPushServices are the hosts of the browsers' push services. The server
// POSTs to the endpoint a browser hands it, so an endpoint is a URL a user
// chooses: only push services are accepted, or the subscription API would
// let anybody make the server call any address of the plant network.
var knownPushServices = []string{
	"fcm.googleapis.com",                // Chrome, Edge on Android, Opera, Samsung Internet
	"android.googleapis.com",            // older Chrome
	"updates.push.services.mozilla.com", // Firefox
	"push.services.mozilla.com",
	"web.push.apple.com", // Safari, iOS/iPadOS 16.4+ home-screen apps
	".push.apple.com",
	".notify.windows.com", // Edge on Windows
}

// maxEndpointLen bounds what is stored; real endpoints are a few hundred
// characters.
const maxEndpointLen = 2048

// EndpointAllowed says whether the server may send to this endpoint: https
// to a known push service, or a URL under one of the prefixes listed in
// OPENEDGE_PUSH_ALLOWED_ENDPOINTS (comma-separated; a self-hosted push
// service, or the acceptance test's recorder).
func EndpointAllowed(endpoint string) error {
	if len(endpoint) == 0 || len(endpoint) > maxEndpointLen {
		return invalid("endpoint: missing or too long")
	}
	for _, p := range extraPrefixes() {
		if strings.HasPrefix(endpoint, p) {
			return nil
		}
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return invalid("endpoint: must be an https URL of a browser push service")
	}
	if u.Port() != "" && u.Port() != "443" {
		return invalid("endpoint: unexpected port")
	}
	host := strings.ToLower(u.Hostname())
	for _, k := range knownPushServices {
		if strings.HasPrefix(k, ".") {
			if strings.HasSuffix(host, k) {
				return nil
			}
		} else if host == k {
			return nil
		}
	}
	return invalid("endpoint: %s is not a known push service (see OPENEDGE_PUSH_ALLOWED_ENDPOINTS)", host)
}

func extraPrefixes() []string {
	var out []string
	for _, p := range strings.Split(os.Getenv("OPENEDGE_PUSH_ALLOWED_ENDPOINTS"), ",") {
		p = strings.TrimSpace(p)
		// A prefix must name at least scheme://host/ so that "http" alone
		// does not open everything.
		if u, err := url.Parse(p); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && strings.HasSuffix(p, "/") {
			out = append(out, p)
		}
	}
	return out
}

// Validate checks a subscription before it is stored: an allowed endpoint, a
// P-256 public key (65 bytes, uncompressed) and a 16-byte auth secret.
func (s *Subscription) Validate() error {
	s.Endpoint = strings.TrimSpace(s.Endpoint)
	if err := EndpointAllowed(s.Endpoint); err != nil {
		return err
	}
	p, err := decodeB64(s.P256dh)
	if err != nil || len(p) != 65 || p[0] != 4 {
		return invalid("keys.p256dh: not a P-256 public key")
	}
	if _, perr := ecdh.P256().NewPublicKey(p); perr != nil {
		return invalid("keys.p256dh: not a point of P-256")
	}
	a, err := decodeB64(s.Auth)
	if err != nil || len(a) != 16 {
		return invalid("keys.auth: not a 16-byte secret")
	}
	s.DeviceName = clip(strings.TrimSpace(s.DeviceName), 80)
	s.UserAgent = clip(s.UserAgent, 300)
	return nil
}

// clip cuts s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	for n > 0 && !isRuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// ValidationError is a subscription refused for what it says, not for a
// failure of the server.
type ValidationError struct{ msg string }

func (e *ValidationError) Error() string { return e.msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{msg: fmt.Sprintf(format, a...)}
}
