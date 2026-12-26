package cmd

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// OT security assessments (openedge assessment; module assessment of the
// Sicurezza OT pack, docs/modules/ASSESSMENT.md): frameworks, assessments, bulk
// answers, scores and gaps, reports and exports, remediation actions.
// Nothing here signs: the sign-off and freeze is done by a person in the
// web UI (with an electronic signature when the Compliance pack asks).

var (
	asTitle, asFrameworks, asLang, asNewLang, asStatus, asFile, asFramework, asQuestion, asValue, asNotes, asZone, asKind, asFormat, asWhat, asEntity string
	asZones                                                                                                                                           []string
	asSL, asMaturity, asOwner                                                                                                                         int
	asAssessment                                                                                                                                      int64
	asMinRisk                                                                                                                                         float64
)

var assessmentCmd = &cobra.Command{Use: "assessment", Aliases: []string{"assessments"},
	Short: "NIS2 / IEC 62443 assessments: frameworks, answers, scores, gaps, reports, remediation actions"}

var asFrameworksCmd = &cobra.Command{
	Use: "frameworks [key]", Short: "The catalogs (NIS2, ACN baseline measures, IEC 62443-3-3, quick check): versions, domains, sources; with a key its questions",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			return getPrint("/api/assessments/frameworks/" + url.PathEscape(args[0]))
		}
		return getPrint("/api/assessments/frameworks")
	},
}

var asListCmd = &cobra.Command{
	Use: "list", Short: "The organization's assessments with their figures (--status in_progress,review,frozen)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/assessments" + qlQuery("status", asStatus))
	},
}

var asShowCmd = &cobra.Command{
	Use: "show <id>", Short: "One assessment: scope, frameworks, zones, figures", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/assessments/" + args[0]) },
}

// parseZones reads "Cella robot:2".
func parseZones(in []string) ([]map[string]interface{}, error) {
	var out []map[string]interface{}
	for _, z := range in {
		i := strings.LastIndexByte(z, ':')
		if i <= 0 {
			return nil, fmt.Errorf("zone %q: name:SL-T (1-4)", z)
		}
		sl, err := strconv.Atoi(z[i+1:])
		if err != nil || sl < 1 || sl > 4 {
			return nil, fmt.Errorf("zone %q: SL-T 1 to 4", z)
		}
		out = append(out, map[string]interface{}{"name": strings.TrimSpace(z[:i]), "sl_target": sl})
	}
	return out, nil
}

var asCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Start an assessment (--title, --frameworks nis2,acn_base,iec62443_3_3,quickcheck, --entity important|essential, --zone \"Cella robot:2\" repeated, --sl 2, --lang it|en)",
	RunE: func(cmd *cobra.Command, args []string) error {
		zones, err := parseZones(asZones)
		if err != nil {
			return err
		}
		body := map[string]interface{}{"title": asTitle, "frameworks": strings.Split(asFrameworks, ","), "language": asNewLang, "sl_target": asSL}
		if len(zones) > 0 {
			body["zones"] = zones
		}
		if asEntity != "" {
			body["entity_type"] = asEntity
		}
		return postPrint("/api/assessments", body)
	},
}

// readAnswerFile reads answers from JSON (an array of answers, or
// {"answers": […]}) or CSV (header framework,question_id,zone,value,maturity,notes).
//
//nolint:gocyclo // one case per format or tool
func readAnswerFile(name string) ([]map[string]interface{}, error) {
	var r io.Reader = os.Stdin
	if name != "-" {
		f, err := os.Open(name) //nolint:gosec // a file the user names
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	raw, err := io.ReadAll(io.LimitReader(r, 20<<20))
	if err != nil {
		return nil, err
	}
	trim := strings.TrimSpace(strings.TrimPrefix(string(raw), "\xef\xbb\xbf"))
	if strings.HasPrefix(trim, "[") || strings.HasPrefix(trim, "{") {
		var list []map[string]interface{}
		if strings.HasPrefix(trim, "{") {
			var w struct {
				Answers []map[string]interface{} `json:"answers"`
			}
			if err = json.Unmarshal(raw, &w); err != nil {
				return nil, err
			}
			list = w.Answers
		} else if err = json.Unmarshal(raw, &list); err != nil {
			return nil, err
		}
		return list, nil
	}
	cr := csv.NewReader(strings.NewReader(strings.TrimPrefix(trim, "\xef\xbb\xbf")))
	cr.FieldsPerRecord = -1
	if strings.Count(strings.SplitN(trim, "\n", 2)[0], ";") > strings.Count(strings.SplitN(trim, "\n", 2)[0], ",") {
		cr.Comma = ';'
	}
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("the CSV has no answer")
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	if _, ok := col["question_id"]; !ok {
		return nil, fmt.Errorf("the CSV needs a question_id column (framework,question_id,zone,value,maturity,notes)")
	}
	get := func(r []string, k string) string {
		if i, ok := col[k]; ok && i < len(r) {
			return strings.TrimSpace(r[i])
		}
		return ""
	}
	var out []map[string]interface{}
	for _, r := range rows[1:] {
		a := map[string]interface{}{"framework": get(r, "framework"), "question_id": get(r, "question_id")}
		if z := get(r, "zone"); z != "" {
			a["zone"] = z
		}
		if v := get(r, "value"); v != "" {
			a["value"] = v
		}
		if m := get(r, "maturity"); m != "" {
			n, err := strconv.Atoi(m)
			if err != nil {
				return nil, fmt.Errorf("maturity %q: 0 to 5", m)
			}
			a["maturity"] = n
		}
		if n := get(r, "notes"); n != "" {
			a["notes"] = n
		}
		out = append(out, a)
	}
	return out, nil
}

// resolveAnswers turns zone names into zone ids and fills a missing
// framework when the assessment has only one.
func resolveAnswers(get func(string) ([]byte, error), id int64, answers []map[string]interface{}) ([]map[string]interface{}, error) {
	raw, err := get(fmt.Sprintf("/api/assessments/%d", id))
	if err != nil {
		return nil, err
	}
	var x struct {
		Frameworks []struct {
			Key string `json:"key"`
		} `json:"frameworks"`
		Zones []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"zones"`
	}
	if err := json.Unmarshal(raw, &x); err != nil {
		return nil, err
	}
	for _, a := range answers {
		if fw, _ := a["framework"].(string); fw == "" && len(x.Frameworks) == 1 {
			a["framework"] = x.Frameworks[0].Key
		}
		if zn, ok := a["zone"].(string); ok {
			found := false
			for _, z := range x.Zones {
				if strings.EqualFold(z.Name, zn) || strconv.FormatInt(z.ID, 10) == zn {
					a["zone_id"], found = z.ID, true
				}
			}
			if !found {
				return nil, fmt.Errorf("zone %q is not a zone of assessment %d", zn, id)
			}
			delete(a, "zone")
		}
	}
	return answers, nil
}

var asAnswerCmd = &cobra.Command{
	Use: "answer <id>",
	Short: "Answer questions: -f answers.json|answers.csv (- for stdin), or one with --question ID --value yes|partial|no|na " +
		"[--maturity 0-5] [--zone name] [--framework key] [--notes …]",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return fmt.Errorf("the assessment id is a number")
		}
		var answers []map[string]interface{}
		if asFile != "" {
			if answers, err = readAnswerFile(asFile); err != nil {
				return err
			}
		} else {
			if asQuestion == "" {
				return fmt.Errorf("--question or -f")
			}
			a := map[string]interface{}{"framework": asFramework, "question_id": asQuestion}
			if asValue != "" {
				a["value"] = asValue
			}
			if cmd.Flags().Changed("maturity") {
				a["maturity"] = asMaturity
			}
			if asNotes != "" {
				a["notes"] = asNotes
			}
			if asZone != "" {
				a["zone"] = asZone
			}
			answers = []map[string]interface{}{a}
		}
		if answers, err = resolveAnswers(GetClient().RawGet, id, answers); err != nil {
			return err
		}
		raw, err := rawPut(fmt.Sprintf("/api/assessments/%d/answers", id), map[string]interface{}{"answers": answers})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

func asGet(suffix string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error { return getPrint("/api/assessments/" + args[0] + suffix) }
}

func asPost(suffix string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/assessments/"+args[0]+suffix, map[string]interface{}{})
	}
}

var asScoreCmd = &cobra.Command{Use: "score <id>", Short: "Compliance and maturity per framework and domain, SL-A per zone and FR, roadmap",
	Args: cobra.ExactArgs(1), RunE: asGet("/score")}
var asGapsCmd = &cobra.Command{Use: "gaps <id>", Short: "The gaps ranked by risk, with their remediation and action",
	Args: cobra.ExactArgs(1), RunE: asGet("/gaps")}
var asDeltaCmd = &cobra.Command{Use: "delta <id>", Short: "What changed since the assessment this one re-assesses",
	Args: cobra.ExactArgs(1), RunE: asGet("/delta")}
var asSubmitCmd = &cobra.Command{Use: "submit <id>", Short: "Send to review (answers stop changing; sign-off in the web UI)",
	Args: cobra.ExactArgs(1), RunE: asPost("/submit")}
var asReopenCmd = &cobra.Command{Use: "reopen <id>", Short: "Back to in progress from review", Args: cobra.ExactArgs(1), RunE: asPost("/reopen")}
var asReassessCmd = &cobra.Command{Use: "reassess <id>", Short: "A new assessment from this one, its answers carried over",
	Args: cobra.ExactArgs(1), RunE: asPost("/reassess")}
var asVerifyCmd = &cobra.Command{Use: "verify", Short: "Verify the hash chain of the organization's frozen assessments",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/assessments/snapshots/verify") }}

var asReportCmd = &cobra.Command{
	Use: "report <id>", Short: "Download the report (--kind executive|technical, --lang it|en, --format pdf|xlsx, -o file)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/assessments/" + args[0] + "/report.pdf" + qlQuery("kind", asKind, "lang", asLang, "format", asFormat))
		if err != nil {
			return err
		}
		f := asFormat
		if f == "" {
			f = "pdf"
		}
		return writeOutput(raw, "assessment-"+args[0]+"-"+asKind+"."+f)
	},
}

var asExportCmd = &cobra.Command{
	Use: "export <id>", Short: "Export answers or gaps (--format csv|xlsx|json, --what answers|gaps, --lang, -o file)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		f := asFormat
		if f == "" || f == "pdf" {
			f = "json"
		}
		raw, err := GetClient().RawGet("/api/assessments/" + args[0] + "/export." + f + qlQuery("what", asWhat, "lang", asLang))
		if err != nil {
			return err
		}
		return writeOutput(raw, "assessment-"+args[0]+"."+f)
	},
}

var asActionsCmd = &cobra.Command{
	Use: "actions", Short: "Remediation actions (--assessment N, --status open,in_progress, --mine, --overdue)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/assessments/actions" + qlQuery("assessment_id", strconv.FormatInt(asAssessment, 10), "status", asStatus,
			"mine", strconv.FormatBool(qlMine), "overdue", strconv.FormatBool(qlOverdue)))
	},
}

var asActionsFromGapsCmd = &cobra.Command{
	Use: "actions-from-gaps <id>", Short: "One remediation action per gap (--owner user id, --min-risk 0-5)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"min_risk": asMinRisk}
		if asOwner > 0 {
			body["owner_id"] = asOwner
		}
		return postPrint("/api/assessments/"+args[0]+"/actions", body)
	},
}

var asAssessorsCmd = &cobra.Command{Use: "assessors", Short: "The assessors assigned to the organization",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/assessments/assignments") }}

var asAssignCmd = &cobra.Command{Use: "assign <user-id>", Short: "Assign a user (role assessor) to the organization (administrators)",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		uid, err := strconv.Atoi(args[0])
		if err != nil {
			return fmt.Errorf("the user id is a number")
		}
		return postPrint("/api/assessments/assignments", map[string]interface{}{"user_id": uid})
	}}

func init() {
	asListCmd.Flags().StringVar(&asStatus, "status", "", "in_progress, review, frozen (comma-separated)")
	asCreateCmd.Flags().StringVar(&asTitle, "title", "", "title")
	asCreateCmd.Flags().StringVar(&asFrameworks, "frameworks", "quickcheck", "nis2, acn_base, iec62443_3_3, quickcheck (comma-separated)")
	asCreateCmd.Flags().StringVar(&asEntity, "entity", "", "acn_base: important (87 requirements) or essential (116); default the organization's NIS2 profile, else important")
	asCreateCmd.Flags().StringArrayVar(&asZones, "zone", nil, "a zone and its target security level, name:SL (repeat)")
	asCreateCmd.Flags().IntVar(&asSL, "sl", 2, "the SL-T of the default zone when IEC 62443 is chosen without --zone")
	asCreateCmd.Flags().StringVar(&asNewLang, "lang", "it", "it or en")
	asAnswerCmd.Flags().StringVarP(&asFile, "file", "f", "", "answers: JSON or CSV (- for stdin)")
	asAnswerCmd.Flags().StringVar(&asFramework, "framework", "", "framework key (default: the assessment's only one)")
	asAnswerCmd.Flags().StringVar(&asQuestion, "question", "", "question id")
	asAnswerCmd.Flags().StringVar(&asValue, "value", "", "yes, partial, no, na")
	asAnswerCmd.Flags().IntVar(&asMaturity, "maturity", 0, "maturity 0-5 (-1 clears it)")
	asAnswerCmd.Flags().StringVar(&asNotes, "notes", "", "notes")
	asAnswerCmd.Flags().StringVar(&asZone, "zone", "", "zone name (IEC 62443)")
	for _, c := range []*cobra.Command{asReportCmd, asExportCmd} {
		c.Flags().StringVar(&asLang, "lang", "", "it or en (default: the assessment's)")
		c.Flags().StringVar(&asFormat, "format", "", "pdf|xlsx (report), csv|xlsx|json (export)")
		c.Flags().StringVarP(&qlOutput, "output", "o", "", "file (- for stdout)")
	}
	asReportCmd.Flags().StringVar(&asKind, "kind", "technical", "executive or technical")
	asExportCmd.Flags().StringVar(&asWhat, "what", "answers", "answers or gaps (csv)")
	asActionsCmd.Flags().Int64Var(&asAssessment, "assessment", 0, "only this assessment's")
	asActionsCmd.Flags().StringVar(&asStatus, "status", "", "open, in_progress, done, cancelled")
	asActionsCmd.Flags().BoolVar(&qlMine, "mine", false, "only mine")
	asActionsCmd.Flags().BoolVar(&qlOverdue, "overdue", false, "only those overdue")
	asActionsFromGapsCmd.Flags().IntVar(&asOwner, "owner", 0, "owner (user id)")
	asActionsFromGapsCmd.Flags().Float64Var(&asMinRisk, "min-risk", 0, "only gaps with at least this risk")
	assessmentCmd.AddCommand(asFrameworksCmd, asListCmd, asShowCmd, asCreateCmd, asAnswerCmd, asScoreCmd, asGapsCmd, asDeltaCmd,
		asSubmitCmd, asReopenCmd, asReassessCmd, asVerifyCmd, asReportCmd, asExportCmd, asActionsCmd, asActionsFromGapsCmd,
		asAssessorsCmd, asAssignCmd)
	var quiet func(c *cobra.Command)
	quiet = func(c *cobra.Command) {
		c.SilenceUsage, c.SilenceErrors = true, true
		for _, s := range c.Commands() {
			quiet(s)
		}
	}
	quiet(assessmentCmd)
	rootCmd.AddCommand(assessmentCmd)
}

// ---- MCP --------------------------------------------------------------------

func assessmentTools() []mcpTool {
	return []mcpTool{
		{Name: "list_assessment_frameworks", Description: "OT security assessment catalogs (module assessment): NIS2 (Art. 20/21/23, " +
			"D.Lgs. 138/2024), the ACN baseline measures (acn_base: one question per requirement of determination 379907/2025, 87 for important and " +
			"116 for essential entities), IEC 62443-3-3 (FR1–FR7, SR/RE per security level, answered per zone) and the 30-question quick check: " +
			"version, domains, sources, how many questions are marked uncertain. With framework: its questions (id, domain, references, " +
			"weight, answer type, guidance, evidence expected, remediation, effort/cost), the organization's own included.",
			InputSchema: jsonSchema(map[string]interface{}{"framework": propStr("nis2, acn_base, iec62443_3_3 or quickcheck")})},
		{Name: "list_assessments", Description: "The organization's assessments: number, title, status (in_progress, review, frozen), " +
			"frameworks (with the entity type of acn_base), zones with SL-T, compliance %, maturity, coverage, gaps. With assessment_id: one assessment.",
			InputSchema: jsonSchema(map[string]interface{}{"assessment_id": propInt("One assessment"), "status": propStr("States, comma-separated")})},
		{Name: "create_assessment", Description: "Start an assessment: title, frameworks (nis2, acn_base, iec62443_3_3, quickcheck), zones " +
			"([{name, sl_target 1-4, description}]; IEC 62443 is answered per zone, a default zone at sl_target when none), language " +
			"(it, en), method, scope ({site_ids, area_ids, lines, description}). acn_base takes the requirements of entity_type " +
			"(important, essential), by default the organization's NIS2 profile's, important when it has none.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"title": propStr("Title"), "frameworks": propAny("Array of framework keys"),
				"zones": propAny("Array of {name, sl_target, description}"), "sl_target": propInt("SL-T of the default zone"),
				"language": propStr("it or en"), "entity_type": propStr("acn_base: important or essential"), "method": propStr("How it is run"), "scope": propAny("{site_ids, area_ids, lines, description}")},
				[]string{"title", "frameworks"})},
		{Name: "answer_assessment_questions", Description: "Answer questions of an assessment in progress, in bulk: answers " +
			"[{framework, question_id, zone (name, IEC 62443 only) or zone_id, value yes|partial|no|na, maturity 0-5, notes, flagged, skipped}]. " +
			"A maturity question takes maturity (its value follows). Returns what was saved and the new figures.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"assessment_id": propInt("The assessment"),
				"answers": propAny("Array of answers")}, []string{"assessment_id", "answers"})},
		{Name: "get_assessment_score", Description: "An assessment's figures: overall and per framework/domain compliance % (Σ weight×score / " +
			"Σ weight) and maturity 0–5, coverage, requirements met out of 87 or 116 (acn_base; the NIS2 score does not measure them), SL-A against SL-T per zone and FR (IEC 62443-3-3), roadmap (quick wins, 3 and 12 months, " +
			"person-days). With delta: the comparison with the assessment it re-assesses.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"assessment_id": propInt("The assessment"),
				"delta": propBool("Also what changed since the previous assessment")}, []string{"assessment_id"})},
		{Name: "list_assessment_gaps", Description: "An assessment's gaps ranked by risk (weight × (1 − score)): question, zone, answer, " +
			"risk level, horizon, effort in person-days, cost class, remediation hint, the action made of it.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"assessment_id": propInt("The assessment"),
				"min_risk": propAny("Only gaps with at least this risk (0-5)"), "limit": propInt("At most this many")}, []string{"assessment_id"})},
		{Name: "export_assessment_report", Description: "An assessment's report: kind executive (summary, SL radar, top gaps, roadmap) or " +
			"technical (all of it with the annex of answers and evidence), language it or en. Formats pdf/xlsx are kept in the report " +
			"archive and answered with a signed download link; json gives the whole assessment as data (for document templates), csv the " +
			"answers or the gaps (what).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"assessment_id": propInt("The assessment"), "kind": propStr("executive or technical"),
				"lang": propStr("it or en"), "format": propStr("pdf, xlsx, json or csv"), "what": propStr("csv: answers or gaps")},
				[]string{"assessment_id"})},
		{Name: "create_remediation_actions", Description: "Turn an assessment's gaps into remediation actions (one per gap; a gap with an " +
			"action keeps it): keys (framework|question|zone id, from list_assessment_gaps) or every gap above min_risk, owner_id, due by the " +
			"gap's horizon.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"assessment_id": propInt("The assessment"), "keys": propAny("Array of gap keys"),
				"owner_id": propInt("Owner (a user of the organization)"), "min_risk": propAny("Only gaps with at least this risk")}, []string{"assessment_id"})},
		{Name: "list_remediation_actions", Description: "Remediation actions of the organization: title, assessment, question, zone, owner, " +
			"due date, status (open, in_progress, done, cancelled), overdue, horizon, risk, effort.",
			InputSchema: jsonSchema(map[string]interface{}{"assessment_id": propInt("Only this assessment's"), "status": propStr("States, comma-separated"),
				"overdue": propBool("Only those overdue")})},
	}
}

//nolint:gocyclo // one case per format or tool
func (s *mcpServer) assessmentTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_assessment_frameworks":
		if k := strArg(args, "framework"); k != "" {
			out, err := s.toolGet("/api/assessments/frameworks/" + url.PathEscape(k))
			return out, true, err
		}
		out, err := s.toolGet("/api/assessments/frameworks")
		return out, true, err
	case "list_assessments":
		if id := intArg(args, "assessment_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/assessments/%d", id))
			return out, true, err
		}
		out, err := s.toolGet("/api/assessments" + qlQuery("status", strArg(args, "status")))
		return out, true, err
	case "create_assessment":
		out, err := s.toolPost("/api/assessments", pick(args, "title", "frameworks", "zones", "sl_target", "language", "method", "scope", "entity_type"))
		return out, true, err
	case "answer_assessment_questions":
		id, err := needID(args, "assessment_id")
		if err != nil {
			return "", true, err
		}
		list, ok := args["answers"].([]interface{})
		if !ok || len(list) == 0 {
			return "", true, fmt.Errorf("answers: an array of answers")
		}
		answers := make([]map[string]interface{}, 0, len(list))
		for _, x := range list {
			m, ok := x.(map[string]interface{})
			if !ok {
				return "", true, fmt.Errorf("answers: each one an object")
			}
			// Nothing an agent sends signs: a signature is dropped.
			answers = append(answers, pick(m, "framework", "question_id", "zone", "zone_id", "value", "maturity", "notes", "flagged", "skipped"))
		}
		if answers, err = resolveAnswers(s.client.RawGet, int64(id), answers); err != nil {
			return "", true, err
		}
		out, err := s.toolPut(fmt.Sprintf("/api/assessments/%d/answers", id), map[string]interface{}{"answers": answers})
		return out, true, err
	case "get_assessment_score":
		id, err := needID(args, "assessment_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolGet(fmt.Sprintf("/api/assessments/%d/score", id))
		if err != nil || !boolArg(args, "delta") {
			return out, true, err
		}
		d, err := s.toolGet(fmt.Sprintf("/api/assessments/%d/delta", id))
		if err != nil {
			return out + "\n\nNo comparison: " + err.Error(), true, nil //nolint:nilerr // the score stands; the comparison is optional
		}
		return out + "\n\nDelta:\n" + d, true, nil
	case "list_assessment_gaps":
		id, err := needID(args, "assessment_id")
		if err != nil {
			return "", true, err
		}
		raw, err := s.client.RawGet(fmt.Sprintf("/api/assessments/%d/gaps", id))
		if err != nil {
			return "", true, err
		}
		var res struct {
			Gaps       []map[string]interface{} `json:"gaps"`
			Roadmap    interface{}              `json:"roadmap"`
			EffortDays float64                  `json:"effort_days"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return "", true, err
		}
		min := floatOf(args["min_risk"])
		limit := intArg(args, "limit")
		var kept []map[string]interface{}
		for _, g := range res.Gaps {
			if floatOf(g["risk"]) < min {
				continue
			}
			if limit > 0 && len(kept) >= limit {
				break
			}
			kept = append(kept, g)
		}
		b, _ := json.Marshal(map[string]interface{}{"total": len(res.Gaps), "gaps": kept, "roadmap": res.Roadmap, "effort_days": res.EffortDays})
		return prettyJSON(b), true, nil
	case "export_assessment_report":
		id, err := needID(args, "assessment_id")
		if err != nil {
			return "", true, err
		}
		format := strArg(args, "format")
		lang := strArg(args, "lang")
		switch format {
		case "json":
			out, err := s.toolGet(fmt.Sprintf("/api/assessments/%d/export.json", id) + qlQuery("lang", lang))
			return out, true, err
		case "csv":
			raw, err := s.client.RawGet(fmt.Sprintf("/api/assessments/%d/export.csv", id) + qlQuery("lang", lang, "what", strArg(args, "what")))
			return string(raw), true, err
		case "", "pdf", "xlsx":
			if format == "" {
				format = "pdf"
			}
			out, err := s.toolPost(fmt.Sprintf("/api/assessments/%d/report", id), map[string]interface{}{"kind": strArg(args, "kind"),
				"lang": lang, "formats": []string{format}})
			return out, true, err
		}
		return "", true, fmt.Errorf("format: pdf, xlsx, json or csv")
	case "create_remediation_actions":
		id, err := needID(args, "assessment_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/assessments/%d/actions", id), pick(args, "keys", "owner_id", "min_risk"))
		return out, true, err
	case "list_remediation_actions":
		out, err := s.toolGet("/api/assessments/actions" + qlQuery("assessment_id", strconv.Itoa(intArg(args, "assessment_id")),
			"status", strArg(args, "status"), "overdue", boolQ(args, "overdue")))
		return out, true, err
	}
	return "", false, nil
}

func floatOf(v interface{}) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}
