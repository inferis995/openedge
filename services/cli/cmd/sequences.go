package cmd

import (
	"fmt"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"
)

// Supervisory interlocks and start/stop sequences (module sequences,
// docs/modules/SEQUENCES.md). Not a safety system: safety functions stay in
// the PLC or the safety PLC.
//
// MCP reads them and starts or aborts a sequence (as it sends a batch its
// commands); it does not reset or bypass an interlock: taking a protection
// away is a person's decision, made from the CLI or the web UI.

var (
	seqBypassMinutes int
	seqBypassReason  string
	seqRunsSequence  int
)

func seqGet(path string) error {
	raw, err := GetClient().RawGet(path)
	if err != nil {
		return err
	}
	fmt.Println(prettyJSON(raw))
	return nil
}

func seqPost(path string, body interface{}) error {
	raw, err := GetClient().RawPost(path, body)
	if err != nil {
		return err
	}
	fmt.Println(prettyJSON(raw))
	return nil
}

var interlocksCmd = &cobra.Command{
	Use:   "interlocks",
	Short: "Supervisory interlocks: permissives and trips on a target tag (not a safety system)",
}

var interlocksListCmd = &cobra.Command{
	Use:   "list",
	Short: "Interlocks with their status, each condition's last evaluation and bypass",
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/interlocks") },
}

var interlocksShowCmd = &cobra.Command{
	Use:   "show <interlock-id>",
	Short: "An interlock with each condition evaluated now on the live values",
	Args:  cobra.ExactArgs(1),
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/interlocks/" + args[0]) },
}

var interlocksEventsCmd = &cobra.Command{
	Use:   "events <interlock-id>",
	Short: "Trips, resets, bypasses and refused writes of an interlock",
	Args:  cobra.ExactArgs(1),
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/interlocks/" + args[0] + "/events") },
}

var interlocksResetCmd = &cobra.Command{
	Use:   "reset <interlock-id>",
	Short: "Reset a tripped (latched) interlock, once no trip holds",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return seqPost("/api/interlocks/"+args[0]+"/reset", map[string]interface{}{})
	},
}

var interlocksBypassCmd = &cobra.Command{
	Use:     "bypass <interlock-id>",
	Short:   "Bypass an interlock for a time, with a reason (audited; an alarm stays open meanwhile)",
	Args:    cobra.ExactArgs(1),
	Example: `  openedge interlocks bypass 4 --minutes 60 --reason "taratura serranda"`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if seqBypassMinutes <= 0 || seqBypassReason == "" {
			return fmt.Errorf("--minutes and --reason are required")
		}
		return seqPost("/api/interlocks/"+args[0]+"/bypass", map[string]interface{}{"minutes": seqBypassMinutes, "reason": seqBypassReason})
	},
}

var interlocksUnbypassCmd = &cobra.Command{
	Use:   "unbypass <interlock-id>",
	Short: "End an interlock's bypass now",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawDelete("/api/interlocks/" + args[0] + "/bypass")
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var sequencesCmd = &cobra.Command{
	Use:     "sequences",
	Aliases: []string{"seq"},
	Short:   "Start/stop sequences: steps with writes, waits, timeouts and confirmations",
}

var sequencesListCmd = &cobra.Command{
	Use:   "list",
	Short: "Sequences with their runs under way and their last run",
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/sequences") },
}

var sequencesShowCmd = &cobra.Command{
	Use:   "show <sequence-id>",
	Short: "A sequence's steps",
	Args:  cobra.ExactArgs(1),
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/sequences/" + args[0]) },
}

var sequencesStartCmd = &cobra.Command{
	Use:   "start <sequence-id>",
	Short: "Start a run of a sequence",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return seqPost("/api/sequences/"+args[0]+"/start", map[string]interface{}{})
	},
}

var sequencesAbortCmd = &cobra.Command{
	Use:   "abort <sequence-id>",
	Short: "Abort every run under way of a sequence (its abort writes follow)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return seqPost("/api/sequences/"+args[0]+"/abort", map[string]interface{}{})
	},
}

var sequencesRunsCmd = &cobra.Command{
	Use:   "runs",
	Short: "Runs, newest first",
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{}
		if seqRunsSequence > 0 {
			q.Set("sequence_id", strconv.Itoa(seqRunsSequence))
		}
		return seqGet("/api/sequence-runs?" + q.Encode())
	},
}

var sequencesRunCmd = &cobra.Command{
	Use:   "run <run-id>",
	Short: "A run: each step's timing, writes and result, and its log",
	Args:  cobra.ExactArgs(1),
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/sequence-runs/" + args[0]) },
}

func seqRunCommand(name, short string) *cobra.Command {
	return &cobra.Command{
		Use:   name + " <run-id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return seqPost("/api/sequence-runs/"+args[0]+"/commands", map[string]interface{}{"command": name})
		},
	}
}

func init() {
	interlocksBypassCmd.Flags().IntVar(&seqBypassMinutes, "minutes", 0, "how long (minutes, within the interlock's maximum)")
	interlocksBypassCmd.Flags().StringVar(&seqBypassReason, "reason", "", "why (kept in the log and the audit)")
	interlocksCmd.AddCommand(interlocksListCmd, interlocksShowCmd, interlocksEventsCmd, interlocksResetCmd, interlocksBypassCmd, interlocksUnbypassCmd)
	sequencesRunsCmd.Flags().IntVar(&seqRunsSequence, "sequence", 0, "only this sequence's runs")
	sequencesCmd.AddCommand(sequencesListCmd, sequencesShowCmd, sequencesStartCmd, sequencesAbortCmd, sequencesRunsCmd, sequencesRunCmd,
		seqRunCommand("hold", "Hold a run"),
		seqRunCommand("resume", "Resume a held run (after a timeout, the wait starts over)"),
		seqRunCommand("confirm", "Confirm the step waiting for the operator"))
	rootCmd.AddCommand(interlocksCmd, sequencesCmd)
}

// sequenceTools are the MCP tools of the interlocks and the sequences: reads,
// and start or abort of a sequence. Reset and bypass are not offered.
func sequenceTools() []mcpTool {
	return []mcpTool{
		{Name: "list_interlocks", Description: "Supervisory interlocks (module sequences; not a safety system): each protects a target tag " +
			"with permissives (must be true for any write but the safe value) and trips (write the safe value and raise an alarm), " +
			"its status (healthy, tripped, latched), each condition's last evaluation, and a bypass in force. Reset and bypass are " +
			"an operator's, from the web UI or the CLI.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "get_interlock", Description: "An interlock with each condition evaluated now on the live values, and its log " +
			"(trips, resets, bypasses, writes refused with interlock_blocked).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"interlock_id": propInt("The interlock")}, []string{"interlock_id"})},
		{Name: "list_sequences", Description: "Start/stop sequences (module sequences): their steps (writes, delay, wait condition with " +
			"timeout and on_timeout, operator confirmation), the runs under way and the last run.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "get_sequence_run", Description: "A run of a sequence: status (running, held, completed, aborted, failed), the step " +
			"and phase it is in, each step's timing, writes and result, and its log. Without run_id, the latest runs.",
			InputSchema: jsonSchema(map[string]interface{}{"run_id": propInt("The run"), "sequence_id": propInt("Only this sequence's runs")})},
		{Name: "send_sequence_command", Description: "Start a run of a sequence, or abort its runs under way (the abort writes follow). " +
			"The steps write to the plant through the platform's write path; interlocks refuse what their permissives do not allow.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"sequence_id": propInt("The sequence"),
				"command": propStr("start or abort")}, []string{"sequence_id", "command"})},
	}
}

func (s *mcpServer) sequenceTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_interlocks":
		out, err := s.toolGet("/api/interlocks")
		return out, true, err
	case "get_interlock":
		id, err := needID(args, "interlock_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolGet(fmt.Sprintf("/api/interlocks/%d", id))
		if err != nil {
			return "", true, err
		}
		events, err := s.toolGet(fmt.Sprintf("/api/interlocks/%d/events?limit=50", id))
		return out + "\n\nLog:\n" + events, true, err
	case "list_sequences":
		out, err := s.toolGet("/api/sequences")
		return out, true, err
	case "get_sequence_run":
		if id := intArg(args, "run_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/sequence-runs/%d", id))
			return out, true, err
		}
		q := url.Values{}
		if id := intArg(args, "sequence_id"); id > 0 {
			q.Set("sequence_id", strconv.Itoa(id))
		}
		out, err := s.toolGet("/api/sequence-runs?" + q.Encode())
		return out, true, err
	case "send_sequence_command":
		id, err := needID(args, "sequence_id")
		if err != nil {
			return "", true, err
		}
		command := strArg(args, "command")
		if command != "start" && command != "abort" {
			return "", true, fmt.Errorf("command is start or abort")
		}
		out, err := s.toolPost(fmt.Sprintf("/api/sequences/%d/%s", id, command), map[string]interface{}{})
		return out, true, err
	}
	return "", false, nil
}
