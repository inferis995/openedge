package automation

import (
	"fmt"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Calendar entry kinds.
const (
	EntryDate   = "date"   // one day: Date YYYY-MM-DD
	EntryRange  = "range"  // Date … To, YYYY-MM-DD, both included
	EntryYearly = "yearly" // every year: Date MM-DD, optionally … To MM-DD (may wrap past 31 December)
	EntryEaster = "easter" // Easter Sunday plus Offset days (1 is Easter Monday, -2 Good Friday)
)

// CalendarEntry is one rule of a calendar: a day, a range of days, a day
// (or a span) every year, or a day counted from Easter.
type CalendarEntry struct {
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
	Date   string `json:"date,omitempty"`
	To     string `json:"to,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

// Calendar is a list of days of an organization (holidays, closures,
// special days) that several schedules' exceptions refer to.
type Calendar struct {
	ID          int             `json:"id"`
	OrgID       int             `json:"org_id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Entries     []CalendarEntry `json:"entries"`
	UsedBy      int             `json:"used_by"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// Calendars are an organization's calendars by id.
type Calendars map[int]*Calendar

// MaxCalendarEntries bounds a calendar.
const MaxCalendarEntries = 500

// Validate checks and tidies the entries.
func (c *Calendar) Validate() error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 120 {
		return validation("a calendar needs a name (at most 120 characters)")
	}
	if len(c.Entries) > MaxCalendarEntries {
		return validation("a calendar has at most %d entries", MaxCalendarEntries)
	}
	if c.Entries == nil {
		c.Entries = []CalendarEntry{}
	}
	for i := range c.Entries {
		if err := c.Entries[i].validate(); err != nil {
			return validation("entry %d: %v", i+1, err)
		}
	}
	return nil
}

func (e *CalendarEntry) validate() error {
	e.Kind = strings.ToLower(strings.TrimSpace(e.Kind))
	e.Name = strings.TrimSpace(e.Name)
	if len(e.Name) > 120 {
		return fmt.Errorf("the name is longer than 120 characters")
	}
	switch e.Kind {
	case EntryDate:
		e.To = ""
		_, err := ParseDate(e.Date)
		return err
	case EntryRange:
		from, err := ParseDate(e.Date)
		if err != nil {
			return err
		}
		to, err := ParseDate(e.To)
		if err != nil {
			return err
		}
		if to.Before(from) {
			return fmt.Errorf("the range ends before it starts")
		}
		if to.key()-from.key() > 2*10000 {
			return fmt.Errorf("a range spans at most two years")
		}
	case EntryYearly:
		if _, err := parseMonthDay(e.Date); err != nil {
			return err
		}
		if e.To != "" {
			if _, err := parseMonthDay(e.To); err != nil {
				return err
			}
		}
	case EntryEaster:
		if e.Offset < -100 || e.Offset > 100 {
			return fmt.Errorf("an Easter offset is within 100 days")
		}
		e.Date, e.To = "", ""
	default:
		return fmt.Errorf("unknown kind %q (date, range, yearly, easter)", e.Kind)
	}
	return nil
}

// Matches reports whether the calendar holds day d, and the name of the
// first entry that does.
func (c *Calendar) Matches(d Date) (bool, string) {
	for i := range c.Entries {
		if c.Entries[i].matches(d) {
			return true, c.Entries[i].Name
		}
	}
	return false, ""
}

func (e *CalendarEntry) matches(d Date) bool {
	switch e.Kind {
	case EntryDate:
		x, err := ParseDate(e.Date)
		return err == nil && x == d
	case EntryRange:
		from, err1 := ParseDate(e.Date)
		to, err2 := ParseDate(e.To)
		return err1 == nil && err2 == nil && !d.Before(from) && !d.After(to)
	case EntryYearly:
		a, err := parseMonthDay(e.Date)
		if err != nil {
			return false
		}
		b := a
		if e.To != "" {
			if b, err = parseMonthDay(e.To); err != nil {
				return false
			}
		}
		md := int(d.M)*100 + d.D
		if a <= b {
			return md >= a && md <= b
		}
		return md >= a || md <= b // wraps past 31 December
	case EntryEaster:
		m, day := reports.Easter(d.Y)
		return Date{d.Y, m, day}.AddDays(e.Offset) == d
	}
	return false
}

// Days lists the days of year y the calendar holds, with their names.
func (c *Calendar) Days(y int) []CalendarDay {
	out := []CalendarDay{}
	for d := (Date{y, time.January, 1}); d.Y == y; d = d.AddDays(1) {
		if ok, name := c.Matches(d); ok {
			out = append(out, CalendarDay{Date: d.String(), Name: name})
		}
	}
	return out
}

// CalendarDay is a day a calendar holds.
type CalendarDay struct {
	Date string `json:"date"`
	Name string `json:"name,omitempty"`
}

// Preset is a calendar OpenEdge ships, copied into an organization.
type Preset struct {
	Key     string          `json:"key"`
	Name    string          `json:"name"`
	Entries []CalendarEntry `json:"entries"`
}

// Presets are the calendars OpenEdge ships.
func Presets() []Preset {
	return []Preset{{
		Key:  "it-holidays",
		Name: "Festività nazionali italiane",
		Entries: []CalendarEntry{
			{Kind: EntryYearly, Date: "01-01", Name: "Capodanno"},
			{Kind: EntryYearly, Date: "01-06", Name: "Epifania"},
			{Kind: EntryEaster, Offset: 0, Name: "Pasqua"},
			{Kind: EntryEaster, Offset: 1, Name: "Lunedì dell'Angelo"},
			{Kind: EntryYearly, Date: "04-25", Name: "Festa della Liberazione"},
			{Kind: EntryYearly, Date: "05-01", Name: "Festa del Lavoro"},
			{Kind: EntryYearly, Date: "06-02", Name: "Festa della Repubblica"},
			{Kind: EntryYearly, Date: "08-15", Name: "Ferragosto"},
			{Kind: EntryYearly, Date: "11-01", Name: "Ognissanti"},
			{Kind: EntryYearly, Date: "12-08", Name: "Immacolata Concezione"},
			{Kind: EntryYearly, Date: "12-25", Name: "Natale"},
			{Kind: EntryYearly, Date: "12-26", Name: "Santo Stefano"},
		},
	}}
}

// PresetByKey is one preset.
func PresetByKey(key string) (Preset, bool) {
	for _, p := range Presets() {
		if p.Key == key {
			return p, true
		}
	}
	return Preset{}, false
}
