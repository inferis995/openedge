package cmd

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Two flags may share a variable, but then they need the same default: the
// last one registered sets it, and the other command starts from it.
func TestFlagsStartFromTheirDefault(t *testing.T) {
	// Set on purpose, its help says so.
	own := map[string]bool{"openedge history notes list --start": true}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if got := f.Value.String(); !f.Changed && !own[c.CommandPath()+" --"+f.Name] && got != f.DefValue {
				t.Errorf("%s --%s starts from %q, its default is %q", c.CommandPath(), f.Name, got, f.DefValue)
			}
		})
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
}
