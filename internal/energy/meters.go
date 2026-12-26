package energy

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Meter kinds.
const (
	KindGeneral = "general" // a supply point: the utility's meter, a main switchboard
	KindSub     = "sub"     // a sub-meter under another meter
	KindVirtual = "virtual" // bound to a calculated tag (internal/calc)
)

// Meter modes: how its tag becomes a quantity.
const (
	ModeCounter = "counter" // an energy counter: its growth (resets and rollovers handled)
	ModePower   = "power"   // a rate (kW, Sm³/h): its time integral
)

// Meter is one point of the meter tree, bound to a tag.
type Meter struct {
	ID       int    `json:"id"`
	OrgID    int    `json:"org_id"`
	SiteID   int    `json:"site_id"`
	AreaID   *int   `json:"area_id"`
	ParentID *int   `json:"parent_id"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	Kind     string `json:"kind"`
	Carrier  string `json:"carrier"`
	TagID    *int   `json:"tag_id"`
	Mode     string `json:"mode"`
	// Multiplier turns the tag's unit into the carrier's: 0.001 for a
	// counter in Wh, a CT ratio, 1 by default.
	Multiplier float64 `json:"multiplier"`
	// PowerTagID is the power (kW) the peak forecast reads; a meter in
	// power mode reads its own tag.
	PowerTagID      *int     `json:"power_tag_id"`
	CostCenter      string   `json:"cost_center"`
	ContractedKW    *float64 `json:"contracted_kw"`
	PeakThresholdKW *float64 `json:"peak_threshold_kw"`
	Enabled         bool     `json:"enabled"`
	Notes           string   `json:"notes"`
}

// Normalize fills the defaults.
func (m *Meter) Normalize() {
	m.Name = strings.TrimSpace(m.Name)
	m.Code = strings.TrimSpace(m.Code)
	m.CostCenter = strings.TrimSpace(m.CostCenter)
	if m.Kind == "" {
		if m.ParentID != nil {
			m.Kind = KindSub
		} else {
			m.Kind = KindGeneral
		}
	}
	if m.Mode == "" {
		m.Mode = ModeCounter
	}
	if m.Carrier == "" {
		m.Carrier = Electricity
	}
	if m.Multiplier == 0 {
		m.Multiplier = 1
	}
}

// Validate checks the meter alone; what it points at (site, tag, parent) is
// checked against the database by the store.
func (m *Meter) Validate() error {
	if m.Name == "" || len(m.Name) > 120 {
		return fmt.Errorf("a meter needs a name of 1 to 120 characters")
	}
	if len(m.Code) > 64 || len(m.CostCenter) > 120 || len(m.Notes) > 2000 {
		return fmt.Errorf("code is at most 64 characters, cost center 120, notes 2000")
	}
	if m.Kind != KindGeneral && m.Kind != KindSub && m.Kind != KindVirtual {
		return fmt.Errorf("kind is general, sub or virtual")
	}
	if m.Mode != ModeCounter && m.Mode != ModePower {
		return fmt.Errorf("mode is counter or power")
	}
	if _, ok := CarrierByKey(m.Carrier); !ok {
		return fmt.Errorf("unknown carrier %q", m.Carrier)
	}
	if m.SiteID <= 0 {
		return fmt.Errorf("choose the meter's site")
	}
	if m.Kind == KindSub && m.ParentID == nil {
		return fmt.Errorf("a sub-meter needs its parent meter")
	}
	if m.ParentID != nil && m.ID > 0 && *m.ParentID == m.ID {
		return fmt.Errorf("a meter cannot be its own parent")
	}
	if m.Kind == KindVirtual && m.TagID == nil {
		return fmt.Errorf("a virtual meter is bound to a calculated tag")
	}
	return m.validateNumbers()
}

// validateNumbers checks the multiplier and the powers.
func (m *Meter) validateNumbers() error {
	if math.IsNaN(m.Multiplier) || math.IsInf(m.Multiplier, 0) || m.Multiplier <= 0 || m.Multiplier > 1e9 {
		return fmt.Errorf("the multiplier must be greater than zero")
	}
	for name, v := range map[string]*float64{"contracted_kw": m.ContractedKW, "peak_threshold_kw": m.PeakThresholdKW} {
		if v != nil && (*v <= 0 || *v > 1e7) {
			return fmt.Errorf("%s must be greater than zero", name)
		}
	}
	return nil
}

// PeakTag is the power tag the peak forecast reads, and whether it is a
// counter (then power is worked out from its growth).
func (m *Meter) PeakTag() (int, bool, bool) {
	if m.PowerTagID != nil {
		return *m.PowerTagID, false, true
	}
	if m.TagID != nil {
		return *m.TagID, m.Mode == ModeCounter, true
	}
	return 0, false, false
}

// CheckTree reports a cycle or a parent of another carrier or site in a
// set of meters (the whole organization's, with one changed).
func CheckTree(meters []Meter) error {
	byID := map[int]*Meter{}
	for i := range meters {
		byID[meters[i].ID] = &meters[i]
	}
	for i := range meters {
		m := &meters[i]
		if m.ParentID == nil {
			continue
		}
		p, ok := byID[*m.ParentID]
		if !ok {
			return fmt.Errorf("meter %q: parent %d is not a meter of this organization", m.Name, *m.ParentID)
		}
		if p.Carrier != m.Carrier {
			return fmt.Errorf("meter %q (%s) cannot be under %q (%s): a balance is within one carrier", m.Name, m.Carrier, p.Name, p.Carrier)
		}
		if p.SiteID != m.SiteID {
			return fmt.Errorf("meter %q cannot be under %q: they are on different sites", m.Name, p.Name)
		}
		seen := map[int]bool{m.ID: true}
		for cur := p; cur != nil; {
			if seen[cur.ID] {
				return fmt.Errorf("meter %q: the parent chain makes a cycle", m.Name)
			}
			seen[cur.ID] = true
			if cur.ParentID == nil {
				break
			}
			cur = byID[*cur.ParentID]
		}
	}
	return nil
}

// Amount is what a meter (or a share of one) measured over a period: the
// quantity in every unit, the cost, and the split by band.
type Amount struct {
	Conversion
	Cost   float64            `json:"cost"`
	ByBand map[string]float64 `json:"by_band,omitempty"`      // quantity per band
	Costs  map[string]float64 `json:"cost_by_band,omitempty"` // cost per band
	// Days is how many days with readings the amount is made of; 0 means
	// the meter's tag recorded nothing (shown as missing, not as zero).
	Days int `json:"days"`
	Coverage
}

// Plus adds o to a.
func (a *Amount) Plus(o *Amount) Amount {
	out := Amount{Conversion: a.Add(o.Conversion), Cost: a.Cost + o.Cost, Days: a.Days + o.Days, Coverage: a.with(&o.Coverage)}
	out.ByBand = addMaps(a.ByBand, o.ByBand, 1)
	out.Costs = addMaps(a.Costs, o.Costs, 1)
	return out
}

// Minus subtracts o from a. What is not known of either is missing from the
// difference.
func (a *Amount) Minus(o *Amount) Amount {
	out := Amount{Conversion: a.Sub(o.Conversion), Cost: a.Cost - o.Cost, Days: a.Days, Coverage: a.with(&o.Coverage)}
	out.ByBand = addMaps(a.ByBand, o.ByBand, -1)
	out.Costs = addMaps(a.Costs, o.Costs, -1)
	return out
}

func addMaps(a, b map[string]float64, sign float64) map[string]float64 {
	if a == nil && b == nil {
		return nil
	}
	out := map[string]float64{}
	for k, v := range a {
		out[k] += v
	}
	for k, v := range b {
		out[k] += sign * v
	}
	return out
}

// Node is a meter in the balance: what it measured, its children, and the
// share of it no child measured.
type Node struct {
	Meter    Meter   `json:"meter"`
	Amount   Amount  `json:"amount"`
	Children []*Node `json:"children,omitempty"`
	// Unmetered is the parent's reading minus its children's: losses, loads
	// without a sub-meter ("non misurato"). Only on a meter with children
	// that has a reading of its own.
	Unmetered    *Amount  `json:"unmetered,omitempty"`
	UnmeteredPct *float64 `json:"unmetered_pct,omitempty"`
}

// Tree builds the meter tree with each meter's amount and the unmetered
// share of every meter with children. Roots are in name order, as are
// children.
func Tree(meters []Meter, amounts map[int]Amount) []*Node {
	nodes := map[int]*Node{}
	for i := range meters {
		nodes[meters[i].ID] = &Node{Meter: meters[i], Amount: amounts[meters[i].ID]}
	}
	var roots []*Node
	for i := range meters {
		n := nodes[meters[i].ID]
		if p := meters[i].ParentID; p != nil {
			if pn, ok := nodes[*p]; ok {
				pn.Children = append(pn.Children, n)
				continue
			}
		}
		roots = append(roots, n)
	}
	var fill func(n *Node)
	fill = func(n *Node) {
		sortNodes(n.Children)
		if len(n.Children) == 0 {
			return
		}
		var sum Amount
		for _, c := range n.Children {
			fill(c)
			sum = sum.Plus(&c.Amount)
		}
		if n.Amount.Days == 0 {
			return
		}
		un := n.Amount.Minus(&sum)
		un.Days = n.Amount.Days
		n.Unmetered = &un
		if n.Amount.Quantity != 0 {
			pct := un.Quantity / n.Amount.Quantity * 100
			n.UnmeteredPct = &pct
		}
	}
	sortNodes(roots)
	for _, r := range roots {
		fill(r)
	}
	return roots
}

func sortNodes(ns []*Node) {
	sort.SliceStable(ns, func(i, j int) bool {
		if ns[i].Meter.Name != ns[j].Meter.Name {
			return ns[i].Meter.Name < ns[j].Meter.Name
		}
		return ns[i].Meter.ID < ns[j].Meter.ID
	})
}

// Unassigned is the cost center of consumption no meter up the tree assigns.
const Unassigned = ""

// CostCenters splits the tree's consumption by cost center without counting
// anything twice: each meter's own share (its reading minus its children's;
// a leaf's whole reading) goes to its own cost center, or to the nearest one
// up the tree, or to Unassigned. The shares of a carrier add up to its roots.
func CostCenters(roots []*Node) map[string]map[string]Amount {
	out := map[string]map[string]Amount{} // cost center → carrier → amount
	add := func(cc, carrier string, a *Amount) {
		if out[cc] == nil {
			out[cc] = map[string]Amount{}
		}
		cur := out[cc][carrier]
		out[cc][carrier] = cur.Plus(a)
	}
	var walk func(n *Node, inherited string)
	walk = func(n *Node, inherited string) {
		cc := inherited
		if n.Meter.CostCenter != "" {
			cc = n.Meter.CostCenter
		}
		own := &n.Amount
		if n.Unmetered != nil {
			own = n.Unmetered
		}
		add(cc, n.Meter.Carrier, own)
		for _, c := range n.Children {
			walk(c, cc)
		}
	}
	for _, r := range roots {
		walk(r, Unassigned)
	}
	return out
}

// ByCarrier sums the roots of the tree carrier by carrier: what the
// organization (or a site) took from each carrier.
func ByCarrier(roots []*Node) map[string]Amount {
	out := map[string]Amount{}
	for _, r := range roots {
		cur := out[r.Meter.Carrier]
		out[r.Meter.Carrier] = cur.Plus(&r.Amount)
	}
	return out
}
