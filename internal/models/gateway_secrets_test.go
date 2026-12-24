package models

import (
	"reflect"
	"testing"
)

func TestConnectionConfigMaskedAndUnmasked(t *testing.T) {
	stored := ConnectionConfig{
		"ip_address": "10.0.0.5", "port": 102.0, "username": "op",
		"password": "s3cret", "broker_password": "b", "write_community": "w", "auth_passphrase": "a", "influx_token": "t",
		"community": "public", "trap_community": "", "writes_enabled": true, "client_key_path": "/certs/client.key",
	}
	masked := stored.Masked()
	for _, k := range []string{"password", "broker_password", "write_community", "auth_passphrase", "influx_token"} {
		if masked[k] != SecretMask {
			t.Errorf("%s is shown: %v", k, masked[k])
		}
	}
	for _, k := range []string{"ip_address", "port", "username", "community", "trap_community", "writes_enabled", "client_key_path"} {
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
	if ConnectionConfig(nil).Masked() != nil {
		t.Error("a nil configuration stays nil")
	}
}
