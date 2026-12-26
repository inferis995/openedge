package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/lorawan"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// LoRaWANHandler serves a LoRaWAN gateway's devices:
//
//	GET  /api/gateways/:id/lorawan/devices         the devices heard, with their fields
//	POST /api/gateways/:id/lorawan/devices/import  tags from their fields
//	POST /api/gateways/:id/lorawan/downlink        a message for a device
//
// driver-lorawan writes the devices in lorawan_devices as it hears them.
type LoRaWANHandler struct {
	db         *sql.DB
	mqttClient MQTTClient
}

// NewLoRaWANHandler builds the handler.
func NewLoRaWANHandler(db *sql.DB, mqttClient MQTTClient) *LoRaWANHandler {
	return &LoRaWANHandler{db: db, mqttClient: mqttClient}
}

func (h *LoRaWANHandler) gateway(c *gin.Context) (int, bool) {
	return gatewayOfDriver(c, h.db, "LORAWAN", "LoRaWAN")
}

// LoRaWANDevice is a device the driver has heard.
type LoRaWANDevice struct {
	ID        int       `json:"id"`
	DeviceID  string    `json:"device_id"`
	DevEUI    string    `json:"dev_eui"`
	LastSeen  time.Time `json:"last_seen"`
	LastRSSI  *float64  `json:"last_rssi"`
	LastSNR   *float64  `json:"last_snr"`
	LastFPort *int      `json:"last_f_port"`
	// AvailableFields are the fields a tag can read, each with its last value;
	// FieldTypes the data type that suits each.
	AvailableFields map[string]string `json:"available_fields"`
	FieldTypes      map[string]string `json:"field_types"`
	RawPayload      json.RawMessage   `json:"raw_payload,omitempty"`
	UplinkCount     int64             `json:"uplink_count"`
	// ExistingTags are the fields that have a tag, as device_id/field also
	// when the tag names the device by its DevEUI.
	ExistingTags []string `json:"existing_tags"`
}

// ListDevices lists the devices the gateway has heard.
// GET /api/gateways/:id/lorawan/devices.
func (h *LoRaWANHandler) ListDevices(c *gin.Context) {
	gw, ok := h.gateway(c)
	if !ok {
		return
	}
	devices, err := h.devices(c.Request.Context(), gw)
	if err != nil {
		log.Printf("[LORAWAN] reading the devices of gateway %d: %v", gw, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the devices"})
		return
	}
	c.JSON(http.StatusOK, devices)
}

func (h *LoRaWANHandler) devices(ctx context.Context, gw int) ([]LoRaWANDevice, error) {
	tags, err := tagstore.List(ctx, h.db, `WHERE t.gateway_id = $1`, gw)
	if err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT id, device_id, dev_eui, last_seen, last_rssi, last_snr, last_f_port, available_fields, raw_payload, uplink_count
		FROM lorawan_devices WHERE gateway_id = $1 ORDER BY last_seen DESC`, gw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []LoRaWANDevice{}
	for rows.Next() {
		d := LoRaWANDevice{AvailableFields: map[string]string{}, FieldTypes: map[string]string{}, ExistingTags: []string{}}
		var fields, raw []byte
		if err := rows.Scan(&d.ID, &d.DeviceID, &d.DevEUI, &d.LastSeen, &d.LastRSSI, &d.LastSNR, &d.LastFPort, &fields, &raw, &d.UplinkCount); err != nil {
			return nil, err
		}
		d.RawPayload = raw
		var values map[string]interface{}
		dec := json.NewDecoder(bytes.NewReader(fields))
		dec.UseNumber() // or a counter of 16 digits is shown as another number
		if err := dec.Decode(&values); err != nil {
			return nil, err
		}
		for field, v := range values {
			d.AvailableFields[field], d.FieldTypes[field] = fmt.Sprint(v), lorawan.Suggest(field, v)
			if v == nil {
				d.AvailableFields[field] = "null"
			}
		}
		source := lorawan.Event{Device: d.DeviceID, EUI: d.DevEUI}
		for i := range tags {
			if field, ok := source.Field(tags[i].Code); ok && !strings.HasPrefix(tags[i].Code, lorawan.Any+"/") {
				d.ExistingTags = append(d.ExistingTags, d.DeviceID+"/"+field)
			}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ImportTagsRequest are the fields to make tags of.
type ImportTagsRequest struct {
	Devices []ImportDevice `json:"devices"`
}

// ImportDevice is a device, by its name or its DevEUI.
type ImportDevice struct {
	DeviceID string        `json:"device_id"`
	Fields   []ImportField `json:"fields"`
}

// ImportField is a field as the list of the devices names it. Without a data
// type it is a REAL, or what suits the data of the radio.
type ImportField struct {
	Name      string `json:"name"`
	Alias     string `json:"alias"`
	DataType  string `json:"data_type"`
	Historize bool   `json:"historize"`
}

// ImportTags makes the tags of the fields asked for. One that cannot be saved
// does not take the others with it.
// POST /api/gateways/:id/lorawan/devices/import.
func (h *LoRaWANHandler) ImportTags(c *gin.Context) {
	gw, ok := h.gateway(c)
	if !ok {
		return
	}
	var req ImportTagsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Devices) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "send devices, each with its device_id and its fields"})
		return
	}
	user, _ := middleware.GetUsername(c)
	created, skipped, refused, err := h.createTags(c.Request.Context(), gw, req.Devices, user, changeSource(c))
	if err != nil {
		tagError(c, err)
		return
	}
	if created > 0 && h.mqttClient != nil {
		if err := h.mqttClient.Publish(fmt.Sprintf("sys/command/reload/%d", gw), "reload"); err != nil {
			log.Printf("[LORAWAN] tags saved, but gateway %d was not told to reload: %v", gw, err)
		}
	}
	message := fmt.Sprintf("%d tag(s) created, %d already existed", created, skipped)
	if len(refused) > 0 {
		message += fmt.Sprintf(", %d refused: %s", len(refused), strings.Join(refused, "; "))
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped, "errors": refused, "message": message})
}

func (h *LoRaWANHandler) createTags(ctx context.Context, gw int, devices []ImportDevice, user, source string) (created, skipped int, refused []string, err error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tagstore.As(ctx, tx, user, source); err != nil {
		return 0, 0, nil, err
	}
	refused = []string{}
	for _, d := range devices {
		for _, f := range d.Fields {
			t := models.NewTag(gw, d.DeviceID+"/"+f.Name, truncateAlias(f.Alias), f.DataType)
			t.Historize, t.WriteAccess = f.Historize, models.WriteAccessNone
			if t.Alias == "" {
				t.Alias = truncateAlias(d.DeviceID + " " + f.Name)
			}
			if t.DataType == "" {
				t.DataType = lorawan.Suggest(f.Name, nil)
			}
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tags WHERE gateway_id = $1 AND code = $2)`, gw, t.Code).Scan(&exists); err != nil {
				return 0, 0, nil, err
			}
			if exists {
				skipped++
				continue
			}
			err := tagaddr.CheckTag(ctx, tx, &t)
			if err == nil {
				err = tagstore.Insert(ctx, tx, &t)
			}
			var invalid tagstore.InvalidError
			switch {
			case errors.As(err, &invalid):
				refused = append(refused, fmt.Sprintf("%s: %v", t.Code, invalid))
			case err != nil:
				return 0, 0, nil, err
			default:
				created++
			}
		}
	}
	return created, skipped, refused, tx.Commit()
}

// Downlink gives the driver a message for a device. The network server sends
// it when it can: most devices listen only after they have spoken.
// POST /api/gateways/:id/lorawan/downlink.
func (h *LoRaWANHandler) Downlink(c *gin.Context) {
	gw, ok := h.gateway(c)
	if !ok {
		return
	}
	var d lorawan.Downlink
	if err := c.ShouldBindJSON(&d); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if d.Port == 0 {
		d.Port = 1
	}
	payload, err := d.Payload()
	if err == nil && d.Device == "" {
		err = errors.New("device_id is missing")
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if d.EUI == "" {
		err = h.db.QueryRowContext(c.Request.Context(), `SELECT dev_eui FROM lorawan_devices WHERE gateway_id = $1 AND device_id = $2`,
			gw, d.Device).Scan(&d.EUI)
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("the gateway has not heard a device %q yet: give its dev_eui", d.Device)})
			return
		}
		if err != nil {
			log.Printf("[LORAWAN] reading device %q of gateway %d: %v", d.Device, gw, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the device"})
			return
		}
	}
	if h.mqttClient == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}
	message, err := json.Marshal(d)
	if err == nil {
		err = h.mqttClient.Publish(lorawan.DownlinkTopic(gw), message)
	}
	if err != nil {
		log.Printf("[LORAWAN] downlink for gateway %d: %v", gw, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to reach the driver"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message":   fmt.Sprintf("Downlink for %s on port %d handed to the driver", d.Device, d.Port),
		"device_id": d.Device,
		"f_port":    d.Port,
		"confirmed": d.Confirmed,
		"bytes":     len(payload),
	})
}

// truncateAlias fits a name into tags.alias (VARCHAR(100)) without cutting a
// character in two.
func truncateAlias(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 100 {
		r = r[:100]
	}
	return string(r)
}
