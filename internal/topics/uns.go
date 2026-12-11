package topics

import (
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/naming"
)

// The Unified Namespace: the one tree every value, every piece of metadata,
// every event and every write of a plant lives on.
//
//	uns/{org}/{site}/{area}/{line}/{machine}/{measure}            value (retained)
//	uns/{org}/{site}/{area}/{line}/{machine}/{measure}/_meta      measure metadata (retained)
//	uns/{org}/{site}/{area}/{line}/{machine}/{measure}/_set       write request
//	uns/{org}/{site}/{area}/{line}/{machine}/_meta                machine metadata (retained)
//	uns/{org}/{site}/{area}/{line}/{machine}/_events/{kind}       machine events (alarm, …)
//	uns/{org}/{site}/{area}/{line}/{machine}/_state               machine state
//	uns/{org}/{site}/{area}/{line}/{machine}/_oee                 machine OEE
//	uns/{org}/{site}/{area}/_events/{kind}                        area events
//	uns/{org}/{site}/{area}/_state                                area state: the shift (retained)
//	uns/{org}/{site}/{area}/_energy                               area energy summary (retained, module energy)
//	uns/{org}/{site}/_energy                                      site energy summary (retained, module energy)
//
// {org} is the organization's numeric id: it never changes and is never
// reused, so a rename cannot move a tenant's tree, and a new organization can
// never inherit the retained messages (or the grants) of a deleted one with
// the same name. Every other level is a name reduced by Segment.
//
// A level the platform reserves starts with '_'. Segment never produces one —
// naming.Slug turns '_' into '-' — so a reserved level can never be mistaken
// for a site, an area, a machine or a measure, whatever people call them.
// docs/adr/0001-unified-namespace.md explains the choices.
const (
	// UNSRoot is the first level of every UNS topic.
	UNSRoot = "uns"
	// UNSFilter is what a platform service subscribes to.
	UNSFilter = UNSRoot + "/#"
	// SetFilter matches every write request of every organization.
	SetFilter = UNSRoot + "/+/+/+/+/+/+/" + LeafSet

	// LineUnassigned is the line of the tags that belong to no machine: they
	// live under their gateway, {area}/_unassigned/{gateway}/{measure}.
	LineUnassigned = "_unassigned"
	// LineDefault is the line of a machine that has none.
	LineDefault = "_default"

	LeafMeta   = "_meta"
	LeafSet    = "_set"
	LeafEvents = "_events"
	LeafState  = "_state"
	LeafOEE    = "_oee"
	// LeafEnergy is a site's or an area's energy summary (internal/energy).
	LeafEnergy = "_energy"
	// LeafOrder is a machine's current production order (docs/modules/MES.md).
	LeafOrder = "_order"
	// LeafFaults is a machine's active HVAC faults (docs/modules/BUILDINGS.md).
	LeafFaults = "_faults"
	// LeafBatch is the batch running on a machine (a unit, docs/modules/BATCH.md).
	LeafBatch = "_batch"

	// EventAlarm is the kind of an alarm state transition.
	EventAlarm = "alarm"
)

// Segment reduces a human-written name to one UNS topic level: the canonical
// naming.Slug, then made MQTT-safe — no '+' or '#' (wildcards), no control
// characters (NUL included), no leading '$' (broker-internal topics). '/' is
// already gone: naming.Slug turns it into '-'. Never empty.
func Segment(name string) string {
	s := naming.Slug(name)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '+' || r == '#':
			b.WriteByte('-')
		case r < 0x20 || r == 0x7f:
			// dropped
		default:
			b.WriteRune(r)
		}
	}
	s = b.String()
	if strings.HasPrefix(s, "$") {
		s = "-" + s[1:]
	}
	if s == "" {
		return "unnamed"
	}
	return s
}

// DedupMeasure names a measure whose name another measure of the same
// machine already took: the first by tag id keeps the plain name, the others
// get their tag id after a '_', which no name can contain.
func DedupMeasure(measure string, tagID int) string {
	return measure + "_" + strconv.Itoa(tagID)
}

// Node is one machine of the tree: everything above the measures. Its fields
// are topic levels already (Segment output, or a reserved placeholder).
type Node struct {
	OrgID   int
	Site    string
	Area    string
	Line    string
	Machine string
}

// Equipment is where a machine is: its own site and area (not its
// gateway's), its optional line and its name.
type Equipment struct {
	Site, Area, Line, Name string
}

// Placement is everything that decides where a tag lives.
type Placement struct {
	OrgID int
	// Site, Area and Gateway are the names of the tag's gateway and where the
	// gateway is. Used only for a tag that belongs to no machine.
	Site, Area, Gateway string
	// Equipment is the machine the tag belongs to, if any. Then the
	// gateway plays no part: moving a PLC to another gateway leaves the
	// topic as it is.
	Equipment *Equipment
}

// Node is the machine the placement puts the tag under.
func (p Placement) Node() Node {
	if e := p.Equipment; e != nil {
		line := LineDefault
		if strings.TrimSpace(e.Line) != "" {
			line = Segment(e.Line)
		}
		return Node{OrgID: p.OrgID, Site: Segment(e.Site), Area: Segment(e.Area), Line: line, Machine: Segment(e.Name)}
	}
	return Node{OrgID: p.OrgID, Site: Segment(p.Site), Area: Segment(p.Area), Line: LineUnassigned, Machine: Segment(p.Gateway)}
}

// String is the machine's topic: uns/{org}/{site}/{area}/{line}/{machine}.
func (n Node) String() string {
	return OrgPrefix(n.OrgID) + n.Site + "/" + n.Area + "/" + n.Line + "/" + n.Machine
}

// Measure is the retained value topic of one of the machine's measures.
func (n Node) Measure(measure string) string { return n.String() + "/" + measure }

// MeasureMeta is the retained metadata of a measure.
func (n Node) MeasureMeta(measure string) string { return n.Measure(measure) + "/" + LeafMeta }

// MeasureSet is where a write to a measure is requested.
func (n Node) MeasureSet(measure string) string { return n.Measure(measure) + "/" + LeafSet }

// Meta is the retained metadata of the machine.
func (n Node) Meta() string { return n.String() + "/" + LeafMeta }

// Event is where the machine's events of a kind go (EventAlarm, …).
func (n Node) Event(kind string) string { return n.String() + "/" + LeafEvents + "/" + Segment(kind) }

// State is the machine's state topic.
func (n Node) State() string { return n.String() + "/" + LeafState }

// OEE is the machine's OEE topic.
func (n Node) OEE() string { return n.String() + "/" + LeafOEE }

// Order is the machine's current production order (retained, module
// production_orders).
func (n Node) Order() string { return n.String() + "/" + LeafOrder }

// Faults is the machine's active faults (retained, module fdd).
func (n Node) Faults() string { return n.String() + "/" + LeafFaults }

// Batch is the batch running on the machine (retained, module batch).
func (n Node) Batch() string { return n.String() + "/" + LeafBatch }

// AreaEvent is where an area's events of a kind go: those that belong to no
// one machine.
func AreaEvent(orgID int, site, area, kind string) string {
	return OrgPrefix(orgID) + Segment(site) + "/" + Segment(area) + "/" + LeafEvents + "/" + Segment(kind)
}

// AreaState is an area's state (the shift running in it), retained.
func AreaState(orgID int, site, area string) string {
	return OrgPrefix(orgID) + Segment(site) + "/" + Segment(area) + "/" + LeafState
}

// OrgPrefix is "uns/{org}/", the root of one organization's tree.
func OrgPrefix(orgID int) string { return UNSRoot + "/" + strconv.Itoa(orgID) + "/" }

// OrgFilter is everything of one organization: what its logins may read.
func OrgFilter(orgID int) string { return OrgPrefix(orgID) + "#" }

// OrgSetFilter is every write request of one organization.
func OrgSetFilter(orgID int) string { return OrgPrefix(orgID) + "+/+/+/+/+/" + LeafSet }

// Kind is what a UNS topic carries.
type Kind int

// The kinds of UNS topic.
const (
	KindValue Kind = iota + 1
	KindMeasureMeta
	KindSet
	KindMachineMeta
	KindEvent
	KindState
	KindOEE
	KindAreaEvent
	KindAreaState
	KindAreaEnergy
	KindSiteEnergy
	KindOrder
	KindFaults
	KindBatch
)

// Address is a parsed UNS topic.
type Address struct {
	Kind    Kind
	Node    Node   // for KindAreaEvent and KindAreaState only OrgID, Site and Area
	Measure string // value, measure meta, set
	Event   string // event kinds
}

// Topic builds the address back into its topic.
func (a *Address) Topic() string {
	switch a.Kind {
	case KindValue:
		return a.Node.Measure(a.Measure)
	case KindMeasureMeta:
		return a.Node.MeasureMeta(a.Measure)
	case KindSet:
		return a.Node.MeasureSet(a.Measure)
	case KindMachineMeta:
		return a.Node.Meta()
	case KindEvent:
		return a.Node.Event(a.Event)
	case KindState:
		return a.Node.State()
	case KindOEE:
		return a.Node.OEE()
	case KindOrder:
		return a.Node.Order()
	case KindFaults:
		return a.Node.Faults()
	case KindBatch:
		return a.Node.Batch()
	case KindAreaEvent:
		return OrgPrefix(a.Node.OrgID) + a.Node.Site + "/" + a.Node.Area + "/" + LeafEvents + "/" + a.Event
	case KindAreaState:
		return OrgPrefix(a.Node.OrgID) + a.Node.Site + "/" + a.Node.Area + "/" + LeafState
	case KindAreaEnergy:
		return OrgPrefix(a.Node.OrgID) + a.Node.Site + "/" + a.Node.Area + "/" + LeafEnergy
	case KindSiteEnergy:
		return OrgPrefix(a.Node.OrgID) + a.Node.Site + "/" + LeafEnergy
	}
	return ""
}

// OrgOf reads only the organization of a UNS topic: what a consumer needs to
// know whose it is, cheaply, before anything else.
func OrgOf(topic string) (int, bool) {
	rest, ok := strings.CutPrefix(topic, UNSRoot+"/")
	if !ok {
		return 0, false
	}
	org, _, _ := strings.Cut(rest, "/")
	return parseOrg(org)
}

// Relative is a UNS topic without "uns/{org}/": site/area/line/machine/…,
// what a forward puts under its own prefix.
func Relative(topic string) string {
	rest, ok := strings.CutPrefix(topic, UNSRoot+"/")
	if !ok {
		return ""
	}
	_, after, ok := strings.Cut(rest, "/")
	if !ok {
		return ""
	}
	return after
}

func parseOrg(s string) (int, bool) {
	if s == "" || s[0] == '0' || len(s) > 10 {
		return 0, false
	}
	id, err := strconv.Atoi(s)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// name is a level that must be a Segment: not empty, not reserved, nothing
// a broker would read as a wildcard or a separator.
func name(s string) bool {
	return s != "" && s[0] != '$' && !strings.ContainsAny(s, "_+#/\x00")
}

func line(s string) bool { return s == LineUnassigned || s == LineDefault || name(s) }

// ParseUNS reads a UNS topic. It refuses anything that Node and its methods
// would not have produced: a reserved level where a name belongs, a name
// where a reserved level belongs, a level count of no known shape.
func ParseUNS(topic string) (Address, bool) {
	p := strings.Split(topic, "/")
	if len(p) == 4 && p[0] == UNSRoot && p[3] == LeafEnergy {
		if org, ok := parseOrg(p[1]); ok && name(p[2]) {
			return Address{Kind: KindSiteEnergy, Node: Node{OrgID: org, Site: p[2]}}, true
		}
		return Address{}, false
	}
	if len(p) < 5 || p[0] != UNSRoot {
		return Address{}, false
	}
	org, ok := parseOrg(p[1])
	if !ok || !name(p[2]) || !name(p[3]) {
		return Address{}, false
	}
	if len(p) == 5 {
		if p[4] == LeafState {
			return Address{Kind: KindAreaState, Node: Node{OrgID: org, Site: p[2], Area: p[3]}}, true
		}
		if p[4] == LeafEnergy {
			return Address{Kind: KindAreaEnergy, Node: Node{OrgID: org, Site: p[2], Area: p[3]}}, true
		}
		return Address{}, false
	}
	if len(p) == 6 {
		if p[4] == LeafEvents && name(p[5]) {
			return Address{Kind: KindAreaEvent, Node: Node{OrgID: org, Site: p[2], Area: p[3]}, Event: p[5]}, true
		}
		return Address{}, false
	}
	if !line(p[4]) || !name(p[5]) {
		return Address{}, false
	}
	n := Node{OrgID: org, Site: p[2], Area: p[3], Line: p[4], Machine: p[5]}
	switch len(p) {
	case 7:
		return machineLeaf(n, p[6])
	case 8:
		return measureLeaf(n, p[6], p[7])
	}
	return Address{}, false
}

// machineLeaf reads the seventh level: a measure, or what the machine says
// about itself.
func machineLeaf(n Node, leaf string) (Address, bool) {
	switch leaf {
	case LeafMeta:
		return Address{Kind: KindMachineMeta, Node: n}, true
	case LeafState:
		return Address{Kind: KindState, Node: n}, true
	case LeafOEE:
		return Address{Kind: KindOEE, Node: n}, true
	case LeafOrder:
		return Address{Kind: KindOrder, Node: n}, true
	case LeafFaults:
		return Address{Kind: KindFaults, Node: n}, true
	case LeafBatch:
		return Address{Kind: KindBatch, Node: n}, true
	}
	if measure(leaf) {
		return Address{Kind: KindValue, Node: n, Measure: leaf}, true
	}
	return Address{}, false
}

// measureLeaf reads the seventh and eighth levels: a machine's events, or a
// measure's metadata or write request.
func measureLeaf(n Node, first, second string) (Address, bool) {
	if first == LeafEvents {
		if name(second) {
			return Address{Kind: KindEvent, Node: n, Event: second}, true
		}
		return Address{}, false
	}
	if !measure(first) {
		return Address{}, false
	}
	switch second {
	case LeafMeta:
		return Address{Kind: KindMeasureMeta, Node: n, Measure: first}, true
	case LeafSet:
		return Address{Kind: KindSet, Node: n, Measure: first}, true
	}
	return Address{}, false
}

// measure is a measure level: a name, possibly with the "_{tag id}" a
// duplicate gets (DedupMeasure).
func measure(s string) bool {
	if name(s) {
		return true
	}
	i := strings.LastIndexByte(s, '_')
	if i <= 0 || !name(s[:i]) {
		return false
	}
	_, ok := parseOrg(s[i+1:]) // a positive id, no leading zero
	return ok
}
