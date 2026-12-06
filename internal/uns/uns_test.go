package uns

import (
	"encoding/json"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

func placed(id, gw int, alias string, eq *topics.Equipment) Tag {
	p := topics.Placement{OrgID: 7, Site: "Plant", Area: "Hall", Gateway: "GW " + string(rune('A'+gw-1)), Equipment: eq}
	t := Tag{ID: id, OrgID: 7, GatewayID: gw, Alias: alias, DataType: "REAL", Node: p.Node(), Measure: topics.Segment(alias),
		GatewayName: p.Gateway}
	if eq != nil {
		t.AssetID, t.machineName = 1, eq.Name
	} else {
		t.machineName = p.Gateway
	}
	return t
}

// Two tags of one machine whose names reduce to one level would overwrite
// each other's retained value: the first by id keeps the name.
func TestPlaceGivesEveryTagItsOwnTopic(t *testing.T) {
	press := &topics.Equipment{Site: "Plant", Area: "Hall", Line: "L1", Name: "Press"}
	tags := []Tag{
		placed(9, 2, "Pressure", press), // from another gateway, same machine
		placed(3, 1, "pressure", press),
		placed(4, 1, "Temp", press),
		placed(5, 1, "pressure", nil), // no machine: under its gateway, no clash
	}
	Place(tags)
	byID := map[int]string{}
	seen := map[string]int{}
	for _, tg := range tags {
		byID[tg.ID] = tg.Topic
		if other, dup := seen[tg.Topic]; dup {
			t.Errorf("tags %d and %d share %s", other, tg.ID, tg.Topic)
		}
		seen[tg.Topic] = tg.ID
		if a, ok := topics.ParseUNS(tg.Topic); !ok || a.Kind != topics.KindValue {
			t.Errorf("%s is not a value topic", tg.Topic)
		}
	}
	if byID[3] != "uns/7/plant/hall/l1/press/pressure" {
		t.Errorf("the first by id keeps the name: %s", byID[3])
	}
	if byID[9] != "uns/7/plant/hall/l1/press/pressure_9" {
		t.Errorf("the second gets its id: %s", byID[9])
	}
	if byID[5] != "uns/7/plant/hall/_unassigned/gw-a/pressure" {
		t.Errorf("a tag of no machine: %s", byID[5])
	}
}

// A pinned topic (a box, publishing where the platform said) is kept as it
// is, and a computed one never takes it.
func TestPinnedTopicsAreKept(t *testing.T) {
	press := &topics.Equipment{Site: "Plant", Area: "Hall", Name: "Press"}
	a := placed(2, 1, "Speed", press)
	b := placed(1, 1, "Speed", press)
	b.Pinned = true
	b.Measure = "speed"
	tags := []Tag{a, b}
	Place(tags)
	for _, tg := range tags {
		if tg.ID == 1 && tg.Topic != "uns/7/plant/hall/_default/press/speed" {
			t.Errorf("pinned: %s", tg.Topic)
		}
		if tg.ID == 2 && tg.Topic != "uns/7/plant/hall/_default/press/speed_2" {
			t.Errorf("computed beside a pinned one: %s", tg.Topic)
		}
	}
}

func TestMachinesAndMeta(t *testing.T) {
	press := &topics.Equipment{Site: "Plant", Area: "Hall", Line: "L1", Name: "Press"}
	tags := []Tag{placed(1, 1, "Pressure", press), placed(2, 1, "Temp", press), placed(3, 1, "Loose", nil)}
	tags[0].machineType = "press"
	tags[0].Unit, tags[0].ScalingEnabled, tags[0].EuMin, tags[0].EuMax = "bar", true, 0, 250
	Place(tags)
	ms := Machines(tags)
	if len(ms) != 2 {
		t.Fatalf("%d machines, want 2", len(ms))
	}
	var pressMeta, gwMeta *MachineMeta
	for i := range ms {
		switch ms[i].Node.Machine {
		case "press":
			pressMeta = &ms[i].Meta
		case "gw-a":
			gwMeta = &ms[i].Meta
		}
	}
	if pressMeta == nil || pressMeta.Type != "press" || len(pressMeta.Points) != 2 || pressMeta.Points[0].Measure != "pressure" {
		t.Errorf("press: %+v", pressMeta)
	}
	if gwMeta == nil || gwMeta.Type != "gateway" || gwMeta.GatewayID != 1 || len(gwMeta.Points) != 1 {
		t.Errorf("gateway placeholder: %+v", gwMeta)
	}
	th := 200.0
	m := tags[0].Meta([]Limit{{Type: "HIGH", Threshold: &th, Severity: "critical"}})
	b, _ := json.Marshal(m)
	var back map[string]interface{}
	_ = json.Unmarshal(b, &back)
	for _, k := range []string{"tag_id", "unit", "data_type", "protocol", "limits", "min", "max", "topic"} {
		if _, ok := back[k]; !ok {
			t.Errorf("measure metadata has no %q: %s", k, b)
		}
	}
	_, d1 := encode(m)
	_, d2 := encode(tags[0].Meta([]Limit{{Type: "HIGH", Threshold: &th, Severity: "critical"}}))
	if d1 == "" || d1 != d2 {
		t.Error("the same metadata gives different digests: it would be published at every pass")
	}
}
