package forecast

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// What is coming, whoever asked: one list, soonest first.

// Sources of what is coming, besides the automatic predictions' own.
const (
	SourceQuestion = "question"
	SourceAlarm    = "alarm"
)

// Coming is one thing on its way.
type Coming struct {
	Source  string `json:"source"`
	RefID   int64  `json:"ref_id"`
	TagID   *int   `json:"tag_id,omitempty"`
	MeterID *int   `json:"meter_id,omitempty"`
	Title   string `json:"title"`
	Subject string `json:"subject,omitempty"`
	Place   string `json:"place,omitempty"`
	Unit    string `json:"unit,omitempty"`
	// Kind: reach (Due is when it happens) or total (Due is when the period
	// ends, or when it goes over the budget).
	Kind string `json:"kind"`
	// Due is the likely date, between Earliest and Latest 8 times in 10.
	Due      *time.Time `json:"due,omitempty"`
	Earliest *time.Time `json:"earliest,omitempty"`
	Latest   *time.Time `json:"latest,omitempty"`
	State    string     `json:"state"`
	Trust    string     `json:"trust,omitempty"`
	// Attention: worth acting on, not just knowing — a budget about to be
	// exceeded, an order that will be late, an alarm on its way.
	Attention bool           `json:"attention,omitempty"`
	Facts     map[string]any `json:"facts,omitempty"`
	Answer    *Outlook       `json:"answer,omitempty"`
}

// Upcoming lists what is coming for an organization: the saved questions that
// have something to say, the automatic predictions, the alarms the tags'
// forecasts see ahead.
func (a *Outlooks) Upcoming(ctx context.Context, org int) ([]Coming, error) {
	questions, err := a.Questions(ctx, org)
	if err != nil {
		return nil, err
	}
	out := []Coming{}
	noEnergy := modules.OrgsWithout(ctx, a.DB, modules.Energy)[org]
	for i := range questions {
		if questions[i].MeterID != nil && noEnergy {
			continue
		}
		if c, ok := questions[i].coming(); ok {
			out = append(out, c)
		}
	}
	predictions, err := a.Predictions(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range predictions {
		out = append(out, predictions[i].coming())
	}
	alarms, err := a.comingAlarms(ctx, org)
	if err != nil {
		return nil, err
	}
	out = append(out, alarms...)
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i].Due, out[j].Due
		if x == nil || y == nil {
			return x != nil && y == nil
		}
		return x.Before(*y)
	})
	return out, nil
}

func (q *Question) coming() (Coming, bool) {
	o := q.Answer
	c := Coming{Source: SourceQuestion, RefID: int64(q.ID), TagID: q.TagID, MeterID: q.MeterID, Title: q.Name,
		Subject: q.Subject, Place: q.Place, Unit: q.Unit, Kind: q.Kind}
	if o == nil || o.over() {
		return c, false
	}
	switch o.State {
	case OutlookLearning, OutlookNotExpected, OutlookRecurrent:
		if q.Kind == AskReach || o.State == OutlookLearning {
			return c, false
		}
	}
	c.take(o)
	c.Attention = q.Target != nil && (o.State == OutlookReached || o.State == OutlookExpected)
	c.Facts = map[string]any{}
	if q.Kind == AskTotal {
		c.Facts["period"] = q.Period
		if q.Metric != "" {
			c.Facts["metric"] = q.Metric
		}
	}
	return c, true
}

func (p *Prediction) coming() Coming {
	c := Coming{Source: p.Source, RefID: p.RefID, Title: p.Title, Subject: p.Subject, Unit: p.Unit, Kind: AskReach, Facts: p.Facts}
	if p.Source == SourceEnergy {
		c.Kind = AskTotal
		c.MeterID = ptrTo(int(p.RefID))
	}
	c.take(&p.Answer)
	if late, ok := p.Facts["late_hours"].(float64); ok && late > 0 {
		c.Attention = true
	}
	return c
}

// take reads the dates and the words of an answer, and keeps it without its
// chart: this is a list.
func (c *Coming) take(o *Outlook) {
	light := *o
	light.Past, light.Ahead = nil, nil
	c.Answer, c.State, c.Trust = &light, o.State, o.Trust
	c.Due, c.Earliest, c.Latest = o.P50, o.P10, o.P90
	switch {
	case o.State == OutlookReached:
		c.Due = o.At
	case c.Due == nil && c.Kind == AskTotal:
		c.Due, c.Earliest, c.Latest = o.PeriodEnd, nil, nil
	case c.Due == nil:
		c.Due = o.P10
	}
}

// comingAlarms are the alarm rules the tags' own forecasts see tripping
// (risk.go), as part of what is coming.
func (a *Outlooks) comingAlarms(ctx context.Context, org int) ([]Coming, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT t.id, t.alias, COALESCE(t.eu_unit, ''), s.name, f.risks
		FROM tag_forecasts f JOIN tags t ON t.id = f.tag_id
		JOIN gateways g ON g.id = t.gateway_id JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id
		WHERE s.org_id = $1 AND f.status = 'ok' AND jsonb_array_length(f.risks) > 0
		ORDER BY t.id LIMIT 500`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Coming
	for rows.Next() {
		var tag int
		var alias, unit, place string
		var raw []byte
		if err := rows.Scan(&tag, &alias, &unit, &place, &raw); err != nil {
			return nil, err
		}
		var risks []Risk
		if json.Unmarshal(raw, &risks) != nil {
			continue
		}
		for i := range risks {
			r := &risks[i]
			if r.At.Before(a.now().Add(-time.Hour)) {
				continue // the forecast it comes from is old news
			}
			c := Coming{Source: SourceAlarm, RefID: int64(r.RuleID), TagID: ptrTo(tag), Title: r.Message, Subject: alias,
				Place: place, Unit: unit, Kind: AskReach, Due: ptrTo(r.At), State: OutlookExpected,
				Attention: r.Likelihood == AlmostCertain || r.Likelihood == Likely,
				Facts:     map[string]any{"type": r.Type, "threshold": r.Value, "severity": r.Severity, "likelihood": r.Likelihood}}
			if r.Likelihood == Possible {
				c.State = OutlookUnlikely
			}
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// Suggestion is a question worth asking of a tag or a meter.
type Suggestion struct {
	// Why it is suggested: alarm (the target is an alarm limit), empty, full
	// (0 and 100 %), week, month, or cost.
	Why       string    `json:"why"`
	Kind      string    `json:"kind"`
	Target    *float64  `json:"target,omitempty"`
	Direction Direction `json:"direction,omitempty"`
	Period    string    `json:"period,omitempty"`
	Metric    string    `json:"metric,omitempty"`
	Message   string    `json:"message,omitempty"`
	Severity  string    `json:"severity,omitempty"`
}

// About is what can be asked of a tag or a meter.
type About struct {
	Subject string `json:"subject"`
	Place   string `json:"place,omitempty"`
	// Unit of its values; TotalUnit of its totals (kWh for a kW).
	Unit      string   `json:"unit"`
	TotalUnit string   `json:"total_unit,omitempty"`
	Kind      Kind     `json:"kind,omitempty"`
	Current   *float64 `json:"current,omitempty"`
	Low       *float64 `json:"low,omitempty"`
	High      *float64 `json:"high,omitempty"`
	// HistoryDays of readings behind the answers.
	HistoryDays int  `json:"history_days"`
	Recorded    bool `json:"recorded"`
	CanReach    bool `json:"can_reach"`
	CanTotal    bool `json:"can_total"`

	Suggestions []Suggestion `json:"suggestions"`
}

// Suggest says what may be asked of a tag or a meter, with the targets the
// plant already has (its alarm limits), so that nobody starts from a blank
// form.
func (a *Outlooks) Suggest(ctx context.Context, org int, tag, meter *int) (*About, error) {
	q := Question{OrgID: org, Kind: AskTotal, TagID: tag, MeterID: meter}
	if (tag == nil) == (meter == nil) {
		return nil, badQuestion("give either tag_id or meter_id")
	}
	s, err := a.subject(ctx, org, &q)
	if err != nil {
		return nil, err
	}
	out := &About{Subject: s.name, Place: s.place, Unit: s.unit, TotalUnit: s.unitFor(&q), Recorded: s.kept, Suggestions: []Suggestion{}}
	loc := orgzone.Load(ctx, a.DB, org).Location(s.site, time.Local)
	if meter != nil {
		out.Unit, out.CanTotal = out.TotalUnit, true
		d, daysErr := a.meterDays(ctx, *meter, MetricQuantity, a.now(), loc)
		if daysErr != nil {
			return nil, daysErr
		}
		out.HistoryDays = len(d.Totals)
		out.Suggestions = append(out.Suggestions,
			Suggestion{Why: "month", Kind: AskTotal, Period: PeriodMonth, Metric: MetricQuantity},
			Suggestion{Why: "cost", Kind: AskTotal, Period: PeriodMonth, Metric: MetricCost})
		return out, nil
	}
	if s.dataType == "STRING" || !s.kept {
		return out, nil
	}
	h, err := a.hours(ctx, *tag, a.now().AddDate(0, 0, -MaxOutlookDays), loc)
	if err != nil {
		return nil, err
	}
	out.describe(h, s)
	rules, err := a.limits(ctx, *tag)
	if err != nil {
		return nil, err
	}
	out.suggest(s, rules)
	return out, nil
}

func (b *About) describe(h *Hours, s *subject) {
	b.HistoryDays = len(finite(h.Values)) / hoursPerDay
	b.Current = h.Last
	lo, hi := spread(h.Values)
	b.Low, b.High = finiteOrNil(lo), finiteOrNil(hi)
	isBool := s.dataType == "BOOL"
	b.Kind, _ = Classify(Series{Start: h.Start, Step: time.Hour, Values: h.Values}, isBool)
	if h.Counter {
		b.Kind = KindCounter
	}
	_, _, isRate := rate(s.unit)
	b.CanReach = !isBool
	b.CanTotal = isBool || isRate || h.Counter
	if !b.CanTotal {
		b.TotalUnit = ""
	}
}

// limits are a tag's enabled alarm limits.
func (a *Outlooks) limits(ctx context.Context, tag int) ([]Threshold, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT id, alarm_type, threshold, COALESCE(severity, ''), COALESCE(message, '') FROM alarm_definitions
		WHERE tag_id = $1 AND enabled AND threshold IS NOT NULL
		  AND alarm_type IN ('high', 'high_high', 'low', 'low_low') ORDER BY threshold`, tag)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Threshold
	for rows.Next() {
		var th Threshold
		if err := rows.Scan(&th.RuleID, &th.Type, &th.Value, &th.Severity, &th.Message); err != nil {
			return nil, err
		}
		out = append(out, th)
	}
	return out, rows.Err()
}

func (b *About) suggest(s *subject, limits []Threshold) {
	if b.CanReach && b.Current != nil {
		now := *b.Current
		for i := range limits {
			th := &limits[i]
			dir := Up
			if strings.HasPrefix(th.Type, "low") {
				dir = Down
			}
			if (th.Value-now)*dir.sign() > 0 {
				b.Suggestions = append(b.Suggestions, Suggestion{Why: "alarm", Kind: AskReach, Target: ptrTo(th.Value),
					Direction: dir, Message: th.Message, Severity: th.Severity})
			}
		}
		if s.unit == "%" && now > 0 && now < 100 {
			b.Suggestions = append(b.Suggestions, Suggestion{Why: "empty", Kind: AskReach, Target: ptrTo(0.0), Direction: Down},
				Suggestion{Why: "full", Kind: AskReach, Target: ptrTo(100.0), Direction: Up})
		}
	}
	if b.CanTotal {
		b.Suggestions = append(b.Suggestions, Suggestion{Why: "month", Kind: AskTotal, Period: PeriodMonth},
			Suggestion{Why: "week", Kind: AskTotal, Period: PeriodWeek})
	}
}
