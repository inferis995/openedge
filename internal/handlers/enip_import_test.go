package handlers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

type importResult struct {
	Status           int
	Created, Skipped int
	Errors           []string
	Error            string
}

// importBench is a database with gateway 71 of a driver, and what calls its
// import as the CLI does.
func importBench(t *testing.T, driver string, handler func(db *sql.DB, sent *reloads) gin.HandlerFunc) (db *sql.DB, sent *reloads, call func(body string) importResult) {
	t.Helper()
	db, sent = dbtest.Open(t), &reloads{}
	if _, err := db.ExecContext(t.Context(), fmt.Sprintf(`
		INSERT INTO organizations (id, name) VALUES (71, 'Org');
		INSERT INTO sites (id, org_id, name) VALUES (71, 71, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (71, 71, 'Area');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (71, 71, 'Gateway', '%s', '{"host": "10.0.0.5"}')`, driver)); err != nil {
		t.Fatal(err)
	}
	h := handler(db, sent)
	return db, sent, func(body string) (out importResult) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		c.Request.Header.Set("User-Agent", "openedge-cli/1")
		c.Params = gin.Params{{Key: "id", Value: "71"}}
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": float64(71), "username": "anna"})
		c.Set(middleware.ContextKeyOrganizationID, 71)
		h(c)
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		out.Status = w.Code
		return out
	}
}

// tagsOf are the tags of gateway 71, as "alias|code|type|unit".
func tagsOf(t *testing.T, db *sql.DB) string {
	t.Helper()
	var s string
	if err := db.QueryRowContext(t.Context(), `SELECT COALESCE(string_agg(alias || '|' || code || '|' || data_type || '|' || COALESCE(eu_unit, ''), E'\n' ORDER BY id), '')
		FROM tags WHERE gateway_id = 71`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestENIPImport(t *testing.T) {
	db, sent, call := importBench(t, "ETHERNET_IP", func(db *sql.DB, sent *reloads) gin.HandlerFunc { return NewENIPHandler(db, sent).Import })
	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (71, 'motor.speed:REAL', 'Velocità', 'REAL'), (71, 'Other', 'LEVEL', 'REAL');
		INSERT INTO enip_tags (gateway_id, name, type, dims, members) VALUES
			(71, 'Motor', 'Motor', '{}', '[{"name":"Speed","type":"REAL"},{"name":"Running","type":"BOOL"},{"name":"Starts","type":"UDINT"},{"name":"Hours","type":"LINT","array":4}]'),
			(71, 'Level', 'LREAL', '{}', NULL), (71, 'Alarms', 'BOOL', '{64}', NULL), (71, 'Module', 'structure 0x123', '{}', NULL)`); err != nil {
		t.Fatal(err)
	}
	// Every type as the controller has it, and the same tag once.
	if r := call(`{"tags": ["Motor", "level", "Alarms", "Module", "Nothing"]}`); r.Created != 5 || r.Skipped != 1 || len(r.Errors) != 2 {
		t.Errorf("%+v", r)
	}
	want := `Velocità|motor.speed:REAL|REAL|
LEVEL|Other|REAL|
Motor.Running|Motor.Running|BOOL|
Motor.Starts|Motor.Starts|UDINT|
Motor.Hours[0]|Motor.Hours[0]|LINT|
Level Level|Level|LREAL|
Alarms[0]|Alarms[0]|BOOL|`
	if got := tagsOf(t, db); got != want {
		t.Errorf("tags:\n%s\nwant:\n%s", got, want)
	}
	r := call(`{"points": [{"code": "Status.6"}, {"code": "Recipe[4].Temp", "name": "Temperatura"}, {"code": "@1/1/1:UINT"}, {"code": "Count", "data_type": "dint"},
		{"code": "@1/1/1"}, {"code": "Count:DINT", "data_type": "INT"}, {"code": "1x"}, {"code": "Count", "data_type": "BCD"}]}`)
	if r.Created != 4 || len(r.Errors) != 4 {
		t.Errorf("%+v", r)
	}
	if got := tagsOf(t, db); !strings.HasSuffix(got, "Status.6|Status.6|BOOL|\nTemperatura|Recipe[4].Temp|REAL|\n@1/1/1:UINT|@1/1/1:UINT|UINT|\nCount|Count|DINT|") {
		t.Errorf("tags:\n%s", got)
	}
	if len(*sent) != 2 || (*sent)[0] != "sys/command/reload/71" {
		t.Errorf("the driver was told %v", *sent)
	}
	var author string
	if err := db.QueryRowContext(t.Context(), `SELECT DISTINCT r.username || ' ' || r.source FROM tag_revisions r JOIN tags t ON t.id = r.tag_id WHERE t.code = 'Status.6'`).Scan(&author); err != nil {
		t.Error(err)
	} else if author != "anna cli" {
		t.Errorf("created by %q", author)
	}
}
