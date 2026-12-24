package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/mbus"
)

// MBusHandler serves an M-Bus gateway's meters:
//
//	POST /api/gateways/:id/mbus/discover   scan the bus (primary range, secondary search)
//	GET  /api/gateways/:id/mbus/meters     meters found, their records, the scan status
//	POST /api/gateways/:id/mbus/import     tags from meters or records
//
// The scan runs in driver-mbus, on the bus it reads; this is what it wrote to
// mbus_meters and mbus_discovery.
type MBusHandler struct {
	db   *sql.DB
	mqtt MQTTClient
}

// NewMBusHandler builds the handler.
func NewMBusHandler(db *sql.DB, mqtt MQTTClient) *MBusHandler {
	return &MBusHandler{db: db, mqtt: mqtt}
}

func (h *MBusHandler) mbusGateway(c *gin.Context) (int, bool) {
	return gatewayOfDriver(c, h.db, "MBUS", "M-Bus")
}

// MBusDiscoverRequest limits the scan.
type MBusDiscoverRequest struct {
	Mode string `json:"mode"` // primary, secondary, both (default)
	Low  *int   `json:"low"`
	High *int   `json:"high"`
}

// Discover asks the driver to scan its bus.
// POST /api/gateways/:id/mbus/discover.
func (h *MBusHandler) Discover(c *gin.Context) {
	gw, ok := h.mbusGateway(c)
	if !ok {
		return
	}
	var req MBusDiscoverRequest
	_ = c.ShouldBindJSON(&req)
	if req.Mode == "" {
		req.Mode = "both"
	}
	if req.Mode != "primary" && req.Mode != "secondary" && req.Mode != "both" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mode: primary, secondary or both"})
		return
	}
	for _, v := range []*int{req.Low, req.High} {
		if v != nil && (*v < 0 || *v > mbus.MaxPrimary) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "low and high: primary addresses 0-250"})
			return
		}
	}
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}
	payload, _ := json.Marshal(req)
	if err := h.mqtt.Publish(fmt.Sprintf("sys/mbus/discover/%d", gw), string(payload)); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to reach the driver"})
		return
	}
	_, _ = h.db.ExecContext(c.Request.Context(), `
		INSERT INTO mbus_discovery (gateway_id, status, started_at) VALUES ($1, 'requested', now())
		ON CONFLICT (gateway_id) DO UPDATE SET status = 'requested', started_at = now(), finished_at = NULL, error = NULL`, gw)
	c.JSON(http.StatusAccepted, gin.H{"status": "requested"})
}

// MBusMeter is a meter as the driver last read it.
type MBusMeter struct {
	Address      string        `json:"address"`
	Primary      *int          `json:"primary"`
	Secondary    string        `json:"secondary"`
	Manufacturer string        `json:"manufacturer"`
	Version      *int          `json:"version"`
	Medium       *int          `json:"medium"`
	MediumName   string        `json:"medium_name"`
	Records      []mbus.Record `json:"records"`
	ReadAt       *time.Time    `json:"read_at"`
	Error        *string       `json:"error,omitempty"`
	Imported     []int         `json:"imported"` // record indexes that are tags
}

// Meters lists the meters found and the scan status.
// GET /api/gateways/:id/mbus/meters.
func (h *MBusHandler) Meters(c *gin.Context) {
	gw, ok := h.mbusGateway(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var disc struct {
		Status     string     `json:"status"`
		StartedAt  *time.Time `json:"started_at"`
		FinishedAt *time.Time `json:"finished_at"`
		Meters     int        `json:"meters"`
		Error      *string    `json:"error,omitempty"`
	}
	var discovery interface{}
	if err := h.db.QueryRowContext(ctx, `SELECT status, started_at, finished_at, meters, error FROM mbus_discovery WHERE gateway_id = $1`, gw).
		Scan(&disc.Status, &disc.StartedAt, &disc.FinishedAt, &disc.Meters, &disc.Error); err == nil {
		discovery = disc
	}
	meters, err := h.meters(ctx, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the meters"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"discovery": discovery, "meters": meters})
}

func (h *MBusHandler) meters(ctx context.Context, gw int) ([]MBusMeter, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT address, primary_address, secondary, manufacturer, version, medium, medium_name, records, read_at, error
		FROM mbus_meters WHERE gateway_id = $1 ORDER BY primary_address NULLS LAST, secondary`, gw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	imported := h.importedRecords(ctx, gw)
	out := []MBusMeter{}
	for rows.Next() {
		var m MBusMeter
		var raw []byte
		if err := rows.Scan(&m.Address, &m.Primary, &m.Secondary, &m.Manufacturer, &m.Version, &m.Medium, &m.MediumName,
			&raw, &m.ReadAt, &m.Error); err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &m.Records)
		}
		m.Imported = imported[m.Address]
		if m.Imported == nil {
			m.Imported = []int{}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// importedRecords maps meter -> record indexes that are tags.
func (h *MBusHandler) importedRecords(ctx context.Context, gw int) map[string][]int {
	out := map[string][]int{}
	rows, err := h.db.QueryContext(ctx, `SELECT code FROM tags WHERE gateway_id = $1`, gw)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var code string
		if rows.Scan(&code) != nil {
			continue
		}
		if ref, err := mbus.ParsePointRef(code); err == nil {
			out[ref.Meter()] = append(out[ref.Meter()], ref.Record)
		}
	}
	return out
}

// MBusImportPoint is one record of one meter.
type MBusImportPoint struct {
	Address string `json:"address"`
	Record  int    `json:"record"`
	Name    string `json:"name"`
}

// MBusImportRequest: whole meters (their current values: instantaneous,
// storage 0), and/or single records.
type MBusImportRequest struct {
	Meters    []string          `json:"meters"`
	Points    []MBusImportPoint `json:"points"`
	Historize *bool             `json:"historize"`
}

// Import makes tags of meters' records.
// POST /api/gateways/:id/mbus/import.
func (h *MBusHandler) Import(c *gin.Context) {
	gw, ok := h.mbusGateway(c)
	if !ok {
		return
	}
	var req MBusImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Meters) == 0 && len(req.Points) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "send meters or points"})
		return
	}
	ctx := c.Request.Context()
	meters, err := h.meters(ctx, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the meters"})
		return
	}
	byAddr := map[string]*MBusMeter{}
	for i := range meters {
		byAddr[meters[i].Address] = &meters[i]
	}
	wanted, errs := mbusWanted(byAddr, &req)
	historize := true
	if req.Historize != nil {
		historize = *req.Historize
	}
	created, skipped, err := h.createTags(ctx, gw, wanted, historize)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "created": created})
		return
	}
	// The driver reads its tags when told to.
	if created > 0 && h.mqtt != nil {
		_ = h.mqtt.Publish(fmt.Sprintf("sys/command/reload/%d", gw), "reload")
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped, "errors": errs})
}

type mbusTag struct {
	code, alias, dataType, unit string
}

// mbusWanted turns the request into tags: a whole meter is its current
// values (instantaneous, storage 0, numeric), a point is the record asked.
func mbusWanted(byAddr map[string]*MBusMeter, req *MBusImportRequest) ([]mbusTag, []string) {
	var out []mbusTag
	var errs []string
	add := func(m *MBusMeter, r *mbus.Record, name string) {
		if name == "" {
			name = mbusAlias(m, r)
		}
		out = append(out, mbusTag{code: fmt.Sprintf("%s/%d", m.Address, r.Index), alias: name, dataType: r.DataType, unit: r.Unit})
	}
	for _, a := range req.Meters {
		m := byAddr[strings.TrimSpace(a)]
		if m == nil {
			errs = append(errs, fmt.Sprintf("meter %s was not found by a scan", a))
			continue
		}
		for i := range m.Records {
			r := &m.Records[i]
			if r.Function == "instantaneous" && r.Storage == 0 && r.Tariff == 0 && r.DataType == "REAL" && r.Quantity != "unknown" {
				add(m, r, "")
			}
		}
	}
	for _, p := range req.Points {
		m := byAddr[strings.TrimSpace(p.Address)]
		if m == nil || p.Record < 0 || p.Record >= len(m.Records) {
			errs = append(errs, fmt.Sprintf("record %s/%d was not found by a scan", p.Address, p.Record))
			continue
		}
		add(m, &m.Records[p.Record], strings.TrimSpace(p.Name))
	}
	return out, errs
}

// mbusAlias: "Heat 12345678 Energy", "… Energy (storage 1)", "… (tariff 2)".
func mbusAlias(m *MBusMeter, r *mbus.Record) string {
	medium := m.MediumName
	if medium == "" {
		medium = "Meter"
	}
	id := m.Secondary
	if id == "" {
		id = m.Address
	}
	s := fmt.Sprintf("%s %s %s", strings.ToUpper(medium[:1])+medium[1:], id, r.Description)
	if r.Function != "instantaneous" {
		s += " " + r.Function
	}
	if r.Storage > 0 {
		s += " (storage " + strconv.FormatUint(r.Storage, 10) + ")"
	}
	if r.Tariff > 0 {
		s += " (tariff " + strconv.FormatUint(r.Tariff, 10) + ")"
	}
	return s
}

func (h *MBusHandler) createTags(ctx context.Context, gw int, wanted []mbusTag, historize bool) (created, skipped int, err error) {
	existing := map[string]bool{}
	rows, qerr := h.db.QueryContext(ctx, `SELECT code FROM tags WHERE gateway_id = $1`, gw)
	if qerr != nil {
		return 0, 0, qerr
	}
	for rows.Next() {
		var code string
		if rows.Scan(&code) == nil {
			existing[code] = true
		}
	}
	_ = rows.Close()
	if qerr = rows.Err(); qerr != nil { // not knowing what is there, the import would add it twice
		return 0, 0, qerr
	}
	var order float64
	_ = h.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM tags WHERE gateway_id = $1`, gw).Scan(&order)
	for _, w := range wanted {
		if existing[w.code] {
			skipped++
			continue
		}
		order++
		if _, err = h.db.ExecContext(ctx, `
			INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order, eu_unit)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			gw, w.code, truncateAlias(w.alias), w.dataType, historize && w.dataType != "STRING", order, w.unit); err != nil {
			log.Printf("[MBUS] import %s: %v", w.code, err)
			return created, skipped, fmt.Errorf("failed to create tag %s", w.code)
		}
		existing[w.code] = true
		created++
	}
	return created, skipped, nil
}
