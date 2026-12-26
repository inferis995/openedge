package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// historyCore answers the history endpoints as the core API does, for three
// tags: 1 temperatura (measure), 3 pompa (two states), 7 ricetta (texts).
type historyCore struct {
	*httptest.Server
	seen  []*http.Request
	sent  []string // the bodies
	reply map[string]http.HandlerFunc
}

func (h *historyCore) calls() (out []string) {
	for _, r := range h.seen {
		out = append(out, r.Method+" "+r.URL.Path)
	}
	return out
}

func (h *historyCore) last(path string) url.Values {
	for i := len(h.seen) - 1; i >= 0; i-- {
		if h.seen[i].URL.Path == path {
			return h.seen[i].URL.Query()
		}
	}
	return nil
}

func answerJSON(v interface{}) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(v) }
}

var (
	temperatura = &history.Tag{ID: 1, Name: "temperatura", Code: "40001", Path: "Sede / Reparto / plc1", DataType: "REAL", Unit: "°C", Decimals: 1, Line: history.Linear}
	pompa       = &history.Tag{ID: 3, Name: "pompa", Code: "40003", Path: "Sede / Reparto / plc1", DataType: "BOOL", Line: history.Step,
		ValueLabels: models.ValueLabels{"0": "Ferma", "1": "In marcia"}}
	ricetta = &history.Tag{ID: 7, Name: "ricetta", Code: "40007", Path: "Sede / Reparto / plc2", DataType: "STRING", Line: history.Step}
	// Two tags with one name, on two gateways.
	livelloA = &history.Tag{ID: 20, Name: "livello", Code: "A", Path: "Sede / Reparto / plc1", DataType: "REAL"}
	livelloB = &history.Tag{ID: 21, Name: "livello", Code: "B", Path: "Sede / Reparto / plc2", DataType: "REAL"}
	allTags  = []*history.Tag{temperatura, pompa, ricetta, livelloA, livelloB}
)

func rome(t *testing.T, s string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func newHistoryCore(t *testing.T) *historyCore {
	t.Helper()
	h := &historyCore{reply: map[string]http.HandlerFunc{
		"/api/organizations/2": answerJSON(map[string]interface{}{"id": 2, "timezone": "Europe/Rome"}),
		"/api/uns/node": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("path") != "sede/reparto/linea/pressa/temp" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"nothing lives there"}`))
				return
			}
			_, _ = w.Write([]byte(`{"meta":{"tag_id":1}}`))
		},
		"GET /api/history/storage": storageCore,
		"PUT /api/history/storage": answerJSON(map[string]int{"updated": 1}),
	}}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.seen, h.sent = append(h.seen, r), append(h.sent, string(body))
		reply := h.reply[r.Method+" "+r.URL.Path]
		if reply == nil {
			reply = h.reply[r.URL.Path]
		}
		if reply == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no such endpoint in this test"}`))
			return
		}
		reply(w, r)
	}))
	t.Cleanup(h.Close)
	flagURL, flagToken, flagOrg = "", "", 0 // another test may have set them
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENEDGE_URL", h.URL)
	t.Setenv("OPENEDGE_TOKEN", "token")
	t.Setenv("OPENEDGE_ORG_ID", "2")
	return h
}

// storageCore searches as the server does: part of the name, of the address
// or of the gateway.
func storageCore(w http.ResponseWriter, r *http.Request) {
	q, last, ids := strings.ToLower(r.URL.Query().Get("q")), int64(1766500000000), r.URL.Query().Get("tag_ids")
	rows := []*handlers.TagStorage{}
	for _, t := range allTags {
		text := strings.ToLower(t.Name + "|" + t.Code + "|" + t.Path[strings.LastIndex(t.Path, "/")+2:])
		if strings.Contains(text, q) && (ids == "" || slices.Contains(strings.Split(ids, ","), strconv.Itoa(t.ID))) {
			rows = append(rows, &handlers.TagStorage{ID: t.ID, Name: t.Name, Code: t.Code, Path: t.Path, DataType: t.DataType, Unit: t.Unit,
				Historize: true, Mode: "change", Deadband: 0.2, TrendLine: "auto", Line: t.Line, Readings24h: 3, LastAt: &last})
		}
	}
	answerJSON(map[string]interface{}{"tags": rows, "total": len(rows), "default_max_interval_s": 600, "retention_days": 365,
		"readings_24h": 3 * len(rows), "historized": len(rows)})(w, r)
}

// try executes a command by itself and gives what it printed.
func try(t *testing.T, c *cobra.Command, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	c.SetOut(&out)
	c.SetErr(io.Discard)
	c.SetArgs(args)
	c.SilenceErrors, c.SilenceUsage = true, true
	err := c.Execute()
	return out.String(), err
}

// wants looks for parts of a text, whatever the width of its columns.
func wants(t *testing.T, out string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(squeeze(out), squeeze(p)) {
			t.Errorf("missing %q in:\n%s", p, out)
		}
	}
}

func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// The answers are read into types of this package, or the engine's: a field
// the server renames must fail here, not come out empty on a terminal.
func TestTheServersAnswersAreRead(t *testing.T) {
	n, ms := 5, int64(1766500000000)
	for name, x := range map[string]struct{ from, to interface{} }{
		"storage": {handlers.TagStorage{ID: 1, MaxIntervalS: &n, LastAt: &ms}, &tagRow{}},
		"note":    {handlers.TrendNote{ID: 1, TagID: &n, End: &ms}, &trendNote{}},
		"event":   {handlers.HistoryEvent{GatewayID: 1}, &historyEvent{}},
		"view":    {handlers.TrendView{ID: 1, CreatedBy: &n, Author: "x"}, &trendViewRow{}},
		"shadow":  {handlers.TagShadowResponse{TagID: 1}, &tagShadow{}},
	} {
		data, err := json.Marshal(x.from)
		if err != nil {
			t.Fatal(err)
		}
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		if err := d.Decode(x.to); err != nil {
			t.Errorf("%s: %v in %s", name, err, data)
		}
	}
}

func TestTagsAreFoundByNameAndPath(t *testing.T) {
	core := newHistoryCore(t)
	client := GetClient()
	for ref, want := range map[string]int{
		"12": 12, "temperatura": 1, "TEMPERATURA": 1, "B": 21, "plc2/livello": 21, "Sede / Reparto / plc1 / livello": 20,
		"reparto/plc2/ricetta": 7, "sede/reparto/linea/pressa/temp": 1, "uns/2/sede/reparto/linea/pressa/temp": 1,
	} {
		if id, err := resolveTag(t.Context(), client, ref); err != nil || id != want {
			t.Errorf("%s: %d %v, want %d", ref, id, err, want)
		}
	}
	for ref, want := range map[string][]string{
		"livello":      {"2 tags are called", "20  Sede / Reparto / plc1 / livello", "21  Sede / Reparto / plc2 / livello"},
		"temp":         {"no tag is called", "1  Sede / Reparto / plc1 / temperatura"},
		"plc9/livello": {"no tag is called", "21  "},
		"nothing":      {"no tag is called"},
		"":             {"a tag is missing"},
	} {
		_, err := resolveTag(t.Context(), client, ref)
		if err == nil {
			t.Errorf("%q is found", ref)
			continue
		}
		wants(t, err.Error(), want...)
	}
	const slashed = 30
	allTags = append(allTags, &history.Tag{ID: slashed, Name: "Forno 1/2 temp", Code: "DB1/4", Path: "Sede / Reparto / plc1", DataType: "REAL"})
	defer func() { allTags = allTags[:len(allTags)-1] }()
	for _, ref := range []string{"Forno 1/2 temp", "plc1/Forno 1/2 temp", "Sede / Reparto / plc1 / Forno 1/2 temp", "reparto/plc1/DB1/4"} {
		if id, err := resolveTag(t.Context(), client, ref); err != nil || id != slashed {
			t.Errorf("%s: %d %v, want %d", ref, id, err, slashed)
		}
	}

	core.seen = nil
	ids, err := resolveTags(t.Context(), client, []string{"3", "1", "3"})
	if err != nil || len(ids) != 2 || ids[0] != 3 || ids[1] != 1 || len(core.seen) != 0 {
		t.Fatalf("ids are used as they are, each once: %v %v, %d requests", ids, err, len(core.seen))
	}
}

func TestHistoryQueryPrintsReadings(t *testing.T) {
	core := newHistoryCore(t)
	at := func(s string) int64 { return rome(t, "2026-12-24 "+s).UnixMilli() }
	ans := historyAnswer{Start: at("06:00"), End: at("18:00"), TZ: "Europe/Rome", Series: []*history.Series{
		{Tag: temperatura, Mode: history.Raw, Source: "raw", Times: []int64{at("08:00"), at("16:00"), at("17:00")}, Quality: []int{0, 2, 1},
			Columns: map[string]history.Column{"value": {20.5, math.NaN(), 21}}, Before: &history.Reading{Time: at("00:00"), Value: 19},
			Truncated: true, Next: at("17:30") + 250},
		{Tag: pompa, Mode: history.Raw, Source: "raw", Times: []int64{at("09:00")}, Columns: map[string]history.Column{"value": {1}}},
		{Tag: ricetta, Mode: history.Raw, Source: "raw", Times: []int64{at("10:00")}, Columns: map[string]history.Column{"value": {1}},
			Texts: []string{"Bianca", "Rossa 12"}},
	}}
	core.reply["/api/history/query"] = answerJSON(ans)
	out, err := try(t, newHistoryQueryCmd("query"), "temperatura", "3", "7", "--start", "today", "--tz", "Europe/Rome")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "From 2026-12-24 06:00:00 to 2026-12-24 18:00:00 (Europe/Rome)",
		"2026-12-24 00:00:00     19  good            the reading before the period",
		"2026-12-24 08:00:00   20.5  good       8 h",
		"2026-12-24 16:00:00      -  bad        8 h",
		"2026-12-24 17:00:00     21  uncertain  1 h",
		"--start 2026-12-24T17:30:00.25+01:00", "openedge history export 1", "In marcia (1)", "Rossa 12")
	if q := core.last("/api/history/query"); q.Get("tag_ids") != "1,3,7" || q.Get("start") != "today" || q.Get("points") != "50" || q.Has("mode") {
		t.Errorf("asked %v", q)
	}

	flagJSON = true
	defer func() { flagJSON = false }()
	want, _ := json.Marshal(ans)
	if out, err = try(t, newHistoryQueryCmd("query"), "1"); err != nil || strings.TrimSpace(out) != string(want) {
		t.Errorf("--json is the API's answer as it came: %v\n%s", err, out)
	}
}

func TestHistoryQueryPrintsIntervals(t *testing.T) {
	core := newHistoryCore(t)
	day := rome(t, "2026-10-25 00:00") // the clocks go back: two hours are called 02:00
	times := []int64{day.UnixMilli(), day.Add(2 * time.Hour).UnixMilli(), day.Add(3 * time.Hour).UnixMilli()}
	core.reply["/api/history/query"] = answerJSON(historyAnswer{Start: times[0], End: times[2], TZ: "Europe/Rome", Series: []*history.Series{
		{Tag: temperatura, Mode: history.Intervals, Interval: "1h", Source: "1m", Times: times,
			Columns: map[string]history.Column{"integral": {1, 2, math.NaN()}, "average": {20.123456, 21, math.NaN()}}},
		{Tag: pompa, Mode: history.Intervals, Interval: "1h", Source: "raw", Times: times,
			Columns: map[string]history.Column{"value": {0, 1, 1}, "min": {0, 0, 1}, "max": {0, 1, 1}}},
	}})
	out, err := try(t, newHistoryQueryCmd("query"), "1", "3", "--interval", "1h", "--functions", "average, integral")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "3 intervals of 1h, calculated from one-minute summaries", "AVERAGE  INTEGRAL (°C·h)", "20.123", "VALUE AT THE END",
		"2026-10-25T02:00:00+02:00", "2026-10-25T02:00:00+01:00", "Ferma (0)")
	if q := core.last("/api/history/query"); q.Get("functions") != "average,integral" || q.Has("points") {
		t.Errorf("asked %v", q)
	}
}

// The API leaves these aside without a word: the command does not.
func TestOptionsThatContradictEachOther(t *testing.T) {
	core := newHistoryCore(t)
	for args, want := range map[string]string{
		"--mode raw --interval 1h":     "mode raw",
		"--mode raw --functions max":   "mode raw",
		"--limit 10":                   "--limit is for --mode raw",
		"--mode raw --points 10":       "give --limit",
		"--interval 1h --points 10":    "not both",
		"--mode interval --limit 1000": "--limit is for --mode raw",
	} {
		for name, c := range map[string]*cobra.Command{"query": newHistoryQueryCmd("query"), "trends data": newTrendsDataCmd()} {
			_, err := try(t, c, append([]string{"1"}, strings.Fields(args)...)...)
			var usage usageError
			if !errors.As(err, &usage) || !strings.Contains(err.Error(), want) {
				t.Errorf("%s %s: %v, want %q", name, args, err, want)
			}
		}
	}
	if len(core.seen) != 0 {
		t.Errorf("asked %v", core.calls())
	}
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "UTC", Series: []*history.Series{}})
	if _, err := try(t, newHistoryQueryCmd("query"), "1", "--mode", "auto", "--interval", "1h"); err != nil {
		t.Fatal(err)
	}
	if q := core.last("/api/history/query"); q.Has("mode") || q.Get("interval") != "1h" {
		t.Errorf("auto with an interval asks %v", q)
	}
}

// The average of a text does not exist: a table of empty rows says nothing.
func TestFiguresOfATextTag(t *testing.T) {
	core := newHistoryCore(t)
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "UTC", Series: []*history.Series{
		{Tag: ricetta, Mode: history.Intervals, Interval: "1h", Source: "raw", Times: []int64{1766500000000}, Columns: map[string]history.Column{}}}})
	out, err := try(t, newHistoryQueryCmd("query"), "7", "--interval", "1h")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, noFigures)
	var got struct{ Series []series }
	askTool(t, "query_history", map[string]interface{}{"tags": 7.0, "interval": "1h"}, &got)
	if s := got.Series[0]; s.Note != noFigures || len(s.Rows) != 0 {
		t.Errorf("the tool: %+v", s)
	}
}

// `tags history` is the same command, not another one.
func TestTagsHistoryIsHistoryQuery(t *testing.T) {
	alias, _, err := rootCmd.Find([]string{"tags", "history"})
	if err != nil {
		t.Fatal(err)
	}
	real, _, err := rootCmd.Find([]string{"history", "query"})
	if err != nil {
		t.Fatal(err)
	}
	flags := func(c *cobra.Command) (out []string) {
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if f.Name != "help" { // it has the name of the command
				out = append(out, f.Name+" "+f.DefValue+" "+f.Usage)
			}
		})
		return out
	}
	if !slices.Equal(flags(alias), flags(real)) || alias.Long != real.Long {
		t.Error("tags history and history query differ")
	}
}

func TestHistoryStats(t *testing.T) {
	core := newHistoryCore(t)
	at := rome(t, "2026-12-24 08:00").UnixMilli()
	core.reply["/api/history/analysis"] = answerJSON(history.Report{Start: at, End: at + 86400e3, TZ: "Europe/Rome", Interval: "5m",
		Tags: []*history.Analysis{
			{Tag: temperatura, Source: "raw", Readings: 3, BadSeconds: 3600, PercentGood: 95.8, LongestSilence: 28800, Average: 20.5, SampleAverage: 22,
				Min: 19, MinAt: at, Max: 25, MaxAt: at + 1000, StdDev: 1.234, Range: 6, Delta: history.None, Increase: 6, Integral: 492, Slope: 0.1, R2: 0.5,
				Percentiles: map[string]history.Number{"p50": 20, "p5": 19.1}, Last: &history.Reading{Time: at, Value: 21},
				Limits: []history.Beyond{{Limit: history.Limit{Name: "high", Value: 24, Above: true}, Seconds: 5400, Percent: 6.25, Times: 2, Longest: 3600}}},
			{Tag: pompa, Source: "raw", PercentGood: 100, States: []history.State{{Value: 1, Label: "In marcia", Seconds: 7200, Percent: 8.33, Entries: 3, Longest: 3600}}},
		},
		Correlations: []history.Correlation{{A: 1, B: 3, R: 0.1, BestR: 0.92, BestLag: -600}}})
	out, err := try(t, newHistoryStatsCmd(), "1", "3", "--details")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "20.5 °C  weighted by time", "22 °C  whatever the time", "at 2026-12-24 08:00:01", "492 °C·h", "95.8 %  bad for 1 h", "p5 19.1  p50 20",
		"In marcia (1)   2 h  8.3 %      3      1 h", "high   24 °C   1 h 30 min  6.2 %      2      1 h", "temperatura follows pompa by 10 min")
	if strings.Contains(out, "Change") {
		t.Errorf("a figure that is not known is printed:\n%s", out)
	}
	if got := core.calls()[0]; got != "GET /api/history/analysis" {
		t.Errorf("a read-only token cannot make a %s", got)
	}

	report := history.Report{TZ: "UTC", Tags: []*history.Analysis{
		{Tag: temperatura, PercentGood: 100, Average: 20},
		{Tag: pompa, PercentGood: 75, States: []history.State{{Value: 1, Label: "In marcia", Seconds: 9000, Percent: 13.89, Entries: 3, Longest: 3600}}}},
		Correlations: []history.Correlation{{A: 1, B: 3, R: history.None, BestR: history.None}}}
	core.reply["/api/history/analysis"] = answerJSON(report)
	if out, err = try(t, newHistoryStatsCmd(), "1", "3"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Known for 75 % of the time, and the percentages are of that")
	if strings.Contains(out, "at the same time") {
		t.Errorf("a correlation that is not known has no lag:\n%s", out)
	}
	core.reply["/api/history/analysis"] = answerJSON(history.Report{TZ: "UTC", Tags: []*history.Analysis{{Tag: livelloA}, {Tag: livelloB}},
		Correlations: []history.Correlation{{A: 20, B: 21, R: 1, BestR: 1}}})
	if out, err = try(t, newHistoryStatsCmd(), "20", "21"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Sede / Reparto / plc1 / livello ~ Sede / Reparto / plc2 / livello")

	if _, err := try(t, newHistoryStatsCmd(), "1", "--above", "80,90", "--below", "-5"); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		TagIDs []int                     `json:"tag_ids"`
		Limits map[string]history.Limits `json:"limits"`
	}
	if err := json.Unmarshal([]byte(core.sent[len(core.sent)-1]), &sent); err != nil {
		t.Fatal(err)
	}
	if l := sent.Limits["1"]; len(l) != 3 || l[1].Value != 90 || !l[1].Above || l[2].Value != -5 || l[2].Above {
		t.Errorf("limits sent: %+v", sent.Limits)
	}
}

func TestHistoryExport(t *testing.T) {
	core := newHistoryCore(t)
	name := `attachment; filename="../../temperatura.csv"`
	core.reply["/api/history/export"] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Rows", "2")
		w.Header().Set("Content-Disposition", name)
		_, _ = w.Write([]byte("Time,Value\n1,2\n3,4\n"))
	}
	dir := t.TempDir()
	t.Chdir(dir)

	out, err := try(t, newHistoryExportCmd(), "temperatura", "--start", "now-1h")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "temperatura.csv: 2 rows, 19 bytes")
	if data, err := os.ReadFile(filepath.Join(dir, "temperatura.csv")); err != nil || !strings.HasSuffix(string(data), "3,4\n") {
		t.Fatalf("the file is in this directory, whatever name the server gives: %q %v", data, err)
	}
	if _, err := try(t, newHistoryExportCmd(), "temperatura"); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("a file is not overwritten: %v", err)
	}
	if out, err := try(t, newHistoryExportCmd(), "1", "-o", "-"); err != nil || !strings.HasPrefix(out, "Time,Value") {
		t.Errorf("standard output: %q %v", out, err)
	}

	before := len(core.seen)
	for _, args := range [][]string{{"1", "-o", "temperatura.csv"}, {"1", "-o", "x.xlsx", "--format", "csv"},
		{"1", "-o", "nowhere/x.csv"}, {"1", "-o", "nowhere/x.csv", "--force"}, {"1", "-o", "temperatura.csv/x.csv"}} {
		if _, err := try(t, newHistoryExportCmd(), args...); err == nil {
			t.Errorf("%v is accepted", args)
		}
	}
	if len(core.seen) != before {
		t.Error("the server is asked for a file that cannot be kept")
	}
	if _, err := try(t, newHistoryExportCmd(), "1", "3", "-o", "temperatura.csv", "--force", "--lang", "it", "--interval", "1h", "--numbers"); err != nil {
		t.Fatal(err)
	}
	if q := core.last("/api/history/export"); q.Get("lang") != "it" || q.Get("labels") != "false" || q.Get("format") != "csv" || q.Get("tag_ids") != "1,3" {
		t.Errorf("asked %v", q)
	}
	if _, err := try(t, newHistoryExportCmd(), "1", "-o", "book.xlsx"); err != nil || core.last("/api/history/export").Get("format") != "xlsx" {
		t.Errorf("the extension says the format: %v", err)
	}
}

func TestHistoryExportThatFailsLeavesNoFile(t *testing.T) {
	core := newHistoryCore(t)
	t.Chdir(t.TempDir())
	refuse := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		}
	}
	for _, tc := range []struct {
		reply http.HandlerFunc
		want  string
	}{
		{refuse(422, `{"error":"9000000 rows","code":"file_too_big","rows":9000000,"max":5000000}`), "--interval"},
		{refuse(503, `{"error":"two exports are running","code":"busy"}`), "Try again"},
		{refuse(403, `{"error":"permission denied"}`), "can_export_data"},
		{refuse(504, `<html>504</html>`), "the proxy in front of OpenEdge"},
		{func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("cut here"))
		}, "not received whole"},
	} {
		core.reply["/api/history/export"] = tc.reply
		_, err := try(t, newHistoryExportCmd(), "1", "-o", "a.csv")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
	if left, _ := filepath.Glob("*"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if left, _ := filepath.Glob(".*.part"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestHistoryRangeAndEvents(t *testing.T) {
	core := newHistoryCore(t)
	first := rome(t, "2026-01-02 03:04").UnixMilli()
	core.reply["/api/history/range"] = answerJSON(map[string]interface{}{"tags": []*history.Span{
		{TagID: 3, First: &first, Last: &history.Reading{Time: first + 60000, Value: 1, Quality: 1}}, {TagID: 7}}})
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "Europe/Rome", Series: []*history.Series{{Tag: pompa}, {Tag: ricetta}}})
	out, err := try(t, newHistoryRangeCmd(), "3", "7")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "2026-01-02 03:04:00", "In marcia (1)  uncertain", "never")

	core.reply["/api/history/events"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Truncated", "true")
		answerJSON([]handlers.HistoryEvent{{Timestamp: first, GatewayID: 2, Source: "plc1", Status: "OFFLINE", Message: "Gateway disconnected"}})(w, r)
	}
	if out, err = try(t, newHistoryEventsCmd(), "--start", "yesterday"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "plc1  offline  Gateway disconnected", "Only the most recent ones")
	if q := core.last("/api/history/events"); q.Get("tz") != "Europe/Rome" {
		t.Errorf("yesterday must be the plant's: %v", q)
	}
}

// notesCore has one note, from 06:00 to 07:00 on tag 1, and gives what was
// last written.
func notesCore(t *testing.T) (core *historyCore, sent func() noteBody) {
	t.Helper()
	core = newHistoryCore(t)
	at := rome(t, "2026-12-24 06:00").UnixMilli()
	end, one := at+3600e3, 1
	core.reply["GET /api/history/notes"] = answerJSON([]handlers.TrendNote{{ID: 5, TagID: &one, Start: at, End: &end, Body: "Cleaning\nof the line", CreatedBy: "anna"}})
	core.reply["POST /api/history/notes"] = answerJSON(map[string]int{"id": 6})
	core.reply["PUT /api/history/notes/5"] = answerJSON(map[string]int{"id": 5})
	core.reply["DELETE /api/history/notes/5"] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	return core, func() (b noteBody) {
		if err := json.Unmarshal([]byte(core.sent[len(core.sent)-1]), &b); err != nil {
			t.Fatal(err)
		}
		return b
	}
}

func TestHistoryNotes(t *testing.T) {
	core, sent := notesCore(t)
	out, err := try(t, newHistoryNotesCmd(), "list")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "temperatura  Cleaning of the line  anna", "2026-12-24 07:00:00")
	if q := core.last("/api/history/notes"); q.Get("start") != "now-30d" || q.Get("tz") != "Europe/Rome" {
		t.Errorf("asked %v", q)
	}
	if out, err = try(t, newHistoryNotesCmd(), "add", "Filter changed", "--tag", "temperatura", "--at", "2026-12-24 06:00", "--until", "2026-12-24 07:00"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Note 6 written")
	at := rome(t, "2026-12-24 06:00").UnixMilli()
	if b := sent(); *b.TagID != 1 || b.Start != at || *b.End != at+3600e3 || b.Body != "Filter changed" {
		t.Errorf("written %+v", b)
	}
	if out, err = try(t, newHistoryNotesCmd(), "delete", "5"); err != nil || !strings.Contains(out, "Note 5 deleted") {
		t.Errorf("%q %v", out, err)
	}
}

func TestHistoryNotesAreChanged(t *testing.T) {
	_, sent := notesCore(t)
	at := rome(t, "2026-12-24 06:00").UnixMilli()
	// Moved an hour later: it keeps its length, its tag and its text.
	if _, err := try(t, newHistoryNotesCmd(), "edit", "5", "--at", "2026-12-24 07:00"); err != nil {
		t.Fatal(err)
	}
	if b := sent(); b.Start != at+3600e3 || *b.End != at+7200e3 || *b.TagID != 1 || b.Body != "Cleaning\nof the line" {
		t.Errorf("moved %+v", b)
	}
	if _, err := try(t, newHistoryNotesCmd(), "edit", "5", "--tag", "none", "--until", "none", "--text", "x"); err != nil {
		t.Fatal(err)
	}
	if b := sent(); b.Start != at || b.End != nil || b.TagID != nil || b.Body != "x" {
		t.Errorf("emptied %+v", b)
	}
	if _, err := try(t, newHistoryNotesCmd(), "edit", "9", "--text", "x"); err == nil || !strings.Contains(err.Error(), "no note 9") {
		t.Errorf("a note that is not there: %v", err)
	}
}

func TestHistoryStorage(t *testing.T) {
	core := newHistoryCore(t)
	out, err := try(t, newHistoryStorageCmd(), "list", "temperatura")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Sede / Reparto / plc1 / temperatura  change    0.2 °C", "10 min*", "1 of 1 tag stored, 3 readings in 24 hours, kept 365 days")

	for args, want := range map[string]string{
		"temperatura 3 --deadband 0 --mode change":              `{"deadband":0,"mode":"change","tag_ids":[1,3]}`,
		"1 --max-interval default":                              `{"max_interval_s":null,"tag_ids":[1]}`,
		"1 --max-interval never --historize off":                `{"historize":false,"max_interval_s":0,"tag_ids":[1]}`,
		"1 --mode interval --min-interval 5s --max-interval 1d": `{"max_interval_s":86400,"min_interval_ms":5000,"mode":"interval","tag_ids":[1]}`,
		"--gateway 4 --trend-line step":                         `{"tag_ids":[1,3,7,20,21],"trend_line":"step"}`,
	} {
		core.sent = nil
		if _, err := try(t, newHistoryStorageCmd(), append([]string{"set"}, strings.Fields(args)...)...); err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		if got := strings.Join(core.sent, ""); got != want {
			t.Errorf("%s sends %s, want %s", args, got, want)
		}
	}
	core.sent = nil
	for _, args := range []string{"1", "--mode all", "1 --gateway 2 --mode all", "1 --historize maybe", "1 --min-interval often", "1 --max-interval 1500ms"} {
		if _, err := try(t, newHistoryStorageCmd(), append([]string{"set"}, strings.Fields(args)...)...); err == nil {
			t.Errorf("set %s is accepted", args)
		}
	}
	if len(core.sent) != 0 {
		t.Errorf("a wrong command reaches the server: %v", core.sent)
	}
}

func TestHistoryRetentionAsksBeforeDeleting(t *testing.T) {
	core := newHistoryCore(t)
	core.reply["GET /api/system/settings"] = answerJSON(map[string]string{"historian_retention_days": "365", "publish_mode": "sparkplug_only"})
	core.reply["PUT /api/system/settings"] = func(w http.ResponseWriter, _ *http.Request) {
		if !strings.Contains(core.sent[len(core.sent)-1], `"confirm_retention_reduction":true`) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"deletes","code":"retention_reduction_unconfirmed","current_days":365,"new_days":90}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}
	if out, err := try(t, newHistoryRetentionCmd()); err != nil || !strings.Contains(out, "kept 365 days") {
		t.Errorf("%q %v", out, err)
	}
	if _, err := try(t, newHistoryRetentionCmd(), "90"); err == nil || !strings.Contains(err.Error(), "Nothing was changed; --delete-older") {
		t.Errorf("a shorter retention: %v", err)
	}
	if _, err := try(t, newHistoryRetentionCmd(), "90", "--delete-older"); err != nil {
		t.Error(err)
	}
	// The API's names are not the command line's.
	if out, err := try(t, newPublishModeCmd()); err != nil || !strings.Contains(out, "Publish mode: sparkplug.") {
		t.Errorf("%q %v", out, err)
	}
	core.reply["PUT /api/system/settings"] = answerJSON(map[string]string{})
	if _, err := try(t, newPublishModeCmd(), "legacy"); err != nil || core.sent[len(core.sent)-1] != `{"publish_mode":"legacy_only"}` {
		t.Errorf("sent %v, %v", core.sent, err)
	}
}

func TestHowOftenASteadyValueIsStored(t *testing.T) {
	core := newHistoryCore(t)
	saved := map[string]string{}
	core.reply["GET /api/system/settings"] = func(w http.ResponseWriter, r *http.Request) { answerJSON(saved)(w, r) }
	core.reply["PUT /api/system/settings"] = answerJSON(map[string]string{"message": "saved"})
	if out, err := try(t, newHistoryMaxIntervalCmd()); err != nil || !strings.Contains(out, "after 10 min.") {
		t.Errorf("nobody changed it: %q %v", out, err)
	}
	if _, err := try(t, newHistoryMaxIntervalCmd(), "30m"); err == nil || !strings.Contains(err.Error(), "did not take it") {
		t.Errorf("a server that leaves it aside: %v", err)
	}
	core.reply["PUT /api/system/settings"] = func(w http.ResponseWriter, _ *http.Request) {
		var body map[string]int
		_ = json.Unmarshal([]byte(core.sent[len(core.sent)-1]), &body)
		saved["historian_max_interval_s"] = strconv.Itoa(body["historian_max_interval_s"])
		_, _ = w.Write([]byte(`{}`))
	}
	for given, want := range map[string]string{"30m": "1800", "never": "0", "1h": "3600"} {
		if _, err := try(t, newHistoryMaxIntervalCmd(), given); err != nil || saved["historian_max_interval_s"] != want {
			t.Errorf("%s: saved %v, %v", given, saved, err)
		}
	}
	for _, wrong := range []string{"default", "often", "1500ms"} {
		if _, err := try(t, newHistoryMaxIntervalCmd(), wrong); err == nil {
			t.Errorf("%s is accepted", wrong)
		}
	}
	var got map[string]int
	askTool(t, "set_history_max_interval", map[string]interface{}{"seconds": 0}, &got)
	if saved["historian_max_interval_s"] != "0" {
		t.Errorf("saved %v", saved)
	}
	toolError(t, "set_history_max_interval", nil)
}

func TestLengthsAndFiguresAsAPersonWritesThem(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0 s", 250 * time.Millisecond: "250 ms", 1001 * time.Millisecond: "1 s", 26300 * time.Millisecond: "26.3 s", 90 * time.Second: "1 min 30 s",
		8 * time.Hour: "8 h", 49*time.Hour + 20*time.Minute: "2 d 1 h", 60 * time.Second: "1 min",
	} {
		if got := lasting(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
	for v, want := range map[float64]string{63.629999999999995: "63.63", 1e9: "1000000000", 0.1: "0.1", 1e-9: "1e-09", -2: "-2"} {
		if got := plain(v); got != want {
			t.Errorf("%v: %q, want %q", v, got, want)
		}
	}
	for v, want := range map[history.Number]string{20.123456: "20.123", 20: "20", 0.0000123: "1.23e-05", history.None: "-", 0: "0"} {
		if got := figure(v, 1); got != want {
			t.Errorf("%v: %q, want %q", v, got, want)
		}
	}
}

// Where no tag says which plant it is about, the days are the organization's,
// or those its sites have in common, as on the server.
func TestThePlantsZone(t *testing.T) {
	type place struct {
		OrgID    int    `json:"org_id"`
		Timezone string `json:"timezone"`
	}
	for _, c := range []struct {
		org   string
		sites []place
		want  string
	}{
		{"Europe/Rome", nil, "Europe/Rome"},
		{"", nil, "UTC"},
		{"", []place{{2, ""}, {2, "Asia/Tokyo"}, {2, "Asia/Tokyo"}, {3, "Europe/Rome"}}, "Asia/Tokyo"},
		{"", []place{{2, "Asia/Tokyo"}, {2, "Europe/Rome"}}, "UTC"},
	} {
		core := newHistoryCore(t)
		core.reply["/api/organizations/2"] = answerJSON(map[string]interface{}{"id": 2, "timezone": c.org})
		core.reply["/api/sites"] = answerJSON(c.sites)
		if loc, err := plantZone(t.Context(), historyClient(), ""); err != nil || loc.String() != c.want {
			t.Errorf("%q %v: %v %v, want %s", c.org, c.sites, loc, err, c.want)
		}
	}
}
