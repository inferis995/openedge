// Package handlers — the Aeroporti pack (docs/AIRPORT.md): flights and AODB
// connectors, gates with their flight-driven HVAC, PCA and 400 Hz
// chargeback, AGL and BHS systems, KPIs. The logic is in internal/airport.
package handlers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/airport"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
)

// AirportHandler serves /api/airport.
type AirportHandler struct {
	Store *airport.Store
	// Current is a tag's live value (core-api: Redis), for the systems'
	// states.
	Current func(tagID int) (float64, bool)
	// Kick asks the gates' executor to run now (after an override).
	Kick func()
	// SystemCleared clears the alarm of a system being deleted.
	SystemCleared func(ctx context.Context, org int, s *airport.System, alarmID int)
}

func (h *AirportHandler) fail(c *gin.Context, err error) {
	storeError(c, err, airport.ErrNotFound, airport.IsValidation)
}

func (h *AirportHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

// GetSettings GET /api/airport/settings.
func (h *AirportHandler) GetSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

// PutSettings PUT /api/airport/settings.
func (h *AirportHandler) PutSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s := airport.DefaultSettings()
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.PutSettings(c.Request.Context(), org, s); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.settings", map[string]interface{}{"org_id": org, "settings": s})
	c.JSON(http.StatusOK, s)
}

// ── gates ───────────────────────────────────────────────────────────────

// ListGates GET /api/airport/gates: the gates with their state, the HVAC
// they should have now and their next window.
func (h *AirportHandler) ListGates(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	gates, err := h.Store.ListGates(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	s, err := h.Store.GetSettings(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	now := time.Now()
	type row struct {
		airport.Gate
		Desired string          `json:"desired"`
		Window  *airport.Window `json:"window,omitempty"`
		Next    *airport.Window `json:"next,omitempty"`
	}
	out := []row{}
	for i := range gates {
		g := &gates[i]
		plan, err := h.Store.Plan(ctx, org, g, &s, now.Add(-6*time.Hour), now.Add(24*time.Hour), now)
		if err != nil {
			h.fail(c, err)
			return
		}
		out = append(out, row{Gate: *g, Desired: plan.Desired, Window: airport.Due(plan.Windows, now), Next: plan.Next})
	}
	c.JSON(http.StatusOK, out)
}

// SaveGate POST /api/airport/gates, PUT /api/airport/gates/:id.
func (h *AirportHandler) SaveGate(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id := 0
	if c.Param("id") != "" {
		if id, ok = intParam(c, "id"); !ok {
			return
		}
	}
	g := airport.Gate{Enabled: true, OnValue: 1}
	if err := c.ShouldBindJSON(&g); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	out, err := h.Store.SaveGate(c.Request.Context(), org, id, &g)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.gate.save", map[string]interface{}{"org_id": org, "gate_id": out.ID, "code": out.Code, "hvac_tag_id": out.HVACTag})
	if id == 0 {
		c.JSON(http.StatusCreated, out)
		return
	}
	c.JSON(http.StatusOK, out)
}

// DeleteGate DELETE /api/airport/gates/:id.
func (h *AirportHandler) DeleteGate(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteGate(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.gate.delete", map[string]interface{}{"org_id": org, "gate_id": id})
	c.Status(http.StatusNoContent)
}

// SetMode PUT /api/airport/gates/:id/mode {mode: auto|on|off, until?}: the
// manual override of a gate's HVAC, audited; the executor acts at once.
func (h *AirportHandler) SetMode(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Mode  string     `json:"mode"`
		Until *time.Time `json:"until"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g, err := h.Store.SetMode(c.Request.Context(), org, id, body.Mode, body.Until, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.gate.mode", map[string]interface{}{"org_id": org, "gate_id": id, "code": g.Code, "mode": g.Mode, "until": g.ModeUntil})
	if h.Kick != nil {
		h.Kick()
	}
	c.JSON(http.StatusOK, g)
}

// GatePlan GET /api/airport/gates/:id/plan?from=&to=: the gate's flights,
// windows and commands (default from 6 hours ago to 24 hours ahead), the
// timeline of its HVAC.
func (h *AirportHandler) GatePlan(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now.Add(-6*time.Hour), now.Add(24*time.Hour))
	if !ok {
		return
	}
	ctx := c.Request.Context()
	g, err := h.Store.GetGate(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	s, err := h.Store.GetSettings(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	plan, err := h.Store.Plan(ctx, org, g, &s, from, to, now)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, plan)
}

// windowQuery reads from/to with defaults.
func windowQuery(c *gin.Context, from, to time.Time) (time.Time, time.Time, bool) {
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"from", &from}, {"to", &to}} {
		if s := c.Query(p.name); s != "" {
			t, err := parseHistoryTime(s)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": p.name + ": " + err.Error()})
				return from, to, false
			}
			*p.dst = t
		}
	}
	if !to.After(from) || to.Sub(from) > 400*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from must be before to, at most 400 days apart"})
		return from, to, false
	}
	return from, to, true
}

// ── flights ─────────────────────────────────────────────────────────────

// ListFlights GET /api/airport/flights?from=&to=&gate=&airline=: the flight
// board (default from 3 hours ago to 24 hours ahead).
func (h *AirportHandler) ListFlights(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now.Add(-3*time.Hour), now.Add(24*time.Hour))
	if !ok {
		return
	}
	list, err := h.Store.ListFlights(c.Request.Context(), org, airport.FlightFilter{From: from, To: to, Gate: c.Query("gate"), Airline: c.Query("airline")})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveFlight POST /api/airport/flights: one flight entered by hand, as a
// record of the AODB would carry it (idempotent like an import).
func (h *AirportHandler) SaveFlight(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var raw map[string]interface{}
	if err := c.ShouldBindJSON(&raw); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the body is a record: {flight, direction, scheduled, estimated, gate, airline, …}"})
		return
	}
	rec := airport.Record{}
	for k, v := range raw {
		if v != nil {
			rec[k] = strings.TrimSpace(fmt.Sprint(v))
		}
	}
	res, err := h.Store.Import(c.Request.Context(), org, []airport.Record{rec}, &airport.Format{}, "manual", nil)
	if err != nil {
		h.fail(c, err)
		return
	}
	if res.Errors > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": res.Notes[0]})
		return
	}
	h.audit(c, "airport.flight.save", map[string]interface{}{"org_id": org, "flight": rec[airport.FFlight], "result": res})
	c.JSON(http.StatusOK, res)
}

// SetPassengers PUT /api/airport/flights/:id/passengers {passengers}.
func (h *AirportHandler) SetPassengers(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Passengers int `json:"passengers"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.SetPassengers(c.Request.Context(), org, int64(id), body.Passengers); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.flight.passengers", map[string]interface{}{"org_id": org, "flight_id": id, "passengers": body.Passengers})
	c.JSON(http.StatusOK, gin.H{"id": id, "passengers": body.Passengers})
}

// DeleteFlight DELETE /api/airport/flights/:id.
func (h *AirportHandler) DeleteFlight(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteFlight(c.Request.Context(), org, int64(id)); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.flight.delete", map[string]interface{}{"org_id": org, "flight_id": id})
	c.Status(http.StatusNoContent)
}

// ── connectors ──────────────────────────────────────────────────────────

// Fields GET /api/airport/fields: the fields a mapping can fill.
func (h *AirportHandler) Fields(c *gin.Context) { c.JSON(http.StatusOK, airport.Fields) }

// ListConnectors GET /api/airport/connectors.
func (h *AirportHandler) ListConnectors(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListConnectors(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetConnector GET /api/airport/connectors/:id.
func (h *AirportHandler) GetConnector(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	cn, err := h.Store.GetConnector(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, cn)
}

// SaveConnector POST /api/airport/connectors, PUT /api/airport/connectors/:id.
func (h *AirportHandler) SaveConnector(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id := 0
	if c.Param("id") != "" {
		if id, ok = intParam(c, "id"); !ok {
			return
		}
	}
	var in airport.ConnectorInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cn, err := h.Store.SaveConnector(c.Request.Context(), org, id, &in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.connector.save", map[string]interface{}{"org_id": org, "connector_id": cn.ID, "name": cn.Name, "kind": cn.Kind})
	if id == 0 {
		c.JSON(http.StatusCreated, cn)
		return
	}
	c.JSON(http.StatusOK, cn)
}

// DeleteConnector DELETE /api/airport/connectors/:id.
func (h *AirportHandler) DeleteConnector(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteConnector(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.connector.delete", map[string]interface{}{"org_id": org, "connector_id": id})
	c.Status(http.StatusNoContent)
}

func (h *AirportHandler) connector(c *gin.Context) (int, *airport.Connector, bool) {
	org, ok := orgOf(c)
	if !ok {
		return 0, nil, false
	}
	id, ok := intParam(c, "id")
	if !ok {
		return 0, nil, false
	}
	cn, err := h.Store.GetConnector(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return 0, nil, false
	}
	return org, cn, true
}

// RunConnector POST /api/airport/connectors/:id/run: pulls the plan now.
func (h *AirportHandler) RunConnector(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	res, err := h.Store.Pull(c.Request.Context(), org, cn)
	if err != nil {
		if airport.IsValidation(err) {
			h.fail(c, err)
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	h.audit(c, "airport.connector.run", map[string]interface{}{"org_id": org, "connector_id": cn.ID, "result": res})
	c.JSON(http.StatusOK, res)
}

// ImportCSV POST /api/airport/connectors/:id/import: a CSV of the plan
// (body text/csv, or the multipart field "file").
func (h *AirportHandler) ImportCSV(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	var body io.Reader = c.Request.Body
	if fh, err := c.FormFile("file"); err == nil {
		f, err := fh.Open()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable upload"})
			return
		}
		defer func() { _ = f.Close() }()
		body = f
	}
	res, err := h.Store.ImportCSV(c.Request.Context(), org, cn, body)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.connector.import", map[string]interface{}{"org_id": org, "connector_id": cn.ID, "result": res})
	c.JSON(http.StatusOK, res)
}

// Push POST /api/airport/connectors/:id/push: the AODB sends the plan (a
// JSON document, the records at the connector's items_path).
func (h *AirportHandler) Push(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	doc, err := io.ReadAll(io.LimitReader(c.Request.Body, 20<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable body"})
		return
	}
	res, err := h.Store.ImportJSON(c.Request.Context(), org, cn, doc)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.connector.push", map[string]interface{}{"org_id": org, "connector_id": cn.ID, "result": res})
	c.JSON(http.StatusOK, res)
}

// ── systems ─────────────────────────────────────────────────────────────

// ListSystems GET /api/airport/systems: AGL circuits and BHS lines with
// their live state.
func (h *AirportHandler) ListSystems(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListSystems(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	for i := range list {
		s := &list[i]
		if h.Current != nil {
			if v, ok := h.Current(s.StateTagID); ok {
				s.State, s.StateText, s.Fault = &v, s.Text(v), s.IsFault(v)
			}
		}
	}
	c.JSON(http.StatusOK, list)
}

// SaveSystem POST /api/airport/systems, PUT /api/airport/systems/:id.
func (h *AirportHandler) SaveSystem(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id := 0
	if c.Param("id") != "" {
		if id, ok = intParam(c, "id"); !ok {
			return
		}
	}
	var s airport.System
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	out, err := h.Store.SaveSystem(c.Request.Context(), org, id, &s)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "airport.system.save", map[string]interface{}{"org_id": org, "system_id": out.ID, "kind": out.Kind, "name": out.Name})
	if id == 0 {
		c.JSON(http.StatusCreated, out)
		return
	}
	c.JSON(http.StatusOK, out)
}

// DeleteSystem DELETE /api/airport/systems/:id.
func (h *AirportHandler) DeleteSystem(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	alarm, err := h.Store.DeleteSystem(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	if alarm != nil && h.SystemCleared != nil {
		h.SystemCleared(ctx, org, &airport.System{ID: id}, *alarm)
	}
	h.audit(c, "airport.system.delete", map[string]interface{}{"org_id": org, "system_id": id})
	c.Status(http.StatusNoContent)
}

// ── figures ─────────────────────────────────────────────────────────────

func (h *AirportHandler) period(c *gin.Context) (int, time.Time, time.Time, bool) {
	org, ok := orgOf(c)
	if !ok {
		return 0, time.Time{}, time.Time{}, false
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now.Add(-30*24*time.Hour), now)
	return org, from, to, ok
}

// Chargeback GET /api/airport/chargeback?from=&to=: PCA and 400 Hz per
// airline and flight (default the last 30 days).
func (h *AirportHandler) Chargeback(c *gin.Context) {
	org, from, to, ok := h.period(c)
	if !ok {
		return
	}
	rep, err := h.Store.Chargeback(c.Request.Context(), org, from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, rep)
}

// Savings GET /api/airport/savings?from=&to=: the gates' HVAC hours with the
// flights against their fixed schedule.
func (h *AirportHandler) Savings(c *gin.Context) {
	org, from, to, ok := h.period(c)
	if !ok {
		return
	}
	rep, err := h.Store.SavingsOver(c.Request.Context(), org, from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, rep)
}

// KPIs GET /api/airport/kpis?from=&to=.
func (h *AirportHandler) KPIs(c *gin.Context) {
	org, from, to, ok := h.period(c)
	if !ok {
		return
	}
	k, err := h.Store.KPIsOver(c.Request.Context(), org, from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, k)
}

// Actions GET /api/airport/actions?gate_id=&from=&to=: the HVAC commands
// sent (default the last 24 hours), newest last.
func (h *AirportHandler) Actions(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now.Add(-24*time.Hour), now.Add(time.Minute))
	if !ok {
		return
	}
	gate, _ := strconv.Atoi(c.Query("gate_id"))
	list, err := h.Store.ListActions(c.Request.Context(), org, gate, from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
	c.JSON(http.StatusOK, list)
}
