package cmd

import "testing"

func TestMESERPTools(t *testing.T) {
	k, s := newLotsCore(t)
	n := func(v int) float64 { return float64(v) }
	type m = map[string]interface{}
	for _, c := range []struct {
		tool string
		args m
		call string
		body m
	}{
		{"list_erp_connectors", nil, "GET /api/erp/connectors", nil},
		{"test_erp_connector", m{"connector_id": n(2)}, "POST /api/erp/connectors/2/test", m{}},
		{"run_erp_connector", m{"connector_id": n(2)}, "POST /api/erp/connectors/2/run", m{}},
		{"list_erp_messages", m{"status": "all", "order_id": n(4)}, "GET /api/erp/messages?limit=50&order_id=4&status=all", nil},
		{"send_erp_message", m{"message_id": n(7)}, "POST /api/erp/messages/7/resend", m{}},
		{"settle_erp_message", m{"message_id": n(7), "external_id": "C-1"}, "POST /api/erp/messages/7/settle", m{"external_id": "C-1"}},
		{"list_erp_import_errors", m{"connector_id": n(2)}, "GET /api/erp/import-errors?connector_id=2", nil},
	} {
		if _, err := s.executeTool(c.tool, c.args); err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		k.want(t, c.call, c.body)
	}
	if _, err := s.executeTool("send_erp_message", m{}); err == nil {
		t.Error("a message with no id sent")
	}
	if d := annotateTool("send_erp_message").DestructiveHint; d == nil || !*d {
		t.Error("sending to the ERP is not marked as such")
	}
	if r := annotateTool("test_erp_connector").ReadOnlyHint; r != nil {
		t.Error("a connection test signs in to the ERP: a read-only token may not")
	}
}
