package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// GET /api/security/compliance against Postgres: the figures are the ones
// of the caller's organization only, a drill is not an open incident, a
// module switched off is said to be off, and a register that cannot be read
// is not an empty one.
func TestComplianceTellsTheOrganizationsOwnFigures(t *testing.T) {
	conn := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	db.MigrateAssessment(ctx, conn)
	db.MigrateOTAssets(ctx, conn)
	db.MigrateOTIDSRisk(ctx, conn)
	db.MigrateNIS2Incidents(ctx, conn)
	compliancetest.Exec(t, conn,
		`CREATE TABLE edge_agents (id SERIAL PRIMARY KEY, org_id INT, name TEXT, agent_version TEXT)`,
		`CREATE TABLE edge_releases (id SERIAL PRIMARY KEY, version TEXT, is_stable BOOLEAN, published_at TIMESTAMPTZ DEFAULT now())`,
		`INSERT INTO edge_releases (version, is_stable, published_at) VALUES ('v3.1.0', true, now() - interval '9 days'),
			('v3.2.0', true, now() - interval '1 day'), ('v3.3.0-rc1', false, now())`,
		`INSERT INTO edge_agents (org_id, name, agent_version) VALUES (1, 'a', '3.2.0'), (1, 'b', 'v3.1.0'), (1, 'c', NULL), (2, 'r', '3.2.0')`,
		// Acme: one open incident, known for four days with nothing sent (the
		// 24 h and 72 h deadlines are over); a drill and a closed one. Rival: three.
		`INSERT INTO incidents (org_id, number, title, status, detected_at, aware_at, significant, drill) VALUES
			(1, 'INC-1', 'Ransomware', 'open', now() - interval '4 days', now() - interval '4 days', true, false),
			(1, 'INC-2', 'Drill', 'open', now() - interval '4 days', now() - interval '4 days', true, true),
			(1, 'INC-3', 'Old', 'closed', now() - interval '90 days', now() - interval '90 days', true, false),
			(2, 'INC-1', 'x', 'open', now(), now(), NULL, false), (2, 'INC-2', 'y', 'open', now(), now(), NULL, false), (2, 'INC-3', 'z', 'open', now(), now(), NULL, false)`,
		`INSERT INTO ot_assets (org_id, name, lifecycle) VALUES (1, 'PLC 1', 'in_service'), (1, 'PLC 2', 'decommissioned'), (2, 'PLC R', 'in_service')`,
		`INSERT INTO ot_advisories (org_id, tracking_id) VALUES (1, 'SSA-1'), (2, 'SSA-1')`,
		`INSERT INTO ot_advisory_vulns (org_id, advisory_id, cve) VALUES (1, 1, 'CVE-1'), (1, 1, 'CVE-2'), (1, 1, 'CVE-3'), (2, 2, 'CVE-1')`,
		`INSERT INTO ot_vuln_matches (org_id, asset_id, vuln_id, status) VALUES (1, 1, 1, 'suggested'), (1, 1, 2, 'confirmed'), (1, 1, 3, 'dismissed'),
			(1, 2, 1, 'suggested'), (2, 3, 4, 'suggested')`,
		`INSERT INTO ot_risks (org_id, number, title, status) VALUES (1, 'R-1', 'a', 'draft'), (1, 'R-2', 'b', 'assessed'), (2, 'R-1', 'c', 'draft')`)
	h := NewSecurityHandler(conn)
	read := func(org int) map[string]ComplianceCheck {
		t.Helper()
		w := forecastCall(t, h.Compliance, http.MethodGet, "/api/security/compliance", nil, org, nil)
		var list []ComplianceCheck
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != http.StatusOK {
			t.Fatalf("org %d: %d %s", org, w.Code, w.Body)
		}
		out := map[string]ComplianceCheck{}
		for _, c := range list {
			out[c.ID] = c
		}
		return out
	}
	expect := func(got map[string]ComplianceCheck, want map[string]string) {
		t.Helper()
		for id, s := range want {
			if c := got[id]; !strings.Contains(c.Detail, s) || c.State != checkNotAssessed {
				t.Errorf("%s: %+v does not say %q", id, c, s)
			}
		}
	}

	expect(read(1), map[string]string{
		"risk_management":    "2 scenari di rischio OT registrati, 1 ancora in bozza",
		"incident_handling":  "1 incidente aperto nel registro, 2 scadenze di notifica superate",
		"supply_chain":       "3 scatole edge registrate, 1 con una versione diversa dall'ultima pubblicata (3.2.0), 1 senza versione dichiarata",
		"vulnerability_mgmt": "1 asset OT in inventario, 1 advisory importato, 1 vulnerabilità da verificare e 1 confermata",
	})
	expect(read(2), map[string]string{
		"risk_management":    "1 scenario di rischio OT registrato, 1 ancora in bozza",
		"incident_handling":  "3 incidenti aperti nel registro, nessuna scadenza di notifica superata",
		"supply_chain":       "1 scatola edge registrata, nessuna con una versione diversa",
		"vulnerability_mgmt": "1 asset OT in inventario, 1 advisory importato, 1 vulnerabilità da verificare e 0 confermate",
	})
	// A global administrator has no organization: no figures of anybody.
	for id, c := range read(0) {
		if strings.Contains(c.Detail, "registrat") && c.State == checkNotAssessed {
			t.Errorf("%s shows figures without an organization: %q", id, c.Detail)
		}
	}

	compliancetest.Exec(t, conn, `INSERT INTO organization_modules VALUES (1, 'nis2_incidents', false), (1, 'ot_risk', false)`,
		`ALTER TABLE ot_advisories RENAME TO ot_advisories_gone`)
	got := read(1)
	expect(got, map[string]string{"incident_handling": "non è attivo", "risk_management": "non è attivo", "vulnerability_mgmt": noFigures})
	if got["incident_handling"].Link != "" || got["vulnerability_mgmt"].Link != linkVulns {
		t.Errorf("links: %q, %q", got["incident_handling"].Link, got["vulnerability_mgmt"].Link)
	}
}
