package opcua

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestParseConfig(t *testing.T) {
	// What the web interface sends for a new gateway, and for a full one.
	c, err := ParseConfig(map[string]interface{}{"endpoint": " opc.tcp://192.168.1.10 ", "security_mode": "", "security_policy": "", "auth_mode": "",
		"username": "", "password": "", "timeout_ms": ""})
	if err != nil || c.Endpoint != "opc.tcp://192.168.1.10:4840" || c.SecurityMode != ModeNone || c.AuthMode != "Anonymous" || c.Poll ||
		c.Timeout != 5*time.Second || c.NeedsIdentity() {
		t.Errorf("%+v %v", c, err)
	}
	c, err = ParseConfig(map[string]interface{}{"endpoint": "opc.tcp://plc.local:4841/UA/Server", "mode": "poll", "security_mode": "SignAndEncrypt",
		"security_policy": "Basic256Sha256", "auth_mode": "Username", "username": "operator", "password": " x ", "timeout_ms": 2500.0,
		"server_thumbprint": strings.Repeat("ab:", 19) + "ab"})
	if err != nil || c.Endpoint != "opc.tcp://plc.local:4841/UA/Server" || !c.Poll || c.Password != " x " || c.Timeout != 2500*time.Millisecond ||
		!c.NeedsIdentity() {
		t.Errorf("%+v %v", c, err)
	}

	for _, x := range []struct {
		key   string
		value interface{}
		why   string
	}{
		{"endpoint", "", "address is missing"}, {"endpoint", "192.168.1.10:4840", "opc.tcp://192.168.1.10:4840"}, {"endpoint", "http://plc", "opc.tcp://"},
		{"endpoint", "opc.tcp://plc:99999", "from 1 to 65535"}, {"endpoint", "opc.tcp://a:b@plc", "their own fields"}, {"mode", "fast", "subscribe or poll"}, {"security_mode", "Encrypt", "SignAndEncrypt"},
		{"security_policy", "Basic512", "Aes256_Sha256_RsaPss"}, {"auth_mode", "Token", "Anonymous, Username or Certificate"},
		{"auth_mode", "Username", "needs a username"}, {"tls_cert", "-----BEGIN CERTIFICATE-----", "both tls_cert and tls_private_key"}, {"server_thumbprint", "12:34", "40 hexadecimal"},
		{"timeout_ms", "soon", "from 100 to 60000"}, {"timeout_ms", 5, "from 100 to 60000"},
	} {
		m := map[string]interface{}{"endpoint": "opc.tcp://plc"}
		m[x.key] = x.value
		if _, err := ParseConfig(m); err == nil || !strings.Contains(err.Error(), x.why) {
			t.Errorf("%s = %v: %v, want an error with %q", x.key, x.value, err, x.why)
		}
	}
}

func TestAClientCertificateOfYourOwn(t *testing.T) {
	own, err := GenerateIdentity("urn:scada", nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]interface{}{"endpoint": "opc.tcp://plc", "security_mode": "Sign", "tls_cert": string(own.CertPEM()), "tls_private_key": string(own.KeyPEM())}
	c, err := ParseConfig(m)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := ParseIdentityPEM([]byte(c.Cert), []byte(c.Key)); err != nil || !bytes.Equal(id.CertDER, own.CertDER) {
		t.Errorf("the certificate of the settings: %v", err)
	}
	m["tls_private_key"] = "secret.key"
	if _, err := ParseConfig(m); err == nil || !strings.Contains(err.Error(), "tls_private_key") {
		t.Errorf("a key that is not one: %v", err)
	}
}

func TestParseAddress(t *testing.T) {
	for text, want := range map[string]Address{
		"ns=2;s=Line1.Speed":                {ns: 2, id: "s=Line1.Speed"},
		"i=2258":                            {id: "i=2258"},
		"ns=4;i=1042[7]":                    {ns: 4, id: "i=1042[7]", array: "i=1042", index: 7},
		`ns=3;s="DB1"."Levels"[2]`:          {ns: 3, id: `s="DB1"."Levels"[2]`, array: `s="DB1"."Levels"`, index: 2},
		"ns=3;s=A[1][2]":                    {ns: 3, id: "s=A[1][2]", array: "s=A[1]", index: 2},
		"ns=2;s=a;b=c":                      {ns: 2, id: "s=a;b=c"},
		"nsu=http://vendor.com/plc;s=Speed": {uri: "http://vendor.com/plc", id: "s=Speed"},
		"ns=1;g=09087e75-8e5e-499b-954f-f2a9603db28a": {ns: 1, id: "g=09087e75-8e5e-499b-954f-f2a9603db28a"},
		"ns=1;b=aGVsbG8=": {ns: 1, id: "b=aGVsbG8="},
	} {
		if a, err := ParseAddress(" " + text + " "); err != nil || a != want {
			t.Errorf("%s: %+v %v, want %+v", text, a, err, want)
		}
	}
	for text, why := range map[string]string{
		"": "not an OPC UA node", "Line1.Speed": "ns=2;s=Line1.Speed", "ns=2;Line1": "not an OPC UA node", "ns=70000;i=1": "0 to 65535",
		"ns=2;i=abc": "0 to 4294967295", "ns=2;i=4294967296": "0 to 4294967295", "ns=2;g=1234": "GUID", "ns=2;b=%%": "base64",
		"ns=-1;i=3": "not an OPC UA node", "ns=2;s=": "not an OPC UA node", "ns=2;s=" + strings.Repeat("x", 4097): "4096",
	} {
		if err := CheckAddress(text); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%.40s: %v, want an error with %q", text, err, why)
		}
	}
}
