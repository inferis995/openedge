package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/history"
)

func TestTagsCommands(t *testing.T) {
	core := newHistoryCore(t)
	now := time.Now().UnixMilli()
	core.reply["/api/tags"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"id":1,"gateway_id":4,"code":"40001","alias":"temperatura","data_type":"REAL","eu_unit":"°C"},
			{"id":3,"gateway_id":4,"code":"40003","alias":"pompa","data_type":"BOOL","value_labels":{"1":"In marcia"}},
			{"id":9,"gateway_id":4,"code":"40009","data_type":"INT"}]`))
	}
	core.reply["/api/tags/shadows"] = answerJSON([]handlers.TagShadowResponse{
		{TagID: 1, Value: 63.629999999999995, Ts: now - 10800000, Source: "live"},
		{TagID: 3, Value: 1, Quality: 64, Ts: now - 7200000, Source: "historian"}, {TagID: 9}})
	core.reply["/api/tags/3/shadow"] = answerJSON(handlers.TagShadowResponse{TagID: 3, Value: 1, Quality: 64, Ts: now - 7200000, Source: "historian"})
	core.reply["/api/history/query"] = answerJSON(historyAnswer{TZ: "Europe/Rome", Series: []*history.Series{{Tag: pompa}}})
	core.reply["POST /api/tags/3/write"] = answerJSON(map[string]string{"message": "queued"})

	for _, name := range []string{"list", "shadows"} {
		c, _, err := rootCmd.Find([]string{"tags", name})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		c.SetOut(&b)
		c.SetContext(t.Context())
		if err := c.RunE(c, nil); err != nil {
			t.Fatal(err)
		}
		c.SetOut(nil)
		wants(t, b.String(), "temperatura  40001  REAL  63.63 °C  good  3 h ago  live", "In marcia (1)  uncertain  2 h ago  historian", "40009  INT  -  none  never")
	}
	var last []tagValue
	askTool(t, "get_tag_shadows", map[string]interface{}{}, &last)
	if len(last) != 3 || last[1].GatewayID != 4 || last[1].State != "In marcia" || last[2].Quality != "none" {
		t.Errorf("answered %+v", last)
	}
	c, _, _ := rootCmd.Find([]string{"tags", "get"})
	var b strings.Builder
	c.SetOut(&b)
	c.SetContext(t.Context())
	if err := c.RunE(c, []string{"pompa"}); err != nil {
		t.Fatal(err)
	}
	c.SetOut(nil)
	wants(t, b.String(), "Value: In marcia (1)", "Quality: uncertain", "(Europe/Rome), 2 h ago")

	c, _, _ = rootCmd.Find([]string{"tags", "write"})
	c.SetContext(t.Context())
	for text, sent := range map[string]string{"-5": `{"value":-5}`, "true": `{"value":true}`, "T": `{"value":"T"}`, "Inf": `{"value":"Inf"}`, "Rossa 12": `{"value":"Rossa 12"}`} {
		if err := c.RunE(c, []string{"pompa", text}); err != nil {
			t.Fatal(err)
		}
		if got := core.sent[len(core.sent)-1]; got != sent {
			t.Errorf("%q writes %s, want %s", text, got, sent)
		}
	}
}

func TestAnomalies(t *testing.T) {
	core := newHistoryCore(t)
	answer := ""
	core.reply["/api/aiops/anomalies"] = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(answer)) }
	answer = `{"tag_id":1,"tag_alias":"temperatura","unit":"°C","method":"hours","window_hours":72,"intervals":70,"status":"ok","note":"70 hours compared",
		"baseline":{"start":"2026-12-07T10:00:00+01:00","end":"2026-12-21T10:00:00+01:00","intervals":336,
			"usual":{"average":{"median":20.25,"spread":0.5},"max":{"median":22,"spread":0}}},
		"anomalies":[{"bucket":"2026-12-24T10:00:00+01:00","statistic":"average","value":31.5,"usual":20.25,"z_score":22.5,"direction":"high"},
			{"bucket":"2026-12-24T11:00:00+01:00","statistic":"max","value":21,"usual":22,"z_score":null,"direction":"low"}]}`
	out, err := try(t, newAnomaliesCmd(), "--tag", "temperatura", "--window", "72", "--baseline", "14")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "temperatura (tag 1): 70 hours compared with 336 before", "Usual average of an hour: 20.25 °C, give or take 0.5",
		"2026-12-24T10:00:00+01:00  average  31.5  20.25  22.5  high", "2026-12-24T11:00:00+01:00  max  21  22  -  low")
	if q := core.last("/api/aiops/anomalies"); q.Get("tag_id") != "1" || q.Get("window_hours") != "72" || q.Get("baseline_days") != "14" {
		t.Errorf("asked %v", q)
	}

	// No anomalies says that nothing happened only when there was something to compare.
	answer = `{"tag_id":1,"tag_alias":"temperatura","status":"not_enough_data","anomalies":[],"note":"Not enough hours before the window."}`
	if out, err = try(t, newAnomaliesCmd(), "--tag", "1"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "temperatura (tag 1): Not enough hours before the window.")
	if strings.Contains(out, "ordinary") {
		t.Errorf("not known passes for nothing wrong:\n%s", out)
	}
	answer = `{"tag_id":1,"tag_alias":"temperatura","status":"ok","intervals":1,"anomalies":[]}`
	if out, err = try(t, newAnomaliesCmd(), "--tag", "1"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "1 hour compared", "Nothing out of the ordinary.")
}

func TestDigest(t *testing.T) {
	var d alarmDigest
	if err := json.Unmarshal([]byte(`{"period_hours":24,"total_fired":1200,"still_active":1,"cleared":1199,"by_severity":{"critical":1200},"truncated":true,
		"alarms":[{"severity":"critical","tag_alias":"kWh","alarm_type":"high","value_at_trigger":5000000,"trigger_time":"2026-12-24T10:00:00Z",
			"status":"cleared","clear_time":"2026-12-24T10:30:00Z","message":"too much"}]}`), &d); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	printDigest(&b, &d)
	wants(t, b.String(), "Last 24 hours: 1200 alarms, 1 still active, 1199 cleared (critical 1200, warning 0, info 0)",
		"kWh  high  5000000  cleared  30 min  too much", "Only the last 1 of them")
}
