package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

func TestRedisCurrentValues(t *testing.T) {
	cur := RedisCurrentValues(kept{
		"realtime:1": `{"v":12.5,"ts":1000,"q":0}`,
		"realtime:2": `{"v":true,"ts":1000,"q":1}`,
		"realtime:3": `{"v":"n/a","ts":1000,"q":0}`,
		"realtime:4": `not json`,
	})
	if s, ok := cur(1); !ok || s.V != 12.5 || s.Q != calc.Good || s.Ts != 1000 {
		t.Fatalf("number: %+v %v", s, ok)
	}
	if s, ok := cur(2); !ok || s.V != 1 || s.Q != calc.Uncertain {
		t.Fatalf("bool: %+v", s)
	}
	if s, ok := cur(3); !ok || s.Q != calc.Bad {
		t.Fatalf("a text that is no number is a bad value: %+v", s)
	}
	for _, id := range []int{4, 5} {
		if _, ok := cur(id); ok {
			t.Fatalf("tag %d has no value", id)
		}
	}
}

func TestCalcErrorCodes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, syntaxErr := calc.Compile("1 +", nil, nil)
	for err, want := range map[error]string{
		&calc.CycleError{Path: []int{1, 2, 1}}: "dependency_cycle",
		syntaxErr:                              "invalid_expression",
		fmt.Errorf("alias is required"):        "invalid_definition",
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		calcError(c, err)
		var body map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusBadRequest || body["code"] != want {
			t.Errorf("%v: %d %v, want 400 %s", err, w.Code, body, want)
		}
	}
}

func TestCalcRequestNormalize(t *testing.T) {
	r := CalcRequest{Alias: "  energia ", Expression: "x"}
	if err := r.normalize(); err != nil || r.Alias != "energia" || r.Trigger != calc.OnChange {
		t.Fatalf("%v %+v", err, r)
	}
	for _, bad := range []CalcRequest{
		{Alias: "x", Trigger: "periodic"},
		{Alias: "x", Trigger: "periodic", PeriodMs: 100},
		{Alias: "x", Trigger: "sometimes"},
	} {
		b := bad
		if b.normalize() == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
}

// A change says only what changes: the rest of the tag stays, and what the
// tag has beyond its expression is its own.
//
//nolint:gocyclo // one scenario against Postgres, step by step
func TestACalculatedTagKeepsWhatAChangeDoesNotSay(t *testing.T) {
	conn := plantDB(t)
	addTag(t, conn, 201, 101, "flow", "DB1.DBD0", "REAL", "")
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO users (id, username, password_hash, role) VALUES (1, 'mario', 'x', 'admin') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	h := NewCalcHandler(conn, nil, nil)
	call := api("admin", 101, func(r gin.IRoutes) {
		r.POST("/c", h.CreateCalculated)
		r.PUT("/c/:id", h.UpdateCalculated)
	})
	code, made := call("POST", "/c", `{"alias":"flow m3/h","area_id":101,"expression":"t201 * 3.6","unit":"m³/h","decimals":1,"deadband":0.2,"description":"from the pump"}`)
	if code != 201 || made["historize"] != true || made["enabled"] != true {
		t.Fatalf("%d %v", code, made)
	}
	path := fmt.Sprintf("/c/%v", made["tag_id"])
	id := int(made["tag_id"].(float64))
	if _, err := conn.ExecContext(t.Context(), `UPDATE tags SET value_labels = '{"0":"dry"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	code, got := call("PUT", path, `{"trigger":"periodic","period_ms":5000}`)
	if code != 200 || got["unit"] != "m³/h" || got["deadband"] != 0.2 || got["description"] != "from the pump" || got["period_ms"] != 5000.0 {
		t.Fatalf("%d %v", code, got)
	}
	if code, got = call("PUT", path, `{"trigger":"on_change","unit":""}`); code != 200 || got["unit"] != "" || got["decimals"] != 1.0 || got["period_ms"] != 0.0 {
		t.Fatalf("%d %v", code, got)
	}
	tag, err := tagstore.Get(t.Context(), conn, id)
	if err != nil || tag.ValueLabels["0"] != "dry" || tag.Description != "from the pump" {
		t.Errorf("%+v %v", tag, err)
	}
	if revs, err := tagstore.Revisions(t.Context(), conn, id, 10); err != nil || len(revs) < 2 || revs[len(revs)-1].Username != "mario" {
		t.Errorf("the tag's history: %+v %v", revs, err)
	}
	for _, body := range []string{`{"alias":""}`, `{"decimals":40}`, `{"deadband":-1}`, `{"expression":"nothing + 1"}`, `{"trigger":"periodic","period_ms":1}`} {
		if code, got := call("PUT", path, body); code != 400 {
			t.Errorf("%s: %d %v", body, code, got)
		}
	}
	if code, got := call("POST", "/c", `{"alias":"FLOW m3/h","area_id":101,"expression":"1"}`); code != 400 {
		t.Errorf("a name already taken: %d %v", code, got)
	}
}
