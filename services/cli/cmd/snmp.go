package cmd

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// SNMP gateways: walk the agent, see its objects, import tags, read the
// traps.

// waitDiscovery polls path until its "discovery" status is done or error.
func waitDiscovery(path, what string) {
	client := GetClient()
	for i := 0; i < 240; i++ {
		time.Sleep(2 * time.Second)
		var out struct {
			Discovery *struct {
				Status string  `json:"status"`
				Error  *string `json:"error"`
			} `json:"discovery"`
		}
		if err := client.Get(path, &out); err == nil && out.Discovery != nil &&
			(out.Discovery.Status == "done" || out.Discovery.Status == "error") {
			if out.Discovery.Status == "error" && out.Discovery.Error != nil {
				PrintError("%s failed: %s", what, *out.Discovery.Error)
			}
			PrintSuccess("%s %s", what, out.Discovery.Status)
			return
		}
	}
	PrintError("%s is still running", what)
}

// toolArgs copies the arguments a tool passes on as they are.
func toolArgs(args map[string]interface{}, keys ...string) map[string]interface{} {
	body := map[string]interface{}{}
	for _, k := range keys {
		if v, ok := args[k]; ok && v != nil {
			body[k] = v
		}
	}
	return body
}

var gatewaysSnmpCmd = &cobra.Command{
	Use:   "snmp",
	Short: "SNMP gateways: walk the agent, see its objects, import tags, read the traps",
}

var (
	snmpWalkPresets []string
	snmpWalkOIDs    []string
	snmpWalkWait    bool
	snmpObjPreset   string
	snmpImpPresets  []string
	snmpImpOIDs     []string
	snmpNoHist      bool
	snmpTrapsLimit  int
)

var gatewaysSnmpWalkCmd = &cobra.Command{
	Use:   "walk <gateway-id>",
	Short: "Ask the driver to walk the agent: --preset system|interfaces|ups|entity_sensor, --oid <subtree>",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body := map[string]interface{}{}
		if len(snmpWalkPresets) > 0 {
			body["presets"] = snmpWalkPresets
		}
		if len(snmpWalkOIDs) > 0 {
			body["roots"] = snmpWalkOIDs
		}
		if _, err := GetClient().RawPost("/api/gateways/"+args[0]+"/snmp/discover", body); err != nil {
			PrintError("%v", err)
		}
		if !snmpWalkWait {
			PrintSuccess("Walk requested: openedge gateways snmp objects %s", args[0])
			return
		}
		waitDiscovery("/api/gateways/"+args[0]+"/snmp/objects", "Walk")
	},
}

var gatewaysSnmpObjectsCmd = &cobra.Command{
	Use:   "objects <gateway-id>",
	Short: "Objects the walk found: OID, name, value, and the tag each makes (code with factor, type, unit)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		path := "/api/gateways/" + args[0] + "/snmp/objects"
		if snmpObjPreset != "" {
			path += "?preset=" + snmpObjPreset
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var gatewaysSnmpImportCmd = &cobra.Command{
	Use:   "import <gateway-id>",
	Short: "Make tags: --preset ups (its useful objects) or --oid 1.3.6.1.2.1.33.1.2.4.0[*factor][=name]",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := snmpImportBody(snmpImpPresets, snmpImpOIDs, !snmpNoHist)
		if err != nil {
			PrintError("%v", err)
		}
		raw, err := GetClient().RawPost("/api/gateways/"+args[0]+"/snmp/import", body)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

func snmpImportBody(presets, oids []string, historize bool) (map[string]interface{}, error) {
	if len(presets) == 0 && len(oids) == 0 {
		return nil, fmt.Errorf("give --preset or --oid")
	}
	body := map[string]interface{}{"historize": historize}
	if len(presets) > 0 {
		body["presets"] = presets
	}
	var points []map[string]interface{}
	for _, o := range oids {
		spec, name, _ := strings.Cut(o, "=")
		oid, factor, hasFactor := strings.Cut(spec, "*")
		p := map[string]interface{}{"oid": strings.TrimSpace(oid)}
		if hasFactor {
			f, err := strconv.ParseFloat(strings.TrimSpace(factor), 64)
			if err != nil || f == 0 {
				return nil, fmt.Errorf("oid %q: factor %q", o, factor)
			}
			p["factor"] = f
		}
		if name != "" {
			p["name"] = name
		}
		points = append(points, p)
	}
	if len(points) > 0 {
		body["points"] = points
	}
	return body, nil
}

var gatewaysSnmpTrapsCmd = &cobra.Command{
	Use:   "traps <gateway-id>",
	Short: "Traps and informs received, newest first, with the alarm each raised or cleared",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet(fmt.Sprintf("/api/gateways/%s/snmp/traps?limit=%d", args[0], snmpTrapsLimit))
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

// ---- MCP ---------------------------------------------------------------------

func snmpTools() []mcpTool {
	gw := func(what string) interface{} { return propInt("The " + what + " gateway ID") }
	return []mcpTool{
		{
			Name: "scan_snmp_agent",
			Description: "Ask an SNMP gateway's driver to walk its agent (GETBULK): presets system, interfaces (ifTable), " +
				"ups (UPS-MIB, RFC 1628), entity_sensor (ENTITY-SENSOR-MIB), all four by default, and/or roots (OIDs, " +
				"e.g. an enterprise subtree). It runs in the background; list_snmp_objects shows progress and results.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("SNMP"),
				"presets":    propAny("Presets to walk, e.g. [\"ups\"]"),
				"roots":      propAny("OIDs to walk, e.g. [\"1.3.6.1.4.1.318.1.1.1\"]"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_snmp_objects",
			Description: "The objects an SNMP gateway's last walk found, with the agent's sysDescr and sysName: OID, name " +
				"(upsOutputVoltage.1…), type, value, and the tag each makes: code (the OID with the MIB's factor, " +
				"e.g. 1.3.6.1.2.1.33.1.2.5.0*0.1), alias, data type, unit; suggested marks a preset's useful objects.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("SNMP"),
				"preset":     propStr("Only this preset's objects"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "import_snmp_points",
			Description: "Make tags of SNMP objects: presets [\"ups\"] imports each preset's useful objects found by a walk; " +
				"points [{oid, name?, data_type?, factor?, unit?}] single objects (found or not). Trap alarm tags " +
				"(trap:<rule>) are made by the driver itself.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("SNMP"),
				"presets":    propAny("Presets, e.g. [\"ups\", \"interfaces\"]"),
				"points":     propAny("Objects: [{oid, name?, data_type?, factor?, unit?}]"),
				"historize":  propBool("Record the values (default true)"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_snmp_traps",
			Description: "Traps and informs an SNMP gateway received (it listens when its connection_config has trap_port), " +
				"newest first: source, version, trap OID and name, varbinds, and the alarm key it raised or cleared.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("SNMP"),
				"limit":      propInt("How many (default 100, at most 1000)"),
			}, []string{"gateway_id"}),
		},
	}
}

func (s *mcpServer) snmpTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "scan_snmp_agent", "list_snmp_objects", "import_snmp_points", "list_snmp_traps":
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
	case "scan_snmp_agent":
		out, err = s.toolPost(base+"/snmp/discover", toolArgs(args, "presets", "roots"))
	case "list_snmp_objects":
		path := base + "/snmp/objects"
		if p := strArg(args, "preset"); p != "" {
			path += "?preset=" + p
		}
		out, err = s.toolGet(path)
	case "import_snmp_points":
		body := toolArgs(args, "presets", "points", "historize")
		if body["presets"] == nil && body["points"] == nil {
			return "", true, fmt.Errorf("give presets or points")
		}
		out, err = s.toolPost(base+"/snmp/import", body)
	case "list_snmp_traps":
		limit := intArg(args, "limit")
		if limit <= 0 {
			limit = 100
		}
		out, err = s.toolGet(fmt.Sprintf("%s/snmp/traps?limit=%d", base, limit))
	}
	return out, true, err
}

func init() {
	gatewaysSnmpWalkCmd.Flags().StringSliceVar(&snmpWalkPresets, "preset", nil, "system, interfaces, ups, entity_sensor (repeatable)")
	gatewaysSnmpWalkCmd.Flags().StringSliceVar(&snmpWalkOIDs, "oid", nil, "A subtree to walk (repeatable)")
	gatewaysSnmpWalkCmd.Flags().BoolVar(&snmpWalkWait, "wait", false, "Wait for the walk to finish")
	gatewaysSnmpObjectsCmd.Flags().StringVar(&snmpObjPreset, "preset", "", "Only this preset's objects")
	gatewaysSnmpImportCmd.Flags().StringSliceVar(&snmpImpPresets, "preset", nil, "A preset's useful objects (repeatable)")
	gatewaysSnmpImportCmd.Flags().StringSliceVar(&snmpImpOIDs, "oid", nil, "One object: OID[*factor][=name] (repeatable)")
	gatewaysSnmpImportCmd.Flags().BoolVar(&snmpNoHist, "no-historize", false, "Do not record the values")
	gatewaysSnmpTrapsCmd.Flags().IntVar(&snmpTrapsLimit, "limit", 50, "How many")
	gatewaysSnmpCmd.AddCommand(gatewaysSnmpWalkCmd, gatewaysSnmpObjectsCmd, gatewaysSnmpImportCmd, gatewaysSnmpTrapsCmd)
	gatewaysCmd.AddCommand(gatewaysSnmpCmd)
}
