package haystack

import (
	"errors"
	"strings"
	"testing"
)

const sample = `ver:"3.0" database:"test" hisStart
id,dis,equip,ahu,point,temp,curVal,unit,siteRef,writable,uri
@e.1 "AHU 01","AHU 01",M,M,,,,,@s.1,,
@p.2,"Supply \"air\" temp \$1",,,M,M,21.5°C,"°C",@s.1 "Site",F,` + "`http://x/y`" + `
@p.3,"Fan",,,M,,-INF,,@s.1,T,
`

func TestZincRead(t *testing.T) {
	g, err := ParseZinc(sample)
	if err != nil {
		t.Fatal(err)
	}
	if g.Meta.Str("database") != "test" || !g.Meta.Has("hisStart") {
		t.Errorf("meta %v", g.Meta)
	}
	if len(g.Cols) != 11 || len(g.Rows) != 3 {
		t.Fatalf("%d cols %d rows", len(g.Cols), len(g.Rows))
	}
	ahu := g.Rows[0]
	if (ahu["id"] != Ref{ID: "e.1", Dis: "AHU 01"}) || ahu["equip"] != (Marker{}) || ahu.Has("point") {
		t.Errorf("row 1 %v", ahu)
	}
	p := g.Rows[1]
	if p.Str("dis") != `Supply "air" temp $1` {
		t.Errorf("dis %q", p.Str("dis"))
	}
	if (p["curVal"] != Number{Val: 21.5, Unit: "°C"}) || p["writable"] != false || p["uri"] != Uri("http://x/y") {
		t.Errorf("row 2 %v", p)
	}
	if (p["siteRef"] != Ref{ID: "s.1", Dis: "Site"}) {
		t.Errorf("ref %v", p["siteRef"])
	}
	if n := g.Rows[2]["curVal"].(Number); n.Val > -1e300 {
		t.Errorf("-INF read as %v", n)
	}
}

func TestZincRoundTrip(t *testing.T) {
	g, err := ParseZinc(sample)
	if err != nil {
		t.Fatal(err)
	}
	out, err := WriteZinc(g)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := ParseZinc(out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	sameGrid(t, g, g2)
	// And through Hayson.
	j, err := WriteHayson(g)
	if err != nil {
		t.Fatal(err)
	}
	g3, err := Parse(j)
	if err != nil {
		t.Fatalf("%v\n%s", err, j)
	}
	sameGrid(t, g, g3)
}

func sameGrid(t *testing.T, a, b *Grid) {
	t.Helper()
	if len(a.Rows) != len(b.Rows) {
		t.Fatalf("rows %d != %d", len(a.Rows), len(b.Rows))
	}
	for i := range a.Rows {
		if len(a.Rows[i]) != len(b.Rows[i]) {
			t.Errorf("row %d: %v != %v", i, a.Rows[i], b.Rows[i])
		}
		for k, v := range a.Rows[i] {
			if !Equal(v, b.Rows[i][k]) {
				t.Errorf("row %d tag %s: %#v != %#v", i, k, v, b.Rows[i][k])
			}
			if r, ok := v.(Ref); ok && r.Dis != b.Rows[i][k].(Ref).Dis {
				t.Errorf("row %d ref dis lost", i)
			}
		}
	}
	if a.Meta.Str("database") != b.Meta.Str("database") {
		t.Errorf("meta lost: %v", b.Meta)
	}
}

func TestHaysonShapes(t *testing.T) {
	g, err := ParseHayson([]byte(`{"_kind":"grid","meta":{"ver":"3.0"},"cols":[{"name":"id"},{"name":"area"},{"name":"his"}],
		"rows":[{"id":{"_kind":"ref","val":"a-1"},"area":{"_kind":"number","val":120,"unit":"m²"},"his":{"_kind":"marker"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r := g.Rows[0]
	if (r["area"] != Number{Val: 120, Unit: "m²"}) || r["his"] != (Marker{}) || r["id"].(Ref).ID != "a-1" {
		t.Errorf("%v", r)
	}
	// A bare array of dicts is a grid too.
	g, err = ParseHayson([]byte(`[{"dis":"x","equip":{"_kind":"marker"}},{"dis":"y","n":3}]`))
	if err != nil || len(g.Rows) != 2 || len(g.Cols) != 3 || g.Cols[0].Name != "dis" {
		t.Errorf("array: %v %+v", err, g)
	}
}

func TestUnsupportedIsRefusedClearly(t *testing.T) {
	for _, src := range []string{
		"ver:\"3.0\"\nd\n2024-01-31\n",
		"ver:\"3.0\"\nt\n12:30:00\n",
		"ver:\"3.0\"\nl\n[1,2]\n",
		"ver:\"3.0\"\nc\nC(1,2)\n",
		"ver:\"3.0\"\nn\nNA\n",
		"ver:\"3.0\"\na\n1\n\nver:\"3.0\"\nb\n2\n",
	} {
		_, err := ParseZinc(src)
		var u *ErrUnsupported
		if !errors.As(err, &u) {
			t.Errorf("%q: %v, want ErrUnsupported", src, err)
		}
	}
	if _, err := ParseHayson([]byte(`{"_kind":"grid","cols":[{"name":"d"}],"rows":[{"d":{"_kind":"date","val":"2024-01-01"}}]}`)); err == nil ||
		!strings.Contains(err.Error(), "not supported") {
		t.Errorf("hayson date: %v", err)
	}
	if _, err := ParseZinc("ver:\"3.0\"\na,b\n1,2,3\n"); err == nil {
		t.Error("too many cells accepted")
	}
}

func TestFilter(t *testing.T) {
	rows := []Dict{
		{"id": Ref{ID: "e.1"}, "equip": Marker{}, "ahu": Marker{}, "siteRef": Ref{ID: "s.1"}},
		{"id": Ref{ID: "p.1"}, "point": Marker{}, "sensor": Marker{}, "siteRef": Ref{ID: "s.1"}, "curVal": Number{Val: 21, Unit: "°C"}},
		{"id": Ref{ID: "p.2"}, "point": Marker{}, "cmd": Marker{}, "siteRef": Ref{ID: "s.2"}, "dis": "Fan"},
	}
	for filter, want := range map[string]int{
		"equip and ahu":                     1,
		"point and siteRef==@s.1":           1,
		"point":                             2,
		"point and not sensor":              1,
		"equip or (point and cmd)":          2,
		"curVal > 20°C":                     1,
		`dis == "Fan"`:                      1,
		"siteRef != @s.1":                   1,
		"":                                  3,
		"point and (sensor or cmd) and dis": 1,
	} {
		got, err := Select(rows, filter)
		if err != nil || len(got) != want {
			t.Errorf("%q: %d rows (%v), want %d", filter, len(got), err, want)
		}
	}
	for _, bad := range []string{"siteRef->area", "and", "point and", "(point"} {
		if _, err := ParseFilter(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
