package uns

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// Limit is one alarm rule of a measure, as its metadata shows it.
type Limit struct {
	Type      string   `json:"type"`
	Threshold *float64 `json:"threshold,omitempty"`
	Severity  string   `json:"severity,omitempty"`
}

// MeasureMeta is the retained …/{measure}/_meta payload: what a client needs
// to read the value without asking the platform anything.
type MeasureMeta struct {
	TagID       int      `json:"tag_id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	DataType    string   `json:"data_type"`
	Decimals    int      `json:"decimals,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Limits      []Limit  `json:"limits,omitempty"`
	Protocol    string   `json:"protocol"`
	Address     string   `json:"address"`
	Historized  bool     `json:"historized"`
	Machine     string   `json:"machine"`
	Topic       string   `json:"topic"`
}

// Point is one measure in a machine's metadata.
type Point struct {
	Measure  string `json:"measure"`
	TagID    int    `json:"tag_id"`
	Name     string `json:"name"`
	Unit     string `json:"unit,omitempty"`
	DataType string `json:"data_type"`
}

// MachineMeta is the retained …/{machine}/_meta payload.
type MachineMeta struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Type is the equipment type (an equipment template such as "ahu", or
	// what the person wrote); "gateway" for the placeholder machine of the
	// tags that belong to none.
	Type      string  `json:"type"`
	AssetID   int     `json:"asset_id,omitempty"`
	GatewayID int     `json:"gateway_id,omitempty"`
	Protocol  string  `json:"protocol,omitempty"`
	Points    []Point `json:"points"`
}

// Machine is one node of the tree with its measures.
type Machine struct {
	Node topics.Node
	Meta MachineMeta
}

// Machines groups placed tags by machine.
func Machines(tags []Tag) []Machine {
	byNode := map[string]*Machine{}
	var order []string
	for i := range tags {
		t := &tags[i]
		k := t.Node.String()
		m := byNode[k]
		if m == nil {
			m = &Machine{Node: t.Node, Meta: MachineMeta{Name: t.machineName, Points: []Point{}}}
			if t.AssetID > 0 {
				m.Meta.AssetID, m.Meta.Type, m.Meta.Description = t.AssetID, t.machineType, t.machineDescription
				if m.Meta.Type == "" {
					m.Meta.Type = "machine"
				}
			} else {
				m.Meta.Type, m.Meta.GatewayID, m.Meta.Protocol = "gateway", t.GatewayID, t.Protocol
			}
			byNode[k] = m
			order = append(order, k)
		}
		m.Meta.Points = append(m.Meta.Points, Point{Measure: t.Measure, TagID: t.ID, Name: t.Alias, Unit: t.Unit, DataType: t.DataType})
	}
	sort.Strings(order)
	out := make([]Machine, 0, len(order))
	for _, k := range order {
		m := byNode[k]
		sort.Slice(m.Meta.Points, func(i, j int) bool { return m.Meta.Points[i].Measure < m.Meta.Points[j].Measure })
		out = append(out, *m)
	}
	return out
}

// Meta builds the measure metadata of a tag; limits are its alarm rules.
func (t *Tag) Meta(limits []Limit) MeasureMeta {
	m := MeasureMeta{
		TagID: t.ID, Name: t.Alias, Unit: t.Unit, DataType: t.DataType, Decimals: t.Decimals,
		Limits: limits, Protocol: t.Protocol, Address: t.Code, Historized: t.Historize,
		Machine: t.Node.String(), Topic: t.Topic,
	}
	if t.ScalingEnabled {
		lo, hi := t.EuMin, t.EuMax
		if lo > hi {
			lo, hi = hi, lo
		}
		m.Min, m.Max = &lo, &hi
	}
	return m
}

// encode returns the JSON of a payload and a digest of it, so an unchanged
// payload is not published again.
func encode(v interface{}) ([]byte, string) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, ""
	}
	return b, Digest(b)
}

// Digest is what uns_retained records of a published document.
func Digest(doc []byte) string {
	sum := sha256.Sum256(doc)
	return hex.EncodeToString(sum[:12])
}
