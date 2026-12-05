package bacnet

import (
	"context"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// Schedules and calendars (clause 12.24 and 12.9): what a controller does at
// what time of the week, the days that are different, and the calendars of
// holidays they refer to.

// Object types and properties of schedules and calendars.
const (
	ObjectCalendar = 6
	ObjectSchedule = 17

	PropDateList          = 23
	PropEffectivePeriod   = 32
	PropExceptionSchedule = 38
	PropWeeklySchedule    = 123
	PropScheduleDefault   = 174
)

// TimeValue is a time of day and the value from then on; Value nil is NULL
// (the schedule gives up its command from that time).
type TimeValue struct {
	Time  Time
	Value interface{}
}

// DatePattern is a BACnet date whose fields may be "any" (255), or special
// month values (13 odd, 14 even) and days (32 last, 33 odd, 34 even).
type DatePattern Date

// CalendarEntry is a date, a range of dates, or a month/week/weekday
// pattern.
type CalendarEntry struct {
	Kind  int // 0 date, 1 date range, 2 week-n-day
	Date  DatePattern
	From  DatePattern
	To    DatePattern
	Month int // week-n-day: 1-12, 13 odd, 14 even, 255 any
	Week  int // 1-5 first..fifth, 6 last, 255 any
	Day   int // 1 Monday .. 7 Sunday, 255 any
}

// SpecialEvent is an exception to the weekly schedule: on the days of its
// calendar entry, or of a Calendar object, these values at this priority.
type SpecialEvent struct {
	Entry    *CalendarEntry
	Calendar *ObjectID
	Values   []TimeValue
	Priority uint32
}

// ---------------------------------------------------------------------------
// Decoding
// ---------------------------------------------------------------------------

func (d *decoder) appTime() (Time, error) {
	v, err := d.appValue()
	if err != nil {
		return Time{}, err
	}
	t, ok := v.(Time)
	if !ok {
		return Time{}, fmt.Errorf("%w: expected a time", ErrMalformed)
	}
	return t, nil
}

func (d *decoder) appDate() (DatePattern, error) {
	v, err := d.appValue()
	if err != nil {
		return DatePattern{}, err
	}
	t, ok := v.(Date)
	if !ok {
		return DatePattern{}, fmt.Errorf("%w: expected a date", ErrMalformed)
	}
	return DatePattern(t), nil
}

// timeValues reads time/value pairs up to the closing tag num.
func (d *decoder) timeValues(num uint8) ([]TimeValue, error) {
	out := []TimeValue{}
	for !d.isContext(num, false, true) {
		t, err := d.appTime()
		if err != nil {
			return nil, err
		}
		v, err := d.appValue()
		if err != nil {
			return nil, err
		}
		out = append(out, TimeValue{Time: t, Value: v})
	}
	return out, d.expectClosing(num)
}

// DecodeWeeklySchedule reads a weekly-schedule property value: seven days,
// Monday first.
func DecodeWeeklySchedule(b []byte) ([7][]TimeValue, error) {
	var week [7][]TimeValue
	d := &decoder{b: b}
	for i := 0; i < 7; i++ {
		if err := d.expectOpening(0); err != nil {
			return week, fmt.Errorf("weekly schedule, day %d: %w", i+1, err)
		}
		tv, err := d.timeValues(0)
		if err != nil {
			return week, fmt.Errorf("weekly schedule, day %d: %w", i+1, err)
		}
		week[i] = tv
	}
	if !d.done() {
		return week, fmt.Errorf("%w: more than seven days", ErrMalformed)
	}
	return week, nil
}

func dateOf(p []byte) (DatePattern, error) {
	if len(p) != 4 {
		return DatePattern{}, ErrMalformed
	}
	v, _ := decodeApp(TagDate, p)
	return DatePattern(v.(Date)), nil
}

// calendarEntry reads one CalendarEntry choice at the decoder.
func (d *decoder) calendarEntry() (CalendarEntry, error) {
	h, err := d.peek()
	if err != nil || !h.Context {
		return CalendarEntry{}, fmt.Errorf("%w: calendar entry", ErrMalformed)
	}
	switch {
	case h.Number == 0 && !h.Opening:
		p, err := d.expectContext(0)
		if err != nil {
			return CalendarEntry{}, err
		}
		dt, err := dateOf(p)
		return CalendarEntry{Kind: 0, Date: dt}, err
	case h.Number == 1 && h.Opening:
		_, _ = d.header()
		from, err := d.appDate()
		if err != nil {
			return CalendarEntry{}, err
		}
		to, err := d.appDate()
		if err != nil {
			return CalendarEntry{}, err
		}
		return CalendarEntry{Kind: 1, From: from, To: to}, d.expectClosing(1)
	case h.Number == 2 && !h.Opening:
		p, err := d.expectContext(2)
		if err != nil || len(p) != 3 {
			return CalendarEntry{}, fmt.Errorf("%w: week-n-day", ErrMalformed)
		}
		return CalendarEntry{Kind: 2, Month: int(p[0]), Week: int(p[1]), Day: int(p[2])}, nil
	}
	return CalendarEntry{}, fmt.Errorf("%w: calendar entry", ErrMalformed)
}

// DecodeDateList reads a calendar's date-list.
func DecodeDateList(b []byte) ([]CalendarEntry, error) {
	d := &decoder{b: b}
	out := []CalendarEntry{}
	for !d.done() {
		e, err := d.calendarEntry()
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// DecodeExceptionSchedule reads an exception-schedule property value.
func DecodeExceptionSchedule(b []byte) ([]SpecialEvent, error) {
	d := &decoder{b: b}
	out := []SpecialEvent{}
	for !d.done() {
		var ev SpecialEvent
		switch {
		case d.isContext(0, true, false):
			_, _ = d.header()
			e, err := d.calendarEntry()
			if err != nil {
				return nil, err
			}
			ev.Entry = &e
			if err := d.expectClosing(0); err != nil {
				return nil, err
			}
		case d.isContext(1, false, false):
			p, err := d.expectContext(1)
			if err != nil || len(p) != 4 {
				return nil, fmt.Errorf("%w: calendar reference", ErrMalformed)
			}
			o := decodeObjectID(binary.BigEndian.Uint32(p))
			ev.Calendar = &o
		default:
			return nil, fmt.Errorf("%w: special event period", ErrMalformed)
		}
		if err := d.expectOpening(2); err != nil {
			return nil, err
		}
		tv, err := d.timeValues(2)
		if err != nil {
			return nil, err
		}
		ev.Values = tv
		p, err := d.expectContext(3)
		if err != nil {
			return nil, err
		}
		ev.Priority = beUint(p)
		out = append(out, ev)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Encoding
// ---------------------------------------------------------------------------

func (e *encoder) appTime(t Time) {
	e.tag(TagTime, false, 4)
	e.bytes(byte(t.Hour), byte(t.Minute), byte(t.Second), byte(t.Hundredths))
}

func datePatternBytes(p DatePattern) []byte {
	y := p.Year
	if y != 255 {
		y -= 1900
	}
	return []byte{byte(y), byte(p.Month), byte(p.Day), byte(p.Weekday)}
}

func (e *encoder) appDate(p DatePattern) {
	e.tag(TagDate, false, 4)
	e.bytes(datePatternBytes(p)...)
}

func (e *encoder) timeValues(tv []TimeValue) error {
	for _, v := range tv {
		e.appTime(v.Time)
		if err := e.appValue(v.Value); err != nil {
			return err
		}
	}
	return nil
}

// EncodeWeeklySchedule encodes seven days, Monday first.
func EncodeWeeklySchedule(week *[7][]TimeValue) ([]byte, error) {
	e := &encoder{}
	for _, day := range week {
		e.opening(0)
		if err := e.timeValues(day); err != nil {
			return nil, err
		}
		e.closing(0)
	}
	return e.b, nil
}

func (e *encoder) calendarEntry(c *CalendarEntry) error {
	switch c.Kind {
	case 0:
		e.tag(0, true, 4)
		e.bytes(datePatternBytes(c.Date)...)
	case 1:
		e.opening(1)
		e.appDate(c.From)
		e.appDate(c.To)
		e.closing(1)
	case 2:
		e.tag(2, true, 3)
		e.bytes(byte(c.Month), byte(c.Week), byte(c.Day))
	default:
		return fmt.Errorf("calendar entry kind %d", c.Kind)
	}
	return nil
}

// EncodeDateList encodes a calendar's date-list.
func EncodeDateList(list []CalendarEntry) ([]byte, error) {
	e := &encoder{}
	for i := range list {
		if err := e.calendarEntry(&list[i]); err != nil {
			return nil, err
		}
	}
	return e.b, nil
}

// EncodeExceptionSchedule encodes an exception-schedule.
func EncodeExceptionSchedule(events []SpecialEvent) ([]byte, error) {
	e := &encoder{}
	for i := range events {
		ev := &events[i]
		switch {
		case ev.Entry != nil:
			e.opening(0)
			if err := e.calendarEntry(ev.Entry); err != nil {
				return nil, err
			}
			e.closing(0)
		case ev.Calendar != nil:
			e.ctxObjectID(1, *ev.Calendar)
		default:
			return nil, fmt.Errorf("special event %d has neither a date nor a calendar", i+1)
		}
		e.opening(2)
		if err := e.timeValues(ev.Values); err != nil {
			return nil, err
		}
		e.closing(2)
		if ev.Priority < 1 || ev.Priority > 16 {
			return nil, fmt.Errorf("special event %d: priority %d out of 1-16", i+1, ev.Priority)
		}
		e.ctxUnsigned(3, ev.Priority)
	}
	return e.b, nil
}

// ---------------------------------------------------------------------------
// Reading and writing a property as encoded data
// ---------------------------------------------------------------------------

// ReadPropertyRaw reads a property and returns its value as encoded, for the
// constructed types (schedules, date lists) the generic decoder leaves alone.
func (c *Client) ReadPropertyRaw(ctx context.Context, dst Address, obj ObjectID, prop uint32) ([]byte, error) {
	e := &encoder{}
	e.ctxObjectID(0, obj)
	e.ctxUnsigned(1, prop)
	data, err := c.request(ctx, dst, serviceReadProperty, e.b)
	if err != nil {
		return nil, err
	}
	d := &decoder{b: data}
	if _, err := d.expectContext(0); err != nil {
		return nil, err
	}
	if _, err := d.expectContext(1); err != nil {
		return nil, err
	}
	if d.isContext(2, false, false) {
		if _, err := d.expectContext(2); err != nil {
			return nil, err
		}
	}
	if err := d.expectOpening(3); err != nil {
		return nil, err
	}
	start := d.pos
	for !d.isContext(3, false, true) {
		if _, err := d.skipElement(); err != nil {
			return nil, err
		}
	}
	return append([]byte(nil), d.b[start:d.pos]...), nil
}

// WritePropertyRaw writes a property from its encoded value.
func (c *Client) WritePropertyRaw(ctx context.Context, dst Address, obj ObjectID, prop uint32, value []byte) error {
	e := &encoder{}
	e.ctxObjectID(0, obj)
	e.ctxUnsigned(1, prop)
	e.opening(3)
	e.bytes(value...)
	e.closing(3)
	_, err := c.request(ctx, dst, serviceWriteProperty, e.b)
	return err
}

// ---------------------------------------------------------------------------
// Text forms, for people and JSON
// ---------------------------------------------------------------------------

// FormatTime is "07:00" or "07:00:30".
func FormatTime(t Time) string {
	if t.Second == 0 && t.Hundredths == 0 {
		return fmt.Sprintf("%02d:%02d", t.Hour, t.Minute)
	}
	return fmt.Sprintf("%02d:%02d:%02d", t.Hour, t.Minute, t.Second)
}

// ParseTime reads "HH:MM" or "HH:MM:SS".
func ParseTime(s string) (Time, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return Time{}, fmt.Errorf("time %q: want HH:MM", s)
	}
	n := make([]int, 3)
	limits := []int{23, 59, 59}
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || v > limits[i] {
			return Time{}, fmt.Errorf("time %q: want HH:MM", s)
		}
		n[i] = v
	}
	return Time{Hour: n[0], Minute: n[1], Second: n[2]}, nil
}

// FormatDate is "2026-12-25", with * for an unspecified field ("*-12-25"
// every year) and a weekday suffix when one is set ("*-*-* Mon").
func FormatDate(p DatePattern) string {
	f := func(v int, width int) string {
		if v == 255 {
			return "*"
		}
		return fmt.Sprintf("%0*d", width, v)
	}
	s := f(p.Year, 4) + "-" + f(p.Month, 2) + "-" + f(p.Day, 2)
	if p.Weekday >= 1 && p.Weekday <= 7 {
		s += " " + weekdays[p.Weekday-1]
	}
	return s
}

var weekdays = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// ParseDate reads what FormatDate writes.
func ParseDate(s string) (DatePattern, error) {
	p := DatePattern{Weekday: 255}
	s = strings.TrimSpace(s)
	datePart, dow, hasDow := strings.Cut(s, " ")
	if hasDow {
		found := false
		for i, w := range weekdays {
			if strings.EqualFold(w, strings.TrimSpace(dow)) {
				p.Weekday, found = i+1, true
			}
		}
		if !found {
			return p, fmt.Errorf("date %q: weekday %q", s, dow)
		}
	}
	parts := strings.Split(datePart, "-")
	if len(parts) != 3 {
		return p, fmt.Errorf("date %q: want YYYY-MM-DD (* for any)", s)
	}
	field := func(v string, lo, hi int) (int, error) {
		if v == "*" {
			return 255, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < lo || n > hi {
			return 0, fmt.Errorf("date %q: want YYYY-MM-DD (* for any)", s)
		}
		return n, nil
	}
	var err error
	if p.Year, err = field(parts[0], 1900, 2154); err != nil {
		return p, err
	}
	if p.Month, err = field(parts[1], 1, 14); err != nil {
		return p, err
	}
	if p.Day, err = field(parts[2], 1, 34); err != nil {
		return p, err
	}
	return p, nil
}
