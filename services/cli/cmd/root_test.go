package cmd

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// The exit code tells a wrong command line (2) from a refusal (1): the
// difference is whether the command's own code began.
func TestCommandLineMistakesAreToldApart(t *testing.T) {
	var started bool
	tree := func() *cobra.Command {
		root := &cobra.Command{Use: "x", SilenceErrors: true, SilenceUsage: true, Run: func(*cobra.Command, []string) {}}
		group := &cobra.Command{Use: "group"}
		one := &cobra.Command{Use: "one <id>", Args: cobra.ExactArgs(1),
			RunE: func(*cobra.Command, []string) error { return errors.New("refused by the server") }}
		one.Flags().Int("tag", 0, "")
		_ = one.MarkFlagRequired("tag")
		group.AddCommand(one)
		root.AddCommand(group)
		root.SetOut(io.Discard)
		started = false
		noteStart(root, &started)
		return root
	}
	for _, tc := range []struct {
		args    []string
		started bool
		usage   bool
	}{
		{[]string{"group", "one", "1", "--tag", "1"}, true, false},
		{[]string{"group", "one"}, false, false},
		{[]string{"group", "one", "1"}, false, false},
		{[]string{"group", "one", "1", "--nope"}, false, false},
		{[]string{"group", "two"}, true, true},
	} {
		root := tree()
		root.SetArgs(tc.args)
		err := root.Execute()
		var usage usageError
		if err == nil || started != tc.started || errors.As(err, &usage) != tc.usage {
			t.Errorf("%v: error %v, started %v", tc.args, err, started)
		}
	}
	root := tree()
	root.SetArgs([]string{"group"})
	if err := root.Execute(); err != nil {
		t.Errorf("a group alone shows its help: %v", err)
	}
}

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
