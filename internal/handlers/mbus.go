package handlers

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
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
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) { // no body: the whole bus
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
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
	if req.Low != nil && req.High != nil && *req.Low > *req.High {
		c.JSON(http.StatusBadRequest, gin.H{"error": "low is above high"})
		return
	}
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}
	// Written before the driver hears of it: what it writes comes after.
	ctx := c.Request.Context()
	if _, err := h.db.ExecContext(ctx, `
		INSERT INTO mbus_discovery (gateway_id, status, started_at) VALUES ($1, 'requested', now())
		ON CONFLICT (gateway_id) DO UPDATE SET status = 'requested', started_at = now(), finished_at = NULL, error = NULL`, gw); err != nil {
		log.Printf("[MBUS] discovery on gateway %d: %v", gw, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start the search"})
		return
	}
	payload, _ := json.Marshal(req)
	if err := h.mqtt.Publish(fmt.Sprintf("sys/mbus/discover/%d", gw), string(payload)); err != nil {
		_, _ = h.db.ExecContext(ctx, `
			UPDATE mbus_discovery SET status = 'error', finished_at = now(), error = 'the driver was not reached'
			WHERE gateway_id = $1`, gw)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to reach the driver"})
		return
	}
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
	var imported map[string][]int
	if err == nil {
		imported, err = mbusCatalog(meters).imported(ctx, h.db, gw)
	}
	if err != nil {
		log.Printf("[MBUS] meters of gateway %d: %v", gw, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the meters"})
		return
	}
	for i := range meters {
		meters[i].Imported = imported[meters[i].Address]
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
	out := []MBusMeter{}
	for rows.Next() {
		var m MBusMeter
		var raw []byte
		if err := rows.Scan(&m.Address, &m.Primary, &m.Secondary, &m.Manufacturer, &m.Version, &m.Medium, &m.MediumName,
			&raw, &m.ReadAt, &m.Error); err != nil {
			return nil, err
		}
		if m.Records, err = meterRecords(raw); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// meterRecords reads the records a driver stored, every digit of them.
func meterRecords(raw []byte) (records []mbus.Record, err error) {
	if len(raw) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	err = dec.Decode(&records)
	return records, err
}

// catalog is the records of a gateway's meters, by the meter's address.
type catalog map[string][]mbus.Record

func mbusCatalog(meters []MBusMeter) catalog {
	out := catalog{}
	for i := range meters {
		out[meters[i].Address] = meters[i].Records
	}
	return out
}

// place is the address of a record by its place, whichever way code names it
// ("5/0413" and "5/0" are one record): what makes two codes the same tag.
func (k catalog) place(code string) string {
	ref, err := mbus.ParsePointRef(code)
	if err != nil {
		return code
	}
	meter := ref.String()
	if ref.Key != "" {
		ref.Record = slices.IndexFunc(k[meter], func(r mbus.Record) bool { return r.Key == ref.Key })
		if ref.Record < 0 {
			return meter + "/" + ref.Key
		}
	}
	return fmt.Sprintf("%s/%d", meter, ref.Record)
}

// imported finds the records that are tags: their indexes, by meter.
func (k catalog) imported(ctx context.Context, db *sql.DB, gw int) (map[string][]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT code FROM tags WHERE gateway_id = $1`, gw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tags := map[string]bool{}
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		tags[k.place(code)] = true
	}
	out := map[string][]int{}
	for meter, records := range k {
		out[meter] = []int{}
		for i := range records {
			if tags[fmt.Sprintf("%s/%d", meter, i)] {
				out[meter] = append(out[meter], i)
			}
		}
	}
	return out, rows.Err()
}

// MBusImportPoint is one record of one meter.
type MBusImportPoint struct {
	Address string `json:"address"`
	Record  int    `json:"record"`
	Name    string `json:"name"`
}

// MBusImportRequest: whole meters (their current values), and/or single
// records.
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
	meters, err := h.meters(c.Request.Context(), gw)
	if err != nil {
		log.Printf("[MBUS] meters of gateway %d: %v", gw, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the meters"})
		return
	}
	wanted, errs := mbusWanted(meters, &req)
	historize := req.Historize == nil || *req.Historize
	created, skipped, err := createImportedTags(c, h.db, gw, wanted, historize, mbusCatalog(meters).place)
	if err != nil {
		tagError(c, err)
		return
	}
	if created > 0 {
		reloadGateway(h.mqtt, gw)
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped, "errors": errs})
}

// mbusWanted turns an import request into tags: a whole meter is its current
// values, a point the record asked.
func mbusWanted(meters []MBusMeter, req *MBusImportRequest) ([]importTag, []string) {
	byAddress := map[string]*MBusMeter{}
	for i := range meters {
		byAddress[meters[i].Address] = &meters[i]
	}
	wanted, errs := []importTag{}, []string{}
	add := func(m *MBusMeter, i int, name string) {
		r := &m.Records[i]
		if name == "" {
			name = recordAlias(m.MediumName, cmp.Or(m.Secondary, m.Address), r)
		}
		wanted = append(wanted, importTag{code: fmt.Sprintf("%s/%d", m.Address, i), alias: name, dataType: r.DataType, unit: r.Unit})
	}
	for _, a := range req.Meters {
		m := byAddress[strings.TrimSpace(a)]
		if m == nil {
			errs = append(errs, fmt.Sprintf("meter %s was not found by a scan", a))
			continue
		}
		for i := range m.Records {
			if currentValue(&m.Records[i]) {
				add(m, i, "")
			}
		}
	}
	for _, p := range req.Points {
		m := byAddress[strings.TrimSpace(p.Address)]
		if m == nil || p.Record < 0 || p.Record >= len(m.Records) {
			errs = append(errs, fmt.Sprintf("record %s/%d was not found by a scan", p.Address, p.Record))
			continue
		}
		add(m, p.Record, strings.TrimSpace(p.Name))
	}
	return wanted, errs
}

// currentValue says whether a record is a measurement of now: not last
// month's, not a peak, not a tariff's part, not a number or a text of the
// manufacturer's. One the meter cannot measure today is.
func currentValue(r *mbus.Record) bool {
	return r.Function == "instantaneous" && r.Storage == 0 && r.Tariff == 0 && r.DataType != "STRING" &&
		r.Quantity != "unknown" && r.Quantity != "manufacturer" && (r.Value != nil || r.Error != "") && r.Error != mbus.CutShort
}

// recordAlias: "Heat 12345678 Energy", "… Energy (storage 1)", "… (tariff 2)".
func recordAlias(medium, id string, r *mbus.Record) string {
	if medium == "" || strings.HasPrefix(medium, "0x") {
		medium = "Meter"
	}
	s := fmt.Sprintf("%s %s %s", strings.ToUpper(medium[:1])+medium[1:], id, r.Description)
	if r.Function != "instantaneous" {
		s += " " + r.Function
	}
	if r.Storage > 0 {
		s += fmt.Sprintf(" (storage %d)", r.Storage)
	}
	if r.Tariff > 0 {
		s += fmt.Sprintf(" (tariff %d)", r.Tariff)
	}
	if r.Subunit > 0 {
		s += fmt.Sprintf(" (subunit %d)", r.Subunit)
	}
	return s
}
