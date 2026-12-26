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

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// Saved trend views. A view is the query of the trend page's address
// (services/web-ui/src/lib/trendView.ts): pens=12~c1.h,15~c2&range=24h&live=1.

// trendViewRow is a view as /api/trend-views lists it.
type trendViewRow struct {
	ID        int       `json:"id"`
	Name      string    `json:"name"`
	Query     string    `json:"query"`
	CreatedBy *int      `json:"created_by,omitempty"`
	Author    string    `json:"author,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// viewPen is a tag of a view: hidden is switched off on the chart, line is
// drawn in place of the tag's own.
type viewPen struct {
	TagID  int
	Hidden bool
	Line   string
}

// trendView is what the command line needs of a view.
type trendView struct {
	pens   []viewPen
	values url.Values
}

// viewQuery is the query of a view, out of the address of the page too.
func viewQuery(address string) string {
	if i := strings.Index(address, "?"); i >= 0 {
		address = address[i+1:]
	}
	return strings.TrimSpace(address)
}

func readView(query string) (*trendView, error) {
	values, err := url.ParseQuery(query)
	if err != nil {
		return nil, fmt.Errorf("the view cannot be read: %w", err)
	}
	v := &trendView{values: values}
	for _, part := range strings.Split(values.Get("pens"), ",") {
		id, options, _ := strings.Cut(part, "~")
		n, err := strconv.Atoi(strings.TrimSpace(id))
		if err != nil || n <= 0 || slices.Contains(v.ids(), n) {
			continue
		}
		pen := viewPen{TagID: n}
		for _, o := range strings.Split(options, ".") {
			switch o {
			case "h":
				pen.Hidden = true
			case "ls":
				pen.Line = "step"
			case "ll":
				pen.Line = "linear"
			}
		}
		v.pens = append(v.pens, pen)
	}
	return v, nil
}

func (v *trendView) ids() []int {
	ids := make([]int, len(v.pens))
	for i, p := range v.pens {
		ids[i] = p.TagID
	}
	return ids
}

// rolling are the periods of the page that end now.
var rolling = map[string]time.Duration{
	"5m": 5 * time.Minute, "15m": 15 * time.Minute, "30m": 30 * time.Minute, "1h": time.Hour, "4h": 4 * time.Hour, "8h": 8 * time.Hour,
	"12h": 12 * time.Hour, "24h": 24 * time.Hour, "3d": 72 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour,
	"90d": 90 * 24 * time.Hour, "365d": 365 * 24 * time.Hour,
}

var (
	calendarPeriods = []string{"today", "yesterday", "week", "lastweek", "month", "lastmonth"}
	pastPeriods     = []string{"yesterday", "lastweek", "lastmonth"} // they do not end now
)

func knownPeriod(name string) bool {
	return rolling[name] > 0 || slices.Contains(calendarPeriods, name)
}

func periodNames() string {
	names := make([]string, 0, len(rolling))
	for name := range rolling {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return int((rolling[a] - rolling[b]) / time.Second) })
	return strings.Join(append(names, calendarPeriods...), ", ")
}

// between is when the view's period begins and ends, in the plant's days.
func (v *trendView) between(now time.Time, loc *time.Location) (from, to time.Time, err error) {
	name := v.values.Get("range")
	if d := rolling[name]; d > 0 {
		return now.Add(-d), now, nil
	}
	if slices.Contains(calendarPeriods, name) {
		from, to = calendarPeriod(name, now.In(loc))
		return from, to, nil
	}
	if v.values.Get("from") == "" { // as the page does
		return now.Add(-24 * time.Hour), now, nil
	}
	if from, err = instant(v.values.Get("from")); err != nil {
		return from, to, err
	}
	if to = now; v.values.Get("to") != "" {
		if to, err = instant(v.values.Get("to")); err != nil {
			return from, to, err
		}
	}
	return from, to, nil
}

// instant is an end of a fixed period: ISO, or epoch ms.
func instant(s string) (time.Time, error) {
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms), nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return t, fmt.Errorf("the view's period cannot be read: %w", err)
	}
	return t, nil
}

func calendarPeriod(name string, now time.Time) (from, to time.Time) {
	midnight := func(month time.Month, day int) time.Time {
		return time.Date(now.Year(), month, day, 0, 0, 0, 0, now.Location())
	}
	m, d := now.Month(), now.Day()
	monday := d - (int(now.Weekday())+6)%7
	switch name {
	case "yesterday":
		return midnight(m, d-1), midnight(m, d)
	case "week":
		return midnight(m, monday), now
	case "lastweek":
		return midnight(m, monday-7), midnight(m, monday)
	case "month":
		return midnight(m, 1), now
	case "lastmonth":
		return midnight(m-1, 1), midnight(m, 1)
	}
	return midnight(m, d), now
}

// periodText is the view's period: its name, or its ends in the plant's time.
func (v *trendView) periodText(loc *time.Location) string {
	if name := v.values.Get("range"); knownPeriod(name) {
		return name
	}
	from, to, err := v.between(time.Now(), loc)
	if err != nil || v.values.Get("from") == "" {
		return "24h"
	}
	at := stamper(loc, from.UnixMilli())
	return at(from.UnixMilli()) + " to " + at(to.UnixMilli())
}

func listViews(ctx context.Context, client *api.Client) ([]byte, []trendViewRow, error) {
	var views []trendViewRow
	data, err := fetchInto(ctx, client, "/api/trend-views", &views)
	return data, views, err
}

// findView looks a view up by name or by id.
func findView(ctx context.Context, client *api.Client, ref string) (*trendViewRow, error) {
	_, views, err := listViews(ctx, client)
	if err != nil {
		return nil, err
	}
	id, _ := strconv.Atoi(ref)
	var names []string
	for i := range views {
		if strings.EqualFold(views[i].Name, ref) {
			return &views[i], nil
		}
		names = append(names, views[i].Name)
	}
	for i := range views {
		if views[i].ID == id {
			return &views[i], nil
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no view %q: none is saved", ref)
	}
	return nil, fmt.Errorf("no view %q; there are: %s", ref, strings.Join(names, ", "))
}

// viewData answers a view's pens over its period, in the shape of the query
// API. Pens drawn with a line that is not the tag's own are asked apart: the
// API takes one line for all the tags of a question. Tags that were deleted
// after the view was saved are left out, and named in gone.
func viewData(ctx context.Context, client *api.Client, v *trendView, params url.Values) (data []byte, gone []int, err error) {
	if len(v.pens) == 0 {
		return nil, nil, errors.New("the view has no tags")
	}
	_, loc, err := describeTags(ctx, client, v.ids())
	if gone = missingTags(err); len(gone) > 0 {
		there := slices.DeleteFunc(slices.Clone(v.pens), func(p viewPen) bool { return slices.Contains(gone, p.TagID) })
		if len(there) == 0 {
			return nil, nil, errors.New("the tags of this view are no longer there, or not yours to see")
		}
		v = &trendView{pens: there, values: v.values}
		_, loc, err = describeTags(ctx, client, v.ids())
	}
	if err != nil {
		return nil, nil, err
	}
	from, to, err := v.between(time.Now(), loc)
	if err != nil {
		return nil, nil, err
	}
	setAll(params, "start", iso(from.UnixMilli(), loc), "end", iso(to.UnixMilli(), loc), "tz", loc.String())
	byLine := map[string][]int{}
	for _, p := range v.pens {
		line := p.Line
		if asked := params.Get("line"); asked != "" {
			line = asked
		}
		byLine[line] = append(byLine[line], p.TagID)
	}
	var answers [][]byte
	for line, ids := range byLine {
		q := url.Values{"tag_ids": {joinIDs(ids)}}
		for k, value := range params {
			q[k] = value
		}
		setAll(q, "line", line)
		answer, _, fetchErr := client.Fetch(ctx, http.MethodGet, "/api/history/query?"+q.Encode(), nil)
		if fetchErr != nil {
			return nil, nil, fetchErr
		}
		answers = append(answers, answer)
	}
	if len(answers) == 1 {
		return answers[0], gone, nil
	}
	data, err = joinAnswers(answers, v.ids())
	return data, gone, err
}

// missingTags are the tags the API refused a question for.
func missingTags(err error) []int {
	var se *api.StatusError
	if api.ErrorCode(err) != "tags_not_found" || !errors.As(err, &se) {
		return nil
	}
	var body struct {
		TagIDs []int `json:"tag_ids"`
	}
	if json.Unmarshal([]byte(se.Body), &body) != nil {
		return nil
	}
	return body.TagIDs
}

// joinAnswers makes one answer of several over the same period, with the tags
// in the order of ids.
func joinAnswers(answers [][]byte, ids []int) ([]byte, error) {
	series := map[int]json.RawMessage{}
	var whole map[string]json.RawMessage
	for _, data := range answers {
		if err := json.Unmarshal(data, &whole); err != nil {
			return nil, fmt.Errorf("unreadable answer: %w", err)
		}
		var some []json.RawMessage
		if err := json.Unmarshal(whole["series"], &some); err != nil {
			return nil, fmt.Errorf("unreadable answer: %w", err)
		}
		for _, one := range some {
			var tag struct {
				ID int `json:"id"`
			}
			if err := json.Unmarshal(one, &tag); err != nil {
				return nil, fmt.Errorf("unreadable answer: %w", err)
			}
			series[tag.ID] = one
		}
	}
	all := make([]json.RawMessage, 0, len(ids))
	for _, id := range ids {
		if one := series[id]; one != nil {
			all = append(all, one)
		}
	}
	joined, err := json.Marshal(all)
	if err != nil {
		return nil, err
	}
	whole["series"] = joined
	return json.Marshal(whole)
}

// ---- commands -----------------------------------------------------------------

func init() {
	c := &cobra.Command{
		Use:   "trends",
		Short: "Saved trend views: list, show, save, rename, delete, and their data",
		Long: `The views saved on the trend page: some tags, a period, a comparison, scales.
Everybody in the organization opens them; a view is replaced, renamed or
deleted by who saved it, or by an administrator.`,
	}
	c.AddCommand(newTrendsListCmd(), newTrendsShowCmd(), newTrendsSaveCmd(), newTrendsRenameCmd(), newTrendsDeleteCmd(), newTrendsDataCmd())
	rootCmd.AddCommand(c)
}

func newTrendsListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "The saved views",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, client := cmd.Context(), historyClient()
			data, views, err := listViews(ctx, client)
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if flagJSON {
				return rawJSON(w, data)
			}
			if len(views) == 0 {
				_, err = fmt.Fprintln(w, "No views are saved (openedge trends save).")
				return err
			}
			loc, err := plantZone(ctx, client, "")
			if err != nil {
				return err
			}
			t := newTable(">ID", "NAME", ">TAGS", "PERIOD", "BY", ">CHANGED")
			for _, v := range views {
				pens, when := "?", "?"
				if view, err := readView(v.Query); err == nil {
					pens, when = strconv.Itoa(len(view.pens)), view.periodText(loc)
				}
				t.row(strconv.Itoa(v.ID), v.Name, pens, when, v.Author, ago(v.UpdatedAt.UnixMilli())+" ago")
			}
			t.write(w, "")
			return nil
		},
	}
}

func newTrendsShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "show <name|id>",
		Short:   "What a view shows, and its address",
		Example: "  openedge trends show \"Boiler room\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, client := cmd.Context(), historyClient()
			row, err := findView(ctx, client, args[0])
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if flagJSON {
				return json.NewEncoder(w).Encode(row)
			}
			view, err := readView(row.Query)
			if err != nil {
				return err
			}
			rows, err := listTagRows(ctx, client, url.Values{"tag_ids": {joinIDs(view.ids())}})
			if err != nil {
				return err
			}
			loc, err := plantZone(ctx, client, "")
			if err != nil {
				return err
			}
			printView(w, row, view, rows.Tags, loc)
			return nil
		},
	}
}

func printView(w io.Writer, row *trendViewRow, view *trendView, tags []*tagRow, loc *time.Location) {
	by := ""
	if row.Author != "" {
		by = ", by " + row.Author
	}
	_, _ = fmt.Fprintf(w, "%s  (view %d%s)\nPeriod: %s\n", paint(ColorBold, row.Name), row.ID, by, view.periodText(loc))
	if cmp := view.values.Get("cmp"); cmp != "" {
		_, _ = fmt.Fprintf(w, "Compared with: %s\n", cmp)
	}
	byID := map[int]*tagRow{}
	for _, t := range tags {
		byID[t.ID] = t
	}
	t := newTable(">ID", "TAG", "UNIT", "ON THE CHART")
	for _, p := range view.pens {
		name, unit, on := "no longer there, or not yours to see", "", "yes"
		if tag := byID[p.TagID]; tag != nil {
			name, unit = tag.Path+" / "+tag.Name, tag.Unit
		}
		if p.Hidden {
			on = "switched off"
		}
		t.row(strconv.Itoa(p.TagID), name, unit, on)
	}
	t.write(w, "")
	_, _ = fmt.Fprintf(w, "Address: /trend?%s\n", row.Query)
}

func newTrendsSaveCmd() *cobra.Command {
	var (
		rng, start, end, tz, query string
		live, replace              bool
	)
	c := &cobra.Command{
		Use:   "save <name> <tag>...",
		Short: "Save a view of some tags",
		Long: `Save a view of some tags over a period: --range is one of
` + periodNames() + `,
or a fixed period with --start and --end. --query takes instead what follows
"/trend?" in the address of the page, with everything it says.

A name that is taken is refused unless --replace is given.

` + timesHelp + "\n" + tagsHelp,
		Example: `  openedge trends save "Boiler room" temperatura pressione --range 8h --live
  openedge trends save "Christmas stop" 1 5 --start 2026-12-24 --end 2026-12-27
  openedge trends save "Boiler room" --replace --query "pens=1~c1,5~c2.h&range=24h"`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, client := cmd.Context(), historyClient()
			if (query == "") == (len(args) == 1) {
				return badUsage("name some tags, or give a --query")
			}
			if query != "" && (rng != "" || live || (period{start, end, tz}) != (period{})) {
				return badUsage("--query says the period too: leave out the other options")
			}
			if query = viewQuery(query); query == "" {
				ids, err := resolveTags(ctx, client, args[1:])
				if err != nil {
					return err
				}
				if query, err = composeView(ctx, client, ids, rng, period{start, end, tz}, live); err != nil {
					return err
				}
			}
			data, err := saveView(ctx, client, args[0], query, replace)
			if api.ErrorCode(err) == "name_taken" {
				return fmt.Errorf("there is a view named %q already: --replace takes its place", args[0])
			}
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "View %q saved: /trend?%s\n", args[0], query)
			return err
		},
	}
	f := c.Flags()
	f.StringVar(&rng, "range", "", "The period, by name (default 24h)")
	f.StringVar(&start, "start", "", "Beginning of a fixed period")
	f.StringVar(&end, "end", "", "End of a fixed period (default: now)")
	f.StringVar(&tz, "tz", "", "IANA time zone of local times (default: the organization's)")
	f.BoolVar(&live, "live", false, "Follow the new readings (with a --range that ends now)")
	f.StringVar(&query, "query", "", "The address of the trend page, after /trend?")
	f.BoolVar(&replace, "replace", false, "Replace the view with this name")
	return c
}

// maxPens is what the trend page shows: it leaves out the tags after these.
const maxPens = 30

// composeView writes the query of a view of some tags.
func composeView(ctx context.Context, client *api.Client, ids []int, rng string, p period, live bool) (string, error) {
	if len(ids) > maxPens {
		return "", badUsage("a view has up to %d tags, not %d", maxPens, len(ids))
	}
	pens := make([]string, len(ids))
	for i, id := range ids {
		pens[i] = fmt.Sprintf("%d~c%d", id, i+1)
	}
	query := "pens=" + strings.Join(pens, ",")
	fixed := p.start != "" || p.end != ""
	switch {
	case live && (fixed || slices.Contains(pastPeriods, rng)):
		return "", badUsage("only a period that ends now is followed live")
	case !fixed:
		if rng == "" {
			rng = "24h"
		}
		if !knownPeriod(rng) {
			return "", badUsage("unknown period %q: use one of %s, or a start and an end", rng, periodNames())
		}
		query += "&range=" + rng
	case rng != "" || p.start == "":
		return "", badUsage("a fixed period has a start (and an end), and no range")
	default:
		loc, err := plantZone(ctx, client, p.tz)
		if err != nil {
			return "", err
		}
		from, to, err := fixedPeriod(p, time.Now(), loc)
		if err != nil {
			return "", usageError{err}
		}
		const utc = "2006-01-02T15:04:05.000Z"
		return query + "&from=" + from.UTC().Format(utc) + "&to=" + to.UTC().Format(utc), nil
	}
	if live {
		query += "&live=1"
	}
	return query, nil
}

func saveView(ctx context.Context, client *api.Client, name, query string, replace bool) ([]byte, error) {
	data, _, err := client.Fetch(ctx, http.MethodPost, "/api/trend-views", map[string]interface{}{"name": name, "query": query, "replace": replace})
	return data, err
}

func newTrendsRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "rename <name|id> <new name>",
		Short:   "Give a view another name",
		Example: "  openedge trends rename \"Boiler room\" \"Boilers\"",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, client := cmd.Context(), historyClient()
			row, err := findView(ctx, client, args[0])
			if err != nil {
				return err
			}
			if err = renameView(ctx, client, row, args[1]); err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), []byte(fmt.Sprintf(`{"id":%d}`, row.ID)))
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "View %q is now %q\n", row.Name, args[1])
			return err
		},
	}
}

func renameView(ctx context.Context, client *api.Client, row *trendViewRow, name string) error {
	_, _, err := client.Fetch(ctx, http.MethodPost, "/api/trend-views", map[string]interface{}{"id": row.ID, "name": name})
	if api.ErrorCode(err) == "name_taken" {
		return fmt.Errorf("there is a view named %q already: choose another name, or delete that one", name)
	}
	return err
}

func newTrendsDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name|id>",
		Short: "Delete a view",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, client := cmd.Context(), historyClient()
			row, err := findView(ctx, client, args[0])
			if err != nil {
				return err
			}
			if _, _, err = client.Fetch(ctx, http.MethodDelete, "/api/trend-views/"+strconv.Itoa(row.ID), nil); err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), []byte(fmt.Sprintf(`{"id":%d}`, row.ID)))
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "View %q deleted\n", row.Name)
			return err
		},
	}
}

func newTrendsDataCmd() *cobra.Command {
	var o queryFlags
	c := &cobra.Command{
		Use:   "data <name|id>",
		Short: "The values of a view's tags over its period",
		Long: `The values of a view's tags over its period, those switched off on the chart
too: what openedge history query answers, with the same options.`,
		Example: "  openedge trends data \"Boiler room\"\n  openedge trends data 3 --interval 1h --functions average,max --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.check(); err != nil {
				return err
			}
			ctx, client := cmd.Context(), historyClient()
			row, err := findView(ctx, client, args[0])
			if err != nil {
				return err
			}
			view, err := readView(row.Query)
			if err != nil {
				return err
			}
			q := o.values(nil)
			q.Del("tag_ids")
			data, gone, err := viewData(ctx, client, view, q)
			if err != nil {
				return err
			}
			leftOut := func(w io.Writer) {
				if len(gone) > 0 {
					_, _ = fmt.Fprintf(w, "\nLeft out, no longer there or not yours to see: tag %s\n", strings.ReplaceAll(joinIDs(gone), ",", ", "))
				}
			}
			if flagJSON {
				leftOut(cmd.ErrOrStderr())
				return rawJSON(cmd.OutOrStdout(), data)
			}
			var ans historyAnswer
			if err := json.Unmarshal(data, &ans); err != nil {
				return fmt.Errorf("unreadable answer: %w", err)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", paint(ColorBold, row.Name))
			printHistory(cmd.OutOrStdout(), &ans)
			leftOut(cmd.OutOrStdout())
			return nil
		},
	}
	o.howFlags(c.Flags())
	return c
}
