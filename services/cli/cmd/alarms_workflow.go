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

// The alarm workflow of ISA-18.2 (docs/ALARMS.md): the console by state,
// acknowledgements with a comment, shelving, the KPIs, who is on call.

var (
	awState    string
	awPriority string
	awArea     int
	awMachine  int
	awComment  string
	awMinutes  float64
	awReason   string
	awHours    int
	awFrom     string
	awTo       string
	awSchedule int
)

var alarmsConsoleCmd = &cobra.Command{
	Use:   "console",
	Short: "Alarms by ISA-18.2 state (UNACK, ACKED, RTNUN, SHLVD, DSUPR, OOSRV) and priority",
	Run: func(cmd *cobra.Command, args []string) {
		q := url.Values{}
		if awState != "" {
			q.Set("state", strings.ToUpper(awState))
		}
		if awPriority != "" {
			q.Set("priority", awPriority)
		}
		if awArea > 0 {
			q.Set("area_id", strconv.Itoa(awArea))
		}
		if awMachine > 0 {
			q.Set("asset_id", strconv.Itoa(awMachine))
		}
		var rows []struct {
			ID       int                         `json:"id"`
			Tag      string                      `json:"tag"`
			Area     string                      `json:"area"`
			Machine  string                      `json:"machine"`
			Priority int                         `json:"priority"`
			State    string                      `json:"state"`
			Message  string                      `json:"message"`
			RaisedAt time.Time                   `json:"raised_at"`
			AckedBy  string                      `json:"acked_by"`
			Overdue  bool                        `json:"overdue"`
			Shelf    *struct{ Until *time.Time } `json:"shelf"`
		}
		path := "/api/alarms/console"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		if err := json.Unmarshal(raw, &rows); err != nil {
			PrintError("%v", err)
		}
		if len(rows) == 0 {
			PrintSuccess("No alarms")
			return
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, ColorBold+"ID\tP\tSTATE\tTAG\tMACHINE\tMESSAGE\tSINCE\tNOTE"+ColorReset)
		for _, r := range rows {
			note := r.AckedBy
			if r.Overdue {
				note = "overdue"
			}
			if r.Shelf != nil && r.Shelf.Until != nil {
				note = "until " + r.Shelf.Until.Local().Format("15:04")
			}
			color := ColorYellow
			if r.Priority == 1 {
				color = ColorRed
			}
			fmt.Fprintf(w, "%d\t%sP%d%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, color, r.Priority, ColorReset, r.State, r.Tag, r.Machine,
				r.Message, r.RaisedAt.Local().Format("02/01 15:04:05"), note)
		}
		_ = w.Flush()
	},
}

func idArgs(args []string) []int {
	var ids []int
	for _, a := range args {
		for _, p := range strings.Split(a, ",") {
			id, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || id <= 0 {
				PrintError("%q is not an alarm id", p)
			}
			ids = append(ids, id)
		}
	}
	return ids
}

func printResults(raw []byte, what string) {
	if flagJSON {
		fmt.Println(prettyJSON(raw))
		return
	}
	var r struct {
		Results []struct {
			ID      int    `json:"id"`
			EventID int    `json:"event_id"`
			OK      bool   `json:"ok"`
			State   string `json:"state"`
			Error   string `json:"error"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &r)
	for _, x := range r.Results {
		id := x.ID
		if id == 0 {
			id = x.EventID
		}
		if x.OK {
			PrintSuccess("alarm %d %s %s", id, what, x.State)
		} else {
			fmt.Printf("%salarm %d: %s%s\n", ColorRed, id, x.Error, ColorReset)
		}
	}
}

var alarmsShelveCmd = &cobra.Command{
	Use:   "shelve <id>...",
	Short: "Shelve alarms for a while, with a reason (within their priority's maximum)",
	Args:  cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		if awReason == "" || awMinutes <= 0 {
			PrintError("--minutes and --reason are required")
		}
		raw, err := GetClient().RawPost("/api/alarms/shelve", map[string]interface{}{"ids": idArgs(args), "minutes": awMinutes, "reason": awReason})
		if err != nil {
			PrintError("%v", err)
		}
		printResults(raw, "shelved")
	},
}

var alarmsUnshelveCmd = &cobra.Command{
	Use:   "unshelve <id>...",
	Short: "Put shelved alarms back on the console",
	Args:  cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawPost("/api/alarms/unshelve", map[string]interface{}{"ids": idArgs(args), "reason": awReason})
		if err != nil {
			PrintError("%v", err)
		}
		printResults(raw, "unshelved")
	},
}

var alarmsShowCmd = &cobra.Command{
	Use:   "show <id>",
	Short: "An alarm with its rationalization, escalation and every transition (who, when, why)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/alarms/events/" + args[0])
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var alarmsKPICmd = &cobra.Command{
	Use:   "kpi",
	Short: "Alarm system performance (ISA-18.2): rates, flood, bad actors, chattering, stale, MTTA/MTTR",
	Run: func(cmd *cobra.Command, args []string) {
		q := url.Values{}
		to := time.Now()
		if awTo != "" {
			q.Set("to", awTo)
		}
		if awFrom != "" {
			q.Set("from", awFrom)
		} else if awHours > 0 && awTo == "" {
			q.Set("from", to.Add(-time.Duration(awHours)*time.Hour).UTC().Format(time.RFC3339))
			q.Set("to", to.UTC().Format(time.RFC3339))
		}
		if awArea > 0 {
			q.Set("area_id", strconv.Itoa(awArea))
		}
		path := "/api/alarms/kpi"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var k struct {
			Total         int      `json:"total"`
			AvgPer10Min   float64  `json:"avg_per_10min"`
			AvgPerHour    float64  `json:"avg_per_hour"`
			AvgPerDay     float64  `json:"avg_per_day"`
			MaxPer10Min   int      `json:"max_per_10min"`
			Flood         float64  `json:"percent_time_in_flood"`
			Top10         float64  `json:"top10_percent"`
			MTTA          *float64 `json:"mtta_s"`
			MTTR          *float64 `json:"mttr_s"`
			Stale         int      `json:"stale_count"`
			Standing      int      `json:"standing_count"`
			Shelved       int      `json:"shelved_count"`
			OutOfService  int      `json:"out_of_service_count"`
			Suppressed    int      `json:"suppressed_count"`
			FleetingCount int      `json:"fleeting_count"`
			Top           []struct {
				Tag     string  `json:"tag"`
				Message string  `json:"message"`
				Count   int     `json:"count"`
				Percent float64 `json:"percent"`
			} `json:"top"`
			Chattering []struct {
				Tag         string `json:"tag"`
				MaxInWindow int    `json:"max_in_window"`
			} `json:"chattering"`
		}
		if err := json.Unmarshal(raw, &k); err != nil {
			PrintError("%v", err)
		}
		dur := func(v *float64) string {
			if v == nil {
				return "—"
			}
			return (time.Duration(*v) * time.Second).String()
		}
		fmt.Printf("Alarms %d  ·  per 10 min %.2f (peak %d)  ·  per hour %.2f  ·  per day %.1f\n", k.Total, k.AvgPer10Min, k.MaxPer10Min, k.AvgPerHour, k.AvgPerDay)
		fmt.Printf("Time in flood %.1f %%  ·  top 10 share %.1f %%  ·  MTTA %s  ·  MTTR %s\n", k.Flood, k.Top10, dur(k.MTTA), dur(k.MTTR))
		fmt.Printf("Standing %d  ·  stale %d  ·  fleeting %d  ·  shelved %d  ·  suppressed %d  ·  out of service %d\n",
			k.Standing, k.Stale, k.FleetingCount, k.Shelved, k.Suppressed, k.OutOfService)
		if len(k.Top) > 0 {
			fmt.Println(ColorBold + "\nBad actors" + ColorReset)
			for _, t := range k.Top {
				fmt.Printf("  %4d  %5.1f %%  %s — %s\n", t.Count, t.Percent, t.Tag, t.Message)
			}
		}
		for _, c := range k.Chattering {
			fmt.Printf("  chattering: %s (%d in a minute)\n", c.Tag, c.MaxInWindow)
		}
	},
}

var alarmsOnCallCmd = &cobra.Command{
	Use:   "oncall",
	Short: "Who is on call now, in every on-call schedule",
	Run: func(cmd *cobra.Command, args []string) {
		path := "/api/alarms/oncall/now"
		if awSchedule > 0 {
			path += "?schedule_id=" + strconv.Itoa(awSchedule)
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var list []struct {
			Schedule string     `json:"schedule"`
			OnCall   bool       `json:"on_call"`
			Username string     `json:"username"`
			Email    string     `json:"email"`
			Until    *time.Time `json:"until"`
			Override bool       `json:"override"`
		}
		_ = json.Unmarshal(raw, &list)
		if len(list) == 0 {
			PrintSuccess("No on-call schedules")
			return
		}
		for _, x := range list {
			if !x.OnCall {
				fmt.Printf("%s: nobody\n", x.Schedule)
				continue
			}
			extra := ""
			if x.Override {
				extra = " (override)"
			}
			fmt.Printf("%s: %s <%s> until %s%s\n", x.Schedule, x.Username, x.Email, x.Until.Local().Format("Mon 02/01 15:04"), extra)
		}
	},
}

func init() {
	alarmsConsoleCmd.Flags().StringVar(&awState, "state", "", "states, comma-separated: UNACK, ACKED, RTNUN, SHLVD, DSUPR, OOSRV")
	alarmsConsoleCmd.Flags().StringVar(&awPriority, "priority", "", "priorities, comma-separated: 1 (critical) to 4 (low)")
	alarmsConsoleCmd.Flags().IntVar(&awArea, "area", 0, "only this area")
	alarmsConsoleCmd.Flags().IntVar(&awMachine, "machine", 0, "only this machine (asset id)")
	alarmsAckCmd.Flags().StringVar(&awComment, "comment", "", "a comment (required where the settings or the alarm say)")
	alarmsShelveCmd.Flags().Float64Var(&awMinutes, "minutes", 0, "how long")
	alarmsShelveCmd.Flags().StringVar(&awReason, "reason", "", "why")
	alarmsUnshelveCmd.Flags().StringVar(&awReason, "reason", "", "why (optional)")
	alarmsKPICmd.Flags().IntVar(&awHours, "hours", 24, "the last hours")
	alarmsKPICmd.Flags().StringVar(&awFrom, "from", "", "start, RFC 3339")
	alarmsKPICmd.Flags().StringVar(&awTo, "to", "", "end, RFC 3339")
	alarmsKPICmd.Flags().IntVar(&awArea, "area", 0, "only this area")
	alarmsOnCallCmd.Flags().IntVar(&awSchedule, "schedule", 0, "only this schedule")
	alarmsCmd.AddCommand(alarmsConsoleCmd, alarmsShelveCmd, alarmsUnshelveCmd, alarmsShowCmd, alarmsKPICmd, alarmsOnCallCmd)
}

// ---- MCP ---------------------------------------------------------------------

func alarmWorkflowTools() []mcpTool {
	ids := propAny("Alarm ids: an array of numbers (or one number)")
	return []mcpTool{
		{Name: "list_alarms_by_state", Description: "The alarm console (ISA-18.2): alarms that ask for something, by state " +
			"(UNACK unacknowledged, ACKED acknowledged and active, RTNUN back to normal not acknowledged, SHLVD shelved, " +
			"DSUPR suppressed by design, OOSRV out of service), with priority (1 critical … 4 low), machine, area, " +
			"response target, overdue, escalation level and the alarm's cause, consequence and corrective action.",
			InputSchema: jsonSchema(map[string]interface{}{
				"state":    propStr("States, comma-separated (optional: everything on screen; SHLVD, DSUPR, OOSRV only when asked)"),
				"priority": propStr("Priorities, comma-separated, e.g. 1,2 (optional)"),
				"area_id":  propInt("Only this area (optional)"),
				"asset_id": propInt("Only this machine (optional)"),
			})},
		{Name: "get_alarm_details", Description: "One alarm: its state, rationalization, shelf, escalation and every transition " +
			"with who did it, when and why (comments, notes).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"alarm_id": propInt("The alarm id")}, []string{"alarm_id"})},
		{Name: "acknowledge_alarms", Description: "Acknowledge several alarms with one comment; each answers on its own " +
			"(comment_required where the organization or the alarm asks for one, nothing_to_acknowledge, not_found). " +
			"Acknowledging stops the alarm's escalation.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"alarm_ids": ids, "comment": propStr("Why / what was done")}, []string{"alarm_ids"})},
		{Name: "shelve_alarms", Description: "Shelve alarms (their points) for a while with a reason: off the console and " +
			"not notified until the time is up, within the longest time their priority allows (shelve_too_long).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"alarm_ids": ids, "minutes": propInt("How long, in minutes"),
				"reason": propStr("Why")}, []string{"alarm_ids", "minutes", "reason"})},
		{Name: "unshelve_alarms", Description: "Put shelved alarms back on the console before their time is up.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"alarm_ids": ids, "reason": propStr("Why (optional)")}, []string{"alarm_ids"})},
		{Name: "get_alarm_kpis", Description: "Alarm system performance per ISA-18.2 over a period (the last 24 h by default): " +
			"alarms per operator per 10 min / hour / day, % of time in flood (>10 in 10 min), the 10 most frequent (bad actors), " +
			"chattering and fleeting alarms, stale (>24 h active) and standing alarms, MTTA/MTTR, shelved, suppressed, out of service.",
			InputSchema: jsonSchema(map[string]interface{}{
				"hours":   propInt("The last hours (optional, default 24)"),
				"from":    propStr("Start, RFC 3339 (optional)"),
				"to":      propStr("End, RFC 3339 (optional)"),
				"area_id": propInt("Only this area (optional)"),
			})},
		{Name: "get_oncall_now", Description: "Who is on call now in each on-call schedule (rotation, overrides, time zone): " +
			"user, email, until when.",
			InputSchema: jsonSchema(map[string]interface{}{"schedule_id": propInt("Only this schedule (optional)"),
				"at": propStr("At this instant instead of now, RFC 3339 (optional)")})},
	}
}

// idsArg reads a list of ids given as an array, a number or "1,2,3".
func idsArg(args map[string]interface{}, key string) ([]int, error) {
	var out []int
	switch v := args[key].(type) {
	case []interface{}:
		for _, x := range v {
			if f, ok := x.(float64); ok && f > 0 {
				out = append(out, int(f))
			}
		}
	case float64:
		out = append(out, int(v))
	case string:
		for _, p := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && n > 0 {
				out = append(out, n)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s is required", key)
	}
	return out, nil
}

func (s *mcpServer) alarmWorkflowTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_alarms_by_state":
		q := url.Values{}
		for _, k := range []string{"state", "priority"} {
			if v := strArg(args, k); v != "" {
				q.Set(k, strings.ToUpper(v))
			}
		}
		for _, k := range []string{"area_id", "asset_id"} {
			if v := intArg(args, k); v > 0 {
				q.Set(k, strconv.Itoa(v))
			}
		}
		path := "/api/alarms/console"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		out, err := s.toolGet(path)
		return out, true, err
	case "get_alarm_details":
		id, err := needID(args, "alarm_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolGet(fmt.Sprintf("/api/alarms/events/%d", id))
		return out, true, err
	case "acknowledge_alarms":
		ids, err := idsArg(args, "alarm_ids")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost("/api/alarms/ack", map[string]interface{}{"ids": ids, "comment": strArg(args, "comment")})
		return out, true, err
	case "shelve_alarms":
		ids, err := idsArg(args, "alarm_ids")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost("/api/alarms/shelve", map[string]interface{}{"ids": ids, "minutes": intArg(args, "minutes"),
			"reason": strArg(args, "reason")})
		return out, true, err
	case "unshelve_alarms":
		ids, err := idsArg(args, "alarm_ids")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost("/api/alarms/unshelve", map[string]interface{}{"ids": ids, "reason": strArg(args, "reason")})
		return out, true, err
	case "get_alarm_kpis":
		q := url.Values{}
		if v := strArg(args, "from"); v != "" {
			q.Set("from", v)
		}
		if v := strArg(args, "to"); v != "" {
			q.Set("to", v)
		}
		if h := intArg(args, "hours"); h > 0 && q.Get("from") == "" {
			now := time.Now().UTC()
			q.Set("from", now.Add(-time.Duration(h)*time.Hour).Format(time.RFC3339))
			q.Set("to", now.Format(time.RFC3339))
		}
		if v := intArg(args, "area_id"); v > 0 {
			q.Set("area_id", strconv.Itoa(v))
		}
		path := "/api/alarms/kpi"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		out, err := s.toolGet(path)
		return out, true, err
	case "get_oncall_now":
		q := url.Values{}
		if v := intArg(args, "schedule_id"); v > 0 {
			q.Set("schedule_id", strconv.Itoa(v))
		}
		if v := strArg(args, "at"); v != "" {
			q.Set("at", v)
		}
		path := "/api/alarms/oncall/now"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		out, err := s.toolGet(path)
		return out, true, err
	}
	return "", false, nil
}
