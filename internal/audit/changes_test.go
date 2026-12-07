package audit_test

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
)

// Every change made through the API is named by its route; GETs only when
// they export or download.
func TestChangeAction(t *testing.T) {
	cases := []struct {
		method, route, want string
	}{
		{"PUT", "/api/tags/:id", "tags.update"},
		{"POST", "/api/users", "users.create"},
		{"PUT", "/api/users/:id/permissions", "users.permissions.update"},
		{"DELETE", "/api/alarms/escalation-policies/:id", "alarms.escalation-policies.delete"},
		{"PUT", "/api/organizations/:id/modules", "organizations.modules.update"},
		{"PATCH", "/api/recipes/:id", "recipes.update"},
		{"GET", "/api/history/export", "history.export.export"},
		{"GET", "/api/reports/archive/:id/files/:format", "reports.archive.files.export"},
		{"GET", "/api/erp/connectors/:id/export.csv", "erp.connectors.export.csv.export"},
		{"GET", "/api/tags", ""},
		{"GET", "/health", ""},
		{"POST", "/oauth/token", ""},
		{"OPTIONS", "/api/tags", ""},
	}
	for _, c := range cases {
		got, ok := audit.ChangeAction(c.method, c.route)
		if (c.want == "") == ok || got != c.want {
			t.Errorf("%s %s: %q %v, want %q", c.method, c.route, got, ok, c.want)
		}
	}
	long, ok := audit.ChangeAction("PUT", "/api/organizations/:id/a-very-long-resource-name/with/many/segments/inside")
	if !ok || len(long) > 50 {
		t.Errorf("the action must fit the column: %q (%d)", long, len(long))
	}
}
