package db

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// configOf is the configuration that opens the database of a DSN.
func configOf(t *testing.T, dsn string) Config {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	return Config{Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pass, Database: strings.TrimPrefix(u.Path, "/"), SkipMigrations: true}
}

// A driver works with what it has the right to, triggers included, and reads
// nobody's password.
func TestTheDriversOwnLogin(t *testing.T) {
	owner, dsn := testDatabase(t)
	baseSchemaIn(t, owner)
	cfg := configOf(t, dsn)
	if err := MigrateOther(cfg); err != nil {
		t.Fatal(err)
	}
	role, password, err := DriverLogin(t.Context(), owner, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mustExec(t, owner, `DROP OWNED BY `+role+`; DROP ROLE `+role) })
	mustExec(t, owner,
		`INSERT INTO organizations (id, name) VALUES (901, 'Prova')`, `INSERT INTO sites (id, name, org_id) VALUES (901, 's', 901)`,
		`INSERT INTO areas (id, name, site_id) VALUES (901, 'a', 901)`,
		`INSERT INTO gateways (id, name, driver_type, area_id, connection_config) VALUES (901, 'g', 'MODBUS_TCP', 901, '{}')`,
		`INSERT INTO tags (id, gateway_id, alias, code, data_type) VALUES (901, 901, 't', '40001', 'REAL')`,
		`INSERT INTO siem_destinations (name, transport, format, host, auth_value_enc) VALUES ('soc', 'syslog_udp', 'cef', 'soc', 'secret')`,
		`INSERT INTO global_settings (key, value) VALUES ('smtp_password', 'secret'), ('publish_mode', 'on_change') ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`)

	own := cfg
	own.User, own.Password = role, password
	db, err := Connect(own)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mustExec(t, db,
		`INSERT INTO audit_logs (user_id, username, action, details, success) VALUES (NULL, 'driver-modbus:901', 'tag.write', '{}', true)`,
		`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time) VALUES (901, 'ACTIVE', 'HIGH', 'high', 'm', now())`,
		`UPDATE alarm_events SET status = 'CLEARED', clear_time = now() WHERE tag_id = 901`,
		`INSERT INTO tag_history (time, tag_id, value) VALUES (now(), 901, 1)`)
	var org, steps, queued int
	var sealed bool
	if err = owner.QueryRowContext(t.Context(), `SELECT (SELECT org_id FROM audit_logs WHERE username = 'driver-modbus:901'),
		(SELECT hash <> '' FROM audit_logs WHERE username = 'driver-modbus:901'), (SELECT count(*) FROM alarm_transitions WHERE tag_id = 901),
		(SELECT count(*) FROM siem_queue)`).Scan(&org, &sealed, &steps, &queued); err != nil || org != 901 || !sealed || steps < 2 || queued < 3 {
		t.Errorf("the triggers did not do their part: organization %d, sealed %v, %d alarm steps, %d events for the SIEM, %v", org, sealed, steps, queued, err)
	}
	for _, q := range []string{
		`SELECT password_hash FROM users`, `SELECT auth_value_enc FROM siem_destinations`, `SELECT * FROM org_mqtt_credentials`, `SELECT * FROM org_api_keys`,
		`DELETE FROM gateways`, `UPDATE gateways SET connection_config = '{}'`, `UPDATE tags SET code = ''`, `DELETE FROM tag_history`, `UPDATE users SET role = 'admin'`, `UPDATE global_settings SET value = ''`, `CREATE TABLE x (id int)`,
	} {
		if _, err = db.ExecContext(t.Context(), q); pgCode(err) != "42501" {
			t.Errorf("%s: %v", q, err)
		}
	}
	var keys string
	if err = db.QueryRowContext(t.Context(), `SELECT string_agg(key, ',') FROM global_settings WHERE key IN ('smtp_password', 'publish_mode')`).Scan(&keys); err != nil || keys != "publish_mode" {
		t.Errorf("the settings a driver sees: %q %v", keys, err)
	}
	var all int
	if err = owner.QueryRowContext(t.Context(), `SELECT count(*) FROM global_settings WHERE key IN ('smtp_password', 'publish_mode')`).Scan(&all); err != nil || all != 2 {
		t.Errorf("the settings the server sees: %d %v", all, err)
	}

	// Again, at the next start; and with another password for the server.
	if again, same, aerr := DriverLogin(t.Context(), owner, cfg); aerr != nil || again != role || same != password {
		t.Errorf("the second time: %s, the same password %v, %v", again, same == password, aerr)
	}
	mustExec(t, owner, `ALTER ROLE `+role+` PASSWORD 'other'`, `REVOKE ALL ON tags FROM `+role)
	if _, _, err = DriverLogin(t.Context(), owner, cfg); err != nil {
		t.Errorf("a login somebody changed is not repaired: %v", err)
	}
	mustExec(t, db, `SELECT id FROM tags`)
}

// Whoever writes a driver's new statement finds out here that the drivers'
// role needs a right for it, and not on a plant.
func TestDriversHaveTheRightsTheyUse(t *testing.T) {
	owner, dsn := testDatabase(t)
	baseSchemaIn(t, owner)
	cfg := configOf(t, dsn)
	if err := MigrateOther(cfg); err != nil {
		t.Fatal(err)
	}
	role, _, err := DriverLogin(t.Context(), owner, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mustExec(t, owner, `DROP OWNED BY `+role+`; DROP ROLE `+role) })

	uses := driverStatements(t)
	for _, want := range []string{"SELECT tags", "INSERT alarm_events", "INSERT snmp_objects", "DELETE enip_tags", "INSERT audit_logs"} {
		if !slices.Contains(uses, want) {
			t.Errorf("the search for statements does not find %s", want)
		}
	}
	for _, use := range uses {
		verb, table, _ := strings.Cut(use, " ")
		var there, may bool
		if err := owner.QueryRowContext(t.Context(), `SELECT to_regclass($2) IS NOT NULL,
			to_regclass($2) IS NOT NULL AND (has_table_privilege($1::name, to_regclass($2), $3)
				OR $3 <> 'DELETE' AND has_any_column_privilege($1::name, to_regclass($2), $3))`, role, table, verb).Scan(&there, &may); err != nil {
			t.Fatal(err)
		}
		if there && !may {
			t.Errorf("a driver does %s on %s: add the right to driverRights", verb, table)
		}
	}
}

var (
	sqlVerb     = regexp.MustCompile(`\b(SELECT|INSERT INTO|UPDATE|DELETE FROM)\b`)
	sqlTable    = regexp.MustCompile(`\b(FROM|JOIN|INSERT INTO|DELETE FROM|UPDATE)\s+([a-z_][a-z0-9_]*)`)
	sqlConflict = regexp.MustCompile(`(?s)INSERT INTO\s+([a-z_]+).*ON CONFLICT.*DO UPDATE`)
)

// driverStatements are the statements in the drivers and in the packages they
// are made of, as "VERB table". This package is left out: a driver uses it only
// to connect.
func driverStatements(t *testing.T) []string {
	t.Helper()
	const module = "github.com/ralph/industrial-edge-middleware/"
	const root = "../../"
	dirs, err := filepath.Glob(root + "services/driver-*")
	if err != nil || len(dirs) < 10 {
		t.Fatalf("drivers: %v %v", dirs, err)
	}
	dirs = slices.DeleteFunc(dirs, func(d string) bool { return strings.HasSuffix(d, "driver-manager") })
	// Work of core-api and of the historian in packages the drivers share.
	notTheirs := []string{root + "internal/uns/sync.go", root + "internal/gatewayhealth/watcher.go",
		root + "internal/tagstore/batch.go", root + "internal/tagstore/change.go", root + "internal/tagstore/history.go", root + "internal/tagstore/remove.go", root + "internal/tagstore/usage.go"}
	uses := map[string]bool{}
	for i := 0; i < len(dirs); i++ {
		files, err := filepath.Glob(dirs[i] + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") || slices.Contains(notTheirs, name) {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range file.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if rel, ok := strings.CutPrefix(path, module); ok && rel != "internal/db" && !slices.Contains(dirs, root+rel) {
					dirs = append(dirs, root+rel)
				}
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					addStatements(uses, lit.Value)
				}
				return true
			})
		}
	}
	return slices.Sorted(maps.Keys(uses))
}

func addStatements(uses map[string]bool, sql string) {
	if !sqlVerb.MatchString(sql) {
		return
	}
	for _, m := range sqlTable.FindAllStringSubmatch(sql, -1) {
		verb, _, _ := strings.Cut(m[1], " ")
		if verb == "FROM" || verb == "JOIN" {
			verb = "SELECT"
		}
		uses[verb+" "+m[2]] = true
	}
	for _, m := range sqlConflict.FindAllStringSubmatch(sql, -1) {
		uses["UPDATE "+m[1]] = true
	}
}
