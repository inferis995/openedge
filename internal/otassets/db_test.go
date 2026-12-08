package otassets

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The inventory against Postgres (OPENEDGE_TEST_DSN): the migration next
// to the other block of the pack, what OpenEdge knows merged with an
// identity read, a person's edit kept against discovery, a CSV with its
// zones, Zeek logs and their flows, CSAF advisories matched, confirmed and
// turned into a remediation action, zones and conduits and the flows that
// break them, the link to an assessment's zones, the reports, and another
// organization and a reader kept out.

func openDB(t *testing.T) (*sql.DB, *Store) {
	t.Helper()
	conn := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	compliancetest.Exec(t, conn,
		`ALTER TABLE gateways ADD COLUMN driver_type TEXT NOT NULL DEFAULT 'S7', ADD COLUMN connection_config JSONB NOT NULL DEFAULT '{}'`,
		`CREATE TABLE cmms_assets (id SERIAL PRIMARY KEY, org_id INT, code TEXT, name TEXT, kind TEXT DEFAULT '')`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE bacnet_devices (gateway_id INT, device_instance BIGINT, address TEXT, name TEXT DEFAULT '', vendor_name TEXT DEFAULT '',
			model_name TEXT DEFAULT '', last_seen TIMESTAMPTZ DEFAULT now())`,
		`CREATE TABLE enip_discovery (gateway_id INT PRIMARY KEY, status TEXT, started_at TIMESTAMPTZ, finished_at TIMESTAMPTZ,
			product_name TEXT, vendor TEXT, revision TEXT, serial TEXT)`,
		`CREATE TABLE snmp_objects (gateway_id INT, oid TEXT, value TEXT, walked_at TIMESTAMPTZ)`,
	)
	db.MigrateAssessment(ctx, conn)
	// The other block of the pack adds its own source first.
	compliancetest.Exec(t, conn, `ALTER TABLE remediation_actions DROP CONSTRAINT remediation_actions_source_check`,
		`ALTER TABLE remediation_actions ADD CONSTRAINT remediation_actions_source_check CHECK (source IN ('assessment','manual','incident'))`)
	db.MigrateOTAssets(ctx, conn)
	db.MigrateOTAssets(ctx, conn)
	return conn, &Store{DB: conn}
}

var (
	admin  = &Actor{UserID: 1, Username: "alice", Name: "Alice", Role: "admin", Writer: true}
	reader = &Actor{UserID: 2, Username: "bob", Name: "Bob", Role: "user"}
	rival  = &Actor{UserID: 3, Username: "eve", Name: "Eve", Role: "admin", Writer: true}
)

func sp(s string) *string { return &s }
func ip(n int) *int       { return &n }

//nolint:gocyclo // one scenario, step by step
func TestInventoryLifecycle(t *testing.T) {
	conn, st := openDB(t)
	ctx := context.Background()

	// remediation_actions takes both blocks' sources.
	compliancetest.Exec(t, conn, `INSERT INTO remediation_actions (org_id, source, title) VALUES (1, 'incident', 'x'), (1, 'vulnerability', 'y')`)
	if _, err := conn.ExecContext(ctx, `INSERT INTO remediation_actions (org_id, source, title) VALUES (1, 'nonsense', 'z')`); err == nil {
		t.Fatal("an unknown source accepted")
	}

	// What OpenEdge knows: an S7 gateway, a BACnet gateway with a device,
	// an EtherNet/IP gateway whose upload read the identity.
	compliancetest.Exec(t, conn,
		`UPDATE gateways SET driver_type = 'S7', connection_config = '{"ip":"192.168.10.11","rack":0,"slot":1,"password":"secret"}' WHERE id = 1`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (1, 'BMS', 'BACNET_IP', '{"local_address":"0.0.0.0"}'),
			(1, 'Logix', 'ETHERNET_IP', '{"host":"192.168.10.12","port":44818}')`,
		`INSERT INTO bacnet_devices (gateway_id, device_instance, address, name, vendor_name, model_name) VALUES (3, 2001, '192.168.20.5:47808', 'UTA-01', 'Siemens Building Technologies', 'PXC4')`,
		`INSERT INTO enip_discovery (gateway_id, status, finished_at, product_name, vendor, revision, serial) VALUES (4, 'done', now(), '1756-EN2T/D', 'Rockwell Automation', '11.001', '00C0FFEE')`,
	)
	stats, err := st.Sync(ctx, 1, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Created != 3 {
		t.Fatalf("sync %+v", stats)
	}
	list, total, err := st.List(ctx, 1, ListFilter{})
	if err != nil || total != 3 {
		t.Fatalf("list %d %v", total, err)
	}
	byName := map[string]*Asset{}
	for i := range list {
		byName[list[i].Name] = &list[i]
	}
	plc := byName["PLC"]
	if plc == nil || plc.IP != "192.168.10.11" || plc.Vendor != "Siemens" || plc.Role != "plc" || plc.GatewayID == nil || *plc.GatewayID != 1 ||
		plc.SiteID == nil || len(plc.Ports) != 1 || plc.Ports[0].Port != 102 {
		t.Fatalf("PLC %+v", plc)
	}
	if b := byName["UTA-01"]; b == nil || b.DeviceKey != "bacnet:2001" || b.IP != "192.168.20.5" || b.Model != "PXC4" {
		t.Fatalf("BACnet device %+v", b)
	}
	if l := byName["Logix"]; l == nil || l.Model != "1756-EN2T/D" || l.FirmwareVersion != "11.001" {
		t.Fatalf("EtherNet/IP identity %+v", l)
	}
	if again, _ := st.Sync(ctx, 1, "alice"); again.Created != 0 || again.Updated != 0 {
		t.Fatalf("a second sync changed things: %+v", again)
	}
	// The identify step: what the CPU says of itself.
	compliancetest.Exec(t, conn, `INSERT INTO ot_identity_reads (gateway_id, device_key, protocol, address, identity) VALUES
		(1, '', 's7comm', '192.168.10.11', '{"vendor":"Siemens","model":"CPU 1513-1 PN","order_number":"6ES7 513-1AL02-0AB0","firmware":"V2.9.4","serial":"S C-X1"}')`)
	if _, err := st.Sync(ctx, 1, "alice"); err != nil {
		t.Fatal(err)
	}
	p, err := st.Get(ctx, 1, plc.ID)
	if err != nil || p.FirmwareVersion != "V2.9.4" || p.OrderNumber == "" || p.FieldSources["firmware_version"].Source != SourceIdentify {
		t.Fatalf("identity %+v %v", p, err)
	}

	// A person corrects the model: discovery leaves it, a different value waits.
	if _, err := st.Update(ctx, 1, plc.ID, &AssetInput{Model: sp("CPU 1513-1 PN (linea 1)"), Criticality: ip(5)}, reader); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a reader wrote: %v", err)
	}
	if _, err := st.Update(ctx, 1, plc.ID, &AssetInput{Model: sp("CPU 1513-1 PN (linea 1)"), Criticality: ip(5)}, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Sync(ctx, 1, "alice"); err != nil {
		t.Fatal(err)
	}
	p, _ = st.Get(ctx, 1, plc.ID)
	if p.Model != "CPU 1513-1 PN (linea 1)" || len(p.Pending["model"]) != 1 || p.Criticality != 5 {
		t.Fatalf("locked model %+v / %+v", p.Model, p.Pending)
	}
	if p, err = st.Resolve(ctx, 1, plc.ID, "model", SourceIdentify, "accept", admin); err != nil || p.Model != "CPU 1513-1 PN" || len(p.Pending) != 0 || !p.IsLocked("model") {
		t.Fatalf("accept %+v %v", p, err)
	}

	// A CSV: the PLC by its IP, a new panel, a zone made by name.
	csvData := "Nome;Indirizzo IP;Produttore;Modello;Ruolo;Criticità;Zona\n" +
		"PLC Linea 1;192.168.10.11;Siemens;CPU 1513 diverso;PLC;2;Cella 1\n" +
		"Pannello HMI;192.168.10.20;Siemens;TP1200 Comfort;HMI;3;Cella 1\n" +
		"Workstation;10.10.0.50;Dell;OptiPlex;engineering workstation;4;Rete di controllo\n"
	pv, err := st.PreviewImport(ctx, 1, "inventario.csv", []byte(csvData), admin)
	if err != nil || pv.Total != 3 || pv.Mapping["1"] != "ip" || pv.Mapping["6"] != "zone" {
		t.Fatalf("preview %+v %v", pv, err)
	}
	cs, err := st.CommitImport(ctx, 1, pv.ImportID, &CommitInput{Mapping: pv.Mapping}, admin)
	if err != nil || cs.Created != 2 || cs.Updated != 1 || cs.ZonesCreated != 2 {
		t.Fatalf("commit %+v %v", cs, err)
	}
	p, _ = st.Get(ctx, 1, plc.ID)
	if p.Model != "CPU 1513-1 PN" || len(p.Pending["model"]) != 1 || p.Criticality != 5 || len(p.Pending["criticality"]) != 1 || p.ZoneName != "Cella 1" {
		t.Fatalf("a CSV overwrote a person's values: %+v %+v", p, p.Pending)
	}
	if _, err := st.CommitImport(ctx, 1, pv.ImportID, &CommitInput{Mapping: pv.Mapping}, admin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a preview committed twice: %v", err)
	}

	// Zeek logs: hosts merged by IP/MAC, flows between them.
	var files []ZeekFile
	for _, n := range []string{"conn.log", "cip_identity.log", "modbus.log", "bacnet_discovery.log"} {
		b, err := os.ReadFile(filepath.Join("testdata", "zeek", n))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, ZeekFile{Name: n, R: bytes.NewReader(b)})
	}
	zs, err := st.ImportZeek(ctx, 1, files, false, admin)
	if err != nil {
		t.Fatal(err)
	}
	if zs.Flows < 5 || zs.Created < 3 {
		t.Fatalf("zeek %+v", zs)
	}
	p, _ = st.Get(ctx, 1, plc.ID)
	if p.MAC != "28:63:36:11:22:33" || !contains(p.Protocols, "s7comm") {
		t.Fatalf("PLC after zeek %+v", p)
	}
	flows, _ := st.Flows(ctx, 1, FlowFilter{AssetID: plc.ID})
	if len(flows) < 2 || flows[0].DstAssetID == nil || *flows[0].DstAssetID != plc.ID {
		t.Fatalf("flows %+v", flows)
	}
	// The Logix gateway asset and the Zeek CIP identity are one asset.
	_, n, _ := st.List(ctx, 1, ListFilter{Q: "192.168.10.12"})
	if n != 1 {
		t.Fatalf("the EtherNet/IP device is %d assets", n)
	}

	// Advisories: the S7 CPU and the EN2T match; KEV; a fixed version does not.
	for _, f := range []string{"ssa-sample.json", "icsa-sample.json", "sevd-sample.json"} {
		r, err := st.ImportAdvisory(ctx, 1, mustRead(t, f), "file", "", admin)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if f == "ssa-sample.json" && (r.Vulns != 2 || r.NewMatches < 1) {
			t.Fatalf("ssa %+v", r)
		}
	}
	if _, err := st.ImportAdvisory(ctx, 1, mustRead(t, "ssa-sample.json"), "file", "", reader); !errors.Is(err, ErrForbidden) {
		t.Fatal("a reader imported an advisory")
	}
	ms, err := st.Matches(ctx, 1, MatchFilter{AssetID: plc.ID})
	if err != nil || len(ms) != 1 || ms[0].CVE != "CVE-2026-90001" || !ms[0].KEV || ms[0].Confidence < 90 || ms[0].Exposure <= 0 ||
		len(ms[0].Remediations) != 2 {
		t.Fatalf("PLC matches %+v %v", ms, err)
	}
	m := ms[0]
	if _, _, err := st.CreateAction(ctx, 1, m.ID, &ActionInput{}, admin); err == nil {
		t.Fatal("an action from a suggestion not confirmed")
	}
	if _, err := st.Decide(ctx, 1, m.ID, MatchConfirmed, "verified on site", admin); err != nil {
		t.Fatal(err)
	}
	aid, created, err := st.CreateAction(ctx, 1, m.ID, &ActionInput{OwnerID: ip(2)}, admin)
	if err != nil || !created {
		t.Fatal(err)
	}
	again, created2, _ := st.CreateAction(ctx, 1, m.ID, &ActionInput{}, admin)
	if again != aid || created2 {
		t.Fatal("a second action for the same match")
	}
	var src, horizon, owner string
	if err := conn.QueryRowContext(ctx, `SELECT source, horizon, owner_name FROM remediation_actions WHERE id = $1`, aid).Scan(&src, &horizon, &owner); err != nil ||
		src != "vulnerability" || horizon != "quick_win" || owner != "Bob Bianchi" {
		t.Fatalf("action %s %s %s %v", src, horizon, owner, err)
	}
	acts, aerr := (&assessment.Store{DB: conn}).ListActions(ctx, 1, assessment.ActionFilter{})
	if aerr != nil {
		t.Fatal(aerr)
	}
	found := false
	for _, a := range acts {
		found = found || a.ID == aid && a.Source == "vulnerability"
	}
	if !found {
		t.Fatal("the action is not in the remediation actions")
	}
	// The advisory imported again keeps the decision.
	if _, err := st.ImportAdvisory(ctx, 1, mustRead(t, "ssa-sample.json"), "file", "", admin); err != nil {
		t.Fatal(err)
	}
	if ms, _ = st.Matches(ctx, 1, MatchFilter{AssetID: plc.ID}); len(ms) != 1 || ms[0].Status != MatchConfirmed || ms[0].ActionID == nil {
		t.Fatalf("decision lost %+v", ms)
	}
	// The firmware updated: a suggestion would go, a confirmation stays.
	logix := byName["Logix"]
	lm, _ := st.Matches(ctx, 1, MatchFilter{AssetID: logix.ID})
	if len(lm) != 1 || lm[0].Status != MatchSuggested {
		t.Fatalf("EN2T %+v", lm)
	}
	if _, err := st.Update(ctx, 1, logix.ID, &AssetInput{FirmwareVersion: sp("11.004")}, admin); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.RunMatching(ctx, 1); r.Removed != 1 {
		t.Fatalf("matching %+v", r)
	}
	if ms, _ = st.Matches(ctx, 1, MatchFilter{AssetID: plc.ID}); len(ms) != 1 {
		t.Fatal("a confirmed match went")
	}

	// Zones and conduits.
	zones, err := st.Zones(ctx, 1)
	if err != nil || len(zones) != 2 {
		t.Fatalf("zones %+v %v", zones, err)
	}
	cell, ctrl := zones[0], zones[1]
	if cell.Name != "Cella 1" {
		cell, ctrl = ctrl, cell
	}
	ws, _, _ := st.List(ctx, 1, ListFilter{Q: "10.10.0.50"})
	if len(ws) != 1 || ws[0].ZoneID == nil || *ws[0].ZoneID != ctrl.ID {
		t.Fatalf("workstation %+v", ws)
	}
	f, err := st.Findings(ctx, 1)
	if err != nil || len(f) == 0 || f[0].Kind != "no_conduit" {
		t.Fatalf("findings without conduits %+v %v", f, err)
	}
	if _, err := st.SaveZone(ctx, 1, cell.ID, &ZoneInput{SLTarget: ip(3)}, admin); err != nil {
		t.Fatal(err)
	}
	cd, err := st.SaveConduit(ctx, 1, 0, &ConduitInput{Name: sp("Firewall cella"), ZoneA: &ctrl.ID, ZoneB: &cell.ID, Direction: sp("a_to_b"),
		Rules: &[]Rule{{Service: "s7comm", Port: 102, Transport: "tcp"}}}, admin)
	if err != nil {
		t.Fatal(err)
	}
	io, _, _ := st.List(ctx, 1, ListFilter{Q: "192.168.10.30"})
	if len(io) != 1 {
		t.Fatalf("the Modbus device %+v", io)
	}
	if _, err := st.MoveAssets(ctx, 1, []int64{io[0].ID}, cell.ID, reader); !errors.Is(err, ErrForbidden) {
		t.Fatal("a reader moved an asset")
	}
	if _, err := st.MoveAssets(ctx, 1, []int64{io[0].ID}, cell.ID, admin); err != nil {
		t.Fatal(err)
	}
	f, _ = st.Findings(ctx, 1)
	kinds := map[string]int{}
	for _, x := range f {
		kinds[x.Kind]++
	}
	if kinds["protocol_not_allowed"] == 0 || kinds["no_conduit"] != 0 {
		t.Fatalf("with a conduit: %+v", kinds)
	}
	d, err := st.Diagram(ctx, 1)
	if err != nil || len(d.Zones) != 2 || len(d.Conduits) != 1 || d.Conduits[0].Findings == 0 || len(d.Findings) == 0 {
		t.Fatalf("diagram %+v %v", d, err)
	}
	if err := st.SaveLayout(ctx, 1, map[int64]Layout{cell.ID: {X: 10, Y: 10, W: 300, H: 200}}, admin); err != nil {
		t.Fatal(err)
	}
	if z, _ := st.Zone(ctx, 1, cell.ID); z.Layout == nil || z.Layout.W != 300 || z.Findings == 0 {
		t.Fatalf("zone %+v", z)
	}
	if n, err := st.MoveAssets(ctx, 1, []int64{logix.ID}, cell.ID, admin); err != nil || n != 1 {
		t.Fatal(err)
	}

	// The assessment's zone refers to the inventory's; SL-T flows on request.
	compliancetest.Exec(t, conn, `INSERT INTO assessments (org_id, number, title) VALUES (1, 'A-1', 'NIS2'), (1, 'A-2', 'Frozen')`,
		`INSERT INTO assessment_zones (assessment_id, org_id, name, sl_target) VALUES (1, 1, 'Cella robot', 2), (2, 1, 'Cella', 1)`)
	if err := st.LinkAssessmentZone(ctx, 1, 1, cell.ID, admin); err != nil {
		t.Fatal(err)
	}
	z, err := st.SyncSL(ctx, 1, cell.ID, 1, "to_assessment", admin)
	if err != nil || len(z.Assessments) != 1 || z.Assessments[0].SLTarget != 3 {
		t.Fatalf("SL to the assessment %+v %v", z, err)
	}
	compliancetest.Exec(t, conn, `UPDATE assessment_zones SET sl_target = 4 WHERE id = 1`)
	if z, _ = st.SyncSL(ctx, 1, cell.ID, 1, "from_assessment", admin); z.SLTarget != 4 {
		t.Fatalf("SL from the assessment %+v", z)
	}
	compliancetest.Exec(t, conn, `UPDATE assessments SET status = 'frozen' WHERE id = 2`)
	if err := st.LinkAssessmentZone(ctx, 1, 2, cell.ID, admin); err == nil {
		t.Fatal("a signed-off assessment's zone changed")
	}

	// Reports: the template and the sections in the assessment's technical report.
	svc := &reports.Service{DB: conn, Store: &reports.Store{DB: conn}}
	for _, lang := range []string{"it", "en"} {
		def := reports.ShippedTemplates[TemplateInventory]
		def.Language = lang
		g, err := svc.Generate(ctx, 1, &def, reports.PeriodCustom, time.Now().Add(-time.Hour), time.Now(), time.UTC, []string{"pdf", "xlsx"})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(g.Files["pdf"], []byte("%PDF")) || len(g.Doc.Blocks) != 3 || g.Doc.Blocks[2].Diagram == nil || len(g.Doc.Blocks[0].Tables) == 0 {
			t.Fatalf("report %s: %d blocks", lang, len(g.Doc.Blocks))
		}
		if dir := os.Getenv("OPENEDGE_REPORT_DIR"); dir != "" {
			_ = os.WriteFile(filepath.Join(dir, "ot-inventory-"+lang+".pdf"), g.Files["pdf"], 0o600)
		}
	}
	tech := reports.ShippedTemplates[assessment.TemplateTechnical]
	types := []string{}
	for _, s := range tech.Sections {
		types = append(types, s.Type)
	}
	if !strings.Contains(strings.Join(types, ","), SectionZones+","+assessment.SectionAnswers) {
		t.Fatalf("technical template %v", types)
	}

	// Another organization sees none of it and cannot use it.
	if _, err := st.Get(ctx, 2, plc.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("another organization read an asset")
	}
	if _, total, _ := st.List(ctx, 2, ListFilter{}); total != 0 {
		t.Fatal("another organization lists assets")
	}
	if _, err := st.Update(ctx, 2, plc.ID, &AssetInput{Notes: sp("x")}, rival); !errors.Is(err, ErrNotFound) {
		t.Fatal("another organization changed an asset")
	}
	if _, err := st.SaveConduit(ctx, 2, 0, &ConduitInput{ZoneA: &ctrl.ID, ZoneB: &cell.ID}, rival); !IsValidation(err) {
		t.Fatal("another organization's conduit between our zones")
	}
	if _, err := st.Create(ctx, 2, &AssetInput{Name: sp("x"), ZoneID: &cell.ID}, rival); !IsValidation(err) {
		t.Fatal("an asset in another organization's zone")
	}
	if ms, _ := st.Matches(ctx, 2, MatchFilter{}); len(ms) != 0 {
		t.Fatal("another organization's matches")
	}
	if _, err := st.Decide(ctx, 2, m.ID, MatchDismissed, "", rival); !errors.Is(err, ErrNotFound) {
		t.Fatal("another organization decided our match")
	}
	if err := st.DeleteZone(ctx, 2, cell.ID, rival); !errors.Is(err, ErrNotFound) {
		t.Fatal("another organization deleted our zone")
	}
	if _, err := st.Fetch(ctx, 2, 1, nil, rival); !errors.Is(err, ErrNotFound) {
		t.Fatal("another organization's feed")
	}

	// Deleting a zone: its assets stay, without a zone; the link of the
	// assessment in progress goes.
	if err := st.DeleteZone(ctx, 1, cell.ID, admin); err != nil {
		t.Fatal(err)
	}
	p, _ = st.Get(ctx, 1, plc.ID)
	var ref sql.NullInt64
	_ = conn.QueryRowContext(ctx, `SELECT zone_ref FROM assessment_zones WHERE id = 1`).Scan(&ref)
	if p.ZoneID != nil || ref.Valid {
		t.Fatalf("after deleting the zone: %v %v", p.ZoneID, ref)
	}
	_ = cd
}

func TestIdentifySettings(t *testing.T) {
	conn, st := openDB(t)
	ctx := context.Background()
	compliancetest.Exec(t, conn, `UPDATE gateways SET driver_type = 'S7' WHERE id = 1`, `UPDATE gateways SET driver_type = 'MQTT' WHERE id = 2`)
	if err := st.RequestIdentify(ctx, 1, 1, admin); !IsValidation(err) {
		t.Fatalf("identify off by default: %v", err)
	}
	if err := st.SetIdentify(ctx, 1, 1, true, 24, reader); !errors.Is(err, ErrForbidden) {
		t.Fatal("a reader switched it on")
	}
	if err := st.SetIdentify(ctx, 1, 2, true, 24, admin); !errors.Is(err, ErrNotFound) {
		t.Fatal("another organization's gateway")
	}
	if err := st.SetIdentify(ctx, 2, 2, true, 24, rival); !IsValidation(err) {
		t.Fatal("MQTT has no identify step")
	}
	if err := st.SetIdentify(ctx, 1, 1, true, 24, admin); err != nil {
		t.Fatal(err)
	}
	if err := st.RequestIdentify(ctx, 1, 1, admin); err != nil {
		t.Fatal(err)
	}
	if err := st.RequestIdentify(ctx, 1, 1, admin); !errors.Is(err, ErrTooSoon) {
		t.Fatalf("twice in a minute: %v", err)
	}
	due, err := DueIdentify(ctx, conn)
	if err != nil || len(due) != 0 {
		t.Fatalf("just requested, not due: %v %v", due, err)
	}
	compliancetest.Exec(t, conn, `UPDATE ot_identify_settings SET last_requested_at = now() - interval '25 hours'`)
	if due, _ = DueIdentify(ctx, conn); len(due) != 1 || due[0] != 1 {
		t.Fatalf("due %v", due)
	}
	list, err := st.IdentifyGateways(ctx, 1)
	if err != nil || len(list) != 1 || !list[0].Enabled || !list[0].Supported {
		t.Fatalf("gateways %+v %v", list, err)
	}
}
