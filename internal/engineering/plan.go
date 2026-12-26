package engineering

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// Desired is what a source asks for: machines and their points.
type Desired struct {
	Source   string    `json:"source"` // template | ede | bacnet | haystack
	Template string    `json:"template,omitempty"`
	Machines []Machine `json:"machines"`
	Points   []DPoint  `json:"points"`
	// Problems found while reading the source, before any comparison.
	Problems []Problem `json:"problems,omitempty"`
}

// Machine is a machine (asset) to make or keep: an equipment instance.
type Machine struct {
	Line        int               `json:"line"`
	Name        string            `json:"name"`
	AreaID      int               `json:"area_id,omitempty"`
	LineName    string            `json:"line_name,omitempty"`
	Type        string            `json:"type,omitempty"`
	Template    string            `json:"template,omitempty"`
	Description string            `json:"description,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
	Haystack    []string          `json:"haystack,omitempty"`
	Problems    []Problem         `json:"problems,omitempty"`
}

// DPoint is a tag to make or keep.
type DPoint struct {
	Line int `json:"line"`
	// Machine is the index of the point's machine in Desired.Machines, -1
	// for a point of no machine.
	Machine   int    `json:"machine"`
	Role      string `json:"role,omitempty"`
	GatewayID int    `json:"gateway_id"`
	// Row is the tag: what the source says of it.
	Row  tagsheet.Row `json:"-"`
	Kind valueKind    `json:"-"`
	// Writable says the point is a command or a setpoint.
	Writable bool      `json:"writable,omitempty"`
	Alarms   []Alarm   `json:"alarms,omitempty"`
	Haystack []string  `json:"haystack,omitempty"`
	Problems []Problem `json:"problems,omitempty"`
}

// valueKind is what a source without data types says of a point's values.
// Row.Tag.DataType is then a guess, for a new tag only: one that exists keeps its
// own, when it is of that kind. Zero: the source names the data type.
type valueKind int

const (
	kindNotGiven valueKind = iota + 1 // it says nothing of them
	kindNumber                        // numbers, of any width
)

func (k valueKind) has(dataType string) bool {
	return k == kindNotGiven || k == kindNumber && dataType != "BOOL" && dataType != "STRING"
}

// Gateway is a gateway of the organization, as plans see it.
type Gateway struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	AreaID   int    `json:"area_id"`
	AreaName string `json:"area"`
	SiteID   int    `json:"site_id"`
	SiteName string `json:"site"`
	Driver   string `json:"driver_type"`
	// DefaultDevice is a BACnet gateway's default device, NoDevice if none.
	DefaultDevice uint32 `json:"-"`
	// ZeroBased is how a Modbus gateway counts its addresses.
	ZeroBased bool `json:"-"`
}

// Area is an area of the organization.
type Area struct {
	ID       int
	Name     string
	SiteID   int
	SiteName string
}

// ExistingTag is a tag as it is.
type ExistingTag struct {
	Tag      models.Tag
	Role     string
	Template string
	Writable bool
	Haystack []string
	HasMeta  bool
	Alarms   []ExistingAlarm
	Machines []int // asset ids
}

// ExistingAlarm is an alarm definition as it is.
type ExistingAlarm struct {
	ID        int
	Type      string
	Threshold *float64
	Severity  string
	DelayS    int
	Deadband  float64
	Message   string
}

// ExistingMachine is a machine as it is.
type ExistingMachine struct {
	ID       int
	Name     string
	AreaID   int
	LineName string
	Type     string
	Template string
	Haystack []string
	HasMeta  bool
}

// Snapshot is what exists, in one organization.
type Snapshot struct {
	Gateways map[int]*Gateway
	Areas    map[int]*Area
	// Tags per gateway, by key (Key).
	Tags map[int]map[string]*ExistingTag
	// Machines by lower-case name.
	Machines map[string]*ExistingMachine
}

// Key is how a tag is found again: its address — canonical for BACnet, so
// "1001/analog-input:1" and "1001/AI:1" are one point — and JSON path.
func (g *Gateway) Key(address, jsonPath string) string {
	return tagsheet.Key(g.Canonical(address), jsonPath)
}

// Canonical is the address as it is stored: a BACnet point written the
// canonical way, with the gateway's default device made explicit; anything
// else as it is.
func (g *Gateway) Canonical(address string) string {
	if !strings.EqualFold(g.Driver, "BACNET_IP") {
		return strings.TrimSpace(address)
	}
	ref, err := bacnet.ParsePointRef(address)
	if err != nil {
		return strings.TrimSpace(address)
	}
	if ref.Device == bacnet.NoDevice && g.DefaultDevice != bacnet.NoDevice {
		ref.Device = g.DefaultDevice
	}
	return ref.Code()
}

func (g *Gateway) key(t *models.Tag) string {
	if t.JsonPath == nil {
		return g.Key(t.Code, "")
	}
	return g.Key(t.Code, *t.JsonPath)
}

func (g *Gateway) addresses() tagaddr.Gateway {
	return tagaddr.Gateway{Driver: g.Driver, ZeroBased: g.ZeroBased}
}

// Actions.
const (
	ActCreate    = "create"
	ActUpdate    = "update"
	ActUnchanged = "unchanged"
	ActInvalid   = "invalid"
	ActDelete    = "delete"
)

// Plan is what applying a desired state would do.
type Plan struct {
	Source   string        `json:"source"`
	Template string        `json:"template,omitempty"`
	Machines []MachinePlan `json:"machines"`
	Points   []PointPlan   `json:"points"`
	Problems []Problem     `json:"problems,omitempty"`
	Summary  Summary       `json:"summary"`
	Applied  bool          `json:"applied"`
	// Truncated: the preview lists only the first rows; the summary counts
	// them all.
	Truncated bool `json:"truncated,omitempty"`

	desired *Desired
}

// MachinePlan is one machine's fate.
type MachinePlan struct {
	Line     int       `json:"line"`
	Name     string    `json:"name"`
	Type     string    `json:"type,omitempty"`
	AreaID   int       `json:"area_id,omitempty"`
	Action   string    `json:"action"`
	Changes  []string  `json:"changes,omitempty"`
	Problems []Problem `json:"problems,omitempty"`
	Points   int       `json:"points"`
	id       int
}

// PointPlan is one tag's fate.
type PointPlan struct {
	Line      int       `json:"line"`
	Machine   string    `json:"machine,omitempty"`
	Role      string    `json:"role,omitempty"`
	GatewayID int       `json:"gateway_id"`
	Gateway   string    `json:"gateway,omitempty"`
	Address   string    `json:"address"`
	Alias     string    `json:"alias"`
	OldAlias  string    `json:"old_alias,omitempty"`
	DataType  string    `json:"data_type"`
	Unit      string    `json:"unit,omitempty"`
	Action    string    `json:"action"`
	Changes   []string  `json:"changes,omitempty"`
	Problems  []Problem `json:"problems,omitempty"`
	TagID     int       `json:"tag_id,omitempty"`
	// Alarms the apply would create or change on the tag.
	Alarms int `json:"alarms,omitempty"`

	old, tag *models.Tag // as it is (nil: a new one) and as the plan leaves it
}

// Summary counts a plan.
type Summary struct {
	MachinesCreate    int   `json:"machines_create"`
	MachinesUpdate    int   `json:"machines_update"`
	MachinesUnchanged int   `json:"machines_unchanged"`
	MachinesInvalid   int   `json:"machines_invalid"`
	Create            int   `json:"create"`
	Update            int   `json:"update"`
	Unchanged         int   `json:"unchanged"`
	Invalid           int   `json:"invalid"`
	Alarms            int   `json:"alarms"`
	Gateways          []int `json:"gateways"`
}

// Blocking reports whether the plan may not be applied: anything invalid,
// and the whole input is refused.
func (p *Plan) Blocking() bool {
	return len(p.Problems) > 0 || p.Summary.Invalid > 0 || p.Summary.MachinesInvalid > 0
}

// Changes reports whether applying the plan would write anything.
func (p *Plan) Changes() bool {
	s := &p.Summary
	return s.MachinesCreate+s.MachinesUpdate+s.Create+s.Update > 0
}

// MakePlan compares a desired state with a snapshot.
func MakePlan(d *Desired, snap *Snapshot) *Plan {
	p := &Plan{Source: d.Source, Template: d.Template, Problems: append([]Problem(nil), d.Problems...), desired: d,
		Machines: make([]MachinePlan, len(d.Machines)), Points: make([]PointPlan, len(d.Points))}
	if len(d.Points) > MaxTags {
		p.Problems = append(p.Problems, Problem{Code: "too_many_points", Value: fmt.Sprint(MaxTags)})
	}
	p.planMachines(d, snap)
	found := p.match(d, snap)
	seen := map[string]int{}
	for i := range d.Points {
		p.Points[i] = planPoint(&d.Points[i], snap, found[i], seen)
	}
	p.checkTogether(snap, found)
	pointsOf := make([]int, len(d.Machines))
	gws := map[int]bool{}
	for i := range d.Points {
		dp, pp := &d.Points[i], &p.Points[i]
		if dp.Machine >= 0 && dp.Machine < len(d.Machines) {
			mp := &p.Machines[dp.Machine]
			pp.Machine = mp.Name
			pointsOf[dp.Machine]++
			if mp.Action == ActInvalid && len(pp.Problems) == 0 {
				pp.problem("machine", "machine_invalid", mp.Name)
			}
			if et := found[i]; et != nil && pp.Action != ActInvalid && (mp.id == 0 || !slices.Contains(et.Machines, mp.id)) {
				pp.Changes = append(pp.Changes, "machine")
				pp.Action = ActUpdate
			}
		}
		switch pp.Action {
		case ActCreate:
			p.Summary.Create++
		case ActUpdate:
			p.Summary.Update++
		case ActUnchanged:
			p.Summary.Unchanged++
		default:
			p.Summary.Invalid++
		}
		p.Summary.Alarms += pp.Alarms
		if pp.Action == ActCreate || pp.Action == ActUpdate {
			gws[dp.GatewayID] = true
		}
	}
	for i := range p.Machines {
		p.Machines[i].Points = pointsOf[i]
	}
	for g := range gws {
		p.Summary.Gateways = append(p.Summary.Gateways, g)
	}
	sort.Ints(p.Summary.Gateways)
	return p
}

func (p *Plan) planMachines(d *Desired, snap *Snapshot) {
	names := map[string]int{}
	for i := range d.Machines {
		m := &d.Machines[i]
		mp := MachinePlan{Line: m.Line, Name: m.Name, Type: m.Type, AreaID: m.AreaID, Problems: append([]Problem(nil), m.Problems...)}
		key := strings.ToLower(strings.TrimSpace(m.Name))
		switch {
		case key == "":
			mp.Problems = append(mp.Problems, Problem{Line: m.Line, Field: "name", Code: "required"})
		case len([]rune(m.Name)) > 120:
			mp.Problems = append(mp.Problems, Problem{Line: m.Line, Field: "name", Code: "too_long", Value: "120"})
		}
		if first, dup := names[key]; dup && key != "" {
			mp.Problems = append(mp.Problems, Problem{Line: m.Line, Field: "name", Code: "duplicate_machine", Value: fmt.Sprint(first)})
		}
		names[key] = m.Line
		if m.AreaID != 0 && snap.Areas[m.AreaID] == nil {
			mp.Problems = append(mp.Problems, Problem{Line: m.Line, Field: "area", Code: "unknown_area", Value: fmt.Sprint(m.AreaID)})
		}
		em := snap.Machines[key]
		switch {
		case len(mp.Problems) > 0:
			mp.Action = ActInvalid
			p.Summary.MachinesInvalid++
		case em == nil:
			mp.Action = ActCreate
			p.Summary.MachinesCreate++
		default:
			mp.id = em.ID
			mp.Changes = machineChanges(m, em)
			if len(mp.Changes) > 0 {
				mp.Action = ActUpdate
				p.Summary.MachinesUpdate++
			} else {
				mp.Action = ActUnchanged
				p.Summary.MachinesUnchanged++
			}
		}
		p.Machines[i] = mp
	}
}

func machineChanges(m *Machine, em *ExistingMachine) []string {
	var out []string
	if m.Name != em.Name {
		out = append(out, "name")
	}
	if m.AreaID != 0 && m.AreaID != em.AreaID {
		out = append(out, "area")
	}
	if m.LineName != "" && m.LineName != em.LineName {
		out = append(out, "line")
	}
	if m.Type != "" && m.Type != em.Type {
		out = append(out, "type")
	}
	if m.Template != "" && m.Template != em.Template {
		out = append(out, "template")
	}
	if m.Haystack != nil && !sameStrings(m.Haystack, em.Haystack) {
		out = append(out, "haystack")
	}
	return out
}

// match finds the tag each point is, nil for a new one. A point that a
// template made is found by its machine and its role, so that an address
// corrected in the template moves the tag, with its history, instead of making
// a second one; any other point is found by its address.
func (p *Plan) match(d *Desired, snap *Snapshot) []*ExistingTag {
	type place struct {
		gateway, machine int
		role             string
	}
	made := map[place]*ExistingTag{}
	if d.Template != "" {
		for gw, tags := range snap.Tags {
			for _, et := range tags {
				if et.Template != d.Template || et.Role == "" {
					continue
				}
				for _, m := range et.Machines {
					made[place{gw, m, et.Role}] = et
				}
			}
		}
	}
	found := make([]*ExistingTag, len(d.Points))
	taken := map[*ExistingTag]bool{}
	for i := range d.Points {
		dp := &d.Points[i]
		if dp.Machine >= 0 && dp.Machine < len(p.Machines) && p.Machines[dp.Machine].id != 0 && dp.Role != "" {
			if et := made[place{dp.GatewayID, p.Machines[dp.Machine].id, dp.Role}]; et != nil && !taken[et] {
				found[i], taken[et] = et, true
			}
		}
	}
	for i := range d.Points {
		dp := &d.Points[i]
		gw := snap.Gateways[dp.GatewayID]
		if found[i] != nil || gw == nil {
			continue
		}
		if et := snap.Tags[dp.GatewayID][gw.key(&dp.Row.Tag)]; et != nil && !taken[et] {
			found[i], taken[et] = et, true
		}
	}
	return found
}

func (pp *PointPlan) problem(field, code, value string) {
	pp.Problems = append(pp.Problems, Problem{Line: pp.Line, Field: field, Code: code, Value: value})
	pp.Action, pp.Changes, pp.Alarms = ActInvalid, nil, 0
}

// refused is the problem of a tag the platform does not take.
func (pp *PointPlan) refused(err error) {
	r := refusal(pp.Line, err)
	pp.problem(r.Field, r.Code, r.Value)
	pp.Problems[len(pp.Problems)-1] = r
}

func planPoint(dp *DPoint, snap *Snapshot, et *ExistingTag, seen map[string]int) PointPlan {
	want := &dp.Row.Tag
	pp := PointPlan{Line: dp.Line, Role: dp.Role, GatewayID: dp.GatewayID, Address: want.Code, Alias: want.Alias,
		DataType: want.DataType, Unit: want.EuUnit, Problems: append([]Problem(nil), dp.Problems...)}
	if len(pp.Problems) > 0 {
		pp.Action = ActInvalid
	}
	gw := snap.Gateways[dp.GatewayID]
	if gw == nil {
		if len(pp.Problems) == 0 {
			pp.problem("gateway", "unknown_gateway", fmt.Sprint(dp.GatewayID))
		}
		return pp
	}
	pp.Gateway = gw.Name
	pp.Address = gw.Canonical(want.Code)
	for field, v := range map[string]string{"alias": want.Alias, "code": want.Code} {
		if strings.TrimSpace(v) == "" {
			pp.problem(field, "required", "")
		}
	}
	gk := fmt.Sprintf("%d\x00%s", dp.GatewayID, gw.key(want))
	if first, dup := seen[gk]; dup {
		pp.problem("code", "duplicate_address", fmt.Sprint(first))
	} else {
		seen[gk] = dp.Line
	}
	if len(pp.Problems) > 0 {
		return pp
	}
	row := dp.Row
	row.Tag.Code = pp.Address
	if et == nil {
		if !row.Set["historize"] {
			// A point engineered for a building is worth keeping.
			row.Tag.Historize = true
			row.Set = maps.Clone(row.Set)
			row.Give("historize")
		}
		t, err := tagsheet.New(gw.addresses(), dp.GatewayID, &row)
		if err != nil {
			pp.refused(err)
			return pp
		}
		pp.tag, pp.Action, pp.Alarms = &t, ActCreate, len(dp.Alarms)
		return pp
	}
	pp.TagID = et.Tag.ID
	if gw.Canonical(et.Tag.Code) == row.Tag.Code {
		row.Tag.Code = et.Tag.Code // the same address, written in another way
	}
	if dp.Kind.has(et.Tag.DataType) {
		row.Tag.DataType, pp.DataType = et.Tag.DataType, et.Tag.DataType
	}
	if dp.Writable == et.Writable || dp.Writable && et.Tag.WriteAccess != models.WriteAccessNone {
		// The source said the same before, or says it is a command and it is:
		// who may write it was decided on the tag.
		row.Set = maps.Clone(row.Set)
		delete(row.Set, "write_access")
	}
	t, changes, err := tagsheet.Changed(gw.addresses(), &et.Tag, &row)
	if err != nil {
		pp.refused(err)
		return pp
	}
	pp.old, pp.tag, pp.Unit = &et.Tag, &t, t.EuUnit
	pp.Changes, pp.Alarms = pointChanges(dp, et, changes)
	if t.Alias != et.Tag.Alias {
		pp.OldAlias = et.Tag.Alias
	}
	pp.Action = ActUnchanged
	if len(pp.Changes) > 0 {
		pp.Action = ActUpdate
	}
	return pp
}

// checkTogether refuses the points that are right one by one and not with the
// tags the gateway keeps: two with one name, or a tag moved on the address of
// another.
func (p *Plan) checkTogether(snap *Snapshot, found []*ExistingTag) {
	var before []*models.Tag
	at := map[string]*models.Tag{}
	planned := map[*ExistingTag]bool{}
	for _, et := range found {
		planned[et] = true
	}
	for gw, tags := range snap.Tags {
		for key, et := range tags {
			before = append(before, &et.Tag)
			if !planned[et] {
				at[fmt.Sprintf("%d\x00%s", gw, key)] = &et.Tag
			}
		}
	}
	after := make([]*models.Tag, len(p.Points))
	for i := range p.Points {
		pp := &p.Points[i]
		if pp.Action == ActInvalid {
			continue
		}
		after[i] = pp.tag
		if pp.old != nil && pp.tag.Code != pp.old.Code {
			if other := at[fmt.Sprintf("%d\x00%s", pp.GatewayID, snap.Gateways[pp.GatewayID].key(pp.tag))]; other != nil {
				pp.problem("code", "address_taken", other.Alias)
			}
		}
	}
	for i, other := range tagsheet.SameName(before, after) {
		p.Points[i].problem("alias", tagsheet.CodeDuplicateName, other)
	}
}

// pointChanges lists what a desired point changes on its tag, beyond the
// columns of the tag, and how many alarms it would create or change.
func pointChanges(dp *DPoint, et *ExistingTag, out []string) ([]string, int) {
	if dp.Role != "" && dp.Role != et.Role {
		out = append(out, "role")
	}
	if dp.Writable != et.Writable && (dp.Writable || et.HasMeta) {
		out = append(out, "writable")
	}
	if dp.Haystack != nil && !sameStrings(dp.Haystack, et.Haystack) {
		out = append(out, "haystack")
	}
	alarms := alarmChanges(dp.Alarms, et.Alarms)
	if alarms > 0 {
		out = append(out, "alarms")
	}
	return out, alarms
}

// alarmChanges counts the alarms that would be created or changed: one
// definition per type per tag, matched by type.
func alarmChanges(want []Alarm, have []ExistingAlarm) int {
	n := 0
	for i := range want {
		a := &want[i]
		var match *ExistingAlarm
		for j := range have {
			if have[j].Type == a.Type {
				match = &have[j]
				break
			}
		}
		if match == nil || !sameAlarm(a, match) {
			n++
		}
	}
	return n
}

func sameAlarm(a *Alarm, e *ExistingAlarm) bool {
	if (a.Threshold == nil) != (e.Threshold == nil) || (a.Threshold != nil && *a.Threshold != *e.Threshold) {
		return false
	}
	return a.Severity == e.Severity && a.DelayS == e.DelayS && a.Deadband == e.Deadband &&
		(a.Message == "" || a.Message == e.Message)
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	return reflect.DeepEqual(x, y)
}

// Trim keeps the first n points and machines of a preview (all of them in the
// summary).
func (p *Plan) Trim(n int) {
	if n <= 0 {
		return
	}
	if len(p.Points) > n {
		p.Points, p.Truncated = p.Points[:n], true
	}
	if len(p.Machines) > n {
		p.Machines, p.Truncated = p.Machines[:n], true
	}
}

// OnlyChanges drops the unchanged rows from a preview (the summary keeps
// counting them).
func (p *Plan) OnlyChanges() {
	pts := p.Points[:0]
	for i := range p.Points {
		if p.Points[i].Action != ActUnchanged {
			pts = append(pts, p.Points[i])
		}
	}
	p.Points = pts
	ms := p.Machines[:0]
	for i := range p.Machines {
		if p.Machines[i].Action != ActUnchanged {
			ms = append(ms, p.Machines[i])
		}
	}
	p.Machines = ms
}
