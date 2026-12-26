package cmd

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// KNX gateways: group addresses from the ETS project export, and the bus
// monitor (addresses seen on the bus).

var gatewaysKnxCmd = &cobra.Command{
	Use:   "knx",
	Short: "KNX/IP gateways: import group addresses from ETS, see the bus monitor",
}

var (
	knxPreview     bool
	knxNoHistorize bool
	knxPoints      []string
)

var gatewaysKnxImportCmd = &cobra.Command{
	Use:   "import <gateway-id> [ets-export.csv|.xml]",
	Short: "Make tags of group addresses: from an ETS export file, or --point 1/2/3:9.001[>1/2/4][=name]",
	Args:  cobra.RangeArgs(1, 2),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := knxImportBody(args[1:], knxPoints, knxPreview, !knxNoHistorize)
		if err != nil {
			PrintError("%v", err)
		}
		raw, err := GetClient().RawPost("/api/gateways/"+args[0]+"/knx/import", body)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var gatewaysKnxSeenCmd = &cobra.Command{
	Use:   "seen <gateway-id>",
	Short: "Group addresses seen on the bus: last value, sender, telegrams, tag",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/gateways/" + args[0] + "/knx/seen")
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

// knxImportBody builds the import request: a file, or points written
// "1/2/3:9.001", "1/2/1:1.001>1/2/0" and optionally "=name".
func knxImportBody(files, points []string, preview, historize bool) (map[string]interface{}, error) {
	body := map[string]interface{}{"preview": preview, "historize": historize}
	if len(files) == 1 {
		b, err := os.ReadFile(files[0])
		if err != nil {
			return nil, err
		}
		body["ets_base64"] = base64.StdEncoding.EncodeToString(b)
		return body, nil
	}
	if len(points) == 0 {
		return nil, fmt.Errorf("give an ETS export file or --point")
	}
	var list []map[string]interface{}
	for _, p := range points {
		spec, name, _ := strings.Cut(p, "=")
		main, write, _ := strings.Cut(spec, ">")
		addr, dpt, ok := strings.Cut(main, ":")
		if !ok {
			return nil, fmt.Errorf("point %q: want address:dpt, e.g. 1/2/3:9.001", p)
		}
		list = append(list, map[string]interface{}{"address": addr, "dpt": dpt, "write_address": write, "name": name})
	}
	body["points"] = list
	return body, nil
}

// ---- MCP ---------------------------------------------------------------------

// knxTypes are the main datapoint types internal/knx reads.
const knxTypes = "1-3, 5-14, 16-22, 29, 232"

func knxTools() []mcpTool {
	return []mcpTool{
		{
			Name: "import_knx_group_addresses",
			Description: "Make tags of a KNX gateway's group addresses. Either an ETS export (ets, the text of the file " +
				"ETS writes with Group Addresses → Export, CSV or XML; names, groups and datapoint types come from it; a large file " +
				"goes better through `openedge gateways knx import GATEWAY FILE`) or " +
				"points [{address:'1/2/3', dpt:'9.001', name, write_address}] (write_address when commands go to " +
				"another address than the status). preview parses without creating. Main types supported: " + knxTypes + ".",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The KNX gateway ID"),
				"ets":        propStr("The text of the ETS export file (CSV or XML)"),
				"points":     propAny("Addresses to import: [{address, dpt, name?, write_address?}]"),
				"preview":    propBool("Only parse and show what would be created"),
				"historize":  propBool("Record the values (default true)"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_knx_bus",
			Description: "The KNX bus monitor of a gateway: every group address seen on the bus, newest first, with " +
				"the last raw value (hex; small = a 6-bit value, a switch), the service (write, response, read), " +
				"the sender's individual address, how many telegrams, and the tag reading it if any. Use it to find " +
				"addresses missing from the ETS export: 1 bit is usually 1.001, 1 byte 5.001, 2 bytes 9.0xx, 4 bytes 14.0xx.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The KNX gateway ID"),
			}, []string{"gateway_id"}),
		},
	}
}

func (s *mcpServer) knxTool(name string, args map[string]interface{}) (string, bool, error) {
	gw := intArg(args, "gateway_id")
	switch name {
	case "import_knx_group_addresses":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		preview, _ := args["preview"].(bool)
		historize := true
		if h, ok := args["historize"].(bool); ok {
			historize = h
		}
		body := map[string]interface{}{"preview": preview, "historize": historize}
		switch {
		case strArg(args, "ets") != "":
			body["ets_base64"] = base64.StdEncoding.EncodeToString([]byte(strArg(args, "ets")))
		case args["points"] != nil:
			raw, _ := json.Marshal(args["points"])
			var points []map[string]interface{}
			if err := json.Unmarshal(raw, &points); err != nil || len(points) == 0 {
				return "", true, fmt.Errorf("points must be a list of {address, dpt}")
			}
			body["points"] = points
		default:
			return "", true, fmt.Errorf("give ets (the text of the ETS export) or points")
		}
		out, err := s.toolPost(fmt.Sprintf("/api/gateways/%d/knx/import", gw), body)
		return out, true, err
	case "list_knx_bus":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		out, err := s.toolGet(fmt.Sprintf("/api/gateways/%d/knx/seen", gw))
		return out, true, err
	}
	return "", false, nil
}

func init() {
	gatewaysKnxImportCmd.Flags().BoolVar(&knxPreview, "preview", false, "Only show what would be created")
	gatewaysKnxImportCmd.Flags().BoolVar(&knxNoHistorize, "no-historize", false, "Do not record the values")
	gatewaysKnxImportCmd.Flags().StringSliceVar(&knxPoints, "point", nil, "An address to import: 1/2/3:9.001[>1/2/4][=name] (repeatable)")
	gatewaysKnxCmd.AddCommand(gatewaysKnxImportCmd, gatewaysKnxSeenCmd)
	gatewaysCmd.AddCommand(gatewaysKnxCmd)
}
