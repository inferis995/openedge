// Package handlers — custom KPIs: figures of a tag over a period, defined on
// the page and shown on the dashboard. A KPI is a tag, a function of its
// history, a period, a factor and a target.
package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/memo"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// CustomKPIsHandler answers /api/custom-kpis and gives the dashboard its
// figures.
type CustomKPIsHandler struct {
	db    *sql.DB
	store *history.Store
	now   func() time.Time
	// figures keeps each organization's (0: every one) for a few seconds:
	// they read weeks of history, and every open dashboard asks for them.
	figures memo.Cache[int, map[int]*KPIFigure]
}

func NewCustomKPIsHandler(db *sql.DB) *CustomKPIsHandler {
	ttl := overviewTTL()
	return &CustomKPIsHandler{
		db: db, store: history.New(db), now: time.Now,
		figures: memo.Cache[int, map[int]*KPIFigure]{TTL: ttl, Stale: 5 * ttl},
	}
}

// The periods of a KPI: the last WindowMinutes, or the day, the week (from
// Monday) or the month up to now, on the organization's clock.
const (
	periodRolling = "rolling"
	periodDay     = "day"
	periodWeek    = "week"
	periodMonth   = "month"
)

// maxKPIWindow is the longest rolling window: a year.
const maxKPIWindow = 366 * 24 * 60

// kpiFunctions is what each aggregation is of the tag's history. "sum" and
// "last" are worked out in kpiValue.
var kpiFunctions = map[string]history.Function{
	"avg":      history.Average, // weighted by time
	"min":      history.Min,
	"max":      history.Max,
	"last":     history.Last,          // the value now
	"count":    history.Count,         // good readings
	"sum":      history.SampleAverage, // of the readings
	"delta":    history.Delta,         // now less the start
	"increase": history.Increase,      // of a counter, resets included
	"integral": history.Integral,      // value × hours
}

const kpiAggregations = "avg, sum, min, max, last, count, delta, increase, integral"

// CustomKPI is a definition, with what it is worth now.
type CustomKPI struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	TagID       int    `json:"tag_id"`
	TagAlias    string `json:"tag_alias,omitempty"`
	Aggregation string `json:"aggregation"`
	Period      string `json:"period"`
	// WindowMinutes is the length of a rolling period.
	WindowMinutes int      `json:"window_minutes"`
	Unit          string   `json:"unit"`
	Multiplier    float64  `json:"multiplier"`
	GoodWhen      string   `json:"good_when"`
	TargetValue   *float64 `json:"target_value,omitempty"`
	Active        bool     `json:"active"`
	// Current is left out of a KPI that is not active.
	Current *KPIFigure `json:"current,omitempty"`

	orgID int
}

// KPIFigure is what a KPI is worth over its period.
type KPIFigure struct {
	// Value is null when nothing is known of the period: Note says why.
	Value *float64 `json:"value"`
	// Previous is the same stretch one period before, DeltaPct the difference
	// from it; null when there is nothing to compare with, or less than half
	// as much is known of it.
	Previous *float64  `json:"previous"`
	DeltaPct *float64  `json:"delta_pct"`
	Unit     string    `json:"unit"`
	Decimals int       `json:"decimals"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	// Coverage is the percentage of the period with a usable value.
	Coverage *float64 `json:"coverage"`
	// Note: no_data (nothing was read in the period), offline (the tag has no
	// usable value now, or had none in the whole period), error.
	Note string `json:"note,omitempty"`

	comparable bool // enough is known of the previous stretch
}

// The reasons a KPI has no value.
const (
	kpiNoData  = "no_data"
	kpiOffline = "offline"
	kpiError   = "error"
)

// CreateCustomKPIRequest is the body of POST and PUT.
type CreateCustomKPIRequest struct {
	Name          string   `json:"name" binding:"required"`
	TagID         int      `json:"tag_id" binding:"required"`
	Aggregation   string   `json:"aggregation" binding:"required"`
	Period        string   `json:"period"`
	WindowMinutes int      `json:"window_minutes"`
	Unit          string   `json:"unit"`
	Multiplier    *float64 `json:"multiplier"`
	GoodWhen      string   `json:"good_when"`
	TargetValue   *float64 `json:"target_value"`
	Active        *bool    `json:"active"`
}

// check fills in what was left out and refuses what cannot be worked out.
func (r *CreateCustomKPIRequest) check() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return errMsg("name is required")
	}
	if _, ok := kpiFunctions[r.Aggregation]; !ok {
		return errMsg("aggregation must be one of: " + kpiAggregations)
	}
	switch r.Period {
	case "":
		r.Period = periodRolling
	case periodRolling, periodDay, periodWeek, periodMonth:
	default:
		return errMsg("period must be rolling, day, week or month")
	}
	if r.WindowMinutes < 0 || r.WindowMinutes > maxKPIWindow {
		return fmt.Errorf("window_minutes must be between 1 and %d", maxKPIWindow)
	}
	if r.WindowMinutes == 0 {
		r.WindowMinutes = 24 * 60
	}
	switch r.GoodWhen {
	case "":
		r.GoodWhen = "up"
	case "up", "down":
	default:
		return errMsg("good_when must be 'up' or 'down'")
	}
	if r.Multiplier == nil {
		one := 1.0
		r.Multiplier = &one
	}
	if *r.Multiplier == 0 {
		return errMsg("multiplier cannot be zero")
	}
	if r.Active == nil {
		yes := true
		r.Active = &yes
	}
	return nil
}

// List answers the KPIs on the tags of the caller's organization.
func (h *CustomKPIsHandler) List(c *gin.Context) {
	sc := dashScopeOf(c)
	defs, err := h.definitions(c.Request.Context(), sc, false)
	if err == nil {
		var figures map[int]*KPIFigure
		if figures, err = h.evaluate(c.Request.Context(), sc); err == nil {
			for i := range defs {
				defs[i].Current = figures[defs[i].ID]
			}
		}
	}
	if err != nil {
		slog.Error("custom KPIs", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list custom KPIs"})
		return
	}
	c.JSON(http.StatusOK, defs)
}

func (h *CustomKPIsHandler) definitions(ctx context.Context, sc dashScope, active bool) ([]CustomKPI, error) {
	//nolint:gosec // the scope's conditions are of constants and integers
	rows, err := h.db.QueryContext(ctx, `
		SELECT k.id, k.name, k.tag_id, COALESCE(NULLIF(t.alias, ''), t.code), k.aggregation, k.period, k.window_minutes,
		       COALESCE(k.unit, ''), COALESCE(k.multiplier, 1), COALESCE(k.good_when, 'up'), k.target_value, k.active, s.org_id
		FROM custom_kpis k
		JOIN tags t ON t.id = k.tag_id
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE (k.active OR NOT $1) AND `+sc.orgCol("s.org_id")+` AND `+sc.plant.Areas("a.id")+`
		ORDER BY k.name, k.id`, active)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CustomKPI{}
	for rows.Next() {
		var k CustomKPI
		if err := rows.Scan(&k.ID, &k.Name, &k.TagID, &k.TagAlias, &k.Aggregation, &k.Period, &k.WindowMinutes,
			&k.Unit, &k.Multiplier, &k.GoodWhen, &k.TargetValue, &k.Active, &k.orgID); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// bind reads and checks the body and its tag. It answers what is wrong itself.
func (h *CustomKPIsHandler) bind(c *gin.Context) (*CreateCustomKPIRequest, *history.Tag, bool) {
	var req CreateCustomKPIRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, nil, false
	}
	if err := req.check(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, nil, false
	}
	// A KPI on another organization's tag would show that organization's data.
	tags, _, err := h.store.Tags(c.Request.Context(), history.Caller{Org: dashScopeOf(c).org}, []int{req.TagID})
	if err != nil {
		slog.Error("custom KPIs: reading the tag", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
		return nil, nil, false
	}
	if len(tags) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tag not found"})
		return nil, nil, false
	}
	if tags[0].Text() && req.Aggregation != "count" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the tag's values are texts: they can only be counted (count)", "code": "text_tag"})
		return nil, nil, false
	}
	return &req, tags[0], true
}

// changed forgets the figures a change makes wrong.
func (h *CustomKPIsHandler) changed(org int) {
	h.figures.Forget(org)
	h.figures.Forget(0)
}

// save writes a definition: a new one when id is 0. Within an organization a
// name is one KPI's; it answers 0 rows when another has it.
func (h *CustomKPIsHandler) save(c *gin.Context, id int, query string, args ...any) (int, bool) {
	req, tag, ok := h.bind(c)
	if !ok {
		return 0, false
	}
	ctx := c.Request.Context()
	own := dashScope{org: tag.OrgID}
	var taken bool
	if err := h.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM custom_kpis WHERE lower(name) = lower($1) AND id <> $2 AND `+own.tags("tag_id")+`)`,
		req.Name, id).Scan(&taken); err != nil {
		slog.Error("custom KPIs: checking the name", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
		return 0, false
	}
	if taken {
		c.JSON(http.StatusConflict, gin.H{"error": "there is already a KPI with this name", "code": "name_taken"})
		return 0, false
	}
	args = append([]any{req.Name, req.TagID, req.Aggregation, req.Period, req.WindowMinutes, strings.TrimSpace(req.Unit),
		*req.Multiplier, req.GoodWhen, req.TargetValue, *req.Active}, args...)
	err := h.db.QueryRowContext(ctx, query, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Custom KPI not found"})
		return 0, false
	}
	if err != nil {
		slog.Error("custom KPIs: saving", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save the KPI"})
		return 0, false
	}
	h.changed(tag.OrgID)
	return id, true
}

// Create adds a KPI.
func (h *CustomKPIsHandler) Create(c *gin.Context) {
	if id, ok := h.save(c, 0, `
		INSERT INTO custom_kpis (name, tag_id, aggregation, period, window_minutes, unit, multiplier, good_when, target_value, active)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`); ok {
		c.JSON(http.StatusCreated, gin.H{"id": id})
	}
}

// Update replaces a KPI.
func (h *CustomKPIsHandler) Update(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid id"})
		return
	}
	if _, ok := h.save(c, id, `
		UPDATE custom_kpis SET name = $1, tag_id = $2, aggregation = $3, period = $4, window_minutes = $5, unit = $6, multiplier = $7,
		                       good_when = $8, target_value = $9, active = $10
		WHERE id = $11 AND `+dashScopeOf(c).tags("tag_id")+` RETURNING id`, id); ok {
		c.JSON(http.StatusOK, gin.H{"message": "Custom KPI updated"})
	}
}

// Delete removes a KPI.
func (h *CustomKPIsHandler) Delete(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid id"})
		return
	}
	sc := dashScopeOf(c)
	//nolint:gosec // the scope's conditions are of constants and integers
	res, err := h.db.ExecContext(c.Request.Context(), `DELETE FROM custom_kpis WHERE id = $1 AND `+sc.tags("tag_id"), id)
	if err != nil {
		slog.Error("custom KPIs: deleting", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Custom KPI not found"})
		return
	}
	h.changed(max(sc.org, 0))
	c.Status(http.StatusNoContent)
}

// widgets are the active KPIs as the dashboard shows them.
func (h *CustomKPIsHandler) widgets(ctx context.Context, sc dashScope) ([]KPIWidget, error) {
	defs, err := h.definitions(ctx, sc, true)
	if err != nil {
		return nil, err
	}
	figures, err := h.evaluate(ctx, sc)
	if err != nil {
		return nil, err
	}
	out := make([]KPIWidget, 0, len(defs))
	for i := range defs {
		k := &defs[i]
		w := KPIWidget{Key: "custom_" + strconv.Itoa(k.ID), Label: k.Name, Unit: k.Unit, GoodWhen: k.GoodWhen, Trend: "flat", Target: k.TargetValue}
		if f := figures[k.ID]; f != nil {
			w.Value, w.DeltaPct, w.Unit, w.Decimals, w.Note, w.Coverage = f.Value, f.DeltaPct, f.Unit, &f.Decimals, f.Note, f.Coverage
			w.From, w.To = &f.From, &f.To
			if f.comparable {
				w.Trend = trendOf(f.Value, f.Previous)
			}
		}
		w.judge()
		out = append(out, w)
	}
	return out, nil
}

// evaluate works out the active KPIs of a scope, by id. One that cannot be
// read says so and does not keep the others back. They are the whole
// organization's, kept for everyone: who may see which is up to definitions.
func (h *CustomKPIsHandler) evaluate(asked context.Context, sc dashScope) (map[int]*KPIFigure, error) {
	sc.plant = nil
	return h.figures.Get(sc.org, func() (map[int]*KPIFigure, error) {
		// It is for everyone who asks meanwhile, whoever came first.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(asked), 30*time.Second)
		defer cancel()
		defs, err := h.definitions(ctx, sc, true)
		if err != nil || len(defs) == 0 {
			return map[int]*KPIFigure{}, err
		}
		ids := make([]int, len(defs))
		for i := range defs {
			ids[i] = defs[i].TagID
		}
		tags, _, err := h.store.Tags(ctx, history.Caller{Org: sc.org}, ids)
		if err != nil {
			return nil, err
		}
		byID := make(map[int]*history.Tag, len(tags))
		zones := map[int]*time.Location{}
		for _, t := range tags {
			byID[t.ID] = t
			if zones[t.OrgID] == nil {
				zones[t.OrgID] = orgzone.Load(ctx, h.db, t.OrgID).Location(0, serverZone())
			}
		}
		// Of a tag deleted in the meantime there is nothing to work out.
		var of []*history.Tag
		var kpis []*CustomKPI
		for i := range defs {
			if t := byID[defs[i].TagID]; t != nil {
				of, kpis = append(of, t), append(kpis, &defs[i])
			}
		}
		out := make([]*KPIFigure, len(kpis))
		if err := history.Each(ctx, of, func(ctx context.Context, i int, t *history.Tag) error {
			out[i] = h.figure(ctx, kpis[i], t, zones[t.OrgID])
			return nil
		}); err != nil {
			return nil, err
		}
		figures := make(map[int]*KPIFigure, len(out))
		for i, f := range out {
			figures[kpis[i].ID] = f
		}
		return figures, nil
	})
}

// figure works out one KPI.
func (h *CustomKPIsHandler) figure(ctx context.Context, k *CustomKPI, tag *history.Tag, loc *time.Location) *KPIFigure {
	now, before := k.periods(h.now().In(loc))
	f := &KPIFigure{Unit: k.Unit, Decimals: k.decimals(tag), From: now.From, To: now.To}
	fn := kpiFunctions[k.Aggregation]
	if f.Unit == "" && k.Multiplier == 1 {
		f.Unit = fn.Unit(tag.Unit)
	}
	windows := []history.Window{now, before}
	if fn == history.Last {
		// The value at an instant: one that is not known then is not the one
		// there was before.
		windows = []history.Window{instant(now.To), instant(now.From)}
	}
	b, err := h.store.Windows(ctx, []*history.Tag{tag}, windows, nil)
	if err != nil {
		slog.Error("custom KPIs: reading the history", "kpi", k.ID, "tag", tag.ID, "error", err)
		f.Note = kpiError
		return f
	}
	cur, prev := &b[0][0], &b[0][1]
	if fn == history.Increase && cur.BadMs+prev.BadMs > 0 {
		m, err := h.store.Meters(ctx, []*history.Tag{tag}, windows, nil)
		if err != nil {
			slog.Error("custom KPIs: reading the counter", "kpi", k.ID, "tag", tag.ID, "error", err)
			f.Note = kpiError
			return f
		}
		account(cur, &m[0][0])
		account(prev, &m[0][1])
	}
	f.Value, f.Previous = k.value(fn, cur), k.value(fn, prev)
	// Else it would be the gaps that are compared.
	if f.comparable = 2*prev.GoodMs >= cur.GoodMs; f.comparable {
		f.DeltaPct = deltaPct(f.Value, f.Previous)
	}
	if fn != history.Last {
		f.Coverage = percent(float64(cur.GoodMs), float64(now.To.Sub(now.From).Milliseconds()))
	}
	switch {
	case f.Value != nil && (fn != history.Count || cur.GoodMs > 0):
	case cur.BadMs > 0:
		f.Note = kpiOffline
	default:
		f.Note = kpiNoData
	}
	return f
}

// account puts in a bucket what the counter counted while it could not be
// read, as the energy and the reports do.
func account(b *history.Bucket, m *history.Meter) {
	if m.CoveredMs() <= 0 {
		return
	}
	b.Counter, b.GoodMs, b.BadMs = m.Increase, m.CoveredMs(), b.BadMs-m.AcrossMs
}

// decimals is how many the figure is written with: those of the tag, and none
// where whole numbers make a whole number.
func (k *CustomKPI) decimals(tag *history.Tag) int {
	whole := tag.DataType != "REAL" && tag.DataType != "LREAL" && tag.RangeMin == nil
	switch k.Aggregation {
	case "count":
		whole = true
	case "avg", "integral":
		whole = false
	}
	if whole && k.Multiplier == math.Trunc(k.Multiplier) {
		return 0
	}
	return tag.Decimals
}

// value is the function of a stretch of history, times the KPI's factor; nil
// when nothing is known.
func (k *CustomKPI) value(fn history.Function, b *history.Bucket) *float64 {
	v := fn.Of(b)
	switch {
	case k.Aggregation != "sum":
	case b.Count > 0:
		v *= float64(b.Count)
	case b.GoodMs > 0:
		v = 0 // a value is held: there were no readings to add up
	}
	if v *= k.Multiplier; math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// periods are the KPI's period up to now, on the clock of now, and the one it
// is compared with: the same stretch one period before.
func (k *CustomKPI) periods(now time.Time) (cur, prev history.Window) {
	y, m, d := now.Date()
	start := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, now.Location()) }
	same := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), now.Location())
	}
	var from, prevFrom, prevTo time.Time
	switch k.Period {
	case periodDay:
		from, prevFrom, prevTo = start(y, m, d), start(y, m, d-1), same(y, m, d-1)
	case periodWeek:
		monday := d - (int(now.Weekday())+6)%7
		from, prevFrom, prevTo = start(y, m, monday), start(y, m, monday-7), same(y, m, d-7)
	case periodMonth:
		from, prevFrom, prevTo = start(y, m, 1), start(y, m-1, 1), same(y, m-1, d)
	default:
		length := time.Duration(k.WindowMinutes) * time.Minute
		from = now.Add(-length)
		prevFrom, prevTo = from.Add(-length), from
	}
	if prevTo.After(from) { // the 31st, after a month of 30 days
		prevTo = from
	}
	return stretchOf(from, now), stretchOf(prevFrom, prevTo)
}

// stretchOf is a window that is never empty: a period that has just begun
// lasts a second.
func stretchOf(from, to time.Time) history.Window {
	if least := from.Add(time.Second); to.Before(least) {
		to = least
	}
	return history.Window{From: from, To: to}
}

// instant is the window in which to look for the value at a time.
func instant(at time.Time) history.Window {
	return history.Window{From: at.Add(-time.Second), To: at}
}

// deltaPct is how much v differs from the one before, in percent of it; nil
// when either is missing, or when the one before is zero.
func deltaPct(v, before *float64) *float64 {
	if v == nil || before == nil || *before == 0 {
		return nil
	}
	d := (*v - *before) / math.Abs(*before) * 100
	if math.IsInf(d, 0) {
		return nil
	}
	return &d
}
