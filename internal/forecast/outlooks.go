package forecast

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// Outlooks answers questions from the plant's own data: the historian for a
// tag, the energy module's days for a meter.
type Outlooks struct {
	DB *sql.DB
	// Now is the clock (tests).
	Now func() time.Time
	// Quiet, when set, says that an organization is not to be told anything now
	// (a maintenance window): what is worth telling waits for the end of it.
	Quiet func(org int) bool
}

func (a *Outlooks) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// subject is what a question is about.
type subject struct {
	org, site int
	name      string
	place     string // the site it is in
	unit      string // the tag's
	dataType  string // the tag's; empty for a meter
	carrier   string // the meter's
	currency  string
	kept      bool // historized
}

// subjectCols and subjectJoins read a subject next to a tag t and a question q
// (or anything with a meter_id).
const subjectCols = `
	COALESCE(ts.org_id, m.org_id, 0), COALESCE(ts.id, m.site_id, 0), COALESCE(t.alias, m.name, ''),
	COALESCE(ts.name, ms.name, ''), COALESCE(t.eu_unit, ''), COALESCE(t.data_type, ''), COALESCE(m.carrier, ''),
	COALESCE((SELECT e.currency FROM energy_tariffs e WHERE e.org_id = m.org_id AND e.carrier = m.carrier
	          ORDER BY e.valid_from DESC NULLS LAST LIMIT 1), 'EUR'), COALESCE(t.historize, m.enabled, FALSE)`

const subjectJoins = `
	LEFT JOIN gateways tg ON tg.id = t.gateway_id LEFT JOIN areas ta ON ta.id = tg.area_id
	LEFT JOIN sites ts ON ts.id = ta.site_id
	LEFT JOIN energy_meters m ON m.id = q.meter_id LEFT JOIN sites ms ON ms.id = m.site_id`

func (s *subject) fields() []any {
	return []any{&s.org, &s.site, &s.name, &s.place, &s.unit, &s.dataType, &s.carrier, &s.currency, &s.kept}
}

// subject finds what a question is about, within the organization.
func (a *Outlooks) subject(ctx context.Context, org int, q *Question) (*subject, error) {
	var s subject
	err := a.DB.QueryRowContext(ctx, `SELECT `+subjectCols+`
		FROM (SELECT $1::int AS tag_id, $2::int AS meter_id) q LEFT JOIN tags t ON t.id = q.tag_id`+subjectJoins,
		q.TagID, q.MeterID).Scan(s.fields()...)
	if err != nil {
		return nil, err
	}
	if s.org != org {
		if q.TagID != nil {
			return nil, badQuestion("no tag %d in this organization", *q.TagID)
		}
		return nil, badQuestion("no energy meter %d in this organization", *q.MeterID)
	}
	return &s, nil
}

// carrierUnit is what an energy meter of a carrier counts in.
func carrierUnit(key string) string {
	c, _ := energy.CarrierByKey(key)
	return c.Unit
}

// rate says whether a unit is an amount per time, which adds up to amount over
// the hours: kW to kWh, m³/h to m³. perHour is how much one of it makes in an
// hour.
func rate(unit string) (amount string, perHour float64, ok bool) {
	switch unit {
	case "W", "kW", "MW":
		return unit + "h", 1, true
	}
	i := strings.LastIndex(unit, "/")
	if i <= 0 {
		return "", 0, false
	}
	switch strings.TrimSpace(unit[i+1:]) {
	case "h", "hr":
		perHour = 1
	case "min":
		perHour = 60
	case "s", "sec":
		perHour = 3600
	default:
		return "", 0, false
	}
	return strings.TrimSpace(unit[:i]), perHour, true
}

// unitFor is the unit of the question's numbers.
func (s *subject) unitFor(q *Question) string {
	switch {
	case s.dataType == "" && q.Metric == MetricCost:
		return s.currency
	case s.dataType == "":
		return carrierUnit(s.carrier)
	case q.Kind != AskTotal:
		return s.unit
	case s.dataType == "BOOL":
		return "h"
	}
	if amount, _, ok := rate(s.unit); ok {
		return amount
	}
	return s.unit
}

// Ask validates a question and fills in its answer, writing nothing.
func (a *Outlooks) Ask(ctx context.Context, q *Question) error {
	if err := q.Check(); err != nil {
		return err
	}
	s, err := a.subject(ctx, q.OrgID, q)
	if err != nil {
		return err
	}
	if q.TagID != nil && !s.kept {
		return badQuestion("%s is not recorded: turn on its history first", s.name)
	}
	q.about(s)
	return a.answer(ctx, q, s)
}

func (a *Outlooks) answer(ctx context.Context, q *Question, s *subject) error {
	loc := orgzone.Load(ctx, a.DB, q.OrgID).Location(s.site, time.Local)
	var o Outlook
	var err error
	switch {
	case q.MeterID != nil:
		o, err = a.meterTotal(ctx, q, loc)
	case q.Kind == AskTotal:
		o, err = a.tagTotal(ctx, q, s, loc)
	default:
		o, err = a.tagReach(ctx, q, s, loc)
	}
	if err != nil {
		return err
	}
	if q.Kind == AskReach && q.Direction == "" {
		// Kept: a value that moves past the target must not turn the question
		// around.
		q.Direction = o.Direction
	}
	q.Answer, q.AnsweredAt = &o, ptrTo(a.now())
	return nil
}

func (a *Outlooks) tagReach(ctx context.Context, q *Question, s *subject, loc *time.Location) (Outlook, error) {
	if s.dataType == "BOOL" || s.dataType == "STRING" {
		return Outlook{}, badQuestion("%s is not a number that can reach a value", s.name)
	}
	now := a.now()
	h, err := a.hours(ctx, *q.TagID, now.AddDate(0, 0, -MaxOutlookDays), loc)
	if err != nil {
		return Outlook{}, err
	}
	o := h.Reach(ReachQuery{Target: *q.Target, Direction: q.Direction, SkipJumps: !q.KeepJumps})
	if o.Direction == "" && h.Last != nil {
		o.Direction = Toward(*h.Last, *q.Target)
	}
	return o, nil
}

func (a *Outlooks) tagTotal(ctx context.Context, q *Question, s *subject, loc *time.Location) (Outlook, error) {
	if s.dataType == "STRING" {
		return Outlook{}, badQuestion("%s is a text", s.name)
	}
	now := a.now()
	from, to := q.window(now, loc)
	if to.After(now.AddDate(0, 0, MaxLookAheadDays+1)) {
		return Outlook{}, badQuestion("the period must end within a year from now")
	}
	tq := TotalQuery{From: from, To: to, Budget: q.Target}
	since, _ := periodBefore(tq)
	if floor := now.AddDate(0, 0, -maxTotalDays); since.Before(floor) {
		since = floor
	}
	if usual := now.AddDate(0, 0, -MaxOutlookDays); since.After(usual) {
		since = usual
	}
	h, err := a.hours(ctx, *q.TagID, since.Truncate(time.Hour), loc)
	if err != nil {
		return Outlook{}, err
	}
	_, perHour, isRate := rate(s.unit)
	switch {
	case s.dataType == "BOOL":
		h.addUp(1)
	case isRate:
		h.addUp(perHour)
	case !h.Counter && len(finite(h.Values)) >= MinOutlookDays*hoursPerDay:
		return Outlook{}, badQuestion("%s is neither a counter nor a rate (such as kW or m³/h): there is no total to give", s.name)
	default:
		h.Counter = true
	}
	return h.Total(tq), nil
}

// maxTotalDays is how far back a total may look for its period and the one
// before.
const maxTotalDays = 400

// addUp turns a rate (or a state) into the counter it would drive. A short
// hole counts as the hours around it.
func (h *Hours) addUp(perHour float64) {
	v := h.Values
	prev := -1
	for i, x := range v {
		if math.IsNaN(x) {
			continue
		}
		if prev >= 0 && i-prev <= maxGapHours {
			for j := prev + 1; j < i; j++ {
				v[j] = v[prev] + (x-v[prev])*float64(j-prev)/float64(i-prev)
			}
		}
		prev = i
	}
	sum := 0.0
	for i, x := range v {
		if !math.IsNaN(x) {
			sum += math.Max(0, x) * perHour
			v[i] = sum
		}
	}
	h.Counter, h.Last, h.rate = true, nil, true
}

// hours reads a tag's hourly history. A value is weighted by how long it
// lasted: one stored when it changes counts for all the time until the next,
// one that comes three times a day fills the hours in between. A counter, told
// from the data, gives the hours in which it was read.
func (a *Outlooks) hours(ctx context.Context, tagID int, since time.Time, loc *time.Location) (*Hours, error) {
	now := a.now()
	since = since.UTC().Truncate(time.Hour)
	h := &Hours{Start: since, Loc: loc, Now: now}
	mean, err := a.hourMeans(ctx, tagID, since, now)
	if err != nil {
		return nil, err
	}
	h.Values = mean
	top, err := a.hourTops(ctx, tagID, since, now)
	if err != nil {
		return nil, err
	}
	if a.isCounter(ctx, tagID, top) {
		h.Counter, h.Values = true, top
	}
	var last sql.NullFloat64
	// The middle of the latest three readings: one bad one is not where it is.
	// Those of the hours before it are not where it is either.
	err = a.DB.QueryRowContext(ctx, `
		SELECT percentile_disc(0.5) WITHIN GROUP (ORDER BY value) FROM (
			SELECT value, time, max(time) OVER () AS newest FROM (
				SELECT value, time FROM tag_history WHERE tag_id = $1 AND time <= $2 AND value IS NOT NULL
				ORDER BY time DESC LIMIT 3) x) y WHERE time > newest - INTERVAL '1 hour'`, tagID, now).Scan(&last)
	if err == nil && last.Valid {
		h.Last = &last.Float64
	}
	return h, nil
}

// hourRows is how many readings of a tag are gone through for its hours;
// beyond that, the averages of its minutes do.
const hourRows = 100_000

// hourMeans are the averages of the hours from since to now, NaN where nothing
// is known.
func (a *Outlooks) hourMeans(ctx context.Context, tagID int, since, now time.Time) ([]float64, error) {
	hist := history.NewAt(a.DB, a.now)
	tags, _, err := hist.Tags(ctx, history.Caller{}, []int{tagID})
	if err != nil {
		return nil, err
	}
	out := make([]float64, int(now.Sub(since)/time.Hour)+1)
	for i := range out {
		out[i] = math.NaN()
	}
	until, err := a.heardUntil(ctx, tagID, now)
	if err != nil || len(tags) == 0 || !until.After(since) {
		return out, err
	}
	windows := make([]history.Window, 0, len(out))
	for at := since; !at.After(until) && len(windows) < len(out); at = at.Add(time.Hour) {
		windows = append(windows, history.Window{From: at, To: at.Add(time.Hour)})
	}
	b, err := hist.TimeInBand(ctx, tags, windows, nil, hourRows)
	if err != nil {
		return nil, err
	}
	for i := range b[0] {
		out[i] = b[0][i].Avg()
	}
	return out, nil
}

// heardUntil is the instant up to which a tag's last value holds: now, or its
// last reading when it is late. While readings come one is stored at least
// every so often, even of a value that stands still.
func (a *Outlooks) heardUntil(ctx context.Context, tagID int, now time.Time) (time.Time, error) {
	var last sql.NullTime
	var every int
	err := a.DB.QueryRowContext(ctx, `
		SELECT (SELECT max(time) FROM tag_history WHERE tag_id = t.id AND time <= $2),
		       COALESCE(t.historize_max_interval_s,
		                (SELECT value::int FROM global_settings WHERE key = 'historian_max_interval_s' AND value ~ '^[0-9]{1,8}$'), $3)
		FROM tags t WHERE t.id = $1`, tagID, now, models.DefaultHistorizeMaxIntervalS).Scan(&last, &every)
	if err != nil || !last.Valid {
		return time.Time{}, err
	}
	if every > 0 && now.Sub(last.Time) > 2*time.Duration(every)*time.Second {
		return last.Time, nil
	}
	return now, nil
}

// hourTops are the highest readings of the hours from since to now, NaN where
// there is none: from the continuous aggregate, or from the raw rows on a
// database without TimescaleDB.
func (a *Outlooks) hourTops(ctx context.Context, tagID int, since, now time.Time) ([]float64, error) {
	top, err := a.readTops(ctx, `
		SELECT bucket, max_value FROM tag_history_1h
		WHERE tag_id = $1 AND bucket >= $2 AND bucket <= $3 AND max_value IS NOT NULL ORDER BY bucket`, tagID, since, now)
	if err != nil {
		top, err = a.readTops(ctx, `
			SELECT date_bin('1 hour', time, TIMESTAMPTZ 'epoch') AS b, MAX(value) FROM tag_history
			WHERE tag_id = $1 AND time >= $2 AND time <= $3 AND value IS NOT NULL GROUP BY b ORDER BY b`, tagID, since, now)
	}
	return top, err
}

func (a *Outlooks) readTops(ctx context.Context, q string, tagID int, since, now time.Time) ([]float64, error) {
	rows, err := a.DB.QueryContext(ctx, q, tagID, since, now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	n := int(now.Sub(since)/time.Hour) + 1
	top := make([]float64, n)
	for i := range top {
		top[i] = math.NaN()
	}
	for rows.Next() {
		var t time.Time
		var highest float64
		if err := rows.Scan(&t, &highest); err != nil {
			return nil, err
		}
		if i := int(t.Sub(since) / time.Hour); i >= 0 && i < n {
			top[i] = highest
		}
	}
	return top, rows.Err()
}

// isCounter: the tag's own forecast found it to be one, or was told; or it is
// seen here, hour by hour. The forecast looks at every minute, where a counter
// that moves now and then looks like a value that stands still.
func (a *Outlooks) isCounter(ctx context.Context, tagID int, v []float64) bool {
	var known, isBool bool
	if a.DB.QueryRowContext(ctx, `
		SELECT COALESCE(f.kind = 'counter', FALSE), COALESCE(t.data_type = 'BOOL', FALSE)
		FROM tags t LEFT JOIN tag_forecasts f ON f.tag_id = t.id WHERE t.id = $1`, tagID).Scan(&known, &isBool) != nil || isBool {
		return false
	}
	return known || isCounter(v) || climbs(v)
}

// climbs reports whether the values only ever go up, however seldom (hours
// counted whole, a pulse every m³), a reset now and then apart.
func climbs(v []float64) bool {
	up, down := 0, 0
	prev := math.NaN()
	for _, x := range v {
		if math.IsNaN(x) {
			continue
		}
		if x > prev {
			up++
		} else if x < prev {
			down++
		}
		prev = x
	}
	return up >= 8 && float64(down) <= math.Max(1, 0.05*float64(up)) && !isBinary(finite(v))
}

func (a *Outlooks) meterTotal(ctx context.Context, q *Question, loc *time.Location) (Outlook, error) {
	now := a.now()
	from, to := q.window(now, loc)
	if to.After(now.AddDate(0, 0, MaxLookAheadDays+1)) {
		return Outlook{}, badQuestion("the period must end within a year from now")
	}
	d, err := a.meterDays(ctx, *q.MeterID, q.Metric, now, loc)
	if err != nil {
		return Outlook{}, err
	}
	return d.Total(TotalQuery{From: from, To: to, Budget: q.Target}), nil
}

// meterDays reads what a meter measured day by day (or what it cost). The
// energy module writes a day without readings as zero: it is not one.
func (a *Outlooks) meterDays(ctx context.Context, meter int, metric string, now time.Time, loc *time.Location) (*Days, error) {
	col := "quantity"
	if metric == MetricCost {
		col = "cost"
	}
	lt := now.In(loc)
	today := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc)
	rows, err := a.DB.QueryContext(ctx, `
		SELECT day, SUM(`+col+`), MAX(computed_at) FROM energy_daily
		WHERE meter_id = $1 AND day > $2::date AND day <= $3::date
		GROUP BY day HAVING MAX(buckets) > 0 ORDER BY day`,
		meter, today.AddDate(-2, 0, 0).Format(dayFormat), today.Format(dayFormat))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	d := &Days{Loc: loc, Now: now}
	for rows.Next() {
		var day time.Time
		var v float64
		var until time.Time
		if err := rows.Scan(&day, &v, &until); err != nil {
			return nil, err
		}
		at := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
		if !at.Before(today) {
			d.Today, d.Until = v, until
			continue
		}
		if len(d.Totals) == 0 {
			d.First = at
		}
		for d.First.AddDate(0, 0, len(d.Totals)).Before(at) {
			d.Totals = append(d.Totals, math.NaN())
		}
		d.Totals = append(d.Totals, v)
	}
	return d, rows.Err()
}

// refreshAnswer is how long an answer stands: a near date is looked at again
// more often than a far one.
func refreshAnswer(o *Outlook) time.Duration {
	if o == nil {
		return time.Hour
	}
	when := o.P10
	if when == nil {
		when = o.P50
	}
	switch {
	case when != nil && o.At != nil && when.Sub(*o.At) < 48*time.Hour:
		return 15 * time.Minute
	case o.State == OutlookLearning:
		return 6 * time.Hour
	case o.over():
		return 24 * time.Hour
	}
	return time.Hour
}

// over: the period of a total has ended, and the answer is what it came to.
func (o *Outlook) over() bool {
	return o.PeriodEnd != nil && o.At != nil && !o.At.Before(*o.PeriodEnd)
}

// OutlookNotice is an answer worth telling: a date that came close, a budget
// about to be exceeded, a value reached.
type OutlookNotice struct {
	OrgID    int
	Question Question
}

// questionsPerRun bounds the work of one pass.
const questionsPerRun = 50

// RunDue answers again the questions whose turn has come, leaving out the
// organizations in off, and returns what is worth telling. A question that
// fails is put off, and does not hold up the others.
func (a *Outlooks) RunDue(ctx context.Context, off map[int]bool) ([]OutlookNotice, error) {
	list := func(m map[int]bool) any {
		ids := make([]int, 0, len(m))
		for o := range m {
			ids = append(ids, o)
		}
		return pq.Array(ids)
	}
	qs, subjects, err := a.questions(ctx, ` WHERE q.next_run_at <= $1 AND NOT (q.org_id = ANY($2))
		AND NOT (q.meter_id IS NOT NULL AND q.org_id = ANY($3)) ORDER BY q.next_run_at LIMIT $4`,
		a.now(), list(off), list(modules.OrgsWithout(ctx, a.DB, modules.Energy)), questionsPerRun)
	if err != nil {
		return nil, err
	}
	var notices []OutlookNotice
	var failed []error
	for i := range qs {
		if ctx.Err() != nil {
			return notices, ctx.Err()
		}
		tell, err := a.refresh(ctx, &qs[i], subjects[i])
		if err != nil {
			failed = append(failed, fmt.Errorf("question %d: %w", qs[i].ID, err))
			_, _ = a.DB.ExecContext(ctx, `UPDATE forecast_questions SET next_run_at = $2 WHERE id = $1`,
				qs[i].ID, a.now().Add(30*time.Minute))
		}
		if tell {
			notices = append(notices, OutlookNotice{OrgID: qs[i].OrgID, Question: qs[i]})
		}
	}
	return notices, errors.Join(failed...)
}

// refresh answers one question again and says whether to tell.
func (a *Outlooks) refresh(ctx context.Context, q *Question, s *subject) (tell bool, err error) {
	var bad *QuestionError
	if err = a.answer(ctx, q, s); errors.As(err, &bad) {
		// What it is about has changed since: the old answer must not stand.
		q.Answer = learning(ReasonChanged, 0, nil)
	} else if err != nil {
		return false, err
	}
	tell, alerted := q.worthTelling(a.now())
	if tell && a.Quiet != nil && a.Quiet(q.OrgID) {
		tell, alerted = false, q.alerted
	}
	raw, err := json.Marshal(q.Answer)
	if err != nil {
		return false, err
	}
	// Somebody may have changed or deleted it meanwhile: then this is the
	// answer to another question.
	res, err := a.DB.ExecContext(ctx, `
		UPDATE forecast_questions SET answer = $2::jsonb, answered_at = $3, next_run_at = $4, alerted = $5
		WHERE id = $1 AND updated_at = $6`,
		q.ID, string(raw), a.now(), a.now().Add(refreshAnswer(q.Answer)), alerted, q.UpdatedAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return tell && n > 0, err
}

// worthTelling decides whether the answer deserves a notification, once per
// occurrence: alerted names the one already told, and is cleared only when the
// answer has clearly moved away, so that one that wavers does not ring twice.
func (q *Question) worthTelling(now time.Time) (tell bool, alerted string) {
	o := q.Answer
	if o.State == OutlookLearning {
		return false, q.alerted // no answer is no news
	}
	key, near, far := "", false, false
	if q.Kind == AskTotal {
		if o.PeriodStart != nil {
			key = o.PeriodStart.Format(dayFormat)
		}
		near = q.Target != nil && (o.State == OutlookReached || o.State == OutlookExpected)
		far = o.State == OutlookNotExpected
	} else {
		key = "reach"
		within := time.Duration(q.NotifyDays) * 24 * time.Hour
		near = o.State == OutlookReached ||
			(o.State == OutlookExpected && o.P50 != nil && o.P50.Sub(now) <= within)
		far = (o.State == OutlookNotExpected || o.State == OutlookUnlikely || o.State == OutlookExpected) &&
			(o.P50 == nil || o.P50.Sub(now) > within+within/2+24*time.Hour)
	}
	switch {
	case near && q.alerted != key:
		return q.Notify, key
	case far, q.Kind == AskTotal && q.alerted != key:
		return false, ""
	}
	return false, q.alerted
}

// logOutlooks reports a failed pass without stopping the others.
func logOutlooks(what string, err error) {
	if err != nil {
		log.Printf("[FORECAST] %s: %v", what, err)
	}
}
