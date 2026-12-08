package topics_test

import (
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

func TestSegmentIsOneSafeLevel(t *testing.T) {
	for in, want := range map[string]string{
		"Linea 1":           "linea-1",
		"Linea 1/2":         "linea-1-2",
		"Pompa_Ricircolo":   "pompa-ricircolo",
		"  Forno  ":         "forno",
		"a+b#c":             "a-b-c",
		"$SYS":              "-sys",
		"$$x":               "-$x",
		"nul\x00inside\x01": "nulinside",
		"":                  "unnamed",
		"   ":               "unnamed",
		"Temperatura °C":    "temperatura-°c",
	} {
		if got := topics.Segment(in); got != want {
			t.Errorf("Segment(%q) = %q, want %q", in, got, want)
		}
	}
	// Whatever goes in, what comes out is one level a broker cannot read as
	// a wildcard, a separator or a reserved level.
	for _, in := range []string{"+", "#", "/", "_", "_meta", "$", "a/+/#", "\x00", "_set", "__"} {
		s := topics.Segment(in)
		if s == "" || strings.ContainsAny(s, "+#/_\x00") || strings.HasPrefix(s, "$") {
			t.Errorf("Segment(%q) = %q is not a safe level", in, s)
		}
	}
}

func TestPlacement(t *testing.T) {
	loose := topics.Placement{OrgID: 7, Site: "Stabilimento Nord", Area: "Reparto 1", Gateway: "PLC Linea"}
	if got := loose.Node().Measure("temp"); got != "uns/7/stabilimento-nord/reparto-1/_unassigned/plc-linea/temp" {
		t.Errorf("a tag with no machine: %s", got)
	}

	// A machine's tags live under the machine, wherever their gateway is.
	eq := &topics.Equipment{Site: "Stabilimento Nord", Area: "Reparto 1", Line: "Linea 2", Name: "Pressa 3"}
	a := topics.Placement{OrgID: 7, Site: "Altro", Area: "Altrove", Gateway: "GW-A", Equipment: eq}
	b := topics.Placement{OrgID: 7, Site: "Altro", Area: "Altrove", Gateway: "GW-B", Equipment: eq}
	if a.Node() != b.Node() {
		t.Fatalf("moving the PLC to another gateway moved the machine: %v vs %v", a.Node(), b.Node())
	}
	if got := a.Node().Measure("pressione"); got != "uns/7/stabilimento-nord/reparto-1/linea-2/pressa-3/pressione" {
		t.Errorf("a machine's tag: %s", got)
	}
	noLine := topics.Placement{OrgID: 7, Equipment: &topics.Equipment{Site: "S", Area: "A", Name: "M"}}
	if got := noLine.Node().String(); got != "uns/7/s/a/_default/m" {
		t.Errorf("a machine with no line: %s", got)
	}
}

func TestBuildParseRoundTrip(t *testing.T) {
	n := topics.Placement{OrgID: 42, Equipment: &topics.Equipment{Site: "Plant A", Area: "Hall 1", Line: "L 1", Name: "Robot+1"}}.Node()
	loose := topics.Placement{OrgID: 3, Site: "s", Area: "a", Gateway: "Gw/1"}.Node()
	cases := []struct {
		topic string
		want  topics.Address
	}{
		{n.Measure("speed"), topics.Address{Kind: topics.KindValue, Node: n, Measure: "speed"}},
		{n.Measure(topics.DedupMeasure("speed", 99)), topics.Address{Kind: topics.KindValue, Node: n, Measure: "speed_99"}},
		{n.MeasureMeta("speed"), topics.Address{Kind: topics.KindMeasureMeta, Node: n, Measure: "speed"}},
		{n.MeasureSet("speed"), topics.Address{Kind: topics.KindSet, Node: n, Measure: "speed"}},
		{n.Meta(), topics.Address{Kind: topics.KindMachineMeta, Node: n}},
		{n.Event(topics.EventAlarm), topics.Address{Kind: topics.KindEvent, Node: n, Event: "alarm"}},
		{n.State(), topics.Address{Kind: topics.KindState, Node: n}},
		{n.OEE(), topics.Address{Kind: topics.KindOEE, Node: n}},
		{n.Batch(), topics.Address{Kind: topics.KindBatch, Node: n}},
		{n.Event("batch"), topics.Address{Kind: topics.KindEvent, Node: n, Event: "batch"}},
		{loose.Measure("t"), topics.Address{Kind: topics.KindValue, Node: loose, Measure: "t"}},
		{topics.AreaEvent(5, "Plant A", "Hall 1", "alarm"),
			topics.Address{Kind: topics.KindAreaEvent, Node: topics.Node{OrgID: 5, Site: "plant-a", Area: "hall-1"}, Event: "alarm"}},
		{topics.AreaState(5, "Plant A", "Hall 1"),
			topics.Address{Kind: topics.KindAreaState, Node: topics.Node{OrgID: 5, Site: "plant-a", Area: "hall-1"}}},
		{"uns/5/plant-a/hall-1/_energy",
			topics.Address{Kind: topics.KindAreaEnergy, Node: topics.Node{OrgID: 5, Site: "plant-a", Area: "hall-1"}}},
		{"uns/5/plant-a/_energy", topics.Address{Kind: topics.KindSiteEnergy, Node: topics.Node{OrgID: 5, Site: "plant-a"}}},
	}
	for _, c := range cases {
		got, ok := topics.ParseUNS(c.topic)
		if !ok {
			t.Errorf("ParseUNS(%q) refused what the builders produced", c.topic)
			continue
		}
		if got != c.want {
			t.Errorf("ParseUNS(%q) = %+v, want %+v", c.topic, got, c.want)
		}
		if back := got.Topic(); back != c.topic {
			t.Errorf("round trip: %q -> %q", c.topic, back)
		}
		if org, ok := topics.OrgOf(c.topic); !ok || org != c.want.Node.OrgID {
			t.Errorf("OrgOf(%q) = %d %v", c.topic, org, ok)
		}
	}
	if got := topics.Relative(n.Measure("speed")); got != "plant-a/hall-1/l-1/robot-1/speed" {
		t.Errorf("Relative = %q", got)
	}
}

func TestParseRefusesWhatWasNotBuilt(t *testing.T) {
	for _, topic := range []string{
		"", "uns", "uns/7", "data/7/s/a/_unassigned/gw/t", "uns/0/s/a/l/m/t", "uns/07/s/a/l/m/t",
		"uns/x/s/a/l/m/t", "uns/-1/s/a/l/m/t",
		"uns/7/_s/a/l/m/t",          // reserved where a site belongs
		"uns/7/s/a/_other/m/t",      // an unknown placeholder line
		"uns/7/s/a/l/_m/t",          // reserved machine
		"uns/7/s/a/l/m/_t",          // reserved measure
		"uns/7/s/a/l/m/t/_other",    // unknown leaf
		"uns/7/s/a/l/m/t/x",         // a ninth level of no shape
		"uns/7/s/a/l/m/t/_set/more", // too deep
		"uns/7/s/a/l/m/+",           // a wildcard is never a measure
		"uns/7/s/a/l/m/t_",          // an empty dedup id
		"uns/7/s/a/l/m/t_0",         // id zero
		"uns/7/s/a/l/m/t_1_2",
		"uns/7/s/a/_events",
		"uns/7/s/a/_meta",
		"uns/7/s/_state",
		"uns/7/s/a/_meta/x",
		"uns/7/s/a/l/m/_events/_x",
	} {
		if a, ok := topics.ParseUNS(topic); ok {
			t.Errorf("ParseUNS(%q) accepted: %+v", topic, a)
		}
	}
}

func TestFilters(t *testing.T) {
	if topics.OrgFilter(7) != "uns/7/#" {
		t.Error(topics.OrgFilter(7))
	}
	if topics.OrgSetFilter(7) != "uns/7/+/+/+/+/+/_set" {
		t.Error(topics.OrgSetFilter(7))
	}
	// The set filter has exactly the depth of a set topic.
	set := topics.Placement{OrgID: 7, Site: "s", Area: "a", Gateway: "g"}.Node().MeasureSet("m")
	if strings.Count(set, "/") != strings.Count(topics.OrgSetFilter(7), "/") ||
		strings.Count(set, "/") != strings.Count(topics.SetFilter, "/") {
		t.Errorf("%s does not have the depth of %s", set, topics.SetFilter)
	}
}
