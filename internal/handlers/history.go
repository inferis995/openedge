package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the plant's time zone, whatever the container carries

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// HistoryHandler answers questions about the readings that were stored. All
// the figures come from internal/history, which counts time, not rows.
type HistoryHandler struct {
	db    *sql.DB
	store *history.Store
	// files bounds the exports made at once: each reads and writes a lot.
	files chan struct{}
}

// NewHistoryHandler makes a HistoryHandler.
func NewHistoryHandler(db *sql.DB) *HistoryHandler {
	return &HistoryHandler{db: db, store: history.New(db), files: make(chan struct{}, 2)}
}

const (
	maxHistoryTags   = 50 // of one query or analysis
	maxHistoryWindow = 100 * 366 * 24 * time.Hour
)

// historyRequest is what every question about the history begins with. It is
// read from the body of a POST, or from the address of a GET with the same
// names, where lists are separated by commas.
type historyRequest struct {
	TagIDs []int `json:"tag_ids"`
	// Start and End: an instant (2026-12-24T18:00:00+01:00), a local time
	// (2026-12-24 18:00), or a time from now (now, now-8h, today, yesterday).
	// End is now when it is left out, Start 24 hours before End.
	Start string `json:"start"`
	End   string `json:"end"`
	// TZ is the IANA time zone of days and local times; the plant's when it
	// is left out.
	TZ string `json:"tz"`

	Mode      string             `json:"mode"` // auto, raw, interval
	Points    int                `json:"points"`
	Interval  string             `json:"interval"`
	Functions []history.Function `json:"functions"`
	Limit     int                `json:"limit"`
	Line      history.Line       `json:"line"` // linear or step, in place of the tags' own

	// Of an analysis.
	Bins   int                       `json:"bins"`
	Limits map[string]history.Limits `json:"limits"`

	// Of a file.
	Format    string `json:"format"`
	Layout    string `json:"layout"`
	Labels    *bool  `json:"labels"`
	Separator string `json:"separator"`
	Decimal   string `json:"decimal"`
	Times     string `json:"times"` // iso or local
	Lang      string `json:"lang"`
}

// asked is a request that was understood: what, when, and by whom.
type asked struct {
	historyRequest
	who        history.Caller
	tags       []*history.Tag
	start, end time.Time
	now        time.Time
	loc        *time.Location
}

func badHistory(c *gin.Context, code string, err error) {
	c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": code})
}

// historyCaller is who asks, and what they may see. It answers 403 itself.
func historyCaller(c *gin.Context) (history.Caller, bool) {
	var who history.Caller
	org, ok := middleware.GetOrganizationID(c)
	global := middleware.IsGlobalAdmin(c)
	if !ok && !global {
		c.JSON(http.StatusForbidden, gin.H{"error": "organization context required"})
		return who, false
	}
	who.Org = org
	if !global {
		user, ok := middleware.GetUserID(c)
		if !ok {
			c.JSON(http.StatusForbidden, gin.H{"error": "user required"})
			return who, false
		}
		who.User = user
	}
	return who, true
}

// bindHistory reads the request from the body or from the address.
func bindHistory(c *gin.Context) (r historyRequest, err error) {
	if c.Request.Method == http.MethodPost {
		d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
		d.DisallowUnknownFields() // a misspelled field would be ignored, and the answer be another one
		if err = d.Decode(&r); err != nil {
			return r, fmt.Errorf("the request is not valid: %w", err)
		}
		return r, nil
	}
	for name, values := range c.Request.URL.Query() {
		if v := strings.TrimSpace(strings.Join(values, ",")); v != "" {
			if err = r.set(name, v); err != nil {
				return r, err
			}
		}
	}
	return r, nil
}

// set takes a parameter of the address.
func (r *historyRequest) set(name, v string) error {
	texts := map[string]*string{
		"start": &r.Start, "end": &r.End, "tz": &r.TZ, "mode": &r.Mode, "interval": &r.Interval, "line": (*string)(&r.Line),
		"format": &r.Format, "layout": &r.Layout, "separator": &r.Separator, "decimal": &r.Decimal, "times": &r.Times, "lang": &r.Lang,
	}
	numbers := map[string]*int{"points": &r.Points, "limit": &r.Limit, "bins": &r.Bins}
	switch name {
	case "tag_ids", "tag_id":
		for _, s := range strings.Split(v, ",") {
			id, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil {
				return errors.New("tag_ids must be numbers separated by commas")
			}
			r.TagIDs = append(r.TagIDs, id)
		}
	case "functions":
		for _, s := range strings.Split(v, ",") {
			r.Functions = append(r.Functions, history.Function(strings.TrimSpace(s)))
		}
	case "labels":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return errors.New("labels must be true or false")
		}
		r.Labels = &b
	case "org_id", "organization_id", "token", "_": // of the middleware
	default:
		if to := texts[name]; to != nil {
			*to = v
			return nil
		}
		to := numbers[name]
		if to == nil {
			return fmt.Errorf("unknown parameter %q", name)
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("%s must be a number", name)
		}
		*to = n
	}
	return nil
}

// ask understands a request and loads its tags. It answers itself when the
// request is not usable, or names a tag that is not there for the caller:
// leaving it out in silence would give a chart with a curve missing.
func (h *HistoryHandler) ask(c *gin.Context, most int) (*asked, bool) {
	who, ok := historyCaller(c)
	if !ok {
		return nil, false
	}
	r, err := bindHistory(c)
	if err != nil {
		badHistory(c, "bad_request", err)
		return nil, false
	}
	a := &asked{historyRequest: r, who: who, now: time.Now()}
	if len(r.TagIDs) == 0 || len(r.TagIDs) > most {
		badHistory(c, "tag_count", fmt.Errorf("tag_ids: between 1 and %d tags", most))
		return nil, false
	}
	ctx := c.Request.Context()
	var missing []int
	if a.tags, missing, err = h.store.Tags(ctx, who, r.TagIDs); err != nil {
		historyFailed(c, "tags", err)
		return nil, false
	}
	if len(missing) > 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": fmt.Sprintf("tags not found or access denied: %v", missing), "code": "tags_not_found", "tag_ids": missing})
		return nil, false
	}
	if a.loc, err = h.zone(ctx, r.TZ, who.Org, a.tags); err != nil {
		badHistory(c, "time_zone", err)
		return nil, false
	}
	if err := a.window(24 * time.Hour); err != nil {
		badHistory(c, "period", err)
		return nil, false
	}
	return a, true
}

// zone is the one asked for, or the plant's: the site's when all the tags
// are of one, the organization's, the one its sites have in common, or UTC.
func (h *HistoryHandler) zone(ctx context.Context, name string, org int, tags []*history.Tag) (*time.Location, error) {
	if name = strings.TrimSpace(name); name != "" {
		if strings.EqualFold(name, "local") {
			return nil, fmt.Errorf("unknown time zone %q", name)
		}
		loc, err := time.LoadLocation(name)
		if err != nil {
			return nil, fmt.Errorf("unknown time zone %q", name)
		}
		return loc, nil
	}
	site := 0
	for i, t := range tags {
		if i == 0 {
			org, site = t.OrgID, t.SiteID
		}
		if t.OrgID != org {
			return time.UTC, nil
		}
		if t.SiteID != site {
			site = 0
		}
	}
	if org == 0 {
		return time.UTC, nil
	}
	zones := orgzone.Load(ctx, h.db, org)
	if len(zones.Names(site)) == 0 {
		site = 0
		for id := range zones.Sites {
			if site != 0 && zones.Sites[id] != zones.Sites[site] {
				return time.UTC, nil
			}
			site = id
		}
	}
	return zones.Location(site, time.UTC), nil
}

func (a *asked) window(usual time.Duration) (err error) {
	a.end = a.now
	if a.End != "" {
		if a.end, err = history.ParseTime(a.End, a.now, a.loc); err != nil {
			return fmt.Errorf("end: %w", err)
		}
	}
	a.start = a.end.Add(-usual)
	if a.Start != "" {
		if a.start, err = history.ParseTime(a.Start, a.now, a.loc); err != nil {
			return fmt.Errorf("start: %w", err)
		}
	}
	switch d := a.end.Sub(a.start); {
	case d <= 0:
		return errors.New("the end must be after the start")
	case d > maxHistoryWindow || a.start.Year() < 1970 || a.end.Year() > 2200:
		return errors.New("the period is too long")
	}
	return nil
}

func (a *asked) query() (history.Query, error) {
	q := history.Query{Start: a.start, End: a.end, Mode: history.Mode(a.Mode), Points: a.Points, Functions: a.Functions, Loc: a.loc, Limit: a.Limit, Line: a.Line}
	if a.Interval != "" {
		var err error
		if q.Interval, err = history.ParseInterval(a.Interval); err != nil {
			return q, err
		}
	}
	return q, nil
}

// historyFailed answers for an error of the engine.
func historyFailed(c *gin.Context, what string, err error) {
	var big *history.TooBig
	switch {
	case errors.Is(err, history.ErrTooManyIntervals):
		badHistory(c, "too_many_intervals", err)
	case errors.Is(err, history.ErrTooMuch):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error(), "code": "too_much"})
	case errors.As(err, &big):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error(), "code": "file_too_big", "rows": big.Rows, "max": big.Max})
	case c.Request.Context().Err() != nil:
		c.Status(499) // the caller went away
	default:
		log.Printf("[HISTORY] %s: %v", what, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the history could not be read", "code": "read_failed"})
	}
}

// historyAnswer is a query's.
type historyAnswer struct {
	Start  int64             `json:"start"` // epoch ms
	End    int64             `json:"end"`
	Now    int64             `json:"now"` // the server's clock: a chart's live edge
	TZ     string            `json:"tz"`
	Series []*history.Series `json:"series"`
}

// Query returns the history of some tags over a period.
//
// @Summary Query the history
// @Description Readings, or values calculated over intervals, of up to 50 tags. mode=auto gives a chart what it needs: the readings when they are few, intervals with their extremes otherwise. mode=raw gives the readings as they were stored, a page at a time (next). mode=interval calculates the functions asked for, weighted by time: a value that arrived once in eight hours counts for eight hours. Each series also has the last reading before the period, which is the value it begins with. Quality: 0 good, 1 uncertain, 2 bad (no value). The same names work in the address of a GET and in the body of a POST.
// @Tags history
// @Accept json
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param tag_ids query string true "Tag ids, separated by commas (up to 50)"
// @Param start query string false "RFC 3339, a local time, now-8h, today, yesterday (default: 24 hours before the end)"
// @Param end query string false "The same (default: now)"
// @Param tz query string false "IANA time zone (default: the plant's)"
// @Param mode query string false "auto, raw or interval"
// @Param points query int false "About how many values a chart can show (auto; default 1000)"
// @Param interval query string false "A number and ms, s, m, h, d, w, mo or y: 30s, 15m, 1h, 1d, 1w, 1mo (mode=interval; up to 100,000 intervals in the period)"
// @Param functions query string false "average, min, max, range, stddev, first, last, delta, increase, integral, count, percent_good, sample_average"
// @Param limit query int false "Readings per tag (mode=raw; default 10000, up to 100000)"
// @Param line query string false "linear or step, in place of the tag's own"
// @Success 200 {object} historyAnswer
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 422 {object} map[string]string
// @Router /api/history/query [get]
// @Router /api/history/query [post]
func (h *HistoryHandler) Query(c *gin.Context) {
	audit.Skip(c) // a POST that changes nothing
	a, ok := h.ask(c, maxHistoryTags)
	if !ok {
		return
	}
	q, err := a.query()
	if err == nil {
		err = q.Check()
	}
	if err != nil {
		badHistory(c, "bad_request", err)
		return
	}
	series, err := h.store.Query(c.Request.Context(), a.tags, q)
	if err != nil {
		historyFailed(c, "query", err)
		return
	}
	c.JSON(http.StatusOK, historyAnswer{Start: a.start.UnixMilli(), End: a.end.UnixMilli(), Now: a.now.UnixMilli(), TZ: a.loc.String(), Series: series})
}

// Analysis reports on some tags over a period.
//
// @Summary Analyze the history
// @Description For each tag: average, standard deviation and percentiles weighted by time, extremes and when they were, change, counter increase, integral, slope, time in each state, time beyond each alarm threshold, part of the time with a usable value, longest silence. For several tags also how they move together (correlation, and the delay at which it is highest). The body of a POST can also have limits of its own, up to 20 for a tag: {"limits":{"12":[{"name":"warm","value":60,"above":true}]}}.
// @Tags history
// @Accept json
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param tag_ids query string true "Tag ids, separated by commas (up to 50)"
// @Param start query string false "As in /api/history/query"
// @Param end query string false "As in /api/history/query"
// @Param tz query string false "IANA time zone"
// @Param bins query int false "Bars of the histogram (default 24)"
// @Param line query string false "linear or step, in place of the tag's own"
// @Success 200 {object} history.Report
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 422 {object} map[string]string
// @Router /api/history/analysis [get]
// @Router /api/history/analysis [post]
func (h *HistoryHandler) Analysis(c *gin.Context) {
	audit.Skip(c) // a POST that changes nothing
	a, ok := h.ask(c, maxHistoryTags)
	if !ok {
		return
	}
	switch a.Line {
	case "", history.Linear, history.Step:
	default:
		badHistory(c, "bad_request", fmt.Errorf("unknown line %q: use linear or step", a.Line))
		return
	}
	ctx := c.Request.Context()
	limits, err := h.alarmLimits(ctx, a.tags)
	if err != nil {
		historyFailed(c, "alarm limits", err)
		return
	}
	for id, l := range a.Limits {
		n, bad := strconv.Atoi(id)
		if bad != nil || len(l) > 20 {
			badHistory(c, "bad_request", errors.New("limits: up to 20 for each tag id"))
			return
		}
		limits[n] = append(limits[n], l...)
	}
	rep, err := h.store.Analyze(ctx, a.tags, history.AnalysisQuery{Start: a.start, End: a.end, Loc: a.loc, Bins: a.Bins, Limits: limits, Line: a.Line})
	if err != nil {
		historyFailed(c, "analysis", err)
		return
	}
	c.JSON(http.StatusOK, rep)
}

// alarmLimits are the thresholds of the tags' alarms.
func (h *HistoryHandler) alarmLimits(ctx context.Context, tags []*history.Tag) (map[int][]history.Limit, error) {
	out := make(map[int][]history.Limit, len(tags))
	for _, t := range tags {
		if t.Text() {
			continue
		}
		rows, err := h.db.QueryContext(ctx, `
			SELECT DISTINCT alarm_type, threshold FROM alarm_definitions
			WHERE tag_id = $1 AND enabled AND threshold IS NOT NULL AND alarm_type IN ('high_high', 'high', 'low', 'low_low')
			ORDER BY threshold DESC`, t.ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var l history.Limit
			if err := rows.Scan(&l.Name, &l.Value); err != nil {
				_ = rows.Close()
				return nil, err
			}
			l.Above = strings.HasPrefix(l.Name, "high")
			out[t.ID] = append(out[t.ID], l)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Range says since when and until when some tags have readings.
//
// @Summary Period covered by the history
// @Description First and last reading of each tag, and the last value. Readings with a time in the future are left out.
// @Tags history
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param tag_ids query string true "Tag ids, separated by commas (up to 50)"
// @Success 200 {object} historyRange
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Router /api/history/range [get]
func (h *HistoryHandler) Range(c *gin.Context) {
	a, ok := h.ask(c, maxHistoryTags)
	if !ok {
		return
	}
	spans, err := h.store.Spans(c.Request.Context(), a.tags)
	if err != nil {
		historyFailed(c, "range", err)
		return
	}
	out := historyRange{Tags: spans}
	for _, s := range spans {
		if s.First != nil && (out.First == nil || *s.First < *out.First) {
			out.First = s.First
		}
		if s.Last != nil && (out.Last == nil || s.Last.Time > *out.Last) {
			out.Last = &s.Last.Time
		}
	}
	c.JSON(http.StatusOK, out)
}

type historyRange struct {
	First *int64          `json:"first"` // epoch ms, of all the tags
	Last  *int64          `json:"last"`
	Tags  []*history.Span `json:"tags"`
}
