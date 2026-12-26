package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
)

// Deleting a site takes its areas, gateways and tags with it. It used to begin
// with a table that never existed, so no site could be deleted.
func TestSiteDelete(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	if _, err := d.ExecContext(ctx, `
		TRUNCATE organizations CASCADE;
		INSERT INTO organizations (id, name) VALUES (1, 'A'), (2, 'B');
		INSERT INTO sites (id, org_id, name) VALUES (1, 1, 'S1'), (2, 2, 'B1');
		INSERT INTO areas (id, site_id, name) VALUES (1, 1, 'a'), (2, 2, 'a');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (1, 1, 'g', 'MODBUS_TCP', '{}'), (2, 2, 'g', 'MODBUS_TCP', '{}');
		INSERT INTO tags (gateway_id, alias, code, data_type) VALUES (1, 'x', '40001', 'INT'), (1, 'y', '40002', 'INT'), (2, 'x', '40001', 'INT')`); err != nil {
		t.Fatal(err)
	}
	h := NewSitesHandler(d, nil, nil)

	c, w := zoneRequest(t, http.MethodDelete, "/api/sites/2", "2", "", 1)
	h.Delete(c)
	if w.Code != http.StatusForbidden {
		t.Fatalf("site of another organization: %d %s", w.Code, w.Body)
	}

	c, _ = zoneRequest(t, http.MethodDelete, "/api/sites/1", "1", "", 1)
	h.Delete(c)
	if got := c.Writer.Status(); got != http.StatusNoContent {
		t.Fatalf("delete: %d", got)
	}
	for table, want := range map[string]int{"sites": 1, "areas": 1, "gateways": 1, "tags": 1} {
		var n int
		if err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != want {
			t.Errorf("%s left: %d, want %d (%v)", table, n, want, err)
		}
	}
}
