package handlers

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/dnp3"
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/telecontrol"
)

// TelecontrolHandler serves an IEC 104 or DNP3 gateway's station:
//
//	POST /api/gateways/:id/telecontrol/discover  a general interrogation / integrity poll
//	GET  /api/gateways/:id/telecontrol/points    the link and the points the station reported
//	POST /api/gateways/:id/telecontrol/import    tags from those points (or any codes)
//
// The interrogation runs in the driver; this is what it wrote to
// telecontrol_links and telecontrol_points.
type TelecontrolHandler struct {
	db   *sql.DB
	mqtt MQTTClient
}

// NewTelecontrolHandler builds the handler.
func NewTelecontrolHandler(db *sql.DB, mqtt MQTTClient) *TelecontrolHandler {
	return &TelecontrolHandler{db: db, mqtt: mqtt}
}

// gateway is the IEC_104 or DNP3 gateway of the request, of the caller's
// organization (another one's is 404).
func (h *TelecontrolHandler) gateway(c *gin.Context) (int, string, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid gateway id"})
		return 0, "", false
	}
	var org int
	var dt string
	err = h.db.QueryRowContext(c.Request.Context(), `
		SELECT s.org_id, g.driver_type FROM gateways g
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE g.id = $1`, id).Scan(&org, &dt)
	if filter := middleware.GetOrgFilterForQuery(c); err != nil || (filter != nil && *filter != org) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return 0, "", false
	}
	if dt != "IEC_104" && dt != "DNP3" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "not an IEC 104 or DNP3 gateway (driver_type " + dt + ")"})
		return 0, "", false
	}
	return id, dt, true
}

// Discover asks the driver for the station's image.
// POST /api/gateways/:id/telecontrol/discover.
func (h *TelecontrolHandler) Discover(c *gin.Context) {
	gw, dt, ok := h.gateway(c)
	if !ok {
		return
	}
	if h.mqtt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}
	topic := fmt.Sprintf("sys/iec104/discover/%d", gw)
	if dt == "DNP3" {
		topic = fmt.Sprintf("sys/dnp3/discover/%d", gw)
	}
	if err := h.mqtt.Publish(topic, "{}"); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to reach the driver"})
		return
	}
	_ = telecontrol.SetDiscovery(c.Request.Context(), h.db, gw, dt, "requested", "")
	c.JSON(http.StatusAccepted, gin.H{"status": "requested"})
}

// Points lists the link and the points reported.
// GET /api/gateways/:id/telecontrol/points[?q=1/10].
func (h *TelecontrolHandler) Points(c *gin.Context) {
	gw, dt, ok := h.gateway(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	link, found, err := telecontrol.LoadLink(ctx, h.db, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the link"})
		return
	}
	pts, err := telecontrol.LoadPoints(ctx, h.db, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the points"})
		return
	}
	imported := h.imported(c, gw, dt)
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	out := pts[:0]
	for i := range pts {
		pts[i].Imported = imported[pts[i].Address]
		if q == "" || strings.Contains(strings.ToLower(pts[i].Address+" "+pts[i].Kind+" "+pts[i].TypeName), q) {
			out = append(out, pts[i])
		}
	}
	var l interface{}
	if found {
		l = link
	}
	c.JSON(http.StatusOK, gin.H{"protocol": dt, "link": l, "points": out})
}

// imported says which addresses are tags already.
func (h *TelecontrolHandler) imported(c *gin.Context, gw int, dt string) map[string]bool {
	out := map[string]bool{}
	rows, err := h.db.QueryContext(c.Request.Context(), `SELECT code FROM tags WHERE gateway_id = $1`, gw)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var code string
		if rows.Scan(&code) == nil {
			out[telecontrolKey(dt, code)] = true
		}
	}
	return out
}

// telecontrolKey is the address a code reads, whatever type it names.
func telecontrolKey(dt, code string) string {
	if dt == "DNP3" {
		r, err := dnp3.ParsePointRef(code)
		if err != nil || r.Type == 0 {
			return code
		}
		return fmt.Sprintf("%d/%d", byte(r.Type), r.Index)
	}
	r, err := iec104.ParsePointRef(code)
	if err != nil {
		return code
	}
	return fmt.Sprintf("%d/%d", r.CA, r.IOA)
}

// TelecontrolImportPoint is one point to make a tag of: an address the
// station reported (its type is taken from what it sent), or any code.
type TelecontrolImportPoint struct {
	Address  string `json:"address"`
	Code     string `json:"code"`
	Name     string `json:"name"`
	DataType string `json:"data_type"`
}

// TelecontrolImportRequest: all the reported points, and/or some.
type TelecontrolImportRequest struct {
	All       bool                     `json:"all"`
	Points    []TelecontrolImportPoint `json:"points"`
	Historize *bool                    `json:"historize"`
}

// Import makes tags.
// POST /api/gateways/:id/telecontrol/import.
//
//nolint:gocyclo // reported addresses and codes of two protocols, each refused with its reason
func (h *TelecontrolHandler) Import(c *gin.Context) {
	gw, dt, ok := h.gateway(c)
	if !ok {
		return
	}
	var req TelecontrolImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !req.All && len(req.Points) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "send points, or all: true"})
		return
	}
	ctx := c.Request.Context()
	pts, err := telecontrol.LoadPoints(ctx, h.db, gw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the points"})
		return
	}
	byAddr := map[string]telecontrol.Point{}
	for i := range pts {
		byAddr[pts[i].Address] = pts[i]
	}
	var wanted []importTag
	var errs []string
	mk := func(p *telecontrol.Point, name, dataType string) {
		code := p.Address
		if dt == "IEC_104" && p.Kind != "" {
			code += ":" + p.Kind
		}
		if dataType == "" {
			dataType = p.DataType
		}
		if name == "" {
			name = strings.ReplaceAll(strings.ReplaceAll(p.Address, "/", "_"), ":", "_")
			if dt == "IEC_104" {
				name = "ioa_" + name
			} else {
				name = p.Kind + "_" + name
			}
		}
		wanted = append(wanted, importTag{code: code, alias: name, dataType: dataType})
	}
	if req.All {
		for i := range pts {
			mk(&pts[i], "", "")
		}
	}
	for _, ip := range req.Points {
		dtype := strings.ToUpper(strings.TrimSpace(ip.DataType))
		if dtype != "" && !snmpDataTypes[dtype] {
			errs = append(errs, fmt.Sprintf("%s: data_type %q", ip.Address+ip.Code, ip.DataType))
			continue
		}
		if ip.Code != "" {
			var perr error
			if dt == "DNP3" {
				_, perr = dnp3.ParsePointRef(ip.Code)
			} else {
				_, perr = iec104.ParsePointRef(ip.Code)
			}
			if perr != nil {
				errs = append(errs, perr.Error())
				continue
			}
			if dtype == "" {
				dtype = "REAL"
			}
			name := ip.Name
			if name == "" {
				name = ip.Code
			}
			wanted = append(wanted, importTag{code: ip.Code, alias: name, dataType: dtype})
			continue
		}
		p, found := byAddr[strings.TrimSpace(ip.Address)]
		if !found {
			errs = append(errs, fmt.Sprintf("%s was not reported by the station", ip.Address))
			continue
		}
		mk(&p, strings.TrimSpace(ip.Name), dtype)
	}
	historize := req.Historize == nil || *req.Historize
	created, skipped, err := createImportedTags(ctx, h.db, gw, wanted, historize, "[TELECONTROL]",
		func(code string) string { return telecontrolKey(dt, code) })
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "created": created})
		return
	}
	if created > 0 && h.mqtt != nil {
		_ = h.mqtt.Publish(fmt.Sprintf("sys/command/reload/%d", gw), "reload")
	}
	if errs == nil {
		errs = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"created": created, "skipped": skipped, "errors": errs})
}
