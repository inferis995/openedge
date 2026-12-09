package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// Calculated tags and rules (docs/modules/CALCULATED_TAGS.md): tags computed from an
// expression over the organization's other tags, and rules that act when a
// condition holds.

var (
	calcAlias, calcExpr, calcUnit, calcTrigger, calcDesc string
	calcArea, calcAsset, calcDecimals                    int
	calcPeriod                                           time.Duration
	calcNoHistory, calcDisabled                          bool

	ruleName, ruleCond, ruleClear, ruleSeverity, ruleDesc string
	ruleFor, ruleClearFor, ruleThrottle                   time.Duration
	ruleActions                                           []string
	ruleDisabled                                          bool
)

var calcCmd = &cobra.Command{
	Use:     "calc",
	Aliases: []string{"calculated"},
	Short:   "Calculated tags: expressions over other tags (windows, integrals, counters)",
}

func calcBody(create bool) map[string]interface{} {
	b := map[string]interface{}{}
	if calcAlias != "" {
		b["alias"] = calcAlias
	}
	if calcExpr != "" {
		b["expression"] = calcExpr
	}
	if create {
		b["area_id"] = calcArea
	}
	if calcUnit != "" {
		b["unit"] = calcUnit
	}
	if calcDecimals >= 0 {
		b["decimals"] = calcDecimals
	}
	if calcTrigger != "" {
		b["trigger"] = calcTrigger
	}
	if calcPeriod > 0 {
		b["trigger"] = "periodic"
		b["period_ms"] = calcPeriod.Milliseconds()
	}
	if calcAsset > 0 {
		b["asset_id"] = calcAsset
	}
	if calcDesc != "" {
		b["description"] = calcDesc
	}
	if calcNoHistory {
		b["historize"] = false
	}
	if calcDisabled {
		b["enabled"] = false
	}
	return b
}

var calcListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the calculated tags with their last value and last error",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/calculated-tags")
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var list []struct {
			TagID      int    `json:"tag_id"`
			Alias      string `json:"alias"`
			Unit       string `json:"unit"`
			Expression string `json:"expression"`
			Trigger    string `json:"trigger"`
			Enabled    bool   `json:"enabled"`
			Status     struct {
				Value *float64 `json:"last_value"`
				Q     *int     `json:"last_quality"`
				Error string   `json:"last_error"`
			} `json:"status"`
		}
		_ = json.Unmarshal(raw, &list)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tALIAS\tVALUE\tTRIGGER\tEXPRESSION\tERROR"+ColorReset)
		for _, c := range list {
			v := "—"
			if c.Status.Value != nil {
				v = strconv.FormatFloat(*c.Status.Value, 'f', -1, 64) + " " + c.Unit
				if c.Status.Q != nil && *c.Status.Q != 0 {
					v += " (bad)"
				}
			}
			trig := c.Trigger
			if !c.Enabled {
				trig += " (off)"
			}
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", c.TagID, c.Alias, v, trig, c.Expression, c.Status.Error)
		}
		_ = w.Flush()
	},
}

var calcGetCmd = &cobra.Command{
	Use:   "get <tag-id>",
	Short: "Show a calculated tag",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var out interface{}
		if err := GetClient().Get("/api/calculated-tags/"+args[0], &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var calcCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a calculated tag in an area",
	Example: `  openedge calc create --area 3 --alias energia_linea --unit kWh --expr 'integral(potenza, "15m")' --period 15m
  openedge calc create --area 3 --alias rendimento --unit % --expr 'clamp(100 * p_out / p_in, 0, 100)'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if calcArea <= 0 || calcAlias == "" || calcExpr == "" {
			return fmt.Errorf("--area, --alias and --expr are required")
		}
		var out interface{}
		if err := GetClient().Post("/api/calculated-tags", calcBody(true), &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var calcUpdateCmd = &cobra.Command{
	Use:   "update <tag-id>",
	Short: "Change a calculated tag (only the flags given)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var out interface{}
		if err := GetClient().Put("/api/calculated-tags/"+args[0], calcBody(false), &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var calcDeleteCmd = &cobra.Command{
	Use:   "delete <tag-id>",
	Short: "Delete a calculated tag and its history (refused while something reads it)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if _, err := GetClient().RawDelete("/api/calculated-tags/" + args[0]); err != nil {
			return err
		}
		PrintSuccess("calculated tag %s deleted", args[0])
		return nil
	},
}

var calcTestCmd = &cobra.Command{
	Use:   "test <expression>",
	Short: "Evaluate an expression now on the live values, saving nothing",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawPost("/api/calculated-tags/test", map[string]interface{}{"expression": args[0]})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var calcDepsCmd = &cobra.Command{
	Use:   "deps [tag-id]",
	Short: "What reads what: the calculated tags and rules, in evaluation order",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/api/calculated-tags/dependencies"
		if len(args) == 1 {
			path += "?tag_id=" + args[0]
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var g struct {
			Nodes []struct {
				ID, Kind, Name, Error string
			} `json:"nodes"`
			Edges []struct{ From, To string } `json:"edges"`
		}
		_ = json.Unmarshal(raw, &g)
		names := map[string]string{}
		for _, n := range g.Nodes {
			names[n.ID] = fmt.Sprintf("%s %s", n.ID, n.Name)
		}
		for _, e := range g.Edges {
			fmt.Printf("%s  →  %s\n", names[e.From], names[e.To])
		}
		return nil
	},
}

var rulesCmd = &cobra.Command{
	Use:   "rules",
	Short: "Rules: a condition (for a duration, with hysteresis) and actions (write, alarm, notify, webhook)",
}

func ruleBody() (map[string]interface{}, error) {
	b := map[string]interface{}{
		"name": ruleName, "condition": ruleCond, "clear_condition": ruleClear,
		"for_ms": ruleFor.Milliseconds(), "clear_for_ms": ruleClearFor.Milliseconds(),
		"throttle_ms": ruleThrottle.Milliseconds(), "description": ruleDesc, "enabled": !ruleDisabled,
	}
	if ruleSeverity != "" {
		b["severity"] = ruleSeverity
	}
	actions := []interface{}{}
	for _, a := range ruleActions {
		var v map[string]interface{}
		if err := json.Unmarshal([]byte(a), &v); err != nil {
			return nil, fmt.Errorf("--action %q is not a JSON object: %v", a, err)
		}
		actions = append(actions, v)
	}
	b["actions"] = actions
	return b, nil
}

var rulesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the rules and where each stands",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/rules")
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var list []struct {
			ID        int    `json:"id"`
			Name      string `json:"name"`
			Condition string `json:"condition"`
			ForMs     int64  `json:"for_ms"`
			Enabled   bool   `json:"enabled"`
			State     struct {
				State string `json:"state"`
				Error string `json:"last_error"`
			} `json:"state"`
		}
		_ = json.Unmarshal(raw, &list)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tNAME\tSTATE\tCONDITION\tERROR"+ColorReset)
		for _, r := range list {
			cond := r.Condition
			if r.ForMs > 0 {
				cond += fmt.Sprintf(" for %s", time.Duration(r.ForMs)*time.Millisecond)
			}
			st := r.State.State
			if !r.Enabled {
				st = "off"
			}
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\n", r.ID, r.Name, st, cond, r.State.Error)
		}
		_ = w.Flush()
	},
}

var rulesGetCmd = &cobra.Command{
	Use:   "get <rule-id>",
	Short: "Show a rule",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var out interface{}
		if err := GetClient().Get("/api/rules/"+args[0], &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var rulesCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a rule",
	Example: `  openedge rules create --name "Temperatura alta" --condition 'temp > 80' --clear 'temp < 75' --for 5m \
    --action '{"type":"alarm","tag_id":12,"severity":"critical"}' \
    --action '{"type":"write","tag_id":40,"value":1}' --action '{"type":"notify","channels":["telegram"]}'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if ruleName == "" || ruleCond == "" {
			return fmt.Errorf("--name and --condition are required")
		}
		b, err := ruleBody()
		if err != nil {
			return err
		}
		var out interface{}
		if err := GetClient().Post("/api/rules", b, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var rulesUpdateCmd = &cobra.Command{
	Use:   "update <rule-id>",
	Short: "Replace a rule (give it whole, as for create)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if ruleName == "" || ruleCond == "" {
			return fmt.Errorf("--name and --condition are required: the rule is replaced whole")
		}
		b, err := ruleBody()
		if err != nil {
			return err
		}
		var out interface{}
		if err := GetClient().Put("/api/rules/"+args[0], b, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var rulesDeleteCmd = &cobra.Command{
	Use:   "delete <rule-id>",
	Short: "Delete a rule (an alarm it holds open is cleared)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if _, err := GetClient().RawDelete("/api/rules/" + args[0]); err != nil {
			return err
		}
		PrintSuccess("rule %s deleted", args[0])
		return nil
	},
}

var rulesTestCmd = &cobra.Command{
	Use:   "test <condition> [clear-condition]",
	Short: "Evaluate a condition now on the live values, saving nothing",
	Args:  cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{"condition": args[0]}
		if len(args) == 2 {
			body["clear_condition"] = args[1]
		}
		raw, err := GetClient().RawPost("/api/rules/test", body)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var rulesEventsCmd = &cobra.Command{
	Use:   "events <rule-id>",
	Short: "The rule's latest transitions and what its actions did",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/rules/" + args[0] + "/events")
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

func init() {
	for _, c := range []*cobra.Command{calcCreateCmd, calcUpdateCmd} {
		c.Flags().StringVar(&calcAlias, "alias", "", "the tag's name")
		c.Flags().StringVar(&calcExpr, "expr", "", "the expression (docs/modules/CALCULATED_TAGS.md)")
		c.Flags().StringVar(&calcUnit, "unit", "", "engineering unit")
		c.Flags().IntVar(&calcDecimals, "decimals", -1, "decimals shown")
		c.Flags().StringVar(&calcTrigger, "trigger", "", "on_change (default) or periodic")
		c.Flags().DurationVar(&calcPeriod, "period", 0, "evaluate every period (periodic trigger), like 1m or 15m")
		c.Flags().IntVar(&calcAsset, "asset", 0, "the machine the tag belongs to (its topic goes under it)")
		c.Flags().StringVar(&calcDesc, "description", "", "description")
		c.Flags().BoolVar(&calcNoHistory, "no-history", false, "do not keep its history")
		c.Flags().BoolVar(&calcDisabled, "disabled", false, "saved but not evaluated")
	}
	calcCreateCmd.Flags().IntVar(&calcArea, "area", 0, "the area the tag lives in (required)")
	calcCmd.AddCommand(calcListCmd, calcGetCmd, calcCreateCmd, calcUpdateCmd, calcDeleteCmd, calcTestCmd, calcDepsCmd)
	rootCmd.AddCommand(calcCmd)

	for _, c := range []*cobra.Command{rulesCreateCmd, rulesUpdateCmd} {
		c.Flags().StringVar(&ruleName, "name", "", "the rule's name")
		c.Flags().StringVar(&ruleCond, "condition", "", "the condition, like 'temp > 80'")
		c.Flags().StringVar(&ruleClear, "clear", "", "the clear condition (hysteresis), like 'temp < 75'")
		c.Flags().DurationVar(&ruleFor, "for", 0, "how long the condition must hold, like 5m")
		c.Flags().DurationVar(&ruleClearFor, "clear-for", 0, "how long the clear condition must hold")
		c.Flags().DurationVar(&ruleThrottle, "throttle", 0, "no new actions within this of the last ones")
		c.Flags().StringVar(&ruleSeverity, "severity", "", "info, warning (default) or critical")
		c.Flags().StringArrayVar(&ruleActions, "action", nil, `an action as JSON (repeatable): {"type":"write","tag_id":40,"value":1}`)
		c.Flags().StringVar(&ruleDesc, "description", "", "description")
		c.Flags().BoolVar(&ruleDisabled, "disabled", false, "saved but not evaluated")
	}
	rulesCmd.AddCommand(rulesListCmd, rulesGetCmd, rulesCreateCmd, rulesUpdateCmd, rulesDeleteCmd, rulesTestCmd, rulesEventsCmd)
	rootCmd.AddCommand(rulesCmd)
}

// ---- MCP ---------------------------------------------------------------------

func calcTools() []mcpTool {
	calcProps := func() map[string]interface{} {
		return map[string]interface{}{
			"alias": propStr("The tag's name"),
			"expression": propStr("The expression over the organization's tags: names (alias), t<id> or tag(\"alias\"); " +
				"math, conditionals (a > b ? x : y), let; delta/avg/min/max/integral/counter_delta(tag, \"15m\"); quality/good/age(tag)"),
			"unit":        propStr("Engineering unit"),
			"decimals":    propInt("Decimals shown"),
			"trigger":     propStr("on_change (default) or periodic"),
			"period_ms":   propInt("Period in ms for a periodic trigger (500 to 86400000)"),
			"asset_id":    propInt("The machine the tag belongs to (optional)"),
			"description": propStr("Description"),
			"historize":   propBool("Keep its history (default true)"),
			"enabled":     propBool("Evaluated (default true)"),
		}
	}
	create := calcProps()
	create["area_id"] = propInt("The area the tag lives in")
	update := calcProps()
	update["tag_id"] = propInt("The calculated tag")
	ruleProps := func() map[string]interface{} {
		return map[string]interface{}{
			"name":            propStr("The rule's name"),
			"condition":       propStr("The condition, like 'temp > 80 && running == 1' (same language as calculated tags)"),
			"clear_condition": propStr("Optional clear condition (hysteresis), like 'temp < 75'"),
			"for_ms":          propInt("How long the condition must hold before the rule activates (ms)"),
			"clear_for_ms":    propInt("How long the clear condition must hold (ms)"),
			"throttle_ms":     propInt("No new actions within this of the last ones (ms)"),
			"severity":        propStr("info, warning (default) or critical"),
			"actions": propAny(`Array of actions: {"type":"write","tag_id":N,"value":X,"when":"active|cleared|both"}, ` +
				`{"type":"alarm","tag_id":N,"severity":"critical","message":"..."}, ` +
				`{"type":"notify","channels":["email","telegram","slack","teams","pagerduty"],"message":"..."}, ` +
				`{"type":"webhook","webhook_id":N} (0 or absent: every webhook subscribed to rule.active/rule.cleared)`),
			"description": propStr("Description"),
			"enabled":     propBool("Evaluated (default true)"),
		}
	}
	updRule := ruleProps()
	updRule["rule_id"] = propInt("The rule")
	return []mcpTool{
		{Name: "list_calculated_tags", Description: "The organization's calculated tags: expression, inputs, trigger, last value, last evaluation and last error.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "create_calculated_tag", Description: "Create a calculated tag in an area: a tag computed from an expression over the organization's tags, " +
			"published on its namespace topic and stored in history like any tag. Try the expression first with test_expression.",
			InputSchema: jsonSchemaRequired(create, []string{"alias", "area_id", "expression"})},
		{Name: "update_calculated_tag", Description: "Change a calculated tag: only the fields given. A change that would make a dependency cycle is refused.",
			InputSchema: jsonSchemaRequired(update, []string{"tag_id"})},
		{Name: "delete_calculated_tag", Description: "Delete a calculated tag and its history. Refused while another calculated tag or a rule reads it.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tag_id": propInt("The calculated tag")}, []string{"tag_id"})},
		{Name: "test_expression", Description: "Evaluate an expression now on the live values and the history, saving nothing: the value, " +
			"its quality, the inputs as they stand, or the error (with its position).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"expression": propStr("The expression"),
				"tag_id":     propInt("Optional: check it as the expression of this calculated tag (cycle check)"),
			}, []string{"expression"})},
		{Name: "get_calculated_dependencies", Description: "What reads what among the calculated tags and the rules, and the evaluation order. " +
			"With tag_id, only what that tag reads and what reads it.",
			InputSchema: jsonSchema(map[string]interface{}{"tag_id": propInt("Optional focus")})},
		{Name: "list_rules", Description: "The organization's rules: condition, duration, hysteresis, actions, and where each stands " +
			"(inactive, pending, active, cleared) with its last error.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "create_rule", Description: "Create a rule: when the condition holds for for_ms, its actions run (write a tag through the " +
			"audited write path, raise an alarm, notify, call a webhook); when it clears, the alarm clears and the 'cleared' actions run.",
			InputSchema: jsonSchemaRequired(ruleProps(), []string{"name", "condition"})},
		{Name: "update_rule", Description: "Replace a rule whole (as for create_rule). Where it stands is kept.",
			InputSchema: jsonSchemaRequired(updRule, []string{"rule_id", "name", "condition"})},
		{Name: "delete_rule", Description: "Delete a rule; an alarm it holds open is cleared.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"rule_id": propInt("The rule")}, []string{"rule_id"})},
		{Name: "test_rule", Description: "Evaluate a condition (and a clear condition) now on the live values, saving nothing.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"condition":       propStr("The condition"),
				"clear_condition": propStr("Optional clear condition"),
			}, []string{"condition"})},
		{Name: "get_rule_events", Description: "A rule's latest transitions and what each action did.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"rule_id": propInt("The rule")}, []string{"rule_id"})},
	}
}

// pick copies the given keys present in args.
func pick(args map[string]interface{}, keys ...string) map[string]interface{} {
	out := map[string]interface{}{}
	for _, k := range keys {
		if v, ok := args[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

var calcFields = []string{"alias", "expression", "unit", "decimals", "trigger", "period_ms", "asset_id", "description", "historize", "enabled"}
var ruleFields = []string{"name", "description", "condition", "clear_condition", "for_ms", "clear_for_ms", "throttle_ms",
	"severity", "actions", "enabled"}

func (s *mcpServer) calcTool(name string, args map[string]interface{}) (string, bool, error) {
	if out, ok, err := s.calcTagTool(name, args); ok {
		return out, true, err
	}
	return s.ruleTool(name, args)
}

// needID reads a required id argument.
func needID(args map[string]interface{}, key string) (int, error) {
	id := intArg(args, key)
	if id <= 0 {
		return 0, fmt.Errorf("%s is required", key)
	}
	return id, nil
}

func (s *mcpServer) calcTagTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_calculated_tags":
		out, err := s.toolGet("/api/calculated-tags")
		return out, true, err
	case "create_calculated_tag":
		out, err := s.toolPost("/api/calculated-tags", pick(args, append(calcFields, "area_id")...))
		return out, true, err
	case "update_calculated_tag":
		id, err := needID(args, "tag_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPut(fmt.Sprintf("/api/calculated-tags/%d", id), pick(args, calcFields...))
		return out, true, err
	case "delete_calculated_tag":
		id, err := needID(args, "tag_id")
		if err != nil {
			return "", true, err
		}
		if _, err := s.toolDelete(fmt.Sprintf("/api/calculated-tags/%d", id)); err != nil {
			return "", true, err
		}
		return fmt.Sprintf("calculated tag %d deleted", id), true, nil
	case "test_expression":
		out, err := s.toolPost("/api/calculated-tags/test", pick(args, "expression", "tag_id"))
		return out, true, err
	case "get_calculated_dependencies":
		path := "/api/calculated-tags/dependencies"
		if id := intArg(args, "tag_id"); id > 0 {
			path += "?tag_id=" + strconv.Itoa(id)
		}
		out, err := s.toolGet(path)
		return out, true, err
	}
	return "", false, nil
}

func (s *mcpServer) ruleTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_rules":
		out, err := s.toolGet("/api/rules")
		return out, true, err
	case "create_rule", "update_rule":
		body, err := ruleArgs(args)
		if err != nil {
			return "", true, err
		}
		if name == "create_rule" {
			out, perr := s.toolPost("/api/rules", body)
			return out, true, perr
		}
		id, err := needID(args, "rule_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPut(fmt.Sprintf("/api/rules/%d", id), body)
		return out, true, err
	case "delete_rule":
		id, err := needID(args, "rule_id")
		if err != nil {
			return "", true, err
		}
		if _, err := s.toolDelete(fmt.Sprintf("/api/rules/%d", id)); err != nil {
			return "", true, err
		}
		return fmt.Sprintf("rule %d deleted", id), true, nil
	case "test_rule":
		out, err := s.toolPost("/api/rules/test", pick(args, "condition", "clear_condition"))
		return out, true, err
	case "get_rule_events":
		id, err := needID(args, "rule_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolGet(fmt.Sprintf("/api/rules/%d/events", id))
		return out, true, err
	}
	return "", false, nil
}

// ruleArgs is a rule's body from a tool call; the actions may come as an
// array or as a JSON string.
func ruleArgs(args map[string]interface{}) (map[string]interface{}, error) {
	body := pick(args, ruleFields...)
	if s, ok := body["actions"].(string); ok {
		var v []interface{}
		if err := json.Unmarshal([]byte(strings.TrimSpace(s)), &v); err != nil {
			return nil, fmt.Errorf("actions is not a JSON array: %v", err)
		}
		body["actions"] = v
	}
	return body, nil
}
