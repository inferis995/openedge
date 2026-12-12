package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/specialsys"
)

// SpecialSystemsHandler serves /api/special-systems (module
// special_systems, docs/modules/SPECIAL_SYSTEMS.md): the dashboard per
// site, systems, points, cameras and the event log. Supervision is
// read-only: changing the configuration is the administrators', and a
// command to a panel needs the system's commands enabled by an
// administrator, the permission of a tag write, and is audited. A system
// pushes its events with an API key (/api/special-systems/ingest/:key).
type SpecialSystemsHandler struct {
	Store *specialsys.Store
	// Command writes a command's value through the platform's write path
	// (interlocks, scaling, the driver's acknowledgement), audited; it says
	// whether the write was acknowledged and why not.
	Command func(ctx context.Context, org, tagID int, value interface{}, detail string) (bool, string)
}

func (h *SpecialSystemsHandler) fail(c *gin.Context, err error) {
	if errors.Is(err, specialsys.ErrCommandsOff) {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "commands_disabled"})
		return
	}
	storeError(c, err, specialsys.ErrNotFound, specialsys.IsValidation)
}

func (h *SpecialSystemsHandler) audit(c *gin.Context, action string, ok bool, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: ok, Details: details})
}

// Meta GET /api/special-systems/meta: kinds, states, point kinds.
func (h *SpecialSystemsHandler) Meta(c *gin.Context) {
	sev := map[string]map[string]string{}
	for _, k := range specialsys.Kinds {
		sev[k] = map[string]string{}
		for _, s := range specialsys.States {
			sev[k][s] = specialsys.Severity(k, s)
		}
	}
	c.JSON(http.StatusOK, gin.H{"kinds": specialsys.Kinds, "states": specialsys.States, "point_kinds": specialsys.PointKinds, "severity": sev})
}

// Dashboard GET /api/special-systems/dashboard?site_id=.
func (h *SpecialSystemsHandler) Dashboard(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	d, err := h.Store.Dashboard(c.Request.Context(), org, queryInt(c, "site_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// ListSystems GET /api/special-systems/systems?site_id=.
func (h *SpecialSystemsHandler) ListSystems(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListSystems(c.Request.Context(), org, queryInt(c, "site_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetSystem GET /api/special-systems/systems/:id: with its points.
func (h *SpecialSystemsHandler) GetSystem(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	s, err := h.Store.GetSystem(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	points, err := h.Store.ListPoints(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"system": s, "points": points})
}

// SaveSystem POST /api/special-systems/systems and PUT …/:id. Turning the
// commands on or off is audited on its own.
func (h *SpecialSystemsHandler) SaveSystem(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var s specialsys.System
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.ID = 0
	before := false
	if c.Param("id") != "" {
		if s.ID, ok = intParam(c, "id"); !ok {
			return
		}
		if old, err := h.Store.GetSystem(c.Request.Context(), org, s.ID); err == nil {
			before = old.CommandsEnabled
		}
	}
	out, err := h.Store.SaveSystem(c.Request.Context(), org, &s)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "special_systems.system.save", true, map[string]interface{}{"org_id": org, "system_id": out.ID, "kind": out.Kind, "name": out.Name})
	if out.CommandsEnabled != before {
		h.audit(c, "special_systems.commands.enable", true, map[string]interface{}{"org_id": org, "system_id": out.ID,
			"enabled": out.CommandsEnabled, "commands": len(out.Commands)})
	}
	c.JSON(http.StatusOK, out)
}

// DeleteSystem DELETE /api/special-systems/systems/:id.
func (h *SpecialSystemsHandler) DeleteSystem(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteSystem(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "special_systems.system.delete", true, map[string]interface{}{"org_id": org, "system_id": id})
	c.Status(http.StatusNoContent)
}

// ListPoints GET /api/special-systems/points?system_id=.
func (h *SpecialSystemsHandler) ListPoints(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListPoints(c.Request.Context(), org, queryInt(c, "system_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SavePoint POST /api/special-systems/points and PUT …/:id.
func (h *SpecialSystemsHandler) SavePoint(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var p specialsys.Point
	if err := c.ShouldBindJSON(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	p.ID = 0
	if c.Param("id") != "" {
		if p.ID, ok = intParam(c, "id"); !ok {
			return
		}
	}
	out, err := h.Store.SavePoint(c.Request.Context(), org, &p)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "special_systems.point.save", true, map[string]interface{}{"org_id": org, "point_id": out.ID, "system_id": out.SystemID, "name": out.Name})
	c.JSON(http.StatusOK, out)
}

// DeletePoint DELETE /api/special-systems/points/:id.
func (h *SpecialSystemsHandler) DeletePoint(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeletePoint(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "special_systems.point.delete", true, map[string]interface{}{"org_id": org, "point_id": id})
	c.Status(http.StatusNoContent)
}

// ListCameras GET /api/special-systems/cameras?site_id=.
func (h *SpecialSystemsHandler) ListCameras(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListCameras(c.Request.Context(), org, queryInt(c, "site_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveCamera POST /api/special-systems/cameras and PUT …/:id.
func (h *SpecialSystemsHandler) SaveCamera(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var cam specialsys.Camera
	if err := c.ShouldBindJSON(&cam); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cam.ID = 0
	if c.Param("id") != "" {
		if cam.ID, ok = intParam(c, "id"); !ok {
			return
		}
	}
	out, err := h.Store.SaveCamera(c.Request.Context(), org, &cam)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// DeleteCamera DELETE /api/special-systems/cameras/:id.
func (h *SpecialSystemsHandler) DeleteCamera(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteCamera(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Events GET /api/special-systems/events?site_id=&system_id=&point_id=&state=&since=&limit=.
func (h *SpecialSystemsHandler) Events(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	since, err := parseWhen(c.Query("since"), time.UTC)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	list, err := h.Store.Events(c.Request.Context(), org, &specialsys.EventFilter{SiteID: queryInt(c, "site_id"), SystemID: queryInt(c, "system_id"),
		PointID: queryInt(c, "point_id"), State: c.Query("state"), Since: since, Limit: queryInt(c, "limit")})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func bindDocument(c *gin.Context) (interface{}, bool) {
	var doc interface{}
	if err := c.ShouldBindJSON(&doc); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, false
	}
	return doc, true
}

// PushEvents POST /api/special-systems/systems/:id/events (administrator):
// a document of events read with the system's mapping, as the webhook
// would (to try a mapping, or from an integration with a user's token).
func (h *SpecialSystemsHandler) PushEvents(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	s, err := h.Store.GetSystem(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	doc, ok := bindDocument(c)
	if !ok {
		return
	}
	res, err := h.Store.Ingest(c.Request.Context(), s, doc, "api", time.Now())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// Ingest POST /api/special-systems/ingest/:key (X-API-Key): the events a
// system pushes, read with the mapping of the system whose ingest key is
// :key.
func (h *SpecialSystemsHandler) Ingest(c *gin.Context) {
	org, ok := middleware.GetOrganizationID(c)
	if !ok || org <= 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "an organization's API key is required"})
		return
	}
	s, err := h.Store.SystemByKey(c.Request.Context(), org, c.Param("key"))
	if err != nil {
		h.fail(c, err)
		return
	}
	doc, ok := bindDocument(c)
	if !ok {
		return
	}
	res, err := h.Store.Ingest(c.Request.Context(), s, doc, "webhook", time.Now())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// RunCommand POST /api/special-systems/systems/:id/commands/:key: a
// command to the panel (reset, silence…), only when an administrator
// enabled the system's commands; written through the platform's write
// path and audited, whatever the outcome.
func (h *SpecialSystemsHandler) RunCommand(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	s, err := h.Store.GetSystem(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	key := c.Param("key")
	details := map[string]interface{}{"org_id": org, "system_id": id, "system": s.Name, "command": key}
	if !s.CommandsEnabled {
		details["error"] = specialsys.ErrCommandsOff.Error()
		h.audit(c, "special_systems.command", false, details)
		h.fail(c, specialsys.ErrCommandsOff)
		return
	}
	var cmd *specialsys.Command
	for i := range s.Commands {
		if s.Commands[i].Key == key {
			cmd = &s.Commands[i]
		}
	}
	if cmd == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "the system has no command " + key})
		return
	}
	var value interface{}
	if err := json.Unmarshal(cmd.Value, &value); err != nil || h.Command == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the command cannot be written"})
		return
	}
	detail := fmt.Sprintf("special system %d (%s) command %s by %s", s.ID, s.Name, key, username(c))
	okWrite, why := h.Command(c.Request.Context(), org, cmd.TagID, value, detail)
	details["tag_id"], details["value"] = cmd.TagID, value
	if !okWrite {
		details["error"] = why
	}
	h.audit(c, "special_systems.command", okWrite, details)
	if !okWrite {
		c.JSON(http.StatusBadGateway, gin.H{"error": why, "ok": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "command": key, "tag_id": cmd.TagID})
}
