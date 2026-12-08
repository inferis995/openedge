package nis2

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/otids"
)

func TestSeverityOfDetection(t *testing.T) {
	for in, want := range map[string]string{"critical": "critical", "high": "high", "warning": "medium", "info": "low"} {
		if got := severityOfDetection(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// An IDS detection opens a NIS2 incident (Postgres, OPENEDGE_TEST_DSN):
// source ot_finding, linked to the detection's OT assets and its alarm, the
// detection's id in the source reference (and remediation actions take
// every block's source); an organization with the module
// off answers that there is no incident module.
func TestIncidentFromDetection(t *testing.T) {
	conn := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	compliancetest.Exec(t, conn,
		`ALTER TABLE gateways ADD COLUMN driver_type TEXT NOT NULL DEFAULT 'S7', ADD COLUMN connection_config JSONB NOT NULL DEFAULT '{}'`,
		`CREATE TABLE cmms_assets (id SERIAL PRIMARY KEY, org_id INT, code TEXT, name TEXT, kind TEXT DEFAULT '')`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, definition_id INT, status TEXT, alarm_type TEXT, severity TEXT, message TEXT,
			value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ DEFAULT now(), clear_time TIMESTAMPTZ, bg_ack_user TEXT, ack_time TIMESTAMPTZ, priority SMALLINT)`,
		`INSERT INTO alarm_events (tag_id, status, alarm_type, severity) VALUES (1, 'ACTIVE', 'ot_ids', 'critical')`)
	db.MigrateCustomFields(ctx, conn)
	db.MigrateAssessment(ctx, conn)
	db.MigrateOTAssets(ctx, conn)
	db.MigrateOTIDSRisk(ctx, conn)
	db.MigrateNIS2Incidents(ctx, conn)
	// Every block's remediation source, whichever migrated first.
	compliancetest.Exec(t, conn, `INSERT INTO remediation_actions (org_id, source, title) VALUES (1, 'assessment', 'a'), (1, 'manual', 'b'),
		(1, 'incident', 'c'), (1, 'vulnerability', 'd'), (1, 'risk', 'e')`)
	compliancetest.Exec(t, conn,
		`INSERT INTO ot_assets (org_id, name, ip) VALUES (1, 'EWS', '10.0.0.40'), (1, 'PLC cella 1', '10.0.0.10')`)

	ews, plc, alarm := int64(1), int64(2), 1
	d := &otids.Detection{ID: 9, Kind: otids.KindDangerousOp, Severity: "critical", Title: "Comando PLC Stop da sorgente inattesa",
		SensorName: "Switch cella", SrcIP: "10.0.0.40", DstIP: "10.0.0.10", SrcAssetID: &ews, SrcAssetName: "EWS", DstAssetID: &plc,
		DstAssetName: "PLC cella 1", DstZoneName: "Cella 1", FirstSeen: time.Now().Add(-time.Hour), LastSeen: time.Now().Add(-time.Minute),
		Occurrences: 2, AlarmEventID: &alarm}
	open := IDSIncidentOpener(conn)
	id, err := open(ctx, 1, d)
	if err != nil {
		t.Fatal(err)
	}
	x, err := (&Store{DB: conn}).Get(ctx, 1, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if x.Source != "ot_finding" || x.Severity != "critical" || x.SourceRef["detection_id"] != float64(9) || len(x.Assets) != 2 ||
		x.Assets[0].AssetID == nil || *x.Assets[0].AssetID != ews || x.Assets[1].Note != "destinazione, zona Cella 1" {
		t.Fatalf("incident: %+v", x)
	}
	var linked int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM incidents WHERE id = $1 AND alarm_event_id = 1`, id).Scan(&linked); err != nil || linked != 1 {
		t.Errorf("alarm link: %d %v", linked, err)
	}
	// Another organization's view: not found.
	if _, err := (&Store{DB: conn}).Get(ctx, 2, id, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("rival: %v", err)
	}
	// The module off: no incident module for this organization.
	compliancetest.Exec(t, conn, `INSERT INTO organization_modules (org_id, module_key, enabled) VALUES (1, 'nis2_incidents', false)`)
	d.ID, d.AlarmEventID = 10, nil
	if _, err := open(ctx, 1, d); !errors.Is(err, otids.ErrNoIncidents) {
		t.Errorf("module off: %v", err)
	}
}
