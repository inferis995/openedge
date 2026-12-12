package handlers

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/protocolserver"
)

// ProtocolServersHandler serves the configuration and status of OpenEdge's
// BACnet/IP and OPC UA servers (docs/modules/PROTOCOL_SERVERS.md). Reading
// is for whoever sees the organization; changing anything is for its
// administrators. The servers themselves run in services/protocol-server.
type ProtocolServersHandler struct {
	DB *sql.DB
	// Status reads the status services/protocol-server published for an
	// organization ("" when none: no server running).
	Status func(ctx context.Context, orgID int) (string, error)
}

func (h *ProtocolServersHandler) org(c *gin.Context) (int, bool) { return orgFromContext(c) }

func psFail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, protocolserver.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, protocolserver.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		log.Printf("[PROTOCOL-SERVERS] %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "protocol servers operation failed"})
	}
}

func (h *ProtocolServersHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.DB, audit.Entry{Action: "protocol_servers." + action, Success: true, Details: details})
}

func actorName(c *gin.Context) string {
	if u, ok := middleware.GetUsername(c); ok {
		return u
	}
	return ""
}

// GetSettings answers the organization's servers' settings.
// GET /api/protocol-servers/settings.
func (h *ProtocolServersHandler) GetSettings(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	s, err := protocolserver.LoadSettings(c.Request.Context(), h.DB, org)
	if err != nil {
		psFail(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

// PutSettings changes them: turning a server on, and writes on, is an
// administrator's explicit act, audited.
// PUT /api/protocol-servers/settings.
func (h *ProtocolServersHandler) PutSettings(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var s protocolserver.Settings
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid settings: " + err.Error()})
		return
	}
	s.OrgID = org
	if err := s.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := protocolserver.SaveSettings(c.Request.Context(), h.DB, &s, actorName(c)); err != nil {
		psFail(c, err)
		return
	}
	h.audit(c, "settings", map[string]interface{}{"org_id": org, "bacnet_enabled": s.BACnetEnabled, "bacnet_writes": s.BACnetWrites,
		"bacnet_port": s.BACnetPort, "bacnet_device_instance": s.BACnetDeviceInstance, "opcua_enabled": s.OPCUAEnabled,
		"opcua_writes": s.OPCUAWrites, "opcua_port": s.OPCUAPort, "opcua_allow_none": s.OPCUAAllowNone,
		"opcua_allow_anonymous": s.OPCUAAllowAnonymous})
	out, _ := protocolserver.LoadSettings(c.Request.Context(), h.DB, org)
	c.JSON(http.StatusOK, out)
}

// ListPoints answers the exposed points.
// GET /api/protocol-servers/points.
func (h *ProtocolServersHandler) ListPoints(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	pts, err := protocolserver.LoadPoints(c.Request.Context(), h.DB, org)
	if err != nil {
		psFail(c, err)
		return
	}
	if pts == nil {
		pts = []protocolserver.Point{}
	}
	c.JSON(http.StatusOK, gin.H{"points": pts, "count": len(pts)})
}

// tagWritable reports whether a tag of the organization may be exposed
// writable: its gateway takes writes for it.
func (h *ProtocolServersHandler) tagWritable(ctx context.Context, org, tagID int) error {
	var gw int
	var code string
	err := h.DB.QueryRowContext(ctx, `SELECT t.gateway_id, t.code FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2`,
		tagID, org).Scan(&gw, &code)
	if errors.Is(err, sql.ErrNoRows) {
		return protocolserver.ErrNotFound
	}
	if err != nil {
		return err
	}
	return GatewayAcceptsWrites(ctx, h.DB, gw, code)
}

type generateRequest struct {
	// TagIDs: the tags to propose points for; none means every tag of the
	// organization not exposed yet.
	TagIDs []int `json:"tag_ids"`
	// AssetIDs: the tags of these machines.
	AssetIDs []int `json:"asset_ids"`
}

// GeneratePoints proposes points (stored by PUT /points): object types by
// data type and writable flag, names and paths from the namespace.
// POST /api/protocol-servers/points/generate.
func (h *ProtocolServersHandler) GeneratePoints(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req generateRequest
	if err := c.ShouldBindJSON(&req); err != nil && c.Request.ContentLength > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	ctx := c.Request.Context()
	cands, err := protocolserver.LoadCandidates(ctx, h.DB, org)
	if err != nil {
		psFail(c, err)
		return
	}
	want, werr := h.selection(ctx, org, req)
	if werr != nil {
		psFail(c, werr)
		return
	}
	if want != nil {
		sel := cands[:0]
		for _, cd := range cands {
			if want[cd.Tag.ID] {
				sel = append(sel, cd)
			}
		}
		cands = sel
	}
	existing, err := protocolserver.LoadPoints(ctx, h.DB, org)
	if err != nil {
		psFail(c, err)
		return
	}
	pts := protocolserver.Generate(cands, existing, func(tagID int) bool { return h.tagWritable(ctx, org, tagID) == nil })
	if pts == nil {
		pts = []protocolserver.Point{}
	}
	c.JSON(http.StatusOK, gin.H{"points": pts, "count": len(pts)})
}

// selection is the set of tags a generate request names, nil for all.
func (h *ProtocolServersHandler) selection(ctx context.Context, org int, req generateRequest) (map[int]bool, error) {
	if len(req.TagIDs) == 0 && len(req.AssetIDs) == 0 {
		return nil, nil
	}
	want := map[int]bool{}
	for _, id := range req.TagIDs {
		want[id] = true
	}
	for _, a := range req.AssetIDs {
		rows, err := h.DB.QueryContext(ctx, `SELECT at.tag_id FROM asset_tags at JOIN assets x ON x.id = at.asset_id
			WHERE at.asset_id = $1 AND x.org_id = $2`, a, org)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err == nil {
				want[id] = true
			}
		}
		_ = rows.Close()
	}
	return want, nil
}

// SavePoints adds or replaces points, all or none; a writable point needs a
// tag whose gateway takes writes.
// PUT /api/protocol-servers/points.
func (h *ProtocolServersHandler) SavePoints(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req struct {
		Points []protocolserver.Point `json:"points"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Points) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "points required"})
		return
	}
	if len(req.Points) > 20000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "20000 points at most in one request"})
		return
	}
	ctx := c.Request.Context()
	writable := 0
	for i := range req.Points {
		p := &req.Points[i]
		if err := p.Validate(); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("tag %d: %v", p.TagID, err)})
			return
		}
		if !p.Writable {
			continue
		}
		writable++
		if err := h.tagWritable(ctx, org, p.TagID); err != nil {
			if errors.Is(err, protocolserver.ErrNotFound) {
				psFail(c, fmt.Errorf("tag %d: %w", p.TagID, err))
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("tag %d cannot be exposed writable: %v", p.TagID, err)})
			return
		}
	}
	if err := protocolserver.SavePoints(ctx, h.DB, org, req.Points); err != nil {
		if errors.Is(err, protocolserver.ErrNotFound) || errors.Is(err, protocolserver.ErrConflict) {
			psFail(c, err)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	h.audit(c, "points.save", map[string]interface{}{"org_id": org, "points": len(req.Points), "writable": writable})
	c.JSON(http.StatusOK, gin.H{"saved": len(req.Points)})
}

// DeletePoints stops exposing tags (all with an empty list).
// POST /api/protocol-servers/points/delete.
func (h *ProtocolServersHandler) DeletePoints(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req struct {
		TagIDs []int `json:"tag_ids"`
		All    bool  `json:"all"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (len(req.TagIDs) == 0 && !req.All) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tag_ids, or all: true"})
		return
	}
	n, err := protocolserver.DeletePoints(c.Request.Context(), h.DB, org, req.TagIDs)
	if err != nil {
		psFail(c, err)
		return
	}
	h.audit(c, "points.delete", map[string]interface{}{"org_id": org, "deleted": n})
	c.JSON(http.StatusOK, gin.H{"deleted": n})
}

// ListUsers lists the OPC UA endpoint's users.
// GET /api/protocol-servers/users.
func (h *ProtocolServersHandler) ListUsers(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	users, err := protocolserver.ListUsers(c.Request.Context(), h.DB, org)
	if err != nil {
		psFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": users})
}

// SaveUser creates a user, or changes one's password or write permission.
// POST /api/protocol-servers/users.
func (h *ProtocolServersHandler) SaveUser(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		CanWrite bool   `json:"can_write"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if err := protocolserver.SaveUser(c.Request.Context(), h.DB, org, req.Username, req.Password, req.CanWrite); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	h.audit(c, "users.save", map[string]interface{}{"org_id": org, "username": req.Username, "can_write": req.CanWrite,
		"password_changed": req.Password != ""})
	c.JSON(http.StatusOK, gin.H{"saved": true})
}

// DeleteUser removes a user.
// DELETE /api/protocol-servers/users/:userId.
func (h *ProtocolServersHandler) DeleteUser(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("userId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	if err := protocolserver.DeleteUser(c.Request.Context(), h.DB, org, id); err != nil {
		psFail(c, err)
		return
	}
	h.audit(c, "users.delete", map[string]interface{}{"org_id": org, "user_id": id})
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

// Certificates answers the server's certificate and the client trust list.
// GET /api/protocol-servers/certificates.
func (h *ProtocolServersHandler) Certificates(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	certPEM, tp, err := opcua.ServerCertificate(ctx, h.DB, org)
	if err != nil {
		psFail(c, err)
		return
	}
	clients, err := protocolserver.ListClientCerts(ctx, h.DB, org)
	if err != nil {
		psFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"server_certificate": certPEM, "server_thumbprint": tp, "clients": clients})
}

// DecideCertificate trusts or rejects a client certificate.
// PUT /api/protocol-servers/certificates/:thumbprint.
func (h *ProtocolServersHandler) DecideCertificate(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Status != "trusted" && req.Status != "rejected") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status is trusted or rejected"})
		return
	}
	tp := strings.ToUpper(c.Param("thumbprint"))
	if err := protocolserver.DecideClientCert(c.Request.Context(), h.DB, org, tp, req.Status, actorName(c)); err != nil {
		psFail(c, err)
		return
	}
	h.audit(c, "certificates."+req.Status, map[string]interface{}{"org_id": org, "thumbprint": tp})
	c.JSON(http.StatusOK, gin.H{"status": req.Status})
}

// ForgetCertificate removes a client certificate from the list.
// DELETE /api/protocol-servers/certificates/:thumbprint.
func (h *ProtocolServersHandler) ForgetCertificate(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	tp := strings.ToUpper(c.Param("thumbprint"))
	if err := protocolserver.DecideClientCert(c.Request.Context(), h.DB, org, tp, "", actorName(c)); err != nil {
		psFail(c, err)
		return
	}
	h.audit(c, "certificates.forget", map[string]interface{}{"org_id": org, "thumbprint": tp})
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

// ResetServerCertificate makes the endpoint generate a new certificate at
// its next start (new host names, a key to replace).
// DELETE /api/protocol-servers/server-certificate.
func (h *ProtocolServersHandler) ResetServerCertificate(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	if err := opcua.ResetServerIdentity(c.Request.Context(), h.DB, org); err != nil {
		psFail(c, err)
		return
	}
	h.audit(c, "server_certificate.reset", map[string]interface{}{"org_id": org})
	c.JSON(http.StatusOK, gin.H{"reset": true})
}

// GetStatus answers whether the servers run, their clients and last
// requests, as services/protocol-server reported them.
// GET /api/protocol-servers/status.
func (h *ProtocolServersHandler) GetStatus(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	s, err := protocolserver.LoadSettings(ctx, h.DB, org)
	if err != nil {
		psFail(c, err)
		return
	}
	var st *protocolserver.Status
	if h.Status != nil {
		raw, serr := h.Status(ctx, org)
		if serr == nil && raw != "" {
			var v protocolserver.Status
			if json.Unmarshal([]byte(raw), &v) == nil {
				st = &v
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"bacnet_enabled": s.BACnetEnabled, "opcua_enabled": s.OPCUAEnabled,
		"reported": st != nil, "status": st})
}

// ---------------------------------------------------------------------------
// The service's own endpoint
// ---------------------------------------------------------------------------

// RequireProtocolServerToken admits services/protocol-server: the bearer
// token PROTOCOL_SERVER_TOKEN, shared by the two services. Unset, the
// endpoint answers 503 and every protocol write is refused.
func RequireProtocolServerToken() gin.HandlerFunc {
	token := os.Getenv("PROTOCOL_SERVER_TOKEN")
	return func(c *gin.Context) {
		if len(token) < 32 {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "protocol server writes are not configured (PROTOCOL_SERVER_TOKEN, 32 characters at least)"})
			return
		}
		got := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Next()
	}
}

// ProtocolWriteTarget is the tag a protocol server's write goes to.
type ProtocolWriteTarget struct {
	TagID     int
	GatewayID int
	Code      string
	DataType  string
}

// ErrProtocolWriteRefused: the configuration does not allow the write.
var ErrProtocolWriteRefused = errors.New("write refused")

// CheckProtocolWrite decides, from the database and not from what the
// service says, whether a protocol server may write this tag: the
// organization's server for that protocol is on with writes on, the tag is
// exposed writable on it, and the tag is the organization's.
func CheckProtocolWrite(ctx context.Context, db *sql.DB, req *protocolserver.WriteRequest) (ProtocolWriteTarget, error) {
	var t ProtocolWriteTarget
	s, err := protocolserver.LoadSettings(ctx, db, req.OrgID)
	if err != nil {
		return t, err
	}
	var on bool
	var column string
	switch req.Protocol {
	case protocolserver.ProtocolBACnet:
		on, column = s.BACnetEnabled && s.BACnetWrites, "p.bacnet_enabled"
	case protocolserver.ProtocolOPCUA:
		on, column = s.OPCUAEnabled && s.OPCUAWrites, "p.opcua_enabled"
	default:
		return t, fmt.Errorf("%w: unknown protocol %q", ErrProtocolWriteRefused, req.Protocol)
	}
	if !on {
		return t, fmt.Errorf("%w: writes over %s are off for this organization", ErrProtocolWriteRefused, req.Protocol)
	}
	err = db.QueryRowContext(ctx, `
		SELECT t.id, t.gateway_id, t.code, t.data_type
		FROM protocol_server_points p
		JOIN tags t ON t.id = p.tag_id
		JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE p.org_id = $1 AND s.org_id = $1 AND p.tag_id = $2 AND p.writable AND `+column,
		req.OrgID, req.TagID).Scan(&t.TagID, &t.GatewayID, &t.Code, &t.DataType)
	if errors.Is(err, sql.ErrNoRows) {
		return t, fmt.Errorf("%w: tag %d is not exposed writable over %s", ErrProtocolWriteRefused, req.TagID, req.Protocol)
	}
	return t, err
}
