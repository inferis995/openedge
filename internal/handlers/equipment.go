package handlers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/equipment"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// EquipmentHandler serves the equipment templates (air handling unit,
// chiller, pump, electrical panel, fire zone, generator): which tags of a
// unit play which role, and the unit's synoptic drawn from that.
//
//	GET  /api/equipment/templates
//	POST /api/equipment/match       {gateway_id, prefix, template?}
//	POST /api/equipment/synoptic    {gateway_id, template, roles: {role: tag_id}, name}
type EquipmentHandler struct {
	db    *sql.DB
	packs []string
}

// NewEquipmentHandler builds the handler of the building templates.
func NewEquipmentHandler(db *sql.DB) *EquipmentHandler {
	return &EquipmentHandler{db: db, packs: []string{equipment.PackBuildings}}
}

// NewEquipmentHandlerFor serves the templates of other packs (the Utility
// pack's water and renewables libraries) under their own routes.
func NewEquipmentHandlerFor(db *sql.DB, packs ...string) *EquipmentHandler {
	return &EquipmentHandler{db: db, packs: packs}
}

// templates are the templates this handler serves.
func (h *EquipmentHandler) templates() []equipment.Template {
	return equipment.ForPack(h.packs...)
}

// find is a template of this handler's packs.
func (h *EquipmentHandler) find(id string) (equipment.Template, bool) {
	list := h.templates()
	for i := range list {
		if list[i].ID == id {
			return list[i], true
		}
	}
	return equipment.Template{}, false
}

// Templates lists the templates and their roles.
// GET /api/equipment/templates.
func (h *EquipmentHandler) Templates(c *gin.Context) {
	c.JSON(http.StatusOK, h.templates())
}

// gatewayOrg is the gateway's organization and area, or a refusal for a
// gateway the caller may not see.
func (h *EquipmentHandler) gatewayOrg(c *gin.Context, gw int) (org, area, site int, ok bool) {
	err := h.db.QueryRowContext(c.Request.Context(), `
		SELECT s.org_id, a.id, s.id FROM gateways g
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE g.id = $1`, gw).Scan(&org, &area, &site)
	if filter := middleware.GetOrgFilterForQuery(c); err != nil || (filter != nil && *filter != org) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return 0, 0, 0, false
	}
	return org, area, site, true
}

// candidates are the gateway's tags whose code or name starts with prefix
// (case-insensitive): one unit's points, "1001/" for a BACnet device or
// "AHU01" for a naming prefix.
func (h *EquipmentHandler) candidates(c *gin.Context, gw int, prefix string) ([]equipment.Candidate, error) {
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT id, code, alias, data_type, COALESCE(eu_unit, ''), value_labels IS NOT NULL
		FROM tags WHERE gateway_id = $1
		  AND ($2 = '' OR lower(code) LIKE lower($2) || '%' OR lower(alias) LIKE lower($2) || '%')
		ORDER BY id LIMIT 2000`, gw, prefix)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []equipment.Candidate
	for rows.Next() {
		var cand equipment.Candidate
		if err := rows.Scan(&cand.ID, &cand.Code, &cand.Name, &cand.DataType, &cand.Unit, &cand.HasLabels); err != nil {
			return nil, err
		}
		out = append(out, cand)
	}
	return out, rows.Err()
}

// EquipmentMatchRequest picks one unit's tags.
type EquipmentMatchRequest struct {
	GatewayID int    `json:"gateway_id" binding:"required"`
	Prefix    string `json:"prefix"`
	Template  string `json:"template"`
}

// Match proposes which tag plays which role: with the template asked, or
// with every template, best first.
// POST /api/equipment/match.
func (h *EquipmentHandler) Match(c *gin.Context) {
	var req EquipmentMatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if _, _, _, ok := h.gatewayOrg(c, req.GatewayID); !ok {
		return
	}
	cands, err := h.candidates(c, req.GatewayID, strings.TrimSpace(req.Prefix))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the tags"})
		return
	}
	if len(cands) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "no tag of this gateway starts with that prefix"})
		return
	}
	if req.Template != "" {
		t, ok := h.find(req.Template)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown template " + req.Template})
			return
		}
		c.JSON(http.StatusOK, gin.H{"matches": []equipment.Match{equipment.MatchTemplate(&t, cands)}, "tags": cands})
		return
	}
	c.JSON(http.StatusOK, gin.H{"matches": equipment.BestOf(h.templates(), cands), "tags": cands})
}

// EquipmentSynopticRequest is a confirmed reading of a unit.
type EquipmentSynopticRequest struct {
	GatewayID int            `json:"gateway_id" binding:"required"`
	Template  string         `json:"template" binding:"required"`
	Roles     map[string]int `json:"roles" binding:"required"`
	Name      string         `json:"name" binding:"required"`
}

// Synoptic draws the unit's synoptic and saves it in the gateway's area.
// POST /api/equipment/synoptic.
func (h *EquipmentHandler) Synoptic(c *gin.Context) {
	var req EquipmentSynopticRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	org, area, site, ok := h.gatewayOrg(c, req.GatewayID)
	if !ok {
		return
	}
	t, found := h.find(req.Template)
	if !found {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown template " + req.Template})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > synopticMaxName {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("name must be 1-%d characters", synopticMaxName)})
		return
	}
	known := map[string]bool{}
	for i := range t.Roles {
		known[t.Roles[i].ID] = true
	}
	ctx := c.Request.Context()
	bound := map[string]equipment.Bound{}
	for role, tagID := range req.Roles {
		if !known[role] {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("template %s has no role %s", t.ID, role)})
			return
		}
		var unit string
		// Only this gateway's tags: a role cannot be bound to another
		// organization's tag by naming its id.
		if err := h.db.QueryRowContext(ctx, `SELECT COALESCE(eu_unit, '') FROM tags WHERE id = $1 AND gateway_id = $2`,
			tagID, req.GatewayID).Scan(&unit); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("tag %d is not on gateway %d", tagID, req.GatewayID)})
			return
		}
		bound[role] = equipment.Bound{TagID: tagID, Unit: unit}
	}
	if len(bound) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bind at least one role"})
		return
	}
	layout, err := json.Marshal(equipment.Layout(&t, bound, name))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to draw the synoptic"})
		return
	}
	var createdBy interface{}
	if uid, ok := middleware.GetUserID(c); ok {
		createdBy = uid
	}
	var id int
	if err := h.db.QueryRowContext(ctx, `
		INSERT INTO synoptics (org_id, site_id, area_id, name, description, background_color, canvas_w, canvas_h, layout, created_by)
		VALUES ($1, $2, $3, $4, $5, '#0f172a', $6, $7, $8, $9) RETURNING id`,
		org, site, area, name, t.Name, t.CanvasW, t.CanvasH, layout, createdBy).Scan(&id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the synoptic"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id, "widgets": len(bound) + len(t.Static)})
}
