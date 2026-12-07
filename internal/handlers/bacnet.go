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

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/dnp3"
	"github.com/ralph/industrial-edge-middleware/internal/enip"
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus"
)

// validateDriverConfig checks a connection_config a driver would refuse, so
// the mistake is reported when the gateway is saved rather than in a driver
// log nobody reads.
func validateDriverConfig(driverType string, cfg models.ConnectionConfig) error {
	if strings.EqualFold(driverType, "BACNET_IP") {
		if _, err := bacnet.ParseGatewayConfig(map[string]interface{}(cfg)); err != nil {
			return fmt.Errorf("BACnet connection_config: %w", err)
		}
	}
	if strings.EqualFold(driverType, "KNX_IP") {
		if _, err := knx.ParseGatewayConfig(map[string]interface{}(cfg)); err != nil {
			return fmt.Errorf("KNX connection_config: %w", err)
		}
	}
	if strings.EqualFold(driverType, "MBUS") {
		if _, err := mbus.ParseGatewayConfig(map[string]interface{}(cfg)); err != nil {
			return fmt.Errorf("M-Bus connection_config: %w", err)
		}
	}
	if strings.EqualFold(driverType, "SNMP") {
		if _, err := snmp.ParseGatewayConfig(map[string]interface{}(cfg)); err != nil {
			return fmt.Errorf("SNMP connection_config: %w", err)
		}
	}
	if strings.EqualFold(driverType, "ETHERNET_IP") {
		if _, err := enip.ParseGatewayConfig(map[string]interface{}(cfg)); err != nil {
			return fmt.Errorf("EtherNet/IP connection_config: %w", err)
		}
	}
	if strings.EqualFold(driverType, "WMBUS") {
		if _, err := wmbus.ParseGatewayConfig(map[string]interface{}(cfg)); err != nil {
			return fmt.Errorf("wireless M-Bus connection_config: %w", err)
		}
	}
	if strings.EqualFold(driverType, "IEC_104") {
		if _, err := iec104.ParseGatewayConfig(map[string]interface{}(cfg)); err != nil {
			return fmt.Errorf("IEC 104 connection_config: %w", err)
		}
	}
	if strings.EqualFold(driverType, "DNP3") {
		if _, err := dnp3.ParseGatewayConfig(map[string]interface{}(cfg)); err != nil {
			return fmt.Errorf("DNP3 connection_config: %w", err)
		}
	}
	return nil
}

// BACnetHandler serves the BACnet network catalog of a gateway:
//
//	POST /api/gateways/:id/bacnet/discover                     scan the network
//	GET  /api/gateways/:id/bacnet/devices                      devices found, scan status
//	GET  /api/gateways/:id/bacnet/devices/:device/objects      a device's points
//	POST /api/gateways/:id/bacnet/import                       tags from points
//
// The scan runs in driver-bacnet, on the network it reads; the catalog is
// what it wrote to bacnet_devices and bacnet_objects.
type BACnetHandler struct {
	db   *sql.DB
	mqtt MQTTClient
}

// NewBACnetHandler builds the handler.
func NewBACnetHandler(db *sql.DB, mqtt MQTTClient) *BACnetHandler {
	return &BACnetHandler{db: db, mqtt: mqtt}
}

// bacnetGateway answers with an error and returns false unless :id is a
// BACnet gateway the caller may see.
func (h *BACnetHandler) bacnetGateway(c *gin.Context) (int, bool) {
	return gatewayOfDriver(c, h.db, "BACNET_IP", "BACnet")
}

// gatewayOfDriver answers with an error and returns false unless :id is a
// gateway of driverType the caller may see.
func gatewayOfDriver(c *gin.Context, db *sql.DB, driverType, label string) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid gateway id"})
		return 0, false
	}
	var org int
	var got string
	err = db.QueryRowContext(c.Request.Context(), `
		SELECT s.org_id, g.driver_type FROM gateways g
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE g.id = $1`, id).Scan(&org, &got)
	if filter := middleware.GetOrgFilterForQuery(c); err != nil || (filter != nil && *filter != org) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return 0, false
	}
	if got != driverType {
		c.JSON(http.StatusBadRequest, gin.H{"error": "not a " + label + " gateway (driver_type " + got + ")"})
		return 0, false
	}
	return id, true
}

// BACnetDiscoverRequest narrows a scan.
type BACnetDiscoverRequest struct {
	// Low and High limit the device instances asked (both or neither).
	Low  *int64 `json:"low"`
	High *int64 `json:"high"`
	// Targets are addresses asked directly, besides the broadcast: devices
	// in other subnets ("10.2.0.5", "10.2.0.6:47808").
	Targets []string `json:"targets"`
	// WaitS is how long to collect answers, 1–120 s.
	WaitS int `json:"wait_s"`
}

// Discover asks the gateway's driver to scan its network.
// POST /api/gateways/:id/bacnet/discover.
func (h *BACnetHandler) Discover(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	var req BACnetDiscoverRequest
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if (req.Low == nil) != (req.High == nil) ||
		req.Low != nil && (*req.Low < 0 || *req.High < *req.Low || *req.High >= bacnet.MaxInstance) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "low and high must both be given, 0 <= low <= high < 4194303"})
		return
	}
	for _, t := range req.Targets {
		if _, err := bacnet.ParseAddress(t); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if req.WaitS < 0 || req.WaitS > 120 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "wait_s must be 1-120"})
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(), `
		INSERT INTO bacnet_discovery (gateway_id, status, started_at, finished_at, devices, objects, error)
		VALUES ($1, 'requested', now(), NULL, 0, 0, NULL)
		ON CONFLICT (gateway_id) DO UPDATE SET status = 'requested', started_at = now(),
			finished_at = NULL, error = NULL`, id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record the scan"})
		return
	}
	payload, _ := json.Marshal(req)
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT is not connected"})
		return
	}
	if err := h.mqtt.PublishWithQoS(fmt.Sprintf("sys/bacnet/discover/%d", id), string(payload), 1, false); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the scan could not be sent to the driver: " + err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "requested",
		"message": "the driver is scanning the network; GET .../bacnet/devices shows the progress"})
}

// BACnetDiscovery is how the last scan went.
type BACnetDiscovery struct {
	Status     string     `json:"status"` // requested, running, done, error
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Devices    int        `json:"devices"`
	Objects    int        `json:"objects"`
	Error      string     `json:"error,omitempty"`
}

// BACnetDevice is a device in the catalog.
type BACnetDevice struct {
	Instance    int64     `json:"device_instance"`
	Address     string    `json:"address"`
	Name        string    `json:"name"`
	VendorName  string    `json:"vendor_name"`
	ModelName   string    `json:"model_name"`
	ObjectCount int       `json:"object_count"`
	Imported    int       `json:"imported"`
	Error       string    `json:"error,omitempty"`
	LastSeen    time.Time `json:"last_seen"`
}

// Devices lists the devices found and the state of the scan.
// GET /api/gateways/:id/bacnet/devices.
func (h *BACnetHandler) Devices(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var disc *BACnetDiscovery
	var d BACnetDiscovery
	var errText sql.NullString
	err := h.db.QueryRowContext(ctx, `SELECT status, started_at, finished_at, devices, objects, error
		FROM bacnet_discovery WHERE gateway_id = $1`, id).Scan(&d.Status, &d.StartedAt, &d.FinishedAt, &d.Devices, &d.Objects, &errText)
	if err == nil {
		d.Error = errText.String
		disc = &d
	}
	imported := h.importedPerDevice(ctx, id)
	rows, err := h.db.QueryContext(ctx, `
		SELECT device_instance, address, name, vendor_name, model_name, object_count, COALESCE(error, ''), last_seen
		FROM bacnet_devices WHERE gateway_id = $1 ORDER BY device_instance`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the catalog"})
		return
	}
	defer func() { _ = rows.Close() }()
	devices := []BACnetDevice{}
	for rows.Next() {
		var dev BACnetDevice
		if err := rows.Scan(&dev.Instance, &dev.Address, &dev.Name, &dev.VendorName, &dev.ModelName,
			&dev.ObjectCount, &dev.Error, &dev.LastSeen); err != nil {
			continue
		}
		dev.Imported = imported[uint32(dev.Instance)]
		devices = append(devices, dev)
	}
	c.JSON(http.StatusOK, gin.H{"discovery": disc, "devices": devices})
}

// BACnetObject is a point in the catalog, with the tag it would become.
type BACnetObject struct {
	ObjectType  int    `json:"object_type"`
	TypeName    string `json:"type_name"`
	Type        string `json:"type"` // AI, BV, MSV...
	Instance    int64  `json:"object_instance"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Units       string `json:"units,omitempty"`
	UnitSymbol  string `json:"unit_symbol,omitempty"`
	DataType    string `json:"data_type"`
	Code        string `json:"code"`
	Imported    bool   `json:"imported"`
	// StateTexts name the point's values, as the device has them.
	StateTexts models.ValueLabels `json:"state_texts,omitempty"`
}

// Objects lists a device's points; ?q= filters by name, description or code.
// GET /api/gateways/:id/bacnet/devices/:device/objects.
func (h *BACnetHandler) Objects(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	dev, err := strconv.ParseUint(c.Param("device"), 10, 32)
	if err != nil || dev >= bacnet.MaxInstance {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device instance"})
		return
	}
	objs, err := h.catalog(c.Request.Context(), id, uint32(dev))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the catalog"})
		return
	}
	if q := strings.ToLower(strings.TrimSpace(c.Query("q"))); q != "" {
		filtered := objs[:0]
		for i := range objs {
			if strings.Contains(strings.ToLower(objs[i].Name+" "+objs[i].Description+" "+objs[i].Code), q) {
				filtered = append(filtered, objs[i])
			}
		}
		objs = filtered
	}
	c.JSON(http.StatusOK, objs)
}

func (h *BACnetHandler) catalog(ctx context.Context, gw int, dev uint32) ([]BACnetObject, error) {
	existing := h.existingPoints(ctx, gw)
	rows, err := h.db.QueryContext(ctx, `
		SELECT object_type, object_instance, name, description, units, state_texts
		FROM bacnet_objects WHERE gateway_id = $1 AND device_instance = $2
		ORDER BY object_type, object_instance`, gw, int64(dev))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []BACnetObject{}
	for rows.Next() {
		var o BACnetObject
		var units sql.NullInt64
		if err := rows.Scan(&o.ObjectType, &o.Instance, &o.Name, &o.Description, &units, &o.StateTexts); err != nil {
			return nil, err
		}
		t := uint16(o.ObjectType)
		ref := bacnet.PointRef{Device: dev, Object: bacnet.ObjectID{Type: t, Instance: uint32(o.Instance)}, Property: bacnet.PropPresentValue}
		o.TypeName, o.Type = bacnet.ObjectTypeName(t), bacnet.ObjectTypeAbbrev(t)
		o.DataType, o.Code = bacnet.DataTypeFor(t), ref.Code()
		if units.Valid {
			o.Units, o.UnitSymbol = bacnet.UnitName(uint32(units.Int64)), bacnet.UnitSymbol(uint32(units.Int64))
		}
		o.Imported = existing[o.Code]
		out = append(out, o)
	}
	return out, rows.Err()
}

// existingPoints are the gateway's tag codes, written the canonical way, so
// "1001/analog-input:1" and "1001/AI:1" are the same point.
func (h *BACnetHandler) existingPoints(ctx context.Context, gw int) map[string]bool {
	out := map[string]bool{}
	var def int64 = -1
	var raw []byte
	if h.db.QueryRowContext(ctx, `SELECT connection_config FROM gateways WHERE id = $1`, gw).Scan(&raw) == nil {
		var m map[string]interface{}
		if json.Unmarshal(raw, &m) == nil {
			if cfg, err := bacnet.ParseGatewayConfig(m); err == nil && cfg.DefaultDevice != bacnet.NoDevice {
				def = int64(cfg.DefaultDevice)
			}
		}
	}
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
		ref, err := bacnet.ParsePointRef(code)
		if err != nil {
			out[code] = true
			continue
		}
		if ref.Device == bacnet.NoDevice && def >= 0 {
			ref.Device = uint32(def)
		}
		out[ref.Code()] = true
	}
	return out
}

func (h *BACnetHandler) importedPerDevice(ctx context.Context, gw int) map[uint32]int {
	out := map[uint32]int{}
	for code := range h.existingPoints(ctx, gw) {
		if ref, err := bacnet.ParsePointRef(code); err == nil && ref.Device != bacnet.NoDevice {
			out[ref.Device]++
		}
	}
	return out
}

// BACnetImportRequest picks the points to make tags of: every point of the
// listed devices, and/or single points.
type BACnetImportRequest struct {
	Devices []uint32            `json:"devices"`
	Points  []BACnetImportPoint `json:"points"`
	// Historize: store the values (default true).
	Historize *bool `json:"historize"`
}

// BACnetImportPoint is one point; Alias overrides the object name.
type BACnetImportPoint struct {
	Device   uint32 `json:"device"`
	Type     string `json:"type"` // "AI", "analog-input" or the number
	Instance uint32 `json:"instance"`
	Alias    string `json:"alias"`
}

// Import creates a tag for each point asked that has none yet, named after
// the object, typed by its kind, with its unit.
// POST /api/gateways/:id/bacnet/import.
func (h *BACnetHandler) Import(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	var req BACnetImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Devices) == 0 && len(req.Points) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name devices or points to import"})
		return
	}
	ctx := c.Request.Context()
	wanted, status, err := h.wantedPoints(ctx, id, &req)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	created, skipped, err := h.createTags(ctx, id, wanted, req.Historize == nil || *req.Historize)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "created": created})
		return
	}
	if created > 0 && h.mqtt != nil {
		_ = h.mqtt.Publish(fmt.Sprintf("sys/command/reload/%d", id), "reload")
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped,
		"message": fmt.Sprintf("%d tag(s) created, %d already existed", created, skipped)})
}

// wantedPoint is a point to import and the name asked for it.
type wantedPoint struct {
	obj   BACnetObject
	alias string
}

// wantedPoints resolves an import request against the catalog: every point
// of the devices named, then the single points (imported by their kind when
// not scanned).
func (h *BACnetHandler) wantedPoints(ctx context.Context, gw int, req *BACnetImportRequest) ([]wantedPoint, int, error) {
	var wanted []wantedPoint
	catalogs := map[uint32]map[string]BACnetObject{}
	load := func(dev uint32) (map[string]BACnetObject, error) {
		if m, ok := catalogs[dev]; ok {
			return m, nil
		}
		objs, err := h.catalog(ctx, gw, dev)
		if err != nil {
			return nil, err
		}
		m := make(map[string]BACnetObject, len(objs))
		for i := range objs {
			m[objs[i].Code] = objs[i]
		}
		catalogs[dev] = m
		if containsDevice(req.Devices, dev) {
			for i := range objs {
				wanted = append(wanted, wantedPoint{obj: objs[i]})
			}
		}
		return m, nil
	}
	for _, dev := range req.Devices {
		if _, err := load(dev); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("failed to read the catalog")
		}
	}
	for _, p := range req.Points {
		t, err := bacnet.ParseObjectType(p.Type)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		ref := bacnet.PointRef{Device: p.Device, Object: bacnet.ObjectID{Type: t, Instance: p.Instance}, Property: bacnet.PropPresentValue}
		m, err := load(p.Device)
		if err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("failed to read the catalog")
		}
		o, ok := m[ref.Code()]
		if !ok {
			o = BACnetObject{ObjectType: int(t), Instance: int64(p.Instance), Code: ref.Code(), DataType: bacnet.DataTypeFor(t)}
		}
		wanted = append(wanted, wantedPoint{obj: o, alias: p.Alias})
	}
	return wanted, http.StatusOK, nil
}

// createTags inserts a tag per point that is not one yet.
func (h *BACnetHandler) createTags(ctx context.Context, gw int, wanted []wantedPoint, historize bool) (created, skipped int, err error) {
	existing := h.existingPoints(ctx, gw)
	var order float64
	_ = h.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM tags WHERE gateway_id = $1`, gw).Scan(&order)
	for i := range wanted {
		w := &wanted[i]
		if existing[w.obj.Code] {
			skipped++
			continue
		}
		alias := strings.TrimSpace(w.alias)
		if alias == "" {
			alias = w.obj.Name
		}
		if alias == "" {
			alias = w.obj.Code
		}
		order++
		if _, err = h.db.ExecContext(ctx, `
			INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order, eu_unit, value_labels)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			gw, w.obj.Code, truncateAlias(alias), w.obj.DataType, historize, order, w.obj.UnitSymbol, w.obj.StateTexts); err != nil {
			log.Printf("[BACNET] import %s: %v", w.obj.Code, err)
			return created, skipped, fmt.Errorf("failed to create tag %s", w.obj.Code)
		}
		existing[w.obj.Code] = true
		created++
	}
	return created, skipped, nil
}

func containsDevice(list []uint32, d uint32) bool {
	for _, x := range list {
		if x == d {
			return true
		}
	}
	return false
}

// forwardBACnetAck sends an operator's acknowledgement of a BACnet device's
// alarm on to the device (driver-bacnet answers sys/bacnet/ack/{gateway}
// with an AcknowledgeAlarm): the building's own operator station then shows
// it acknowledged too. Other alarms are left alone.
func forwardBACnetAck(ctx context.Context, db *sql.DB, mqtt MQTTClient, eventID int, user string) {
	if mqtt == nil {
		return
	}
	var gw int
	err := db.QueryRowContext(ctx, `
		SELECT gateway_id FROM bacnet_alarms
		WHERE alarm_event_id = $1 AND ack_required AND NOT acked_in_device`, eventID).Scan(&gw)
	if err != nil {
		return
	}
	payload, _ := json.Marshal(map[string]interface{}{"alarm_event_id": eventID, "user": user})
	if err := mqtt.PublishWithQoS(fmt.Sprintf("sys/bacnet/ack/%d", gw), string(payload), 1, false); err != nil {
		log.Printf("[BACNET] forwarding the acknowledgement of alarm %d: %v", eventID, err)
	}
}

// BACnetAlarm is a BACnet device's alarm as OpenEdge keeps it, with where
// its acknowledgement stands in the device.
type BACnetAlarm struct {
	AlarmEventID   int        `json:"alarm_event_id"`
	TagID          int        `json:"tag_id"`
	Code           string     `json:"code"`
	Device         int64      `json:"device_instance"`
	EventState     string     `json:"event_state"`
	Status         string     `json:"status"`
	Severity       string     `json:"severity"`
	Message        string     `json:"message"`
	TriggerTime    time.Time  `json:"trigger_time"`
	ClearTime      *time.Time `json:"clear_time"`
	AckUser        *string    `json:"ack_user"`
	AckRequired    bool       `json:"ack_required"`
	AckedInDevice  bool       `json:"acked_in_device"`
	DeviceAckAt    *time.Time `json:"device_ack_at"`
	DeviceAckError *string    `json:"device_ack_error"`
}

// Alarms lists the gateway's BACnet alarms, open ones first; ?all=1 includes
// the cleared ones of the last 7 days.
// GET /api/gateways/:id/bacnet/alarms.
func (h *BACnetHandler) Alarms(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	cond := "AND e.clear_time IS NULL"
	if c.Query("all") == "1" {
		cond = "AND (e.clear_time IS NULL OR e.trigger_time > now() - interval '7 days')"
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT b.alarm_event_id, e.tag_id, t.code, b.device_instance, b.event_state, e.status, e.severity,
		       COALESCE(e.message, ''), e.trigger_time, e.clear_time, e.bg_ack_user,
		       b.ack_required, b.acked_in_device, b.device_ack_at, b.device_ack_error
		FROM bacnet_alarms b
		JOIN alarm_events e ON e.id = b.alarm_event_id
		JOIN tags t ON t.id = e.tag_id
		WHERE b.gateway_id = $1 `+cond+`
		ORDER BY (e.clear_time IS NULL) DESC, e.trigger_time DESC
		LIMIT 1000`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the alarms"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []BACnetAlarm{}
	for rows.Next() {
		var a BACnetAlarm
		var state int64
		if err := rows.Scan(&a.AlarmEventID, &a.TagID, &a.Code, &a.Device, &state, &a.Status, &a.Severity, &a.Message,
			&a.TriggerTime, &a.ClearTime, &a.AckUser, &a.AckRequired, &a.AckedInDevice, &a.DeviceAckAt, &a.DeviceAckError); err != nil {
			continue
		}
		a.EventState = bacnet.EventStateName(uint32(state))
		out = append(out, a)
	}
	c.JSON(http.StatusOK, out)
}

// BACnetTrendLog is a device's trend log: what it records, the tag it
// fills after an outage, and the last recovery.
type BACnetTrendLog struct {
	Device        int64      `json:"device"`
	Instance      int64      `json:"instance"`
	Name          string     `json:"name"`
	Logged        string     `json:"logged"`
	TagID         *int64     `json:"tag_id"`
	TagAlias      *string    `json:"tag_alias"`
	LogIntervalS  *float64   `json:"log_interval_s"`
	ReadAt        *time.Time `json:"read_at"`
	RecoveredAt   *time.Time `json:"recovered_at"`
	RecoveredFrom *time.Time `json:"recovered_from"`
	RecoveredTo   *time.Time `json:"recovered_to"`
	Recovered     int        `json:"recovered"`
	Error         *string    `json:"error,omitempty"`
}

// TrendLogs lists the gateway's trend logs as the driver last found them.
// GET /api/gateways/:id/bacnet/trendlogs.
func (h *BACnetHandler) TrendLogs(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT l.device_instance, l.object_instance, l.name, l.logged, l.tag_id, t.alias, l.log_interval_s,
			l.read_at, l.recovered_at, l.recovered_from, l.recovered_to, l.recovered, l.error
		FROM bacnet_trendlogs l LEFT JOIN tags t ON t.id = l.tag_id
		WHERE l.gateway_id = $1 ORDER BY l.device_instance, l.object_instance`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the trend logs"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []BACnetTrendLog{}
	for rows.Next() {
		var l BACnetTrendLog
		if err := rows.Scan(&l.Device, &l.Instance, &l.Name, &l.Logged, &l.TagID, &l.TagAlias, &l.LogIntervalS,
			&l.ReadAt, &l.RecoveredAt, &l.RecoveredFrom, &l.RecoveredTo, &l.Recovered, &l.Error); err != nil {
			continue
		}
		out = append(out, l)
	}
	c.JSON(http.StatusOK, out)
}

// BACnetSchedule is a device's schedule or calendar as last read.
type BACnetSchedule struct {
	Kind        string              `json:"kind"`
	Instance    int64               `json:"instance"`
	Name        string              `json:"name"`
	Doc         *bacnet.ScheduleDoc `json:"doc"`
	ReadAt      *time.Time          `json:"read_at"`
	Error       *string             `json:"error,omitempty"`
	WriteStatus *string             `json:"write_status,omitempty"`
	WriteError  *string             `json:"write_error,omitempty"`
	WrittenAt   *time.Time          `json:"written_at,omitempty"`
	WrittenBy   *string             `json:"written_by,omitempty"`
}

func (h *BACnetHandler) deviceParam(c *gin.Context) (uint32, bool) {
	dev, err := strconv.ParseUint(c.Param("device"), 10, 32)
	if err != nil || dev >= bacnet.MaxInstance {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device instance"})
		return 0, false
	}
	return uint32(dev), true
}

// Schedules lists a device's schedules and calendars, as last read.
// GET /api/gateways/:id/bacnet/devices/:device/schedules.
func (h *BACnetHandler) Schedules(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	dev, ok := h.deviceParam(c)
	if !ok {
		return
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT object_type, object_instance, name, doc, read_at, error, write_status, write_error, written_at, written_by
		FROM bacnet_schedules WHERE gateway_id = $1 AND device_instance = $2
		ORDER BY object_type DESC, object_instance`, id, int64(dev))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the schedules"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []BACnetSchedule{}
	for rows.Next() {
		var s BACnetSchedule
		var typ int
		var raw []byte
		if err := rows.Scan(&typ, &s.Instance, &s.Name, &raw, &s.ReadAt, &s.Error, &s.WriteStatus, &s.WriteError, &s.WrittenAt, &s.WrittenBy); err != nil {
			continue
		}
		s.Kind = "schedule"
		if typ == bacnet.ObjectCalendar {
			s.Kind = "calendar"
		}
		if len(raw) > 0 {
			var doc bacnet.ScheduleDoc
			if json.Unmarshal(raw, &doc) == nil {
				s.Doc = &doc
			}
		}
		out = append(out, s)
	}
	c.JSON(http.StatusOK, out)
}

// RefreshSchedules asks the driver to read a device's schedules and
// calendars again.
// POST /api/gateways/:id/bacnet/devices/:device/schedules/refresh.
func (h *BACnetHandler) RefreshSchedules(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	dev, ok := h.deviceParam(c)
	if !ok {
		return
	}
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT is not connected"})
		return
	}
	payload, _ := json.Marshal(map[string]interface{}{"op": "refresh", "device": dev})
	if err := h.mqtt.PublishWithQoS(fmt.Sprintf("sys/bacnet/schedule/%d", id), string(payload), 1, false); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "requested"})
}

// WriteSchedule asks the driver to change a schedule (weekly and
// exceptions) or a calendar (dates). Changing what a building does at what
// time is a command: the write permission, a gateway with writes_enabled,
// and an audit entry, as for any write.
// PUT /api/gateways/:id/bacnet/devices/:device/schedules/:kind/:instance.
func (h *BACnetHandler) WriteSchedule(c *gin.Context) {
	id, ok := h.bacnetGateway(c)
	if !ok {
		return
	}
	dev, ok := h.deviceParam(c)
	if !ok {
		return
	}
	kind := c.Param("kind")
	if kind != "schedule" && kind != "calendar" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind must be schedule or calendar"})
		return
	}
	inst, err := strconv.ParseUint(c.Param("instance"), 10, 32)
	if err != nil || inst >= bacnet.MaxInstance {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid instance"})
		return
	}
	var raw []byte
	if qerr := h.db.QueryRowContext(c.Request.Context(), `SELECT connection_config FROM gateways WHERE id = $1`, id).Scan(&raw); qerr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the gateway"})
		return
	}
	var m map[string]interface{}
	_ = json.Unmarshal(raw, &m)
	if cfg, cerr := bacnet.ParseGatewayConfig(m); cerr != nil || !cfg.WritesEnabled {
		c.JSON(http.StatusConflict, gin.H{"error": "commands are off for this gateway (writes_enabled)"})
		return
	}
	var doc bacnet.ScheduleDoc
	if berr := c.ShouldBindJSON(&doc); berr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": berr.Error()})
		return
	}
	// Checked here so a mistake is answered now; the driver converts the
	// values to the type the device has.
	if kind == "calendar" {
		if _, derr := bacnet.DatesOf(&doc); derr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": derr.Error()})
			return
		}
	} else {
		vt := doc.ValueType
		if vt == "" {
			vt = "real"
		}
		if _, _, serr := bacnet.ScheduleOf(&doc, vt); serr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": serr.Error()})
			return
		}
	}
	user, _ := middleware.GetUsername(c)
	payload, _ := json.Marshal(map[string]interface{}{"op": "write", "device": dev, "kind": kind, "instance": inst, "doc": doc, "user": user})
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT is not connected"})
		return
	}
	err = h.mqtt.PublishWithQoS(fmt.Sprintf("sys/bacnet/schedule/%d", id), string(payload), 1, false)
	audit.Log(c, h.db, audit.Entry{Action: "bacnet.schedule.write", Success: err == nil,
		Details: map[string]interface{}{"gateway_id": id, "device": dev, "kind": kind, "instance": inst}})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "requested",
		"message": "the driver writes it and reads it back; GET .../schedules shows the result"})
}
