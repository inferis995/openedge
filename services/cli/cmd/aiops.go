package cmd

import (
	"fmt"
	"io"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

var aiopsCmd = &cobra.Command{
	Use:   "aiops",
	Short: "Anomalies and alarm digests",
}

func init() {
	var hours int
	summary := &cobra.Command{
		Use:   "summary",
		Short: "What happened in the last hours: alarms, gateways, tags",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			data, err := GetClient().RawGet("/api/aiops/summary?hours=" + strconv.Itoa(hours))
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			return rawJSON(cmd.OutOrStdout(), []byte(prettyJSON(data)))
		},
	}
	digest := &cobra.Command{
		Use:   "digest",
		Short: "Alarms of the last hours, the most recent first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var d alarmDigest
			data, err := fetchInto(cmd.Context(), GetClient(), "/api/aiops/alarms/digest?hours="+strconv.Itoa(hours), &d)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			printDigest(cmd.OutOrStdout(), &d)
			return nil
		},
	}
	for _, c := range []*cobra.Command{summary, digest} {
		c.Flags().IntVar(&hours, "hours", 24, "How many hours back")
	}
	aiopsCmd.AddCommand(summary, digest, newAnomaliesCmd())
}

func newAnomaliesCmd() *cobra.Command {
	var (
		tag              string
		window, baseline int
	)
	c := &cobra.Command{
		Use:   "anomalies --tag <tag>",
		Short: "When a tag was far from its usual values",
		Long: `The hours in which a tag was far from what it usually is: the average, the
lowest and the highest value of each hour (of a counter, how much it went up)
against those of the days before. Texts and named states have no usual value.

` + tagsHelp,
		Example: "  openedge aiops anomalies --tag temperatura --window 72 --baseline 30",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, client := cmd.Context(), historyClient()
			id, err := resolveTag(ctx, client, tag)
			if err != nil {
				return err
			}
			var a anomalies
			data, err := fetchInto(ctx, client, anomaliesPath(id, window, baseline), &a)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			printAnomalies(cmd.OutOrStdout(), &a)
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&tag, "tag", "", "The tag (required)")
	f.IntVar(&window, "window", 0, "Hours to look at, up to 720 (default 168, seven days)")
	f.IntVar(&baseline, "baseline", 0, "Days before them the usual values are taken from, 7 to 365 (default 30)")
	_ = c.MarkFlagRequired("tag")
	return c
}

func anomaliesPath(tagID, windowHours, baselineDays int) string {
	q := url.Values{"tag_id": {strconv.Itoa(tagID)}}
	setNumber(q, "window_hours", windowHours)
	setNumber(q, "baseline_days", baselineDays)
	return "/api/aiops/anomalies?" + q.Encode()
}

// anomalies is the answer of /api/aiops/anomalies. Its times are of the plant,
// with their offset.
type anomalies struct {
	TagID     int    `json:"tag_id"`
	Alias     string `json:"tag_alias"`
	Unit      string `json:"unit"`
	Intervals int    `json:"intervals"` // hours of the window that are known
	Baseline  struct {
		Intervals int `json:"intervals"`
		Usual     map[string]struct {
			Median float64 `json:"median"`
			Spread float64 `json:"spread"`
		} `json:"usual"`
	} `json:"baseline"`
	Anomalies []struct {
		Bucket    string         `json:"bucket"`
		Statistic string         `json:"statistic"` // of the hour: average, min, max or increase
		Value     float64        `json:"value"`
		Usual     float64        `json:"usual"`
		ZScore    history.Number `json:"z_score"` // null: the baseline never moved
		Direction string         `json:"direction"`
	} `json:"anomalies"`
	// Status: only ok with no anomalies says that nothing happened.
	Status string `json:"status"`
	Note   string `json:"note"`
}

func printAnomalies(w io.Writer, a *anomalies) {
	_, _ = fmt.Fprintf(w, "%s (tag %d): ", a.Alias, a.TagID)
	if a.Status != "ok" {
		_, _ = fmt.Fprintln(w, a.Note)
		return
	}
	_, _ = fmt.Fprintf(w, "%s compared with %d before\n", counted(a.Intervals, "hour"), a.Baseline.Intervals)
	for _, f := range history.Functions {
		if u, ok := a.Baseline.Usual[string(f)]; ok {
			_, _ = fmt.Fprintf(w, "  Usual %s of an hour: %s, give or take %s\n", f, withUnit(figure(history.Number(u.Median), 1), a.Unit), figure(history.Number(u.Spread), 1))
		}
	}
	if len(a.Anomalies) == 0 {
		_, _ = fmt.Fprintln(w, "Nothing out of the ordinary.")
		return
	}
	t := newTable("HOUR FROM", "WHAT", ">VALUE", ">USUALLY", ">STD DEVIATIONS", "")
	for _, x := range a.Anomalies {
		t.row(x.Bucket, x.Statistic, figure(history.Number(x.Value), 1), figure(history.Number(x.Usual), 1), figure(x.ZScore, 0), x.Direction)
	}
	t.write(w, "")
}

// alarmDigest is the answer of /api/aiops/alarms/digest.
type alarmDigest struct {
	PeriodHours int            `json:"period_hours"`
	Fired       int            `json:"total_fired"`
	Active      int            `json:"still_active"`
	Cleared     int            `json:"cleared"`
	BySeverity  map[string]int `json:"by_severity"`
	Truncated   bool           `json:"truncated"`
	Alarms      []struct {
		Severity    string         `json:"severity"`
		TagAlias    string         `json:"tag_alias"`
		AlarmType   string         `json:"alarm_type"`
		Message     string         `json:"message"`
		Value       history.Number `json:"value_at_trigger"`
		TriggerTime string         `json:"trigger_time"` // RFC 3339
		Status      string         `json:"status"`
		ClearTime   string         `json:"clear_time"`
	} `json:"alarms"`
}

func printDigest(w io.Writer, d *alarmDigest) {
	_, _ = fmt.Fprintf(w, "Last %s: %s, %d still active, %d cleared (critical %d, warning %d, info %d)\n",
		counted(d.PeriodHours, "hour"), counted(d.Fired, "alarm"), d.Active, d.Cleared, d.BySeverity["critical"], d.BySeverity["warning"], d.BySeverity["info"])
	if len(d.Alarms) == 0 {
		return
	}
	t := newTable("SINCE", "SEVERITY", "TAG", "TYPE", ">VALUE", "STATUS", "LASTED", "MESSAGE")
	for i := range d.Alarms {
		a := &d.Alarms[i]
		lasted := ""
		from, err := time.Parse(time.RFC3339, a.TriggerTime)
		if until, untilErr := time.Parse(time.RFC3339, a.ClearTime); err == nil && untilErr == nil {
			lasted = lasting(until.Sub(from))
		}
		t.row(a.TriggerTime, severityText(a.Severity), a.TagAlias, a.AlarmType, figure(a.Value, 1), a.Status, lasted, a.Message)
	}
	t.write(w, "")
	if d.Truncated {
		_, _ = fmt.Fprintf(w, "Only the last %d of them: ask for fewer --hours.\n", len(d.Alarms))
	}
}

func severityText(s string) string {
	switch s {
	case "critical":
		return paint(ColorRed, s)
	case "info":
		return paint(ColorCyan, s)
	}
	return paint(ColorYellow, s)
}
