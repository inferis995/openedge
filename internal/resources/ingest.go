package resources

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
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
// event is mapped. Joined by "+", several columns name a booking when no
// single one does (external_id), or make a time (a day's and an hour's).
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
		if v == "" && strings.Contains(m.col(f), "+") {
			switch {
			case f == FExternalID:
				v = joined(strings.Split(m.col(f), "+"), "|", get)
			case timed[f]:
				v = joined(strings.Split(m.col(f), "+"), " ", get)
			}
		}
		if v != "" {
			rec[f] = v
		}
	}
	return rec
}

// timed are the fields that are a time.
var timed = map[string]bool{FStart: true, FEnd: true, FEstimatedStart: true, FEstimatedEnd: true, FActualStart: true, FActualEnd: true,
	FTime: true, FEstimated: true, FActual: true}

// joined is the columns' values together, "" unless every one has one.
func joined(cols []string, sep string, get func(string) string) string {
	parts := make([]string, 0, len(cols))
	for _, c := range cols {
		v := get(strings.TrimSpace(c))
		if v == "" {
			return ""
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, sep)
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
	startWords = []string{"IN", "START", "ARRIVAL", "CHECKIN", "CHECK-IN", "INGRESSO", "ENTRATA", "ARRIVO", "ARRIVI", "INIZIO"}
	endWords   = []string{"OUT", "END", "DEPARTURE", "CHECKOUT", "CHECK-OUT", "USCITA", "PARTENZA", "PARTENZE", "FINE"}
	cancelled  = []string{"CANCELLED", "CANCELED", "DELETED", "ANNULLATO", "ANNULLATA", "CANCELLATO", "CANCELLATA", "DISDETTA", "DISDETTO"}

	yesWords = []string{"1", "true", "yes", "y", "t", "x", "vero", "si", "sì", "s"}
	noWords  = []string{"", "0", "false", "no", "n", "f", "falso"}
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

// MaxRecords is the most records one import reads, MaxBytes the longest
// document.
const (
	MaxRecords = 20000
	MaxBytes   = 20 << 20
)

// readAll reads a document whole: one that is too long is refused, not cut.
func readAll(r io.Reader) ([]byte, error) {
	doc, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err == nil && len(doc) > MaxBytes {
		err = fmt.Errorf("more than %d MB", MaxBytes>>20)
	}
	return doc, err
}

// Sheet is what was read of a document: its records, the line each begins on
// (in a CSV) and the lines that cannot be read, each with its number.
type Sheet struct {
	Records []Record
	Lines   []int
	Bad     []error
}

// place is where to look for a record.
func (s *Sheet) place(i int) string {
	if i < len(s.Lines) {
		return fmt.Sprintf("line %d", s.Lines[i])
	}
	return fmt.Sprintf("record %d", i+1)
}

// ParseCSV reads records from a CSV with a header row. A file without the
// column that names the bookings is refused: it is another file, or its
// delimiter is another.
func ParseCSV(r io.Reader, delim rune, m Mapping) (*Sheet, error) {
	doc, err := readAll(r)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(doc) {
		return nil, errors.New("the file is not in UTF-8: save it as \"CSV UTF-8\"")
	}
	cr := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(doc, []byte("\ufeff"))))
	cr.Comma = delim
	cr.FieldsPerRecord = -1
	// Between tabs, a cell that starts with one is an empty cell.
	cr.TrimLeadingSpace = delim != '\t'
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("no header row: %w", err)
	}
	idx := map[string]int{}
	for i, h := range header {
		idx[strings.ToLower(strings.TrimSpace(h))] = i
	}
	if id := m.record(func(col string) string {
		if _, ok := idx[strings.ToLower(col)]; ok {
			return col
		}
		return ""
	}); id[FExternalID] == "" {
		return nil, fmt.Errorf("no column %q (%s): the columns are %s. Check the mapping and the delimiter", m.col(FExternalID), FExternalID, quoted(header))
	}
	out := &Sheet{}
	for {
		row, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if len(out.Records)+len(out.Bad) >= MaxRecords {
			return nil, fmt.Errorf("more than %d records", MaxRecords)
		}
		var pe *csv.ParseError
		if errors.As(err, &pe) {
			out.Bad = append(out.Bad, fmt.Errorf("line %d: %w", pe.StartLine, pe.Err))
			continue
		}
		if err != nil {
			return nil, err
		}
		rec := m.record(func(col string) string {
			i, ok := idx[strings.ToLower(col)]
			if !ok || i >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[i])
		})
		if len(rec) > 0 {
			line, _ := cr.FieldPos(0)
			out.Records, out.Lines = append(out.Records, rec), append(out.Lines, line)
		}
	}
}

// quoted is a list of names for a message, the first ones when they are many.
func quoted(names []string) string {
	const most = 20
	out := make([]string, 0, most+1)
	for i, n := range names {
		if i == most {
			out = append(out, "…")
			break
		}
		out = append(out, strconv.Quote(truncate(strings.TrimSpace(n), 60)))
	}
	return strings.Join(out, ", ")
}

// ParseJSON reads records from the array at itemsPath of a JSON document. A
// list in which no item has anything of the mapping's is refused.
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
	if len(list) > 0 && len(out) == 0 {
		has := ""
		if first, ok := list[0].(map[string]interface{}); ok && len(first) > 0 {
			has = ": the first has " + quoted(slices.Sorted(maps.Keys(first)))
		}
		return nil, fmt.Errorf("none of the %d items has a key of the mapping%s", len(list), has)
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
		// A whole number is its digits, however long; 4.0 and 1e3 are whole
		// too.
		if n, err := x.Float64(); err == nil && strings.ContainsAny(x.String(), ".eE") {
			return strconv.FormatFloat(n, 'f', -1, 64)
		}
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
	// startsThatDay: the planned start is a day alone.
	startsThatDay bool
}

// Change reads the record, its local times in loc.
func (r Record) Change(f *Format, loc *time.Location) (*Change, error) {
	c := &Change{Set: map[string]bool{}}
	c.Booking.ExternalID = strings.TrimSpace(r[FExternalID])
	if c.Booking.ExternalID == "" || len(c.Booking.ExternalID) > 200 {
		return nil, fmt.Errorf("no %s: map it to the column that names a booking (several joined by +), at most 200 characters", FExternalID)
	}
	for k, v := range r {
		if strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("%s has a zero byte in it", k)
		}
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
	if b.Status != "" {
		b.Cancelled = oneOf(b.Status, f.CancelValues, cancelled)
		c.Set[FCancelled] = true
	}
	if v, ok := r[FCancelled]; ok {
		b.Cancelled = oneOf(v, nil, yesWords)
		if !b.Cancelled && !oneOf(v, nil, noWords) {
			return fmt.Errorf("cancelled is yes or no, not %q: a column with words of its own is a status", v)
		}
		c.Set[FCancelled] = true
	}
	return nil
}

// times reads the planned, estimated and actual times of the sides the
// record carries.
func (r Record) times(c *Change, f *Format, loc *time.Location) error {
	var date *time.Time
	if s := r[FDate]; s != "" {
		t, as, err := parseTime(s, []string{f.DateLayout}, loc)
		switch {
		case err != nil:
			return fmt.Errorf("date: %v", err)
		case as == aClock:
			return fmt.Errorf("date: %q is a time", s)
		case as != noTime:
			t = t.In(loc)
			date = &t
		}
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
		planDay := false // all that is planned is a day
		for _, t := range []struct {
			field string
			dest  **time.Time
		}{{side.planned, side.plan}, {side.estimated, side.est}, {side.actual, side.act}} {
			v, ok := r[fields[t.field]]
			if !ok {
				continue
			}
			if v == "" {
				c.Set[t.field] = true
				continue
			}
			on := around{date: date, plan: *side.plan, planDay: planDay, end: side.after != nil}
			if on.plan == nil && on.end {
				on.after = *side.after
			}
			at, day, err := f.readTime(v, &on, loc)
			if err != nil {
				return fmt.Errorf("%s: %v", fields[t.field], err)
			}
			if !at.IsZero() {
				c.Set[t.field] = true
				*t.dest = &at
				planDay = planDay || day && t.field == side.planned
			}
		}
		if planDay && side.after == nil {
			c.startsThatDay = true
		}
	}
	c.keepEnd()
	return nil
}

// keepEnd has a booking planned to start on a day, at no hour, end when it is
// planned to: arriving at an hour of that day is not being late, which would
// put off its end.
func (c *Change) keepEnd() {
	b := &c.Booking
	if c.startsThatDay && first(b.ActualStart, b.EstimatedStart) != nil && b.End != nil && first(b.ActualEnd, b.EstimatedEnd) == nil {
		b.EstimatedEnd = b.End
		c.Set[FEstimatedEnd] = true
	}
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

// What a cell that holds a time was read as.
type reading int

const (
	noTime reading = iota // the sender's way to write that there is none
	anInstant
	aDay   // a date alone
	aClock // a time of the day alone
)

// usualLayouts are the ones tried after a connector's own.
var usualLayouts = append([]string{"15:04", "1504", "15.04", "15:04:05", "3:04 PM", "3:04PM", "3:04:05 PM"}, erp.TimeLayouts...)

// varies says whether a layout writes the two times differently: that is
// what tells the parts it has.
func varies(layout string, b time.Time) bool {
	return time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC).Format(layout) != b.Format(layout)
}

func hasClock(l string) bool { return varies(l, time.Date(2001, 2, 3, 5, 5, 6, 0, time.UTC)) }
func hasDay(l string) bool   { return varies(l, time.Date(2001, 2, 4, 4, 5, 6, 0, time.UTC)) }

// hasYear compares two days of the same name.
func hasYear(l string) bool { return varies(l, time.Date(2007, 2, 3, 4, 5, 6, 0, time.UTC)) }

// parseTime reads a time with the first of the layouts, the feed's own and
// then the usual ones, it is written in. The times that stand for none
// (year 1 or 1900, the first day of 1970, a date of zeros) are read as such.
func parseTime(s string, own []string, loc *time.Location) (time.Time, reading, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "0000-00-00") {
		return time.Time{}, noTime, nil
	}
	for _, l := range append(slices.Clone(own), usualLayouts...) {
		if l == "" {
			continue
		}
		t, err := time.ParseInLocation(l, s, loc)
		if err != nil {
			t, err = time.ParseInLocation(l, strings.ToUpper(s), loc) // am, pm
		}
		switch {
		case err != nil:
		case !hasDay(l):
			return t, aClock, nil
		case !hasYear(l):
			return t, noTime, fmt.Errorf("%q has no year", s)
		case none(t):
			return time.Time{}, noTime, nil
		case !hasClock(l):
			return t, aDay, nil
		default:
			return t, anInstant, nil
		}
	}
	t, ok := epoch(s)
	if !ok {
		var err error
		if t, err = erp.ParseTime(s, "", loc); err != nil {
			return t, noTime, err
		}
	}
	if none(t) {
		return time.Time{}, noTime, nil
	}
	return t, anInstant, nil
}

func none(t time.Time) bool {
	return t.Year() <= 1900 || t.Unix() > -86400 && t.Unix() < 86400
}

// around is what a time of the day, or a day alone, is read by: the
// record's date, the planned time it belongs to (planDay: planned as a day
// alone), the start it comes after, and whether it is an end.
type around struct {
	date, plan, after *time.Time
	planDay, end      bool
}

// day is the one a time of the day is read on: the planned time's, else the
// record's date.
func (on *around) day(loc *time.Location) *time.Time {
	switch {
	case on.plan == nil:
		return on.date
	case !on.planDay:
		d := on.plan.In(loc)
		return &d
	}
	// A day alone is the midnight it begins or, for an end, ends with: its
	// noon is surely in it.
	half := 12 * time.Hour
	if on.end {
		half = -half
	}
	d := on.plan.Add(half).In(loc)
	return &d
}

// readTime reads a time (the zero one: the cell says there is none): a full
// date and time, a Unix time, a day alone, or a time of the day on the
// record's date. A day alone (day says so) is its midnight, for an end the
// midnight after (to the 12th is the 12th included). A time of the day beside
// a planned one belongs to the day that brings it within 12 hours of it (an
// estimate of 00:20 for a start planned at 23:50 is the next day's), or to the
// day planned when that is all there is; without one, to the record's date or
// to the day after when it is not after after (a booking from 22:00 to 02:00).
func (f *Format) readTime(s string, on *around, loc *time.Location) (at time.Time, day bool, _ error) {
	own := []string{f.TimeLayout}
	if f.DateLayout != "" {
		own = append(own, f.DateLayout, f.DateLayout+" 15:04", f.DateLayout+" 15:04:05")
	}
	t, as, err := parseTime(s, own, loc)
	if err != nil {
		return time.Time{}, false, err
	}
	t = t.Truncate(time.Microsecond) // as they are stored
	base := on.day(loc)
	switch {
	case as == aDay && on.end:
		return time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc), true, nil
	case as != aClock:
		return t, as == aDay, nil
	case base == nil:
		return time.Time{}, false, fmt.Errorf("time %q without a date", s)
	}
	clock := func(days int) time.Time {
		return time.Date(base.Year(), base.Month(), base.Day()+days, t.Hour(), t.Minute(), t.Second(), 0, loc)
	}
	at = clock(0)
	switch {
	case on.planDay:
	case on.plan != nil && at.Before(on.plan.Add(-12*time.Hour)):
		at = clock(1)
	case on.plan != nil && at.After(on.plan.Add(12*time.Hour)):
		at = clock(-1)
	case on.after != nil && !at.After(*on.after):
		at = clock(1)
	}
	return at, false, nil
}

// Merge copies into b what the record carried. A side planned at another
// time leaves its estimated and actual times behind, unless the record has
// new ones: they were of the time it had.
func (c *Change) Merge(b *Booking) {
	in := &c.Booking
	for _, side := range []struct {
		planned, estimated, actual string
		was, now                   *time.Time
		est, act                   **time.Time
	}{{FStart, FEstimatedStart, FActualStart, b.Start, in.Start, &b.EstimatedStart, &b.ActualStart},
		{FEnd, FEstimatedEnd, FActualEnd, b.End, in.End, &b.EstimatedEnd, &b.ActualEnd}} {
		if !c.Set[side.planned] || side.was == nil || side.now == nil || side.was.Equal(*side.now) {
			continue
		}
		if !c.Set[side.estimated] {
			*side.est = nil
		}
		if !c.Set[side.actual] {
			*side.act = nil
		}
	}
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

// How far a booking's times may be: from now, and the estimated and actual
// ones from the planned one. Beyond, a time was misread or stands for none.
const (
	maxAway  = 5 * 365 * 24 * time.Hour
	maxDrift = 60 * 24 * time.Hour
)

// validate checks the times make a booking.
func (b *Booking) validate() error {
	if first(b.ActualStart, b.EstimatedStart, b.Start, b.ActualEnd, b.EstimatedEnd, b.End) == nil {
		return invalid("%s: a booking needs a start or an end", b.ExternalID)
	}
	for _, side := range [][3]*time.Time{{b.Start, b.EstimatedStart, b.ActualStart}, {b.End, b.EstimatedEnd, b.ActualEnd}} {
		for _, t := range side {
			switch {
			case t == nil:
			case time.Since(*t).Abs() > maxAway:
				return invalid("%s: the time %s is more than five years away", b.ExternalID, t.Format(time.RFC3339))
			case side[0] != nil && t.Sub(*side[0]).Abs() > maxDrift:
				return invalid("%s: %s is more than 60 days from the time planned, %s", b.ExternalID, t.Format(time.RFC3339), side[0].Format(time.RFC3339))
			}
		}
	}
	if b.Start != nil && b.End != nil && !b.End.After(*b.Start) {
		return invalid("%s: it ends before it starts", b.ExternalID)
	}
	if b.ActualStart != nil && b.ActualEnd != nil && !b.ActualEnd.After(*b.ActualStart) {
		return invalid("%s: it ended before it started", b.ExternalID)
	}
	return nil
}

// sameTimes says whether two states of a booking have the same times.
func sameTimes(a, b *Booking) bool {
	for _, t := range [][2]*time.Time{{a.Start, b.Start}, {a.End, b.End}, {a.EstimatedStart, b.EstimatedStart},
		{a.EstimatedEnd, b.EstimatedEnd}, {a.ActualStart, b.ActualStart}, {a.ActualEnd, b.ActualEnd}} {
		if (t[0] == nil) != (t[1] == nil) || t[0] != nil && !t[0].Equal(*t[1]) {
			return false
		}
	}
	return true
}

// same says whether two states of a booking are the same.
func same(a, b *Booking) bool {
	if (a.People == nil) != (b.People == nil) || a.People != nil && *a.People != *b.People {
		return false
	}
	return sameTimes(a, b) && a.Title == b.Title && a.Resource == b.Resource && a.Customer == b.Customer && a.Status == b.Status && a.Cancelled == b.Cancelled
}
