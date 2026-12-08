package customfields

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Field types.
const (
	TypeText        = "text"
	TypeLongText    = "long_text"
	TypeNumber      = "number"
	TypeInteger     = "integer"
	TypeBoolean     = "boolean"
	TypeDate        = "date"
	TypeDateTime    = "datetime"
	TypeChoice      = "choice"
	TypeMultiChoice = "multi_choice"
	TypeLink        = "link"
	TypeURL         = "url"
	TypeEmail       = "email"
)

// Types lists the field types, in the order the editor offers them.
var Types = []string{TypeText, TypeLongText, TypeNumber, TypeInteger, TypeBoolean, TypeDate, TypeDateTime,
	TypeChoice, TypeMultiChoice, TypeLink, TypeURL, TypeEmail}

// Roles a field can be shown to and edited by.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Limits.
const (
	MaxFieldsPerEntity = 100
	MaxOptions         = 200
	MaxTextLen         = 1000
	MaxLongTextLen     = 10000
	MaxDocBytes        = 64 << 10
	maxLabel           = 80
	maxHelp            = 500
	maxSection         = 60
	maxRegex           = 300
	maxUnit            = 20
)

// keyRe is a field's key: what the data is stored under, for ever.
var keyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Option is one choice of a single or multiple choice field. Value is what
// is stored; the labels can change.
type Option struct {
	Value   string `json:"value"`
	Label   string `json:"label"`
	LabelEn string `json:"label_en,omitempty"`
	Color   string `json:"color,omitempty"`
}

// Definition is a custom field of an organization's entity type.
type Definition struct {
	ID       int64  `json:"id"`
	OrgID    int    `json:"org_id"`
	Entity   string `json:"entity"`
	Key      string `json:"key"`
	Label    string `json:"label"`
	LabelEn  string `json:"label_en,omitempty"`
	Help     string `json:"help,omitempty"`
	HelpEn   string `json:"help_en,omitempty"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	// Default is given to a new record that names no value.
	Default json.RawMessage `json:"default,omitempty"`
	// Number: its unit and decimals.
	Unit     string `json:"unit,omitempty"`
	Decimals *int   `json:"decimals,omitempty"`
	// Min and Max bound a number, the length of a text, the count of a
	// multiple choice.
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
	// Regex a text must match (RE2, the whole value).
	Regex   string   `json:"regex,omitempty"`
	Options []Option `json:"options,omitempty"`
	// LinkEntity is what a link points at.
	LinkEntity string `json:"link_entity,omitempty"`
	// VisibleRoles: who sees the field (empty: everybody). EditableRoles:
	// who may change it, among those (empty: whoever sees it).
	VisibleRoles  []string `json:"visible_roles"`
	EditableRoles []string `json:"editable_roles"`
	// LockedStates: in these states of the record the value no longer
	// changes (a completed order's).
	LockedStates []string `json:"locked_states"`
	// Section groups fields in forms; Position orders them.
	Section  string `json:"section,omitempty"`
	Position int    `json:"position"`
	// Version counts the definition's changes (custom_field_definition_versions).
	Version   int        `json:"version"`
	CreatedBy string     `json:"created_by,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
	DeletedBy string     `json:"deleted_by,omitempty"`
}

// Searchable says whether the list search reads the field.
func (d *Definition) Searchable() bool {
	switch d.Type {
	case TypeText, TypeLongText, TypeURL, TypeEmail, TypeChoice, TypeMultiChoice:
		return true
	}
	return false
}

// Sortable says whether a list can be ordered by the field.
func (d *Definition) Sortable() bool {
	return d.Type != TypeMultiChoice && d.Type != TypeLongText
}

// Numeric: the value is a number (sorted and bounded as one).
func (d *Definition) Numeric() bool {
	return d.Type == TypeNumber || d.Type == TypeInteger || d.Type == TypeLink
}

// VisibleTo says whether a role sees the field.
func (d *Definition) VisibleTo(role string) bool {
	return len(d.VisibleRoles) == 0 || has(d.VisibleRoles, role) || role == RoleAdmin && has(d.VisibleRoles, RoleUser)
}

// EditableBy says whether a role may change the field (in any state).
//
// An administrator changes every field. A user changes a field that names
// the role, or, when the field names none, the fields of records members
// write (lots, stops, samples, operations, work orders): an order's, an
// article's or a machine's fields are the administrators' unless a field
// says the operators may fill it.
func (d *Definition) EditableBy(role string) bool {
	if !d.VisibleTo(role) {
		return false
	}
	if role == RoleAdmin {
		return true
	}
	if len(d.EditableRoles) == 0 {
		e := Lookup(d.Entity)
		return e != nil && e.MemberWrites
	}
	return has(d.EditableRoles, role)
}

// LockedIn says whether the value is locked in a state of the record.
func (d *Definition) LockedIn(state string) bool {
	return state != "" && has(d.LockedStates, state)
}

// Public: the field is everybody's, so it goes on the namespace.
func (d *Definition) Public() bool {
	return len(d.VisibleRoles) == 0 || has(d.VisibleRoles, RoleUser)
}

// LabelIn is the label in a language (Italian when English is missing).
func (d *Definition) LabelIn(lang string) string {
	if lang == "en" && d.LabelEn != "" {
		return d.LabelEn
	}
	return d.Label
}

// Option finds an option by its value.
func (d *Definition) Option(v string) *Option {
	for i := range d.Options {
		if d.Options[i].Value == v {
			return &d.Options[i]
		}
	}
	return nil
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// DefinitionError is a definition the engine refuses (400).
type DefinitionError struct{ Msg string }

func (e *DefinitionError) Error() string { return e.Msg }

func defErr(format string, a ...interface{}) error {
	return &DefinitionError{Msg: fmt.Sprintf(format, a...)}
}

func validType(t string) bool {
	for _, x := range Types {
		if x == t {
			return true
		}
	}
	return false
}

func cleanRoles(list []string, what string) ([]string, error) {
	out := []string{}
	for _, r := range list {
		r = strings.TrimSpace(r)
		if r != RoleAdmin && r != RoleUser {
			return nil, defErr("%s: admin or user, not %q", what, r)
		}
		if !has(out, r) {
			out = append(out, r)
		}
	}
	return out, nil
}

// Normalize checks a definition and puts it in its stored form: trimmed,
// what does not apply to its type dropped, the default checked against
// the field's own rules.
func (d *Definition) Normalize() error {
	ent := Lookup(d.Entity)
	if ent == nil {
		return defErr("entity: unknown %q", d.Entity)
	}
	d.Key = strings.TrimSpace(d.Key)
	if !keyRe.MatchString(d.Key) {
		return defErr("key: a lower-case letter, then letters, digits or _ (at most 40), e.g. commessa_cliente")
	}
	d.Label, d.LabelEn = strings.TrimSpace(d.Label), strings.TrimSpace(d.LabelEn)
	if d.Label == "" || utf8.RuneCountInString(d.Label) > maxLabel || utf8.RuneCountInString(d.LabelEn) > maxLabel {
		return defErr("label: 1 to %d characters", maxLabel)
	}
	d.Help, d.HelpEn = strings.TrimSpace(d.Help), strings.TrimSpace(d.HelpEn)
	if utf8.RuneCountInString(d.Help) > maxHelp || utf8.RuneCountInString(d.HelpEn) > maxHelp {
		return defErr("help: at most %d characters", maxHelp)
	}
	d.Section = strings.TrimSpace(d.Section)
	if utf8.RuneCountInString(d.Section) > maxSection {
		return defErr("section: at most %d characters", maxSection)
	}
	if !validType(d.Type) {
		return defErr("type: one of %s", strings.Join(Types, ", "))
	}
	var err error
	if d.VisibleRoles, err = cleanRoles(d.VisibleRoles, "visible_roles"); err != nil {
		return err
	}
	if d.EditableRoles, err = cleanRoles(d.EditableRoles, "editable_roles"); err != nil {
		return err
	}
	if len(d.VisibleRoles) > 0 {
		for _, r := range d.EditableRoles {
			if !has(d.VisibleRoles, r) {
				return defErr("editable_roles: %s cannot edit a field it does not see", r)
			}
		}
	}
	locked := []string{}
	for _, s := range d.LockedStates {
		if !ent.HasState(s) {
			return defErr("locked_states: %q is not a state of %s", s, d.Entity)
		}
		if !has(locked, s) {
			locked = append(locked, s)
		}
	}
	d.LockedStates = locked
	if err := d.normalizeRules(); err != nil {
		return err
	}
	return d.normalizeDefault()
}

// normalizeRules keeps the rules that apply to the type and checks them.
func (d *Definition) normalizeRules() error { //nolint:gocyclo // one rule per type, each a short check
	if d.Type != TypeNumber {
		d.Unit, d.Decimals = "", nil
	}
	d.Unit = strings.TrimSpace(d.Unit)
	if utf8.RuneCountInString(d.Unit) > maxUnit {
		return defErr("unit: at most %d characters", maxUnit)
	}
	if d.Decimals != nil && (*d.Decimals < 0 || *d.Decimals > 6) {
		return defErr("decimals: 0 to 6")
	}
	switch d.Type {
	case TypeNumber, TypeInteger, TypeText, TypeLongText, TypeMultiChoice:
	default:
		d.Min, d.Max = nil, nil
	}
	for _, p := range []*float64{d.Min, d.Max} {
		if p != nil && (math.IsNaN(*p) || math.IsInf(*p, 0)) {
			return defErr("min and max: finite numbers")
		}
	}
	if d.Min != nil && d.Max != nil && *d.Min > *d.Max {
		return defErr("min is greater than max")
	}
	if d.Type == TypeText || d.Type == TypeLongText || d.Type == TypeMultiChoice {
		for _, p := range []*float64{d.Min, d.Max} {
			if p != nil && (*p < 0 || *p != math.Trunc(*p)) {
				return defErr("min and max of a text or a multiple choice: whole numbers, zero or more")
			}
		}
	}
	if d.Type != TypeText && d.Type != TypeLongText {
		d.Regex = ""
	}
	if d.Regex != "" {
		if len(d.Regex) > maxRegex {
			return defErr("regex: at most %d characters", maxRegex)
		}
		if _, err := regexp.Compile(anchored(d.Regex)); err != nil {
			return defErr("regex: %v", err)
		}
	}
	if d.Type == TypeChoice || d.Type == TypeMultiChoice {
		if err := d.normalizeOptions(); err != nil {
			return err
		}
	} else {
		d.Options = nil
	}
	if d.Type == TypeLink {
		if e := Lookup(d.LinkEntity); e == nil || !e.Linkable {
			return defErr("link_entity: one of %s", strings.Join(LinkTargets(), ", "))
		}
	} else {
		d.LinkEntity = ""
	}
	return nil
}

func (d *Definition) normalizeOptions() error {
	if len(d.Options) == 0 {
		return defErr("options: a choice needs at least one option")
	}
	if len(d.Options) > MaxOptions {
		return defErr("options: at most %d", MaxOptions)
	}
	seen := map[string]bool{}
	for i := range d.Options {
		o := &d.Options[i]
		o.Value, o.Label, o.LabelEn, o.Color = strings.TrimSpace(o.Value), strings.TrimSpace(o.Label), strings.TrimSpace(o.LabelEn), strings.TrimSpace(o.Color)
		if o.Value == "" {
			o.Value = slug(o.Label)
		}
		if o.Value == "" || utf8.RuneCountInString(o.Value) > 60 {
			return defErr("options: each needs a value of 1 to 60 characters")
		}
		if o.Label == "" {
			o.Label = o.Value
		}
		if utf8.RuneCountInString(o.Label) > maxLabel || utf8.RuneCountInString(o.LabelEn) > maxLabel {
			return defErr("options: labels of at most %d characters", maxLabel)
		}
		if o.Color != "" && !colorRe.MatchString(o.Color) {
			return defErr("options: color %q is not #rrggbb", o.Color)
		}
		k := strings.ToLower(o.Value)
		if seen[k] {
			return defErr("options: %q twice", o.Value)
		}
		seen[k] = true
	}
	return nil
}

// normalizeDefault checks the default against the field's rules.
func (d *Definition) normalizeDefault() error {
	if len(d.Default) == 0 || string(d.Default) == "null" {
		d.Default = nil
		return nil
	}
	if d.Type == TypeLink {
		return defErr("default: a link has no default")
	}
	var v interface{}
	if err := json.Unmarshal(d.Default, &v); err != nil {
		return defErr("default: not JSON")
	}
	val, fe := d.coerce(v, nil)
	if fe != nil {
		return defErr("default: %s", fe.Message)
	}
	if val == nil {
		d.Default = nil
		return nil
	}
	b, _ := json.Marshal(val)
	d.Default = b
	return nil
}

func anchored(re string) string { return `^(?:` + re + `)$` }

// slug makes an option's value from its label: lower case, letters and
// digits, _ for the rest.
func slug(s string) string {
	var b strings.Builder
	last := byte('_')
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			last = 'x'
		case strings.ContainsRune("àáâä", r):
			b.WriteRune('a')
			last = 'x'
		case strings.ContainsRune("èéêë", r):
			b.WriteRune('e')
			last = 'x'
		case strings.ContainsRune("ìíîï", r):
			b.WriteRune('i')
			last = 'x'
		case strings.ContainsRune("òóôö", r):
			b.WriteRune('o')
			last = 'x'
		case strings.ContainsRune("ùúûü", r):
			b.WriteRune('u')
			last = 'x'
		default:
			if last != '_' {
				b.WriteByte('_')
				last = '_'
			}
		}
	}
	out := strings.Trim(b.String(), "_")
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}
