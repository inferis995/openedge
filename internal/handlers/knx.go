package handlers

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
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
	db   *sql.DB
	mqtt MQTTClient
}

// NewKNXHandler builds the handler.
func NewKNXHandler(db *sql.DB, mqtt MQTTClient) *KNXHandler { return &KNXHandler{db: db, mqtt: mqtt} }

func (h *KNXHandler) knxGateway(c *gin.Context) (int, bool) {
	return gatewayOfDriver(c, h.db, "KNX_IP", "KNX")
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
	address, code, alias, dataType, unit string // the address is the one read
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
			wanted = append(wanted, knxWanted{address: e.GA, code: e.GA + ":" + e.DPT, alias: e.Name, dataType: e.DataType, unit: e.Unit})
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
		var err error
		if res.Existing, err = h.existingByAddress(ctx, gw); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the gateway's tags"})
			return
		}
		c.JSON(http.StatusOK, res)
		return
	}
	if err := h.createTags(c, gw, wanted, req.Historize == nil || *req.Historize, &res); err != nil {
		tagError(c, err)
		return
	}
	res.Addresses = nil // the caller has them
	if res.Created > 0 && h.mqtt != nil {
		if err := h.mqtt.Publish(fmt.Sprintf("sys/command/reload/%d", gw), "reload"); err != nil {
			log.Printf("[KNX] tags saved, but gateway %d was not told to reload: %v", gw, err)
		}
	}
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
	return knxWanted{address: ref.Status.String(), code: ref.String(), alias: alias, dataType: ref.DPT.DataType(), unit: unit}, nil
}

// existingByAddress maps the gateway's tags by their status address.
func (h *KNXHandler) existingByAddress(ctx context.Context, gw int) (map[string]string, error) {
	out := map[string]string{}
	rows, err := h.db.QueryContext(ctx, `SELECT code, alias FROM tags WHERE gateway_id = $1`, gw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var code, alias string
		if err := rows.Scan(&code, &alias); err != nil {
			return nil, err
		}
		if ref, err := knx.ParsePointRef(code); err == nil {
			out[ref.Status.String()] = alias
		}
	}
	return out, rows.Err()
}

// createTags makes a tag of each address that has none yet, and says in res
// what became of them. An address that cannot be a tag does not stop the
// others.
func (h *KNXHandler) createTags(c *gin.Context, gw int, wanted []knxWanted, historize bool, res *KNXImportResult) error {
	ctx := c.Request.Context()
	existing, err := h.existingByAddress(ctx, gw)
	if err != nil {
		return err
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	user, _ := middleware.GetUsername(c)
	if err = tagstore.As(ctx, tx, user, changeSource(c)); err != nil {
		return err
	}
	for _, w := range wanted {
		if _, ok := existing[w.address]; ok {
			res.Skipped++
			continue
		}
		t := models.NewTag(gw, w.code, truncateAlias(w.alias), w.dataType)
		t.Historize, t.EuUnit = historize, w.unit
		var invalid tagstore.InvalidError
		if err = tagstore.Insert(ctx, tx, &t); errors.As(err, &invalid) {
			// In an ETS project the name of an address is often that of another:
			// it is the group they are in that tells them apart.
			name := []rune(w.alias)
			t.Alias = strings.TrimSpace(string(name[:min(len(name), 90)])) + " " + w.address
			err = tagstore.Insert(ctx, tx, &t)
		}
		if errors.As(err, &invalid) {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", w.code, invalid))
			continue
		}
		if err != nil {
			return err
		}
		existing[w.address] = t.Alias
		res.Created++
	}
	return tx.Commit()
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
	tags, err := h.existingByAddress(ctx, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the gateway's tags"})
		return
	}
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
