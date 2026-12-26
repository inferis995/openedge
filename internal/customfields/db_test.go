package customfields_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the record
// tables the engine adds its column to (the shape it needs: id, org_id, a
// code, a state, a date), then runs the migration twice (it must be
// idempotent). Organizations 1 (Acme) and 2 (Rival).
func testDB(t *testing.T) *sql.DB {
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
	schema := fmt.Sprintf("cf_test_%d", time.Now().UnixNano())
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
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema+",public")
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE production_orders (id BIGSERIAL PRIMARY KEY, org_id INT, code TEXT, item TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'planned', created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE lots (id BIGSERIAL PRIMARY KEY, org_id INT, code TEXT, item TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'available', created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateCustomFields(ctx, conn)
	db.MigrateCustomFields(ctx, conn)
	return conn
}

func mustExec(t *testing.T, conn *sql.DB, q string, args ...interface{}) {
	t.Helper()
	if _, err := conn.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func create(t *testing.T, s *customfields.Service, org int, d customfields.Definition) *customfields.Definition { //nolint:gocritic // hugeParam: a literal per call
	t.Helper()
	out, err := s.Create(context.Background(), org, &d, "test")
	if err != nil {
		t.Fatalf("create %s: %v", d.Key, err)
	}
	return out
}

func TestDBDefinitionsLifecycle(t *testing.T) { //nolint:gocyclo // a definition's life, step by step
	conn := testDB(t)
	ctx := context.Background()
	s := customfields.New(conn)
	colore := create(t, s, 1, customfields.Definition{Entity: customfields.ProductionOrder, Key: "colore", Label: "Colore", Type: customfields.TypeChoice,
		Options: []customfields.Option{{Value: "rosso", Label: "Rosso", Color: "#dc2626"}, {Value: "blu", Label: "Blu"}}})
	peso := create(t, s, 1, customfields.Definition{Entity: customfields.ProductionOrder, Key: "peso", Label: "Peso", Type: customfields.TypeNumber, Unit: "kg"})
	if colore.Version != 1 || peso.Position <= colore.Position {
		t.Fatalf("versions and positions: %+v %+v", colore, peso)
	}
	// A key once: taken, then refused again.
	if _, err := s.Create(ctx, 1, &customfields.Definition{Entity: customfields.ProductionOrder, Key: "colore", Label: "X", Type: customfields.TypeText}, "t"); !isConflict(err) {
		t.Fatalf("second colore: %v", err)
	}
	// A record with values.
	mustExec(t, conn, `INSERT INTO production_orders (org_id, code) VALUES (1, 'OP-1'), (1, 'OP-2')`)
	if _, err := s.Set(ctx, 1, customfields.ProductionOrder, customfields.SystemActor, 1, map[string]interface{}{"colore": "Rosso", "peso": "12,5"}); err != nil {
		t.Fatal(err)
	}
	// The trigger keeps the typed copy.
	var num float64
	var txt string
	if err := conn.QueryRowContext(context.Background(), `SELECT num FROM custom_field_values WHERE entity = 'production_order' AND record_id = 1 AND key = 'peso'`).Scan(&num); err != nil || num != 12.5 {
		t.Fatalf("typed number: %v %v", num, err)
	}
	if err := conn.QueryRowContext(context.Background(), `SELECT txt FROM custom_field_values WHERE entity = 'production_order' AND record_id = 1 AND key = 'colore'`).Scan(&txt); err != nil || txt != "rosso" {
		t.Fatalf("typed text: %v %v", txt, err)
	}
	// Renaming keeps the key and the data; the version counts it.
	colore.Label = "Colore finitura"
	up, err := s.Update(ctx, 1, colore.ID, colore, colore.Version, "test")
	if err != nil || up.Key != "colore" || up.Version != 2 {
		t.Fatalf("rename: %+v %v", up, err)
	}
	vals, _, err := s.Values(ctx, 1, customfields.ProductionOrder, customfields.RoleUser, 1)
	if err != nil || vals["colore"] != "rosso" {
		t.Fatalf("values after rename: %v %v", vals, err)
	}
	// An edit over an older version is refused.
	if _, err = s.Update(ctx, 1, colore.ID, colore, 1, "test"); !isConflict(err) {
		t.Fatalf("stale version: %v", err)
	}
	// The key never changes; the type does not while records have a value.
	k := *up
	k.Key = "color"
	if _, err = s.Update(ctx, 1, colore.ID, &k, 0, "test"); err == nil {
		t.Fatal("key changed")
	}
	ty := *peso
	ty.Type = customfields.TypeText
	if _, err = s.Update(ctx, 1, peso.ID, &ty, 0, "test"); !isConflict(err) {
		t.Fatalf("type changed with values: %v", err)
	}
	// Usage before deleting.
	if n, uerr := s.Usage(ctx, 1, colore.ID); uerr != nil || n != 1 {
		t.Fatalf("usage %d %v", n, uerr)
	}
	// Soft delete: gone from the lists and the readers, kept in the record.
	if err = s.Delete(ctx, 1, colore.ID, "test"); err != nil {
		t.Fatal(err)
	}
	defs, _ := s.Definitions(ctx, 1, customfields.ProductionOrder, false)
	if len(defs) != 1 || defs[0].Key != "peso" {
		t.Fatalf("after delete: %+v", defs)
	}
	vals, _, _ = s.Values(ctx, 1, customfields.ProductionOrder, customfields.RoleAdmin, 1)
	if _, ok := vals["colore"]; ok {
		t.Fatal("a deleted field is still read")
	}
	var raw []byte
	_ = conn.QueryRowContext(context.Background(), `SELECT custom FROM production_orders WHERE id = 1`).Scan(&raw)
	if !strings.Contains(string(raw), `"colore": "rosso"`) && !strings.Contains(string(raw), `"colore":"rosso"`) {
		t.Fatalf("the value was not kept: %s", raw)
	}
	// Writing the record leaves the deleted field's value alone.
	if _, err = s.Set(ctx, 1, customfields.ProductionOrder, customfields.SystemActor, 1, map[string]interface{}{"peso": 13}); err != nil {
		t.Fatal(err)
	}
	// Its key is not free: restore it.
	_, err = s.Create(ctx, 1, &customfields.Definition{Entity: customfields.ProductionOrder, Key: "colore", Label: "Nuovo", Type: customfields.TypeText}, "t")
	if !isConflict(err) || !strings.Contains(err.Error(), "restore") {
		t.Fatalf("deleted key reused: %v", err)
	}
	all, _ := s.Definitions(ctx, 1, customfields.ProductionOrder, true)
	if len(all) != 2 || all[1].DeletedAt == nil {
		t.Fatalf("with deleted: %+v", all)
	}
	if _, err = s.Restore(ctx, 1, colore.ID, "test"); err != nil {
		t.Fatal(err)
	}
	vals, _, _ = s.Values(ctx, 1, customfields.ProductionOrder, customfields.RoleAdmin, 1)
	if vals["colore"] != "rosso" || vals["peso"] != 13.0 {
		t.Fatalf("restored values: %v", vals)
	}
	// History: create, update, delete, restore.
	hist, err := s.History(ctx, 1, colore.ID)
	if err != nil || len(hist) != 4 || hist[0].Action != "restore" || hist[3].Action != "create" {
		t.Fatalf("history: %+v %v", hist, err)
	}
	var snap customfields.Definition
	_ = json.Unmarshal(hist[2].Snapshot, &snap)
	if snap.Label != "Colore finitura" {
		t.Fatalf("snapshot: %+v", snap)
	}
	// Order: exactly the active fields.
	defs, err = s.Reorder(ctx, 1, customfields.ProductionOrder, []int64{colore.ID, peso.ID})
	if err != nil || defs[0].Key != "colore" {
		t.Fatalf("reorder: %+v %v", defs, err)
	}
	if _, err := s.Reorder(ctx, 1, customfields.ProductionOrder, []int64{colore.ID}); err == nil {
		t.Fatal("partial order accepted")
	}
	// The record deleted: its typed values go with it.
	mustExec(t, conn, `DELETE FROM production_orders WHERE id = 1`)
	var n int
	_ = conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM custom_field_values WHERE entity = 'production_order' AND record_id = 1`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d values left of a deleted record", n)
	}
}

func isConflict(err error) bool {
	var c *customfields.ConflictError
	return errors.As(err, &c)
}

func TestDBOrganizationsApart(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	s := customfields.New(conn)
	d := create(t, s, 1, customfields.Definition{Entity: customfields.Lot, Key: "scadenza", Label: "Scadenza", Type: customfields.TypeDate})
	create(t, s, 1, customfields.Definition{Entity: customfields.ProductionOrder, Key: "lotto", Label: "Lotto", Type: customfields.TypeLink,
		LinkEntity: customfields.Lot})
	mustExec(t, conn, `INSERT INTO lots (org_id, code) VALUES (1, 'L-A'), (2, 'L-B')`)
	mustExec(t, conn, `INSERT INTO production_orders (org_id, code) VALUES (1, 'OP-A'), (2, 'OP-B')`)
	// Organization 2 sees none of 1's fields.
	if defs, _ := s.Definitions(ctx, 2, customfields.Lot, true); len(defs) != 0 {
		t.Fatalf("org 2 sees %+v", defs)
	}
	if _, err := s.Get(ctx, 2, d.ID); !errors.Is(err, customfields.ErrNotFound) {
		t.Fatalf("org 2 read a definition: %v", err)
	}
	if err := s.Delete(ctx, 2, d.ID, "x"); !errors.Is(err, customfields.ErrNotFound) {
		t.Fatalf("org 2 deleted a definition: %v", err)
	}
	// Nor writes 1's records; nor has fields of its own to write.
	if _, err := s.Set(ctx, 2, customfields.Lot, customfields.SystemActor, 1, map[string]interface{}{"scadenza": "2026-01-01"}); !errors.Is(err, customfields.ErrNotFound) {
		t.Fatalf("org 2 wrote org 1's lot: %v", err)
	}
	if _, err := s.Set(ctx, 2, customfields.Lot, customfields.SystemActor, 2, map[string]interface{}{"scadenza": "2026-01-01"}); err == nil {
		t.Fatal("org 2 wrote a field it has not got")
	}
	// A link reaches only the organization's records, by id or by code.
	if _, err := s.Set(ctx, 1, customfields.ProductionOrder, customfields.SystemActor, 1, map[string]interface{}{"lotto": 2}); err == nil {
		t.Fatal("org 1 linked org 2's lot")
	}
	if _, err := s.Set(ctx, 1, customfields.ProductionOrder, customfields.SystemActor, 1, map[string]interface{}{"lotto": "L-B"}); err == nil {
		t.Fatal("org 1 linked org 2's lot by code")
	}
	vals, err := s.Set(ctx, 1, customfields.ProductionOrder, customfields.SystemActor, 1, map[string]interface{}{"lotto": "l-a"})
	if err != nil || vals["lotto"] != int64(1) {
		t.Fatalf("link by code: %v %v", vals, err)
	}
	if list, _ := s.LinkLookup(ctx, 2, customfields.Lot, "L-", nil, "TRUE"); len(list) != 1 || list[0].Label != "L-B" {
		t.Fatalf("org 2 lookup: %+v", list)
	}
	// The typed copy is per organization: org 2's filters cannot reach it.
	var n int
	_ = conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM custom_field_values WHERE org_id = 2`).Scan(&n)
	if n != 0 {
		t.Fatalf("org 2 has %d values", n)
	}
	// A switched-off module: its entity's values are not written.
	mustExec(t, conn, `INSERT INTO organization_modules VALUES (1, 'traceability', false)`)
	var off *customfields.ModuleOffError
	if _, err := s.Set(ctx, 1, customfields.Lot, customfields.SystemActor, 1, map[string]interface{}{"scadenza": "2026-01-01"}); !errors.As(err, &off) {
		t.Fatalf("module off: %v", err)
	}
}

// listOrders runs a list the way the MES store does, with the engine's clause.
func listOrders(t *testing.T, conn *sql.DB, defs []customfields.Definition, role string, v url.Values, q string) []string {
	t.Helper()
	cl, err := customfields.Build(defs, role, customfields.ProductionOrder, "o", "$1", 3, customfields.ParseQuery(v, q))
	if err != nil {
		t.Fatal(err)
	}
	search := `$2 = '' OR o.code ILIKE '%' || $2 || '%'`
	if cl.Search != "" {
		search += " OR " + cl.Search
	}
	order := "o.code"
	if cl.Order != "" {
		order = cl.Order + ", o.code"
	}
	rows, err := conn.QueryContext(context.Background(), `SELECT o.code FROM production_orders o WHERE o.org_id = $1 AND (`+search+`)`+cl.Where+` ORDER BY `+order,
		append([]interface{}{1, q}, cl.Args...)...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var c string
		_ = rows.Scan(&c)
		out = append(out, c)
	}
	return out
}

func TestDBFiltersSortAndSearch(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	s := customfields.New(conn)
	opts := []customfields.Option{{Value: "rosso", Label: "Rosso"}, {Value: "verde", Label: "Verde"}, {Value: "blu", Label: "Blu"}}
	for _, d := range []customfields.Definition{
		{Key: "colore", Label: "Colore", Type: customfields.TypeChoice, Options: opts},
		{Key: "peso", Label: "Peso", Type: customfields.TypeNumber},
		{Key: "cliente", Label: "Cliente", Type: customfields.TypeText},
		{Key: "consegna", Label: "Consegna", Type: customfields.TypeDate},
		{Key: "urgente", Label: "Urgente", Type: customfields.TypeBoolean},
		{Key: "finiture", Label: "Finiture", Type: customfields.TypeMultiChoice, Options: opts},
		{Key: "margine", Label: "Margine", Type: customfields.TypeNumber, VisibleRoles: []string{customfields.RoleAdmin}},
	} {
		d.Entity = customfields.ProductionOrder
		create(t, s, 1, d)
	}
	rows := []map[string]interface{}{
		{"colore": "rosso", "peso": 5, "cliente": "Ferrari SpA", "consegna": "2026-03-01", "urgente": true, "finiture": []string{"rosso", "blu"}, "margine": 0.3},
		{"colore": "verde", "peso": 15, "cliente": "Barilla", "consegna": "2026-04-15", "urgente": false},
		{"colore": "blu", "peso": 25.5, "cliente": "Ferrero", "finiture": []string{"verde"}},
		{},
	}
	for i, r := range rows {
		mustExec(t, conn, `INSERT INTO production_orders (org_id, code) VALUES (1, $1)`, fmt.Sprintf("OP-%d", i+1))
		if len(r) > 0 {
			if _, err := s.Set(ctx, 1, customfields.ProductionOrder, customfields.SystemActor, int64(i+1), r); err != nil {
				t.Fatal(err)
			}
		}
	}
	mustExec(t, conn, `INSERT INTO production_orders (org_id, code, custom) VALUES (2, 'RIVAL', '{"colore": "rosso", "cliente": "Ferrari SpA"}')`)
	defs, _ := s.Definitions(ctx, 1, customfields.ProductionOrder, false)
	for _, c := range []struct {
		v    url.Values
		q    string
		want string
	}{
		{url.Values{"cf.colore": {"rosso"}}, "", "OP-1"},
		{url.Values{"cf.colore": {"Rosso|blu"}}, "", "OP-1,OP-3"},
		{url.Values{"cf.peso.min": {"10"}}, "", "OP-2,OP-3"},
		{url.Values{"cf.peso.min": {"10"}, "cf.peso.max": {"20"}}, "", "OP-2"},
		{url.Values{"cf.peso": {"25,5"}}, "", "OP-3"},
		{url.Values{"cf.cliente": {"ferr"}}, "", "OP-1,OP-3"},
		{url.Values{"cf.consegna.min": {"2026-03-15"}}, "", "OP-2"},
		{url.Values{"cf.urgente": {"true"}}, "", "OP-1"},
		{url.Values{"cf.urgente": {"false"}}, "", "OP-2,OP-3,OP-4"},
		{url.Values{"cf.finiture": {"verde"}}, "", "OP-3"},
		{url.Values{"cf.cliente.has": {"0"}}, "", "OP-4"},
		{url.Values{"sort": {"cf.peso"}}, "", "OP-1,OP-2,OP-3,OP-4"},
		{url.Values{"sort": {"-cf.peso"}}, "", "OP-3,OP-2,OP-1,OP-4"},
		{url.Values{"sort": {"cf.colore"}}, "", "OP-1,OP-2,OP-3,OP-4"},
		{url.Values{"sort": {"-cf.cliente"}}, "", "OP-3,OP-1,OP-2,OP-4"},
		{url.Values{}, "barilla", "OP-2"},
		{url.Values{}, "OP-4", "OP-4"},
	} {
		got := strings.Join(listOrders(t, conn, defs, customfields.RoleUser, c.v, c.q), ",")
		if got != c.want {
			t.Errorf("%v %q: %s, want %s", c.v, c.q, got, c.want)
		}
	}
	// An administrator filters on the admins' field; a user cannot.
	if got := strings.Join(listOrders(t, conn, defs, customfields.RoleAdmin, url.Values{"cf.margine.min": {"0.1"}}, ""), ","); got != "OP-1" {
		t.Errorf("admin filter: %s", got)
	}
}

// explain answers a query's plan with the sequential scans switched off on
// its connection: whether the planner can answer it from the indexes.
func explain(t *testing.T, conn *sql.DB, q string, args ...interface{}) string {
	t.Helper()
	ctx := context.Background()
	c, err := conn.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err = c.ExecContext(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = c.ExecContext(ctx, `RESET enable_seqscan`) }()
	rows, err := c.QueryContext(ctx, `EXPLAIN `+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var line string
		_ = rows.Scan(&line)
		b.WriteString(line + "\n")
	}
	return b.String()
}

func TestDBFiltersUseTheIndexes(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	s := customfields.New(conn)
	for _, d := range []customfields.Definition{
		{Key: "colore", Label: "Colore", Type: customfields.TypeChoice, Options: []customfields.Option{{Value: "rosso"}, {Value: "blu"}}},
		{Key: "peso", Label: "Peso", Type: customfields.TypeNumber},
		{Key: "cliente", Label: "Cliente", Type: customfields.TypeText},
	} {
		d.Entity = customfields.ProductionOrder
		create(t, s, 1, d)
	}
	mustExec(t, conn, `INSERT INTO production_orders (org_id, code, custom)
		SELECT 1, 'OP-' || g, jsonb_build_object('colore', CASE WHEN g % 2 = 0 THEN 'rosso' ELSE 'blu' END, 'peso', g, 'cliente', 'Cliente ' || g)
		FROM generate_series(1, 2000) g`)
	mustExec(t, conn, `ANALYZE production_orders`)
	mustExec(t, conn, `ANALYZE custom_field_values`)
	defs, _ := s.Definitions(ctx, 1, customfields.ProductionOrder, false)
	plan := func(v url.Values, q string) string {
		cl, err := customfields.Build(defs, customfields.RoleAdmin, customfields.ProductionOrder, "o", "$1", 2, customfields.ParseQuery(v, q))
		if err != nil {
			t.Fatal(err)
		}
		where := cl.Where
		if cl.Search != "" {
			where += " AND " + cl.Search
		}
		return explain(t, conn, `SELECT o.id FROM production_orders o WHERE o.org_id = $1`+where, append([]interface{}{1}, cl.Args...)...)
	}
	for _, c := range []struct {
		name  string
		v     url.Values
		q     string
		index string
	}{
		{"equality on a choice", url.Values{"cf.colore": {"rosso"}}, "", "idx_production_orders_custom"},
		{"range on a number", url.Values{"cf.peso.min": {"100"}, "cf.peso.max": {"200"}}, "", "idx_cf_values_num"},
		{"contains in a text", url.Values{"cf.cliente": {"ente 12"}}, "", "idx_cf_values_"},
		{"search", url.Values{}, "ente 77", "idx_cf_values_"},
	} {
		p := plan(c.v, c.q)
		if !strings.Contains(p, c.index) {
			t.Errorf("%s: no %s in the plan:\n%s", c.name, c.index, p)
		}
	}
}

func TestDBCSVExportImport(t *testing.T) { //nolint:gocyclo // an export and an import, line by line
	conn := testDB(t)
	ctx := context.Background()
	s := customfields.New(conn)
	for _, d := range []customfields.Definition{
		{Key: "scadenza", Label: "Scadenza", LabelEn: "Expiry", Type: customfields.TypeDate},
		{Key: "allergeni", Label: "Allergeni", Type: customfields.TypeMultiChoice, Options: []customfields.Option{{Value: "latte", Label: "Latte"}, {Value: "uova", Label: "Uova"}}},
		{Key: "temperatura", Label: "Temperatura", Type: customfields.TypeNumber, Unit: "°C", Decimals: intp(1)},
		{Key: "riservato", Label: "Riservato", Type: customfields.TypeText, VisibleRoles: []string{customfields.RoleAdmin}},
	} {
		d.Entity = customfields.Lot
		create(t, s, 1, d)
	}
	mustExec(t, conn, `INSERT INTO lots (org_id, code) VALUES (1, 'L-1'), (1, 'L-2'), (2, 'L-1')`)
	if _, err := s.Set(ctx, 1, customfields.Lot, customfields.SystemActor, 1, map[string]interface{}{"scadenza": "2026-05-01",
		"allergeni": "latte|uova", "temperatura": 4, "riservato": "segreto"}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	n, err := s.ExportCSV(ctx, 1, customfields.Lot, customfields.RoleUser, "it", customfields.Query{}, &buf)
	if err != nil || n != 2 {
		t.Fatalf("export: %d %v", n, err)
	}
	out := buf.String()
	for _, want := range []string{"id;code;Scadenza;Allergeni;Temperatura", "1;L-1;01/05/2026;Latte | Uova;4,0"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "segreto") || strings.Contains(out, "Riservato") {
		t.Error("a user's export carries an admins' field")
	}
	// Import: by code, labels in either language, Italian numbers; an
	// empty cell clears; a bad line is reported, the others are written.
	csv := "codice;Expiry;allergeni;temperatura\nL-1;;Uova;\"3,5\"\nL-2;31/12/2026;latte;8\nL-9;01/01/2027;;\nL-2;domani;;\n"
	res, err := s.ImportCSV(ctx, 1, customfields.Lot, customfields.Actor{Role: customfields.RoleUser}, strings.NewReader(csv), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 2 || len(res.Errors) != 2 || res.Errors[0].Line != 4 || res.Errors[1].Line != 5 || res.Errors[1].Fields[0].Key != "scadenza" {
		t.Fatalf("import: %+v", res)
	}
	vals, _, _ := s.Values(ctx, 1, customfields.Lot, customfields.RoleAdmin, 1)
	if _, ok := vals["scadenza"]; ok || vals["temperatura"] != 3.5 || vals["riservato"] != "segreto" {
		t.Fatalf("L-1 after import: %v", vals)
	}
	vals, _, _ = s.Values(ctx, 1, customfields.Lot, customfields.RoleAdmin, 2)
	if vals["scadenza"] != "2026-12-31" {
		t.Fatalf("L-2 after import: %v", vals)
	}
	// Organization 2's L-1 was not touched.
	var raw string
	_ = conn.QueryRowContext(context.Background(), `SELECT custom::text FROM lots WHERE org_id = 2`).Scan(&raw)
	if raw != "{}" {
		t.Fatalf("org 2's lot: %s", raw)
	}
	// A creator makes the records the organization has not got.
	created := 0
	res, err = s.ImportCSV(ctx, 1, customfields.Lot, customfields.SystemActor, strings.NewReader("code;scadenza\nL-NEW;2027-01-01\n"),
		func(ctx context.Context, code string, cells map[string]string, custom map[string]interface{}) (int64, error) {
			created++
			if code != "L-NEW" || custom["scadenza"] != "2027-01-01" {
				t.Errorf("creator got %s %v", code, custom)
			}
			return 99, nil
		})
	if err != nil || res.Created != 1 || created != 1 {
		t.Fatalf("create on import: %+v %v", res, err)
	}
}

func TestDBPresets(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	s := customfields.New(conn)
	res, err := s.ApplyPreset(ctx, 1, "plastics", "test")
	if err != nil || len(res.Created) != 5 {
		t.Fatalf("plastics: %+v %v", res, err)
	}
	// Twice: nothing overwritten.
	res, err = s.ApplyPreset(ctx, 1, "plastics", "test")
	if err != nil || len(res.Created) != 0 || len(res.Skipped) != 5 {
		t.Fatalf("plastics again: %+v %v", res, err)
	}
	if _, err := s.ApplyPreset(ctx, 1, "nope", "test"); !errors.Is(err, customfields.ErrNotFound) {
		t.Fatalf("unknown preset: %v", err)
	}
	// Organization 2 has none of them.
	if defs, _ := s.Definitions(ctx, 2, customfields.ProductionOrder, false); len(defs) != 0 {
		t.Fatal("a preset leaked to another organization")
	}
}

func intp(v int) *int { return &v }
