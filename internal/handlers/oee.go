// Package handlers — OEE (Overall Equipment Effectiveness, ISO 22400).
//
// How it is worked out is in oee_compute.go; what it is worked out from is a
// profile: a line, a machine or a department, with its tags, its window and
// its target (oee_profiles.go). An organization without profiles may still
// have one figure, from the platform's oee_* settings (legacyConfigFor).
package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/memo"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// OEEHandler answers /api/oee*.
type OEEHandler struct {
	db    *sql.DB
	store *history.Store
	// current keeps each organization's lines a few seconds: they read every
	// line's window of history, and a plant's dashboards, kiosks and panels
	// all poll them.
	current memo.Cache[int, *linesNow]
	// trends keeps the last seven days the same way, by organization (0:
	// every one) and profile (0: all of them).
	trends memo.Cache[[2]int, []OEEHistoryPoint]
}

// overviewTTL is how long an overview is answered again: the window it
// covers is hours long, the screens refresh every 30 s. For five times as
// long after that it is still answered while a new one is computed, so a
// screen never waits for it.
// OPENEDGE_OEE_OVERVIEW_TTL changes it (0: computed at every request).
func overviewTTL() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("OPENEDGE_OEE_OVERVIEW_TTL")); err == nil && d >= 0 {
		return d
	}
	return 10 * time.Second
}

func NewOEEHandler(db *sql.DB) *OEEHandler {
	ttl := overviewTTL()
	return &OEEHandler{
		db: db, store: history.New(db),
		current: memo.Cache[int, *linesNow]{TTL: ttl, Stale: 5 * ttl},
		trends:  memo.Cache[[2]int, []OEEHistoryPoint]{TTL: 3 * ttl, Stale: 30 * ttl},
	}
}

// oeeConfig is what an OEE is worked out from. Tag ids are 0 when not set.
type oeeConfig struct {
	ProfileID int // 0: the platform's settings
	WindowMin int
	Target    float64 // the OEE aimed at, in percent; 0: none

	RunTimeTagID  int
	RunFrom       *float64 // the run tag's values that mean running (running)
	RunTo         *float64
	ProducedTagID int
	GoodTagID     int
	TargetPPH     float64 // pieces an hour while running

	RespectShifts      bool // time outside the shifts is not planned
	RespectMaintenance bool // nor are maintenance and planned stops
	// OrgID is whose shifts and tags they are. 0 for the platform's settings
	// when there are several organizations: every shift counts.
	OrgID int
	// The line, when it is named: what counts as its stops when there is no
	// run tag. 0: not set.
	AreaID    int
	GatewayID int
	// AvailabilityMode is what tells a stop without a run tag: "values" (the
	// tags out of their usual band, the default) or "alarms".
	AvailabilityMode string
}

// OEESnapshot is the OEE of a line, or of several, over a window. A figure
// that is not known is null.
type OEESnapshot struct {
	OEE          *float64 `json:"oee"`
	Availability *float64 `json:"availability"`
	Performance  *float64 `json:"performance"`
	Quality      *float64 `json:"quality"`

	// Where each comes from: tag, values, alarms, rollup, none (nothing is
	// set to measure it with) or no-data (something is, and it says nothing
	// of this window).
	AvailabilitySource string `json:"availability_source"`
	PerformanceSource  string `json:"performance_source"`
	QualitySource      string `json:"quality_source"`
	// Missing are the factors that are not in the OEE.
	Missing []string `json:"missing"`
	// Notes: good_exceeds_produced, above_target, run_time_not_measured.
	Notes []string `json:"notes"`

	WindowMinutes int      `json:"window_minutes"`
	Target        *float64 `json:"target,omitempty"`
	// PlannedMinutes is the planned production time in the window. Unplanned:
	// there is none — a day with no shift — and no OEE.
	PlannedMinutes float64 `json:"planned_minutes"`
	Unplanned      bool    `json:"unplanned,omitempty"`
	// KnownMinutes is how much of the planned time it is known for whether
	// the line ran, RunMinutes and DowntimeMinutes how it was spent.
	// Coverage is the known time in percent of the planned one, null when
	// nothing measures the running time.
	KnownMinutes    float64  `json:"known_minutes"`
	RunMinutes      float64  `json:"run_minutes"`
	DowntimeMinutes float64  `json:"downtime_minutes"`
	Coverage        *float64 `json:"coverage"`

	PiecesProduced *float64 `json:"pieces_produced"`
	PiecesGood     *float64 `json:"pieces_good"`
	// PiecesChecked are the produced pieces it is known how many were good
	// of, which the quality is about: with several lines, or a counter that
	// was away, not all of them.
	PiecesChecked       *float64 `json:"pieces_checked"`
	TargetPiecesPerHour float64  `json:"target_pieces_per_hour,omitempty"`
}

// OEEProfileSnapshot is a profile and its OEE.
type OEEProfileSnapshot struct {
	ProfileID   int         `json:"profile_id"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	AreaID      *int        `json:"area_id,omitempty"`
	AreaName    string      `json:"area_name,omitempty"`
	Enabled     bool        `json:"enabled"`
	Snapshot    OEESnapshot `json:"snapshot"`
}

// OEEOverview is the answer of /api/oee: the profiles and all of them
// together (mode "profiles"), or the one figure of the platform's settings
// (mode "legacy"; none for an organization they are not of).
type OEEOverview struct {
	Mode     string               `json:"mode"`
	Profiles []OEEProfileSnapshot `json:"profiles,omitempty"`
	Rollup   *OEESnapshot         `json:"rollup,omitempty"`
	Legacy   *OEESnapshot         `json:"legacy,omitempty"`
}

// oeeOrg is the organization filter for an OEE request: the caller's, or nil
// (every organization) for the global admin with none selected.
func oeeOrg(c *gin.Context) *int {
	if org, ok := middleware.GetOrganizationID(c); ok {
		return &org
	}
	if middleware.IsGlobalAdmin(c) {
		return nil
	}
	none := -1
	return &none
}

// orgKey is an organization filter as the key of a cache: 0 is every
// organization, which is not the filter that matches none (oeeOrg).
func orgKey(org *int) int {
	if org == nil {
		return 0
	}
	return *org
}

// oeeFailed answers a request that could not be worked out, with the reason.
func oeeFailed(c *gin.Context, what string, err error) {
	log.Printf("[OEE] %s: %v", what, err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": what + ": " + err.Error()})
}

// linesNow is what every line of an organization is doing.
type linesNow struct {
	profiles []OEEProfile
	measures []oeeMeasure
	legacy   *OEESnapshot
}

// linesOf works out every line of an organization over its window ending
// now, once for everyone asking at the same moment: not with the context of
// the first one, who may leave.
func (h *OEEHandler) linesOf(org *int) (*linesNow, error) {
	return h.current.Get(orgKey(org), func() (*linesNow, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return h.measureLines(ctx, org, time.Now())
	})
}

// linesFor are those of them an account sees: an account limited to some sites
// or areas has the lines that are all in there, and not the platform's figure.
func (h *OEEHandler) linesFor(ctx context.Context, org *int, plant *plantscope.Scope) (*linesNow, error) {
	now, err := h.linesOf(org)
	if err != nil || !plant.Limited() {
		return now, err
	}
	profiles, err := h.enabledProfiles(ctx, org, plant)
	if err != nil {
		return nil, err
	}
	mine := make(map[int]bool, len(profiles))
	for i := range profiles {
		mine[profiles[i].ID] = true
	}
	out := &linesNow{}
	for i := range now.profiles {
		if mine[now.profiles[i].ID] {
			out.profiles = append(out.profiles, now.profiles[i])
			out.measures = append(out.measures, now.measures[i])
		}
	}
	return out, nil
}

func (h *OEEHandler) measureLines(ctx context.Context, org *int, now time.Time) (*linesNow, error) {
	profiles, err := h.enabledProfiles(ctx, org, nil)
	if err != nil {
		return nil, err
	}
	out := &linesNow{profiles: profiles, measures: make([]oeeMeasure, len(profiles))}
	if len(profiles) == 0 {
		cfg, legacyErr := h.legacyConfigFor(ctx, org)
		if legacyErr != nil || cfg == nil {
			return out, legacyErr
		}
		m, measureErr := h.oeeAt(ctx, cfg, now)
		if measureErr != nil {
			return nil, measureErr
		}
		s := cfg.live(&m)
		out.legacy = &s
		return out, nil
	}
	for i := range profiles {
		cfg := profiles[i].config()
		if out.measures[i], err = h.oeeAt(ctx, &cfg, now); err != nil {
			return nil, fmt.Errorf("%s: %w", profiles[i].Name, err)
		}
	}
	return out, nil
}

// together is what the lines do taken as one.
func (now *linesNow) together() OEESnapshot {
	all := lines(now.measures)
	s := all.snapshot()
	s.WindowMinutes, s.Target = now.aim()
	return s
}

// aim is what all the lines together are held to: the window they share, 0
// when each has its own, and their targets, each weighing as much as the time
// planned for the line. When every line is on target, so are they together.
func (now *linesNow) aim() (window int, target *float64) {
	var sum, weights, plain float64
	n := 0
	for i := range now.profiles {
		p := &now.profiles[i]
		if i == 0 {
			window = p.WindowMinutes
		} else if window != p.WindowMinutes {
			window = 0
		}
		if p.TargetOEE <= 0 {
			continue
		}
		n++
		plain += p.TargetOEE
		sum += p.TargetOEE * now.measures[i].Planned
		weights += now.measures[i].Planned
	}
	switch {
	case weights > 0:
		sum /= weights
	case n > 0:
		sum = plain / float64(n)
	default:
		return window, nil
	}
	return window, &sum
}

// Snapshot GET /api/oee — every line now, and all of them together.
func (h *OEEHandler) Snapshot(c *gin.Context) {
	ov, err := h.overviewFor(c.Request.Context(), oeeOrg(c), plantscope.From(c))
	if err != nil {
		oeeFailed(c, "OEE", err)
		return
	}
	c.JSON(http.StatusOK, ov)
}

func (h *OEEHandler) overviewFor(ctx context.Context, org *int, plant *plantscope.Scope) (OEEOverview, error) {
	now, err := h.linesFor(ctx, org, plant)
	if err != nil {
		return OEEOverview{}, err
	}
	if len(now.profiles) == 0 {
		return OEEOverview{Mode: "legacy", Legacy: now.legacy}, nil
	}
	out := OEEOverview{Mode: "profiles"}
	for i := range now.profiles {
		p := &now.profiles[i]
		cfg := p.config()
		out.Profiles = append(out.Profiles, OEEProfileSnapshot{
			ProfileID: p.ID, Name: p.Name, Description: p.Description,
			AreaID: p.AreaID, AreaName: p.AreaName, Enabled: p.Enabled,
			Snapshot: cfg.live(&now.measures[i]),
		})
	}
	rollup := now.together()
	out.Rollup = &rollup
	return out, nil
}

// OEEHistoryPoint is one day of a trend.
type OEEHistoryPoint struct {
	// Bucket is when the day begins, Date which one it is, both on the
	// plant's clock.
	Bucket time.Time `json:"bucket"`
	Date   string    `json:"date"`
	OEE    *float64  `json:"oee"` // null: not known, or Unplanned
	// Unplanned: no planned production that day.
	Unplanned bool     `json:"unplanned,omitempty"`
	Coverage  *float64 `json:"coverage"`
}

// trendDays is how many days a trend covers, today included.
const trendDays = 7

// History GET /api/oee/history — the OEE of each of the last seven days, all
// the lines together.
func (h *OEEHandler) History(c *gin.Context) {
	org, plant := oeeOrg(c), plantscope.From(c)
	work := func() ([]OEEHistoryPoint, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return h.trendOfAll(ctx, org, plant, time.Now())
	}
	var out []OEEHistoryPoint
	var err error
	if plant.Limited() { // not everybody's figure
		out, err = work()
	} else {
		out, err = h.trends.Get([2]int{orgKey(org), 0}, work)
	}
	if err != nil {
		oeeFailed(c, "OEE trend", err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *OEEHandler) trendOfAll(ctx context.Context, org *int, plant *plantscope.Scope, now time.Time) ([]OEEHistoryPoint, error) {
	profiles, err := h.enabledProfiles(ctx, org, plant)
	if err != nil {
		return nil, err
	}
	cfgs := make([]oeeConfig, 0, len(profiles)+1)
	for i := range profiles {
		cfgs = append(cfgs, profiles[i].config())
	}
	if len(cfgs) == 0 && !plant.Limited() {
		cfg, err := h.legacyConfigFor(ctx, org)
		if err != nil {
			return nil, err
		}
		if cfg != nil {
			cfgs = append(cfgs, *cfg)
		}
	}
	zone := 0
	if org != nil && *org > 0 {
		zone = *org
	}
	return h.trend(ctx, cfgs, zone, now)
}

// ProfileHistory GET /api/oee/profiles/:id/history — the same of one line.
func (h *OEEHandler) ProfileHistory(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	p, err := h.profile(c.Request.Context(), id, middleware.GetOrgFilterForQuery(c))
	if err != nil {
		profileFailed(c, err)
		return
	}
	out, err := h.trends.Get([2]int{p.OrgID, p.ID}, func() ([]OEEHistoryPoint, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return h.trend(ctx, []oeeConfig{p.config()}, p.OrgID, time.Now())
	})
	if err != nil {
		oeeFailed(c, "OEE trend", err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// trend is the last days of some lines together, on the clock of org: the
// days that ended from the history when they are in it, the others measured.
func (h *OEEHandler) trend(ctx context.Context, cfgs []oeeConfig, org int, now time.Time) ([]OEEHistoryPoint, error) {
	days := lastDays(now.In(h.zone(ctx, org)), trendDays)
	byDay := make([][]oeeMeasure, len(days))
	for i := range cfgs {
		m, err := h.days(ctx, &cfgs[i], days, now)
		if err != nil {
			return nil, err
		}
		for d := range m {
			byDay[d] = append(byDay[d], m[d])
		}
	}
	out := make([]OEEHistoryPoint, len(days))
	for d := range days {
		out[d] = OEEHistoryPoint{Bucket: days[d].From, Date: days[d].From.Format(time.DateOnly)}
		if len(cfgs) == 0 {
			continue
		}
		all := lines(byDay[d])
		s := all.snapshot()
		out[d].OEE, out[d].Unplanned, out[d].Coverage = s.OEE, s.Unplanned, s.Coverage
	}
	return out, nil
}

// lastDays are the last n days on now's clock, the last one the day now is in.
func lastDays(now time.Time, n int) []history.Window {
	out := make([]history.Window, n)
	for i := range out {
		d := now.Day() - n + 1 + i
		out[i] = history.Window{
			From: time.Date(now.Year(), now.Month(), d, 0, 0, 0, 0, now.Location()),
			To:   time.Date(now.Year(), now.Month(), d+1, 0, 0, 0, 0, now.Location()),
		}
	}
	return out
}

// days is what a line did in each of some days.
func (h *OEEHandler) days(ctx context.Context, cfg *oeeConfig, days []history.Window, now time.Time) ([]oeeMeasure, error) {
	stored := map[int64]oeeMeasure{}
	if cfg.ProfileID > 0 {
		var err error
		if stored, err = h.storedDays(ctx, cfg.ProfileID, days[0].From, days[len(days)-1].To); err != nil {
			return nil, err
		}
	}
	out := make([]oeeMeasure, len(days))
	var missing []history.Window
	var at []int
	for i, d := range days {
		if m, ok := stored[d.From.UnixMilli()]; ok && !d.To.After(now) {
			out[i] = m
			continue
		}
		missing, at = append(missing, d), append(at, i)
	}
	if len(missing) == 0 {
		return out, nil
	}
	m, err := h.measure(ctx, cfg, missing)
	if err != nil {
		return nil, err
	}
	for i := range m {
		out[at[i]] = m[i]
	}
	return out, nil
}

// ── The platform's settings ─────────────────────────────────────────────────

type oeeSettings map[string]string

func (s oeeSettings) number(key string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s[key]), 64)
	if err != nil {
		return 0
	}
	return f
}

func (h *OEEHandler) settings(ctx context.Context) (oeeSettings, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT key, value FROM global_settings WHERE key LIKE 'oee\_%'`)
	if err != nil {
		return nil, fmt.Errorf("reading the OEE settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := oeeSettings{}
	for rows.Next() {
		var k string
		var v sql.NullString
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("reading the OEE settings: %w", err)
		}
		out[k] = v.String
	}
	return out, rows.Err()
}

// legacyConfigFor is the OEE of the platform's oee_* settings, nil for an
// organization they are not of.
//
// They are the platform administrator's: tag ids that may belong to any
// organization. They are for the global administrator (org nil) and, when
// the platform has a single organization, for that one. Everybody else has
// no OEE until they make a profile.
func (h *OEEHandler) legacyConfigFor(ctx context.Context, org *int) (*oeeConfig, error) {
	sole, err := soleOrganization(ctx, h.db)
	if err != nil {
		return nil, err
	}
	if org != nil && (sole == nil || *sole != *org) {
		return nil, nil
	}
	s, err := h.settings(ctx)
	if err != nil {
		return nil, err
	}
	cfg := &oeeConfig{
		WindowMin:     480,
		Target:        s.number("oee_target"),
		RunTimeTagID:  int(s.number("oee_run_time_tag")),
		ProducedTagID: int(s.number("oee_produced_tag")),
		GoodTagID:     int(s.number("oee_good_tag")),
		TargetPPH:     s.number("oee_target_pieces_per_hour"),
		OrgID:         idOrZero(sole),
	}
	if sole == nil && cfg.RunTimeTagID+cfg.ProducedTagID+cfg.GoodTagID == 0 {
		return nil, nil // nothing was set, and the tags of all the organizations together are no line
	}
	if w := int(s.number("oee_window_minutes")); w > 0 {
		cfg.WindowMin = w
	}
	return cfg, nil
}

// soleOrganization is the installation's organization when there is exactly
// one, nil otherwise.
func soleOrganization(ctx context.Context, db *sql.DB) (*int, error) {
	var id sql.NullInt64
	var n int
	if err := db.QueryRowContext(ctx, `SELECT MIN(id), COUNT(*) FROM organizations`).Scan(&id, &n); err != nil {
		return nil, fmt.Errorf("reading the organizations: %w", err)
	}
	if n != 1 || !id.Valid {
		return nil, nil
	}
	only := int(id.Int64)
	return &only, nil
}
