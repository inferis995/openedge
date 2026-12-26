package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/edgesync"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// How a tag is stored is written through the tag API and a sheet, and goes to
// a box, without losing any of it.
//
//nolint:gocyclo // one tag, setting by setting
func TestHowATagIsStored(t *testing.T) {
	a := newHistoryAPI(t)
	h := NewTagsHandler(a.DB.DB, nil, nil)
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
	body["code"] = "DB1.DBD4"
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
	order, byAddress, err := h.loadSheetTags(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	tags := make([]tagsheet.Tag, 0, len(order))
	for _, k := range order {
		tags = append(tags, byAddress[k].sheetTag)
	}
	data, err := tagsheet.WriteXLSX("it", tags)
	if err != nil {
		t.Fatal(err)
	}
	if res := planSheet(tagsheet.Parse(data), byAddress); res.Unchanged != 7 {
		t.Errorf("%+v", res)
	}
	sheet := tagsheet.Parse([]byte("Name;Address;Type;Longest interval (s);Trend line\nflow 2;DB1.DBD4;REAL;0;\n"))
	if res := planSheet(sheet, byAddress); !reflect.DeepEqual(res.Rows[0].Changes, []string{"max_interval"}) {
		t.Errorf("%+v", res)
	}
	// The interval of a tag stored at one is not taken away by a sheet.
	none := tagsheet.Parse([]byte("Name;Address;Type;Shortest interval (s)\nflow 2;DB1.DBD4;REAL;0\nflow;DB1.DBD0;REAL;0\n"))
	if res := planSheet(none, byAddress); res.Invalid != 1 || res.Unchanged != 1 ||
		!reflect.DeepEqual(res.Rows[0].Problems, []tagsheet.Problem{{Line: 2, Field: tagsheet.FLeast, Code: tagsheet.CodeRequired}}) {
		t.Errorf("%+v", res)
	}
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = updateSheetRow(ctx, tx, tag.ID, &sheet.Rows[0], sheet.Present); err != nil {
		t.Fatal(err)
	}
	sheet = tagsheet.Parse([]byte("Name;Address;Type;Historize;What to store;Shortest interval (s)\nnew;DB1.DBD8;REAL;yes;interval;0,5\n"))
	if err = insertSheetRow(ctx, tx, 1, &sheet.Rows[0]); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	never := 0
	a.ok(boss, "GET", path, nil, &tag)
	is("after the sheet", storing{Mode: "interval", Dead: 0.5, Least: 60000, Most: &never, Line: "step"})
	a.ok(boss, "GET", fmt.Sprintf("/api/tags/%d", tag.ID+1), nil, &tag)
	is("new in the sheet", storing{Mode: "interval", Least: 500, Line: "auto"})

	// A tag that has a mode and no interval can still be renamed, and mended.
	a.Exec(`UPDATE tags SET historize_min_interval_ms = 0 WHERE id = $1`, tag.ID)
	mend := fmt.Sprintf("/api/tags/%d", tag.ID)
	a.ok(boss, "PUT", mend, map[string]any{"alias": "newer", "historize_deadband": 1}, nil)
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
	rows, err := a.QueryContext(ctx, `SELECT `+tagColumns+` FROM tags t WHERE gateway_id = 1 ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cfg := &edgesync.Config{}
	for rows.Next() {
		var x models.Tag
		if err = scanTag(rows, &x); err != nil {
			t.Fatal(err)
		}
		cfg.Tags = append(cfg.Tags, x)
	}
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
