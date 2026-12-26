package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

func TestRedisCurrentValues(t *testing.T) {
	store := map[string]string{
		"realtime:1": `{"v":12.5,"ts":1000,"q":0}`,
		"realtime:2": `{"v":true,"ts":1000,"q":1}`,
		"realtime:3": `{"v":"n/a","ts":1000,"q":0}`,
		"realtime:4": `not json`,
	}
	get := func(k string) (string, error) {
		if v, ok := store[k]; ok {
			return v, nil
		}
		return "", errors.New("nil")
	}
	cur := RedisCurrentValues(get)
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
	negative, long := -1.0, strings.Repeat("m", 33)
	r := CalcRequest{Alias: "  energia ", Expression: "x"}
	if err := r.normalize(); err != nil || r.Alias != "energia" || r.Trigger != calc.OnChange {
		t.Fatalf("%v %+v", err, r)
	}
	for _, bad := range []CalcRequest{
		{Alias: ""},
		{Alias: "x", Trigger: "periodic"},
		{Alias: "x", Trigger: "periodic", PeriodMs: 100},
		{Alias: "x", Trigger: "on_change", PeriodMs: 1000},
		{Alias: "x", Trigger: "sometimes"},
		{Alias: "x", Deadband: &negative},
		{Alias: "x", Unit: &long},
	} {
		b := bad
		if b.normalize() == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
}

// A change of a calculated tag is of the fields given and of nothing else.
func TestACalculatedTagKeepsWhatIsNotGiven(t *testing.T) {
	a := newHistoryAPI(t)
	a.Exec(`ALTER TABLE gateways ADD connection_config JSONB, ADD scan_rate_ms INT, ADD enabled BOOL`)
	a.Exec(`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`)
	a.Exec(`CREATE TABLE calculated_tags (tag_id INT PRIMARY KEY, org_id INT, expression TEXT, inputs INT[], bindings JSONB, trigger TEXT,
		period_ms INT, enabled BOOL, description TEXT, created_by INT, updated_at TIMESTAMPTZ DEFAULT now())`)
	a.Exec(`CREATE TABLE calc_status (tag_id INT, last_value FLOAT8, last_quality INT, last_eval_at TIMESTAMPTZ, last_error TEXT, evaluations BIGINT)`)
	h := NewCalcHandler(a.DB.DB, nil, nil)
	a.r.POST("/api/calculated-tags", h.CreateCalculated)
	a.r.PUT("/api/calculated-tags/:id", h.UpdateCalculated)

	type settings struct {
		Alias, Unit, Expression, Trigger, Description string
		Decimals                                      int
		Deadband                                      float64
		Historize, Enabled                            bool
	}
	var got struct {
		TagID int `json:"tag_id"`
		settings
	}
	is := func(when string, want settings) {
		t.Helper()
		if got.settings != want {
			t.Errorf("%s: %+v, not %+v", when, got.settings, want)
		}
	}
	a.ok(boss, "POST", "/api/calculated-tags", map[string]any{"area_id": 1, "alias": "plain", "expression": "level"}, &got)
	is("a new one", settings{Alias: "plain", Expression: "level", Trigger: calc.OnChange, Decimals: 2, Historize: true, Enabled: true})

	a.ok(boss, "POST", "/api/calculated-tags", map[string]any{"area_id": 1, "alias": "dose", "expression": "level * 2", "unit": "kg",
		"decimals": 3, "deadband": 0.5, "historize": false, "description": "what goes in"}, &got)
	want := settings{Alias: "dose", Unit: "kg", Expression: "level * 2", Trigger: calc.OnChange, Description: "what goes in", Decimals: 3,
		Deadband: 0.5, Enabled: true}
	is("created", want)
	path := fmt.Sprintf("/api/calculated-tags/%d", got.TagID)
	a.ok(boss, "PUT", path, map[string]any{"expression": "level * 3"}, &got)
	want.Expression = "level * 3"
	is("another expression", want)
	a.ok(boss, "PUT", path, map[string]any{"unit": "", "deadband": 0, "description": ""}, &got)
	want.Unit, want.Deadband, want.Description = "", 0, ""
	is("emptied", want)
}
