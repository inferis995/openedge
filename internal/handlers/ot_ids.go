package handlers

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/otids"
	"github.com/ralph/industrial-edge-middleware/internal/otwire"
)

// OTIDSHandler serves the passive IDS of the Sicurezza OT pack under
// /api/ot-ids (docs/modules/OT_IDS.md): the sensors, the settings and learning
// period, the detections and the expected behavior, and the ingestion of
// the sensors' batches (authenticated by the sensor's token, not a user).
// Who writes is the inventory's rule (OTAssetsHandler.ctx).
type OTIDSHandler struct {
	*OTAssetsHandler
	IDS *otids.Store
}

// MaxIngestBytes bounds a batch, decompressed.
const MaxIngestBytes = 64 << 20

func (h *OTIDSHandler) failIDS(c *gin.Context, err error) {
	switch {
	case errors.Is(err, otids.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "only an administrator or an assessor assigned to this organization may do this", "code": "ot_read_only"})
	case errors.Is(err, otids.ErrNoIncidents):
		c.JSON(http.StatusConflict, gin.H{"error": "no incident module is available", "code": "no_incident_module"})
	default:
		storeError(c, err, otids.ErrNotFound, otids.IsValidation)
	}
}

// ---- ingestion -----------------------------------------------------------------

const sensorKey = "ot_ids_sensor"

// clientCertSHA256 is the SHA-256 of the client certificate: the TLS
// connection's when core-api terminates TLS, else the header a trusted
// proxy forwards (OT_IDS_CLIENT_CERT_HEADER, PEM or base64 DER, URL-escaped
// or not). "" when none.
func clientCertSHA256(c *gin.Context) string {
	if t := c.Request.TLS; t != nil && len(t.PeerCertificates) > 0 {
		sum := sha256.Sum256(t.PeerCertificates[0].Raw)
		return hex.EncodeToString(sum[:])
	}
	name := strings.TrimSpace(os.Getenv("OT_IDS_CLIENT_CERT_HEADER"))
	if name == "" {
		return ""
	}
	v := strings.TrimSpace(c.GetHeader(name))
	if v == "" {
		return ""
	}
	if u, err := url.QueryUnescape(v); err == nil {
		v = u
	}
	if i := strings.Index(v, ","); i > 0 { // a chain: the first is the client's
		v = v[:i]
	}
	var der []byte
	if b, _ := pem.Decode([]byte(v)); b != nil {
		der = b.Bytes
	} else {
		clean := strings.NewReplacer("-----BEGIN CERTIFICATE-----", "", "-----END CERTIFICATE-----", "", "\n", "", "\r", "", " ", "").Replace(v)
		d, err := base64.StdEncoding.DecodeString(clean)
		if err != nil {
			return ""
		}
		der = d
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// SensorAuth authenticates a sensor by its token (and its pinned client
// certificate when it has one) and puts its organization in the context,
// for RequireModule to gate.
func (h *OTIDSHandler) SensorAuth(c *gin.Context) {
	auth := c.GetHeader("Authorization")
	tok := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	if tok == "" || tok == auth {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "a sensor token is required (Authorization: Bearer oes_…)"})
		return
	}
	sn, err := h.IDS.Authenticate(c.Request.Context(), tok)
	if errors.Is(err, otids.ErrNotFound) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unknown sensor token"})
		return
	}
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	if !sn.Enabled {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "the sensor is switched off", "code": "sensor_disabled"})
		return
	}
	if sn.CertSHA256 != "" && clientCertSHA256(c) != sn.CertSHA256 {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "this sensor must present its client certificate", "code": "client_certificate_required"})
		return
	}
	c.Set(middleware.ContextKeyOrganizationID, sn.OrgID)
	c.Set(sensorKey, sn)
	c.Next()
}

// Ingest POST /api/ot-ids/ingest: a sensor's batch (JSON, gzip or not).
func (h *OTIDSHandler) Ingest(c *gin.Context) {
	v, ok := c.Get(sensorKey)
	sn, _ := v.(*otids.SensorAuth)
	if !ok || sn == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "sensor not authenticated"})
		return
	}
	var r io.Reader = http.MaxBytesReader(c.Writer, c.Request.Body, MaxIngestBytes)
	if strings.EqualFold(c.GetHeader("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(r)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid gzip body"})
			return
		}
		defer func() { _ = zr.Close() }()
		r = zr
	}
	raw, err := io.ReadAll(io.LimitReader(r, MaxIngestBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the body could not be read"})
		return
	}
	if len(raw) > MaxIngestBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "the batch is too large: shorten the sensor's window"})
		return
	}
	var b otwire.Batch
	if err = json.Unmarshal(raw, &b); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid batch: " + err.Error()})
		return
	}
	res, err := h.IDS.Ingest(c.Request.Context(), sn, &b, c.ClientIP())
	if err != nil {
		h.failIDS(c, err)
		return
	}
	c.JSON(http.StatusAccepted, res)
}

// ---- reading and managing -------------------------------------------------------

// Summary GET /api/ot-ids/summary.
func (h *OTIDSHandler) Summary(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	s, err := h.IDS.Summary(c.Request.Context(), org)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"summary": s, "writer": a.Writer})
}

// Settings GET /api/ot-ids/settings.
func (h *OTIDSHandler) Settings(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	s, err := h.IDS.Settings(c.Request.Context(), org)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

// SaveSettings PUT /api/ot-ids/settings.
func (h *OTIDSHandler) SaveSettings(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in otids.SettingsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	s, err := h.IDS.SaveSettings(c.Request.Context(), org, &in, a)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	h.audit(c, "ot_ids.settings", map[string]interface{}{"org_id": org})
	c.JSON(http.StatusOK, s)
}

// Learn POST /api/ot-ids/learn {zone_id, days, forget}: a learning period
// for the organization or a zone (days 0 ends it).
func (h *OTIDSHandler) Learn(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in struct {
		ZoneID int64 `json:"zone_id"`
		Days   int   `json:"days"`
		Forget bool  `json:"forget"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	s, err := h.IDS.Learn(c.Request.Context(), org, in.ZoneID, in.Days, in.Forget, a)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	h.audit(c, "ot_ids.learn", map[string]interface{}{"org_id": org, "zone_id": in.ZoneID, "days": in.Days, "forget": in.Forget})
	c.JSON(http.StatusOK, s)
}

// Sensors GET /api/ot-ids/sensors.
func (h *OTIDSHandler) Sensors(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.IDS.Sensors(c.Request.Context(), org)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveSensor POST /api/ot-ids/sensors (answers the token, once), PUT /api/ot-ids/sensors/:sid.
func (h *OTIDSHandler) SaveSensor(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in otids.SensorInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	var x *otids.Sensor
	var err error
	if c.Param("sid") == "" {
		x, err = h.IDS.CreateSensor(c.Request.Context(), org, &in, a)
	} else {
		id, ok := id64(c, "sid")
		if !ok {
			return
		}
		x, err = h.IDS.UpdateSensor(c.Request.Context(), org, id, &in, a)
	}
	if err != nil {
		h.failIDS(c, err)
		return
	}
	h.audit(c, "ot_ids.sensor.save", map[string]interface{}{"org_id": org, "sensor_id": x.ID, "name": x.Name, "enabled": x.Enabled})
	if c.Param("sid") == "" {
		c.JSON(http.StatusCreated, x)
		return
	}
	c.JSON(http.StatusOK, x)
}

// RotateToken POST /api/ot-ids/sensors/:sid/token.
func (h *OTIDSHandler) RotateToken(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	id, ok := id64(c, "sid")
	if !ok {
		return
	}
	x, err := h.IDS.RotateToken(c.Request.Context(), org, id, a)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	h.audit(c, "ot_ids.sensor.token", map[string]interface{}{"org_id": org, "sensor_id": id})
	c.JSON(http.StatusOK, x)
}

// DeleteSensor DELETE /api/ot-ids/sensors/:sid.
func (h *OTIDSHandler) DeleteSensor(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	id, ok := id64(c, "sid")
	if !ok {
		return
	}
	if err := h.IDS.DeleteSensor(c.Request.Context(), org, id, a); err != nil {
		h.failIDS(c, err)
		return
	}
	h.audit(c, "ot_ids.sensor.delete", map[string]interface{}{"org_id": org, "sensor_id": id})
	c.Status(http.StatusNoContent)
}

// Detections GET /api/ot-ids/detections?status=&kind=&severity=&sensor_id=&zone_id=&asset_id=&q=&since=&limit=&offset=.
func (h *OTIDSHandler) Detections(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	f := otids.DetectionFilter{Status: c.Query("status"), Kind: c.Query("kind"), Severity: c.Query("severity"), SensorID: qInt64(c, "sensor_id"),
		ZoneID: qInt64(c, "zone_id"), AssetID: qInt64(c, "asset_id"), Q: c.Query("q"), Limit: qInt(c, "limit"), Offset: qInt(c, "offset")}
	if s := c.Query("since"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "since: RFC 3339"})
			return
		}
		f.Since = &t
	}
	list, total, err := h.IDS.Detections(c.Request.Context(), org, &f)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"detections": list, "total": total})
}

// Detection GET /api/ot-ids/detections/:did.
func (h *OTIDSHandler) Detection(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	id, ok := id64(c, "did")
	if !ok {
		return
	}
	d, err := h.IDS.Detection(c.Request.Context(), org, id)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// Act POST /api/ot-ids/detections/:did/action {action, note}.
func (h *OTIDSHandler) Act(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	id, ok := id64(c, "did")
	if !ok {
		return
	}
	var in struct {
		Action string `json:"action"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	d, err := h.IDS.Act(c.Request.Context(), org, id, in.Action, in.Note, a)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	h.audit(c, "ot_ids.detection."+in.Action, map[string]interface{}{"org_id": org, "detection_id": id, "kind": d.Kind})
	c.JSON(http.StatusOK, d)
}

// Bulk POST /api/ot-ids/detections/bulk {ids, action, note}: the same
// action on several detections; each one's outcome.
func (h *OTIDSHandler) Bulk(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in struct {
		IDs    []int64 `json:"ids"`
		Action string  `json:"action"`
		Note   string  `json:"note"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.IDs) == 0 || len(in.IDs) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids (1 to 500) and action are required"})
		return
	}
	type outcome struct {
		ID    int64  `json:"id"`
		OK    bool   `json:"ok"`
		Error string `json:"error,omitempty"`
	}
	out := make([]outcome, 0, len(in.IDs))
	done := 0
	for _, id := range in.IDs {
		_, err := h.IDS.Act(c.Request.Context(), org, id, in.Action, in.Note, a)
		if errors.Is(err, otids.ErrForbidden) {
			h.failIDS(c, err)
			return
		}
		o := outcome{ID: id, OK: err == nil}
		if err != nil {
			o.Error = err.Error()
			if errors.Is(err, otids.ErrNotFound) {
				o.Error = "not found"
			}
		} else {
			done++
		}
		out = append(out, o)
	}
	h.audit(c, "ot_ids.detection.bulk."+in.Action, map[string]interface{}{"org_id": org, "count": done})
	c.JSON(http.StatusOK, gin.H{"done": done, "results": out})
}

// Incident POST /api/ot-ids/detections/:did/incident: open the NIS2
// incident of a detection (409 while no incident module is wired).
func (h *OTIDSHandler) Incident(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	id, ok := id64(c, "did")
	if !ok {
		return
	}
	d, err := h.IDS.OpenIncident(c.Request.Context(), org, id, a)
	if err != nil {
		h.failIDS(c, err)
		return
	}
	h.audit(c, "ot_ids.detection.incident", map[string]interface{}{"org_id": org, "detection_id": id, "incident_id": d.IncidentID})
	c.JSON(http.StatusOK, d)
}

// Baseline GET /api/ot-ids/baseline?kind=&zone_id=&origin=&q=&limit=&offset=.
func (h *OTIDSHandler) Baseline(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, total, err := h.IDS.Baseline(c.Request.Context(), org, &otids.BaselineFilter{Kind: c.Query("kind"), ZoneID: qInt64(c, "zone_id"),
		Origin: c.Query("origin"), Q: c.Query("q"), Limit: qInt(c, "limit"), Offset: qInt(c, "offset")})
	if err != nil {
		h.failIDS(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entries": list, "total": total})
}

// DeleteBaseline DELETE /api/ot-ids/baseline/:bid.
func (h *OTIDSHandler) DeleteBaseline(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	id, ok := id64(c, "bid")
	if !ok {
		return
	}
	if err := h.IDS.DeleteBaseline(c.Request.Context(), org, id, a); err != nil {
		h.failIDS(c, err)
		return
	}
	h.audit(c, "ot_ids.baseline.delete", map[string]interface{}{"org_id": org, "entry_id": id})
	c.Status(http.StatusNoContent)
}
