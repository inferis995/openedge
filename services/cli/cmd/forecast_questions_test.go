package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// What is asked can be said by half: the rest is worked out, and a change
// keeps what is not mentioned.
func TestQuestionBody(t *testing.T) {
	tag, meter, fifteen, limit, fifty := 101, 3, 15.0, 2000.0, 50.0
	reach := &questionOut{ID: 7, Name: "Salt", Kind: "reach", TagID: &tag, Target: &fifteen, Direction: "down", Notify: true, NotifyDays: 5,
		Subject: "Tank", Unit: "%", Author: "ann", Answer: &outlookOut{State: "expected", Current: &fifty}}
	bill := &questionOut{ID: 8, Kind: "total", MeterID: &meter, Metric: "cost", Target: &limit, Period: "month", NotifyDays: 7}
	type m = map[string]interface{}
	for name, c := range map[string]struct {
		cur   *questionOut
		given m
		want  m
	}{
		"a tag and a value":     {nil, m{"tag_id": 101, "target": 10.0}, m{"kind": "reach", "tag_id": 101, "target": 10.0}},
		"a tag and a period":    {nil, m{"tag_id": 88, "period": "month"}, m{"kind": "total", "tag_id": 88, "period": "month"}},
		"a meter alone":         {nil, m{"meter_id": 3}, m{"kind": "total", "meter_id": 3}},
		"two days":              {nil, m{"tag_id": 88, "from": "2026-12-01", "to": "2026-12-05"}, m{"kind": "total", "tag_id": 88, "period": "custom", "from": "2026-12-01", "to": "2026-12-05"}},
		"no limit":              {nil, m{"meter_id": 3, "target": 0.0}, m{"kind": "total", "meter_id": 3}},
		"zero is a value":       {nil, m{"tag_id": 101, "target": 0.0}, m{"kind": "reach", "tag_id": 101, "target": 0.0}},
		"another value":         {reach, m{"target": 10.0}, m{"kind": "reach", "tag_id": 101.0, "target": 10.0, "direction": "down", "name": "Salt", "notify": true, "notify_days": 5.0}},
		"on the other side":     {reach, m{"target": 90.0}, m{"kind": "reach", "tag_id": 101.0, "target": 90.0, "name": "Salt", "notify": true, "notify_days": 5.0}},
		"only the name":         {reach, m{"name": "Soda"}, m{"kind": "reach", "tag_id": 101.0, "target": 15.0, "direction": "down", "name": "Soda", "notify": true, "notify_days": 5.0}},
		"the limit goes":        {bill, m{"target": 0.0}, m{"kind": "total", "meter_id": 3.0, "metric": "cost", "period": "month", "notify": false, "notify_days": 7.0}},
		"from a meter to a tag": {bill, m{"tag_id": 88.0}, m{"kind": "total", "tag_id": 88.0, "period": "month", "notify": false, "notify_days": 7.0}},
		"from euros to kWh":     {bill, m{"metric": "quantity"}, m{"kind": "total", "meter_id": 3.0, "metric": "quantity", "period": "month", "notify": false, "notify_days": 7.0}},
		"from a date to a sum":  {reach, m{"period": "month"}, m{"kind": "total", "tag_id": 101.0, "period": "month", "direction": "down", "name": "Salt", "notify": true, "notify_days": 5.0}},
		"another tag":           {reach, m{"tag_id": 102.0}, m{"kind": "reach", "tag_id": 102.0, "target": 15.0, "name": "Salt", "notify": true, "notify_days": 5.0}},
	} {
		got, err := questionBody(c.cur, c.given)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v %v, want %v", name, got, err, c.want)
		}
		if c.cur != nil {
			gone := name == "from a meter to a tag" || name == "from euros to kWh" || name == "from a date to a sum"
			if note := c.cur.droppedLimit(c.given, got); (note != "") != gone {
				t.Errorf("%s: it says %q", name, note)
			}
		}
	}
}

func TestAnswerText(t *testing.T) {
	num := func(v float64) *float64 { return &v }
	at := func(day int) *time.Time {
		x := time.Now().AddDate(0, 0, day)
		return &x
	}
	if got := comingText(&comingOut{Source: "maintenance", Kind: "reach", State: "learning", Answer: &outlookOut{State: "learning", Reason: "short_history", HistoryDays: 1, NeededDays: 3}}); !strings.HasPrefix(got, "still learning") {
		t.Errorf("a plan with no history says %q", got)
	}
	if got := answerNotes("reach", &outlookOut{State: "expected", Current: num(120000), PerDay: num(1234.5), Trust: "low", TypicalError: num(1.3), Tests: 4, HistoryDays: 30}, "pz"); !reflect.DeepEqual(got,
		[]string{"Now 120,000 pz, usually +1,234 pz a day", "Trust low: average error 130% in 4 tests on the past, 30 days of history"}) {
		t.Errorf("notes: %q", got)
	}
	// Midnight at the plant, which is another hour where this runs.
	month := time.Date(2030, 2, 1, 0, 0, 0, 0, time.FixedZone("", -5*3600))
	ended := time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)
	noon := ended.Add(12 * time.Hour)
	for want, c := range map[string]struct {
		kind string
		o    *outlookOut
	}{
		"no answer yet": {"reach", nil},
		"still learning: 2 days of history, it takes at least 3":                           {"reach", &outlookOut{State: "learning", Reason: "short_history", HistoryDays: 2, NeededDays: 3}},
		"no answer: the readings stopped, the last one was on Sat 2025-02-01":              {"reach", &outlookOut{State: "learning", Reason: "stale", At: &noon}},
		"no answer: the tag has changed and the question no longer fits it":                {"reach", &outlookOut{State: "learning", Reason: "changed"}},
		"no answer: the period has no readings":                                            {"total", &outlookOut{State: "learning", Reason: "no_data", PeriodEnd: &ended}},
		"at least 4.5 bar: the period is over, nobody can say if under the limit of 5 bar": {"total", &outlookOut{State: "estimated", Partial: true, Current: num(4.5), Target: num(5), At: &ended, PeriodEnd: &ended}},
		"4.5 bar in all: the period is over, under the limit of 5 bar":                     {"total", &outlookOut{State: "not_expected", Current: num(4.5), Q50: num(4.5), Target: num(5), At: &ended, PeriodEnd: &ended}},
		"already there, now 4.5 bar":                                                       {"reach", &outlookOut{State: "reached", Current: num(4.5)}},
		"unlikely: 3 chances in 10 within 60 days":                                         {"reach", &outlookOut{State: "unlikely", Probability: num(0.27), LookAheadDays: 60}},
		"not expected: it moves between 1 bar and 2 bar with no trend":                     {"reach", &outlookOut{State: "not_expected", Reason: "stable", Low: num(1), High: num(2)}},
		"it gets there about every 2.5 days (9 times in 30 days): no single date to give":  {"reach", &outlookOut{State: "recurrent", EveryDays: num(2.53), Times: 9, HistoryDays: 30}},
		at(20).Format("Mon 2006-01-02") + ", between " + at(18).Format("Mon 2006-01-02") + " and " + at(25).Format("Mon 2006-01-02") + " 8 times in 10": {"reach",
			&outlookOut{State: "expected", P10: at(18), P50: at(20), P90: at(25)}},
		"about 12,345 bar, between 12,000 bar and 13,000 bar 8 times in 10 by the end of Thu 2030-01-31: under the limit of 20,000 bar": {"total",
			&outlookOut{State: "not_expected", Q10: num(12000), Q50: num(12345), Q90: num(13000), Target: num(20000), PeriodEnd: &month}},
	} {
		if got := answerText(c.kind, c.o, "bar"); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

// fakeQuestions serves one saved question, 7, and what is coming; it keeps the
// last body sent.
func fakeQuestions(t *testing.T) (url string, sent *map[string]interface{}) {
	sent = &map[string]interface{}{}
	saved := `{"id":7,"name":"Salt","kind":"reach","tag_id":101,"target":15,"direction":"down","notify":true,"notify_days":5,
		"subject":"Tank","unit":"%","answer":{"state":"expected","trust":"high","history_days":90,"p50":"2030-01-05T10:00:00Z",
		"past":[{"t":"2030-01-01T00:00:00Z","v":3}],"ahead":[{"t":"2030-01-02T00:00:00Z","q50":2}]}}`
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			body, _ := io.ReadAll(r.Body)
			*sent = nil
			_ = json.Unmarshal(body, sent)
		}
		if r.URL.Path == "/api/forecast/questions/preview" && r.Method == http.MethodGet {
			*sent = map[string]interface{}{}
			for k, v := range r.URL.Query() {
				(*sent)[k] = v[0]
			}
			_, _ = w.Write([]byte(saved))
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/forecast/questions":
			_, _ = w.Write([]byte("[" + saved + "]"))
		case "PUT /api/forecast/questions/7", "POST /api/forecast/questions":
			_, _ = w.Write([]byte(saved))
		case "DELETE /api/forecast/questions/7":
			_, _ = w.Write([]byte(`{"message":"question deleted"}`))
		case "GET /api/forecast/questions/suggestions?tag_id=101":
			_, _ = w.Write([]byte(`{"can_reach":true}`))
		case "GET /api/forecast/upcoming":
			_, _ = w.Write([]byte(`{"items":[{"source":"order","ref_id":1,"title":"OP-1","kind":"reach","state":"expected"},
				{"source":"part","ref_id":2,"title":"Filter","kind":"reach","state":"expected"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(core.Close)
	return core.URL, sent
}

// The MCP tools: answers come without the points of their chart, a change
// sends the whole question back, a list can be narrowed.
func TestForecastQuestionTools(t *testing.T) {
	core, sent := fakeQuestions(t)
	s := &mcpServer{client: api.New(core, "token", 1)}
	call := func(tool string, args map[string]interface{}) string {
		t.Helper()
		out, err := s.executeTool(tool, args)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		return out
	}

	out := call("preview_forecast_question", map[string]interface{}{"tag_id": float64(101), "target": "15"})
	if strings.Contains(out, "ahead") || strings.Contains(out, "past") || !strings.Contains(out, `"trust": "high"`) {
		t.Errorf("preview answered %s", out)
	}
	if (*sent)["kind"] != "reach" || (*sent)["target"] != "15" || (*sent)["tag_id"] != "101" {
		t.Errorf("preview asked %v", *sent)
	}

	call("save_forecast_question", map[string]interface{}{"question_id": float64(7), "notify": false})
	if (*sent)["notify"] != false || (*sent)["name"] != "Salt" || (*sent)["target"] != 15.0 || (*sent)["direction"] != "down" || (*sent)["answer"] != nil {
		t.Errorf("changed to %v", *sent)
	}
	if _, err := s.executeTool("save_forecast_question", map[string]interface{}{"question_id": float64(9)}); err == nil {
		t.Error("a question that is not there was changed")
	}

	if out := call("list_forecast_questions", nil); strings.Contains(out, "ahead") || !strings.Contains(out, `"id": 7`) {
		t.Errorf("list answered %s", out)
	}
	if out := call("get_upcoming_predictions", map[string]interface{}{"source": "part, energy"}); strings.Contains(out, "OP-1") || !strings.Contains(out, "Filter") {
		t.Errorf("parts coming: %s", out)
	}
	call("get_forecast_suggestions", map[string]interface{}{"tag_id": float64(101)})
	call("delete_forecast_question", map[string]interface{}{"question_id": float64(7)})
	for _, tool := range []string{"delete_forecast_question", "get_forecast_suggestions"} {
		if _, err := s.executeTool(tool, map[string]interface{}{}); err == nil {
			t.Errorf("%s with no arguments did not complain", tool)
		}
	}
}
