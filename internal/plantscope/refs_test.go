package plantscope

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func parse(t *testing.T, raw string) any {
	t.Helper()
	v, err := decode(raw)
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return v
}

// show writes references as "tag 1 2, area 3".
func show(r *refs) string {
	var parts []string
	for k, name := range []string{"tag", "gateway", "area", "site"} {
		var ids []int
		for id := range r[k] {
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			continue
		}
		slices.Sort(ids)
		parts = append(parts, name+" "+strings.Trim(fmt.Sprint(ids), "[]"))
	}
	return strings.Join(parts, ", ")
}

func TestWhatARequestNames(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"tag_id": 1, "value": 5}`, "tag 1"},
		// The spellings encoding/json takes for the same field.
		{`{"TAG_ID": 1, "Site_Id": 2, "ſite_id": 3}`, "tag 1, site 2 3"},
		{`{"tagId": 1, "run_tag_id": 2, "reject_tag_ids": [3, "4"]}`, "tag 1 2 3 4"},
		{`{"tag_id": 1.0, "area_id": 2e0}`, "tag 1, area 2"},
		{`{"a": {"b": [{"gateway_id": 7}]}}`, "gateway 7"},
		{`{"bindings": {"Plant/Temp": 12, "x": 13}}`, "tag 12 13"},
		{`{"tags": [1, 2]}`, "tag 1 2"},
		{`{"tags": {"temperature": 4, "unit": {"level": 5}}}`, "tag 4 5"},
		{`{"tags": [{"id": 9, "area_id": 1}], "areas": [{"id": 2}], "gateway": {"id": 3}}`, "tag 9, gateway 3, area 1 2"},
		// Written as nobody writes them, and as PostgreSQL reads them.
		{`{"tag_ids": ["0x10", "0b11", "0o7", "1_1", " +5 ", "007"]}`, "tag 3 5 7 11 16"},
		{`{"saved_values": {"12": 21.5, "x": 1}}`, "tag 12"},
		// Things that are not of the plant.
		{`{"id": 5, "order_id": 6, "stage_id": 8, "values": [1, 2], "tag_ids": ["x"]}`, ""},
		{`[{"tag_id": null}, {"tag_id": 0}]`, ""},
		{`{"ids": ["tag-12"]}`, ""},
	} {
		r := newRefs()
		walker{}.collect(parse(t, tc.body), "", r)
		if got := show(r); got != tc.want {
			t.Errorf("%s names %q, want %q", tc.body, got, tc.want)
		}
	}
	r := newRefs()
	walker{i3x: true}.collect(parse(t, `{"ids": ["tag-12", "gw-3"], "parent": "area-4", "name": "tag-x"}`), "", r)
	if got := show(r); got != "tag 12, gateway 3, area 4" {
		t.Errorf("on the i3X interface: %q", got)
	}
}

// Whether a request may hide a reference from the Guard behind a second one.
func TestAKeyTwiceInAnObject(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"tag_id": 1, "tag_id": 2}`:                                 true,
		`{"bindings": {"a": 1}, "bindings": {"b": 2}}`:               true,
		`[{"a": 1}, {"b": {"c": [1, {"d": 1, "e": {}, "d": 2}]}}]`:   true,
		`{"a": 1, "\u0061": 2}`:                                      true,
		`{"a": {"a": {"a": "a"}}, "b": ["a", "a"], "c": {"a": 1}}`:   false,
		`[{"a": 1}, {"a": 1}]`:                                       false,
		`{"a": "b", "b": "a", "c": null, "d": true, "e": [], "": 1}`: false,
		`"a"`:              false,
		`{"a": 1} {"a":1}`: false,
	} {
		if got := repeatsKey([]byte(raw)); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

func TestPrune(t *testing.T) {
	out := newRefs()
	out.add(Tag, 9)
	out.add(Gateway, 90)
	out.add(Area, 900)
	for _, tc := range []struct {
		name, body, want string
		rows             string
		i3x              bool
	}{
		{name: "the rows of others", body: `{"data": [{"tag_id": 1}, {"tag_id": 9}], "total": 2}`, want: `{"data":[{"tag_id":1}],"total":2}`},
		{name: "a row with nothing of the plant stays", body: `[{"order": "A"}, {"gateway_id": 90}]`, want: `[{"order":"A"}]`},
		{name: "the document itself", body: `{"tag_id": 9, "value": 1}`, want: ""},
		{name: "a list of ids", body: `{"tag_ids": [1, 9]}`, want: `{"tag_ids":[1]}`},
		{name: "a list of others' ids only", body: `[{"tag_ids": [9]}, {"tag_ids": []}]`, want: `[{"tag_ids":[]}]`},
		{name: "a field that is somebody else's", body: `{"name": "x", "last_alarm": {"tag_id": 9}}`, want: `{"name":"x"}`},
		{name: "rows named by id", body: `[{"id": 900}, {"id": 1}]`, want: `[{"id":1}]`, rows: "areas"},
		{name: "rows under a key", body: `{"areas": [{"id": 900, "name": "x"}, {"id": 2, "tags": [{"id": 9}]}]}`, want: `{"areas":[{"id":2,"tags":[]}]}`},
		{name: "a shape that shows somebody else's value", body: `{"elements": [{"type": "tank", "tagId": 1}, {"type": "pump", "tagId": 9}]}`,
			want: `{"elements":[{"tagId":1,"type":"tank"}]}`},
		{name: "a map of shapes", body: `{"bindings": {"fill": {"tagId": 9}, "level": {"tagId": 1}}, "empty": null}`, want: `{"bindings":{"level":{"tagId":1}},"empty":null}`},
		{name: "i3X", body: `[{"elementId": "tag-9"}, {"elementId": "tag-1", "parentId": "gw-1"}, {"parentId": "gw-90"}]`,
			want: `[{"elementId":"tag-1","parentId":"gw-1"}]`, i3x: true},
		{name: "numbers stay as written", body: `[{"tag_id": 1, "v": 12345678901234567890, "w": 1.10}, {"tag_id": 9}]`,
			want: `[{"tag_id":1,"v":12345678901234567890,"w":1.10}]`, rows: "tags"},
	} {
		got, kept := walker{i3x: tc.i3x}.prune(parse(t, tc.body), tc.rows, out)
		text := ""
		if kept {
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			text = string(b)
		}
		if text != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, text, tc.want)
		}
	}
}

func TestRule(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		access       Access
		ok           bool
	}{
		{"GET", "/api/tags", Part, true},
		{"DELETE", "/api/tags/:id", Part, true},
		{"GET", "/api/tags/export", Part, true},
		{"POST", "/api/oee/recompute", Whole, true},
		{"POST", "/api/sites", Whole, true},
		{"GET", "/api/sites/:id", Part, true},
		{"DELETE", "/api/sites/:id", Whole, true},
		{"GET", "/api/fdd/equipment/:id", Part, true},
		{"HEAD", "/api/fdd/equipment", Part, true},
		{"PUT", "/api/fdd/equipment/:id", Whole, true},
		{"GET", "/api/organizations/:id/logo", Part, true},
		{"PUT", "/api/organizations/:id/logo", Whole, true},
		{"GET", "/api/something-new", Whole, false},
		{"GET", "", Whole, false},
	} {
		r, ok := Rule(tc.method, tc.path)
		if ok != tc.ok || ok && r.Access != tc.access {
			t.Errorf("%s %s: %+v %v", tc.method, tc.path, r, ok)
		}
	}
}

// What the table says must be possible: an object it cannot read, or a field
// written in a way that is never found, would leave a request unchecked.
func TestTheTableOfRoutes(t *testing.T) {
	seen := map[string]bool{}
	for i := range Routes {
		r := &Routes[i]
		key := r.Method + " " + r.Path
		if seen[key] {
			t.Errorf("%s is there twice", key)
		}
		seen[key] = true
		for _, m := range []map[string]string{r.Params, r.Query, r.Body, r.Refs, {"the rows": r.Rows}} {
			for p, table := range m {
				if _, plant := plantTables[table]; table != "" && !plant && Documents[table] == "" {
					t.Errorf("%s: %s is the id of %q, which nothing can read", key, p, table)
				}
			}
		}
		for p := range r.Body {
			if fold(p) != p {
				t.Errorf("%s: the field %q is looked for as %q", key, p, fold(p))
			}
		}
		if r.Access == Whole && (r.Params != nil || r.Query != nil || r.Body != nil || r.Needs != "" || r.Files || r.Raw || r.Rows != "" || r.Refs != nil || r.Partly) {
			t.Errorf("%s is refused: the rest of its rule is never used", key)
		}
	}
}

func TestWithin(t *testing.T) {
	out := newRefs()
	out.add(Tag, 9)
	out.add(Area, 900)
	out.add(Site, 2)
	for raw, want := range map[string]bool{
		`{}`:                          false,
		`{"tag_id": 9}`:               true,
		`{"tag_ids": [9, 1]}`:         false,
		`{"tag_id": 9, "area_id": 1}`: false,
		// The site is the account's too, the machine on it is not.
		`{"tag_id": 9, "site_id": 1}`: true,
		`{"site_id": 1}`:              false,
		`{"site_id": 2}`:              true,
	} {
		r := newRefs()
		walker{}.collect(parse(t, raw), "", r)
		if r.within(out) != want {
			t.Errorf("%s: %v", raw, !want)
		}
	}
}
