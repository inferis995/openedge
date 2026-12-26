package handlers

import (
	"context"
	"net/http"
	"testing"
)

// Deleting a site takes its areas, gateways and tags with it. It used to begin
// with a table that never existed, so no site could be deleted.
func TestSiteDelete(t *testing.T) {
	d := zonesDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT NOT NULL REFERENCES sites(id) ON DELETE RESTRICT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT NOT NULL REFERENCES areas(id) ON DELETE RESTRICT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT NOT NULL REFERENCES gateways(id))`,
		`CREATE TABLE IF NOT EXISTS users (id SERIAL PRIMARY KEY, username TEXT, role TEXT)`,
		`CREATE TABLE user_sites (user_id INT, site_id INT)`,
		`CREATE TABLE user_areas (user_id INT, area_id INT)`,
		`INSERT INTO areas (site_id) VALUES (1), (2)`,
		`INSERT INTO gateways (area_id) VALUES (1), (2)`,
		`INSERT INTO tags (gateway_id) VALUES (1), (1), (2)`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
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
