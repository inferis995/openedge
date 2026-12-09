package otassets

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections (docs/modules/REPORTS.md, docs/modules/OT_ASSETS.md): the asset
// inventory, the vulnerabilities by zone, the zones and conduits with their
// diagram and the conformance of the flows. With {"assessment_id": n} they
// are about the zones that assessment's zones refer to (the whole
// inventory when none does): the assessment's technical report carries
// them.
const (
	SectionInventory = "ot_asset_inventory"
	SectionVulnZones = "ot_vulnerabilities_by_zone"
	SectionZones     = "ot_zones_conduits"

	TemplateInventory = "ot-security-inventory"
)

// ReportParams are the settings of a section.
type ReportParams struct {
	AssessmentID int64 `json:"assessment_id"`
	Limit        int   `json:"limit,omitempty"`
	Brief        bool  `json:"brief,omitempty"`
}

func reportParams(s *reports.Section) (ReportParams, error) {
	var p ReportParams
	if len(s.Params) > 0 {
		if err := json.Unmarshal(s.Params, &p); err != nil {
			return p, fmt.Errorf("params: %v", err)
		}
	}
	if p.Limit < 0 || p.Limit > 5000 {
		return p, fmt.Errorf("params.limit: 0 to 5000")
	}
	return p, nil
}

// scopeZones are the inventory zones an assessment's zones refer to (nil:
// the whole inventory).
func scopeZones(ctx context.Context, db *sql.DB, org int, assessmentID int64) (map[int64]bool, error) {
	if assessmentID == 0 {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT zone_ref FROM assessment_zones WHERE assessment_id = $1 AND org_id = $2 AND zone_ref IS NOT NULL`,
		assessmentID, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	if len(out) == 0 {
		return nil, rows.Err()
	}
	return out, rows.Err()
}

func inScope(scope map[int64]bool, zone *int64) bool {
	return scope == nil || zone != nil && scope[*zone]
}

func roleName(r string, env *reports.SectionEnv) string {
	it := map[string]string{"plc": "PLC", "hmi": "HMI", "rtu": "RTU", "ied": "IED", "scada_server": "Server SCADA", "historian": "Historian",
		"engineering_workstation": "Stazione di ingegneria", "gateway": "Gateway", "switch": "Switch", "router": "Router", "firewall": "Firewall",
		"wireless": "Wireless", "drive": "Azionamento", "robot": "Robot", "safety_controller": "Controllore di sicurezza", "controller": "Controllore",
		"sensor": "Sensore", "meter": "Contatore", "ups": "UPS", "server": "Server", "workstation": "Workstation", "printer": "Stampante",
		"camera": "Telecamera", "other": "Altro", "unknown": "Da classificare"}
	en := map[string]string{"plc": "PLC", "hmi": "HMI", "rtu": "RTU", "ied": "IED", "scada_server": "SCADA server", "historian": "Historian",
		"engineering_workstation": "Engineering workstation", "gateway": "Gateway", "switch": "Switch", "router": "Router", "firewall": "Firewall",
		"wireless": "Wireless", "drive": "Drive", "robot": "Robot", "safety_controller": "Safety controller", "controller": "Controller",
		"sensor": "Sensor", "meter": "Meter", "ups": "UPS", "server": "Server", "workstation": "Workstation", "printer": "Printer",
		"camera": "Camera", "other": "Other", "unknown": "Unclassified"}
	if env.Language == "en" {
		if v, ok := en[r]; ok {
			return v
		}
	} else if v, ok := it[r]; ok {
		return v
	}
	return r
}

func cell(s string) reports.Cell { return reports.Cell{Text: s} }

func numCell(v float64, dec int, lang string) reports.Cell {
	x := v
	return reports.Cell{Text: reports.FormatNumber(v, dec, lang), Num: &x, Decimals: dec}
}

func init() {
	reg := func(typ, module, it, en string, render func(context.Context, *reports.SectionEnv, *Store, ReportParams, string) (reports.Block, error)) {
		reports.RegisterSection(typ, reports.SectionKind{
			NameIt: "Sicurezza OT: " + it, NameEn: "OT security: " + en,
			Validate: func(s *reports.Section) error { _, err := reportParams(s); return err },
			Render: func(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
				p, err := reportParams(s)
				if err != nil {
					return reports.Block{}, err
				}
				if env.DB == nil {
					return reports.Block{Title: s.Title, Text: env.Word("Nessun dato.", "No data.")}, nil
				}
				if !modules.Enabled(ctx, env.DB, env.OrgID, module) {
					return reports.Block{Title: s.Title, Text: env.Word("Il modulo è disattivato per questa organizzazione.",
						"The module is switched off for this organization.")}, nil
				}
				return render(ctx, env, &Store{DB: env.DB}, p, s.Title)
			},
			Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
				p, err := reportParams(s)
				if err != nil || p.AssessmentID == 0 {
					return err
				}
				var ok bool
				if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assessments WHERE id = $1 AND org_id = $2)`, p.AssessmentID, org).Scan(&ok); err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("assessment %d is not an assessment of this organization", p.AssessmentID)
				}
				return nil
			},
		})
	}
	reg(SectionInventory, modules.OTAssets, "inventario degli asset", "asset inventory", renderInventory)
	reg(SectionVulnZones, modules.OTAssets, "vulnerabilità per zona", "vulnerabilities by zone", renderVulnZones)
	reg(SectionZones, modules.OTZones, "zone, condotti e conformità", "zones, conduits and conformance", renderZones)

	sec := func(typ, title string, p ReportParams) reports.Section {
		raw, _ := json.Marshal(p)
		return reports.Section{Type: typ, Title: title, Params: raw}
	}
	reports.RegisterTemplate(TemplateInventory, &reports.Definition{
		Title: "Inventario asset OT, vulnerabilità e zone", Language: "it", Vertical: modules.OTAssets, Orientation: "landscape",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true, HidePeriod: true},
		Sections: []reports.Section{
			sec(SectionInventory, "Inventario degli asset", ReportParams{}),
			sec(SectionVulnZones, "Vulnerabilità per zona", ReportParams{}),
			sec(SectionZones, "Zone, condotti e conformità", ReportParams{}),
		},
	})
	// The assessment's technical report carries them before its annexes.
	if d, ok := reports.ShippedTemplates[assessment.TemplateTechnical]; ok {
		var secs []reports.Section
		added := false
		for iX := range d.Sections {
			x := &d.Sections[iX]
			if !added && (x.Type == assessment.SectionAnswers || x.Type == assessment.SectionEvidence) {
				secs = append(secs, sec(SectionInventory, "Inventario degli asset OT", ReportParams{Brief: true}),
					sec(SectionVulnZones, "Vulnerabilità per zona", ReportParams{Limit: 30}),
					sec(SectionZones, "Zone, condotti e conformità", ReportParams{}))
				added = true
			}
			secs = append(secs, *x)
		}
		d.Sections = secs
		reports.ShippedTemplates[assessment.TemplateTechnical] = d
	}
}

func renderInventory(ctx context.Context, env *reports.SectionEnv, s *Store, p ReportParams, title string) (reports.Block, error) {
	scope, err := scopeZones(ctx, env.DB, env.OrgID, p.AssessmentID)
	if err != nil {
		return reports.Block{}, err
	}
	all, _, err := s.List(ctx, env.OrgID, &ListFilter{Limit: 5000})
	if err != nil {
		return reports.Block{}, err
	}
	var list []Asset
	roles := map[string]int{}
	unzoned, eos, pending := 0, 0, 0
	for i := range all {
		a := &all[i]
		if !inScope(scope, a.ZoneID) || a.Lifecycle == Decommissioned {
			continue
		}
		list = append(list, *a)
		roles[a.Role]++
		if a.ZoneID == nil {
			unzoned++
		}
		if a.EndOfSupport != nil && *a.EndOfSupport < s.now().Format("2006-01-02") {
			eos++
		}
		if len(a.Pending) > 0 {
			pending++
		}
	}
	b := reports.Block{Title: title}
	if len(list) == 0 {
		b.Text = env.Word("Nessun asset nell'inventario per questo perimetro.", "No asset in the inventory for this scope.")
		return b, nil
	}
	b.Tiles = []reports.TileValue{
		{Label: env.Word("Asset", "Assets"), Value: strconv.Itoa(len(list))},
		{Label: env.Word("Senza zona", "Without a zone"), Value: strconv.Itoa(unzoned)},
		{Label: env.Word("Fuori supporto", "Out of support"), Value: strconv.Itoa(eos)},
		{Label: env.Word("Valori da verificare", "Values to check"), Value: strconv.Itoa(pending)},
	}
	keys := make([]string, 0, len(roles))
	for r := range roles {
		keys = append(keys, r)
	}
	sort.Slice(keys, func(i, j int) bool {
		return roles[keys[i]] > roles[keys[j]] || roles[keys[i]] == roles[keys[j]] && keys[i] < keys[j]
	})
	parts := make([]string, 0, len(keys))
	for _, r := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", roleName(r, env), roles[r]))
	}
	b.Text = env.Word("Per ruolo: ", "By role: ") + strings.Join(parts, " · ") + ". " +
		env.Word("Fonti: OpenEdge (gateway e driver), identità lette dai dispositivi, file CSV/XLSX, log Zeek/ICSNPP; i valori corretti a mano non vengono sovrascritti.",
			"Sources: OpenEdge (gateways and drivers), identities read from the devices, CSV/XLSX files, Zeek/ICSNPP logs; values corrected by hand are never overwritten.")
	limit := p.Limit
	if limit == 0 {
		limit = 1000
	}
	t := reports.Table{Text: true, Wrap: !p.Brief, Columns: []string{env.Word("Asset", "Asset"), env.Word("Ruolo", "Role"),
		env.Word("Produttore / modello", "Vendor / model"), "Firmware", env.Word("Indirizzo", "Address"), env.Word("Zona", "Zone"),
		env.Word("Criticità", "Criticality"), env.Word("Fonti", "Sources")}}
	for i := range list {
		if i >= limit {
			t.Caption = fmt.Sprintf(env.Word("I primi %d di %d.", "The first %d of %d."), limit, len(list))
			break
		}
		a := &list[i]
		addr := a.IP
		if a.MAC != "" {
			addr = strings.TrimSpace(addr + " " + a.MAC)
		}
		zone := a.ZoneName
		if zone == "" {
			zone = "—"
		}
		t.Rows = append(t.Rows, []reports.Cell{cell(a.Name), cell(roleName(a.Role, env)), cell(strings.TrimSpace(a.Vendor + " " + a.Model)),
			cell(a.FirmwareVersion), cell(addr), cell(zone), cell(strconv.Itoa(a.Criticality)), cell(strings.Join(a.SourceNames, ", "))})
	}
	b.Tables = []reports.Table{t}
	return b, nil
}

//nolint:gocyclo // the per-zone figures and the table, step by step
func renderVulnZones(ctx context.Context, env *reports.SectionEnv, s *Store, p ReportParams, title string) (reports.Block, error) {
	scope, err := scopeZones(ctx, env.DB, env.OrgID, p.AssessmentID)
	if err != nil {
		return reports.Block{}, err
	}
	matches, err := s.Matches(ctx, env.OrgID, MatchFilter{Status: "suggested,confirmed", Limit: 10000})
	if err != nil {
		return reports.Block{}, err
	}
	zones, err := s.Zones(ctx, env.OrgID)
	if err != nil {
		return reports.Block{}, err
	}
	type agg struct {
		name                      string
		sl                        int
		confirmed, suggested, kev int
		critical, high            int
		maxExposure               float64
		assets                    map[int64]bool
	}
	byZone := map[int64]*agg{}
	none := &agg{name: env.Word("Senza zona", "Without a zone"), assets: map[int64]bool{}}
	for iZ := range zones {
		z := &zones[iZ]
		if scope == nil || scope[z.ID] {
			byZone[z.ID] = &agg{name: z.Name, sl: z.SLTarget, assets: map[int64]bool{}}
		}
	}
	var kept []VulnMatch
	for iM := range matches {
		m := &matches[iM]
		if !inScope(scope, m.ZoneID) {
			continue
		}
		kept = append(kept, *m)
		g := none
		if m.ZoneID != nil && byZone[*m.ZoneID] != nil {
			g = byZone[*m.ZoneID]
		}
		if m.Status == MatchConfirmed {
			g.confirmed++
		} else {
			g.suggested++
		}
		if m.KEV {
			g.kev++
		}
		switch m.Severity {
		case "critical":
			g.critical++
		case "high":
			g.high++
		}
		g.maxExposure = math.Max(g.maxExposure, m.Exposure)
		g.assets[m.AssetID] = true
	}
	b := reports.Block{Title: title}
	if len(kept) == 0 {
		b.Text = env.Word("Nessuna vulnerabilità abbinata agli asset di questo perimetro (advisory CSAF importati e abbinamenti confermati o da verificare).",
			"No vulnerability matched to the assets of this scope (imported CSAF advisories, matches confirmed or to check).")
		return b, nil
	}
	b.Text = env.Word("Abbinamenti da advisory CSAF per produttore, prodotto e versione: quelli «da verificare» non sono ancora stati confermati da una persona. Esposizione 0–100 = CVSS × criticità × KEV × SL-T della zona × raggiungibilità (condotti e flussi non conformi).",
		"Matches from CSAF advisories by vendor, product and version: those «to check» have not been confirmed by a person yet. Exposure 0–100 = CVSS × criticality × KEV × the zone's SL-T × reachability (conduits and non-conformant flows).")
	t := reports.Table{Columns: []string{env.Word("Zona", "Zone"), "SL-T", env.Word("Asset", "Assets"), env.Word("Confermate", "Confirmed"),
		env.Word("Da verificare", "To check"), env.Word("Critiche", "Critical"), env.Word("Alte", "High"), "KEV", env.Word("Esposizione max", "Max exposure")}}
	ids := make([]int64, 0, len(byZone))
	for id := range byZone {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return byZone[ids[i]].maxExposure > byZone[ids[j]].maxExposure })
	chart := &reports.Chart{Kind: "bar", Stacked: true, Series: []reports.ChartSeries{{Name: env.Word("Confermate", "Confirmed")},
		{Name: env.Word("Da verificare", "To check")}}}
	addRow := func(g *agg) {
		sl := "—"
		if g.sl > 0 {
			sl = strconv.Itoa(g.sl)
		}
		t.Rows = append(t.Rows, []reports.Cell{cell(g.name), cell(sl), numCell(float64(len(g.assets)), 0, env.Language),
			numCell(float64(g.confirmed), 0, env.Language), numCell(float64(g.suggested), 0, env.Language), numCell(float64(g.critical), 0, env.Language),
			numCell(float64(g.high), 0, env.Language), numCell(float64(g.kev), 0, env.Language), numCell(g.maxExposure, 1, env.Language)})
		c, sg := float64(g.confirmed), float64(g.suggested)
		chart.Labels = append(chart.Labels, g.name)
		chart.Series[0].Values = append(chart.Series[0].Values, &c)
		chart.Series[1].Values = append(chart.Series[1].Values, &sg)
	}
	for _, id := range ids {
		if g := byZone[id]; g.confirmed+g.suggested > 0 {
			addRow(g)
		}
	}
	if none.confirmed+none.suggested > 0 {
		addRow(none)
	}
	limit := p.Limit
	if limit == 0 {
		limit = 100
	}
	top := reports.Table{Text: true, Wrap: true, Caption: env.Word("Vulnerabilità per esposizione", "Vulnerabilities by exposure"),
		Columns: []string{env.Word("Asset", "Asset"), env.Word("Zona", "Zone"), "CVE", "CVSS", "KEV", env.Word("Stato", "Status"),
			env.Word("Affidabilità", "Confidence"), env.Word("Rimedio", "Remediation")}}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Exposure > kept[j].Exposure })
	for i := range kept {
		m := &kept[i]
		if i >= limit {
			break
		}
		score := "—"
		if m.Score != nil {
			score = reports.FormatNumber(*m.Score, 1, env.Language)
		}
		kev := ""
		if m.KEV {
			kev = env.Word("Sì", "Yes")
		}
		status := env.Word("Da verificare", "To check")
		if m.Status == MatchConfirmed {
			status = env.Word("Confermata", "Confirmed")
		}
		rem := ""
		if len(m.Remediations) > 0 {
			rem = m.Remediations[0].Details
		}
		zone := m.ZoneName
		if zone == "" {
			zone = "—"
		}
		cve := m.CVE
		if cve == "" {
			cve = m.TrackingID
		}
		top.Rows = append(top.Rows, []reports.Cell{cell(m.AssetName), cell(zone), cell(cve), cell(score), cell(kev), cell(status),
			cell(strconv.Itoa(m.Confidence) + " %"), cell(rem)})
	}
	b.Tables = []reports.Table{t, top}
	if len(chart.Labels) > 1 {
		b.Chart = chart
	}
	return b, nil
}

// DiagramBoxes lays the zones out for a drawing: their saved boxes, or a
// grid when a zone has none.
func DiagramBoxes(zones []Zone) map[int64]Layout {
	out := map[int64]Layout{}
	cols := int(math.Ceil(math.Sqrt(float64(len(zones)))))
	if cols < 1 {
		cols = 1
	}
	for i := range zones {
		z := &zones[i]
		if z.Layout != nil {
			out[z.ID] = *z.Layout
			continue
		}
		out[z.ID] = Layout{X: float64(i%cols) * 300, Y: float64(i/cols) * 220, W: 260, H: 180}
	}
	return out
}

//nolint:gocyclo // the diagram, the conduits and the findings in turn
func renderZones(ctx context.Context, env *reports.SectionEnv, s *Store, p ReportParams, title string) (reports.Block, error) {
	scope, err := scopeZones(ctx, env.DB, env.OrgID, p.AssessmentID)
	if err != nil {
		return reports.Block{}, err
	}
	d, err := s.Diagram(ctx, env.OrgID)
	if err != nil {
		return reports.Block{}, err
	}
	b := reports.Block{Title: title}
	var zones []Zone
	for iZ := range d.Zones {
		z := &d.Zones[iZ]
		if scope == nil || scope[z.ID] {
			zones = append(zones, *z)
		}
	}
	if len(zones) == 0 {
		b.Text = env.Word("Nessuna zona definita nell'inventario.", "No zone defined in the inventory.")
		return b, nil
	}
	boxes := DiagramBoxes(zones)
	dg := &reports.Diagram{}
	alertZones := map[int64]bool{}
	for _, f := range d.Findings {
		alertZones[f.SrcZoneID], alertZones[f.DstZoneID] = true, true
	}
	for iZ := range zones {
		z := &zones[iZ]
		l := boxes[z.ID]
		box := reports.DiagramBox{ID: strconv.FormatInt(z.ID, 10), X: l.X, Y: l.Y, W: l.W, H: l.H, Title: z.Name,
			Subtitle: fmt.Sprintf("SL-T %d · %d %s", z.SLTarget, z.Assets, env.Word("asset", "assets")), Alert: alertZones[z.ID]}
		for _, a := range d.Assets {
			if a.ZoneID != nil && *a.ZoneID == z.ID {
				box.Items = append(box.Items, a.Name+" · "+roleName(a.Role, env))
			}
		}
		dg.Boxes = append(dg.Boxes, box)
	}
	for iC := range d.Conduits {
		c := &d.Conduits[iC]
		if scope != nil && (!scope[c.ZoneA] || !scope[c.ZoneB]) {
			continue
		}
		dg.Links = append(dg.Links, reports.DiagramLink{From: strconv.FormatInt(c.ZoneA, 10), To: strconv.FormatInt(c.ZoneB, 10),
			Label: conduitLabel(c), Alert: c.Findings > 0})
	}
	for _, f := range d.Findings {
		if scope != nil && !scope[f.SrcZoneID] && !scope[f.DstZoneID] {
			continue
		}
		if f.Kinds["no_conduit"] > 0 {
			dg.Links = append(dg.Links, reports.DiagramLink{From: strconv.FormatInt(f.SrcZoneID, 10), To: strconv.FormatInt(f.DstZoneID, 10),
				Label: env.Word("senza condotto: ", "no conduit: ") + strings.Join(f.Services, ", "), Alert: true, Dashed: true})
		}
	}
	b.Diagram = dg
	ct := reports.Table{Text: true, Wrap: true, Caption: env.Word("Condotti", "Conduits"), Columns: []string{env.Word("Condotto", "Conduit"),
		env.Word("Zone", "Zones"), env.Word("Direzione", "Direction"), env.Word("Ammesso", "Allowed"), env.Word("Applicato da", "Enforced by"), "SL-T"}}
	for iC := range d.Conduits {
		c := &d.Conduits[iC]
		if scope != nil && (!scope[c.ZoneA] || !scope[c.ZoneB]) {
			continue
		}
		dir := map[string]string{"a_to_b": c.ZoneAName + " → " + c.ZoneBName, "b_to_a": c.ZoneBName + " → " + c.ZoneAName, "both": "↔"}[c.Direction]
		sl := "—"
		if c.SLTarget != nil {
			sl = strconv.Itoa(*c.SLTarget)
		}
		by := c.EnforcedByName
		if by == "" {
			by = "—"
		}
		ct.Rows = append(ct.Rows, []reports.Cell{cell(c.Name), cell(c.ZoneAName + " – " + c.ZoneBName), cell(dir), cell(rulesText(c.Rules, env)), cell(by), cell(sl)})
	}
	if len(ct.Rows) > 0 {
		b.Tables = append(b.Tables, ct)
	}
	findings, err := s.Findings(ctx, env.OrgID)
	if err != nil {
		return reports.Block{}, err
	}
	ft := reports.Table{Text: true, Wrap: true, Caption: env.Word("Flussi non conformi (log Zeek)", "Non-conformant flows (Zeek logs)"),
		Columns: []string{env.Word("Da", "From"), env.Word("A", "To"), env.Word("Servizio", "Service"), env.Word("Rilievo", "Finding"),
			env.Word("Connessioni", "Connections"), env.Word("Ultima", "Last")}}
	n := 0
	for iF := range findings {
		f := &findings[iF]
		if scope != nil && !scope[f.SrcZoneID] && !scope[f.DstZoneID] {
			continue
		}
		n++
		if n > 200 {
			ft.Caption += env.Word(" (i primi 200)", " (the first 200)")
			break
		}
		kind := map[string]string{"no_conduit": env.Word("Nessun condotto tra le zone", "No conduit between the zones"),
			"direction":            env.Word("Direzione non ammessa dal condotto", "Direction the conduit does not allow"),
			"protocol_not_allowed": env.Word("Protocollo o porta non ammessi dal condotto", "Protocol or port the conduit does not allow")}[f.Kind]
		svc := f.Service
		if svc == "" {
			svc = "-"
		}
		ft.Rows = append(ft.Rows, []reports.Cell{cell(f.SrcName + " (" + f.SrcZone + ")"), cell(f.DstName + " (" + f.DstZone + ")"),
			cell(fmt.Sprintf("%s %s/%d", svc, f.Transport, f.Port)), cell(kind), numCell(float64(f.Connections), 0, env.Language),
			cell(inZone(f.LastSeen, env).Format("02/01/2006 15:04"))})
	}
	if n == 0 {
		b.Text = env.Word("Nessun flusso tra zone fuori dai condotti nei log importati.", "No flow between zones outside the conduits in the imported logs.")
	} else {
		b.Text = fmt.Sprintf(env.Word("%d flussi tra zone non sono ammessi dai condotti.", "%d flows between zones are not allowed by the conduits."), n)
		b.Tables = append(b.Tables, ft)
	}
	return b, nil
}

func inZone(t time.Time, env *reports.SectionEnv) time.Time {
	if env.Zone != nil {
		return t.In(env.Zone)
	}
	return t
}

func conduitLabel(c *Conduit) string {
	if c.Name != "" {
		return c.Name
	}
	var parts []string
	for _, r := range c.Rules {
		parts = append(parts, ruleText(r))
	}
	if len(parts) > 3 {
		parts = append(parts[:3], "…")
	}
	return strings.Join(parts, ", ")
}

func ruleText(r Rule) string {
	s := r.Service
	if r.Port > 0 {
		if s != "" {
			s += " "
		}
		t := r.Transport
		if t == "" {
			t = "tcp/udp"
		}
		s += t + "/" + strconv.Itoa(r.Port)
	} else if r.Transport != "" {
		s += " " + r.Transport
	}
	return strings.TrimSpace(s)
}

func rulesText(rules []Rule, env *reports.SectionEnv) string {
	if len(rules) == 0 {
		return env.Word("qualsiasi", "any")
	}
	parts := make([]string, 0, len(rules))
	for _, r := range rules {
		parts = append(parts, ruleText(r))
	}
	return strings.Join(parts, ", ")
}
