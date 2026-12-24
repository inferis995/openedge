package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// The state of the server as the global administrator's pages show it
// (Diagnostics, Settings → System): what the server finds wrong with itself, its
// backups, the upgrades of its database, what the notification channels
// delivered. Restoring a backup is left to a person, on the page or with
// scripts/restore.sh.
var serverState = []struct{ what, path, short string }{
	{"problems", "/api/system/problems", "What the server finds wrong with itself: database, broker, Redis, historian, lost values, disks, backups, clock"},
	{"backups", "/api/system/backup/status", "Backups: schedule, last results, next run, the databases that restores replaced"},
	{"schema", "/api/system/schema", "The upgrades of the database: the last ones, what failed, what goes on in the background"},
	{"notifications", "/api/system/notifications/status", "What each notification channel delivered: queued, sent, failed, the last error"},
}

const (
	backupFilesPath = "/api/system/backup/catalog"
	backupNowPath   = "/api/system/backup/run?async=1"
)

func init() {
	show := func(path string) func(*cobra.Command, []string) {
		return func(*cobra.Command, []string) {
			raw, err := GetClient().RawGet(path)
			if err != nil {
				PrintError("%v", err)
			}
			fmt.Println(prettyJSON(raw))
		}
	}
	for _, s := range serverState {
		c := &cobra.Command{Use: s.what, Short: s.short + " (global admin)", Args: cobra.NoArgs, Run: show(s.path)}
		if s.what == "backups" {
			files := c.Flags().Bool("files", false, "The backup files instead")
			state := c.Run
			c.Run = func(cmd *cobra.Command, args []string) {
				if *files {
					state = show(backupFilesPath)
				}
				state(cmd, args)
			}
		}
		systemCmd.AddCommand(c)
	}
	systemCmd.AddCommand(&cobra.Command{Use: "backup-now", Short: "Start a backup, without waiting for it (global admin)", Args: cobra.NoArgs,
		Run: func(*cobra.Command, []string) {
			raw, err := GetClient().RawPost(backupNowPath, nil)
			if err != nil {
				PrintError("%v", err)
			}
			fmt.Println(prettyJSON(raw))
		}})
}

func serverStateTools() []mcpTool {
	whats := make([]string, 0, len(serverState)+1)
	for _, s := range serverState {
		whats = append(whats, s.what+" ("+strings.ToLower(s.short[:1])+s.short[1:]+")")
	}
	return []mcpTool{
		{Name: "get_server_state", Description: "The state of the server, for a global administrator. what: " + strings.Join(whats, "; ") +
			"; backup_files (the files, their size and whether they were checked). Without what: problems.",
			InputSchema: jsonSchema(map[string]interface{}{"what": propStr("problems, backups, backup_files, schema, notifications")})},
		{Name: "run_backup", Description: "Start a backup of the database now, for a global administrator. It answers at once: follow it with " +
			"get_server_state what=backups (job). Restoring and deleting backups are left to a person.",
			InputSchema: jsonSchema(map[string]interface{}{})},
	}
}

func (s *mcpServer) serverStateTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "get_server_state":
		what := strArg(args, "what")
		if what == "" {
			what = "problems"
		}
		path := ""
		if what == "backup_files" {
			path = backupFilesPath
		}
		for _, st := range serverState {
			if st.what == what {
				path = st.path
			}
		}
		if path == "" {
			return "", true, fmt.Errorf("what is one of problems, backups, backup_files, schema, notifications: not %q", what)
		}
		out, err := s.toolGet(path)
		return out, true, err
	case "run_backup":
		out, err := s.toolPost(backupNowPath, nil)
		return out, true, err
	}
	return "", false, nil
}
