package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// The passive IDS and the risk assessment of the Sicurezza OT pack
// (openedge ot …; modules ot_ids and ot_risk, docs/modules/OT_IDS.md and
// docs/modules/OT_RISK.md). The acceptance of a risk is a person's, in the web
// UI: neither the CLI nor the MCP server accepts one.

var (
	idsStatus, idsKind, idsSeverity, idsNote, idsName, idsThreat, idsImpacts, idsTitle string
	idsZone, idsArea, idsDays, idsConduit, idsLikelihood                               int
	idsForget                                                                          bool
)

var otIDSCmd = &cobra.Command{
	Use: "ids", Short: "The passive IDS at a glance: sensors and their health, learning, open detections by severity and kind, coverage of the zones",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/ot-ids/summary") },
}

var otDetectionsCmd = &cobra.Command{
	Use: "detections", Short: "Detections (--status active|open|acknowledged|whitelisted|closed, --kind, --severity at least, --zone)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/ot-ids/detections" + qlQuery("status", idsStatus, "kind", idsKind, "severity", idsSeverity, "zone_id", strconv.Itoa(idsZone)))
	},
}

func detectionCmd(use, action, short string) *cobra.Command {
	c := &cobra.Command{Use: use + " <detection id>…", Short: short + " (--note)", Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return postPrint("/api/ot-ids/detections/"+args[0]+"/action", map[string]interface{}{"action": action, "note": idsNote})
			}
			ids := make([]int64, 0, len(args))
			for _, a := range args {
				n, err := strconv.ParseInt(a, 10, 64)
				if err != nil {
					return fmt.Errorf("%q: a detection id", a)
				}
				ids = append(ids, n)
			}
			return postPrint("/api/ot-ids/detections/bulk", map[string]interface{}{"ids": ids, "action": action, "note": idsNote})
		}}
	c.Flags().StringVar(&idsNote, "note", "", "why")
	return c
}

var otSensorsCmd = &cobra.Command{
	Use: "sensors", Short: "The passive sensors: health, last report, version, dropped packets, queue",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/ot-ids/sensors") },
}

var otSensorCreateCmd = &cobra.Command{
	Use: "sensor-create", Short: "Register a sensor (--name, --area, --zone): its token is printed once",
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"name": idsName}
		if idsArea > 0 {
			body["area_id"] = idsArea
		}
		if idsZone > 0 {
			body["zone_id"] = idsZone
		}
		return postPrint("/api/ot-ids/sensors", body)
	},
}

var otSensorTokenCmd = &cobra.Command{
	Use: "sensor-token <sensor id>", Short: "A new token for a sensor (the old one stops working)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/ot-ids/sensors/"+args[0]+"/token", map[string]interface{}{})
	},
}

var otBaselineCmd = &cobra.Command{
	Use: "baseline", Short: "The expected behavior (--kind pair|protocol|op|device|scanner|ip_conflict|cross_zone, --zone)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/ot-ids/baseline" + qlQuery("kind", idsKind, "zone_id", strconv.Itoa(idsZone)))
	},
}

var otLearnCmd = &cobra.Command{
	Use: "learn", Short: "Start (--days N) or end (--days 0) a learning period of the organization or a zone (--zone); --forget drops what it learned before",
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/ot-ids/learn", map[string]interface{}{"zone_id": idsZone, "days": idsDays, "forget": idsForget})
	},
}

var otRisksCmd = &cobra.Command{
	Use: "risks", Short: "The risk register, worst residual first (--zone, --band low|medium|high|critical)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/ot-risk/risks" + qlQuery("zone_id", strconv.Itoa(idsZone), "band", idsSeverity))
	},
}

var otRiskCmd = &cobra.Command{
	Use: "risk <risk id>", Short: "One risk: scenario, likelihood and impacts, countermeasures in effect and why, inherent and residual, acceptance, actions",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/ot-risk/risks/" + args[0]) },
}

// parseImpacts reads "production=5,safety=3".
func parseImpacts(s string) (map[string]int, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	out := map[string]int{}
	for _, p := range strings.Split(s, ",") {
		kv := strings.SplitN(p, "=", 2)
		if len(kv) != 2 {
			return nil, fmt.Errorf("--impacts: category=1..5, comma-separated")
		}
		n, err := strconv.Atoi(strings.TrimSpace(kv[1]))
		if err != nil || n < 1 || n > 5 {
			return nil, fmt.Errorf("--impacts %s: 1 to 5", kv[0])
		}
		out[strings.TrimSpace(kv[0])] = n
	}
	return out, nil
}

var otRiskCreateCmd = &cobra.Command{
	Use: "risk-create", Short: "A risk of a zone (--zone) or a conduit (--conduit) from a threat (--threat T01…), --likelihood, --impacts production=5,safety=3, --title",
	RunE: func(cmd *cobra.Command, args []string) error {
		im, err := parseImpacts(idsImpacts)
		if err != nil {
			return err
		}
		body := map[string]interface{}{}
		if idsZone > 0 {
			body["zone_id"] = idsZone
		}
		if idsConduit > 0 {
			body["conduit_id"] = idsConduit
		}
		if idsThreat != "" {
			body["threat_key"] = idsThreat
		}
		if idsTitle != "" {
			body["title"] = idsTitle
		}
		if idsLikelihood > 0 {
			body["likelihood"] = idsLikelihood
		}
		if im != nil {
			body["impacts"] = im
		}
		return postPrint("/api/ot-risk/risks", body)
	},
}

var otRiskActionCmd = &cobra.Command{
	Use: "risk-action <risk id>", Short: "A treatment action of a risk in the remediation actions (--owner user id, --title)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"title": idsTitle}
		if otOwner > 0 {
			body["owner_id"] = otOwner
		}
		return postPrint("/api/ot-risk/risks/"+args[0]+"/actions", body)
	},
}

var otThreatsCmd = &cobra.Command{
	Use: "threats", Short: "The OT threat catalog and the organization's own threats",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/ot-risk/threats") },
}

var otRiskSLCmd = &cobra.Command{
	Use: "risk-sl", Short: "The SL-T each zone's risks call for, with the driving risk and why",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/ot-risk/sl" + qlQuery("lang", otLang))
	},
}

var otHeatMapCmd = &cobra.Command{
	Use: "heatmap", Short: "The 5×5 heat map, inherent and residual (--zone)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/ot-risk/heatmap" + qlQuery("zone_id", strconv.Itoa(idsZone)))
	},
}

var otRiskReviewCmd = &cobra.Command{
	Use: "risk-review", Short: "Freeze the register as a review (--title); without --title, list the reviews and the trend",
	RunE: func(cmd *cobra.Command, args []string) error {
		if idsTitle == "" {
			return getPrint("/api/ot-risk/reviews")
		}
		return postPrint("/api/ot-risk/reviews", map[string]interface{}{"title": idsTitle, "note": idsNote})
	},
}

var otRiskReportCmd = &cobra.Command{
	Use: "risk-report", Short: "The heat map with the SL-T and the risk register (--lang it|en, --format pdf|xlsx, -o file)",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/ot-risk/report.pdf" + qlQuery("lang", otLang, "format", otFormat))
		if err != nil {
			return err
		}
		f := otFormat
		if f == "" {
			f = "pdf"
		}
		return writeOutput(raw, "ot-risk."+f)
	},
}

func init() {
	otDetectionsCmd.Flags().StringVar(&idsStatus, "status", "active", "active, open, acknowledged, whitelisted, closed (comma-separated)")
	otDetectionsCmd.Flags().StringVar(&idsKind, "kind", "", "new_device, new_pair, new_protocol, dangerous_op, off_hours, cross_zone, scan, ip_conflict, sensor_offline")
	otDetectionsCmd.Flags().StringVar(&idsSeverity, "severity", "", "at least: info, warning, high, critical")
	otDetectionsCmd.Flags().IntVar(&idsZone, "zone", 0, "zone id")
	otSensorCreateCmd.Flags().StringVar(&idsName, "name", "", "sensor name")
	otSensorCreateCmd.Flags().IntVar(&idsArea, "area", 0, "area its alarms are filed under")
	otSensorCreateCmd.Flags().IntVar(&idsZone, "zone", 0, "zone it watches")
	otBaselineCmd.Flags().StringVar(&idsKind, "kind", "", "pair, protocol, op, device, scanner, ip_conflict, cross_zone")
	otBaselineCmd.Flags().IntVar(&idsZone, "zone", 0, "zone id")
	otLearnCmd.Flags().IntVar(&idsZone, "zone", 0, "zone id (none: the organization)")
	otLearnCmd.Flags().IntVar(&idsDays, "days", 7, "days of learning (0 ends it)")
	otLearnCmd.Flags().BoolVar(&idsForget, "forget", false, "drop what was learned before (accepted entries stay)")
	otRisksCmd.Flags().IntVar(&idsZone, "zone", 0, "zone id")
	otRisksCmd.Flags().StringVar(&idsSeverity, "band", "", "residual band")
	otRiskCreateCmd.Flags().IntVar(&idsZone, "zone", 0, "zone id")
	otRiskCreateCmd.Flags().IntVar(&idsConduit, "conduit", 0, "conduit id")
	otRiskCreateCmd.Flags().StringVar(&idsThreat, "threat", "", "threat key (T01…, ORG-01…)")
	otRiskCreateCmd.Flags().StringVar(&idsTitle, "title", "", "title (the threat's by default)")
	otRiskCreateCmd.Flags().IntVar(&idsLikelihood, "likelihood", 0, "1-5 (the threat's by default)")
	otRiskCreateCmd.Flags().StringVar(&idsImpacts, "impacts", "", "category=1..5,… (the threat's by default)")
	otRiskActionCmd.Flags().IntVar(&otOwner, "owner", 0, "owner (user id)")
	otRiskActionCmd.Flags().StringVar(&idsTitle, "title", "", "title")
	otHeatMapCmd.Flags().IntVar(&idsZone, "zone", 0, "zone id")
	otRiskSLCmd.Flags().StringVar(&otLang, "lang", "it", "it or en")
	otRiskReviewCmd.Flags().StringVar(&idsTitle, "title", "", "review title")
	otRiskReviewCmd.Flags().StringVar(&idsNote, "note", "", "note")
	otRiskReportCmd.Flags().StringVar(&otLang, "lang", "it", "it or en")
	otRiskReportCmd.Flags().StringVar(&otFormat, "format", "pdf", "pdf or xlsx")
	otRiskReportCmd.Flags().StringVarP(&qlOutput, "output", "o", "", "file (- for stdout)")
	cmds := []*cobra.Command{otIDSCmd, otDetectionsCmd,
		detectionCmd("ack", "acknowledge", "Acknowledge detections (their alarms too)"),
		detectionCmd("accept-expected", "whitelist", "Add what detections saw to the expected behavior (their alarms clear)"),
		detectionCmd("close", "close", "Close detections"),
		otSensorsCmd, otSensorCreateCmd, otSensorTokenCmd, otBaselineCmd, otLearnCmd,
		otRisksCmd, otRiskCmd, otRiskCreateCmd, otRiskActionCmd, otThreatsCmd, otRiskSLCmd, otHeatMapCmd, otRiskReviewCmd, otRiskReportCmd}
	for _, c := range cmds {
		c.SilenceUsage, c.SilenceErrors = true, true
	}
	otCmd.AddCommand(cmds...)
}

// ---- MCP --------------------------------------------------------------------

func otIDSRiskTools() []mcpTool {
	return []mcpTool{
		{Name: "get_ot_ids_summary", Description: "The passive IDS (module ot_ids): sensors with health (online, stale, offline, never), last report, " +
			"dropped packets; the learning period; open detections by severity and kind; the expected behavior by kind; which zones a sensor sees.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "list_ot_ids_detections", Description: "IDS detections, open first: new device, new talker pair, new protocol, write/program/stop/" +
			"firmware command from an unexpected source (dangerous_op), off-hours traffic, cross-zone flow without a conduit, scan, IP claimed " +
			"by two MACs, sensor offline; with severity, source and destination assets and zones, protocol, function, occurrences, evidence, alarm.",
			InputSchema: jsonSchema(map[string]interface{}{"status": propStr("active (default), open, acknowledged, whitelisted, closed"),
				"kind": propStr("Kind"), "severity": propStr("At least: info, warning, high, critical"), "zone_id": propInt("Zone"),
				"detection_id": propInt("One detection"), "limit": propInt("At most")})},
		{Name: "decide_ot_ids_detection", Description: "Acknowledge (acknowledge), add to the expected behavior (whitelist: the same traffic is " +
			"quiet afterwards), close or reopen detections, with a note. The alarm follows (acknowledged, cleared).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"detection_ids": propAny("[ids]"), "action": propStr("acknowledge, whitelist, close, reopen"),
				"note": propStr("Why")}, []string{"detection_ids", "action"})},
		{Name: "list_ot_ids_baseline", Description: "The expected behavior the IDS learned or a person accepted: pairs with their hours, protocols, " +
			"functions that change a device, devices, accepted scanners.",
			InputSchema: jsonSchema(map[string]interface{}{"kind": propStr("pair, protocol, op, device, scanner, ip_conflict, cross_zone"),
				"zone_id": propInt("Zone"), "q": propStr("Address, name"), "origin": propStr("learned or accepted")})},
		{Name: "list_ot_risks", Description: "The OT risk register (module ot_risk, IEC 62443-3-2): per zone or conduit the threat scenario, " +
			"likelihood and impacts 1-5, inherent risk, countermeasures with whether each is in effect and why, residual risk and band, " +
			"treatment, acceptance (valid or lapsed), actions; with risk_id one risk.",
			InputSchema: jsonSchema(map[string]interface{}{"risk_id": propInt("One risk"), "zone_id": propInt("Zone"), "band": propStr("Residual band")})},
		{Name: "list_ot_risk_threats", Description: "The threat catalog (about twenty OT threats with default likelihood, impacts, attacker " +
			"level, IEC 62443 FRs and typical countermeasures, plus the organization's own) and the organization's likelihood and impact scales.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "save_ot_risk", Description: "Create (no risk_id) or change a risk: zone_id or conduit_id, threat_key (T01… from the catalog: " +
			"its text, likelihood and impacts are the defaults), title, scenario, consequences, likelihood 1-5, impacts {category: 1-5}, " +
			"countermeasures [{kind: manual|assessment|vulnerability|ids, ref, label, reduces: likelihood|impact, levels: 1|2}], treatment " +
			"reduce|accept|transfer|avoid, owner_id. Accepting a risk is a person's act in the web UI, not this tool's.",
			InputSchema: jsonSchema(map[string]interface{}{"risk_id": propInt("The risk to change"), "zone_id": propInt("Zone"), "conduit_id": propInt("Conduit"),
				"threat_key": propStr("Threat"), "title": propStr("Title"), "scenario": propStr("Scenario"), "consequences": propStr("Consequences"),
				"likelihood": propInt("1-5"), "impacts": propAny("{\"production\": 4, \"safety\": 3}"), "countermeasures": propAny("[{kind, ref, label, reduces, levels}]"),
				"treatment": propStr("reduce, accept, transfer, avoid"), "owner_id": propInt("Owner")})},
		{Name: "get_ot_risk_overview", Description: "The heat map (5×5, inherent and residual), the SL-T each zone's risks call for (low → 1, " +
			"medium → attacker level up to 2, high → attacker level, critical → at least 3) with the driving risk and the reasons, and the trend " +
			"over the reviews; with zone_id the countermeasure options of a zone (assessment answers, vulnerabilities, IDS coverage).",
			InputSchema: jsonSchema(map[string]interface{}{"zone_id": propInt("Countermeasure options of this zone"), "lang": propStr("it or en")})},
		{Name: "create_ot_risk_action", Description: "A treatment action of a risk in the remediation actions (source risk): due in 30 days for " +
			"a critical residual risk, 90 for high, 180 for medium, 365 otherwise unless due_at; owner_id a user of the organization.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"risk_id": propInt("The risk"), "title": propStr("Title"), "owner_id": propInt("Owner"),
				"due_at": propStr("YYYY-MM-DD")}, []string{"risk_id"})},
		{Name: "export_ot_risk_report", Description: "The risk report (heat map with the SL-T, risk register; lang it or en, format pdf or xlsx), " +
			"kept in the report archive and answered with a signed link.",
			InputSchema: jsonSchema(map[string]interface{}{"lang": propStr("it or en"), "format": propStr("pdf or xlsx")})},
	}
}

//nolint:gocyclo // one case per tool
func (s *mcpServer) otIDSRiskTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "get_ot_ids_summary":
		out, err := s.toolGet("/api/ot-ids/summary")
		return out, true, err
	case "list_ot_ids_detections":
		if id := intArg(args, "detection_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/ot-ids/detections/%d", id))
			return out, true, err
		}
		status := strArg(args, "status")
		if status == "" {
			status = "active"
		}
		out, err := s.toolGet("/api/ot-ids/detections" + qlQuery("status", status, "kind", strArg(args, "kind"), "severity", strArg(args, "severity"),
			"zone_id", strconv.Itoa(intArg(args, "zone_id")), "limit", strconv.Itoa(intArg(args, "limit"))))
		return out, true, err
	case "decide_ot_ids_detection":
		ids, ok := args["detection_ids"].([]interface{})
		if !ok || len(ids) == 0 {
			if id := intArg(args, "detection_id"); id > 0 {
				ids = []interface{}{float64(id)}
			} else {
				return "", true, fmt.Errorf("detection_ids: [ids]")
			}
		}
		out, err := s.toolPost("/api/ot-ids/detections/bulk", map[string]interface{}{"ids": ids, "action": strArg(args, "action"), "note": strArg(args, "note")})
		return out, true, err
	case "list_ot_ids_baseline":
		out, err := s.toolGet("/api/ot-ids/baseline" + qlQuery("kind", strArg(args, "kind"), "zone_id", strconv.Itoa(intArg(args, "zone_id")),
			"q", strArg(args, "q"), "origin", strArg(args, "origin")))
		return out, true, err
	case "list_ot_risks":
		if id := intArg(args, "risk_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/ot-risk/risks/%d", id))
			return out, true, err
		}
		out, err := s.toolGet("/api/ot-risk/risks" + qlQuery("zone_id", strconv.Itoa(intArg(args, "zone_id")), "band", strArg(args, "band")))
		return out, true, err
	case "list_ot_risk_threats":
		t, err := s.toolGet("/api/ot-risk/threats")
		if err != nil {
			return "", true, err
		}
		sc, err := s.toolGet("/api/ot-risk/settings")
		if err != nil {
			return "", true, err
		}
		return "Threats:\n" + t + "\n\nScales:\n" + sc, true, nil
	case "save_ot_risk":
		body := pick(args, "zone_id", "conduit_id", "threat_key", "title", "scenario", "consequences", "likelihood", "impacts", "countermeasures",
			"treatment", "owner_id")
		if id := intArg(args, "risk_id"); id > 0 {
			out, err := s.toolPut(fmt.Sprintf("/api/ot-risk/risks/%d", id), body)
			return out, true, err
		}
		out, err := s.toolPost("/api/ot-risk/risks", body)
		return out, true, err
	case "get_ot_risk_overview":
		if z := intArg(args, "zone_id"); z > 0 {
			out, err := s.toolGet("/api/ot-risk/countermeasure-options" + qlQuery("zone_id", strconv.Itoa(z), "lang", strArg(args, "lang")))
			return out, true, err
		}
		var parts []string
		for _, p := range []struct{ title, path string }{{"Heat map", "/api/ot-risk/heatmap"}, {"SL-T", "/api/ot-risk/sl" + qlQuery("lang", strArg(args, "lang"))},
			{"Trend", "/api/ot-risk/reviews"}} {
			out, err := s.toolGet(p.path)
			if err != nil {
				return "", true, err
			}
			parts = append(parts, p.title+":\n"+out)
		}
		return strings.Join(parts, "\n\n"), true, nil
	case "create_ot_risk_action":
		id, err := needID(args, "risk_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/ot-risk/risks/%d/actions", id), pick(args, "title", "owner_id", "due_at"))
		return out, true, err
	case "export_ot_risk_report":
		f := strArg(args, "format")
		if f == "" {
			f = "pdf"
		}
		out, err := s.toolPost("/api/ot-risk/report", map[string]interface{}{"lang": strArg(args, "lang"), "formats": []string{f}})
		return out, true, err
	}
	return "", false, nil
}
