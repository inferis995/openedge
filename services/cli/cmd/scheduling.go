package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// Production scheduling (docs/modules/SCHEDULING.md): plans on a Gantt with finite
// capacity. Reading is every member's; running, moving and publishing
// are the administrators' and the organization's planners'.

var (
	schedRule, schedDirection, schedName, schedStart, schedOrder string
	schedMachine, schedLimit                                     int
	schedReplan, schedDry                                        bool
)

var schedCmd = &cobra.Command{
	Use:   "schedule",
	Short: "Production scheduling: plans, the Gantt's moves, publishing, live status",
}

// schedPlanSummary is a plan view cut down for a terminal or an agent:
// the plan, its KPIs, its conflicts and the operations (filtered).
type schedPlanSummary struct {
	Plan      json.RawMessage `json:"plan"`
	KPI       json.RawMessage `json:"kpi"`
	Conflicts []schedConflict `json:"conflicts"`
	Ops       []schedOpLine   `json:"operations"`
	More      int             `json:"more_operations,omitempty"`
}

type schedConflict struct {
	Kind     string   `json:"kind"`
	Severity string   `json:"severity"`
	Keys     []string `json:"keys,omitempty"`
	Message  string   `json:"message"`
}

type schedOpLine struct {
	Key      string `json:"key"`
	Order    string `json:"order"`
	Name     string `json:"operation"`
	Machine  string `json:"machine"`
	MachineI int    `json:"machine_id"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Status   string `json:"status"`
	Pinned   bool   `json:"pinned,omitempty"`
	Late     bool   `json:"late,omitempty"`
}

// summarizePlan reads GET /api/scheduling/plans/:id and keeps the
// operations of a machine or an order, at most limit of them.
func summarizePlan(raw []byte, machine int, order string, limit int) (*schedPlanSummary, error) {
	var v struct {
		Plan      json.RawMessage `json:"plan"`
		KPI       json.RawMessage `json:"kpi"`
		Conflicts []schedConflict `json:"conflicts"`
		Resources []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"resources"`
		Orders []struct {
			ID   int64  `json:"id"`
			Code string `json:"code"`
		} `json:"orders"`
		Ops []struct {
			Key      string     `json:"key"`
			OrderID  int64      `json:"order_id"`
			Name     string     `json:"name"`
			Status   string     `json:"status"`
			Placed   bool       `json:"placed"`
			Resource int        `json:"resource"`
			Start    *time.Time `json:"start"`
			End      *time.Time `json:"end"`
			Pinned   bool       `json:"pinned"`
			Late     bool       `json:"late"`
		} `json:"ops"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	names := map[int]string{}
	for _, r := range v.Resources {
		names[r.ID] = r.Name
	}
	codes := map[int64]string{}
	for _, o := range v.Orders {
		codes[o.ID] = o.Code
	}
	out := &schedPlanSummary{Plan: v.Plan, KPI: v.KPI, Conflicts: v.Conflicts, Ops: []schedOpLine{}}
	sort.SliceStable(v.Ops, func(a, b int) bool {
		x, y := v.Ops[a], v.Ops[b]
		if (x.Start == nil) != (y.Start == nil) {
			return x.Start != nil
		}
		if x.Start != nil && !x.Start.Equal(*y.Start) {
			return x.Start.Before(*y.Start)
		}
		return x.Key < y.Key
	})
	for i := range v.Ops {
		o := &v.Ops[i]
		if machine > 0 && o.Resource != machine {
			continue
		}
		if order != "" && !strings.EqualFold(codes[o.OrderID], order) {
			continue
		}
		if len(out.Ops) >= limit {
			out.More++
			continue
		}
		l := schedOpLine{Key: o.Key, Order: codes[o.OrderID], Name: o.Name, Machine: names[o.Resource], MachineI: o.Resource,
			Status: o.Status, Pinned: o.Pinned, Late: o.Late}
		if o.Start != nil {
			l.Start, l.End = o.Start.Local().Format("2006-01-02 15:04"), o.End.Local().Format("2006-01-02 15:04")
		}
		out.Ops = append(out.Ops, l)
	}
	if len(out.Conflicts) > 50 {
		out.Conflicts = out.Conflicts[:50]
	}
	return out, nil
}

func printPlanSummary(s *schedPlanSummary) error {
	if flagJSON {
		b, _ := json.MarshalIndent(s, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	var p struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
		Rule   string `json:"rule"`
	}
	var k struct {
		Scheduled   int     `json:"scheduled"`
		Unscheduled int     `json:"unscheduled"`
		Orders      int     `json:"orders"`
		Late        int     `json:"late_orders"`
		OnTime      float64 `json:"on_time_pct"`
		Util        float64 `json:"utilization_pct"`
		Setups      int     `json:"setups"`
		SetupH      float64 `json:"setup_h"`
		TardinessH  float64 `json:"tardiness_h"`
	}
	_ = json.Unmarshal(s.Plan, &p)
	_ = json.Unmarshal(s.KPI, &k)
	fmt.Printf("%sPlan %d %q%s  %s, rule %s\n", ColorBold, p.ID, p.Name, ColorReset, p.Status, p.Rule)
	fmt.Printf("operations %d placed, %d not placed · orders %d, late %d (on time %.0f%%, tardiness %.1f h) · utilization %.0f%% · setups %d (%.1f h)\n",
		k.Scheduled, k.Unscheduled, k.Orders, k.Late, k.OnTime, k.TardinessH, k.Util, k.Setups, k.SetupH)
	for _, c := range s.Conflicts {
		if c.Severity == "error" {
			fmt.Printf("%s! %s%s\n", ColorRed, c.Message, ColorReset)
		}
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, ColorBold+"KEY\tORDER\tOPERATION\tMACHINE\tSTART\tEND\tSTATUS"+ColorReset)
	for i := range s.Ops {
		o := &s.Ops[i]
		flags := ""
		if o.Pinned {
			flags += " pinned"
		}
		if o.Late {
			flags += " late"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s%s\n", o.Key, o.Order, o.Name, o.Machine, o.Start, o.End, o.Status, flags)
	}
	if s.More > 0 {
		_, _ = fmt.Fprintf(w, "… %d more (--limit)\n", s.More)
	}
	return w.Flush()
}

var schedListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the plans: the published one, the drafts, the archived",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/scheduling/plans")
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
			Rule   string `json:"rule"`
			Errors int    `json:"errors"`
			KPI    struct {
				Scheduled int     `json:"scheduled"`
				Late      int     `json:"late_orders"`
				Util      float64 `json:"utilization_pct"`
			} `json:"kpi"`
			CreatedAt time.Time `json:"created_at"`
		}
		_ = json.Unmarshal(raw, &list)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tNAME\tSTATUS\tRULE\tOPS\tLATE\tUTIL\tERRORS\tCREATED"+ColorReset)
		for _, p := range list {
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%d\t%d\t%.0f%%\t%d\t%s\n", p.ID, p.Name, p.Status, p.Rule, p.KPI.Scheduled, p.KPI.Late,
				p.KPI.Util, p.Errors, p.CreatedAt.Local().Format("2006-01-02 15:04"))
		}
		return w.Flush()
	},
}

var schedShowCmd = &cobra.Command{
	Use:   "show [plan-id|published]",
	Short: "A plan: KPIs, conflicts and its operations (by start)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id := "published"
		if len(args) == 1 {
			id = args[0]
		}
		raw, err := GetClient().RawGet("/api/scheduling/plans/" + url.PathEscape(id))
		if err != nil {
			return err
		}
		s, err := summarizePlan(raw, schedMachine, schedOrder, schedLimit)
		if err != nil {
			return err
		}
		return printPlanSummary(s)
	},
}

func schedRunBody() map[string]interface{} {
	body := map[string]interface{}{}
	if schedName != "" {
		body["name"] = schedName
	}
	if schedRule != "" {
		body["rule"] = schedRule
	}
	if schedDirection != "" {
		body["direction"] = schedDirection
	}
	return body
}

var schedRunCmd = &cobra.Command{
	Use:   "run",
	Short: "Run the scheduler into a new draft (--replan: from the published plan, from now)",
	Example: `  openedge mes schedule run --rule edd
  openedge mes schedule run --rule setup --direction backward --name "Settimana 50 JIT"
  openedge mes schedule run --replan`,
	RunE: func(cmd *cobra.Command, args []string) error {
		body := schedRunBody()
		if schedReplan {
			body["replan"] = true
		}
		raw, err := GetClient().RawPost("/api/scheduling/plans", body)
		if err != nil {
			return err
		}
		s, err := summarizePlan(raw, schedMachine, schedOrder, schedLimit)
		if err != nil {
			return err
		}
		return printPlanSummary(s)
	},
}

var schedRerunCmd = &cobra.Command{
	Use:   "rerun <plan-id>",
	Short: "Schedule a draft again, keeping its pinned operations",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawPost("/api/scheduling/plans/"+url.PathEscape(args[0])+"/run", schedRunBody())
		if err != nil {
			return err
		}
		s, err := summarizePlan(raw, schedMachine, schedOrder, schedLimit)
		if err != nil {
			return err
		}
		return printPlanSummary(s)
	},
}

var schedMoveCmd = &cobra.Command{
	Use:   "move <plan-id> <operation-key>",
	Short: "Move an operation of a draft to a machine and a start (refused when it conflicts)",
	Example: `  openedge mes schedule move 12 op:345 --machine 3 --start 2026-12-09T08:00:00+01:00
  openedge mes schedule move 12 ord:77 --machine 3 --start 2026-12-09T08:00:00+01:00 --dry-run`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		if schedMachine <= 0 || schedStart == "" {
			return fmt.Errorf("--machine and --start are required")
		}
		start, err := time.Parse(time.RFC3339, schedStart)
		if err != nil {
			return fmt.Errorf("--start: RFC 3339 (2026-12-09T08:00:00+01:00)")
		}
		raw, err := GetClient().RawPost("/api/scheduling/plans/"+url.PathEscape(args[0])+"/moves",
			map[string]interface{}{"key": args[1], "resource": schedMachine, "start": start, "dry_run": schedDry})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

func schedPinCmd(pin bool) *cobra.Command {
	use, short := "pin", "Pin an operation of a draft: the scheduler leaves it where it is"
	if !pin {
		use, short = "unpin", "Unpin an operation of a draft"
	}
	return &cobra.Command{
		Use: use + " <plan-id> <operation-key>", Short: short, Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := GetClient().RawPost("/api/scheduling/plans/"+url.PathEscape(args[0])+"/pins",
				map[string]interface{}{"key": args[1], "pinned": pin})
			if err == nil {
				fmt.Println("ok")
			}
			return err
		},
	}
}

var schedPublishCmd = &cobra.Command{
	Use:   "publish <plan-id>",
	Short: "Publish a draft: the orders and operations get their planned start and end",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawPost("/api/scheduling/plans/"+url.PathEscape(args[0])+"/publish", map[string]interface{}{})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var schedStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "The published plan against the plant now: feasible or not, and why",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/scheduling/status")
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var h struct {
			PlanID   int64           `json:"plan_id"`
			Name     string          `json:"name"`
			Feasible bool            `json:"feasible"`
			Issues   []schedConflict `json:"issues"`
		}
		_ = json.Unmarshal(raw, &h)
		if h.PlanID == 0 {
			fmt.Println("no plan is published")
			return nil
		}
		state := ColorGreen + "feasible" + ColorReset
		if !h.Feasible {
			state = ColorRed + "no longer feasible: replan from now (openedge mes schedule run --replan)" + ColorReset
		}
		fmt.Printf("plan %d %q: %s\n", h.PlanID, h.Name, state)
		for _, i := range h.Issues {
			fmt.Printf("  [%s] %s\n", i.Severity, i.Message)
		}
		return nil
	},
}

var schedCompareCmd = &cobra.Command{
	Use:   "compare <plan-a> <plan-b>",
	Short: "Two plans side by side: KPIs and each order's end",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/scheduling/plans/compare?a=" + url.QueryEscape(args[0]) + "&b=" + url.QueryEscape(args[1]))
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

func init() {
	for _, c := range []*cobra.Command{schedShowCmd, schedRunCmd, schedRerunCmd} {
		c.Flags().IntVar(&schedMachine, "machine", 0, "only the operations of this machine")
		c.Flags().StringVar(&schedOrder, "order", "", "only the operations of this order (code)")
		c.Flags().IntVar(&schedLimit, "limit", 100, "at most this many operations")
	}
	for _, c := range []*cobra.Command{schedRunCmd, schedRerunCmd} {
		c.Flags().StringVar(&schedRule, "rule", "", "edd (earliest due date), priority or setup (shortest setup)")
		c.Flags().StringVar(&schedDirection, "direction", "", "forward (from now) or backward (from the due dates)")
		c.Flags().StringVar(&schedName, "name", "", "the plan's name")
	}
	schedRunCmd.Flags().BoolVar(&schedReplan, "replan", false, "start from the published plan, from now")
	schedMoveCmd.Flags().IntVar(&schedMachine, "machine", 0, "the machine (id)")
	schedMoveCmd.Flags().StringVar(&schedStart, "start", "", "the start, RFC 3339")
	schedMoveCmd.Flags().BoolVar(&schedDry, "dry-run", false, "only check the move")
	schedCmd.AddCommand(schedListCmd, schedShowCmd, schedRunCmd, schedRerunCmd, schedMoveCmd, schedPinCmd(true), schedPinCmd(false),
		schedPublishCmd, schedStatusCmd, schedCompareCmd)
	mesCmd.AddCommand(schedCmd)
}

// ---- MCP ------------------------------------------------------------------

func schedulingTools() []mcpTool {
	return append([]mcpTool{
		{Name: "list_production_schedules", Description: "The production plans (module scheduling): the published one, the drafts (scenarios), " +
			"the archived; each with its rule, KPIs (operations placed, late orders, on-time %, utilization, setups) and how many conflicts.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "get_production_schedule", Description: "A production plan: KPIs, conflicts (capacity, precedence, calendar, late, material) and its " +
			"operations by start with machine, order, times, pinned and late flags. Keys: op:<operation id> or ord:<order id> (an order without routing).",
			InputSchema: jsonSchema(map[string]interface{}{"plan_id": propStr("Plan id, or \"published\" (default)"),
				"asset_id": propInt("Only the operations of this machine"), "order": propStr("Only the operations of this order (code)"),
				"limit": propInt("At most this many operations (default 100)")})},
		{Name: "run_production_schedule", Description: "Run the finite-capacity scheduler into a new draft plan, or again on a draft (plan_id: its " +
			"pinned operations stay). rule: edd (earliest due date), priority or setup (shortest setup); direction: forward (from now) or " +
			"backward (just in time from the due dates). replan: start from the published plan, from now (its pinned and frozen operations stay). " +
			"Nothing changes on the orders until the plan is published.",
			InputSchema: jsonSchema(map[string]interface{}{"plan_id": propInt("A draft to schedule again (optional)"),
				"name": propStr("The new plan's name"), "rule": propStr("edd, priority or setup"),
				"direction": propStr("forward or backward"), "replan": propBool("From the published plan, from now")})},
		{Name: "move_scheduled_operation", Description: "Move an operation of a draft plan to a machine and a start. Checked against the machine's " +
			"calendar (shifts, holidays, maintenance, blocks), the other operations on it (one at a time), the routing's order and transfer " +
			"times: a move with a conflict is refused and the conflicts are returned. A moved operation is pinned. dry_run only checks.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"plan_id": propInt("The draft plan"), "key": propStr("The operation's key (op:… or ord:…)"),
				"asset_id": propInt("The machine"), "start": propStr("The start, RFC 3339"), "dry_run": propBool("Only check the move")},
				[]string{"plan_id", "key", "asset_id", "start"})},
		{Name: "publish_production_schedule", Description: "Publish a draft plan: it becomes the plan the operators follow, the orders and their " +
			"operations get their planned start and end (and an operation not yet started the machine the plan chose), the plan published before " +
			"is archived. Refused while the plan has conflicts or plans work in the past.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"plan_id": propInt("The draft plan")}, []string{"plan_id"})},
		{Name: "get_schedule_status", Description: "The published plan against what the plant does now: operations that should have started, " +
			"running longer than planned or on another machine, machines stopped, work not in the plan; feasible false means: replan from now.",
			InputSchema: jsonSchema(map[string]interface{}{})},
	}, schedulingMachineTools()...)
}

func (s *mcpServer) schedulingTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_production_schedules":
		out, err := s.toolGet("/api/scheduling/plans")
		return out, true, err
	case "get_schedule_status":
		out, err := s.toolGet("/api/scheduling/status")
		return out, true, err
	case "get_production_schedule":
		id := strings.TrimSpace(strArg(args, "plan_id"))
		if id == "" {
			if n := intArg(args, "plan_id"); n > 0 {
				id = strconv.Itoa(n)
			} else {
				id = "published"
			}
		}
		raw, err := s.client.RawGet("/api/scheduling/plans/" + url.PathEscape(id))
		if err != nil {
			return "", true, err
		}
		limit := intArg(args, "limit")
		if limit <= 0 {
			limit = 100
		}
		sum, err := summarizePlan(raw, intArg(args, "asset_id"), strArg(args, "order"), limit)
		if err != nil {
			return "", true, err
		}
		b, _ := json.MarshalIndent(sum, "", "  ")
		return string(b), true, nil
	case "run_production_schedule":
		body := pick(args, "name", "rule", "direction")
		path := "/api/scheduling/plans"
		if id := intArg(args, "plan_id"); id > 0 {
			path = fmt.Sprintf("/api/scheduling/plans/%d/run", id)
		} else if boolArg(args, "replan") {
			body["replan"] = true
		}
		raw, err := s.client.RawPost(path, body)
		if err != nil {
			return "", true, err
		}
		sum, err := summarizePlan(raw, 0, "", 50)
		if err != nil {
			return "", true, err
		}
		b, _ := json.MarshalIndent(sum, "", "  ")
		return string(b), true, nil
	case "move_scheduled_operation":
		id, err := needID(args, "plan_id")
		if err != nil {
			return "", true, err
		}
		start, err := time.Parse(time.RFC3339, strArg(args, "start"))
		if err != nil {
			return "", true, fmt.Errorf("start: RFC 3339 (2026-12-09T08:00:00+01:00)")
		}
		out, err := s.toolPost(fmt.Sprintf("/api/scheduling/plans/%d/moves", id), map[string]interface{}{"key": strArg(args, "key"),
			"resource": intArg(args, "asset_id"), "start": start, "dry_run": boolArg(args, "dry_run")})
		return out, true, err
	case "publish_production_schedule":
		id, err := needID(args, "plan_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/scheduling/plans/%d/publish", id), map[string]interface{}{})
		return out, true, err
	}
	return s.schedulingMachineTool(name, args)
}
