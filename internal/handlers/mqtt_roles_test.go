package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt/mqtttest"
)

// schemaDB is a schema of its own on the test database, made with stmts.
func schemaDB(t *testing.T, stmts ...string) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("handlers_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

// fakeDynsec answers the commands of Mosquitto's dynamic-security plugin the
// reconciler uses, on a test broker, as the plugin does.
type fakeDynsec struct {
	mu      sync.Mutex
	clients map[string]*fakeLogin
	roles   map[string]string // name → description
	changes int               // commands that change something: each disconnects the client
}

type fakeLogin struct {
	password string
	text     string
	disabled bool
	roles    map[string]bool
}

func (f *fakeDynsec) wipe() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clients = map[string]*fakeLogin{"core-api": {roles: map[string]bool{"admin": true}}}
	f.roles = map[string]string{"admin": ""}
}

func startFakeDynsec(t *testing.T, b *mqtttest.Broker) *fakeDynsec {
	t.Helper()
	f := &fakeDynsec{}
	f.wipe()
	c := testMQTT(t, b, "dynsec")
	if err := c.Subscribe("$CONTROL/dynamic-security/v1", func(_ string, p []byte) {
		var req struct {
			Commands []map[string]interface{} `json:"commands"`
		}
		_ = json.Unmarshal(p, &req)
		var out []map[string]interface{}
		f.mu.Lock()
		for _, cmd := range req.Commands {
			r := map[string]interface{}{"command": cmd["command"], "correlationData": cmd["correlationData"]}
			data, problem := f.do(cmd)
			if problem != "" {
				r["error"] = problem
			}
			if data != nil {
				r["data"] = data
			}
			out = append(out, r)
		}
		f.mu.Unlock()
		b.Publish("$CONTROL/dynamic-security/v1/response", mustJSON(map[string]interface{}{"responses": out}), false)
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func mustJSON(v interface{}) string { b, _ := json.Marshal(v); return string(b) }

func (f *fakeDynsec) do(cmd map[string]interface{}) (map[string]interface{}, string) { //nolint:gocyclo // one case per command
	str := func(k string) string { s, _ := cmd[k].(string); return s }
	user, role := str("username"), str("rolename")
	c := f.clients[user]
	name := str("command")
	switch name {
	case "listClients":
		var list []map[string]interface{}
		for u, l := range f.clients {
			var roles []map[string]string
			for r := range l.roles {
				roles = append(roles, map[string]string{"rolename": r})
			}
			list = append(list, map[string]interface{}{"username": u, "textdescription": l.text, "disabled": l.disabled, "roles": roles})
		}
		return map[string]interface{}{"clients": list}, ""
	case "listRoles":
		var list []interface{}
		for r, text := range f.roles {
			if cmd["verbose"] == true {
				list = append(list, map[string]interface{}{"rolename": r, "textdescription": text, "acls": []string{}})
				continue
			}
			list = append(list, r)
		}
		return map[string]interface{}{"roles": list}, ""
	case "createRole":
		if _, there := f.roles[role]; there {
			return nil, "Role already exists"
		}
		f.roles[role] = str("textdescription")
		return nil, ""
	case "modifyRole":
		if _, there := f.roles[role]; !there {
			return nil, "Role does not exist"
		}
		f.roles[role] = str("textdescription")
		f.changes++
		return nil, ""
	case "createClient":
		if c != nil {
			return nil, "Client already exists"
		}
		c = &fakeLogin{password: str("password"), text: str("textdescription"), roles: map[string]bool{}}
		for _, r := range cmd["roles"].([]interface{}) {
			c.roles[r.(map[string]interface{})["rolename"].(string)] = true
		}
		f.clients[user] = c
		return nil, ""
	}
	if c == nil {
		return nil, "Client does not exist"
	}
	f.changes++
	switch name {
	case "setClientPassword":
		c.password = str("password")
	case "modifyClient":
		c.text = str("textdescription")
	case "addClientRole":
		if c.roles[role] {
			return nil, "Internal error"
		}
		c.roles[role] = true
	case "removeClientRole":
		delete(c.roles, role)
	case "disableClient", "enableClient":
		c.disabled = name == "disableClient"
	case "deleteClient":
		delete(f.clients, user)
	default:
		return nil, "Unknown command"
	}
	return nil, ""
}

func (f *fakeDynsec) login(user string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.clients[user]
	if c == nil {
		return "missing"
	}
	var roles []string
	for r := range c.roles {
		roles = append(roles, r)
	}
	sort.Strings(roles)
	s := c.password + " " + strings.Join(roles, ",")
	if c.disabled {
		s += " disabled"
	}
	return s
}

func testMQTT(t *testing.T, b *mqtttest.Broker, id string) *mqtt.Client {
	t.Helper()
	c := mqtt.NewClient(mqtt.Config{Host: b.Host, Port: b.Port, ClientID: id, CleanSession: true, AutoReconnect: true,
		KeepAlive: 5 * time.Second, Secondary: true})
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Disconnect(0) })
	return c
}

// The broker's logins come from the database: created where missing (a new
// volume, the other server's broker), with their password, their roles, the
// write grant and the enabled flag; followed when they change; removed when
// the database no longer has them. And left alone when nothing changed, since
// the broker disconnects a login at every change.
func TestMQTTLoginsFollowTheDatabase(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	enc := func(s string) string {
		v, err := crypto.Encrypt(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	db := schemaDB(t,
		`CREATE TABLE organizations (id INT PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id INT PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id INT PRIMARY KEY, site_id INT)`,
		`CREATE TABLE gateways (id INT PRIMARY KEY, area_id INT)`,
		`CREATE TABLE org_mqtt_credentials (org_id INT UNIQUE, username TEXT UNIQUE, password TEXT, ui_username TEXT, ui_password TEXT)`,
		`CREATE TABLE mqtt_external_clients (id SERIAL, org_id INT, username TEXT, password_enc TEXT, enabled BOOL, can_write BOOL)`,
		`INSERT INTO organizations VALUES (1, 'Acme'), (2, 'Beta'), (3, 'Gamma')`,
		// 1: complete. 2: none (made while the broker was down). 3: only the
		// web UI's, which cannot publish.
		`INSERT INTO org_mqtt_credentials VALUES (1, 'org-1', 'edge1', 'org-1-ui', 'ui1'), (3, 'org-3-ui', 'ui3', 'org-3-ui', 'ui3')`,
		`INSERT INTO mqtt_external_clients (org_id, username, password_enc, enabled, can_write) VALUES
			(1, 'org-1-ext-scada-0a0b0c', '`+enc("scada")+`', true, true),
			(1, 'org-1-ext-old-0a0b0d', '`+enc("old")+`', false, false)`)

	b := mqtttest.New(t)
	b.Start()
	broker := startFakeDynsec(t, b)
	core := testMQTT(t, b, "core-api")
	r := NewMQTTRoleReconciler(db, mqtt.NewDynsecClient(core))
	ctx := context.Background()

	check := func(when string, want map[string]string) {
		t.Helper()
		for user, w := range want {
			if got := broker.login(user); got != w {
				t.Errorf("%s: %s is %q, want %q", when, user, got, w)
			}
		}
	}
	cred := func(org int) (user, pass string) {
		t.Helper()
		err := db.QueryRowContext(ctx, `SELECT username, password FROM org_mqtt_credentials WHERE org_id = $1`, org).Scan(&user, &pass)
		if err == nil && !crypto.Sealed(pass) {
			t.Errorf("the password of organization %d is stored in the clear", org)
		}
		if pass, err = crypto.Open(pass); err != nil {
			t.Fatal(err)
		}
		return user, pass
	}

	r.Once(ctx)
	want := map[string]string{
		"org-1": "edge1 org-1-role", "org-1-ui": "ui1 org-1-ui-role",
		"org-1-ext-scada-0a0b0c": "scada org-1-ui-role,org-1-writer-role",
		"org-1-ext-old-0a0b0d":   "old org-1-ui-role disabled",
		"org-3-ui":               "ui3 org-3-ui-role",
	}
	for _, org := range []int{2, 3} {
		user, pass := cred(org)
		if user != fmt.Sprintf("org-%d", org) || pass == "" {
			t.Fatalf("organization %d has login %q", org, user)
		}
		want[user] = pass + fmt.Sprintf(" org-%d-role", org)
	}
	check("a new broker", want)

	r.Once(ctx)
	quiet := broker.changes
	r.Once(ctx)
	if broker.changes != quiet {
		t.Errorf("%d changes on a broker that was right already", broker.changes-quiet)
	}

	// core-api restarts, or the broker does with the same file: nothing to do.
	again := NewMQTTRoleReconciler(db, mqtt.NewDynsecClient(core))
	again.Once(ctx)
	if broker.changes != quiet {
		t.Errorf("%d changes after a restart that changed nothing", broker.changes-quiet)
	}

	// It comes back with an older file: a password from before it was changed,
	// a role with the grants of then.
	broker.mu.Lock()
	broker.clients["org-1"].password, broker.clients["org-1"].text = "leaked", "OpenEdge of the leaked one"
	broker.roles["org-1-role"] = "OpenEdge of the old grants"
	right := broker.roles["org-1-ui-role"]
	broker.mu.Unlock()
	r.fresh = true // as a connection leaves it
	r.Once(ctx)
	check("after an older file", want)
	if broker.roles["org-1-role"] == "OpenEdge of the old grants" || broker.roles["org-1-ui-role"] != right {
		t.Errorf("roles after an older file: %v", broker.roles)
	}
	if n := broker.changes - quiet; n != 3 {
		t.Errorf("%d changes to put one password and one role right, not 3", n)
	}

	// The volume is lost.
	broker.wipe()
	r.Once(ctx)
	check("after the broker lost everything", want)

	// Changed on the other server, then revoked.
	if _, err := db.ExecContext(ctx, `UPDATE mqtt_external_clients SET password_enc = $1, can_write = false WHERE username = 'org-1-ext-scada-0a0b0c'`, enc("new")); err != nil {
		t.Fatal(err)
	}
	r.Once(ctx)
	check("after a change", map[string]string{"org-1-ext-scada-0a0b0c": "new org-1-ui-role"})
	if _, err := db.ExecContext(ctx, `DELETE FROM mqtt_external_clients; DELETE FROM org_mqtt_credentials WHERE org_id = 3; DELETE FROM organizations WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	broker.mu.Lock()
	broker.clients["scada-by-hand"] = &fakeLogin{password: "x"}
	broker.mu.Unlock()
	r.Once(ctx)
	r.Once(ctx)
	check("after revoking", map[string]string{
		"org-1-ext-scada-0a0b0c": "missing", "org-3": "missing", "org-3-ui": "missing",
		"org-1": "edge1 org-1-role", "scada-by-hand": "x ", "core-api": " admin",
	})
}

// The database is restored on a server with another ENCRYPTION_KEY. What the
// broker knows goes on working, so that the edge boxes in the field are not left
// outside; what it does not know is made again, and the web UI's always is.
func TestMQTTLoginsStoredWithAnotherKey(t *testing.T) {
	seal := func(s string) string {
		t.Helper()
		v, err := crypto.Seal(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	t.Setenv("ENCRYPTION_KEY", testKey)
	db := schemaDB(t,
		`CREATE TABLE organizations (id INT PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id INT PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id INT PRIMARY KEY, site_id INT)`,
		`CREATE TABLE gateways (id INT PRIMARY KEY, area_id INT)`,
		`CREATE TABLE org_mqtt_credentials (org_id INT UNIQUE, username TEXT UNIQUE, password TEXT, ui_username TEXT, ui_password TEXT)`,
		`CREATE TABLE mqtt_external_clients (id SERIAL, org_id INT, username TEXT, password_enc TEXT, enabled BOOL, can_write BOOL)`,
		`INSERT INTO organizations VALUES (1, 'Acme'), (2, 'Beta')`,
		`INSERT INTO org_mqtt_credentials VALUES (1, 'org-1', '`+seal("edge1")+`', 'org-1-ui', '`+seal("ui1")+`')`)
	b := mqtttest.New(t)
	b.Start()
	broker := startFakeDynsec(t, b)
	core := testMQTT(t, b, "core-api")
	NewMQTTRoleReconciler(db, mqtt.NewDynsecClient(core)).Once(t.Context())
	if got := broker.login("org-1"); got != "edge1 org-1-role" {
		t.Fatalf("org-1 is %q", got)
	}
	stored := func() (pass, ui string) {
		t.Helper()
		if err := db.QueryRowContext(t.Context(), `SELECT password, ui_password FROM org_mqtt_credentials WHERE org_id = 1`).Scan(&pass, &ui); err != nil {
			t.Fatal(err)
		}
		return pass, ui
	}
	was, _ := stored()

	t.Setenv("ENCRYPTION_KEY", anotherKey)
	r := NewMQTTRoleReconciler(db, mqtt.NewDynsecClient(core))
	r.Once(t.Context())
	if got := broker.login("org-1"); got != "edge1 org-1-role" {
		t.Errorf("the boxes' login was changed under them: %q", got)
	}
	pass, ui := stored()
	if pass != was {
		t.Error("their password was replaced: with the first key back it could be read again")
	}
	plain, err := crypto.Open(ui)
	if err != nil || broker.login("org-1-ui") != plain+" org-1-ui-role" {
		t.Errorf("the web UI's login: %q on the broker, %q stored (%v)", broker.login("org-1-ui"), plain, err)
	}
	if r.lastErr["organization 1"] == "" {
		t.Error("nobody is told")
	}

	// The broker's file is lost too: nothing is left that knows the password.
	broker.wipe()
	r.Once(t.Context())
	pass, _ = stored()
	plain, err = crypto.Open(pass)
	if err != nil || plain == "edge1" || broker.login("org-1") != plain+" org-1-role" {
		t.Errorf("a new broker: %q on it, %q stored (%v)", broker.login("org-1"), plain, err)
	}
}
