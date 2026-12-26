package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

var settingsCmd = &cobra.Command{
	Use:   "settings",
	Short: "Platform settings",
}

func init() {
	settingsCmd.AddCommand(newWriteMaxAgeCmd(), newRetainCmd(), newPublishModeCmd(), newHistoryRetentionCmd())
	rootCmd.AddCommand(settingsCmd)
}

// platformSettings are all the settings, by name, as texts.
func platformSettings(client *api.Client) (map[string]interface{}, error) {
	var s map[string]interface{}
	err := client.Get("/api/system/settings", &s)
	return s, err
}

// settingOr is a setting, or what stands for it when it was never written.
func settingOr(s map[string]interface{}, name, usual string) string {
	if v := s[name]; v != nil && v != "" {
		return fmt.Sprint(v)
	}
	return usual
}

// showSetting prints one setting in a sentence.
func showSetting(cmd *cobra.Command, client *api.Client, sentence func(map[string]interface{}) string) error {
	s, err := platformSettings(client)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), sentence(s))
	return err
}

func saveSettings(client *api.Client, body map[string]interface{}) error {
	return client.Put("/api/system/settings", body, nil)
}

func newWriteMaxAgeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "write-max-age [seconds]",
		Short: "Show or set how long a write command to a PLC stays valid",
		Long: `A setpoint or command older than this is refused by the driver instead of
executed, and the operator is told why. It is what stops commands given while
the link to an edge box was down from running hours later, when it returns.
Between 5 and 3600 seconds; 30 suits nearly everyone.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client := GetClient()
			if len(args) == 0 {
				return showSetting(cmd, client, func(s map[string]interface{}) string {
					return "Write commands stay valid for " + settingOr(s, "write_command_max_age_seconds", "30 (default)") + " seconds."
				})
			}
			n, err := strconv.Atoi(args[0])
			if err != nil || n < 5 || n > 3600 {
				return badUsage("seconds must be a number between 5 and 3600, not %q", args[0])
			}
			if err := saveSettings(client, map[string]interface{}{"write_command_max_age_seconds": n}); err != nil {
				return err
			}
			PrintSuccess("write commands now stay valid for %d seconds", n)
			return nil
		},
	}
}

// Values on the Unified Namespace are always retained, so a late subscriber
// (external app, monitor "Ultimi valori" tab) immediately reads the freshest
// known value. The setting is kept only so old scripts work.
func newRetainCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "retain [on|off]",
		Short: "Show or set retained publishing of the last known values",
		Long: `Values on the Unified Namespace (uns/{org}/{site}/{area}/{line}/{machine}/{measure})
are always published retained: one message per tag is kept by the broker and
handed to any late subscriber, and cleared when the tag is deleted or moves.
This setting no longer changes it; it is kept so existing scripts keep working.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client := GetClient()
			if len(args) == 0 {
				return showSetting(cmd, client, func(s map[string]interface{}) string {
					return "Retain last values: " + settingOr(s, "retain_last_values", "true (default)") + "."
				})
			}
			on := false
			switch args[0] {
			case "on", "true", "1":
				on = true
			case "off", "false", "0":
			default:
				return badUsage("on or off, not %q", args[0])
			}
			if err := saveSettings(client, map[string]interface{}{"retain_last_values": on}); err != nil {
				return err
			}
			if on {
				PrintSuccess("saved (the Unified Namespace is always retained)")
			} else {
				PrintSuccess("saved — note: the Unified Namespace is always retained, this no longer turns it off")
			}
			return nil
		},
	}
}

// publishModes are the names on the command line and the API's own.
var publishModes = map[string]string{"legacy": "legacy_only", "dual": "dual", "sparkplug": "sparkplug_only"}

func newPublishModeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "publish-mode [legacy|dual|sparkplug]",
		Short: "Show or set the driver publish format",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client := GetClient()
			if len(args) == 0 {
				return showSetting(cmd, client, func(s map[string]interface{}) string {
					mode := settingOr(s, "publish_mode", "dual (default)")
					for name, value := range publishModes {
						if value == mode {
							mode = name
						}
					}
					return "Publish mode: " + mode + "."
				})
			}
			value, ok := publishModes[args[0]]
			if !ok {
				return badUsage("legacy, dual or sparkplug, not %q", args[0])
			}
			if err := saveSettings(client, map[string]interface{}{"publish_mode": value}); err != nil {
				return err
			}
			PrintSuccess("publish mode now %s", args[0])
			return nil
		},
	}
}

func newHistoryRetentionCmd() *cobra.Command {
	var confirm bool
	c := &cobra.Command{
		Use:   "history-retention [days]",
		Short: "Show or set how many days of history are kept (global administrators)",
		Long: `How many days the readings of every organization are kept: 0 to 3650, 0 for
ever. The one-minute summaries are kept as long, those of an hour three times
as long, those of a day for ever.

Fewer days than now delete the older readings for good: the command says so
and changes nothing until it is repeated with --delete-older.`,
		Example: "  openedge settings history-retention\n  openedge settings history-retention 730",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client := GetClient()
			if len(args) == 0 {
				return showSetting(cmd, client, func(s map[string]interface{}) string {
					return "The history is kept " + keptFor(settingOr(s, "historian_retention_days", "365")) + "."
				})
			}
			days, err := strconv.Atoi(args[0])
			if err != nil || days < 0 {
				return badUsage("a number of days, 0 for ever, not %q", args[0])
			}
			err = saveSettings(client, map[string]interface{}{"historian_retention_days": days, "confirm_retention_reduction": confirm})
			if now, shorter := shorterRetention(err); shorter {
				return fmt.Errorf("the history is kept %s: keeping it %s deletes what is older, for good. "+
					"Nothing was changed; --delete-older does it", keptFor(now), keptFor(args[0]))
			}
			if err != nil {
				return err
			}
			PrintSuccess("The history is kept %s", keptFor(args[0]))
			return nil
		},
	}
	c.Flags().BoolVar(&confirm, "delete-older", false, "Accept that readings older than the new period are deleted")
	return c
}

func keptFor(days string) string {
	if days == "0" {
		return "for ever"
	}
	return days + " days"
}

// shorterRetention recognizes the refusal of a retention that would delete
// readings, and says how many days are kept.
func shorterRetention(err error) (days string, refused bool) {
	var se *api.StatusError
	if !errors.As(err, &se) || se.Code != http.StatusConflict || api.ErrorCode(err) != "retention_reduction_unconfirmed" {
		return "", false
	}
	var body struct {
		Current int `json:"current_days"`
	}
	if json.Unmarshal([]byte(se.Body), &body) != nil {
		return "", false
	}
	return strconv.Itoa(body.Current), true
}
