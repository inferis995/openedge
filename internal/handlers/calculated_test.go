package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
		{Alias: "x", Deadband: -1},
	} {
		b := bad
		if b.normalize() == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
}
