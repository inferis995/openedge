package cmd

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// askTool calls a tool, which must succeed, and reads its answer into to.
func askTool(t *testing.T, name string, args map[string]interface{}, to interface{}) {
	t.Helper()
	res := callTool(t, &mcpServer{client: GetClient()}, name, args)
	if res.IsError {
		t.Fatalf("%s: %s", name, res.Content[0].Text)
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), to); err != nil {
		t.Fatalf("%s: %v in %s", name, err, res.Content[0].Text)
	}
}

func toolError(t *testing.T, name string, args map[string]interface{}) string {
	t.Helper()
	res := callTool(t, &mcpServer{client: GetClient()}, name, args)
	if !res.IsError {
		t.Fatalf("%s %v is answered: %s", name, args, res.Content[0].Text)
	}
	return res.Content[0].Text
}

// readings are n of them, a minute apart.
func readings(tag *history.Tag, n int) *history.Series {
	x := &history.Series{Tag: tag, Mode: history.Raw, Source: "raw", Columns: map[string]history.Column{}}
	for i := 0; i < n; i++ {
		x.Times = append(x.Times, 1766500000000+int64(i)*60000)
		x.Columns["value"] = append(x.Columns["value"], float64(i%2))
	}
	return x
}

type series struct {
	TagID   int             `json:"tag_id"`
	RowsAre string          `json:"rows_are"`
	Quality string          `json:"quality"`
	Columns []string        `json:"columns"`
	Rows    [][]interface{} `json:"rows"`
	Before  *reading        `json:"before"`
	Next    string          `json:"next_start"`
	Note    string          `json:"note"`
}

func TestQueryHistoryTool(t *testing.T) {
	core := newHistoryCore(t)
	bad := &history.Series{Tag: temperatura, Mode: history.Raw, Source: "raw", Times: []int64{1766500000000, 1766500060000}, Quality: []int{1, 2},
		Columns: map[string]history.Column{"value": {63.629999999999995, math.NaN()}}, Before: &history.Reading{Time: 1766400000000, Value: 5}}
	recipe := &history.Series{Tag: ricetta, Mode: history.Raw, Source: "raw", Times: []int64{1766500000000},
		Columns: map[string]history.Column{"value": {1}}, Texts: []string{"Bianca", "Rossa 12"}}
	core.reply["/api/history/query"] = answerJSON(historyAnswer{Start: 1766500000000, End: 1766586400000, TZ: "Europe/Rome",
		Series: []*history.Series{bad, readings(pompa, 1), recipe}})
	var got struct {
		Start  string
		Series []series
	}
	askTool(t, "query_history", map[string]interface{}{"tags": []interface{}{"temperatura", 3.0, "7"}, "mode": "raw", "max_rows": 20}, &got)
	if got.Start != "2025-12-23T15:26:40+01:00" {
		t.Errorf("times have their offset: %s", got.Start)
	}
	if s := got.Series[0]; !slices.Equal(s.Columns, []string{"time", "value", "quality"}) || s.Rows[0][1] != 63.63 || s.Rows[0][2] != "uncertain" ||
		s.Rows[1][1] != nil || s.Rows[1][2] != "bad" || s.Before == nil || s.Before.Quality != "good" {
		t.Errorf("a measure: %+v", s)
	}
	if s := got.Series[1]; s.Quality != "all good" || s.Rows[0][2] != "Ferma" {
		t.Errorf("a state: %+v", s)
	}
	if s := got.Series[2]; s.Rows[0][1] != "Rossa 12" {
		t.Errorf("a text: %+v", s)
	}
	if q := core.last("/api/history/query"); q.Get("tag_ids") != "1,3,7" || q.Get("limit") != "20" || q.Get("mode") != "raw" {
		t.Errorf("asked %v", q)
	}
}

// Readings are more than fit: a measure is asked again over intervals, so the
// answer covers the period; a state keeps its first changes, and says so.
func TestQueryHistoryCoversThePeriod(t *testing.T) {
	core := newHistoryCore(t)
	core.reply["/api/history/query"] = func(w http.ResponseWriter, r *http.Request) {
		ans := historyAnswer{Start: 1766500000000, End: 1766600000000, TZ: "Europe/Rome", Series: []*history.Series{readings(temperatura, 400), readings(pompa, 400)}}
		if q := r.URL.Query(); q.Get("mode") == "interval" {
			if q.Get("tag_ids") != "1" || q.Get("points") != "50" {
				t.Errorf("asked again %v", q)
			}
			x := readings(temperatura, 50)
			x.Mode, x.Interval, x.Columns = history.Intervals, "20m", map[string]history.Column{"value": x.Columns["value"]}
			ans.Series = []*history.Series{x}
		}
		answerJSON(ans)(w, r)
	}
	var got struct{ Series []series }
	askTool(t, "query_history", map[string]interface{}{"tags": []interface{}{1, 3}, "max_rows": 50}, &got)
	if s := got.Series[0]; s.RowsAre != "intervals" || !slices.Equal(s.Columns, []string{"time", "average"}) || len(s.Rows) != 50 || s.Next != "" {
		t.Errorf("a measure: %+v", s)
	}
	if s := got.Series[1]; s.RowsAre != "readings" || len(s.Rows) != 52 || s.Next != iso(1766500000000+52*60000, zoneOf("Europe/Rome")) {
		t.Errorf("a state: %d rows, next %s", len(s.Rows), s.Next)
	}
}

// An argument that a tool does not have is refused: left aside in silence, it
// gives the answer to another question.
func TestUnknownArgumentsAreRefused(t *testing.T) {
	core := newHistoryCore(t)
	for name, args := range map[string]map[string]interface{}{
		"query_history":        {"tags": 1.0, "from": "now-7d", "to": "now"},
		"analyze_history":      {"tags": 1.0, "high": 80},
		"set_storage_settings": {"tags": 1.0, "mode": "all", "min_interval_s": 5},
		"save_trend_note":      {"text": "x", "tag": 1.0, "note": "y"},
		"list_trend_views":     {"name": "x"},
	} {
		if msg := toolError(t, name, args); !strings.Contains(msg, "there is no argument") || !strings.Contains(msg, "it takes ") {
			t.Errorf("%s: %s", name, msg)
		}
	}
	if len(core.seen) != 0 {
		t.Errorf("asked %v", core.calls())
	}
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "UTC", Series: []*history.Series{readings(temperatura, 1)}})
	for _, name := range tagsNames {
		var any interface{}
		askTool(t, "query_history", map[string]interface{}{name: 1.0, "org_id": 2.0}, &any)
	}
	var stored struct{ Tags []map[string]interface{} }
	askTool(t, "get_storage_settings", map[string]interface{}{"tag": "temperatura"}, &stored)
	if len(stored.Tags) != 1 {
		t.Errorf("the settings of one tag, not of %d", len(stored.Tags))
	}
}

// The names of the states are needed to read the rows, cut or not.
func TestCutRowsKeepTheNamesOfTheStates(t *testing.T) {
	core := newHistoryCore(t)
	x := readings(pompa, 100)
	x.Mode, x.Interval = history.Intervals, "1m"
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "UTC", Series: []*history.Series{x}})
	var got struct{ Series []series }
	askTool(t, "query_history", map[string]interface{}{"tags": 3.0, "interval": "1m", "max_rows": 10}, &got)
	if s := got.Series[0]; len(s.Rows) >= 100 || !strings.Contains(s.Note, "next_start") || !strings.Contains(s.Note, `"1":"In marcia"`) {
		t.Errorf("%d rows: %s", len(s.Rows), s.Note)
	}
}

func TestQueryHistoryFitsTheOutput(t *testing.T) {
	core := newHistoryCore(t)
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "Europe/Rome", Series: []*history.Series{readings(temperatura, 4000), readings(pompa, 10)}})
	old := mcpMaxOutputBytes
	mcpMaxOutputBytes = 20000
	defer func() { mcpMaxOutputBytes = old }()
	args := map[string]interface{}{"tags": []interface{}{1, 3}, "mode": "raw", "max_rows": 5000}
	var got struct{ Series []series }
	askTool(t, "query_history", args, &got)
	if s := got.Series[0]; len(s.Rows) < 100 || len(s.Rows) >= 4000 || s.Next != iso(1766500000000+int64(len(s.Rows))*60000, zoneOf("Europe/Rome")) {
		t.Errorf("%d rows, next %s", len(s.Rows), s.Next)
	}
	if len(got.Series[1].Rows) != 10 {
		t.Error("the short series loses rows too")
	}
	// A script of code mode reads the answer itself, whole.
	s := &mcpServer{client: GetClient(), mode: mcpModeCode}
	res := callTool(t, s, "execute", map[string]interface{}{"code": `return (await openedge.call("query_history", {tags: [1, 3], mode: "raw", max_rows: 5000})).series[0].rows.length`})
	if res.IsError || res.Content[0].Text != "4000" {
		t.Errorf("a script sees %s", res.Content[0].Text)
	}
}

func TestAnalyzeHistoryTool(t *testing.T) {
	core := newHistoryCore(t)
	at := int64(1766500000000)
	core.reply["/api/history/analysis"] = answerJSON(history.Report{Start: at, End: at + 86400e3, TZ: "Europe/Rome", Tags: []*history.Analysis{
		{Tag: temperatura, Source: "raw", Readings: 3, PercentGood: 95.83333333, BadSeconds: 3600, Average: 20.123456789, SampleAverage: 22, StdDev: history.None,
			Min: 1, MinAt: at, Max: 2, MaxAt: at, Integral: 480, Histogram: &history.Histogram{Edges: []float64{0, 1}, Hours: []float64{24}},
			Limits: []history.Beyond{{Limit: history.Limit{Name: "high", Value: 24, Above: true}, Seconds: 5400, Percent: 6.25, Times: 2, Longest: 3600}}},
		{Tag: pompa, Source: "raw", PercentGood: 100, States: []history.State{{Value: 1, Label: "In marcia", Seconds: 7200, Percent: 8.3333, Entries: 3, Longest: 3600}}},
	}, Correlations: []history.Correlation{{A: 1, B: 3, R: 0.1, BestR: 0.92, BestLag: 600}}})
	var got struct {
		Tags         []map[string]interface{} `json:"tags"`
		Correlations []map[string]interface{} `json:"correlations"`
	}
	askTool(t, "analyze_history", map[string]interface{}{"tags": "temperatura,3"}, &got)
	m := got.Tags[0]
	if m["average"] != 20.1235 || m["stddev"] != nil || m["hours_bad"] != 1.0 || m["percent_good"] != 95.833 || m["histogram"] != nil {
		t.Errorf("a measure: %v", m)
	}
	if l := m["limits"].([]interface{})[0].(map[string]interface{}); l["hours_beyond"] != 1.5 || l["times"] != 2.0 {
		t.Errorf("limits: %v", l)
	}
	if x := got.Tags[1]["states"].([]interface{})[0].(map[string]interface{}); x["state"] != "In marcia" || x["hours"] != 2.0 {
		t.Errorf("states: %v", x)
	}
	if _, has := got.Tags[1]["average"]; has {
		t.Error("a state has no average")
	}
	if c := got.Correlations[0]; c["best_when"] != "pompa follows temperatura by 10 min" {
		t.Errorf("correlation: %v", c)
	}
}

func TestExportHistoryTool(t *testing.T) {
	core := newHistoryCore(t)
	n := 3
	core.reply["/api/history/query"] = func(w http.ResponseWriter, r *http.Request) {
		answerJSON(historyAnswer{TZ: "Europe/Rome", Series: []*history.Series{readings(temperatura, n)}})(w, r)
	}
	core.reply["/api/history/export"] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Rows", strconv.Itoa(n))
		w.Header().Set("Content-Disposition", `attachment; filename="temperatura.csv"`)
		_, _ = w.Write([]byte("\ufeffTime;Value\n1;2\n"))
	}
	var got map[string]interface{}
	askTool(t, "export_history", map[string]interface{}{"tags": []interface{}{1}, "lang": "it"}, &got)
	if got["csv"] != "Time;Value\n1;2\n" || got["rows"] != 3.0 {
		t.Errorf("a small one: %v", got)
	}
	n, core.seen = 900, nil
	core.reply["/api/history/query"] = func(w http.ResponseWriter, r *http.Request) {
		start := rome(t, "2026-03-29 00:00") // a day of 23 hours
		answerJSON(historyAnswer{Start: start.UnixMilli(), End: rome(t, "2026-03-30 00:00").UnixMilli(), TZ: "Europe/Rome",
			Series: []*history.Series{readings(temperatura, n)}})(w, r)
	}
	askTool(t, "export_history", map[string]interface{}{"tags": []interface{}{1}, "start": "today-7d", "lang": "it"}, &got)
	if text, _ := json.Marshal(got); !strings.Contains(string(text), `openedge history export 1 --start \"today-7d\" --lang \"it\"`) {
		t.Errorf("a large one says how to download it: %s", text)
	}
	got = nil
	askTool(t, "export_history", map[string]interface{}{"tags": []interface{}{1}, "interval": "1h", "max_rows": 22}, &got)
	if got["csv"] != nil {
		t.Errorf("23 hours are more than 22: %v", got)
	}
	if slices.Contains(core.calls(), "GET /api/history/export") {
		t.Error("a large file is made for nothing")
	}
	n = 23
	got = nil
	askTool(t, "export_history", map[string]interface{}{"tags": []interface{}{1}, "interval": "1h", "max_rows": 23}, &got)
	if got["csv"] == nil {
		t.Errorf("23 hours are not more than 23: %v", got)
	}
	if msg := toolError(t, "export_history", map[string]interface{}{"tags": []interface{}{1}, "functions": "max"}); !strings.Contains(msg, "interval") {
		t.Errorf("functions of no interval: %s", msg)
	}
}

func TestHistoryRangeEventsAndStorageTools(t *testing.T) {
	core := newHistoryCore(t)
	first := time.Now().Add(-48 * time.Hour).UnixMilli()
	core.reply["/api/history/range"] = answerJSON(map[string]interface{}{"tags": []*history.Span{
		{TagID: 3, First: &first, Last: &history.Reading{Time: first, Value: 1, Quality: 2}}, {TagID: 7}}})
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "Europe/Rome", Series: []*history.Series{{Tag: pompa}, {Tag: ricetta}}})
	core.reply["/api/history/events"] = answerJSON([]handlers.HistoryEvent{{Timestamp: first, GatewayID: 2, Source: "plc1", Status: "OFFLINE"}})
	var spans struct{ Tags []map[string]interface{} }
	askTool(t, "get_history_range", map[string]interface{}{"tag_ids": []interface{}{3, 7}}, &spans)
	if last, _ := spans.Tags[0]["last"].(map[string]interface{}); last["quality"] != "bad" || spans.Tags[1]["first"] != nil {
		t.Errorf("range: %v", spans.Tags)
	}
	var events map[string]interface{}
	askTool(t, "list_history_events", map[string]interface{}{"start": "yesterday"}, &events)
	if q := core.last("/api/history/events"); q.Get("tz") != "Europe/Rome" || q.Get("limit") != "200" {
		t.Errorf("events asked with %v", q)
	}

	var stored struct{ Tags []map[string]interface{} }
	askTool(t, "get_storage_settings", map[string]interface{}{"tags": []interface{}{"temperatura"}}, &stored)
	if len(stored.Tags) != 1 || stored.Tags[0]["max_interval_s"] != "default" || stored.Tags[0]["deadband"] != 0.2 {
		t.Errorf("storage: %v", stored.Tags)
	}
	for _, tc := range []struct {
		args map[string]interface{}
		sent string
	}{
		{map[string]interface{}{"tags": []interface{}{1}, "deadband": 0.0, "max_interval_s": "default"}, `{"deadband":0,"max_interval_s":null,"tag_ids":[1]}`},
		{map[string]interface{}{"tags": []interface{}{1}, "mode": "interval", "min_interval_ms": 5000, "max_interval_s": "0"}, `{"max_interval_s":0,"min_interval_ms":5000,"mode":"interval","tag_ids":[1]}`},
		{map[string]interface{}{"gateway_id": 4, "historize": false}, `{"historize":false,"tag_ids":[1,3,7,20,21]}`},
	} {
		core.sent = nil
		var any interface{}
		askTool(t, "set_storage_settings", tc.args, &any)
		if got := strings.Join(core.sent, ""); got != tc.sent {
			t.Errorf("sent %s, want %s", got, tc.sent)
		}
	}
	core.sent = nil
	for _, args := range []map[string]interface{}{{"tags": []interface{}{1}}, {"deadband": 1}, {"tags": []interface{}{1}, "gateway_id": 2, "deadband": 1},
		{"tags": []interface{}{1}, "max_interval_s": "often"}} {
		toolError(t, "set_storage_settings", args)
	}
	if got := strings.Join(core.sent, ""); got != "" {
		t.Errorf("a wrong question changes something: %s", got)
	}
}

func TestTrendNotesAndViewsTools(t *testing.T) {
	core := newHistoryCore(t)
	withViews(core, handlers.TrendView{ID: 4, Name: "Boiler room", Query: "pens=1,3~h&range=8h"})
	core.reply["GET /api/history/notes"] = answerJSON([]handlers.TrendNote{{ID: 5, Start: 1766500000000, Body: "Cleaning", CreatedBy: "anna"}})
	core.reply["PUT /api/history/notes/5"] = answerJSON(map[string]int{"id": 5})
	core.reply["POST /api/history/notes"] = answerJSON(map[string]int{"id": 6})
	core.reply["DELETE /api/history/notes/5"] = answerJSON(map[string]int{})
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "Europe/Rome", Series: []*history.Series{readings(temperatura, 3), readings(pompa, 3)}})

	var got map[string]interface{}
	askTool(t, "list_trend_notes", nil, &got)
	if n := got["notes"].([]interface{})[0].(map[string]interface{}); n["text"] != "Cleaning" || n["start"] != "2025-12-23T15:26:40+01:00" {
		t.Errorf("notes: %v", got)
	}
	askTool(t, "save_trend_note", map[string]interface{}{"note_id": 5, "text": "Cleaning of the filter"}, &got)
	if sent := core.sent[len(core.sent)-1]; !strings.Contains(sent, `"start":1766500000000`) || !strings.Contains(sent, "of the filter") {
		t.Errorf("a note keeps what is not given: %s", sent)
	}
	askTool(t, "save_trend_note", map[string]interface{}{"text": "x", "tag": 3.0, "start": "2026-01-01 10:00"}, &got)
	if sent := core.sent[len(core.sent)-1]; !strings.Contains(sent, `"tag_id":3`) || !strings.Contains(sent, strconv.FormatInt(rome(t, "2026-01-01 10:00").UnixMilli(), 10)) {
		t.Errorf("a new note, in the plant's time: %s", sent)
	}
	toolError(t, "save_trend_note", map[string]interface{}{"tag": 3})
	askTool(t, "delete_trend_note", map[string]interface{}{"note_id": 5}, &got)

	askTool(t, "get_trend_view", map[string]interface{}{"view": "boiler room"}, &got)
	if got["period"] != "8h" || len(got["tags"].([]interface{})) != 2 {
		t.Errorf("a view: %v", got)
	}
	askTool(t, "get_trend_data", map[string]interface{}{"view": 4}, &got)
	if len(got["series"].([]interface{})) != 2 {
		t.Errorf("its data: %v", got)
	}
	if msg := toolError(t, "save_trend_view", map[string]interface{}{"name": "Boiler room", "tags": []interface{}{1}}); !strings.Contains(msg, "replace=true") {
		t.Errorf("a name that is taken: %s", msg)
	}
	if msg := toolError(t, "save_trend_view", map[string]interface{}{"name": "x", "query": "pens=1", "range": "8h"}); !strings.Contains(msg, "leave out") {
		t.Errorf("two periods: %s", msg)
	}
	askTool(t, "save_trend_view", map[string]interface{}{"name": "Boiler room", "query": "/trend?pens=1&range=8h", "replace": true}, &got)
	if sent := core.sent[len(core.sent)-1]; !strings.Contains(sent, `"query":"pens=1\u0026range=8h"`) {
		t.Errorf("sent %s", sent)
	}
	askTool(t, "save_trend_view", map[string]interface{}{"view": "boiler room", "name": "Boilers"}, &got)
	if sent := core.sent[len(core.sent)-1]; sent != `{"id":4,"name":"Boilers"}` || got["was"] != "Boiler room" {
		t.Errorf("another name: sent %s, answered %v", sent, got)
	}
	if msg := toolError(t, "save_trend_view", map[string]interface{}{"view": 4, "name": "Boilers", "live": true}); !strings.Contains(msg, "leave out live") {
		t.Errorf("a name and a change together: %s", msg)
	}
}

// The history's tools that change nothing say so, and only ask.
func TestReadOnlyHistoryToolsOnlyRead(t *testing.T) {
	core := newHistoryCore(t)
	withViews(core, handlers.TrendView{ID: 4, Name: "v", Query: "pens=1"})
	core.reply["GET /api/history/notes"] = answerJSON([]handlers.TrendNote{})
	core.reply["/api/history/events"] = answerJSON([]handlers.HistoryEvent{})
	core.reply["/api/history/range"] = answerJSON(map[string]interface{}{"tags": []*history.Span{}})
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "UTC", Series: []*history.Series{readings(temperatura, 2)}})
	core.reply["/api/history/analysis"] = answerJSON(history.Report{TZ: "UTC", Tags: []*history.Analysis{{Tag: temperatura}}})
	core.reply["/api/history/export"] = answerJSON("")
	read := 0
	for _, tool := range historyTools() {
		full, ok := classicTool(tool.Name)
		if !ok {
			t.Errorf("%s is not offered", tool.Name)
		}
		if !isReadOnlyTool(full) {
			continue
		}
		read++
		args := map[string]interface{}{}
		props := full.InputSchema.(map[string]interface{})["properties"].(map[string]interface{})
		for name, v := range map[string]interface{}{"tags": []interface{}{1}, "view": "v"} {
			if props[name] != nil {
				args[name] = v
			}
		}
		var any interface{}
		askTool(t, tool.Name, args, &any)
	}
	if read != 10 {
		t.Errorf("%d operations are said to only read", read)
	}
	for _, r := range core.seen {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
	}
}

// The tools about tags take a name or a path where they take an id.
func TestATagIsAskedForByName(t *testing.T) {
	core := newHistoryCore(t)
	old := time.Now().Add(-time.Hour).UnixMilli()
	core.reply["/api/tags/3"] = answerJSON(models.Tag{ID: 3, Alias: "pompa", ValueLabels: models.ValueLabels{"1": "In marcia"}})
	core.reply["/api/tags/shadows"] = answerJSON([]handlers.TagShadowResponse{{TagID: 3, Value: 1, Quality: 1, Reason: "stale", Ts: old, Source: "historic"}})
	var got struct{ Values []tagNow }
	askTool(t, "get_tag_values", map[string]interface{}{"tag_ids": []interface{}{"pompa"}}, &got)
	if v := got.Values; len(v) != 1 || v[0].Quality != "uncertain" || v[0].Label != "In marcia" || v[0].Age == nil || *v[0].Age < 3599 || v[0].Time == nil {
		t.Errorf("%+v", got)
	}
	var tag struct{ Current tagNow }
	askTool(t, "get_tag", map[string]interface{}{"tag_id": "pompa"}, &tag)
	if tag.Current.TagID != 3 {
		t.Errorf("%+v", tag)
	}
	toolError(t, "get_tag", nil)
}

func TestSearchFindsTheHistoryTools(t *testing.T) {
	s := &mcpServer{client: api.New("http://core", "token", 0), mode: mcpModeCode}
	for query, want := range map[string]string{
		"statistics of a tag": "analyze_history", "tag history": "query_history", "historical values": "query_history", "export history csv": "export_history",
		"how long was the pump running": "analyze_history", "gateway disconnections": "list_history_events", "storage settings of a tag": "get_storage_settings",
		"deadband": "set_storage_settings", "saved trend data": "get_trend_data", "notes on a trend": "list_trend_notes", "last value of a tag": "get_tag_values",
		"average over an hour": "query_history",
	} {
		var got struct {
			Matches []struct{ Name string }
		}
		res := callTool(t, s, "search", map[string]interface{}{"query": query, "limit": 4})
		if err := json.Unmarshal([]byte(res.Content[0].Text), &got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		names := make([]string, len(got.Matches))
		for i, m := range got.Matches {
			names[i] = m.Name
		}
		if !slices.Contains(names, want) {
			t.Errorf("%q gives %v, not %s", query, names, want)
		}
	}
}
