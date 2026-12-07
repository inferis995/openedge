package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// EtherNet/IP gateways: upload the controller's tag list, import tags.

var gatewaysEnipCmd = &cobra.Command{
	Use:   "enip",
	Short: "EtherNet/IP gateways: upload the controller's tag list, import tags",
}

var (
	enipUploadWait bool
	enipTagsQuery  string
	enipImpTags    []string
	enipImpPoints  []string
	enipNoHist     bool
)

var gatewaysEnipUploadCmd = &cobra.Command{
	Use:   "upload <gateway-id>",
	Short: "Ask the driver for the controller's tag list (and its identity)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		if _, err := GetClient().RawPost("/api/gateways/"+args[0]+"/enip/discover", map[string]interface{}{}); err != nil {
			PrintError("%v", err)
		}
		if !enipUploadWait {
			PrintSuccess("Upload requested: openedge gateways enip tags %s", args[0])
			return
		}
		waitDiscovery("/api/gateways/"+args[0]+"/enip/tags", "Upload")
	},
}

var gatewaysEnipTagsCmd = &cobra.Command{
	Use:   "tags <gateway-id>",
	Short: "The controller's tags as uploaded: name, type, dimensions, members and the paths each reads",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		path := "/api/gateways/" + args[0] + "/enip/tags"
		if enipTagsQuery != "" {
			path += "?q=" + enipTagsQuery
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var gatewaysEnipImportCmd = &cobra.Command{
	Use:   "import <gateway-id>",
	Short: "Make tags: --tag Motor (a structure: each member) or --point Program:Main.Counter[:TYPE][=name]",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := enipImportBody(enipImpTags, enipImpPoints, !enipNoHist)
		if err != nil {
			PrintError("%v", err)
		}
		raw, err := GetClient().RawPost("/api/gateways/"+args[0]+"/enip/import", body)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

func enipImportBody(tags, points []string, historize bool) (map[string]interface{}, error) {
	if len(tags) == 0 && len(points) == 0 {
		return nil, fmt.Errorf("give --tag or --point")
	}
	body := map[string]interface{}{"historize": historize}
	if len(tags) > 0 {
		body["tags"] = tags
	}
	var list []map[string]interface{}
	for _, p := range points {
		code, name, _ := strings.Cut(p, "=")
		if strings.TrimSpace(code) == "" {
			return nil, fmt.Errorf("point %q: a tag path or @class/instance/attribute", p)
		}
		list = append(list, map[string]interface{}{"code": strings.TrimSpace(code), "name": name})
	}
	if len(list) > 0 {
		body["points"] = list
	}
	return body, nil
}

// ---- MCP ---------------------------------------------------------------------

func enipTools() []mcpTool {
	gw := func(what string) interface{} { return propInt("The " + what + " gateway ID") }
	return []mcpTool{
		{
			Name: "upload_enip_tags",
			Description: "Ask an EtherNet/IP gateway's driver to read the device's identity and, from a Logix controller, " +
				"its tag list (controller and program scope, with structure members). Runs in the background; " +
				"list_enip_tags shows the result.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("EtherNet/IP"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_enip_tags",
			Description: "The tags an EtherNet/IP gateway uploaded and the device's identity (product, vendor, revision): " +
				"name, type, dimensions, structure members, and leaves: the paths that read one value (Motor.Speed, " +
				"Levels[0]) with their CIP type and the OpenEdge data type; imported marks those already tags.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("EtherNet/IP"),
				"q":          propStr("Only tags whose name or type contains this"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "import_enip_tags",
			Description: "Make tags on an EtherNet/IP gateway: tags [name] imports controller tags (a structure: each " +
				"atomic member), points [{code, name?, data_type?}] any path (Program:Main.Recipe.Steps[3].Temp, " +
				"Status.5 for a bit, Name:STRING) or generic CIP attribute (@class/instance/attribute[:TYPE]).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("EtherNet/IP"),
				"tags":       propAny("Controller tag names, e.g. [\"Motor\", \"Program:Main.Counter\"]"),
				"points":     propAny("Codes: [{code, name?, data_type?}]"),
				"historize":  propBool("Record the values (default true)"),
			}, []string{"gateway_id"}),
		},
	}
}

func (s *mcpServer) enipTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "upload_enip_tags", "list_enip_tags", "import_enip_tags":
	default:
		return "", false, nil
	}
	gw := intArg(args, "gateway_id")
	if gw <= 0 {
		return "", true, fmt.Errorf("gateway_id is required")
	}
	base := fmt.Sprintf("/api/gateways/%d", gw)
	var out string
	var err error
	switch name {
	case "upload_enip_tags":
		out, err = s.toolPost(base+"/enip/discover", map[string]interface{}{})
	case "list_enip_tags":
		path := base + "/enip/tags"
		if q := strArg(args, "q"); q != "" {
			path += "?q=" + q
		}
		out, err = s.toolGet(path)
	case "import_enip_tags":
		body := toolArgs(args, "tags", "points", "historize")
		if body["tags"] == nil && body["points"] == nil {
			return "", true, fmt.Errorf("give tags or points")
		}
		out, err = s.toolPost(base+"/enip/import", body)
	}
	return out, true, err
}

func init() {
	gatewaysEnipUploadCmd.Flags().BoolVar(&enipUploadWait, "wait", false, "Wait for the upload to finish")
	gatewaysEnipTagsCmd.Flags().StringVar(&enipTagsQuery, "q", "", "Only tags whose name or type contains this")
	gatewaysEnipImportCmd.Flags().StringSliceVar(&enipImpTags, "tag", nil, "A controller tag (repeatable)")
	gatewaysEnipImportCmd.Flags().StringSliceVar(&enipImpPoints, "point", nil, "A path or @class/instance/attribute[:TYPE][=name] (repeatable)")
	gatewaysEnipImportCmd.Flags().BoolVar(&enipNoHist, "no-historize", false, "Do not record the values")
	gatewaysEnipCmd.AddCommand(gatewaysEnipUploadCmd, gatewaysEnipTagsCmd, gatewaysEnipImportCmd)
	gatewaysCmd.AddCommand(gatewaysEnipCmd)
}
