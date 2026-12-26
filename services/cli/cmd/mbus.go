package cmd

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// M-Bus gateways: scan the bus for meters, see their records, import tags.

var gatewaysMbusCmd = &cobra.Command{
	Use:   "mbus",
	Short: "M-Bus gateways: scan the meters, see their records, import tags",
}

var (
	mbusScanMode string
	mbusScanLow  int
	mbusScanHigh int
	mbusScanWait bool
	mbusMeters   []string
	mbusPoints   []string
	mbusNoHist   bool
)

var gatewaysMbusScanCmd = &cobra.Command{
	Use:   "scan <gateway-id>",
	Short: "Ask the driver to scan its bus: primary addresses, then the secondary address search",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		body := map[string]interface{}{"mode": mbusScanMode}
		if mbusScanLow >= 0 {
			body["low"] = mbusScanLow
		}
		if mbusScanHigh >= 0 {
			body["high"] = mbusScanHigh
		}
		if _, err := client.RawPost("/api/gateways/"+args[0]+"/mbus/discover", body); err != nil {
			PrintError("%v", err)
		}
		if !mbusScanWait {
			PrintSuccess("Scan requested: openedge gateways mbus meters %s", args[0])
			return
		}
		for i := 0; i < 360; i++ {
			time.Sleep(5 * time.Second)
			var out struct {
				Discovery *struct {
					Status string `json:"status"`
					Meters int    `json:"meters"`
				} `json:"discovery"`
			}
			if err := client.Get("/api/gateways/"+args[0]+"/mbus/meters", &out); err == nil && out.Discovery != nil &&
				(out.Discovery.Status == "done" || out.Discovery.Status == "error") {
				PrintSuccess("Scan %s: %d meters", out.Discovery.Status, out.Discovery.Meters)
				return
			}
		}
		PrintError("the scan is still running")
	},
}

var gatewaysMbusMetersCmd = &cobra.Command{
	Use:   "meters <gateway-id>",
	Short: "Meters found, their records (value, unit, key: the tag address is meter/key) and the scan status",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/gateways/" + args[0] + "/mbus/meters")
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var gatewaysMbusImportCmd = &cobra.Command{
	Use:   "import <gateway-id>",
	Short: "Make tags: --meter 5 (its current values) or --point 5/0[=name] (one record)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := mbusImportBody(mbusMeters, mbusPoints, !mbusNoHist)
		if err != nil {
			PrintError("%v", err)
		}
		raw, err := GetClient().RawPost("/api/gateways/"+args[0]+"/mbus/import", body)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

func mbusImportBody(meters, points []string, historize bool) (map[string]interface{}, error) {
	if len(meters) == 0 && len(points) == 0 {
		return nil, fmt.Errorf("give --meter or --point")
	}
	body := map[string]interface{}{"historize": historize}
	if len(meters) > 0 {
		body["meters"] = meters
	}
	var list []map[string]interface{}
	for _, p := range points {
		spec, name, _ := strings.Cut(p, "=")
		addr, rec, ok := strings.Cut(spec, "/")
		n, err := strconv.Atoi(rec)
		if !ok || err != nil || addr == "" {
			return nil, fmt.Errorf("point %q: want meter/record, e.g. 5/0", p)
		}
		list = append(list, map[string]interface{}{"address": addr, "record": n, "name": name})
	}
	if len(list) > 0 {
		body["points"] = list
	}
	return body, nil
}

// ---- MCP ---------------------------------------------------------------------

func mbusTools() []mcpTool {
	return []mcpTool{
		{
			Name: "scan_mbus_network",
			Description: "Ask an M-Bus gateway's driver to scan its bus for meters: primary addresses (low-high, 0-250) " +
				"and/or the secondary address search (meters left at the factory address 0). It runs in the background " +
				"and can take minutes; list_mbus_meters shows the progress and the meters.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The M-Bus gateway ID"),
				"mode":       propStr("primary, secondary or both (default)"),
				"low":        propInt("Lowest primary address (default 0)"),
				"high":       propInt("Highest primary address (default 250)"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_mbus_meters",
			Description: "The meters an M-Bus gateway found (address = the tag code's meter part: primary or eight-digit " +
				"secondary), manufacturer, medium, and each record as the meter last answered: index, quantity " +
				"(energy, volume, power, flow_temperature…), value, unit (kWh, m³, W, °C…), function, storage, tariff; " +
				"imported lists the records already tags. Tag code = address/key, the key being the record's header (0413).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The M-Bus gateway ID"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "import_mbus_points",
			Description: "Make tags of M-Bus records: meters [address] takes each meter's current values (instantaneous, " +
				"storage 0), points [{address, record, name?}] single records (a monthly storage value, a tariff). " +
				"Names default to medium, secondary address and quantity.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The M-Bus gateway ID"),
				"meters":     propAny("Meter addresses as list_mbus_meters gives them, e.g. [\"5\", \"33000001\"]"),
				"points":     propAny("Records: [{address, record, name?}]"),
				"historize":  propBool("Record the values (default true)"),
			}, []string{"gateway_id"}),
		},
	}
}

func (s *mcpServer) mbusTool(name string, args map[string]interface{}) (string, bool, error) {
	gw := intArg(args, "gateway_id")
	switch name {
	case "scan_mbus_network":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		body := map[string]interface{}{}
		if m := strArg(args, "mode"); m != "" {
			body["mode"] = m
		}
		for _, k := range []string{"low", "high"} {
			if _, ok := args[k]; ok {
				body[k] = intArg(args, k)
			}
		}
		out, err := s.toolPost(fmt.Sprintf("/api/gateways/%d/mbus/discover", gw), body)
		return out, true, err
	case "list_mbus_meters":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		out, err := s.toolGet(fmt.Sprintf("/api/gateways/%d/mbus/meters", gw))
		return out, true, err
	case "import_mbus_points":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		body := map[string]interface{}{}
		if m := stringList(args["meters"]); len(m) > 0 {
			body["meters"] = m
		}
		if p, ok := args["points"]; ok && p != nil {
			body["points"] = p
		}
		if len(body) == 0 {
			return "", true, fmt.Errorf("give meters or points")
		}
		if h, ok := args["historize"].(bool); ok {
			body["historize"] = h
		}
		out, err := s.toolPost(fmt.Sprintf("/api/gateways/%d/mbus/import", gw), body)
		return out, true, err
	}
	return "", false, nil
}

func init() {
	gatewaysMbusScanCmd.Flags().StringVar(&mbusScanMode, "mode", "both", "primary, secondary or both")
	gatewaysMbusScanCmd.Flags().IntVar(&mbusScanLow, "low", -1, "Lowest primary address")
	gatewaysMbusScanCmd.Flags().IntVar(&mbusScanHigh, "high", -1, "Highest primary address")
	gatewaysMbusScanCmd.Flags().BoolVar(&mbusScanWait, "wait", false, "Wait for the scan to finish")
	gatewaysMbusImportCmd.Flags().StringSliceVar(&mbusMeters, "meter", nil, "A meter's current values (repeatable)")
	gatewaysMbusImportCmd.Flags().StringSliceVar(&mbusPoints, "point", nil, "One record: meter/record[=name] (repeatable)")
	gatewaysMbusImportCmd.Flags().BoolVar(&mbusNoHist, "no-historize", false, "Do not record the values")
	gatewaysMbusCmd.AddCommand(gatewaysMbusScanCmd, gatewaysMbusMetersCmd, gatewaysMbusImportCmd)
	gatewaysCmd.AddCommand(gatewaysMbusCmd)
}
