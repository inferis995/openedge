package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The assessment tools are listed (the count is logged: README and the
// skill quote it), none of them signs, bulk answers carry zone names to
// zone ids and drop anything else an agent adds.
func TestAssessmentTools(t *testing.T) {
	s := &mcpServer{client: api.New("http://core", "token", 0)}
	resp := s.handleToolsList(&jsonRPCRequest{ID: 1})
	raw, _ := json.Marshal(resp.Result)
	var res struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	t.Logf("MCP tools: %d", len(res.Tools))
	seen := map[string]bool{}
	for _, tool := range res.Tools {
		if seen[tool.Name] {
			t.Errorf("tool %s listed twice", tool.Name)
		}
		seen[tool.Name] = true
	}
	for _, n := range []string{"list_assessment_frameworks", "list_assessments", "create_assessment", "answer_assessment_questions",
		"get_assessment_score", "list_assessment_gaps", "export_assessment_report", "create_remediation_actions", "list_remediation_actions"} {
		if !seen[n] {
			t.Errorf("tool %s missing", n)
		}
	}

	var body string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/assessments/7" {
			_, _ = w.Write([]byte(`{"id":7,"frameworks":[{"key":"iec62443_3_3"}],"zones":[{"id":41,"name":"Cella robot"},{"id":42,"name":"Rete"}]}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		body = r.Method + " " + r.URL.Path + " " + string(b)
		_, _ = w.Write([]byte(`{"saved":[]}`))
	}))
	defer core.Close()
	t.Setenv("OPENEDGE_URL", core.URL)
	t.Setenv("OPENEDGE_TOKEN", "token")
	client, _ := getMCPClient()
	s = &mcpServer{client: client}
	_, err := s.executeTool("answer_assessment_questions", map[string]interface{}{"assessment_id": float64(7), "answers": []interface{}{
		map[string]interface{}{"question_id": "SR1.1", "zone": "cella robot", "value": "yes",
			"signature": map[string]interface{}{"password": "x"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body, "PUT /api/assessments/7/answers") || !strings.Contains(body, `"zone_id":41`) ||
		!strings.Contains(body, `"framework":"iec62443_3_3"`) || strings.Contains(body, "signature") || strings.Contains(body, `"zone"`) {
		t.Errorf("sent %s", body)
	}
	if _, err := s.executeTool("answer_assessment_questions", map[string]interface{}{"assessment_id": float64(7), "answers": []interface{}{
		map[string]interface{}{"question_id": "SR1.1", "zone": "Altrove", "value": "yes"}}}); err == nil {
		t.Error("an unknown zone accepted")
	}
	if _, err := s.executeTool("create_assessment", map[string]interface{}{"title": "Misure di base", "frameworks": []interface{}{"acn_base"},
		"entity_type": "essential"}); err != nil || !strings.HasPrefix(body, "POST /api/assessments ") || !strings.Contains(body, `"entity_type":"essential"`) {
		t.Errorf("the entity type is not sent: %v %s", err, body)
	}
}

func TestReadAnswerFile(t *testing.T) {
	dir := t.TempDir()
	csvFile := filepath.Join(dir, "a.csv")
	_ = os.WriteFile(csvFile, []byte("\xef\xbb\xbfframework;question_id;zone;value;maturity;notes\nnis2;NIS2-GOV-01;;no;;nessuna delibera\nnis2;NIS2-A-02;;;3;\n"), 0o600)
	got, err := readAnswerFile(csvFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0]["value"] != "no" || got[0]["notes"] != "nessuna delibera" || got[1]["maturity"] != 3 {
		t.Errorf("csv %+v", got)
	}
	jsonFile := filepath.Join(dir, "a.json")
	_ = os.WriteFile(jsonFile, []byte(`{"answers":[{"framework":"quickcheck","question_id":"QC-01","value":"yes"}]}`), 0o600)
	if got, err := readAnswerFile(jsonFile); err != nil || len(got) != 1 || got[0]["question_id"] != "QC-01" {
		t.Errorf("json %+v %v", got, err)
	}
	bad := filepath.Join(dir, "b.csv")
	_ = os.WriteFile(bad, []byte("a,b\n1,2\n"), 0o600)
	if _, err := readAnswerFile(bad); err == nil {
		t.Error("a CSV without question_id accepted")
	}
}
