package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The BACnet tools reach the endpoints they name, with point codes turned
// into the device, type and instance the import endpoint takes.
func TestBACnetTools(t *testing.T) {
	var calls []string
	var lastBody map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		lastBody = nil
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &lastBody)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}

	if _, err := s.executeTool("scan_bacnet_network", map[string]interface{}{"gateway_id": float64(4), "targets": []interface{}{"10.0.0.5"}}); err != nil {
		t.Fatal(err)
	}
	if lastBody["targets"].([]interface{})[0] != "10.0.0.5" {
		t.Errorf("scan body %v", lastBody)
	}
	if _, err := s.executeTool("list_bacnet_devices", map[string]interface{}{"gateway_id": float64(4), "device": float64(1001), "q": "AHU 01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.executeTool("import_bacnet_points", map[string]interface{}{
		"gateway_id": float64(4), "devices": []interface{}{float64(1002)}, "points": "1001/analog-input:3, 1001/BV:7",
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/gateways/4/bacnet/discover", "GET /api/gateways/4/bacnet/devices/1001/objects?q=AHU+01", "POST /api/gateways/4/bacnet/import"}
	for i, w := range want {
		if i >= len(calls) || calls[i] != w {
			t.Fatalf("calls %v, want %v", calls, want)
		}
	}
	pts := lastBody["points"].([]interface{})
	p0 := pts[0].(map[string]interface{})
	if len(pts) != 2 || p0["type"] != "AI" || p0["device"] != float64(1001) || p0["instance"] != float64(3) || lastBody["historize"] != true {
		t.Errorf("import body %v", lastBody)
	}
	if lastBody["devices"].([]interface{})[0] != float64(1002) {
		t.Errorf("devices %v", lastBody["devices"])
	}
	calls = nil
	if _, err := s.executeTool("release_bacnet_command", map[string]interface{}{"tag_id": float64(42)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.executeTool("list_bacnet_alarms", map[string]interface{}{"gateway_id": float64(4), "all": true}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != "POST /api/tags/42/release" || calls[1] != "GET /api/gateways/4/bacnet/alarms?all=1" {
		t.Errorf("calls %v", calls)
	}
	if a := annotateTool("release_bacnet_command"); a.DestructiveHint == nil || !*a.DestructiveHint {
		t.Error("a release is not marked destructive")
	}
	calls = nil
	if _, err := s.executeTool("list_bacnet_schedules", map[string]interface{}{"gateway_id": float64(4), "device": float64(1001), "refresh": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.executeTool("set_bacnet_schedule", map[string]interface{}{"gateway_id": float64(4), "device": float64(1001),
		"kind": "calendar", "instance": float64(1), "doc": map[string]interface{}{"dates": []interface{}{map[string]interface{}{"date": "2026-12-08"}}}}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[0] != "POST /api/gateways/4/bacnet/devices/1001/schedules/refresh" ||
		calls[2] != "PUT /api/gateways/4/bacnet/devices/1001/schedules/calendar/1" {
		t.Errorf("calls %v", calls)
	}
	calls = nil
	if _, err := s.executeTool("list_bacnet_trendlogs", map[string]interface{}{"gateway_id": float64(4)}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != "GET /api/gateways/4/bacnet/trendlogs" {
		t.Errorf("calls %v", calls)
	}
	if _, err := s.executeTool("set_bacnet_schedule", map[string]interface{}{"gateway_id": float64(4), "kind": "weekly", "doc": map[string]interface{}{}}); err == nil {
		t.Error("a bad kind accepted")
	}
	// A point without its device, and nothing at all, are refused here.
	for _, args := range []map[string]interface{}{
		{"gateway_id": float64(4), "points": []interface{}{"AI:3"}},
		{"gateway_id": float64(4)},
		{"points": []interface{}{"1/AI:3"}},
	} {
		if _, err := s.executeTool("import_bacnet_points", args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}
