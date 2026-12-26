package cmd

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/config"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var (
	flagURL      string
	flagToken    string
	flagOrg      int
	flagJSON     bool
	flagInsecure bool
)

// banner is shown when the CLI is launched without a subcommand.
const banner = "\n" +
	"  ___                    _____    _\n" +
	" / _ \\ _ __   ___ _ __ | ____|__| | __ _  ___\n" +
	"| | | | '_ \\ / _ \\ '_ \\|  _| / _` |/ _` |/ _ \\\n" +
	"| |_| | |_) |  __/ | | | |__| (_| | (_| |  __/\n" +
	" \\___/| .__/ \\___|_| |_|_____\\__,_|\\__, |\\___|\n" +
	"      |_|                          |___/\n" +
	"      INDUSTRIAL IOT PLATFORM\n"

var rootCmd = &cobra.Command{
	Use:   "openedge",
	Short: "OpenEdge CLI — Industrial IoT Platform",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Print(banner)
		_ = cmd.Help()
	},
	Long: `OpenEdge CLI provides command-line access to the OpenEdge Industrial IoT Platform.

Manage gateways, tags, alarms, fleet operations, and AI-powered analytics.
Run 'openedge mcp' to start an MCP server for AI agent integration (Claude Code, Cursor).

Quick start:
  openedge login --url https://app.example.com
  openedge gateways list
  openedge tags list --gateway 2
  openedge alarms list --active`,
	// An error is said once, by Execute. How a command is called is shown
	// when it was called wrongly, not when the API refuses it.
	SilenceErrors:    true,
	PersistentPreRun: func(c *cobra.Command, _ []string) { c.SilenceUsage = true },
}

// Exit codes: 0 done, 1 it failed, 2 the command line was not understood.
const (
	exitFailed = 1
	exitUsage  = 2
)

// usageError is a mistake on the command line rather than a refusal of the
// server's.
type usageError struct{ error }

func (e usageError) Unwrap() error { return e.error }

// badUsage is the error of a wrong argument or flag.
func badUsage(format string, args ...interface{}) error {
	return usageError{fmt.Errorf(format, args...)}
}

// Execute runs the root command and says once what went wrong.
func Execute() {
	started := false
	cmd, err := runRoot(&started)
	if err == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "%sError: %v%s\n", ColorRed, err, ColorReset)
	// What cobra refuses before a command starts is a wrong command line.
	var usage usageError
	if started && !errors.As(err, &usage) {
		os.Exit(exitFailed)
	}
	fmt.Fprintf(os.Stderr, "  See: %s --help\n", cmd.CommandPath())
	os.Exit(exitUsage)
}

// runRoot runs the command; started tells whether it got as far as its own
// code.
func runRoot(started *bool) (*cobra.Command, error) {
	rootCmd.SilenceErrors, rootCmd.SilenceUsage = true, true
	noteStart(rootCmd, started)
	return rootCmd.ExecuteC()
}

// noteStart sets started when the code of a command of the tree begins: cobra's
// own hooks run before it has looked at the arguments and the required flags.
// A group of commands given a name it does not have refuses it: cobra would
// print the help and exit 0.
func noteStart(c *cobra.Command, started *bool) {
	if !c.Runnable() && c.HasSubCommands() {
		c.DisableFlagsInUseLine = true
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return badUsage("unknown command %q for %q", args[0], cmd.CommandPath())
		}
	}
	if run := c.RunE; run != nil {
		c.RunE = func(cmd *cobra.Command, args []string) error {
			*started = true
			return run(cmd, args)
		}
	}
	if run := c.Run; run != nil {
		c.Run = func(cmd *cobra.Command, args []string) {
			*started = true
			run(cmd, args)
		}
	}
	for _, sub := range c.Commands() {
		noteStart(sub, started)
	}
}

func init() {
	rootCmd.PersistentFlags().StringVar(&flagURL, "url", "", "OpenEdge API URL (overrides config)")
	rootCmd.PersistentFlags().StringVar(&flagToken, "token", "", "API token (overrides config)")
	rootCmd.PersistentFlags().IntVar(&flagOrg, "org", 0, "Organization ID (overrides config)")
	rootCmd.PersistentFlags().BoolVar(&flagJSON, "json", false, "Output raw JSON")
	rootCmd.PersistentFlags().BoolVar(&flagInsecure, "insecure", false, "Skip TLS certificate verification (on-prem self-signed certs)")

	rootCmd.AddCommand(loginCmd)
	rootCmd.AddCommand(logoutCmd)
	rootCmd.AddCommand(whoamiCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(orgsCmd)
	rootCmd.AddCommand(gatewaysCmd)
	rootCmd.AddCommand(tagsCmd)
	rootCmd.AddCommand(alarmsCmd)
	rootCmd.AddCommand(fleetCmd)
	rootCmd.AddCommand(aiopsCmd)
	rootCmd.AddCommand(forecastCmd)
	rootCmd.AddCommand(healthCmd)
	rootCmd.AddCommand(diagnosticsCmd)
	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(synopticsCmd)
}

// settings are where the CLI connects and as whom.
// Priority (highest wins): CLI flags > env vars > ~/.openedge/config.json
func settings() config.Config {
	cfg, _ := config.Load()

	if v := os.Getenv("OPENEDGE_URL"); v != "" {
		cfg.URL = v
	}
	if v := os.Getenv("OPENEDGE_TOKEN"); v != "" {
		cfg.Token = v
	}
	if v := os.Getenv("OPENEDGE_ORG_ID"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.OrgID = n
		}
	}
	if os.Getenv("OPENEDGE_INSECURE") == "true" {
		cfg.Insecure = true
	}

	if flagURL != "" {
		cfg.URL = flagURL
	}
	if flagToken != "" {
		cfg.Token = flagToken
	}
	if flagOrg != 0 {
		cfg.OrgID = flagOrg
	}
	if flagInsecure {
		cfg.Insecure = true
	}
	return cfg
}

// GetClient returns an API client on the settings.
func GetClient() *api.Client {
	cfg := settings()
	if cfg.URL == "" {
		fmt.Fprintln(os.Stderr, ColorRed+"Error: no API URL configured."+ColorReset)
		fmt.Fprintln(os.Stderr, "  Run:  openedge login --url <url>")
		fmt.Fprintln(os.Stderr, "  Or:   export OPENEDGE_URL=<url>")
		os.Exit(1)
	}

	return api.NewWithOptions(cfg.URL, cfg.Token, cfg.OrgID, cfg.Insecure)
}

// ANSI color codes: nothing when the output is not a terminal, so that what
// is piped or kept in a file is plain text (and with NO_COLOR, no-color.org).
var (
	ColorReset  = ansi("0")
	ColorRed    = ansi("31")
	ColorGreen  = ansi("32")
	ColorYellow = ansi("33")
	ColorCyan   = ansi("36")
	ColorBold   = ansi("1")
)

func ansi(code string) string {
	if os.Getenv("NO_COLOR") != "" || !term.IsTerminal(int(os.Stdout.Fd())) {
		return ""
	}
	return "\033[" + code + "m"
}

// PrintError prints an error to stderr in red and exits with code 1.
func PrintError(msg string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "%sError: %s%s\n", ColorRed, fmt.Sprintf(msg, args...), ColorReset)
	os.Exit(1)
}

// PrintSuccess prints a success message in green.
func PrintSuccess(msg string, args ...interface{}) {
	fmt.Printf("%s✓ %s%s\n", ColorGreen, fmt.Sprintf(msg, args...), ColorReset)
}

// PrintWarning prints a warning message in yellow.
func PrintWarning(msg string, args ...interface{}) {
	fmt.Printf("%s⚠ %s%s\n", ColorYellow, fmt.Sprintf(msg, args...), ColorReset)
}
