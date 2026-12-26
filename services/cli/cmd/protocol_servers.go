package cmd

import (
	"encoding/json"

	"github.com/spf13/cobra"
)

// together is one JSON object of several answers, each under its name.
func together(answers map[string]string) (string, error) {
	out := make(map[string]json.RawMessage, len(answers))
	for name, text := range answers {
		out[name] = json.RawMessage(text)
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// OpenEdge as a BACnet/IP device and an OPC UA server for other supervisors
// (docs/modules/PROTOCOL_SERVERS.md). The CLI and MCP read: status, settings,
// exposed points. Turning a server on, allowing writes, users and
// certificates are an administrator's, from the web UI.

var protocolServersCmd = &cobra.Command{
	Use:     "protocol-servers",
	Aliases: []string{"servers"},
	Short:   "OpenEdge as a BACnet/IP device and an OPC UA server: status, settings, exposed points (read-only)",
}

var psStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Whether the BACnet and OPC UA servers run, their clients and last requests",
	RunE: func(cmd *cobra.Command, args []string) error {
		return engPrint(GetClient().RawGet("/api/protocol-servers/status"))
	},
}

var psSettingsCmd = &cobra.Command{
	Use:   "settings",
	Short: "The servers' settings: on/off, writes, ports, BACnet device, OPC UA security",
	RunE: func(cmd *cobra.Command, args []string) error {
		return engPrint(GetClient().RawGet("/api/protocol-servers/settings"))
	},
}

var psPointsCmd = &cobra.Command{
	Use:   "points",
	Short: "The exposed points: BACnet object and name, OPC UA path, writable",
	RunE: func(cmd *cobra.Command, args []string) error {
		return engPrint(GetClient().RawGet("/api/protocol-servers/points"))
	},
}

func init() {
	protocolServersCmd.AddCommand(psStatusCmd, psSettingsCmd, psPointsCmd)
	rootCmd.AddCommand(protocolServersCmd)
}

func protocolServerTools() []mcpTool {
	return []mcpTool{
		{Name: "get_protocol_servers_status", Description: "OpenEdge as a BACnet/IP device and an OPC UA server for other " +
			"supervisors and BMS: whether each server is on and running, the settings (ports, BACnet device instance, OPC UA " +
			"security, writes allowed or not), the BACnet clients and COV subscriptions, the OPC UA sessions, counters and the " +
			"last requests. Read-only: turning servers or writes on is an administrator's, from the web UI.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "list_protocol_server_points", Description: "The tags the organization exposes to other supervisors: per tag its " +
			"BACnet object (type AI/AO/AV/BI/BO/BV/MSI/MSO/MSV, instance, object name), its OPC UA path " +
			"(site/area/line/machine/measure), units, COV increment and whether clients may write it.",
			InputSchema: jsonSchema(map[string]interface{}{})},
	}
}

func (s *mcpServer) protocolServerTool(name string, _ map[string]interface{}) (string, bool, error) {
	switch name {
	case "get_protocol_servers_status":
		status, err := s.toolGet("/api/protocol-servers/status")
		if err != nil {
			return "", true, err
		}
		settings, err := s.toolGet("/api/protocol-servers/settings")
		if err != nil {
			return "", true, err
		}
		out, err := together(map[string]string{"status": status, "settings": settings})
		return out, true, err
	case "list_protocol_server_points":
		out, err := s.toolGet("/api/protocol-servers/points")
		return out, true, err
	}
	return "", false, nil
}
