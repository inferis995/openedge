package protocolserver

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

func cand(id int, alias, typ string, writable bool, labels map[string]string) Candidate {
	t := uns.Tag{ID: id, OrgID: 3, Alias: alias, DataType: typ, Unit: "°C", Decimals: 1, SiteName: "Plant"}
	t.Node = topics.Placement{OrgID: 3, Site: "Plant", Area: "Hall", Gateway: "AHU1"}.Node()
	t.Measure = topics.Segment(alias)
	t.Topic = t.Node.Measure(t.Measure)
	return Candidate{Tag: t, Writable: writable, ValueLabels: labels}
}

func TestGenerate(t *testing.T) {
	cands := []Candidate{
		cand(1, "Supply temp", "REAL", false, nil),
		cand(2, "Setpoint", "REAL", true, nil),
		cand(3, "Enable", "BOOL", true, map[string]string{"0": "Off", "1": "On"}),
		cand(4, "Mode", "INT", true, map[string]string{"1": "Off", "2": "Comfort", "3": "Eco"}),
		cand(5, "Alarm", "BOOL", false, nil),
		cand(6, "Label", "STRING", false, nil),
		cand(7, "Locked setpoint", "REAL", true, nil), // the gateway takes no writes
	}
	existing := []Point{{TagID: 99, BACnetType: "AI", BACnetInstance: 1, BACnetName: "taken", OPCUAPath: "x"}}
	got := Generate(cands, existing, func(id int) bool { return id != 7 })
	want := []struct {
		typ      string
		inst     int
		writable bool
	}{{"AI", 2, false}, {"AV", 1, true}, {"BV", 1, true}, {"MSV", 1, true}, {"BI", 1, false}, {"AI", 3, false}, {"AI", 4, false}}
	if len(got) != len(want) {
		t.Fatalf("%d points", len(got))
	}
	for i, w := range want {
		p := got[i]
		if p.BACnetType != w.typ || p.BACnetInstance != w.inst || p.Writable != w.writable {
			t.Errorf("tag %d: %s:%d writable %v, want %s:%d %v", p.TagID, p.BACnetType, p.BACnetInstance, p.Writable, w.typ, w.inst, w.writable)
		}
		if err := p.Validate(); err != nil {
			t.Errorf("tag %d: %v", p.TagID, err)
		}
	}
	if got[0].OPCUAPath != "plant/hall/_unassigned/ahu1/supply-temp" || got[0].BACnetName != got[0].OPCUAPath {
		t.Errorf("path %q", got[0].OPCUAPath)
	}
	if got[0].COVIncrement != 0.1 || got[0].Units != "°C" {
		t.Errorf("cov %v units %q", got[0].COVIncrement, got[0].Units)
	}
	if got[5].BACnetEnabled {
		t.Error("a STRING tag exposed on BACnet")
	}
	if s := got[3].States(); len(s) != 3 || s[1] != "Comfort" {
		t.Errorf("states %v", s)
	}
	if s := got[2].States(); len(s) != 2 || s[1] != "On" {
		t.Errorf("binary states %v", s)
	}
	// Run again with the result as existing: nothing new.
	if again := Generate(cands, append(existing, got...), nil); len(again) != 0 {
		t.Errorf("regenerated %d", len(again))
	}
}

func TestValidate(t *testing.T) {
	bad := []Point{
		{BACnetType: "XX", BACnetName: "a", OPCUAPath: "a"},
		{BACnetType: "AI", BACnetName: "", OPCUAPath: "a"},
		{BACnetType: "AI", BACnetName: "a", OPCUAPath: "a//b"},
		{BACnetType: "AI", BACnetName: "a", OPCUAPath: "a", Writable: true},
		{BACnetType: "AV", BACnetName: "a", OPCUAPath: "a", BACnetInstance: 4194303},
	}
	for i := range bad {
		if bad[i].Validate() == nil {
			t.Errorf("%+v accepted", bad[i])
		}
	}
	s := DefaultSettings(7)
	if s.BACnetEnabled || s.OPCUAEnabled || s.BACnetWrites || s.OPCUAWrites {
		t.Error("a server or writes on by default")
	}
	s.OPCUAHostnames = []string{"bms.example.com", "10.0.0.5"}
	if err := s.Validate(); err != nil {
		t.Error(err)
	}
	s.OPCUAHostnames = []string{"bad host"}
	if s.Validate() == nil {
		t.Error("a host name with a space accepted")
	}
	s = DefaultSettings(7)
	s.BACnetWrites = true
	_ = s.Validate()
	if s.BACnetWrites {
		t.Error("writes kept on a server that is off")
	}
}
