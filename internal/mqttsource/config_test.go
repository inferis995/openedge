package mqttsource

import (
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig/certtest"
)

func TestConfig(t *testing.T) {
	t.Setenv("MQTT_HOST", "platform")
	t.Setenv("MQTT_PORT", "1899")
	t.Setenv("MQTT_USERNAME", "driver")
	t.Setenv("MQTT_PASSWORD", "secret")
	type m = map[string]interface{}
	for _, c := range []struct {
		name, addr, client, user, suffix string
		connection                       m
	}{
		{"the platform's broker", "platform:1899", "openedge-mqtt-src-7", "driver", "/set", m{}},
		{"a broker of the plant", "plant:1884", "me", "u", "/cmd",
			m{"host": "plant", "port": "1884", "username": "u", "password": "p", "client_id": "me", "write_topic_suffix": "/cmd"}},
		{"encrypted", "plant:8883", "openedge-mqtt-src-7", "", "/set", m{"host": "plant", "tls": true}},
		{"commands on the tag's own topic", "[fe80::1]:1883", "openedge-mqtt-src-7", "", "", m{"host": "fe80::1", "write_topic_suffix": ""}},
	} {
		got, err := ParseConfig(c.connection, 7)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got.Addr != c.addr || got.ClientID != c.client || got.Username != c.user || got.WriteSuffix != c.suffix {
			t.Errorf("%s: %+v", c.name, got)
		}
	}

	certs := certtest.New(t)
	for _, c := range []struct {
		want       string // what the message must name
		connection m
	}{
		{"tls://", m{"host": "tls://plant"}},
		{"port", m{"host": "plant:1883"}},
		{"port", m{"host": "plant", "port": 70000}},
		{"host", m{"username": "u", "password": "p"}},
		{"username", m{"host": "plant", "password": "p"}},
		{"tls", m{"host": "plant", "tls": "yes"}},
		{"set tls to true", m{"host": "plant", "tls_ca": certs.Text("ca.pem")}},
		{"tls_ca", m{"host": "plant", "tls": true, "tls_ca": "ca.pem"}},
		{"tls_private_key", m{"host": "plant", "tls": true, "tls_cert": certs.Text("client.pem")}},
		{"tls_private_key", m{"host": "plant", "tls": true, "tls_cert": certs.Text("client.pem"), "tls_private_key": certs.Text("server.key")}},
		{"write_topic_suffix", m{"host": "plant", "write_topic_suffix": "/#"}},
		{"time_path", m{"host": "plant", "time_path": "a..b"}},
		{"quality_path", m{"host": "plant", "quality_path": "a[x]"}},
		{"decoder", m{"host": "plant", "decoder_script": "function decode(m) { return {} }", "time_path": "ts"}},
		{"preset", m{"host": "plant", "decoder_preset": "unknown"}},
		{"alarms_on_history", m{"host": "plant", "decoder_preset": "mido", "alarms_on_history": "yes"}},
	} {
		if _, err := ParseConfig(c.connection, 7); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v; the message must name %q", c.connection, err, c.want)
		}
	}
}
