package airport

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

// The flight plan from the AODB: CSV files or JSON from a REST pull or
// push, read through a field mapping, one record per movement. Each record
// becomes a flight keyed by flight number, direction and scheduled (local)
// date, so importing the same plan again changes nothing and an update
// (a new estimate, a gate change, the actual time) changes only the fields
// it changes.

// Fields a record can fill.
const (
	FFlight     = "flight"
	FDirection  = "direction"
	FDate       = "date"
	FScheduled  = "scheduled"
	FEstimated  = "estimated"
	FActual     = "actual"
	FSTA        = "sta"
	FSTD        = "std"
	FETA        = "eta"
	FETD        = "etd"
	FATA        = "ata"
	FATD        = "atd"
	FGate       = "gate"
	FStand      = "stand"
	FAircraft   = "aircraft_type"
	FAirline    = "airline"
	FPassengers = "passengers"
	FStatus     = "status"
)

// Fields lists them, as a CSV export would order its columns.
var Fields = []string{FFlight, FDirection, FDate, FScheduled, FEstimated, FActual, FSTA, FSTD, FETA, FETD, FATA, FATD,
	FGate, FStand, FAircraft, FAirline, FPassengers, FStatus}

// Mapping names, for each field, the AODB's column (CSV header) or key (a
// dotted path into a JSON item). A field left out maps to its own name.
type Mapping map[string]string

// Validate checks the mapping names known fields.
func (m Mapping) Validate() error {
	known := map[string]bool{}
	for _, f := range Fields {
		known[f] = true
	}
	for k, v := range m {
		if !known[k] {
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

// Format says how a connector reads times and directions.
type Format struct {
	// TimeLayout is a Go layout for the times ("" tries the usual ones);
	// a time of the day alone ("15:04") is taken on the record's date.
	TimeLayout string `json:"time_layout"`
	// DateLayout reads the date column ("" tries the usual ones).
	DateLayout string `json:"date_layout"`
	// Arrival and Departure are the direction column's values (default
	// A/ARR/ARRIVAL/ARRIVO and D/DEP/DEPARTURE/PARTENZA).
	Arrival   []string `json:"arrival"`
	Departure []string `json:"departure"`
}

// Record is one movement as read, field → text.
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
		rec := Record{}
		for _, f := range Fields {
			if i, ok := idx[strings.ToLower(m.col(f))]; ok && i < len(row) {
				if v := strings.TrimSpace(row[i]); v != "" && utf8.ValidString(v) {
					rec[f] = v
				}
			}
		}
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
		rec := Record{}
		for _, f := range Fields {
			if x, ok := lookup(it, m.col(f)); ok {
				if s := strings.TrimSpace(scalar(x)); s != "" {
					rec[f] = s
				}
			}
		}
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

func (f *Format) direction(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	arr, dep := f.Arrival, f.Departure
	if len(arr) == 0 {
		arr = []string{"A", "ARR", "ARRIVAL", "ARRIVO", "ARRIVI"}
	}
	if len(dep) == 0 {
		dep = []string{"D", "DEP", "DEPARTURE", "PARTENZA", "PARTENZE"}
	}
	for _, a := range arr {
		if strings.EqualFold(s, a) {
			return Arrival, true
		}
	}
	for _, d := range dep {
		if strings.EqualFold(s, d) {
			return Departure, true
		}
	}
	return "", false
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

// readTime reads a time: a full date and time, or a time of the day on the
// record's date (when it is earlier than ref by more than 12 hours it is
// the next day: an ETA of 00:20 for a flight scheduled at 23:50).
func (f *Format) readTime(s string, date *time.Time, ref *time.Time, loc *time.Location) (time.Time, error) {
	if h, m, ok := clockOnly(s); ok {
		if date == nil {
			return time.Time{}, fmt.Errorf("time %q without a date", s)
		}
		t := time.Date(date.Year(), date.Month(), date.Day(), h, m, 0, 0, loc)
		if ref != nil {
			if t.Before(ref.Add(-12 * time.Hour)) {
				t = time.Date(date.Year(), date.Month(), date.Day()+1, h, m, 0, 0, loc)
			} else if t.After(ref.Add(12 * time.Hour)) {
				t = time.Date(date.Year(), date.Month(), date.Day()-1, h, m, 0, 0, loc)
			}
		}
		return t, nil
	}
	return erp.ParseTime(s, f.TimeLayout, loc)
}

// FlightInput is a record read into a flight, ready to be stored.
type FlightInput struct {
	Flight
	// Set says which of the optional fields the record carried: a field it
	// did not carry is left as stored.
	Set map[string]bool
}

// ToFlight reads a record in the airport's zone.
func (r Record) ToFlight(f *Format, loc *time.Location) (*FlightInput, error) {
	in := &FlightInput{Set: map[string]bool{}}
	in.Flight.Flight = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(r[FFlight]), " ", ""))
	if in.Flight.Flight == "" || len(in.Flight.Flight) > 16 {
		return nil, fmt.Errorf("no flight number")
	}
	d, err := r.direction(f)
	if err != nil {
		return nil, fmt.Errorf("flight %s: %v", in.Flight.Flight, err)
	}
	in.Direction = d
	if err := r.times(in, f, loc); err != nil {
		return nil, fmt.Errorf("flight %s: %v", in.Flight.Flight, err)
	}
	if err := r.texts(in); err != nil {
		return nil, fmt.Errorf("flight %s: %v", in.Flight.Flight, err)
	}
	return in, nil
}

// direction is the record's direction: its column, or the scheduled column
// it fills (sta: an arrival, std: a departure).
func (r Record) direction(f *Format) (string, error) {
	dir := r[FDirection]
	if dir == "" {
		switch {
		case r[FSTA] != "" && r[FSTD] == "":
			dir = Arrival
		case r[FSTD] != "" && r[FSTA] == "":
			dir = Departure
		}
	}
	d, ok := f.direction(dir)
	if !ok {
		return "", fmt.Errorf("direction %q is neither an arrival nor a departure", dir)
	}
	return d, nil
}

// times reads the date and the scheduled, estimated and actual times.
func (r Record) times(in *FlightInput, f *Format, loc *time.Location) error {
	var date *time.Time
	if s := r[FDate]; s != "" {
		t, err := erp.ParseTime(s, f.DateLayout, loc)
		if err != nil {
			return fmt.Errorf("date: %v", err)
		}
		date = &t
	}
	schedKey, estKey, actKey := FSTA, FETA, FATA
	if in.Direction == Departure {
		schedKey, estKey, actKey = FSTD, FETD, FATD
	}
	pick := func(generic, specific string) string {
		if v := r[specific]; v != "" {
			return v
		}
		return r[generic]
	}
	sched := pick(FScheduled, schedKey)
	if sched == "" {
		return fmt.Errorf("no scheduled time")
	}
	st, err := f.readTime(sched, date, nil, loc)
	if err != nil {
		return fmt.Errorf("scheduled: %v", err)
	}
	in.Scheduled = st
	if date == nil {
		local := st.In(loc)
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
		date = &day
	}
	in.SchedDate = date.Format("2006-01-02")
	for _, opt := range []struct {
		key  string
		dest **time.Time
		name string
	}{{pick(FEstimated, estKey), &in.Estimated, "estimated"}, {pick(FActual, actKey), &in.Actual, "actual"}} {
		if opt.key == "" {
			continue
		}
		t, err := f.readTime(opt.key, date, &st, loc)
		if err != nil {
			return fmt.Errorf("%s: %v", opt.name, err)
		}
		*opt.dest = &t
		in.Set[opt.name] = true
	}
	return nil
}

// texts reads the gate, stand, aircraft, airline, status and passengers.
func (r Record) texts(in *FlightInput) error {
	for _, t := range []struct {
		f    string
		max  int
		dest *string
	}{{FGate, 32, &in.Gate}, {FStand, 32, &in.Stand}, {FAircraft, 16, &in.AircraftType}, {FAirline, 16, &in.Airline}, {FStatus, 32, &in.Status}} {
		if v, ok := r[t.f]; ok {
			if len(v) > t.max {
				return fmt.Errorf("%s longer than %d", t.f, t.max)
			}
			*t.dest = v
			in.Set[t.f] = true
		}
	}
	in.Gate = strings.ToUpper(in.Gate)
	if in.Airline == "" {
		in.Airline = airlineOf(in.Flight.Flight)
		in.Set[FAirline] = in.Airline != ""
	}
	if v := r[FPassengers]; v != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 0 || n > 2000 {
			return fmt.Errorf("passengers %q", v)
		}
		in.Passengers = &n
		in.Set[FPassengers] = true
	}
	return nil
}

// airlineOf is the airline designator a flight number starts with (two
// characters, IATA, or three letters, ICAO).
func airlineOf(flight string) string {
	letter := func(c byte) bool { return c >= 'A' && c <= 'Z' }
	switch {
	case len(flight) >= 4 && letter(flight[0]) && letter(flight[1]) && letter(flight[2]):
		return flight[:3]
	case len(flight) >= 3:
		return flight[:2]
	}
	return ""
}
