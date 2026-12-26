package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// The MES from day to day (docs/modules/MES.md): orders changed and called
// off, the production report, why pieces are scrapped, stops corrected, who
// may do what in production.

var (
	mesRework                             float64
	mesDefect, mesUser, mesArea, mesOrder int
	mesStart, mesEnd, mesAt, mesRole      string
	mesNotes, mesPlannedStart, mesPlanEnd string
	mesAll                                bool
	mesProductionGroups                   = "shift, hour, day, order, item, machine, operator, reason"
	mesOrderFields, mesOrderNumbers       = []string{"code", "item", "notes"}, []string{"quantity", "asset_id", "total_tag_id", "good_tag_id", "scrap_tag_id", "ideal_cycle_s"}
	mesFlagOf                             = map[string]string{"quantity": "qty", "asset_id": "machine", "total_tag_id": "total-tag", "good_tag_id": "good-tag", "scrap_tag_id": "scrap-tag", "ideal_cycle_s": "cycle"}
)

var mesOrdersUpdateCmd = &cobra.Command{
	Use:     "update <id>",
	Short:   "Change an order: only the flags given (once started: quantity, dates, cycle, notes); 0 takes a machine or a counter away",
	Args:    cobra.ExactArgs(1),
	Example: "  openedge mes orders update 12 --qty 1500 --planned-end 2026-12-18T14:00:00+01:00",
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{}
		f := cmd.Flags()
		for _, k := range mesOrderFields {
			if f.Changed(k) {
				v, _ := f.GetString(k)
				body[k] = v
			}
		}
		for _, k := range mesOrderNumbers {
			if n := mesFlagOf[k]; f.Changed(n) {
				if k == "ideal_cycle_s" {
					body[k] = mesCycle
				} else {
					v, _ := f.GetInt(n)
					body[k] = v
				}
			}
		}
		for n, k := range map[string]string{"planned-start": "planned_start", "planned-end": "planned_end"} {
			if f.Changed(n) {
				v, _ := f.GetString(n)
				body[k] = v
			}
		}
		if len(body) == 0 {
			return fmt.Errorf("nothing to change: give at least one flag")
		}
		var out interface{}
		if err := GetClient().Put("/api/production-orders/"+args[0], body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var mesReportCmd = &cobra.Command{
	Use:   "report",
	Short: "The pieces made in a period, by " + mesProductionGroups,
	Example: `  openedge mes report --by shift --machine 3
  openedge mes report --by reason --from 2026-12-01`,
	RunE: func(cmd *cobra.Command, args []string) error {
		q := periodQueryArgs()
		q.Set("group_by", mesReportBy)
		if mesMachine > 0 {
			q.Set("asset_id", strconv.Itoa(mesMachine))
		}
		if mesOrder > 0 {
			q.Set("order_id", strconv.Itoa(mesOrder))
		}
		raw, err := GetClient().RawGet("/api/production-orders/report?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		type row struct {
			Key, Label, Day     string
			Good, Scrap, Rework float64
			Quality             *float64
			FirstPass           *float64 `json:"first_pass"`
			Planned, Made       *float64
		}
		var r struct {
			Rows      []row
			Total     row
			Truncated bool
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		or := func(v *float64, unit string) string {
			if v == nil {
				return "-"
			}
			return strconv.FormatFloat(*v, 'f', -1, 64) + unit
		}
		pct := func(v *float64) string {
			if v == nil {
				return "-"
			}
			return fmt.Sprintf("%.1f%%", *v)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"DAY\tNAME\tGOOD\tSCRAP\tREWORK\tQUALITY\tFIRST PASS\tPLANNED\tMADE"+ColorReset)
		for _, l := range append(r.Rows, row{Label: "total", Good: r.Total.Good, Scrap: r.Total.Scrap, Rework: r.Total.Rework,
			Quality: r.Total.Quality, FirstPass: r.Total.FirstPass}) {
			name := l.Label
			if name == "" {
				name = l.Key
			}
			if name == "" {
				name = "-"
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%g\t%g\t%g\t%s\t%s\t%s\t%s\n", l.Day, name, l.Good, l.Scrap, l.Rework,
				pct(l.Quality), pct(l.FirstPass), or(l.Planned, ""), or(l.Made, ""))
		}
		if r.Truncated {
			_, _ = fmt.Fprintln(w, "(the first 2000 rows: narrow the period)")
		}
		return w.Flush()
	},
}

// mesGetCmd prints what a path answers.
func mesGetCmd(use, short, path string, query func() url.Values) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		p := path
		if query != nil {
			if q := query().Encode(); q != "" {
				p += "?" + q
			}
		}
		raw, err := GetClient().RawGet(p)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	}}
}

var mesScrapReasonsCmd = &cobra.Command{Use: "scrap-reasons", Short: "Why pieces are scrapped: the reasons the operators pick from"}

var mesScrapReasonsAddCmd = &cobra.Command{
	Use:     "add",
	Short:   "Add a scrap reason",
	Args:    cobra.NoArgs,
	Example: "  openedge mes scrap-reasons add --code BAV --name Bava --category machine",
	RunE: func(cmd *cobra.Command, args []string) error {
		if mesCode == "" || mesItem == "" {
			return fmt.Errorf("--code and --name are required")
		}
		var out interface{}
		if err := GetClient().Post("/api/production-orders/scrap-reasons",
			map[string]interface{}{"code": mesCode, "name": mesItem, "category": mesCategory, "severity": "major", "active": true}, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

func mesDeleteCmd(use, short, path, done string) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if _, err := GetClient().RawDelete(path + url.PathEscape(args[0])); err != nil {
			return err
		}
		PrintSuccess("%s", done)
		return nil
	}}
}

var mesDowntimeRecordCmd = &cobra.Command{
	Use:     "record",
	Short:   "Record a stop nobody detected",
	Args:    cobra.NoArgs,
	Example: "  openedge mes downtime record --machine 3 --start 2026-12-18T10:00:00+01:00 --end 2026-12-18T10:25:00+01:00 --reason 4",
	RunE: func(cmd *cobra.Command, args []string) error {
		if mesMachine == 0 || mesStart == "" || mesEnd == "" {
			return fmt.Errorf("--machine, --start and --end are required")
		}
		body := map[string]interface{}{"asset_id": mesMachine, "start_at": mesStart, "end_at": mesEnd, "comment": mesComment}
		if mesReasonID > 0 {
			body["reason_id"] = mesReasonID
		}
		var out interface{}
		if err := GetClient().Post("/api/downtime/events", body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var mesDowntimeCorrectCmd = &cobra.Command{
	Use:   "correct <event-id>",
	Short: "Correct when a stop began or ended (production managers); --reason says why",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"reason": mesReason}
		if mesStart != "" {
			body["start_at"] = mesStart
		}
		if mesEnd != "" {
			body["end_at"] = mesEnd
		}
		var out interface{}
		if err := GetClient().Put("/api/downtime/events/"+args[0], body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var mesDowntimeSplitCmd = &cobra.Command{
	Use:   "split <event-id> --at <time>",
	Short: "Make one stop two: the first keeps its reason, the second is to justify (production managers)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if mesAt == "" {
			return fmt.Errorf("--at is required")
		}
		var out interface{}
		if err := GetClient().Post("/api/downtime/events/"+args[0]+"/split", map[string]interface{}{"at": mesAt, "reason": mesReason}, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var mesDowntimeVoidCmd = &cobra.Command{
	Use:   "void <event-id> --reason <why>",
	Short: "Take a stop that never was away; its copy stays in the changes (production managers)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := GetClient().Post("/api/downtime/events/"+args[0]+"/void", map[string]interface{}{"reason": mesReason}, nil); err != nil {
			return err
		}
		PrintSuccess("stop %s voided", args[0])
		return nil
	},
}

var mesRolesCmd = &cobra.Command{Use: "roles", Short: "Who may do what in production: production_manager, planner, production_viewer"}

var mesRolesAddCmd = &cobra.Command{
	Use:     "add",
	Short:   "Give a user a production role, over an area or the whole organization (administrators)",
	Args:    cobra.NoArgs,
	Example: "  openedge mes roles add --user 7 --role production_manager --area 2",
	RunE: func(cmd *cobra.Command, args []string) error {
		if mesUser == 0 || mesRole == "" {
			return fmt.Errorf("--user and --role are required")
		}
		body := map[string]interface{}{"user_id": mesUser, "role": mesRole}
		if mesArea > 0 {
			body["area_id"] = mesArea
		}
		var out interface{}
		if err := GetClient().Post("/api/production-orders/roles", body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

func init() {
	f := mesOrdersUpdateCmd.Flags()
	f.StringVar(&mesCode, "code", "", "order code")
	f.StringVar(&mesItem, "item", "", "item code")
	f.StringVar(&mesNotes, "notes", "", "notes")
	f.IntVar(&mesQty, "qty", 0, "quantity ordered")
	f.IntVar(&mesMachine, "machine", 0, "machine (asset id; 0: none)")
	f.IntVar(&mesTotalTag, "total-tag", 0, "piece counter tag (total)")
	f.IntVar(&mesGoodTag, "good-tag", 0, "good pieces counter tag")
	f.IntVar(&mesScrapTag, "scrap-tag", 0, "scrap counter tag")
	f.Float64Var(&mesCycle, "cycle", 0, "ideal cycle time, seconds per piece")
	f.StringVar(&mesPlannedStart, "planned-start", "", "planned start, RFC 3339")
	f.StringVar(&mesPlanEnd, "planned-end", "", "planned end, RFC 3339")
	cancel := mesActionCmd("cancel", "Call an order off: it frees its machine and leaves the plan (--reason: why)")
	cancel.Flags().StringVar(&mesReason, "reason", "", "why (required)")
	mesOrdersCmd.AddCommand(mesOrdersUpdateCmd, cancel)

	for _, c := range []*cobra.Command{mesOrdersQtyCmd, mesOpsQtyCmd} {
		c.Flags().Float64Var(&mesRework, "rework", 0, "of the good pieces already counted, those worked again")
		c.Flags().IntVar(&mesDefect, "defect", 0, "why the scrap was scrapped (openedge mes scrap-reasons list)")
	}
	mesOpsCmd.AddCommand(mesOpActionCmd("reopen", "Take a completed operation back (production managers)"))

	mesReportCmd.Flags().StringVar(&mesReportBy, "by", "shift", mesProductionGroups)
	mesReportCmd.Flags().IntVar(&mesMachine, "machine", 0, "only this machine")
	mesReportCmd.Flags().IntVar(&mesOrder, "order", 0, "only this order (id)")

	list := mesGetCmd("list", "The scrap reasons in use (--all: every one)", "/api/production-orders/scrap-reasons", func() url.Values {
		q := url.Values{}
		if mesAll {
			q.Set("all", "1")
		}
		return q
	})
	list.Flags().BoolVar(&mesAll, "all", false, "those no longer in use too")
	mesScrapReasonsAddCmd.Flags().StringVar(&mesCode, "code", "", "short code (required)")
	mesScrapReasonsAddCmd.Flags().StringVar(&mesItem, "name", "", "what the operator reads (required)")
	mesScrapReasonsAddCmd.Flags().StringVar(&mesCategory, "category", "method", "man, machine, method, material, measurement or environment")
	mesScrapReasonsCmd.AddCommand(list, mesScrapReasonsAddCmd,
		mesDeleteCmd("delete <id>", "Delete a scrap reason (one already used is only taken out of use)", "/api/production-orders/scrap-reasons/", "scrap reason deleted"))

	r := mesDowntimeRecordCmd.Flags()
	r.IntVar(&mesMachine, "machine", 0, "the machine (required)")
	r.IntVar(&mesReasonID, "reason", 0, "reason id (openedge mes downtime reasons)")
	r.StringVar(&mesComment, "comment", "", "comment")
	for _, c := range []*cobra.Command{mesDowntimeRecordCmd, mesDowntimeCorrectCmd} {
		c.Flags().StringVar(&mesStart, "start", "", "when it began, RFC 3339")
		c.Flags().StringVar(&mesEnd, "end", "", "when it ended, RFC 3339")
	}
	mesDowntimeSplitCmd.Flags().StringVar(&mesAt, "at", "", "where to cut it, RFC 3339 (required)")
	for _, c := range []*cobra.Command{mesDowntimeCorrectCmd, mesDowntimeSplitCmd, mesDowntimeVoidCmd} {
		c.Flags().StringVar(&mesReason, "reason", "", "why")
	}
	ofMachine := func() url.Values {
		q := periodQueryArgs()
		if mesMachine > 0 {
			q.Set("asset_id", strconv.Itoa(mesMachine))
		}
		return q
	}
	changes := mesGetCmd("changes", "What was changed of the stops, by whom, before and after", "/api/downtime/changes", ofMachine)
	micro := mesGetCmd("micro-stops", "The stops shorter than each machine's minimum: how many, how long", "/api/downtime/micro-stops", ofMachine)
	for _, c := range []*cobra.Command{changes, micro} {
		c.Flags().IntVar(&mesMachine, "machine", 0, "only this machine")
	}
	for _, c := range []*cobra.Command{mesReportCmd, changes, micro} {
		c.Flags().StringVar(&mesFrom, "from", "", "start, RFC 3339 or YYYY-MM-DD")
		c.Flags().StringVar(&mesTo, "to", "", "end, RFC 3339 or YYYY-MM-DD")
	}
	mesDowntimeCmd.AddCommand(mesDowntimeRecordCmd, mesDowntimeCorrectCmd, mesDowntimeSplitCmd, mesDowntimeVoidCmd, changes, micro)

	mesRolesAddCmd.Flags().IntVar(&mesUser, "user", 0, "the user (id, required)")
	mesRolesAddCmd.Flags().StringVar(&mesRole, "role", "", "production_manager, planner or production_viewer (required)")
	mesRolesAddCmd.Flags().IntVar(&mesArea, "area", 0, "only this area (id)")
	mesRolesCmd.AddCommand(mesGetCmd("list", "The production roles given", "/api/production-orders/roles", nil), mesRolesAddCmd,
		mesDeleteCmd("remove <id>", "Take a production role away (administrators)", "/api/production-orders/roles/", "role removed"))
	mesCmd.AddCommand(mesReportCmd, mesScrapReasonsCmd, mesRolesCmd)
}

// ---- MCP ------------------------------------------------------------------

func mesDailyTools() []mcpTool {
	event := func(p map[string]interface{}) map[string]interface{} {
		p["event_id"] = propInt("The stop (list_downtime)")
		return p
	}
	period := func(p map[string]interface{}) map[string]interface{} {
		p["asset_id"] = propInt("Only this machine")
		p["from"] = propStr("Start, RFC3339 or YYYY-MM-DD (default: 7 days before the end)")
		p["to"] = propStr("End, RFC3339 or YYYY-MM-DD (default: now)")
		return p
	}
	return []mcpTool{
		{Name: "update_production_order", Description: "Change a production order: only the fields given. Once it has started only quantity, planned dates, " +
			"ideal_cycle_s and notes can change; 0 takes a machine or a counter away.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"order_id": propInt("The order"), "code": propStr("Order code"), "item": propStr("Item code"),
				"item_description": propStr("Description"), "quantity": propAny("Quantity ordered"), "uom": propStr("Unit"), "asset_id": propInt("Machine"),
				"planned_start": propStr("RFC3339"), "planned_end": propStr("RFC3339"), "total_tag_id": propInt("Piece counter tag"),
				"good_tag_id": propInt("Good pieces counter tag"), "scrap_tag_id": propInt("Scrap counter tag"), "counter_max": propAny("Where the counter rolls over"),
				"ideal_cycle_s": propAny("Seconds per piece"), "notes": propStr("Notes")}, []string{"order_id"})},
		{Name: "get_production_report", Description: "The pieces made in a period: good, scrap, reworked, quality and first-pass yield, by " + mesProductionGroups +
			"; by order and item also planned and made in all. operator and reason count only what was entered by hand.",
			InputSchema: jsonSchema(period(map[string]interface{}{"group_by": propStr(mesProductionGroups + " (default shift)"), "order_id": propInt("Only this order")}))},
		{Name: "list_scrap_reasons", Description: "Why pieces are scrapped: id (the defect_id of a scrap entry), code, name.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "record_downtime", Description: "Record a stop nobody detected. It may not overlap another stop of the machine.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"asset_id": propInt("The machine"), "start_at": propStr("RFC3339"), "end_at": propStr("RFC3339"),
				"reason_id": propInt("The reason (list_downtime_reasons)"), "comment": propStr("Comment")}, []string{"asset_id", "start_at", "end_at"})},
		{Name: "correct_downtime", Description: "Correct when a stop began or ended (production managers). The change is kept with its reason.",
			InputSchema: jsonSchemaRequired(event(map[string]interface{}{"start_at": propStr("RFC3339"), "end_at": propStr("RFC3339"), "reason": propStr("Why")}),
				[]string{"event_id", "reason"})},
		{Name: "split_downtime", Description: "Make one stop two at a moment inside it: the first keeps its reason, the second is to justify (production managers).",
			InputSchema: jsonSchemaRequired(event(map[string]interface{}{"at": propStr("RFC3339"), "reason": propStr("Why")}), []string{"event_id", "at"})},
		{Name: "void_downtime", Description: "Take away a stop that never was (production managers): it leaves the analyses and the OEE, its copy stays in the changes.",
			InputSchema: jsonSchemaRequired(event(map[string]interface{}{"reason": propStr("Why")}), []string{"event_id", "reason"})},
		{Name: "list_downtime_changes", Description: "What was changed of the stops (justified, corrected, split, voided): by whom, when, why, before and after.",
			InputSchema: jsonSchema(period(map[string]interface{}{"event_id": propInt("Only this stop")}))},
		{Name: "list_micro_stops", Description: "By machine, the stops shorter than its minimum duration: how many and how many seconds. A speed loss, nobody justifies them.",
			InputSchema: jsonSchema(period(map[string]interface{}{}))},
		{Name: "list_production_roles", Description: "Who has a production role: production_manager, planner or production_viewer, over an area or the whole " +
			"organization. A person gives them, in the settings or with the CLI.",
			InputSchema: jsonSchema(map[string]interface{}{})},
	}
}

func (s *mcpServer) mesDailyTool(name string, args map[string]interface{}) (string, bool, error) {
	do := func(out string, err error) (string, bool, error) { return out, true, err }
	switch name {
	case "update_production_order":
		id, err := needID(args, "order_id")
		if err != nil {
			return do("", err)
		}
		body := pick(args, "code", "item", "item_description", "quantity", "uom", "asset_id", "planned_start", "planned_end",
			"total_tag_id", "good_tag_id", "scrap_tag_id", "counter_max", "ideal_cycle_s", "notes")
		if len(body) == 0 {
			return do("", fmt.Errorf("nothing to change: give at least one field"))
		}
		return do(s.toolPut(fmt.Sprintf("/api/production-orders/%d", id), body))
	case "get_production_report", "list_downtime_changes", "list_micro_stops":
		q := url.Values{}
		if err := mesPeriod(args, q); err != nil {
			return do("", err)
		}
		for _, k := range []string{"asset_id", "order_id", "event_id"} {
			if id := intArg(args, k); id > 0 {
				q.Set(k, strconv.Itoa(id))
			}
		}
		path := map[string]string{"get_production_report": "/api/production-orders/report", "list_downtime_changes": "/api/downtime/changes",
			"list_micro_stops": "/api/downtime/micro-stops"}[name]
		if v := strArg(args, "group_by"); v != "" && name == "get_production_report" {
			q.Set("group_by", v)
		}
		return do(s.toolGet(path + "?" + q.Encode()))
	case "list_scrap_reasons":
		return do(s.toolGet("/api/production-orders/scrap-reasons"))
	case "list_production_roles":
		return do(s.toolGet("/api/production-orders/roles"))
	case "record_downtime":
		if _, err := needID(args, "asset_id"); err != nil {
			return do("", err)
		}
		return do(s.toolPost("/api/downtime/events", pick(args, "asset_id", "start_at", "end_at", "reason_id", "comment")))
	case "correct_downtime", "split_downtime", "void_downtime":
		id, err := needID(args, "event_id")
		if err != nil {
			return do("", err)
		}
		path := fmt.Sprintf("/api/downtime/events/%d", id)
		switch name {
		case "correct_downtime":
			return do(s.toolPut(path, pick(args, "start_at", "end_at", "reason")))
		case "split_downtime":
			return do(s.toolPost(path+"/split", pick(args, "at", "reason")))
		}
		return do(s.toolPost(path+"/void", pick(args, "reason")))
	}
	return "", false, nil
}
