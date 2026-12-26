package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/resources"
)

type resourcesFix struct {
	t     *testing.T
	db    *sql.DB
	kicks int
	r     *gin.Engine
}

// newResourcesFix serves the handler's routes to organization 1.
func newResourcesFix(t *testing.T) *resourcesFix {
	gin.SetMode(gin.TestMode)
	f := &resourcesFix{t: t, db: buildingstest.Open(t), r: gin.New()}
	if _, err := f.db.ExecContext(context.Background(), `CREATE TABLE audit_logs (id BIGSERIAL PRIMARY KEY, user_id INT, username TEXT,
		action TEXT, ip_address TEXT, user_agent TEXT, details JSONB, success BOOLEAN, org_id INT, created_at TIMESTAMPTZ DEFAULT NOW())`); err != nil {
		t.Fatal(err)
	}
	h := &ResourcesHandler{Store: &resources.Store{DB: f.db}, Kick: func() { f.kicks++ }}
	f.r.Use(func(c *gin.Context) { c.Set(middleware.ContextKeyOrganizationID, 1) })
	f.r.POST("/resources", h.SaveResource)
	f.r.POST("/services", h.SaveService)
	f.r.GET("/actions", h.Actions)
	f.r.POST("/bookings", h.SaveBooking)
	f.r.PUT("/bookings/:id", h.SaveBooking)
	f.r.POST("/ingest", h.IngestBookings)
	f.r.POST("/connectors", h.SaveConnector)
	f.r.PUT("/connectors/:id", h.SaveConnector)
	f.r.POST("/connectors/:id/import", h.ImportFile)
	f.r.POST("/ingest/:id", h.IngestConnector)
	f.r.GET("/kpis", h.KPIs)
	return f
}

// upload sends a body of a type.
func (f *resourcesFix) upload(path, contentType, body string) (int, map[string]any) {
	f.t.Helper()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	return f.send(r)
}

// call sends one request and reads the object it answers.
func (f *resourcesFix) call(method, path, body string) (int, map[string]any) {
	f.t.Helper()
	return f.send(httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body)))
}

func (f *resourcesFix) send(r *http.Request) (int, map[string]any) {
	f.t.Helper()
	w := httptest.NewRecorder()
	f.r.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (f *resourcesFix) expect(what string, code int, out map[string]any, want string, keys ...string) {
	f.t.Helper()
	got := fmt.Sprint(code)
	for _, k := range keys {
		got += fmt.Sprintf(" %v", out[k])
	}
	if got != want {
		f.t.Errorf("%s: %s, want %s (%v)", what, got, want, out)
	}
}

func TestBookingsByHand(t *testing.T) {
	f := newResourcesFix(t)
	at := time.Now().UTC().Truncate(time.Hour).Add(2 * time.Hour)
	start, end := at.Format(time.RFC3339), at.Add(time.Hour).Format(time.RFC3339)
	code, b := f.call(http.MethodPost, "/bookings", `{"resource":"sala 1","customer":"Rossi","people":4,"start":"`+start+`","end":"`+end+`"}`)
	f.expect("new", code, b, "201 SALA 1 Rossi 4 manual true", "resource", "customer", "people", "source", "new")
	path := fmt.Sprintf("/bookings/%v", b["id"])
	code, c := f.call(http.MethodPut, path, `{"external_id":"another","people":null,"title":"Riunione"}`)
	f.expect("changed by id", code, c, fmt.Sprintf("200 %v Rossi Riunione <nil> false", b["external_id"]), "external_id", "customer", "title", "people", "new")
	code, c = f.call(http.MethodPost, "/bookings", `{"external_id":"X","resource":"SALA 1","start":"`+start+`"}`)
	f.expect("in the same time", code, c, "201 true", "new")
	if o, _ := c["overlaps"].([]any); len(o) != 1 {
		t.Errorf("overlaps %v", c["overlaps"])
	}
	if f.kicks != 3 {
		t.Errorf("%d kicks, want 3", f.kicks)
	}
	for body, what := range map[string]string{`[]`: "a list", `{"start":"domani"}`: "a time that is not one", `{"title":"x"}`: "no time",
		`{"start":"` + start + `","people":-1}`: "people below zero", `{"start":["` + start + `"]}`: "a list for a time"} {
		code, c = f.call(http.MethodPost, "/bookings", body)
		if code != http.StatusBadRequest || c["error"] == nil {
			t.Errorf("%s: %d %v", what, code, c)
		}
	}
	code, _ = f.call(http.MethodPut, "/bookings/9999", `{"title":"x"}`)
	f.expect("a booking not there", code, nil, "404")
}

func TestBookingsFromAnotherSystem(t *testing.T) {
	f := newResourcesFix(t)
	day := time.Now().UTC().Add(24 * time.Hour).Format("2006-01-02")
	keys := []string{"records", "created", "updated", "unchanged", "errors"}
	one := `{"external_id":"A1","resource":"b1","start":"` + day + `T08:00:00Z"}`
	code, r := f.call(http.MethodPost, "/ingest", one)
	f.expect("one", code, r, "200 1 1 0 0 0", keys...)
	code, r = f.call(http.MethodPost, "/ingest", `[`+one+`,{"external_id":"A2","resource":"b1","start":"`+day+`T10:00:00Z"},{"resource":"b1"}]`)
	f.expect("a list with one that names no booking", code, r, "200 3 1 0 1 1", keys...)
	// The numbers of a program: a whole one written with decimals, one
	// longer than a double holds.
	code, r = f.call(http.MethodPost, "/ingest", `{"external_id":9007199254740993,"resource":"b1","people":4.0,"start":"`+day+`T12:00:00Z"}`)
	f.expect("numbers", code, r, "200 1 1 0 0 0", keys...)
	code, r = f.call(http.MethodPost, "/bookings", `{"external_id":9007199254740993,"people":1e1}`)
	f.expect("the same booking, by hand", code, r, "200 9007199254740993 10 false", "external_id", "people", "new")
	for _, bad := range []string{one + one, `[` + one + `] x`} {
		code, _ = f.call(http.MethodPost, "/ingest", bad)
		f.expect("something after the bookings", code, nil, "400")
	}
	code, _ = f.call(http.MethodPost, "/bookings", one+one)
	f.expect("something after the booking", code, nil, "400")
	code, _ = f.call(http.MethodPost, "/ingest", `"A1"`)
	f.expect("a word", code, nil, "400")
	code, _ = f.call(http.MethodPost, "/ingest", `[`+strings.Repeat(`{},`, 1000)+`{}]`)
	f.expect("1001 bookings", code, nil, "400")

	code, cn := f.call(http.MethodPost, "/connectors", `{"name":"CSV","kind":"csv","config":{"delimiter":";"},
		"mapping":{"external_id":"Sala+Data+Dalle","resource":"Sala","date":"Data","start":"Dalle","end":"Alle","customer":"Azienda"}}`)
	f.expect("connector", code, cn, "201 CSV true", "name", "enabled")
	file := "Sala;Data;Dalle;Alle;Azienda\nB2;" + day + ";09:00;11:00;Verdi\n"
	path := fmt.Sprintf("/connectors/%v/import", cn["id"])
	code, r = f.call(http.MethodPost, path, file)
	f.expect("a file", code, r, "200 1 1 0 0 0", keys...)
	code, r = f.upload(path, "text/csv; charset=utf-8", file)
	f.expect("said to be a CSV", code, r, "200 1 0 0 1 0", keys...)
	form := "--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.csv\"\r\n\r\n" + file + "\r\n--x--\r\n"
	code, r = f.upload(path, "multipart/form-data; boundary=x", form)
	f.expect("a form", code, r, "200 1 0 0 1 0", keys...)
	code, _ = f.upload(path, "multipart/form-data; boundary=x", strings.ReplaceAll(form, `"file"`, `"other"`))
	f.expect("a form without the file", code, nil, "400")
	// A form's own type on a body that is the file (curl --data-binary).
	code, r = f.upload(path, "application/x-www-form-urlencoded", file)
	f.expect("the file under a form's type", code, r, "200 1 0 0 1 0", keys...)
	big := "Sala;Data;Dalle\n" + strings.Repeat("B2;"+day+";09:00;"+strings.Repeat("x", 1000)+"\n", 21000)
	code, _ = f.upload(path, "multipart/form-data; boundary=x", strings.Replace(form, file, big, 1))
	f.expect("a form with more than 20 MB", code, nil, "400")
	ingest := fmt.Sprintf("/ingest/%v", cn["id"])
	code, r = f.call(http.MethodPost, ingest, file)
	f.expect("the same, sent by the other system", code, r, "200 1 0 0 1 0", keys...)
	code, _ = f.call(http.MethodPut, fmt.Sprintf("/connectors/%v", cn["id"]), `{"name":"CSV","kind":"csv","enabled":false}`)
	f.expect("switched off", code, nil, "200")
	code, _ = f.call(http.MethodPost, ingest, file)
	f.expect("sent to a connector switched off", code, nil, "409")
	code, _ = f.call(http.MethodPost, "/ingest/999", file)
	f.expect("a connector not there", code, nil, "404")
}

func TestResourceDefaultsAndPeriod(t *testing.T) {
	f := newResourcesFix(t)
	code, r := f.call(http.MethodPost, "/resources", `{"code":"s1"}`)
	f.expect("only a code", code, r, "201 S1 true 1 0 write auto", "code", "enabled", "on_value", "off_value", "off_mode", "mode")
	code, r = f.call(http.MethodPost, "/services", `{"code":"aria"}`)
	f.expect("a service with only a code", code, r, "201 ARIA 0 <nil> 0.5", "code", "rate_per_hour", "price_kwh", "run_threshold_kw")
	code, r = f.call(http.MethodPost, "/services", `{"code":"luce","run_threshold_kw":0}`)
	f.expect("running at any power", code, r, "201 0", "run_threshold_kw")
	for _, id := range []string{"x", "-1", "0", "1.5"} {
		code, _ = f.call(http.MethodGet, "/actions?resource_id="+id, "")
		f.expect("the commands of resource "+id, code, nil, "400")
	}
	code, _ = f.call(http.MethodPost, "/resources", `{"code":"s2","command_tag_id":21}`)
	f.expect("another organization's tag", code, nil, "400")
	code, _ = f.call(http.MethodGet, "/kpis?from=2026-01-02T00:00:00Z&to=2026-01-01T00:00:00Z", "")
	f.expect("a period backwards", code, nil, "400")
	code, k := f.call(http.MethodGet, "/kpis", "")
	f.expect("the last 30 days", code, k, "200 0", "bookings")
}
