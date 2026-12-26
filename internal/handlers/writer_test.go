package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/audit/record"
	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/sequences"
)

// device is a broker with a gateway behind it: it takes the commands on
// cmd/write/{gateway} and answers as the test wants.
type device struct {
	mu      sync.Mutex
	results mqtt.MessageHandler
	got     []models.WriteCommand
	// answer is the driver's answer; nil says nothing.
	answer func(gateway string, cmd *models.WriteCommand) *models.WriteResult
	down   error
}

func (d *device) Subscribe(_ string, h mqtt.MessageHandler) error {
	d.results = h
	return nil
}

func (d *device) Publish(topic string, payload interface{}) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.down != nil {
		return d.down
	}
	gw := strings.TrimPrefix(topic, "cmd/write/")
	var cmd models.WriteCommand
	if err := json.Unmarshal([]byte(payload.(string)), &cmd); err != nil {
		return err
	}
	d.got = append(d.got, cmd)
	if d.answer != nil {
		if r := d.answer(gw, &cmd); r != nil {
			go d.say(gw, r)
		}
	}
	return nil
}

func (d *device) say(gateway string, r *models.WriteResult) {
	b, _ := json.Marshal(r)
	d.results("cmd/write/result/"+gateway, b)
}

func (d *device) commands() []models.WriteCommand {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]models.WriteCommand(nil), d.got...)
}

// holds is a device that takes every value and reads it back.
func holds(_ string, cmd *models.WriteCommand) *models.WriteResult {
	return &models.WriteResult{ID: cmd.ID, TagID: cmd.TagID, Success: true, Message: "ok", ReadBack: cmd.Value}
}

// plantDB is a database with two organizations, a gateway in each.
func plantDB(t *testing.T) *sql.DB {
	t.Helper()
	conn := dbtest.Open(t)
	for _, q := range []string{
		`INSERT INTO organizations (id, name) VALUES (101, 'Acme'), (102, 'Other')`,
		`INSERT INTO sites (id, org_id, name) VALUES (101, 101, 'Plant'), (102, 102, 'Plant')`,
		`INSERT INTO areas (id, site_id, name) VALUES (101, 101, 'Line 1'), (102, 102, 'Line 1')`,
		`INSERT INTO gateways (id, area_id, name, driver_type, connection_config)
			VALUES (101, 101, 'PLC', 'S7', '{"host":"10.0.0.1"}'), (102, 102, 'PLC', 'S7', '{"host":"10.0.0.1"}'),
			(103, 101, 'Meters', 'MBUS', '{"host":"10.0.0.2"}')`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return conn
}

func addTag(t *testing.T, conn *sql.DB, id, gateway int, alias, code, dataType, set string) {
	t.Helper()
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO tags (id, gateway_id, alias, code, data_type) VALUES ($1, $2, $3, $4, $5)`,
		id, gateway, alias, code, dataType); err != nil {
		t.Fatal(err)
	}
	if set != "" {
		if _, err := conn.ExecContext(t.Context(), `UPDATE tags SET `+set+` WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
}

// api is a router whose requests come from a user of organization org (0 is
// the platform's administrator).
func api(role string, org int, routes func(r gin.IRoutes)) func(method, path, body string) (int, map[string]interface{}) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		claims := jwt.MapClaims{"user_id": float64(1), "username": "mario", "role": role}
		if org > 0 {
			claims["org_id"] = float64(org)
		}
		c.Set(middleware.UserKey, claims)
	}, middleware.OrganizationContext())
	routes(r)
	return func(method, path, body string) (int, map[string]interface{}) {
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		var out map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestAWriteIsDoneWhenTheDeviceHoldsTheValue(t *testing.T) {
	conn := plantDB(t)
	addTag(t, conn, 201, 101, "Pressure", "DB1.DBW0", "INT", `scaling_enabled = true, scaling_raw_min = 0, scaling_raw_max = 27648, scaling_eu_min = 0, scaling_eu_max = 100`)
	addTag(t, conn, 202, 101, "Counter", "DB1.DBD8", "LINT", ``)
	addTag(t, conn, 203, 101, "Serial", "DB1.DBD16", "DINT", `write_access = 'none'`)
	addTag(t, conn, 204, 101, "Limit", "DB1.DBD20", "DINT", `write_access = 'admin'`)
	addTag(t, conn, 205, 103, "Energy", "1:0", "REAL", ``)
	addTag(t, conn, 206, 102, "Foreign", "DB1.DBD24", "DINT", ``)
	dev := &device{answer: holds}
	w := NewWriter(conn, dev)
	h := NewTagsHandler(conn, nil, nil, w)
	routes := func(r gin.IRoutes) { r.POST("/tags/:id/write", h.Write); r.POST("/tags/:id/release", h.Release) }
	admin, operator := api("admin", 101, routes), api("operator", 101, routes)

	code, body := operator("POST", "/tags/201/write", `{"value": 50}`)
	if code != http.StatusOK || body["confirmed"] != true || body["read_back"] != 50.0 {
		t.Fatalf("a write the device confirmed: %d %v", code, body)
	}
	if got := dev.commands(); len(got) != 1 || got[0].Value != 13824.0 || got[0].TagID != 201 || got[0].ID == "" || got[0].IssuedAt == 0 {
		t.Fatalf("the device was sent %+v", got)
	}
	var ok bool
	var user string
	var details []byte
	record.Flush(5 * time.Second)
	if err := conn.QueryRowContext(t.Context(), `SELECT success, username, details FROM audit_logs WHERE action = 'tag.write' ORDER BY id DESC LIMIT 1`).
		Scan(&ok, &user, &details); err != nil || !ok || user != "mario" || !strings.Contains(string(details), `"read_back": 50`) {
		t.Errorf("audit: %v %q %s %v", ok, user, details, err)
	}

	// Beyond 2^53 every digit counts.
	if code, body = operator("POST", "/tags/202/write", `{"value": 9007199254740993}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	if v := dev.commands()[1].Value; v != int64(9007199254740993) {
		t.Errorf("a 64-bit counter was sent as %v (%T)", v, v)
	}

	// Refused before anything is sent.
	for _, x := range []struct {
		who          func(method, path, body string) (int, map[string]interface{})
		path, body   string
		status       int
		code, answer string
	}{
		{operator, "/tags/201/write", `{"value": 120}`, http.StatusBadRequest, "invalid_value", ""},
		{operator, "/tags/201/write", `{}`, http.StatusBadRequest, "", "a value to write is required"},
		{operator, "/tags/203/write", `{"value": 1}`, http.StatusConflict, "read_only", ""},
		{admin, "/tags/203/write", `{"value": 1}`, http.StatusConflict, "read_only", ""},
		{operator, "/tags/204/write", `{"value": 1}`, http.StatusForbidden, "write_admin_only", ""},
		{operator, "/tags/205/write", `{"value": 1}`, http.StatusConflict, "not_writable", "meters are read"},
		{operator, "/tags/206/write", `{"value": 1}`, http.StatusNotFound, "", "Tag not found"},
		{operator, "/tags/201/release", ``, http.StatusConflict, "not_writable", "BACnet"},
	} {
		status, said := x.who("POST", x.path, x.body)
		gotCode, _ := said["code"].(string)
		text, _ := said["error"].(string)
		if status != x.status || gotCode != x.code || !strings.Contains(text, x.answer) || text == "" {
			t.Errorf("%s %s: %d %v", x.path, x.body, status, said)
		}
	}
	if n := len(dev.commands()); n != 2 {
		t.Fatalf("%d commands left for the devices", n)
	}
	if code, body = admin("POST", "/tags/204/write", `{"value": 7}`); code != http.StatusOK {
		t.Errorf("an administrator writes what is kept for administrators: %d %v", code, body)
	}

	// The device says no.
	dev.answer = func(_ string, cmd *models.WriteCommand) *models.WriteResult {
		return &models.WriteResult{ID: cmd.ID, TagID: cmd.TagID, Message: "the PLC is write-protected", ReadBack: 13824.0}
	}
	code, body = operator("POST", "/tags/201/write", `{"value": 51}`)
	if code != http.StatusConflict || body["code"] != "write_failed" || body["confirmed"] != false || body["read_back"] != 50.0 ||
		!strings.Contains(body["error"].(string), "write-protected") {
		t.Errorf("a write the device refused: %d %v", code, body)
	}

	// Nobody answers; and an answer from another gateway is nobody's.
	w.Timeout = 50 * time.Millisecond
	dev.answer = func(_ string, cmd *models.WriteCommand) *models.WriteResult {
		go dev.say("102", &models.WriteResult{ID: cmd.ID, Success: true})
		return nil
	}
	code, body = operator("POST", "/tags/201/write", `{"value": 52}`)
	if code != http.StatusAccepted || body["confirmed"] != false || body["code"] != "not_confirmed" {
		t.Errorf("a write nobody confirmed: %d %v", code, body)
	}
	if len(w.pending) != 0 {
		t.Errorf("%d writes are still waited for", len(w.pending))
	}
	dev.down = errors.New("not connected")
	if code, body = operator("POST", "/tags/201/write", `{"value": 52}`); code != http.StatusServiceUnavailable || body["code"] != "broker_unavailable" {
		t.Errorf("without a broker: %d %v", code, body)
	}
}

func TestEveryWritePassesTheInterlocks(t *testing.T) {
	conn := plantDB(t)
	addTag(t, conn, 201, 101, "Fan", "DB1.DBX0.0", "BOOL", ``)
	dev := &device{answer: holds}
	w := NewWriter(conn, dev)
	InterlockGuard = func(_ context.Context, tag int, _ interface{}, source string) error {
		return &sequences.BlockedError{InterlockID: 4, Interlock: "fire damper", Condition: "open", Reason: fmt.Sprintf("tag %d by %s", tag, source)}
	}
	t.Cleanup(func() { InterlockGuard = nil })
	h, i3x, recipes := NewTagsHandler(conn, nil, nil, w), NewI3XHandler(conn, nil, nil, w), NewRecipesHandler(conn, w)
	t.Cleanup(func() { Recipes = nil })
	call := api("admin", 101, func(r gin.IRoutes) {
		r.POST("/tags/:id/write", h.Write)
		r.PUT("/i3x/:id/value", i3x.WritePropertyValue)
	})
	code, body := call("POST", "/tags/201/write", `{"value": true}`)
	if code != http.StatusConflict || body["code"] != "interlock_blocked" || body["interlock"] != "fire damper" || body["condition"] != "open" {
		t.Errorf("%d %v", code, body)
	}
	if code, body = call("PUT", "/i3x/tag-201/value", `{"value": true}`); code != http.StatusConflict || body["code"] != "INTERLOCK_BLOCKED" {
		t.Errorf("i3X: %d %v", code, body)
	}
	res := recipes.WriteTagValues(WithWriteSource(t.Context(), "batch:org-101"), 101, []TagValue{{TagID: 201, Value: "true"}, {TagID: 999, Value: "1"}})
	if len(res) != 2 || res[0].OK || res[1].OK || !strings.Contains(res[1].Error, "tag 201 by batch:org-101") {
		t.Errorf("batch: %+v", res)
	}
	if n := len(dev.commands()); n != 0 {
		t.Errorf("%d commands passed the interlock", n)
	}
}

// The values of a recipe leave together and each hears of its own device,
// the same tag twice included.
//
//nolint:gocyclo // one scenario, step by step
func TestTheValuesOfARecipeAreConfirmedOneByOne(t *testing.T) {
	conn := plantDB(t)
	addTag(t, conn, 201, 101, "Speed", "DB1.DBW0", "INT", ``)
	addTag(t, conn, 202, 101, "Time", "DB1.DBW2", "INT", ``)
	addTag(t, conn, 203, 101, "Locked", "DB1.DBW4", "INT", `write_access = 'admin'`)
	dev := &device{answer: func(gw string, cmd *models.WriteCommand) *models.WriteResult {
		if cmd.TagID == 202 {
			return &models.WriteResult{ID: cmd.ID, Message: "address out of range"}
		}
		return holds(gw, cmd)
	}}
	h := NewRecipesHandler(conn, NewWriter(conn, dev))
	t.Cleanup(func() { Recipes = nil })
	res := h.WriteTagValues(t.Context(), 101, []TagValue{{201, "1"}, {202, "2"}, {201, "3"}, {203, "4"}})
	if len(res) != 4 || !res[0].OK || res[1].OK || !strings.Contains(res[1].Error, "address out of range") || !res[2].OK || !res[3].OK {
		t.Fatalf("%+v", res)
	}
	if res[0].ReadBack != 1.0 || res[2].ReadBack != 3.0 {
		t.Errorf("read back %v and %v", res[0].ReadBack, res[2].ReadBack)
	}

	// A driver writes one value at a time: the time each may take is its own,
	// not that of the whole list.
	var turn sync.Mutex
	dev.answer = func(gw string, cmd *models.WriteCommand) *models.WriteResult {
		go func() {
			turn.Lock()
			defer turn.Unlock()
			time.Sleep(20 * time.Millisecond)
			dev.say(gw, holds(gw, cmd))
		}()
		return nil
	}
	h.writer.Timeout = 300 * time.Millisecond
	long := make([]TagValue, 40)
	for i := range long {
		long[i] = TagValue{201 + i%2, strconv.Itoa(i)}
	}
	for i, r := range h.WriteTagValues(t.Context(), 101, long) {
		if !r.OK || r.ReadBack != float64(i) {
			t.Fatalf("value %d of %d: %+v", i, len(long), r)
		}
	}
	// A gateway that says nothing is not sent the rest.
	dev.answer = func(string, *models.WriteCommand) *models.WriteResult { return nil }
	before := len(dev.commands())
	for i, r := range h.WriteTagValues(t.Context(), 101, long) {
		if r.OK || r.Error == "" || (i > 10 && !strings.HasPrefix(r.Error, "not sent")) {
			t.Errorf("value %d to a gateway that is off: %+v", i, r)
		}
	}
	if n := len(dev.commands()) - before; n > onTheirWay {
		t.Errorf("%d commands to a gateway that is off", n)
	}

	// Putting a tag kept for administrators in a recipe is an
	// administrator's decision.
	values := []recipeValueInput{{TagID: 201, Value: "1"}, {TagID: 203, Value: "1"}}
	if err := h.checkTags(t.Context(), values, 101, false); !errors.Is(err, ErrWriteAdminOnly) {
		t.Errorf("an operator's recipe: %v", err)
	}
	if err := h.checkTags(t.Context(), values, 101, true); err != nil {
		t.Errorf("an administrator's recipe: %v", err)
	}
	if err := h.checkTags(t.Context(), values, 102, true); err == nil {
		t.Error("another organization's tags entered a recipe")
	}
}

// What a tag reads is checked against its gateway whenever it changes: by the
// JSON path alone, and by going back to an earlier configuration.
func TestWhatATagReadsIsChecked(t *testing.T) {
	conn := plantDB(t)
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE gateways SET driver_type = 'MQTT' WHERE id = 103`)
	addTag(t, conn, 201, 103, "Temperature", "plant/oven", "REAL", `json_path = 'a.b'`)
	addTag(t, conn, 202, 101, "Speed", "DB1.DBD0", "REAL", ``)
	h := NewTagsHandler(conn, nil, nil, nil)
	call := api("admin", 101, func(r gin.IRoutes) {
		r.PUT("/tags/:id", h.Update)
		r.POST("/tags/:id/revisions/:rev/restore", h.Restore)
	})
	if code, r := call("PUT", "/tags/201", `{"json_path":"a["}`); code != 400 {
		t.Errorf("a path that is not one: %d %v", code, r)
	}
	if code, r := call("PUT", "/tags/201", `{"json_path":"a.c"}`); code != 200 || r["json_path"] != "a.c" {
		t.Errorf("%d %v", code, r)
	}
	exec(`UPDATE gateways SET driver_type = 'MODBUS_TCP' WHERE id = 101`)
	if code, r := call("PUT", "/tags/202", `{"code":"40001"}`); code != 200 {
		t.Fatalf("%d %v", code, r)
	}
	if code, r := call("POST", "/tags/202/revisions/1/restore", ``); code != 400 {
		t.Errorf("an S7 address on a Modbus gateway: %d %v", code, r)
	}
	if code, r := call("PUT", "/tags/202", `{"description":"later"}`); code != 200 {
		t.Fatalf("%d %v", code, r)
	}
	if code, r := call("POST", "/tags/202/revisions/2/restore", ``); code != 200 || r["description"] != "" || r["code"] != "40001" {
		t.Errorf("%d %v", code, r)
	}
}
