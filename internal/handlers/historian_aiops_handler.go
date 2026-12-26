package handlers

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// AIopsHandler answers /api/aiops: figures of the historian and of the alarms
// for programs that reason about them. It only reads, within the caller's
// organization, and says what it looked at.
type AIopsHandler struct {
	db    *sql.DB
	store *history.Store
	now   func() time.Time
}

func NewAIopsHandler(db *sql.DB) *AIopsHandler {
	return &AIopsHandler{db: db, store: history.New(db), now: time.Now}
}

// aiopsPeriod is what an answer covers, on the organization's clock.
type aiopsPeriod struct {
	Timezone string `json:"timezone"`
	From     string `json:"from"`
	To       string `json:"to"`
}

type aiopsTagSummary struct {
	TagID       int    `json:"tag_id"`
	Alias       string `json:"alias"`
	DataType    string `json:"data_type"`
	Unit        string `json:"unit"`
	GatewayName string `json:"gateway_name"`
	SiteName    string `json:"site_name"`
	// Null when nothing usable was read, and for texts. The average is
	// weighted by time: of a BOOL, the share of the time it was on.
	AvgValue *float64 `json:"avg_value"`
	MinValue *float64 `json:"min_value"`
	MaxValue *float64 `json:"max_value"`
	// SampleCount is how many usable readings there were; a value that did
	// not change may have none and be known all the same.
	SampleCount int64 `json:"sample_count"`
	// Coverage is the percentage of the period with a usable value.
	Coverage *float64 `json:"coverage"`
	// The last reading: 0 good, 1 uncertain, 2 bad since LastAt (LastValue is
	// then the one before).
	LastValue   any    `json:"last_value"`
	LastQuality *int   `json:"last_quality"`
	LastAt      string `json:"last_at,omitempty"`
	HasAlarm    bool   `json:"has_alarm"`
	AlarmCount  int64  `json:"alarm_count"`
}

type aiopsOrgSummary struct {
	OrgID       int    `json:"org_id"`
	OrgName     string `json:"org_name"`
	PeriodHours int    `json:"period_hours"`
	aiopsPeriod
	Method              string            `json:"method"`
	GeneratedAt         string            `json:"generated_at"`
	ActiveAlarmsCount   int64             `json:"active_alarms_count"`
	CriticalAlarmsCount int64             `json:"critical_alarms_count"`
	TotalGatewaysCount  int64             `json:"total_gateways_count"`
	Tags                []aiopsTagSummary `json:"tags"`
}

// aiopsAnomaly is an interval that was not like the others.
type aiopsAnomaly struct {
	Bucket string `json:"bucket"` // when it begins
	Until  string `json:"until"`
	// Statistic is the one that was furthest from its usual value: average,
	// min, max or increase. Statistics are all of those over the threshold.
	Statistic  string   `json:"statistic"`
	Statistics []string `json:"statistics"`
	Value      float64  `json:"value"`
	Usual      float64  `json:"usual"` // the statistic's median in the baseline
	// ZScore is null when the baseline never moved from zero.
	ZScore    *float64 `json:"z_score"`
	Direction string   `json:"direction"`    // high or low
	At        string   `json:"at,omitempty"` // when the min or the max was reached
}

type aiopsBaseline struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Intervals are the hours known for at least half; Readings the usable
	// readings in them.
	Intervals int                 `json:"intervals"`
	Readings  int64               `json:"readings"`
	Usual     map[string]*usually `json:"usual"`
}

type aiopsAnomaliesResponse struct {
	TagID    int    `json:"tag_id"`
	TagAlias string `json:"tag_alias"`
	Unit     string `json:"unit"`
	aiopsPeriod
	// How it was worked out: each hour of the window is compared, statistic
	// by statistic, with the hours of the baseline before it.
	Method    string  `json:"method"`
	Interval  string  `json:"interval"`
	Threshold float64 `json:"threshold"`
	Intervals int     `json:"intervals"` // of the window, with a usable value
	Readings  int64   `json:"readings"`

	Baseline     aiopsBaseline  `json:"baseline"`
	AnomalyCount int            `json:"anomaly_count"`
	Anomalies    []aiopsAnomaly `json:"anomalies"`
	// Status: ok, no_data (nothing usable in the window), not_enough_data (in
	// the baseline) or not_applicable. Only "ok" with no anomalies means that
	// nothing unusual happened; Note says the rest in words.
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

type aiopsAlarmItem struct {
	Severity       string   `json:"severity"`
	TagID          int      `json:"tag_id"`
	TagAlias       string   `json:"tag_alias"`
	AlarmType      string   `json:"alarm_type"`
	Message        *string  `json:"message"`
	ValueAtTrigger *float64 `json:"value_at_trigger"`
	TriggerTime    string   `json:"trigger_time"`
	Status         string   `json:"status"`
	ClearTime      *string  `json:"clear_time"`
}

type aiopsAlarmDigest struct {
	PeriodHours int `json:"period_hours"`
	aiopsPeriod
	TotalFired  int              `json:"total_fired"`
	StillActive int              `json:"still_active"`
	Cleared     int              `json:"cleared"`
	BySeverity  map[string]int   `json:"by_severity"`
	Alarms      []aiopsAlarmItem `json:"alarms"`
	// Truncated: the alarms are the last ones, fewer than fired. The counts
	// are of all of them.
	Truncated bool `json:"truncated"`
}

const (
	aiopsTimeout = 30 * time.Second
	digestAlarms = 1000
	// summaryRows is how many rows are gone through for a tag in a summary:
	// hours where there are rollups, with the readings at the ends.
	summaryRows = 500

	anomalyThreshold = 3.5 // what is usual for a robust z-score
	leastBaseline    = 24  // hours
	halfHour         = 30 * 60 * 1000
	wholeHour        = 2 * halfHour
)

// hoursParam reads a number of hours or days, or answers 400.
func hoursParam(c *gin.Context, key string, fallback, least, most int) (int, bool) {
	raw := c.Query(key)
	if raw == "" {
		return fallback, true
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < least || v > most {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("%s must be a whole number between %d and %d", key, least, most)})
		return 0, false
	}
	return v, true
}

// aiopsOrg is the caller's organization; 0 is a global administrator's: all of
// them.
func aiopsOrg(c *gin.Context) int {
	if org := middleware.GetOrgFilterForQuery(c); org != nil {
		return *org
	}
	return 0
}

func (h *AIopsHandler) zone(ctx context.Context, org int) *time.Location {
	if org == 0 {
		return serverZone()
	}
	return orgzone.Load(ctx, h.db, org).Location(0, serverZone())
}

func periodIn(loc *time.Location, from, to time.Time) aiopsPeriod {
	return aiopsPeriod{Timezone: loc.String(), From: stamp(from, loc), To: stamp(to, loc)}
}

func stamp(t time.Time, loc *time.Location) string { return t.In(loc).Format(time.RFC3339) }

// known is a figure of the history, nil when there is none.
func known(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// GetOrgSummary handles GET /api/aiops/summary?hours=24: every tag over the
// last hours, the alarms and the gateways.
func (h *AIopsHandler) GetOrgSummary(c *gin.Context) {
	hours, ok := hoursParam(c, "hours", 24, 1, 720)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), aiopsTimeout)
	defer cancel()
	org := aiopsOrg(c)
	loc, to := h.zone(ctx, org), h.now()
	from := to.Add(-time.Duration(hours) * time.Hour)
	out := aiopsOrgSummary{
		OrgID: org, OrgName: "All Organizations", PeriodHours: hours, aiopsPeriod: periodIn(loc, from, to),
		Method: "time-weighted", GeneratedAt: stamp(to, loc),
	}
	err := h.counts(ctx, org, &out)
	if err == nil {
		out.Tags, err = h.tagSummaries(ctx, org, from, to, loc)
	}
	if err != nil {
		slog.Error("aiops summary", "org", org, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the summary"})
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *AIopsHandler) counts(ctx context.Context, org int, out *aiopsOrgSummary) error {
	if org > 0 {
		if err := h.db.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id = $1`, org).Scan(&out.OrgName); err != nil {
			return err
		}
	}
	return h.db.QueryRowContext(ctx, `
		WITH gw AS (
			SELECT g.id FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
			WHERE $1 = 0 OR s.org_id = $1
		), open AS (
			SELECT ae.severity FROM alarm_events ae JOIN tags t ON t.id = ae.tag_id JOIN gw ON gw.id = t.gateway_id
			WHERE ae.status IN ('ACTIVE', 'ACKNOWLEDGED')
		)
		SELECT (SELECT COUNT(*) FROM gw), (SELECT COUNT(*) FROM open), (SELECT COUNT(*) FROM open WHERE LOWER(severity) = 'critical')`,
		org).Scan(&out.TotalGatewaysCount, &out.ActiveAlarmsCount, &out.CriticalAlarmsCount)
}

func (h *AIopsHandler) tagSummaries(ctx context.Context, org int, from, to time.Time, loc *time.Location) ([]aiopsTagSummary, error) {
	out, err := h.listTags(ctx, org, from, to)
	if err != nil || len(out) == 0 {
		return out, err
	}
	ids, keys := make([]int, len(out)), make([]int64, len(out))
	index := make(map[int]*aiopsTagSummary, len(out))
	for i := range out {
		ids[i], keys[i], index[out[i].TagID] = out[i].TagID, int64(out[i].TagID), &out[i]
	}
	tags, _, err := h.store.Tags(ctx, history.Caller{Org: org}, ids)
	if err != nil {
		return nil, err
	}
	buckets, err := h.store.TimeInBand(ctx, tags, []history.Window{{From: from, To: to}}, nil, summaryRows)
	if err != nil {
		return nil, err
	}
	for i, t := range tags {
		b, s := &buckets[i][0], index[t.ID]
		s.Unit, s.SampleCount = t.Unit, b.Count
		s.Coverage = percent(float64(b.GoodMs), float64(to.Sub(from).Milliseconds()))
		if !t.Text() {
			s.AvgValue, s.MinValue, s.MaxValue = known(history.Average.Of(b)), known(history.Min.Of(b)), known(history.Max.Of(b))
		}
	}
	last, err := lastReadings(ctx, h.db, keys)
	if err != nil {
		return nil, err
	}
	for id, r := range last {
		s := index[id]
		s.LastValue, s.LastQuality, s.LastAt = r.Value, &r.Quality, stamp(r.At, loc)
	}
	return out, nil
}

// listTags are an organization's tags with the alarms they had in the period.
func (h *AIopsHandler) listTags(ctx context.Context, org int, from, to time.Time) ([]aiopsTagSummary, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT t.id, COALESCE(NULLIF(t.alias, ''), t.code), t.data_type, g.name, s.name, COALESCE(n.alarms, 0)
		FROM tags t
		JOIN gateways g ON t.gateway_id = g.id
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		LEFT JOIN (
			SELECT tag_id, COUNT(*) AS alarms FROM alarm_events WHERE trigger_time >= $2 AND trigger_time < $3 GROUP BY tag_id
		) n ON n.tag_id = t.id
		WHERE $1 = 0 OR s.org_id = $1
		ORDER BY t.id`, org, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []aiopsTagSummary{}
	for rows.Next() {
		var s aiopsTagSummary
		if err := rows.Scan(&s.TagID, &s.Alias, &s.DataType, &s.GatewayName, &s.SiteName, &s.AlarmCount); err != nil {
			return nil, err
		}
		s.HasAlarm = s.AlarmCount > 0
		out = append(out, s)
	}
	return out, rows.Err()
}

// usually is how a statistic behaves in the baseline: its median, and its
// spread as a standard deviation that a few odd hours do not widen.
type usually struct {
	Median float64 `json:"median"`
	Spread float64 `json:"spread"`
	sorted []float64
}

// usual works out both. The spread is the median distance from the median or,
// when more than half of the values are the same, the average one; it is not
// less than a thousandth of the median, which is not worth telling anyone.
func usual(values []float64) *usually {
	v := slices.Clone(values)
	median := middle(v)
	sum := 0.0
	for i := range v {
		v[i] = math.Abs(v[i] - median)
		sum += v[i]
	}
	spread := 1.4826 * middle(v)
	if spread == 0 {
		spread = 1.2533 * sum / float64(len(v))
	}
	return &usually{Median: median, Spread: max(spread, 1e-3*math.Abs(median)), sorted: slices.Sorted(slices.Values(values))}
}

// middle sorts v and answers its median.
func middle(v []float64) float64 {
	slices.Sort(v)
	n := len(v)
	return (v[(n-1)/2] + v[n/2]) / 2
}

// score is how many spreads v is from the median: infinite for anything else
// than a baseline that never moved.
func (u *usually) score(v float64) float64 {
	d := v - u.Median
	if d != 0 && u.Spread == 0 {
		return math.Inf(int(d / math.Abs(d)))
	}
	return d / cmp.Or(u.Spread, 1)
}

// rare reports that no more than one hour of the baseline in a hundred was as
// far out as v: a pump that starts once a day is far from its median each
// time, and nothing is wrong.
func (u *usually) rare(v float64) bool {
	below, _ := slices.BinarySearch(u.sorted, v)
	like := len(u.sorted) - below
	if v < u.Median {
		above, _ := slices.BinarySearchFunc(u.sorted, v, func(e, v float64) int {
			if e <= v {
				return -1
			}
			return 1
		})
		like = above
	}
	return like <= len(u.sorted)/100
}

// statisticsOf are the figures of an hour that can be unusual, for a kind of
// tag. A spike between two readings of a slow signal shows in the hour's
// extremes and not in its average; of a counter, what counts is how much it
// went up. A BOOL has the time it was on, whatever its two values are called;
// the numbers of other states are names, and have no average.
func statisticsOf(t *history.Tag, baseline []history.Bucket) []history.Function {
	switch {
	case t.Text() || len(t.ValueLabels) > 0 && t.DataType != "BOOL":
		return nil
	case t.Discrete():
		return []history.Function{history.Average}
	case onlyGoesUp(baseline):
		return []history.Function{history.Increase}
	}
	return []history.Function{history.Average, history.Min, history.Max}
}

// onlyGoesUp recognizes a counter: in nearly all of the hours in which it
// moved, it ended higher and had not gone up and down on the way.
func onlyGoesUp(hours []history.Bucket) bool {
	moved, up := 0, 0
	for i := range hours {
		b := &hours[i]
		if b.GoodMs == 0 || b.Max == b.Min {
			continue
		}
		moved++
		if by := history.Delta.Of(b); by > 0 && history.Increase.Of(b) <= 2*by {
			up++
		}
	}
	return moved >= leastBaseline/2 && up*20 >= moved*19
}

// GetTagAnomalies handles
// GET /api/aiops/anomalies?tag_id=5&window_hours=168&baseline_days=30: the
// hours of the window that are not like those of the days before it. The
// average, the lowest and the highest value of an hour are each compared with
// their own usual values.
func (h *AIopsHandler) GetTagAnomalies(c *gin.Context) {
	tagID, err := strconv.Atoi(c.Query("tag_id"))
	if err != nil || tagID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tag_id must be a positive whole number"})
		return
	}
	window, ok := hoursParam(c, "window_hours", 168, 1, 720)
	if !ok {
		return
	}
	days, ok := hoursParam(c, "baseline_days", 30, 7, 365)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), aiopsTimeout)
	defer cancel()
	org := aiopsOrg(c)
	tags, _, err := h.store.Tags(ctx, history.Caller{Org: org}, []int{tagID})
	if err == nil && len(tags) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "tag not found or access denied"})
		return
	}
	var out *aiopsAnomaliesResponse
	if err == nil {
		out, err = h.anomalies(ctx, tags[0], window, days)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": "there is too much history to read in time: ask for fewer baseline_days"})
		return
	}
	if err != nil {
		slog.Error("aiops anomalies", "tag", tagID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the history"})
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *AIopsHandler) anomalies(ctx context.Context, tag *history.Tag, hours, days int) (*aiopsAnomaliesResponse, error) {
	loc, to := h.zone(ctx, tag.OrgID), h.now()
	from := to.Add(-time.Duration(hours) * time.Hour)
	start := from.AddDate(0, 0, -days)
	before, err := hourly(start, from, loc)
	if err != nil {
		return nil, err
	}
	windows, err := hourly(from, to, loc)
	if err != nil {
		return nil, err
	}
	all, err := h.store.Windows(ctx, []*history.Tag{tag}, append(before, windows...), nil)
	if err != nil {
		return nil, err
	}
	baseline, current := all[0][:len(before)], all[0][len(before):]
	baseline = slices.DeleteFunc(slices.Clone(baseline), func(b history.Bucket) bool {
		return b.GoodMs < halfHour || b.End-b.Start < wholeHour
	})

	out := &aiopsAnomaliesResponse{
		TagID: tag.ID, TagAlias: tag.Name, Unit: tag.Unit, aiopsPeriod: periodIn(loc, from, to),
		Method:   "each hour's average, min and max against its own baseline: robust z-score (median, median absolute deviation) " + rareEnough,
		Interval: "1h", Threshold: anomalyThreshold,
		Baseline:  aiopsBaseline{From: stamp(start, loc), To: stamp(from, loc), Intervals: len(baseline), Usual: map[string]*usually{}},
		Anomalies: []aiopsAnomaly{}, Status: "ok",
	}
	for i := range baseline {
		out.Baseline.Readings += baseline[i].Count
	}
	for i := range current {
		out.Readings += current[i].Count
		if current[i].GoodMs > 0 {
			out.Intervals++
		}
	}
	statistics := statisticsOf(tag, baseline)
	switch {
	case len(statistics) == 0:
		out.Status, out.Note = "not_applicable", "the tag's values are texts or states: they have no usual value to be far from"
	case out.Intervals == 0:
		out.Status, out.Note = "no_data", "there is no usable value in the window: nothing can be said of it"
	case len(baseline) < leastBaseline:
		out.Status = "not_enough_data"
		out.Note = fmt.Sprintf("only %d hours are known in the %d days before the window, %d are needed", len(baseline), days, leastBaseline)
	default:
		out.find(statistics, baseline, current, loc)
	}
	return out, nil
}

const rareEnough = "over the threshold, and as far out as no more than 1% of the baseline's hours"

func hourly(from, to time.Time, loc *time.Location) ([]history.Window, error) {
	bounds, err := history.Every(time.Hour).Bounds(from, to, loc)
	if err != nil {
		return nil, err
	}
	out := make([]history.Window, len(bounds)-1)
	for i := range out {
		out[i] = history.Window{From: time.UnixMilli(bounds[i]), To: time.UnixMilli(bounds[i+1])}
	}
	return out, nil
}

// find compares every hour of the window with the baseline.
func (r *aiopsAnomaliesResponse) find(statistics []history.Function, baseline, current []history.Bucket, loc *time.Location) {
	if statistics[0] == history.Increase {
		r.Method = "how much the counter went up in each hour against its baseline: robust z-score (median, median absolute deviation) " + rareEnough
	}
	for _, f := range statistics {
		values := make([]float64, len(baseline))
		for i := range baseline {
			values[i] = f.Of(&baseline[i])
		}
		r.Baseline.Usual[string(f)] = usual(values)
	}
	for i := range current {
		b := &current[i]
		if b.GoodMs == 0 {
			continue
		}
		if a := r.judge(b, statistics, loc); a != nil {
			r.Anomalies = append(r.Anomalies, *a)
		}
	}
	r.AnomalyCount = len(r.Anomalies)
}

// partly reports a score that says nothing, because only a part of the hour is
// known: a short average is further from the usual one, the highest value is
// lower, the lowest higher, and a counter has counted less.
func partly(f history.Function, known int64, z float64) bool {
	switch f {
	case history.Average:
		return known < halfHour
	case history.Min:
		return z > 0
	}
	return z < 0
}

// judge answers what was unusual in an hour, nil when nothing was.
func (r *aiopsAnomaliesResponse) judge(b *history.Bucket, statistics []history.Function, loc *time.Location) *aiopsAnomaly {
	var a *aiopsAnomaly
	worst := 0.0
	for _, f := range statistics {
		u, v := r.Baseline.Usual[string(f)], f.Of(b)
		z := u.score(v)
		if math.IsNaN(z) || math.Abs(z) < r.Threshold || !u.rare(v) || b.GoodMs < wholeHour && partly(f, b.GoodMs, z) {
			continue
		}
		if a == nil {
			a = &aiopsAnomaly{Bucket: stamp(time.UnixMilli(b.Start), loc), Until: stamp(time.UnixMilli(b.End), loc)}
		}
		a.Statistics = append(a.Statistics, string(f))
		if math.Abs(z) <= worst {
			continue
		}
		worst = math.Abs(z)
		a.Statistic, a.Value, a.Usual, a.ZScore, a.Direction, a.At = string(f), v, u.Median, known(math.Round(z*100)/100), "high", ""
		if z < 0 {
			a.Direction = "low"
		}
		switch f {
		case history.Min:
			a.At = stamp(time.UnixMilli(b.MinAt), loc)
		case history.Max:
			a.At = stamp(time.UnixMilli(b.MaxAt), loc)
		}
	}
	return a
}

// GetAlarmDigest handles GET /api/aiops/alarms/digest?hours=24: how many
// alarms there were, by severity, and the last of them.
func (h *AIopsHandler) GetAlarmDigest(c *gin.Context) {
	hours, ok := hoursParam(c, "hours", 24, 1, 720)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), aiopsTimeout)
	defer cancel()
	org := aiopsOrg(c)
	loc, to := h.zone(ctx, org), h.now()
	from := to.Add(-time.Duration(hours) * time.Hour)
	out := aiopsAlarmDigest{
		PeriodHours: hours, aiopsPeriod: periodIn(loc, from, to),
		BySeverity: map[string]int{"info": 0, "warning": 0, "critical": 0}, Alarms: []aiopsAlarmItem{},
	}
	err := h.alarmCounts(ctx, org, from, to, &out)
	if err == nil {
		err = h.lastAlarms(ctx, org, from, to, loc, &out)
	}
	if err != nil {
		slog.Error("aiops alarm digest", "org", org, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query alarm events"})
		return
	}
	c.JSON(http.StatusOK, out)
}

// firedAlarms are an organization's alarms ($1; 0: all) from $2 to $3.
const firedAlarms = `
	FROM alarm_events ae
	JOIN tags t ON ae.tag_id = t.id
	JOIN gateways g ON t.gateway_id = g.id
	JOIN areas a ON g.area_id = a.id
	JOIN sites s ON a.site_id = s.id
	WHERE ($1 = 0 OR s.org_id = $1) AND ae.trigger_time >= $2 AND ae.trigger_time < $3`

func (h *AIopsHandler) alarmCounts(ctx context.Context, org int, from, to time.Time, out *aiopsAlarmDigest) error {
	rows, err := h.db.QueryContext(ctx, `
		SELECT LOWER(ae.severity), COUNT(*), COUNT(*) FILTER (WHERE ae.status IN ('ACTIVE', 'ACKNOWLEDGED')),
		       COUNT(*) FILTER (WHERE ae.status = 'CLEARED')`+firedAlarms+` GROUP BY 1`, org, from, to)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var severity string
		var fired, active, cleared int
		if err := rows.Scan(&severity, &fired, &active, &cleared); err != nil {
			return err
		}
		out.BySeverity[severity] = fired
		out.TotalFired, out.StillActive, out.Cleared = out.TotalFired+fired, out.StillActive+active, out.Cleared+cleared
	}
	return rows.Err()
}

func (h *AIopsHandler) lastAlarms(ctx context.Context, org int, from, to time.Time, loc *time.Location, out *aiopsAlarmDigest) error {
	rows, err := h.db.QueryContext(ctx, `
		SELECT ae.severity, ae.tag_id, COALESCE(NULLIF(t.alias, ''), t.code), ae.alarm_type, ae.message, ae.value_at_trigger,
		       ae.trigger_time, ae.status, ae.clear_time`+firedAlarms+`
		ORDER BY ae.trigger_time DESC, ae.id DESC LIMIT $4`, org, from, to, digestAlarms)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var a aiopsAlarmItem
		var fired time.Time
		var cleared sql.NullTime
		if err := rows.Scan(&a.Severity, &a.TagID, &a.TagAlias, &a.AlarmType, &a.Message, &a.ValueAtTrigger, &fired, &a.Status, &cleared); err != nil {
			return err
		}
		a.TriggerTime = stamp(fired, loc)
		if cleared.Valid {
			s := stamp(cleared.Time, loc)
			a.ClearTime = &s
		}
		out.Alarms = append(out.Alarms, a)
	}
	out.Truncated = len(out.Alarms) < out.TotalFired
	return rows.Err()
}
