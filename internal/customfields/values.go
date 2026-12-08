package customfields

import (
	"encoding/json"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Error codes of a refused value.
const (
	CodeUnknown  = "unknown"
	CodeRequired = "required"
	CodeType     = "type"
	CodeMin      = "min"
	CodeMax      = "max"
	CodeRegex    = "regex"
	CodeOption   = "option"
	CodeLink     = "link"
	CodeLocked   = "locked"
	CodeReadOnly = "read_only"
	CodeTooLong  = "too_long"
	CodeTooBig   = "too_big"
)

// FieldError is one value refused.
type FieldError struct {
	Key     string `json:"key"`
	Label   string `json:"label,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
	// Param is the bound broken (min, max, the state that locks it).
	Param string `json:"param,omitempty"`
}

// Errors are the values refused by one write (400).
type Errors []FieldError

func (e Errors) Error() string {
	parts := make([]string, len(e))
	for i, f := range e {
		parts[i] = f.Key + ": " + f.Message
	}
	return "custom fields: " + strings.Join(parts, "; ")
}

// Actor is who writes: the role decides what is seen and editable.
// System writers (an ERP connector an administrator set up, a preset)
// act as administrators.
type Actor struct {
	Role string
}

// SystemActor writes as an administrator.
var SystemActor = Actor{Role: RoleAdmin}

// Resolver finds the record a link points at: an id of the organization's,
// or a code (a CSV, an ERP) read into one.
type Resolver interface {
	Resolve(entity string, ref string) (int64, bool)
}

// Write is one write of a record's custom fields.
type Write struct {
	Actor Actor
	// Creating: a new record (defaults and required fields apply).
	Creating bool
	// Automatic: a record the platform makes by itself (a stop detected, a
	// sample taken from a tag): the defaults apply, nobody is there to fill
	// a required field.
	Automatic bool
	// State is the record's state before the write ("" without states).
	State string
	// Current are the values stored now (nil for a new record).
	Current map[string]interface{}
	// Input are the values given: a key with null or "" clears it.
	Input map[string]interface{}
}

// Apply checks a write against the definitions (active ones, in order) and
// answers the values to store. Keys of fields deleted since stay as they
// are (recoverable); every other key must be a field's.
func Apply(defs []Definition, w Write, res Resolver) (map[string]interface{}, error) { //nolint:gocyclo // each refusal is its own case, in the order a user reads them
	out := map[string]interface{}{}
	for k, v := range w.Current {
		out[k] = v
	}
	byKey := map[string]*Definition{}
	for i := range defs {
		byKey[defs[i].Key] = &defs[i]
	}
	var errs Errors
	keys := make([]string, 0, len(w.Input))
	for k := range w.Input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		d := byKey[k]
		if d == nil {
			errs = append(errs, FieldError{Key: k, Code: CodeUnknown, Message: "no such field"})
			continue
		}
		val, fe := d.coerce(w.Input[k], res)
		if fe != nil {
			errs = append(errs, *fe)
			continue
		}
		cur, had := w.Current[k]
		if had && same(cur, val) || !had && val == nil {
			continue // unchanged: whoever sends the whole record back
		}
		if !d.EditableBy(w.Actor.Role) {
			errs = append(errs, FieldError{Key: k, Label: d.Label, Code: CodeReadOnly, Message: "you may not change this field"})
			continue
		}
		if !w.Creating && d.LockedIn(w.State) {
			errs = append(errs, FieldError{Key: k, Label: d.Label, Code: CodeLocked, Param: w.State,
				Message: fmt.Sprintf("locked while the record is %s", w.State)})
			continue
		}
		if val == nil {
			if d.Required {
				errs = append(errs, FieldError{Key: k, Label: d.Label, Code: CodeRequired, Message: "required"})
				continue
			}
			delete(out, k)
			continue
		}
		out[k] = val
	}
	if w.Creating {
		for i := range defs {
			d := &defs[i]
			if _, ok := out[d.Key]; ok {
				continue
			}
			if len(d.Default) > 0 {
				var v interface{}
				if json.Unmarshal(d.Default, &v) == nil && v != nil {
					out[d.Key] = v
					continue
				}
			}
			// A required field nobody given the role can fill is not
			// asked of them.
			if d.Required && !w.Automatic && d.EditableBy(w.Actor.Role) && !hasKey(errs, d.Key) {
				errs = append(errs, FieldError{Key: d.Key, Label: d.Label, Code: CodeRequired, Message: "required"})
			}
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	if b, _ := json.Marshal(out); len(b) > MaxDocBytes {
		return nil, Errors{{Key: "custom", Code: CodeTooBig, Message: fmt.Sprintf("at most %d KB of custom values per record", MaxDocBytes>>10)}}
	}
	return out, nil
}

func hasKey(errs Errors, k string) bool {
	for _, e := range errs {
		if e.Key == k {
			return true
		}
	}
	return false
}

// same compares two values as stored (JSON numbers are float64).
func same(a, b interface{}) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	var na, nb interface{}
	_ = json.Unmarshal(ja, &na)
	_ = json.Unmarshal(jb, &nb)
	return reflect.DeepEqual(na, nb)
}

func (d *Definition) fail(code, msg string, param string) *FieldError {
	return &FieldError{Key: d.Key, Label: d.Label, Code: code, Message: msg, Param: param}
}

// empty: what clears a value.
func empty(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []interface{}:
		return len(x) == 0
	case []string:
		return len(x) == 0
	}
	return false
}

var trueWords = map[string]bool{"true": true, "1": true, "si": true, "sì": true, "yes": true, "y": true, "s": true, "x": true, "vero": true, "on": true}
var falseWords = map[string]bool{"false": true, "0": true, "no": true, "n": true, "falso": true, "off": true}

// coerce reads a value given in JSON (or as text, from a CSV or an ERP)
// into the stored form of the field, checking its rules. nil clears.
func (d *Definition) coerce(v interface{}, res Resolver) (interface{}, *FieldError) { //nolint:gocyclo // one case per field type
	if empty(v) {
		return nil, nil
	}
	switch d.Type {
	case TypeText, TypeLongText:
		return d.coerceText(v)
	case TypeURL:
		s, ok := v.(string)
		if !ok {
			return nil, d.fail(CodeType, "a web address", "")
		}
		s = strings.TrimSpace(s)
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s) > 2000 {
			return nil, d.fail(CodeType, "a web address starting with http:// or https://", "")
		}
		return s, nil
	case TypeEmail:
		s, ok := v.(string)
		if !ok {
			return nil, d.fail(CodeType, "an e-mail address", "")
		}
		s = strings.TrimSpace(s)
		a, err := mail.ParseAddress(s)
		if err != nil || a.Address != s || !strings.Contains(s[strings.LastIndex(s, "@")+1:], ".") || len(s) > 254 {
			return nil, d.fail(CodeType, "an e-mail address (name@example.com)", "")
		}
		return s, nil
	case TypeNumber, TypeInteger:
		return d.coerceNumber(v)
	case TypeBoolean:
		switch x := v.(type) {
		case bool:
			return x, nil
		case float64:
			return x != 0, nil
		case string:
			w := strings.ToLower(strings.TrimSpace(x))
			if trueWords[w] {
				return true, nil
			}
			if falseWords[w] {
				return false, nil
			}
		}
		return nil, d.fail(CodeType, "yes or no", "")
	case TypeDate:
		s, ok := v.(string)
		if !ok {
			return nil, d.fail(CodeType, "a date (YYYY-MM-DD)", "")
		}
		t, err := parseDate(s)
		if err != nil {
			return nil, d.fail(CodeType, "a date (YYYY-MM-DD or DD/MM/YYYY)", "")
		}
		return t.Format("2006-01-02"), nil
	case TypeDateTime:
		s, ok := v.(string)
		if !ok {
			return nil, d.fail(CodeType, "a date and time (RFC 3339)", "")
		}
		t, err := parseDateTime(s)
		if err != nil {
			return nil, d.fail(CodeType, "a date and time (2026-03-01T08:30:00Z or DD/MM/YYYY HH:MM)", "")
		}
		return t.UTC().Format(time.RFC3339), nil
	case TypeChoice:
		s, ok := scalarText(v)
		if !ok {
			return nil, d.fail(CodeType, "one of the options", "")
		}
		o := d.findOption(s)
		if o == nil {
			return nil, d.fail(CodeOption, fmt.Sprintf("%q is not one of the options", s), "")
		}
		return o.Value, nil
	case TypeMultiChoice:
		return d.coerceMulti(v)
	case TypeLink:
		return d.coerceLink(v, res)
	}
	return nil, d.fail(CodeType, "unknown type", "")
}

func scalarText(v interface{}) (string, bool) {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case json.Number:
		return x.String(), true
	}
	return "", false
}

func (d *Definition) coerceText(v interface{}) (interface{}, *FieldError) {
	s, ok := scalarText(v)
	if !ok {
		return nil, d.fail(CodeType, "a text", "")
	}
	if d.Type == TypeText {
		s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	} else {
		s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	}
	if !utf8.ValidString(s) {
		return nil, d.fail(CodeType, "a text", "")
	}
	n := utf8.RuneCountInString(s)
	limit := MaxTextLen
	if d.Type == TypeLongText {
		limit = MaxLongTextLen
	}
	if n > limit {
		return nil, d.fail(CodeTooLong, fmt.Sprintf("at most %d characters", limit), strconv.Itoa(limit))
	}
	if d.Min != nil && float64(n) < *d.Min {
		return nil, d.fail(CodeMin, fmt.Sprintf("at least %g characters", *d.Min), num(*d.Min))
	}
	if d.Max != nil && float64(n) > *d.Max {
		return nil, d.fail(CodeMax, fmt.Sprintf("at most %g characters", *d.Max), num(*d.Max))
	}
	if d.Regex != "" {
		re, err := cachedRegex(d.Regex)
		if err != nil || !re.MatchString(s) {
			return nil, d.fail(CodeRegex, "does not match the required format", d.Regex)
		}
	}
	return s, nil
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// ParseNumber reads 1234.5, 1234,5 and 1.234,5 (an Italian spreadsheet).
func ParseNumber(s string) (float64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "\u00a0", ""))
	if strings.Contains(s, ",") {
		if strings.Contains(s, ".") {
			s = strings.ReplaceAll(s, ".", "")
		}
		s = strings.ReplaceAll(s, ",", ".")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err == nil && (math.IsNaN(f) || math.IsInf(f, 0)) {
		return 0, fmt.Errorf("not a finite number")
	}
	return f, err
}

func (d *Definition) coerceNumber(v interface{}) (interface{}, *FieldError) {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	case json.Number:
		g, err := x.Float64()
		if err != nil {
			return nil, d.fail(CodeType, "a number", "")
		}
		f = g
	case string:
		g, err := ParseNumber(x)
		if err != nil {
			return nil, d.fail(CodeType, "a number", "")
		}
		f = g
	default:
		return nil, d.fail(CodeType, "a number", "")
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1e15 {
		return nil, d.fail(CodeType, "a number", "")
	}
	if d.Type == TypeInteger {
		if f != math.Trunc(f) {
			return nil, d.fail(CodeType, "a whole number", "")
		}
	} else if d.Decimals != nil {
		p := math.Pow(10, float64(*d.Decimals))
		f = math.Round(f*p) / p
	}
	if d.Min != nil && f < *d.Min {
		return nil, d.fail(CodeMin, fmt.Sprintf("at least %g", *d.Min), num(*d.Min))
	}
	if d.Max != nil && f > *d.Max {
		return nil, d.fail(CodeMax, fmt.Sprintf("at most %g", *d.Max), num(*d.Max))
	}
	if d.Type == TypeInteger {
		return int64(f), nil
	}
	return f, nil
}

// findOption finds an option by value, or by label in either language
// (case aside): a CSV or an ERP writes "Rosso", the field stores "rosso".
func (d *Definition) findOption(s string) *Option {
	if o := d.Option(s); o != nil {
		return o
	}
	for i := range d.Options {
		o := &d.Options[i]
		if strings.EqualFold(o.Value, s) || strings.EqualFold(o.Label, s) || o.LabelEn != "" && strings.EqualFold(o.LabelEn, s) {
			return o
		}
	}
	return nil
}

func (d *Definition) coerceMulti(v interface{}) (interface{}, *FieldError) {
	var items []string
	switch x := v.(type) {
	case []interface{}:
		for _, it := range x {
			s, ok := scalarText(it)
			if !ok {
				return nil, d.fail(CodeType, "a list of options", "")
			}
			items = append(items, s)
		}
	case []string:
		items = x
	case string:
		// "rosso|verde", "rosso, verde" or "rosso;verde" from a file.
		for _, p := range strings.FieldsFunc(x, func(r rune) bool { return r == '|' || r == ',' || r == ';' }) {
			if p = strings.TrimSpace(p); p != "" {
				items = append(items, p)
			}
		}
	default:
		return nil, d.fail(CodeType, "a list of options", "")
	}
	chosen := map[string]bool{}
	for _, s := range items {
		o := d.findOption(strings.TrimSpace(s))
		if o == nil {
			return nil, d.fail(CodeOption, fmt.Sprintf("%q is not one of the options", s), "")
		}
		chosen[o.Value] = true
	}
	out := []interface{}{}
	for _, o := range d.Options { // the options' order, whatever was given
		if chosen[o.Value] {
			out = append(out, o.Value)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	n := float64(len(out))
	if d.Min != nil && n < *d.Min {
		return nil, d.fail(CodeMin, fmt.Sprintf("choose at least %g", *d.Min), num(*d.Min))
	}
	if d.Max != nil && n > *d.Max {
		return nil, d.fail(CodeMax, fmt.Sprintf("choose at most %g", *d.Max), num(*d.Max))
	}
	return out, nil
}

func (d *Definition) coerceLink(v interface{}, res Resolver) (interface{}, *FieldError) {
	var ref string
	switch x := v.(type) {
	case float64:
		if x != math.Trunc(x) || x <= 0 {
			return nil, d.fail(CodeLink, "an id or a code", "")
		}
		ref = strconv.FormatInt(int64(x), 10)
	case json.Number:
		ref = x.String()
	case string:
		ref = strings.TrimSpace(x)
	case map[string]interface{}:
		// {"id": 4, "label": "…"} as a reader got it back.
		if id, ok := x["id"]; ok {
			return d.coerceLink(id, res)
		}
		return nil, d.fail(CodeLink, "an id or a code", "")
	default:
		return nil, d.fail(CodeLink, "an id or a code", "")
	}
	if res == nil {
		id, err := strconv.ParseInt(ref, 10, 64)
		if err != nil || id <= 0 {
			return nil, d.fail(CodeLink, "an id", "")
		}
		return id, nil
	}
	id, ok := res.Resolve(d.LinkEntity, ref)
	if !ok {
		return nil, d.fail(CodeLink, fmt.Sprintf("no %s %q in this organization", d.LinkEntity, ref), d.LinkEntity)
	}
	return id, nil
}

var dateLayouts = []string{"2006-01-02", "02/01/2006", "2/1/2006", "02-01-2006", "02.01.2006", "20060102"}

func parseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, nil
		}
	}
	// A date and time names its day.
	if t, err := parseDateTime(s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("unreadable date %q", s)
}

var dateTimeLayouts = []string{"2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "02/01/2006 15:04:05", "02/01/2006 15:04"}

// parseDateTime reads RFC 3339, or a local time without a zone as UTC.
func parseDateTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	for _, l := range dateTimeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unreadable date and time %q", s)
}

var (
	regexCache   = map[string]*regexp.Regexp{}
	regexCacheMu sync.Mutex
)

func cachedRegex(src string) (*regexp.Regexp, error) {
	regexCacheMu.Lock()
	defer regexCacheMu.Unlock()
	if re, ok := regexCache[src]; ok {
		return re, nil
	}
	re, err := regexp.Compile(anchored(src))
	if err != nil {
		return nil, err
	}
	if len(regexCache) > 1000 {
		regexCache = map[string]*regexp.Regexp{}
	}
	regexCache[src] = re
	return re, nil
}

// Visible keeps the values a role sees, of the active fields only.
func Visible(defs []Definition, role string, values map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for i := range defs {
		d := &defs[i]
		if v, ok := values[d.Key]; ok && d.VisibleTo(role) {
			out[d.Key] = v
		}
	}
	return out
}

// PublicValues keeps the values of the fields everybody sees: what goes on
// the namespace and to integrations without a role.
func PublicValues(defs []Definition, values map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for i := range defs {
		d := &defs[i]
		if v, ok := values[d.Key]; ok && d.Public() {
			out[d.Key] = v
		}
	}
	return out
}
