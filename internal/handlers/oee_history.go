package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// The history of the OEE (oee_history): a row for every hour, day and shift
// of every line, and for every hour and day of all the lines together, with
// the amounts the percentages come from. oee_recompute.go writes it.

// The kinds of row.
const (
	bucketHour  = "hour"
	bucketDay   = "day"
	bucketShift = "shift"
)

// OEEHistoryHandler reads the history of the OEE and has it computed again.
type OEEHistoryHandler struct {
	db  *sql.DB
	oee *OEEHandler
}

func NewOEEHistoryHandler(db *sql.DB, oee *OEEHandler) *OEEHistoryHandler {
	return &OEEHistoryHandler{db: db, oee: oee}
}

// HistoryRow is an hour, a day or a shift of a line, or of all the lines. A
// figure that is not known is null.
type HistoryRow struct {
	ProfileID   *int       `json:"profile_id,omitempty"`
	ProfileName string     `json:"profile_name,omitempty"`
	BucketStart time.Time  `json:"bucket_start"` // on the plant's clock
	BucketEnd   *time.Time `json:"bucket_end,omitempty"`
	BucketSize  string     `json:"bucket_size"`
	Date        string     `json:"date"` // the day it began on, on the plant's clock
	// Ongoing: the period has not ended, the figures are of what is past.
	Ongoing   bool   `json:"ongoing,omitempty"`
	ShiftID   *int   `json:"shift_id,omitempty"`
	ShiftName string `json:"shift_name,omitempty"`

	OEE          *float64 `json:"oee"`
	Availability *float64 `json:"availability"`
	Performance  *float64 `json:"performance"`
	Quality      *float64 `json:"quality"`

	PlannedMin  float64  `json:"planned_min"`
	KnownMin    float64  `json:"known_min"` // of the planned time, known whether the line ran
	RunMin      float64  `json:"run_min"`
	DowntimeMin float64  `json:"downtime_min"`
	Coverage    *float64 `json:"coverage"` // known_min in percent of planned_min

	PiecesProduced *float64 `json:"pieces_produced"`
	PiecesGood     *float64 `json:"pieces_good"`
	PiecesChecked  *float64 `json:"pieces_checked"` // see OEESnapshot

	AvailabilitySource string   `json:"availability_source,omitempty"`
	PerformanceSource  string   `json:"performance_source,omitempty"`
	QualitySource      string   `json:"quality_source,omitempty"`
	Notes              []string `json:"notes"`

	measure oeeMeasure
}

// fill takes the figures of a measure.
func (r *HistoryRow) fill(m *oeeMeasure) {
	s := m.snapshot()
	r.measure = *m
	r.OEE, r.Availability, r.Performance, r.Quality = s.OEE, s.Availability, s.Performance, s.Quality
	r.PlannedMin, r.KnownMin, r.RunMin, r.DowntimeMin, r.Coverage = s.PlannedMinutes, s.KnownMinutes, s.RunMinutes, s.DowntimeMinutes, s.Coverage
	r.PiecesProduced, r.PiecesGood, r.PiecesChecked = s.PiecesProduced, s.PiecesGood, s.PiecesChecked
	r.AvailabilitySource, r.PerformanceSource, r.QualitySource = s.AvailabilitySource, s.PerformanceSource, s.QualitySource
	r.Notes = s.Notes
}

// historyTarget is which oee_history rows a request reads: one profile's, or
// an organization's lines together.
type historyTarget struct {
	profileID *int // nil: all the lines together
	org       *int // whose lines; nil: every organization's
}

// historyTargetOf reads profile_id from the query. A profile of another
// organization is not found; all the lines are the caller's organization's
// (every organization's for the global administrator with none selected). On
// false the response is written.
func historyTargetOf(c *gin.Context, db *sql.DB) (historyTarget, bool) {
	raw := strings.TrimSpace(c.Query("profile_id"))
	if raw == "" || raw == "0" {
		return historyTarget{org: oeeOrg(c)}, true
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid profile_id"})
		return historyTarget{}, false
	}
	org, ok := visibleProfile(c, db, id)
	return historyTarget{profileID: &id, org: &org}, ok
}

// where is the predicate on the oee_history alias `h` for the target, its
// single placeholder numbered n, and the argument that goes with it.
func (t historyTarget) where(n int) (string, any) {
	if t.profileID != nil {
		return fmt.Sprintf("h.profile_id = $%d", n), *t.profileID
	}
	return fmt.Sprintf("h.profile_id IS NULL AND ($%d::int IS NULL OR h.org_id = $%d)", n, n), t.org
}

// visibleProfile is the organization of a profile the caller may see. On
// false the response is written.
func visibleProfile(c *gin.Context, db *sql.DB, id int) (int, bool) {
	var org int
	err := db.QueryRowContext(c.Request.Context(),
		`SELECT org_id FROM oee_profiles WHERE id = $1 AND ($2::int IS NULL OR org_id = $2)`,
		id, middleware.GetOrgFilterForQuery(c)).Scan(&org)
	if err != nil {
		profileFailed(c, err)
		return 0, false
	}
	return org, true
}

// zoneOf is the clock a request of org is answered on.
func (h *OEEHandler) zoneOf(ctx context.Context, org *int) *time.Location {
	return h.zone(ctx, idOrZero(org))
}

// oeeRange reads from and to, on the clock of loc: the last seven days when
// they are left out. On false the response is written.
func oeeRange(c *gin.Context, loc *time.Location) (from, to time.Time, ok bool) {
	now := time.Now().In(loc)
	at := func(name, def string) (time.Time, error) {
		s := strings.TrimSpace(c.Query(name))
		if s == "" {
			s = def
		}
		t, err := history.ParseTime(s, now, loc)
		if err != nil {
			return t, fmt.Errorf("%s: %w", name, err)
		}
		return t.In(loc), nil
	}
	from, err := at("from", "today-7d")
	if err == nil {
		to, err = at("to", "now")
	}
	if err == nil && !to.After(from) {
		err = errors.New("to must be after from")
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return from, to, false
	}
	return from, to, true
}

const historyColumns = `h.profile_id, COALESCE(p.name, ''), h.bucket_start, h.bucket_end, h.bucket_size, h.shift_id, COALESCE(s.name, ''),
	h.oee, h.availability, h.performance, h.quality,
	COALESCE(h.planned_min, 0), COALESCE(h.known_min, 0), COALESCE(h.run_min, 0), COALESCE(h.downtime_min, 0),
	COALESCE(h.timed_min, 0), COALESCE(h.ideal_min, 0), COALESCE(h.pieces_judged, 0), COALESCE(h.pieces_passed, 0),
	h.pieces_produced, h.pieces_good,
	COALESCE(h.availability_source, ''), COALESCE(h.performance_source, ''), COALESCE(h.quality_source, ''), h.notes`

// rows reads the history that matches a condition, oldest first, on the
// clock of loc.
func (h *OEEHandler) rows(ctx context.Context, loc *time.Location, where string, args ...any) ([]HistoryRow, error) {
	//nolint:gosec // where is a constant of the callers; every value is an argument
	rows, err := h.db.QueryContext(ctx, `
		SELECT `+historyColumns+`
		FROM oee_history h
		LEFT JOIN oee_profiles p ON p.id = h.profile_id
		LEFT JOIN shifts s ON s.id = h.shift_id
		WHERE `+where+`
		ORDER BY h.bucket_start, h.bucket_size, h.profile_id NULLS FIRST, h.shift_id, h.org_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading the OEE history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	now := time.Now()
	out := []HistoryRow{}
	for rows.Next() {
		var r HistoryRow
		m := &r.measure
		if err := rows.Scan(&r.ProfileID, &r.ProfileName, &r.BucketStart, &r.BucketEnd, &r.BucketSize, &r.ShiftID, &r.ShiftName,
			&r.OEE, &r.Availability, &r.Performance, &r.Quality,
			&r.PlannedMin, &r.KnownMin, &r.RunMin, &r.DowntimeMin,
			&m.Timed, &m.Ideal, &m.Judged, &m.Passed,
			&r.PiecesProduced, &r.PiecesGood,
			&r.AvailabilitySource, &r.PerformanceSource, &r.QualitySource, pq.Array(&r.Notes)); err != nil {
			return nil, fmt.Errorf("reading the OEE history: %w", err)
		}
		m.Planned, m.Known, m.Run = r.PlannedMin, r.KnownMin, r.RunMin
		m.Produced, m.Good = r.PiecesProduced, r.PiecesGood
		m.Availability, m.Performance, m.Quality = r.AvailabilitySource, r.PerformanceSource, r.QualitySource
		m.Assumed = slices.Contains(r.Notes, noteRunAssumed)
		if r.Quality != nil && m.Judged > 0 {
			r.PiecesChecked = &m.Judged
		}
		if r.Notes == nil {
			r.Notes = []string{}
		}
		if m.Availability != "" && m.Availability != sourceNone {
			r.Coverage = percent(m.Known, m.Planned)
		}
		r.BucketStart = r.BucketStart.In(loc)
		r.Date = r.BucketStart.Format(time.DateOnly)
		if r.BucketEnd != nil {
			end := r.BucketEnd.In(loc)
			r.BucketEnd, r.Ongoing = &end, end.After(now)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// storedDays is what a line did in the days of a period that are in the
// history, by the instant (epoch ms) they began.
func (h *OEEHandler) storedDays(ctx context.Context, profile int, from, to time.Time) (map[int64]oeeMeasure, error) {
	rows, err := h.rows(ctx, time.UTC, `h.profile_id = $1 AND h.bucket_size = 'day' AND h.bucket_start >= $2 AND h.bucket_start < $3
		AND h.known_min IS NOT NULL AND h.bucket_end <= NOW()`, profile, from, to)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]oeeMeasure, len(rows))
	for i := range rows {
		out[rows[i].BucketStart.UnixMilli()] = rows[i].measure
	}
	return out, nil
}

// period reads the rows of a kind in [from, to), of a line or of all of them
// together.
func (h *OEEHandler) period(ctx context.Context, loc *time.Location, target historyTarget, size string, from, to time.Time) ([]HistoryRow, error) {
	pred, arg := target.where(4)
	if target.profileID == nil && size == bucketShift {
		// The shifts of all the lines together are not stored.
		pred = "($4::int IS NULL OR h.org_id = $4)"
	}
	rows, err := h.rows(ctx, loc, `h.bucket_size = $1 AND h.bucket_start >= $2 AND h.bucket_start < $3 AND `+pred, size, from, to, arg)
	if err != nil || target.profileID != nil || (size != bucketShift && target.org != nil) {
		return rows, err
	}
	return together(rows), nil
}

// together pools the rows of the same period (and shift) into one of all the
// lines. The rows come sorted by the instant they begin.
func together(rows []HistoryRow) []HistoryRow {
	type key struct {
		start int64
		shift int
	}
	out := []HistoryRow{}
	index := map[key]int{}
	var parts [][]oeeMeasure
	for i := range rows {
		k := key{rows[i].BucketStart.UnixMilli(), idOrZero(rows[i].ShiftID)}
		if rows[i].BucketSize != bucketShift {
			k.shift = 0
		}
		at, ok := index[k]
		if !ok {
			at = len(out)
			index[k] = at
			r := rows[i]
			r.ProfileID, r.ProfileName = nil, ""
			out, parts = append(out, r), append(parts, nil)
		}
		parts[at] = append(parts[at], rows[i].measure)
	}
	for i := range out {
		all := lines(parts[i])
		out[i].fill(&all)
	}
	return out
}

// oeeHistoryAnswer is the answer of history-v2 and by-shift.
type oeeHistoryAnswer struct {
	TZ   string       `json:"tz"` // the clock of the times and the dates
	From time.Time    `json:"from"`
	To   time.Time    `json:"to"`
	Rows []HistoryRow `json:"rows"`
}

// answer answers with the rows of a kind the request asks for.
func (h *OEEHistoryHandler) answer(c *gin.Context, size string) {
	target, ok := historyTargetOf(c, h.db)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	loc := h.oee.zoneOf(ctx, target.org)
	from, to, ok := oeeRange(c, loc)
	if !ok {
		return
	}
	rows, err := h.oee.period(ctx, loc, target, size, from, to)
	if err != nil {
		oeeFailed(c, "OEE history", err)
		return
	}
	c.JSON(http.StatusOK, oeeHistoryAnswer{TZ: loc.String(), From: from, To: to, Rows: rows})
}

// ByShift GET /api/oee/by-shift?profile_id=&from=&to= — the OEE of every
// shift that began in the period: a night shift is one, of the day it began.
func (h *OEEHistoryHandler) ByShift(c *gin.Context) { h.answer(c, bucketShift) }

// History GET /api/oee/history-v2?profile_id=&from=&to=&bucket=hour|day|shift.
func (h *OEEHistoryHandler) History(c *gin.Context) {
	size := c.DefaultQuery("bucket", bucketHour)
	if size != bucketHour && size != bucketDay && size != bucketShift {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bucket must be hour|day|shift"})
		return
	}
	h.answer(c, size)
}

// maxRecompute bounds what one request has computed again.
const maxRecompute = 31 * 24 * time.Hour

// Recompute POST /api/oee/recompute {"from": , "to": } — works out the
// history of a period again, for readings that arrived later than the hourly
// job looks back, or a profile that was changed. Admin only.
//
// @Summary Compute the OEE history again
// @Description For readings that arrived more than two days late, or a profile that was changed: the hourly job goes back two days by itself. At most 31 days at a time; it answers when it is done, which can take minutes, and goes on when the caller leaves. Administrators only.
// @Tags oee
// @Accept json
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param period body object{from=string,to=string} true "2026-12-01, now-7d, or with the offset; to is now when left out"
// @Success 200 {object} object{tz=string,from=string,to=string,rows=integer}
// @Failure 400 {object} map[string]string
// @Router /api/oee/recompute [post]
func (h *OEEHistoryHandler) Recompute(c *gin.Context) {
	org, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "organization context required"})
		return
	}
	var req struct {
		From string `json:"from" binding:"required"`
		To   string `json:"to"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.To == "" {
		req.To = "now"
	}
	loc := h.oee.zoneOf(c.Request.Context(), &org)
	now := time.Now().In(loc)
	from, err := history.ParseTime(req.From, now, loc)
	var to time.Time
	if err == nil {
		to, err = history.ParseTime(req.To, now, loc)
	}
	switch {
	case err != nil:
	case !to.After(from):
		err = errors.New("to must be after from")
	case to.Sub(from) > maxRecompute:
		err = errors.New("at most 31 days at a time")
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// It goes on when the caller leaves: half a period would be worse.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 30*time.Minute)
	defer cancel()
	n, err := h.oee.recompute(ctx, org, from, to, now)
	if err != nil {
		oeeFailed(c, "computing the OEE history", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"tz": loc.String(), "from": from.In(loc), "to": to.In(loc), "rows": n})
}

// parseHistoryTime reads RFC 3339, or a date alone as its midnight in UTC:
// for the reports of other modules (airport, compliance, FDD, MES).
func parseHistoryTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t, nil
	}
	return time.Time{}, errInvalidTime
}

var errInvalidTime = errMsg("timestamp must be RFC3339 or YYYY-MM-DD")
