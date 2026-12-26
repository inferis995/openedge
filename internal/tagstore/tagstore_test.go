package tagstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// plant makes an organization with a gateway and returns its id.
func plant(t *testing.T, db *sql.DB) (gateway int) {
	t.Helper()
	err := db.QueryRowContext(t.Context(), `WITH o AS (INSERT INTO organizations (name) VALUES ('Prova') RETURNING id),
		s AS (INSERT INTO sites (org_id, name) SELECT id, 'Sede' FROM o RETURNING id),
		a AS (INSERT INTO areas (site_id, name) SELECT id, 'Area' FROM s RETURNING id)
		INSERT INTO gateways (area_id, name, driver_type, connection_config) SELECT id, 'PLC', 'S7', '{}' FROM a RETURNING id`).Scan(&gateway)
	if err != nil {
		t.Fatal(err)
	}
	return gateway
}

// do runs fn in a transaction signed by user.
func do(t *testing.T, db *sql.DB, user string, fn func(ctx context.Context, tx *sql.Tx) error) error {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := As(t.Context(), tx, user, "web"); err != nil {
		t.Fatal(err)
	}
	if err := fn(t.Context(), tx); err != nil {
		return err
	}
	return tx.Commit()
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestTagLife(t *testing.T) {
	db := dbtest.Open(t)
	gw := plant(t, db)
	tag := models.NewTag(gw, "", "", "")
	if _, err := Merge(&tag, []byte(`{"code":"DB1.DBD0","alias":"Pressione","data_type":"real","description":"mandata","eu_unit":"bar",
		"scaling_enabled":true,"scaling_mode":"table","scaling_table":[[0,0],[100,10],[200,15]],"value_labels":{"0":"ferma"},
		"scan_rate_ms":500,"write_min":1,"write_max":8,"historize":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := do(t, db, "anna", func(ctx context.Context, tx *sql.Tx) error { return Insert(ctx, tx, &tag) }); err != nil {
		t.Fatal(err)
	}
	if tag.ID == 0 || tag.Rev != 1 || tag.DataType != "REAL" || tag.SortOrder != 1 {
		t.Errorf("created as %+v", tag)
	}

	got, err := Get(t.Context(), db, tag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diff := Changed(&tag, got); len(diff) > 0 {
		t.Errorf("read back with different %v", diff)
	}

	change := func(user, body string) error {
		return do(t, db, user, func(ctx context.Context, tx *sql.Tx) error {
			old, err := GetForUpdate(ctx, tx, tag.ID) //nolint:govet // shadow: the closure has its own
			if err != nil {
				return err
			}
			next := *old
			if _, err = Merge(&next, []byte(body)); err != nil {
				return err
			}
			return Update(ctx, tx, old, &next)
		})
	}
	if err = change("bruno", `{"alias":"Pressione mandata","write_max":null}`); err != nil {
		t.Fatal(err)
	}
	if err = change("bruno", `{"alias":"Pressione mandata"}`); err != nil { // nothing changes
		t.Fatal(err)
	}
	for body, why := range map[string]string{
		`{"deadband_value":1}`:          "no field",
		`{"data_type":"FLOATING"}`:      "data_type",
		`{"scan_rate_ms":"veloce"}`:     "scan_rate_ms",
		`{"scaling_table":[[1,1]]}`:     "table",
		`{"alias":""}`:                  "alias",
		`{"write_min":5,"write_max":1}`: "written",
	} {
		err = change("bruno", body)
		var inv InvalidError
		if !errors.As(err, &inv) || !strings.Contains(strings.ToLower(err.Error()), why) {
			t.Errorf("%s: %v", body, err)
		}
	}

	revs, err := Revisions(t.Context(), db, tag.ID, 10)
	if err != nil || len(revs) != 2 {
		t.Fatalf("%d revisions, %v", len(revs), err)
	}
	if r := revs[0]; r.Rev != 2 || r.Username != "bruno" || r.Source != "web" || len(r.Changes) != 2 ||
		r.Changes[0].Field != "alias" || string(r.Changes[0].Old) != `"Pressione"` || string(r.Changes[1].New) != "null" {
		t.Errorf("the change is %+v", r)
	}
	if r := revs[1]; r.Action != "created" || r.Username != "anna" {
		t.Errorf("the creation is %+v", r)
	}

	var back *models.Tag
	if err := do(t, db, "carla", func(ctx context.Context, tx *sql.Tx) (err error) {
		back, err = Restore(ctx, tx, tag.ID, 1, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if back.Alias != "Pressione" || back.WriteMax == nil || *back.WriteMax != 8 || back.Rev != 3 {
		t.Errorf("restored as %+v", back)
	}

	if _, err := db.ExecContext(t.Context(), `DELETE FROM tags WHERE id = $1`, tag.ID); err != nil {
		t.Fatal(err)
	}
	if revs, _ = Revisions(t.Context(), db, tag.ID, 10); len(revs) != 4 || revs[0].Action != "deleted" {
		t.Errorf("after deleting: %+v", revs)
	}
	var org sql.NullInt64
	if _ = db.QueryRowContext(t.Context(), `SELECT org_id FROM tag_revisions WHERE tag_id = $1 AND action = 'deleted'`, tag.ID).Scan(&org); !org.Valid {
		t.Error("the deletion belongs to no organization")
	}
	if _, err := Get(t.Context(), db, tag.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted tag: %v", err)
	}
}

func TestOneNamePerGateway(t *testing.T) {
	db := dbtest.Open(t)
	gw := plant(t, db)
	add := func(alias string) error {
		tag := models.NewTag(gw, "MW0", alias, "INT")
		return Insert(t.Context(), db, &tag)
	}
	if err := add("Livello"); err != nil {
		t.Fatal(err)
	}
	if err := add("LIVELLO"); err == nil {
		t.Error("two tags of a gateway have one name")
	}
}

func TestUsage(t *testing.T) {
	db := dbtest.Open(t)
	gw := plant(t, db)
	tag := models.NewTag(gw, "MW0", "Livello", "INT")
	if err := Insert(t.Context(), db, &tag); err != nil {
		t.Fatal(err)
	}
	if uses, err := Usage(t.Context(), db, tag.ID); err != nil || len(uses) != 0 {
		t.Fatalf("a new tag is used by %+v (%v)", uses, err)
	}
	for _, q := range []string{
		`INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, severity) VALUES ($1, 'HIGH', 10, 'warning')`,
		`INSERT INTO synoptics (org_id, name, layout) SELECT (SELECT min(id) FROM organizations), 'Vasca', jsonb_build_object('items', jsonb_build_array(jsonb_build_object('tagId', $1::int)))`,
		`INSERT INTO report_templates (org_id, name, definition) SELECT (SELECT min(id) FROM organizations), 'Mese',
			jsonb_build_object('sections', jsonb_build_array(jsonb_build_object('type', 'kpi', 'tiles', jsonb_build_array(jsonb_build_object('tag_id', $1::int)))))`,
		`INSERT INTO report_templates (org_id, name, definition) SELECT (SELECT min(id) FROM organizations), 'Anno',
			jsonb_build_object('sections', jsonb_build_array(jsonb_build_object('type', 'table', 'tags', jsonb_build_array(7, $1::int))))`,
		`INSERT INTO report_templates (org_id, name, definition) SELECT (SELECT min(id) FROM organizations), 'Altro',
			jsonb_build_object('sections', jsonb_build_array(jsonb_build_object('type', 'table', 'tags', jsonb_build_array(10 * $1::int, 10 * $1::int + 1))))`,
		`INSERT INTO fdd_equipment (org_id, name, template, roles) SELECT (SELECT min(id) FROM organizations), 'UTA', 'ahu', jsonb_build_object('supply_temp', $1::int)`,
		`INSERT INTO occupancy_spaces (org_id, site_id, name, sources) SELECT s.org_id, s.id, 'Sala', jsonb_build_array(jsonb_build_object('tag_id', $1::int)) FROM sites s`,
		`WITH c AS (INSERT INTO batch_equipment_classes (org_id, name) SELECT min(id), 'Reattore' FROM organizations RETURNING id, org_id),
			a AS (INSERT INTO assets (org_id, name) SELECT org_id, 'R1' FROM c RETURNING id)
			INSERT INTO batch_equipment_units (class_id, asset_id, org_id, tags) SELECT c.id, a.id, c.org_id, jsonb_build_object('temp', $1::int) FROM c, a`,
		`WITH r AS (INSERT INTO batch_recipes (org_id, code, name) SELECT min(id), 'B', 'Birra' FROM organizations RETURNING id, org_id)
			INSERT INTO batch_recipe_versions (org_id, recipe_id, version, procedure) SELECT org_id, id, 2, jsonb_build_object('writes', jsonb_build_array(jsonb_build_object('tag_id', $1::int))) FROM r`,
		`INSERT INTO esign_action_settings (org_id, action, scope) SELECT min(id), 'tag.write', jsonb_build_object('tag_ids', jsonb_build_array($1::int)) FROM organizations`,
		`INSERT INTO legal_holds (org_id, name, data_class, tag_ids) SELECT min(id), 'Causa', 'history', ARRAY[$1::int] FROM organizations`,
		`INSERT INTO compliance_tag_groups (org_id, name, tag_ids) SELECT min(id), 'GxP', ARRAY[$1::int] FROM organizations`,
		`INSERT INTO trend_views (org_id, name, query) SELECT (SELECT min(id) FROM organizations), 'Livelli', 'pens=' || $1::int || ':%23ff0000&range=1h'`,
	} {
		if _, err := db.ExecContext(t.Context(), q, tag.ID); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	uses, err := Usage(t.Context(), db, tag.ID)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, u := range uses {
		kinds = append(kinds, u.Kind+":"+u.Name)
	}
	slices.Sort(kinds)
	if got := strings.Join(kinds, " "); got != "alarm:HIGH batch_recipe:Birra v2 batch_unit:Reattore · R1 diagnosis:UTA legal_hold:Causa report:Anno report:Mese "+
		"retention:GxP signature:tag.write space:Sala synoptic:Vasca trend_view:Livelli" {
		t.Errorf("used by %s", got)
	}
}

// Every field of a tag is saved, whatever it was before: from none to a value,
// from one value to another, and back to none. The server's own are not a
// caller's to set, however they are spelled.
//
//nolint:gocyclo // one scenario, step by step
func TestEveryFieldIsSaved(t *testing.T) {
	db := dbtest.Open(t)
	gw := plant(t, db)
	tag, other := models.NewTag(gw, "MW0", "Livello", "REAL"), models.NewTag(gw, "MW2", "Altro", "REAL")
	for _, x := range []*models.Tag{&tag, &other} {
		if err := Insert(t.Context(), db, x); err != nil {
			t.Fatal(err)
		}
	}
	change := func(body string) error {
		return do(t, db, "anna", func(ctx context.Context, tx *sql.Tx) error {
			old, err := GetForUpdate(ctx, tx, tag.ID)
			if err != nil {
				return err
			}
			next := *old
			if _, err = Merge(&next, []byte(body)); err != nil {
				return err
			}
			return Update(ctx, tx, old, &next)
		})
	}
	optional := 0
	for _, name := range models.TagColumnNames(append(slices.Clone(serverColumns), forceColumns...)...) {
		zero, _ := models.TagValues(&models.Tag{}, []string{name})
		if v := reflect.ValueOf(zero[0]).Elem(); v.Kind() != reflect.Pointer && v.Kind() != reflect.Map && v.Kind() != reflect.Slice {
			continue
		}
		optional++
		values := []string{"3", "4", "null"}
		switch name {
		case "json_path":
			values = []string{`"a.b"`, `"a.c"`, "null"}
		case "scan_rate_ms":
			values = []string{"500", "2000", "null"}
		case "value_labels":
			values = []string{`{"0": "fermo", "1": "acceso"}`, `{"1": "marcia"}`, "null"}
		case "scaling_table":
			values = []string{"[[0, 0], [1, 2], [5, 9]]", "[[0, 1], [7, 8]]", "null"}
		}
		for _, v := range values {
			if err := change(fmt.Sprintf(`{%q: %s}`, name, v)); err != nil {
				t.Errorf("%s = %s: %v", name, v, err)
				continue
			}
			var saved string
			if err := db.QueryRowContext(t.Context(), `SELECT COALESCE(to_jsonb(tags)->>$2, 'null') FROM tags WHERE id = $1`, tag.ID, name).Scan(&saved); err != nil {
				t.Fatal(err)
			}
			if saved != strings.Trim(v, `"`) {
				t.Errorf("%s = %s is saved as %s", name, v, saved)
			}
		}
	}
	if optional < 8 {
		t.Errorf("only %d optional fields", optional)
	}

	for _, body := range []string{fmt.Sprintf(`{"ID": %d, "description": "x"}`, other.ID), `{"Forced_Value": "9"}`, `{"Rev": 7}`, `{"Alias": "x"}`} {
		var inv InvalidError
		if err := change(body); !errors.As(err, &inv) {
			t.Errorf("%s: %v", body, err)
		}
	}
	if err := change(fmt.Sprintf(`{"id": %d, "rev": 1, "forced_value": "9", "description": "x"}`, other.ID)); err != nil {
		t.Fatal(err) // a whole tag, as it was read, can be sent back
	}
	a, _ := Get(t.Context(), db, tag.ID)
	b, _ := Get(t.Context(), db, other.ID)
	if a.Description != "x" || a.ForcedValue != nil || b.Description != "" || b.Rev != 1 {
		t.Errorf("%+v\n%+v", a, b)
	}
}

// Two people who create a tag at the same moment do not get one name.
func TestOneNameAtTheSameTime(t *testing.T) {
	db := dbtest.Open(t)
	gw := plant(t, db)
	for i := range 20 {
		var wg sync.WaitGroup
		var made atomic.Int32
		for range 2 {
			wg.Go(func() {
				tx, err := db.BeginTx(t.Context(), nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = tx.Rollback() }()
				tag := models.NewTag(gw, "MW0", fmt.Sprintf("T%d", i), "INT")
				if i%2 == 0 {
					err = Insert(t.Context(), tx, &tag)
				} else if err = NewBatch(tx).add(t.Context(), &tag); err != nil {
					return
				}
				if err == nil && tx.Commit() == nil {
					made.Add(1)
				}
			})
		}
		wg.Wait()
		if n := made.Load(); n != 1 {
			t.Fatalf("%d tags with one name", n)
		}
	}
}

func (b *Batch) add(ctx context.Context, t *models.Tag) error {
	if err := b.Insert(ctx, t); err != nil {
		return err
	}
	return b.Done(ctx)
}
