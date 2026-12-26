package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// EnergyHandler serves the Energia pack (internal/energy, docs/modules/ENERGY.md),
// under /api/energy behind RequireModule("energy"). Every query is scoped to
// the organization of the request: another organization's meter, tariff or
// baseline answers 404, like one that does not exist.
type EnergyHandler struct {
	svc   *energy.Service
	store *energy.Store
}

// NewEnergyHandler builds the handler on the pack's service.
func NewEnergyHandler(svc *energy.Service) *EnergyHandler {
	return &EnergyHandler{svc: svc, store: svc.Store}
}

func energyOrg(c *gin.Context) (int, bool) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok || orgID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "choose an organization (X-Organization-ID)"})
		return 0, false
	}
	return orgID, true
}

func energyID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return 0, false
	}
	return id, true
}

func energyFail(c *gin.Context, err error) {
	var ve *energy.ValidationError
	switch {
	case errors.As(err, &ve):
		c.JSON(http.StatusBadRequest, gin.H{"error": ve.Msg})
	case errors.Is(err, energy.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.Is(err, energy.ErrInUse):
		c.JSON(http.StatusConflict, gin.H{"error": "in use: it has sub-meters", "code": "in_use"})
	default:
		log.Printf("[ENERGY] %s %s: %v", c.Request.Method, c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the energy request could not be processed"})
	}
}

// energySave binds a body into v, gives it the id of the path (0 for a
// create) and saves it for the organization: 201 for a create, 200 for a
// replace.
func energySave[T any](c *gin.Context, id int, v *T, setID func(*T, int), save func(context.Context, int, *T) (*T, error)) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	if err := c.ShouldBindJSON(v); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	setID(v, id)
	out, err := save(c.Request.Context(), org, v)
	if err != nil {
		energyFail(c, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, out)
}

// period reads ?from=&to= (days, to excluded); the current month of the
// organization's zone by default.
func (h *EnergyHandler) period(c *gin.Context, org int) (energy.Period, bool) {
	from, to := c.Query("from"), c.Query("to")
	if from == "" {
		now := time.Now().In(h.store.SiteZone(c.Request.Context(), org, 0))
		f := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		from, to = f.Format("2006-01-02"), f.AddDate(0, 1, 0).Format("2006-01-02")
	}
	p, err := energy.ParsePeriod(from, to)
	if err != nil {
		energyFail(c, err)
		return p, false
	}
	return p, true
}

func queryInt(c *gin.Context, name string) int {
	v, _ := strconv.Atoi(c.Query(name))
	return v
}

// Meta handles GET /api/energy/meta: carriers, kinds, modes, variable
// sources, the preset calendars, the report section types.
func (h *EnergyHandler) Meta(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"carriers":          energy.Carriers,
		"kinds":             []string{energy.KindGeneral, energy.KindSub, energy.KindVirtual},
		"modes":             []string{energy.ModeCounter, energy.ModePower},
		"variable_sources":  []string{energy.VarManual, energy.VarTag, energy.VarHDD, energy.VarCDD},
		"preset_calendars":  reports.Presets,
		"section_types":     []string{energy.SectionBalance, energy.SectionCost, energy.SectionEnPI, energy.SectionCO2, energy.SectionYoY, energy.SectionPeaks},
		"default_settings":  energy.DefaultSettings(),
		"default_threshold": energy.DefaultThresholds,
	})
}

// ---- settings ---------------------------------------------------------------

func (h *EnergyHandler) GetSettings(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	s, err := h.store.GetSettings(c.Request.Context(), org)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

func (h *EnergyHandler) PutSettings(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	s := energy.DefaultSettings()
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.store.PutSettings(c.Request.Context(), org, s); err != nil {
		energyFail(c, err)
		return
	}
	h.GetSettings(c)
}

// ---- meters -------------------------------------------------------------------

func (h *EnergyHandler) ListMeters(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	ms, err := h.store.ListMeters(c.Request.Context(), org)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, ms)
}

func (h *EnergyHandler) GetMeter(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	m, err := h.store.GetMeter(c.Request.Context(), org, id)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (h *EnergyHandler) saveMeter(c *gin.Context, id int) {
	energySave(c, id, &energy.Meter{Enabled: true}, func(m *energy.Meter, id int) { m.ID = id }, h.store.SaveMeter)
}

func (h *EnergyHandler) CreateMeter(c *gin.Context) { h.saveMeter(c, 0) }

func (h *EnergyHandler) UpdateMeter(c *gin.Context) {
	if id, ok := energyID(c); ok {
		h.saveMeter(c, id)
	}
}

func (h *EnergyHandler) DeleteMeter(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	if err := h.store.DeleteMeter(c.Request.Context(), org, id); err != nil {
		energyFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Profile handles GET /api/energy/meters/:id/profile?day=: the meter's
// quarter hours of a day.
func (h *EnergyHandler) Profile(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	m, err := h.store.GetMeter(ctx, org, id)
	if err != nil {
		energyFail(c, err)
		return
	}
	loc := h.store.SiteZone(ctx, org, m.SiteID)
	day := c.Query("day")
	if day == "" {
		day = time.Now().In(loc).Format("2006-01-02")
	}
	pts, err := h.store.Profile(ctx, org, id, day, loc)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"meter": m, "day": day, "timezone": loc.String(), "points": pts})
}

// ---- balance, dashboard, CO₂ ------------------------------------------------------

// Balance handles GET /api/energy/balance?from=&to=&site_id=.
func (h *EnergyHandler) Balance(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	p, ok := h.period(c, org)
	if !ok {
		return
	}
	b, err := h.store.Balance(c.Request.Context(), org, queryInt(c, "site_id"), p)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, b)
}

// Dashboard handles GET /api/energy/dashboard?from=&to=&site_id=.
func (h *EnergyHandler) Dashboard(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	p, ok := h.period(c, org)
	if !ok {
		return
	}
	d, err := h.store.Dashboard(c.Request.Context(), org, queryInt(c, "site_id"), p)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

func (h *EnergyHandler) co2Period(c *gin.Context, org int) (energy.Period, bool) {
	if y := queryInt(c, "year"); y > 0 {
		if y < 1990 || y > 2100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "year out of range"})
			return energy.Period{}, false
		}
		return energy.Period{From: fmt.Sprintf("%d-01-01", y), To: fmt.Sprintf("%d-01-01", y+1)}, true
	}
	return h.period(c, org)
}

// CO2 handles GET /api/energy/co2?year= (or from/to): Scope 1 and 2.
func (h *EnergyHandler) CO2(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	p, ok := h.co2Period(c, org)
	if !ok {
		return
	}
	inv, err := h.store.CO2(c.Request.Context(), org, p)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, inv)
}

// CO2Export handles GET /api/energy/co2/export?year=&format=csv|xlsx.
func (h *EnergyHandler) CO2Export(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	p, ok := h.co2Period(c, org)
	if !ok {
		return
	}
	inv, err := h.store.CO2(c.Request.Context(), org, p)
	if err != nil {
		energyFail(c, err)
		return
	}
	name := fmt.Sprintf("co2-%s-%s", p.From, p.To)
	switch c.DefaultQuery("format", "csv") {
	case "csv":
		b, err := energy.CO2CSV(inv)
		if err != nil {
			energyFail(c, err)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		c.Data(http.StatusOK, "text/csv; charset=utf-8", b)
	case "xlsx":
		b, err := energy.CO2XLSX(inv)
		if err != nil {
			energyFail(c, err)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="`+name+`.xlsx"`)
		c.Data(http.StatusOK, reports.ContentTypes["xlsx"], b)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "format is csv or xlsx"})
	}
}

// ---- factors ----------------------------------------------------------------------

func (h *EnergyHandler) ListFactors(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	fs, err := h.store.ListFactors(c.Request.Context(), org)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, fs)
}

// SaveFactor handles PUT /api/energy/factors: the organization's own
// factor of a carrier for a year; with "platform": true, the global
// administrator changes the platform's default.
func (h *EnergyHandler) SaveFactor(c *gin.Context) {
	var body struct {
		energy.Factor
		Platform bool `json:"platform"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var org *int
	if body.Platform {
		if !middleware.IsGlobalAdmin(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "only the global administrator changes the platform's defaults"})
			return
		}
	} else {
		o, ok := energyOrg(c)
		if !ok {
			return
		}
		org = &o
	}
	f, err := h.store.SaveFactor(c.Request.Context(), org, &body.Factor)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, f)
}

func (h *EnergyHandler) DeleteFactor(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	if err := h.store.DeleteFactor(c.Request.Context(), org, id); err != nil {
		energyFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---- tariffs ----------------------------------------------------------------------

func (h *EnergyHandler) ListTariffs(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	ts, err := h.store.ListTariffs(c.Request.Context(), org)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, ts)
}

func (h *EnergyHandler) saveTariff(c *gin.Context, id int) {
	energySave(c, id, &energy.Tariff{}, func(t *energy.Tariff, id int) { t.ID = id }, h.store.SaveTariff)
}

func (h *EnergyHandler) CreateTariff(c *gin.Context) { h.saveTariff(c, 0) }

func (h *EnergyHandler) UpdateTariff(c *gin.Context) {
	if id, ok := energyID(c); ok {
		h.saveTariff(c, id)
	}
}

func (h *EnergyHandler) DeleteTariff(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	if err := h.store.DeleteTariff(c.Request.Context(), org, id); err != nil {
		energyFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---- variables ------------------------------------------------------------------------

func (h *EnergyHandler) ListVariables(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	vs, err := h.store.ListVariables(c.Request.Context(), org)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, vs)
}

func (h *EnergyHandler) saveVariable(c *gin.Context, id int) {
	energySave(c, id, &energy.Variable{}, func(v *energy.Variable, id int) { v.ID = id }, h.store.SaveVariable)
}

func (h *EnergyHandler) CreateVariable(c *gin.Context) { h.saveVariable(c, 0) }

func (h *EnergyHandler) UpdateVariable(c *gin.Context) {
	if id, ok := energyID(c); ok {
		h.saveVariable(c, id)
	}
}

func (h *EnergyHandler) DeleteVariable(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	if err := h.store.DeleteVariable(c.Request.Context(), org, id); err != nil {
		energyFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// VariableValues handles GET /api/energy/variables/:id/values?from=&to=.
func (h *EnergyHandler) VariableValues(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	p, ok := h.period(c, org)
	if !ok {
		return
	}
	if _, err := h.store.GetVariable(c.Request.Context(), org, id); err != nil {
		energyFail(c, err)
		return
	}
	vals, err := h.store.Values(c.Request.Context(), org, id, p.From, p.To)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, vals)
}

// PutVariableValues handles PUT /api/energy/variables/:id/values: values
// typed in, [{day, value}].
func (h *EnergyHandler) PutVariableValues(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	var vals []energy.DayValue
	if err := c.ShouldBindJSON(&vals); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.store.PutValues(c.Request.Context(), org, id, vals); err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"stored": len(vals)})
}

// ---- EnPIs and baselines --------------------------------------------------------------

func (h *EnergyHandler) ListEnPIs(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	es, err := h.store.ListEnPIs(c.Request.Context(), org)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, es)
}

func (h *EnergyHandler) saveEnPI(c *gin.Context, id int) {
	energySave(c, id, &energy.EnPI{}, func(e *energy.EnPI, id int) { e.ID = id }, h.store.SaveEnPI)
}

func (h *EnergyHandler) CreateEnPI(c *gin.Context) { h.saveEnPI(c, 0) }

func (h *EnergyHandler) UpdateEnPI(c *gin.Context) {
	if id, ok := energyID(c); ok {
		h.saveEnPI(c, id)
	}
}

func (h *EnergyHandler) DeleteEnPI(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	if err := h.store.DeleteEnPI(c.Request.Context(), org, id); err != nil {
		energyFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// EnPISeries handles GET /api/energy/enpis/:id/series?from=&to=.
func (h *EnergyHandler) EnPISeries(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	p, ok := h.period(c, org)
	if !ok {
		return
	}
	rep, err := h.store.EnPISeries(c.Request.Context(), org, id, p)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, rep)
}

func (h *EnergyHandler) ListBaselines(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	bs, err := h.store.ListBaselines(c.Request.Context(), org)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, bs)
}

func (h *EnergyHandler) GetBaseline(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	b, err := h.store.GetBaseline(c.Request.Context(), org, id)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, b)
}

func (h *EnergyHandler) saveBaseline(c *gin.Context, id int) {
	energySave(c, id, &energy.Baseline{}, func(b *energy.Baseline, id int) { b.ID = id }, h.store.SaveBaseline)
}

// CreateBaseline handles POST /api/energy/baselines: the model is fitted
// when it is saved.
func (h *EnergyHandler) CreateBaseline(c *gin.Context) { h.saveBaseline(c, 0) }

func (h *EnergyHandler) UpdateBaseline(c *gin.Context) {
	if id, ok := energyID(c); ok {
		h.saveBaseline(c, id)
	}
}

// RefitBaseline handles POST /api/energy/baselines/:id/refit.
func (h *EnergyHandler) RefitBaseline(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	b, err := h.store.Refit(c.Request.Context(), org, id)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, b)
}

func (h *EnergyHandler) DeleteBaseline(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	if err := h.store.DeleteBaseline(c.Request.Context(), org, id); err != nil {
		energyFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// BaselineCusum handles GET /api/energy/baselines/:id/cusum?from=&to=: the
// reporting period day by day against the model (from report_from to today
// by default).
func (h *EnergyHandler) BaselineCusum(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	id, ok := energyID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	b, err := h.store.GetBaseline(ctx, org, id)
	if err != nil {
		energyFail(c, err)
		return
	}
	from, to := c.Query("from"), c.Query("to")
	if from == "" {
		from = b.ReportFrom
	}
	if to == "" {
		to = time.Now().In(h.store.SiteZone(ctx, org, 0)).AddDate(0, 0, 1).Format("2006-01-02")
	}
	p, err := energy.ParsePeriod(from, to)
	if err != nil {
		energyFail(c, err)
		return
	}
	rep, err := h.store.BaselineCusum(ctx, org, id, p)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, rep)
}

// ---- peaks --------------------------------------------------------------------------------

// Forecast handles GET /api/energy/peaks/forecast: the current quarter hour
// of every meter the peak alarm watches.
func (h *EnergyHandler) Forecast(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	fs, err := h.svc.CurrentForecasts(c.Request.Context(), org)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, fs)
}

// Peaks handles GET /api/energy/peaks?from=&to=&meter_id=&limit=: the
// recorded quarter hours, highest first.
func (h *EnergyHandler) Peaks(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	p, ok := h.period(c, org)
	if !ok {
		return
	}
	loc := h.store.SiteZone(c.Request.Context(), org, 0)
	from, _, _ := energy.DayBounds(p.From, loc)
	to, _, _ := energy.DayBounds(p.To, loc)
	ps, err := h.store.Peaks(c.Request.Context(), org, queryInt(c, "meter_id"), from, to, queryInt(c, "limit"))
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, ps)
}

// ---- aggregation ----------------------------------------------------------------------------

// Backfill handles POST /api/energy/backfill {from, to}: the days (both
// included) computed again now, for this organization. Synchronous: the
// answer says how many days and rows were written, and how many days of a
// meter were kept as they were because the history no longer tells of them.
func (h *EnergyHandler) Backfill(c *gin.Context) {
	org, ok := energyOrg(c)
	if !ok {
		return
	}
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.To == "" {
		body.To = body.From
	}
	started := time.Now()
	res, err := h.svc.Aggregator.Compute(c.Request.Context(), org, body.From, body.To)
	if err != nil {
		energyFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"days": res.Days, "rows": res.Rows, "meters": res.Meters, "kept": res.Kept, "seconds": time.Since(started).Seconds()})
}
