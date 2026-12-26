package handlers

import (
	"context"
	"testing"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// A district of flow meters has a calculated tag of its own; one of
// totalizers is filed under its first meter, which may be a calculated tag
// too and is not the district's to change.
func TestDistrictNetInflowTag(t *testing.T) {
	d := &historytest.DB{DB: dbtest.Open(t), T: t}
	for _, q := range []string{
		`TRUNCATE organizations RESTART IDENTITY CASCADE`,
		`INSERT INTO organizations (name) VALUES ('Acme')`,
		`INSERT INTO users (id, username, password_hash, role, org_id) VALUES (12, 'boss', '-', 'admin', 1)`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line')`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (1, 'PLC', 'S7', '{}')`,
		`INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (1, 'MD0', 'in', 'REAL'), (1, 'MD4', 'out', 'REAL'), (1, 'MD8', 'tank', 'REAL'), (1, 'MD12', 'meter', 'REAL')`,
	} {
		d.Exec(q)
	}
	a := historyAPIOn(d)
	calcs := NewCalcHandler(a.DB.DB, nil, nil)
	h := NewUtilityHandler(a.DB.DB, calcs)
	a.r.POST("/districts", h.CreateDistrict)
	a.r.PUT("/districts/:did", h.UpdateDistrict)

	type district struct {
		ID       int
		NetTagID int `json:"net_tag_id"`
	}
	is := func(when string, tag int, expression string, inputs ...int64) {
		t.Helper()
		var e string
		var in pq.Int64Array
		if err := a.QueryRowContext(context.Background(), `SELECT expression, inputs FROM calculated_tags WHERE tag_id = $1`, tag).Scan(&e, &in); err != nil {
			t.Fatalf("%s: tag %d: %v", when, tag, err)
		}
		same := len(in) == len(inputs)
		for i := range inputs {
			same = same && in[i] == inputs[i]
		}
		if e != expression || !same {
			t.Errorf("%s: tag %d is %q of %v, not %q of %v", when, tag, e, in, expression, inputs)
		}
	}
	type body = map[string]any

	var flow, changed district
	a.ok(boss, "POST", "/districts", body{"name": "North", "inputs": []int{1}, "area_id": 1}, &flow)
	is("flow", flow.NetTagID, "t1", 1)
	a.ok(boss, "PUT", "/districts/1", body{"inputs": []int{1}, "outputs": []int{2}}, &changed)
	if changed.NetTagID != flow.NetTagID {
		t.Errorf("another tag, %d, after a change of the meters", changed.NetTagID)
	}
	is("a meter more", flow.NetTagID, "t1 - t2", 1, 2)

	// The volume of two tanks, added up by a calculated tag.
	var sum struct {
		TagID int `json:"tag_id"`
	}
	a.r.POST("/calculated", calcs.CreateCalculated)
	a.ok(boss, "POST", "/calculated", body{"area_id": 1, "alias": "volume", "expression": "t1 + t2"}, &sum)
	var volume, renamed district
	a.ok(boss, "POST", "/districts", body{"name": "South", "measure": "volume", "inputs": []int{sum.TagID}, "outputs": []int{2}, "area_id": 1}, &volume)
	if volume.NetTagID != sum.TagID {
		t.Fatalf("filed under tag %d, not under its first meter %d", volume.NetTagID, sum.TagID)
	}
	a.ok(boss, "PUT", "/districts/2", body{"name": "South east"}, &renamed)
	is("renamed", sum.TagID, "t1 + t2", 1, 2)

	a.ok(boss, "PUT", "/districts/2", body{"inputs": []int{4}}, &renamed)
	if renamed.NetTagID != 4 {
		t.Errorf("filed under tag %d after its first meter became 4", renamed.NetTagID)
	}
	is("another first meter", sum.TagID, "t1 + t2", 1, 2)

	a.ok(boss, "PUT", "/districts/2", body{"measure": "flow", "area_id": 1}, &changed)
	if changed.NetTagID == 4 || changed.NetTagID == sum.TagID {
		t.Fatalf("a district of flow meters under a meter, tag %d", changed.NetTagID)
	}
	is("flow meters", changed.NetTagID, "t4", 4)
}
