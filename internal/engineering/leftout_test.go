package engineering

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	hs "github.com/ralph/industrial-edge-middleware/internal/engineering/haystack"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// kept is a tag somebody has set by hand after an import made it.
var kept = tagsheet.Tag{Alias: "TSu", Address: "1001/AI:1", DataType: "REAL", Unit: "K", Decimals: 1, Deadband: 0.5, Mode: models.HistorizeInterval,
	MinIntervalMs: 60000, TrendLine: "auto", Scaling: true, RawMax: 100, EuMax: 50, Clamp: true}

func snapshotWith(tag tagsheet.Tag) *Snapshot { //nolint:gocritic // hugeParam: a copy for the test to change
	s := testSnapshot()
	s.Tags[1][s.Gateways[1].Key(tag.Address, "")] = &ExistingTag{ID: 9, GatewayID: 1, Tag: tag}
	return s
}

func onePoint(t *testing.T, definition string) *Template {
	t.Helper()
	tpl := &Template{Key: "one", Name: "One", Equipment: "ahu", Protocol: "BACNET_IP"}
	var p Point
	if err := json.Unmarshal([]byte(definition), &p); err != nil {
		t.Fatal(err)
	}
	p.Role, p.Name, p.Address, p.DataType = "supply_temp", "TSu", "1001/AI:1", "REAL"
	tpl.Points = []Point{p}
	tpl.Normalize()
	if probs := tpl.Validate(); len(probs) > 0 {
		t.Fatal(probs)
	}
	return tpl
}

// Of a tag that exists, an import changes what it says and nothing else.
func TestWhatIsLeftOutChangesNothing(t *testing.T) {
	in := []Instance{{Line: 2, Name: "AHU01", Gateway: "BMS", Vars: map[string]string{}}}
	for definition, want := range map[string][]string{
		`{}`: nil,
		`{"historize": true, "deadband": 0, "unit": "°C"}`: {"historize", "deadband", "unit"},
		`{"historize": false, "deadband": 0.5}`:            nil,
		`{"historize_mode": "all"}`:                        {"historize_mode"},
		`{"scaling": {"raw_max": 10, "eu_max": 50}}`:       {"raw_max"},
	} {
		snap := snapshotWith(kept)
		pp := MakePlan(Build(onePoint(t, definition), in, snap, Defaults{}), snap).Points[0]
		var got []string
		for _, c := range pp.Changes {
			if c != "machine" && c != "role" {
				got = append(got, c)
			}
		}
		if !reflect.DeepEqual(got, want) || pp.Unit == "" {
			t.Errorf("%s: %v (unit %q), not %v %+v", definition, got, pp.Unit, want, pp.Problems)
		}
	}

	// An EDE file and a grid that do not speak of unit and history.
	e, probs := ParseEDE([]byte("TSu,1001,TSu,AI,1,Temp,,,,N,N,,,,,\n"), nil, nil)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	g, err := hs.ParseZinc("ver:\"3.0\"\nid,dis,point,sensor,kind,bacnetCur,bacnetDevice\n@x,\"TSu\",M,M,\"Number\",\"AI1\",1001\n")
	if err != nil {
		t.Fatal(err)
	}
	no := false
	explicit, _ := e.Desired(&EDEOptions{GatewayID: 1, Historize: &no})
	snap := snapshotWith(kept)
	ede, _ := e.Desired(&EDEOptions{GatewayID: 1})
	for source, d := range map[string]*Desired{"ede": ede, "haystack": HaystackDesired(g, NewMapping(nil), snap.Gateways[1], &HaystackOptions{GatewayID: 1}),
		"ede, no history": explicit} {
		for _, c := range MakePlan(d, snap).Points[0].Changes {
			if c != "role" {
				t.Errorf("%s changes %s", source, c)
			}
		}
	}
	on := kept
	on.Historize = true
	if pp := MakePlan(explicit, snapshotWith(on)).Points[0]; !reflect.DeepEqual(pp.Changes, []string{"historize"}) {
		t.Errorf("an import that says no: %+v", pp)
	}
}

// A grid exported by us says also of the points without history that they
// have none: they come back as they were.
func TestAnExportedGridSaysNoHistory(t *testing.T) {
	m := NewMapping(nil)
	z, err := hs.WriteZinc(hs.NewGrid(hs.Dict{"ver": "3.0"}, testInventory().Rows(m)))
	if err != nil {
		t.Fatal(err)
	}
	g, err := hs.ParseZinc(z)
	if err != nil {
		t.Fatal(err)
	}
	d := HaystackDesired(g, m, testSnapshot().Gateways[1], &HaystackOptions{GatewayID: 1})
	if on, off := d.Points[0].Row.Historize, d.Points[1].Row.Historize; on == nil || !*on || off == nil || *off {
		t.Errorf("history %v and %v, not yes and no", on, off)
	}
	for _, x := range d.Points[1].Haystack {
		if strings.HasPrefix(x, "oe") {
			t.Errorf("%s was kept as a marker", x)
		}
	}
}

// A grid knows a Number and not its width: the type of a tag that exists,
// which is how its registers are read, is changed only by another kind.
func TestAGridDoesNotChangeTheWidthOfANumber(t *testing.T) {
	for _, c := range []struct{ has, kind, want string }{
		{"DINT", `"Number"`, "DINT"}, {"INT", `"Number"`, "INT"}, {"BOOL", `"Number"`, "REAL"}, {"STRING", `"Number"`, "REAL"},
		{"DINT", "", "DINT"}, {"BOOL", "", "BOOL"}, {"DINT", `"Bool"`, "BOOL"}, {"DINT", `"Str"`, "STRING"},
	} {
		g, err := hs.ParseZinc("ver:\"3.0\"\nid,dis,point,kind,oeCode\n@x,\"flow\",M," + c.kind + ",\"DB1.DBD0\"\n")
		if err != nil {
			t.Fatal(err)
		}
		snap := testSnapshot()
		snap.Gateways[2].Driver = "S7"
		d := HaystackDesired(g, NewMapping(nil), snap.Gateways[2], &HaystackOptions{GatewayID: 2})
		if pp := MakePlan(d, snap).Points[0]; pp.Action != ActCreate || pp.DataType != d.Points[0].Row.DataType {
			t.Errorf("a new tag: %+v", pp)
		}
		snap.Tags[2][snap.Gateways[2].Key("DB1.DBD0", "")] = &ExistingTag{ID: 9, GatewayID: 2,
			Tag: tagsheet.Tag{Alias: "flow", Address: "DB1.DBD0", DataType: c.has}}
		pp := MakePlan(d, snap).Points[0]
		if changed := containsStr(pp.Changes, "data_type"); pp.DataType != c.want || changed != (c.has != c.want) {
			t.Errorf("a %s, imported as %s: %s %v", c.has, c.kind, pp.DataType, pp.Changes)
		}
	}
}

// On the database: new tags have a history, and applying the template again
// to add a unit leaves alone what was set on the ones there.
func TestApplyingAgainKeepsHowTagsAreStored(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	tpl := applied(t, db)
	expectCounts(t, db, map[string]int{`SELECT count(*) FROM tags WHERE historize AND historize_deadband = 0`: 80})
	if _, err := db.ExecContext(ctx, `UPDATE tags SET historize = false, historize_deadband = 0.5, historize_mode = 'interval',
		historize_min_interval_ms = 60000, eu_unit = 'K', scaling_enabled = true WHERE alias = 'AHU07_Hum'`); err != nil {
		t.Fatal(err)
	}
	more := *ahuRange
	more.To = 21
	res, err := Apply(ctx, db, 1, plan(t, db, tpl, &more), "tester")
	if err != nil || res.Created != 4 || res.Updated != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	expectCounts(t, db, map[string]int{
		`SELECT count(*) FROM tags WHERE historize`: 83,
		`SELECT count(*) FROM tags WHERE alias = 'AHU07_Hum' AND NOT historize AND historize_deadband = 0.5 AND historize_mode = 'interval'
			AND eu_unit = 'K' AND scaling_enabled`: 1,
	})
}

// The export of an organization, imported again, changes nothing; with a name
// changed in it, it changes that name.
func TestOurOwnGridComesBackAsItWas(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	applied(t, db)
	if _, err := db.ExecContext(ctx, `UPDATE tags SET data_type = 'INT', historize = false, historize_deadband = 3 WHERE alias = 'AHU07_TSu'`); err != nil {
		t.Fatal(err)
	}
	inv, err := LoadInventory(ctx, db, 1, Scope{})
	if err != nil {
		t.Fatal(err)
	}
	m := NewMapping(nil)
	again := func() *Plan {
		t.Helper()
		z, zerr := hs.WriteZinc(hs.NewGrid(hs.Dict{"ver": "3.0"}, inv.Rows(m)))
		if zerr != nil {
			t.Fatal(zerr)
		}
		g, zerr := hs.ParseZinc(z)
		if zerr != nil {
			t.Fatal(zerr)
		}
		gw := inv.Points[0].GatewayID
		snap, zerr := LoadSnapshot(ctx, db, 1, []int{gw})
		if zerr != nil {
			t.Fatal(zerr)
		}
		return MakePlan(HaystackDesired(g, m, snap.Gateways[gw], &HaystackOptions{GatewayID: gw}), snap)
	}
	if p := again(); p.Blocking() || p.Summary.Create+p.Summary.Update != 0 || p.Summary.Unchanged != 80 {
		t.Errorf("%+v %+v", p.Summary, p.Problems)
	}
	for i := range inv.Points {
		if inv.Points[i].Alias == "AHU07_TSu" {
			inv.Points[i].Alias = "supply_7"
		}
	}
	if res, aerr := Apply(ctx, db, 1, again(), "tester"); aerr != nil || res.Updated != 1 || res.Created != 0 {
		t.Fatalf("%+v %v", res, aerr)
	}
	expectCounts(t, db, map[string]int{
		`SELECT count(*) FROM tags WHERE alias = 'supply_7' AND data_type = 'INT' AND NOT historize AND historize_deadband = 3`: 1,
	})
}

// An interval to store at is never taken from a tag stored at an interval:
// the preview says so on the row, and the write refuses it.
func TestAnIntervalIsNotTakenAway(t *testing.T) {
	in := []Instance{{Line: 2, Name: "AHU01", Gateway: "BMS", Vars: map[string]string{}}}
	tpl := onePoint(t, `{"historize_min_interval_ms": 0}`)
	snap := snapshotWith(kept)
	pp := MakePlan(Build(tpl, in, snap, Defaults{}), snap).Points[0]
	if pp.Action != ActInvalid || len(pp.Problems) != 1 || pp.Problems[0] != (Problem{Line: 2, Field: "min_interval", Code: "required"}) {
		t.Errorf("%+v", pp)
	}
	for mode, action := range map[string]string{models.HistorizeOnChange: ActUpdate, models.HistorizeInterval: ActInvalid} {
		other := kept
		other.Mode, other.MinIntervalMs = mode, 1000
		snap = snapshotWith(other)
		if pp = MakePlan(Build(tpl, in, snap, Defaults{}), snap).Points[0]; pp.Action != action {
			t.Errorf("a tag in mode %s: %+v", mode, pp)
		}
	}

	db := testDB(t)
	ctx := context.Background()
	applied(t, db)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	none, minute, interval := 0, 60000, models.HistorizeInterval
	row := func(mode *string, least *int) *tagsheet.Row {
		return &tagsheet.Row{Alias: "x", Address: "1001/AI:1", DataType: "REAL", Mode: mode, MinIntervalMs: least}
	}
	for i, c := range []struct {
		r    *tagsheet.Row
		want error
	}{
		{row(&interval, &minute), nil}, {row(&interval, nil), nil}, {row(nil, &none), models.ErrIntervalWithoutLength},
		// That left it without: a row that does not speak of it is let through.
		{row(nil, nil), nil}, {row(&interval, nil), models.ErrIntervalWithoutLength},
	} {
		if err := tagsheet.UpdateRow(ctx, tx, 1, c.r, nil); !errors.Is(err, c.want) {
			t.Errorf("write %d: %v, not %v", i, err, c.want)
		}
	}
	if _, err := tagsheet.InsertRow(ctx, tx, 1, row(&interval, nil)); !errors.Is(err, models.ErrIntervalWithoutLength) {
		t.Errorf("a new tag: %v", err)
	}
	if err := tagsheet.UpdateRow(ctx, tx, 9999, row(nil, nil), nil); err == nil {
		t.Error("a tag that is not there was updated")
	}
}
