package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus"
)

// WMBusHandler serves a wireless M-Bus gateway's meters:
//
//	GET    /api/gateways/:id/wmbus/meters             meters heard, their records, whether they decrypt
//	PUT    /api/gateways/:id/wmbus/meters/:meter/key  a meter's AES key (stored encrypted)
//	DELETE /api/gateways/:id/wmbus/meters/:meter/key  forget it
//	POST   /api/gateways/:id/wmbus/import             tags from meters or records
//
// driver-wmbus writes wmbus_meters as it hears telegrams; keys are kept in
// wmbus_keys, encrypted with the gateway's key, and never shown back.
type WMBusHandler struct {
	db   *sql.DB
	mqtt MQTTClient
}

// NewWMBusHandler builds the handler.
func NewWMBusHandler(db *sql.DB, mqtt MQTTClient) *WMBusHandler {
	return &WMBusHandler{db: db, mqtt: mqtt}
}

func (h *WMBusHandler) wmbusGateway(c *gin.Context) (int, bool) {
	return gatewayOfDriver(c, h.db, "WMBUS", "wireless M-Bus")
}

// WMBusMeter is a meter as last heard.
type WMBusMeter struct {
	ID           string        `json:"id"`
	Manufacturer string        `json:"manufacturer"`
	Version      *int          `json:"version"`
	DeviceType   *int          `json:"device_type"`
	MediumName   string        `json:"medium_name"`
	Mode         string        `json:"mode"`
	RSSI         *int          `json:"rssi_dbm"`
	Security     int           `json:"security"` // 0 none, 5 AES-CBC, -1 ELL AES-CTR
	Encrypted    bool          `json:"encrypted"`
	HasKey       bool          `json:"has_key"`
	Decrypted    bool          `json:"decrypted"`
	Error        *string       `json:"error,omitempty"`
	Records      []mbus.Record `json:"records"`
	Telegrams    int64         `json:"telegrams"`
	FirstSeen    time.Time     `json:"first_seen"`
	LastSeen     time.Time     `json:"last_seen"`
	Imported     []int         `json:"imported"`
}

// Meters lists the meters heard, most recent first.
// GET /api/gateways/:id/wmbus/meters.
func (h *WMBusHandler) Meters(c *gin.Context) {
	gw, ok := h.wmbusGateway(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	meters, err := h.meters(ctx, gw)
	var imported map[string][]int
	if err == nil {
		imported, err = wmbusCatalog(meters).imported(ctx, h.db, gw)
	}
	if err != nil {
		log.Printf("[WMBUS] meters of gateway %d: %v", gw, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the meters"})
		return
	}
	for i := range meters {
		meters[i].Imported = imported[meters[i].ID]
	}
	c.JSON(http.StatusOK, gin.H{"meters": meters, "keys_storable": crypto.KeyConfigured()})
}

func (h *WMBusHandler) meters(ctx context.Context, gw int) ([]WMBusMeter, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT m.meter_id, m.manufacturer, m.version, m.device_type, m.medium_name, m.mode, m.rssi_dbm, m.security,
		       m.decrypted, m.error, m.records, m.telegrams, m.first_seen, m.last_seen, k.meter_id IS NOT NULL
		FROM wmbus_meters m LEFT JOIN wmbus_keys k ON k.gateway_id = m.gateway_id AND k.meter_id = m.meter_id
		WHERE m.gateway_id = $1 ORDER BY m.last_seen DESC, m.meter_id`, gw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []WMBusMeter{}
	for rows.Next() {
		var m WMBusMeter
		var raw []byte
		if err := rows.Scan(&m.ID, &m.Manufacturer, &m.Version, &m.DeviceType, &m.MediumName, &m.Mode, &m.RSSI, &m.Security,
			&m.Decrypted, &m.Error, &raw, &m.Telegrams, &m.FirstSeen, &m.LastSeen, &m.HasKey); err != nil {
			return nil, err
		}
		if m.Records, err = meterRecords(raw); err != nil {
			return nil, err
		}
		m.Encrypted = m.Security != 0 || (m.Error != nil && strings.Contains(*m.Error, "encrypted"))
		out = append(out, m)
	}
	return out, rows.Err()
}

func wmbusCatalog(meters []WMBusMeter) catalog {
	out := catalog{}
	for i := range meters {
		out[meters[i].ID] = meters[i].Records
	}
	return out
}

var meterIDRE = regexp.MustCompile(`^[0-9]{8}$`)

// WMBusKeyRequest is a meter's key: 32 hex digits.
type WMBusKeyRequest struct {
	Key string `json:"key"`
}

// SetKey stores a meter's key, encrypted. 409 when the server has no
// ENCRYPTION_KEY: a key is never stored in the clear.
// PUT /api/gateways/:id/wmbus/meters/:meter/key.
func (h *WMBusHandler) SetKey(c *gin.Context) {
	if !crypto.KeyConfigured() {
		// Said before anything else: nothing the request holds can change it.
		c.JSON(http.StatusConflict, gin.H{"error": "a meter's key cannot be stored encrypted: set ENCRYPTION_KEY (32 characters) on the server"})
		return
	}
	gw, ok := h.wmbusGateway(c)
	if !ok {
		return
	}
	meter := c.Param("meter")
	if !meterIDRE.MatchString(meter) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "meter: the eight digits of its id"})
		return
	}
	var req WMBusKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	key, err := wmbus.ParseKey(req.Key)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	enc, err := crypto.SealWith(crypto.GatewayKey(gw), strings.ToUpper(fmt.Sprintf("%x", key)))
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf(
			"the key cannot be stored encrypted: set ENCRYPTION_KEY (32 characters) on the server (%v)", err)})
		return
	}
	user, _ := middleware.GetUsername(c)
	if _, err := h.db.ExecContext(c.Request.Context(), `
		INSERT INTO wmbus_keys (gateway_id, meter_id, key_enc, updated_at, updated_by) VALUES ($1, $2, $3, now(), $4)
		ON CONFLICT (gateway_id, meter_id) DO UPDATE SET key_enc = EXCLUDED.key_enc, updated_at = now(), updated_by = EXCLUDED.updated_by`,
		gw, meter, enc, user); err != nil {
		log.Printf("[WMBUS] key of %s: %v", meter, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to store the key"})
		return
	}
	reloadGateway(h.mqtt, gw)
	c.JSON(http.StatusOK, gin.H{"meter": meter, "has_key": true})
}

// DeleteKey forgets a meter's key.
// DELETE /api/gateways/:id/wmbus/meters/:meter/key.
func (h *WMBusHandler) DeleteKey(c *gin.Context) {
	gw, ok := h.wmbusGateway(c)
	if !ok {
		return
	}
	res, err := h.db.ExecContext(c.Request.Context(), `DELETE FROM wmbus_keys WHERE gateway_id = $1 AND meter_id = $2`, gw, c.Param("meter"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete the key"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "the meter has no key"})
		return
	}
	reloadGateway(h.mqtt, gw)
	c.Status(http.StatusNoContent)
}

// WMBusImportPoint is one record of one meter.
type WMBusImportPoint struct {
	Meter  string `json:"meter"`
	Record int    `json:"record"`
	Name   string `json:"name"`
}

// WMBusImportRequest: whole meters (their current values), and/or records.
type WMBusImportRequest struct {
	Meters    []string           `json:"meters"`
	Points    []WMBusImportPoint `json:"points"`
	Historize *bool              `json:"historize"`
}

// Import makes tags of meters' records.
// POST /api/gateways/:id/wmbus/import.
func (h *WMBusHandler) Import(c *gin.Context) {
	gw, ok := h.wmbusGateway(c)
	if !ok {
		return
	}
	var req WMBusImportRequest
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
		log.Printf("[WMBUS] meters of gateway %d: %v", gw, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the meters"})
		return
	}
	wanted, errs := wmbusWanted(meters, &req)
	historize := req.Historize == nil || *req.Historize
	created, skipped, err := createImportedTags(c, h.db, gw, wanted, historize, wmbusCatalog(meters).place)
	if err != nil {
		tagError(c, err)
		return
	}
	if created > 0 {
		reloadGateway(h.mqtt, gw)
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped, "errors": errs})
}

// wmbusWanted turns an import request into tags: a whole meter is its current
// values, a point the record asked. The tags name the record by its header: a
// meter sends telegrams of more than one kind, and the place changes.
func wmbusWanted(meters []WMBusMeter, req *WMBusImportRequest) ([]importTag, []string) {
	byID := map[string]*WMBusMeter{}
	for i := range meters {
		byID[meters[i].ID] = &meters[i]
	}
	wanted, errs := []importTag{}, []string{}
	add := func(m *WMBusMeter, r *mbus.Record, name string) {
		if name == "" {
			name = recordAlias(m.MediumName, m.ID, r)
		}
		wanted = append(wanted, importTag{code: m.ID + "/" + r.Key, alias: name, dataType: r.DataType, unit: r.Unit})
	}
	for _, id := range req.Meters {
		m := byID[strings.TrimSpace(id)]
		switch {
		case m == nil:
			errs = append(errs, fmt.Sprintf("meter %s was not heard", id))
			continue
		case len(m.Records) == 0:
			errs = append(errs, fmt.Sprintf("meter %s: no records yet (encrypted? give it its key)", id))
			continue
		}
		for i := range m.Records {
			if r := &m.Records[i]; currentValue(r) {
				add(m, r, "")
			}
		}
	}
	for _, p := range req.Points {
		m := byID[strings.TrimSpace(p.Meter)]
		if m == nil || p.Record < 0 || p.Record >= len(m.Records) {
			errs = append(errs, fmt.Sprintf("record %s/%d was not heard", p.Meter, p.Record))
			continue
		}
		add(m, &m.Records[p.Record], strings.TrimSpace(p.Name))
	}
	return wanted, errs
}
