package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// OTAssetsHandler serves the OT asset inventory, its vulnerabilities and
// the zones and conduits of the Sicurezza OT pack (docs/modules/OT_ASSETS.md) under
// /api/ot-assets and /api/ot-zones.
//
// Who writes is decided like in the Assessment module: an administrator, or
// an assessor assigned to the organization (AssessmentOrgContext lets it in
// and makes it an assessor there and nothing more); everybody else in the
// organization reads.
type OTAssetsHandler struct {
	Store   *otassets.Store
	Access  *assessment.Store
	Reports *reports.Service
	// Publish asks a driver for its identify step (nil: no broker).
	Publish func(topic string, payload interface{}) error
	// Client is the outbound HTTP client of the advisory feeds (the
	// outbound policy's).
	Client func() *http.Client
}

func (h *OTAssetsHandler) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, otassets.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "only an administrator or an assessor assigned to this organization may do this", "code": "ot_read_only"})
	case errors.Is(err, otassets.ErrTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "the file is too large"})
	case errors.Is(err, otassets.ErrTooSoon):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "the identify step of this gateway was asked less than a minute ago"})
	default:
		if cfError(c, err) {
			return
		}
		storeError(c, err, otassets.ErrNotFound, otassets.IsValidation)
	}
}

func (h *OTAssetsHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

func (h *OTAssetsHandler) ctx(c *gin.Context) (int, *otassets.Actor, bool) {
	org, ok := orgOf(c)
	if !ok {
		return 0, nil, false
	}
	m := claimsOf(c)
	a := &assessment.Actor{}
	if m != nil {
		if f, ok := m["user_id"].(float64); ok {
			a.UserID = int(f)
		}
		a.Username, _ = m["username"].(string)
		a.Role, _ = m["role"].(string)
	}
	var home *int
	if o, ok := middleware.OrgIDFromJWT(c); ok {
		home = &o
	}
	if err := h.Access.Access(c.Request.Context(), org, a, home); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return 0, nil, false
	}
	return org, &otassets.Actor{UserID: a.UserID, Username: a.Username, Name: a.Username, Role: a.Role, Writer: a.Writer}, true
}

func (h *OTAssetsHandler) withID(c *gin.Context, name string) (int, int64, *otassets.Actor, bool) {
	org, a, ok := h.ctx(c)
	if !ok {
		return 0, 0, nil, false
	}
	id, ok := id64(c, name)
	return org, id, a, ok
}

// Me GET /api/ot-assets/me: whether the caller writes in the organization.
func (h *OTAssetsHandler) Me(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"org_id": org, "writer": a.Writer, "role": a.Role})
}

// ---- assets -----------------------------------------------------------------

func qInt(c *gin.Context, k string) int {
	n, _ := strconv.Atoi(c.Query(k))
	return n
}

func qInt64(c *gin.Context, k string) int64 {
	n, _ := strconv.ParseInt(c.Query(k), 10, 64)
	return n
}

func qBool(c *gin.Context, k string) bool {
	v := strings.ToLower(c.Query(k))
	return v == "1" || v == "true" || v == "yes"
}

func assetFilter(c *gin.Context) otassets.ListFilter {
	f := otassets.ListFilter{Q: c.Query("q"), Role: c.Query("role"), ZoneID: qInt64(c, "zone_id"), NoZone: qBool(c, "no_zone"),
		Lifecycle: c.Query("lifecycle"), Source: c.Query("source"), SiteID: qInt(c, "site_id"), MinCritical: qInt(c, "min_criticality"),
		Vulnerable: qBool(c, "vulnerable"), Pending: qBool(c, "pending"), Limit: qInt(c, "limit"), Offset: qInt(c, "offset")}
	return f
}

func (h *OTAssetsHandler) visible(c *gin.Context, org int, a *otassets.Asset) {
	if len(a.Custom) == 0 {
		return
	}
	defs, err := customfields.For(h.Store.DB).Definitions(c.Request.Context(), org, otassets.EntityAsset, false)
	if err != nil {
		a.Custom = map[string]interface{}{}
		return
	}
	a.Custom = customfields.Visible(defs, cfRole(c), a.Custom)
}

// List GET /api/ot-assets?q=&role=&zone_id=&no_zone=&lifecycle=&source=&site_id=&min_criticality=&vulnerable=&pending=&limit=&offset=.
func (h *OTAssetsHandler) List(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	filter := assetFilter(c)
	list, total, err := h.Store.List(c.Request.Context(), org, &filter)
	if err != nil {
		h.fail(c, err)
		return
	}
	for i := range list {
		h.visible(c, org, &list[i])
	}
	c.JSON(http.StatusOK, gin.H{"assets": list, "total": total})
}

// Get GET /api/ot-assets/:id: the asset, its sources, files, flows and vulnerabilities.
func (h *OTAssetsHandler) Get(c *gin.Context) {
	org, id, _, ok := h.withID(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	a, err := h.Store.Get(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.visible(c, org, a)
	sources, err := h.Store.Sources(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	files, err := h.Store.Files(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	flows, err := h.Store.Flows(ctx, org, otassets.FlowFilter{AssetID: id, Limit: 500})
	if err != nil {
		h.fail(c, err)
		return
	}
	matches, err := h.Store.Matches(ctx, org, otassets.MatchFilter{AssetID: id})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"asset": a, "sources": sources, "files": files, "flows": flows, "vulnerabilities": matches})
}

// Create POST /api/ot-assets.
func (h *OTAssetsHandler) Create(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in otassets.AssetInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	x, err := h.Store.Create(c.Request.Context(), org, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.create", map[string]interface{}{"org_id": org, "asset_id": x.ID, "name": x.Name})
	c.JSON(http.StatusCreated, x)
}

// Update PUT /api/ot-assets/:id: the fields given are set and locked.
func (h *OTAssetsHandler) Update(c *gin.Context) {
	org, id, a, ok := h.withID(c, "id")
	if !ok {
		return
	}
	var in otassets.AssetInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	x, err := h.Store.Update(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.update", map[string]interface{}{"org_id": org, "asset_id": id})
	c.JSON(http.StatusOK, x)
}

// Delete DELETE /api/ot-assets/:id.
func (h *OTAssetsHandler) Delete(c *gin.Context) {
	org, id, a, ok := h.withID(c, "id")
	if !ok {
		return
	}
	if err := h.Store.Delete(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.delete", map[string]interface{}{"org_id": org, "asset_id": id})
	c.Status(http.StatusNoContent)
}

// Resolve POST /api/ot-assets/:id/resolve {field, source, action accept|dismiss|unlock}.
func (h *OTAssetsHandler) Resolve(c *gin.Context) {
	org, id, a, ok := h.withID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Field  string `json:"field"`
		Source string `json:"source"`
		Action string `json:"action"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Field == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "{field, source, action: accept|dismiss|unlock}"})
		return
	}
	x, err := h.Store.Resolve(c.Request.Context(), org, id, in.Field, in.Source, in.Action, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.resolve", map[string]interface{}{"org_id": org, "asset_id": id, "field": in.Field, "action": in.Action, "source": in.Source})
	c.JSON(http.StatusOK, x)
}

// AddFile POST /api/ot-assets/:id/files (multipart file, note).
func (h *OTAssetsHandler) AddFile(c *gin.Context) {
	org, id, a, ok := h.withID(c, "id")
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, otassets.MaxFileBytes+(1<<20))
	fh, err := c.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			h.fail(c, otassets.ErrTooLarge)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "a file is required (multipart field \"file\")"})
		return
	}
	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the file could not be read"})
		return
	}
	defer func() { _ = f.Close() }()
	data, err := otassets.ReadAllLimited(f, otassets.MaxFileBytes)
	if err != nil {
		h.fail(c, err)
		return
	}
	x, err := h.Store.AddFile(c.Request.Context(), org, id, fh.Filename, c.PostForm("note"), data, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.file.add", map[string]interface{}{"org_id": org, "asset_id": id, "file_id": x.ID, "sha256": x.SHA256})
	c.JSON(http.StatusCreated, x)
}

// GetFile GET /api/ot-assets/:id/files/:fid.
func (h *OTAssetsHandler) GetFile(c *gin.Context) {
	org, id, _, ok := h.withID(c, "id")
	if !ok {
		return
	}
	fid, ok := id64(c, "fid")
	if !ok {
		return
	}
	f, data, err := h.Store.GetFile(c.Request.Context(), org, id, fid)
	if err != nil {
		h.fail(c, err)
		return
	}
	disp := "attachment"
	if strings.HasPrefix(f.ContentType, "image/") || f.ContentType == "application/pdf" {
		disp = "inline"
	}
	c.Header("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, f.Filename))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	c.Data(http.StatusOK, f.ContentType, data)
}

// DeleteFile DELETE /api/ot-assets/:id/files/:fid.
func (h *OTAssetsHandler) DeleteFile(c *gin.Context) {
	org, id, a, ok := h.withID(c, "id")
	if !ok {
		return
	}
	fid, ok := id64(c, "fid")
	if !ok {
		return
	}
	if err := h.Store.DeleteFile(c.Request.Context(), org, id, fid, a); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Export GET /api/ot-assets/export.csv?lang=it|en (the list's filters apply).
func (h *OTAssetsHandler) Export(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	f := assetFilter(c)
	f.Limit = 5000
	list, _, err := h.Store.List(c.Request.Context(), org, &f)
	if err != nil {
		h.fail(c, err)
		return
	}
	it := c.Query("lang") != "en"
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	w := csvsafe.NewWriter(&buf)
	if it {
		w.Comma = ';'
	}
	_ = w.Write([]string{"id", "name", "role", "vendor", "model", "product_family", "order_number", "firmware_version", "hardware_version",
		"serial", "ip", "mac", "hostname", "protocols", "ports", "zone", "site", "area", "line", "criticality", "lifecycle", "end_of_support",
		"owner", "gateway", "sources", "vulnerabilities", "kev", "exposure", "last_seen", "notes"})
	for i := range list {
		a := &list[i]
		ports := make([]string, 0, len(a.Ports))
		for _, p := range a.Ports {
			ports = append(ports, fmt.Sprintf("%d/%s", p.Port, p.Transport))
		}
		eos, seen := "", ""
		if a.EndOfSupport != nil {
			eos = *a.EndOfSupport
		}
		if a.LastSeen != nil {
			seen = a.LastSeen.UTC().Format(time.RFC3339)
		}
		kev := ""
		if a.KEV {
			kev = "KEV"
		}
		_ = w.Write([]string{strconv.FormatInt(a.ID, 10), a.Name, a.Role, a.Vendor, a.Model, a.ProductFamily, a.OrderNumber, a.FirmwareVersion,
			a.HardwareVersion, a.Serial, a.IP, a.MAC, a.Hostname, strings.Join(a.Protocols, ","), strings.Join(ports, ","), a.ZoneName,
			a.SiteName, a.AreaName, a.Line, strconv.Itoa(a.Criticality), a.Lifecycle, eos, a.OwnerName, a.GatewayName,
			strings.Join(a.SourceNames, ","), strconv.Itoa(a.Vulns + a.Suggested), kev, strconv.FormatFloat(a.Exposure, 'f', 1, 64), seen, a.Notes})
	}
	w.Flush()
	c.Header("Content-Disposition", `attachment; filename="ot-assets.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
}

// Options GET /api/ot-assets/options: what an asset can be linked to — the
// organization's sites, areas, gateways, maintenance assets, machines,
// zones and people — for the pickers (an assessor working in the
// organization does not reach those modules' own routes).
func (h *OTAssetsHandler) Options(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	type opt struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Parent int64  `json:"parent,omitempty"`
		Kind   string `json:"kind,omitempty"`
	}
	read := func(q string) []opt {
		out := []opt{}
		rows, err := h.Store.DB.QueryContext(ctx, q, org)
		if err != nil {
			return out
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var o opt
			if rows.Scan(&o.ID, &o.Name, &o.Parent, &o.Kind) == nil {
				out = append(out, o)
			}
		}
		return out
	}
	people, _ := h.Access.People(ctx, org)
	plant := plantscope.From(c) // the rows are no more than a name
	c.JSON(http.StatusOK, gin.H{
		"sites":       read(`SELECT id, name, 0, '' FROM sites WHERE org_id = $1 ORDER BY name`),
		"areas":       read(`SELECT a.id, a.name, a.site_id, '' FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 ORDER BY a.name`),
		"gateways":    read(`SELECT g.id, g.name, a.id, g.driver_type FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 ORDER BY g.name`),
		"cmms_assets": read(`SELECT x.id, x.code || ' · ' || x.name, 0, x.kind FROM cmms_assets x LEFT JOIN assets a ON a.id = x.machine_id
			WHERE x.org_id = $1 AND ` + plant.Row("a.area_id", "", "a.state_tag_id") + ` ORDER BY x.code`),
		"machines":    read(`SELECT id, name, 0, '' FROM assets WHERE org_id = $1 AND ` + plant.Row("area_id", "", "state_tag_id") + ` ORDER BY name`),
		"zones":       read(`SELECT id, name, sl_target, '' FROM ot_zones WHERE org_id = $1 ORDER BY name`),
		"people":      people,
		"roles":       otassets.Roles,
	})
}

// Sync POST /api/ot-assets/sync: what OpenEdge knows of its gateways and
// devices, merged into the inventory.
func (h *OTAssetsHandler) Sync(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	if !a.Writer {
		h.fail(c, otassets.ErrForbidden)
		return
	}
	st, err := h.Store.Sync(c.Request.Context(), org, a.Username)
	if err != nil {
		h.fail(c, err)
		return
	}
	if _, err := h.Store.RunMatching(c.Request.Context(), org); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.sync", map[string]interface{}{"org_id": org, "created": st.Created, "updated": st.Updated})
	c.JSON(http.StatusOK, st)
}

// namedFile is an uploaded file.
type namedFile struct {
	Name string
	Data []byte
}

// uploads reads the files of a request: multipart (fields "file" and
// "files"), or JSON {"filename", "content"} / {"files": [{"filename", "content"}]}
// (what the CLI and the MCP server send). max bounds each file.
func uploads(c *gin.Context, maxEach, maxTotal int64) ([]namedFile, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxTotal+(1<<20))
	ct := c.GetHeader("Content-Type")
	var out []namedFile
	if strings.HasPrefix(ct, "multipart/") {
		form, err := c.MultipartForm()
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return nil, otassets.ErrTooLarge
			}
			return nil, fmt.Errorf("multipart: %v", err)
		}
		for _, field := range []string{"file", "files"} {
			for _, fh := range form.File[field] {
				f, err := fh.Open()
				if err != nil {
					return nil, err
				}
				data, err := otassets.ReadAllLimited(f, maxEach)
				_ = f.Close()
				if err != nil {
					return nil, err
				}
				out = append(out, namedFile{Name: fh.Filename, Data: data})
			}
		}
		return out, nil
	}
	raw, err := otassets.ReadAllLimited(c.Request.Body, maxTotal)
	if err != nil {
		return nil, err
	}
	var in struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
		Files    []struct {
			Filename string `json:"filename"`
			Content  string `json:"content"`
		} `json:"files"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil, fmt.Errorf("send multipart files, or JSON {filename, content} or {files: [{filename, content}]}")
	}
	if in.Content != "" {
		out = append(out, namedFile{Name: in.Filename, Data: []byte(in.Content)})
	}
	for _, f := range in.Files {
		out = append(out, namedFile{Name: f.Filename, Data: []byte(f.Content)})
	}
	for _, f := range out {
		if int64(len(f.Data)) > maxEach {
			return nil, otassets.ErrTooLarge
		}
	}
	return out, nil
}

func (h *OTAssetsHandler) uploadErr(c *gin.Context, err error) {
	if errors.Is(err, otassets.ErrTooLarge) {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
}

// PreviewImport POST /api/ot-assets/import/preview: a CSV/XLSX file, its
// first rows and the suggested mapping.
func (h *OTAssetsHandler) PreviewImport(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	files, err := uploads(c, otassets.MaxImportBytes, otassets.MaxImportBytes)
	if err != nil {
		h.uploadErr(c, err)
		return
	}
	if len(files) != 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "one CSV or XLSX file"})
		return
	}
	p, err := h.Store.PreviewImport(c.Request.Context(), org, files[0].Name, files[0].Data, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

// CommitImport POST /api/ot-assets/import/:iid/commit {mapping, overwrite_locked}.
func (h *OTAssetsHandler) CommitImport(c *gin.Context) {
	org, id, a, ok := h.withID(c, "iid")
	if !ok {
		return
	}
	var in otassets.CommitInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	st, err := h.Store.CommitImport(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	if _, err := h.Store.RunMatching(c.Request.Context(), org); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.import", map[string]interface{}{"org_id": org, "import_id": id, "kind": "csv", "created": st.Created, "updated": st.Updated})
	c.JSON(http.StatusOK, st)
}

// MaxZeekBytes bounds the logs of one Zeek import.
const MaxZeekBytes = 512 << 20

// ImportZeek POST /api/ot-assets/import/zeek: Zeek/ICSNPP logs (multipart
// files, TSV or JSON, gzip or not); include_public=true keeps the hosts
// outside the private ranges.
func (h *OTAssetsHandler) ImportZeek(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	if !a.Writer {
		h.fail(c, otassets.ErrForbidden)
		return
	}
	files, err := uploads(c, MaxZeekBytes, MaxZeekBytes)
	if err != nil {
		h.uploadErr(c, err)
		return
	}
	in := make([]otassets.ZeekFile, 0, len(files))
	for _, f := range files {
		in = append(in, otassets.ZeekFile{Name: f.Name, R: bytes.NewReader(f.Data)})
	}
	include := qBool(c, "include_public") || c.PostForm("include_public") == "true"
	st, err := h.Store.ImportZeek(c.Request.Context(), org, in, include, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	if _, err := h.Store.RunMatching(c.Request.Context(), org); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.import", map[string]interface{}{"org_id": org, "import_id": st.ImportID, "kind": "zeek", "hosts": st.Hosts, "flows": st.Flows})
	c.JSON(http.StatusOK, st)
}

// Imports GET /api/ot-assets/imports.
func (h *OTAssetsHandler) Imports(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Imports(c.Request.Context(), org, qInt(c, "limit"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Flows GET /api/ot-assets/flows?asset_id=&zone_id=&service=&limit=.
func (h *OTAssetsHandler) Flows(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Flows(c.Request.Context(), org, otassets.FlowFilter{AssetID: qInt64(c, "asset_id"), ZoneID: qInt64(c, "zone_id"),
		Service: c.Query("service"), Limit: qInt(c, "limit")})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ---- identify -----------------------------------------------------------------

// Identify GET /api/ot-assets/identify: the gateways and their identify step.
func (h *OTAssetsHandler) Identify(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.IdentifyGateways(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SetIdentify PUT /api/ot-assets/identify/:gateway_id {enabled, interval_hours}.
func (h *OTAssetsHandler) SetIdentify(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	gw, ok := intParam(c, "gateway_id")
	if !ok {
		return
	}
	var in struct {
		Enabled       bool `json:"enabled"`
		IntervalHours int  `json:"interval_hours"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "{enabled, interval_hours}"})
		return
	}
	if err := h.Store.SetIdentify(c.Request.Context(), org, gw, in.Enabled, in.IntervalHours, a); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.identify.settings", map[string]interface{}{"org_id": org, "gateway_id": gw, "enabled": in.Enabled})
	c.JSON(http.StatusOK, gin.H{"gateway_id": gw, "enabled": in.Enabled})
}

// RunIdentify POST /api/ot-assets/identify/:gateway_id/run: asks the
// gateway's driver for its identify step (on for the gateway, at most once
// a minute); the inventory takes the result at its next sync.
func (h *OTAssetsHandler) RunIdentify(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	gw, ok := intParam(c, "gateway_id")
	if !ok {
		return
	}
	if err := h.Store.RequestIdentify(c.Request.Context(), org, gw, a); err != nil {
		h.fail(c, err)
		return
	}
	if h.Publish == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}
	if err := h.Publish(otident.Topic(gw), "{}"); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to reach the driver"})
		return
	}
	h.audit(c, "ot_asset.identify.request", map[string]interface{}{"org_id": org, "gateway_id": gw})
	c.JSON(http.StatusAccepted, gin.H{"status": "requested"})
}

// ---- vulnerabilities ----------------------------------------------------------

// Advisories GET /api/ot-assets/advisories.
func (h *OTAssetsHandler) Advisories(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Advisories(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	kev, _ := h.Store.KEVCount(c.Request.Context(), org)
	c.JSON(http.StatusOK, gin.H{"advisories": list, "kev": kev})
}

// Advisory GET /api/ot-assets/advisories/:aid.
func (h *OTAssetsHandler) Advisory(c *gin.Context) {
	org, id, _, ok := h.withID(c, "aid")
	if !ok {
		return
	}
	a, err := h.Store.Advisory(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, a)
}

// ImportAdvisories POST /api/ot-assets/advisories: CSAF 2.0 documents (or
// CISA's KEV catalog) as multipart files, as JSON {filename, content} /
// {files: […]}, or the CSAF document itself as the body.
func (h *OTAssetsHandler) ImportAdvisories(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var files []namedFile
	if strings.HasPrefix(c.GetHeader("Content-Type"), "multipart/") {
		var err error
		if files, err = uploads(c, otassets.MaxCSAFBytes, 4*otassets.MaxCSAFBytes); err != nil {
			h.uploadErr(c, err)
			return
		}
	} else {
		raw, err := otassets.ReadAllLimited(c.Request.Body, otassets.MaxCSAFBytes)
		if err != nil {
			h.fail(c, err)
			return
		}
		if otassets.IsCSAF(raw) {
			files = []namedFile{{Name: "advisory.json", Data: raw}}
		} else if _, isKEV := otassets.ParseKEV(raw); isKEV {
			files = []namedFile{{Name: "kev.json", Data: raw}}
		} else {
			c.Request.Body = io.NopCloser(bytes.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			if files, err = uploads(c, otassets.MaxCSAFBytes, otassets.MaxCSAFBytes); err != nil {
				h.uploadErr(c, err)
				return
			}
		}
	}
	if len(files) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no document"})
		return
	}
	out := []otassets.ImportResult{}
	errs := []string{}
	for _, f := range files {
		r, err := h.Store.ImportAdvisory(c.Request.Context(), org, f.Data, "file", "", a)
		if err != nil {
			if errors.Is(err, otassets.ErrForbidden) {
				h.fail(c, err)
				return
			}
			errs = append(errs, f.Name+": "+err.Error())
			continue
		}
		out = append(out, *r)
		h.audit(c, "ot_asset.advisory.import", map[string]interface{}{"org_id": org, "kind": r.Kind, "tracking_id": r.TrackingID,
			"vulnerabilities": r.Vulns, "matches": r.Matches})
	}
	status := http.StatusOK
	if len(out) == 0 {
		status = http.StatusBadRequest
	}
	c.JSON(status, gin.H{"imported": out, "errors": errs})
}

// DeleteAdvisory DELETE /api/ot-assets/advisories/:aid.
func (h *OTAssetsHandler) DeleteAdvisory(c *gin.Context) {
	org, id, a, ok := h.withID(c, "aid")
	if !ok {
		return
	}
	if err := h.Store.DeleteAdvisory(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.advisory.delete", map[string]interface{}{"org_id": org, "advisory_id": id})
	c.Status(http.StatusNoContent)
}

// Vulnerabilities GET /api/ot-assets/vulnerabilities?status=&asset_id=&zone_id=&advisory_id=&min_confidence=&kev=.
func (h *OTAssetsHandler) Vulnerabilities(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Matches(c.Request.Context(), org, otassets.MatchFilter{Status: c.Query("status"), AssetID: qInt64(c, "asset_id"),
		ZoneID: qInt64(c, "zone_id"), AdvisoryID: qInt64(c, "advisory_id"), MinConfidence: qInt(c, "min_confidence"), KEV: qBool(c, "kev"),
		Limit: qInt(c, "limit")})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Match POST /api/ot-assets/vulnerabilities/match: the matching again.
func (h *OTAssetsHandler) Match(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	if !a.Writer {
		h.fail(c, otassets.ErrForbidden)
		return
	}
	r, err := h.Store.RunMatching(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}

// Decide PUT /api/ot-assets/vulnerabilities/:mid {status confirmed|dismissed|suggested, note}.
func (h *OTAssetsHandler) Decide(c *gin.Context) {
	org, id, a, ok := h.withID(c, "mid")
	if !ok {
		return
	}
	var in struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "{status, note}"})
		return
	}
	m, err := h.Store.Decide(c.Request.Context(), org, id, in.Status, in.Note, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.vulnerability.decide", map[string]interface{}{"org_id": org, "match_id": id, "status": in.Status, "cve": m.CVE, "asset_id": m.AssetID})
	c.JSON(http.StatusOK, m)
}

// CreateAction POST /api/ot-assets/vulnerabilities/:mid/action {owner_id, due_at}.
func (h *OTAssetsHandler) CreateAction(c *gin.Context) {
	org, id, a, ok := h.withID(c, "mid")
	if !ok {
		return
	}
	var in otassets.ActionInput
	_ = c.ShouldBindJSON(&in)
	aid, created, err := h.Store.CreateAction(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	x, err := h.Access.GetAction(c.Request.Context(), org, aid)
	if err != nil {
		h.fail(c, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		h.audit(c, "ot_asset.vulnerability.action", map[string]interface{}{"org_id": org, "match_id": id, "action_id": aid})
	}
	c.JSON(status, x)
}

// People GET /api/ot-assets/people: who an action or an asset can be given to.
func (h *OTAssetsHandler) People(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Access.People(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ---- feeds -------------------------------------------------------------------

// Feeds GET /api/ot-assets/feeds.
func (h *OTAssetsHandler) Feeds(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Feeds(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveFeed POST /api/ot-assets/feeds, PUT /api/ot-assets/feeds/:fid {name, url, enabled}.
func (h *OTAssetsHandler) SaveFeed(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var id int64
	if c.Param("fid") != "" {
		if id, ok = id64(c, "fid"); !ok {
			return
		}
	}
	var in otassets.FeedInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "{name, url, enabled}"})
		return
	}
	f, err := h.Store.SaveFeed(c.Request.Context(), org, id, &in, netguard.ValidateURL, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.feed.save", map[string]interface{}{"org_id": org, "feed_id": f.ID, "url": f.URL, "enabled": f.Enabled})
	if id == 0 {
		c.JSON(http.StatusCreated, f)
		return
	}
	c.JSON(http.StatusOK, f)
}

// DeleteFeed DELETE /api/ot-assets/feeds/:fid.
func (h *OTAssetsHandler) DeleteFeed(c *gin.Context) {
	org, id, a, ok := h.withID(c, "fid")
	if !ok {
		return
	}
	if err := h.Store.DeleteFeed(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// FetchFeed POST /api/ot-assets/feeds/:fid/fetch: reads the feed now,
// through the outbound policy.
func (h *OTAssetsHandler) FetchFeed(c *gin.Context) {
	org, id, a, ok := h.withID(c, "fid")
	if !ok {
		return
	}
	client := netguard.NewClient(60 * time.Second)
	if h.Client != nil {
		client = h.Client()
	}
	r, err := h.Store.Fetch(c.Request.Context(), org, id, client, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "ot_asset.feed.fetch", map[string]interface{}{"org_id": org, "feed_id": id, "documents": r.Documents, "imported": len(r.Imported)})
	c.JSON(http.StatusOK, r)
}

// ---- report ------------------------------------------------------------------

func (h *OTAssetsHandler) svc() *reports.Service {
	if h.Reports != nil {
		return h.Reports
	}
	return &reports.Service{DB: h.Store.DB, Store: &reports.Store{DB: h.Store.DB}}
}

func (h *OTAssetsHandler) generate(c *gin.Context, org int, lang string, formats []string) (*reports.Generated, error) {
	d := reports.ShippedTemplates[otassets.TemplateInventory]
	def := d
	def.Language = lang
	def.Title = map[string]string{"it": "Inventario asset OT, vulnerabilità e zone", "en": "OT asset inventory, vulnerabilities and zones"}[lang]
	def.Sections = make([]reports.Section, len(d.Sections))
	copy(def.Sections, d.Sections)
	titles := map[string][2]string{otassets.SectionInventory: {"Inventario degli asset", "Asset inventory"},
		otassets.SectionVulnZones: {"Vulnerabilità per zona", "Vulnerabilities by zone"},
		otassets.SectionZones:     {"Zone, condotti e conformità", "Zones, conduits and conformance"}}
	for i := range def.Sections {
		if t, ok := titles[def.Sections[i].Type]; ok {
			def.Sections[i].Title = t[0]
			if lang == "en" {
				def.Sections[i].Title = t[1]
			}
		}
	}
	ctx := c.Request.Context()
	svc := h.svc()
	loc, err := svc.Zone(ctx, org, "", &def)
	if err != nil {
		loc = time.UTC
	}
	to := time.Now()
	return svc.Generate(ctx, org, &def, reports.PeriodCustom, to.Add(-time.Hour), to, loc, formats)
}

// Report GET /api/ot-assets/report.pdf?lang=it|en&format=pdf|xlsx: the
// inventory, the vulnerabilities by zone, the zones and conduits.
func (h *OTAssetsHandler) Report(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	lang := langOf(c, "it")
	format := c.DefaultQuery("format", "pdf")
	if format != "pdf" && format != "xlsx" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "format: pdf or xlsx"})
		return
	}
	g, err := h.generate(c, org, lang, []string{format})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	sendReportFile(c, "ot-assets."+format, format, g.Files[format])
}

// ArchiveReport POST /api/ot-assets/report {lang, formats}: into the report
// archive with a signed link (what the CLI and the MCP server hand on).
func (h *OTAssetsHandler) ArchiveReport(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	if !a.Writer {
		h.fail(c, otassets.ErrForbidden)
		return
	}
	var in struct {
		Lang    string   `json:"lang"`
		Formats []string `json:"formats"`
	}
	_ = c.ShouldBindJSON(&in)
	if in.Lang != "en" {
		in.Lang = "it"
	}
	if len(in.Formats) == 0 {
		in.Formats = []string{"pdf"}
	}
	for _, f := range in.Formats {
		if f != "pdf" && f != "xlsx" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "formats: pdf, xlsx"})
			return
		}
	}
	g, err := h.generate(c, org, in.Lang, in.Formats)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	ctx := c.Request.Context()
	svc := h.svc()
	aid, err := svc.ArchiveRecord(ctx, org, g.Doc.Title, g.Doc.From, g.Doc.To, g, a.Username)
	if err != nil {
		h.fail(c, err)
		return
	}
	links := map[string]string{}
	sizes := map[string]int{}
	for f, data := range g.Files {
		sizes[f] = len(data)
		if path, _, err := svc.Link(ctx, org, aid, f, 24*time.Hour); err == nil {
			links[f] = path
		}
	}
	h.audit(c, "report.generate", map[string]interface{}{"org_id": org, "template": otassets.TemplateInventory, "archive_id": aid})
	c.JSON(http.StatusCreated, gin.H{"archive_id": aid, "language": in.Lang, "files": sizes, "links": links,
		"download": fmt.Sprintf("/api/reports/archive/%d/files/{format}", aid)})
}
