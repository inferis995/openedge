package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/forecast"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/intervals"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// OEE at the end of the shift (or of the day, with no shift on): what the line
// did so far, measured as the OEE page measures it (OEEHandler.measure), and
// for the rest of the planned time what the forecasts of the profile's tags
// say: hours running from its run tag, pieces from its counters.

// Band is a forecast value with its P10–P90.
type Band struct {
	Q10 float64 `json:"q10"`
	Q50 float64 `json:"q50"`
	Q90 float64 `json:"q90"`
}

// OEEForecast is one OEE profile's expected OEE by the end of the period.
type OEEForecast struct {
	ProfileID int     `json:"profile_id"`
	Name      string  `json:"name"`
	TargetOEE float64 `json:"target_oee"`
	Period    string  `json:"period,omitempty"` // shift or day
	// PeriodName is the shift's name.
	PeriodName string     `json:"period_name,omitempty"`
	Start      *time.Time `json:"start,omitempty"`
	End        *time.Time `json:"end,omitempty"`
	// PlannedHours is the planned production time of the whole period.
	PlannedHours *float64 `json:"planned_hours,omitempty"`
	// OEE, Availability, Performance, Quality in %. The band comes from
	// running time and pieces; quality is at its median.
	OEE          *Band `json:"oee,omitempty"`
	Availability *Band `json:"availability,omitempty"`
	Performance  *Band `json:"performance,omitempty"`
	Quality      *Band `json:"quality,omitempty"`
	Produced     *Band `json:"produced,omitempty"`
	Good         *Band `json:"good,omitempty"`
	RunHours     *Band `json:"run_hours,omitempty"`
	// Missing: the profile's inputs with no reliable forecast for the period
	// (run_time, produced, good). As on the OEE page, a factor that is missing
	// is left out of the OEE, and without the run time the pieces are set
	// against all of the planned time; with no pieces there is no forecast,
	// nor is there one when none of the period is planned (planned_time).
	Missing []string `json:"missing"`
	// Extrapolated: the period ends past the forecasts' horizon.
	Extrapolated bool `json:"extrapolated,omitempty"`
}

// tagTotals are the period totals of a tag, and when they were forecast.
type tagTotals struct {
	at      time.Time
	periods []forecast.PeriodTotal
}

// find is the total for the shift now is in, else for the day; or, given a
// period, for that one.
func (t tagTotals) find(now time.Time, of *forecast.PeriodTotal) *forecast.PeriodTotal {
	for i := range t.periods {
		p := &t.periods[i]
		switch {
		case !p.End.After(now) || p.Start.After(now): // forecast before that shift, or day, began
		case of == nil && (p.Period == forecast.PeriodShift || p.Period == forecast.PeriodDay):
			return p
		case of != nil && p.Period == of.Period && p.Start.Equal(of.Start):
			return p
		}
	}
	return nil
}

// rest is what is still to come of a total between now and its end: the
// forecast for the time since it was made, in proportion.
func (t tagTotals) rest(p *forecast.PeriodTotal, now time.Time) Band {
	left := 1.0
	if t.at.Before(now) {
		left = float64(p.End.Sub(now)) / float64(p.End.Sub(t.at))
	}
	return Band{max(0, p.Q10-p.SoFar) * left, max(0, p.Q50-p.SoFar) * left, max(0, p.Q90-p.SoFar) * left}
}

// toCome is what is expected of a line until the end of the period; nil: there
// is no reliable forecast of it.
type toCome struct {
	planned             float64 // minutes
	produced, good, run *Band   // run in hours
}

// project works out the OEE at the end of the period from what the line did
// so far and what is to come.
func (o *OEEForecast) project(m *oeeMeasure, next toCome, targetPPH float64) {
	planned := m.Planned + next.planned
	hours := planned / 60
	o.PlannedHours = &hours
	if planned <= 0 {
		o.Missing = append(o.Missing, "planned_time")
		return
	}
	if next.planned <= 0 { // what is still made is not made in planned time
		none := func(b **Band) {
			if *b != nil {
				*b = &Band{}
			}
		}
		none(&next.produced)
		none(&next.good)
		none(&next.run)
	}
	each := func(f func(q func(*Band) float64) float64) *Band {
		return &Band{
			f(func(b *Band) float64 { return b.Q10 }),
			f(func(b *Band) float64 { return b.Q50 }),
			f(func(b *Band) float64 { return b.Q90 }),
		}
	}
	so := func(v *float64) float64 {
		if v == nil {
			return 0
		}
		return *v
	}
	ideal := func(pieces float64) float64 { return 60 * pieces / targetPPH }

	o.Produced = each(func(q func(*Band) float64) float64 { return so(m.Produced) + q(next.produced) })
	a := &Band{100, 100, 100}
	if next.run != nil {
		run := func(q func(*Band) float64) float64 { return min(60*q(next.run), next.planned) }
		o.RunHours = each(func(q func(*Band) float64) float64 { return (m.Run + run(q)) / 60 })
		a = each(func(q func(*Band) float64) float64 { return share(m.Run+run(q), m.Known+next.planned) })
		o.Availability = a
		o.Performance = each(func(q func(*Band) float64) float64 {
			return share(m.Ideal+ideal(q(next.produced)), m.Timed+run(q))
		})
	} else {
		o.Missing = append(o.Missing, "run_time")
		o.Performance = each(func(q func(*Band) float64) float64 { return share(ideal(so(m.Produced)+q(next.produced)), planned) })
	}
	quality := 100.0
	if next.good != nil {
		o.Good = each(func(q func(*Band) float64) float64 { return so(m.Good) + q(next.good) })
		if judged := m.Judged + next.produced.Q50; judged > 0 {
			quality = share(m.Passed+next.good.Q50, judged)
			o.Quality = &Band{quality, quality, quality}
		}
	} else {
		o.Missing = append(o.Missing, "good")
	}
	o.OEE = each(func(q func(*Band) float64) float64 { return q(a) * q(o.Performance) * quality / 1e4 })
	// The more it runs, the more slowly it made the same pieces.
	p := []float64{o.Performance.Q10, o.Performance.Q50, o.Performance.Q90}
	slices.Sort(p)
	o.Performance = &Band{p[0], p[1], p[2]}
}

// share is x in percent of the whole, between 0 and 100; of nothing it is 0.
func share(x, of float64) float64 {
	if of <= 0 {
		return 0
	}
	return math.Min(100, math.Max(0, x/of*100))
}

// tellsOnOff says whether a run tag that is on or off (the only one whose
// hours are forecast) means what the profile says: on is running, off is not.
func (cfg *oeeConfig) tellsOnOff() bool {
	b := cfg.running()
	return b.Low > 0 && b.Low <= 1 && b.High >= 1
}

// outlook is the expected OEE of a profile.
func (h *ForecastHandler) outlook(ctx context.Context, p *OEEProfile, totals map[int]tagTotals, now time.Time) (OEEForecast, error) {
	out := OEEForecast{ProfileID: p.ID, Name: p.Name, TargetOEE: p.TargetOEE, Missing: []string{}}
	cfg := p.config()
	produced := totals[cfg.ProducedTagID].find(now, nil)
	if cfg.ProducedTagID == 0 || cfg.TargetPPH <= 0 || produced == nil {
		out.Missing = append(out.Missing, "produced")
		return out, nil
	}
	out.Period, out.PeriodName, out.Start, out.End, out.Extrapolated = produced.Period, produced.Name, &produced.Start, &produced.End, produced.Extrapolated

	rest := func(tag int) *Band {
		t := totals[tag]
		total := t.find(now, produced)
		if tag == 0 || total == nil {
			return nil
		}
		out.Extrapolated = out.Extrapolated || total.Extrapolated
		b := t.rest(total, now)
		return &b
	}
	next := toCome{produced: rest(cfg.ProducedTagID), good: rest(cfg.GoodTagID)}
	if cfg.tellsOnOff() {
		next.run = rest(cfg.RunTimeTagID)
	}
	off, err := h.oee.offTime(ctx, &cfg, now, produced.End)
	if err != nil {
		return out, err
	}
	for _, s := range intervals.Complement(off, now, produced.End) {
		next.planned += s.To.Sub(s.From).Minutes()
	}
	sofar := []oeeMeasure{{}}
	if now.Sub(produced.Start) >= time.Millisecond {
		if sofar, err = h.oee.measure(ctx, &cfg, []history.Window{{From: produced.Start, To: now}}); err != nil {
			return out, err
		}
	}
	out.project(&sofar[0], next, cfg.TargetPPH)
	return out, nil
}

// OEEForecasts is GET /api/forecast/oee: every enabled OEE profile of the
// organization with its OEE expected by the end of the shift.
func (h *ForecastHandler) OEEForecasts(c *gin.Context) {
	org, ok := orgFromContext(c)
	if !ok {
		return
	}
	out, err := h.oeeForecasts(c.Request.Context(), org, plantscope.From(c), time.Now())
	if err != nil {
		log.Printf("[FORECAST] oee: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read OEE forecasts"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"profiles": out})
}

func (h *ForecastHandler) oeeForecasts(ctx context.Context, org int, plant *plantscope.Scope, now time.Time) ([]OEEForecast, error) {
	profiles, err := h.oee.enabledProfiles(ctx, &org, plant)
	if err != nil {
		return nil, err
	}
	var tags []int
	for i := range profiles {
		cfg := profiles[i].config()
		for _, t := range []int{cfg.RunTimeTagID, cfg.ProducedTagID, cfg.GoodTagID} {
			if t > 0 && !slices.Contains(tags, t) {
				tags = append(tags, t)
			}
		}
	}
	totals, err := h.totals(ctx, tags)
	if err != nil {
		return nil, err
	}
	out := make([]OEEForecast, 0, len(profiles))
	for i := range profiles {
		o, err := h.outlook(ctx, &profiles[i], totals, now)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// totals reads the period totals of some tags: only reliable forecasts have
// them. The tags were checked to be the organization's when the profile was
// saved.
func (h *ForecastHandler) totals(ctx context.Context, tags []int) (map[int]tagTotals, error) {
	out := map[int]tagTotals{}
	if len(tags) == 0 {
		return out, nil
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT tag_id, generated_at, periods FROM tag_forecasts WHERE tag_id = ANY($1) AND status = 'ok'`, pq.Array(tags))
	if err != nil {
		return nil, fmt.Errorf("reading the period totals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id  int
			t   tagTotals
			raw []byte
		)
		if err := rows.Scan(&id, &t.at, &raw); err != nil {
			return nil, fmt.Errorf("reading the period totals: %w", err)
		}
		if json.Unmarshal(raw, &t.periods) == nil {
			out[id] = t
		}
	}
	return out, rows.Err()
}
