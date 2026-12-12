package tenantbilling

import (
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/automation"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// WithHolidays is a copy of a band calendar with the days of an automation
// calendar added to its holidays, for the years from…to: a tariff's F1/F2/F3
// calendar with the local patron saint, or the building's closures, as
// holidays (a holiday is F3 all day in the ARERA calendar).
func WithHolidays(cal *reports.Calendar, extra *automation.Calendar, from, to time.Time) *reports.Calendar {
	if cal == nil {
		return nil
	}
	out := *cal
	out.Rules = append([]reports.BandRule(nil), cal.Rules...)
	out.Bands = append([]reports.Band(nil), cal.Bands...)
	out.Holidays.Fixed = append([]string(nil), cal.Holidays.Fixed...)
	out.Holidays.Dates = append([]string(nil), cal.Holidays.Dates...)
	if extra == nil {
		return &out
	}
	for y := from.Year(); y <= to.Year(); y++ {
		for _, d := range extra.Days(y) {
			out.Holidays.Dates = append(out.Holidays.Dates, d.Date)
		}
	}
	return &out
}

// BandAt is the band of an instant: the calendar applied on the wall clock
// of loc (the site's zone), the instant's minute classified by its start.
func BandAt(cal *reports.Calendar, t time.Time, loc *time.Location) string {
	iv := cal.Split(t, t.Add(time.Minute), loc)
	if len(iv) == 0 {
		return ""
	}
	return iv[0].Band
}

// PeriodBounds is the period of days [from, to] (both included) as instants
// in loc: from midnight of the first day to midnight after the last, so a
// period with a change of the clocks has 23 or 25 hours on that day.
func PeriodBounds(from, to string, loc *time.Location) (time.Time, time.Time, error) {
	f, err1 := time.Parse("2006-01-02", from)
	t, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil || t.Before(f) {
		return time.Time{}, time.Time{}, invalid("the period is two days YYYY-MM-DD, the second not before the first")
	}
	return time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, loc), time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc), nil
}

// PeriodOf is the period of a billing cycle that contains day (YYYY-MM-DD):
// the month, the two months (January–February, March–April…) or the
// quarter, as two days both included.
func PeriodOf(cycle, day string) (string, string, error) {
	d, err := time.Parse("2006-01-02", day)
	if err != nil {
		return "", "", invalid("day is YYYY-MM-DD")
	}
	months := 1
	switch cycle {
	case CycleBimonthly:
		months = 2
	case CycleQuarterly:
		months = 3
	case CycleMonthly, CycleCustom, "":
	default:
		return "", "", invalid("unknown cycle %q", cycle)
	}
	m0 := (int(d.Month())-1)/months*months + 1
	start := time.Date(d.Year(), time.Month(m0), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, months, -1)
	return start.Format("2006-01-02"), end.Format("2006-01-02"), nil
}
