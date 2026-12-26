package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"reflect"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/edgesync"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// How a tag is stored is written through the tag API and a sheet, and goes to
// a box, without losing any of it.
//
//nolint:gocyclo // one tag, setting by setting
func TestHowATagIsStored(t *testing.T) {
	d := &historytest.DB{DB: dbtest.Open(t), T: t}
	for _, q := range []string{
		`TRUNCATE organizations RESTART IDENTITY CASCADE`,
		`INSERT INTO organizations (name) VALUES ('Acme')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line')`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (1, 'PLC', 'S7', '{}')`,
		`INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (1, 'MD0', 'level', 'REAL'), (1, 'M4.0', 'pump', 'BOOL'),
			(1, 'MD8', 'energy', 'DINT'), (1, 'DB2.DBS0.20', 'recipe', 'STRING'), (1, 'MD12', 'lab', 'REAL')`,
	} {
		d.Exec(q)
	}
	a := historyAPIOn(d)
	h := NewTagsHandler(a.DB.DB, nil, nil, nil)
	a.r.POST("/api/tags", h.Create)
	a.r.PUT("/api/tags/:id", h.Update)
	a.r.GET("/api/tags/:id", h.Get)
	a.r.GET("/api/tags", h.List)
	type storing struct {
		Mode  string  `json:"historize_mode"`
		Dead  float64 `json:"historize_deadband"`
		Least int     `json:"historize_min_interval_ms"`
		Most  *int    `json:"historize_max_interval_s"`
		Line  string  `json:"trend_line"`
	}
	hour := 3600
	var tag struct {
		ID int
		storing
	}
	is := func(where string, want storing) {
		t.Helper()
		if !reflect.DeepEqual(tag.storing, want) {
			t.Errorf("%s: %+v, not %+v", where, tag.storing, want)
		}
	}
	body := map[string]any{"gateway_id": 1, "code": "DB1.DBD0", "alias": "flow", "data_type": "REAL"}
	a.ok(boss, "POST", "/api/tags", body, &tag)
	is("a new tag", storing{Mode: "change", Line: "auto"})
	body["code"], body["alias"] = "DB1.DBD4", "flow 1"
	for k, v := range map[string]any{"historize": true, "historize_mode": "interval", "historize_min_interval_ms": 60000, "historize_max_interval_s": 3600, "trend_line": "step"} {
		body[k] = v
	}
	a.ok(boss, "POST", "/api/tags", body, &tag)
	path := fmt.Sprintf("/api/tags/%d", tag.ID)
	is("created", storing{Mode: "interval", Least: 60000, Most: &hour, Line: "step"})
	a.ok(boss, "PUT", path, map[string]any{"alias": "flow 2"}, &tag)
	is("renamed", storing{Mode: "interval", Least: 60000, Most: &hour, Line: "step"})
	a.ok(boss, "PUT", path, map[string]any{"historize_max_interval_s": nil, "historize_deadband": 0.5}, &tag)
	is("back to the installation's", storing{Mode: "interval", Dead: 0.5, Least: 60000, Line: "step"})
	a.ok(boss, "GET", path, nil, &tag)
	is("read", storing{Mode: "interval", Dead: 0.5, Least: 60000, Line: "step"})
	for name, change := range map[string]map[string]any{
		"another mode":            {"historize_mode": "sometimes"},
		"an interval of nothing":  {"historize_min_interval_ms": 0},
		"a negative deadband":     {"historize_deadband": -1},
		"an interval of years":    {"historize_max_interval_s": 1 << 30},
		"another line":            {"trend_line": "wavy"},
		"text where a number was": {"historize_max_interval_s": "10"},
	} {
		if w := a.do(boss, "PUT", path, change); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	var all []models.Tag
	a.ok(boss, "GET", "/api/tags?gateway_id=1", nil, &all)
	if len(all) != 7 || all[6].HistorizeMode != "interval" {
		t.Errorf("%+v", all)
	}

	// Through a sheet: what is written reads back as no change, and a changed
	// cell changes that alone.
	ctx := context.Background()
	tags, err := h.gatewayTags(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	data, err := tagsheet.WriteXLSX("it", tags)
	if err != nil {
		t.Fatal(err)
	}
	a.r.POST("/api/tags/import/file", h.ImportTagSheet)
	upload := func(data []byte, apply string) (res SheetImportResult) {
		t.Helper()
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		_ = form.WriteField("gateway_id", "1")
		_ = form.WriteField("apply", apply)
		f, _ := form.CreateFormFile("file", "tags")
		_, _ = f.Write(data)
		_ = form.Close()
		w := a.send(boss, "POST", "/api/tags/import/file", form.FormDataContentType(), &b)
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if err = json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := upload(data, "true"); res.Unchanged != 7 || res.Applied {
		t.Errorf("%+v", res)
	}
	sheet := []byte("Name;Address;Type;Longest interval (s);Trend line\nflow 2;DB1.DBD4;REAL;0;\n")
	if res := upload(sheet, ""); res.Applied || !reflect.DeepEqual(res.Rows[0].Changes, []string{"historize_max_interval_s"}) {
		t.Errorf("%+v", res)
	}
	if res := upload(sheet, "true"); !res.Applied {
		t.Errorf("%+v", res)
	}
	if res := upload([]byte("Name;Address;Type;Historize;What to store;Shortest interval (s)\nnew;DB1.DBD8;REAL;yes;interval;0,5\n"), "true"); !res.Applied {
		t.Errorf("%+v", res)
	}
	never := 0
	a.ok(boss, "GET", path, nil, &tag)
	is("after the sheet", storing{Mode: "interval", Dead: 0.5, Least: 60000, Most: &never, Line: "step"})
	var added int
	if err = a.QueryRowContext(ctx, `SELECT id FROM tags WHERE alias = 'new'`).Scan(&added); err != nil {
		t.Fatal(err)
	}
	a.ok(boss, "GET", fmt.Sprintf("/api/tags/%d", added), nil, &tag)
	is("new in the sheet", storing{Mode: "interval", Least: 500, Line: "auto"})

	// A tag that has a mode and no interval, which no page can make, can be mended.
	a.Exec(`UPDATE tags SET historize_min_interval_ms = 0 WHERE id = $1`, tag.ID)
	mend := fmt.Sprintf("/api/tags/%d", tag.ID)
	if w := a.do(boss, "PUT", mend, map[string]any{"historize_mode": "interval"}); w.Code != http.StatusBadRequest {
		t.Errorf("an interval of nothing: %d %s", w.Code, w.Body)
	}
	a.ok(boss, "PUT", mend, map[string]any{"historize_min_interval_ms": 500}, nil)

	// The text of a PLC project does not switch off what is on.
	a.r.POST("/api/tags/import", h.ImportTags)
	a.ok(boss, "POST", "/api/tags/import", map[string]any{"gateway_id": 1, "content": "flow : REAL AT DB1.DBD4;"}, nil)
	var on bool
	if err = a.QueryRowContext(ctx, `SELECT historize FROM tags WHERE code = 'DB1.DBD4'`).Scan(&on); err != nil || !on {
		t.Errorf("a second import switched the history off: %v %v", on, err)
	}

	// To a box: the tags as the platform sends them.
	if tags, err = h.gatewayTags(ctx, 1); err != nil {
		t.Fatal(err)
	}
	cfg := &edgesync.Config{Tags: tags}
	sent, _ := json.Marshal(cfg)
	got := &edgesync.Config{}
	if err = json.Unmarshal(sent, got); err != nil {
		t.Fatal(err)
	}
	for i := range got.Tags {
		if !got.Tags[i].CreatedAt.Equal(cfg.Tags[i].CreatedAt) {
			t.Fatal("another time")
		}
		got.Tags[i].CreatedAt = cfg.Tags[i].CreatedAt
	}
	if !reflect.DeepEqual(got.Tags, cfg.Tags) || len(got.Tags) != 8 {
		t.Errorf("sent %+v\ngot %+v", cfg.Tags, got.Tags)
	}
}
