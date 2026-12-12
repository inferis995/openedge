package engineering

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/equipment"
)

// The Project Haystack markers of equipment and points come from a mapping
// that is data: for each equipment model ("equip:ahu") its markers, for each
// role ("supply_temp", or "chiller.setpoint" for a role of one model) the
// markers of the point that plays it. haystack_roles.json ships the defaults
// for every role of internal/equipment; an organization overrides any entry
// (eng_haystack_map), and a single point or machine adds markers of its own
// or removes one by writing it "-name".

//go:embed haystack_roles.json
var defaultRolesJSON []byte

type rolesFile struct {
	Equipment map[string][]string `json:"equipment"`
	Roles     map[string][]string `json:"roles"`
}

// Mapping is the role → markers mapping in force for an organization.
type Mapping struct {
	// Entries by scope: "equip:<model>", "<role>" or "<model>.<role>".
	Entries map[string][]string
	// Overridden marks the scopes the organization changed.
	Overridden map[string]bool
}

// MappingEntry is one scope of the mapping, for the API.
type MappingEntry struct {
	Scope      string   `json:"scope"`
	Markers    []string `json:"markers"`
	Overridden bool     `json:"overridden,omitempty"`
	Default    []string `json:"default,omitempty"`
}

var defaultMapping = func() map[string][]string {
	var f rolesFile
	if err := json.Unmarshal(defaultRolesJSON, &f); err != nil {
		panic("engineering: haystack_roles.json: " + err.Error())
	}
	out := map[string][]string{}
	for k, v := range f.Equipment {
		out["equip:"+k] = v
	}
	for k, v := range f.Roles {
		out[k] = v
	}
	return out
}()

// NewMapping is the default mapping with an organization's overrides.
func NewMapping(overrides map[string][]string) *Mapping {
	m := &Mapping{Entries: map[string][]string{}, Overridden: map[string]bool{}}
	for k, v := range defaultMapping {
		m.Entries[k] = v
	}
	for k, v := range overrides {
		m.Entries[k] = v
		m.Overridden[k] = true
	}
	return m
}

// List is the mapping as entries, sorted by scope.
func (m *Mapping) List() []MappingEntry {
	out := make([]MappingEntry, 0, len(m.Entries))
	for k, v := range m.Entries {
		e := MappingEntry{Scope: k, Markers: v, Overridden: m.Overridden[k]}
		if e.Overridden {
			e.Default = defaultMapping[k]
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Scope < out[j].Scope })
	return out
}

// ValidScope reports whether a scope can be stored.
func ValidScope(s string) bool {
	if rest, ok := strings.CutPrefix(s, "equip:"); ok {
		return keyRe.MatchString(rest)
	}
	model, role, dotted := strings.Cut(s, ".")
	if dotted {
		return keyRe.MatchString(model) && roleRe.MatchString(role)
	}
	return roleRe.MatchString(s)
}

// ValidMarkers reports whether every marker is a tag name (or "-name").
func ValidMarkers(ms []string) bool {
	for _, x := range ms {
		if !markerRe.MatchString(x) {
			return false
		}
	}
	return true
}

// EquipMarkers are a machine's markers: equip, its model's, and its own
// additions and removals.
func (m *Mapping) EquipMarkers(model string, own []string) []string {
	base := []string{"equip"}
	base = append(base, m.Entries["equip:"+model]...)
	return applyOwn(base, own)
}

// RoleMarkers are the markers of a role, for a model.
func (m *Mapping) RoleMarkers(model, role string) []string {
	if role == "" {
		return nil
	}
	if v, ok := m.Entries[model+"."+role]; ok {
		return v
	}
	return m.Entries[role]
}

// PointMarkers are a point's markers: point, its role's, a kind marker
// (sensor, cmd or sp) when the role's give none — cmd for a writable point,
// sensor otherwise — and its own additions and removals.
func (m *Mapping) PointMarkers(model, role string, writable bool, own []string) []string {
	base := append([]string{"point"}, m.RoleMarkers(model, role)...)
	if !containsStr(base, "sensor") && !containsStr(base, "cmd") && !containsStr(base, "sp") {
		if writable {
			base = append(base, "cmd")
		} else {
			base = append(base, "sensor")
		}
	}
	return applyOwn(base, own)
}

func applyOwn(base, own []string) []string {
	set := map[string]bool{}
	var order []string
	add := func(x string) {
		if !set[x] {
			set[x] = true
			order = append(order, x)
		}
	}
	for _, x := range base {
		add(x)
	}
	for _, x := range own {
		if strings.HasPrefix(x, "-") {
			delete(set, x[1:])
			continue
		}
		add(x)
	}
	out := make([]string, 0, len(set))
	for _, x := range order {
		if set[x] {
			out = append(out, x)
		}
	}
	return out
}

// ModelFor is the equipment model whose markers a set of markers carries
// best ("ahu" for {equip, ahu}); "" for none.
func (m *Mapping) ModelFor(markers map[string]bool) string {
	best, bestN := "", 0
	for k, v := range m.Entries {
		model, ok := strings.CutPrefix(k, "equip:")
		if !ok || len(v) == 0 {
			continue
		}
		if n := subset(v, markers); n > bestN || (n == bestN && n > 0 && model < best) {
			best, bestN = model, n
		}
	}
	return best
}

// RoleFor is the role whose markers a point's markers carry, preferring the
// most specific (most markers), within the model; "" for none.
func (m *Mapping) RoleFor(model string, markers map[string]bool) string {
	// The model's own roles first; any role when none of them fits.
	if t, ok := equipment.Find(model); ok {
		allowed := map[string]bool{}
		for i := range t.Roles {
			allowed[t.Roles[i].ID] = true
		}
		if r := m.roleFor(model, markers, allowed); r != "" {
			return r
		}
	}
	return m.roleFor(model, markers, nil)
}

func (m *Mapping) roleFor(model string, markers map[string]bool, allowed map[string]bool) string {
	best, bestN := "", 0
	consider := func(role string, v []string) {
		if allowed != nil && !allowed[role] {
			return
		}
		if n := subset(v, markers); n > bestN || (n == bestN && n > 0 && role < best) {
			best, bestN = role, n
		}
	}
	for k, v := range m.Entries {
		if strings.HasPrefix(k, "equip:") {
			continue
		}
		mdl, role, dotted := strings.Cut(k, ".")
		switch {
		case dotted && mdl == model:
			consider(role, v)
		case !dotted:
			consider(k, v)
		}
	}
	return best
}

// subset is len(want) when every marker of want is in have, 0 otherwise.
func subset(want []string, have map[string]bool) int {
	if len(want) == 0 {
		return 0
	}
	for _, x := range want {
		if !have[x] {
			return 0
		}
	}
	return len(want)
}
