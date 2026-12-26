package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The history for an agent: the same questions as the command line, answered
// with instants in ISO 8601 with their offset, quality in words, states by
// name, and a size that fits a model's context. An answer is shortened by
// whole rows, and says how to get the rest.

// mcpHistoryTimeout is under mcpWriteTimeout: an answer that comes later has
// nobody waiting for it.
var mcpHistoryTimeout = 100 * time.Second

const (
	toolRows    = 100  // rows of a tag when nothing is said, for a chart's question
	toolRowsRaw = 500  // and for a question that names its rows
	toolRowsMax = 5000 // the most that can be asked for
)

// readOnlyTools are the read operations whose verb does not say it.
var readOnlyTools = map[string]bool{"query_history": true, "analyze_history": true, "export_history": true}

const (
	argTagsHelp = "Tags: ids, names, or paths (\"plc1/temperatura\"), as an array"
	argTimeHelp = "ISO 8601 with offset; or \"2026-12-24 18:00\" in the plant's time zone; or now, now-8h, today, yesterday, today-7d"
)

func propTags() interface{} {
	return map[string]interface{}{"type": "array", "description": argTagsHelp, "items": map[string]interface{}{"type": []string{"integer", "string"}}}
}

// withPeriod adds the arguments of a period.
func withPeriod(usual string, props map[string]interface{}) map[string]interface{} {
	props["start"] = propStr("Beginning (default: " + usual + "). " + argTimeHelp)
	props["end"] = propStr("End (default: now)")
	props["tz"] = propStr("IANA time zone of days and local times (default: the plant's)")
	return props
}

func withWhat(props map[string]interface{}) map[string]interface{} {
	props["interval"] = propStr("Calculate over intervals: 30s, 15m, 1h, 1d, 1w, 1mo, 1y (days and months are the plant's)")
	props["functions"] = propAny("What to calculate per interval, array or comma-separated: " + functionNames() +
		" (default average, min, max). increase is what a counter counted, resets included; integral is value × hours")
	props["mode"] = propStr("auto (default), raw (every reading as it was stored) or interval")
	props["max_rows"] = propInt(fmt.Sprintf("Most rows per tag (default %d, or %d with raw or an interval; up to %d)", toolRows, toolRowsRaw, toolRowsMax))
	return props
}

func historyTools() []mcpTool {
	return append(historyReadTools(), trendTools()...)
}

func historyReadTools() []mcpTool {
	return []mcpTool{
		{
			Name: "query_history",
			Description: "Historical values of up to 50 tags over a period (default: the last 24 hours). Without interval and mode: the readings " +
				"when they are few, otherwise intervals with average, min and max. mode=raw: every reading as it was stored. interval + functions: " +
				"figures weighted by time (a value that arrived once in eight hours counts for eight hours). Each series has columns and rows, the " +
				"reading before the period (the value it begins with), its unit and how it was read. Quality is good, uncertain or bad (no value: a gap); " +
				"a column is there only when some reading is not good. When truncated, go on from next_start or ask for a longer interval. " +
				"For one figure over the whole period use analyze_history.",
			InputSchema: jsonSchemaRequired(withPeriod("24 hours before the end", withWhat(map[string]interface{}{
				"tags": propTags(),
				"line": propStr("linear or step between two readings, in place of the tag's own"),
			})), []string{"tags"}),
		},
		{
			Name: "analyze_history",
			Description: "Statistics of up to 50 tags over a period (default: the last 24 hours), weighted by time: average, standard deviation, " +
				"percentiles, min and max and when they were, change, counter increase (resets included), integral (value × hours), slope per hour; how long " +
				"each state lasted (running hours of a pump), in hours and percent, and how many times; time beyond the alarm thresholds, and beyond above/below; percent_good is the part of the " +
				"time with a usable value: say it when it is low. With several tags also their correlation and the delay at which it is highest.",
			InputSchema: jsonSchemaRequired(withPeriod("24 hours before the end", map[string]interface{}{
				"tags":      propTags(),
				"above":     propAny("Array of values: also the time above each"),
				"below":     propAny("Array of values: also the time below each"),
				"line":      propStr("linear or step between two readings, in place of the tag's own"),
				"histogram": propBool("Also the hours spent in each band of values"),
			}), []string{"tags"}),
		},
		{
			Name: "export_history",
			Description: "The history of some tags as CSV text, when it is small (max_rows, default 500): one row per instant. A larger file is not " +
				"returned: the answer says how many rows it has at least and how the user downloads it, as CSV or Excel. Needs the export permission. " +
				"To calculate something use query_history or analyze_history instead.",
			InputSchema: jsonSchemaRequired(withPeriod("24 hours before the end", map[string]interface{}{
				"tags":      propTags(),
				"interval":  propStr("Figures over intervals (15m, 1h, 1d) in place of every reading"),
				"functions": propAny("What to calculate per interval, array or comma-separated (default average, min, max)"),
				"layout":    propStr("wide (a column per tag; default with an interval) or long (a row per tag and time; default for readings)"),
				"lang":      propStr("it: semicolons, decimal comma, local times, as Excel reads it in Italy; en (default)"),
				"max_rows":  propInt(fmt.Sprintf("Most rows to return here (default %d, up to %d)", toolRowsRaw, toolRowsMax)),
			}), []string{"tags"}),
		},
		{
			Name: "get_history_range",
			Description: "First and last stored reading of up to 50 tags, with the last value, its quality and its age: since when there is data, " +
				"which tags are silent, how old the last real reading is.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tags": propTags()}, []string{"tags"}),
		},
		{
			Name: "list_history_events",
			Description: "Disconnections of the gateways: when each went offline and came back over a period (default: the last 24 hours), oldest first. " +
				"They are the reason of most gaps in the history.",
			InputSchema: jsonSchema(withPeriod("24 hours before the end", map[string]interface{}{
				"gateway_id": propInt("Only this gateway"),
				"limit":      propInt("The most recent ones (default 200, up to 5000)"),
			})),
		},
		{
			Name: "get_storage_settings",
			Description: "How the readings of the tags are stored: mode change (when the value moves by the deadband or more, in the tag's unit), all, or " +
				"interval (one every min_interval_ms); min_interval_ms, the shortest time between two readings; max_interval_s, after which a reading is " +
				"stored even if nothing changed; how trends join the readings; readings of the last 24 hours and time of the last one; and the " +
				"installation's retention. Tags by name, a gateway, a search, or all.",
			InputSchema: jsonSchema(map[string]interface{}{
				"tags":       propTags(),
				"gateway_id": propInt("Only the tags of this gateway"),
				"search":     propStr("Part of the name, of the address or of the gateway"),
				"limit":      propInt("Most tags (default 100, up to 1000)"),
				"offset":     propInt("For the next page"),
			}),
		},
		{
			Name: "set_storage_settings",
			Description: "Change how some tags are stored (administrators), all or none; what is not given stays. Advice: change with a deadband of about the " +
				"sensor's accuracy for measures; all for data that arrives rarely (analyses, daily meter reads); interval for fast signals. Applies at once; " +
				"what is already stored does not change. historize=false stops storing: confirm with the user.",
			InputSchema: jsonSchema(map[string]interface{}{
				"tags":            propTags(),
				"gateway_id":      propInt("All the tags of this gateway, in place of tags"),
				"historize":       propBool("Store the readings or not"),
				"mode":            propStr("change, all or interval (needs min_interval_ms)"),
				"deadband":        propNum("Smallest change that is stored, in the tag's unit; 0: any"),
				"min_interval_ms": propInt("No more often than this; 0: no limit"),
				"max_interval_s":  propAny("Seconds after which a reading is stored even if nothing changed; 0: never; \"default\": the installation's"),
				"trend_line":      propStr("How trends join two readings: auto, linear or step"),
			}),
		},
		{
			Name: "set_history_max_interval",
			Description: "After how many seconds a value that does not change is stored again, for every tag of the installation that has no max_interval_s " +
				"of its own (global administrators; 600 when nobody changed it, see get_storage_settings). For some tags only use set_storage_settings. " +
				"Confirm with the user: shorter takes more disk in every organization.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"seconds": propInt("Up to a year; 0: only the changes are stored")}, []string{"seconds"}),
		},
	}
}

func trendTools() []mcpTool {
	view := propStr("Name or id of the view")
	return []mcpTool{
		{
			Name: "list_trend_notes",
			Description: "Notes written on the trends over a period (default: the last 30 days): what happened and when, of some tags or of all. " +
				"Read them before explaining an anomaly.",
			InputSchema: jsonSchema(withPeriod("30 days before now", map[string]interface{}{"tags": propTags()})),
		},
		{
			Name: "save_trend_note",
			Description: "Write a note on the trends, for an instant or a stretch of time, of one tag or of all; with note_id change that note " +
				"(its author or an administrator), and what is not given stays.",
			InputSchema: jsonSchema(map[string]interface{}{
				"text":    propStr("The note, up to 2000 characters (required for a new one)"),
				"tag":     propAny("Id, name or path of the tag it is about; none: all the trends"),
				"start":   propStr("The instant, or the beginning (default: now). " + argTimeHelp),
				"end":     propStr("The end, when it lasted; none empties it"),
				"tz":      propStr("IANA time zone of local times (default: the organization's)"),
				"note_id": propInt("The note to change"),
			}),
		},
		{
			Name:        "delete_trend_note",
			Description: "Delete a note from the trends (its author or an administrator).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"note_id": propInt("The note")}, []string{"note_id"}),
		},
		{
			Name:        "list_trend_views",
			Description: "The saved trend views of the organization: name, tags, period, author.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "get_trend_view",
			Description: "One saved trend view: its tags with names and units, period, comparison, and its address in the web interface.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"view": view}, []string{"view"}),
		},
		{
			Name: "save_trend_view",
			Description: "Save a trend view that everybody in the organization can open on the trend page: some tags over a period by name, or a fixed one. " +
				"A name that is taken is refused unless replace is true. With view and name it only gives a saved view another name.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"name":    propStr("Name, up to 100 characters"),
				"tags":    propTags(),
				"range":   propStr("Period by name: " + periodNames() + " (default 24h)"),
				"start":   propStr("Beginning of a fixed period, in place of range. " + argTimeHelp),
				"end":     propStr("End of a fixed period (default: now)"),
				"tz":      propStr("IANA time zone of local times (default: the organization's)"),
				"live":    propBool("Follow the new readings"),
				"query":   propStr("In place of the rest: the address of the trend page after /trend?"),
				"replace": propBool("Replace the view with this name"),
				"view":    propStr("Rename this one (its name or id) to name, with no other argument"),
			}, []string{"name"}),
		},
		{
			Name:        "delete_trend_view",
			Description: "Delete a saved trend view (its author or an administrator).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"view": view}, []string{"view"}),
		},
		{
			Name:        "get_trend_data",
			Description: "The values of a saved view's tags over its period, answered as query_history does.",
			InputSchema: jsonSchemaRequired(withWhat(map[string]interface{}{"view": view}), []string{"view"}),
		},
	}
}

// knownArguments refuses an argument that a tool does not have. One that is
// left aside in silence gives the answer to another question: from in place of
// start, and the last 24 hours pass for the week that was asked.
func knownArguments(name string, args askedArgs) error {
	tool, _ := classicTool(name)
	schema, _ := tool.InputSchema.(map[string]interface{})
	props, _ := schema["properties"].(map[string]interface{})
	for given := range args {
		if _, known := props[given]; known || props["tags"] != nil && slices.Contains(tagsNames, given) {
			continue
		}
		names := slices.Sorted(maps.Keys(props))
		return fmt.Errorf("there is no argument %q: it takes %s", given, strings.Join(names, ", "))
	}
	return nil
}

// historyTool runs one of historyTools.
func (s *mcpServer) historyTool(name string, args map[string]interface{}) (string, bool, error) {
	run, ok := map[string]func(context.Context, *api.Client, askedArgs) (interface{}, error){
		"query_history":            s.toolQueryHistory,
		"analyze_history":          toolAnalyzeHistory,
		"export_history":           toolExportHistory,
		"get_history_range":        toolHistoryRange,
		"list_history_events":      toolHistoryEvents,
		"get_storage_settings":     toolStorageSettings,
		"set_storage_settings":     toolSetStorage,
		"set_history_max_interval": toolSetMaxInterval,
		"list_trend_notes":         toolListNotes,
		"save_trend_note":          toolSaveNote,
		"delete_trend_note":        toolDeleteNote,
		"list_trend_views":         toolListViews,
		"get_trend_view":           toolGetView,
		"save_trend_view":          toolSaveView,
		"delete_trend_view":        toolDeleteView,
		"get_trend_data":           s.toolTrendData,
	}[name]
	if !ok {
		return "", false, nil
	}
	if err := knownArguments(name, args); err != nil {
		return "", true, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpHistoryTimeout) // for all its requests
	defer cancel()
	answer, err := run(ctx, s.client.WithTimeout(mcpHistoryTimeout), args)
	if err != nil {
		return "", true, err
	}
	out, err := marshaled(answer)
	return out, true, err
}

// ---- arguments ----------------------------------------------------------------

type askedArgs map[string]interface{}

func (a askedArgs) str(name string) string {
	if a[name] == nil {
		return ""
	}
	if n, ok := a[name].(float64); ok {
		return plain(n)
	}
	return strings.TrimSpace(strArg(a, name))
}

// list reads an array, or one text with commas.
func (a askedArgs) list(name string) []string {
	switch v := a[name].(type) {
	case nil:
		return nil
	case []interface{}:
		out := make([]string, 0, len(v))
		for i := range v {
			if s := (askedArgs{"v": v[i]}).str("v"); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		var out []string
		for _, s := range strings.Split(a.str(name), ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
}

func (a askedArgs) numbers(name string) ([]float64, error) {
	var out []float64
	for _, s := range a.list(name) {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not a number", name, s)
		}
		out = append(out, v)
	}
	return out, nil
}

func (a askedArgs) period() period { return period{a.str("start"), a.str("end"), a.str("tz")} }

// tagsNames: tag_id and tag_ids are what other tools call them, and an agent
// that writes them is understood.
var tagsNames = []string{"tags", "tag_ids", "tag_id", "tag"}

// tags resolves the tags asked for.
func (a askedArgs) tags(ctx context.Context, client *api.Client) ([]int, error) {
	for _, name := range tagsNames {
		if refs := a.list(name); len(refs) > 0 {
			return resolveTags(ctx, client, refs)
		}
	}
	return nil, errors.New("tags is required: ids, names or paths")
}

func (a askedArgs) namesTags() bool {
	return slices.ContainsFunc(tagsNames, func(name string) bool { return len(a.list(name)) > 0 })
}

// rows is how many rows of a tag to answer.
func (a askedArgs) rows(usual int) (int, error) {
	n := intArg(a, "max_rows")
	switch {
	case a["max_rows"] == nil:
		return usual, nil
	case n < 1 || n > toolRowsMax:
		return 0, fmt.Errorf("max_rows must be between 1 and %d", toolRowsMax)
	}
	return n, nil
}

// ---- values -------------------------------------------------------------------

// number is a calculated value with three digits more than the tag's own.
func number(v history.Number, decimals int) interface{} {
	f := float64(v)
	if !v.Known() {
		return nil
	}
	p := math.Pow(10, float64(decimals+3))
	if r := math.Round(f*p) / p; r != 0 || f == 0 {
		return r
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'g', 4, 64), 64)
	return r
}

// reading is one instant and its value.
type reading struct {
	Time    string      `json:"time"`
	Value   interface{} `json:"value"`
	State   string      `json:"state,omitempty"`
	Quality string      `json:"quality"`
}

// valueOf is a value as JSON: a text, a number, or null.
func valueOf(t *history.Tag, texts []string, v float64) interface{} {
	switch {
	case math.IsNaN(v):
		return nil
	case t.Text():
		if i := int(v); i >= 0 && i < len(texts) {
			return texts[i]
		}
		return nil
	}
	return tidy(v)
}

func readingOf(t *history.Tag, texts []string, r *history.Reading, loc *time.Location) *reading {
	if r == nil {
		return nil
	}
	return &reading{iso(r.Time, loc), valueOf(t, texts, float64(r.Value)), stateName(t.ValueLabels, float64(r.Value)), qualityWord(r.Quality)}
}

// ---- query --------------------------------------------------------------------

type toolSeries struct {
	TagID    int             `json:"tag_id"`
	Name     string          `json:"name"`
	Path     string          `json:"path"`
	Unit     string          `json:"unit,omitempty"`
	Line     history.Line    `json:"line"`
	Rows     string          `json:"rows_are"` // readings or intervals
	Interval string          `json:"interval,omitempty"`
	Source   string          `json:"source"`
	Quality  string          `json:"quality,omitempty"`
	Columns  []string        `json:"columns"`
	Data     [][]interface{} `json:"rows"`
	Before   *reading        `json:"before,omitempty"`
	Holds    string          `json:"last_value_holds_until,omitempty"`

	Truncated bool   `json:"truncated,omitempty"`
	Next      string `json:"next_start,omitempty"`
	Note      string `json:"note,omitempty"`

	times  []int64 // of the rows, for the next_start of a cut one
	next   int64
	states string // the names of a state's numbers
}

type toolHistory struct {
	Start  string        `json:"start"`
	End    string        `json:"end"`
	TZ     string        `json:"tz"`
	Series []*toolSeries `json:"series"`
	// LeftOut are the tags of a view that are no longer there.
	LeftOut []int `json:"left_out_tag_ids,omitempty"`
}

// question is what the query API is asked for, and how many rows of a tag are
// answered.
type question struct {
	url.Values
	rows int
	// chart: nothing was said of how, so the API chooses between the readings
	// and about rows intervals.
	chart bool
}

func historyQuestion(a askedArgs) (question, error) {
	q := question{Values: url.Values{}}
	interval, functions := a.str("interval"), strings.Join(a.list("functions"), ",")
	mode, err := modeFor(a.str("mode"), interval, functions)
	if err != nil {
		return q, err
	}
	setAll(q.Values, "mode", mode, "interval", interval, "functions", functions, "line", a.str("line"))
	q.chart = mode == "" && interval == "" && functions == "" || mode == string(history.Auto)
	usual := toolRowsRaw
	if q.chart {
		usual = toolRows
	}
	if q.rows, err = a.rows(usual); err != nil {
		return q, err
	}
	switch {
	case mode == string(history.Raw):
		q.Set("limit", strconv.Itoa(q.rows))
	case interval == "":
		q.Set("points", strconv.Itoa(q.rows))
		q.rows += 2 // the parts of an interval at the two ends
	}
	return q, nil
}

func (s *mcpServer) toolQueryHistory(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	q, err := historyQuestion(a)
	if err != nil {
		return nil, err
	}
	ids, err := a.tags(ctx, client)
	if err != nil {
		return nil, err
	}
	q.Set("tag_ids", joinIDs(ids))
	a.period().into(q.Values)
	var ans historyAnswer
	if _, err := fetchInto(ctx, client, "/api/history/query?"+q.Encode(), &ans); err != nil {
		return nil, err
	}
	return s.answerHistory(ctx, client, &ans, q)
}

func (s *mcpServer) toolTrendData(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	q, err := historyQuestion(a)
	if err != nil {
		return nil, err
	}
	_, view, err := toolView(ctx, client, a)
	if err != nil {
		return nil, err
	}
	data, gone, err := viewData(ctx, client, view, q.Values)
	if err != nil {
		return nil, err
	}
	var ans historyAnswer
	if err := json.Unmarshal(data, &ans); err != nil {
		return nil, fmt.Errorf("unreadable answer: %w", err)
	}
	out, err := s.answerHistory(ctx, client, &ans, q)
	if err != nil {
		return nil, err
	}
	out.LeftOut = gone
	return out, nil
}

func (s *mcpServer) answerHistory(ctx context.Context, client *api.Client, ans *historyAnswer, q question) (*toolHistory, error) {
	if q.chart {
		if err := summarize(ctx, client, ans, q.rows); err != nil {
			return nil, err
		}
	}
	return s.shapeHistory(ans, q.rows), nil
}

// summarize asks again, over intervals, for the measures whose readings are
// more than the rows wanted: for a chart the API gives up to 500 of them
// whatever it is asked, and the first hundred say nothing of the period. The
// changes of a state are left as they are: their first rows are answered.
func summarize(ctx context.Context, client *api.Client, ans *historyAnswer, rows int) error {
	var ids []int
	for _, x := range ans.Series {
		if x.Mode == history.Raw && x.Line == history.Linear && len(x.Times) > rows {
			ids = append(ids, x.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	loc := zoneOf(ans.TZ)
	q := url.Values{"tag_ids": {joinIDs(ids)}, "start": {iso(ans.Start, loc)}, "end": {iso(ans.End, loc)}, "tz": {ans.TZ},
		"mode": {string(history.Intervals)}, "points": {strconv.Itoa(max(1, rows-2))}, "line": {string(history.Linear)}}
	var again historyAnswer
	if _, err := fetchInto(ctx, client, "/api/history/query?"+q.Encode(), &again); err != nil {
		return err
	}
	byID := map[int]*history.Series{}
	for _, x := range again.Series {
		byID[x.ID] = x
	}
	for i, x := range ans.Series {
		if better := byID[x.ID]; better != nil {
			ans.Series[i] = better
		}
	}
	return nil
}

// shapeHistory writes an answer for an agent, within the size a result may
// have.
func (s *mcpServer) shapeHistory(ans *historyAnswer, rows int) *toolHistory {
	loc := zoneOf(ans.TZ)
	out := &toolHistory{Start: iso(ans.Start, loc), End: iso(ans.End, loc), TZ: ans.TZ}
	for _, x := range ans.Series {
		t := shapeSeries(x, loc)
		t.cut(rows, loc)
		out.Series = append(out.Series, t)
	}
	out.fit(s.answerLimit(), loc)
	return out
}

// fit halves the largest series, again and again, until the answer has a size.
func (h *toolHistory) fit(limit int, loc *time.Location) {
	sizes, all := make([]int, len(h.Series)), 200 // for what is around the series
	for i, t := range h.Series {
		sizes[i] = jsonLen(t)
		all += sizes[i]
	}
	for all > limit {
		largest := -1
		for i, t := range h.Series {
			if len(t.Data) > 1 && (largest < 0 || sizes[i] > sizes[largest]) {
				largest = i
			}
		}
		if largest < 0 {
			return
		}
		t := h.Series[largest]
		t.cut(len(t.Data)/2, loc)
		all -= sizes[largest]
		sizes[largest] = jsonLen(t)
		all += sizes[largest]
	}
}

// answerLimit is how large an answer may be. A script of code mode reads it
// itself, so it may be much larger than what a model is given.
func (s *mcpServer) answerLimit() int {
	if s.inScript {
		return 5_000_000
	}
	return mcpMaxOutputBytes
}

func jsonLen(v interface{}) int {
	data, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(data)
}

// cut keeps the first rows and says where the others begin.
func (t *toolSeries) cut(rows int, loc *time.Location) {
	if len(t.Data) > rows {
		t.next = t.times[rows]
		t.Data, t.times = t.Data[:rows], t.times[:rows]
		t.Truncated = true
	}
	if !t.Truncated {
		return
	}
	t.Next = iso(t.next, loc)
	t.Holds = ""
	t.Note = strings.TrimSpace(fmt.Sprintf("Only the first %d rows: the next ones with start = next_start, or a longer interval for the whole period. %s", len(t.Data), t.states))
}

func shapeSeries(x *history.Series, loc *time.Location) *toolSeries {
	t := &toolSeries{TagID: x.ID, Name: x.Name, Path: x.Path, Unit: x.Unit, Line: x.Line, Source: sourceWords(x.Source),
		Interval: x.Interval, times: x.Times, Data: [][]interface{}{}, Before: readingOf(x.Tag, x.Texts, x.Before, loc)}
	if x.Mode == history.Raw {
		t.shapeReadings(x, loc)
	} else {
		t.shapeIntervals(x, loc)
	}
	if x.KnownUntil > 0 {
		t.Holds = iso(x.KnownUntil, loc)
	}
	if x.Truncated {
		t.Truncated, t.next = true, x.Next
	}
	return t
}

func (t *toolSeries) shapeReadings(x *history.Series, loc *time.Location) {
	t.Rows, t.Columns = "readings", []string{"time", "value"}
	labeled := len(x.ValueLabels) > 0
	if labeled {
		t.Columns = append(t.Columns, "state")
	}
	if len(x.Quality) > 0 {
		t.Columns = append(t.Columns, "quality")
	} else if len(x.Times) > 0 {
		t.Quality = "all good"
	}
	for i, ms := range x.Times {
		v := x.Columns["value"][i]
		row := []interface{}{iso(ms, loc), valueOf(x.Tag, x.Texts, v)}
		if labeled {
			row = append(row, stateName(x.ValueLabels, v))
		}
		if len(x.Quality) > 0 {
			row = append(row, qualityWord(x.Quality[i]))
		}
		t.Data = append(t.Data, row)
	}
	if len(x.Times) == 0 {
		t.Note = "No readings in this period: the value is the one in before."
		if x.Before == nil {
			t.Note = "No readings in this period, nor before it."
		}
	}
}

func (t *toolSeries) shapeIntervals(x *history.Series, loc *time.Location) {
	names := columnOrder(x)
	t.Rows, t.Columns = "intervals", []string{"time"}
	if len(names) == 0 {
		t.Note = noFigures
		return
	}
	for _, name := range names {
		if name == "value" { // a chart's: the average, or for a step the value at the end
			if name = string(history.Average); x.Line != history.Linear {
				name = string(history.Last)
			}
		}
		t.Columns = append(t.Columns, name)
	}
	for i, ms := range x.Times {
		row := []interface{}{iso(ms, loc)}
		for _, name := range names {
			v := x.Columns[name][i]
			if x.Text() && (name == "first" || name == "last" || name == "value") {
				row = append(row, valueOf(x.Tag, x.Texts, v))
				continue
			}
			row = append(row, number(history.Number(v), x.Decimals))
		}
		t.Data = append(t.Data, row)
	}
	if len(x.ValueLabels) > 0 {
		t.states = "States: " + labelsText(x.ValueLabels)
		t.Note = t.states
	}
}

func labelsText(labels map[string]string) string {
	data, _ := json.Marshal(labels) // in the order of the keys
	return string(data)
}

// ---- analysis -----------------------------------------------------------------

type toolState struct {
	Value   interface{} `json:"value"`
	State   string      `json:"state,omitempty"`
	Hours   float64     `json:"hours"`
	Percent float64     `json:"percent"`
	Times   int         `json:"times"`
	Longest float64     `json:"longest_hours"`
}

type toolLimit struct {
	Name    string  `json:"limit"`
	Value   float64 `json:"value"`
	Hours   float64 `json:"hours_beyond"`
	Percent float64 `json:"percent"`
	Times   int     `json:"times"`
	Longest float64 `json:"longest_hours"`
}

func hours(seconds float64) float64 { return math.Round(seconds/3600*1e4) / 1e4 }
func round2(v float64) float64      { return math.Round(v*100) / 100 }

func toolAnalyzeHistory(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	ids, err := a.tags(ctx, client)
	if err != nil {
		return nil, err
	}
	above, err := a.numbers("above")
	if err != nil {
		return nil, err
	}
	below, err := a.numbers("below")
	if err != nil {
		return nil, err
	}
	_, rep, err := fetchReport(ctx, client, ids, a.period(), a.str("line"), sides(above, below))
	if err != nil {
		return nil, err
	}
	loc := zoneOf(rep.TZ)
	tags := make([]map[string]interface{}, len(rep.Tags))
	for i, t := range rep.Tags {
		tags[i] = shapeAnalysis(t, loc, boolArg(a, "histogram"))
	}
	out := map[string]interface{}{"start": iso(rep.Start, loc), "end": iso(rep.End, loc), "tz": rep.TZ, "tags": tags}
	if len(rep.Correlations) > 0 {
		names, pairs := reportNames(rep), make([]map[string]interface{}, len(rep.Correlations))
		for i, c := range rep.Correlations {
			pairs[i] = map[string]interface{}{"a": names[c.A], "b": names[c.B], "r": number(c.R, 0), "best_r": number(c.BestR, 0),
				"best_when": lagWords(names[c.A], names[c.B], c)}
		}
		out["correlations"] = pairs
	}
	return out, nil
}

func shapeAnalysis(t *history.Analysis, loc *time.Location, histogram bool) map[string]interface{} {
	out := map[string]interface{}{
		"tag_id": t.ID, "name": t.Name, "path": t.Path, "unit": t.Unit, "source": sourceWords(t.Source),
		"readings": t.Readings, "uncertain_readings": t.Uncertain, "bad_readings": t.BadReadings,
		"percent_good": number(t.PercentGood, 0), "hours_bad": hours(float64(t.BadSeconds)),
		"longest_silence_hours": hours(float64(t.LongestSilence)),
		"last_reading":          readingOf(t.Tag, nil, t.Last, loc),
	}
	if t.Text() {
		delete(out, "last_reading") // its value is a number of ours
	}
	if !t.Discrete() {
		d := t.Decimals
		for name, v := range map[string]history.Number{"average": t.Average, "average_of_readings": t.SampleAverage, "stddev": t.StdDev,
			"min": t.Min, "max": t.Max, "change": t.Delta, "increase": t.Increase, "slope_per_hour": t.Slope} {
			out[name] = number(v, d)
		}
		out["integral"] = map[string]interface{}{"value": number(t.Integral, d), "unit": history.Integral.Unit(t.Unit)}
		if t.Min.Known() {
			out["min_at"], out["max_at"] = iso(t.MinAt, loc), iso(t.MaxAt, loc)
		}
		if len(t.Percentiles) > 0 {
			p := map[string]interface{}{}
			for name, v := range t.Percentiles {
				p[name] = number(v, d)
			}
			out["percentiles"] = p
		}
	}
	if histogram && t.Histogram != nil {
		out["histogram"] = shapeHistogram(t.Histogram)
	}
	if len(t.States) > 0 {
		out["states"] = shapeStates(t)
	}
	if len(t.Limits) > 0 {
		limits := make([]toolLimit, len(t.Limits))
		for i, l := range t.Limits {
			limits[i] = toolLimit{l.Name, l.Value, hours(l.Seconds), round2(l.Percent), l.Times, hours(l.Longest)}
		}
		out["limits"] = limits
	}
	return out
}

// shapeHistogram: between edges[i] and edges[i+1] for hours[i].
func shapeHistogram(h *history.Histogram) map[string]interface{} {
	spent := make([]float64, len(h.Hours))
	for i, v := range h.Hours {
		spent[i] = round2(v)
	}
	return map[string]interface{}{"edges": h.Edges, "hours": spent}
}

func shapeStates(t *history.Analysis) []toolState {
	out := make([]toolState, len(t.States))
	for i, x := range t.States {
		out[i] = toolState{float64(x.Value), x.Label, hours(x.Seconds), round2(x.Percent), x.Entries, hours(x.Longest)}
		if t.Text() {
			out[i].Value, out[i].State = x.Label, ""
		}
	}
	return out
}

// ---- export -------------------------------------------------------------------

func toolExportHistory(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	rows, err := a.rows(toolRowsRaw)
	if err != nil {
		return nil, err
	}
	interval, functions := a.str("interval"), strings.Join(a.list("functions"), ",")
	if interval == "" && functions != "" {
		return nil, errors.New("functions are calculated over an interval: give one (15m, 1h, 1d), or leave them out for every reading")
	}
	ids, err := a.tags(ctx, client)
	if err != nil {
		return nil, err
	}
	q := url.Values{"tag_ids": {joinIDs(ids)}, "format": {"csv"}}
	a.period().into(q)
	setAll(q, "interval", interval, "functions", functions, "layout", a.str("layout"), "lang", a.str("lang"))
	// The file may have millions of rows: whether it is small is known before
	// the server makes it.
	var many bool
	if interval == "" {
		many, err = moreReadings(ctx, client, ids, a.period(), rows)
	} else {
		many, err = moreIntervals(ctx, client, ids, a.period(), interval, rows)
	}
	if err != nil {
		return nil, err
	}
	if many {
		return download(ids, q, fmt.Sprintf("more than %d", rows)), nil
	}
	resp, err := client.Send(ctx, http.MethodGet, "/api/history/export?"+q.Encode(), nil)
	if err != nil {
		return nil, exportFailed(err)
	}
	defer func() { _ = resp.Body.Close() }()
	made, _ := strconv.Atoi(resp.Header.Get("X-Rows"))
	if made > rows {
		return download(ids, q, strconv.Itoa(made)), nil
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("the file was not received whole: %w", err)
	}
	if len(data) > mcpMaxOutputBytes*3/4 {
		return download(ids, q, strconv.Itoa(made)), nil
	}
	return map[string]interface{}{"file": serverName(resp.Header.Get("Content-Disposition"), "csv"), "rows": made,
		"csv": strings.TrimPrefix(string(data), "\ufeff")}, nil
}

// moreReadings tells whether the tags have more readings than fit.
func moreReadings(ctx context.Context, client *api.Client, ids []int, p period, rows int) (bool, error) {
	left := rows
	for from := 0; from < len(ids); from += 50 {
		q := url.Values{"tag_ids": {joinIDs(ids[from:min(from+50, len(ids))])}, "mode": {"raw"}, "limit": {strconv.Itoa(rows)}}
		p.into(q)
		var ans historyAnswer
		if _, err := fetchInto(ctx, client, "/api/history/query?"+q.Encode(), &ans); err != nil {
			return false, err
		}
		for _, s := range ans.Series {
			if left -= len(s.Times); s.Truncated || left < 0 {
				return true, nil
			}
		}
	}
	return false, nil
}

// moreIntervals tells whether the period has more intervals than fit. The
// server says what the period is: it knows the plant's zone.
func moreIntervals(ctx context.Context, client *api.Client, ids []int, p period, interval string, rows int) (bool, error) {
	length, err := history.ParseInterval(interval)
	if err != nil {
		return false, err
	}
	q := url.Values{"tag_ids": {strconv.Itoa(ids[0])}, "mode": {"raw"}, "limit": {"1"}}
	p.into(q)
	var ans historyAnswer
	if _, err = fetchInto(ctx, client, "/api/history/query?"+q.Encode(), &ans); err != nil {
		return false, err
	}
	bounds, err := length.Bounds(time.UnixMilli(ans.Start), time.UnixMilli(ans.End), zoneOf(ans.TZ))
	return len(bounds)-1 > rows, err
}

// download says how a person gets a file too large for this answer.
func download(ids []int, q url.Values, rows string) map[string]interface{} {
	command := "openedge history export " + strings.ReplaceAll(joinIDs(ids), ",", " ")
	for _, f := range [][2]string{{"start", "--start"}, {"end", "--end"}, {"tz", "--tz"}, {"interval", "--interval"},
		{"functions", "--functions"}, {"layout", "--layout"}, {"lang", "--lang"}} {
		if v := q.Get(f[0]); v != "" {
			command += " " + f[1] + " \"" + v + "\""
		}
	}
	return map[string]interface{}{
		"rows": rows,
		"note": "Too large for an answer here: nothing was returned. For a result use analyze_history, or query_history with an interval. " +
			"The user downloads the file with the export button of the trend page, with the command (-o file.xlsx for Excel), or with the request.",
		"command": command,
		"request": "GET /api/history/export?" + q.Encode(),
	}
}

// ---- range, events ------------------------------------------------------------

func toolHistoryRange(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	ids, err := a.tags(ctx, client)
	if err != nil {
		return nil, err
	}
	var ans struct {
		Tags []*history.Span `json:"tags"`
	}
	if _, err = fetchInto(ctx, client, "/api/history/range?tag_ids="+joinIDs(ids), &ans); err != nil {
		return nil, err
	}
	tags, loc, err := describeTags(ctx, client, ids)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]interface{}, 0, len(ans.Tags))
	for _, span := range ans.Tags {
		t := tags[span.TagID]
		if t == nil {
			continue
		}
		row := map[string]interface{}{"tag_id": t.ID, "name": t.Name, "path": t.Path, "unit": t.Unit, "first": nil, "last": nil}
		if span.First != nil {
			row["first"] = iso(*span.First, loc)
		}
		if span.Last != nil {
			last := readingOf(t, nil, span.Last, loc)
			if t.Text() {
				last.Value = span.Text
			}
			row["last"], row["age_seconds"] = last, ageSeconds(span.Last.Time)
		}
		out = append(out, row)
	}
	return map[string]interface{}{"tz": loc.String(), "tags": out}, nil
}

func ageSeconds(ms int64) int64 { return max(0, int64(time.Since(time.UnixMilli(ms))/time.Second)) }

func toolHistoryEvents(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	p := a.period()
	loc, err := plantZone(ctx, client, p.tz)
	if err != nil {
		return nil, err
	}
	p.tz = loc.String()
	limit := intArg(a, "limit")
	if limit == 0 {
		limit = 200
	}
	q := url.Values{}
	p.into(q)
	setNumber(q, "limit", limit)
	setNumber(q, "gateway_id", intArg(a, "gateway_id"))
	data, head, err := client.Fetch(ctx, http.MethodGet, "/api/history/events?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var events []historyEvent
	if err := json.Unmarshal(data, &events); err != nil {
		return nil, fmt.Errorf("unreadable answer: %w", err)
	}
	rows := make([]map[string]interface{}, len(events))
	for i, e := range events {
		rows[i] = map[string]interface{}{"time": iso(e.Timestamp, loc), "gateway_id": e.GatewayID, "gateway": e.Source,
			"status": strings.ToLower(e.Status), "message": e.Message}
	}
	out := map[string]interface{}{"tz": loc.String(), "events": rows}
	if head.Get("X-Truncated") != "" {
		out["truncated"] = fmt.Sprintf("Only the %d most recent ones: end = the time of the first one for those before.", len(rows))
	}
	return out, nil
}
