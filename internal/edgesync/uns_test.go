package edgesync

import (
	"reflect"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// A box receives the namespace topics of its own tags only: another box's
// tags are none of its business, and their names would leak to it.
func TestFilterTreeNarrowsTheTopics(t *testing.T) {
	box := 5
	c := &Config{
		Gateways:  []models.Gateway{{ID: 1, EdgeAgentID: &box}, {ID: 2}},
		Tags:      []models.Tag{{ID: 10, GatewayID: 1}, {ID: 20, GatewayID: 2}},
		UNSTopics: map[int]string{10: "uns/1/s/a/_unassigned/g1/t", 20: "uns/1/s/a/_unassigned/g2/t"},
	}
	c.FilterTree(5, []Box{{ID: 5, Scope: ScopeAssigned}})
	if !reflect.DeepEqual(c.UNSTopics, map[int]string{10: "uns/1/s/a/_unassigned/g1/t"}) {
		t.Errorf("topics after filtering: %v", c.UNSTopics)
	}
}

// What changed between two configurations: the old topic of a moved tag and
// of a removed one are stale; the gateways of the moved and new ones reload.
func TestPinChanges(t *testing.T) {
	before := map[int]pin{
		1: {topic: "uns/1/s/a/_unassigned/g1/a", gateway: 1},
		2: {topic: "uns/1/s/a/l/m/b", gateway: 1},
		3: {topic: "uns/1/s/a/_unassigned/g2/c", gateway: 2},
	}
	cfg := &Config{
		Tags: []models.Tag{{ID: 1, GatewayID: 1}, {ID: 2, GatewayID: 1}, {ID: 4, GatewayID: 3}},
		UNSTopics: map[int]string{
			1: "uns/1/s/a/_unassigned/g1/a", // unchanged
			2: "uns/1/s/a/l/m2/b",           // moved to another machine
			4: "uns/1/s/a/_unassigned/g3/d", // new
		}, // 3 removed
	}
	ch := pinChanges(before, cfg)
	if want := []string{"uns/1/s/a/_unassigned/g2/c", "uns/1/s/a/l/m/b"}; !reflect.DeepEqual(ch.StaleTopics, want) {
		t.Errorf("stale %v, want %v", ch.StaleTopics, want)
	}
	if want := []int{1, 3}; !reflect.DeepEqual(ch.Gateways, want) {
		t.Errorf("gateways %v, want %v", ch.Gateways, want)
	}
}
