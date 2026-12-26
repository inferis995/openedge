package cmd

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/history"
)

func TestReadView(t *testing.T) {
	v, err := readView(viewQuery("https://plant.example/trend?pens=12~c1.h.w3,15~ls,bad,15,7&range=8h&live=1&cmp=prev"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []viewPen{{12, true, ""}, {15, false, "step"}, {7, false, ""}}; !slices.Equal(v.pens, want) {
		t.Errorf("pens %+v, want %+v", v.pens, want)
	}
	if v.values.Get("cmp") != "prev" || v.periodText(time.UTC) != "8h" {
		t.Errorf("read %+v", v.values)
	}
}

// Days, weeks and months are the plant's, and the week begins on Monday.
func TestThePeriodOfAView(t *testing.T) {
	now := rome(t, "2026-03-29 12:00") // a Sunday, and the clocks went forward this night
	day := func(s string) time.Time { return rome(t, s+" 00:00") }
	for query, want := range map[string][2]time.Time{
		"range=24h":                        {now.Add(-24 * time.Hour), now},
		"range=today":                      {day("2026-03-29"), now},
		"range=yesterday":                  {day("2026-03-28"), day("2026-03-29")},
		"range=week":                       {day("2026-03-23"), now},
		"range=lastweek":                   {day("2026-03-16"), day("2026-03-23")},
		"range=month":                      {day("2026-03-01"), now},
		"range=lastmonth":                  {day("2026-02-01"), day("2026-03-01")},
		"":                                 {now.Add(-24 * time.Hour), now},
		"from=2026-03-01T00:00:00%2B01:00": {day("2026-03-01"), now},
		"from=1772319600000&to=2026-03-02T00:00:00%2B01:00": {day("2026-03-01"), day("2026-03-02")},
	} {
		v, err := readView(query)
		if err != nil {
			t.Fatal(err)
		}
		from, to, err := v.between(now, now.Location())
		if err != nil || !from.Equal(want[0]) || !to.Equal(want[1]) {
			t.Errorf("%s: %v %v %v, want %v", query, from, to, err, want)
		}
	}
	if got := day("2026-03-30").Sub(day("2026-03-29")); got != 23*time.Hour {
		t.Fatalf("this test needs a day of 23 hours, not %v", got)
	}
}

// withViews adds the saved views to the core.
func withViews(core *historyCore, views ...handlers.TrendView) {
	core.reply["GET /api/trend-views"] = answerJSON(views)
	core.reply["POST /api/trend-views"] = func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name    string `json:"name"`
			Replace bool   `json:"replace"`
		}
		_ = json.Unmarshal([]byte(core.sent[len(core.sent)-1]), &in)
		for _, v := range views {
			if v.Name == in.Name && !in.Replace {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"there is a view with this name","code":"name_taken"}`))
				return
			}
		}
		_, _ = w.Write([]byte(`{"id":9}`))
	}
}

func TestTrendsCommands(t *testing.T) {
	core := newHistoryCore(t)
	withViews(core, handlers.TrendView{ID: 4, Name: "Boiler room", Query: "pens=1~c1,3~h&range=yesterday", Author: "anna", UpdatedAt: time.Now().Add(-49 * time.Hour)})
	core.reply["/api/history/range"] = answerJSON(map[string]interface{}{"tags": []*history.Span{}})

	out, err := try(t, newTrendsListCmd())
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "4  Boiler room  2  yesterday  anna  2 d 1 h ago")
	if out, err = try(t, newTrendsShowCmd(), "boiler ROOM"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "(view 4, by anna)", "Period: yesterday", "1  Sede / Reparto / plc1 / temperatura  °C  yes", "switched off", "/trend?pens=1~c1,3~h&range=yesterday")

	if _, err = try(t, newTrendsSaveCmd(), "Boiler room", "temperatura"); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Errorf("a name that is taken: %v", err)
	}
	if _, err = try(t, newTrendsSaveCmd(), "Boiler room", "temperatura", "3", "--range", "week", "--live", "--replace"); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Name, Query string
		Replace     bool
	}
	if err = json.Unmarshal([]byte(core.sent[len(core.sent)-1]), &sent); err != nil {
		t.Fatal(err)
	}
	if q, _ := url.ParseQuery(sent.Query); q.Get("pens") != "1~c1,3~c2" || q.Get("range") != "week" || q.Get("live") != "1" || !sent.Replace {
		t.Errorf("saved %+v", sent)
	}
	if _, err = try(t, newTrendsSaveCmd(), "Other", "1", "--range", "9h"); err == nil || !strings.Contains(err.Error(), "lastweek") {
		t.Errorf("a period that is not there: %v", err)
	}
	if out, err = try(t, newTrendsRenameCmd(), "boiler room", "Boilers"); err != nil || !strings.Contains(out, `"Boiler room" is now "Boilers"`) {
		t.Errorf("%q %v", out, err)
	}
	if last := core.sent[len(core.sent)-1]; last != `{"id":4,"name":"Boilers"}` {
		t.Errorf("a new name sends %s", last)
	}
	core.reply["DELETE /api/trend-views/4"] = answerJSON(map[string]string{})
	if out, err = try(t, newTrendsDeleteCmd(), "4"); err != nil || !strings.Contains(out, "Boiler room") {
		t.Errorf("%q %v", out, err)
	}
	if _, err = try(t, newTrendsDeleteCmd(), "Kitchen"); err == nil || !strings.Contains(err.Error(), "there are: Boiler room") {
		t.Errorf("a view that is not there: %v", err)
	}
}

func TestViewsThatThePageCannotShow(t *testing.T) {
	core := newHistoryCore(t)
	withViews(core)
	many := []string{"Other"}
	for id := 1; id <= maxPens+1; id++ {
		many = append(many, strconv.Itoa(id))
	}
	for _, args := range [][]string{
		many, // the page would draw some of them only
		{"Other", "1", "--live", "--start", "today"}, {"Other", "1", "--live", "--range", "lastweek"},
		{"Other", "--query", "pens=1", "--range", "8h"}, {"Other", "--query", "pens=1", "--live"}, {"Other", "--query", "pens=1", "--start", "today"},
	} {
		if _, err := try(t, newTrendsSaveCmd(), args...); err == nil {
			t.Errorf("saved %v", args)
		}
	}
	for _, r := range core.seen {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
	}
}

// A tag that was deleted after the view was saved is left out and named: the
// others are still what the view is for.
func TestAViewWithATagThatIsGone(t *testing.T) {
	core := newHistoryCore(t)
	withViews(core, handlers.TrendView{ID: 4, Name: "v", Query: "pens=1,99&range=24h"}, handlers.TrendView{ID: 5, Name: "gone", Query: "pens=99&range=24h"})
	core.reply["/api/history/query"] = func(w http.ResponseWriter, r *http.Request) {
		if ids := r.URL.Query().Get("tag_ids"); ids != "1" {
			w.WriteHeader(http.StatusForbidden)
			answerJSON(map[string]interface{}{"error": "tags not found or access denied: [99]", "code": "tags_not_found", "tag_ids": []int{99}})(w, r)
			return
		}
		answerJSON(historyAnswer{TZ: "Europe/Rome", Series: []*history.Series{{Tag: allTags[0], Mode: history.Raw, Times: []int64{1766500000000},
			Columns: map[string]history.Column{"value": {1}}}}})(w, r)
	}
	out, err := try(t, newTrendsShowCmd(), "v")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "1  Sede / Reparto / plc1 / temperatura  °C  yes", "99  no longer there, or not yours to see  yes")

	if out, err = try(t, newTrendsDataCmd(), "v"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "temperatura  (tag 1, °C)", "Left out, no longer there or not yours to see: tag 99")
	if _, err = try(t, newTrendsDataCmd(), "gone"); err == nil || !strings.Contains(err.Error(), "no longer there") {
		t.Errorf("a view without a tag left: %v", err)
	}

	var got toolHistory
	askTool(t, "get_trend_data", map[string]interface{}{"view": "v"}, &got)
	if len(got.Series) != 1 || !slices.Equal(got.LeftOut, []int{99}) {
		t.Errorf("answered %+v", got)
	}
}

// The API takes one line for a question: pens drawn otherwise are asked apart,
// and answered as one.
func TestTheDataOfAViewWithItsOwnLines(t *testing.T) {
	core := newHistoryCore(t)
	withViews(core, handlers.TrendView{ID: 4, Name: "v", Query: "pens=3,1~ls,7&range=24h"})
	core.reply["/api/history/query"] = func(w http.ResponseWriter, r *http.Request) {
		ans := historyAnswer{TZ: "Europe/Rome", Series: []*history.Series{}}
		for _, id := range strings.Split(r.URL.Query().Get("tag_ids"), ",") {
			for _, tag := range allTags {
				if id == joinIDs([]int{tag.ID}) {
					ans.Series = append(ans.Series, &history.Series{Tag: tag, Mode: history.Raw, Times: []int64{1766500000000},
						Columns: map[string]history.Column{"value": {1}}, Texts: []string{"a", "b"}})
				}
			}
		}
		answerJSON(ans)(w, r)
	}
	flagJSON = true
	defer func() { flagJSON = false }()
	out, err := try(t, newTrendsDataCmd(), "v")
	if err != nil {
		t.Fatal(err)
	}
	var got historyAnswer
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	if len(got.Series) != 3 || got.Series[0].ID != 3 || got.Series[1].ID != 1 || got.Series[2].ID != 7 {
		t.Errorf("the order of the view is kept: %s", out)
	}
	lines := map[string]string{}
	for _, r := range core.seen {
		if q := r.URL.Query(); r.URL.Path == "/api/history/query" && q.Get("mode") != "raw" && q.Has("start") {
			lines[q.Get("line")] = q.Get("tag_ids")
		}
	}
	if lines["step"] != "1" || lines[""] != "3,7" {
		t.Errorf("asked %v", lines)
	}
}
