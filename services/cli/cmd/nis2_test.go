package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The incident and SIEM tools: listed, none of them submits a report,
// decides significance or signs; an alarm goes to from-alarm; an agent's
// "significant" and unknown fields are dropped.
//nolint:gocyclo // one scenario, step by step
func TestNIS2Tools(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range nis2Tools() {
		names[tool.Name] = true
		for _, bad := range []string{"submit", "sign_", "_sign", "approve", "decide"} {
			if strings.HasPrefix(tool.Name, bad) || strings.HasSuffix(tool.Name, bad) || strings.Contains(tool.Name, bad+"_") {
				t.Errorf("tool %s: %s", tool.Name, bad)
			}
		}
	}
	for _, n := range []string{"list_incidents", "create_incident", "update_incident", "add_incident_timeline_entry", "assess_incident_significance",
		"get_incident_draft", "save_incident_action", "get_incident_kpis", "list_siem_destinations", "test_siem_destination"} {
		if !names[n] {
			t.Errorf("tool %s missing", n)
		}
	}

	var calls []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-OpenEdge-Client")+" "+string(b))
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	defer core.Close()
	t.Setenv("OPENEDGE_URL", core.URL)
	t.Setenv("OPENEDGE_TOKEN", "token")
	client, _ := getMCPClient()
	s := &mcpServer{client: client}
	run := func(name string, args string) {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(args), &m); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := s.nis2Tool(name, m); !ok || err != nil {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
	}
	run("create_incident", `{"alarm_event_id": 42, "title": "x", "signature": {"password": "p"}}`)
	run("assess_incident_significance", `{"incident_id": 7, "answers": {"op_disruption": "yes"}, "significant": true}`)
	run("update_incident", `{"incident_id": 7, "fields": {"status": "contained", "significant": true, "reports": []}}`)
	run("get_incident_draft", `{"incident_id": 7, "stage": "notification", "format": "pdf", "lang": "en"}`)
	if len(calls) != 4 {
		t.Fatalf("calls: %v", calls)
	}
	if !strings.HasPrefix(calls[0], "POST /api/incidents/from-alarm mcp ") || !strings.Contains(calls[0], `"alarm_event_id":42`) ||
		strings.Contains(calls[0], "signature") {
		t.Errorf("from alarm: %s", calls[0])
	}
	if !strings.HasPrefix(calls[1], "PUT /api/incidents/7/significance") || strings.Contains(calls[1], "significant\"") {
		t.Errorf("significance decided by the agent: %s", calls[1])
	}
	if strings.Contains(calls[2], "significant") || strings.Contains(calls[2], "reports") || !strings.Contains(calls[2], `"status":"contained"`) {
		t.Errorf("update: %s", calls[2])
	}
	if !strings.HasPrefix(calls[3], "POST /api/incidents/7/drafts/notification/archive") {
		t.Errorf("pdf draft: %s", calls[3])
	}
}
