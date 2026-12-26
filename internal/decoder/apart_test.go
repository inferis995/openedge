package decoder

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// What a script gives is the same as in the process of a driver, and what JSON
// does not have is said in words.
func TestDecodeApart(t *testing.T) {
	r, err := DecodeApart(t.Context(), `function decode(m){ console.log(m.topic); var p = m.text.split(";");
		return {ts: "2026-03-30T09:15:00Z", values: {temp: parseFloat(p[0]), hum: parseFloat(p[1]), big: 9007199254740991, more: [1/0]}}; }`,
		[]byte("21.5"), "a/b", now)
	if err != nil || len(r.Samples) != 1 || strings.Join(r.Logs, "") != "a/b" {
		t.Fatalf("%+v, %v", r, err)
	}
	s := r.Samples[0]
	if got, _ := json.Marshal(s.Values); string(got) != `{"big":9007199254740991,"hum":"NaN","more":["+Inf"],"temp":21.5}` ||
		!s.Timed || !s.Time.Equal(time.Date(2026, 3, 30, 9, 15, 0, 0, time.UTC)) {
		t.Errorf("%s at %s", got, s.Time)
	}
	if _, err = DecodeApart(t.Context(), `function decode(m){ throw new Error("bad frame"); }`, nil, "", now); err == nil || !strings.Contains(err.Error(), "bad frame") {
		t.Errorf("%v", err)
	}
}

// A script that wants all the memory of the machine ends, and nothing else
// does.
func TestScriptsApartHaveLimits(t *testing.T) {
	for script, why := range map[string]string{
		`function decode(m){ return {x: new ArrayBuffer(1e13).byteLength}; }`:                                 "memory",
		`function decode(m){ return {x: new ArrayBuffer(1e18).byteLength}; }`:                                 "",
		`function decode(m){ var s = "x".repeat(1e6); return {x: s.replace(/x/g, "y".repeat(1e6)).length}; }`: "memory",
		`function decode(m){ var a = []; for (var s = "x".repeat(1e7), i = 0;; i++) { a.push(s + i); } }`:     "stopped", // by the one limit or the other
		`function decode(m){ for(;;){} }`: "time limit",
	} {
		if r, err := DecodeApart(t.Context(), script, nil, "", now); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %+v, %v", script, r, err)
		}
	}
	if err := CheckApart(t.Context(), `var all = new ArrayBuffer(1e13); function decode(m){}`); err == nil || !strings.Contains(err.Error(), "memory") {
		t.Errorf("a script that takes the memory as it is loaded: %v", err)
	}
	if err := CheckApart(t.Context(), `var x = 1;`); err == nil || !strings.Contains(err.Error(), "must define a function decode") {
		t.Errorf("%v", err)
	}
	if err := CheckApart(t.Context(), `function decode(m){}`); err != nil {
		t.Error(err)
	}
}
