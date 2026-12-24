package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

const schedView = `{"plan":{"id":4,"name":"P","status":"draft","rule":"edd"},"kpi":{"scheduled":3,"late_orders":1},
	"conflicts":[{"kind":"late","severity":"warning","message":"order OP-B ends after its due date"}],
	"resources":[{"id":1,"name":"Pressa 1"},{"id":2,"name":"Pressa 2"}],
	"orders":[{"id":10,"code":"OP-A"},{"id":11,"code":"OP-B"}],
	"ops":[{"key":"op:2","order_id":10,"name":"Piega","status":"pending","placed":true,"resource":2,"start":"2026-12-07T08:00:00Z","end":"2026-12-07T09:00:00Z"},
	       {"key":"op:1","order_id":10,"name":"Taglio","status":"ready","placed":true,"resource":1,"start":"2026-12-07T06:00:00Z","end":"2026-12-07T07:00:00Z","pinned":true},
	       {"key":"ord:11","order_id":11,"name":"ART","status":"pending","placed":true,"resource":1,"start":"2026-12-07T07:00:00Z","end":"2026-12-07T08:00:00Z","late":true},
	       {"key":"ord:12","order_id":12,"name":"X","status":"pending","placed":false}]}`

// The scheduling tools call the right endpoints, cut a plan down to what an
// agent needs, return a refused move's conflicts, and say that a
// switched-off module is switched off.
//
//nolint:gocyclo // one call per tool against a scripted server
func TestSchedulingTools(t *testing.T) {
	var calls []string
	var lastBody map[string]interface{}
	off := false
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		lastBody = nil
		_ = json.Unmarshal(b, &lastBody)
		switch {
		case off:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"module 'scheduling' is disabled for this organization","code":"module_disabled","module":"scheduling"}`))
		case strings.HasSuffix(r.URL.Path, "/moves"):
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"the move conflicts with the plan","code":"conflict","conflicts":[{"kind":"capacity","severity":"error"}]}`))
		case r.URL.Path == "/api/scheduling/plans/published", r.URL.Path == "/api/scheduling/plans", strings.HasSuffix(r.URL.Path, "/run"):
			_, _ = w.Write([]byte(schedView))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}

	out, err := s.executeTool("get_production_schedule", map[string]interface{}{"asset_id": float64(1)})
	if err != nil {
		t.Fatal(err)
	}
	var sum schedPlanSummary
	if err = json.Unmarshal([]byte(out), &sum); err != nil {
		t.Fatal(err)
	}
	if calls[0] != "GET /api/scheduling/plans/published" || len(sum.Ops) != 2 || sum.Ops[0].Key != "op:1" || sum.Ops[1].Order != "OP-B" ||
		!sum.Ops[1].Late || sum.Ops[0].Machine != "Pressa 1" {
		t.Fatalf("plan summary: %v %+v", calls, sum.Ops)
	}
	out, _ = s.executeTool("get_production_schedule", map[string]interface{}{"order": "op-a", "limit": float64(1)})
	_ = json.Unmarshal([]byte(out), &sum)
	if len(sum.Ops) != 1 || sum.More != 1 {
		t.Fatalf("by order, limited: %+v", sum)
	}
	if _, err = s.executeTool("run_production_schedule", map[string]interface{}{"rule": "setup", "replan": true}); err != nil {
		t.Fatal(err)
	}
	if got := calls[len(calls)-1]; got != "POST /api/scheduling/plans" || lastBody["rule"] != "setup" || lastBody["replan"] != true {
		t.Fatalf("run: %s %v", got, lastBody)
	}
	if _, err = s.executeTool("run_production_schedule", map[string]interface{}{"plan_id": float64(4), "direction": "backward"}); err != nil {
		t.Fatal(err)
	}
	if got := calls[len(calls)-1]; got != "POST /api/scheduling/plans/4/run" || lastBody["direction"] != "backward" {
		t.Fatalf("rerun: %s %v", got, lastBody)
	}
	_, err = s.executeTool("move_scheduled_operation", map[string]interface{}{"plan_id": float64(4), "key": "op:2", "asset_id": float64(1),
		"start": "2026-12-07T06:30:00+01:00"})
	if err == nil || !strings.Contains(err.Error(), "capacity") {
		t.Fatalf("a refused move returns its conflicts: %v", err)
	}
	if lastBody["key"] != "op:2" || lastBody["resource"] != float64(1) || lastBody["start"] != "2026-12-07T06:30:00+01:00" {
		t.Fatalf("move body %v", lastBody)
	}
	if _, err := s.executeTool("move_scheduled_operation", map[string]interface{}{"plan_id": float64(4), "key": "op:2", "asset_id": float64(1),
		"start": "tomorrow"}); err == nil {
		t.Fatal("a start that is not RFC 3339")
	}
	if _, err := s.executeTool("publish_production_schedule", map[string]interface{}{"plan_id": float64(4)}); err != nil {
		t.Fatal(err)
	}
	if got := calls[len(calls)-1]; got != "POST /api/scheduling/plans/4/publish" {
		t.Fatalf("publish: %s", got)
	}
	off = true
	if _, err := s.executeTool("get_schedule_status", nil); err == nil || !strings.Contains(err.Error(), `module "scheduling" is switched off`) {
		t.Fatalf("switched-off module: %v", err)
	}
	// Eight tools, annotated: reading is read-only.
	n := 0
	for _, tool := range schedulingTools() {
		n++
		a := annotateTool(tool.Name)
		ro := a.ReadOnlyHint != nil && *a.ReadOnlyHint
		if ro != (strings.HasPrefix(tool.Name, "list_") || strings.HasPrefix(tool.Name, "get_")) {
			t.Errorf("%s read-only %v", tool.Name, ro)
		}
	}
	if n != 8 {
		t.Fatalf("%d tools", n)
	}
}
