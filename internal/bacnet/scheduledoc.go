package bacnet

import (
	"fmt"
	"math"
	"strings"
)

// ScheduleDoc is a schedule or a calendar as people and the API read it:
// times as "07:00", dates as "2026-12-25" (with * for "any"), values as
// numbers, true/false or null.
type ScheduleDoc struct {
	Kind     string `json:"kind"` // schedule or calendar
	Instance uint32 `json:"instance"`
	Name     string `json:"name"`
	// The type of the schedule's values, as the controller has it: real,
	// double, unsigned, signed, enumerated or boolean. Values written are
	// converted to it.
	ValueType    string             `json:"value_type,omitempty"`
	PresentValue interface{}        `json:"present_value,omitempty"`
	Default      interface{}        `json:"default,omitempty"`
	Weekly       *[7][]DocTimeValue `json:"weekly,omitempty"`
	Exceptions   []DocSpecialEvent  `json:"exceptions,omitempty"`
	Dates        []DocDateEntry     `json:"dates,omitempty"`
}

// DocTimeValue is "from this time, this value".
type DocTimeValue struct {
	Time  string      `json:"time"`
	Value interface{} `json:"value"`
}

// DocDateEntry is a date ("2026-12-25"), a range (from/to) or a
// month/week/weekday pattern.
type DocDateEntry struct {
	Date  string `json:"date,omitempty"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	Month int    `json:"month,omitempty"`
	Week  int    `json:"week,omitempty"`
	Day   int    `json:"weekday,omitempty"`
}

// DocSpecialEvent is an exception: on a date entry or the days of a
// Calendar object, these values, at this priority (1 highest, 16 lowest).
type DocSpecialEvent struct {
	DocDateEntry
	Calendar *uint32        `json:"calendar,omitempty"`
	Values   []DocTimeValue `json:"values"`
	Priority uint32         `json:"priority"`
}

// ValueTypeOf names the type of a decoded value ("" for NULL).
func ValueTypeOf(v interface{}) string {
	switch v.(type) {
	case float32:
		return "real"
	case float64:
		return "double"
	case uint64:
		return "unsigned"
	case int64:
		return "signed"
	case Enumerated:
		return "enumerated"
	case bool:
		return "boolean"
	}
	return ""
}

// jsonValue is a decoded value as JSON shows it.
func jsonValue(v interface{}) interface{} {
	switch x := v.(type) {
	case float32:
		f, _ := tagValueFloat(x)
		return f
	case Enumerated:
		return uint32(x)
	}
	return v
}

func tagValueFloat(x float32) (float64, bool) {
	// The shortest decimal that is this float32: 21.3, not 21.299999.
	var f float64
	_, err := fmt.Sscan(fmt.Sprint(x), &f)
	return f, err == nil
}

// ConvertValue turns a JSON value (number, bool or null) into the BACnet
// type of the schedule.
func ConvertValue(valueType string, v interface{}) (interface{}, error) {
	if v == nil {
		return nil, nil
	}
	if b, ok := v.(bool); ok && valueType == "boolean" {
		return b, nil
	}
	f, err := jsonNumber(v)
	if err != nil {
		return nil, err
	}
	whole := f == math.Trunc(f)
	switch valueType {
	case "real":
		return float32(f), nil
	case "double":
		return f, nil
	case "unsigned", "enumerated":
		if !whole || f < 0 || f > math.MaxUint32 {
			return nil, fmt.Errorf("value %v must be a whole number from 0", v)
		}
		if valueType == "enumerated" {
			return Enumerated(f), nil
		}
		return uint64(f), nil
	case "signed":
		if !whole || f < math.MinInt32 || f > math.MaxInt32 {
			return nil, fmt.Errorf("value %v must be a whole number", v)
		}
		return int64(f), nil
	case "boolean":
		return f != 0, nil
	}
	return nil, fmt.Errorf("unknown value type %q", valueType)
}

// jsonNumber reads a JSON number (or true/false as 1/0) as a finite float.
func jsonNumber(v interface{}) (float64, error) {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case int:
		f = float64(x)
	case bool:
		if x {
			f = 1
		}
	default:
		return 0, fmt.Errorf("value %v is not a number, true/false or null", v)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("value %v is not a number", v)
	}
	return f, nil
}

func docTimeValues(tv []TimeValue) []DocTimeValue {
	out := make([]DocTimeValue, len(tv))
	for i, v := range tv {
		out[i] = DocTimeValue{Time: FormatTime(v.Time), Value: jsonValue(v.Value)}
	}
	return out
}

func timeValuesOf(valueType string, doc []DocTimeValue) ([]TimeValue, error) {
	out := make([]TimeValue, len(doc))
	last := -1
	for i, d := range doc {
		t, err := ParseTime(d.Time)
		if err != nil {
			return nil, err
		}
		if s := t.Hour*3600 + t.Minute*60 + t.Second; s <= last {
			return nil, fmt.Errorf("times must go forward: %s after an earlier or equal time", d.Time)
		} else {
			last = s
		}
		v, err := ConvertValue(valueType, d.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Time, err)
		}
		out[i] = TimeValue{Time: t, Value: v}
	}
	return out, nil
}

func docDateEntry(c *CalendarEntry) DocDateEntry {
	switch c.Kind {
	case 1:
		return DocDateEntry{From: FormatDate(c.From), To: FormatDate(c.To)}
	case 2:
		return DocDateEntry{Month: c.Month, Week: c.Week, Day: c.Day}
	}
	return DocDateEntry{Date: FormatDate(c.Date)}
}

func calendarEntryOf(d *DocDateEntry) (CalendarEntry, error) {
	switch {
	case d.Date != "":
		p, err := ParseDate(d.Date)
		return CalendarEntry{Kind: 0, Date: p}, err
	case d.From != "" || d.To != "":
		from, err := ParseDate(d.From)
		if err != nil {
			return CalendarEntry{}, err
		}
		to, err := ParseDate(d.To)
		return CalendarEntry{Kind: 1, From: from, To: to}, err
	case d.Month != 0 || d.Week != 0 || d.Day != 0:
		any := func(v int) int {
			if v == 0 {
				return 255
			}
			return v
		}
		e := CalendarEntry{Kind: 2, Month: any(d.Month), Week: any(d.Week), Day: any(d.Day)}
		if (e.Month > 14 && e.Month != 255) || (e.Week > 6 && e.Week != 255) || (e.Day > 7 && e.Day != 255) {
			return e, fmt.Errorf("month 1-14, week 1-6, weekday 1-7 (or empty for any)")
		}
		return e, nil
	}
	return CalendarEntry{}, fmt.Errorf("a date entry needs date, from/to or month/week/weekday")
}

// ScheduleDocOf builds the document of a schedule from its properties.
func ScheduleDocOf(instance uint32, name string, present, def interface{}, week *[7][]TimeValue, exc []SpecialEvent) ScheduleDoc {
	doc := ScheduleDoc{Kind: "schedule", Instance: instance, Name: name,
		PresentValue: jsonValue(present), Default: jsonValue(def)}
	doc.ValueType = ValueTypeOf(def)
	w := [7][]DocTimeValue{}
	for i := range week {
		w[i] = docTimeValues(week[i])
		for _, tv := range week[i] {
			if doc.ValueType == "" {
				doc.ValueType = ValueTypeOf(tv.Value)
			}
		}
	}
	doc.Weekly = &w
	doc.Exceptions = []DocSpecialEvent{}
	for i := range exc {
		ev := &exc[i]
		d := DocSpecialEvent{Values: docTimeValues(ev.Values), Priority: ev.Priority}
		if ev.Entry != nil {
			d.DocDateEntry = docDateEntry(ev.Entry)
		}
		if ev.Calendar != nil {
			inst := ev.Calendar.Instance
			d.Calendar = &inst
		}
		doc.Exceptions = append(doc.Exceptions, d)
	}
	if doc.ValueType == "" {
		doc.ValueType = ValueTypeOf(present)
	}
	return doc
}

// CalendarDocOf builds the document of a calendar.
func CalendarDocOf(instance uint32, name string, present interface{}, dates []CalendarEntry) ScheduleDoc {
	doc := ScheduleDoc{Kind: "calendar", Instance: instance, Name: name, PresentValue: present, Dates: []DocDateEntry{}}
	for i := range dates {
		doc.Dates = append(doc.Dates, docDateEntry(&dates[i]))
	}
	return doc
}

// ScheduleOf reads the weekly schedule and exceptions of a document, in
// valueType.
func ScheduleOf(doc *ScheduleDoc, valueType string) ([7][]TimeValue, []SpecialEvent, error) {
	var week [7][]TimeValue
	if doc.Weekly == nil {
		return week, nil, fmt.Errorf("weekly is required")
	}
	for i, day := range doc.Weekly {
		tv, err := timeValuesOf(valueType, day)
		if err != nil {
			return week, nil, fmt.Errorf("%s: %w", strings.ToLower(weekdays[i]), err)
		}
		week[i] = tv
	}
	events := make([]SpecialEvent, 0, len(doc.Exceptions))
	for i := range doc.Exceptions {
		d := &doc.Exceptions[i]
		ev := SpecialEvent{Priority: d.Priority}
		if d.Calendar != nil {
			ev.Calendar = &ObjectID{Type: ObjectCalendar, Instance: *d.Calendar}
		} else {
			e, err := calendarEntryOf(&d.DocDateEntry)
			if err != nil {
				return week, nil, fmt.Errorf("exception %d: %w", i+1, err)
			}
			ev.Entry = &e
		}
		tv, err := timeValuesOf(valueType, d.Values)
		if err != nil {
			return week, nil, fmt.Errorf("exception %d: %w", i+1, err)
		}
		ev.Values = tv
		if ev.Priority < 1 || ev.Priority > 16 {
			return week, nil, fmt.Errorf("exception %d: priority %d out of 1-16", i+1, ev.Priority)
		}
		events = append(events, ev)
	}
	return week, events, nil
}

// DatesOf reads a calendar document's dates.
func DatesOf(doc *ScheduleDoc) ([]CalendarEntry, error) {
	out := make([]CalendarEntry, 0, len(doc.Dates))
	for i := range doc.Dates {
		e, err := calendarEntryOf(&doc.Dates[i])
		if err != nil {
			return nil, fmt.Errorf("date %d: %w", i+1, err)
		}
		out = append(out, e)
	}
	return out, nil
}
