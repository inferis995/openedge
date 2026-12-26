package models

import (
	"reflect"
	"strings"
	"testing"
)

// Every field of Tag must be a column of the one list, and every column a
// field. A field left out is read as its zero value by whoever reads tags:
// for ScalingEnabled that is silently no conversion at all.
func TestTheColumnListIsTheTag(t *testing.T) {
	listed := map[string]bool{}
	for _, c := range tagColumns {
		if listed[c.name] {
			t.Errorf("column %q is listed twice", c.name)
		}
		listed[c.name] = true
	}
	rt := reflect.TypeOf(Tag{})
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		col := f.Tag.Get("db")
		if !listed[col] {
			t.Errorf("Tag.%s maps to column %q, which is not in tagColumns", f.Name, col)
		}
		if js := strings.Split(f.Tag.Get("json"), ",")[0]; js != col {
			t.Errorf("Tag.%s is %q in the database and %q in the API", f.Name, col, js)
		}
		delete(listed, col)
	}
	for col := range listed {
		t.Errorf("tagColumns lists %q, which no field of Tag maps to", col)
	}
}

// Crossing two destinations over is not a compile error and not a scan error
// when the types line up: scaling_raw_min and scaling_raw_max are both
// DOUBLE PRECISION, and swapping them inverts every reading of that tag while
// producing numbers in the right range.
func TestEachColumnIsReadIntoItsOwnField(t *testing.T) {
	rt := reflect.TypeOf(Tag{})
	for _, c := range tagColumns {
		var tag Tag
		v := reflect.ValueOf(&tag).Elem()
		found := false
		for i := 0; i < rt.NumField(); i++ {
			if v.Field(i).Addr().Interface() == c.dest(&tag) {
				found = true
				if got := rt.Field(i).Tag.Get("db"); got != c.name {
					t.Errorf("column %q is read into Tag.%s (%s)", c.name, rt.Field(i).Name, got)
				}
			}
		}
		if !found {
			t.Errorf("column %q is read into something that is not a field of the tag", c.name)
		}
	}
}

func TestTagColumnsPrefix(t *testing.T) {
	got := TagColumns("t")
	if !strings.HasPrefix(got, "t.id, t.gateway_id, ") || !strings.Contains(got, "COALESCE(t.scaling_clamp, false)") {
		t.Errorf("unexpected list: %s", got)
	}
	if n := len(TagColumnNames("id", "created_at")); n != len(tagColumns)-2 {
		t.Errorf("TagColumnNames left %d columns", n)
	}
}
