// Package fdd is HVAC fault detection and diagnostics (docs/modules/BUILDINGS.md):
// a library of rules over the roles of an equipment template (air handling
// unit, fan coil, VAV box, chiller, boiler, a group of zones), each one
// compiled into an expression of the rules engine (internal/calc) with its
// persistence, and a detector that learns each unit's normal behavior from
// its own history.
//
// A rule never runs here: it is written as an automation rule (template
// "fdd:…") and judged by engine-historian like every rule. What this package
// adds is what a fault is on top of a rule's transition — its severity, its
// estimated hourly energy cost, the recommended action, the evidence (the
// tags and the time window) — and the learning detector, which core-api
// runs.
package fdd

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/equipment"
)

// Templates of equipment the rules know.
const (
	TplAHU     = "ahu"
	TplFCU     = "fcu"
	TplVAV     = "vav"
	TplChiller = "chiller"
	TplBoiler  = "boiler"
	TplZones   = "zone_group"
)

// TemplateIDs lists the templates in display order.
var TemplateIDs = []string{TplAHU, TplFCU, TplVAV, TplChiller, TplBoiler, TplZones}

// LearnedRule is the rule key of the learning detector's faults.
const LearnedRule = "learned_deviation"

// Param is a rule's setting with its default.
type Param struct {
	Key     string  `json:"key"`
	Default float64 `json:"default"`
	Unit    string  `json:"unit"`
	It      string  `json:"it"`
	En      string  `json:"en"`
}

// Waste is how much power a fault wastes, as fractions of the unit's
// nominal power and of its fans' power.
type Waste struct {
	Nominal float64 `json:"nominal"`
	Fan     float64 `json:"fan"`
}

// Rule is one rule of the library.
type Rule struct {
	Key       string   `json:"key"`
	Templates []string `json:"templates"`
	NameIt    string   `json:"name_it"`
	NameEn    string   `json:"name_en"`
	DescIt    string   `json:"description_it"`
	DescEn    string   `json:"description_en"`
	ActionIt  string   `json:"action_it"`
	ActionEn  string   `json:"action_en"`
	Severity  string   `json:"severity"`
	// ForS is the default persistence: how long the condition must hold.
	ForS   int     `json:"for_s"`
	Params []Param `json:"params"`
	// Roles is what the rule reads, for the evidence and the UI: each entry
	// is a role or alternatives ("supply_fan|fan").
	Roles []string `json:"roles"`
	Waste Waste    `json:"waste"`
	// build writes the condition from the bindings; it says which roles are
	// missing when it cannot.
	build func(b *builder) (string, []string)
}

// RoleDef is a role an FDD template binds.
type RoleDef struct {
	ID       string `json:"id"`
	It       string `json:"it"`
	En       string `json:"en"`
	Required bool   `json:"required"`
}

// TemplateDef is an FDD template: its roles (the equipment template's and
// the ones only the rules need) and the rules that apply.
type TemplateDef struct {
	ID    string    `json:"id"`
	It    string    `json:"it"`
	En    string    `json:"en"`
	Roles []RoleDef `json:"roles"`
	Rules []string  `json:"rules"`
	// Learning: the target the detector models and what it regresses on.
	LearnTarget string   `json:"learn_target,omitempty"`
	LearnInputs []string `json:"learn_inputs,omitempty"`
}

// extraRoles are roles the rules read that the equipment templates do not
// draw, with the patterns that recognize them.
var extraRoles = map[string][]equipment.Role{
	TplAHU: {
		{ID: "mixed_temp", Label: "Temperatura aria miscelata", LabelEN: "Mixed air temperature", Kinds: []equipment.Kind{equipment.Analog},
			Patterns: []string{`(^|[^a-z0-9])(tmi|tmix|mat)([^a-z0-9]|$)`, `mix(ed)?.?(air.?)?temp`, `temp.*misc`}, Units: []string{"°C"}},
		{ID: "outdoor_damper_fb", Label: "Serranda aria esterna (ritorno)", LabelEN: "Outdoor air damper feedback", Kinds: []equipment.Kind{equipment.Analog},
			Patterns: []string{`(dmp|damper|serr).{0,4}(oa|out|est|ext).{0,4}(fb|feedb|rit|pos)`}, Units: []string{"%"}},
		{ID: "filter_dp", Label: "Pressione differenziale filtro", LabelEN: "Filter differential pressure", Kinds: []equipment.Kind{equipment.Analog},
			Patterns: []string{`(dp|dpf|pdiff|delta.?p).{0,4}(flt|filt)`, `(flt|filt).{0,6}(dp|pdiff|press)`}, Units: []string{"Pa", "kPa", "mbar"}},
		{ID: "occupancy", Label: "Occupazione / programma orario", LabelEN: "Occupancy / schedule", Kinds: []equipment.Kind{equipment.Binary, equipment.MultiState, equipment.Analog},
			Patterns: []string{`(occ|occup|presen|prog.?orar)`}},
		{ID: "schedule_value", Label: "Valore del programma orario", LabelEN: "Schedule value", Kinds: []equipment.Kind{equipment.Analog},
			Patterns: []string{`sched`}},
	},
	TplFCU: {
		{ID: "schedule_value", Label: "Valore del programma orario", LabelEN: "Schedule value", Kinds: []equipment.Kind{equipment.Analog}, Patterns: []string{`sched`}},
	},
	TplVAV: {
		{ID: "schedule_value", Label: "Valore del programma orario", LabelEN: "Schedule value", Kinds: []equipment.Kind{equipment.Analog}, Patterns: []string{`sched`}},
	},
	TplChiller: {
		{ID: "outdoor_temp", Label: "Temperatura esterna", LabelEN: "Outdoor temperature", Kinds: []equipment.Kind{equipment.Analog},
			Patterns: []string{`(toa|tout|test|oat)`, `outdoor.?temp`}, Units: []string{"°C"}},
	},
}

// MaxZones is how many zones a zone group binds.
const MaxZones = 8

// Templates lists the FDD templates with their roles and rules.
func Templates() []TemplateDef {
	out := make([]TemplateDef, 0, len(TemplateIDs))
	for _, id := range TemplateIDs {
		t, _ := Template(id)
		out = append(out, t)
	}
	return out
}

// Template returns one FDD template.
func Template(id string) (TemplateDef, bool) {
	names := map[string][2]string{
		TplAHU: {"Unità trattamento aria (UTA)", "Air handling unit"}, TplFCU: {"Ventilconvettore", "Fan coil unit"},
		TplVAV: {"Cassetta VAV", "VAV box"}, TplChiller: {"Gruppo frigo", "Chiller"}, TplBoiler: {"Caldaia", "Boiler"},
		TplZones: {"Gruppo di zone", "Zone group"},
	}
	n, ok := names[id]
	if !ok {
		return TemplateDef{}, false
	}
	t := TemplateDef{ID: id, It: n[0], En: n[1]}
	roles := MatchRoles(id)
	for i := range roles {
		r := &roles[i]
		t.Roles = append(t.Roles, RoleDef{ID: r.ID, It: r.Label, En: r.LabelEN, Required: r.Required})
	}
	if id == TplZones {
		for i := 1; i <= MaxZones; i++ {
			t.Roles = append(t.Roles,
				RoleDef{ID: fmt.Sprintf("heating_%d", i), It: fmt.Sprintf("Valvola caldo zona %d", i), En: fmt.Sprintf("Zone %d heating", i)},
				RoleDef{ID: fmt.Sprintf("cooling_%d", i), It: fmt.Sprintf("Valvola freddo zona %d", i), En: fmt.Sprintf("Zone %d cooling", i)})
		}
		t.Roles = append(t.Roles, RoleDef{ID: "occupancy", It: "Occupazione", En: "Occupancy"})
	}
	for i := range library {
		for _, tp := range library[i].Templates {
			if tp == id {
				t.Rules = append(t.Rules, library[i].Key)
			}
		}
	}
	t.LearnTarget, t.LearnInputs = learnSpec(id)
	return t, true
}

// MatchRoles are the roles of a template as equipment.Role, to recognize
// them among a unit's tags (equipment.MatchTemplate).
func MatchRoles(id string) []equipment.Role {
	var out []equipment.Role
	if et, ok := equipment.Find(id); ok {
		out = append(out, et.Roles...)
	}
	return append(out, extraRoles[id]...)
}

// MatchTemplate proposes bindings for a unit's tags.
func MatchTemplate(id string, cands []equipment.Candidate) equipment.Match {
	t := equipment.Template{ID: id, Roles: MatchRoles(id)}
	return equipment.MatchTemplate(&t, cands)
}

// learnSpec is what the learning detector models for a template.
func learnSpec(id string) (string, []string) {
	switch id {
	case TplAHU:
		return "supply_temp", []string{"heating_valve", "cooling_valve", "outdoor_temp", "mixed_temp", "supply_temp_sp"}
	case TplFCU:
		return "zone_temp", []string{"zone_temp_sp", "heating_valve", "cooling_valve"}
	case TplVAV:
		return "zone_temp", []string{"zone_temp_sp", "damper"}
	case TplChiller:
		return "chw_supply_temp", []string{"setpoint", "chw_return_temp", "load"}
	case TplBoiler:
		return "hw_supply_temp", []string{"setpoint", "outdoor_temp", "hw_return_temp"}
	}
	return "", nil
}

// Rules lists the library.
func Rules() []Rule { return library }

// RuleByKey returns a rule of the library.
func RuleByKey(key string) (Rule, bool) {
	for i := range library {
		if library[i].Key == key {
			return library[i], true
		}
	}
	return Rule{}, false
}

// AppliesTo says whether the rule is for the template.
func (r *Rule) AppliesTo(template string) bool {
	for _, t := range r.Templates {
		if t == template {
			return true
		}
	}
	return false
}

// Defaults are the rule's parameters at their defaults.
func (r *Rule) Defaults() map[string]float64 {
	out := map[string]float64{}
	for _, p := range r.Params {
		out[p.Key] = p.Default
	}
	return out
}

// Name is the rule's name in a language.
func (r *Rule) Name(lang string) string {
	if lang == "en" {
		return r.NameEn
	}
	return r.NameIt
}

// Action is the recommended action in a language.
func (r *Rule) Action(lang string) string {
	if lang == "en" {
		return r.ActionEn
	}
	return r.ActionIt
}

// ---- building the expressions ------------------------------------------------

// builder writes a rule's expression from the unit's bindings and the
// rule's parameters.
type builder struct {
	template string
	roles    map[string]int
	params   map[string]float64
	missing  []string
}

func (b *builder) has(role string) bool { return b.roles[role] > 0 }

// t is a role's tag reference; a missing role is recorded.
func (b *builder) t(role string) string {
	if id := b.roles[role]; id > 0 {
		return "t" + strconv.Itoa(id)
	}
	b.missing = append(b.missing, role)
	return "t0"
}

// first is the first bound role among alternatives ("" and recorded when
// none).
func (b *builder) first(roles ...string) string {
	for _, r := range roles {
		if b.has(r) {
			return r
		}
	}
	b.missing = append(b.missing, strings.Join(roles, "|"))
	return ""
}

// p is a parameter as a number literal.
func (b *builder) p(key string) string {
	return strconv.FormatFloat(b.params[key], 'f', -1, 64)
}

// win is a window parameter (seconds) as a window literal.
func (b *builder) win(key string) string {
	s := int(b.params[key])
	if s < 1 {
		s = 1
	}
	return strconv.Quote(strconv.Itoa(s) + "s")
}

// on is "the role's tag is on" (a running status: true, or a state above
// zero).
func (b *builder) on(role string) string { return b.t(role) + " > 0.5" }

// spread is max - min of a tag over a window.
func (b *builder) spread(role, win string) string {
	t := b.t(role)
	return fmt.Sprintf("(max(%s, %s) - min(%s, %s))", t, win, t, win)
}

// withFan adds "and the fan runs" when a fan role is bound.
func (b *builder) withFan(cond string, fans ...string) string {
	for _, f := range fans {
		if b.has(f) {
			return b.on(f) + " && " + cond
		}
	}
	return cond
}

// Build writes a rule's condition for a unit: the expression and nothing
// missing, or the roles that would be needed.
func Build(r *Rule, template string, roles map[string]int, params map[string]float64) (string, []string) {
	p := r.Defaults()
	for k, v := range params {
		if _, ok := p[k]; ok {
			p[k] = v
		}
	}
	b := &builder{template: template, roles: roles, params: p}
	cond, more := r.build(b)
	missing := append(append([]string(nil), b.missing...), more...)
	if len(missing) > 0 {
		sort.Strings(missing)
		return "", dedup(missing)
	}
	return cond, nil
}

func dedup(s []string) []string {
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// EvidenceRoles are the roles of a unit a rule reads, bound ones only.
func EvidenceRoles(r *Rule, roles map[string]int) map[string]int {
	out := map[string]int{}
	for _, spec := range r.Roles {
		for _, role := range strings.Split(spec, "|") {
			if strings.HasSuffix(role, "_*") {
				prefix := strings.TrimSuffix(role, "*")
				for k, v := range roles {
					if strings.HasPrefix(k, prefix) && v > 0 {
						out[k] = v
					}
				}
				continue
			}
			if id := roles[role]; id > 0 {
				out[role] = id
			}
		}
	}
	return out
}
