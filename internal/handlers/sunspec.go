package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/sunspec"
)

// SunSpecHandler serves a Modbus gateway's SunSpec device (renewables):
//
//	POST /api/gateways/:id/sunspec/discover  walk the model chain (driver-modbus)
//	GET  /api/gateways/:id/sunspec           the models found, their points decoded
//	POST /api/gateways/:id/sunspec/import    tags from models or points, with their scale factors
type SunSpecHandler struct {
	db   *sql.DB
	mqtt MQTTClient
}

// NewSunSpecHandler builds the handler.
func NewSunSpecHandler(db *sql.DB, mqtt MQTTClient) *SunSpecHandler {
	return &SunSpecHandler{db: db, mqtt: mqtt}
}

func (h *SunSpecHandler) gateway(c *gin.Context) (int, bool) {
	return gatewayOfDriver(c, h.db, "MODBUS_TCP", "Modbus")
}

// Discover asks driver-modbus to walk the chain.
// POST /api/gateways/:id/sunspec/discover {"base": 40000} (optional).
func (h *SunSpecHandler) Discover(c *gin.Context) {
	gw, ok := h.gateway(c)
	if !ok {
		return
	}
	var req struct {
		Base *int `json:"base"`
	}
	_ = c.ShouldBindJSON(&req)
	if req.Base != nil && (*req.Base < 0 || *req.Base > 65535) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "base is a register, 0-65535"})
		return
	}
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}
	payload, _ := json.Marshal(req)
	if err := h.mqtt.Publish(fmt.Sprintf("sys/sunspec/discover/%d", gw), string(payload)); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to reach the driver"})
		return
	}
	_, _ = h.db.ExecContext(c.Request.Context(), `
		INSERT INTO sunspec_discovery (gateway_id, status, started_at) VALUES ($1, 'requested', now())
		ON CONFLICT (gateway_id) DO UPDATE SET status = 'requested', started_at = now(), finished_at = NULL, error = NULL`, gw)
	c.JSON(http.StatusAccepted, gin.H{"status": "requested"})
}

// SunSpecModel is a model found, decoded.
type SunSpecModel struct {
	ID      int             `json:"id"`
	Name    string          `json:"name"`
	Address int             `json:"address"`
	Length  int             `json:"length"`
	Known   bool            `json:"known"`
	Points  []sunspec.Value `json:"points"`
	Error   string          `json:"error,omitempty"`
}

func (h *SunSpecHandler) chain(ctx context.Context, gw int) ([]sunspec.Found, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT address, model_id, length, registers FROM sunspec_models
		WHERE gateway_id = $1 ORDER BY address`, gw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []sunspec.Found
	for rows.Next() {
		var f sunspec.Found
		var regs pq.Int64Array
		if err := rows.Scan(&f.Address, &f.ID, &f.Length, &regs); err != nil {
			return nil, err
		}
		f.Registers = make([]uint16, len(regs))
		for i, r := range regs {
			f.Registers[i] = uint16(r)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Models answers the chain, decoded.
// GET /api/gateways/:id/sunspec.
func (h *SunSpecHandler) Models(c *gin.Context) {
	gw, ok := h.gateway(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var disc struct {
		Status     string     `json:"status"`
		StartedAt  *time.Time `json:"started_at"`
		FinishedAt *time.Time `json:"finished_at"`
		Models     int        `json:"models"`
		Error      *string    `json:"error,omitempty"`
		Base       *int       `json:"base"`
	}
	var discovery interface{}
	if err := h.db.QueryRowContext(ctx, `SELECT status, started_at, finished_at, models, error, base
		FROM sunspec_discovery WHERE gateway_id = $1`, gw).Scan(&disc.Status, &disc.StartedAt, &disc.FinishedAt,
		&disc.Models, &disc.Error, &disc.Base); err == nil {
		discovery = disc
	}
	chain, err := h.chain(ctx, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the models"})
		return
	}
	models := []SunSpecModel{}
	for i := range chain {
		m := SunSpecModel{ID: chain[i].ID, Address: chain[i].Address, Length: chain[i].Length, Points: []sunspec.Value{}}
		if def, ok := sunspec.Model(chain[i].ID); ok {
			m.Name, m.Known = def.Name, true
			vals, derr := sunspec.Decode(&chain[i])
			if derr != nil {
				m.Error = derr.Error()
			} else {
				for k := range vals {
					if !math.IsNaN(vals[k].Value) && !math.IsInf(vals[k].Value, 0) {
						m.Points = append(m.Points, vals[k])
					}
				}
			}
		}
		models = append(models, m)
	}
	c.JSON(http.StatusOK, gin.H{"discovery": discovery, "device": sunspec.Summarize(chain), "models": models})
}

// SunSpecImportRequest: whole models (their monitoring points) and/or
// single points ({model, point}); every one becomes a Modbus tag.
type SunSpecImportRequest struct {
	Models []int `json:"models"`
	Points []struct {
		Model int    `json:"model"`
		Point string `json:"point"`
		Name  string `json:"name"`
	} `json:"points"`
	Prefix    string `json:"prefix"`
	Historize *bool  `json:"historize"`
}

// Import makes the tags, each with its scale factor as scaling.
// POST /api/gateways/:id/sunspec/import.
//
//nolint:gocyclo // models and points, each refused with its reason
func (h *SunSpecHandler) Import(c *gin.Context) {
	gw, ok := h.gateway(c)
	if !ok {
		return
	}
	var req SunSpecImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Models) == 0 && len(req.Points) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "send models or points"})
		return
	}
	ctx := c.Request.Context()
	var zeroBased bool
	if err := h.db.QueryRowContext(ctx, `SELECT COALESCE(zero_based, true) FROM gateways WHERE id = $1`, gw).Scan(&zeroBased); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the gateway"})
		return
	}
	chain, err := h.chain(ctx, gw)
	if err != nil || len(chain) == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "no SunSpec model found yet: run the discovery first"})
		return
	}
	values := map[int]map[string]sunspec.Value{}
	for i := range chain {
		vals, derr := sunspec.Decode(&chain[i])
		if derr != nil {
			continue
		}
		if values[chain[i].ID] == nil { // the first model of an ID (a device with two meters: the first)
			values[chain[i].ID] = map[string]sunspec.Value{}
			for k := range vals {
				values[chain[i].ID][vals[k].Point] = vals[k]
			}
		}
	}
	type want struct {
		model int
		point string
		name  string
	}
	var wants []want
	var errs []string
	for _, m := range req.Models {
		pts, known := sunspec.MonitoringPoints[m]
		if !known || values[m] == nil {
			errs = append(errs, fmt.Sprintf("model %d: not found on the device, or not one with monitoring points", m))
			continue
		}
		for _, p := range pts {
			wants = append(wants, want{model: m, point: p})
		}
	}
	for _, p := range req.Points {
		wants = append(wants, want{model: p.Model, point: p.Point, name: strings.TrimSpace(p.Name)})
	}
	prefix := strings.TrimSpace(req.Prefix)
	if prefix == "" {
		prefix = "sunspec"
	}
	created, skipped := 0, 0
	historize := req.Historize == nil || *req.Historize
	for _, w := range wants {
		v, found := values[w.model][w.point]
		if !found {
			errs = append(errs, fmt.Sprintf("model %d has no point %s", w.model, w.point))
			continue
		}
		if !v.Implemented {
			skipped++
			continue
		}
		code, dataType, factor, ok := sunspec.TagFor(&v, zeroBased)
		if !ok {
			skipped++
			continue
		}
		name := w.name
		if name == "" {
			name = fmt.Sprintf("%s_%d_%s", prefix, w.model, strings.ToLower(v.Point))
		}
		made, err := h.insertTag(ctx, gw, code, name, dataType, v.Units, factor, historize)
		if err != nil {
			log.Printf("[SUNSPEC] import %s: %v", name, err)
			errs = append(errs, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		if made {
			created++
		} else {
			skipped++
		}
	}
	if created > 0 && h.mqtt != nil {
		_ = h.mqtt.Publish(fmt.Sprintf("sys/command/reload/%d", gw), "reload")
	}
	if errs == nil {
		errs = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped, "errors": errs})
}

// insertTag makes one tag unless its code is on the gateway already; a
// scale factor other than 1 becomes the tag's linear scaling (raw 0→0,
// 1→factor), so the value is in the point's units.
func (h *SunSpecHandler) insertTag(ctx context.Context, gw int, code, alias, dataType, unit string, factor float64,
	historize bool) (bool, error) {
	var exists bool
	if err := h.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tags WHERE gateway_id = $1 AND code = $2)`, gw, code).
		Scan(&exists); err != nil || exists {
		return false, err
	}
	scaled := factor != 1
	euMax := factor
	decimals := 2
	if factor < 1 {
		decimals = int(math.Min(6, math.Ceil(-math.Log10(factor))))
	}
	_, err := h.db.ExecContext(ctx, `
		INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order, scaling_enabled, scaling_raw_min,
			scaling_raw_max, scaling_eu_min, scaling_eu_max, scaling_clamp, eu_unit, eu_decimals)
		VALUES ($1, $2, $3, $4, $5, COALESCE((SELECT max(sort_order) FROM tags WHERE gateway_id = $1), 0) + 1,
			$6, 0, 1, 0, $7, false, $8, $9)`,
		gw, code, alias, dataType, historize, scaled, euMax, unit, decimals)
	return err == nil, err
}
