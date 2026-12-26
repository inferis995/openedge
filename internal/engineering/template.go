// Package engineering is bulk engineering for large buildings and plants:
// hundreds of air handling units, thousands of points, made from a template
// instead of one tag at a time.
//
// Three sources produce the same thing — a Desired state: machines (the
// core's assets, docs/adr/0001-unified-namespace.md) with their tags on
// gateways —
//
//   - a point template (Template) instantiated N times, from an instance
//     sheet (CSV/XLSX, one row per instance) or a numeric range;
//   - a BACnet EDE export (ParseEDE), or a gateway's own BACnet scan;
//   - a Project Haystack grid (Zinc or Hayson, internal/engineering/haystack).
//
// Plan compares the desired state with what exists, by stable keys — a tag
// is its gateway and address (internal/tagsheet.Key), a machine is its name
// in the organization — and says, row by row, what would be created, what
// would change and what is wrong. Nothing is written until the plan is
// applied, in one transaction, and applying the same input twice changes
// nothing the second time.
//
// Templates reuse the equipment models' roles (internal/equipment): a point
// of a template plays a role (supply_temp, heating_valve…), and the role
// gives the point its Project Haystack markers through a mapping that is
// data (haystack_roles.json, overridable per organization), not code.
//
// docs/modules/ENGINEERING.md describes it for the user.
package engineering

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/equipment"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// Template is a kind of equipment as engineered: the points one instance has,
// each with the patterns its name and address are made from.
type Template struct {
	ID          int    `json:"id,omitempty"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Equipment is the equipment model the template instantiates (ahu,
	// chiller, fcu…: internal/equipment); it is the machine's equipment
	// type, and the roles of the points are that model's. Free text is
	// allowed for equipment no model knows.
	Equipment string `json:"equipment"`
	// Protocol is the gateway driver the addresses are written for
	// (BACNET_IP, MODBUS_TCP…); "" for any.
	Protocol string `json:"protocol,omitempty"`
	// MachineName is the pattern of the machine's name: "{name}" by default.
	MachineName string `json:"machine_name,omitempty"`
	// Line is the pattern of the machine's line in the namespace.
	Line   string  `json:"line,omitempty"`
	Points []Point `json:"points"`
	// Haystack markers added to the equipment beyond the mapping's.
	Haystack []string `json:"haystack,omitempty"`
}

// Point is one point of a template.
type Point struct {
	Role string `json:"role"`
	// Name and Address are patterns (see Expand): "{name}_TSu",
	// "{device}/AI:{offset+1}", "40{n:03}".
	Name     string `json:"name"`
	Address  string `json:"address"`
	JSONPath string `json:"json_path,omitempty"`
	DataType string `json:"data_type"`
	// From here to TrendLine, what is left out is as a new tag has it (no
	// unit, no scaling, stored on change), and does not change a tag that
	// exists: somebody may have set it there.
	Unit     string `json:"unit,omitempty"`
	Decimals *int   `json:"decimals,omitempty"`
	// Scaling from raw to engineering units.
	Scaling *Scaling `json:"scaling,omitempty"`
	// Historize is true for a new tag.
	Historize *bool    `json:"historize,omitempty"`
	Deadband  *float64 `json:"deadband,omitempty"`
	// How its readings are stored (models.Tag).
	HistorizeMode string `json:"historize_mode,omitempty"`
	MinIntervalMs *int   `json:"historize_min_interval_ms,omitempty"`
	MaxIntervalS  *int   `json:"historize_max_interval_s,omitempty"`
	TrendLine     string `json:"trend_line,omitempty"`
	Writable      bool   `json:"writable,omitempty"`
	// States name the values: {"0": "Off", "1": "On"}.
	States map[string]string `json:"states,omitempty"`
	Alarms []Alarm           `json:"alarms,omitempty"`
	// Haystack markers added to the mapping's for this point.
	Haystack []string `json:"haystack,omitempty"`
	// Optional points are left out of an instance whose variables they need
	// are empty (a unit without a humidifier), instead of being an error.
	Optional bool `json:"optional,omitempty"`
}

// Scaling is a linear conversion from raw to engineering units.
type Scaling struct {
	RawMin float64 `json:"raw_min"`
	RawMax float64 `json:"raw_max"`
	EuMin  float64 `json:"eu_min"`
	EuMax  float64 `json:"eu_max"`
	Clamp  *bool   `json:"clamp,omitempty"`
}

// Alarm is an alarm a point is made with: the core's alarm definitions
// (bool_true, bool_false, high, low, high_high, low_low).
type Alarm struct {
	Type      string   `json:"type"`
	Threshold *float64 `json:"threshold,omitempty"`
	Severity  string   `json:"severity,omitempty"`
	DelayS    int      `json:"delay_s,omitempty"`
	Deadband  float64  `json:"deadband,omitempty"`
	Message   string   `json:"message,omitempty"`
}

// Limits.
const (
	MaxPoints    = 500
	MaxInstances = 5000
	// MaxTags bounds one plan: a building larger than this is engineered in
	// several passes.
	MaxTags = 100000
)

var (
	keyRe         = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)
	roleRe        = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,63}$`)
	varRe         = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,63}$`)
	markerRe      = regexp.MustCompile(`^-?[a-z][a-zA-Z0-9_]{0,63}$`)
	alarmTypes    = map[string]bool{"bool_true": true, "bool_false": true, "high": true, "low": true, "high_high": true, "low_low": true}
	severities    = map[string]bool{"info": true, "warning": true, "critical": true}
	thresholdless = map[string]bool{"bool_true": true, "bool_false": true}
)

// Problem is one thing wrong, with where it is: the line of the instance
// sheet or source file (0 for the whole input), and the field.
type Problem struct {
	Line  int    `json:"line"`
	Field string `json:"field,omitempty"`
	Code  string `json:"code"`
	Value string `json:"value,omitempty"`
}

func (p Problem) Error() string {
	s := p.Code
	if p.Field != "" {
		s = p.Field + ": " + s
	}
	if p.Value != "" {
		s += " (" + p.Value + ")"
	}
	if p.Line > 0 {
		s = fmt.Sprintf("line %d: %s", p.Line, s)
	}
	return s
}

// Normalize fills the defaults and upper-cases what is compared upper case.
func (t *Template) Normalize() {
	t.Key = strings.ToLower(strings.TrimSpace(t.Key))
	t.Name = strings.TrimSpace(t.Name)
	t.Equipment = strings.TrimSpace(t.Equipment)
	t.Protocol = strings.ToUpper(strings.TrimSpace(t.Protocol))
	if strings.TrimSpace(t.MachineName) == "" {
		t.MachineName = "{name}"
	}
	for i := range t.Points {
		p := &t.Points[i]
		p.Role = strings.ToLower(strings.TrimSpace(p.Role))
		p.DataType = strings.ToUpper(strings.TrimSpace(p.DataType))
		for j := range p.Alarms {
			a := &p.Alarms[j]
			a.Type = strings.ToLower(strings.TrimSpace(a.Type))
			if a.Severity == "" {
				a.Severity = "warning"
			}
		}
	}
}

// Validate reports what is wrong with a template; nil when it can be used.
func (t *Template) Validate() []Problem {
	var out []Problem
	add := func(field, code, value string) { out = append(out, Problem{Field: field, Code: code, Value: value}) }
	if !keyRe.MatchString(t.Key) {
		add("key", "bad_key", t.Key)
	}
	if t.Name == "" || len(t.Name) > 120 {
		add("name", "required", "")
	}
	if t.Equipment == "" || len(t.Equipment) > 64 {
		add("equipment", "required", "")
	}
	if len(t.Points) == 0 || len(t.Points) > MaxPoints {
		add("points", "points_count", fmt.Sprint(len(t.Points)))
	}
	if _, err := Expand(t.MachineName, probeVars(t.MachineName)); err != nil {
		add("machine_name", "bad_placeholder", t.MachineName)
	}
	roles := map[string]bool{}
	for i := range t.Points {
		p := &t.Points[i]
		f := func(s string) string { return fmt.Sprintf("points[%d].%s", i, s) }
		if !roleRe.MatchString(p.Role) {
			add(f("role"), "bad_role", p.Role)
		} else if roles[p.Role] {
			add(f("role"), "duplicate_role", p.Role)
		}
		roles[p.Role] = true
		p.validate(func(field, code, value string) { add(f(field), code, value) })
	}
	for _, m := range t.Haystack {
		if !markerRe.MatchString(m) {
			add("haystack", "bad_marker", m)
		}
	}
	return out
}

// validate checks one point (its role is checked by the template, which
// knows the others).
func (p *Point) validate(add func(field, code, value string)) {
	if strings.TrimSpace(p.Name) == "" {
		add("name", "required", "")
	}
	if strings.TrimSpace(p.Address) == "" {
		add("address", "required", "")
	}
	for _, pat := range []string{p.Name, p.Address, p.JSONPath} {
		if _, err := Expand(pat, probeVars(pat)); err != nil {
			add("pattern", "bad_placeholder", pat)
		}
	}
	if !validType(p.DataType) {
		add("data_type", "bad_type", p.DataType)
	}
	if p.Decimals != nil && (*p.Decimals < 0 || *p.Decimals > 10) {
		add("decimals", "decimals_range", fmt.Sprint(*p.Decimals))
	}
	if p.Scaling != nil && p.Scaling.RawMin == p.Scaling.RawMax {
		add("scaling", "scaling_range", "")
	}
	if p.Deadband != nil && *p.Deadband < 0 {
		add("deadband", "negative", "")
	}
	p.validateStoring(add)
	for j := range p.Alarms {
		p.Alarms[j].validate(add)
	}
	for _, m := range p.Haystack {
		if !markerRe.MatchString(m) {
			add("haystack", "bad_marker", m)
		}
	}
}

func (p *Point) validateStoring(add func(field, code, value string)) {
	if p.HistorizeMode != "" && !models.ValidHistorizeMode(p.HistorizeMode) {
		add("historize_mode", "bad_choice", p.HistorizeMode)
	}
	if p.TrendLine != "" && !models.ValidTrendLine(p.TrendLine) {
		add("trend_line", "bad_choice", p.TrendLine)
	}
	if n := p.MinIntervalMs; n != nil && (*n < 0 || *n > models.MaxHistorizeMinIntervalMs) {
		add("min_interval", "interval_range", fmt.Sprint(*n))
	}
	if n := p.MaxIntervalS; n != nil && (*n < 0 || *n > models.MaxHistorizeMaxIntervalS) {
		add("max_interval", "interval_range", fmt.Sprint(*n))
	}
	if p.HistorizeMode == models.HistorizeInterval && (p.MinIntervalMs == nil || *p.MinIntervalMs == 0) {
		add("min_interval", "required", "")
	}
}

func (a *Alarm) validate(add func(field, code, value string)) {
	switch {
	case !alarmTypes[a.Type]:
		add("alarms", "bad_alarm_type", a.Type)
	case !severities[a.Severity]:
		add("alarms", "bad_severity", a.Severity)
	case !thresholdless[a.Type] && a.Threshold == nil:
		add("alarms", "threshold_required", a.Type)
	case a.DelayS < 0 || a.Deadband < 0:
		add("alarms", "negative", a.Type)
	}
}

// probeVars defines every placeholder of a pattern as a number, to check a
// pattern's syntax without an instance.
func probeVars(pattern string) map[string]string {
	vars := map[string]string{}
	for _, v := range Placeholders(pattern) {
		vars[v] = "1"
	}
	return vars
}

func validType(t string) bool {
	for _, d := range tagsheet.DataTypes {
		if d == t {
			return true
		}
	}
	return false
}

// Variables lists the placeholders a template needs from each instance,
// beyond name and n.
func (t *Template) Variables() []string {
	seen := map[string]bool{"name": true, "n": true}
	var out []string
	add := func(p string) {
		for _, v := range Placeholders(p) {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	add(t.MachineName)
	add(t.Line)
	for i := range t.Points {
		add(t.Points[i].Name)
		add(t.Points[i].Address)
		add(t.Points[i].JSONPath)
	}
	return out
}

// FromEquipment drafts a template from an equipment model: one point per
// role, typed by its kind, with the role's first unit, writable when the
// role is a command, and placeholder patterns for the protocol (BACnet: the
// device and consecutive instances per object type; anything else: an
// address per point to fill in).
func FromEquipment(model string, protocol string) (Template, bool) {
	m, ok := equipment.Find(model)
	if !ok {
		return Template{}, false
	}
	t := Template{
		Key: model, Name: m.Name, Description: m.Description, Equipment: model,
		Protocol: strings.ToUpper(protocol), MachineName: "{name}",
	}
	counters := map[string]int{}
	for i := range m.Roles {
		r := &m.Roles[i]
		p := Point{Role: r.ID, Name: "{name}_" + r.ID, Writable: r.Command}
		kind := equipment.Analog
		if len(r.Kinds) > 0 {
			kind = r.Kinds[0]
		}
		obj := ""
		switch kind {
		case equipment.Binary:
			p.DataType, obj = "BOOL", "BI"
			if r.Command {
				obj = "BO"
			}
		case equipment.MultiState:
			p.DataType, obj = "DINT", "MSI"
			if r.Command {
				obj = "MSO"
			}
		default:
			p.DataType, obj = "REAL", "AI"
			if r.Command {
				obj = "AV"
			}
			if len(r.Units) > 0 {
				p.Unit = r.Units[0]
			}
		}
		if strings.EqualFold(protocol, "BACNET_IP") {
			counters[obj]++
			p.Address = fmt.Sprintf("{device}/%s:{base+%d}", obj, counters[obj]-1)
		} else {
			p.Address = "{" + r.ID + "}"
		}
		t.Points = append(t.Points, p)
	}
	return t, true
}
