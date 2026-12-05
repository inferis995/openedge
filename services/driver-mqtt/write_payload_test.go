package main

import "testing"

func strPtr(s string) *string { return &s }

func TestWritePayload(t *testing.T) {
	cases := []struct {
		value interface{}
		typ   string
		path  *string
		want  string
	}{
		{42.0, "INT", nil, "42"},
		{true, "BOOL", nil, "true"},
		{42.0, "INT", strPtr("setpoint"), `{"setpoint":42}`},
		{21.5, "REAL", strPtr("$.plc.sp"), `{"plc":{"sp":21.5}}`},
		{1.0, "BOOL", strPtr("run"), `{"run":true}`},
	}
	for _, c := range cases {
		got, err := writePayload(c.value, c.typ, c.path)
		if err != nil || got != c.want {
			t.Errorf("%v %s %v: %q, %v; want %q", c.value, c.typ, c.path, got, err, c.want)
		}
	}
	if _, err := writePayload(1.0, "INT", strPtr("data.0.sp")); err == nil {
		t.Error("an array index in the path was accepted")
	}
	if _, err := writePayload(40000.0, "INT", strPtr("sp")); err == nil {
		t.Error("an out-of-range value was accepted")
	}
}

func TestWriteTopicFor(t *testing.T) {
	if got, _ := writeTopicFor("plant/pump1", ""); got != "plant/pump1/set" {
		t.Errorf("default suffix: %s", got)
	}
	if got, _ := writeTopicFor("plant/pump1", "/cmd"); got != "plant/pump1/cmd" {
		t.Errorf("custom suffix: %s", got)
	}
	if _, err := writeTopicFor("plant/+/state", ""); err == nil {
		t.Error("a wildcard topic was accepted")
	}
}
