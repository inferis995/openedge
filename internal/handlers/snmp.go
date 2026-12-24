package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/snmp"
)

// SNMPHandler serves an SNMP gateway's agent:
//
//	POST /api/gateways/:id/snmp/discover  walk the agent (presets and/or OIDs)
//	GET  /api/gateways/:id/snmp/objects   what the walk found, named, with the tag each would make
//	POST /api/gateways/:id/snmp/import    tags from objects or presets
//	GET  /api/gateways/:id/snmp/traps     the traps and informs received
//
// The walk runs in driver-snmp; this is what it wrote to snmp_objects,
// snmp_discovery and snmp_traps.
type SNMPHandler struct {
	db   *sql.DB
	mqtt MQTTClient
}

// NewSNMPHandler builds the handler.
func NewSNMPHandler(db *sql.DB, mqtt MQTTClient) *SNMPHandler {
	return &SNMPHandler{db: db, mqtt: mqtt}
}

func (h *SNMPHandler) snmpGateway(c *gin.Context) (int, bool) {
	return gatewayOfDriver(c, h.db, "SNMP", "SNMP")
}

// SNMPDiscoverRequest says what to walk: presets (system, interfaces, ups,
// entity_sensor; all four when neither is given) and OIDs.
type SNMPDiscoverRequest struct {
	Presets []string `json:"presets"`
	Roots   []string `json:"roots"`
}

// Discover asks the driver to walk its agent.
// POST /api/gateways/:id/snmp/discover.
func (h *SNMPHandler) Discover(c *gin.Context) {
	gw, ok := h.snmpGateway(c)
	if !ok {
		return
	}
	var req SNMPDiscoverRequest
	_ = c.ShouldBindJSON(&req)
	for _, p := range req.Presets {
		if _, ok := snmp.PresetByKey(p); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("preset %q: system, interfaces, ups or entity_sensor", p)})
			return
		}
	}
	if len(req.Roots) > 20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "at most 20 OIDs to walk"})
		return
	}
	for i, r := range req.Roots {
		oid, err := snmp.NormalizeOID(r)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		req.Roots[i] = oid
	}
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}
	payload, _ := json.Marshal(req)
	if err := h.mqtt.Publish(fmt.Sprintf("sys/snmp/discover/%d", gw), string(payload)); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to reach the driver"})
		return
	}
	_, _ = h.db.ExecContext(c.Request.Context(), `
		INSERT INTO snmp_discovery (gateway_id, status, started_at) VALUES ($1, 'requested', now())
		ON CONFLICT (gateway_id) DO UPDATE SET status = 'requested', started_at = now(), finished_at = NULL, error = NULL`, gw)
	c.JSON(http.StatusAccepted, gin.H{"status": "requested"})
}

// SNMPObject is an object instance the walk found, with the tag it makes.
type SNMPObject struct {
	OID      string     `json:"oid"`
	Name     string     `json:"name"` // "upsOutputVoltage.1", or "" when unknown
	Preset   string     `json:"preset"`
	Type     string     `json:"type"`
	Value    string     `json:"value"`
	WalkedAt *time.Time `json:"walked_at"`
	Code     string     `json:"code"` // the tag code: the OID, with the MIB's factor
	Alias    string     `json:"alias"`
	DataType string     `json:"data_type"`
	Unit     string     `json:"unit"`
	Suggest  bool       `json:"suggested"` // part of its preset's import
	Imported bool       `json:"imported"`
}

// Objects lists what the walk found and its status.
// GET /api/gateways/:id/snmp/objects[?preset=ups].
func (h *SNMPHandler) Objects(c *gin.Context) {
	gw, ok := h.snmpGateway(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var disc struct {
		Status      string     `json:"status"`
		StartedAt   *time.Time `json:"started_at"`
		FinishedAt  *time.Time `json:"finished_at"`
		Objects     int        `json:"objects"`
		Error       *string    `json:"error,omitempty"`
		SysDescr    *string    `json:"sys_descr"`
		SysName     *string    `json:"sys_name"`
		SysObjectID *string    `json:"sys_object_id"`
	}
	var discovery interface{}
	if err := h.db.QueryRowContext(ctx, `SELECT status, started_at, finished_at, objects, error, sys_descr, sys_name, sys_object_id
		FROM snmp_discovery WHERE gateway_id = $1`, gw).
		Scan(&disc.Status, &disc.StartedAt, &disc.FinishedAt, &disc.Objects, &disc.Error, &disc.SysDescr, &disc.SysName, &disc.SysObjectID); err == nil {
		discovery = disc
	}
	objs, err := h.objects(ctx, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the objects"})
		return
	}
	if p := c.Query("preset"); p != "" {
		kept := objs[:0]
		for i := range objs {
			if objs[i].Preset == p {
				kept = append(kept, objs[i])
			}
		}
		objs = kept
	}
	c.JSON(http.StatusOK, gin.H{"discovery": discovery, "objects": objs})
}

func (h *SNMPHandler) objects(ctx context.Context, gw int) ([]SNMPObject, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT oid, preset, type, value, walked_at FROM snmp_objects WHERE gateway_id = $1`, gw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SNMPObject
	for rows.Next() {
		var o SNMPObject
		if err := rows.Scan(&o.OID, &o.Preset, &o.Type, &o.Value, &o.WalkedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	imported := map[string]bool{}
	if trows, terr := h.db.QueryContext(ctx, `SELECT code FROM tags WHERE gateway_id = $1`, gw); terr == nil {
		for trows.Next() {
			var code string
			if trows.Scan(&code) == nil {
				if ref, perr := snmp.ParsePointRef(code); perr == nil && ref.OID != "" {
					imported[strings.TrimPrefix(ref.OID, ".")] = true
				}
			}
		}
		_ = trows.Close()
	}
	describeSNMPObjects(out)
	for i := range out {
		out[i].Imported = imported[out[i].OID]
	}
	sort.Slice(out, func(i, j int) bool { return oidLess(out[i].OID, out[j].OID) })
	if out == nil {
		out = []SNMPObject{}
	}
	return out, nil
}

// oidLess orders OIDs number by number (1.10 after 1.9).
func oidLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x < y
		}
	}
	return len(pa) < len(pb)
}

// describeSNMPObjects names the objects and works out the tag each makes:
// a known object's unit, factor and type; an interface's counters named
// after its ifDescr; a sensor of ENTITY-SENSOR-MIB with the factor and unit
// of its own scale, precision and type, named after its entPhysicalName.
func describeSNMPObjects(objs []SNMPObject) {
	byOID := map[string]string{}
	for i := range objs {
		byOID["."+objs[i].OID] = objs[i].Value
	}
	atoi := func(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }
	for i := range objs {
		o := &objs[i]
		dot := "." + o.OID
		known, suffix, isKnown := snmp.Lookup(dot)
		factor := 1.0
		if isKnown {
			o.Name = snmp.NameOf(dot)
			o.Unit, o.DataType, o.Suggest = known.Unit, known.DataType, known.Import
			factor = known.Factor
			o.Alias = o.Name
			if suffix == "" {
				o.Alias = known.Name // a scalar: "upsBatteryVoltage", not ".0"
			}
			switch {
			case strings.HasPrefix(dot, ".1.3.6.1.2.1.2.2.1.") && suffix != "":
				if d := byOID[".1.3.6.1.2.1.2.2.1.2."+suffix]; d != "" {
					o.Alias = d + " " + known.Name
				}
			case strings.HasPrefix(dot, ".1.3.6.1.2.1.99.1.1.1.4.") && suffix != "":
				typ := atoi(byOID[".1.3.6.1.2.1.99.1.1.1.1."+suffix])
				factor = snmp.SensorFactor(atoi(byOID[".1.3.6.1.2.1.99.1.1.1.2."+suffix]), atoi(byOID[".1.3.6.1.2.1.99.1.1.1.3."+suffix]))
				o.Unit, o.DataType = snmp.SensorUnit(typ)
				if n := byOID[".1.3.6.1.2.1.47.1.1.1.1.7."+suffix]; n != "" {
					o.Alias = n
				} else {
					o.Alias = "Sensor " + suffix
				}
			}
		} else {
			o.Alias = o.OID
			o.DataType = "STRING"
			switch o.Type {
			case "INTEGER", "Counter32", "Gauge32", "TimeTicks", "Counter64", "UInteger32", "Opaque":
				o.DataType = "REAL"
			case "OCTET STRING":
				if _, err := strconv.ParseFloat(strings.TrimSpace(o.Value), 64); err == nil {
					o.DataType = "REAL"
				}
			}
		}
		o.Code = snmp.PointRef{OID: dot, Factor: factor}.Code()
	}
}

// SNMPImportPoint is one object; empty fields take the walk's suggestion.
type SNMPImportPoint struct {
	OID      string   `json:"oid"`
	Name     string   `json:"name"`
	DataType string   `json:"data_type"`
	Factor   *float64 `json:"factor"`
	Unit     *string  `json:"unit"`
}

// SNMPImportRequest: objects (from the walk, or any OID), and/or whole
// presets (every useful object of theirs the walk found).
type SNMPImportRequest struct {
	Points    []SNMPImportPoint `json:"points"`
	Presets   []string          `json:"presets"`
	Historize *bool             `json:"historize"`
}

var snmpDataTypes = map[string]bool{"REAL": true, "INT": true, "DINT": true, "BOOL": true, "STRING": true}

// Import makes tags of objects.
// POST /api/gateways/:id/snmp/import.
func (h *SNMPHandler) Import(c *gin.Context) {
	gw, ok := h.snmpGateway(c)
	if !ok {
		return
	}
	var req SNMPImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Points) == 0 && len(req.Presets) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "send points or presets"})
		return
	}
	ctx := c.Request.Context()
	objs, err := h.objects(ctx, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the objects"})
		return
	}
	wanted, errs := snmpWanted(objs, &req)
	historize := req.Historize == nil || *req.Historize
	created, skipped, err := createImportedTags(ctx, h.db, gw, wanted, historize, "[SNMP]", func(code string) string {
		ref, perr := snmp.ParsePointRef(code)
		if perr != nil {
			return code
		}
		return ref.OID // the same object with another factor is the same tag
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "created": created})
		return
	}
	if created > 0 && h.mqtt != nil {
		_ = h.mqtt.Publish(fmt.Sprintf("sys/command/reload/%d", gw), "reload")
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped, "errors": errs})
}

// snmpWanted turns an import request into tags: a preset is its useful
// objects the walk found, a point the object asked (with what the walk
// knows of it, and what the point says).
func snmpWanted(objs []SNMPObject, req *SNMPImportRequest) ([]importTag, []string) {
	wanted := []importTag{}
	errs := []string{}
	for _, p := range req.Presets {
		if _, ok := snmp.PresetByKey(p); !ok {
			errs = append(errs, fmt.Sprintf("preset %q is not known", p))
			continue
		}
		n := 0
		for i := range objs {
			if o := &objs[i]; o.Preset == p && o.Suggest {
				wanted = append(wanted, importTag{code: o.Code, alias: o.Alias, dataType: o.DataType, unit: o.Unit})
				n++
			}
		}
		if n == 0 {
			errs = append(errs, fmt.Sprintf("preset %s: nothing found by a walk", p))
		}
	}
	byOID := map[string]*SNMPObject{}
	for i := range objs {
		byOID[objs[i].OID] = &objs[i]
	}
	for i := range req.Points {
		t, err := snmpPoint(&req.Points[i], byOID)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		wanted = append(wanted, t)
	}
	return wanted, errs
}

func snmpPoint(p *SNMPImportPoint, byOID map[string]*SNMPObject) (importTag, error) {
	oid, err := snmp.NormalizeOID(p.OID)
	if err != nil {
		return importTag{}, err
	}
	t := importTag{alias: strings.TrimPrefix(oid, "."), dataType: "REAL"}
	factor := 1.0
	if o := byOID[strings.TrimPrefix(oid, ".")]; o != nil {
		t = importTag{alias: o.Alias, dataType: o.DataType, unit: o.Unit}
		if ref, perr := snmp.ParsePointRef(o.Code); perr == nil {
			factor = ref.Factor
		}
	}
	if p.Factor != nil {
		if *p.Factor == 0 {
			return t, fmt.Errorf("%s: factor 0", p.OID)
		}
		factor = *p.Factor
	}
	t.code = snmp.PointRef{OID: oid, Factor: factor}.Code()
	if dt := strings.ToUpper(strings.TrimSpace(p.DataType)); dt != "" {
		if !snmpDataTypes[dt] {
			return t, fmt.Errorf("%s: data_type %q", p.OID, p.DataType)
		}
		t.dataType = dt
	}
	if n := strings.TrimSpace(p.Name); n != "" {
		t.alias = n
	}
	if p.Unit != nil {
		t.unit = strings.TrimSpace(*p.Unit)
	}
	return t, nil
}

// SNMPTrap is a trap or inform as the driver kept it.
type SNMPTrap struct {
	ID         int64           `json:"id"`
	ReceivedAt time.Time       `json:"received_at"`
	Source     string          `json:"source"`
	Version    string          `json:"version"`
	Inform     bool            `json:"inform"`
	TrapOID    string          `json:"trap_oid"`
	TrapName   string          `json:"trap_name"`
	Varbinds   json.RawMessage `json:"varbinds" swaggertype:"object"`
	AlarmKey   *string         `json:"alarm_key"`
	Action     *string         `json:"action"`
}

// Traps lists the traps received, newest first.
// GET /api/gateways/:id/snmp/traps[?limit=100].
func (h *SNMPHandler) Traps(c *gin.Context) {
	gw, ok := h.snmpGateway(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit < 1 || limit > 1000 {
		limit = 100
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT id, received_at, source, version, inform, trap_oid, trap_name, COALESCE(varbinds, '[]'::jsonb), alarm_key, action
		FROM snmp_traps WHERE gateway_id = $1 ORDER BY id DESC LIMIT $2`, gw, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the traps"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []SNMPTrap{}
	for rows.Next() {
		var t SNMPTrap
		var vb []byte
		if err := rows.Scan(&t.ID, &t.ReceivedAt, &t.Source, &t.Version, &t.Inform, &t.TrapOID, &t.TrapName, &vb, &t.AlarmKey, &t.Action); err != nil {
			continue
		}
		t.Varbinds = vb
		out = append(out, t)
	}
	c.JSON(http.StatusOK, out)
}

// importTag is a tag an import makes.
type importTag struct {
	code, alias, dataType, unit string
}

// createImportedTags inserts the tags not on the gateway yet (by sameAs of
// their code, when given), after the gateway's last one.
func createImportedTags(ctx context.Context, db *sql.DB, gw int, wanted []importTag, historize bool, logTag string,
	sameAs func(string) string) (created, skipped int, err error) {
	if sameAs == nil {
		sameAs = func(s string) string { return s }
	}
	existing := map[string]bool{}
	rows, qerr := db.QueryContext(ctx, `SELECT code FROM tags WHERE gateway_id = $1`, gw)
	if qerr != nil {
		return 0, 0, qerr
	}
	for rows.Next() {
		var code string
		if rows.Scan(&code) == nil {
			existing[sameAs(code)] = true
		}
	}
	_ = rows.Close()
	if qerr = rows.Err(); qerr != nil { // not knowing what is there, the import would add it twice
		return 0, 0, qerr
	}
	var order float64
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM tags WHERE gateway_id = $1`, gw).Scan(&order)
	for _, w := range wanted {
		key := sameAs(w.code)
		if existing[key] {
			skipped++
			continue
		}
		order++
		if _, err = db.ExecContext(ctx, `
			INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order, eu_unit)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			gw, w.code, truncateAlias(w.alias), w.dataType, historize && w.dataType != "STRING", order, w.unit); err != nil {
			log.Printf("%s import %s: %v", logTag, w.code, err)
			return created, skipped, fmt.Errorf("failed to create tag %s", w.code)
		}
		existing[key] = true
		created++
	}
	return created, skipped, nil
}
