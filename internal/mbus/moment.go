package mbus

import (
	"fmt"
	"time"
)

// moment is a date, a time or both, as the meter's clock shows them (EN
// 13757-3, annex A, types F, G, I and J).
type moment struct {
	text   string
	wall   time.Time // the clock's reading, as if in UTC
	summer bool      // the clock is on summer time
}

// parseMoment reads a time point by its length: G is a date, J a time, F a
// date and time, I the same with the seconds. The second result is why it is
// not one.
//
//nolint:gocyclo // one case per type
func parseMoment(d []byte) (moment, string) {
	var second, minute, hour, day, month, year int
	var m moment
	century := 0
	switch len(d) {
	case 2:
		day, month, year = date(d)
	case 3:
		second, minute, hour = int(d[0]&0x3F), int(d[1]&0x3F), int(d[2]&0x1F)
		if second > 59 || minute > 59 || hour > 23 {
			return m, notADate
		}
		m.text = fmt.Sprintf("%02d:%02d:%02d", hour, minute, second)
		return m, ""
	case 4:
		if d[0]&0x80 != 0 {
			return m, "the meter marks its time as not valid"
		}
		minute, hour, century, m.summer = int(d[0]&0x3F), int(d[1]&0x1F), int(d[1]>>5&3), d[1]&0x80 != 0
		day, month, year = date(d[2:])
	case 6:
		if d[1]&0x80 != 0 {
			return m, "the meter marks its time as not valid"
		}
		second, minute, hour, m.summer = int(d[0]&0x3F), int(d[1]&0x3F), int(d[2]&0x1F), d[0]&0x40 != 0
		day, month, year = date(d[3:])
	default:
		return m, fmt.Sprintf("a time point of %d bytes is not known", len(d))
	}
	if year == 127 && len(d) == 2 && month >= 1 && month <= 12 && day > 0 { // a day of every year: when a meter closes its account
		m.text = fmt.Sprintf("--%02d-%02d", month, day)
		return m, ""
	}
	if year > 99 || month == 0 || day == 0 {
		return m, notADate
	}
	// Two digits of the year: of this century up to 80, unless the meter says
	// which one.
	year += 1900 + 100*century
	if century == 0 && year <= 1980 {
		year += 100
	}
	m.wall = time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC)
	if m.wall.Day() != day || m.wall.Hour() != hour || m.wall.Minute() != minute || m.wall.Second() != second {
		return m, notADate
	}
	m.text = m.wall.Format(map[int]string{2: "2006-01-02", 4: "2006-01-02T15:04", 6: "2006-01-02T15:04:05"}[len(d)])
	return m, ""
}

const notADate = "the meter's date is not one"

func date(d []byte) (day, month, year int) {
	return int(d[0] & 0x1F), int(d[1] & 0x0F), int(d[0]>>5) | int(d[1]&0xF0)>>1
}

// timeOf is the meter's own time of a record: the time point the telegram
// carries for the same storage number, preferably of the same function (when
// the maximum was). A date alone is the time of a value kept since that day,
// not of one measured now. The meter's clock shows the standard time of zone,
// or an hour more when it says that it is on summer time.
func timeOf(records []Record, r *Record, zone *time.Location) (at time.Time, ok bool) {
	for i := range records {
		t := &records[i]
		same := t.Function == r.Function
		if t.moment.wall.IsZero() || t.Tariff != 0 || t.Storage != r.Storage || (!same && (ok || t.Function != functions[0])) ||
			(t.Quantity != "datetime" && (t.Quantity != "date" || r.Storage == 0)) {
			continue
		}
		w := t.moment.wall
		_, january := time.Date(w.Year(), time.January, 1, 0, 0, 0, 0, zone).Zone()
		_, july := time.Date(w.Year(), time.July, 1, 0, 0, 0, 0, zone).Zone()
		offset := min(january, july)
		if t.moment.summer {
			offset += 3600
		}
		at, ok = w.Add(-time.Duration(offset)*time.Second), true
		if same {
			break
		}
	}
	return at, ok
}
