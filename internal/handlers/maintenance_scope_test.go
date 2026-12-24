package handlers

import (
	"context"
	"testing"
)

// An organization's maintenance window silences its own alarms: not another
// organization's, nor the platform's own events (organization 0).
func TestMaintenanceWindowsSilenceTheirOwnOrganization(t *testing.T) {
	db := schemaDB(t,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE maintenance_windows (id SERIAL PRIMARY KEY, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ, org_id INT)`,
		`INSERT INTO maintenance_windows (start_at, end_at, org_id) VALUES
			(NOW() - INTERVAL '1 hour', NOW() + INTERVAL '1 hour', 1), (NOW() - INTERVAL '2 hours', NOW() - INTERVAL '1 hour', 2)`)
	for org, want := range map[int]bool{1: true, 2: false, 0: false} {
		if got := IsInMaintenance(db, org); got != want {
			t.Errorf("organization %d in maintenance: %v", org, got)
		}
	}
	if _, err := db.ExecContext(context.Background(), `INSERT INTO maintenance_windows (start_at, end_at) VALUES (NOW() - INTERVAL '1 hour', NOW() + INTERVAL '1 hour')`); err != nil {
		t.Fatal(err)
	}
	for _, org := range []int{0, 1, 2} {
		if !IsInMaintenance(db, org) {
			t.Errorf("the platform's window does not silence organization %d", org)
		}
	}
}
