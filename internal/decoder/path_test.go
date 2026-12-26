package decoder

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPath(t *testing.T) {
	var doc interface{}
	if err := json.Unmarshal([]byte(`{"temp":1,"data":{"sensors":[{"temp":2},{"temp":3}],"a.b":4,"x[0]":5,"c\\d":6},"m":[[7,8]],"0":9}`), &doc); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]interface{}{
		"temp": 1.0, "$.temp": 1.0,
		"data.sensors[1].temp": 3.0, "$.data.sensors[0].temp": 2.0, "data.sensors.1.temp": 3.0,
		`data.a\.b`: 4.0, `data.x\[0]`: 5.0, `data.c\\d`: 6.0, `data.c\d`: 6.0,
		"m[0][1]": 8.0, "0": 9.0,
		// Not there. The last element is not given for one beyond the end: it is
		// another sensor's.
		"data.sensors[2].temp": nil, "data.sensors[-1]": nil, "tmp": nil, "temp.x": nil, "temp[0]": nil,
		"data.a.b": nil, "data.sensors.temp": nil, "data.sensors.-1.temp": nil,
	} {
		p, err := ParsePath(path)
		if err != nil {
			if want != nil {
				t.Errorf("%s: %v", path, err)
			}
			continue
		}
		if got, ok := p.Lookup(doc); ok != (want != nil) || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, %v; want %v", path, got, ok, want)
		}
	}
	for _, whole := range []string{"", "  ", "$"} {
		if p, err := ParsePath(whole); err != nil || len(p) != 0 {
			t.Errorf("%q: %v, %v", whole, p, err)
		}
	}
	if p, err := ParsePath("[1].v"); err != nil || !reflect.DeepEqual(p, Path{"1", "v"}) {
		t.Errorf("[1].v: %v, %v", p, err)
	}
	for _, bad := range []string{"a..b", ".a", "a.", "a[", "a[x]", "a[0", "a[0]b", "a[]", "a[-1]", "a[+1]"} {
		if p, err := ParsePath(bad); err == nil {
			t.Errorf("%q was accepted as %q", bad, p)
		}
	}
}

func TestWrap(t *testing.T) {
	p, _ := ParsePath(`plc.set\.point`)
	doc, err := p.Wrap(42)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(doc); string(b) != `{"plc":{"set.point":42}}` {
		t.Errorf("%s", b)
	}
	p, _ = ParsePath("data[0].sp")
	if _, err := p.Wrap(42); err == nil {
		t.Error("a write to an element of an array was accepted")
	}
}

func TestCheckAddress(t *testing.T) {
	path := func(s string) *string { return &s }
	for topic, p := range map[string]*string{"plant/oven 1/temp": nil, "/a//b": path(""), "$SYS/broker/uptime": path("a.b"), "x": path(`d[0].a\.b`)} {
		if err := CheckAddress(topic, p); err != nil {
			t.Errorf("%s: %v", topic, err)
		}
	}
	for topic, p := range map[string]*string{"plant/+/temp": nil, "plant/#": nil, "$share/g/x": nil, "a\x00b": nil, "x": path("a..b")} {
		if CheckAddress(topic, p) == nil {
			t.Errorf("%q was accepted", topic)
		}
	}
}
