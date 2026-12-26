package sparkplug

import (
	"sort"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// How the Unified Namespace maps onto Sparkplug B (docs/adr/0002-sparkplug-
// on-every-driver.md):
//
//	uns/{org}/{site}/{area}/{line}/{machine}/{measure}
//	spBv1.0/{group}/DDATA/{edge node}/{device}   metric {measure}, alias {tag id}
//
//	group      org-{org id}              the organization: one grant per tenant
//	edge node  {gateway}_{gateway id}    the driver of one gateway (one MQTT session)
//	device     {machine}                 a machine the gateway reads (the UNS machine level)
//	metric     {measure}                 the UNS measure level, aliased by the tag id
//
// The group is the organization's id, as uns/{org} is: a rename moves
// nothing, an id is never reused, and the broker's grant spBv1.0/org-{id}/…
// covers exactly one tenant. The old group, "{org slug}-{site slug}", could
// be produced by two organizations ("acme" + site "a-b", "acme-a" + site
// "b").
//
// The edge node carries the gateway's id after a '_', which no name level
// can contain (topics.Segment never produces one): two gateways of the same
// name are two edge nodes, and the platform reads the gateway straight off
// the topic.

// groupPrefix starts every OpenEdge group id.
const groupPrefix = "org-"

// GroupID is an organization's Sparkplug group: org-{id}.
func GroupID(orgID int) string { return groupPrefix + strconv.Itoa(orgID) }

// ParseGroupID reads the organization out of a group id.
func ParseGroupID(group string) (int, bool) {
	rest, ok := strings.CutPrefix(group, groupPrefix)
	if !ok {
		return 0, false
	}
	return positive(rest)
}

// EdgeNodeID is a gateway's edge node: {gateway}_{id}.
func EdgeNodeID(gatewayName string, gatewayID int) string {
	return topics.Segment(gatewayName) + "_" + strconv.Itoa(gatewayID)
}

// ParseEdgeNodeID reads the gateway out of an edge node id.
func ParseEdgeNodeID(node string) (int, bool) {
	i := strings.LastIndexByte(node, '_')
	if i <= 0 {
		return 0, false
	}
	return positive(node[i+1:])
}

func positive(s string) (int, bool) {
	if s == "" || s[0] == '0' || len(s) > 10 {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// Topic builds a Sparkplug topic from levels that are already valid (no
// reduction here: the identities above are built to be levels).
func Topic(group, messageType, node, device string) string {
	t := Namespace + "/" + group + "/" + messageType + "/" + node
	if device != "" {
		t += "/" + device
	}
	return t
}

// OrgFilter is everything Sparkplug of one organization.
func OrgFilter(orgID int) string { return Namespace + "/" + GroupID(orgID) + "/#" }

// MetricDef is one measure as a gateway's births declare it.
type MetricDef struct {
	TagID    int
	Name     string // the UNS measure
	DataType MetricDataType
	Unit     string
	Label    string // the tag's own name (alias)
	EngLow   *float64
	EngHigh  *float64
	Topic    string // the UNS value topic
}

// DeviceDef is one machine a gateway reads.
type DeviceDef struct {
	ID          string
	Node        topics.Node
	Name        string
	Type        string
	Description string
	Metrics     []MetricDef
}

// Devices groups a gateway's placed tags by machine: one Sparkplug device per
// UNS machine. Two machines whose level is the same (two areas, one name)
// would be one device: the first keeps the name, the others get the
// machine's id after a '_' (or the first tag's id, for a gateway's own).
func Devices(tags []uns.Tag) []DeviceDef {
	type acc struct {
		def     DeviceDef
		assetID int
		first   int
	}
	byNode := map[string]*acc{}
	var keys []string
	for i := range tags {
		t := &tags[i]
		k := t.Node.String()
		a := byNode[k]
		if a == nil {
			a = &acc{def: DeviceDef{Node: t.Node, Name: t.MachineName(), Type: t.MachineType(),
				Description: t.MachineDescription()}, assetID: t.AssetID, first: t.ID}
			byNode[k] = a
			keys = append(keys, k)
		}
		if t.ID < a.first {
			a.first = t.ID
		}
		a.def.Metrics = append(a.def.Metrics, metricDef(t))
	}
	// Deterministic: by machine id (a gateway's own first), then topic.
	sort.Slice(keys, func(i, j int) bool {
		a, b := byNode[keys[i]], byNode[keys[j]]
		if a.assetID != b.assetID {
			return a.assetID < b.assetID
		}
		return keys[i] < keys[j]
	})
	taken := map[string]bool{}
	out := make([]DeviceDef, 0, len(keys))
	for _, k := range keys {
		a := byNode[k]
		id := a.def.Node.Machine
		if taken[id] {
			n := a.assetID
			if n == 0 {
				n = a.first
			}
			id += "_" + strconv.Itoa(n)
		}
		taken[id] = true
		a.def.ID = id
		sort.Slice(a.def.Metrics, func(i, j int) bool { return a.def.Metrics[i].TagID < a.def.Metrics[j].TagID })
		out = append(out, a.def)
	}
	return out
}

func metricDef(t *uns.Tag) MetricDef {
	m := MetricDef{TagID: t.ID, Name: t.Measure, DataType: SparkplugType(t.DataType, t.ScalingEnabled),
		Unit: t.Unit, Label: t.Alias, Topic: t.Topic}
	if t.ScalingEnabled {
		lo, hi := t.EuMin, t.EuMax
		if lo > hi {
			lo, hi = hi, lo
		}
		m.EngLow, m.EngHigh = &lo, &hi
	}
	return m
}

// SparkplugType is the Sparkplug type of a tag's values. A scaled tag
// carries engineering units, a double whatever its raw type; a REAL is a
// double too, so the value is the same one the namespace carries (a float
// would round a meter's reading).
func SparkplugType(dataType string, scaled bool) MetricDataType {
	switch models.ShownType(dataType, scaled).Name {
	case "BOOL":
		return DataTypeBoolean
	case "INT":
		return DataTypeInt16
	case "UINT":
		return DataTypeUInt16
	case "DINT":
		return DataTypeInt32
	case "UDINT":
		return DataTypeUInt32
	case "LINT":
		return DataTypeInt64
	case "ULINT":
		return DataTypeUInt64
	case "STRING":
		return DataTypeString
	}
	return DataTypeDouble
}
