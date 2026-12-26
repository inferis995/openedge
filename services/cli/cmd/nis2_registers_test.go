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
)

// The register tools: every one is dispatched, none approves, signs or closes
// a duty; what an agent adds to a call beyond the known fields is dropped.
//
//nolint:gocyclo // one scenario, step by step
func TestNIS2RegisterTools(t *testing.T) {
	var calls []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("X-OpenEdge-Client")+" "+string(b))
		_, _ = w.Write([]byte(`{"id":5}`))
	}))
	defer core.Close()
	t.Setenv("OPENEDGE_URL", core.URL)
	t.Setenv("OPENEDGE_TOKEN", "token")
	client, _ := getMCPClient()
	s := &mcpServer{client: client}

	for _, tool := range nis2RegisterTools() {
		for _, bad := range []string{"submit", "sign", "approve", "receipt", "complete"} {
			if strings.Contains(tool.Name, bad) {
				t.Errorf("tool %s: %s", tool.Name, bad)
			}
		}
		if _, ok, _ := s.nis2RegisterTool(tool.Name, map[string]interface{}{}); !ok {
			t.Errorf("tool %s is listed and not dispatched", tool.Name)
		}
	}
	if _, ok, _ := s.nis2RegisterTool("list_incidents", nil); ok {
		t.Error("a tool of another module was taken")
	}

	run := func(name, args string) []string {
		t.Helper()
		calls = nil
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(args), &m); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := s.nis2RegisterTool(name, m); !ok || err != nil {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
		return calls
	}
	got := run("update_nis2_duty", `{"key": "annual_update", "occurrence": "2027", "note": "bozza", "status": "done", "done_on": "2027-05-01"}`)
	if len(got) != 1 || got[0] != `PUT /api/nis2-registers/duties/annual_update/2027 mcp {"note":"bozza"}` {
		t.Errorf("a duty closed by an agent: %v", got)
	}
	if _, _, err := s.nis2RegisterTool("update_nis2_duty", map[string]interface{}{"key": "../documents", "occurrence": "1", "note": "x"}); err == nil {
		t.Error("a path in the key was accepted")
	}
	got = run("save_nis2_duty", `{"happened_on": "2027-03-01", "note": "nuova sede", "duty": "registration"}`)
	if len(got) != 1 || !strings.HasPrefix(got[0], "POST /api/nis2-registers/changes ") || !strings.Contains(got[0], `"duty":"change_14d"`) {
		t.Errorf("change: %v", got)
	}
	got = run("save_nis2_document", `{"doc_type": "risk_policy", "title": "Policy", "state": "approved", "new_version": {"version": "1.0", "approver_name": "x"}}`)
	if len(got) != 2 || strings.Contains(got[0], "approved") || got[1] != `POST /api/nis2-registers/documents/5/versions mcp {"version":"1.0"}` {
		t.Errorf("document: %v", got)
	}
	got = run("save_nis2_document", `{"document_id": 9, "new_version": {"version": "1.1"}}`)
	if len(got) != 1 || !strings.HasPrefix(got[0], "POST /api/nis2-registers/documents/9/versions") {
		t.Errorf("only a version: %v", got)
	}
	got = run("save_nis2_supplier", `{"supplier_id": 3, "fields": {"relevance": "ict", "last_review": "x", "id": 4}}`)
	if len(got) != 1 || got[0] != `PUT /api/nis2-registers/suppliers/3 mcp {"relevance":"ict"}` {
		t.Errorf("supplier: %v", got)
	}
	got = run("list_nis2_training", `{"group": "management", "valid": false}`)
	if len(got) != 2 || !strings.Contains(got[0], "group=management") || !strings.Contains(got[0], "valid=false") {
		t.Errorf("training: %v", got)
	}
	got = run("get_nis2_registers", `{"evidence": true}`)
	if len(got) != 3 || !strings.Contains(got[1], "days=90") || !strings.Contains(got[2], "/evidence") {
		t.Errorf("overview: %v", got)
	}
}

func TestNIS2RegisterSetFlags(t *testing.T) {
	body, err := nrSupplierFields.body([]string{"name=ACME = Srl", "cpv_codes=48000000-8, 72000000-5", "remote_access=yes", "owner_id=", "contract_end=",
		`clauses={"incident_notice":"yes"}`, "asset_ids=1,2"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(body)
	want := `{"asset_ids":[1,2],"clauses":{"incident_notice":"yes"},"contract_end":"","cpv_codes":["48000000-8","72000000-5"],"name":"ACME = Srl","owner_id":null,"remote_access":true}`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
	for _, bad := range []string{"nope=1", "name", "remote_access=maybe", "owner_id=x", "asset_ids=a", "clauses=x"} {
		if _, err := nrSupplierFields.body([]string{bad}); err == nil {
			t.Errorf("--set %s accepted", bad)
		}
	}
}

// A new version goes with its file; the import only checks until --apply.
func TestNIS2RegisterCommands(t *testing.T) {
	var calls []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c := r.Method + " " + r.URL.RequestURI()
		if strings.Contains(string(b), `name="file"; filename="policy.pdf"`) {
			c += " +file"
		}
		calls = append(calls, c)
		_, _ = w.Write([]byte(`{"id":8}`))
	}))
	defer core.Close()
	t.Setenv("OPENEDGE_URL", core.URL)
	t.Setenv("OPENEDGE_TOKEN", "token")
	file := filepath.Join(t.TempDir(), "policy.pdf")
	if err := os.WriteFile(file, []byte("%PDF-1.4"), 0o600); err != nil {
		t.Fatal(err)
	}
	nrSet, nrFile = []string{"version=2.0"}, file
	defer func() { nrSet, nrFile = nil, "" }()
	if err := nrVersionCmd.RunE(nrVersionCmd, []string{"4"}); err != nil {
		t.Fatal(err)
	}
	if err := nrSuppliersImportCmd.RunE(nrSuppliersImportCmd, []string{file}); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/nis2-registers/documents/4/versions", "POST /api/nis2-registers/documents/4/versions/8/file +file",
		"POST /api/nis2-registers/suppliers/import?dry_run=true +file"}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s", strings.Join(calls, "\n"))
	}
}
