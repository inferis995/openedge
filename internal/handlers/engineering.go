package handlers

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/engineering"
	hs "github.com/ralph/industrial-edge-middleware/internal/engineering/haystack"
)

// EngineeringHandler serves bulk engineering (module engineering,
// docs/modules/ENGINEERING.md): point templates instantiated in bulk, the
// BACnet EDE import, Project Haystack tagging, export and import, bulk
// rename, retag and delete. Every write is previewed first by the same code
// that applies it; applying is for administrators.
type EngineeringHandler struct {
	DB   *sql.DB
	MQTT MQTTClient
}

// maxEngineeringBytes bounds an uploaded file (sheet, EDE, grid).
const maxEngineeringBytes = 10 << 20

// defaultPreviewRows is how many rows a preview lists unless asked.
const defaultPreviewRows = 2000

// content is a file sent in a JSON body: as text, or base64 (an .xlsx).
func content(text, b64 string) ([]byte, error) {
	if b64 != "" {
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, errors.New("invalid base64 content")
		}
		if len(data) > maxEngineeringBytes {
			return nil, errors.New("file too large (max 10 MB)")
		}
		return data, nil
	}
	if len(text) > maxEngineeringBytes {
		return nil, errors.New("file too large (max 10 MB)")
	}
	return []byte(text), nil
}

func (h *EngineeringHandler) org(c *gin.Context) (int, bool) { return orgFromContext(c) }

func engFail(c *gin.Context, err error) {
	if errors.Is(err, engineering.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	log.Printf("[ENGINEERING] %v", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "engineering operation failed"})
}

// reload tells the drivers of the gateways written to read their tags again.
func (h *EngineeringHandler) reload(gateways []int) {
	if h.MQTT == nil {
		return
	}
	for _, g := range gateways {
		if err := h.MQTT.Publish(fmt.Sprintf("sys/command/reload/%d", g), "reload"); err != nil {
			log.Printf("[ENGINEERING] reload of gateway %d: %v", g, err)
		}
	}
}

// ---- Templates -------------------------------------------------------------------

// ListTemplates lists the organization's point templates.
// GET /api/engineering/templates.
func (h *EngineeringHandler) ListTemplates(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	ts, err := engineering.ListTemplates(c.Request.Context(), h.DB, org)
	if err != nil {
		engFail(c, err)
		return
	}
	c.JSON(http.StatusOK, ts)
}

// DraftTemplate drafts a template from an equipment model (not saved).
// GET /api/engineering/templates/draft?equipment=ahu&protocol=BACNET_IP.
func (h *EngineeringHandler) DraftTemplate(c *gin.Context) {
	t, ok := engineering.FromEquipment(c.Query("equipment"), c.Query("protocol"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown equipment model"})
		return
	}
	c.JSON(http.StatusOK, t)
}

// GetTemplate reads one template by key.
// GET /api/engineering/templates/:key.
func (h *EngineeringHandler) GetTemplate(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	t, err := engineering.GetTemplate(c.Request.Context(), h.DB, org, c.Param("key"))
	if err != nil {
		engFail(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

// SaveTemplate creates or replaces a template by its key (admin).
// POST /api/engineering/templates.
func (h *EngineeringHandler) SaveTemplate(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var t engineering.Template
	if err := c.ShouldBindJSON(&t); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	t.Normalize()
	if probs := t.Validate(); len(probs) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid template", "problems": probs})
		return
	}
	if err := engineering.SaveTemplate(c.Request.Context(), h.DB, org, &t); err != nil {
		engFail(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

// DeleteTemplate removes a template; what was made from it stays (admin).
// DELETE /api/engineering/templates/:key.
func (h *EngineeringHandler) DeleteTemplate(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	if err := engineering.DeleteTemplate(c.Request.Context(), h.DB, org, c.Param("key")); err != nil {
		engFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": c.Param("key")})
}

// ---- Instantiation ---------------------------------------------------------------

// InstantiateRequest makes equipment from a template: a saved template (by
// key) or one given inline, on instances from a sheet, a list or a range.
type InstantiateRequest struct {
	Template    string                 `json:"template"`
	Definition  *engineering.Template  `json:"definition"`
	Sheet       string                 `json:"sheet"`
	SheetBase64 string                 `json:"sheet_base64"`
	Instances   []engineering.Instance `json:"instances"`
	Range       *engineering.Range     `json:"range"`
	Defaults    engineering.Defaults   `json:"defaults"`
	// OnlyChanges leaves the unchanged rows out of the response; Limit caps
	// the rows listed (default 2000). The summary counts everything.
	OnlyChanges bool `json:"only_changes"`
	Limit       int  `json:"limit"`
}

// PlanResponse is a preview or an apply.
type PlanResponse struct {
	*engineering.Plan
	Result           *engineering.Result `json:"result,omitempty"`
	MissingVariables []string            `json:"missing_variables,omitempty"`
	Skipped          int                 `json:"skipped,omitempty"`
}

// PreviewInstances answers what instantiating a template would do.
// POST /api/engineering/preview.
func (h *EngineeringHandler) PreviewInstances(c *gin.Context) { h.instantiate(c, false) }

// ApplyInstances instantiates a template (admin).
// POST /api/engineering/apply.
func (h *EngineeringHandler) ApplyInstances(c *gin.Context) { h.instantiate(c, true) }

func (h *EngineeringHandler) instantiate(c *gin.Context, apply bool) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req InstantiateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	t, status, err := h.requestTemplate(c, org, &req)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	instances, probs, err := requestInstances(&req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// The places first: names in the sheet resolve against them, then the
	// tags of the gateways the instances land on.
	snap, err := engineering.LoadSnapshot(ctx, h.DB, org, nil)
	if err != nil {
		engFail(c, err)
		return
	}
	d := engineering.Build(t, instances, snap, req.Defaults)
	d.Problems = append(d.Problems, probs...)
	if snap, err = engineering.LoadSnapshot(ctx, h.DB, org, d.Gateways()); err != nil {
		engFail(c, err)
		return
	}
	resp := &PlanResponse{MissingVariables: engineering.MissingVariables(t, instances)}
	h.finish(c, org, d, snap, resp, apply, req.OnlyChanges, req.Limit)
}

func (h *EngineeringHandler) requestTemplate(c *gin.Context, org int, req *InstantiateRequest) (*engineering.Template, int, error) {
	if req.Definition != nil {
		t := req.Definition
		t.Normalize()
		if t.Key == "" {
			t.Key = "inline"
		}
		if probs := t.Validate(); len(probs) > 0 {
			return nil, http.StatusBadRequest, fmt.Errorf("invalid template: %v", probs[0])
		}
		return t, 0, nil
	}
	if req.Template == "" {
		return nil, http.StatusBadRequest, errors.New("template or definition required")
	}
	t, err := engineering.GetTemplate(c.Request.Context(), h.DB, org, req.Template)
	if errors.Is(err, engineering.ErrNotFound) {
		return nil, http.StatusNotFound, errors.New("template not found")
	}
	if err != nil {
		return nil, http.StatusInternalServerError, errors.New("failed to read the template")
	}
	return t, 0, nil
}

func requestInstances(req *InstantiateRequest) ([]engineering.Instance, []engineering.Problem, error) {
	switch {
	case req.Sheet != "" || req.SheetBase64 != "":
		data, err := content(req.Sheet, req.SheetBase64)
		if err != nil {
			return nil, nil, err
		}
		in, probs := engineering.ParseInstances(data)
		return in, probs, nil
	case req.Range != nil:
		in, probs := req.Range.Instances()
		return in, probs, nil
	case len(req.Instances) > 0:
		if len(req.Instances) > engineering.MaxInstances {
			return nil, nil, fmt.Errorf("at most %d instances", engineering.MaxInstances)
		}
		for i := range req.Instances {
			in := &req.Instances[i]
			if in.Line == 0 {
				in.Line = i + 1
			}
			if in.N == 0 {
				in.N = i + 1
			}
		}
		return req.Instances, nil, nil
	}
	return nil, nil, errors.New("give the instances: sheet, instances or range")
}

// finish plans, applies when asked and allowed, and answers.
func (h *EngineeringHandler) finish(c *gin.Context, org int, d *engineering.Desired, snap *engineering.Snapshot,
	resp *PlanResponse, apply, onlyChanges bool, limit int) {
	p := engineering.MakePlan(d, snap)
	resp.Plan = p
	if apply && !p.Blocking() && p.Changes() {
		res, err := engineering.Apply(c.Request.Context(), h.DB, org, p, username(c))
		if err != nil {
			log.Printf("[ENGINEERING] apply: %v", err)
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(),
				"detail": "nothing was written; the whole input is applied or none of it is"})
			return
		}
		resp.Result = res
		h.reload(p.Summary.Gateways)
	}
	if onlyChanges {
		p.OnlyChanges()
	}
	if limit <= 0 {
		limit = defaultPreviewRows
	}
	p.Trim(limit)
	status := http.StatusOK
	if apply && p.Blocking() {
		status = http.StatusUnprocessableEntity
	}
	c.JSON(status, resp)
}

// ---- BACnet EDE and scan -----------------------------------------------------------

// EDERequest is an EDE import: the main file, optionally the state texts and
// the units (text, or base64 for a file in another encoding).
type EDERequest struct {
	Main             string                 `json:"main"`
	MainBase64       string                 `json:"main_base64"`
	StateTexts       string                 `json:"state_texts"`
	StateTextsBase64 string                 `json:"state_texts_base64"`
	Units            string                 `json:"units"`
	UnitsBase64      string                 `json:"units_base64"`
	Options          engineering.EDEOptions `json:"options"`
	OnlyChanges      bool                   `json:"only_changes"`
	Limit            int                    `json:"limit"`
}

// PreviewEDE answers what an EDE import would do.
// POST /api/engineering/ede/preview.
func (h *EngineeringHandler) PreviewEDE(c *gin.Context) { h.ede(c, false) }

// ApplyEDE imports an EDE export (admin).
// POST /api/engineering/ede/apply.
func (h *EngineeringHandler) ApplyEDE(c *gin.Context) { h.ede(c, true) }

func (h *EngineeringHandler) ede(c *gin.Context, apply bool) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req EDERequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var files [3][]byte
	for i, f := range [][2]string{{req.Main, req.MainBase64}, {req.StateTexts, req.StateTextsBase64}, {req.Units, req.UnitsBase64}} {
		data, err := content(f[0], f[1])
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		files[i] = data
	}
	if len(files[0]) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "main (the EDE file) required"})
		return
	}
	e, probs := engineering.ParseEDE(files[0], files[1], files[2])
	if e == nil {
		c.JSON(http.StatusOK, gin.H{"problems": probs})
		return
	}
	h.bacnetPlan(c, org, e, probs, &req.Options, "ede", apply, req.OnlyChanges, req.Limit)
}

// ScanRequest imports a BACnet gateway's own last scan.
type ScanRequest struct {
	Options     engineering.EDEOptions `json:"options"`
	OnlyChanges bool                   `json:"only_changes"`
	Limit       int                    `json:"limit"`
}

// PreviewScan answers what importing the gateway's last BACnet scan would
// do (the same as an EDE of it).
// POST /api/engineering/bacnet/preview.
func (h *EngineeringHandler) PreviewScan(c *gin.Context) { h.scan(c, false) }

// ApplyScan imports the gateway's last BACnet scan (admin).
// POST /api/engineering/bacnet/apply.
func (h *EngineeringHandler) ApplyScan(c *gin.Context) { h.scan(c, true) }

func (h *EngineeringHandler) scan(c *gin.Context, apply bool) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req ScanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	snap, err := engineering.LoadSnapshot(c.Request.Context(), h.DB, org, nil)
	if err != nil {
		engFail(c, err)
		return
	}
	if g := snap.Gateways[req.Options.GatewayID]; g == nil || !strings.EqualFold(g.Driver, "BACNET_IP") {
		c.JSON(http.StatusNotFound, gin.H{"error": "BACnet gateway not found"})
		return
	}
	e, err := engineering.EDEFromScan(c.Request.Context(), h.DB, req.Options.GatewayID)
	if err != nil {
		engFail(c, err)
		return
	}
	h.bacnetPlan(c, org, e, nil, &req.Options, "bacnet", apply, req.OnlyChanges, req.Limit)
}

func (h *EngineeringHandler) bacnetPlan(c *gin.Context, org int, e *engineering.EDE, probs []engineering.Problem,
	opt *engineering.EDEOptions, source string, apply, onlyChanges bool, limit int) {
	ctx := c.Request.Context()
	snap, err := engineering.LoadSnapshot(ctx, h.DB, org, []int{opt.GatewayID})
	if err != nil {
		engFail(c, err)
		return
	}
	g := snap.Gateways[opt.GatewayID]
	if g == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "gateway not found"})
		return
	}
	if opt.AreaID == 0 {
		opt.AreaID = g.AreaID // the machines go in the gateway's area unless told
	}
	d, skipped := e.Desired(opt)
	d.Source = source
	d.Problems = append(d.Problems, probs...)
	if !strings.EqualFold(g.Driver, "BACNET_IP") {
		d.Problems = append(d.Problems, engineering.Problem{Field: "gateway_id", Code: "protocol_mismatch", Value: g.Driver + " ≠ BACNET_IP"})
	}
	h.finish(c, org, d, snap, &PlanResponse{Skipped: skipped}, apply, onlyChanges, limit)
}

// ---- Project Haystack ---------------------------------------------------------------

// HaystackImportRequest imports a Haystack grid (Zinc or Hayson).
type HaystackImportRequest struct {
	Content     string                      `json:"content"`
	Options     engineering.HaystackOptions `json:"options"`
	OnlyChanges bool                        `json:"only_changes"`
	Limit       int                         `json:"limit"`
}

// PreviewHaystack answers what importing a grid would do.
// POST /api/engineering/haystack/preview.
func (h *EngineeringHandler) PreviewHaystack(c *gin.Context) { h.haystackImport(c, false) }

// ApplyHaystack imports a grid (admin).
// POST /api/engineering/haystack/apply.
func (h *EngineeringHandler) ApplyHaystack(c *gin.Context) { h.haystackImport(c, true) }

func (h *EngineeringHandler) haystackImport(c *gin.Context, apply bool) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req HaystackImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Content) > maxEngineeringBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "file too large (max 10 MB)"})
		return
	}
	g, err := hs.Parse([]byte(req.Content))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	m, err := engineering.LoadMapping(ctx, h.DB, org)
	if err != nil {
		engFail(c, err)
		return
	}
	snap, err := engineering.LoadSnapshot(ctx, h.DB, org, []int{req.Options.GatewayID})
	if err != nil {
		engFail(c, err)
		return
	}
	gw := snap.Gateways[req.Options.GatewayID]
	if gw == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "gateway not found"})
		return
	}
	if req.Options.AreaID == 0 {
		req.Options.AreaID = gw.AreaID
	}
	d := engineering.HaystackDesired(g, m, gw, &req.Options)
	h.finish(c, org, d, snap, &PlanResponse{}, apply, req.OnlyChanges, req.Limit)
}

func scopeFromQuery(c *gin.Context) engineering.Scope {
	n := func(k string) int { v, _ := strconv.Atoi(c.Query(k)); return v }
	return engineering.Scope{SiteID: n("site_id"), GatewayID: n("gateway_id"), MachineID: n("machine_id")}
}

// haystackRows are the organization's entities, narrowed by scope and filter.
func (h *EngineeringHandler) haystackRows(c *gin.Context, org int) ([]hs.Dict, bool) {
	ctx := c.Request.Context()
	m, err := engineering.LoadMapping(ctx, h.DB, org)
	if err != nil {
		engFail(c, err)
		return nil, false
	}
	inv, err := engineering.LoadInventory(ctx, h.DB, org, scopeFromQuery(c))
	if err != nil {
		engFail(c, err)
		return nil, false
	}
	rows, err := hs.Select(inv.Rows(m), c.Query("filter"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, false
	}
	return rows, true
}

func sendGrid(c *gin.Context, g *hs.Grid, download string) {
	zinc := strings.EqualFold(c.Query("format"), "zinc") || strings.Contains(c.GetHeader("Accept"), "text/zinc")
	if zinc {
		s, err := hs.WriteZinc(g)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if download != "" {
			c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zinc"`, download))
		}
		c.Data(http.StatusOK, "text/zinc; charset=utf-8", []byte(s))
		return
	}
	data, err := hs.WriteHayson(g)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if download != "" {
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.json"`, download))
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", data)
}

// ExportHaystack writes the organization's sites, equipment and points as
// a Haystack grid: Hayson, or Zinc with format=zinc; narrowed by site_id,
// gateway_id, machine_id and a filter.
// GET /api/engineering/haystack/export.
func (h *EngineeringHandler) ExportHaystack(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	rows, ok := h.haystackRows(c, org)
	if !ok {
		return
	}
	sendGrid(c, hs.NewGrid(hs.Dict{"ver": "3.0"}, rows), "haystack")
}

// HaystackMapping lists the role → markers mapping in force.
// GET /api/engineering/haystack/mapping.
func (h *EngineeringHandler) HaystackMapping(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	m, err := engineering.LoadMapping(c.Request.Context(), h.DB, org)
	if err != nil {
		engFail(c, err)
		return
	}
	c.JSON(http.StatusOK, m.List())
}

// MappingRequest overrides one scope of the mapping; markers null resets it.
type MappingRequest struct {
	Scope   string   `json:"scope"`
	Markers []string `json:"markers"`
}

// SaveHaystackMapping overrides one scope of the mapping (admin).
// PUT /api/engineering/haystack/mapping.
func (h *EngineeringHandler) SaveHaystackMapping(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req MappingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !engineering.ValidScope(req.Scope) || !engineering.ValidMarkers(req.Markers) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scope is equip:<model>, <role> or <model>.<role>; markers are Haystack tag names"})
		return
	}
	if err := engineering.SaveMappingEntry(c.Request.Context(), h.DB, org, req.Scope, req.Markers); err != nil {
		engFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"scope": req.Scope, "markers": req.Markers})
}

// MarkersRequest sets the own markers of a point or a machine.
type MarkersRequest struct {
	Markers []string `json:"markers"`
}

// SetPointMarkers sets a tag's own Haystack markers (admin).
// PUT /api/engineering/points/:id/haystack.
func (h *EngineeringHandler) SetPointMarkers(c *gin.Context) {
	h.setMarkers(c, engineering.SetPointMarkers)
}

// SetMachineMarkers sets a machine's own Haystack markers (admin).
// PUT /api/engineering/machines/:id/haystack.
func (h *EngineeringHandler) SetMachineMarkers(c *gin.Context) {
	h.setMarkers(c, engineering.SetMachineMarkers)
}

func (h *EngineeringHandler) setMarkers(c *gin.Context, set func(ctx context.Context, db *sql.DB, org, id int, ms []string) error) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var req MarkersRequest
	if err = c.ShouldBindJSON(&req); err != nil || !engineering.ValidMarkers(req.Markers) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "markers are Haystack tag names (\"-name\" removes a mapped one)"})
		return
	}
	if err = set(c.Request.Context(), h.DB, org, id, req.Markers); err != nil {
		engFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "markers": req.Markers})
}

// HaystackAbout answers the Haystack "about" op.
// GET /api/haystack/about.
func (h *EngineeringHandler) HaystackAbout(c *gin.Context) {
	if _, ok := h.org(c); !ok {
		return
	}
	sendGrid(c, hs.NewGrid(hs.Dict{"ver": "3.0"}, []hs.Dict{{
		"haystackVersion": "4.0", "productName": "OpenEdge", "vendorName": "OpenEdge",
		"serverName": "openedge", "tz": "UTC",
		"moduleName": "engineering", "productUri": hs.Uri("https://github.com/inferis995/openedge"),
	}}), "")
}

// HaystackRead answers the Haystack "read" op by filter: the entities the
// filter matches (all of them without one), at most limit.
// GET /api/haystack/read?filter=equip and ahu&limit=100.
func (h *EngineeringHandler) HaystackRead(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	rows, ok := h.haystackRows(c, org)
	if !ok {
		return
	}
	if n, err := strconv.Atoi(c.Query("limit")); err == nil && n > 0 && n < len(rows) {
		rows = rows[:n]
	}
	sendGrid(c, hs.NewGrid(hs.Dict{"ver": "3.0"}, rows), "")
}

// ---- Bulk rename, retag, delete -----------------------------------------------------

// PreviewRename answers what a rename or retag would do.
// POST /api/engineering/rename/preview.
func (h *EngineeringHandler) PreviewRename(c *gin.Context) { h.rename(c, false) }

// ApplyRename renames or retags (admin).
// POST /api/engineering/rename/apply.
func (h *EngineeringHandler) ApplyRename(c *gin.Context) { h.rename(c, true) }

func (h *EngineeringHandler) rename(c *gin.Context, apply bool) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req engineering.Rename
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	p, err := engineering.PlanRename(ctx, h.DB, org, &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if apply && p.Update > 0 {
		if err = engineering.ApplyRename(ctx, h.DB, org, p, username(c)); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "preview": p})
			return
		}
		h.reload(p.Gateways)
	}
	c.JSON(http.StatusOK, p)
}

// PreviewDelete lists what a delete would remove.
// POST /api/engineering/delete/preview.
func (h *EngineeringHandler) PreviewDelete(c *gin.Context) { h.del(c, false) }

// ApplyDelete deletes what the preview listed, given its count in expect
// (admin).
// POST /api/engineering/delete/apply.
func (h *EngineeringHandler) ApplyDelete(c *gin.Context) { h.del(c, true) }

func (h *EngineeringHandler) del(c *gin.Context, apply bool) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var req engineering.Delete
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	p, err := engineering.PlanDelete(ctx, h.DB, org, &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if apply {
		if err = engineering.ApplyDelete(ctx, h.DB, org, &req, p, username(c)); err != nil {
			if !heldBack(c, err) {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "count": p.Count})
			}
			return
		}
		h.reload(p.Gateways)
	}
	c.JSON(http.StatusOK, p)
}

// Runs lists the last operations applied.
// GET /api/engineering/runs.
func (h *EngineeringHandler) Runs(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	runs, err := engineering.ListRuns(c.Request.Context(), h.DB, org, 50)
	if err != nil {
		engFail(c, err)
		return
	}
	c.JSON(http.StatusOK, runs)
}
