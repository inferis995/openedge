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

// Building automation (module building_automation, docs/modules/AUTOMATION.md):
// time programs, holiday calendars and scenes run by the server on points
// of any protocol. Reading is every member's; forcing a value, applying a
// program and activating a scene need the permission of a tag write.

var (
	autoMinutes, autoLimit, autoYear int
	autoUntil, autoReason, autoKind  string
	autoNext, autoCancel             bool
)

var automationCmd = &cobra.Command{
	Use:     "automation",
	Aliases: []string{"auto"},
	Short:   "Building automation: schedules (value now, next event, override), scenes, calendars, log",
}

var autoSchedulesCmd = &cobra.Command{
	Use: "schedules [schedule-id]", Short: "The schedules with the value in force now and the next event (one with its next 7 days)",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			if err := getPrint("/api/automation/schedules/" + args[0]); err != nil {
				return err
			}
			return getPrint("/api/automation/schedules/" + args[0] + "/preview")
		}
		raw, err := GetClient().RawGet("/api/automation/schedules")
		if err != nil {
			return err
		}
		var list []autoScheduleLine
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tNAME\tON\tNOW\tSINCE\tNEXT\tOVERRIDE"+ColorReset)
		for i := range list {
			s := &list[i]
			_, _ = fmt.Fprintf(w, "%d\t%s\t%v\t%s\t%s\t%s\t%s\n", s.ID, s.Name, s.Enabled, autoValue(s.Now.Value), autoTime(s.Now.Since),
				s.nextText(), s.overrideText())
		}
		return w.Flush()
	},
}

type autoScheduleLine struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Now     struct {
		Value interface{} `json:"value"`
		Since *time.Time  `json:"since"`
	} `json:"now"`
	Next *struct {
		At    time.Time   `json:"at"`
		Value interface{} `json:"value"`
	} `json:"next"`
	Override *struct {
		Value interface{} `json:"value"`
		Until time.Time   `json:"until"`
		By    string      `json:"by"`
	} `json:"override"`
}

func (s *autoScheduleLine) nextText() string {
	if s.Next == nil {
		return "—"
	}
	return autoValue(s.Next.Value) + " at " + s.Next.At.Local().Format("Mon 02/01 15:04")
}

func (s *autoScheduleLine) overrideText() string {
	if s.Override == nil {
		return ""
	}
	return fmt.Sprintf("%s until %s (%s)", autoValue(s.Override.Value), s.Override.Until.Local().Format("02/01 15:04"), s.Override.By)
}

func autoValue(v interface{}) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprint(v)
}

func autoTime(t *time.Time) string {
	if t == nil {
		return "—"
	}
	return t.Local().Format("02/01 15:04")
}

// autoParseValue reads a value from the command line: true/false, a
// number, or text.
func autoParseValue(s string) interface{} {
	switch strings.ToLower(s) {
	case "true", "on":
		return true
	case "false", "off":
		return false
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}

// untilArg is the end of an override: a time as given, or how long from now
// (2h).
func untilArg(s string) string {
	if d, err := time.ParseDuration(s); err == nil {
		return time.Now().Add(d).Format(time.RFC3339)
	}
	return s
}

var autoOverrideCmd = &cobra.Command{
	Use:   "override <schedule-id> [value]",
	Short: "Force a value (--minutes, --until-next or --until), or --cancel to go back to the program",
	Args:  cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/api/automation/schedules/" + args[0] + "/override"
		if autoCancel {
			raw, err := GetClient().RawDelete(path)
			if err != nil {
				return err
			}
			fmt.Println(prettyJSON(raw))
			return nil
		}
		if len(args) < 2 {
			return fmt.Errorf("give the value to force (or --cancel)")
		}
		body := map[string]interface{}{"value": autoParseValue(args[1]), "reason": autoReason}
		switch {
		case autoUntil != "":
			body["until"] = untilArg(autoUntil)
		case autoMinutes > 0:
			body["minutes"] = autoMinutes
		default:
			body["until_next_event"] = true
		}
		return postPrint(path, body)
	},
}

var autoApplyCmd = &cobra.Command{
	Use: "apply <schedule-id>", Short: "Write the value in force now", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/automation/schedules/"+args[0]+"/apply", map[string]interface{}{})
	},
}

var autoScenesCmd = &cobra.Command{
	Use: "scenes [scene-id]", Short: "The scenes (one with its steps)", Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			return getPrint("/api/automation/scenes/" + args[0])
		}
		return getPrint("/api/automation/scenes")
	},
}

var autoActivateCmd = &cobra.Command{
	Use: "activate <scene-id>", Short: "Activate a scene: its writes in order, with their delays", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/automation/scenes/"+args[0]+"/activate", map[string]interface{}{})
	},
}

var autoDeactivateCmd = &cobra.Command{
	Use: "deactivate <scene-id>", Short: "Deactivate a scene (restoring the previous values when it keeps them)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/automation/scenes/"+args[0]+"/deactivate", map[string]interface{}{})
	},
}

var autoCalendarsCmd = &cobra.Command{
	Use: "calendars [calendar-id]", Short: "Holiday calendars (one with its days in --year)", Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			q := ""
			if autoYear > 0 {
				q = "?year=" + strconv.Itoa(autoYear)
			}
			return getPrint("/api/automation/calendars/" + args[0] + q)
		}
		return getPrint("/api/automation/calendars")
	},
}

var autoLogCmd = &cobra.Command{
	Use: "log [id]", Short: "What the schedules and scenes wrote, to what, with what result (--kind schedule|scene)", Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{}
		if autoKind != "" {
			q.Set("kind", autoKind)
		}
		if len(args) == 1 {
			q.Set("ref_id", args[0])
		}
		if autoLimit > 0 {
			q.Set("limit", strconv.Itoa(autoLimit))
		}
		path := "/api/automation/runs"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		return getPrint(path)
	},
}

func init() {
	f := autoOverrideCmd.Flags()
	f.IntVar(&autoMinutes, "minutes", 0, "for this many minutes")
	f.BoolVar(&autoNext, "until-next", false, "until the program's next event (the default)")
	f.StringVar(&autoUntil, "until", "", "until a time (RFC 3339) or for a duration (2h)")
	f.StringVar(&autoReason, "reason", "", "why (kept in the log and the audit)")
	f.BoolVar(&autoCancel, "cancel", false, "end the override now")
	autoCalendarsCmd.Flags().IntVar(&autoYear, "year", 0, "the year whose days to list")
	autoLogCmd.Flags().StringVar(&autoKind, "kind", "", "schedule or scene")
	autoLogCmd.Flags().IntVar(&autoLimit, "limit", 0, "how many entries (default 100)")
	automationCmd.AddCommand(autoSchedulesCmd, autoOverrideCmd, autoApplyCmd, autoScenesCmd, autoActivateCmd, autoDeactivateCmd,
		autoCalendarsCmd, autoLogCmd)
	var quiet func(c *cobra.Command)
	quiet = func(c *cobra.Command) {
		c.SilenceUsage, c.SilenceErrors = true, true
		for _, s := range c.Commands() {
			quiet(s)
		}
	}
	quiet(automationCmd)
	rootCmd.AddCommand(automationCmd)
}

// ---- MCP ---------------------------------------------------------------------

func automationTools() []mcpTool {
	return []mcpTool{
		{Name: "list_automation_schedules", Description: "Building automation time programs (module building_automation): name, tags or scene " +
			"driven, the value in force now and since when, the next event, the operator's override. With schedule_id: one schedule " +
			"with its weekly events, exceptions and the transitions of the next days (days, at most 62).",
			InputSchema: jsonSchema(map[string]interface{}{"schedule_id": propInt("One schedule"), "days": propInt("Days of transitions to show (default 7)")})},
		{Name: "get_schedule_value_now", Description: "The value a time program gives now (with its override), where it comes from " +
			"(weekly, exception:<name>, default, override), since when, and the next event with its time and value.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"schedule_id": propInt("The schedule")}, []string{"schedule_id"})},
		{Name: "override_schedule", Description: "Force a value on a time program's points for some minutes, until its next event or until " +
			"a time: written at once through the platform's write path, the program's events held back until then, audited. cancel " +
			"true ends an override and writes the program's value again.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"schedule_id": propInt("The schedule"), "value": propAny("The value (of the program's type)"),
				"minutes": propInt("For this many minutes"), "until_next_event": propBool("Until the program's next event"),
				"until": propStr("Until this time, RFC 3339"), "reason": propStr("Why"), "cancel": propBool("End the override now")},
				[]string{"schedule_id"})},
		{Name: "list_scenes", Description: "Scenes: named sets of writes (tag, value, delay before the step), whether each restores the " +
			"previous values on deactivation, whether it is active and who activated it. With scene_id: one with its steps.",
			InputSchema: jsonSchema(map[string]interface{}{"scene_id": propInt("One scene")})},
		{Name: "activate_scene", Description: "Activate a scene: its writes in order, with their delays, through the platform's write path " +
			"(driver acknowledgement per tag), logged and audited. deactivate true deactivates it instead (restoring the previous values " +
			"when the scene keeps them).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"scene_id": propInt("The scene"), "deactivate": propBool("Deactivate instead")},
				[]string{"scene_id"})},
		{Name: "list_automation_calendars", Description: "Holiday and exception calendars used by the time programs. With calendar_id: " +
			"its entries and the days it holds in year (default this year).",
			InputSchema: jsonSchema(map[string]interface{}{"calendar_id": propInt("One calendar"), "year": propInt("Year")})},
		{Name: "list_automation_runs", Description: "The execution log of schedules and scenes, newest first: trigger (schedule, catch_up, " +
			"resync, override, resume, manual, rule), who or what, the value, the result per tag, status (ok, partial, failed, skipped, missed).",
			InputSchema: jsonSchema(map[string]interface{}{"kind": propStr("schedule or scene"), "ref_id": propInt("Only this schedule or scene"),
				"limit": propInt("How many (default 100)")})},
	}
}

func (s *mcpServer) automationTool(name string, args map[string]interface{}) (string, bool, error) {
	if out, ok, err := s.automationScheduleTool(name, args); ok {
		return out, true, err
	}
	switch name {
	case "list_scenes":
		if id := intArg(args, "scene_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/automation/scenes/%d", id))
			return out, true, err
		}
		out, err := s.toolGet("/api/automation/scenes")
		return out, true, err
	case "activate_scene":
		id := intArg(args, "scene_id")
		if id <= 0 {
			return "", true, fmt.Errorf("scene_id is required")
		}
		action := "activate"
		if boolArg(args, "deactivate") {
			action = "deactivate"
		}
		out, err := s.toolPost(fmt.Sprintf("/api/automation/scenes/%d/%s", id, action), map[string]interface{}{})
		return out, true, err
	case "list_automation_calendars":
		if id := intArg(args, "calendar_id"); id > 0 {
			q := ""
			if y := intArg(args, "year"); y > 0 {
				q = "?year=" + strconv.Itoa(y)
			}
			out, err := s.toolGet(fmt.Sprintf("/api/automation/calendars/%d%s", id, q))
			return out, true, err
		}
		out, err := s.toolGet("/api/automation/calendars")
		return out, true, err
	case "list_automation_runs":
		out, err := s.toolGet("/api/automation/runs" + bldQuery(args, "kind", "ref_id", "limit"))
		return out, true, err
	}
	return "", false, nil
}

func (s *mcpServer) automationScheduleTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_automation_schedules":
		id := intArg(args, "schedule_id")
		if id <= 0 {
			out, err := s.toolGet("/api/automation/schedules")
			return out, true, err
		}
		one, err := s.toolGet(fmt.Sprintf("/api/automation/schedules/%d", id))
		if err != nil {
			return "", true, err
		}
		days := intArg(args, "days")
		if days <= 0 || days > 62 {
			days = 7
		}
		now := time.Now()
		q := url.Values{"from": {now.Format(time.RFC3339)}, "to": {now.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)}}
		preview, err := s.toolGet(fmt.Sprintf("/api/automation/schedules/%d/preview?%s", id, q.Encode()))
		if err != nil {
			return "", true, err
		}
		out, err := together(map[string]string{"schedule": one, "preview": preview})
		return out, true, err
	case "get_schedule_value_now":
		id := intArg(args, "schedule_id")
		if id <= 0 {
			return "", true, fmt.Errorf("schedule_id is required")
		}
		raw, err := s.client.RawGet(fmt.Sprintf("/api/automation/schedules/%d", id))
		if err != nil {
			return "", true, err
		}
		var v struct {
			ID       int             `json:"id"`
			Name     string          `json:"name"`
			Zone     string          `json:"zone"`
			Now      json.RawMessage `json:"now"`
			Next     json.RawMessage `json:"next"`
			Override json.RawMessage `json:"override"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return "", true, err
		}
		b, _ := json.MarshalIndent(v, "", "  ")
		return string(b), true, nil
	case "override_schedule":
		id := intArg(args, "schedule_id")
		if id <= 0 {
			return "", true, fmt.Errorf("schedule_id is required")
		}
		path := fmt.Sprintf("/api/automation/schedules/%d/override", id)
		if boolArg(args, "cancel") {
			out, err := s.toolDelete(path)
			return out, true, err
		}
		if _, ok := args["value"]; !ok {
			return "", true, fmt.Errorf("value is required (or cancel true)")
		}
		body := map[string]interface{}{"value": args["value"], "reason": strArg(args, "reason")}
		switch {
		case strArg(args, "until") != "":
			body["until"] = strArg(args, "until")
		case intArg(args, "minutes") > 0:
			body["minutes"] = intArg(args, "minutes")
		default:
			body["until_next_event"] = true
		}
		out, err := s.toolPost(path, body)
		return out, true, err
	}
	return "", false, nil
}
