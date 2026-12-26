package specialsys

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// ValueText is a raw value as the state rules match it: a number without
// trailing zeros, true/false as 1/0, text trimmed.
func ValueText(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// matches says whether a rule matches the value's text.
func (r *StateRule) matches(text string) bool {
	m := r.Match
	if m == "*" {
		return true
	}
	if strings.HasPrefix(strings.ToLower(m), "bit:") {
		bit, err1 := strconv.Atoi(strings.TrimSpace(m[4:]))
		f, err2 := strconv.ParseFloat(text, 64)
		if err1 != nil || err2 != nil || bit < 0 || bit > 62 || f < 0 || f != math.Trunc(f) {
			return false
		}
		return int64(f)&(int64(1)<<uint(bit)) != 0
	}
	if strings.EqualFold(m, text) {
		return true
	}
	a, err1 := strconv.ParseFloat(m, 64)
	b, err2 := strconv.ParseFloat(text, 64)
	return err1 == nil && err2 == nil && a == b
}

// vocabulary maps the words panels and integrations use, in Italian and in
// English, to the states, in the order they are tried: a restore first
// ("allarme rientrato" is normal), a test before an alarm ("prova
// allarme"), a fault before an alarm ("guasto allarme incendio" is a
// fault).
var vocabulary = []struct {
	state string
	words []string
}{
	{StateNormal, []string{"restore", "restored", "ripristin", "rientrat", "cleared", "return to normal"}},
	{StateTest, []string{"test", "prova", "walk"}},
	{StateIsolated, []string{"isolat", "isolate"}},
	{StateDisabled, []string{"disabl", "esclus", "exclud", "bypass", "inhibit", "inibit", "out of service", "fuori servizio"}},
	{StateFault, []string{"fault", "guasto", "trouble", "anomal", "failure", "fail", "tamper", "manomission", "battery", "batteria",
		"mains", "video loss", "signal loss", "offline", "no response"}},
	{StateAlarm, []string{"alarm", "allarme", "fire", "incendio", "fuoco", "intrus", "panic", "panico", "forced", "forzat", "held open",
		"aperta troppo", "trapped", "intrappol", "emergency", "emergenza", "pre-alarm", "preallarme"}},
	{StateNormal, []string{"normal", "normale", "ok", "riposo", "quiet", "idle", "ready", "pronto", "closed", "chius", "inserito",
		"armed", "disinserito", "disarmed", "on line", "online"}},
}

// Normalize turns a raw value into a normalized state: the point's rules
// first, then the system's, then the common vocabulary; a number no rule
// names is normal at 0 and an alarm otherwise (a plain contact). The text
// is the matching rule's, else the value.
func Normalize(v interface{}, rules ...[]StateRule) (state, text string) {
	t := ValueText(v)
	for _, list := range rules {
		for i := range list {
			if list[i].matches(t) {
				text = list[i].Text
				if text == "" {
					text = t
				}
				return list[i].State, text
			}
		}
	}
	if f, err := strconv.ParseFloat(t, 64); err == nil {
		if f == 0 {
			return StateNormal, t
		}
		return StateAlarm, t
	}
	low := strings.ToLower(t)
	if low == "" {
		return StateUnknown, t
	}
	for _, w := range vocabulary {
		for _, word := range w.words {
			if containsWord(low, word) {
				return w.state, t
			}
		}
	}
	return StateUnknown, t
}

// containsWord says whether word starts a word of s (so "ok" does not
// match "broken", while "ripristin" matches "ripristinato").
func containsWord(s, word string) bool {
	for i := 0; i+len(word) <= len(s); i++ {
		if s[i:i+len(word)] != word {
			continue
		}
		if i == 0 {
			return true
		}
		c := s[i-1]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return true
		}
	}
	return false
}

// Severity is the alarm a state of a system raises ("" for none), in the
// words of the alarm system (critical, high, medium, low: ISA-18.2
// priorities 1 to 4). A fire alarm is critical; an intrusion high; any
// other alarm (a door forced, a lift with someone trapped, failed emergency
// lighting) medium; a fault of the fire system, or a fire zone isolated or
// disabled, medium; any other fault or exclusion low. A test and a normal
// state raise nothing.
func Severity(kind, state string) string {
	switch state {
	case StateAlarm:
		switch kind {
		case KindFire:
			return "critical"
		case KindIntrusion:
			return "high"
		}
		return "medium"
	case StateFault:
		if kind == KindFire || kind == KindEmergencyLighting {
			return "medium"
		}
		return "low"
	case StateDisabled, StateIsolated:
		if kind == KindFire {
			return "medium"
		}
		return "low"
	}
	return ""
}

// Rank orders states by how much they need attention.
func Rank(state string) int {
	switch state {
	case StateAlarm:
		return 5
	case StateFault:
		return 4
	case StateIsolated, StateDisabled:
		return 3
	case StateTest:
		return 2
	case StateNormal:
		return 1
	}
	return 0
}

// KindRank orders systems: fire first.
func KindRank(kind string) int {
	for i, k := range Kinds {
		if k == kind {
			return len(Kinds) - i
		}
	}
	return 0
}

// Action is what a change of state does to the point's alarm.
type Action int

// Actions.
const (
	ActNone    Action = iota
	ActOpen           // open an alarm
	ActClear          // clear the open alarm
	ActReplace        // clear the open alarm and open another (alarm → fault)
)

// AlarmAction is what a point's alarm does when its state changes from
// prev (with an alarm open or not) to next.
func AlarmAction(kind, prev, next string, open bool) Action {
	if prev == next && (open || Severity(kind, next) == "") {
		return ActNone
	}
	want := Severity(kind, next) != ""
	switch {
	case want && !open:
		return ActOpen
	case want && open:
		if prev == next {
			return ActNone
		}
		return ActReplace
	case !want && open:
		return ActClear
	}
	return ActNone
}

// Lookup reads a dotted path in a decoded JSON document: "a.b.0.c".
func Lookup(doc interface{}, path string) (interface{}, bool) {
	if path == "" {
		return nil, false
	}
	cur := doc
	for _, part := range strings.Split(path, ".") {
		switch x := cur.(type) {
		case map[string]interface{}:
			v, ok := x[part]
			if !ok {
				return nil, false
			}
			cur = v
		case []interface{}:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			cur = x[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

// Inbound is one event read from a pushed document.
type Inbound struct {
	Code  string
	Value interface{}
	Text  string
	At    time.Time
}

// Read reads the events of a pushed document with the system's mapping: a
// JSON object is one event, an array several.
func (m *EventMapping) Read(doc interface{}, now time.Time) ([]Inbound, error) {
	if m.PointPath == "" || m.StatePath == "" {
		return nil, invalid("the system has no event mapping (point_path and state_path)")
	}
	items, ok := doc.([]interface{})
	if !ok {
		items = []interface{}{doc}
	}
	if len(items) > 1000 {
		return nil, invalid("at most 1000 events at a time")
	}
	out := make([]Inbound, 0, len(items))
	for i, it := range items {
		code, ok1 := Lookup(it, m.PointPath)
		val, ok2 := Lookup(it, m.StatePath)
		if !ok1 || !ok2 {
			return nil, invalid("event %d: %s or %s not found", i+1, m.PointPath, m.StatePath)
		}
		in := Inbound{Code: ValueText(code), Value: val, At: now}
		if v, ok := Lookup(it, m.TextPath); ok {
			in.Text = ValueText(v)
		}
		if v, ok := Lookup(it, m.TimePath); ok {
			in.At = parseTime(v, now)
		}
		if in.Code == "" || len(in.Code) > 120 {
			return nil, invalid("event %d: the point's code is empty or too long", i+1)
		}
		out = append(out, in)
	}
	return out, nil
}

// parseTime reads an event's time: RFC 3339 or epoch milliseconds (or
// seconds); now when it cannot, or when it is more than a day ahead.
func parseTime(v interface{}, now time.Time) time.Time {
	var t time.Time
	switch x := v.(type) {
	case string:
		if p, err := time.Parse(time.RFC3339Nano, x); err == nil {
			t = p
		} else if f, err := strconv.ParseFloat(x, 64); err == nil {
			t = epoch(f)
		}
	case float64:
		t = epoch(x)
	}
	if t.IsZero() || t.After(now.Add(24*time.Hour)) {
		return now
	}
	return t
}

func epoch(f float64) time.Time {
	if f > 1e11 {
		return time.UnixMilli(int64(f))
	}
	return time.Unix(int64(f), 0)
}
