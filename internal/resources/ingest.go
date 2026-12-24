package resources

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// Bookings from another system: CSV files or JSON from a REST pull or push,
// read through a field mapping. A record names its booking (external_id), so
// importing the same list again changes nothing and an update (a new
// estimate, another room, the actual time) changes only the fields it
// carries.
//
// A record is a booking with its start and end, or one event of it (a
// vehicle in, a vehicle out): then "event" says which side its "time",
// "estimated" and "actual" are, and the two records of one stay, naming the
// same booking, fill its two sides.

// Fields a record can fill.
const (
	FExternalID     = "external_id"
	FTitle          = "title"
	FResource       = "resource"
	FCustomer       = "customer"
	FPeople         = "people"
	FStatus         = "status"
	FCancelled      = "cancelled"
	FDate           = "date"
	FStart          = "start"
	FEnd            = "end"
	FEstimatedStart = "estimated_start"
	FEstimatedEnd   = "estimated_end"
	FActualStart    = "actual_start"
	FActualEnd      = "actual_end"
	FEvent          = "event"
	FTime           = "time"
	FEstimated      = "estimated"
	FActual         = "actual"
)

// Fields lists them, the ones most feeds have first.
var Fields = []string{FExternalID, FTitle, FResource, FCustomer, FPeople, FStatus, FCancelled, FDate, FStart, FEnd,
	FEstimatedStart, FEstimatedEnd, FActualStart, FActualEnd, FEvent, FTime, FEstimated, FActual}

func known(f string) bool {
	for _, k := range Fields {
		if k == f {
			return true
		}
	}
	return false
}

// Mapping names, for each field, the other system's column (CSV header) or
// key (a dotted path into a JSON item). A field left out maps to its own
// name, but the event's (event, time, estimated, actual), read only when
// event is mapped; external_id may name several columns, joined by "+",
// when no single one names a booking.
type Mapping map[string]string

// Validate checks the mapping names known fields.
func (m Mapping) Validate() error {
	for k, v := range m {
		if !known(k) {
			return fmt.Errorf("unknown field %q (%s)", k, strings.Join(Fields, ", "))
		}
		if strings.TrimSpace(v) == "" || len(v) > 120 {
			return fmt.Errorf("field %s: a column of 1 to 120 characters", k)
		}
	}
	return nil
}

func (m Mapping) col(f string) string {
	if v, ok := m[f]; ok && v != "" {
		return v
	}
	return f
}

// record reads a record with get, which answers a column's text ("" when it
// is not there or empty: a feed's empty cell is not a value to clear).
func (m Mapping) record(get func(col string) string) Record {
	rec := Record{}
	events := m[FEvent] != ""
	for _, f := range Fields {
		if !events && (f == FEvent || f == FTime || f == FEstimated || f == FActual) {
			continue
		}
		v := get(m.col(f))
		if v == "" && f == FExternalID && strings.Contains(m.col(f), "+") {
			v = joined(strings.Split(m.col(f), "+"), get)
		}
		if v != "" {
			rec[f] = v
		}
	}
	return rec
}

// joined is the columns' values together, "" unless every one has one.
func joined(cols []string, get func(string) string) string {
	parts := make([]string, 0, len(cols))
	for _, c := range cols {
		v := get(strings.TrimSpace(c))
		if v == "" {
			return ""
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, "|")
}

// Format says how a connector reads times, events and cancellations.
type Format struct {
	// TimeLayout is a Go layout for the times ("" tries the usual ones);
	// a time of the day alone ("15:04") is taken on the record's date.
	TimeLayout string `json:"time_layout"`
	// DateLayout reads the date column ("" tries the usual ones).
	DateLayout string `json:"date_layout"`
	// StartValues and EndValues are the event column's words (empty: the
	// usual ones, below).
	StartValues []string `json:"start_values"`
	EndValues   []string `json:"end_values"`
	// CancelValues are the statuses that cancel a booking (empty: the usual
	// ones, below).
	CancelValues []string `json:"cancel_values"`
}

// The usual words, in English and Italian.
var (
	startWords = []string{"IN", "START", "A", "ARR", "ARRIVAL", "CHECKIN", "CHECK-IN", "INGRESSO", "ENTRATA", "ARRIVO", "ARRIVI", "INIZIO"}
	endWords   = []string{"OUT", "END", "D", "DEP", "DEPARTURE", "CHECKOUT", "CHECK-OUT", "USCITA", "PARTENZA", "PARTENZE", "FINE"}
	cancelled  = []string{"CANCELLED", "CANCELED", "CNL", "CX", "DELETED", "ANNULLATO", "ANNULLATA", "CANCELLATO", "CANCELLATA", "DISDETTA", "DISDETTO"}
)

func oneOf(s string, words, usual []string) bool {
	if len(words) == 0 {
		words = usual
	}
	s = strings.TrimSpace(s)
	for _, w := range words {
		if strings.EqualFold(s, strings.TrimSpace(w)) {
			return true
		}
	}
	return false
}

func (f *Format) validate() error {
	for _, l := range [][]string{f.StartValues, f.EndValues, f.CancelValues} {
		if len(l) > 32 {
			return errors.New("at most 32 words of each kind")
		}
		for _, w := range l {
			if strings.TrimSpace(w) == "" || len(w) > 64 {
				return errors.New("a word is 1 to 64 characters")
			}
		}
	}
	if len(f.TimeLayout) > 64 || len(f.DateLayout) > 64 {
		return errors.New("a layout is at most 64 characters")
	}
	return nil
}

// Record is one record as read, field → text. A field that is there but
// empty clears the booking's (only a hand can send one).
type Record map[string]string

// MaxRecords is the most records one import reads.
const MaxRecords = 20000

// ParseCSV reads records from a CSV with a header row.
func ParseCSV(r io.Reader, delim rune, m Mapping) ([]Record, error) {
	cr := csv.NewReader(r)
	cr.Comma = delim
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("no header row: %w", err)
	}
	idx := map[string]int{}
	for i, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
		idx[strings.ToLower(h)] = i
	}
	var out []Record
	for {
		row, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(out) >= MaxRecords {
			return nil, fmt.Errorf("more than %d records", MaxRecords)
		}
		rec := m.record(func(col string) string {
			i, ok := idx[strings.ToLower(col)]
			if !ok || i >= len(row) || !utf8.ValidString(row[i]) {
				return ""
			}
			return strings.TrimSpace(row[i])
		})
		if len(rec) > 0 {
			out = append(out, rec)
		}
	}
	return out, nil
}

// ParseJSON reads records from the array at itemsPath of a JSON document.
func ParseJSON(doc []byte, itemsPath string, m Mapping) ([]Record, error) {
	var v interface{}
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("not JSON: %w", err)
	}
	items, ok := lookup(v, itemsPath)
	if !ok {
		return nil, fmt.Errorf("no %q in the document", itemsPath)
	}
	list, ok := items.([]interface{})
	if !ok {
		return nil, fmt.Errorf("%q is not a list", itemsPath)
	}
	if len(list) > MaxRecords {
		return nil, fmt.Errorf("more than %d records", MaxRecords)
	}
	var out []Record
	for _, it := range list {
		rec := m.record(func(col string) string {
			x, ok := lookup(it, col)
			if !ok {
				return ""
			}
			return strings.TrimSpace(scalar(x))
		})
		if len(rec) > 0 {
			out = append(out, rec)
		}
	}
	return out, nil
}

func lookup(v interface{}, path string) (interface{}, bool) {
	if path == "" {
		return v, true
	}
	cur := v
	for _, p := range strings.Split(path, ".") {
		obj, ok := cur.(map[string]interface{})
		if !ok {
			return nil, false
		}
		if cur, ok = obj[p]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func scalar(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// RecordOf reads a record sent by hand or by a program that uses the
// fields' own names, as a JSON object: null clears a field.
func RecordOf(obj map[string]interface{}) (Record, error) {
	rec := Record{}
	for k, v := range obj {
		if !known(k) {
			return nil, invalid("unknown field %q (%s)", k, strings.Join(Fields, ", "))
		}
		switch x := v.(type) {
		case map[string]interface{}, []interface{}:
			return nil, invalid("%s is a single value", k)
		case float64:
			rec[k] = strconv.FormatFloat(x, 'f', -1, 64)
		default:
			rec[k] = strings.TrimSpace(scalar(v))
		}
	}
	return rec, nil
}

// Change is what a record says of its booking.
type Change struct {
	Booking Booking
	// Set are the booking's fields the record carried: the others stay as
	// they were.
	Set map[string]bool
}

// Change reads the record, its local times in loc.
func (r Record) Change(f *Format, loc *time.Location) (*Change, error) {
	c := &Change{Set: map[string]bool{}}
	c.Booking.ExternalID = strings.TrimSpace(r[FExternalID])
	if c.Booking.ExternalID == "" || len(c.Booking.ExternalID) > 200 {
		return nil, fmt.Errorf("no %s: map it to the column that names a booking (several joined by +), at most 200 characters", FExternalID)
	}
	for _, read := range []func(*Change, *Format, *time.Location) error{r.texts, r.times} {
		if err := read(c, f, loc); err != nil {
			return nil, fmt.Errorf("%s: %v", c.Booking.ExternalID, err)
		}
	}
	return c, nil
}

// texts reads the title, resource, customer, people and status.
func (r Record) texts(c *Change, f *Format, _ *time.Location) error {
	b := &c.Booking
	for _, t := range []struct {
		f    string
		max  int
		dest *string
	}{{FTitle, 200, &b.Title}, {FResource, MaxCode, &b.Resource}, {FCustomer, 120, &b.Customer}, {FStatus, 64, &b.Status}} {
		if v, ok := r[t.f]; ok {
			if len(v) > t.max {
				return fmt.Errorf("%s longer than %d", t.f, t.max)
			}
			*t.dest = v
			c.Set[t.f] = true
		}
	}
	b.Resource = code(b.Resource)
	if v, ok := r[FPeople]; ok {
		c.Set[FPeople] = true
		if v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > MaxPeople {
				return fmt.Errorf("people %q", v)
			}
			b.People = &n
		}
	}
	if c.Set[FStatus] {
		b.Cancelled = oneOf(b.Status, f.CancelValues, cancelled)
		c.Set[FCancelled] = true
	}
	if v, ok := r[FCancelled]; ok {
		b.Cancelled = !oneOf(v, nil, []string{"", "0", "false", "no", "n", "f"})
		c.Set[FCancelled] = true
	}
	return nil
}

// times reads the planned, estimated and actual times of the sides the
// record carries.
func (r Record) times(c *Change, f *Format, loc *time.Location) error {
	var date *time.Time
	if s := r[FDate]; s != "" {
		t, err := erp.ParseTime(s, f.DateLayout, loc)
		if err != nil {
			return fmt.Errorf("date: %v", err)
		}
		t = t.In(loc)
		date = &t
	}
	fields, err := r.sides(f)
	if err != nil {
		return err
	}
	b := &c.Booking
	for _, side := range []struct {
		planned, estimated, actual string // the booking's fields
		plan, est, act             **time.Time
		// after: a time of the day of the end not after the start is the
		// next day's.
		after **time.Time
	}{
		{FStart, FEstimatedStart, FActualStart, &b.Start, &b.EstimatedStart, &b.ActualStart, nil},
		{FEnd, FEstimatedEnd, FActualEnd, &b.End, &b.EstimatedEnd, &b.ActualEnd, &b.Start},
	} {
		for _, t := range []struct {
			field string
			dest  **time.Time
		}{{side.planned, side.plan}, {side.estimated, side.est}, {side.actual, side.act}} {
			v, ok := r[fields[t.field]]
			if !ok {
				continue
			}
			c.Set[t.field] = true
			if v == "" {
				continue
			}
			near, after := *side.plan, (*time.Time)(nil)
			if near == nil && side.after != nil {
				after = *side.after
			}
			at, err := f.readTime(v, date, near, after, loc)
			if err != nil {
				return fmt.Errorf("%s: %v", fields[t.field], err)
			}
			*t.dest = &at
		}
	}
	return nil
}

// sides says which of the record's fields fills each of the booking's times:
// its own, or time, estimated and actual on the side the event names.
func (r Record) sides(f *Format) (map[string]string, error) {
	m := map[string]string{FStart: FStart, FEstimatedStart: FEstimatedStart, FActualStart: FActualStart,
		FEnd: FEnd, FEstimatedEnd: FEstimatedEnd, FActualEnd: FActualEnd}
	ev, has := r[FEvent]
	switch {
	case has && oneOf(ev, f.StartValues, startWords):
		m[FStart], m[FEstimatedStart], m[FActualStart] = FTime, FEstimated, FActual
	case has && oneOf(ev, f.EndValues, endWords):
		m[FEnd], m[FEstimatedEnd], m[FActualEnd] = FTime, FEstimated, FActual
	case has && ev != "":
		return nil, fmt.Errorf("event %q is neither a start nor an end", ev)
	default:
		for _, k := range []string{FTime, FEstimated, FActual} {
			if r[k] != "" {
				return nil, fmt.Errorf("%s without an event: map event to the column that says start or end", k)
			}
		}
	}
	return m, nil
}

// clockOnly reads "15:04" or "1504".
func clockOnly(s string) (int, int, bool) {
	s = strings.TrimSpace(s)
	for _, l := range []string{"15:04", "1504", "15.04", "15:04:05"} {
		if t, err := time.Parse(l, s); err == nil {
			return t.Hour(), t.Minute(), true
		}
	}
	return 0, 0, false
}

// epoch reads a Unix time, in seconds (10 digits) or milliseconds (13).
func epoch(s string) (time.Time, bool) {
	if len(s) != 10 && len(s) != 13 {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return time.Time{}, false
	}
	if len(s) == 10 {
		n *= 1000
	}
	return time.UnixMilli(n).UTC(), true
}

// readTime reads a time: a full date and time, a Unix time, or a time of
// the day on the record's date. A time of the day belongs to the day that
// brings it within 12 hours of near, when given (an estimate of 00:20 for a
// start planned at 23:50 is the next day's), else to the day after when it
// is not after after (a booking from 22:00 to 02:00).
func (f *Format) readTime(s string, date, near, after *time.Time, loc *time.Location) (time.Time, error) {
	if t, ok := epoch(s); ok && f.TimeLayout == "" {
		return t, nil
	}
	h, m, ok := clockOnly(s)
	if !ok {
		return erp.ParseTime(s, f.TimeLayout, loc)
	}
	if date == nil {
		return time.Time{}, fmt.Errorf("time %q without a date", s)
	}
	on := func(days int) time.Time {
		return time.Date(date.Year(), date.Month(), date.Day()+days, h, m, 0, 0, loc)
	}
	t := on(0)
	switch {
	case near != nil && t.Before(near.Add(-12*time.Hour)):
		t = on(1)
	case near != nil && t.After(near.Add(12*time.Hour)):
		t = on(-1)
	case after != nil && !t.After(*after):
		t = on(1)
	}
	return t, nil
}

// Merge copies into b what the record carried.
func (c *Change) Merge(b *Booking) {
	in := &c.Booking
	b.ExternalID = in.ExternalID
	for _, t := range []struct {
		f        string
		dst, src *string
	}{{FTitle, &b.Title, &in.Title}, {FResource, &b.Resource, &in.Resource}, {FCustomer, &b.Customer, &in.Customer}, {FStatus, &b.Status, &in.Status}} {
		if c.Set[t.f] {
			*t.dst = *t.src
		}
	}
	for _, t := range []struct {
		f        string
		dst, src **time.Time
	}{{FStart, &b.Start, &in.Start}, {FEnd, &b.End, &in.End}, {FEstimatedStart, &b.EstimatedStart, &in.EstimatedStart},
		{FEstimatedEnd, &b.EstimatedEnd, &in.EstimatedEnd}, {FActualStart, &b.ActualStart, &in.ActualStart}, {FActualEnd, &b.ActualEnd, &in.ActualEnd}} {
		if c.Set[t.f] {
			*t.dst = *t.src
		}
	}
	if c.Set[FPeople] {
		b.People = in.People
	}
	if c.Set[FCancelled] {
		b.Cancelled = in.Cancelled
	}
}

// validate checks the times make a booking.
func (b *Booking) validate() error {
	if first(b.ActualStart, b.EstimatedStart, b.Start, b.ActualEnd, b.EstimatedEnd, b.End) == nil {
		return invalid("%s: a booking needs a start or an end", b.ExternalID)
	}
	if b.Start != nil && b.End != nil && !b.End.After(*b.Start) {
		return invalid("%s: it ends before it starts", b.ExternalID)
	}
	if b.ActualStart != nil && b.ActualEnd != nil && !b.ActualEnd.After(*b.ActualStart) {
		return invalid("%s: it ended before it started", b.ExternalID)
	}
	return nil
}

// same says whether two states of a booking are the same.
func same(a, b *Booking) bool {
	for _, t := range [][2]*time.Time{{a.Start, b.Start}, {a.End, b.End}, {a.EstimatedStart, b.EstimatedStart},
		{a.EstimatedEnd, b.EstimatedEnd}, {a.ActualStart, b.ActualStart}, {a.ActualEnd, b.ActualEnd}, {&a.From, &b.From}, {&a.To, &b.To}} {
		if (t[0] == nil) != (t[1] == nil) || t[0] != nil && !t[0].Equal(*t[1]) {
			return false
		}
	}
	if (a.People == nil) != (b.People == nil) || a.People != nil && *a.People != *b.People {
		return false
	}
	return a.Title == b.Title && a.Resource == b.Resource && a.Customer == b.Customer && a.Status == b.Status && a.Cancelled == b.Cancelled
}
