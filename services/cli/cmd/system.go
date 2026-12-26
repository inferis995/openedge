package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var systemCmd = &cobra.Command{
	Use:   "system",
	Short: "The server itself: problems, backups, schema, notifications, active/standby state",
}

var systemHACmd = &cobra.Command{
	Use:   "ha",
	Short: "Active/standby: this server's role, the replication and its lag (global admin)",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/system/ha")
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

func init() {
	systemCmd.AddCommand(systemHACmd)
	rootCmd.AddCommand(systemCmd)
}
