package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

func newHistoryStatsCmd() *cobra.Command {
	var (
		p            period
		line         string
		above, below []float64
		details      bool
	)
	c := &cobra.Command{
		Use:   "stats <tag>...",
		Short: "Statistics, states, limits and correlations over a period",
		Long: `What up to 50 tags did over a period: average, standard deviation and
percentiles weighted by time, extremes and when they were, change, increase of
a counter (resets included), integral, slope, time in each state, time beyond
the alarm thresholds, the part of the time with a usable value, the longest
silence; for several tags also how alike they move, and with what delay.

The thresholds of the tags' alarms are always looked at; --above and --below
add others, for every tag asked for.

` + timesHelp + "\n" + tagsHelp,
		Example: `  openedge history stats temperatura --start today
  openedge history stats 1 6 --start now-7d --above 80 --above 90
  openedge history stats pompa_marcia --start now-30d     # hours in each state`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, client := cmd.Context(), historyClient()
			ids, err := resolveTags(ctx, client, args)
			if err != nil {
				return err
			}
			data, rep, err := fetchReport(ctx, client, ids, p, line, sides(above, below))
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			printReport(cmd.OutOrStdout(), rep, details || len(rep.Tags) == 1)
			return nil
		},
	}
	p.flags(c.Flags(), "24 hours before the end")
	f := c.Flags()
	f.StringVar(&line, "line", "", "linear or step between two readings, in place of the tag's own")
	f.Float64SliceVar(&above, "above", nil, "Also the time above this value (repeatable)")
	f.Float64SliceVar(&below, "below", nil, "Also the time below this value (repeatable)")
	f.BoolVar(&details, "details", false, "Every figure of every tag (default with one tag; a comparison with more)")
	return c
}

func sides(above, below []float64) (out history.Limits) {
	for _, v := range above {
		out = append(out, history.Limit{Name: "above " + plain(v), Value: v, Above: true})
	}
	for _, v := range below {
		out = append(out, history.Limit{Name: "below " + plain(v), Value: v})
	}
	return out
}

// fetchReport asks for the analysis. Only limits of one's own need a POST,
// which a read-only token may not make.
func fetchReport(ctx context.Context, client *api.Client, ids []int, p period, line string, limits history.Limits) ([]byte, *history.Report, error) {
	var (
		data []byte
		err  error
		rep  history.Report
	)
	if len(limits) == 0 {
		q := url.Values{"tag_ids": {joinIDs(ids)}}
		p.into(q)
		setAll(q, "line", line)
		data, _, err = client.Fetch(ctx, http.MethodGet, "/api/history/analysis?"+q.Encode(), nil)
	} else {
		all := map[string]history.Limits{}
		for _, id := range ids {
			all[strconv.Itoa(id)] = limits
		}
		data, _, err = client.Fetch(ctx, http.MethodPost, "/api/history/analysis", map[string]interface{}{
			"tag_ids": ids, "start": p.start, "end": p.end, "tz": p.tz, "line": line, "limits": all})
	}
	if err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, nil, fmt.Errorf("unreadable answer: %w", err)
	}
	return data, &rep, nil
}

func printReport(w io.Writer, rep *history.Report, details bool) {
	loc, names := zoneOf(rep.TZ), reportNames(rep)
	_, _ = fmt.Fprintln(w, periodLine(rep.Start, rep.End, loc))
	if !details {
		printComparison(w, rep, names)
	}
	for _, a := range rep.Tags {
		if details {
			printFigures(w, a, loc)
		}
		printStates(w, a, !details)
	}
	printLimits(w, rep.Tags, names)
	printCorrelations(w, rep, names)
}

// usable is the part of the time with a value, the first thing to look at: an
// average of ten minutes is not the day's.
func usable(a *history.Analysis) string {
	s := figure(a.PercentGood, 0) + " %"
	if a.PercentGood.Known() && float64(a.PercentGood) < 100 {
		s = paint(ColorYellow, s)
	}
	return s
}

func printComparison(w io.Writer, rep *history.Report, names map[int]string) {
	t := newTable("TAG", "UNIT", ">AVERAGE", ">MIN", ">MAX", ">STD DEV", ">CHANGE", ">READINGS", ">TIME WITH A VALUE")
	for _, a := range rep.Tags {
		if a.Discrete() {
			continue // in its own table of states
		}
		d := a.Decimals
		t.row(names[a.ID], a.Unit, figure(a.Average, d), figure(a.Min, d), figure(a.Max, d), figure(a.StdDev, d), figure(a.Delta, d),
			strconv.FormatInt(a.Readings, 10), usable(a))
	}
	if len(t.rows) > 0 {
		_, _ = fmt.Fprintln(w)
		t.write(w, "")
	}
}

// printFigures writes everything there is to say about one tag.
func printFigures(w io.Writer, a *history.Analysis, loc *time.Location) {
	_, _ = fmt.Fprintf(w, "\n%s\n", tagTitle(a.Tag))
	at := stamper(loc)
	t := newTable("", ">", "")
	line := func(what string, v history.Number, unit, note string) {
		if v.Known() {
			t.row(what, withUnit(figure(v, a.Decimals), unit), note)
		}
	}
	if !a.Discrete() {
		u := a.Unit
		line("Average", a.Average, u, "weighted by time")
		if a.SampleAverage.Known() && figure(a.SampleAverage, a.Decimals) != figure(a.Average, a.Decimals) {
			line("  of the readings", a.SampleAverage, u, "whatever the time between them")
		}
		line("Standard deviation", a.StdDev, u, "")
		line("Minimum", a.Min, u, "at "+at(a.MinAt))
		line("Maximum", a.Max, u, "at "+at(a.MaxAt))
		line("Change", a.Delta, u, "from the beginning to the end")
		line("Increase", a.Increase, u, "what a counter counted: rises only, resets included")
		line("Integral", a.Integral, history.Integral.Unit(u), "value × hours")
		if a.Slope.Known() {
			line("Slope", a.Slope, strings.TrimSpace(u+" per hour"), "R² "+ratio(a.R2))
		}
	}
	t.row("Time with a value", usable(a), missing(a))
	t.row("Readings", strconv.FormatInt(a.Readings, 10), otherReadings(a))
	t.row("Longest silence", lasting(seconds(float64(a.LongestSilence))), "")
	if l := a.Last; l != nil {
		last := qualityWord(l.Quality)
		if !a.Text() {
			last = withUnit(valueText(a.Tag, nil, float64(l.Value)), a.Unit) + ", " + last
		}
		t.row("Last reading", ago(l.Time)+" ago", at(l.Time)+": "+last)
	}
	t.write(w, "  ")
	if len(a.Percentiles) > 0 {
		_, _ = fmt.Fprintf(w, "  Percentiles: %s\n", percentiles(a))
	}
	_, _ = fmt.Fprintf(w, "  Calculated from %s\n", sourceWords(a.Source))
}

func missing(a *history.Analysis) string {
	if a.BadSeconds == 0 {
		return ""
	}
	return "bad for " + lasting(seconds(float64(a.BadSeconds)))
}

func otherReadings(a *history.Analysis) string {
	var also []string
	if a.Uncertain > 0 {
		also = append(also, strconv.FormatInt(a.Uncertain, 10)+" of them uncertain")
	}
	if a.BadReadings > 0 {
		also = append(also, "and "+strconv.FormatInt(a.BadReadings, 10)+" bad")
	}
	return strings.Join(also, ", ")
}

func percentiles(a *history.Analysis) string {
	names := make([]string, 0, len(a.Percentiles))
	for name := range a.Percentiles {
		names = append(names, name)
	}
	rank := func(name string) int { n, _ := strconv.Atoi(strings.TrimPrefix(name, "p")); return n }
	slices.SortFunc(names, func(x, y string) int { return rank(x) - rank(y) })
	for i, name := range names {
		names[i] = name + " " + figure(a.Percentiles[name], a.Decimals)
	}
	return strings.Join(names, "  ")
}

func percent(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + " %" }

func printStates(w io.Writer, a *history.Analysis, title bool) {
	if len(a.States) == 0 {
		return
	}
	if title {
		_, _ = fmt.Fprintf(w, "\n%s\n", tagTitle(a.Tag))
		if float64(a.PercentGood) < 100 {
			_, _ = fmt.Fprintf(w, "  Known for %s of the time, and the percentages are of that\n", usable(a))
		}
	} else {
		_, _ = fmt.Fprintln(w)
	}
	t := newTable("STATE", ">TIME", ">%", ">TIMES", ">LONGEST")
	for _, s := range a.States {
		name := s.Label
		switch {
		case name == "":
			name = plain(float64(s.Value))
		case !a.Text():
			name += " (" + plain(float64(s.Value)) + ")"
		}
		t.row(name, lasting(seconds(s.Seconds)), percent(s.Percent), strconv.Itoa(s.Entries), lasting(seconds(s.Longest)))
	}
	t.write(w, "  ")
}

func printLimits(w io.Writer, tags []*history.Analysis, names map[int]string) {
	t := newTable("TAG", "LIMIT", ">VALUE", ">TIME BEYOND", ">%", ">TIMES", ">LONGEST")
	for _, a := range tags {
		for _, l := range a.Limits {
			t.row(names[a.ID], l.Name, withUnit(plain(l.Value), a.Unit), lasting(seconds(l.Seconds)), percent(l.Percent), strconv.Itoa(l.Times), lasting(seconds(l.Longest)))
		}
	}
	if len(t.rows) > 0 {
		_, _ = fmt.Fprintln(w)
		t.write(w, "")
	}
}

func printCorrelations(w io.Writer, rep *history.Report, names map[int]string) {
	if len(rep.Correlations) == 0 {
		return
	}
	t := newTable("CORRELATION", ">R", ">BEST R", "WHEN")
	for _, c := range rep.Correlations {
		t.row(names[c.A]+" ~ "+names[c.B], ratio(c.R), ratio(c.BestR), lagWords(names[c.A], names[c.B], c))
	}
	_, _ = fmt.Fprintln(w)
	t.write(w, "")
	_, _ = fmt.Fprintf(w, "Between the averages over %s; 1 or -1: they move together, 0: they have nothing to do with each other.\n", rep.Interval)
}

func ratio(v history.Number) string {
	if !v.Known() {
		return "-"
	}
	return strconv.FormatFloat(float64(v), 'f', 2, 64)
}

// lagWords says which of two tags moves first; nothing when they have too
// little in common to tell.
func lagWords(a, b string, c history.Correlation) string {
	d := lasting(seconds(math.Abs(float64(c.BestLag))))
	switch {
	case !c.BestR.Known():
		return ""
	case c.BestLag == 0:
		return "at the same time"
	case c.BestLag > 0:
		return b + " follows " + a + " by " + d
	}
	return a + " follows " + b + " by " + d
}
