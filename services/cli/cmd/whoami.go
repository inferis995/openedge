package cmd

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/config"
	"github.com/spf13/cobra"
)

var whoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "The signed-in user, and where the CLI connects",
	Args:  cobra.NoArgs,
	RunE:  runWhoami,
}

type meResponse struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	FullName string `json:"full_name"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	OrgID    *int   `json:"org_id"`
}

// connection is where the CLI connects. Not the token: what a command prints
// ends up in logs.
type connection struct {
	URL        string `json:"url"`
	OrgID      int    `json:"org_id"`
	Insecure   bool   `json:"insecure"`
	ConfigFile string `json:"config_file"`
}

func runWhoami(cmd *cobra.Command, _ []string) error {
	var me meResponse
	if err := GetClient().Get("/api/auth/me", &me); err != nil {
		return err
	}
	cfg := settings()
	at := connection{URL: cfg.URL, OrgID: cfg.OrgID, Insecure: cfg.Insecure, ConfigFile: config.Path()}

	if flagJSON {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]interface{}{"user": me, "connection": at})
	}
	writeWhoami(cmd.OutOrStdout(), &me, &at)
	return nil
}

func writeWhoami(w io.Writer, me *meResponse, at *connection) {
	line := func(name, format string, args ...interface{}) {
		_, _ = fmt.Fprintf(w, "  %-14s"+format+"\n", append([]interface{}{name}, args...)...)
	}
	_, _ = fmt.Fprintf(w, "%sUser%s\n", ColorBold, ColorReset)
	line("ID", "%d", me.ID)
	line("Username", "%s", me.Username)
	if me.FullName != "" {
		line("Name", "%s", me.FullName)
	}
	if me.Email != "" {
		line("Email", "%s", me.Email)
	}
	line("Role", "%s", me.Role)
	if me.OrgID != nil {
		line("Belongs to", "organization %d", *me.OrgID)
	} else {
		line("Belongs to", "%severy organization (global admin)%s", ColorYellow, ColorReset)
	}

	_, _ = fmt.Fprintf(w, "\n%sConnection%s\n", ColorBold, ColorReset)
	line("URL", "%s", at.URL)
	if at.OrgID != 0 {
		line("Organization", "%d", at.OrgID)
	}
	if at.Insecure {
		line("TLS", "%scertificate not verified%s", ColorYellow, ColorReset)
	} else {
		line("TLS", "%scertificate verified%s", ColorGreen, ColorReset)
	}
	line("Config file", "%s", at.ConfigFile)
}
