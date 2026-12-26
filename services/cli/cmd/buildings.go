package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// Advanced buildings: HVAC fault detection (openedge fdd), the booked
// resources (openedge resources, in resources.go) and the CMMS (openedge
// cmms). A command of a module the organization switched off fails with
// "module … is switched off".

var (
	bldStatus, bldFrom, bldTo, bldAssignee, bldNotes, bldTitle, bldPriority, bldTemplate, bldRoles string
	bldEquipment, bldAsset, bldPart, bldAlarm                                                      int
	bldMine, bldForce                                                                              bool
	bldHours, bldReplayHours, bldQty, bldNominal, bldFan                                           float64
)

// getPrint GETs a path and prints the JSON.
func getPrint(path string) error {
	raw, err := GetClient().RawGet(path)
	if err != nil {
		return err
	}
	fmt.Println(prettyJSON(raw))
	return nil
}

// postPrint POSTs a body and prints the JSON answer.
func postPrint(path string, body interface{}) error {
	raw, err := GetClient().RawPost(path, body)
	if err != nil {
		return err
	}
	fmt.Println(prettyJSON(raw))
	return nil
}

// putPrint PUTs a body and prints the JSON answer.
func putPrint(path string, body interface{}) error {
	raw, err := rawPut(path, body)
	if err != nil {
		return err
	}
	fmt.Println(prettyJSON(raw))
	return nil
}

// bldPeriodFlags gives a command its --from and --to.
func bldPeriodFlags(c *cobra.Command) {
	c.Flags().StringVar(&bldFrom, "from", "", "start, RFC 3339 or YYYY-MM-DD (midnight UTC)")
	c.Flags().StringVar(&bldTo, "to", "", "end, RFC 3339 or YYYY-MM-DD (midnight UTC)")
}

// bldPeriod is ?from=&to= from the flags, with the other keys and values
// given.
func bldPeriod(more ...string) string {
	q := url.Values{}
	kv := append([]string{"from", bldFrom, "to", bldTo}, more...)
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			q.Set(kv[i], kv[i+1])
		}
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// ---- fdd ---------------------------------------------------------------------

var fddCmd = &cobra.Command{Use: "fdd", Short: "HVAC fault detection: rules, units, faults by cost"}

var fddRulesCmd = &cobra.Command{
	Use: "rules", Short: "The rule library: per template, severity, persistence, parameters, recommended action",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/fdd/rules") },
}

var fddTemplatesCmd = &cobra.Command{
	Use: "templates", Short: "The templates (ahu, fcu, vav, chiller, boiler, zone_group) with their roles and rules",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/fdd/templates") },
}

var fddEquipmentCmd = &cobra.Command{
	Use: "equipment [id]", Short: "The units the rules watch (with an id: its bindings, rules and model)", Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			return getPrint("/api/fdd/equipment/" + args[0])
		}
		raw, err := GetClient().RawGet("/api/fdd/equipment")
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID       int     `json:"id"`
			Name     string  `json:"name"`
			Template string  `json:"template"`
			Faults   int     `json:"active_faults"`
			Cost     float64 `json:"cost_per_hour"`
			Enabled  bool    `json:"enabled"`
		}
		_ = json.Unmarshal(raw, &list)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tNAME\tTEMPLATE\tACTIVE FAULTS\t€/h\tENABLED"+ColorReset)
		for _, e := range list {
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%d\t%.2f\t%v\n", e.ID, e.Name, e.Template, e.Faults, e.Cost, e.Enabled)
		}
		return w.Flush()
	},
}

var fddCreateCmd = &cobra.Command{
	Use:     "create <name>",
	Short:   "Watch a unit: its template and its roles bound to tags",
	Example: `  openedge fdd create "UTA 1" --template ahu --roles supply_fan=12,supply_temp=13,heating_valve=14,cooling_valve=15 --nominal-kw 40 --fan-kw 5`,
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		roles := map[string]int{}
		for _, kv := range strings.Split(bldRoles, ",") {
			if kv = strings.TrimSpace(kv); kv == "" {
				continue
			}
			k, v, ok := strings.Cut(kv, "=")
			id, err := strconv.Atoi(v)
			if !ok || err != nil {
				return fmt.Errorf("--roles is role=tag_id,…")
			}
			roles[strings.TrimSpace(k)] = id
		}
		body := map[string]interface{}{"name": args[0], "template": bldTemplate, "roles": roles, "nominal_kw": bldNominal, "fan_kw": bldFan}
		if bldAsset > 0 {
			body["asset_id"] = bldAsset
		}
		return postPrint("/api/fdd/equipment", body)
	},
}

var fddFaultsCmd = &cobra.Command{
	Use: "faults [id]", Short: "Faults: the active ones by hourly cost, highest first (with an id: one with its evidence)",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			return getPrint("/api/fdd/faults/" + args[0])
		}
		q := url.Values{}
		if bldStatus != "" {
			q.Set("status", bldStatus)
		}
		if bldEquipment > 0 {
			q.Set("equipment_id", strconv.Itoa(bldEquipment))
		}
		raw, err := GetClient().RawGet("/api/fdd/faults?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var out struct {
			Faults []struct {
				ID        int64   `json:"id"`
				Equipment string  `json:"equipment"`
				Name      string  `json:"name_it"`
				Severity  string  `json:"severity"`
				Status    string  `json:"status"`
				Cost      float64 `json:"cost_per_hour"`
				Started   string  `json:"started_at"`
				WO        *int64  `json:"work_order_id"`
			} `json:"faults"`
			Total float64 `json:"active_cost_per_hour"`
		}
		_ = json.Unmarshal(raw, &out)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tUNIT\tFAULT\tSEVERITY\tSTATUS\t€/h\tSINCE\tWORK ORDER"+ColorReset)
		for _, f := range out.Faults {
			wo := ""
			if f.WO != nil {
				wo = strconv.FormatInt(*f.WO, 10)
			}
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%.2f\t%s\t%s\n", f.ID, f.Equipment, f.Name, f.Severity, f.Status, f.Cost, f.Started, wo)
		}
		_ = w.Flush()
		fmt.Printf("Active faults cost %.2f €/h\n", out.Total)
		return nil
	},
}

var fddWorkOrderCmd = &cobra.Command{
	Use: "work-order <fault-id>", Short: "Open the fault's work order in the CMMS (module cmms)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{}
		if bldAssignee != "" {
			body["assignee"] = bldAssignee
		}
		return postPrint("/api/fdd/faults/"+args[0]+"/work-order", body)
	},
}

var fddReplayCmd = &cobra.Command{
	Use: "replay <equipment-id>", Short: "Judge a unit's rules on its history, as the engine would have (nothing stored)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/fdd/equipment/"+args[0]+"/replay", map[string]interface{}{"hours": bldReplayHours})
	},
}

var fddLearnCmd = &cobra.Command{
	Use: "learn <equipment-id>", Short: "Retrain a unit's model of normal behavior on its history and judge it now", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/fdd/equipment/"+args[0]+"/learn", map[string]interface{}{})
	},
}

// ---- cmms --------------------------------------------------------------------

var cmmsCmd = &cobra.Command{Use: "cmms", Short: "Maintenance: work orders, assets, spare parts, plans, KPIs"}

var cmmsListCmd = &cobra.Command{
	Use: "work-orders [id]", Short: "Work orders, active first by priority (--mine: assigned to me); with an id: one in full",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			return getPrint("/api/cmms/work-orders/" + args[0])
		}
		q := url.Values{}
		if bldStatus != "" {
			q.Set("status", bldStatus)
		}
		if bldMine {
			q.Set("mine", "1")
		}
		if bldAsset > 0 {
			q.Set("asset_id", strconv.Itoa(bldAsset))
		}
		raw, err := GetClient().RawGet("/api/cmms/work-orders?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID       int64   `json:"id"`
			Number   string  `json:"number"`
			Title    string  `json:"title"`
			Asset    string  `json:"asset"`
			Priority string  `json:"priority"`
			Status   string  `json:"status"`
			Assignee string  `json:"assignee"`
			Source   string  `json:"source"`
			Cost     float64 `json:"total_cost"`
		}
		_ = json.Unmarshal(raw, &list)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tNUMBER\tTITLE\tASSET\tPRIORITY\tSTATUS\tASSIGNEE\tSOURCE\t€"+ColorReset)
		for _, x := range list {
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%.2f\n", x.ID, x.Number, x.Title, x.Asset, x.Priority, x.Status,
				x.Assignee, x.Source, x.Cost)
		}
		return w.Flush()
	},
}

var cmmsCreateCmd = &cobra.Command{
	Use: "create", Short: "Open a work order by hand, or from an alarm (--alarm)",
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"title": bldTitle, "priority": bldPriority, "assignee": bldAssignee}
		if bldAsset > 0 {
			body["asset_id"] = bldAsset
		}
		if bldAlarm > 0 {
			body["source"], body["source_ref"] = "alarm", bldAlarm
		} else if bldTitle == "" {
			return fmt.Errorf("--title is required (or --alarm)")
		}
		return postPrint("/api/cmms/work-orders", body)
	},
}

func cmmsActionCmd(action, short string) *cobra.Command {
	return &cobra.Command{
		Use: action + " <work-order-id>", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return postPrint("/api/cmms/work-orders/"+args[0]+"/actions", map[string]interface{}{"action": action,
				"assignee": bldAssignee, "notes": bldNotes})
		},
	}
}

var cmmsCheckCmd = &cobra.Command{
	Use: "check <work-order-id> <item-id>", Short: "Tick a checklist step (--notes for a note)", Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return putPrint("/api/cmms/work-orders/"+args[0]+"/checklist/"+args[1], map[string]interface{}{"done": true, "note": bldNotes})
	},
}

var cmmsPartCmd = &cobra.Command{
	Use: "part <work-order-id>", Short: "Record a spare part used (--part, --qty): it leaves the stock", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/cmms/work-orders/"+args[0]+"/parts", map[string]interface{}{"part_id": bldPart, "qty": bldQty, "force": bldForce})
	},
}

var cmmsLaborCmd = &cobra.Command{
	Use: "labor <work-order-id>", Short: "Record hours spent (--hours, --notes)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/cmms/work-orders/"+args[0]+"/labor", map[string]interface{}{"hours": bldHours, "note": bldNotes})
	},
}

var cmmsPhotoCmd = &cobra.Command{
	Use: "photo <work-order-id> <file>", Short: "Attach a photo (JPEG, PNG, WebP, HEIC; size limited)", Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, err := mw.CreateFormFile("photo", filepath.Base(args[1]))
		if err != nil {
			return err
		}
		_, _ = fw.Write(data)
		_ = mw.Close()
		raw, err := GetClient().Do("POST", "/api/cmms/work-orders/"+args[0]+"/photos", buf.Bytes(), mw.FormDataContentType())
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var cmmsAssetsCmd = &cobra.Command{
	Use: "assets", Short: "The asset registry",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/cmms/assets") },
}

var cmmsPartsCmd = &cobra.Command{
	Use: "parts", Short: "Spare parts and their stock",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/cmms/parts") },
}

var cmmsPlansCmd = &cobra.Command{
	Use: "plans", Short: "Maintenance plans (calendar, run hours, cycles) and where each stands",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/cmms/plans") },
}

var cmmsKPIsCmd = &cobra.Command{
	Use: "kpis", Short: "Work orders, backlog, costs, MTBF and MTTR per asset (default the last 30 days)",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/cmms/kpis" + bldPeriod()) },
}

func init() {
	fddFaultsCmd.Flags().StringVar(&bldStatus, "status", "", "active or cleared")
	fddFaultsCmd.Flags().IntVar(&bldEquipment, "equipment", 0, "only this unit")
	f := fddCreateCmd.Flags()
	f.StringVar(&bldTemplate, "template", "ahu", "ahu, fcu, vav, chiller, boiler or zone_group")
	f.StringVar(&bldRoles, "roles", "", "role=tag_id,… (openedge fdd templates lists the roles)")
	f.Float64Var(&bldNominal, "nominal-kw", 0, "nominal power, kW (for the cost of a fault)")
	f.Float64Var(&bldFan, "fan-kw", 0, "fans' power, kW")
	f.IntVar(&bldAsset, "machine", 0, "the machine it is (for the namespace)")
	fddWorkOrderCmd.Flags().StringVar(&bldAssignee, "assignee", "", "technician")
	fddReplayCmd.Flags().Float64Var(&bldReplayHours, "hours", 24, "how far back (at most 168)")
	fddCmd.AddCommand(fddRulesCmd, fddTemplatesCmd, fddEquipmentCmd, fddCreateCmd, fddFaultsCmd, fddWorkOrderCmd, fddReplayCmd, fddLearnCmd)

	cmmsListCmd.Flags().StringVar(&bldStatus, "status", "", "states, comma-separated")
	cmmsListCmd.Flags().BoolVar(&bldMine, "mine", false, "only those assigned to me")
	cmmsListCmd.Flags().IntVar(&bldAsset, "asset", 0, "only this asset")
	cf := cmmsCreateCmd.Flags()
	cf.StringVar(&bldTitle, "title", "", "title")
	cf.StringVar(&bldPriority, "priority", "medium", "low, medium, high or urgent")
	cf.StringVar(&bldAssignee, "assignee", "", "technician")
	cf.IntVar(&bldAsset, "asset", 0, "asset id")
	cf.IntVar(&bldAlarm, "alarm", 0, "open it from this alarm")
	cmmsPartCmd.Flags().IntVar(&bldPart, "part", 0, "part id")
	cmmsPartCmd.Flags().Float64Var(&bldQty, "qty", 1, "quantity")
	cmmsPartCmd.Flags().BoolVar(&bldForce, "force", false, "even beyond the recorded stock")
	bldPeriodFlags(cmmsKPIsCmd)
	cmmsLaborCmd.Flags().Float64Var(&bldHours, "hours", 0, "hours")
	cmmsLaborCmd.Flags().StringVar(&bldNotes, "notes", "", "note")
	cmmsCheckCmd.Flags().StringVar(&bldNotes, "notes", "", "note")
	cmmsCmd.AddCommand(cmmsListCmd, cmmsCreateCmd, cmmsCheckCmd, cmmsPartCmd, cmmsLaborCmd, cmmsPhotoCmd, cmmsAssetsCmd, cmmsPartsCmd,
		cmmsPlansCmd, cmmsKPIsCmd)
	for _, a := range []struct{ action, short string }{{"assign", "Assign a work order (--assignee)"}, {"start", "Start working on it"},
		{"hold", "Put it on hold (--notes)"}, {"resume", "Resume it"}, {"complete", "Complete it (--notes): every checklist step done"},
		{"close", "Close a completed work order"}, {"reopen", "Reopen a completed work order"}, {"cancel", "Cancel it"}} {
		c := cmmsActionCmd(a.action, a.short)
		c.Flags().StringVar(&bldAssignee, "assignee", "", "technician")
		c.Flags().StringVar(&bldNotes, "notes", "", "notes")
		cmmsCmd.AddCommand(c)
	}
	// An error of the API (a module switched off, a 409) is said once, by
	// Execute: no usage, no second "Error:".
	var quiet func(c *cobra.Command)
	quiet = func(c *cobra.Command) {
		c.SilenceUsage, c.SilenceErrors = true, true
		for _, s := range c.Commands() {
			quiet(s)
		}
	}
	for _, c := range []*cobra.Command{fddCmd, bookedResourcesCommand(), cmmsCmd} {
		quiet(c)
		rootCmd.AddCommand(c)
	}
}
