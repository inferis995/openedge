package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Non-conformities and CAPA (openedge nc, openedge capa; module quality_nc,
// docs/modules/QUALITY_NC.md) and operator labor time (openedge labor; module
// labor, docs/modules/LABOR.md). A command of a module the organization switched
// off fails with "module … is switched off".

var (
	qlStatus, qlSource, qlSeverity, qlTitle, qlDesc, qlLot, qlDefects, qlNote, qlLines, qlRoot, qlResult, qlActivity, qlBadge string
	qlGroup, qlMetric, qlKind, qlReason, qlCustomer, qlSupplier                                                               string
	qlMachine, qlOwner, qlOperator                                                                                            int
	qlOrder, qlOperation, qlWorkOrder, qlEntry                                                                                int64
	qlQty, qlUnitCost                                                                                                         float64
	qlMine, qlOverdue                                                                                                         bool
)

func qlQuery(kv ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" && kv[i+1] != "0" && kv[i+1] != "false" {
			q.Set(kv[i], kv[i+1])
		}
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

// parseDefects reads "BAV=12,DIM=8".
func parseDefects(s string) ([]map[string]interface{}, error) {
	var out []map[string]interface{}
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		code, qty := p, 0.0
		if i := strings.IndexByte(p, '='); i > 0 {
			code = p[:i]
			v, err := strconv.ParseFloat(p[i+1:], 64)
			if err != nil {
				return nil, fmt.Errorf("defects: %q is CODE=quantity", p)
			}
			qty = v
		}
		out = append(out, map[string]interface{}{"code": code, "qty": qty})
	}
	return out, nil
}

// parseLines reads "scrap=15,rework=5".
func parseLines(s string) ([]map[string]interface{}, error) {
	var out []map[string]interface{}
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		i := strings.IndexByte(p, '=')
		if i <= 0 {
			return nil, fmt.Errorf("lines: %q is decision=quantity (use_as_is, rework, repair, scrap, return_to_supplier)", p)
		}
		v, err := strconv.ParseFloat(p[i+1:], 64)
		if err != nil {
			return nil, fmt.Errorf("lines: %q is decision=quantity", p)
		}
		out = append(out, map[string]interface{}{"decision": p[:i], "qty": v})
	}
	return out, nil
}

// ---- nc ---------------------------------------------------------------------

var ncCmd = &cobra.Command{Use: "nc", Short: "Non-conformities: list, open, dispose, close; defect codes, KPIs and Pareto"}

var ncListCmd = &cobra.Command{
	Use: "list", Short: "NCs, newest first (--status open,investigating --source spc --mine --overdue)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/nc" + qlQuery("status", qlStatus, "source", qlSource, "severity", qlSeverity, "asset_id", strconv.Itoa(qlMachine),
			"mine", strconv.FormatBool(qlMine), "overdue", strconv.FormatBool(qlOverdue)))
	},
}

var ncShowCmd = &cobra.Command{
	Use: "show <id>", Short: "One NC with its defects, disposition, attachments, history and CAPA", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/nc/" + args[0]) },
}

var ncCreateCmd = &cobra.Command{
	Use: "create", Short: "Open an NC (--title, --source operator|customer|supplier|audit|internal, --lot, --qty, --defects BAV=12,DIM=8)",
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"title": qlTitle, "description": qlDesc, "source": qlNewSource}
		if qlSeverity != "" {
			body["severity"] = qlSeverity
		}
		if qlLot != "" {
			body["lot_code"] = qlLot
		}
		if qlMachine > 0 {
			body["asset_id"] = qlMachine
		}
		if qlOrder > 0 {
			body["order_id"] = qlOrder
		}
		if qlQty > 0 {
			body["qty_affected"] = qlQty
		}
		if qlUnitCost > 0 {
			body["unit_cost"] = qlUnitCost
		}
		if qlSupplier != "" {
			body["supplier"] = qlSupplier
		}
		if qlCustomer != "" {
			body["customer"] = qlCustomer
		}
		if qlDefects != "" {
			d, err := parseDefects(qlDefects)
			if err != nil {
				return err
			}
			body["defects"] = d
		}
		return postPrint("/api/nc", body)
	},
}

var ncDisposeCmd = &cobra.Command{
	Use: "dispose <id>", Short: "Propose a disposition (--lines scrap=15,rework=5): it waits for approval", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		lines, err := parseLines(qlLines)
		if err != nil {
			return err
		}
		raw, err := rawPut("/api/nc/"+args[0]+"/disposition", map[string]interface{}{"lines": lines, "note": qlNote})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

func ncActionCmd(action, short string) *cobra.Command {
	return &cobra.Command{
		Use: action + " <id>", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]interface{}{"action": action, "note": qlNote}
			if qlOwner > 0 {
				body["owner_id"] = qlOwner
			}
			return postPrint("/api/nc/"+args[0]+"/actions", body)
		},
	}
}

var ncDefectsCmd = &cobra.Command{
	Use: "defects", Short: "The defect catalog (code, name, 6M category, severity)",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/nc/defects") },
}

var ncKPIsCmd = &cobra.Command{
	Use: "kpis", Short: "NCs opened, closed, open and overdue, cost of poor quality, CAPA on time (default the last 90 days)",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/nc/kpis" + bldPeriod()) },
}

var ncParetoCmd = &cobra.Command{
	Use: "pareto", Short: "Pareto of the NCs (--by defect|machine|article|supplier|source|category, --metric count|qty|cost)",
	RunE: func(cmd *cobra.Command, args []string) error {
		p := bldPeriod()
		sep := "?"
		if p != "" {
			sep = "&"
		}
		return getPrint("/api/nc/pareto" + p + sep + "group_by=" + url.QueryEscape(qlGroup) + "&metric=" + url.QueryEscape(qlMetric))
	},
}

// ---- capa -------------------------------------------------------------------

var capaCmd = &cobra.Command{Use: "capa", Short: "CAPA: corrective and preventive actions after 8D, the 8D report"}

var capaListCmd = &cobra.Command{
	Use: "list", Short: "CAPA, newest first (--status, --mine, --overdue)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/capa" + qlQuery("status", qlStatus, "mine", strconv.FormatBool(qlMine), "overdue", strconv.FormatBool(qlOverdue)))
	},
}

var capaShowCmd = &cobra.Command{
	Use: "show <id>", Short: "One CAPA with its NCs, 5 Whys, Ishikawa, actions and effectiveness", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/capa/" + args[0]) },
}

var capaCreateCmd = &cobra.Command{
	Use: "create <nc-id>...", Short: "Open a CAPA from one or more NCs (--title, --owner, --kind corrective|preventive)",
	RunE: func(cmd *cobra.Command, args []string) error {
		ids := []int64{}
		for _, a := range args {
			v, err := strconv.ParseInt(a, 10, 64)
			if err != nil {
				return fmt.Errorf("%q is not an NC id", a)
			}
			ids = append(ids, v)
		}
		body := map[string]interface{}{"title": qlTitle, "nc_ids": ids}
		if qlKind != "" {
			body["kind"] = qlKind
		}
		if qlOwner > 0 {
			body["owner_id"] = qlOwner
		}
		return postPrint("/api/capa", body)
	},
}

var capaRootCmd = &cobra.Command{
	Use: "root-cause <id>", Short: "Write the root cause (D4, --text)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := rawPut("/api/capa/"+args[0], map[string]interface{}{"root_cause": qlRoot})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var capaActionAddCmd = &cobra.Command{
	Use: "action <id> <description>", Short: "Add an action (--kind containment|corrective|preventive, --owner)", Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"kind": qlActionKind, "description": args[1]}
		if qlActionKind == "" {
			body["kind"] = "corrective"
		}
		if qlOwner > 0 {
			body["owner_id"] = qlOwner
		}
		return postPrint("/api/capa/"+args[0]+"/actions", body)
	},
}

var capaDoneCmd = &cobra.Command{
	Use: "done <id> <action-id>", Short: "Mark an action done with its evidence (--note)", Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := rawPut("/api/capa/"+args[0]+"/actions/"+args[1], map[string]interface{}{"status": "done", "evidence": qlNote})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

func capaTransitionCmd(action, short string) *cobra.Command {
	return &cobra.Command{
		Use: action + " <id>", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return postPrint("/api/capa/"+args[0]+"/transition", map[string]interface{}{"action": action, "result": qlResult, "notes": qlNote})
		},
	}
}

var capa8DCmd = &cobra.Command{
	Use: "8d <id>", Short: "Download the 8D report (PDF) to -o file", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/capa/" + args[0] + "/8d.pdf")
		if err != nil {
			return err
		}
		return writeOutput(raw, "capa-"+args[0]+"-8d.pdf")
	},
}

// ---- labor ------------------------------------------------------------------

var laborCmd = &cobra.Command{Use: "labor", Short: "Operator labor time: clock in and out, entries, summary, efficiency, CSV"}

func laborClockCmd(action, short string) *cobra.Command {
	return &cobra.Command{
		Use: action, Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]interface{}{"action": action, "source": "cli"}
			if qlActivity != "" {
				body["activity"] = qlActivity
			}
			if qlBadge != "" {
				body["badge"] = qlBadge
			}
			if qlOperator > 0 {
				body["operator_id"] = qlOperator
			}
			if qlOrder > 0 {
				body["order_id"] = qlOrder
			}
			if qlOperation > 0 {
				body["operation_id"] = qlOperation
			}
			if qlWorkOrder > 0 {
				body["work_order_id"] = qlWorkOrder
			}
			if qlMachine > 0 {
				body["asset_id"] = qlMachine
			}
			if qlEntry > 0 {
				body["entry_id"] = qlEntry
			}
			return postPrint("/api/labor/clock", body)
		},
	}
}

var laborEntriesCmd = &cobra.Command{
	Use: "entries", Short: "The entries you may see (yours, your areas', everything), default the last 7 days",
	RunE: func(cmd *cobra.Command, args []string) error {
		p := bldPeriod()
		extra := qlQuery("operator_id", strconv.Itoa(qlOperator), "order_id", itoa64(qlOrder), "mine", strconv.FormatBool(qlMine))
		if p != "" && extra != "" {
			extra = "&" + extra[1:]
		}
		return getPrint("/api/labor/entries" + p + extra)
	},
}

var laborCorrectCmd = &cobra.Command{
	Use: "correct <entry-id>", Short: "Correct an entry (supervisor): --start/--end RFC 3339, --activity, --reason (required)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"reason": qlReason}
		if bldFrom != "" {
			body["start_at"] = bldFrom
		}
		if bldTo != "" {
			body["end_at"] = bldTo
		}
		if qlActivity != "" {
			body["activity"] = qlActivity
		}
		raw, err := rawPut("/api/labor/entries/"+args[0], body)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var laborSummaryCmd = &cobra.Command{
	Use: "summary", Short: "Hours by operator, activity, order, machine, area or day (--by), default the last 7 days",
	RunE: func(cmd *cobra.Command, args []string) error {
		p := bldPeriod()
		sep := "?"
		if p != "" {
			sep = "&"
		}
		return getPrint("/api/labor/summary" + p + sep + "group_by=" + url.QueryEscape(qlLaborGroup))
	},
}

var laborEfficiencyCmd = &cobra.Command{
	Use: "efficiency", Short: "Standard against actual labor per operation (--order), or of the period's orders",
	RunE: func(cmd *cobra.Command, args []string) error {
		if qlOrder > 0 {
			return getPrint("/api/labor/efficiency?order_id=" + itoa64(qlOrder))
		}
		return getPrint("/api/labor/efficiency" + bldPeriod())
	},
}

var laborActivitiesCmd = &cobra.Command{
	Use: "activities", Short: "The activities operators clock on (direct, setup, indirect)",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/labor/activities") },
}

var laborExportCmd = &cobra.Command{
	Use: "export", Short: "The entries as CSV (-o file), costs for administrators",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/labor/entries.csv" + bldPeriod())
		if err != nil {
			return err
		}
		return writeOutput(raw, "labor.csv")
	},
}

var qlOutput string

// A flag's default is written to its variable when the flag is defined:
// flags with a default have variables of their own.
var qlNewSource, qlActionKind, qlLaborGroup string

// rawPut PUTs a JSON body and answers the raw bytes.
func rawPut(path string, body interface{}) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return GetClient().Do("PUT", path, b, "application/json")
}

func writeFile(name string, raw []byte) error { return os.WriteFile(name, raw, 0o600) }

// writeOutput writes a download to -o, or to stdout for "-".
func writeOutput(raw []byte, def string) error {
	if qlOutput == "-" {
		_, err := fmt.Print(string(raw))
		return err
	}
	name := qlOutput
	if name == "" {
		name = def
	}
	if err := writeFile(name, raw); err != nil {
		return err
	}
	fmt.Printf("%s (%d bytes)\n", name, len(raw))
	return nil
}

func init() {
	period := func(c *cobra.Command) {
		c.Flags().StringVar(&bldFrom, "from", "", "start, RFC 3339 or YYYY-MM-DD")
		c.Flags().StringVar(&bldTo, "to", "", "end, RFC 3339 or YYYY-MM-DD")
	}
	ncListCmd.Flags().StringVar(&qlStatus, "status", "", "states, comma-separated")
	ncListCmd.Flags().StringVar(&qlSource, "source", "", "spc, sample_failed, lot_quarantine, operator, customer, supplier, audit, internal")
	ncListCmd.Flags().StringVar(&qlSeverity, "severity", "", "minor, major or critical")
	ncListCmd.Flags().IntVar(&qlMachine, "machine", 0, "only this machine")
	ncListCmd.Flags().BoolVar(&qlMine, "mine", false, "only those I own")
	ncListCmd.Flags().BoolVar(&qlOverdue, "overdue", false, "only those overdue")
	f := ncCreateCmd.Flags()
	f.StringVar(&qlTitle, "title", "", "what is wrong")
	f.StringVar(&qlDesc, "description", "", "the details")
	f.StringVar(&qlNewSource, "source", "operator", "operator, customer, supplier, audit or internal")
	f.StringVar(&qlSeverity, "severity", "", "minor, major or critical")
	f.StringVar(&qlLot, "lot", "", "the lot's code (it goes to quarantine)")
	f.IntVar(&qlMachine, "machine", 0, "the machine")
	f.Int64Var(&qlOrder, "order", 0, "the production order")
	f.Float64Var(&qlQty, "qty", 0, "the quantity affected")
	f.Float64Var(&qlUnitCost, "unit-cost", 0, "cost of one piece (scrap and returns)")
	f.StringVar(&qlSupplier, "supplier", "", "the supplier")
	f.StringVar(&qlCustomer, "customer", "", "the customer")
	f.StringVar(&qlDefects, "defects", "", "CODE=quantity,… of the defect catalog")
	ncDisposeCmd.Flags().StringVar(&qlLines, "lines", "", "decision=quantity,… (use_as_is, rework, repair, scrap, return_to_supplier)")
	ncDisposeCmd.Flags().StringVar(&qlNote, "note", "", "note")
	period(ncKPIsCmd)
	period(ncParetoCmd)
	ncParetoCmd.Flags().StringVar(&qlGroup, "by", "defect", "defect, machine, article, supplier, source or category")
	ncParetoCmd.Flags().StringVar(&qlMetric, "metric", "count", "count, qty or cost")
	ncCmd.AddCommand(ncListCmd, ncShowCmd, ncCreateCmd, ncDisposeCmd, ncDefectsCmd, ncKPIsCmd, ncParetoCmd)
	for _, a := range []struct{ action, short string }{{"assign", "Give it an owner (--owner user id)"}, {"investigate", "Start the investigation"},
		{"approve", "Approve the disposition (it moves the lot; signed in the web UI when the Compliance pack wants it)"},
		{"reject", "Send the disposition back (--note)"}, {"close", "Close it (the lot held for rework is released)"},
		{"cancel", "Cancel it (--note: why)"}} {
		c := ncActionCmd(a.action, a.short)
		c.Flags().StringVar(&qlNote, "note", "", "note")
		c.Flags().IntVar(&qlOwner, "owner", 0, "user id")
		ncCmd.AddCommand(c)
	}

	capaListCmd.Flags().StringVar(&qlStatus, "status", "", "states, comma-separated")
	capaListCmd.Flags().BoolVar(&qlMine, "mine", false, "mine or with an action of mine")
	capaListCmd.Flags().BoolVar(&qlOverdue, "overdue", false, "only those overdue")
	capaCreateCmd.Flags().StringVar(&qlTitle, "title", "", "title")
	capaCreateCmd.Flags().StringVar(&qlKind, "kind", "", "corrective or preventive")
	capaCreateCmd.Flags().IntVar(&qlOwner, "owner", 0, "owner (user id)")
	capaRootCmd.Flags().StringVar(&qlRoot, "text", "", "the root cause")
	capaActionAddCmd.Flags().StringVar(&qlActionKind, "kind", "corrective", "containment, corrective or preventive")
	capaActionAddCmd.Flags().IntVar(&qlOwner, "owner", 0, "owner (user id)")
	capaDoneCmd.Flags().StringVar(&qlNote, "note", "", "the evidence: what was done")
	capa8DCmd.Flags().StringVarP(&qlOutput, "output", "o", "", "file (- for stdout)")
	capaCmd.AddCommand(capaListCmd, capaShowCmd, capaCreateCmd, capaRootCmd, capaActionAddCmd, capaDoneCmd, capa8DCmd)
	for _, a := range []struct{ action, short string }{{"analyze", "Start the root cause analysis (D4)"},
		{"plan", "Plan the actions (the root cause written)"}, {"verify", "Actions done: start the effectiveness period"},
		{"effectiveness", "Record the effectiveness check (--result effective|not_effective, --note)"},
		{"close", "Close it (signed in the web UI when the Compliance pack wants it)"}, {"cancel", "Cancel it"}} {
		c := capaTransitionCmd(a.action, a.short)
		c.Flags().StringVar(&qlResult, "result", "", "effective or not_effective")
		c.Flags().StringVar(&qlNote, "note", "", "notes")
		capaCmd.AddCommand(c)
	}

	for _, a := range []struct{ action, short string }{{"in", "Clock in (--operation, --order, --work-order, --activity, --badge)"},
		{"out", "Clock out (of one --entry, of what is named, or of everything)"}, {"switch", "Clock out of everything and in on this"}} {
		c := laborClockCmd(a.action, a.short)
		cf := c.Flags()
		cf.StringVar(&qlActivity, "activity", "", "activity code (production by default)")
		cf.StringVar(&qlBadge, "badge", "", "the operator's badge (a shared panel)")
		cf.IntVar(&qlOperator, "operator", 0, "the operator (a supervisor clocking for them)")
		cf.Int64Var(&qlOrder, "order", 0, "production order")
		cf.Int64Var(&qlOperation, "operation", 0, "operation of the order's routing")
		cf.Int64Var(&qlWorkOrder, "work-order", 0, "maintenance work order")
		cf.IntVar(&qlMachine, "machine", 0, "machine")
		cf.Int64Var(&qlEntry, "entry", 0, "the entry to clock out of")
		laborCmd.AddCommand(c)
	}
	period(laborEntriesCmd)
	laborEntriesCmd.Flags().IntVar(&qlOperator, "operator", 0, "only this operator")
	laborEntriesCmd.Flags().Int64Var(&qlOrder, "order", 0, "only this order")
	laborEntriesCmd.Flags().BoolVar(&qlMine, "mine", false, "only mine")
	period(laborCorrectCmd)
	laborCorrectCmd.Flags().StringVar(&qlActivity, "activity", "", "activity code")
	laborCorrectCmd.Flags().StringVar(&qlReason, "reason", "", "why (kept with the correction)")
	period(laborSummaryCmd)
	laborSummaryCmd.Flags().StringVar(&qlLaborGroup, "by", "operator", "operator, activity, order, machine, area or day")
	period(laborEfficiencyCmd)
	laborEfficiencyCmd.Flags().Int64Var(&qlOrder, "order", 0, "one order")
	period(laborExportCmd)
	laborExportCmd.Flags().StringVarP(&qlOutput, "output", "o", "", "file (- for stdout)")
	laborCmd.AddCommand(laborEntriesCmd, laborCorrectCmd, laborSummaryCmd, laborEfficiencyCmd, laborActivitiesCmd, laborExportCmd)

	var quiet func(c *cobra.Command)
	quiet = func(c *cobra.Command) {
		c.SilenceUsage, c.SilenceErrors = true, true
		for _, s := range c.Commands() {
			quiet(s)
		}
	}
	for _, c := range []*cobra.Command{ncCmd, capaCmd, laborCmd} {
		quiet(c)
	}
	rootCmd.AddCommand(ncCmd, capaCmd, laborCmd)
}

// ---- MCP --------------------------------------------------------------------

func qualityLaborTools() []mcpTool {
	period := func(p map[string]interface{}) map[string]interface{} {
		p["from"] = propStr("Start, RFC 3339 or YYYY-MM-DD")
		p["to"] = propStr("End, RFC 3339 or YYYY-MM-DD")
		return p
	}
	return []mcpTool{
		{Name: "list_nonconformities", Description: "Non-conformities (module quality_nc): number, title, source (spc, sample_failed, " +
			"lot_quarantine, operator, customer, supplier, audit, internal), severity, status (open, investigating, disposition, approved, " +
			"closed, cancelled), machine, order, lot, article, supplier, quantity, defects, owner, due date and overdue, cost of poor " +
			"quality, occurrences. With nc_id: one NC with its disposition, attachments, history and CAPA.",
			InputSchema: jsonSchema(map[string]interface{}{"nc_id": propInt("One NC"), "status": propStr("States, comma-separated"),
				"source": propStr("Only this source"), "asset_id": propInt("Only this machine"), "lot_id": propInt("Only this lot"),
				"mine": propBool("Only those I own"), "overdue": propBool("Only those overdue"), "q": propStr("Text in number, title, article, supplier, lot")})},
		{Name: "create_nonconformity", Description: "Open a non-conformity: title, description, source (operator by default, customer, " +
			"supplier, audit, internal), severity (minor, major, critical), the lot (lot_id or lot_code: it goes to quarantine), machine, " +
			"order or operation, qty_affected, unit_cost, supplier, customer, defects ([{code, qty}] from list_defect_codes).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"title": propStr("What is wrong"), "description": propStr("The details"),
				"source": propStr("operator, customer, supplier, audit or internal"), "severity": propStr("minor, major or critical"),
				"lot_id": propInt("Lot"), "lot_code": propStr("Lot code"), "asset_id": propInt("Machine"), "order_id": propInt("Order"),
				"operation_id": propInt("Operation"), "qty_affected": propAny("Quantity affected"), "unit_cost": propAny("Cost of one piece"),
				"supplier": propStr("Supplier"), "customer": propStr("Customer"), "defects": propAny("Array of {code, qty}")}, []string{"title"})},
		{Name: "act_on_nonconformity", Description: "Move an NC: assign (owner_id, due_at), investigate, approve (the disposition: it moves " +
			"the lot; refused with signature_required when the Compliance pack wants an electronic signature, which an agent never gives), " +
			"reject (note), close (the lot held for rework is released), cancel (note: why).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"nc_id": propInt("The NC"), "action": propStr("The action"),
				"owner_id": propInt("For assign"), "due_at": propStr("For assign, RFC 3339"), "note": propStr("Note")}, []string{"nc_id", "action"})},
		{Name: "set_nc_disposition", Description: "Propose the disposition of an NC: lines [{decision, qty, cost, notes}] with decision " +
			"use_as_is, rework, repair, scrap or return_to_supplier, adding up to the quantity affected. It waits for approval.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"nc_id": propInt("The NC"), "lines": propAny("Array of {decision, qty, cost, notes}"),
				"note": propStr("Note")}, []string{"nc_id", "lines"})},
		{Name: "list_defect_codes", Description: "The defect catalog: code, name, 6M category (man, machine, method, material, measurement, environment), severity.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "list_capas", Description: "CAPA (corrective and preventive actions after 8D): number, title, status (open, analysis, actions, " +
			"verification, closed, cancelled), owner, due date, NCs, open and done actions. With capa_id: one CAPA with its team, problem, " +
			"containment, 5 Whys, Ishikawa (6M), root cause, actions with evidence and the effectiveness check.",
			InputSchema: jsonSchema(map[string]interface{}{"capa_id": propInt("One CAPA"), "status": propStr("States, comma-separated"),
				"mine": propBool("Mine or with an action of mine"), "overdue": propBool("Only those overdue")})},
		{Name: "create_capa", Description: "Open a CAPA from one or more NCs (nc_ids) or on its own: title, kind (corrective, preventive), " +
			"owner_id, due_at, problem, team (names).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"title": propStr("Title"), "nc_ids": propAny("Array of NC ids"),
				"kind": propStr("corrective or preventive"), "owner_id": propInt("Owner"), "due_at": propStr("RFC 3339"),
				"problem": propStr("The problem (D2)"), "team": propAny("Array of names (D1)")}, []string{"title"})},
		{Name: "update_capa", Description: "Write a CAPA's disciplines: problem, containment, whys ([{question, answer}]), ishikawa " +
			"({man|machine|method|material|measurement|environment: [causes]}), root_cause, recognition; or add an action (add_action " +
			"{kind containment|corrective|preventive, description, owner_id, due_at}).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"capa_id": propInt("The CAPA"), "problem": propStr("D2"),
				"containment": propStr("D3"), "whys": propAny("5 Whys"), "ishikawa": propAny("6M causes"), "root_cause": propStr("D4"),
				"recognition": propStr("D8"), "add_action": propAny("An action to add")}, []string{"capa_id"})},
		{Name: "act_on_capa", Description: "Move a CAPA: analyze, plan (the root cause written), verify (every action done: the " +
			"effectiveness period starts), effectiveness (result effective or not_effective, notes; when due), close (an effective " +
			"check; refused with signature_required when the Compliance pack wants a signature, which an agent never gives), cancel.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"capa_id": propInt("The CAPA"), "action": propStr("The action"),
				"result": propStr("effective or not_effective"), "notes": propStr("Notes")}, []string{"capa_id", "action"})},
		{Name: "get_quality_kpis", Description: "Quality over a period (default 90 days): NCs opened, closed, open and overdue, by source " +
			"and severity, days to close, cost of poor quality (scrap, rework, returns, other) by month, CAPA closed on time, actions done " +
			"on time, effectiveness; with group_by, the Pareto (defect, machine, article, supplier, source, category) by metric (count, qty, cost).",
			InputSchema: jsonSchema(period(map[string]interface{}{"group_by": propStr("For the Pareto"), "metric": propStr("count, qty or cost")}))},
		{Name: "labor_clock", Description: "Clock an operator in or out (module labor): action in, out or switch; who (yourself, " +
			"operator_id, or badge); on what: activity (production by default, setup, rework, cleaning, training, waiting, maintenance), " +
			"operation_id or order_id, work_order_id, asset_id. Out: entry_id, what is named, or everything open.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"action": propStr("in, out or switch"), "operator_id": propInt("Operator"),
				"badge": propStr("Badge"), "activity": propStr("Activity code"), "operation_id": propInt("Operation"), "order_id": propInt("Order"),
				"work_order_id": propInt("Work order"), "asset_id": propInt("Machine"), "entry_id": propInt("Entry to clock out of")}, []string{"action"})},
		{Name: "list_labor_entries", Description: "Labor entries the caller may see (their own; a supervisor their areas'; an administrator " +
			"all, with cost): operator, activity, order, operation, machine, start, end, clock and credited time, automatic stop, corrected. " +
			"Default the last 7 days.",
			InputSchema: jsonSchema(period(map[string]interface{}{"operator_id": propInt("Only this operator"), "order_id": propInt("Only this order"),
				"open": propBool("Only open entries")}))},
		{Name: "get_labor_summary", Description: "Labor hours (direct, setup, indirect) by operator, activity, order, machine, area or day " +
			"over a period, what the caller may see; cost for administrators.",
			InputSchema: jsonSchema(period(map[string]interface{}{"group_by": propStr("operator, activity, order, machine, area or day")}))},
		{Name: "get_labor_efficiency", Description: "Standard against actual labor per operation of an order (order_id), or of the orders " +
			"with labor in a period: setup and run time per unit × quantity made × crew, against the time credited; efficiency %; cost for administrators.",
			InputSchema: jsonSchema(period(map[string]interface{}{"order_id": propInt("One order")}))},
		{Name: "list_labor_activities", Description: "The activities operators clock on: code, name, kind (direct, setup, indirect) and target (operation, order, work_order, none).",
			InputSchema: jsonSchema(map[string]interface{}{})},
	}
}

func boolQ(args map[string]interface{}, key string) string {
	if b, ok := args[key].(bool); ok && b {
		return "1"
	}
	return ""
}

func (s *mcpServer) qualityLaborTool(name string, args map[string]interface{}) (string, bool, error) {
	if strings.Contains(name, "labor") {
		return s.laborTool(name, args)
	}
	return s.qualityTool(name, args)
}

func (s *mcpServer) qualityTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_nonconformities":
		if id := intArg(args, "nc_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/nc/%d", id))
			return out, true, err
		}
		out, err := s.toolGet("/api/nc" + qlQuery("status", strArg(args, "status"), "source", strArg(args, "source"),
			"asset_id", strconv.Itoa(intArg(args, "asset_id")), "lot_id", strconv.Itoa(intArg(args, "lot_id")), "q", strArg(args, "q"),
			"mine", boolQ(args, "mine"), "overdue", boolQ(args, "overdue")))
		return out, true, err
	case "create_nonconformity":
		out, err := s.toolPost("/api/nc", pick(args, "title", "description", "source", "severity", "lot_id", "lot_code", "asset_id",
			"order_id", "operation_id", "qty_affected", "unit_cost", "supplier", "customer", "defects"))
		return out, true, err
	case "act_on_nonconformity":
		id, err := needID(args, "nc_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/nc/%d/actions", id), pick(args, "action", "owner_id", "due_at", "note"))
		return out, true, err
	case "set_nc_disposition":
		id, err := needID(args, "nc_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPut(fmt.Sprintf("/api/nc/%d/disposition", id), pick(args, "lines", "note"))
		return out, true, err
	case "list_defect_codes":
		out, err := s.toolGet("/api/nc/defects")
		return out, true, err
	case "list_capas":
		if id := intArg(args, "capa_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/capa/%d", id))
			return out, true, err
		}
		out, err := s.toolGet("/api/capa" + qlQuery("status", strArg(args, "status"), "mine", boolQ(args, "mine"), "overdue", boolQ(args, "overdue")))
		return out, true, err
	case "create_capa":
		out, err := s.toolPost("/api/capa", pick(args, "title", "nc_ids", "kind", "owner_id", "due_at", "problem", "team"))
		return out, true, err
	case "update_capa":
		id, err := needID(args, "capa_id")
		if err != nil {
			return "", true, err
		}
		if a, ok := args["add_action"].(map[string]interface{}); ok {
			out, perr := s.toolPost(fmt.Sprintf("/api/capa/%d/actions", id), pick(a, "kind", "description", "owner_id", "due_at"))
			return out, true, perr
		}
		out, err := s.toolPut(fmt.Sprintf("/api/capa/%d", id), pick(args, "problem", "containment", "whys", "ishikawa", "root_cause", "recognition"))
		return out, true, err
	case "act_on_capa":
		id, err := needID(args, "capa_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/capa/%d/transition", id), pick(args, "action", "result", "notes"))
		return out, true, err
	case "get_quality_kpis":
		q := qlQuery("from", strArg(args, "from"), "to", strArg(args, "to"))
		if g := strArg(args, "group_by"); g != "" {
			out, err := s.toolGet("/api/nc/pareto" + qlQuery("from", strArg(args, "from"), "to", strArg(args, "to"), "group_by", g,
				"metric", strArg(args, "metric")))
			return out, true, err
		}
		out, err := s.toolGet("/api/nc/kpis" + q)
		return out, true, err
	}
	return "", false, nil
}

func (s *mcpServer) laborTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "labor_clock":
		out, err := s.toolPost("/api/labor/clock", pick(args, "action", "operator_id", "badge", "activity", "operation_id", "order_id",
			"work_order_id", "asset_id", "entry_id"))
		return out, true, err
	case "list_labor_entries":
		out, err := s.toolGet("/api/labor/entries" + qlQuery("from", strArg(args, "from"), "to", strArg(args, "to"),
			"operator_id", strconv.Itoa(intArg(args, "operator_id")), "order_id", strconv.Itoa(intArg(args, "order_id")), "open", boolQ(args, "open")))
		return out, true, err
	case "get_labor_summary":
		out, err := s.toolGet("/api/labor/summary" + qlQuery("from", strArg(args, "from"), "to", strArg(args, "to"), "group_by", strArg(args, "group_by")))
		return out, true, err
	case "get_labor_efficiency":
		out, err := s.toolGet("/api/labor/efficiency" + qlQuery("order_id", strconv.Itoa(intArg(args, "order_id")), "from", strArg(args, "from"),
			"to", strArg(args, "to")))
		return out, true, err
	case "list_labor_activities":
		out, err := s.toolGet("/api/labor/activities")
		return out, true, err
	}
	return "", false, nil
}
