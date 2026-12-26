package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// recomputeTimeout is as long as the server works at a request.
const recomputeTimeout = 30 * time.Minute

func init() {
	c := &cobra.Command{
		Use:   "oee",
		Short: "The OEE history: compute a period again",
	}
	c.AddCommand(newOEERecomputeCmd())
	rootCmd.AddCommand(c)
}

func newOEERecomputeCmd() *cobra.Command {
	var from, to string
	c := &cobra.Command{
		Use:   "recompute --from <day>",
		Short: "Compute the OEE history of some days again (administrators)",
		Long: `The OEE of every hour, shift and day is kept, and computed again by itself for
the last two days. This does it for others, up to 31 days at a time: when
readings arrived later than that, or after a profile, a shift or the planned
stops were corrected. Whole days of the plant are computed; a day whose
readings are no longer kept stays as it is.

` + timesHelp,
		Example: `  openedge oee recompute --from 2026-12-01 --to 2026-12-15
  openedge oee recompute --from today-7d`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if from == "" {
				return badUsage("--from is required")
			}
			data, err := recomputeOEE(cmd.Context(), GetClient().WithTimeout(recomputeTimeout), from, to)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			var done struct {
				TZ   string    `json:"tz"`
				From time.Time `json:"from"`
				To   time.Time `json:"to"`
				Rows int       `json:"rows"`
			}
			if err := json.Unmarshal(data, &done); err != nil {
				return fmt.Errorf("unreadable answer: %w", err)
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintln(w, periodLine(done.From.UnixMilli(), done.To.UnixMilli(), zoneOf(done.TZ)))
			if done.Rows == 0 {
				_, err = fmt.Fprintln(w, "Nothing was computed: no line has an OEE profile, or nothing was planned in these days.")
				return err
			}
			_, err = fmt.Fprintf(w, "Computed again: %d hours, shifts and days of the lines\n", done.Rows)
			return err
		},
	}
	c.Flags().StringVar(&from, "from", "", "First day")
	c.Flags().StringVar(&to, "to", "", "End (default: now); a day alone is its midnight, so that day is left out")
	return c
}

func recomputeOEE(ctx context.Context, client *api.Client, from, to string) ([]byte, error) {
	body := map[string]string{"from": from}
	if to != "" {
		body["to"] = to
	}
	data, _, err := client.Fetch(ctx, http.MethodPost, "/api/oee/recompute", body)
	return data, err
}

func oeeWriteTools() []mcpTool {
	return []mcpTool{{
		Name: "recompute_oee_history",
		Description: "Compute the OEE history of some days again (administrators), up to 31 days at a time: for readings that arrived more than two days " +
			"late, or after a profile, a shift or the planned stops were corrected. The last two days are computed by themselves every hour. It replaces " +
			"the figures there were, except of days whose readings are no longer kept.",
		InputSchema: jsonSchemaRequired(map[string]interface{}{
			"from": propStr("First day. " + argTimeHelp),
			"to":   propStr("End (default: now); a day alone is its midnight, so that day is left out"),
		}, []string{"from"}),
	}}
}

func (s *mcpServer) oeeWriteTool(name string, args map[string]interface{}) (string, bool, error) {
	if name != "recompute_oee_history" {
		return "", false, nil
	}
	a := askedArgs(args)
	if a.str("from") == "" {
		return "", true, errors.New("from is required")
	}
	data, err := recomputeOEE(context.Background(), s.client.WithTimeout(mcpHistoryTimeout), a.str("from"), a.str("to"))
	var late *url.Error
	if errors.As(err, &late) && late.Timeout() {
		return "", true, errors.New("it is taking long: the server goes on by itself. Read get_oee_history in some minutes, do not ask again")
	}
	return strings.TrimSpace(string(data)), true, err
}
