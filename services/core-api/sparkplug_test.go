package main

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// A DCMD names a measure of the device of its topic, by alias (the tag id)
// or by name; anything else is refused.
func TestCommandTarget(t *testing.T) {
	press := topics.Node{OrgID: 2, Site: "plant", Area: "line", Line: "linea-a", Machine: "pressa-1"}
	own := topics.Node{OrgID: 2, Site: "plant", Area: "line", Line: topics.LineUnassigned, Machine: "mb"}
	tags := []uns.Tag{
		{ID: 1, GatewayID: 1, Node: own, Measure: "mb-setpoint"},
		{ID: 3, GatewayID: 1, AssetID: 9, Node: press, Measure: "mb-dint"},
	}
	uns.Place(tags)
	cases := []struct {
		device string
		m      sparkplug.Metric
		want   int
	}{
		{"mb", sparkplug.Metric{Name: "mb-setpoint"}, 1},
		{"mb", sparkplug.Metric{Alias: 1}, 1},
		{"pressa-1", sparkplug.Metric{Alias: 3}, 3},
		{"mb", sparkplug.Metric{Alias: 3}, 0}, // another device's measure
		{"pressa-1", sparkplug.Metric{Name: "mb-setpoint"}, 0},
		{"nope", sparkplug.Metric{Alias: 1}, 0},
		{"mb", sparkplug.Metric{}, 0},
	}
	for _, c := range cases {
		got, why := commandTarget(tags, c.device, &c.m)
		switch {
		case c.want == 0 && got != nil:
			t.Errorf("%s %+v: found tag %d, want refused", c.device, c.m, got.ID)
		case c.want != 0 && (got == nil || got.ID != c.want):
			t.Errorf("%s %+v: got %v (%s), want tag %d", c.device, c.m, got, why, c.want)
		}
	}
}

func TestCommandValueIsWhatTheWritePathReads(t *testing.T) {
	for in, want := range map[interface{}]interface{}{
		int32(-7): float64(-7), int64(2468): float64(2468), uint64(3): float64(3),
		float32(21.5): 21.5, float32(0.1): 0.1, 2.25: 2.25, true: true, "x": "x",
	} {
		if got := commandValue(in); got != want {
			t.Errorf("commandValue(%T %v) = %T %v, want %v", in, in, got, got, want)
		}
	}
}
