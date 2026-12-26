package cmd

import "testing"

// Without a period the tools ask for the last 24 hours. The times go as they
// were given: only the server knows the plant's clock.
func TestThePeriodOfTheOEETools(t *testing.T) {
	for _, c := range []struct{ from, to, wantFrom, wantTo string }{
		{"", "", "now-24h", "now"},
		{"now-7d", "", "now-7d", "now"},
		{"today-30d", "today", "today-30d", "today"},
		{"2026-11-10 06:00", "2026-11-10 14:00", "2026-11-10 06:00", "2026-11-10 14:00"},
		{"", "2026-11-10", "2026-11-09", "2026-11-10"},
		{"", "2026-11-10T06:00:00+01:00", "2026-11-09T06:00:00+01:00", "2026-11-10T06:00:00+01:00"},
	} {
		_, q, err := oeeToolRequest("get_oee_history", map[string]interface{}{"from": c.from, "to": c.to})
		if err != nil || q.Get("from") != c.wantFrom || q.Get("to") != c.wantTo {
			t.Errorf("%q to %q: asked %v (%v)", c.from, c.to, q, err)
		}
	}
	if _, _, err := oeeToolRequest("get_oee_history", map[string]interface{}{"to": "yesterday"}); err == nil {
		t.Error("the day before yesterday was made up")
	}
}

// history and by-shift: no profile is the whole plant.
func TestOEEToolsPlantWideWithoutProfile(t *testing.T) {
	for _, name := range []string{"get_oee_history", "get_oee_by_shift"} {
		path, q, err := oeeToolRequest(name, map[string]interface{}{})
		if err != nil || q.Has("profile_id") {
			t.Errorf("%s: %s %v %v", name, path, q, err)
		}
	}
	path, q, _ := oeeToolRequest("get_oee_history", map[string]interface{}{"profile_id": float64(3), "bucket": "day"})
	if path != "/api/oee/history-v2" || q.Get("profile_id") != "3" || q.Get("bucket") != "day" {
		t.Errorf("%s %v", path, q)
	}
}

// loss tree and reliability need a profile, and reliability carries it in the path.
func TestOEEToolsLossAndReliabilityNeedAProfile(t *testing.T) {
	for _, name := range []string{"get_loss_tree", "get_oee_reliability"} {
		if _, _, err := oeeToolRequest(name, map[string]interface{}{}); err == nil {
			t.Errorf("%s without profile_id accepted", name)
		}
	}
	path, q, err := oeeToolRequest("get_oee_reliability", map[string]interface{}{"profile_id": float64(7)})
	if err != nil || path != "/api/oee/profiles/7/reliability" || q.Has("profile_id") || q.Get("from") == "" {
		t.Errorf("%s %v %v", path, q, err)
	}
	path, q, _ = oeeToolRequest("get_loss_tree", map[string]interface{}{"profile_id": "7"})
	if path != "/api/oee/loss-tree" || q.Get("profile_id") != "7" {
		t.Errorf("%s %v", path, q)
	}
}
