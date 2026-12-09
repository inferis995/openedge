package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/ralph/industrial-edge-middleware/internal/version"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/config"
	"github.com/spf13/cobra"
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Show the CLI version and, when logged in, the server's",
	Long: `Print the release this CLI was built from. If a server is configured
(openedge login, OPENEDGE_URL or --url), also ask it which release it runs
(GET /api/system/version). Versions and channels: docs/development/RELEASES.md.`,
	Args: cobra.NoArgs,
	Run:  runVersion,
}

func runVersion(cmd *cobra.Command, args []string) {
	out := map[string]interface{}{"cli": version.Get()}

	cfg, _ := config.Load()
	if flagURL != "" || os.Getenv("OPENEDGE_URL") != "" || cfg.URL != "" {
		var server version.Info
		if err := GetClient().Get("/api/system/version", &server); err != nil {
			out["server_error"] = err.Error()
		} else {
			out["server"] = server
		}
	}

	if flagJSON {
		data, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(data))
		return
	}
	fmt.Printf("CLI:    %s\n", version.String())
	if s, ok := out["server"].(version.Info); ok {
		line := s.Version
		if s.Commit != "" {
			line += " (" + s.Commit + ")"
		}
		fmt.Printf("Server: %s\n", line)
	} else if e, ok := out["server_error"].(string); ok {
		fmt.Printf("Server: %sunavailable: %s%s\n", ColorYellow, e, ColorReset)
	}
}

func init() {
	rootCmd.AddCommand(versionCmd)
	// `openedge --version` as well as `openedge version`.
	rootCmd.Version = version.String()
}
