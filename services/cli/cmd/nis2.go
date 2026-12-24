package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// NIS2 incidents and the SIEM export (openedge incidents, openedge siem;
// modules nis2_incidents and siem_export of the Sicurezza OT pack,
// docs/modules/NIS2_INCIDENTS.md, docs/modules/SIEM.md). The CLI records, with the user's
// own login, that a report was submitted to the authority; it never
// submits one (the ACN platform has no public API), and the MCP server
// records no submission and takes no significance decision at all.

var (
	inStatus, inTitle, inDesc, inSeverity, inCategory, inSubcategory, inDetected, inAware, inNote, inStage, inLang, inFormat                                                 string
	inKind, inProtocol, inAt, inDecide, inRationale, inPhase, inDue, inChannel                                                                                               string
	inAnswers                                                                                                                                                                []string
	inDrill                                                                                                                                                                  bool
	inOwner                                                                                                                                                                  int
	inPersonal, inPersonalNote, inPersonalAware, inPersonalEffects, inPersonalDelay, inRecipients, inRecipientsWho, inRecipientsAdvice, inACNClass, inResolved, inLevelsFile string
	inSet                                                                                                                                                                    []string
	siemPlatform                                                                                                                                                             bool
)

var incidentsCmd = &cobra.Command{Use: "incidents", Aliases: []string{"incident"},
	Short: "NIS2 incidents: record, deadlines (24 h / 72 h / monthly progress / final; GDPR 72 h), drafts of the notifications, actions, KPIs"}

const inStages = "early_warning, notification, intermediate, progress (monthly while ongoing), final, gdpr (data protection authority), recipients (of the services)"

// incidentImpact is an incident's impact with some fields changed. The
// server replaces the whole object: sending only the new fields would lose
// the others.
func incidentImpact(get func(path string) ([]byte, error), id string, change map[string]interface{}) (map[string]interface{}, error) {
	raw, err := get("/api/incidents/" + id)
	if err != nil {
		return nil, err
	}
	var x struct {
		Impact map[string]interface{} `json:"impact"`
	}
	if err := json.Unmarshal(raw, &x); err != nil {
		return nil, err
	}
	if x.Impact == nil {
		x.Impact = map[string]interface{}{}
	}
	for k, v := range change {
		if v == nil {
			delete(x.Impact, k)
			continue
		}
		x.Impact[k] = v
	}
	return x.Impact, nil
}

// impactFlags are the impact fields given on the command line.
func impactFlags() (map[string]interface{}, error) {
	out := map[string]interface{}{}
	for k, v := range map[string]string{"personal_data": inPersonal, "personal_data_note": inPersonalNote, "recipients_notice": inRecipients,
		"recipients_who": inRecipientsWho, "recipients_advice": inRecipientsAdvice, "acn_class": inACNClass,
		"personal_data_consequences": inPersonalEffects, "personal_data_delay": inPersonalDelay} {
		if v != "" {
			out[k] = v
		}
	}
	t, err := timeFlag("personal-data-aware", inPersonalAware)
	if err != nil {
		return nil, err
	}
	if t != nil {
		out["personal_data_aware_at"] = t
	}
	return out, nil
}

// utcMinute prints an instant of the API, which comes in the organization's
// time zone, in UTC.
func utcMinute(v string) string {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return v
	}
	return t.UTC().Format("2006-01-02 15:04")
}

func timeFlag(name, v string) (interface{}, error) {
	if v == "" {
		return nil, nil
	}
	if v == "now" {
		return time.Now().UTC().Format(time.RFC3339), nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		if t, err = time.ParseInLocation("2006-01-02 15:04", v, time.Local); err != nil {
			return nil, fmt.Errorf("--%s: RFC 3339 or \"YYYY-MM-DD HH:MM\" (local time)", name)
		}
	}
	return t.UTC().Format(time.RFC3339), nil
}

var inListCmd = &cobra.Command{
	Use: "list", Short: "The organization's incidents with their next deadline (--status open|investigating,…, --drill)",
	RunE: func(cmd *cobra.Command, args []string) error {
		q := qlQuery("status", inStatus)
		if cmd.Flags().Changed("drill") {
			q = qlQuery("status", inStatus, "drill", strconv.FormatBool(inDrill))
		}
		raw, err := GetClient().RawGet("/api/incidents" + q)
		if err != nil {
			return err
		}
		printJSONOr(raw, func() {
			var list []map[string]interface{}
			_ = json.Unmarshal(raw, &list)
			fmt.Printf("%-15s %-13s %-9s %-5s %-30s %s\n", "NUMBER", "STATUS", "SEVERITY", "SIGN", "NEXT DEADLINE (UTC)", "TITLE")
			for _, x := range list {
				next := "—"
				if n, ok := x["next_deadline"].(map[string]interface{}); ok {
					next = fmt.Sprintf("%s %s", n["stage"], utcMinute(fmt.Sprint(n["due_at"])))
				}
				sig := "?"
				if b, ok := x["significant"].(bool); ok {
					sig = map[bool]string{true: "yes", false: "no"}[b]
				}
				if d, _ := x["drill"].(bool); d {
					sig += "*"
				}
				fmt.Printf("%-15v %-13v %-9v %-5s %-30s %v\n", x["number"], x["status"], x["severity"], sig, next, x["title"])
			}
		})
		return nil
	},
}

var inShowCmd = &cobra.Command{Use: "show <id>", Short: "One incident: record, assets, deadlines, reports sent", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/incidents/" + args[0]) }}

var inDeadlinesCmd = &cobra.Command{Use: "deadlines <id>", Short: "The reporting deadlines of an incident and their state", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/incidents/" + args[0])
		if err != nil {
			return err
		}
		var x struct {
			Number    string `json:"number"`
			Deadlines []struct {
				Stage       string  `json:"stage"`
				DueAt       *string `json:"due_at"`
				State       string  `json:"state"`
				SubmittedAt *string `json:"submitted_at"`
				Remaining   *int64  `json:"remaining_seconds"`
				Provisional bool    `json:"provisional"`
			} `json:"deadlines"`
		}
		if err := json.Unmarshal(raw, &x); err != nil {
			return err
		}
		printJSONOr(raw, func() {
			fmt.Printf("%s\n%-14s %-22s %-10s %-12s %s\n", x.Number, "STAGE", "DUE (UTC)", "STATE", "REMAINING", "SUBMITTED")
			for _, d := range x.Deadlines {
				due, sub, rem := "—", "—", ""
				if d.DueAt != nil {
					due = utcMinute(*d.DueAt)
					if d.Provisional {
						due += "~"
					}
				}
				if d.SubmittedAt != nil {
					sub = utcMinute(*d.SubmittedAt)
				}
				if d.Remaining != nil {
					rem = (time.Duration(*d.Remaining) * time.Second).Round(time.Minute).String()
				}
				fmt.Printf("%-14s %-22s %-10s %-12s %s\n", d.Stage, due, d.State, rem, sub)
			}
		})
		return nil
	}}

var inCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Record an incident (--title, --description, --severity, --category, --detected, --aware \"YYYY-MM-DD HH:MM\", --drill)",
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"title": inTitle, "drill": inDrill}
		for k, v := range map[string]string{"description": inDesc, "severity": inSeverity, "category": inCategory, "subcategory": inSubcategory, "note": inNote} {
			if v != "" {
				body[k] = v
			}
		}
		for k, v := range map[string]string{"detected_at": inDetected, "aware_at": inAware} {
			t, err := timeFlag(k, v)
			if err != nil {
				return err
			}
			if t != nil {
				body[k] = t
			}
		}
		impact, err := impactFlags()
		if err != nil {
			return err
		}
		if len(impact) > 0 {
			body["impact"] = impact
		}
		return postPrint("/api/incidents", body)
	},
}

var inFromAlarmCmd = &cobra.Command{Use: "from-alarm <alarm-event-id>", Short: "Open the incident of an alarm (or find the one it opened)",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return fmt.Errorf("the alarm event id is a number")
		}
		body := map[string]interface{}{"alarm_event_id": id}
		if inAware != "" {
			t, err := timeFlag("aware", inAware)
			if err != nil {
				return err
			}
			body["aware_at"] = t
		}
		return postPrint("/api/incidents/from-alarm", body)
	}}

var inUpdateCmd = &cobra.Command{Use: "update <id>",
	Short: "Change an incident (--status, --severity, --category, --description, --resolved, --personal-data, --recipients, --note)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{}
		for k, v := range map[string]string{"status": inStatus, "severity": inSeverity, "category": inCategory, "subcategory": inSubcategory,
			"description": inDesc, "title": inTitle, "note": inNote} {
			if v != "" {
				body[k] = v
			}
		}
		t, err := timeFlag("resolved", inResolved)
		if err != nil {
			return err
		}
		if t != nil {
			body["resolved_at"] = t
		}
		impact, err := impactFlags()
		if err != nil {
			return err
		}
		if len(impact) > 0 {
			if body["impact"], err = incidentImpact(GetClient().RawGet, args[0], impact); err != nil {
				return err
			}
		}
		raw, err := rawPut("/api/incidents/"+args[0], body)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	}}

var inNoteCmd = &cobra.Command{Use: "note <id> <text>", Short: "Add an entry to the timeline (--kind note|detection|analysis|containment|…, --at)",
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"text": args[1], "kind": inKind}
		if inAt != "" {
			t, err := timeFlag("at", inAt)
			if err != nil {
				return err
			}
			body["at"] = t
		}
		return postPrint("/api/incidents/"+args[0]+"/timeline", body)
	}}

var inSignificanceCmd = &cobra.Command{
	Use:   "significance <id>",
	Short: "Record the significance assessment: --answer op_disruption=yes (repeat), --decide yes|no, --rationale",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		answers := map[string]string{}
		for _, a := range inAnswers {
			k, v, ok := strings.Cut(a, "=")
			if !ok {
				return fmt.Errorf("--answer %q: criterion=yes|no|unknown", a)
			}
			answers[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		body := map[string]interface{}{"answers": answers, "rationale": inRationale}
		switch inDecide {
		case "yes":
			body["significant"] = true
		case "no":
			body["significant"] = false
		case "":
		default:
			return fmt.Errorf("--decide: yes or no")
		}
		raw, err := rawPut("/api/incidents/"+args[0]+"/significance", body)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	}}

var inDraftCmd = &cobra.Command{
	Use:   "draft <id>",
	Short: "The notification of a stage filled from the record (--stage early_warning|notification|intermediate|progress|final|gdpr|recipients, --lang, --format json|pdf, -o)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/api/incidents/" + args[0] + "/drafts/" + inStage
		if inFormat == "pdf" {
			raw, err := GetClient().RawGet(path + "/report.pdf" + qlQuery("lang", inLang))
			if err != nil {
				return err
			}
			return writeOutput(raw, "incident-"+args[0]+"-"+inStage+".pdf")
		}
		if qlOutput != "" {
			raw, err := GetClient().RawGet(path + qlQuery("lang", inLang))
			if err != nil {
				return err
			}
			return writeOutput(raw, "incident-"+args[0]+"-"+inStage+".json")
		}
		return getPrint(path + qlQuery("lang", inLang))
	}}

var inSubmittedCmd = &cobra.Command{
	Use: "submitted <id>",
	Short: "Record that you submitted a stage's report (--stage, --protocol, --at, --channel acn_portal|garante_portal|pec|email|phone|other): " +
		"the draft is frozen with its hash in the audit trail",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"stage": inStage, "protocol": inProtocol, "channel": inChannel, "language": inLang, "note": inNote}
		if inAt != "" {
			t, err := timeFlag("at", inAt)
			if err != nil {
				return err
			}
			body["submitted_at"] = t
		}
		return postPrint("/api/incidents/"+args[0]+"/reports", body)
	}}

var inActionsCmd = &cobra.Command{Use: "actions <id>", Short: "The response actions of an incident", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/incidents/" + args[0] + "/actions")
	}}

var inActionAddCmd = &cobra.Command{Use: "action-add <id> <title>",
	Short: "Add a response action (--phase containment|eradication|recovery|lessons, --owner user id, --due YYYY-MM-DD)", Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"title": args[1], "phase": inPhase}
		if inOwner > 0 {
			body["owner_id"] = inOwner
		}
		if inDue != "" {
			body["due_at"] = inDue
		}
		return postPrint("/api/incidents/"+args[0]+"/actions", body)
	}}

var inKPIsCmd = &cobra.Command{Use: "kpis", Short: "Incidents by category and severity, times to detect, to awareness, to notify, deadlines met (drills left out)",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/incidents/kpis") }}

var inSettingsCmd = &cobra.Command{Use: "settings",
	Short: "The organization's identity in the notifications, the CSIRT referent, the expected service levels, warning thresholds and channels " +
		"(change: --set csirt_name=\"Mario Rossi\", repeat; --service-levels file.json)",
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := incidentSettings(inSet, inLevelsFile)
		if err != nil {
			return err
		}
		if len(body) == 0 {
			return getPrint("/api/incidents/settings")
		}
		raw, err := rawPut("/api/incidents/settings", body)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	}}

var incidentSettingKeys = []string{"legal_name", "entity_type", "sector", "subsector", "acn_code", "vat_number", "contact_name", "contact_email",
	"contact_phone", "csirt_name", "csirt_email", "csirt_phone", "csirt_substitutes", "dpo_contact", "language"}

func incidentSettings(set []string, levelsFile string) (map[string]interface{}, error) {
	body := map[string]interface{}{}
	for _, kv := range set {
		k, v, ok := strings.Cut(kv, "=")
		k = strings.TrimSpace(k)
		if !ok || !slices.Contains(incidentSettingKeys, k) {
			return nil, fmt.Errorf("--set %q: key=value, with key one of %s", kv, strings.Join(incidentSettingKeys, ", "))
		}
		body[k] = strings.TrimSpace(v)
	}
	if levelsFile != "" {
		raw, err := os.ReadFile(levelsFile) //nolint:gosec // the file the user named
		if err != nil {
			return nil, err
		}
		var levels []map[string]interface{}
		if err := json.Unmarshal(raw, &levels); err != nil {
			return nil, fmt.Errorf("--service-levels: a JSON list of {kind: service|access, name, measure, threshold}: %w", err)
		}
		body["service_levels"] = levels
	}
	return body, nil
}

var inTeamCmd = &cobra.Command{Use: "team", Short: "The incident team: security officers and contacts",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/incidents/team") }}

// ---- SIEM ---------------------------------------------------------------------

var siemCmd = &cobra.Command{Use: "siem", Short: "SIEM export: destinations, their health, a test event"}

func siemScope(path string) string {
	if siemPlatform {
		if strings.Contains(path, "?") {
			return path + "&scope=platform"
		}
		return path + "?scope=platform"
	}
	return path
}

var siemListCmd = &cobra.Command{Use: "destinations", Short: "Destinations with state, queue, last error (--platform: the platform-wide ones)",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet(siemScope("/api/siem/destinations"))
		if err != nil {
			return err
		}
		printJSONOr(raw, func() {
			var list []map[string]interface{}
			_ = json.Unmarshal(raw, &list)
			fmt.Printf("%-4s %-20s %-11s %-12s %-9s %-7s %-8s %s\n", "ID", "NAME", "TRANSPORT", "FORMAT", "STATE", "QUEUED", "SENT", "LAST ERROR")
			for _, d := range list {
				s, _ := d["status"].(map[string]interface{})
				fmt.Printf("%-4v %-20v %-11v %-12v %-9v %-7v %-8v %v\n", d["id"], d["name"], d["transport"], d["format"], s["state"], s["queued"],
					s["sent_total"], s["last_error"])
			}
		})
		return nil
	}}

var siemAddCmd = &cobra.Command{Use: "add <json>",
	Short: `Add a destination: '{"name":"QRadar","transport":"syslog_tls","host":"siem.example","port":6514,"format":"leef","categories":["auth","command"]}'`,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var body map[string]interface{}
		if err := json.Unmarshal([]byte(args[0]), &body); err != nil {
			return fmt.Errorf("the destination is a JSON object: %v", err)
		}
		return postPrint(siemScope("/api/siem/destinations"), body)
	}}

var siemTestCmd = &cobra.Command{Use: "test <id>", Short: "Send a test event now", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint(siemScope("/api/siem/destinations/"+args[0]+"/test"), map[string]interface{}{})
	}}

var siemRetryCmd = &cobra.Command{Use: "retry <id>", Short: "Send the queue now, without waiting for the backoff", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint(siemScope("/api/siem/destinations/"+args[0]+"/retry"), map[string]interface{}{})
	}}

var siemDeleteCmd = &cobra.Command{Use: "delete <id>", Short: "Remove a destination and its queue", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if _, err := GetClient().RawDelete(siemScope("/api/siem/destinations/" + args[0])); err != nil {
			return err
		}
		fmt.Println("removed")
		return nil
	}}

func init() {
	inListCmd.Flags().StringVar(&inStatus, "status", "", "open (still handled) or statuses, comma-separated")
	inListCmd.Flags().BoolVar(&inDrill, "drill", false, "only drills (--drill) or only real incidents (--drill=false)")
	for _, c := range []*cobra.Command{inCreateCmd, inUpdateCmd} {
		c.Flags().StringVar(&inTitle, "title", "", "title")
		c.Flags().StringVar(&inDesc, "description", "", "description")
		c.Flags().StringVar(&inSeverity, "severity", "", "low, medium, high, critical")
		c.Flags().StringVar(&inCategory, "category", "", "taxonomy category (ENISA RSIT by default: intrusions, malicious-code, availability, …)")
		c.Flags().StringVar(&inSubcategory, "subcategory", "", "type within the category")
		c.Flags().StringVar(&inNote, "note", "", "a note for the timeline")
		c.Flags().StringVar(&inPersonal, "personal-data", "", "personal data breached: yes (notify the data protection authority within 72 h), no_risk (with --personal-data-note), no, unknown")
		c.Flags().StringVar(&inPersonalNote, "personal-data-note", "", "whose data, which, how many; or why there is no risk to people")
		c.Flags().StringVar(&inPersonalAware, "personal-data-aware", "", "when the breach of personal data became known, if later than the incident")
		c.Flags().StringVar(&inRecipients, "recipients", "", "are the recipients of the services to be told: yes, no, unknown")
		c.Flags().StringVar(&inPersonalEffects, "personal-data-consequences", "", "what can happen to the people concerned")
		c.Flags().StringVar(&inPersonalDelay, "personal-data-delay", "", "why the authority was told after 72 hours")
		c.Flags().StringVar(&inRecipientsWho, "recipients-who", "", "which recipients")
		c.Flags().StringVar(&inRecipientsAdvice, "recipients-advice", "", "what the recipients can do to protect themselves")
		c.Flags().StringVar(&inACNClass, "acn-class", "", "the class in ACN's taxonomy (TC-ACN), as the portal asks for it")
	}
	inUpdateCmd.Flags().StringVar(&inResolved, "resolved", "", "when handling ended: the final report is due one month after")
	inSettingsCmd.Flags().StringArrayVar(&inSet, "set", nil, "key=value (repeat): "+strings.Join(incidentSettingKeys, ", "))
	inSettingsCmd.Flags().StringVar(&inLevelsFile, "service-levels", "", "JSON file: [{\"kind\":\"service|access\",\"name\",\"measure\",\"threshold\"}]")
	inCreateCmd.Flags().StringVar(&inDetected, "detected", "", "when it was detected (RFC 3339, \"YYYY-MM-DD HH:MM\" or now)")
	inCreateCmd.Flags().StringVar(&inAware, "aware", "", "when the organization became aware of it: the deadlines count from here")
	inCreateCmd.Flags().BoolVar(&inDrill, "drill", false, "a drill: timers run, nothing counts in the KPIs")
	inFromAlarmCmd.Flags().StringVar(&inAware, "aware", "", "when the organization became aware (default now)")
	inUpdateCmd.Flags().StringVar(&inStatus, "status", "", "open, investigating, contained, recovered, closed, dismissed")
	inNoteCmd.Flags().StringVar(&inKind, "kind", "note", "note, detection, analysis, containment, eradication, recovery, communication, decision")
	inNoteCmd.Flags().StringVar(&inAt, "at", "", "when (default now)")
	inSignificanceCmd.Flags().StringArrayVar(&inAnswers, "answer", nil, "criterion=yes|no|unknown (repeat; see GET /api/incidents/meta)")
	inSignificanceCmd.Flags().StringVar(&inDecide, "decide", "", "yes or no: the decision (otherwise only the answers)")
	inSignificanceCmd.Flags().StringVar(&inRationale, "rationale", "", "why")
	for _, c := range []*cobra.Command{inDraftCmd, inSubmittedCmd} {
		c.Flags().StringVar(&inStage, "stage", "early_warning", inStages)
		c.Flags().StringVar(&inLang, "lang", "", "it or en (default: the organization's)")
	}
	inDraftCmd.Flags().StringVar(&inFormat, "format", "json", "json or pdf")
	inDraftCmd.Flags().StringVarP(&qlOutput, "output", "o", "", "file (- for stdout)")
	inSubmittedCmd.Flags().StringVar(&inProtocol, "protocol", "", "the protocol number the portal gave")
	inSubmittedCmd.Flags().StringVar(&inAt, "at", "", "when it was submitted (default now)")
	inSubmittedCmd.Flags().StringVar(&inChannel, "channel", "", "acn_portal, garante_portal, pec, email, phone, other (default: the stage's)")
	inSubmittedCmd.Flags().StringVar(&inNote, "note", "", "note")
	inActionAddCmd.Flags().StringVar(&inPhase, "phase", "containment", "containment, eradication, recovery, lessons")
	inActionAddCmd.Flags().IntVar(&inOwner, "owner", 0, "owner (user id)")
	inActionAddCmd.Flags().StringVar(&inDue, "due", "", "due date YYYY-MM-DD")
	incidentsCmd.AddCommand(inListCmd, inShowCmd, inDeadlinesCmd, inCreateCmd, inFromAlarmCmd, inUpdateCmd, inNoteCmd, inSignificanceCmd,
		inDraftCmd, inSubmittedCmd, inActionsCmd, inActionAddCmd, inKPIsCmd, inSettingsCmd, inTeamCmd)
	for _, c := range []*cobra.Command{siemListCmd, siemAddCmd, siemTestCmd, siemRetryCmd, siemDeleteCmd} {
		c.Flags().BoolVar(&siemPlatform, "platform", false, "the platform-wide destinations (global administrator)")
	}
	siemCmd.AddCommand(siemListCmd, siemAddCmd, siemTestCmd, siemRetryCmd, siemDeleteCmd)
	var quiet func(c *cobra.Command)
	quiet = func(c *cobra.Command) {
		c.SilenceUsage, c.SilenceErrors = true, true
		for _, s := range c.Commands() {
			quiet(s)
		}
	}
	quiet(incidentsCmd)
	quiet(siemCmd)
	rootCmd.AddCommand(incidentsCmd, siemCmd)
}

// ---- MCP ----------------------------------------------------------------------

// incidentFields are what an agent may set on an incident. Nothing here
// decides significance, records a submission or signs.
var incidentFields = []string{"title", "description", "status", "severity", "category", "subcategory", "root_cause", "drill", "occurred_at",
	"detected_at", "aware_at", "resolved_at", "reporter_contact", "affected", "impact", "iocs", "lessons", "assets", "note", "source", "source_ref"}

func nis2Tools() []mcpTool {
	return []mcpTool{
		{Name: "list_incidents", Description: "NIS2 incidents of the organization (module nis2_incidents): number, title, status, severity, category, " +
			"significant, drill, next reporting deadline (early warning 24 h, notification 72 h from awareness, final report one month after the " +
			"notification, a progress report every month while it is ongoing; NIS2 Art. 23(4), It. D.Lgs. 138/2024 Art. 25). With incident_id: one " +
			"incident with every deadline and its state (pending, overdue, met, late, to_send = without undue delay, condition = only if), also " +
			"the notification to the data protection authority (gdpr, 72 h) and the notice to the recipients of the services (recipients), the " +
			"reports recorded as sent, the timeline.",
			InputSchema: jsonSchema(map[string]interface{}{"incident_id": propInt("One incident"), "status": propStr("open (still handled) or statuses, comma-separated"),
				"timeline": propBool("With incident_id: also the timeline")})},
		{Name: "create_incident", Description: "Record an incident (any member of the organization reports; managers set the rest). With alarm_event_id: " +
			"the incident of an alarm of the ISA-18.2 console, carrying its context (tag, machine, site, severity, time); an alarm opens one incident. " +
			"Fields: title, description, severity, category/subcategory (ENISA RSIT taxonomy by default, see the meta of list_incidents), " +
			"detected_at, aware_at (RFC 3339: the reporting clock starts at awareness), drill, impact, iocs, assets ([{kind, label}]).",
			InputSchema: jsonSchema(map[string]interface{}{"alarm_event_id": propInt("Open it from this alarm event"), "title": propStr("Title"),
				"description": propStr("What happened"), "severity": propStr("low, medium, high, critical"), "category": propStr("Taxonomy category"),
				"subcategory": propStr("Type"), "detected_at": propStr("RFC 3339"), "aware_at": propStr("RFC 3339"), "drill": propBool("A drill"),
				"impact": propAny("{services_disrupted, users_affected, duration_minutes, geographic_spread, financial_eur, cross_border, safety, malicious, acn_class, " +
					"personal_data yes|no_risk|no|unknown, personal_data_note, personal_data_consequences, personal_data_aware_at, personal_data_delay (reasons, over 72 h), recipients_notice yes|no|unknown, recipients_who, recipients_advice}"),
				"iocs": propAny("[{type ip|domain|url|hash|file|email|account|process|other, value, note}]"), "assets": propAny("[{kind, label, site_id}]")})},
		{Name: "update_incident", Description: "Change an incident (managers: the organization's administrators and its security officers): status " +
			"(open, investigating, contained, recovered, closed, dismissed with a note), severity, category, root_cause, description, impact, iocs, " +
			"lessons, assets, times (resolved_at ends the monthly progress reports), with a note for the timeline. impact changes only the fields given " +
			"(null removes one): personal_data yes starts the 72 h towards the data protection authority, recipients_notice yes asks for the notice " +
			"to the recipients of the services. It never records a submission nor decides significance: a person does.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"incident_id": propInt("The incident"), "fields": propAny("The fields to change")},
				[]string{"incident_id", "fields"})},
		{Name: "add_incident_timeline_entry", Description: "Add an entry to an incident's timeline: kind (note, detection, analysis, containment, " +
			"eradication, recovery, communication, decision), text, at (RFC 3339, default now).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"incident_id": propInt("The incident"), "kind": propStr("Kind"), "text": propStr("Text"),
				"at": propStr("RFC 3339")}, []string{"incident_id", "text"})},
		{Name: "assess_incident_significance", Description: "The significance helper: answers yes|no|unknown to the criteria (NIS2 Art. 23(3); the " +
			"ACN baseline significant incidents IS-1..IS-4 of determinazione 379907/2025; Implementing Regulation 2024/2690 as guidance) and the " +
			"suggestion they give. Records the answers; the decision (significant or not) is left to a person in OpenEdge. Without answers: the " +
			"criteria, and the service levels and access thresholds the organization set to judge IS-3 and IS-4.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"incident_id": propInt("The incident"), "answers": propAny("{criterion: yes|no|unknown}"),
				"rationale": propStr("Why")}, []string{"incident_id"})},
		{Name: "get_incident_draft", Description: "The notification of a stage (early_warning, notification, intermediate, progress, final, gdpr = data " +
			"protection authority, recipients = notice to the recipients of the services) filled " +
			"from the record, in it or en: the entity's identity, the fields the stage requires and which are missing, the deadline. format json " +
			"(default) or pdf (kept in the report archive, answered with a signed link). OpenEdge does not submit it: a person submits it on the ACN " +
			"portal (or on the data protection authority's, or tells the recipients) and records it in OpenEdge.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"incident_id": propInt("The incident"), "stage": propStr("Stage"), "lang": propStr("it or en"),
				"format": propStr("json or pdf")}, []string{"incident_id", "stage"})},
		{Name: "save_incident_action", Description: "Add or change a response action of an incident (containment, eradication, recovery, lessons): " +
			"title, owner_id, due_at (YYYY-MM-DD), status (open, in_progress, done, cancelled). With action_id: change it (the owner of an " +
			"action may move only its status and notes).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"incident_id": propInt("The incident"), "action_id": propInt("An action to change"),
				"phase": propStr("containment, eradication, recovery, lessons"), "title": propStr("Title"), "owner_id": propInt("Owner"),
				"due_at": propStr("YYYY-MM-DD"), "status": propStr("Status"), "notes": propStr("Notes")}, []string{"incident_id"})},
		{Name: "get_incident_kpis", Description: "Incident figures over a period (default the last year; drills left out): by category, severity, " +
			"status and root cause, time to detect, to awareness and to each notification (minutes), deadlines met per stage.",
			InputSchema: jsonSchema(map[string]interface{}{"from": propStr("YYYY-MM-DD or RFC 3339"), "to": propStr("YYYY-MM-DD or RFC 3339")})},
		{Name: "list_siem_destinations", Description: "SIEM export destinations (module siem_export; administrators): transport (syslog UDP/TCP/TLS, " +
			"HTTPS), format (RFC 5424, CEF, LEEF, JSON lines, Splunk HEC, Elastic bulk), filters, and health: state (ok, retrying, failing, " +
			"overflow, idle, disabled), queued events, oldest queued, sent, dropped, rejected, last error. platform: the global administrator's.",
			InputSchema: jsonSchema(map[string]interface{}{"platform": propBool("The platform-wide destinations")})},
		{Name: "test_siem_destination", Description: "Send a test event to a SIEM destination now (outside the queue) and say whether it arrived " +
			"and how long it took.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"destination_id": propInt("The destination"), "platform": propBool("A platform-wide one")},
				[]string{"destination_id"})},
	}
}

//nolint:gocyclo // one case per tool
func (s *mcpServer) nis2Tool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_incidents":
		if id := intArg(args, "incident_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/incidents/%d", id))
			if err != nil || !boolArg(args, "timeline") {
				return out, true, err
			}
			tl, err := s.toolGet(fmt.Sprintf("/api/incidents/%d/timeline", id))
			if err != nil {
				return out, true, nil //nolint:nilerr // the incident stands
			}
			return out + "\n\nTimeline:\n" + tl, true, nil
		}
		out, err := s.toolGet("/api/incidents" + qlQuery("status", strArg(args, "status")))
		return out, true, err
	case "create_incident":
		body := pick(args, incidentFields...)
		if id := intArg(args, "alarm_event_id"); id > 0 {
			body["alarm_event_id"] = id
			out, err := s.toolPost("/api/incidents/from-alarm", body)
			return out, true, err
		}
		out, err := s.toolPost("/api/incidents", body)
		return out, true, err
	case "update_incident":
		id, err := needID(args, "incident_id")
		if err != nil {
			return "", true, err
		}
		f, _ := args["fields"].(map[string]interface{})
		if len(f) == 0 {
			return "", true, fmt.Errorf("fields: an object of the fields to change")
		}
		body := pick(f, incidentFields...)
		if change, ok := body["impact"].(map[string]interface{}); ok {
			if body["impact"], err = incidentImpact(s.client.RawGet, strconv.Itoa(id), change); err != nil {
				return "", true, err
			}
		}
		out, err := s.toolPut(fmt.Sprintf("/api/incidents/%d", id), body)
		return out, true, err
	case "add_incident_timeline_entry":
		id, err := needID(args, "incident_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/incidents/%d/timeline", id), pick(args, "kind", "text", "at"))
		return out, true, err
	case "assess_incident_significance":
		id, err := needID(args, "incident_id")
		if err != nil {
			return "", true, err
		}
		if _, ok := args["answers"].(map[string]interface{}); !ok {
			out, merr := s.toolGet("/api/incidents/meta")
			if merr != nil {
				return "", true, merr
			}
			var m map[string]interface{}
			_ = json.Unmarshal([]byte(out), &m)
			b, _ := json.Marshal(map[string]interface{}{"criteria": m["criteria"], "entity_type": m["entity_type"], "service_levels": m["service_levels"]})
			return prettyJSON(b), true, nil
		}
		// The decision is a person's: only answers and rationale go.
		out, err := s.toolPut(fmt.Sprintf("/api/incidents/%d/significance", id), pick(args, "answers", "rationale"))
		return out, true, err
	case "get_incident_draft":
		id, err := needID(args, "incident_id")
		if err != nil {
			return "", true, err
		}
		stage := strArg(args, "stage")
		if strArg(args, "format") == "pdf" {
			out, perr := s.toolPost(fmt.Sprintf("/api/incidents/%d/drafts/%s/archive", id, stage), map[string]interface{}{"lang": strArg(args, "lang")})
			return out, true, perr
		}
		out, err := s.toolGet(fmt.Sprintf("/api/incidents/%d/drafts/%s", id, stage) + qlQuery("lang", strArg(args, "lang")))
		return out, true, err
	case "save_incident_action":
		id, err := needID(args, "incident_id")
		if err != nil {
			return "", true, err
		}
		body := pick(args, "phase", "title", "owner_id", "due_at", "status", "notes", "description")
		if aid := intArg(args, "action_id"); aid > 0 {
			out, uerr := s.toolPut(fmt.Sprintf("/api/incidents/%d/actions/%d", id, aid), body)
			return out, true, uerr
		}
		out, err := s.toolPost(fmt.Sprintf("/api/incidents/%d/actions", id), body)
		return out, true, err
	case "get_incident_kpis":
		out, err := s.toolGet("/api/incidents/kpis" + qlQuery("from", strArg(args, "from"), "to", strArg(args, "to")))
		return out, true, err
	case "list_siem_destinations":
		p := "/api/siem/destinations"
		if boolArg(args, "platform") {
			p += "?scope=platform"
		}
		out, err := s.toolGet(p)
		return out, true, err
	case "test_siem_destination":
		id, err := needID(args, "destination_id")
		if err != nil {
			return "", true, err
		}
		p := fmt.Sprintf("/api/siem/destinations/%d/test", id)
		if boolArg(args, "platform") {
			p += "?scope=platform"
		}
		out, err := s.toolPost(p, map[string]interface{}{})
		return out, true, err
	}
	return "", false, nil
}
