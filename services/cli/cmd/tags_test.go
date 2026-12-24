package cmd

import (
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

func TestAnomaliesAndDigest(t *testing.T) {
	core := newHistoryCore(t)
	core.reply["/api/aiops/anomalies"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tag_id":1,"tag_alias":"temperatura","baseline_mean":20.25,"baseline_std_dev":0.5,
			"anomalies":[{"bucket":"2026-12-24T10:00:00Z","value":31.5,"z_score":22.5,"direction":"high"}]}`))
	}
	out, err := try(t, newAnomaliesCmd(), "--tag", "temperatura", "--window", "72", "--baseline", "14")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "usually 20.25, give or take 0.5", "2026-12-24T10:00:00Z  31.5  22.5  high")
	if q := core.last("/api/aiops/anomalies"); q.Get("tag_id") != "1" || q.Get("window_hours") != "72" || q.Get("baseline_days") != "14" {
		t.Errorf("asked %v", q)
	}
	var b strings.Builder
	printDigest(&b, &alarmDigest{PeriodHours: 24, Fired: 2, Active: 1, Cleared: 1, BySeverity: map[string]int{"critical": 2}})
	wants(t, b.String(), "Last 24 hours: 2 alarms, 1 still active, 1 cleared (critical 2, warning 0, info 0)")
}
