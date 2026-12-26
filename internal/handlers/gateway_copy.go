package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// Replacement changes a part of every text it is applied to.
type Replacement struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func (r *Replacement) in(s string) string {
	if r == nil || r.From == "" {
		return s
	}
	return strings.ReplaceAll(s, r.From, r.To)
}

// CopyGatewayRequest is what is different in the copy of a gateway.
type CopyGatewayRequest struct {
	Name string `json:"name"`
	// AreaID is where the copy goes; absent: next to the original.
	AreaID int `json:"area_id"`
	// Connection has the settings that change, usually the address; null takes
	// one away. The others, passwords included, are the original's.
	Connection map[string]interface{} `json:"connection_config"`
	// Enabled is false for a copy to finish before its driver starts.
	Enabled *bool `json:"enabled"`
	// ReplaceInNames changes the tags' names and descriptions (P01 to P02),
	// ReplaceInAddresses their addresses (DB10 to DB11, a device's topic).
	ReplaceInNames     *Replacement `json:"replace_in_names"`
	ReplaceInAddresses *Replacement `json:"replace_in_addresses"`
}

// CopyGatewayResponse is the copy, and what came with it.
type CopyGatewayResponse struct {
	GatewayWithHealth
	Tags   int `json:"tags"`
	Alarms int `json:"alarms"`
}

// Copy handles POST /api/gateways/{id}/copy
// @Summary Copy a gateway
// @Description A second gateway like the first, for a machine like the first: its connection, its tags with all their configuration, and their alarms, all or nothing. The request says what differs
// @Tags gateways
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Gateway ID"
// @Param request body CopyGatewayRequest true "What differs"
// @Success 201 {object} CopyGatewayResponse
// @Failure 400 {object} map[string]string "The copy would not work: the reason"
// @Failure 404 {object} map[string]string "Gateway or area not found"
// @Router /api/gateways/{id}/copy [post]
func (h *GatewaysHandler) Copy(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}
	if !h.gatewayVisible(c, id) {
		return
	}
	var req CopyGatewayRequest
	if err = c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Name = strings.TrimSpace(req.Name); req.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name: the copy needs a name of its own"})
		return
	}
	g, tags, alarms, err := h.copyGateway(c, id, &req)
	var bad badRequest
	switch {
	case errors.As(err, &bad):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	case errors.Is(err, sql.ErrNoRows):
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return
	case errors.Is(err, errOtherArea):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	case err != nil:
		tagError(c, err)
		return
	}
	h.refreshRolesForArea(c.Request.Context(), g.AreaID)
	audit.Log(c, h.db, audit.Entry{Action: "gateway.copy", Success: true,
		Details: map[string]interface{}{"from": id, "gateway_id": g.ID, "name": g.Name, "tags": tags, "alarms": alarms}})
	c.JSON(http.StatusCreated, CopyGatewayResponse{GatewayWithHealth: h.enrichGatewayWithHealth(g), Tags: tags, Alarms: alarms})
}

// badRequest is a refusal the caller can correct.
type badRequest string

func (e badRequest) Error() string { return string(e) }

var errOtherArea = errors.New("Area not found") //nolint:staticcheck // the text of every "not found" answer

func (h *GatewaysHandler) copyGateway(c *gin.Context, id int, req *CopyGatewayRequest) (g *models.Gateway, tags, alarms int, err error) {
	ctx := c.Request.Context()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	user, _ := middleware.GetUsername(c)
	if err = tagstore.As(ctx, tx, user, changeSource(c)); err != nil {
		return nil, 0, 0, err
	}
	if g, err = copyConnection(ctx, tx, id, req); err != nil {
		return nil, 0, 0, err
	}
	from, to, err := copyTags(ctx, tx, id, g.ID, req)
	if err != nil {
		return nil, 0, 0, err
	}
	if alarms, err = copyTagExtras(ctx, tx, from, to); err != nil {
		return nil, 0, 0, err
	}
	return g, len(to), alarms, tx.Commit()
}

// copyConnection makes the new gateway.
func copyConnection(ctx context.Context, tx *sql.Tx, id int, req *CopyGatewayRequest) (*models.Gateway, error) {
	var g models.Gateway
	err := tx.QueryRowContext(ctx, `SELECT area_id, driver_type, connection_config FROM gateways WHERE id = $1`, id).
		Scan(&g.AreaID, &g.DriverType, &g.ConnectionConfig)
	if err != nil {
		return nil, err
	}
	if g.DriverType == calc.DriverType {
		return nil, badRequest("a gateway of calculated tags is not copied: its tags are formulas on other tags")
	}
	if req.AreaID != 0 {
		if err = sameOrganization(ctx, tx, g.AreaID, req.AreaID); err != nil {
			return nil, err
		}
		g.AreaID = req.AreaID
	}
	stored, lost := g.ConnectionConfig.Open(crypto.GatewayKey(id))
	for _, name := range lost {
		if field, _, _ := strings.Cut(name, "."); req.Connection[field] == nil {
			_, err = openConnection(id, g.ConnectionConfig)
			return nil, badRequest(err.Error())
		}
	}
	if g.ConnectionConfig, err = changedConnection(stored, req.Connection); err != nil {
		return nil, err
	}
	if err = checkConnection(ctx, g.DriverType, g.ConnectionConfig); err != nil {
		return nil, badRequest(err.Error())
	}
	if g.ID, err = newGatewayID(ctx, tx); err != nil {
		return nil, err
	}
	if g.ConnectionConfig, err = g.ConnectionConfig.Seal(crypto.GatewayKey(g.ID), nil); err != nil {
		return nil, err
	}
	// The place on the map is the original's: the copy has none yet.
	err = tx.QueryRowContext(ctx, `
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config, scan_rate_ms, enabled, zero_based, edge_agent_id)
		SELECT $6, $2, $3, driver_type, $4, scan_rate_ms, $5, zero_based, edge_agent_id FROM gateways WHERE id = $1
		RETURNING name, scan_rate_ms, enabled, zero_based, created_at, edge_agent_id`,
		id, g.AreaID, req.Name, g.ConnectionConfig, req.Enabled == nil || *req.Enabled, g.ID).
		Scan(&g.Name, &g.ScanRateMs, &g.Enabled, &g.ZeroBased, &g.CreatedAt, &g.EdgeAgentID)
	return &g, err
}

// copyTags gives gateway copied the tags of gateway id: from and to are the
// ids of each and of its copy.
func copyTags(ctx context.Context, tx *sql.Tx, id, copied int, req *CopyGatewayRequest) (from, to []int64, err error) {
	tags, err := tagstore.List(ctx, tx, `WHERE t.gateway_id = $1 ORDER BY t.sort_order, t.id`, id)
	if err != nil {
		return nil, nil, err
	}
	kind, err := tagaddr.Of(ctx, tx, copied)
	if err != nil {
		return nil, nil, err
	}
	batch := tagstore.NewBatch(tx)
	from, to = make([]int64, len(tags)), make([]int64, len(tags))
	for i := range tags {
		t := &tags[i]
		from[i] = int64(t.ID)
		t.ID, t.GatewayID = 0, copied
		t.Alias, t.Description = req.ReplaceInNames.in(t.Alias), req.ReplaceInNames.in(t.Description)
		t.Code = req.ReplaceInAddresses.in(t.Code)
		// A value put in by hand is about the sensor that is broken there.
		t.ForcedValue, t.ForcedUntil, t.ForcedAt, t.ForcedBy, t.ForcedReason = nil, nil, nil, "", ""
		if err = kind.Fit(t); err == nil {
			err = batch.Insert(ctx, t)
		}
		if err != nil {
			var inv tagstore.InvalidError
			if errors.As(err, &inv) {
				err = badRequest(fmt.Sprintf("tag %s: %v", t.Alias, err))
			}
			return nil, nil, err
		}
		to[i] = int64(t.ID)
	}
	return from, to, batch.Done(ctx)
}

// copyTagExtras copies what a tag has outside its own row. Not the rule that
// silences an alarm: it looks at the original's machine.
func copyTagExtras(ctx context.Context, tx *sql.Tx, from, to []int64) (alarms int, err error) {
	const pairs = ` FROM unnest($1::int[], $2::int[]) AS p(old, new) `
	if _, err = tx.ExecContext(ctx, `UPDATE tags n SET soe = true`+pairs+
		`JOIN tags o ON o.id = p.old AND o.soe WHERE n.id = p.new`, pq.Array(from), pq.Array(to)); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, deadband, delay_seconds, severity, message, enabled,
			priority, cause, consequence, corrective_action, response_time_s, ack_comment_required, escalation_policy_id,
			suppress_when_not_running)
		SELECT p.new, d.alarm_type, d.threshold, d.deadband, d.delay_seconds, d.severity, d.message, d.enabled,
			d.priority, d.cause, d.consequence, d.corrective_action, d.response_time_s, d.ack_comment_required, d.escalation_policy_id,
			d.suppress_when_not_running`+pairs+`JOIN alarm_definitions d ON d.tag_id = p.old ORDER BY d.id`, pq.Array(from), pq.Array(to))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// changedConnection is a stored connection with some settings changed; null
// takes a setting away.
func changedConnection(stored models.ConnectionConfig, changes map[string]interface{}) (models.ConnectionConfig, error) {
	out := models.ConnectionConfig{}
	for k, v := range stored {
		out[k] = v
	}
	for k, v := range changes {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	plain, missing := out.Unmask(stored)
	if len(missing) > 0 {
		return nil, badRequest(maskedSecretsError(missing))
	}
	return plain, nil
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// sameOrganization refuses an area of another organization than area's, as
// one that does not exist.
func sameOrganization(ctx context.Context, db rowQuerier, area, other int) error {
	var same bool
	err := db.QueryRowContext(ctx, `SELECT s.org_id = o.org_id FROM areas a JOIN sites s ON s.id = a.site_id,
		areas b JOIN sites o ON o.id = b.site_id WHERE a.id = $1 AND b.id = $2`, area, other).Scan(&same)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !same) {
		return errOtherArea
	}
	return err
}
