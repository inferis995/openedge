package db

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/lib/pq"
)

// The drivers talk to devices and parse what they answer, so they are given no
// more of the database than they use: a role of their own, with the rights
// below and none on users, credentials, orders or reports.

// driverRoleSuffix ends the name of the role, which begins with the database's:
// roles belong to the whole PostgreSQL server, and it may hold two OpenEdge.
const driverRoleSuffix = "_openedge_driver"

// DriverRole is the name of the role the drivers of a database connect with.
func DriverRole(database string) string {
	return database[:min(len(database), 63-len(driverRoleSuffix))] + driverRoleSuffix
}

// driverRights is what a driver may do, by table: whole, or some columns of it
// where the others are nobody else's business. TestDriversHaveTheRightsTheyUse
// compares it with the statements in the drivers.
var driverRights = []struct{ table, rights string }{
	// The configuration.
	{"organizations", "SELECT"},
	{"sites", "SELECT"},
	{"areas", "SELECT"},
	{"gateways", "SELECT"},
	{"tags", "SELECT, INSERT"},
	{"alarm_definitions", "SELECT"},
	{"assets", "SELECT"},
	{"asset_tags", "SELECT"},
	{"global_settings", "SELECT"}, // the rows of driverSettings
	{"uns_topic_pins", "SELECT"},
	// What they report.
	{"alarm_events", "SELECT, INSERT, UPDATE"},
	{"tag_history", "SELECT, INSERT"},
	{"audit_logs", "SELECT, INSERT"},
	{"ot_identity_reads", "SELECT, INSERT, UPDATE"},
	{"bacnet_alarms", "SELECT, INSERT, UPDATE"},
	{"bacnet_devices", "SELECT, INSERT, UPDATE"},
	{"bacnet_discovery", "SELECT, INSERT, UPDATE"},
	{"bacnet_objects", "SELECT, INSERT, UPDATE, DELETE"},
	{"bacnet_schedules", "SELECT, INSERT, UPDATE, DELETE"},
	{"bacnet_trendlogs", "SELECT, INSERT, UPDATE, DELETE"},
	{"enip_discovery", "SELECT, INSERT, UPDATE"},
	{"enip_tags", "SELECT, INSERT, UPDATE, DELETE"},
	{"knx_group_seen", "SELECT, INSERT, UPDATE"},
	{"lorawan_devices", "SELECT, INSERT, UPDATE"},
	{"mbus_discovery", "SELECT, INSERT, UPDATE"},
	{"mbus_meters", "SELECT, INSERT, UPDATE"},
	{"opcua_client_identities", "SELECT, INSERT, UPDATE"},
	{"opcua_server_client_certs", "SELECT, INSERT, UPDATE"},
	{"opcua_server_identities", "SELECT, INSERT, UPDATE, DELETE"},
	{"opcua_server_trust", "SELECT, INSERT, UPDATE, DELETE"},
	{"snmp_discovery", "SELECT, INSERT, UPDATE"},
	{"snmp_objects", "SELECT, INSERT, UPDATE, DELETE"},
	{"snmp_traps", "SELECT, INSERT, DELETE"},
	{"sunspec_discovery", "SELECT, INSERT, UPDATE"},
	{"sunspec_models", "SELECT, INSERT, UPDATE, DELETE"},
	{"telecontrol_links", "SELECT, INSERT, UPDATE"},
	{"telecontrol_points", "SELECT, INSERT, UPDATE, DELETE"},
	{"wmbus_keys", "SELECT"},
	{"wmbus_meters", "SELECT, INSERT, UPDATE"},
	// What the triggers of alarm_events, audit_logs and tags do in their name.
	{"alarm_settings", "SELECT"},
	{"alarm_transitions", "SELECT, INSERT"},
	{"audit_chain_heads", "SELECT, INSERT, UPDATE"},
	{"audit_seal_state", "SELECT, UPDATE"},
	{"organization_modules", "SELECT"},
	{"siem_destinations", "SELECT (id, org_id, enabled, categories, min_severity, overflow, dropped_total), UPDATE (dropped_total)"},
	{"siem_queue", "INSERT"},
	{"tag_revisions", "SELECT, INSERT"},
	{"users", "SELECT (id, org_id)"},
}

// driverSettings: of the server's settings, which hold passwords and tokens,
// the drivers' role sees the ones it works with (internal/settings,
// internal/commands). Every other role sees them all, as before.
var driverSettings = []string{
	`ALTER TABLE global_settings ENABLE ROW LEVEL SECURITY`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_policy WHERE polrelid = 'global_settings'::regclass AND polname = 'drivers_see_their_settings') THEN
			CREATE POLICY drivers_see_their_settings ON global_settings USING (current_user NOT LIKE '%\_openedge\_driver'
				OR key IN ('publish_mode', 'retain_last_values', 'rbe_heartbeat_seconds', 'rbe_deadband_percent', 'write_command_max_age_seconds'));
		END IF;
	END $$`,
}

func migrateDriverSettings(ctx context.Context, db Execer) {
	for _, q := range driverSettings {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: the settings the drivers see: %v", err)
		}
	}
}

// grantDrivers gives the drivers' role, where there is one, the rights it does
// not have yet: at the first start all of them, after an upgrade the ones on
// the new tables, after a restore whatever the backup did not know.
func grantDrivers(ctx context.Context, db interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, role string) error {
	var there bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, role).Scan(&there); err != nil || !there {
		return err
	}
	var tables, columns, rights []string
	for _, r := range driverRights {
		for _, right := range splitRights(r.rights) {
			verb, cols, _ := strings.Cut(strings.TrimSpace(right), " (")
			for _, col := range strings.Split(strings.TrimSuffix(cols, ")"), ", ") {
				tables, columns, rights = append(tables, r.table), append(columns, col), append(rights, verb)
			}
		}
	}
	var grants string
	if err := db.QueryRowContext(ctx, `
		SELECT concat_ws('; ',
			CASE WHEN NOT has_schema_privilege($1::name, current_schema(), 'USAGE') THEN format('GRANT USAGE ON SCHEMA %I TO %I', current_schema(), $1::text) END,
			(SELECT string_agg(format('GRANT %s%s ON %s TO %I', verb, CASE WHEN col <> '' THEN format(' (%I)', col) END, t, $1::text), '; ')
				FROM unnest($2::text[], $3::text[], $4::text[]) AS x(t, col, verb)
				WHERE to_regclass(t) IS NOT NULL AND CASE col WHEN '' THEN NOT has_table_privilege($1::name, to_regclass(t), verb)
					ELSE NOT has_column_privilege($1::name, to_regclass(t), col, verb) END),
			(SELECT string_agg(DISTINCT format('GRANT USAGE ON SEQUENCE %s TO %I', d.objid::regclass, $1::text), '; ')
				FROM unnest($2::text[], $4::text[]) AS x(t, verb)
				JOIN pg_depend d ON d.refobjid = to_regclass(t) AND d.classid = 'pg_class'::regclass AND d.deptype = 'a'
				JOIN pg_class s ON s.oid = d.objid
				WHERE verb = 'INSERT' AND CASE s.relkind WHEN 'S' THEN NOT has_sequence_privilege($1::name, s.oid, 'USAGE') END))`,
		role, pq.Array(tables), pq.Array(columns), pq.Array(rights)).Scan(&grants); err != nil {
		return err
	}
	if grants == "" {
		return nil
	}
	if _, err := db.ExecContext(ctx, grants); err != nil {
		return err
	}
	log.Printf("[DB] %s was given the rights the drivers need", role)
	return nil
}

// splitRights cuts at the commas that are not between brackets.
func splitRights(s string) []string {
	depth := 0
	return strings.FieldsFunc(strings.ReplaceAll(s, "), ", ");"), func(r rune) bool {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		return r == ';' || r == ',' && depth == 0
	})
}

// DriverLogin is the name and password the drivers of cfg's database connect
// with. It makes the role the first time; the password follows from the
// server's own, so nothing has to be kept anywhere, and changes with it. The
// caller falls back on its own login when PostgreSQL does not let it make
// roles.
func DriverLogin(ctx context.Context, db *sql.DB, cfg Config) (user, password string, err error) { //nolint:gocritic // a copy is wanted: it is changed below
	role := DriverRole(cfg.Database)
	mac := hmac.New(sha256.New, []byte(cfg.Password))
	_, _ = mac.Write([]byte("openedge driver login " + role))
	password = hex.EncodeToString(mac.Sum(nil))
	cfg.User, cfg.Password = role, password
	if inRecovery(db) {
		return role, password, nil // the primary made it
	}
	conn, err := ownerOf(db).Conn(ctx)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = tx.Rollback() }()
	// One at a time: two servers may start together on one database.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, role); err != nil {
		return "", "", err
	}
	var there bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, role).Scan(&there); err != nil {
		return "", "", err
	}
	verb := "CREATE"
	if there {
		if signsIn(ctx, &cfg) == nil {
			verb = ""
		} else {
			verb = "ALTER"
		}
	}
	if verb != "" {
		if _, err = tx.ExecContext(ctx, fmt.Sprintf(`%s ROLE %s LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD %s`,
			verb, pq.QuoteIdentifier(role), pq.QuoteLiteral(scramVerifier(password)))); err != nil {
			return "", "", err
		}
	}
	if err = grantDrivers(ctx, tx, role); err != nil {
		return "", "", err
	}
	if err = tx.Commit(); err != nil {
		return "", "", err
	}
	return role, password, signsIn(ctx, &cfg)
}

// signsIn tells whether PostgreSQL lets cfg in.
func signsIn(ctx context.Context, cfg *Config) error {
	db, err := Open(cfg.dsn())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return db.PingContext(ctx)
}

// scramVerifier is what PostgreSQL stores of a password (RFC 5803). Made here,
// the password is in no statement, and so in no log of the database.
func scramVerifier(password string) string {
	const rounds = 4096
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return password // PostgreSQL makes the verifier
	}
	sum := func(text string) []byte {
		m := hmac.New(sha256.New, salted)
		_, _ = m.Write([]byte(text))
		return m.Sum(nil)
	}
	stored := sha256.Sum256(sum("Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, b64(salt), b64(stored[:]), b64(sum("Server Key")))
}
