package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// ISA-88 batch control (docs/modules/BATCH.md): master recipes with their versions,
// batches with their commands, confirmations, materials and record. A
// signature the organization requires (approval, release…) is made in the
// web UI: the CLI and the MCP server never sign.

var (
	batchStatus, batchReason, batchCode, batchComment, batchLot, batchPhase, batchSeverity string
	batchRecipe, batchVersion, batchOrder, batchLotID                                      int
	batchSize, batchQty                                                                    float64
	batchParams, batchUnits, batchValues                                                   []string
	batchLang, batchOut                                                                    string
)

var batchCmd = &cobra.Command{
	Use:   "batch",
	Short: "ISA-88 batches: master recipes, batches, commands, electronic batch record",
}

var batchRecipesCmd = &cobra.Command{Use: "recipes", Short: "Master recipes and their versions"}

var batchRecipesListCmd = &cobra.Command{
	Use:   "list",
	Short: "The master recipes with their approved and latest versions",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/batch-recipes")
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID       int    `json:"id"`
			Code     string `json:"code"`
			Name     string `json:"name"`
			Product  string `json:"product"`
			Approved *struct {
				Version int `json:"version"`
			} `json:"approved"`
			Latest *struct {
				Version int    `json:"version"`
				Status  string `json:"status"`
			} `json:"latest"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tCODE\tNAME\tPRODUCT\tAPPROVED\tLATEST"+ColorReset)
		for _, r := range list {
			app, lat := "-", "-"
			if r.Approved != nil {
				app = "v" + strconv.Itoa(r.Approved.Version)
			}
			if r.Latest != nil {
				lat = fmt.Sprintf("v%d %s", r.Latest.Version, r.Latest.Status)
			}
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Code, r.Name, r.Product, app, lat)
		}
		return w.Flush()
	},
}

var batchRecipesShowCmd = &cobra.Command{
	Use:   "show <recipe-id> [version]",
	Short: "A recipe's versions and history, or one version's procedure",
	Args:  cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/api/batch-recipes/" + args[0]
		if len(args) == 2 {
			path += "/versions/" + args[1]
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var batchRecipesDiffCmd = &cobra.Command{
	Use:   "diff <recipe-id> <version-a> <version-b>",
	Short: "What changed between two versions of a recipe",
	Args:  cobra.ExactArgs(3),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet(fmt.Sprintf("/api/batch-recipes/%s/compare?a=%s&b=%s", args[0], url.QueryEscape(args[1]), url.QueryEscape(args[2])))
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var out struct {
			Changes []struct {
				Path string      `json:"path"`
				Kind string      `json:"kind"`
				From interface{} `json:"from"`
				To   interface{} `json:"to"`
			} `json:"changes"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return err
		}
		if len(out.Changes) == 0 {
			fmt.Println("no difference")
		}
		for _, c := range out.Changes {
			switch c.Kind {
			case "added":
				fmt.Printf("+ %s: %v\n", c.Path, c.To)
			case "removed":
				fmt.Printf("- %s: %v\n", c.Path, c.From)
			default:
				fmt.Printf("~ %s: %v → %v\n", c.Path, c.From, c.To)
			}
		}
		return nil
	},
}

func batchVersionActionCmd(action, short string) *cobra.Command { //nolint:dupl // the shape of every action command of the CLI
	c := &cobra.Command{
		Use:   action + " <recipe-id> <version>",
		Short: short,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var out struct {
				Version int    `json:"version"`
				Status  string `json:"status"`
			}
			if err := GetClient().Post("/api/batch-recipes/"+args[0]+"/versions/"+args[1]+"/actions",
				map[string]interface{}{"action": action, "comment": batchComment}, &out); err != nil {
				return err
			}
			PrintSuccess("version %d: %s", out.Version, out.Status)
			return nil
		},
	}
	c.Flags().StringVar(&batchComment, "comment", "", "a note (required to send back to draft)")
	return c
}

var batchListCmd = &cobra.Command{
	Use:   "list",
	Short: "The batches, the active ones first",
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{}
		if batchStatus != "" {
			q.Set("status", batchStatus)
		}
		if batchRecipe > 0 {
			q.Set("recipe_id", strconv.Itoa(batchRecipe))
		}
		raw, err := GetClient().RawGet("/api/batches?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID         int64             `json:"id"`
			Code       string            `json:"code"`
			Recipe     string            `json:"recipe_code"`
			Version    int               `json:"version"`
			Status     string            `json:"status"`
			Size       float64           `json:"size"`
			UOM        string            `json:"uom"`
			Units      map[string]string `json:"unit_names"`
			Progress   float64           `json:"progress"`
			Deviations int               `json:"open_deviations"`
			Prompts    int               `json:"prompts"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tCODE\tRECIPE\tSTATUS\tSIZE\tUNITS\tPROGRESS\tDEVIATIONS\tPROMPTS"+ColorReset)
		for _, b := range list {
			var units []string
			for _, n := range b.Units {
				units = append(units, n)
			}
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s v%d\t%s\t%g %s\t%s\t%.0f%%\t%d\t%d\n", b.ID, b.Code, b.Recipe, b.Version, b.Status, b.Size, b.UOM,
				strings.Join(units, ","), b.Progress, b.Deviations, b.Prompts)
		}
		return w.Flush()
	},
}

var batchShowCmd = &cobra.Command{
	Use:   "show <batch-id>",
	Short: "A batch: its phases, formula, materials and deviations",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/batches/" + args[0])
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var b struct {
			Code    string `json:"code"`
			Status  string `json:"status"`
			Recipe  string `json:"recipe_code"`
			Version int    `json:"version"`
			Phases  []struct {
				Seq     int    `json:"seq"`
				Key     string `json:"key"`
				Name    string `json:"name"`
				UP      string `json:"up_name"`
				Op      string `json:"op_name"`
				State   string `json:"state"`
				Unit    string `json:"asset_name"`
				Waiting bool   `json:"waiting"`
			} `json:"phases"`
			Deviations []struct {
				ID          int64  `json:"id"`
				Severity    string `json:"severity"`
				Description string `json:"description"`
				Status      string `json:"status"`
			} `json:"deviations"`
		}
		if err := json.Unmarshal(raw, &b); err != nil {
			return err
		}
		fmt.Printf("%s%s%s  %s v%d  %s\n\n", ColorBold, b.Code, ColorReset, b.Recipe, b.Version, b.Status)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"#\tPHASE\tKEY\tUNIT\tSTATE"+ColorReset)
		for _, p := range b.Phases {
			st := p.State
			if p.Waiting {
				st += " (waiting for the operator)"
			}
			_, _ = fmt.Fprintf(w, "%d\t%s / %s / %s\t%s\t%s\t%s\n", p.Seq, p.UP, p.Op, p.Name, p.Key, p.Unit, st)
		}
		_ = w.Flush()
		for _, d := range b.Deviations {
			fmt.Printf("deviation %d [%s, %s]: %s\n", d.ID, d.Severity, d.Status, d.Description)
		}
		return nil
	},
}

func keyValues(list []string) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range list {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("%q: key=value", kv)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}

var batchCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a batch of a recipe's approved version",
	RunE: func(cmd *cobra.Command, args []string) error {
		params, err := keyValues(batchParams)
		if err != nil {
			return err
		}
		unitKV, err := keyValues(batchUnits)
		if err != nil {
			return err
		}
		units := map[string]int{}
		for k, v := range unitKV {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("--unit %s=%s: a machine id", k, v)
			}
			units[k] = n
		}
		body := map[string]interface{}{"recipe_id": batchRecipe, "code": batchCode, "parameters": params, "units": units}
		if batchVersion > 0 {
			body["version"] = batchVersion
		}
		if batchSize > 0 {
			body["size"] = batchSize
		}
		if batchOrder > 0 {
			body["order_id"] = batchOrder
		}
		var out struct {
			ID   int64  `json:"id"`
			Code string `json:"code"`
		}
		if err := GetClient().Post("/api/batches", body, &out); err != nil {
			return err
		}
		PrintSuccess("batch %s created (id %d)", out.Code, out.ID)
		return nil
	},
}

func batchCommandCmd(command, short string) *cobra.Command {
	c := &cobra.Command{
		Use:   command + " <batch-id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var out struct {
				Code   string `json:"code"`
				Status string `json:"status"`
			}
			if err := GetClient().Post("/api/batches/"+args[0]+"/commands", map[string]interface{}{"command": command, "reason": batchReason}, &out); err != nil {
				return err
			}
			PrintSuccess("batch %s: %s", out.Code, out.Status)
			return nil
		},
	}
	c.Flags().StringVar(&batchReason, "reason", "", "why (in the batch record)")
	return c
}

var batchConfirmCmd = &cobra.Command{
	Use:   "confirm <batch-id> <phase-key>",
	Short: "Confirm a phase waiting for the operator, with the values it records",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		values, err := keyValues(batchValues)
		if err != nil {
			return err
		}
		var out struct {
			Status string `json:"status"`
		}
		if err := GetClient().Post("/api/batches/"+args[0]+"/phases/"+url.PathEscape(args[1])+"/confirm",
			map[string]interface{}{"values": values, "comment": batchComment}, &out); err != nil {
			return err
		}
		PrintSuccess("phase %s confirmed (batch %s)", args[1], out.Status)
		return nil
	},
}

var batchMaterialCmd = &cobra.Command{
	Use:   "material <batch-id> <material-key>",
	Short: "Record a lot consumed (input) or produced (output) by the batch",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"material": args[1], "quantity": batchQty, "lot_code": batchLot, "phase": batchPhase}
		if batchLotID > 0 {
			body["lot_id"] = batchLotID
		}
		var out interface{}
		if err := GetClient().Post("/api/batches/"+args[0]+"/materials", body, &out); err != nil {
			return err
		}
		PrintSuccess("%g of %s recorded", batchQty, args[1])
		return nil
	},
}

var batchDeviationCmd = &cobra.Command{
	Use:   "deviation <batch-id> <description>",
	Short: "Report a deviation on a batch",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var out struct {
			ID int64 `json:"id"`
		}
		if err := GetClient().Post("/api/batches/"+args[0]+"/deviations",
			map[string]interface{}{"description": args[1], "severity": batchSeverity, "phase": batchPhase}, &out); err != nil {
			return err
		}
		PrintSuccess("deviation %d recorded", out.ID)
		return nil
	},
}

var batchRecordCmd = &cobra.Command{
	Use:   "record <batch-id>",
	Short: "The electronic batch record: every event with its hash, and the chain verified",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/batches/" + args[0] + "/record")
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var r struct {
			Events []struct {
				Seq   int                    `json:"seq"`
				Kind  string                 `json:"kind"`
				Phase string                 `json:"phase_key"`
				By    string                 `json:"by"`
				At    string                 `json:"at"`
				Data  map[string]interface{} `json:"data"`
				Hash  string                 `json:"hash"`
			} `json:"events"`
			Verification struct {
				OK       bool   `json:"ok"`
				BrokenAt int    `json:"broken_at"`
				Reason   string `json:"reason"`
				Head     string `json:"head"`
			} `json:"verification"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"#\tAT\tEVENT\tPHASE\tBY\tHASH"+ColorReset)
		for _, e := range r.Events {
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s…\n", e.Seq, e.At, e.Kind, e.Phase, e.By, e.Hash[:12])
		}
		_ = w.Flush()
		if !r.Verification.OK {
			fmt.Printf("%sthe record is NOT intact from event %d: %s%s\n", ColorRed, r.Verification.BrokenAt, r.Verification.Reason, ColorReset)
			os.Exit(3)
		}
		PrintSuccess("the record is intact: %d events, head %s", len(r.Events), r.Verification.Head)
		return nil
	},
}

var batchReportCmd = &cobra.Command{
	Use:   "report <batch-id>",
	Short: "Download the batch record as a PDF",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/batches/" + args[0] + "/report.pdf?lang=" + url.QueryEscape(batchLang))
		if err != nil {
			return err
		}
		out := batchOut
		if out == "" {
			out = "batch-record-" + args[0] + ".pdf"
		}
		if err := os.WriteFile(out, raw, 0o600); err != nil {
			return err
		}
		PrintSuccess("%s (%d bytes)", out, len(raw))
		return nil
	},
}

func init() {
	batchListCmd.Flags().StringVar(&batchStatus, "status", "", "states, comma-separated (running,held…)")
	batchListCmd.Flags().IntVar(&batchRecipe, "recipe", 0, "only this recipe")
	batchCreateCmd.Flags().IntVar(&batchRecipe, "recipe", 0, "the master recipe (id)")
	batchCreateCmd.Flags().IntVar(&batchVersion, "version", 0, "its version (default: the approved one)")
	batchCreateCmd.Flags().StringVar(&batchCode, "code", "", "the batch code (default: recipe-date-number)")
	batchCreateCmd.Flags().Float64Var(&batchSize, "size", 0, "the batch size (default: the recipe's)")
	batchCreateCmd.Flags().IntVar(&batchOrder, "order", 0, "the production order it makes (default: a new one)")
	batchCreateCmd.Flags().StringSliceVar(&batchParams, "param", nil, "a formula value, key=value (repeat)")
	batchCreateCmd.Flags().StringSliceVar(&batchUnits, "unit", nil, "the unit of a unit procedure, key=machine-id (repeat)")
	_ = batchCreateCmd.MarkFlagRequired("recipe")
	batchConfirmCmd.Flags().StringSliceVar(&batchValues, "value", nil, "a value recorded, key=value (repeat)")
	batchConfirmCmd.Flags().StringVar(&batchComment, "comment", "", "a note")
	batchMaterialCmd.Flags().Float64Var(&batchQty, "qty", 0, "the quantity")
	batchMaterialCmd.Flags().StringVar(&batchLot, "lot", "", "the lot code")
	batchMaterialCmd.Flags().IntVar(&batchLotID, "lot-id", 0, "the lot id")
	batchMaterialCmd.Flags().StringVar(&batchPhase, "phase", "", "the phase it belongs to")
	batchDeviationCmd.Flags().StringVar(&batchSeverity, "severity", "minor", "minor, major or critical")
	batchDeviationCmd.Flags().StringVar(&batchPhase, "phase", "", "the phase it concerns")
	batchReportCmd.Flags().StringVar(&batchLang, "lang", "it", "it or en")
	batchReportCmd.Flags().StringVarP(&batchOut, "output", "o", "", "the file (default batch-record-<id>.pdf)")
	batchRecipesCmd.AddCommand(batchRecipesListCmd, batchRecipesShowCmd, batchRecipesDiffCmd,
		batchVersionActionCmd("submit", "Submit a draft for review"),
		batchVersionActionCmd("reject", "Send a version in review back to draft"),
		batchVersionActionCmd("approve", "Approve a version in review (a signature, when required, is made in the web UI)"),
		batchVersionActionCmd("obsolete", "Make the approved version obsolete"))
	batchCmd.AddCommand(batchRecipesCmd, batchListCmd, batchShowCmd, batchCreateCmd, batchConfirmCmd, batchMaterialCmd, batchDeviationCmd,
		batchRecordCmd, batchReportCmd,
		batchCommandCmd("start", "Start a batch: its first phases download their parameters"),
		batchCommandCmd("hold", "Hold a batch: its running phases go to their safe state"),
		batchCommandCmd("restart", "Restart a held batch"),
		batchCommandCmd("pause", "Pause a batch: what runs finishes, nothing new starts"),
		batchCommandCmd("resume", "Resume a paused batch"),
		batchCommandCmd("stop", "Stop a batch (an orderly end)"),
		batchCommandCmd("abort", "Abort a batch (its phases write their abort values)"))
	rootCmd.AddCommand(batchCmd)
}

// batchTools are the MCP tools of batch control.
func batchTools() []mcpTool {
	return []mcpTool{
		{Name: "list_batch_recipes", Description: "ISA-88 master recipes (module batch): code, product, the approved version (the one batches run) " +
			"and the latest version with its state (draft, review, approved, obsolete).",
			InputSchema: jsonSchema(map[string]interface{}{"q": propStr("Search code, name or product")})},
		{Name: "get_batch_recipe", Description: "A master recipe: its versions and workflow history, or with version one version's content: " +
			"formula (parameters with unit, default, min, max), materials (articles, quantities), procedure (unit procedures on equipment " +
			"classes, operations, phases with the values they download, their completion and transition conditions) and what keeps a draft from review.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"recipe_id": propInt("The recipe"), "version": propInt("A version number")},
				[]string{"recipe_id"})},
		{Name: "get_batch_recipe_diff", Description: "What changed between two versions of a master recipe: each parameter, material, phase or " +
			"setting added, removed or changed, by its path.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"recipe_id": propInt("The recipe"), "a": propInt("The first version"),
				"b": propInt("The second version")}, []string{"recipe_id", "a", "b"})},
		{Name: "set_batch_recipe_status", Description: "Move a recipe version through its workflow: submit (draft to review), reject (back to " +
			"draft, with a comment), approve (review to approved: the previous approved version becomes obsolete), obsolete. An approval that " +
			"requires an electronic signature is refused here: it is signed by a person in the web UI.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"recipe_id": propInt("The recipe"), "version": propInt("The version"),
				"action": propStr("submit, reject, approve or obsolete"), "comment": propStr("A note (required to reject)")},
				[]string{"recipe_id", "version", "action"})},
		{Name: "list_batches", Description: "Batches (module batch), the active ones first: code, recipe and version, ISA-88 state (idle, running, " +
			"held, paused, stopping, aborting, complete, stopped, aborted), size, units, progress, open deviations, phases waiting for the operator.",
			InputSchema: jsonSchema(map[string]interface{}{"status": propStr("States, comma-separated"), "recipe_id": propInt("Only this recipe"),
				"asset_id": propInt("Only batches on this machine (unit)")})},
		{Name: "get_batch", Description: "A batch: its phases with their state, unit, times and values recorded, its formula values, materials " +
			"planned and recorded with their lots, deviations, and the commands it accepts now.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"batch_id": propInt("The batch")}, []string{"batch_id"})},
		{Name: "create_batch", Description: "Create a batch of a master recipe's approved version: its size, the unit of each unit procedure " +
			"(when its class has more than one), formula values within their limits, and the production order it makes (a new one when none).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"recipe_id": propInt("The recipe"), "code": propStr("Batch code (default generated)"),
				"size": propNum("Batch size"), "order_id": propInt("Production order"), "units": propAny("Unit procedure key → machine id"),
				"parameters": propAny("Formula parameter key → value")}, []string{"recipe_id"})},
		{Name: "send_batch_command", Description: "Give a batch an ISA-88 command: start, hold, restart, pause, resume, stop or abort. The phases " +
			"write their parameters (start), hold and restart values to the PLCs; abort ends the batch. The state machine refuses what the state " +
			"does not allow.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"batch_id": propInt("The batch"), "command": propStr("start, hold, restart, pause, resume, stop or abort"),
				"reason": propStr("Why (kept in the batch record)")}, []string{"batch_id", "command"})},
		{Name: "confirm_batch_phase", Description: "Confirm a phase waiting for the operator, with the values it records (a value out of its " +
			"limits opens a deviation).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"batch_id": propInt("The batch"), "phase": propStr("The phase key"),
				"values": propAny("Value key → value"), "comment": propStr("A note")}, []string{"batch_id", "phase"})},
		{Name: "add_batch_material", Description: "Record a lot consumed (an input of the recipe: the lot must exist, be of the material's " +
			"article and available) or produced (an output: the lot is made when new) by a batch; linked to its order for the genealogy.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"batch_id": propInt("The batch"), "material": propStr("The material key"),
				"lot_code": propStr("The lot code"), "lot_id": propInt("The lot id"), "quantity": propNum("Quantity")}, []string{"batch_id", "material", "quantity"})},
		{Name: "add_batch_deviation", Description: "Report a deviation on a batch (minor, major, critical), optionally on a phase. A batch record " +
			"with an open deviation cannot be released.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"batch_id": propInt("The batch"), "description": propStr("What happened"),
				"severity": propStr("minor, major or critical"), "phase": propStr("The phase key")}, []string{"batch_id", "description"})},
		{Name: "get_batch_record", Description: "The electronic batch record of a batch: every event (creation, commands, states, phases, " +
			"downloads with the driver's acknowledgements, confirmations, deviations, materials, signatures) with its hash, and whether the " +
			"chain is intact.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"batch_id": propInt("The batch")}, []string{"batch_id"})},
		{Name: "list_batch_equipment", Description: "Equipment classes of batch control: each class's tag keys and its units (machines) with " +
			"the tag each key is on them, and the batch busy on each unit.",
			InputSchema: jsonSchema(map[string]interface{}{})},
	}
}

func (s *mcpServer) batchTool(name string, args map[string]interface{}) (string, bool, error) { //nolint:gocyclo // one case per tool
	switch name {
	case "list_batch_recipes":
		q := url.Values{}
		if v := strArg(args, "q"); v != "" {
			q.Set("q", v)
		}
		out, err := s.toolGet("/api/batch-recipes?" + q.Encode())
		return out, true, err
	case "list_batch_equipment":
		out, err := s.toolGet("/api/batch-equipment/classes")
		return out, true, err
	case "list_batches":
		q := url.Values{}
		if v := strArg(args, "status"); v != "" {
			q.Set("status", v)
		}
		for _, k := range []string{"recipe_id", "asset_id"} {
			if id := intArg(args, k); id > 0 {
				q.Set(k, strconv.Itoa(id))
			}
		}
		out, err := s.toolGet("/api/batches?" + q.Encode())
		return out, true, err
	case "create_batch":
		out, err := s.toolPost("/api/batches", pick(args, "recipe_id", "code", "size", "order_id", "units", "parameters"))
		return out, true, err
	case "get_batch_recipe", "get_batch_recipe_diff", "set_batch_recipe_status":
		id, err := needID(args, "recipe_id")
		if err != nil {
			return "", true, err
		}
		var out string
		switch name {
		case "get_batch_recipe":
			path := fmt.Sprintf("/api/batch-recipes/%d", id)
			if v := intArg(args, "version"); v > 0 {
				path += fmt.Sprintf("/versions/%d", v)
			}
			out, err = s.toolGet(path)
		case "get_batch_recipe_diff":
			out, err = s.toolGet(fmt.Sprintf("/api/batch-recipes/%d/compare?a=%d&b=%d", id, intArg(args, "a"), intArg(args, "b")))
		default:
			v, verr := needID(args, "version")
			if verr != nil {
				return "", true, verr
			}
			out, err = s.toolPost(fmt.Sprintf("/api/batch-recipes/%d/versions/%d/actions", id, v), pick(args, "action", "comment"))
		}
		return out, true, err
	case "get_batch", "send_batch_command", "confirm_batch_phase", "add_batch_material", "add_batch_deviation", "get_batch_record":
	default:
		return "", false, nil
	}
	id, err := needID(args, "batch_id")
	if err != nil {
		return "", true, err
	}
	base := fmt.Sprintf("/api/batches/%d", id)
	var out string
	switch name {
	case "get_batch":
		out, err = s.toolGet(base)
	case "get_batch_record":
		out, err = s.toolGet(base + "/record")
	case "send_batch_command":
		out, err = s.toolPost(base+"/commands", pick(args, "command", "reason"))
	case "confirm_batch_phase":
		phase := strArg(args, "phase")
		if phase == "" {
			return "", true, fmt.Errorf("phase is required")
		}
		out, err = s.toolPost(base+"/phases/"+url.PathEscape(phase)+"/confirm", pick(args, "values", "comment"))
	case "add_batch_material":
		out, err = s.toolPost(base+"/materials", pick(args, "material", "lot_code", "lot_id", "quantity", "phase"))
	case "add_batch_deviation":
		out, err = s.toolPost(base+"/deviations", pick(args, "description", "severity", "phase"))
	}
	return out, true, err
}
