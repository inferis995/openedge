package models

import (
	"reflect"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

func TestConnectionConfigMaskedAndUnmasked(t *testing.T) {
	stored := ConnectionConfig{
		"host": "10.0.0.5", "port": 102.0, "username": "op",
		"password": "s3cret", "broker_password": "b", "write_community": "w", "auth_passphrase": "a", "influx_token": "t",
		"community": "public", "trap_community": "", "writes_enabled": true, "client_key_path": "/certs/client.key",
	}
	masked := stored.Masked()
	for _, k := range []string{"password", "broker_password", "write_community", "auth_passphrase", "influx_token"} {
		if masked[k] != SecretMask {
			t.Errorf("%s is shown: %v", k, masked[k])
		}
	}
	for _, k := range []string{"host", "port", "username", "community", "trap_community", "writes_enabled", "client_key_path"} {
		if masked[k] != stored[k] {
			t.Errorf("%s = %v, want %v", k, masked[k], stored[k])
		}
	}
	if stored["password"] != "s3cret" {
		t.Fatal("masking changed the stored configuration")
	}

	// Saved as it was shown: nothing changes.
	back, missing := masked.Unmask(stored)
	if len(missing) != 0 || !reflect.DeepEqual(back, stored) {
		t.Errorf("round trip = %v (missing %v), want %v", back, missing, stored)
	}
	// One secret changed, one cleared, the others kept.
	masked["password"], masked["broker_password"] = "new", ""
	back, _ = masked.Unmask(stored)
	if back["password"] != "new" || back["broker_password"] != "" || back["write_community"] != "w" {
		t.Errorf("edited = %v", back)
	}
	// A mask with nothing behind it is named, not stored.
	back, missing = ConnectionConfig{"password": SecretMask, "port": 1.0}.Unmask(nil)
	if !reflect.DeepEqual(missing, []string{"password"}) || !reflect.DeepEqual(back, ConnectionConfig{"port": 1.0}) {
		t.Errorf("no stored value: %v, missing %v", back, missing)
	}
	// The second device of a pair has its own.
	stored = ConnectionConfig{"host": "a", "password": "one", "backup": map[string]interface{}{"host": "b", "password": "two"}}
	masked = stored.Masked()
	if second := masked["backup"].(map[string]interface{}); second["password"] != SecretMask || second["host"] != "b" {
		t.Errorf("the second device is shown as %v", second)
	}
	if back, missing = masked.Unmask(stored); len(missing) != 0 || !reflect.DeepEqual(back, stored) {
		t.Errorf("round trip of a pair = %v (missing %v)", back, missing)
	}
	if _, missing = masked.Unmask(ConnectionConfig{"password": "one"}); !reflect.DeepEqual(missing, []string{"backup.password"}) {
		t.Errorf("missing = %v", missing)
	}
	if ConnectionConfig(nil).Masked() != nil {
		t.Error("a nil configuration stays nil")
	}
}

func seal(t *testing.T, key string, c, stored ConnectionConfig) ConnectionConfig {
	t.Helper()
	sealed, err := c.Seal(key, stored)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func connectionWithSecrets() ConnectionConfig {
	return ConnectionConfig{"host": "a", "port": 502.0, "password": "one", "community": "public", "trap_community": "",
		"backup": map[string]interface{}{"host": "b", "password": "two"}}
}

func TestConnectionConfigSealedAndOpened(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	key, plain := crypto.GatewayKey(1), connectionWithSecrets()
	stored := seal(t, key, plain, nil)
	second := stored["backup"].(map[string]interface{})
	for name, v := range map[string]interface{}{"password": stored["password"], "backup.password": second["password"]} {
		if s, _ := v.(string); !crypto.Sealed(s) {
			t.Errorf("%s is stored as %v", name, v)
		}
	}
	if stored["host"] != "a" || stored["port"] != 502.0 || stored["community"] != "public" || stored["trap_community"] != "" || second["host"] != "b" {
		t.Errorf("more than the secrets is encrypted: %v", stored)
	}
	if !plain.HasPlainSecrets() || stored.HasPlainSecrets() || plain["password"] != "one" {
		t.Errorf("plain %v, sealed %v", plain, stored)
	}
	if opened, lost := stored.Open(key); len(lost) != 0 || !reflect.DeepEqual(opened, plain) {
		t.Errorf("opened: %v, lost %v", opened, lost)
	}

	// Without an ENCRYPTION_KEY it is stored as it is.
	if as, err := plain.Seal("", nil); err != nil || !reflect.DeepEqual(as, plain) {
		t.Errorf("without a key: %v, %v", as, err)
	}
	if as, err := ConnectionConfig(nil).Seal(key, nil); err != nil || as != nil {
		t.Errorf("nothing is sealed as %v, %v", as, err)
	}
}

func TestConnectionConfigSealedAgain(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	key, another := crypto.GatewayKey(1), crypto.GatewayKey(2)
	stored := seal(t, key, connectionWithSecrets(), nil)

	// Saved again with another address: the passwords are the same text.
	moved, _ := stored.Open(key)
	moved["host"] = "c"
	if again := seal(t, key, moved, stored); again["password"] != stored["password"] || !reflect.DeepEqual(again["backup"], stored["backup"]) {
		t.Errorf("the same passwords are other texts: %v, %v", again, stored)
	}
	moved["password"] = "new"
	if again := seal(t, key, moved, stored); again["password"] == stored["password"] {
		t.Error("a new password did not replace the old one")
	}

	// Another gateway's key opens nothing, and spoils nothing.
	opened, lost := stored.Open(another)
	if !reflect.DeepEqual(lost, []string{"backup.password", "password"}) || opened["password"] != stored["password"] || opened["host"] != "a" {
		t.Errorf("with another key: %v, lost %v", opened, lost)
	}
	if again, err := opened.Seal(another, stored); err != nil || !reflect.DeepEqual(again, stored) {
		t.Errorf("what was lost is stored as %v, %v", again, err)
	}
}
