package energy

import (
	"context"
	"math"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// A total is what is known of a period. Coverage says how much that is: the
// hours the meters it is made of are known for, out of the hours they should
// be. What is still to come is not missing, nor is what a meter without a tag
// or one that is switched off does not measure.

// Coverage is for how long a figure is known.
type Coverage struct {
	KnownHours  float64 `json:"known_hours"`
	PeriodHours float64 `json:"period_hours"`
	// Part is KnownHours of PeriodHours, 0 to 1; nil when there was nothing
	// to measure.
	Part *float64 `json:"coverage"`
}

func covering(known, elapsed time.Duration) Coverage {
	c := Coverage{KnownHours: min(known, elapsed).Hours(), PeriodHours: elapsed.Hours()}
	return c.with(&Coverage{})
}

// with is the coverage of two figures put together, added or subtracted.
func (c *Coverage) with(o *Coverage) Coverage {
	out := Coverage{KnownHours: c.KnownHours + o.KnownHours, PeriodHours: c.PeriodHours + o.PeriodHours}
	if out.PeriodHours > 0 {
		// A second of rounding in each day is no hole.
		p := math.Round(min(1, out.KnownHours/out.PeriodHours)*1e4) / 1e4
		out.Part = &p
	}
	return out
}

// incomplete reports a coverage a reader has to be told of.
func (c *Coverage) incomplete() bool { return c.Part != nil && reports.Partial(*c.Part) }

// freshFor is how old today's rows may be and still stand for the day so far.
const freshFor = time.Hour

// elapsed says how much of a site's days had gone by.
type elapsed struct {
	zones *dayZones
	now   time.Time
}

// upTo is the end of what can be known of a day that ends at end: now, or for
// the day in course the moment it was computed.
func (e *elapsed) upTo(end, computed time.Time) time.Time {
	if !e.now.Before(end) {
		return end
	}
	if !computed.IsZero() && computed.Before(e.now) && e.now.Sub(computed) < freshFor {
		return computed
	}
	return e.now
}

func (e *elapsed) day(siteID int, day string, computed time.Time) time.Duration {
	start, end, err := DayBounds(day, e.zones.of(siteID))
	if err != nil {
		return 0
	}
	return max(0, e.upTo(end, computed).Sub(start))
}

// expected reports whether the meter should have measured every day; of one
// that is switched off only the days it did are looked at.
func (m *Meter) expected() bool { return m.Enabled && m.TagID != nil }

// dayOf is a meter's day in energy_daily, the bands together.
type dayOf struct {
	Conversion
	Coverage
	meter   int
	day     string
	carrier string
	cost    float64
	over    bool // the day is over
}

// meterDays are the meters' days over a period, by day. A day that a meter
// should have measured and did not is there, with nothing.
func (st *Store) meterDays(ctx context.Context, org int, meters []Meter, p Period) ([]dayOf, error) {
	zones, err := st.zones(ctx, org)
	if err != nil {
		return nil, err
	}
	e := elapsed{zones, st.now()}
	byID := map[int]*Meter{}
	ids := make([]int, len(meters))
	for i := range meters {
		ids[i], byID[meters[i].ID] = meters[i].ID, &meters[i]
	}
	rows, err := st.DB.QueryContext(ctx, `
		SELECT meter_id, to_char(day, 'YYYY-MM-DD'), MAX(carrier), SUM(quantity), SUM(kwh), SUM(primary_kwh), SUM(tep),
		       SUM(co2_location_kg), SUM(co2_market_kg), SUM(cost), SUM(buckets), MAX(computed_at)
		FROM energy_daily WHERE org_id = $1 AND meter_id = ANY($2) AND day >= $3 AND day < $4
		GROUP BY meter_id, day ORDER BY day, meter_id`, org, pq.Array(ids), p.From, p.To)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []dayOf
	seen := map[dayKey]bool{}
	for rows.Next() {
		var (
			d        dayOf
			known    int64
			computed time.Time
		)
		if err := rows.Scan(&d.meter, &d.day, &d.carrier, &d.Quantity, &d.KWh, &d.PrimaryKWh, &d.TEP, &d.CO2Location, &d.CO2Market,
			&d.cost, &known, &computed); err != nil {
			return nil, err
		}
		site := byID[d.meter].SiteID
		d.Coverage = covering(time.Duration(known)*time.Second, e.day(site, d.day, computed))
		d.over = e.over(site, d.day)
		seen[dayKey{d.meter, d.day}] = true
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, day := range p.Days() {
		for i := range meters {
			m := &meters[i]
			if !m.expected() || seen[dayKey{m.ID, day}] {
				continue
			}
			if gone := e.day(m.SiteID, day, time.Time{}); gone > 0 {
				out = append(out, dayOf{meter: m.ID, day: day, carrier: m.Carrier, Coverage: covering(0, gone), over: e.over(m.SiteID, day)})
			}
		}
	}
	return out, nil
}

func (e *elapsed) over(siteID int, day string) bool {
	_, end, err := DayBounds(day, e.zones.of(siteID))
	return err == nil && !e.now.Before(end)
}

// storedDay is when a meter's day was computed.
type storedDay struct {
	day string
	at  time.Time
}

// recentDays are the meters' stored days that a period's coverage needs one
// by one: the last ones, and all those of the meters that are switched off.
func (st *Store) recentDays(ctx context.Context, org int, meters []Meter, p Period, now time.Time) (map[int][]storedDay, error) {
	var off []int
	for i := range meters {
		if !meters[i].expected() {
			off = append(off, meters[i].ID)
		}
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT meter_id, to_char(day, 'YYYY-MM-DD'), MAX(computed_at) FROM energy_daily
		WHERE org_id = $1 AND day >= $2 AND day < $3 AND (day >= $4::date - 1 OR meter_id = ANY($5)) GROUP BY meter_id, day`,
		org, p.From, p.To, now.UTC().Format("2006-01-02"), pq.Array(off))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int][]storedDay{}
	for rows.Next() {
		var (
			id int
			d  storedDay
		)
		if err := rows.Scan(&id, &d.day, &d.at); err != nil {
			return nil, err
		}
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}

// cover says, meter by meter, how much of the period the amounts know.
func (st *Store) cover(ctx context.Context, org int, meters []Meter, p Period, amounts map[int]Amount, known map[int]time.Duration) error {
	zones, err := st.zones(ctx, org)
	if err != nil {
		return err
	}
	e := elapsed{zones, st.now()}
	stored, err := st.recentDays(ctx, org, meters, p, e.now)
	if err != nil {
		return err
	}
	for i := range meters {
		m := &meters[i]
		var gone time.Duration
		if m.expected() {
			gone = e.period(m.SiteID, p, stored[m.ID])
		} else {
			for _, d := range stored[m.ID] {
				gone += e.day(m.SiteID, d.day, d.at)
			}
		}
		if gone > 0 {
			a := amounts[m.ID]
			a.Coverage = covering(known[m.ID], gone)
			amounts[m.ID] = a
		}
	}
	return nil
}

// period is how much of a period of days had gone by when its last day was
// computed.
func (e *elapsed) period(siteID int, p Period, stored []storedDay) time.Duration {
	loc := e.zones.of(siteID)
	start, _, err1 := DayBounds(p.From, loc)
	end, _, err2 := DayBounds(p.To, loc)
	if err1 != nil || err2 != nil {
		return 0
	}
	today := e.now.In(loc).Format("2006-01-02")
	var computed time.Time
	for _, d := range stored {
		if d.day == today {
			computed = d.at
		}
	}
	return max(0, e.upTo(end, computed).Sub(start))
}
