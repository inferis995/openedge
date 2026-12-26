package engineering

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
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
	Machine     int               `json:"machine"`
	Role        string            `json:"role,omitempty"`
	GatewayID   int               `json:"gateway_id"`
	Row         tagsheet.Row      `json:"-"`
	Kind        valueKind         `json:"-"`
	Writable    bool              `json:"writable,omitempty"`
	States      map[string]string `json:"states,omitempty"`
	Alarms      []Alarm           `json:"alarms,omitempty"`
	Haystack    []string          `json:"haystack,omitempty"`
	Description string            `json:"description,omitempty"`
	Problems    []Problem         `json:"problems,omitempty"`
}

// valueKind is what a source without data types says of a point's values.
// Row.DataType is then a guess, for a new tag only: one that exists keeps its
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
	ID        int
	GatewayID int
	Tag       tagsheet.Tag
	Labels    map[string]string
	Role      string
	Writable  bool
	Haystack  []string
	HasMeta   bool
	Alarms    []ExistingAlarm
	Machines  []int // asset ids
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

// checkAddress reports what is wrong with an address for this gateway's
// driver.
func (g *Gateway) checkAddress(address string) *Problem {
	if strings.EqualFold(g.Driver, "BACNET_IP") {
		if _, err := bacnet.ParsePointRef(address); err != nil {
			return &Problem{Field: "address", Code: "bad_address", Value: err.Error()}
		}
	}
	return nil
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
	pointsOf := make([]int, len(d.Machines))
	seen := map[string]int{}
	gws := map[int]bool{}
	for i := range d.Points {
		dp := &d.Points[i]
		pp := planPoint(dp, snap, seen)
		if dp.Machine >= 0 && dp.Machine < len(d.Machines) {
			mp := &p.Machines[dp.Machine]
			pp.Machine = mp.Name
			pointsOf[dp.Machine]++
			if mp.Action == ActInvalid && pp.Action != ActInvalid {
				pp.Action = ActInvalid
				pp.Problems = append(pp.Problems, Problem{Line: dp.Line, Field: "machine", Code: "machine_invalid", Value: mp.Name})
			}
			if pp.Action == ActUnchanged || pp.Action == ActUpdate {
				if et := existingTag(dp, snap); et != nil && (mp.id == 0 || !containsInt(et.Machines, mp.id)) {
					pp.Changes = append(pp.Changes, "machine")
					pp.Action = ActUpdate
				}
			}
		}
		p.Points[i] = pp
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

func existingTag(dp *DPoint, snap *Snapshot) *ExistingTag {
	gw := snap.Gateways[dp.GatewayID]
	if gw == nil {
		return nil
	}
	return snap.Tags[dp.GatewayID][gw.Key(dp.Row.Address, jsonPathOf(&dp.Row))]
}

func jsonPathOf(r *tagsheet.Row) string {
	if r.JSONPath == nil {
		return ""
	}
	return *r.JSONPath
}

func planPoint(dp *DPoint, snap *Snapshot, seen map[string]int) PointPlan {
	row := dp.Row
	r := &row
	pp := PointPlan{Line: dp.Line, Role: dp.Role, GatewayID: dp.GatewayID, Address: r.Address, Alias: r.Alias,
		DataType: r.DataType, Problems: append([]Problem(nil), dp.Problems...)}
	if r.Unit != nil {
		pp.Unit = *r.Unit
	}
	add := func(field, code, value string) {
		pp.Problems = append(pp.Problems, Problem{Line: dp.Line, Field: field, Code: code, Value: value})
	}
	gw := snap.Gateways[dp.GatewayID]
	if gw == nil {
		if len(pp.Problems) == 0 {
			add("gateway", "unknown_gateway", fmt.Sprint(dp.GatewayID))
		}
	} else {
		pp.Gateway = gw.Name
		pp.Address = gw.Canonical(r.Address)
		if p := gw.checkAddress(r.Address); p != nil {
			p.Line = dp.Line
			pp.Problems = append(pp.Problems, *p)
		}
	}
	checkRow(r, add)
	var et *ExistingTag
	if gw != nil {
		key := gw.Key(r.Address, jsonPathOf(r))
		gk := fmt.Sprintf("%d\x00%s", dp.GatewayID, key)
		if first, dup := seen[gk]; dup {
			add("address", "duplicate_address", fmt.Sprint(first))
		} else {
			seen[gk] = dp.Line
		}
		et = snap.Tags[dp.GatewayID][key]
	}
	if et != nil && r.LacksInterval(&et.Tag) || et == nil && r.LacksInterval(nil) {
		add(string(tagsheet.FLeast), "required", "")
	}
	if len(pp.Problems) > 0 {
		pp.Action = ActInvalid
		return pp
	}
	if et == nil {
		pp.Action = ActCreate
		pp.Alarms = len(dp.Alarms)
		return pp
	}
	pp.TagID = et.ID
	if dp.Kind.has(et.Tag.DataType) {
		r.DataType, pp.DataType = et.Tag.DataType, et.Tag.DataType
	}
	if r.Unit == nil {
		pp.Unit = et.Tag.Unit
	}
	pp.Changes, pp.Alarms = pointChanges(dp, r, et)
	if containsStr(pp.Changes, string(tagsheet.FAlias)) {
		pp.OldAlias = et.Tag.Alias
	}
	if len(pp.Changes) == 0 {
		pp.Action = ActUnchanged
	} else {
		pp.Action = ActUpdate
	}
	return pp
}

// pointChanges lists what a desired point changes on its tag, and how many
// alarms it would create or change.
func pointChanges(dp *DPoint, r *tagsheet.Row, et *ExistingTag) ([]string, int) {
	out := tagsheet.Diff(&et.Tag, r)
	if dp.States != nil && !reflect.DeepEqual(dp.States, et.Labels) && (len(dp.States) > 0 || len(et.Labels) > 0) {
		out = append(out, "states")
	}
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

func checkRow(r *tagsheet.Row, add func(field, code, value string)) {
	switch {
	case strings.TrimSpace(r.Alias) == "":
		add("alias", "required", "")
	case len([]rune(r.Alias)) > tagsheet.MaxAlias:
		add("alias", "too_long", fmt.Sprint(tagsheet.MaxAlias))
	}
	switch {
	case strings.TrimSpace(r.Address) == "":
		add("address", "required", "")
	case len([]rune(r.Address)) > tagsheet.MaxAddress:
		add("address", "too_long", fmt.Sprint(tagsheet.MaxAddress))
	}
	if !validType(r.DataType) {
		add("data_type", "bad_type", r.DataType)
	}
	if r.Scaling != nil && *r.Scaling && r.RawMin != nil && r.RawMax != nil && *r.RawMin == *r.RawMax {
		add("scaling", "scaling_range", "")
	}
	for _, f := range []*float64{r.Deadband, r.RawMin, r.RawMax, r.EuMin, r.EuMax} {
		if f != nil && (math.IsNaN(*f) || math.IsInf(*f, 0)) {
			add("number", "bad_number", "")
		}
	}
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

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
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
