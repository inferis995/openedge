package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// lotsCore is a core API that keeps the calls it got, for the MCP tools.
type lotsCore struct {
	calls []string
	body  map[string]interface{}
}

func newLotsCore(t *testing.T) (*lotsCore, *mcpServer) {
	t.Helper()
	k := &lotsCore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.calls = append(k.calls, r.Method+" "+r.URL.RequestURI())
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			k.body = nil
			_ = json.Unmarshal(b, &k.body)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/traceability/lots":
			// As the server does: code is the whole code.
			lots := map[string]string{"RAW-1": `{"id":7,"code":"RAW-1"}`, "1042": `{"id":8,"code":"1042"}`, "0042": `{"id":9,"code":"0042"}`}
			_, _ = w.Write([]byte(`[` + lots[r.URL.Query().Get("code")] + `]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/traceability/links" && k.body["lot_code"] == "HELD":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"lot HELD is in quarantine","code":"lot_not_available"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/scheduling/resources":
			_, _ = w.Write([]byte(`[{"id":3,"name":"Pressa 1","configured":true,"calendar":"24x7","shift_ids":[2],"efficiency_pct":90,
				"work_center":"PRESSE","active":false,"counters":{"good_tag_id":41,"total_tag_id":null,"scrap_tag_id":null,"counter_max":65535}}]`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return k, &mcpServer{client: api.New(srv.URL, "token", 2)}
}

func (k *lotsCore) last() string { return k.calls[len(k.calls)-1] }

func (k *lotsCore) want(t *testing.T, call string, body map[string]interface{}) {
	t.Helper()
	if k.last() != call {
		t.Errorf("call %q, want %q", k.last(), call)
	}
	if body != nil && !reflect.DeepEqual(k.body, body) {
		t.Errorf("body %v, want %v", k.body, body)
	}
}

// The lots are listed, consumed, produced and corrected through the tools.
func TestLotTools(t *testing.T) {
	k, s := newLotsCore(t)
	run := func(name string, args map[string]interface{}) error {
		_, err := s.executeTool(name, args)
		return err
	}
	if err := run("list_lots", map[string]interface{}{"q": "RAW", "kind": "raw", "limit": float64(20)}); err != nil {
		t.Fatal(err)
	}
	k.want(t, "GET /api/traceability/lots?kind=raw&limit=20&q=RAW", nil)

	// A lot nobody received is made only when asked, with what was received.
	if err := run("record_lot_movement", map[string]interface{}{"kind": "consumed", "order_id": float64(5), "lot_code": "123", "quantity": 4.5,
		"create_lot": true, "lot_quantity": float64(100)}); err != nil {
		t.Fatal(err)
	}
	k.want(t, "POST /api/traceability/links", map[string]interface{}{"kind": "consumed", "order_id": 5.0, "lot_code": "123", "quantity": 4.5,
		"create_lot": true, "lot_quantity": 100.0})
	// A refusal says why, so that the agent can tell the person.
	if err := run("record_lot_movement", map[string]interface{}{"kind": "consumed", "order_id": float64(5), "lot_code": "HELD"}); err == nil ||
		!strings.Contains(err.Error(), "lot_not_available") {
		t.Errorf("refused movement: %v", err)
	}
	if err := run("record_lot_movement", map[string]interface{}{"kind": "consumed", "lot_code": "RAW-1"}); err == nil {
		t.Error("a movement without its order accepted")
	}

	// Only the fields given are changed.
	if err := run("update_lot", map[string]interface{}{"lot": "RAW-1", "quantity": float64(120), "expiry_date": "", "seen_status": "available"}); err != nil {
		t.Fatal(err)
	}
	k.want(t, "PUT /api/traceability/lots/7", map[string]interface{}{"quantity": 120.0, "expiry_date": "", "seen_status": "available"})
	if err := run("update_lot", map[string]interface{}{"lot": "RAW-1"}); err == nil {
		t.Error("a change that changes nothing accepted")
	}
	// A code made of digits is a code; an id is given as one.
	for _, c := range []struct {
		lot  map[string]interface{}
		call string
	}{
		{map[string]interface{}{"lot": "1042"}, "PUT /api/traceability/lots/8"},
		{map[string]interface{}{"lot": float64(1042)}, "PUT /api/traceability/lots/8"},
		{map[string]interface{}{"lot": "0042"}, "PUT /api/traceability/lots/9"},
		{map[string]interface{}{"lot_id": float64(1042)}, "PUT /api/traceability/lots/1042"},
		{map[string]interface{}{"lot": "7"}, ""},
		{map[string]interface{}{}, ""},
	} {
		c.lot["status"] = "blocked"
		k.calls = []string{""}
		err := run("update_lot", c.lot)
		if (err != nil) != (c.call == "") {
			t.Errorf("%v: %v", c.lot, err)
		}
		if c.call != "" {
			k.want(t, c.call, map[string]interface{}{"status": "blocked"})
		} else if strings.HasPrefix(k.last(), "PUT") {
			t.Errorf("%v: %s", c.lot, k.last())
		}
	}
	if ro := annotateTool("list_lots").ReadOnlyHint; ro == nil || !*ro {
		t.Error("list_lots is read-only")
	}
}

// An entry sent again with its client_id is recorded once: the tools pass it.
func TestQuantityToolsNameTheEntry(t *testing.T) {
	k, s := newLotsCore(t)
	for name, path := range map[string]string{"add_order_quantity": "POST /api/production-orders/5/quantities",
		"add_operation_quantity": "POST /api/production-orders/5/operations/9/quantities"} {
		if _, err := s.executeTool(name, map[string]interface{}{"order_id": float64(5), "operation_id": float64(9), "good": float64(3),
			"client_id": "shift-A-1"}); err != nil {
			t.Fatal(err)
		}
		k.want(t, path, map[string]interface{}{"good": 3.0, "client_id": "shift-A-1"})
	}
}

// Giving a machine its counters leaves its calendar and the rest as they are.
func TestMachineCountersTool(t *testing.T) {
	k, s := newLotsCore(t)
	if _, err := s.executeTool("set_machine_counters", map[string]interface{}{"asset_id": float64(3), "scrap_tag_id": float64(42), "good_tag_id": float64(0)}); err != nil {
		t.Fatal(err)
	}
	k.want(t, "PUT /api/scheduling/resources/3", map[string]interface{}{"calendar": "24x7", "shift_ids": []interface{}{2.0}, "efficiency_pct": 90.0,
		"work_center": "PRESSE", "active": false,
		"counters": map[string]interface{}{"good_tag_id": nil, "total_tag_id": nil, "scrap_tag_id": 42.0, "counter_max": 65535.0}})
	if _, err := s.executeTool("set_machine_counters", map[string]interface{}{"asset_id": float64(99), "good_tag_id": float64(1)}); err == nil {
		t.Error("a machine that is not there accepted")
	}
	if _, err := s.executeTool("list_schedule_machines", nil); err != nil {
		t.Fatal(err)
	}
	k.want(t, "GET /api/scheduling/resources", nil)
}
