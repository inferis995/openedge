package cmd

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// What the API refuses is said once, by Execute: cobra writes neither the
// error nor the usage. A command called wrongly still shows how to call it.
func TestARefusalIsSaidOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"no lot FIN-0I","code":"lot_not_found"}`)
	}))
	defer srv.Close()
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	defer func() { rootCmd.SetOut(nil); rootCmd.SetErr(nil) }()

	call := func(args ...string) error {
		out.Reset()
		rootCmd.SetArgs(append(args, "--url", srv.URL, "--token", "tok"))
		return rootCmd.Execute()
	}
	err := call("mes", "lots", "consume", "FIN-0I", "--order", "3", "--qty", "1")
	if err == nil || !strings.Contains(err.Error(), "lot_not_found") {
		t.Fatalf("error %v", err)
	}
	if out.Len() > 0 {
		t.Errorf("cobra wrote:\n%s", out.String())
	}
	if err = call("mes", "lots", "list", "--nope"); err == nil {
		t.Fatal("an unknown flag must be refused")
	}
	if !strings.Contains(out.String(), "Usage:") {
		t.Errorf("no usage for a wrong call:\n%s", out.String())
	}
}
