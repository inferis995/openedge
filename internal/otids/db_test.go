package otids_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otids"
	"github.com/ralph/industrial-edge-middleware/internal/otsensor"
	"github.com/ralph/industrial-edge-middleware/internal/otwire"
)

// The IDS end to end against Postgres (OPENEDGE_TEST_DSN): a sensor made
// with its token, pcap files written with gopacket and read by the real
// sensor, shipped over HTTPS to the real ingestion handler; the learning
// period learns, the hosts join the inventory as a passive source; after
// it a PLC stop from an engineering station, a new device, a scan and a
// cross-zone flow are detected, the critical one raises an alarm through
// alarm_events, acknowledged then accepted as expected behaviour (quiet
// afterwards); a batch sent twice counts once; a wrong token, a switched
// off sensor, a pinned certificate, the module off are refused; another
// organization sees nothing; a silent sensor is detected and closed when
// it reports again; the incident hook, when wired, opens an incident.

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	conn := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	compliancetest.Exec(t, conn,
		`ALTER TABLE gateways ADD COLUMN driver_type TEXT NOT NULL DEFAULT 'S7', ADD COLUMN connection_config JSONB NOT NULL DEFAULT '{}',
			ADD COLUMN scan_rate_ms INT DEFAULT 1000, ADD COLUMN enabled BOOLEAN DEFAULT true`,
		`ALTER TABLE tags ADD COLUMN data_type TEXT NOT NULL DEFAULT 'REAL'`,
		`CREATE TABLE cmms_assets (id SERIAL PRIMARY KEY, org_id INT, code TEXT, name TEXT, kind TEXT DEFAULT '')`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE bacnet_devices (gateway_id INT, device_instance BIGINT, address TEXT, name TEXT DEFAULT '', vendor_name TEXT DEFAULT '',
			model_name TEXT DEFAULT '', last_seen TIMESTAMPTZ DEFAULT now())`,
		`CREATE TABLE enip_discovery (gateway_id INT PRIMARY KEY, status TEXT, started_at TIMESTAMPTZ, finished_at TIMESTAMPTZ,
			product_name TEXT, vendor TEXT, revision TEXT, serial TEXT)`,
		`CREATE TABLE snmp_objects (gateway_id INT, oid TEXT, value TEXT, walked_at TIMESTAMPTZ)`,
		`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, tag_id INT NOT NULL REFERENCES tags(id), definition_id INT, status TEXT NOT NULL,
			alarm_type TEXT NOT NULL, severity TEXT NOT NULL, message TEXT, value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ NOT NULL DEFAULT now(),
			clear_time TIMESTAMPTZ, bg_ack_user TEXT, ack_time TIMESTAMPTZ, ack_comment TEXT)`,
	)
	db.MigrateCustomFields(ctx, conn)
	db.MigrateAssessment(ctx, conn)
	db.MigrateOTAssets(ctx, conn)
	db.MigrateOTIDSRisk(ctx, conn)
	db.MigrateOTIDSRisk(ctx, conn)
	return conn
}

var (
	admin  = &otids.Actor{UserID: 1, Username: "alice", Name: "Alice", Role: "admin", Writer: true}
	reader = &otids.Actor{UserID: 2, Username: "bob", Name: "Bob", Role: "user"}
	rival  = &otids.Actor{UserID: 3, Username: "eve", Name: "Eve", Role: "admin", Writer: true}
)

func sp(s string) *string { return &s }
func ip(n int) *int       { return &n }

type harness struct {
	t     *testing.T
	conn  *sql.DB
	st    *otids.Store
	srv   *httptest.Server
	ca    string
	dir   string
	token string
	n     int
}

// ship writes the traffic as a pcap file and runs the sensor once on it.
func (h *harness) ship(s *otsensor.Synth, token string) error {
	h.n++
	var buf bytes.Buffer
	if err := s.WritePcap(&buf); err != nil {
		h.t.Fatal(err)
	}
	f := filepath.Join(h.dir, "cap"+string(rune('a'+h.n))+".pcap")
	if err := os.WriteFile(f, buf.Bytes(), 0o600); err != nil {
		h.t.Fatal(err)
	}
	return otsensor.Run(context.Background(), &otsensor.Config{URL: h.srv.URL, Token: token, Files: []string{f},
		QueueDir: filepath.Join(h.dir, "q"+string(rune('a'+h.n))), Window: time.Minute, CAFile: h.ca, Version: "test", Once: true, OnceTimeout: time.Second})
}

func (h *harness) q(query string, args ...interface{}) string {
	var v sql.NullString
	if err := h.conn.QueryRow(query, args...).Scan(&v); err != nil && !errors.Is(err, sql.ErrNoRows) {
		h.t.Fatalf("%s: %v", query, err)
	}
	return v.String
}

func newHarness(t *testing.T) *harness {
	conn := openDB(t)
	gin.SetMode(gin.TestMode)
	st := &otids.Store{DB: conn, Alarms: &otids.DBAlarms{DB: conn}}
	hd := &handlers.OTIDSHandler{OTAssetsHandler: &handlers.OTAssetsHandler{Store: &otassets.Store{DB: conn}}, IDS: st}
	r := gin.New()
	ing := r.Group("/api/ot-ids/ingest")
	ing.Use(hd.SensorAuth, middleware.RequireModule(conn, modules.OTIDS))
	ing.POST("", hd.Ingest)
	srv := httptest.NewTLSServer(r)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, conn: conn, st: st, srv: srv, ca: ca, dir: dir}
}

func base() *otsensor.Synth { return otsensor.NewSynth(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) }

func normal(s *otsensor.Synth) {
	s.Session("10.10.0.30", "10.10.0.10", 502, otsensor.ModbusRequest(1, 3, 0, 0, 0, 8), otsensor.ModbusRequest(1, 6, 0, 1, 0, 42))
	s.Session("10.10.0.20", "10.10.0.10", 102, otsensor.S7Job(0x04, 0x01, 0x12, 0x0A, 0x10, 0x02, 0, 1, 0, 1, 0x84, 0, 0, 0))
	s.DHCPRequest("10.10.0.20", "hmi-cella1", "Siemens HMI")
	s.LLDP("10.10.0.2", "sw-cella1", "SCALANCE X208")
}

//nolint:gocyclo // one scenario, step by step
func TestIDSEndToEnd(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	conn, st := h.conn, h.st
	as := &otassets.Store{DB: conn}

	// The inventory: a PLC in the cell's zone, the SCADA and the EWS in
	// supervision's; a conduit from supervision to the cell lets Modbus through.
	cell, err := as.SaveZone(ctx, 1, 0, &otassets.ZoneInput{Name: sp("Cella 1"), SLTarget: ip(2)}, admin)
	if err != nil {
		t.Fatal(err)
	}
	sup, err := as.SaveZone(ctx, 1, 0, &otassets.ZoneInput{Name: sp("Supervisione"), SLTarget: ip(2)}, admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		name, ip string
		zone     int64
	}{{"PLC cella 1", "10.10.0.10", cell.ID}, {"SCADA", "10.10.0.30", sup.ID}, {"EWS", "10.10.0.40", sup.ID}} {
		z := x.zone
		if _, err := as.Create(ctx, 1, &otassets.AssetInput{Name: sp(x.name), IP: sp(x.ip), ZoneID: &z}, admin); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := as.SaveConduit(ctx, 1, 0, &otassets.ConduitInput{Name: sp("SCADA → cella"), ZoneA: &sup.ID, ZoneB: &cell.ID, Direction: sp("a_to_b"),
		Rules: &[]otassets.Rule{{Service: "modbus"}}}, admin); err != nil {
		t.Fatal(err)
	}

	// The sensor: a reader cannot make one; the first starts the learning period.
	if _, err := st.CreateSensor(ctx, 1, &otids.SensorInput{Name: sp("Switch cella")}, reader); !errors.Is(err, otids.ErrForbidden) {
		t.Fatalf("reader made a sensor: %v", err)
	}
	sn, err := st.CreateSensor(ctx, 1, &otids.SensorInput{Name: sp("Switch cella")}, admin)
	if err != nil || !strings.HasPrefix(sn.Token, "oes_") || sn.Health != "never" {
		t.Fatalf("sensor: %+v %v", sn, err)
	}
	if again, _ := st.Sensor(ctx, 1, sn.ID); again.Token != "" {
		t.Fatal("token shown twice")
	}
	set, _ := st.Settings(ctx, 1)
	if !set.Learning || set.LearningDays != 7 {
		t.Fatalf("learning: %+v", set)
	}

	// Learning: the usual traffic is learned, nothing detected; the hosts
	// join the inventory as a passive source.
	s := base()
	normal(s)
	if err := h.ship(s, sn.Token); err != nil {
		t.Fatal(err)
	}
	if n := h.q(`SELECT count(*) FROM ot_ids_detections WHERE org_id = 1`); n != "0" {
		t.Fatalf("%s detections while learning", n)
	}
	if n := h.q(`SELECT count(*) FROM ot_ids_baseline WHERE org_id = 1 AND kind = 'op'`); n != "1" {
		t.Fatalf("op baseline %s", n)
	}
	if got := h.q(`SELECT role || ' ' || hostname FROM ot_assets WHERE org_id = 1 AND ip = '10.10.0.2'`); got != "switch sw-cella1" {
		t.Errorf("switch from LLDP: %q", got)
	}
	if got := h.q(`SELECT hostname FROM ot_assets WHERE org_id = 1 AND ip = '10.10.0.20'`); got != "hmi-cella1" {
		t.Errorf("HMI from DHCP: %q", got)
	}
	if got := h.q(`SELECT name FROM ot_assets WHERE org_id = 1 AND ip = '10.10.0.10'`); got != "PLC cella 1" {
		t.Errorf("a person's name replaced: %q", got)
	}
	if n := h.q(`SELECT count(*) FROM ot_asset_sources WHERE org_id = 1 AND source = 'passive'`); n == "0" {
		t.Error("no passive source")
	}
	if n := h.q(`SELECT count(*) FROM ot_flows WHERE org_id = 1 AND import_id IS NULL AND service = 'modbus'`); n != "1" {
		t.Errorf("passive flows %s", n)
	}
	if cov, _ := otids.Coverage(ctx, conn, 1, time.Now()); len(cov) != 2 || !cov[0].Covered {
		t.Errorf("coverage: %+v", cov)
	}

	// The learning period ends.
	if _, err := st.Learn(ctx, 1, 0, 0, false, admin); err != nil {
		t.Fatal(err)
	}
	// The usual traffic stays quiet.
	s = base()
	normal(s)
	if err := h.ship(s, sn.Token); err != nil {
		t.Fatal(err)
	}
	if n := h.q(`SELECT count(*) FROM ot_ids_detections WHERE org_id = 1`); n != "0" {
		t.Fatalf("%s detections on usual traffic", n)
	}

	// The attack: the EWS stops the PLC over S7, a laptop scans.
	attack := func() *otsensor.Synth {
		s := base()
		normal(s)
		s.Session("10.10.0.40", "10.10.0.10", 102, otsensor.S7Job(0x29, 0, 0, 0, 0, 0, 0x09, 'P', '_', 'P', 'R', 'O', 'G', 'R', 'A', 'M'))
		for p := 1; p <= 25; p++ {
			s.Refused("10.10.0.66", "10.10.0.10", uint16(1000+p))
		}
		return s
	}
	if err := h.ship(attack(), sn.Token); err != nil {
		t.Fatal(err)
	}
	list, total, err := st.Detections(ctx, 1, &otids.DetectionFilter{Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]*otids.Detection{}
	for i := range list {
		kinds[list[i].Kind] = &list[i]
	}
	op := kinds[otids.KindDangerousOp]
	if op == nil || op.Severity != "critical" || op.Code != "job:0x29" || op.SrcAssetName != "EWS" || op.DstAssetName != "PLC cella 1" {
		t.Fatalf("PLC stop: %+v (all %d: %+v)", op, total, kinds)
	}
	if kinds[otids.KindScan] == nil || kinds[otids.KindNewDevice] == nil || kinds[otids.KindCrossZone] == nil || kinds[otids.KindNewPair] == nil {
		t.Fatalf("kinds: %v", kinds)
	}
	if ev := kinds[otids.KindCrossZone].Evidence["finding"]; ev != "protocol_not_allowed" {
		t.Errorf("cross zone: %v", ev)
	}
	// The alarm, through alarm_events, under the sensor's tag.
	if op.AlarmEventID == nil {
		t.Fatal("no alarm")
	}
	if got := h.q(`SELECT status || ' ' || alarm_type || ' ' || severity FROM alarm_events WHERE id = $1`, *op.AlarmEventID); got != "ACTIVE ot_ids critical" {
		t.Errorf("alarm: %q", got)
	}
	if got := h.q(`SELECT g.driver_type || ' ' || t.code FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN alarm_events e ON e.tag_id = t.id WHERE e.id = $1`,
		*op.AlarmEventID); got != "CALCULATED ot-ids/sensor-"+itoa(sn.ID) {
		t.Errorf("alarm tag: %q", got)
	}

	// The same cause again: counted, not a new detection.
	if err := h.ship(attack(), sn.Token); err != nil {
		t.Fatal(err)
	}
	again, _ := st.Detection(ctx, 1, op.ID)
	if again.Occurrences != 2 {
		t.Errorf("occurrences %d", again.Occurrences)
	}
	if n := h.q(`SELECT count(*) FROM ot_ids_detections WHERE org_id = 1 AND kind = 'dangerous_op'`); n != "1" {
		t.Errorf("%s stop detections", n)
	}
	// A batch sent twice counts once.
	b := &otwire.Batch{BatchID: "fixed-1", Flows: []otwire.Flow{{SrcIP: "10.10.0.40", DstIP: "10.10.0.10", DstPort: 102, Transport: "tcp",
		Protocol: "s7comm", Packets: 3, RevPackets: 2, First: time.Now(), Last: time.Now(),
		Ops: []otwire.Op{{Code: "job:0x29", Name: "PLC Stop", Category: otwire.CatControl, Count: 1}}}}}
	auth := &otids.SensorAuth{ID: sn.ID, OrgID: 1, Enabled: true}
	if r, err := st.Ingest(ctx, auth, b, "127.0.0.1"); err != nil || r.Duplicate {
		t.Fatalf("first: %+v %v", r, err)
	}
	if r, err := st.Ingest(ctx, auth, b, "127.0.0.1"); err != nil || !r.Duplicate {
		t.Fatalf("second: %+v %v", r, err)
	}
	if again, _ = st.Detection(ctx, 1, op.ID); again.Occurrences != 3 {
		t.Errorf("occurrences after the duplicate %d", again.Occurrences)
	}

	// Another organization sees none of it.
	if l, n, _ := st.Detections(ctx, 2, &otids.DetectionFilter{}); len(l) != 0 || n != 0 {
		t.Error("rival sees detections")
	}
	if _, err := st.Act(ctx, 2, op.ID, otids.ActAcknowledge, "", rival); !errors.Is(err, otids.ErrNotFound) {
		t.Errorf("rival acted: %v", err)
	}
	if _, err := st.Act(ctx, 1, op.ID, otids.ActAcknowledge, "", reader); !errors.Is(err, otids.ErrForbidden) {
		t.Errorf("reader acted: %v", err)
	}

	// Acknowledged: the alarm too. Accepted as expected: the alarm clears,
	// the stop joins the baseline and is quiet afterwards.
	if d, err := st.Act(ctx, 1, op.ID, otids.ActAcknowledge, "verifico con la manutenzione", admin); err != nil || d.Status != "acknowledged" {
		t.Fatalf("ack: %+v %v", d, err)
	}
	if got := h.q(`SELECT status || ' ' || bg_ack_user FROM alarm_events WHERE id = $1`, *op.AlarmEventID); got != "ACKNOWLEDGED alice" {
		t.Errorf("alarm ack: %q", got)
	}
	if d, err := st.Act(ctx, 1, op.ID, otids.ActWhitelist, "arresto programmato dalla EWS", admin); err != nil || d.Status != "whitelisted" {
		t.Fatalf("whitelist: %+v %v", d, err)
	}
	if got := h.q(`SELECT status FROM alarm_events WHERE id = $1`, *op.AlarmEventID); got != "CLEARED" {
		t.Errorf("alarm clear: %q", got)
	}
	if got := h.q(`SELECT origin FROM ot_ids_baseline WHERE org_id = 1 AND kind = 'op' AND code = 'job:0x29'`); got != "accepted" {
		t.Errorf("baseline: %q", got)
	}
	if err := h.ship(attack(), sn.Token); err != nil {
		t.Fatal(err)
	}
	if n := h.q(`SELECT count(*) FROM ot_ids_detections WHERE org_id = 1 AND kind = 'dangerous_op' AND status IN ('open','acknowledged')`); n != "0" {
		t.Errorf("accepted stop detected again (%s)", n)
	}

	// Refusals: a wrong token, a switched-off sensor, a pinned certificate,
	// the module off.
	s = base()
	normal(s)
	if err := h.ship(s, "oes_wrong"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("wrong token: %v", err)
	}
	off := false
	if _, err := st.UpdateSensor(ctx, 1, sn.ID, &otids.SensorInput{Enabled: &off}, admin); err != nil {
		t.Fatal(err)
	}
	if err := h.ship(s, sn.Token); err == nil || !strings.Contains(err.Error(), "sensor_disabled") {
		t.Errorf("disabled: %v", err)
	}
	on := true
	pin := strings.Repeat("ab", 32)
	if _, err := st.UpdateSensor(ctx, 1, sn.ID, &otids.SensorInput{Enabled: &on, CertSHA256: &pin}, admin); err != nil {
		t.Fatal(err)
	}
	if err := h.ship(s, sn.Token); err == nil || !strings.Contains(err.Error(), "client_certificate_required") {
		t.Errorf("pinned: %v", err)
	}
	empty := ""
	if _, err := st.UpdateSensor(ctx, 1, sn.ID, &otids.SensorInput{CertSHA256: &empty}, admin); err != nil {
		t.Fatal(err)
	}
	compliancetest.Exec(t, conn, `INSERT INTO organization_modules (org_id, module_key, enabled) VALUES (1, 'ot_ids', false)`)
	if err := h.ship(s, sn.Token); err == nil || !strings.Contains(err.Error(), "module_disabled") {
		t.Errorf("module off: %v", err)
	}
	compliancetest.Exec(t, conn, `DELETE FROM organization_modules WHERE org_id = 1`)
	// A rotated token: the old one stops working.
	rot, err := st.RotateToken(ctx, 1, sn.ID, admin)
	if err != nil || rot.Token == sn.Token {
		t.Fatal(err)
	}
	if err := h.ship(s, sn.Token); err == nil {
		t.Error("old token accepted")
	}

	// A silent sensor: detected, closed when it reports again.
	compliancetest.Exec(t, conn, `UPDATE ot_ids_sensors SET last_seen_at = now() - interval '1 hour' WHERE id = `+itoa(sn.ID))
	if err := st.CheckOffline(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if n := h.q(`SELECT count(*) FROM ot_ids_detections WHERE org_id = 1 AND kind = 'sensor_offline' AND status = 'open' AND alarm_event_id IS NOT NULL`); n != "1" {
		t.Fatalf("offline detection %s", n)
	}
	if err := h.ship(s, rot.Token); err != nil {
		t.Fatal(err)
	}
	if n := h.q(`SELECT count(*) FROM ot_ids_detections WHERE org_id = 1 AND kind = 'sensor_offline' AND status = 'closed'`); n != "1" {
		t.Errorf("offline not closed (%s)", n)
	}

	// The incident hook: wired, a critical detection opens an incident.
	otids.SetIncidentOpener(func(_ context.Context, org int, d *otids.Detection) (int64, error) { return 77, nil })
	defer otids.SetIncidentOpener(nil)
	crit := "critical"
	if _, err := st.SaveSettings(ctx, 1, &otids.SettingsInput{IncidentMinSeverity: &crit}, admin); err != nil {
		t.Fatal(err)
	}
	b2 := &otwire.Batch{BatchID: "fw-1", Flows: []otwire.Flow{{SrcIP: "10.10.0.40", DstIP: "10.10.0.10", DstPort: 44818, Transport: "tcp",
		Protocol: "enip", Packets: 3, RevPackets: 2, First: time.Now(), Last: time.Now(),
		Ops: []otwire.Op{{Code: "cip:0x4D@0xA1", Name: "Firmware", Category: otwire.CatFirmware, Count: 1}}}}}
	if _, err := st.Ingest(ctx, auth, b2, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if got := h.q(`SELECT incident_id FROM ot_ids_detections WHERE org_id = 1 AND code = 'cip:0x4D@0xA1'`); got != "77" {
		t.Errorf("incident %q", got)
	}

	// The baseline lists, a person removes an entry.
	entries, n, err := st.Baseline(ctx, 1, &otids.BaselineFilter{Kind: "op"})
	if err != nil || n < 2 || len(entries) != n {
		t.Fatalf("baseline: %d %v", n, err)
	}
	if err := st.DeleteBaseline(ctx, 2, entries[0].ID, rival); !errors.Is(err, otids.ErrNotFound) {
		t.Errorf("rival deleted: %v", err)
	}
	if err := st.DeleteBaseline(ctx, 1, entries[0].ID, admin); err != nil {
		t.Error(err)
	}
	sum, err := st.Summary(ctx, 1)
	if err != nil || sum.Open == 0 || len(sum.Sensors) != 1 || sum.Sensors[0].Health != "online" {
		t.Errorf("summary: %+v %v", sum, err)
	}
	if err := st.Prune(ctx); err != nil {
		t.Error(err)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
