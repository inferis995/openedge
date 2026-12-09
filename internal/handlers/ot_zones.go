package handlers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/otassets"
)

// Zones and conduits (IEC 62443-3-2) under /api/ot-zones (docs/modules/OT_ASSETS.md).

// Zones GET /api/ot-zones.
func (h *OTAssetsHandler) Zones(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Zones(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Zone GET /api/ot-zones/:id.
func (h *OTAssetsHandler) Zone(c *gin.Context) {
	org, id, _, ok := h.withID(c, "id")
	if !ok {
		return
	}
	z, err := h.Store.Zone(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, z)
}

// SaveZone POST /api/ot-zones, PUT /api/ot-zones/:id.
func (h *OTAssetsHandler) SaveZone(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var id int64
	if c.Param("id") != "" {
		if id, ok = id64(c, "id"); !ok {
			return
		}
	}
	var in otassets.ZoneInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	z, err := h.Store.SaveZone(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_zone.save", map[string]interface{}{"org_id": org, "zone_id": z.ID, "name": z.Name, "sl_target": z.SLTarget})
	if id == 0 {
		c.JSON(http.StatusCreated, z)
		return
	}
	c.JSON(http.StatusOK, z)
}

// DeleteZone DELETE /api/ot-zones/:id.
func (h *OTAssetsHandler) DeleteZone(c *gin.Context) {
	org, id, a, ok := h.withID(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteZone(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_zone.delete", map[string]interface{}{"org_id": org, "zone_id": id})
	c.Status(http.StatusNoContent)
}

// MoveAssets POST /api/ot-zones/assets {asset_ids, zone_id (0: none)}: the
// diagram's drag and drop.
func (h *OTAssetsHandler) MoveAssets(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in struct {
		AssetIDs []int64 `json:"asset_ids"`
		ZoneID   int64   `json:"zone_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.AssetIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "{asset_ids, zone_id}"})
		return
	}
	n, err := h.Store.MoveAssets(c.Request.Context(), org, in.AssetIDs, in.ZoneID, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_zone.assets", map[string]interface{}{"org_id": org, "zone_id": in.ZoneID, "assets": in.AssetIDs})
	c.JSON(http.StatusOK, gin.H{"moved": n})
}

// Conduits GET /api/ot-zones/conduits.
func (h *OTAssetsHandler) Conduits(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Conduits(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveConduit POST /api/ot-zones/conduits, PUT /api/ot-zones/conduits/:cid.
func (h *OTAssetsHandler) SaveConduit(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var id int64
	if c.Param("cid") != "" {
		if id, ok = id64(c, "cid"); !ok {
			return
		}
	}
	var in otassets.ConduitInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	x, err := h.Store.SaveConduit(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_conduit.save", map[string]interface{}{"org_id": org, "conduit_id": x.ID, "zone_a": x.ZoneA, "zone_b": x.ZoneB, "rules": x.Rules})
	if id == 0 {
		c.JSON(http.StatusCreated, x)
		return
	}
	c.JSON(http.StatusOK, x)
}

// DeleteConduit DELETE /api/ot-zones/conduits/:cid.
func (h *OTAssetsHandler) DeleteConduit(c *gin.Context) {
	org, id, a, ok := h.withID(c, "cid")
	if !ok {
		return
	}
	if err := h.Store.DeleteConduit(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_conduit.delete", map[string]interface{}{"org_id": org, "conduit_id": id})
	c.Status(http.StatusNoContent)
}

// Diagram GET /api/ot-zones/diagram: zones with their boxes, conduits,
// assets and the findings between zones.
func (h *OTAssetsHandler) Diagram(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	d, err := h.Store.Diagram(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// SaveLayout PUT /api/ot-zones/layout {zones: {id: {x, y, w, h}}}.
func (h *OTAssetsHandler) SaveLayout(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in struct {
		Zones map[string]otassets.Layout `json:"zones"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "{zones: {id: {x, y, w, h}}}"})
		return
	}
	boxes := map[int64]otassets.Layout{}
	for k, v := range in.Zones {
		id, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "zone ids"})
			return
		}
		boxes[id] = v
	}
	if err := h.Store.SaveLayout(c.Request.Context(), org, boxes, a); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Findings GET /api/ot-zones/findings: the flows of the Zeek logs the
// conduits do not allow.
func (h *OTAssetsHandler) Findings(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Findings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AssessmentZones GET /api/ot-zones/assessment-zones: the zones of the
// organization's assessments, with the inventory zone each refers to.
func (h *OTAssetsHandler) AssessmentZones(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	rows, err := h.Store.DB.QueryContext(c.Request.Context(), `SELECT z.id, z.name, z.sl_target, z.zone_ref, a.id, a.number, a.title, a.status
		FROM assessment_zones z JOIN assessments a ON a.id = z.assessment_id AND a.org_id = z.org_id
		WHERE z.org_id = $1 ORDER BY a.created_at DESC, z.position`, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	defer func() { _ = rows.Close() }()
	type az struct {
		ID               int64  `json:"id"`
		Name             string `json:"name"`
		SLTarget         int    `json:"sl_target"`
		ZoneRef          *int64 `json:"zone_ref"`
		AssessmentID     int64  `json:"assessment_id"`
		AssessmentNumber string `json:"assessment_number"`
		AssessmentTitle  string `json:"assessment_title"`
		Status           string `json:"status"`
	}
	out := []az{}
	for rows.Next() {
		var x az
		if err := rows.Scan(&x.ID, &x.Name, &x.SLTarget, &x.ZoneRef, &x.AssessmentID, &x.AssessmentNumber, &x.AssessmentTitle, &x.Status); err != nil {
			h.fail(c, err)
			return
		}
		out = append(out, x)
	}
	c.JSON(http.StatusOK, out)
}

// LinkAssessment POST /api/ot-zones/:id/link {assessment_zone_id, unlink}:
// an assessment's zone refers to this zone (or no longer).
func (h *OTAssetsHandler) LinkAssessment(c *gin.Context) {
	org, id, a, ok := h.withID(c, "id")
	if !ok {
		return
	}
	var in struct {
		AssessmentZoneID int64 `json:"assessment_zone_id"`
		Unlink           bool  `json:"unlink"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.AssessmentZoneID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "{assessment_zone_id, unlink}"})
		return
	}
	zone := id
	if in.Unlink {
		zone = 0
	}
	if err := h.Store.LinkAssessmentZone(c.Request.Context(), org, in.AssessmentZoneID, zone, a); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_zone.assessment_link", map[string]interface{}{"org_id": org, "zone_id": id, "assessment_zone_id": in.AssessmentZoneID, "unlink": in.Unlink})
	z, err := h.Store.Zone(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, z)
}

// SyncSL POST /api/ot-zones/:id/sync-sl {assessment_zone_id, direction
// to_assessment|from_assessment}: copies the SL-T one way, on request.
func (h *OTAssetsHandler) SyncSL(c *gin.Context) {
	org, id, a, ok := h.withID(c, "id")
	if !ok {
		return
	}
	var in struct {
		AssessmentZoneID int64  `json:"assessment_zone_id"`
		Direction        string `json:"direction"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.AssessmentZoneID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "{assessment_zone_id, direction}"})
		return
	}
	z, err := h.Store.SyncSL(c.Request.Context(), org, id, in.AssessmentZoneID, in.Direction, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_zone.sync_sl", map[string]interface{}{"org_id": org, "zone_id": id, "assessment_zone_id": in.AssessmentZoneID, "direction": in.Direction})
	c.JSON(http.StatusOK, z)
}
