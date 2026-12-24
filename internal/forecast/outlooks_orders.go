package forecast

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// When a running production order will be finished: its pieces left, at the
// pace it has kept, through the hours its line usually works.

// order is a running (or paused) production order.
type order struct {
	p                     Prediction
	quantity, good, scrap float64
	tag                   int // the counter it reads: good pieces, or all of them
	countsAll             bool
	site                  int
	started               time.Time
	planned               *time.Time
	paused                bool
}

func (a *Outlooks) orders(ctx context.Context, org int) ([]Prediction, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT o.id, o.code, COALESCE(NULLIF(o.item_description, ''), o.item), o.uom, o.quantity, o.good_qty, o.scrap_qty,
		       COALESCE(o.good_tag_id, o.total_tag_id, 0), o.good_tag_id IS NULL, COALESCE(ar.site_id, 0),
		       o.started_at, o.planned_end, o.status = 'paused'
		FROM production_orders o
		LEFT JOIN tags t ON t.id = COALESCE(o.good_tag_id, o.total_tag_id)
		LEFT JOIN gateways g ON g.id = t.gateway_id LEFT JOIN areas ar ON ar.id = g.area_id
		WHERE o.org_id = $1 AND o.status IN ('running', 'paused') AND o.started_at IS NOT NULL
		  AND o.quantity > o.good_qty
		ORDER BY o.started_at DESC, o.id LIMIT $2`, org, perSource)
	if err != nil {
		return nil, err
	}
	var found []order
	for rows.Next() {
		var x order
		var planned sql.NullTime
		if err := rows.Scan(&x.p.RefID, &x.p.Title, &x.p.Subject, &x.p.Unit, &x.quantity, &x.good, &x.scrap,
			&x.tag, &x.countsAll, &x.site, &x.started, &planned, &x.paused); err != nil {
			_ = rows.Close()
			return nil, err
		}
		x.p.Source, x.planned = SourceOrder, nullTime(planned)
		found = append(found, x)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, nil
	}
	zones := orgzone.Load(ctx, a.DB, org)
	reader := Runner{DB: a.DB}
	cal := reader.calendars(ctx, []int{org}, a.now())[org]
	var out []Prediction
	for i := range found {
		x := &found[i]
		cal.Loc = zones.Location(x.site, time.Local)
		if err := a.finish(ctx, x, cal); err != nil {
			return nil, err
		}
		if x.p.Answer.State != "" {
			out = append(out, x.p)
		}
	}
	return out, nil
}

// finish predicts one order: from the history of its counter when that says
// enough, from the order's own pace otherwise.
func (a *Outlooks) finish(ctx context.Context, x *order, cal *Calendar) error {
	now := a.now()
	left := x.quantity - x.good
	x.p.Facts = map[string]any{"quantity": x.quantity, "good": x.good, "scrap": x.scrap, "remaining": left,
		"paused": x.paused, "planned_end": x.planned}
	if x.tag > 0 {
		h, err := a.hours(ctx, x.tag, now.AddDate(0, 0, -MaxOutlookDays), cal.Loc)
		if err != nil {
			return err
		}
		h.Counter = true
		// Pieces the counter still has to count for the good ones missing.
		need := left
		if x.countsAll && x.good > 0 {
			need = left * (x.good + x.scrap) / x.good
		}
		if o, ok := h.finish(need, x.started); ok {
			x.p.Facts["basis"] = "counter"
			x.set(&o)
			return nil
		}
	}
	from, err := a.workedSince(ctx, x, cal, now)
	if err != nil {
		return err
	}
	x.p.Facts["basis"] = "pace"
	o := paceFinish(x.good, left, from, cal, now)
	x.set(&o)
	return nil
}

// set keeps the answer in the order's own terms and compares it with the plan.
func (x *order) set(o *Outlook) {
	if o.State == "" {
		return
	}
	o.Current, o.Target, o.Direction = &x.good, &x.quantity, Up
	if x.paused {
		// A date that holds if it started again now.
		o.Reason = ReasonPaused
	}
	x.p.Answer = *o
	if x.planned != nil && o.P50 != nil {
		x.p.Facts["late_hours"] = o.P50.Sub(*x.planned).Hours()
	}
}

// finish: the hours the line works are in the counter's history; how fast this
// order goes, next to what usually comes out, is seen since it started.
func (h *Hours) finish(need float64, started time.Time) (Outlook, bool) {
	p, _ := h.prepare(0)
	if p == nil || p.usable() < MinOutlookDays {
		return Outlook{}, false
	}
	m, ok := learn(p.days, 0, p.growing)
	if !ok || m.drift <= 0 {
		return Outlook{}, false
	}
	made, usual := p.since(started)
	// Weighed as if a usual day had been seen already: an order that has just
	// started has not shown its pace yet.
	scale := math.Min(5, math.Max(0.2, (made+m.drift)/(usual+m.drift)))
	o := p.reach(p.last+need, Up, scale, h.Now)
	return o, o.State == OutlookExpected || o.State == OutlookUnlikely
}

// since is what was counted from a moment on, and what those hours usually
// bring.
func (p *past) since(from time.Time) (made, usual float64) {
	type slot struct {
		hour    int
		weekend bool
	}
	at := func(i int) (time.Time, slot) {
		t := p.start.Add(time.Duration(i) * time.Hour)
		lt := t.In(p.loc)
		w := lt.Weekday()
		return t, slot{lt.Hour(), w == time.Saturday || w == time.Sunday}
	}
	sum, cnt := map[slot]float64{}, map[slot]float64{}
	for i, d := range p.inc {
		if !math.IsNaN(d) {
			_, s := at(i)
			sum[s] += d
			cnt[s]++
		}
	}
	for i, d := range p.inc {
		t, s := at(i)
		if t.Before(from) || math.IsNaN(d) {
			continue
		}
		made += d
		usual += sum[s] / cnt[s]
	}
	return made, usual
}

// workedSince is how many working hours the order has run, pauses left out.
func (a *Outlooks) workedSince(ctx context.Context, x *order, cal *Calendar, now time.Time) (float64, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT to_status, at FROM order_events
		WHERE order_id = $1 AND kind = 'status' AND at >= $2 ORDER BY at, id`, x.p.RefID, x.started)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	hours, since, running := 0.0, x.started, true
	for rows.Next() {
		var to string
		var at time.Time
		if err := rows.Scan(&to, &at); err != nil {
			return 0, err
		}
		if running && to != "running" {
			hours += cal.worked(since, at)
		}
		if to == "running" {
			if !running {
				since = at
			}
			running = true
		} else {
			running = false
		}
	}
	if running {
		hours += cal.worked(since, now)
	}
	return hours, rows.Err()
}

// workStep is the grain working time is counted with.
const workStep = 15 * time.Minute

// working: in a shift, when the organization has any, and not in maintenance.
func (c *Calendar) working(t time.Time) bool {
	return (len(c.Shifts) == 0 || c.on(t)) && !c.inMaintenance(t)
}

// worked is the working hours between two moments.
func (c *Calendar) worked(from, to time.Time) float64 {
	if floor := to.Add(-MaxLookAheadDays * 24 * time.Hour); from.Before(floor) {
		from = floor
	}
	h := 0.0
	for t := from; t.Before(to); t = t.Add(workStep) {
		if c.working(t) {
			h += math.Min(workStep.Hours(), to.Sub(t).Hours())
		}
	}
	return h
}

// paceFinish carries the pace so far on through the working hours. It has
// nothing to be checked against, so it is never more than an indication.
func paceFinish(made, left, worked float64, cal *Calendar, now time.Time) Outlook {
	if made <= 0 || worked < 1 {
		return Outlook{}
	}
	need := left / (made / worked)
	end := now.Add(MaxLookAheadDays * 24 * time.Hour)
	for t := now; t.Before(end); t = t.Add(workStep) {
		if !cal.working(t) {
			continue
		}
		if need <= workStep.Hours() {
			t = t.Add(time.Duration(need * float64(time.Hour)))
			return Outlook{State: OutlookExpected, At: &now, P50: &t, Trust: TrustLow, LookAheadDays: MaxLookAheadDays,
				PerDay: ptrTo(made / worked * 24)}
		}
		need -= workStep.Hours()
	}
	return Outlook{State: OutlookNotExpected, Reason: ReasonBeyond, At: &now, Trust: TrustLow, LookAheadDays: MaxLookAheadDays}
}
