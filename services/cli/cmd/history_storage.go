package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

func newHistoryStorageCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "storage",
		Short: "How the readings of the tags are stored",
		Long: `Which readings of a tag are stored:

  change    when the value moves by --deadband or more (in the tag's unit):
            for measures. The reading before a jump is stored too, so that no
            slope is invented.
  all       every reading: for data that arrives rarely (a laboratory analysis
            every eight hours, a meter read once a day).
  interval  one every --min-interval: for fast signals, whose every reading
            nobody needs.

--min-interval is also the shortest time between two readings of the other
modes. When nothing changes a reading is stored every --max-interval all the
same, so that a value that holds is not mistaken for silence (default: the
installation's, ten minutes; never: only changes). Settings apply at once.`,
	}
	c.AddCommand(newStorageListCmd(), newStorageSetCmd())
	return c
}

func newStorageListCmd() *cobra.Command {
	var (
		gateway, limit, offset int
		search                 string
	)
	c := &cobra.Command{
		Use:   "list [tag]...",
		Short: "Storage settings, readings a day and last reading of the tags",
		Long:  "Storage settings, readings of the last 24 hours and last reading of some tags, or of all.\n\n" + tagsHelp,
		Example: `  openedge history storage list
  openedge history storage list --gateway 2 --search temp
  openedge history storage list analisi_8h`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, client := cmd.Context(), historyClient()
			q := url.Values{}
			setAll(q, "q", search)
			setNumber(q, "gateway_id", gateway)
			setNumber(q, "limit", limit)
			setNumber(q, "offset", offset)
			if len(args) > 0 {
				ids, err := resolveTags(ctx, client, args)
				if err != nil {
					return err
				}
				q.Set("tag_ids", joinIDs(ids))
			}
			var ans tagRows
			data, err := fetchInto(ctx, client, "/api/history/storage?"+q.Encode(), &ans)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			printStorage(cmd.OutOrStdout(), &ans, offset)
			return nil
		},
	}
	f := c.Flags()
	f.IntVar(&gateway, "gateway", 0, "Only the tags of this gateway")
	f.StringVar(&search, "search", "", "Part of the name, of the address or of the gateway")
	f.IntVar(&limit, "limit", 0, "Tags to show, up to 1000 (default 200)")
	f.IntVar(&offset, "offset", 0, "For the next page")
	return c
}

func printStorage(w io.Writer, ans *tagRows, offset int) {
	if len(ans.Tags) == 0 {
		_, _ = fmt.Fprintln(w, "No tags.")
		return
	}
	t := newTable(">ID", "TAG", "STORED", ">DEADBAND", ">AT MOST EVERY", ">AT LEAST EVERY", "LINE", ">READINGS IN 24 H", ">LAST READING")
	for _, x := range ans.Tags {
		last := "never"
		if x.LastAt != nil {
			last = ago(*x.LastAt) + " ago"
		}
		mode, deadband := x.Mode, ""
		if x.Mode == "change" && x.Deadband > 0 {
			deadband = withUnit(plain(x.Deadband), x.Unit)
		}
		if !x.Historize {
			mode = paint(ColorYellow, "no")
		}
		t.row(strconv.Itoa(x.ID), x.Path+" / "+x.Name, mode, deadband, minText(x.MinInterval), maxText(x.MaxInterval, ans.DefaultMaxInterval), x.Line,
			strconv.FormatInt(x.Readings24h, 10), last)
	}
	t.write(w, "")
	keep := "for ever"
	if ans.RetentionDays > 0 {
		keep = strconv.Itoa(ans.RetentionDays) + " days"
	}
	star := ""
	if slices.ContainsFunc(ans.Tags, func(x *tagRow) bool { return x.MaxInterval == nil }) {
		star = " (* the installation's own setting)"
	}
	_, _ = fmt.Fprintf(w, "%d of %s stored, %d readings in 24 hours, kept %s.%s\n", ans.Historized, counted(ans.Total, "tag"), ans.Readings24h, keep, star)
	if shown := offset + len(ans.Tags); shown < ans.Total {
		_, _ = fmt.Fprintf(w, "Shown up to %d: --offset %d for the next page.\n", shown, shown)
	}
}

func minText(ms int) string {
	if ms == 0 {
		return ""
	}
	return lasting(time.Duration(ms) * time.Millisecond)
}

func maxText(s *int, usual int) string {
	n := usual
	if s != nil {
		n = *s
	}
	text := "never"
	if n > 0 {
		text = lasting(time.Duration(n) * time.Second)
	}
	if s == nil {
		text += "*" // the installation's
	}
	return text
}

type storageFlags struct {
	historize, mode, minInterval, maxInterval, line string
	deadband                                        float64
	gateway                                         int
}

func newStorageSetCmd() *cobra.Command {
	var o storageFlags
	c := &cobra.Command{
		Use:   "set <tag>... | --gateway <id>",
		Short: "Change how some tags are stored (administrators)",
		Long: `Change how some tags are stored, all or none: only what is given changes. Up to
1000 tags at once, or all those of a gateway. See: openedge history storage --help

` + tagsHelp,
		Example: `  openedge history storage set temperatura pressione --mode change --deadband 0.2
  openedge history storage set analisi_8h --mode all --trend-line step
  openedge history storage set vibrazione --mode interval --min-interval 1s
  openedge history storage set --gateway 3 --max-interval 30m
  openedge history storage set 10 --historize off`,
		RunE: func(cmd *cobra.Command, args []string) error {
			change, err := o.change(cmd.Flags().Changed("deadband"))
			if err != nil {
				return err
			}
			ctx, client := cmd.Context(), historyClient()
			ids, err := o.which(ctx, client, args)
			if err != nil {
				return err
			}
			data, err := putStorage(ctx, client, ids, change)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			if len(ids) > 50 {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s changed\n", counted(len(ids), "tag"))
				return err
			}
			var after tagRows
			if _, err := fetchInto(ctx, client, "/api/history/storage?tag_ids="+joinIDs(ids), &after); err != nil {
				return err
			}
			printStorage(cmd.OutOrStdout(), &after, 0)
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&o.historize, "historize", "", "on or off")
	f.StringVar(&o.mode, "mode", "", "change, all or interval")
	f.Float64Var(&o.deadband, "deadband", 0, "The smallest change that is stored, in the tag's unit")
	f.StringVar(&o.minInterval, "min-interval", "", "No more often than this: 500ms, 1s, 5m; 0: no limit")
	f.StringVar(&o.maxInterval, "max-interval", "", "Even when nothing changes: 10m, 1h; default (the installation's) or never")
	f.StringVar(&o.line, "trend-line", "", "How trends join two readings: auto, linear or step")
	f.IntVar(&o.gateway, "gateway", 0, "All the tags of this gateway")
	return c
}

// which are the tags to change.
func (o *storageFlags) which(ctx context.Context, client *api.Client, args []string) ([]int, error) {
	if (len(args) == 0) == (o.gateway == 0) {
		return nil, badUsage("name some tags, or one --gateway")
	}
	if len(args) > 0 {
		return resolveTags(ctx, client, args)
	}
	rows, err := listTagRows(ctx, client, url.Values{"gateway_id": {strconv.Itoa(o.gateway)}})
	if err != nil {
		return nil, err
	}
	if len(rows.Tags) == 0 {
		return nil, fmt.Errorf("gateway %d has no tags", o.gateway)
	}
	ids := make([]int, len(rows.Tags))
	for i, t := range rows.Tags {
		ids[i] = t.ID
	}
	return ids, nil
}

// change is the body of the request, without what was not given.
func (o *storageFlags) change(deadband bool) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	switch strings.ToLower(o.historize) {
	case "":
	case "on", "yes", "true":
		out["historize"] = true
	case "off", "no", "false":
		out["historize"] = false
	default:
		return nil, badUsage("--historize is on or off, not %q", o.historize)
	}
	if o.mode != "" {
		out["mode"] = o.mode
	}
	if deadband {
		out["deadband"] = o.deadband
	}
	if o.line != "" {
		out["trend_line"] = o.line
	}
	if o.minInterval != "" {
		d, err := everyTime(o.minInterval)
		if err != nil {
			return nil, usageError{fmt.Errorf("--min-interval: %w", err)}
		}
		out["min_interval_ms"] = d.Milliseconds()
	}
	if o.maxInterval != "" {
		v, err := longest(o.maxInterval)
		if err != nil {
			return nil, usageError{fmt.Errorf("--max-interval: %w", err)}
		}
		out["max_interval_s"] = v
	}
	if len(out) == 0 {
		return nil, badUsage("nothing to change")
	}
	return out, nil
}

// everyTime reads 500ms, 1s, 5m, 1h, 1d or 0.
func everyTime(s string) (time.Duration, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), " ", "")
	if s == "0" {
		return 0, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n > 0 && n <= 365 {
			return time.Duration(n) * 24 * time.Hour, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a length of time: use 500ms, 1s, 5m, 1h, 1d or 0", s)
	}
	return d, nil
}

// longest is max_interval_s: nil the installation's, 0 only changes.
func longest(s string) (interface{}, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "default":
		return nil, nil
	case "never", "0":
		return 0, nil
	}
	d, err := everyTime(s)
	if err != nil {
		return nil, err
	}
	if d < time.Second || d%time.Second != 0 {
		return nil, fmt.Errorf("%q: whole seconds, default or never", s)
	}
	return int(d / time.Second), nil
}

// putStorage applies a change, a thousand tags at a time.
func putStorage(ctx context.Context, client *api.Client, ids []int, change map[string]interface{}) ([]byte, error) {
	done := 0
	var data []byte
	for from := 0; from < len(ids); from += storagePage {
		page := ids[from:min(from+storagePage, len(ids))]
		body := map[string]interface{}{"tag_ids": page}
		for k, v := range change {
			body[k] = v
		}
		answer, _, err := client.Fetch(ctx, http.MethodPut, "/api/history/storage", body)
		if err != nil {
			if done > 0 {
				return nil, fmt.Errorf("%d tags changed, then: %w", done, err)
			}
			return nil, err
		}
		data = answer
		done += len(page)
	}
	if len(ids) > storagePage {
		return json.Marshal(map[string]int{"updated": done})
	}
	return data, nil
}
