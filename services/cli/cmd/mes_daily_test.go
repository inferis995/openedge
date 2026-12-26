package cmd

import "testing"

// The daily tools call the right endpoints and send only what was given.
func TestMESDailyTools(t *testing.T) {
	k, s := newLotsCore(t)
	n := func(v int) float64 { return float64(v) }
	type m = map[string]interface{}
	for _, c := range []struct {
		tool string
		args m
		call string
		body m
	}{
		{"update_production_order", m{"order_id": n(5), "quantity": n(120), "asset_id": n(0)}, "PUT /api/production-orders/5", m{"quantity": 120.0, "asset_id": 0.0}},
		{"set_production_order_status", m{"order_id": n(5), "action": "cancel", "reason": "withdrawn"}, "POST /api/production-orders/5/actions", m{"action": "cancel", "reason": "withdrawn"}},
		{"add_order_quantity", m{"order_id": n(5), "scrap": n(2), "defect_id": n(4), "rework": n(1)}, "POST /api/production-orders/5/quantities", m{"scrap": 2.0, "defect_id": 4.0, "rework": 1.0}},
		{"list_scrap_reasons", nil, "GET /api/production-orders/scrap-reasons", nil},
		{"list_production_roles", nil, "GET /api/production-orders/roles", nil},
		{"record_downtime", m{"asset_id": n(3), "start_at": "2026-12-01T10:00:00Z", "end_at": "2026-12-01T10:10:00Z"}, "POST /api/downtime/events",
			m{"asset_id": 3.0, "start_at": "2026-12-01T10:00:00Z", "end_at": "2026-12-01T10:10:00Z"}},
		{"correct_downtime", m{"event_id": n(9), "end_at": "2026-12-01T10:05:00Z", "reason": "x"}, "PUT /api/downtime/events/9", m{"end_at": "2026-12-01T10:05:00Z", "reason": "x"}},
		{"split_downtime", m{"event_id": n(9), "at": "2026-12-01T10:05:00Z"}, "POST /api/downtime/events/9/split", m{"at": "2026-12-01T10:05:00Z"}},
		{"void_downtime", m{"event_id": n(9), "reason": "x"}, "POST /api/downtime/events/9/void", m{"reason": "x"}},
	} {
		if _, err := s.executeTool(c.tool, c.args); err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		k.want(t, c.call, c.body)
	}
	if _, err := s.executeTool("update_production_order", m{"order_id": n(5)}); err == nil {
		t.Error("a change that changes nothing accepted")
	}
	if d := annotateTool("void_downtime").DestructiveHint; d == nil || !*d {
		t.Error("voiding a stop is not marked destructive")
	}
	if r := annotateTool("get_production_report").ReadOnlyHint; r == nil || !*r {
		t.Error("the report is read-only")
	}
}
