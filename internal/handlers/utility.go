package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/telecontrol"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
)

// UtilityHandler serves the Utility pack:
//
//	GET  /api/utility/sites                              remote sites: communication, quality, delays, backlog (grid)
//	GET|POST /api/utility/water/districts, GET|PUT|DELETE …/:did
//	GET  /api/utility/water/districts/:did/balance        inputs − outputs over a period
//	GET  /api/utility/water/districts/:did/mnf            the minimum night flow of past nights
//	POST /api/utility/water/districts/:did/mnf/evaluate   compute a night now (and raise or clear the alarm)
//	POST /api/utility/water/pump-efficiency               a calculated kWh/m³ tag
//	GET|POST /api/utility/pv/plants, GET|PUT|DELETE …/:pid
//	GET  /api/utility/pv/plants/:pid/performance          PR, yields, availability (by day with by=day)
type UtilityHandler struct {
	db      *sql.DB
	history *history.Store
	calc    *CalcHandler
	// Current is a tag's live value: its quality and time, from the cache
	// core-api keeps; nil leaves the quality out.
	Current func(tagID int) (quality int, ts int64, ok bool)
	// Arrivals are when each tag's last value reached core-api.
	Arrivals *utility.ArrivalTracker
	// EvaluateNight computes a district's night and raises or clears its
	// alarm (core-api, which fans alarms out).
	EvaluateNight func(ctx context.Context, d *utility.District, night time.Time) (MNFResult, error)
}

// MNFResult is a night evaluated.
type MNFResult struct {
	Night   string             `json:"night"`
	Flow    *utility.NightFlow `json:"flow"`
	Over    bool               `json:"over_threshold"`
	AlarmID *int               `json:"alarm_event_id"`
	Action  string             `json:"action"` // raised, cleared, kept, none
}

// NewUtilityHandler builds the handler.
func NewUtilityHandler(db *sql.DB, calc *CalcHandler) *UtilityHandler {
	return &UtilityHandler{db: db, history: history.New(db), calc: calc}
}

// ---------------------------------------------------------------------------
// Remote sites
// ---------------------------------------------------------------------------

// QualityCount counts tags by the quality of their live value.
type QualityCount struct {
	Good      int `json:"good"`
	Uncertain int `json:"uncertain"`
	Bad       int `json:"bad"`
	None      int `json:"none"`
}

// RemoteGateway is a gateway of a remote site.
type RemoteGateway struct {
	ID             int               `json:"id"`
	Name           string            `json:"name"`
	DriverType     string            `json:"driver_type"`
	Enabled        bool              `json:"enabled"`
	Status         string            `json:"status"` // ok, degraded, down, unknown, disabled
	Health         string            `json:"health_status"`
	HealthAt       *time.Time        `json:"health_reported_at"`
	LastContact    *time.Time        `json:"last_contact"`
	Tags           int               `json:"tags"`
	Quality        QualityCount      `json:"quality"`
	LastSourceTime *time.Time        `json:"last_source_time"`
	LastArrival    *time.Time        `json:"last_arrival"`
	LagMs          *int64            `json:"lag_ms"`
	BacklogBytes   int64             `json:"backlog_bytes"`
	Link           *telecontrol.Link `json:"link"`
}

// RemoteSite is a site with its gateways.
type RemoteSite struct {
	ID           int             `json:"id"`
	Name         string          `json:"name"`
	Status       string          `json:"status"`
	LastContact  *time.Time      `json:"last_contact"`
	Tags         int             `json:"tags"`
	Quality      QualityCount    `json:"quality"`
	MaxLagMs     *int64          `json:"max_lag_ms"`
	BacklogBytes int64           `json:"backlog_bytes"`
	Gateways     []RemoteGateway `json:"gateways"`
}

var statusRank = map[string]int{"ok": 0, "disabled": 0, "unknown": 1, "degraded": 2, "down": 3}

func later(a *time.Time, b time.Time) *time.Time {
	if b.IsZero() {
		return a
	}
	if a == nil || b.After(*a) {
		t := b
		return &t
	}
	return a
}

// Sites answers the remote sites view.
// GET /api/utility/sites.
func (h *UtilityHandler) Sites(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	rows, err := h.db.QueryContext(ctx, `
		SELECT s.id, s.name, g.id, g.name, g.driver_type, COALESCE(g.enabled, true),
		       COALESCE(g.health_status, ''), g.health_reported_at
		FROM sites s
		JOIN areas a ON a.site_id = s.id
		JOIN gateways g ON g.area_id = a.id
		WHERE s.org_id = $1 AND g.driver_type <> 'CALCULATED'
		ORDER BY s.name, g.name`, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the sites"})
		return
	}
	var sites []*RemoteSite
	bySite := map[int]*RemoteSite{}
	for rows.Next() {
		var sid int
		var sname string
		var g RemoteGateway
		if serr := rows.Scan(&sid, &sname, &g.ID, &g.Name, &g.DriverType, &g.Enabled, &g.Health, &g.HealthAt); serr != nil {
			_ = rows.Close()
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the sites"})
			return
		}
		s := bySite[sid]
		if s == nil {
			s = &RemoteSite{ID: sid, Name: sname, Status: "ok"}
			bySite[sid] = s
			sites = append(sites, s)
		}
		s.Gateways = append(s.Gateways, g)
	}
	_ = rows.Close()
	tagsOf := map[int][]int{}
	trows, err := h.db.QueryContext(ctx, `
		SELECT t.gateway_id, t.id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1`, org)
	if err == nil {
		for trows.Next() {
			var gw, id int
			if trows.Scan(&gw, &id) == nil {
				tagsOf[gw] = append(tagsOf[gw], id)
			}
		}
		_ = trows.Close()
	}
	out := []RemoteSite{}
	for _, s := range sites {
		for i := range s.Gateways {
			g := &s.Gateways[i]
			h.fillGateway(ctx, g, tagsOf[g.ID])
			s.Tags += g.Tags
			s.Quality.Good += g.Quality.Good
			s.Quality.Uncertain += g.Quality.Uncertain
			s.Quality.Bad += g.Quality.Bad
			s.Quality.None += g.Quality.None
			s.BacklogBytes += g.BacklogBytes
			if g.LastContact != nil {
				s.LastContact = later(s.LastContact, *g.LastContact)
			}
			if g.LagMs != nil && (s.MaxLagMs == nil || *g.LagMs > *s.MaxLagMs) {
				v := *g.LagMs
				s.MaxLagMs = &v
			}
			if statusRank[g.Status] > statusRank[s.Status] {
				s.Status = g.Status
			}
		}
		out = append(out, *s)
	}
	c.JSON(http.StatusOK, gin.H{"sites": out, "generated_at": time.Now()})
}

//nolint:gocyclo // one source per field of the view
func (h *UtilityHandler) fillGateway(ctx context.Context, g *RemoteGateway, tags []int) {
	g.Tags = len(tags)
	if g.HealthAt != nil {
		g.LastContact = later(g.LastContact, *g.HealthAt)
	}
	for _, id := range tags {
		if h.Current != nil {
			q, _, ok := h.Current(id)
			switch {
			case !ok:
				g.Quality.None++
			case q == 0:
				g.Quality.Good++
			case q == 1:
				g.Quality.Uncertain++
			default:
				g.Quality.Bad++
			}
		}
		if a, ok := h.Arrivals.Get(id); ok {
			g.LastArrival = later(g.LastArrival, a.At)
			if !a.Source.IsZero() {
				g.LastSourceTime = later(g.LastSourceTime, a.Source)
				lag := a.At.Sub(a.Source).Milliseconds()
				if g.LagMs == nil || lag > *g.LagMs {
					g.LagMs = &lag
				}
			}
		}
	}
	if g.LastArrival != nil {
		g.LastContact = later(g.LastContact, *g.LastArrival)
	}
	if l, found, err := telecontrol.LoadLink(ctx, h.db, g.ID); err == nil && found {
		g.Link = &l
		g.BacklogBytes = l.SpoolBytes
		if l.LastRx != nil {
			g.LastContact = later(g.LastContact, *l.LastRx)
		}
		if l.LagMs != nil && (g.LagMs == nil || *l.LagMs > *g.LagMs) {
			v := *l.LagMs
			g.LagMs = &v
		}
	}
	switch {
	case !g.Enabled:
		g.Status = "disabled"
	case g.Health == "error" || g.Health == "offline" || (g.Link != nil && !g.Link.Connected):
		g.Status = "down"
	case g.Health == "":
		g.Status = "unknown"
	case g.Quality.Bad > 0 || g.Quality.Uncertain > 0 || g.BacklogBytes > 0:
		g.Status = "degraded"
	default:
		g.Status = "ok"
	}
}

// ---------------------------------------------------------------------------
// Water: districts, balance, minimum night flow, pump efficiency
// ---------------------------------------------------------------------------

// DistrictRequest creates or changes a district.
type DistrictRequest struct {
	Name       string   `json:"name"`
	Inputs     []int    `json:"inputs"`
	Outputs    []int    `json:"outputs"`
	Measure    string   `json:"measure"`
	NightStart *int     `json:"night_start_min"`
	NightEnd   *int     `json:"night_end_min"`
	BucketMin  *int     `json:"bucket_min"`
	Threshold  *float64 `json:"mnf_threshold_m3h"`
	TimeZone   string   `json:"time_zone"`
	// AreaID is where the district's net inflow tag goes (the area of its
	// first input by default).
	AreaID int `json:"area_id"`
}

// tagsOfOrg checks that every id is a tag of org.
func tagsOfOrg(ctx context.Context, db *sql.DB, org int, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	arr := make([]int64, len(ids))
	for i, id := range ids {
		arr[i] = int64(id)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(DISTINCT t.id) FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = ANY($1) AND s.org_id = $2`,
		pq.Array(arr), org).Scan(&n); err != nil {
		return err
	}
	distinct := map[int]bool{}
	for _, id := range ids {
		distinct[id] = true
	}
	if n != len(distinct) {
		return fmt.Errorf("every tag must be a tag of this organization")
	}
	return nil
}

func (r *DistrictRequest) check() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len(r.Name) > 100 {
		return fmt.Errorf("name is required (at most 100 characters)")
	}
	if len(r.Inputs) == 0 {
		return fmt.Errorf("a district has at least one input meter")
	}
	if len(r.Inputs)+len(r.Outputs) > 64 {
		return fmt.Errorf("at most 64 meters")
	}
	if r.Measure == "" {
		r.Measure = "flow"
	}
	if r.Measure != "flow" && r.Measure != "volume" {
		return fmt.Errorf("measure is flow (m³/h) or volume (m³ totalizers)")
	}
	for _, v := range []*int{r.NightStart, r.NightEnd} {
		if v != nil && (*v < 0 || *v > 1440) {
			return fmt.Errorf("the night window is minutes of the day, 0-1440")
		}
	}
	if r.BucketMin != nil && (*r.BucketMin < 1 || *r.BucketMin > 120) {
		return fmt.Errorf("bucket_min 1-120")
	}
	if r.Threshold != nil && (*r.Threshold < 0 || math.IsNaN(*r.Threshold)) {
		return fmt.Errorf("mnf_threshold_m3h must not be negative")
	}
	if r.TimeZone == "" {
		r.TimeZone = "Europe/Rome"
	}
	if _, err := time.LoadLocation(r.TimeZone); err != nil {
		return fmt.Errorf("time_zone %q: %v", r.TimeZone, err)
	}
	return nil
}

func netExpression(inputs, outputs []int) string {
	var b strings.Builder
	for i, id := range inputs {
		if i > 0 {
			b.WriteString(" + ")
		}
		fmt.Fprintf(&b, "t%d", id)
	}
	for _, id := range outputs {
		fmt.Fprintf(&b, " - t%d", id)
	}
	return b.String()
}

// netTag is the tag a district's night flow alarm is filed under: with flow
// meters a calculated tag of its own, made here or given the meters it has to
// add up; with totalizers, whose sum is no flow, its first meter.
func (h *UtilityHandler) netTag(ctx context.Context, org int, old *utility.District, req *DistrictRequest, by author) (*int, error) {
	if h.calc == nil || req.Measure != "flow" {
		return &req.Inputs[0], nil
	}
	expression := netExpression(req.Inputs, req.Outputs)
	if old != nil && old.NetTagID != nil && old.Measure == "flow" && !slices.Contains(old.Inputs, *old.NetTagID) {
		if slices.Equal(old.Inputs, req.Inputs) && slices.Equal(old.Outputs, req.Outputs) {
			return old.NetTagID, nil
		}
		own, err := h.calc.queryCalcs(ctx, org, " AND c.tag_id = $2", *old.NetTagID)
		if err != nil {
			return nil, err
		}
		if len(own) == 1 {
			change := own[0].request()
			change.Expression = expression
			if _, err = h.calc.update(ctx, org, &own[0], &change, by); err != nil {
				return nil, err
			}
			h.calc.reload()
			return old.NetTagID, nil
		}
	}
	area := req.AreaID
	if area == 0 {
		_ = h.db.QueryRowContext(ctx, `SELECT g.area_id FROM tags t JOIN gateways g ON g.id = t.gateway_id WHERE t.id = $1`,
			req.Inputs[0]).Scan(&area)
	}
	net := NewCalcRequest()
	net.Alias, net.AreaID, net.Unit = "net_inflow_"+strings.ToLower(strings.Join(strings.Fields(req.Name), "_")), area, "m³/h"
	net.Expression, net.Description = expression, "Water district "+req.Name+": net inflow"
	id, err := h.calc.CreateFor(ctx, org, &net, by)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func (h *UtilityHandler) districtID(c *gin.Context) (int, int, bool) {
	org, ok := calcOrg(c)
	if !ok {
		return 0, 0, false
	}
	id, err := strconv.Atoi(c.Param("did"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid district id"})
		return 0, 0, false
	}
	return org, id, true
}

func (h *UtilityHandler) district(c *gin.Context) (utility.District, bool) {
	org, id, ok := h.districtID(c)
	if !ok {
		return utility.District{}, false
	}
	d, err := utility.LoadDistrict(c.Request.Context(), h.db, org, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "district not found"})
		return d, false
	}
	return d, true
}

// ListDistricts GET /api/utility/water/districts.
func (h *UtilityHandler) ListDistricts(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := utility.Districts(c.Request.Context(), h.db, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the districts"})
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetDistrict GET /api/utility/water/districts/:did.
func (h *UtilityHandler) GetDistrict(c *gin.Context) {
	if d, ok := h.district(c); ok {
		c.JSON(http.StatusOK, d)
	}
}

// CreateDistrict POST /api/utility/water/districts: the district and a
// calculated tag of its net inflow (inputs − outputs), where its night
// flow alarm is filed.
func (h *UtilityHandler) CreateDistrict(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req DistrictRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	if err := req.check(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := tagsOfOrg(ctx, h.db, org, append(append([]int{}, req.Inputs...), req.Outputs...)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ns, ne, bm := 120, 240, 15
	if req.NightStart != nil {
		ns = *req.NightStart
	}
	if req.NightEnd != nil {
		ne = *req.NightEnd
	}
	if req.BucketMin != nil {
		bm = *req.BucketMin
	}
	if ne <= ns {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the night ends after it starts (minutes of the same day)"})
		return
	}
	netTag, err := h.netTag(ctx, org, nil, &req, calcAuthor(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the district's net inflow tag: " + err.Error()})
		return
	}
	var id int
	err = h.db.QueryRowContext(ctx, `
		INSERT INTO water_districts (org_id, name, inputs, outputs, measure, net_tag_id, night_start_min, night_end_min,
			bucket_min, mnf_threshold_m3h, time_zone)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		org, req.Name, pq.Array(int64s(req.Inputs)), pq.Array(int64s(req.Outputs)), req.Measure, netTag, ns, ne, bm,
		req.Threshold, req.TimeZone).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			c.JSON(http.StatusConflict, gin.H{"error": "a district with this name exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create the district"})
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "water.district.create", Success: true,
		Details: map[string]interface{}{"district_id": id, "name": req.Name, "org_id": org}})
	d, _ := utility.LoadDistrict(ctx, h.db, org, id)
	c.JSON(http.StatusCreated, d)
}

// UpdateDistrict PUT /api/utility/water/districts/:did (name, threshold,
// window, zone; the meters with their net inflow expression).
func (h *UtilityHandler) UpdateDistrict(c *gin.Context) {
	d, ok := h.district(c)
	if !ok {
		return
	}
	var req DistrictRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Name == "" {
		req.Name = d.Name
	}
	if len(req.Inputs) == 0 {
		req.Inputs, req.Outputs = d.Inputs, d.Outputs
	}
	if req.Measure == "" {
		req.Measure = d.Measure
	}
	if req.TimeZone == "" {
		req.TimeZone = d.TimeZone
	}
	if req.NightStart == nil {
		req.NightStart = &d.NightStart
	}
	if req.NightEnd == nil {
		req.NightEnd = &d.NightEnd
	}
	if req.BucketMin == nil {
		req.BucketMin = &d.BucketMin
	}
	if req.Threshold == nil {
		req.Threshold = d.Threshold
	}
	ctx := c.Request.Context()
	if err := req.check(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if *req.NightEnd <= *req.NightStart {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the night ends after it starts (minutes of the same day)"})
		return
	}
	if err := tagsOfOrg(ctx, h.db, d.OrgID, append(append([]int{}, req.Inputs...), req.Outputs...)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	netTag, err := h.netTag(ctx, d.OrgID, &d, &req, calcAuthor(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the district's net inflow tag: " + err.Error()})
		return
	}
	if _, err := h.db.ExecContext(ctx, `
		UPDATE water_districts SET name = $2, inputs = $3, outputs = $4, measure = $5, night_start_min = $6,
			night_end_min = $7, bucket_min = $8, mnf_threshold_m3h = $9, time_zone = $10, net_tag_id = $11 WHERE id = $1`,
		d.ID, req.Name, pq.Array(int64s(req.Inputs)), pq.Array(int64s(req.Outputs)), req.Measure, *req.NightStart,
		*req.NightEnd, *req.BucketMin, req.Threshold, req.TimeZone, netTag); err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			c.JSON(http.StatusConflict, gin.H{"error": "a district with this name exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the district"})
		return
	}
	out, _ := utility.LoadDistrict(ctx, h.db, d.OrgID, d.ID)
	c.JSON(http.StatusOK, out)
}

// DeleteDistrict DELETE /api/utility/water/districts/:did (its net inflow
// tag stays: delete it from the calculated tags if it is not wanted).
func (h *UtilityHandler) DeleteDistrict(c *gin.Context) {
	d, ok := h.district(c)
	if !ok {
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(), `DELETE FROM water_districts WHERE id = $1`, d.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete the district"})
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "water.district.delete", Success: true,
		Details: map[string]interface{}{"district_id": d.ID, "org_id": d.OrgID}})
	c.JSON(http.StatusOK, gin.H{"deleted": d.ID})
}

// period reads from and to (RFC 3339; the last 24 hours by default).
func period(c *gin.Context, def time.Duration) (time.Time, time.Time, bool) {
	to := time.Now()
	from := to.Add(-def)
	if s := c.Query("to"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "to: RFC 3339 time"})
			return from, to, false
		}
		to = t
	}
	if s := c.Query("from"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "from: RFC 3339 time"})
			return from, to, false
		}
		from = t
	} else {
		from = to.Add(-def)
	}
	if !to.After(from) || to.Sub(from) > 400*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from must be before to, at most 400 days apart"})
		return from, to, false
	}
	return from, to, true
}

// Balance GET /api/utility/water/districts/:did/balance?from&to.
func (h *UtilityHandler) Balance(c *gin.Context) {
	d, ok := h.district(c)
	if !ok {
		return
	}
	from, to, ok := period(c, 24*time.Hour)
	if !ok {
		return
	}
	b, err := d.Balance(c.Request.Context(), h.history, from, to)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the history"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"district_id": d.ID, "from": from, "to": to, "balance": b})
}

// MNFRow is a night stored.
type MNFRow struct {
	Night      string     `json:"night"`
	MNF        float64    `json:"mnf_m3h"`
	At         *time.Time `json:"at"`
	Avg        float64    `json:"avg_m3h"`
	Buckets    int        `json:"buckets"` // with every meter known, out of Expected
	Expected   int        `json:"buckets_expected"`
	Over       bool       `json:"over_threshold"`
	ComputedAt time.Time  `json:"computed_at"`
}

// Nights GET /api/utility/water/districts/:did/mnf?days=30.
func (h *UtilityHandler) Nights(c *gin.Context) {
	d, ok := h.district(c)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	if days < 1 || days > 366 {
		days = 30
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT night::text, mnf_m3h, mnf_at, avg_m3h, buckets, over, computed_at FROM water_mnf
		WHERE district_id = $1 ORDER BY night DESC LIMIT $2`, d.ID, days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the nights"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []MNFRow{}
	for rows.Next() {
		var r MNFRow
		if err := rows.Scan(&r.Night, &r.MNF, &r.At, &r.Avg, &r.Buckets, &r.Over, &r.ComputedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the nights"})
			return
		}
		r.Expected = r.Buckets
		if night, err := time.ParseInLocation("2006-01-02", r.Night, d.Location()); err == nil {
			r.Expected = max(r.Buckets, d.NightBuckets(night))
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the nights"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"district": d, "nights": out})
}

// EvaluateNightNow POST /api/utility/water/districts/:did/mnf/evaluate
// {"night": "2026-06-01"} (today in the district's zone by default).
func (h *UtilityHandler) EvaluateNightNow(c *gin.Context) {
	d, ok := h.district(c)
	if !ok {
		return
	}
	var req struct {
		Night string `json:"night"`
	}
	_ = c.ShouldBindJSON(&req)
	night := time.Now().In(d.Location())
	if req.Night != "" {
		t, err := time.ParseInLocation("2006-01-02", req.Night, d.Location())
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "night: a date, 2006-01-02"})
			return
		}
		night = t
	}
	if h.EvaluateNight == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the evaluation is not available"})
		return
	}
	res, err := h.EvaluateNight(c.Request.Context(), &d, night)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// PumpEfficiencyRequest makes a pump's specific energy tag.
type PumpEfficiencyRequest struct {
	Alias      string  `json:"alias"`
	PowerTag   int     `json:"power_tag_id"` // kW
	FlowTag    int     `json:"flow_tag_id"`  // m³/h
	MinFlowM3h float64 `json:"min_flow_m3h"` // below it the pump is idle: 0
	AreaID     int     `json:"area_id"`
}

// PumpEfficiency POST /api/utility/water/pump-efficiency: a calculated
// tag of kWh/m³ (power in kW over flow in m³/h).
func (h *UtilityHandler) PumpEfficiency(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req PumpEfficiencyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	if req.PowerTag == 0 || req.FlowTag == 0 || strings.TrimSpace(req.Alias) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "alias, power_tag_id and flow_tag_id are required"})
		return
	}
	if err := tagsOfOrg(ctx, h.db, org, []int{req.PowerTag, req.FlowTag}); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.MinFlowM3h <= 0 {
		req.MinFlowM3h = 0.1
	}
	area := req.AreaID
	if area == 0 {
		_ = h.db.QueryRowContext(ctx, `SELECT g.area_id FROM tags t JOIN gateways g ON g.id = t.gateway_id WHERE t.id = $1`,
			req.FlowTag).Scan(&area)
	}
	expr := fmt.Sprintf("t%d > %g ? t%d / t%d : 0", req.FlowTag, req.MinFlowM3h, req.PowerTag, req.FlowTag)
	tag := NewCalcRequest()
	tag.Alias, tag.AreaID, tag.Unit, tag.Decimals = strings.TrimSpace(req.Alias), area, "kWh/m³", 3
	tag.Expression, tag.Description = expr, "Pump specific energy (kWh/m³)"
	id, err := h.calc.CreateFor(ctx, org, &tag, calcAuthor(c))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"tag_id": id, "expression": expr})
}

// ---------------------------------------------------------------------------
// Renewables: plants and their performance
// ---------------------------------------------------------------------------

// PlantRequest creates or changes a plant.
type PlantRequest struct {
	Name            string   `json:"name"`
	PeakKWp         *float64 `json:"peak_power_kwp"`
	EnergyTagID     *int     `json:"energy_tag_id"`
	EnergyUnit      string   `json:"energy_unit"`
	PowerTagID      *int     `json:"power_tag_id"`
	PowerUnit       string   `json:"power_unit"`
	IrradianceTagID *int     `json:"irradiance_tag_id"`
	ExportTagID     *int     `json:"export_tag_id"`
	ExportUnit      string   `json:"export_unit"`
	ThresholdWm2    *float64 `json:"threshold_wm2"`
}

func unitOK(u string, list ...string) bool {
	for _, x := range list {
		if u == x {
			return true
		}
	}
	return false
}

//nolint:gocyclo // one check per field
func (r *PlantRequest) merge(p *utility.Plant) error {
	if s := strings.TrimSpace(r.Name); s != "" {
		p.Name = s
	}
	if r.PeakKWp != nil {
		p.PeakKWp = *r.PeakKWp
	}
	for _, x := range []struct {
		src *int
		dst **int
	}{{r.EnergyTagID, &p.EnergyTagID}, {r.PowerTagID, &p.PowerTagID}, {r.IrradianceTagID, &p.IrradianceTagID}, {r.ExportTagID, &p.ExportTagID}} {
		if x.src != nil {
			if *x.src == 0 {
				*x.dst = nil
			} else {
				v := *x.src
				*x.dst = &v
			}
		}
	}
	if r.EnergyUnit != "" {
		p.EnergyUnit = r.EnergyUnit
	}
	if r.PowerUnit != "" {
		p.PowerUnit = r.PowerUnit
	}
	if r.ExportUnit != "" {
		p.ExportUnit = r.ExportUnit
	}
	if r.ThresholdWm2 != nil {
		p.ThresholdWm2 = *r.ThresholdWm2
	}
	switch {
	case p.Name == "" || len(p.Name) > 100:
		return fmt.Errorf("name is required (at most 100 characters)")
	case !(p.PeakKWp > 0) || p.PeakKWp > 1e7:
		return fmt.Errorf("peak_power_kwp: the plant's DC power at STC, in kWp")
	case p.EnergyTagID == nil && p.PowerTagID == nil:
		return fmt.Errorf("an energy counter (energy_tag_id) or a power tag (power_tag_id) is required")
	case p.IrradianceTagID == nil:
		return fmt.Errorf("irradiance_tag_id (plane-of-array irradiance, W/m²) is required for the performance ratio")
	case !unitOK(p.EnergyUnit, "Wh", "kWh", "MWh") || !unitOK(p.ExportUnit, "Wh", "kWh", "MWh"):
		return fmt.Errorf("energy units are Wh, kWh or MWh")
	case !unitOK(p.PowerUnit, "W", "kW", "MW"):
		return fmt.Errorf("power_unit is W, kW or MW")
	case p.ThresholdWm2 < 0 || p.ThresholdWm2 > 1000:
		return fmt.Errorf("threshold_wm2 0-1000")
	}
	return nil
}

func plantTags(p *utility.Plant) []int {
	var ids []int
	for _, x := range []*int{p.EnergyTagID, p.PowerTagID, p.IrradianceTagID, p.ExportTagID} {
		if x != nil {
			ids = append(ids, *x)
		}
	}
	return ids
}

func (h *UtilityHandler) plant(c *gin.Context) (utility.Plant, bool) {
	org, ok := calcOrg(c)
	if !ok {
		return utility.Plant{}, false
	}
	id, err := strconv.Atoi(c.Param("pid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid plant id"})
		return utility.Plant{}, false
	}
	p, err := utility.LoadPlant(c.Request.Context(), h.db, org, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "plant not found"})
		return p, false
	}
	return p, true
}

// ListPlants GET /api/utility/pv/plants.
func (h *UtilityHandler) ListPlants(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := utility.Plants(c.Request.Context(), h.db, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the plants"})
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetPlant GET /api/utility/pv/plants/:pid.
func (h *UtilityHandler) GetPlant(c *gin.Context) {
	if p, ok := h.plant(c); ok {
		c.JSON(http.StatusOK, p)
	}
}

// CreatePlant POST /api/utility/pv/plants.
func (h *UtilityHandler) CreatePlant(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req PlantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	p := utility.Plant{OrgID: org, EnergyUnit: "kWh", PowerUnit: "kW", ExportUnit: "kWh", ThresholdWm2: 50}
	if err := req.merge(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	if err := tagsOfOrg(ctx, h.db, org, plantTags(&p)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var id int
	err := h.db.QueryRowContext(ctx, `
		INSERT INTO pv_plants (org_id, name, peak_power_kwp, energy_tag_id, energy_unit, power_tag_id, power_unit,
			irradiance_tag_id, export_tag_id, export_unit, threshold_wm2)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		org, p.Name, p.PeakKWp, p.EnergyTagID, p.EnergyUnit, p.PowerTagID, p.PowerUnit, p.IrradianceTagID,
		p.ExportTagID, p.ExportUnit, p.ThresholdWm2).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			c.JSON(http.StatusConflict, gin.H{"error": "a plant with this name exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create the plant"})
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "pv.plant.create", Success: true,
		Details: map[string]interface{}{"plant_id": id, "name": p.Name, "org_id": org}})
	out, _ := utility.LoadPlant(ctx, h.db, org, id)
	c.JSON(http.StatusCreated, out)
}

// UpdatePlant PUT /api/utility/pv/plants/:pid.
func (h *UtilityHandler) UpdatePlant(c *gin.Context) {
	p, ok := h.plant(c)
	if !ok {
		return
	}
	var req PlantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := req.merge(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	if err := tagsOfOrg(ctx, h.db, p.OrgID, plantTags(&p)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if _, err := h.db.ExecContext(ctx, `
		UPDATE pv_plants SET name = $2, peak_power_kwp = $3, energy_tag_id = $4, energy_unit = $5, power_tag_id = $6,
			power_unit = $7, irradiance_tag_id = $8, export_tag_id = $9, export_unit = $10, threshold_wm2 = $11 WHERE id = $1`,
		p.ID, p.Name, p.PeakKWp, p.EnergyTagID, p.EnergyUnit, p.PowerTagID, p.PowerUnit, p.IrradianceTagID,
		p.ExportTagID, p.ExportUnit, p.ThresholdWm2); err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			c.JSON(http.StatusConflict, gin.H{"error": "a plant with this name exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the plant"})
		return
	}
	out, _ := utility.LoadPlant(ctx, h.db, p.OrgID, p.ID)
	c.JSON(http.StatusOK, out)
}

// DeletePlant DELETE /api/utility/pv/plants/:pid.
func (h *UtilityHandler) DeletePlant(c *gin.Context) {
	p, ok := h.plant(c)
	if !ok {
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(), `DELETE FROM pv_plants WHERE id = $1`, p.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete the plant"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": p.ID})
}

// Performance GET /api/utility/pv/plants/:pid/performance?from&to[&by=day&tz=Europe/Rome].
func (h *UtilityHandler) Performance(c *gin.Context) {
	p, ok := h.plant(c)
	if !ok {
		return
	}
	from, to, ok := period(c, 24*time.Hour)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	resp := gin.H{"plant": p, "from": from, "to": to}
	if c.Query("by") != "day" {
		perf, err := p.Performance(ctx, h.history, from, to)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the history"})
			return
		}
		resp["performance"] = perf
		c.JSON(http.StatusOK, resp)
		return
	}
	loc := time.UTC
	if tz := c.Query("tz"); tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "tz: " + err.Error()})
			return
		}
		loc = l
	}
	perf, days, err := p.ByDay(ctx, h.history, from, to, loc)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the history"})
		return
	}
	resp["performance"], resp["days"] = perf, days
	c.JSON(http.StatusOK, resp)
}
