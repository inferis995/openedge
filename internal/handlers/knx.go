package handlers

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// KNXHandler serves a KNX gateway's group addresses:
//
//	POST /api/gateways/:id/knx/import   tags from an ETS export, or from addresses picked
//	GET  /api/gateways/:id/knx/seen     the bus monitor: addresses driver-knx saw
//
// A KNX installation does not describe itself on the bus: what an address
// means (its datapoint type, its name) is in the ETS project. The ETS
// "Export group addresses" file brings that in; the bus monitor shows what
// actually travels, for addresses the export does not have.
type KNXHandler struct {
	db *sql.DB
}

// NewKNXHandler builds the handler.
func NewKNXHandler(db *sql.DB) *KNXHandler { return &KNXHandler{db: db} }

func (h *KNXHandler) knxGateway(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid gateway id"})
		return 0, false
	}
	var org int
	var driverType string
	err = h.db.QueryRowContext(c.Request.Context(), `
		SELECT s.org_id, g.driver_type FROM gateways g
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE g.id = $1`, id).Scan(&org, &driverType)
	if filter := middleware.GetOrgFilterForQuery(c); err != nil || (filter != nil && *filter != org) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return 0, false
	}
	if driverType != "KNX_IP" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "not a KNX gateway (driver_type " + driverType + ")"})
		return 0, false
	}
	return id, true
}

// KNXImportPoint is one group address to make a tag of.
type KNXImportPoint struct {
	Address      string `json:"address"`
	DPT          string `json:"dpt"`
	Name         string `json:"name"`
	WriteAddress string `json:"write_address"`
	Unit         string `json:"unit"`
}

// KNXImportRequest is an ETS export (ets_base64, the file as it is) or a
// list of points; preview parses without creating.
type KNXImportRequest struct {
	ETSBase64 string           `json:"ets_base64"`
	Points    []KNXImportPoint `json:"points"`
	Historize *bool            `json:"historize"`
	Preview   bool             `json:"preview"`
}

// KNXImportResult says what was made, and what could not be.
type KNXImportResult struct {
	Created     int               `json:"created"`
	Skipped     int               `json:"skipped"`
	Addresses   []knx.ETSAddress  `json:"addresses,omitempty"`
	Unsupported []knx.ETSAddress  `json:"unsupported,omitempty"`
	Errors      []string          `json:"errors,omitempty"`
	Existing    map[string]string `json:"existing,omitempty"` // address -> tag alias, in a preview
}

type knxWanted struct {
	code, alias, dataType, unit string
}

// Import makes tags of group addresses.
// POST /api/gateways/:id/knx/import.
func (h *KNXHandler) Import(c *gin.Context) {
	gw, ok := h.knxGateway(c)
	if !ok {
		return
	}
	var req KNXImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res := KNXImportResult{}
	var wanted []knxWanted
	switch {
	case req.ETSBase64 != "":
		raw, err := base64.StdEncoding.DecodeString(req.ETSBase64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ets_base64 is not base64"})
			return
		}
		list, err := knx.ParseETSExport(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if len(list) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "no group address in the file (export them from ETS: Group Addresses, Export)"})
			return
		}
		for i := range list {
			e := &list[i]
			if e.DPT == "" {
				res.Unsupported = append(res.Unsupported, *e)
				continue
			}
			res.Addresses = append(res.Addresses, *e)
			wanted = append(wanted, knxWanted{code: e.GA + ":" + e.DPT, alias: e.Name, dataType: e.DataType, unit: e.Unit})
		}
	case len(req.Points) > 0:
		for i, p := range req.Points {
			w, err := wantedFromPoint(&p)
			if err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("point %d: %v", i+1, err))
				continue
			}
			wanted = append(wanted, w)
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "send ets_base64 (the ETS export) or points"})
		return
	}
	ctx := c.Request.Context()
	if req.Preview {
		res.Existing = h.existingByAddress(ctx, gw)
		c.JSON(http.StatusOK, res)
		return
	}
	historize := true
	if req.Historize != nil {
		historize = *req.Historize
	}
	created, skipped, err := h.createTags(ctx, gw, wanted, historize)
	res.Created, res.Skipped = created, skipped
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "created": created})
		return
	}
	res.Addresses = nil // the caller has them
	c.JSON(http.StatusOK, res)
}

func wantedFromPoint(p *KNXImportPoint) (knxWanted, error) {
	code := strings.TrimSpace(p.Address) + ":" + strings.TrimSpace(p.DPT)
	if w := strings.TrimSpace(p.WriteAddress); w != "" {
		code += ">" + w
	}
	ref, err := knx.ParsePointRef(code)
	if err != nil {
		return knxWanted{}, err
	}
	unit := strings.TrimSpace(p.Unit)
	if unit == "" {
		unit = ref.DPT.Unit()
	}
	alias := strings.TrimSpace(p.Name)
	if alias == "" {
		alias = ref.Status.String()
	}
	return knxWanted{code: ref.String(), alias: alias, dataType: ref.DPT.DataType(), unit: unit}, nil
}

// existingByAddress maps the gateway's tags by their status address.
func (h *KNXHandler) existingByAddress(ctx context.Context, gw int) map[string]string {
	out := map[string]string{}
	rows, err := h.db.QueryContext(ctx, `SELECT code, alias FROM tags WHERE gateway_id = $1`, gw)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var code, alias string
		if rows.Scan(&code, &alias) != nil {
			continue
		}
		if ref, err := knx.ParsePointRef(code); err == nil {
			out[ref.Status.String()] = alias
		}
	}
	return out
}

// createTags inserts a tag per address that has none yet; an alias already
// used on the gateway gets the address appended.
func (h *KNXHandler) createTags(ctx context.Context, gw int, wanted []knxWanted, historize bool) (created, skipped int, err error) {
	existing := h.existingByAddress(ctx, gw)
	aliases := map[string]bool{}
	for _, a := range existing {
		aliases[strings.ToLower(a)] = true
	}
	var order float64
	_ = h.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM tags WHERE gateway_id = $1`, gw).Scan(&order)
	for _, w := range wanted {
		ref, _ := knx.ParsePointRef(w.code)
		ga := ref.Status.String()
		if _, ok := existing[ga]; ok {
			skipped++
			continue
		}
		alias := w.alias
		if aliases[strings.ToLower(alias)] {
			alias = alias + " " + ga
		}
		order++
		var unit interface{}
		if w.unit != "" {
			unit = w.unit
		}
		if _, err = h.db.ExecContext(ctx, `
			INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order, eu_unit)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			gw, w.code, truncateAlias(alias), w.dataType, historize, order, unit); err != nil {
			log.Printf("[KNX] import %s: %v", w.code, err)
			return created, skipped, fmt.Errorf("failed to create tag %s", w.code)
		}
		existing[ga] = alias
		aliases[strings.ToLower(alias)] = true
		created++
	}
	return created, skipped, nil
}

// KNXSeen is a group address the bus monitor saw.
type KNXSeen struct {
	Address   string    `json:"address"`
	LastRaw   *string   `json:"last_raw"`
	Small     bool      `json:"small"`
	Service   *string   `json:"last_service"`
	Source    *string   `json:"last_source"`
	Telegrams int64     `json:"telegrams"`
	LastSeen  time.Time `json:"last_seen"`
	TagAlias  string    `json:"tag_alias,omitempty"`
}

// Seen lists the addresses seen on the bus, newest first.
// GET /api/gateways/:id/knx/seen.
func (h *KNXHandler) Seen(c *gin.Context) {
	gw, ok := h.knxGateway(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	rows, err := h.db.QueryContext(ctx, `
		SELECT address, last_raw, small, last_service, last_source, telegrams, last_seen
		FROM knx_group_seen WHERE gateway_id = $1 ORDER BY last_seen DESC LIMIT 5000`, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the bus monitor"})
		return
	}
	defer func() { _ = rows.Close() }()
	tags := h.existingByAddress(ctx, gw)
	out := []KNXSeen{}
	for rows.Next() {
		var s KNXSeen
		if err := rows.Scan(&s.Address, &s.LastRaw, &s.Small, &s.Service, &s.Source, &s.Telegrams, &s.LastSeen); err != nil {
			continue
		}
		s.TagAlias = tags[s.Address]
		out = append(out, s)
	}
	c.JSON(http.StatusOK, out)
}
