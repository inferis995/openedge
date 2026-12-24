package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// The MES-lite (docs/modules/MES.md): production orders, downtime, SPC, lot
// traceability and the ERP connectors. A command of a module the
// organization switched off fails with "module … is switched off".

var (
	mesStatus, mesCode, mesItem, mesReason, mesComment, mesBy, mesFrom, mesTo, mesValues, mesClientID string
	mesMachine, mesQty, mesTotalTag, mesGoodTag, mesScrapTag, mesReasonID, mesSize                    int
	mesCycle, mesGood, mesScrap, mesDefects                                                           float64
	mesUnjustified, mesBackward, mesMark                                                              bool
)

var mesCmd = &cobra.Command{
	Use:   "mes",
	Short: "MES-lite: production orders, downtime, SPC, lot traceability, ERP connectors",
}

var mesOrdersCmd = &cobra.Command{Use: "orders", Short: "Production orders"}

var mesOrdersListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the orders (running first)",
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{}
		if mesStatus != "" {
			q.Set("status", mesStatus)
		}
		if mesMachine > 0 {
			q.Set("asset_id", strconv.Itoa(mesMachine))
		}
		for _, f := range cfFilters {
			k, v, _ := strings.Cut(f, "=")
			q.Add("cf."+strings.TrimSpace(k), v)
		}
		if cfSort != "" {
			if strings.HasPrefix(cfSort, "-") {
				q.Set("sort", "-cf."+strings.TrimPrefix(cfSort, "-"))
			} else {
				q.Set("sort", "cf."+cfSort)
			}
		}
		raw, err := GetClient().RawGet("/api/production-orders?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID        int64   `json:"id"`
			Code      string  `json:"code"`
			Item      string  `json:"item"`
			Asset     string  `json:"asset_name"`
			Status    string  `json:"status"`
			Quantity  float64 `json:"quantity"`
			Good      float64 `json:"good_qty"`
			Scrap     float64 `json:"scrap_qty"`
			Progress  float64 `json:"progress"`
			UOM       string  `json:"uom"`
			Source    string  `json:"source"`
			StartedAt string  `json:"started_at"`
		}
		_ = json.Unmarshal(raw, &list)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tCODE\tITEM\tMACHINE\tSTATUS\tGOOD/QTY\tSCRAP\tPROGRESS\tSOURCE"+ColorReset)
		for _, o := range list {
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%g/%g %s\t%g\t%.0f%%\t%s\n", o.ID, o.Code, o.Item, o.Asset, o.Status,
				o.Good, o.Quantity, o.UOM, o.Scrap, o.Progress, o.Source)
		}
		return w.Flush()
	},
}

var mesOrdersGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "An order with its history, downtime, OEE, process values and lots",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/production-orders/" + args[0])
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesOrdersCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create an order (state planned)",
	Example: `  openedge mes orders create --code OP-2026-001 --item ART-42 --qty 1200 --machine 3 --total-tag 41 --scrap-tag 42 --cycle 2.5
  openedge mes orders create --code OP-2026-002 --item ART-42 --qty 500 --set commessa=C-118 --set colore=rosso`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if mesCode == "" {
			return fmt.Errorf("--code is required")
		}
		body := map[string]interface{}{"code": mesCode, "item": mesItem, "quantity": mesQty}
		for k, v := range map[string]int{"asset_id": mesMachine, "total_tag_id": mesTotalTag, "good_tag_id": mesGoodTag, "scrap_tag_id": mesScrapTag} {
			if v > 0 {
				body[k] = v
			}
		}
		if mesCycle > 0 {
			body["ideal_cycle_s"] = mesCycle
		}
		if len(cfValues) > 0 {
			vals, err := customValues(cfValues)
			if err != nil {
				return err
			}
			body["custom"] = vals
		}
		var out interface{}
		if err := GetClient().Post("/api/production-orders", body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

func mesActionCmd(action, short string) *cobra.Command {
	return &cobra.Command{
		Use:   action + " <id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var out struct {
				Code   string `json:"code"`
				Status string `json:"status"`
			}
			if err := GetClient().Post("/api/production-orders/"+args[0]+"/actions",
				map[string]interface{}{"action": action, "reason": mesReason}, &out); err != nil {
				return err
			}
			PrintSuccess("order %s: %s", out.Code, out.Status)
			return nil
		},
	}
}

// quantityBody is an entry of pieces, for an order or an operation.
func quantityBody() map[string]interface{} {
	body := map[string]interface{}{"good": mesGood, "scrap": mesScrap, "reason": mesReason}
	if mesClientID != "" {
		body["client_id"] = mesClientID
	}
	return body
}

// clientIDHelp says what naming an entry is for.
const clientIDHelp = "a name for this entry: sent again with it (the answer was lost), it is recorded once"

var mesOrdersQtyCmd = &cobra.Command{
	Use:   "qty <id>",
	Short: "Record good and scrap pieces by hand (negative to correct)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var out interface{}
		if err := GetClient().Post("/api/production-orders/"+args[0]+"/quantities",
			quantityBody(), &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var mesDowntimeCmd = &cobra.Command{Use: "downtime", Short: "Machine stops: list, justify, Pareto, reasons"}

var mesDowntimeListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the stops, newest first",
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{}
		if mesMachine > 0 {
			q.Set("asset_id", strconv.Itoa(mesMachine))
		}
		if mesUnjustified {
			q.Set("unjustified", "true")
		}
		raw, err := GetClient().RawGet("/api/downtime/events?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID      int64   `json:"id"`
			Asset   string  `json:"asset_name"`
			Start   string  `json:"start_at"`
			Seconds float64 `json:"seconds"`
			Reason  string  `json:"reason_name"`
			Order   string  `json:"order_code"`
			State   string  `json:"state"`
			End     *string `json:"end_at"`
		}
		_ = json.Unmarshal(raw, &list)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tMACHINE\tSTART\tMINUTES\tREASON\tORDER\tSTATE"+ColorReset)
		for _, e := range list {
			reason := e.Reason
			if reason == "" {
				reason = "(to justify)"
			}
			mins := fmt.Sprintf("%.1f", e.Seconds/60)
			if e.End == nil {
				mins += " (open)"
			}
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", e.ID, e.Asset, e.Start, mins, reason, e.Order, e.State)
		}
		return w.Flush()
	},
}

var mesDowntimeJustifyCmd = &cobra.Command{
	Use:   "justify <event-id>",
	Short: "Give a stop its reason",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var out interface{}
		if err := GetClient().Put("/api/downtime/events/"+args[0]+"/justify",
			map[string]interface{}{"reason_id": mesReasonID, "comment": mesComment}, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

func periodQueryArgs() url.Values {
	q := url.Values{}
	if mesFrom != "" {
		q.Set("from", mesFrom)
	}
	if mesTo != "" {
		q.Set("to", mesTo)
	}
	return q
}

var mesDowntimeParetoCmd = &cobra.Command{
	Use:   "pareto",
	Short: "Pareto of the stops by reason, machine, shift, category or loss",
	RunE: func(cmd *cobra.Command, args []string) error {
		q := periodQueryArgs()
		if mesBy != "" {
			q.Set("group_by", mesBy)
		}
		if mesMachine > 0 {
			q.Set("asset_id", strconv.Itoa(mesMachine))
		}
		raw, err := GetClient().RawGet("/api/downtime/pareto?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var p struct {
			Bars []struct {
				Key, Label string
				Count      int
				Seconds    float64
				Share      float64
				Cumulative float64
			} `json:"bars"`
			Stops   int     `json:"stops"`
			Seconds float64 `json:"seconds"`
		}
		_ = json.Unmarshal(raw, &p)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"KEY\tSTOPS\tMINUTES\tSHARE\tCUMULATIVE"+ColorReset)
		for _, b := range p.Bars {
			label := b.Label
			if label == "" {
				label = b.Key
			}
			_, _ = fmt.Fprintf(w, "%s\t%d\t%.1f\t%.1f%%\t%.1f%%\n", label, b.Count, b.Seconds/60, b.Share, b.Cumulative)
		}
		_, _ = fmt.Fprintf(w, "total\t%d\t%.1f\t\t\n", p.Stops, p.Seconds/60)
		return w.Flush()
	},
}

var mesDowntimeReasonsCmd = &cobra.Command{
	Use:   "reasons",
	Short: "The organization's reason tree",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/downtime/reasons")
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesSPCCmd = &cobra.Command{Use: "spc", Short: "Statistical process control: characteristics, charts, samples"}

var mesSPCListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the quality characteristics",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/quality/characteristics")
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesSPCChartCmd = &cobra.Command{
	Use:   "chart <characteristic-id>",
	Short: "Control chart: points, limits, rules broken, Cp/Cpk",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/quality/characteristics/" + args[0] + "/chart?" + periodQueryArgs().Encode())
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesSPCSampleCmd = &cobra.Command{
	Use:     "sample <characteristic-id>",
	Short:   "Record a subgroup: --values for X̄/I-MR charts, --size and --defects for p/np/c",
	Args:    cobra.ExactArgs(1),
	Example: "  openedge mes spc sample 4 --values 10.02,9.98,10.01,10.00,9.97",
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{}
		if mesValues != "" {
			var vals []float64
			for _, s := range strings.Split(mesValues, ",") {
				v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
				if err != nil {
					return fmt.Errorf("--values: %q is not a number", s)
				}
				vals = append(vals, v)
			}
			body["values"] = vals
		} else {
			body["sample_size"] = mesSize
			body["defects"] = mesDefects
		}
		var out interface{}
		if err := GetClient().Post("/api/quality/characteristics/"+args[0]+"/samples", body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

// lotID reads a lot id, or finds the lot by its code.
func lotID(arg string) (string, error) {
	if _, err := strconv.Atoi(arg); err == nil {
		return arg, nil
	}
	var list []struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	if err := GetClient().Get("/api/traceability/lots?q="+url.QueryEscape(arg), &list); err != nil {
		return "", err
	}
	for _, l := range list {
		if l.Code == arg {
			return strconv.FormatInt(l.ID, 10), nil
		}
	}
	return "", fmt.Errorf("no lot %q", arg)
}

var mesTraceCmd = &cobra.Command{
	Use:   "trace <lot-id|lot-code>",
	Short: "Lot genealogy: where a lot went (forward) or what it is made of (--backward)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := lotID(args[0])
		if err != nil {
			return err
		}
		dir := "forward"
		if mesBackward {
			dir = "backward"
		}
		raw, err := GetClient().RawGet("/api/traceability/lots/" + id + "/trace?direction=" + dir)
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var t struct {
			Nodes []struct {
				Type  string `json:"type"`
				Depth int    `json:"depth"`
				Lot   *struct {
					Code, Item, Kind string
				} `json:"lot"`
				Order *struct {
					Code, Item, Status string
					AssetName          string `json:"asset_name"`
				} `json:"order"`
			} `json:"nodes"`
		}
		_ = json.Unmarshal(raw, &t)
		for _, n := range t.Nodes {
			pad := strings.Repeat("  ", n.Depth)
			if n.Lot != nil {
				fmt.Printf("%slot %s (%s, %s)\n", pad, n.Lot.Code, n.Lot.Item, n.Lot.Kind)
			} else if n.Order != nil {
				fmt.Printf("%sorder %s (%s, %s, %s)\n", pad, n.Order.Code, n.Order.Item, n.Order.AssetName, n.Order.Status)
			}
		}
		return nil
	},
}

var mesERPCmd = &cobra.Command{Use: "erp",
	Short: "ERP connectors: REST (with presets), CSV, SAP, Microsoft Dynamics 365, Odoo"}

var mesERPPresetsCmd = &cobra.Command{
	Use:   "presets",
	Short: "List the presets for well-known ERPs (Oracle Fusion, NetSuite, Infor M3, Epicor Kinetic, Sage X3)",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/erp/presets")
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesERPFile string

var mesERPCreateCmd = &cobra.Command{
	Use:   "create -f connector.json",
	Short: `Create a connector from a JSON document (kind rest|csv|sap|dynamics|odoo; "config": {"preset": …} with "preset_params")`,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if mesERPFile == "" {
			return fmt.Errorf("-f connector.json is required")
		}
		b, err := os.ReadFile(mesERPFile)
		if err != nil {
			return err
		}
		var doc map[string]interface{}
		if err := json.Unmarshal(b, &doc); err != nil {
			return fmt.Errorf("%s: not JSON: %w", mesERPFile, err)
		}
		raw, err := GetClient().RawPost("/api/erp/connectors", doc)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesERPListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the connectors with their last run",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/erp/connectors")
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesERPRunCmd = &cobra.Command{
	Use:   "run <connector-id>",
	Short: "Run a connector now: import orders, export confirmations",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawPost("/api/erp/connectors/"+args[0]+"/run", map[string]interface{}{})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesERPImportCmd = &cobra.Command{
	Use:   "import <connector-id> <file.csv>",
	Short: "Import orders from a CSV with the connector's mapping (idempotent)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		b, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		raw, err := GetClient().Do("POST", "/api/erp/connectors/"+args[0]+"/import", b, "text/csv")
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var mesERPExportCmd = &cobra.Command{
	Use:   "export <connector-id>",
	Short: "Print the pending confirmations as CSV (--mark: count them as sent)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/api/erp/connectors/" + args[0] + "/export.csv"
		if mesMark {
			path += "?mark=true"
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			return err
		}
		fmt.Print(string(raw))
		return nil
	},
}

func init() {
	mesOrdersListCmd.Flags().StringVar(&mesStatus, "status", "", "states, comma-separated (planned,released,running,paused,completed,closed)")
	mesOrdersListCmd.Flags().IntVar(&mesMachine, "machine", 0, "only this machine (asset id)")
	mesOrdersListCmd.Flags().StringArrayVar(&cfFilters, "filter", nil, "a custom field: key=value (key.min=, key.max=), repeatable")
	mesOrdersListCmd.Flags().StringVar(&cfSort, "sort", "", "order by a custom field (-key descending)")
	f := mesOrdersCreateCmd.Flags()
	f.StringVar(&mesCode, "code", "", "order code (required)")
	f.StringVar(&mesItem, "item", "", "item code")
	f.IntVar(&mesQty, "qty", 0, "quantity ordered")
	f.IntVar(&mesMachine, "machine", 0, "machine (asset id)")
	f.IntVar(&mesTotalTag, "total-tag", 0, "piece counter tag (total)")
	f.IntVar(&mesGoodTag, "good-tag", 0, "good pieces counter tag")
	f.IntVar(&mesScrapTag, "scrap-tag", 0, "scrap counter tag")
	f.Float64Var(&mesCycle, "cycle", 0, "ideal cycle time, seconds per piece")
	f.StringArrayVar(&cfValues, "set", nil, "a custom value, key=value, repeatable")
	mesOrdersQtyCmd.Flags().Float64Var(&mesGood, "good", 0, "good pieces")
	mesOrdersQtyCmd.Flags().Float64Var(&mesScrap, "scrap", 0, "scrap pieces")
	mesOrdersQtyCmd.Flags().StringVar(&mesReason, "reason", "", "why")
	mesOrdersQtyCmd.Flags().StringVar(&mesClientID, "client-id", "", clientIDHelp)
	mesOrdersCmd.AddCommand(mesOrdersListCmd, mesOrdersGetCmd, mesOrdersCreateCmd, mesOrdersQtyCmd)
	for _, a := range []struct{ action, short string }{{"release", "Release a planned order"}, {"start", "Start an order on its machine"},
		{"pause", "Pause a running order"}, {"resume", "Resume a paused order"}, {"complete", "Complete an order"},
		{"close", "Close a completed order: its quantities are final"}, {"reopen", "Reopen a completed order"}} {
		c := mesActionCmd(a.action, a.short)
		c.Flags().StringVar(&mesReason, "reason", "", "a note on the change")
		mesOrdersCmd.AddCommand(c)
	}
	mesDowntimeListCmd.Flags().IntVar(&mesMachine, "machine", 0, "only this machine")
	mesDowntimeListCmd.Flags().BoolVar(&mesUnjustified, "unjustified", false, "only the stops nobody justified")
	mesDowntimeJustifyCmd.Flags().IntVar(&mesReasonID, "reason", 0, "reason id (openedge mes downtime reasons)")
	mesDowntimeJustifyCmd.Flags().StringVar(&mesComment, "comment", "", "comment")
	mesDowntimeParetoCmd.Flags().StringVar(&mesBy, "by", "reason", "reason, machine, shift, category or loss")
	mesDowntimeParetoCmd.Flags().IntVar(&mesMachine, "machine", 0, "only this machine")
	for _, c := range []*cobra.Command{mesDowntimeParetoCmd, mesSPCChartCmd} {
		c.Flags().StringVar(&mesFrom, "from", "", "start, RFC 3339 or YYYY-MM-DD")
		c.Flags().StringVar(&mesTo, "to", "", "end, RFC 3339 or YYYY-MM-DD")
	}
	mesDowntimeCmd.AddCommand(mesDowntimeListCmd, mesDowntimeJustifyCmd, mesDowntimeParetoCmd, mesDowntimeReasonsCmd)
	mesSPCSampleCmd.Flags().StringVar(&mesValues, "values", "", "measured values, comma-separated")
	mesSPCSampleCmd.Flags().IntVar(&mesSize, "size", 0, "units inspected (p, np)")
	mesSPCSampleCmd.Flags().Float64Var(&mesDefects, "defects", 0, "defective units (p, np) or defects (c)")
	mesSPCCmd.AddCommand(mesSPCListCmd, mesSPCChartCmd, mesSPCSampleCmd)
	mesTraceCmd.Flags().BoolVar(&mesBackward, "backward", false, "what the lot is made of, instead of where it went")
	mesERPExportCmd.Flags().BoolVar(&mesMark, "mark", false, "count the exported confirmations as sent")
	mesERPCreateCmd.Flags().StringVarP(&mesERPFile, "file", "f", "", "the connector as JSON (it may hold the secrets: keep the file private)")
	mesERPCmd.AddCommand(mesERPListCmd, mesERPPresetsCmd, mesERPCreateCmd, mesERPRunCmd, mesERPImportCmd, mesERPExportCmd)
	mesCmd.AddCommand(mesOrdersCmd, mesDowntimeCmd, mesSPCCmd, mesTraceCmd, mesERPCmd)
	rootCmd.AddCommand(mesCmd)
}

// ---- MCP ------------------------------------------------------------------

func mesTools() []mcpTool {
	period := func(p map[string]interface{}) map[string]interface{} {
		p["from"] = propStr("Start, RFC3339 or YYYY-MM-DD (default: 7 days before the end)")
		p["to"] = propStr("End, RFC3339 or YYYY-MM-DD (default: now)")
		return p
	}
	return append([]mcpTool{
		{Name: "list_production_orders", Description: "The organization's production orders (module production_orders): code, item, machine, " +
			"state (planned, released, running, paused, completed, closed), quantity ordered, good and scrap pieces, progress, source (manual or ERP), " +
			"custom values. filters narrow by custom fields ({\"colore\": \"rosso\", \"peso.min\": \"10\"}), sort orders by one (\"-peso\").",
			InputSchema: jsonSchema(map[string]interface{}{"status": propStr("States, comma-separated"), "asset_id": propInt("Only this machine"),
				"q": propStr("A text in the code, the item, the text custom fields"), "filters": propAny("Custom-field filters, key → value"),
				"sort": propStr("A custom field key to order by (-key descending)")})},
		{Name: "get_production_order", Description: "One production order with its history (state changes, quantities), its downtime, its OEE " +
			"(availability, performance, quality over the time it ran), the process values of its machine over that time and its lots.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"order_id": propInt("The order")}, []string{"order_id"})},
		{Name: "create_production_order", Description: "Create a production order in state planned. Counter tags give its quantities while it runs " +
			"(two of good/total/scrap give the third; resets and rollovers are handled).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"code": propStr("Order code, unique"), "item": propStr("Item code"),
				"quantity": propInt("Quantity ordered"), "asset_id": propInt("Machine"), "total_tag_id": propInt("Piece counter tag"),
				"good_tag_id": propInt("Good pieces counter tag"), "scrap_tag_id": propInt("Scrap counter tag"),
				"ideal_cycle_s": propAny("Ideal cycle time, seconds per piece (for performance)"),
				"custom":        propAny("Custom values, key → value (list_custom_fields production_order says which)")}, []string{"code"})},
		{Name: "set_production_order_status", Description: "Move an order through its life: release, start, pause, resume, complete, close, reopen. " +
			"One order is active (running or paused) per machine.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"order_id": propInt("The order"), "action": propStr("release, start, pause, resume, complete, close or reopen"),
				"reason": propStr("A note")}, []string{"order_id", "action"})},
		{Name: "add_order_quantity", Description: "Record good and scrap pieces of an order by hand (negative values correct a mistake). " +
			"Give client_id: if no answer comes, call again with the same one and the pieces are recorded once.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"order_id": propInt("The order"), "good": propAny("Good pieces"),
				"scrap": propAny("Scrap pieces"), "reason": propStr("Why"), "client_id": propStr("A unique name for this entry")}, []string{"order_id"})},
		{Name: "list_downtime", Description: "Machine stops (module downtime), detected from the machine state or a run tag: machine, start, " +
			"duration, reason (empty when nobody justified it), order and shift.",
			InputSchema: jsonSchema(period(map[string]interface{}{"asset_id": propInt("Only this machine"), "unjustified": propBool("Only the stops to justify")}))},
		{Name: "justify_downtime", Description: "Give a stop its reason from the organization's reason tree (list_downtime_reasons).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"event_id": propInt("The stop"), "reason_id": propInt("The reason"),
				"comment": propStr("Comment")}, []string{"event_id", "reason_id"})},
		{Name: "get_downtime_pareto", Description: "Pareto of the stops over a period, grouped by reason, machine, shift, category (planned/unplanned) " +
			"or OEE loss, with counts, minutes, shares, the unjustified total; plus MTBF/MTTR of the period.",
			InputSchema: jsonSchema(period(map[string]interface{}{"group_by": propStr("reason (default), machine, shift, category or loss"),
				"asset_id": propInt("Only this machine")}))},
		{Name: "list_downtime_reasons", Description: "The organization's downtime reason tree: code, name, parent, category (planned/unplanned), OEE loss.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "list_quality_characteristics", Description: "SPC characteristics (module quality): chart (X̄-R, X̄-S, I-MR, p, np, c), subgroup size, " +
			"sampling (manual or from a tag), specification limits, control limits from the baseline.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "get_spc_chart", Description: "A characteristic's control chart: each subgroup's point with its limits and the Nelson/Western Electric " +
			"rules it broke, and the capability (Cp, Cpk, Pp, Ppk).",
			InputSchema: jsonSchemaRequired(period(map[string]interface{}{"characteristic_id": propInt("The characteristic")}), []string{"characteristic_id"})},
		{Name: "add_quality_sample", Description: "Record a subgroup of a characteristic: values (X̄ and I-MR charts) or sample_size and defects " +
			"(p, np, c). A broken rule raises the characteristic's alarm.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"characteristic_id": propInt("The characteristic"),
				"values": propAny("Array of measured values"), "sample_size": propInt("Units inspected"), "defects": propAny("Defective units or defects")},
				[]string{"characteristic_id"})},
		{Name: "get_lot_trace", Description: "Lot genealogy (module traceability): forward, where a lot went (orders that consumed it, lots they made); " +
			"backward, what a lot is made of. Each order comes with its machine's process values over its run.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"lot": propStr("Lot id or lot code"),
				"direction": propStr("forward (default) or backward")}, []string{"lot"})},
	}, append(mesOperationTools(), mesLotTools()...)...)
}

func (s *mcpServer) mesTool(name string, args map[string]interface{}) (string, bool, error) {
	for _, tool := range []func(string, map[string]interface{}) (string, bool, error){
		s.mesOrderTool, s.mesOperationTool, s.mesDowntimeTool, s.mesQualityTool, s.mesTraceTool, s.mesLotTool,
	} {
		if out, ok, err := tool(name, args); ok {
			return out, true, err
		}
	}
	return "", false, nil
}

// mesPeriod copies from and to into a query, checked.
func mesPeriod(args map[string]interface{}, q url.Values) error {
	for _, k := range []string{"from", "to"} {
		v := strings.TrimSpace(strArg(args, k))
		if v == "" {
			continue
		}
		if _, err := time.Parse(time.RFC3339, v); err != nil {
			if _, err := time.Parse("2006-01-02", v); err != nil {
				return fmt.Errorf("%s: RFC3339 or YYYY-MM-DD", k)
			}
		}
		q.Set(k, v)
	}
	return nil
}

func (s *mcpServer) mesOrderTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_production_orders":
		q := url.Values{}
		if v := strArg(args, "status"); v != "" {
			q.Set("status", v)
		}
		if id := intArg(args, "asset_id"); id > 0 {
			q.Set("asset_id", strconv.Itoa(id))
		}
		if v := strArg(args, "q"); v != "" {
			q.Set("q", v)
		}
		addCustomFilters(args, q)
		out, err := s.toolGet("/api/production-orders?" + q.Encode())
		return out, true, err
	case "create_production_order":
		out, err := s.toolPost("/api/production-orders", pick(args, "code", "item", "quantity", "asset_id", "total_tag_id",
			"good_tag_id", "scrap_tag_id", "ideal_cycle_s", "custom"))
		return out, true, err
	case "get_production_order", "set_production_order_status", "add_order_quantity":
		id, err := needID(args, "order_id")
		if err != nil {
			return "", true, err
		}
		var out string
		switch name {
		case "get_production_order":
			out, err = s.toolGet(fmt.Sprintf("/api/production-orders/%d", id))
		case "set_production_order_status":
			out, err = s.toolPost(fmt.Sprintf("/api/production-orders/%d/actions", id), pick(args, "action", "reason"))
		default:
			out, err = s.toolPost(fmt.Sprintf("/api/production-orders/%d/quantities", id), pick(args, "good", "scrap", "reason", "client_id"))
		}
		return out, true, err
	}
	return "", false, nil
}

func (s *mcpServer) mesDowntimeTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_downtime", "get_downtime_pareto":
		q := url.Values{}
		if err := mesPeriod(args, q); err != nil {
			return "", true, err
		}
		if id := intArg(args, "asset_id"); id > 0 {
			q.Set("asset_id", strconv.Itoa(id))
		}
		if name == "list_downtime" {
			if boolArg(args, "unjustified") {
				q.Set("unjustified", "true")
			}
			out, err := s.toolGet("/api/downtime/events?" + q.Encode())
			return out, true, err
		}
		if v := strArg(args, "group_by"); v != "" {
			q.Set("group_by", v)
		}
		pareto, err := s.toolGet("/api/downtime/pareto?" + q.Encode())
		if err != nil {
			return "", true, err
		}
		rel, err := s.toolGet("/api/downtime/reliability?" + q.Encode())
		if err != nil {
			return "", true, err
		}
		return "Pareto:\n" + pareto + "\n\nMTBF/MTTR:\n" + rel, true, nil
	case "justify_downtime":
		id, err := needID(args, "event_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPut(fmt.Sprintf("/api/downtime/events/%d/justify", id), pick(args, "reason_id", "comment"))
		return out, true, err
	case "list_downtime_reasons":
		out, err := s.toolGet("/api/downtime/reasons")
		return out, true, err
	}
	return "", false, nil
}

func (s *mcpServer) mesQualityTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_quality_characteristics":
		out, err := s.toolGet("/api/quality/characteristics")
		return out, true, err
	case "get_spc_chart", "add_quality_sample":
		id, err := needID(args, "characteristic_id")
		if err != nil {
			return "", true, err
		}
		if name == "add_quality_sample" {
			out, perr := s.toolPost(fmt.Sprintf("/api/quality/characteristics/%d/samples", id), pick(args, "values", "sample_size", "defects"))
			return out, true, perr
		}
		q := url.Values{}
		if err = mesPeriod(args, q); err != nil {
			return "", true, err
		}
		out, err := s.toolGet(fmt.Sprintf("/api/quality/characteristics/%d/chart?%s", id, q.Encode()))
		return out, true, err
	}
	return "", false, nil
}

func (s *mcpServer) mesTraceTool(name string, args map[string]interface{}) (string, bool, error) {
	if name != "get_lot_trace" {
		return "", false, nil
	}
	id, err := s.lotArg(args)
	if err != nil {
		return "", true, err
	}
	dir := strArg(args, "direction")
	if dir == "" {
		dir = "forward"
	}
	out, err := s.toolGet("/api/traceability/lots/" + id + "/trace?direction=" + url.QueryEscape(dir))
	return out, true, err
}

// lotByCode reads a lot id, or finds the lot by its code.
func (s *mcpServer) lotByCode(lot string) (string, error) {
	if _, err := strconv.Atoi(lot); err == nil {
		return lot, nil
	}
	var list []struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	if err := s.client.Get("/api/traceability/lots?q="+url.QueryEscape(lot), &list); err != nil {
		return "", err
	}
	for _, l := range list {
		if l.Code == lot {
			return strconv.FormatInt(l.ID, 10), nil
		}
	}
	return "", fmt.Errorf("no lot %q", lot)
}
