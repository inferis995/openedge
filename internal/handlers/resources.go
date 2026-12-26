// Package handlers — the module resources (docs/modules/RESOURCES.md): the
// resources a site books, made ready before each booking, their bookings
// and the systems those are read from, the services charged. The logic is
// in internal/resources.
package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/resources"
)

// ResourcesHandler serves /api/resources.
type ResourcesHandler struct {
	Store *resources.Store
	// Kick has the resources commanded now (after an override, or a booking
	// saved).
	Kick func()
}

func (h *ResourcesHandler) fail(c *gin.Context, err error) {
	storeError(c, err, resources.ErrNotFound, resources.IsValidation)
}

func (h *ResourcesHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

func (h *ResourcesHandler) kick() {
	if h.Kick != nil {
		h.Kick()
	}
}

// errAnswered ends a request that has had its answer.
var errAnswered = errors.New("answered")

// answer sends what a store reads for the organization.
func answer[T any](c *gin.Context, get func(ctx context.Context, org int) (T, error), fail func(*gin.Context, error)) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	v, err := get(c.Request.Context(), org)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

// remove deletes the row named by the path.
func (h *ResourcesHandler) remove(c *gin.Context, action, what string, del func(ctx context.Context, org, id int) error) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := del(c.Request.Context(), org, id); err != nil {
		if !errors.Is(err, errAnswered) {
			h.fail(c, err)
		}
		return
	}
	h.audit(c, action, map[string]interface{}{"org_id": org, what: id})
	c.Status(http.StatusNoContent)
}

// ── settings and services ───────────────────────────────────────────────

// GetSettings GET /api/resources/settings.
func (h *ResourcesHandler) GetSettings(c *gin.Context) { answer(c, h.Store.GetSettings, h.fail) }

// PutSettings PUT /api/resources/settings.
func (h *ResourcesHandler) PutSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s := resources.DefaultSettings()
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.PutSettings(c.Request.Context(), org, &s); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "resources.settings", map[string]interface{}{"org_id": org, "settings": s})
	h.kick()
	c.JSON(http.StatusOK, s)
}

// ListServices GET /api/resources/services.
func (h *ResourcesHandler) ListServices(c *gin.Context) { answer(c, h.Store.ListServices, h.fail) }

// SaveService POST /api/resources/services, PUT /api/resources/services/:id.
func (h *ResourcesHandler) SaveService(c *gin.Context) {
	saveOne(c, h.Store.DB, &resources.Service{RunThresholdKW: resources.DefaultRunThresholdKW}, h.Store.SaveService, h.fail, "resources.service.save",
		func(org int, s *resources.Service) map[string]interface{} {
			return map[string]interface{}{"org_id": org, "service": s}
		})
}

// DeleteService DELETE /api/resources/services/:id.
func (h *ResourcesHandler) DeleteService(c *gin.Context) {
	h.remove(c, "resources.service.delete", "service_id", h.Store.DeleteService)
}

// ── resources ───────────────────────────────────────────────────────────

// ListResources GET /api/resources: the resources, the state each should be
// in now, the window it is in and its next one within a day.
func (h *ResourcesHandler) ListResources(c *gin.Context) {
	answer(c, func(ctx context.Context, org int) ([]resources.Status, error) {
		return h.Store.Overview(ctx, org, time.Now(), 24*time.Hour)
	}, h.fail)
}

// SaveResource POST /api/resources, PUT /api/resources/:id.
func (h *ResourcesHandler) SaveResource(c *gin.Context) {
	saveOne(c, h.Store.DB, &resources.Resource{Enabled: true, OnValue: 1}, h.saveResource, h.fail, "resources.save",
		func(org int, r *resources.Resource) map[string]interface{} {
			return map[string]interface{}{"org_id": org, "resource_id": r.ID, "code": r.Code, "command_tag_id": r.CommandTagID}
		})
}

// saveResource refuses a resource whose command tag needs an electronic
// signature for its writes (Compliance pack): the commands are sent with
// nobody to sign, so every one would be refused.
func (h *ResourcesHandler) saveResource(ctx context.Context, org, id int, r *resources.Resource) (*resources.Resource, error) {
	if r.CommandTagID != nil && Signatures.WriteNeedsSignature(ctx, org, *r.CommandTagID) {
		return nil, &resources.ValidationError{Msg: "writes to the command tag need an electronic signature (Compliance pack): the commands sent for the bookings cannot sign, choose another tag or take it out of the signed writes"}
	}
	out, err := h.Store.SaveResource(ctx, org, id, r)
	if err == nil {
		h.kick()
	}
	return out, err
}

// DeleteResource DELETE /api/resources/:id.
func (h *ResourcesHandler) DeleteResource(c *gin.Context) {
	h.remove(c, "resources.delete", "resource_id", h.Store.DeleteResource)
}

// SetMode PUT /api/resources/:id/mode {mode: auto|on|off, until?}: the
// override by hand, audited; the command goes at once.
func (h *ResourcesHandler) SetMode(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Mode  string     `json:"mode"`
		Until *time.Time `json:"until"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	r, err := h.Store.SetMode(c.Request.Context(), org, id, body.Mode, body.Until, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "resources.mode", map[string]interface{}{"org_id": org, "resource_id": id, "code": r.Code, "mode": r.Mode, "until": r.ModeUntil})
	h.kick()
	c.JSON(http.StatusOK, r)
}

// Plan GET /api/resources/:id/plan?from=&to=: the resource's bookings,
// windows and commands (default from 6 hours ago to 24 hours ahead).
func (h *ResourcesHandler) Plan(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now.Add(-6*time.Hour), now.Add(24*time.Hour))
	if !ok {
		return
	}
	ctx := c.Request.Context()
	r, err := h.Store.GetResource(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	s, err := h.Store.GetSettings(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	plan, err := h.Store.Plan(ctx, org, r, &s, from, to, now)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, plan)
}

// Actions GET /api/resources/actions?resource_id=&from=&to=: the commands
// sent (default the last 24 hours), oldest first.
func (h *ResourcesHandler) Actions(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now.Add(-24*time.Hour), now.Add(time.Minute))
	if !ok {
		return
	}
	id := 0
	if v := c.Query("resource_id"); v != "" {
		var err error
		if id, err = strconv.Atoi(v); err != nil || id < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "resource_id is a resource's id"})
			return
		}
	}
	acts, err := h.Store.ListActions(c.Request.Context(), org, id, from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, acts)
}

// elsewhere is the codes of the resources that are not of the sites and areas
// the account is limited to: a booking names its resource by its code, which
// says nothing of where it is.
func (h *ResourcesHandler) elsewhere(c *gin.Context, org int) ([]string, error) {
	plant := plantscope.From(c)
	if !plant.Limited() {
		return nil, nil
	}
	ctx := c.Request.Context()
	list, err := h.Store.ListResources(ctx, org)
	if err != nil {
		return nil, err
	}
	ids := make([]int, len(list))
	for i := range list {
		ids[i] = list[i].ID
	}
	gone, err := plant.Elsewhere(ctx, "resources", ids...)
	if err != nil {
		return nil, err
	}
	var out []string
	for i := range list {
		if gone[list[i].ID] {
			out = append(out, list[i].Code)
		}
	}
	return out, nil
}

// mayBook reports whether the account may save a booking with these fields,
// and answers when not: saving one switches its resource on.
func (h *ResourcesHandler) mayBook(c *gin.Context, org int, rec resources.Record) bool {
	if !plantscope.From(c).Limited() {
		return true
	}
	about, err := h.Store.About(c.Request.Context(), org, rec)
	if err == nil && len(about) > 0 {
		var gone []string
		gone, err = h.elsewhere(c, org)
		if err == nil && slices.ContainsFunc(about, func(code string) bool { return slices.Contains(gone, code) }) {
			plantscope.RefuseOutside(c)
			return false
		}
	}
	if err != nil {
		h.fail(c, err)
	}
	return err == nil
}

// windowQuery reads from/to with defaults.
func windowQuery(c *gin.Context, from, to time.Time) (time.Time, time.Time, bool) {
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"from", &from}, {"to", &to}} {
		if s := c.Query(p.name); s != "" {
			t, err := parseHistoryTime(s)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": p.name + ": " + err.Error()})
				return from, to, false
			}
			*p.dst = t
		}
	}
	if !to.After(from) || to.Sub(from) > 400*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from must be before to, at most 400 days apart"})
		return from, to, false
	}
	return from, to, true
}

// ── bookings ────────────────────────────────────────────────────────────

// maxBookings is the longest list of bookings answered at once.
const maxBookings = 5000

// ListBookings GET /api/resources/bookings?from=&to=&resource=&customer=:
// the bookings that take their resource in the period (default from 3 hours
// ago to 24 hours ahead).
func (h *ResourcesHandler) ListBookings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now.Add(-3*time.Hour), now.Add(24*time.Hour))
	if !ok {
		return
	}
	not, err := h.elsewhere(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	out, err := h.Store.ListBookings(c.Request.Context(), org,
		&resources.BookingFilter{From: from, To: to, Resource: c.Query("resource"), Customer: c.Query("customer"), Not: not, Limit: maxBookings})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// Customers GET /api/resources/customers?from=&to=: the customers of the
// bookings of a period (default the last 90 days and the next 30), the last
// to book first.
func (h *ResourcesHandler) Customers(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now.AddDate(0, 0, -90), now.AddDate(0, 0, 30))
	if !ok {
		return
	}
	not, err := h.elsewhere(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	out, err := h.Store.Customers(c.Request.Context(), org, from, to, not)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// SaveBooking POST /api/resources/bookings, PUT /api/resources/bookings/:id:
// one booking by its fields ({resource, start, end, customer, …}). A POST
// that names a booking there (external_id), and a PUT, change the fields
// given; null empties one.
func (h *ResourcesHandler) SaveBooking(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	body, ok := readBody(c)
	if !ok {
		return
	}
	var obj map[string]interface{}
	if err := decodeNumbers(body, &obj); err != nil || obj == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the body is a booking: {resource, start, end, title, customer, people, …}"})
		return
	}
	ctx := c.Request.Context()
	if c.Param("id") != "" {
		id, ok := intParam(c, "id")
		if !ok {
			return
		}
		b, err := h.Store.GetBooking(ctx, org, int64(id))
		if err != nil {
			h.fail(c, err)
			return
		}
		obj[resources.FExternalID] = b.ExternalID
	}
	rec, err := resources.RecordOf(obj)
	if err != nil {
		h.fail(c, err)
		return
	}
	if !h.mayBook(c, org, rec) {
		return
	}
	b, err := h.Store.SaveBooking(ctx, org, rec, resources.Manual)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "resources.booking.save", map[string]interface{}{"org_id": org, "booking_id": b.ID, "external_id": b.ExternalID, "fields": rec})
	h.kick()
	code := http.StatusOK
	if b.New {
		code = http.StatusCreated
	}
	c.JSON(code, b)
}

// DeleteBooking DELETE /api/resources/bookings/:id.
func (h *ResourcesHandler) DeleteBooking(c *gin.Context) {
	h.remove(c, "resources.booking.delete", "booking_id", func(ctx context.Context, org, id int) error {
		b, err := h.Store.GetBooking(ctx, org, int64(id))
		if err != nil {
			return err
		}
		if !h.mayBook(c, org, resources.Record{resources.FExternalID: b.ExternalID}) {
			return errAnswered
		}
		err = h.Store.DeleteBooking(ctx, org, int64(id))
		if err == nil {
			h.kick()
		}
		return err
	})
}

// IngestBookings POST /api/resources/ingest/bookings (X-API-Key): one
// booking or an array of at most 1000, by their fields, from the system that
// keeps them; external_id names each one, the same one again updates it.
func (h *ResourcesHandler) IngestBookings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	body, ok := readBody(c)
	if !ok {
		return
	}
	var objs []map[string]interface{}
	if err := decodeNumbers(body, &objs); err != nil {
		var one map[string]interface{}
		if err := decodeNumbers(body, &one); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "a booking or an array of bookings"})
			return
		}
		objs = []map[string]interface{}{one}
	}
	if len(objs) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "at most 1000 bookings at a time"})
		return
	}
	recs := make([]resources.Record, 0, len(objs))
	for _, o := range objs {
		r, err := resources.RecordOf(o)
		if err != nil {
			h.fail(c, err)
			return
		}
		recs = append(recs, r)
	}
	res, err := h.Store.Import(c.Request.Context(), org, recs, &resources.Format{}, "api")
	h.imported(c, res, err)
}

// imported answers what an import did.
func (h *ResourcesHandler) imported(c *gin.Context, res *resources.ImportResult, err error) {
	if err != nil {
		h.fail(c, err)
		return
	}
	if res.Created+res.Updated > 0 {
		h.kick()
	}
	c.JSON(http.StatusOK, res)
}

// decodeNumbers reads one JSON value, its numbers as they are written: an
// identifier can be longer than a double holds.
func decodeNumbers(doc []byte, v interface{}) error {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("something follows the value")
	}
	return nil
}

// readBody reads a request's body, at most resources.MaxBytes long.
func readBody(c *gin.Context) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, resources.MaxBytes))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable body (at most 20 MB)"})
		return nil, false
	}
	return body, true
}

// readUpload reads the multipart field "file", as long as readBody's.
func readUpload(c *gin.Context) ([]byte, bool) {
	refuse := func(why string) ([]byte, bool) {
		c.JSON(http.StatusBadRequest, gin.H{"error": why})
		return nil, false
	}
	// A little more than the file, for the rest of the form.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, resources.MaxBytes+1<<20)
	fh, err := c.FormFile("file")
	var long *http.MaxBytesError
	if errors.As(err, &long) {
		return refuse("the file is over 20 MB")
	}
	if err != nil {
		return refuse(`the form has no file in the field "file"`)
	}
	if fh.Size > resources.MaxBytes {
		return refuse("the file is over 20 MB")
	}
	f, err := fh.Open()
	if err != nil {
		return refuse("unreadable upload")
	}
	defer func() { _ = f.Close() }()
	doc, err := io.ReadAll(f)
	if err != nil {
		return refuse("unreadable upload")
	}
	return doc, true
}

// ── connectors ──────────────────────────────────────────────────────────

// Fields GET /api/resources/fields: the fields a mapping can fill.
func (h *ResourcesHandler) Fields(c *gin.Context) { c.JSON(http.StatusOK, resources.Fields) }

// ListConnectors GET /api/resources/connectors.
func (h *ResourcesHandler) ListConnectors(c *gin.Context) { answer(c, h.Store.ListConnectors, h.fail) }

// SaveConnector POST /api/resources/connectors, PUT /api/resources/connectors/:id.
func (h *ResourcesHandler) SaveConnector(c *gin.Context) {
	saveOne(c, h.Store.DB, &resources.ConnectorInput{}, h.Store.SaveConnector, h.fail, "resources.connector.save",
		func(org int, cn *resources.Connector) map[string]interface{} {
			return map[string]interface{}{"org_id": org, "connector_id": cn.ID, "name": cn.Name, "kind": cn.Kind}
		})
}

// DeleteConnector DELETE /api/resources/connectors/:id.
func (h *ResourcesHandler) DeleteConnector(c *gin.Context) {
	h.remove(c, "resources.connector.delete", "connector_id", h.Store.DeleteConnector)
}

func (h *ResourcesHandler) connector(c *gin.Context) (int, *resources.Connector, bool) {
	org, ok := orgOf(c)
	if !ok {
		return 0, nil, false
	}
	id, ok := intParam(c, "id")
	if !ok {
		return 0, nil, false
	}
	cn, err := h.Store.GetConnector(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return 0, nil, false
	}
	return org, cn, true
}

// GetConnector GET /api/resources/connectors/:id.
func (h *ResourcesHandler) GetConnector(c *gin.Context) {
	if _, cn, ok := h.connector(c); ok {
		c.JSON(http.StatusOK, cn)
	}
}

// RunConnector POST /api/resources/connectors/:id/run: reads the bookings
// from the connector's URL now.
func (h *ResourcesHandler) RunConnector(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	res, err := h.Store.Pull(c.Request.Context(), org, cn)
	if err != nil && !resources.IsValidation(err) {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	if err == nil {
		h.audit(c, "resources.connector.run", map[string]interface{}{"org_id": org, "connector_id": cn.ID, "result": res})
	}
	h.imported(c, res, err)
}

// ImportFile POST /api/resources/connectors/:id/import: the bookings in a
// file of the connector's kind (CSV or JSON), as the body or as the
// multipart field "file".
func (h *ResourcesHandler) ImportFile(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	read := readBody
	if c.ContentType() == gin.MIMEMultipartPOSTForm {
		read = readUpload
	}
	doc, ok := read(c)
	if !ok {
		return
	}
	res, err := h.importDoc(c.Request.Context(), org, cn, doc)
	if err == nil {
		h.audit(c, "resources.connector.import", map[string]interface{}{"org_id": org, "connector_id": cn.ID, "result": res})
	}
	h.imported(c, res, err)
}

// IngestConnector POST /api/resources/ingest/connectors/:id (X-API-Key): the
// other system sends its bookings in its own format, read with the
// connector's mapping.
func (h *ResourcesHandler) IngestConnector(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	if !cn.Enabled {
		c.JSON(http.StatusConflict, gin.H{"error": "the connector is switched off"})
		return
	}
	doc, ok := readBody(c)
	if !ok {
		return
	}
	res, err := h.importDoc(c.Request.Context(), org, cn, doc)
	h.imported(c, res, err)
}

func (h *ResourcesHandler) importDoc(ctx context.Context, org int, cn *resources.Connector, doc []byte) (*resources.ImportResult, error) {
	if cn.Kind == "csv" {
		return h.Store.ImportCSV(ctx, org, cn, bytes.NewReader(doc))
	}
	return h.Store.ImportJSON(ctx, org, cn, doc)
}

// ── figures ─────────────────────────────────────────────────────────────

// figures answers a report over from/to (default the last 30 days).
func figures[T any](c *gin.Context, get func(ctx context.Context, org int, from, to time.Time) (T, error), fail func(*gin.Context, error)) {
	now := time.Now()
	from, to, ok := windowQuery(c, now.Add(-30*24*time.Hour), now)
	if !ok {
		return
	}
	answer(c, func(ctx context.Context, org int) (T, error) { return get(ctx, org, from, to) }, fail)
}

// Charges GET /api/resources/charges?from=&to=: the services used, per
// customer and per booking.
func (h *ResourcesHandler) Charges(c *gin.Context) { figures(c, h.Store.ChargesOver, h.fail) }

// Savings GET /api/resources/savings?from=&to=: the hours each resource ran
// by its bookings against its fixed schedule.
func (h *ResourcesHandler) Savings(c *gin.Context) { figures(c, h.Store.SavingsOver, h.fail) }

// KPIs GET /api/resources/kpis?from=&to=.
func (h *ResourcesHandler) KPIs(c *gin.Context) { figures(c, h.Store.KPIsOver, h.fail) }
