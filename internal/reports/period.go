// Package reports builds the documents an organization schedules: templates
// of sections (tables, charts, KPI tiles, alarm summaries, text) rendered as
// PDF and Excel over a period, optionally split into time bands (the Italian
// F1/F2/F3 tariff bands, or any calendar the organization defines), filed in
// an archive and delivered by email.
//
// Everything that is arithmetic — periods, bands, cron schedules, the
// aggregates — is pure and tested on its own; the database and the SMTP relay
// are reached only from data.go, store.go, worker.go and mail.go.
package reports

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // every zone works in a container without /usr/share/zoneinfo
)

// Period kinds.
const (
	PeriodDay    = "day"
	PeriodWeek   = "week"
	PeriodMonth  = "month"
	PeriodCustom = "custom"
)

// PeriodSpec says which stretch of time a report covers.
//
// For day, week and month the period is a whole calendar unit in the
// report's time zone, Offset units away from the one containing "now": -1 is
// the day (week, month) that has just ended, which is what a scheduled report
// almost always wants; 0 is the current one up to its end. Weeks start on
// Monday (ISO 8601).
//
// Custom takes From and To: RFC 3339 timestamps, or plain dates
// (YYYY-MM-DD) read as local midnight in the report's zone. To is exclusive.
type PeriodSpec struct {
	Kind   string `json:"kind"`
	Offset int    `json:"offset"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
}

// MaxPeriod bounds a custom period: a report reads every tag over it.
const MaxPeriod = 400 * 24 * time.Hour

// Validate checks the spec without resolving it.
func (p PeriodSpec) Validate() error {
	switch p.Kind {
	case PeriodDay, PeriodWeek, PeriodMonth:
		if p.Offset < -400 || p.Offset > 0 {
			return fmt.Errorf("period offset must be between -400 and 0")
		}
		return nil
	case PeriodCustom:
		_, _, err := p.Resolve(time.Now(), time.UTC)
		return err
	case "":
		return fmt.Errorf("period kind is required (day, week, month, custom)")
	}
	return fmt.Errorf("unknown period kind %q (day, week, month, custom)", p.Kind)
}

// Resolve gives the half-open range [from, to) of the period as of now in
// loc.
//
// Built from the calendar fields with time.Date and never by adding hours: a
// day is 23 or 25 hours long twice a year, and a month is not thirty days.
// time.Date normalizes overflowing fields (day 0, month 13), which is what
// makes "the month before January" and "the day after the 31st" correct.
func (p PeriodSpec) Resolve(now time.Time, loc *time.Location) (time.Time, time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	n := now.In(loc)
	y, m, d := n.Date()
	switch p.Kind {
	case PeriodDay:
		from := time.Date(y, m, d+p.Offset, 0, 0, 0, 0, loc)
		to := time.Date(y, m, d+p.Offset+1, 0, 0, 0, 0, loc)
		return from, to, nil
	case PeriodWeek:
		wd := int(n.Weekday()+6) % 7 // Monday = 0
		start := d - wd + 7*p.Offset
		return time.Date(y, m, start, 0, 0, 0, 0, loc), time.Date(y, m, start+7, 0, 0, 0, 0, loc), nil
	case PeriodMonth:
		return time.Date(y, m+time.Month(p.Offset), 1, 0, 0, 0, 0, loc),
			time.Date(y, m+time.Month(p.Offset)+1, 1, 0, 0, 0, 0, loc), nil
	case PeriodCustom:
		from, err := parseInstant(p.From, loc)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("period from: %w", err)
		}
		to, err := parseInstant(p.To, loc)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("period to: %w", err)
		}
		if !from.Before(to) {
			return time.Time{}, time.Time{}, fmt.Errorf("period from must be before to")
		}
		if to.Sub(from) > MaxPeriod {
			return time.Time{}, time.Time{}, fmt.Errorf("a custom period cannot exceed 400 days")
		}
		return from, to, nil
	}
	return time.Time{}, time.Time{}, fmt.Errorf("unknown period kind %q", p.Kind)
}

func parseInstant(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("missing")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(loc), nil
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04", s, loc); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%q is neither RFC 3339 nor YYYY-MM-DD", s)
}

// LoadZone resolves an IANA zone name; empty is UTC.
func LoadZone(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone %q", name)
	}
	return loc, nil
}

// PeriodLabel is the human heading of a period: "07/12/2026", "settimana
// 30/11/2026 – 06/12/2026", "dicembre 2026".
func PeriodLabel(kind string, from, to time.Time, lang string) string {
	last := to.Add(-time.Nanosecond)
	switch kind {
	case PeriodDay:
		return from.Format("02/01/2006")
	case PeriodMonth:
		return monthName(from.Month(), lang) + " " + from.Format("2006")
	case PeriodWeek:
		w := "Settimana"
		if lang == "en" {
			w = "Week"
		}
		return fmt.Sprintf("%s %s – %s", w, from.Format("02/01/2006"), last.Format("02/01/2006"))
	}
	if from.Hour() == 0 && from.Minute() == 0 && to.Hour() == 0 && to.Minute() == 0 {
		return from.Format("02/01/2006") + " – " + last.Format("02/01/2006")
	}
	return from.Format("02/01/2006 15:04") + " – " + to.Format("02/01/2006 15:04")
}

var monthsIt = []string{"gennaio", "febbraio", "marzo", "aprile", "maggio", "giugno", "luglio", "agosto", "settembre", "ottobre", "novembre", "dicembre"}

func monthName(m time.Month, lang string) string {
	if lang == "en" {
		return m.String()
	}
	return monthsIt[m-1]
}
