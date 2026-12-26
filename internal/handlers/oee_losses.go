// Package handlers — OEE losses.
//
// The stops a line had and what they are put down to (the six big losses,
// ISO 22400-2). Nobody types them in: an hourly job takes them from what the
// platform already knows.
//
//   - a critical alarm that ended, of a tag on one of the gateways the
//     profile's tags are on: a breakdown. A profile without tags has none.
//   - a maintenance window whose title says setup, cambio or changeover: a
//     setup. The other ones are not planned production time, so no loss.
//
// The times are counted once: what is outside the planned production time is
// no loss, two alarms open together are one stop, and a stop that is a
// breakdown is not a setup too.
package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/intervals"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

const lossBreakdown = "breakdown"

// LossesHandler answers for the loss tree and the reliability (MTBF, MTTR).
type LossesHandler struct {
	db  *sql.DB
	oee *OEEHandler
}

func NewLossesHandler(db *sql.DB, oee *OEEHandler) *LossesHandler {
	return &LossesHandler{db: db, oee: oee}
}

// lossEvent is a stop as it was recorded.
type lossEvent struct {
	intervals.Span
	code, pillar, label, source, notes string
}

// events are the stops of a profile that reach into [from, to), whole.
func (h *LossesHandler) events(ctx context.Context, profile int, from, to time.Time) ([]lossEvent, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT c.code, c.loss_pillar, c.display_label, e.start_at, e.end_at, e.source, COALESCE(e.notes, '')
		FROM oee_loss_events e
		JOIN oee_loss_categories c ON c.id = e.category_id
		WHERE e.profile_id = $1 AND e.start_at < $3 AND e.end_at > $2
		ORDER BY e.start_at, e.id`, profile, from, to)
	if err != nil {
		return nil, fmt.Errorf("reading the losses: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []lossEvent
	for rows.Next() {
		var e lossEvent
		if err := rows.Scan(&e.code, &e.pillar, &e.label, &e.From, &e.To, &e.source, &e.notes); err != nil {
			return nil, fmt.Errorf("reading the losses: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// profileOf reads the profile a request about losses is about. One of
// another organization is not found. On false the response is written.
func (h *LossesHandler) profileOf(c *gin.Context, raw string) (*OEEProfile, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "profile_id required"})
		return nil, false
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid profile_id"})
		return nil, false
	}
	p, err := h.oee.profile(c.Request.Context(), id, middleware.GetOrgFilterForQuery(c))
	if err != nil {
		profileFailed(c, err)
		return nil, false
	}
	return p, true
}

// lost are the stops of a kind, those that overlap or touch as one, inside
// the planned production time.
type lost struct {
	stops   int
	minutes float64
}

// losses adds up the stops of a profile by category.
func (h *LossesHandler) losses(ctx context.Context, p *OEEProfile, from, to time.Time) (map[string]lost, error) {
	events, err := h.events(ctx, p.ID, from, to)
	if err != nil {
		return nil, err
	}
	cfg := p.config()
	planned, err := h.oee.planned(ctx, &cfg, []history.Window{{From: from, To: to}})
	if err != nil {
		return nil, err
	}
	return addLosses(events, planned), nil
}

// addLosses counts every minute of planned time once: as a breakdown first,
// then as the category that comes first by name.
func addLosses(events []lossEvent, planned []stretch) map[string]lost {
	byCode := map[string][]intervals.Span{}
	var codes []string
	for i := range events {
		code := events[i].code
		if byCode[code] == nil {
			codes = append(codes, code)
		}
		byCode[code] = append(byCode[code], events[i].Span)
	}
	slices.SortFunc(codes, func(a, b string) int {
		switch {
		case a == lossBreakdown:
			return -1
		case b == lossBreakdown:
			return 1
		}
		return strings.Compare(a, b)
	})
	out := map[string]lost{}
	taken := make([][]intervals.Span, len(planned))
	for _, code := range codes {
		var l lost
		for _, stop := range intervals.Union(byCode[code]) {
			var minutes float64
			for i := range planned {
				for _, s := range intervals.Clip([]intervals.Span{stop}, planned[i].From, planned[i].To) {
					minutes += intervals.Remaining(s.From, s.To, taken[i]).Minutes()
					taken[i] = append(taken[i], s)
				}
			}
			if minutes > 0 {
				l.stops++
				l.minutes += minutes
			}
		}
		out[code] = l
	}
	return out
}

// LossCategoryAgg is how much time a category of losses took.
type LossCategoryAgg struct {
	CategoryID     int     `json:"category_id"`
	Code           string  `json:"code"`
	Pillar         string  `json:"pillar"`
	DisplayLabel   string  `json:"display_label"`
	Color          string  `json:"color"`
	EventsCount    int     `json:"events_count"` // stops: alarms open together are one
	TotalMinutes   float64 `json:"total_minutes"`
	PercentOfTotal float64 `json:"percent_of_total"`
}

// lossCategories reads the categories.
func (h *LossesHandler) lossCategories(ctx context.Context) ([]LossCategoryAgg, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, code, loss_pillar, display_label, COALESCE(color, '') FROM oee_loss_categories ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("reading the loss categories: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []LossCategoryAgg{}
	for rows.Next() {
		var a LossCategoryAgg
		if err := rows.Scan(&a.CategoryID, &a.Code, &a.Pillar, &a.DisplayLabel, &a.Color); err != nil {
			return nil, fmt.Errorf("reading the loss categories: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// LossTree GET /api/oee/loss-tree?profile_id=&from=&to= — the categories, the
// one that took most time first.
func (h *LossesHandler) LossTree(c *gin.Context) {
	p, ok := h.profileOf(c, c.Query("profile_id"))
	if !ok {
		return
	}
	ctx := c.Request.Context()
	loc := h.oee.zoneOf(ctx, &p.OrgID)
	from, to, ok := oeeRange(c, loc)
	if !ok {
		return
	}
	cats, err := h.lossCategories(ctx)
	var by map[string]lost
	if err == nil {
		by, err = h.losses(ctx, p, from, to)
	}
	if err != nil {
		oeeFailed(c, "OEE losses", err)
		return
	}
	var total float64
	for _, l := range by {
		total += l.minutes
	}
	for i := range cats {
		l := by[cats[i].Code]
		cats[i].EventsCount, cats[i].TotalMinutes = l.stops, l.minutes
		if total > 0 {
			cats[i].PercentOfTotal = l.minutes / total * 100
		}
	}
	slices.SortStableFunc(cats, func(a, b LossCategoryAgg) int {
		switch {
		case a.TotalMinutes > b.TotalMinutes:
			return -1
		case a.TotalMinutes < b.TotalMinutes:
			return 1
		}
		return 0
	})
	c.JSON(http.StatusOK, gin.H{"tz": loc.String(), "from": from, "to": to, "categories": cats, "total_minutes": total})
}

// ReliabilityStats is how often a line breaks down and how long it takes to
// put it right. A time that is not known is null.
type ReliabilityStats struct {
	ProfileID int       `json:"profile_id"`
	TZ        string    `json:"tz"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`

	BreakdownCount int      `json:"breakdown_count"`
	TotalRunMin    *float64 `json:"total_run_min"` // null: the running time is not measured
	TotalRepairMin float64  `json:"total_repair_min"`
	MTBFMinutes    *float64 `json:"mtbf_minutes"` // null without a breakdown
	MTBFHours      *float64 `json:"mtbf_hours"`
	MTTRMinutes    *float64 `json:"mttr_minutes"`
	// Coverage is how much of the planned time it is known for whether the
	// line ran, in percent.
	Coverage *float64 `json:"coverage"`
}

// MTBFMTTR GET /api/oee/profiles/:id/reliability?from=&to= — running time and
// repair time by breakdown. Setups and short stops do not count.
func (h *LossesHandler) MTBFMTTR(c *gin.Context) {
	p, ok := h.profileOf(c, c.Param("id"))
	if !ok {
		return
	}
	ctx := c.Request.Context()
	loc := h.oee.zoneOf(ctx, &p.OrgID)
	from, to, ok := oeeRange(c, loc)
	if !ok {
		return
	}
	by, err := h.losses(ctx, p, from, to)
	var hours []HistoryRow
	if err == nil {
		hours, err = h.oee.period(ctx, loc, historyTarget{profileID: &p.ID}, bucketHour, from, to)
	}
	if err != nil {
		oeeFailed(c, "OEE losses", err)
		return
	}
	parts := make([]oeeMeasure, len(hours))
	for i := range hours {
		parts[i] = hours[i].measure
	}
	all := pool(parts)
	b := by[lossBreakdown]
	out := ReliabilityStats{ProfileID: p.ID, TZ: loc.String(), From: from, To: to, BreakdownCount: b.stops, TotalRepairMin: b.minutes}
	if all.Known > 0 {
		out.TotalRunMin, out.Coverage = &all.Run, percent(all.Known, all.Planned)
	}
	if b.stops > 0 {
		mttr := b.minutes / float64(b.stops)
		out.MTTRMinutes = &mttr
		if out.TotalRunMin != nil {
			mtbf := all.Run / float64(b.stops)
			inHours := mtbf / 60
			out.MTBFMinutes, out.MTBFHours = &mtbf, &inHours
		}
	}
	c.JSON(http.StatusOK, out)
}

// ListCategories GET /api/oee/loss-categories.
func (h *LossesHandler) ListCategories(c *gin.Context) {
	cats, err := h.lossCategories(c.Request.Context())
	if err != nil {
		oeeFailed(c, "OEE losses", err)
		return
	}
	out := make([]gin.H, 0, len(cats))
	for i := range cats {
		out = append(out, gin.H{"id": cats[i].CategoryID, "code": cats[i].Code, "pillar": cats[i].Pillar,
			"display_label": cats[i].DisplayLabel, "color": cats[i].Color})
	}
	c.JSON(http.StatusOK, out)
}

// PopulateLossEvents records the stops of the last two days (lateData) on
// every enabled profile: the critical alarms that ended, and the changeovers
// that began. Run again it writes the same rows.
func PopulateLossEvents(ctx context.Context, db *sql.DB, now time.Time) error {
	// Profiles of organizations that switched OEE off collect no losses.
	without := []int64{}
	for org := range modules.OrgsWithout(ctx, db, modules.OEE) {
		without = append(without, int64(org))
	}
	const upsert = ` ON CONFLICT (profile_id, source, source_ref) DO UPDATE SET
		category_id = EXCLUDED.category_id, start_at = EXCLUDED.start_at, end_at = EXCLUDED.end_at,
		duration_min = EXCLUDED.duration_min, notes = EXCLUDED.notes`
	since := now.Add(-lateData)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO oee_loss_events (profile_id, category_id, start_at, end_at, duration_min, source, source_ref, notes)
		SELECT p.id, k.id, e.trigger_time, e.clear_time, EXTRACT(EPOCH FROM e.clear_time - e.trigger_time) / 60, 'alarm', e.id, COALESCE(e.message, '')
		FROM alarm_events e
		JOIN tags t ON t.id = e.tag_id
		JOIN oee_profiles p ON p.enabled AND NOT (p.org_id = ANY($3)) AND t.gateway_id IN (
			SELECT x.gateway_id FROM tags x WHERE x.id IN (p.run_time_tag_id, p.produced_tag_id, p.good_tag_id))
		JOIN oee_loss_categories k ON k.code = 'breakdown'
		WHERE LOWER(e.severity) = 'critical' AND e.clear_time > e.trigger_time AND e.clear_time >= $1 AND e.clear_time <= $2`+upsert,
		since, now, pq.Array(without)); err != nil {
		return fmt.Errorf("recording the breakdowns: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO oee_loss_events (profile_id, category_id, start_at, end_at, duration_min, source, source_ref, notes)
		SELECT p.id, k.id, m.start_at, m.end_at, EXTRACT(EPOCH FROM m.end_at - m.start_at) / 60, 'maintenance', m.id, COALESCE(m.title, '')
		FROM maintenance_windows m
		JOIN oee_profiles p ON p.enabled AND NOT (p.org_id = ANY($3)) AND (m.org_id IS NULL OR m.org_id = p.org_id)
		JOIN oee_loss_categories k ON k.code = 'setup'
		WHERE m.end_at > m.start_at AND m.start_at <= $2 AND m.end_at > $1 AND LOWER(m.title) ~ $4`+upsert,
		since, now, pq.Array(without), strings.Join(setupWords, "|")); err != nil {
		return fmt.Errorf("recording the setups: %w", err)
	}
	return nil
}
