package db

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// What an installation stored in the clear is encrypted at its next start, once,
// and still reads the same.
func TestStoredSecretsAreSealed(t *testing.T) {
	owner, _ := testDatabase(t)
	for _, q := range []string{
		`CREATE TABLE org_mqtt_credentials (org_id INT, username TEXT, password TEXT, ui_username TEXT, ui_password TEXT)`,
		`CREATE TABLE users (id INT, totp_secret TEXT)`,
		`CREATE TABLE webhooks (id INT, secret TEXT)`,
		`CREATE TABLE user_invites (id INT, token TEXT)`,
		`CREATE TABLE gateways (id INT, connection_config JSONB)`,
		`INSERT INTO gateways VALUES (1, '{"host": "a", "password": "plc", "backup": {"password": "plc2"}}'), (2, '{"host": "b"}'), (3, NULL)`,
		`INSERT INTO org_mqtt_credentials VALUES (1, 'org-1', 'mqtt-1', 'org-1-ui', 'ui-1'), (2, 'org-2', 'mqtt-2', NULL, NULL)`,
		`INSERT INTO users VALUES (1, 'TOTPSECRET'), (2, NULL)`,
		`INSERT INTO webhooks VALUES (1, 'hook')`,
		`INSERT INTO user_invites VALUES (1, 'abc')`,
	} {
		mustExec(t, owner, q)
	}
	run := func() {
		t.Helper()
		conn, err := owner.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		sealSecrets(t.Context(), conn)
	}
	all := func() string {
		t.Helper()
		var out string
		if err := owner.QueryRowContext(t.Context(), `SELECT (SELECT string_agg(concat_ws(',', password, ui_password), ',' ORDER BY org_id) FROM org_mqtt_credentials)
			|| ',' || (SELECT string_agg(totp_secret, ',') FROM users) || ',' || (SELECT secret FROM webhooks) || ',' || (SELECT token FROM user_invites)
			|| ',' || (SELECT string_agg(coalesce(connection_config::text, '-'), ';' ORDER BY id) FROM gateways)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	t.Setenv("ENCRYPTION_KEY", "")
	digest := "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // SHA-256 of "abc"
	before := all()
	run()
	// A digest needs no key; the rest stays as it is.
	if got := all(); got != strings.Replace(before, ",abc,", ","+digest+",", 1) {
		t.Fatalf("without a key to encrypt with: %s", got)
	}

	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	run()
	stored := all()
	var plain []string
	values := strings.Split(stored, ",")
	for _, v := range values[:5] {
		p, err := crypto.Open(v)
		if err != nil || !crypto.Sealed(v) {
			t.Fatalf("%q is not encrypted: %v", v, err)
		}
		plain = append(plain, p)
	}
	if got := strings.Join(plain, ","); got != "mqtt-1,ui-1,mqtt-2,TOTPSECRET,hook" {
		t.Errorf("read back: %s", got)
	}
	if values[5] != digest {
		t.Errorf("the invitation's token: %s", values[5])
	}
	var c models.ConnectionConfig
	if err := owner.QueryRowContext(t.Context(), `SELECT connection_config FROM gateways WHERE id = 1`).Scan(&c); err != nil {
		t.Fatal(err)
	}
	if opened, lost := c.Open(crypto.GatewayKey(1)); c.HasPlainSecrets() || len(lost) > 0 || opened["password"] != "plc" ||
		opened["host"] != "a" || opened["backup"].(map[string]interface{})["password"] != "plc2" {
		t.Errorf("the device's passwords: %v", c)
	}
	run()
	if all() != stored {
		t.Error("a second start changed them again")
	}
}

// Every column that holds a secret is encrypted, hashed, or here with the
// reason why it is not: a new one has to be thought about.
func TestNoSecretIsStoredInTheClear(t *testing.T) {
	owner, dsn := testDatabase(t)
	baseSchemaIn(t, owner)
	if err := MigrateOther(configOf(t, dsn)); err != nil {
		t.Fatal(err)
	}
	known := map[string]string{
		"resource_connectors.secret":         "crypto.Encrypt",
		"erp_connectors.secret":              "crypto.Encrypt",
		"erp_connectors.secret2":             "crypto.Encrypt",
		"mqtt_external_clients.password_enc": "crypto.Encrypt",
		"oidc_providers.client_secret_enc":   "crypto.Encrypt",
		"org_mqtt_forwards.password_enc":     "crypto.Encrypt",
		"push_vapid.private_key":             "crypto.Encrypt",
		"sso_providers.client_secret":        "emptied into oidc_providers at the first start",
		"password_reset_tokens.token":        "digest",
		"user_invites.token":                 "digest",
		"push_subscriptions.auth":            "of a browser's push service, useless without push_vapid.private_key",
	}
	for _, c := range SealedColumns {
		known[c.Table+"."+c.Column] = "crypto.Seal"
	}
	rows, err := owner.QueryContext(t.Context(), `SELECT table_name || '.' || column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND data_type IN ('text', 'character varying', 'jsonb', 'bytea')
		  AND column_name ~ '(secret|password|passphrase|private_key|credential|(^|_)token$|(^|_)auth$|api_key)'
		  AND column_name !~ '(_hash|_classes)$'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := 0
	for rows.Next() {
		var c sql.NullString
		if err = rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		seen++
		if known[c.String] == "" {
			t.Errorf("%s holds a secret in the clear: encrypt it (SealedColumns) or say here why not", c.String)
		}
	}
	if err = rows.Err(); err != nil || seen < 10 {
		t.Fatalf("%d columns, %v", seen, err)
	}
}
