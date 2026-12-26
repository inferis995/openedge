package handlers

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/enip"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// ENIPHandler serves an EtherNet/IP gateway's controller:
//
//	POST /api/gateways/:id/enip/discover  upload the tag list (and the identity)
//	GET  /api/gateways/:id/enip/tags      the tags uploaded, with their importable paths
//	POST /api/gateways/:id/enip/import    tags from controller tags, members or codes
//
// The upload runs in driver-enip; this is what it wrote to enip_tags and
// enip_discovery.
type ENIPHandler struct {
	db   *sql.DB
	mqtt MQTTClient
}

// NewENIPHandler builds the handler.
func NewENIPHandler(db *sql.DB, mqtt MQTTClient) *ENIPHandler {
	return &ENIPHandler{db: db, mqtt: mqtt}
}

func (h *ENIPHandler) enipGateway(c *gin.Context) (int, bool) {
	return gatewayOfDriver(c, h.db, "ETHERNET_IP", "EtherNet/IP")
}

// Discover asks the driver to upload the controller's tag list.
// POST /api/gateways/:id/enip/discover.
func (h *ENIPHandler) Discover(c *gin.Context) {
	gw, ok := h.enipGateway(c)
	if !ok {
		return
	}
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}
	if err := h.mqtt.Publish(fmt.Sprintf("sys/enip/discover/%d", gw), "{}"); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to reach the driver"})
		return
	}
	_, _ = h.db.ExecContext(c.Request.Context(), `
		INSERT INTO enip_discovery (gateway_id, status, started_at) VALUES ($1, 'requested', now())
		ON CONFLICT (gateway_id) DO UPDATE SET status = 'requested', started_at = now(), finished_at = NULL, error = NULL`, gw)
	c.JSON(http.StatusAccepted, gin.H{"status": "requested"})
}

// ENIPLeaf is a path of a tag that reads one value.
type ENIPLeaf struct {
	Path     string `json:"path"`
	Type     string `json:"type"`
	DataType string `json:"data_type"` // the OpenEdge type that holds it
	Imported bool   `json:"imported"`
}

// ENIPTag is a controller tag as uploaded.
type ENIPTag struct {
	Name       string        `json:"name"`
	Program    string        `json:"program"`
	Type       string        `json:"type"`
	TypeCode   int           `json:"type_code"`
	Dims       []int64       `json:"dims"`
	Members    []enip.Member `json:"members,omitempty"`
	UploadedAt *time.Time    `json:"uploaded_at"`
	Leaves     []ENIPLeaf    `json:"leaves"`
}

// Tags lists the tags uploaded and the upload's status.
// GET /api/gateways/:id/enip/tags[?q=motor].
func (h *ENIPHandler) Tags(c *gin.Context) {
	gw, ok := h.enipGateway(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var disc struct {
		Status      string     `json:"status"`
		StartedAt   *time.Time `json:"started_at"`
		FinishedAt  *time.Time `json:"finished_at"`
		Tags        int        `json:"tags"`
		Error       *string    `json:"error,omitempty"`
		ProductName *string    `json:"product_name"`
		Vendor      *string    `json:"vendor"`
		Revision    *string    `json:"revision"`
		Serial      *string    `json:"serial"`
	}
	var discovery interface{}
	if err := h.db.QueryRowContext(ctx, `SELECT status, started_at, finished_at, tags, error, product_name, vendor, revision, serial
		FROM enip_discovery WHERE gateway_id = $1`, gw).
		Scan(&disc.Status, &disc.StartedAt, &disc.FinishedAt, &disc.Tags, &disc.Error, &disc.ProductName, &disc.Vendor,
			&disc.Revision, &disc.Serial); err == nil {
		discovery = disc
	}
	tags, err := h.tags(ctx, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the tags"})
		return
	}
	if q := strings.ToLower(strings.TrimSpace(c.Query("q"))); q != "" {
		kept := tags[:0]
		for i := range tags {
			if strings.Contains(strings.ToLower(tags[i].Name), q) || strings.Contains(strings.ToLower(tags[i].Type), q) {
				kept = append(kept, tags[i])
			}
		}
		tags = kept
	}
	c.JSON(http.StatusOK, gin.H{"discovery": discovery, "tags": tags})
}

func (h *ENIPHandler) tags(ctx context.Context, gw int) ([]ENIPTag, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT name, program, type, type_code, dims, members, uploaded_at
		FROM enip_tags WHERE gateway_id = $1 ORDER BY name`, gw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	imported := h.imported(ctx, gw)
	out := []ENIPTag{}
	for rows.Next() {
		var t ENIPTag
		var dims pq.Int64Array
		var members []byte
		if err := rows.Scan(&t.Name, &t.Program, &t.Type, &t.TypeCode, &dims, &members, &t.UploadedAt); err != nil {
			return nil, err
		}
		t.Dims = dims
		if len(members) > 0 {
			_ = json.Unmarshal(members, &t.Members)
		}
		info := enip.TagInfo{Name: t.Name, Type: t.Type, Members: t.Members}
		for _, d := range t.Dims {
			info.Dims = append(info.Dims, int(d))
		}
		t.Leaves = []ENIPLeaf{}
		for _, l := range info.Leaves() {
			t.Leaves = append(t.Leaves, ENIPLeaf{Path: l.Path, Type: l.Type.String(), DataType: enip.DataTypeFor(l.Type), Imported: imported[enipKey(l.Path)]})
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// imported is the symbols that are tags already (by symbol, without type).
func (h *ENIPHandler) imported(ctx context.Context, gw int) map[string]bool {
	out := map[string]bool{}
	rows, err := h.db.QueryContext(ctx, `SELECT code FROM tags WHERE gateway_id = $1`, gw)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var code string
		if rows.Scan(&code) == nil {
			out[enipKey(code)] = true
		}
	}
	return out
}

// enipKey is what makes two codes the same tag: the names (which a controller
// does not tell apart by their case) with the bit, or the attribute, whatever
// type they name.
func enipKey(code string) string {
	r, err := enip.ParsePointRef(code)
	if err != nil {
		return code
	}
	r.Type = 0
	return strings.ToLower(r.Code())
}

// ENIPImportPoint is one code; empty fields take what the upload says.
type ENIPImportPoint struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	DataType string `json:"data_type"`
}

// ENIPImportRequest: controller tags by name (a structure: each of its
// atomic members; an array: its first element), and/or codes (any path
// or attribute).
type ENIPImportRequest struct {
	Tags      []string          `json:"tags"`
	Points    []ENIPImportPoint `json:"points"`
	Historize *bool             `json:"historize"`
}

// Import makes tags.
// POST /api/gateways/:id/enip/import.
func (h *ENIPHandler) Import(c *gin.Context) {
	gw, ok := h.enipGateway(c)
	if !ok {
		return
	}
	var req ENIPImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Tags) == 0 && len(req.Points) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "send tags or points"})
		return
	}
	ctx := c.Request.Context()
	tags, err := h.tags(ctx, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the tags"})
		return
	}
	wanted, errs := enipWanted(tags, &req)
	historize := req.Historize == nil || *req.Historize
	created, skipped, err := createImportedTags(c, h.db, gw, wanted, historize, enipKey)
	if err != nil {
		tagError(c, err)
		return
	}
	if created > 0 {
		reloadGateway(h.mqtt, gw)
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped, "errors": errs})
}

// enipWanted turns an import request into tags: a controller tag is each
// of its leaves, a point the code asked (a leaf's type when the upload
// knows it).
func enipWanted(tags []ENIPTag, req *ENIPImportRequest) ([]importTag, []string) {
	byName := map[string]*ENIPTag{}
	leaves := map[string]ENIPLeaf{}
	for i := range tags {
		byName[strings.ToLower(tags[i].Name)] = &tags[i]
		for _, l := range tags[i].Leaves {
			leaves[strings.ToLower(l.Path)] = l
		}
	}
	wanted := []importTag{}
	errs := []string{}
	for _, n := range req.Tags {
		t := byName[strings.ToLower(strings.TrimSpace(n))]
		if t == nil {
			errs = append(errs, fmt.Sprintf("tag %s was not found by an upload", n))
			continue
		}
		if len(t.Leaves) == 0 {
			errs = append(errs, fmt.Sprintf("tag %s (%s) has nothing the driver reads", t.Name, t.Type))
		}
		for _, l := range t.Leaves {
			wanted = append(wanted, importTag{code: l.Path, alias: l.Path, dataType: l.DataType})
		}
	}
	for i := range req.Points {
		t, err := enipPoint(&req.Points[i], leaves)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		wanted = append(wanted, t)
	}
	return wanted, errs
}

// enipPoint is the tag of a code. Its data type is the one asked for, or what
// the code or the upload says; a number of a tag nobody has uploaded is a REAL.
func enipPoint(p *ENIPImportPoint, leaves map[string]ENIPLeaf) (importTag, error) {
	ref, err := enip.ParsePointRef(p.Code)
	if err != nil {
		return importTag{}, err
	}
	name := strings.TrimSpace(p.DataType)
	if name == "" {
		switch leaf, uploaded := leaves[strings.ToLower(ref.Code())]; {
		case ref.Bit >= 0:
			name = "BOOL"
		case ref.Type != 0:
			name = enip.DataTypeFor(ref.Type)
		case uploaded:
			name = leaf.DataType
		case ref.Generic:
			return importTag{}, fmt.Errorf("%s: write the type of the attribute after it, as %s:UINT", p.Code, ref.Code())
		default:
			name = "REAL"
		}
	}
	dt, ok := models.ParseDataType(name)
	if !ok {
		return importTag{}, fmt.Errorf("%s: unknown data type %q", p.Code, p.DataType)
	}
	if err := ref.Check(dt); err != nil {
		return importTag{}, fmt.Errorf("%s: %w", p.Code, err)
	}
	return importTag{code: ref.Code(), alias: cmp.Or(strings.TrimSpace(p.Name), ref.Code()), dataType: dt.Name}, nil
}
