package handlers

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// An engineer limited to one area works on its tags as anybody else, one by
// one, in bulk and with a sheet, and does not see or touch the other area's.
//
//nolint:gocyclo // one account, call by call
func TestTagsOfAnAccountLimitedToAnArea(t *testing.T) {
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), `TRUNCATE organizations, users RESTART IDENTITY CASCADE;
		INSERT INTO organizations (name) VALUES ('Acme');
		INSERT INTO sites (org_id, name) VALUES (1, 'Plant');
		INSERT INTO areas (site_id, name) VALUES (1, 'Mine'), (1, 'Other');
		INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (1, 'PLC 1', 'S7', '{}'), (2, 'PLC 2', 'S7', '{}');
		INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (1, 'DB1.DBD0', 'level', 'REAL'), (2, 'DB1.DBD0', 'flow', 'REAL'), (2, 'DB1.DBD4', 'moved', 'REAL');
		UPDATE tags SET gateway_id = 1 WHERE id = 3;
		INSERT INTO users (org_id, username, password_hash, role) VALUES (1, 'engineer', 'x', 'admin');
		INSERT INTO user_areas (user_id, area_id) VALUES (1, 1)`); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": float64(1), "user_id": float64(1), "username": "engineer"})
		c.Set(middleware.ContextKeyOrganizationID, 1)
	}, plantscope.Guard(d, func(*gin.Context) (int, bool) { return 1, true }))
	h := NewTagsHandler(d, nil, nil, nil)
	r.GET("/api/tags", h.List)
	r.GET("/api/tags/hierarchy", h.GetHierarchy)
	r.GET("/api/tags/with-hierarchy", h.ListWithHierarchy)
	r.GET("/api/tags/export", h.ExportTags)
	r.POST("/api/tags", h.Create)
	r.POST("/api/tags/import/file", h.ImportTagSheet)
	r.PUT("/api/tags/bulk", h.BulkUpdate)
	r.POST("/api/tags/bulk-delete", h.BulkDelete)
	r.DELETE("/api/tags/:id", h.Delete)
	r.PUT("/api/tags/:id", h.Update)
	r.POST("/api/tags/:id/revisions/:rev/restore", h.Restore)
	r.GET("/api/tags/:id/revisions", h.Revisions)
	r.GET("/api/tags/:id/usage", h.Usage)
	r.PUT("/api/history/storage", NewStorageHandler(d).Update)
	total := ""
	call := func(method, path, contentType string, body io.Reader) (int, string) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, path, body)
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		total = w.Header().Get(pagecursor.TotalHeader)
		return w.Code, w.Body.String()
	}
	want := func(status int, has, method, path, body string) string {
		t.Helper()
		code, answer := call(method, path, "application/json", strings.NewReader(body))
		if code != status || !strings.Contains(answer, has) {
			t.Errorf("%s %s %s: %d %s", method, path, body, code, answer)
		}
		if status == http.StatusOK && strings.Contains(answer, `"flow"`) {
			t.Errorf("%s %s has the other area's tag: %s", method, path, answer)
		}
		return answer
	}

	want(200, "level", "GET", "/api/tags?limit=1", "")
	if total != "2" {
		t.Errorf("the list counts %s tags", total)
	}
	want(200, "level", "GET", "/api/tags/hierarchy", "")
	want(200, "level", "GET", "/api/tags/with-hierarchy", "")
	want(200, "level", "GET", "/api/tags/export?gateway_id=1&format=csv", "")
	want(404, "", "GET", "/api/tags/export?gateway_id=2&format=csv", "")

	want(200, `"updated":2`, "PUT", "/api/tags/bulk", `{"ids": [1, 3], "set": {"eu_unit": "m"}}`)
	want(404, `"missing":[998,999]`, "PUT", "/api/tags/bulk", `{"ids": [1, 998, 999], "set": {"eu_unit": "m"}}`)
	want(403, plantscope.Refused, "PUT", "/api/tags/bulk", `{"ids": [1, 2], "set": {"eu_unit": "m"}}`)
	want(403, plantscope.Refused, "PUT", "/api/tags/bulk", `{"ids": [1], "set": {"gateway_id": 2}}`)
	want(201, "speed", "POST", "/api/tags", `{"gateway_id": 1, "code": "DB1.DBD8", "alias": "speed", "data_type": "REAL"}`)
	want(403, plantscope.Refused, "POST", "/api/tags", `{"gateway_id": 2, "code": "DB1.DBD8", "alias": "speed", "data_type": "REAL"}`)
	want(403, plantscope.Refused, "PUT", "/api/tags/1", `{"gateway_id": 2}`)
	want(404, "", "PUT", "/api/tags/2", `{"eu_unit": "m"}`)
	// Its first revision is on the other area's gateway: it stays on this one.
	want(200, `"gateway_id":1`, "POST", "/api/tags/3/revisions/1/restore", "")

	for gateway, status := range map[int]int{1: 200, 2: 403} {
		var form bytes.Buffer
		w := multipart.NewWriter(&form)
		_ = w.WriteField("gateway_id", fmt.Sprint(gateway))
		_ = w.WriteField("apply", "true")
		file, err := w.CreateFormFile("file", "tags.csv")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte("code,alias,data_type\nDB1.DBD20,from the sheet,REAL\n"))
		_ = w.Close()
		if code, answer := call("POST", "/api/tags/import/file", w.FormDataContentType(), &form); code != status {
			t.Errorf("a sheet for gateway %d: %d %s", gateway, code, answer)
		}
	}
	want(403, plantscope.Refused, "POST", "/api/tags/bulk-delete", `{"ids": [1, 2]}`)
	want(200, `"deleted":[],"in_use":[],"held":[]`, "POST", "/api/tags/bulk-delete", `{"ids": [999]}`)
	want(400, "between 1 and", "POST", "/api/tags/bulk-delete", `{"ids": []}`)
	want(400, `"field":"scan_rate_ms"`, "PUT", "/api/tags/1", `{"scan_rate_ms": 1}`)
	want(200, `"deleted":[3],"in_use":[],"held":[]`, "POST", "/api/tags/bulk-delete", `{"ids": [3, 3]}`)

	if _, err := d.ExecContext(t.Context(), `INSERT INTO tag_history (time, tag_id, value) VALUES (now(), 1, 1);
		INSERT INTO legal_holds (org_id, name, data_class, tag_ids) VALUES (1, 'Case 7', 'history', '{1}')`); err != nil {
		t.Fatal(err)
	}
	want(409, `"code":"legal_hold"`, "DELETE", "/api/tags/1?force=true", "")
	want(409, `"hold":"Case 7"`, "DELETE", "/api/tags/1?force=true", "")

	// How a tag is stored is changed from the storage page too, signed.
	want(200, "", "PUT", "/api/history/storage", `{"tag_ids": [1], "historize": false}`)
	want(200, `"engineer"`, "GET", "/api/tags/1/revisions?limit=1", "")

	// It is told of all that uses its tag, and by name only what it may open.
	if _, err := d.ExecContext(t.Context(), `INSERT INTO synoptics (org_id, name, layout) VALUES (1, 'Both lines', '[{"tagId": 1}, {"tagId": 2}]');
		INSERT INTO sequences (org_id, name, definition) VALUES (1, 'Next door', '{"steps": [{"tag_id": 1}, {"tag_id": 2}]}'), (1, 'Here', '{"steps": [{"tag_id": 1}]}');
		INSERT INTO automation_rules (org_id, name, condition, inputs) VALUES (1, 'Of the plant', 'x', '{1}');
		INSERT INTO custom_kpis (name, tag_id, aggregation, period) VALUES ('Level now', 1, 'last', 'day'), ('Flow now', 2, 'last', 'day')`); err != nil {
		t.Fatal(err)
	}
	answers := []string{want(200, `"Case 7"`, "GET", "/api/tags/1/usage", ""), want(409, "tag_in_use", "DELETE", "/api/tags/1", "")}
	if _, err := d.ExecContext(t.Context(), `UPDATE legal_holds SET released_at = now()`); err != nil {
		t.Fatal(err)
	}
	for _, answer := range append(answers, want(200, `"in_use":[{`, "POST", "/api/tags/bulk-delete", `{"ids": [1]}`)) {
		for _, has := range []string{`"Both lines"`, `"Here"`, `"Level now"`, `{"kind":"sequence"}`, `{"kind":"rule"}`} {
			if !strings.Contains(answer, has) {
				t.Errorf("the uses do not have %s: %s", has, answer)
			}
		}
		for _, not := range []string{"Next door", "Of the plant"} {
			if strings.Contains(answer, not) {
				t.Errorf("the uses name %q: %s", not, answer)
			}
		}
	}

	// The dashboard has the KPIs of its tags, whoever asked before.
	mine, err := plantscope.Load(t.Context(), d, 1)
	if err != nil {
		t.Fatal(err)
	}
	kpis := NewCustomKPIsHandler(d)
	for _, tc := range []struct {
		sc   dashScope
		want int
	}{{dashScope{org: 1, plant: mine}, 1}, {dashScope{org: 1}, 2}} {
		if w, err := kpis.widgets(t.Context(), tc.sc); err != nil || len(w) != tc.want {
			t.Errorf("KPIs %+v, %v: want %d", w, err, tc.want)
		} else if figures, _ := kpis.evaluate(t.Context(), tc.sc); len(figures) != 2 {
			t.Errorf("the figures kept are of %d KPIs", len(figures))
		}
	}

	var units, foreign int
	if err := d.QueryRowContext(t.Context(), `SELECT count(*) FILTER (WHERE eu_unit = 'm'), count(*) FILTER (WHERE gateway_id = 2) FROM tags`).
		Scan(&units, &foreign); err != nil || units != 1 || foreign != 1 {
		t.Errorf("%d tags with the unit after one was taken back, %d on the other gateway: %v", units, foreign, err)
	}
}
