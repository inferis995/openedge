package cmd

import (
	"errors"
	"io"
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
