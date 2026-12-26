package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// What whoami says is what the CLI uses, wherever it comes from.
func TestWhoamiSaysWhereItConnects(t *testing.T) {
	core := newHistoryCore(t)
	core.reply["/api/auth/me"] = answerJSON(map[string]interface{}{"id": 7, "username": "operatore", "role": "user", "org_id": 2})
	// Not whoamiCmd itself: a command that has a parent executes its root.
	whoami := func() (string, error) { return try(t, &cobra.Command{Use: "whoami", RunE: runWhoami}) }
	out, err := whoami()
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "Username operatore", "Belongs to organization 2", "URL "+core.URL, "Organization 2")

	flagJSON = true
	defer func() { flagJSON = false }()
	out, err = whoami()
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, `"url": "`+core.URL+`"`, `"org_id": 2`, `"username": "operatore"`)
	if strings.Contains(out, `"token"`) {
		t.Errorf("a token in the output:\n%s", out)
	}
}
