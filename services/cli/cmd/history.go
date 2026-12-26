package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The history of the tags (docs/modules/HISTORIAN.md). The answers are read
// into the types the server writes them from.

const timesHelp = `Times are written as 2026-12-24T18:00:00+01:00, as "2026-12-24 18:00" in the
plant's time zone (or in --tz), or from now: now, now-8h, today, yesterday,
today-7d.`

const tagsHelp = `A tag is its id, its name, its path ("Reparto / plc1 / temperatura") or its
place in the Unified Namespace (site/area/line/machine/measure).`

var historyCmd = &cobra.Command{
	Use:   "history",
	Short: "Stored values of the tags: query, statistics, files, notes, storage settings",
}

func init() {
	historyCmd.AddCommand(
		newHistoryQueryCmd("query <tag>..."),
		newHistoryStatsCmd(),
		newHistoryExportCmd(),
		newHistoryRangeCmd(),
		newHistoryEventsCmd(),
		newHistoryNotesCmd(),
		newHistoryStorageCmd(),
	)
	rootCmd.AddCommand(historyCmd)
}

// historyClient waits as long as a heavy question may take.
func historyClient() *api.Client { return GetClient().WithTimeout(3 * time.Minute) }

// period is the --start, --end and --tz of a command.
type period struct{ start, end, tz string }

func (p *period) flags(f *pflag.FlagSet, usual string) {
	f.StringVar(&p.start, "start", "", "Beginning (default: "+usual+")")
	f.StringVar(&p.end, "end", "", "End (default: now)")
	f.StringVar(&p.tz, "tz", "", "IANA time zone of days and local times (default: the plant's)")
}

func (p period) into(q url.Values) { setAll(q, "start", p.start, "end", p.end, "tz", p.tz) }

// setAll sets the names that have a value: name, value, and so on.
func setAll(q url.Values, pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if v := strings.TrimSpace(pairs[i+1]); v != "" {
			q.Set(pairs[i], v)
		}
	}
}

func setNumber(q url.Values, name string, n int) {
	if n != 0 {
		q.Set(name, strconv.Itoa(n))
	}
}

func joinIDs(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}

// historyAnswer is the answer of /api/history/query.
type historyAnswer struct {
	Start  int64             `json:"start"` // epoch ms
	End    int64             `json:"end"`
	Now    int64             `json:"now"`
	TZ     string            `json:"tz"`
	Series []*history.Series `json:"series"`
}

// fetchInto asks and reads the answer into to; the bytes are for --json.
func fetchInto(ctx context.Context, client *api.Client, path string, to interface{}) ([]byte, error) {
	data, _, err := client.Fetch(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, to); err != nil {
		return nil, fmt.Errorf("unreadable answer: %w", err)
	}
	return data, nil
}

// rawJSON prints an answer as it came.
func rawJSON(w io.Writer, data []byte) error {
	_, err := fmt.Fprintln(w, strings.TrimRight(string(data), "\n"))
	return err
}

// ---- query --------------------------------------------------------------------

type queryFlags struct {
	period
	mode, interval, functions, line string
	points, limit                   int
}

// howFlags are the options besides the period.
func (o *queryFlags) howFlags(f *pflag.FlagSet) {
	f.StringVar(&o.interval, "interval", "", "Calculate over intervals of this length: 30s, 15m, 1h, 1d, 1w, 1mo, 1y")
	f.StringVar(&o.functions, "functions", "", "What to calculate, separated by commas (default: average,min,max)")
	f.StringVar(&o.mode, "mode", "", "auto, raw (the readings as they were stored) or interval")
	f.IntVar(&o.points, "points", 0, "About how many rows, without --interval (default 50)")
	f.IntVar(&o.limit, "limit", 0, "Readings per tag with --mode raw (default 10000, up to 100000)")
	f.StringVar(&o.line, "line", "", "linear or step between two readings, in place of the tag's own")
}

// check refuses what the API would leave aside without a word.
func (o *queryFlags) check() (err error) {
	if o.mode, err = modeFor(o.mode, o.interval, o.functions); err != nil {
		return usageError{err}
	}
	raw := o.mode == string(history.Raw)
	switch {
	case o.limit != 0 && !raw:
		return badUsage("--limit is for --mode raw: for fewer rows give --points, or a longer --interval")
	case o.points != 0 && raw:
		return badUsage("--points is not for --mode raw: give --limit")
	case o.points != 0 && o.interval != "":
		return badUsage("give --points or --interval, not both")
	}
	return nil
}

// modeFor is the mode to ask for. An interval or functions ask for figures:
// auto leaves the choice to the API, and raw contradicts them.
func modeFor(mode, interval, functions string) (string, error) {
	figures := interval != "" || functions != ""
	switch {
	case figures && mode == string(history.Raw):
		return "", errors.New("mode raw gives the readings as they were stored: leave it out for figures, or leave out interval and functions")
	case figures && mode == string(history.Auto):
		return "", nil
	}
	return mode, nil
}

func (o *queryFlags) values(ids []int) url.Values {
	q := url.Values{"tag_ids": {joinIDs(ids)}}
	o.into(q)
	setAll(q, "mode", o.mode, "interval", o.interval, "functions", strings.ReplaceAll(o.functions, " ", ""), "line", o.line)
	points := o.points
	if points == 0 && o.mode != string(history.Raw) && o.interval == "" {
		points = 50 // what fits a terminal; the API's 1000 are for a chart
	}
	setNumber(q, "points", points)
	setNumber(q, "limit", o.limit)
	return q
}

func functionNames() string {
	names := make([]string, len(history.Functions))
	for i, f := range history.Functions {
		names[i] = string(f)
	}
	return strings.Join(names, ", ")
}

// newHistoryQueryCmd makes the command that reads values. `tags history` is
// the same command under the name people look for.
func newHistoryQueryCmd(use string) *cobra.Command {
	var o queryFlags
	c := &cobra.Command{
		Use:   use,
		Short: "Readings of some tags, or figures calculated over intervals",
		Long: `Readings of up to 50 tags over a period, or figures calculated over intervals.

Without --mode and --interval you get the readings when they are few, and
otherwise intervals with their extremes. --mode raw gives every reading, a page
at a time; --interval calculates --functions over each interval:
` + functionNames() + `.
Everything counts time, not readings: a value that arrived once in eight hours
counts for eight hours. A bad reading is a gap: it has no value.

` + timesHelp + "\n" + tagsHelp,
		Example: `  openedge history query temperatura
  openedge history query 2 --start now-7d
  openedge history query plc1/temperatura --mode raw --start "2026-12-24 08:00" --end "2026-12-24 08:05"
  openedge history query 1 5 --start today --interval 1h --functions average,max,percent_good
  openedge history query 4 --start now-1mo --interval 1d --functions increase`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.check(); err != nil {
				return err
			}
			ctx, client := cmd.Context(), historyClient()
			ids, err := resolveTags(ctx, client, args)
			if err != nil {
				return err
			}
			var ans historyAnswer
			data, err := fetchInto(ctx, client, "/api/history/query?"+o.values(ids).Encode(), &ans)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			printHistory(cmd.OutOrStdout(), &ans)
			return nil
		},
	}
	o.flags(c.Flags(), "24 hours before the end")
	o.howFlags(c.Flags())
	return c
}

// printHistory writes an answer, a table for each tag.
func printHistory(w io.Writer, ans *historyAnswer) {
	loc := zoneOf(ans.TZ)
	p := func(format string, args ...interface{}) { _, _ = fmt.Fprintf(w, format+"\n", args...) }
	p("%s", periodLine(ans.Start, ans.End, loc))
	for _, s := range ans.Series {
		p("")
		p("%s", tagTitle(s.Tag))
		p("  %s", seriesSummary(s))
		printSeries(w, s, loc)
		if s.Truncated {
			p("  There are more. The next page: --start %s", iso(s.Next, loc))
			p("  Or fewer rows with --interval 1m, or all of them in a file: openedge history export %d", s.ID)
		}
	}
}

func periodLine(start, end int64, loc *time.Location) string {
	start, end = toSecond(start), toSecond(end)
	at := stamper(loc, start, end)
	return fmt.Sprintf("From %s to %s (%s)", at(start), at(end), loc)
}

// seriesSummary says what the rows are and where they come from.
func seriesSummary(s *history.Series) string {
	n := len(s.Times)
	switch {
	case s.Mode == history.Raw && n == 0 && s.Before == nil:
		return "No readings in this period, nor before it."
	case s.Mode == history.Raw && n == 0:
		return "No readings in this period: the value is the one it had when it began."
	case s.Mode == history.Raw && s.Truncated:
		return fmt.Sprintf("The first %d readings of the period, as they were stored", n)
	case s.Mode == history.Raw:
		return fmt.Sprintf("%s, as %s stored", counted(n, "reading"), wereWas(n))
	}
	return fmt.Sprintf("%s of %s, calculated from %s", counted(n, "interval"), s.Interval, sourceWords(s.Source))
}

func wereWas(n int) string {
	if n == 1 {
		return "it was"
	}
	return "they were"
}

func counted(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// noFigures: nothing of what was asked for exists for a STRING tag.
const noFigures = "The values are texts, which have no such figure: ask for the functions first, last, count or percent_good."

func printSeries(w io.Writer, s *history.Series, loc *time.Location) {
	if s.Mode == history.Raw {
		printReadings(w, s, loc)
		return
	}
	names := columnOrder(s)
	if len(names) == 0 {
		_, _ = fmt.Fprintf(w, "  %s\n", noFigures)
		return
	}
	head := []string{"FROM"}
	for _, name := range names {
		head = append(head, ">"+columnTitle(name, s))
	}
	times := slices.Clone(s.Times)
	if len(times) > 0 && !strings.HasSuffix(s.Interval, "ms") {
		times[0] = toSecond(times[0]) // where the period begins; the others are round
	}
	t, at := newTable(head...), stamper(loc, times...)
	for i, ms := range times {
		cells := []string{at(ms)}
		for _, name := range names {
			cells = append(cells, intervalCell(s, name, s.Columns[name][i]))
		}
		t.row(cells...)
	}
	if len(s.Times) > 0 {
		t.write(w, "  ")
	}
}

// columnOrder: a chart's columns, then the functions in their usual order.
func columnOrder(s *history.Series) []string {
	var names []string
	for _, f := range append([]history.Function{"value"}, history.Functions...) {
		if _, ok := s.Columns[string(f)]; ok {
			names = append(names, string(f))
		}
	}
	return names
}

func columnTitle(name string, s *history.Series) string {
	if name == "value" {
		if s.Line == history.Linear {
			return "AVERAGE"
		}
		return "VALUE AT THE END"
	}
	title := strings.ToUpper(strings.ReplaceAll(name, "_", " "))
	if unit := history.Function(name).Unit(s.Unit); unit != "" && unit != s.Unit {
		title += " (" + unit + ")"
	}
	return title
}

// valueFunctions give one of the tag's own values, so a state has its name.
var valueFunctions = []string{"min", "max", "first", "last"}

func intervalCell(s *history.Series, name string, v float64) string {
	isValue := slices.Contains(valueFunctions, name) || (name == "value" && s.Line != history.Linear)
	if isValue && (s.Text() || stateName(s.ValueLabels, v) != "") {
		return valueText(s.Tag, s.Texts, v)
	}
	return figure(history.Number(v), s.Decimals)
}

func printReadings(w io.Writer, s *history.Series, loc *time.Location) {
	times := slices.Clone(s.Times)
	if s.Before != nil {
		times = append(times, s.Before.Time)
	}
	t, at := newTable("TIME", ">VALUE", "QUALITY", ">AFTER", ""), stamper(loc, times...)
	last := int64(0)
	if s.Before != nil {
		b := s.Before
		t.row(at(b.Time), valueText(s.Tag, s.Texts, float64(b.Value)), paint(qualityColor(b.Quality), qualityWord(b.Quality)), "", "the reading before the period")
		last = b.Time
	}
	for i, ms := range s.Times {
		q, after := 0, ""
		if len(s.Quality) > 0 {
			q = s.Quality[i]
		}
		if last > 0 {
			after = lasting(time.Duration(ms-last) * time.Millisecond)
		}
		t.row(at(ms), valueText(s.Tag, s.Texts, s.Columns["value"][i]), paint(qualityColor(q), qualityWord(q)), after, "")
		last = ms
	}
	if len(t.rows) > 0 {
		t.write(w, "  ")
	}
}

// ---- range --------------------------------------------------------------------

func newHistoryRangeCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "range <tag>...",
		Short:   "First and last reading of some tags",
		Long:    "Since when, and until when, up to 50 tags have readings, and their last value.\n\n" + tagsHelp,
		Example: "  openedge history range temperatura pressione\n  openedge history range 1 2 3",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, client := cmd.Context(), historyClient()
			ids, err := resolveTags(ctx, client, args)
			if err != nil {
				return err
			}
			var ans struct {
				Tags []*history.Span `json:"tags"`
			}
			data, err := fetchInto(ctx, client, "/api/history/range?tag_ids="+joinIDs(ids), &ans)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			tags, loc, err := describeTags(ctx, client, ids)
			if err != nil {
				return err
			}
			printRange(cmd.OutOrStdout(), ans.Tags, tags, loc)
			return nil
		},
	}
}

// describeTags gives the names, units and labels of some tags, and the
// plant's zone, which only a query answers.
func describeTags(ctx context.Context, client *api.Client, ids []int) (map[int]*history.Tag, *time.Location, error) {
	var ans historyAnswer
	q := url.Values{"tag_ids": {joinIDs(ids)}, "start": {"now-1s"}, "limit": {"1"}, "mode": {"raw"}}
	if _, err := fetchInto(ctx, client, "/api/history/query?"+q.Encode(), &ans); err != nil {
		return nil, nil, err
	}
	tags := map[int]*history.Tag{}
	for _, s := range ans.Series {
		tags[s.ID] = s.Tag
	}
	return tags, zoneOf(ans.TZ), nil
}

func printRange(w io.Writer, spans []*history.Span, tags map[int]*history.Tag, loc *time.Location) {
	var times []int64
	for _, s := range spans {
		if s.First != nil {
			times = append(times, *s.First)
		}
		if s.Last != nil {
			times = append(times, s.Last.Time)
		}
	}
	t, at := newTable(">ID", "TAG", "FIRST READING", "LAST READING", ">AGO", ">LAST VALUE", "QUALITY"), stamper(loc, times...)
	for _, s := range spans {
		tag := tags[s.TagID]
		if tag == nil {
			continue
		}
		cells := []string{strconv.Itoa(s.TagID), tag.Path + " / " + tag.Name, "never", "never", "", "", ""}
		if s.First != nil {
			cells[2] = at(*s.First)
		}
		if l := s.Last; l != nil {
			value := s.Text
			if !tag.Text() {
				value = withUnit(valueText(tag, nil, float64(l.Value)), tag.Unit)
			}
			cells[3], cells[4], cells[5] = at(l.Time), ago(l.Time), value
			cells[6] = paint(qualityColor(l.Quality), qualityWord(l.Quality))
		}
		t.row(cells...)
	}
	t.write(w, "")
	_, _ = fmt.Fprintf(w, "Times in %s\n", loc)
}

func ago(ms int64) string {
	return lasting(max(0, time.Since(time.UnixMilli(ms))).Round(time.Second))
}

// ---- events -------------------------------------------------------------------

// historyEvent is a row of /api/history/events.
type historyEvent struct {
	Timestamp int64  `json:"timestamp"` // epoch ms
	Type      string `json:"type"`
	Source    string `json:"source"` // the gateway's name
	GatewayID int    `json:"gateway_id"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

func newHistoryEventsCmd() *cobra.Command {
	var (
		p              period
		gateway, limit int
	)
	c := &cobra.Command{
		Use:   "events",
		Short: "When the gateways went away and came back",
		Long: `Disconnections and connections of the gateways over a period: the reason of
most gaps in the history.

` + timesHelp,
		Example: "  openedge history events --start now-7d\n  openedge history events --gateway 2 --start yesterday --end today",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, client := cmd.Context(), historyClient()
			zone, err := plantZone(ctx, client, p.tz)
			if err != nil {
				return err
			}
			p.tz = zone.String()
			q := url.Values{}
			p.into(q)
			setNumber(q, "gateway_id", gateway)
			setNumber(q, "limit", limit)
			data, head, err := client.Fetch(ctx, http.MethodGet, "/api/history/events?"+q.Encode(), nil)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			var events []historyEvent
			if err := json.Unmarshal(data, &events); err != nil {
				return fmt.Errorf("unreadable answer: %w", err)
			}
			printEvents(cmd.OutOrStdout(), events, zone, head.Get("X-Truncated") != "")
			return nil
		},
	}
	p.flags(c.Flags(), "24 hours before the end")
	c.Flags().IntVar(&gateway, "gateway", 0, "Only this gateway")
	c.Flags().IntVar(&limit, "limit", 0, "The most recent ones, up to 5000 (the default)")
	return c
}

func printEvents(w io.Writer, events []historyEvent, loc *time.Location, more bool) {
	if len(events) == 0 {
		_, _ = fmt.Fprintln(w, "No gateway went away or came back in this period.")
		return
	}
	times := make([]int64, len(events))
	for i, e := range events {
		times[i] = e.Timestamp
	}
	t, at := newTable("TIME", ">GATEWAY", "NAME", "STATUS", "MESSAGE"), stamper(loc, times...)
	for _, e := range events {
		color := ColorRed
		if strings.EqualFold(e.Status, "online") {
			color = ColorGreen
		}
		t.row(at(e.Timestamp), strconv.Itoa(e.GatewayID), e.Source, paint(color, strings.ToLower(e.Status)), e.Message)
	}
	t.write(w, "")
	_, _ = fmt.Fprintf(w, "Times in %s\n", loc)
	if more {
		_, _ = fmt.Fprintln(w, "Only the most recent ones: there are more before them (--limit, or an earlier --end).")
	}
}

// fixedPeriod reads a period in a zone: the end is now when it is left out.
func fixedPeriod(p period, now time.Time, loc *time.Location) (from, to time.Time, err error) {
	if from, err = history.ParseTime(p.start, now, loc); err != nil {
		return from, to, fmt.Errorf("start: %w", err)
	}
	if to = now; p.end != "" {
		if to, err = history.ParseTime(p.end, now, loc); err != nil {
			return from, to, fmt.Errorf("end: %w", err)
		}
	}
	if !to.After(from) {
		return from, to, fmt.Errorf("the end must be after the start")
	}
	return from, to, nil
}

// plantZone is the zone asked for, the organization's, or the one its sites
// have in common: what the server takes for a question that names no tag.
func plantZone(ctx context.Context, client *api.Client, asked string) (*time.Location, error) {
	if asked = strings.TrimSpace(asked); asked != "" {
		loc, err := time.LoadLocation(asked)
		if err != nil || strings.EqualFold(asked, "local") {
			return nil, badUsage("unknown time zone %q: write it as Europe/Rome", asked)
		}
		return loc, nil
	}
	org := client.OrgID()
	if org == 0 {
		var me struct {
			OrgID *int `json:"org_id"`
		}
		if _, err := fetchInto(ctx, client, "/api/auth/me", &me); err != nil {
			return nil, err
		}
		if me.OrgID == nil {
			return time.UTC, nil
		}
		org = *me.OrgID
	}
	var o struct {
		Timezone string `json:"timezone"`
	}
	if _, err := fetchInto(ctx, client, "/api/organizations/"+strconv.Itoa(org), &o); err != nil {
		return nil, err
	}
	if o.Timezone != "" {
		return zoneOf(o.Timezone), nil
	}
	var sites []struct {
		OrgID    int    `json:"org_id"`
		Timezone string `json:"timezone"`
	}
	if _, err := fetchInto(ctx, client, "/api/sites", &sites); err != nil {
		return nil, err
	}
	common := ""
	for _, s := range sites {
		if s.OrgID != org || s.Timezone == "" || s.Timezone == common {
			continue
		}
		if common != "" {
			return time.UTC, nil
		}
		common = s.Timezone
	}
	return zoneOf(common), nil
}
