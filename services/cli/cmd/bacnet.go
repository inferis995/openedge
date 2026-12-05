package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
)

// A BACnet/IP gateway's network: scan it, browse the devices and their
// points, make tags of them. The scan runs in the gateway's driver.

var (
	bacnetScanTargets []string
	bacnetScanLow     int
	bacnetScanHigh    int
	bacnetScanWait    bool
	bacnetFilter      string
	bacnetImportDevs  []int
	bacnetImportCodes []string
	bacnetNoHistorize bool
)

var gatewaysBacnetCmd = &cobra.Command{
	Use:   "bacnet",
	Short: "BACnet/IP gateways: scan the network, browse devices and points, import tags",
}

var gatewaysBacnetScanCmd = &cobra.Command{
	Use:   "scan <gateway-id>",
	Short: "Ask the gateway's driver to scan its BACnet network (Who-Is, then each device's points)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		body := map[string]interface{}{}
		if len(bacnetScanTargets) > 0 {
			body["targets"] = bacnetScanTargets
		}
		if bacnetScanLow >= 0 && bacnetScanHigh >= 0 {
			body["low"], body["high"] = bacnetScanLow, bacnetScanHigh
		}
		if _, err := client.RawPost("/api/gateways/"+args[0]+"/bacnet/discover", body); err != nil {
			PrintError("%v", err)
		}
		if !bacnetScanWait {
			PrintSuccess("Scan requested: `openedge gateways bacnet devices %s` shows the result", args[0])
			return
		}
		deadline := time.Now().Add(10 * time.Minute)
		for time.Now().Before(deadline) {
			time.Sleep(2 * time.Second)
			raw, err := client.RawGet("/api/gateways/" + args[0] + "/bacnet/devices")
			if err != nil {
				PrintError("%v", err)
			}
			var r struct {
				Discovery *struct {
					Status           string
					Devices, Objects int
					Error            string
				} `json:"discovery"`
			}
			_ = json.Unmarshal(raw, &r)
			if r.Discovery == nil {
				continue
			}
			switch r.Discovery.Status {
			case "done":
				PrintSuccess("%d devices, %d points found", r.Discovery.Devices, r.Discovery.Objects)
				return
			case "error":
				PrintError("scan failed: %s", r.Discovery.Error)
			}
		}
		PrintError("the scan did not finish in 10 minutes; is the gateway enabled?")
	},
}

var gatewaysBacnetDevicesCmd = &cobra.Command{
	Use:   "devices <gateway-id> [device-instance]",
	Short: "List the devices found, or one device's points",
	Args:  cobra.RangeArgs(1, 2),
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		if len(args) == 2 {
			path := "/api/gateways/" + args[0] + "/bacnet/devices/" + args[1] + "/objects"
			if bacnetFilter != "" {
				path += "?q=" + url.QueryEscape(bacnetFilter)
			}
			raw, err := client.RawGet(path)
			if err != nil {
				PrintError("%v", err)
			}
			if flagJSON {
				fmt.Println(prettyJSON(raw))
				return
			}
			var objs []struct {
				Code, Name, Description, DataType string
				UnitSymbol                        string `json:"unit_symbol"`
				Imported                          bool
			}
			_ = json.Unmarshal(raw, &objs)
			for _, o := range objs {
				mark := " "
				if o.Imported {
					mark = "*"
				}
				fmt.Printf("%s %-22s %-6s %-6s %-30s %s\n", mark, o.Code, o.DataType, o.UnitSymbol, o.Name, o.Description)
			}
			fmt.Printf("%d points (* already a tag)\n", len(objs))
			return
		}
		raw, err := client.RawGet("/api/gateways/" + args[0] + "/bacnet/devices")
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var r struct {
			Discovery *struct {
				Status           string
				Devices, Objects int
				Error            string
			}
			Devices []struct {
				Instance      int64 `json:"device_instance"`
				Address, Name string
				VendorName    string `json:"vendor_name"`
				ModelName     string `json:"model_name"`
				ObjectCount   int    `json:"object_count"`
				Imported      int
				Error         string
			}
		}
		_ = json.Unmarshal(raw, &r)
		if r.Discovery != nil {
			fmt.Printf("Last scan: %s", r.Discovery.Status)
			if r.Discovery.Error != "" {
				fmt.Printf(" (%s)", r.Discovery.Error)
			}
			fmt.Println()
		}
		for _, d := range r.Devices {
			fmt.Printf("%-8d %-24s %-28s %5d points %5d tags  %s %s\n", d.Instance, d.Address, d.Name,
				d.ObjectCount, d.Imported, d.VendorName, d.Error)
		}
	},
}

var bacnetAlarmsAll bool

var gatewaysBacnetAlarmsCmd = &cobra.Command{
	Use:   "alarms <gateway-id>",
	Short: "The devices' own alarms: open ones (--all: the last 7 days), and their acknowledgement in the device",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		path := "/api/gateways/" + args[0] + "/bacnet/alarms"
		if bacnetAlarmsAll {
			path += "?all=1"
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var alarms []struct {
			ID            int     `json:"alarm_event_id"`
			Code          string  `json:"code"`
			State         string  `json:"event_state"`
			Status        string  `json:"status"`
			Message       string  `json:"message"`
			AckRequired   bool    `json:"ack_required"`
			AckedInDevice bool    `json:"acked_in_device"`
			AckError      *string `json:"device_ack_error"`
		}
		_ = json.Unmarshal(raw, &alarms)
		for _, a := range alarms {
			ack := "to acknowledge"
			switch {
			case !a.AckRequired:
				ack = "no ack required"
			case a.AckedInDevice:
				ack = "acknowledged in the device"
			case a.AckError != nil:
				ack = "device refused the ack: " + *a.AckError
			}
			fmt.Printf("%-6d %-12s %-13s %-18s %s  [%s]\n", a.ID, a.Status, a.State, a.Code, a.Message, ack)
		}
		fmt.Printf("%d alarms (acknowledge with: openedge alarms ack <id>)\n", len(alarms))
	},
}

var tagsReleaseCmd = &cobra.Command{
	Use:   "release <tag-id>",
	Short: "Give back the command OpenEdge holds on a BACnet point (its priority slot is emptied)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		if _, err := GetClient().RawPost("/api/tags/"+args[0]+"/release", map[string]interface{}{}); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("Release sent for tag %s", args[0])
	},
}

var gatewaysBacnetImportCmd = &cobra.Command{
	Use:   "import <gateway-id>",
	Short: "Create tags from BACnet points: whole devices (--device) or single points (--point 1001/AI:3)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := bacnetImportBody(bacnetImportDevs, bacnetImportCodes, !bacnetNoHistorize)
		if err != nil {
			PrintError("%v", err)
		}
		raw, err := GetClient().RawPost("/api/gateways/"+args[0]+"/bacnet/import", body)
		if err != nil {
			PrintError("%v", err)
		}
		var r struct{ Message string }
		_ = json.Unmarshal(raw, &r)
		PrintSuccess("%s", r.Message)
	},
}

// bacnetImportBody builds the import request from device instances and point
// codes ("1001/AI:3").
func bacnetImportBody(devices []int, codes []string, historize bool) (map[string]interface{}, error) {
	if len(devices) == 0 && len(codes) == 0 {
		return nil, fmt.Errorf("give devices or points to import")
	}
	var points []map[string]interface{}
	for _, c := range codes {
		ref, err := bacnet.ParsePointRef(c)
		if err != nil {
			return nil, err
		}
		if ref.Device == bacnet.NoDevice {
			return nil, fmt.Errorf("point %q: name its device, e.g. 1001/%s", c, c)
		}
		points = append(points, map[string]interface{}{
			"device": ref.Device, "type": bacnet.ObjectTypeAbbrev(ref.Object.Type), "instance": ref.Object.Instance,
		})
	}
	body := map[string]interface{}{"historize": historize}
	if len(devices) > 0 {
		body["devices"] = devices
	}
	if len(points) > 0 {
		body["points"] = points
	}
	return body, nil
}

// ---- MCP ---------------------------------------------------------------------

func bacnetTools() []mcpTool {
	return []mcpTool{
		{
			Name: "scan_bacnet_network",
			Description: "Ask a BACnet/IP gateway's driver to scan its building network: Who-Is to every device, then each " +
				"device's points (name, description, unit). It runs in the background; list_bacnet_devices shows the progress " +
				"and the result. Optionally limit it to an instance range or add addresses in other subnets.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The BACnet gateway ID"),
				"low":        propInt("Lowest device instance to ask (with high)"),
				"high":       propInt("Highest device instance to ask (with low)"),
				"targets":    propAny("Addresses asked directly besides the broadcast, e.g. [\"10.20.1.15\"]"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_bacnet_devices",
			Description: "The BACnet devices a gateway found and how the last scan went. With device, that device's points " +
				"instead: tag code (device/type:instance), name, description, unit, data type, and whether it is already a tag. " +
				"q filters the points by text (e.g. a Desigo name fragment like 'TSu' or 'AHU01').",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The BACnet gateway ID"),
				"device":     propInt("A device instance: list its points"),
				"q":          propStr("Filter the points by name, description or code"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_bacnet_alarms",
			Description: "The alarms a BACnet gateway's devices raised themselves (high/low limit, fault, off-normal), kept as " +
				"OpenEdge alarms: open ones, or with all the last 7 days. Each says whether the device needs and has the " +
				"acknowledgement; acknowledge_alarm on its alarm_event_id also acknowledges it in the device.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The BACnet gateway ID"),
				"all":        propBool("Include the cleared alarms of the last 7 days"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "release_bacnet_command",
			Description: "Give back the command OpenEdge holds on a BACnet point: its slot in the point's priority array is " +
				"emptied and the point returns to a lower priority or its relinquish default. Same permission as write_tag_value.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"tag_id": propInt("The BACnet tag"),
			}, []string{"tag_id"}),
		},
		{
			Name: "import_bacnet_points",
			Description: "Create tags from BACnet points found by a scan: every point of the listed devices, and/or single " +
				"points by code (\"1001/AI:3\"). Each tag is named after the object, typed by its kind (analog REAL, binary BOOL, " +
				"multi-state DINT) with its unit. Points that are already tags are skipped. BACnet tags are read only.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The BACnet gateway ID"),
				"devices":    propAny("Device instances whose points to import, e.g. [1001, 1002]"),
				"points":     propAny("Point codes, e.g. [\"1001/AI:1\", \"1001/BI:1\"]"),
				"historize":  propBool("Record values to the historian (default true)"),
			}, []string{"gateway_id"}),
		},
	}
}

func (s *mcpServer) bacnetTool(name string, args map[string]interface{}) (string, bool, error) {
	gw := intArg(args, "gateway_id")
	switch name {
	case "scan_bacnet_network":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		body := map[string]interface{}{}
		if _, ok := args["low"]; ok {
			body["low"], body["high"] = intArg(args, "low"), intArg(args, "high")
		}
		if t := stringList(args["targets"]); len(t) > 0 {
			body["targets"] = t
		}
		out, err := s.toolPost(fmt.Sprintf("/api/gateways/%d/bacnet/discover", gw), body)
		return out, true, err
	case "list_bacnet_devices":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		if dev := intArg(args, "device"); dev > 0 {
			path := fmt.Sprintf("/api/gateways/%d/bacnet/devices/%d/objects", gw, dev)
			if q := strArg(args, "q"); q != "" {
				path += "?q=" + url.QueryEscape(q)
			}
			out, err := s.toolGet(path)
			return out, true, err
		}
		out, err := s.toolGet(fmt.Sprintf("/api/gateways/%d/bacnet/devices", gw))
		return out, true, err
	case "list_bacnet_alarms":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		path := fmt.Sprintf("/api/gateways/%d/bacnet/alarms", gw)
		if all, _ := args["all"].(bool); all {
			path += "?all=1"
		}
		out, err := s.toolGet(path)
		return out, true, err
	case "release_bacnet_command":
		tagID := intArg(args, "tag_id")
		if tagID <= 0 {
			return "", true, fmt.Errorf("tag_id is required")
		}
		out, err := s.toolPost(fmt.Sprintf("/api/tags/%d/release", tagID), map[string]interface{}{})
		return out, true, err
	case "import_bacnet_points":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		var devs []int
		for _, d := range stringList(args["devices"]) {
			n, err := strconv.Atoi(d)
			if err != nil {
				return "", true, fmt.Errorf("device %q is not an instance number", d)
			}
			devs = append(devs, n)
		}
		historize := true
		if v, ok := args["historize"].(bool); ok {
			historize = v
		}
		body, err := bacnetImportBody(devs, stringList(args["points"]), historize)
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/gateways/%d/bacnet/import", gw), body)
		return out, true, err
	}
	return "", false, nil
}

// stringList reads a list argument: a JSON array of strings or numbers, or
// one comma-separated string.
func stringList(v interface{}) []string {
	var out []string
	switch x := v.(type) {
	case []interface{}:
		for _, e := range x {
			switch n := e.(type) {
			case float64:
				out = append(out, strconv.FormatInt(int64(n), 10))
			default:
				if s := strings.TrimSpace(fmt.Sprint(e)); s != "" {
					out = append(out, s)
				}
			}
		}
	case string:
		for _, p := range strings.Split(x, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	case float64:
		out = append(out, strconv.FormatInt(int64(x), 10))
	}
	return out
}

func init() {
	gatewaysBacnetScanCmd.Flags().StringSliceVar(&bacnetScanTargets, "target", nil, "Address to ask directly besides the broadcast (repeatable)")
	gatewaysBacnetScanCmd.Flags().IntVar(&bacnetScanLow, "low", -1, "Lowest device instance")
	gatewaysBacnetScanCmd.Flags().IntVar(&bacnetScanHigh, "high", -1, "Highest device instance")
	gatewaysBacnetScanCmd.Flags().BoolVar(&bacnetScanWait, "wait", false, "Wait for the scan to finish")
	gatewaysBacnetDevicesCmd.Flags().StringVar(&bacnetFilter, "filter", "", "Filter a device's points by text")
	gatewaysBacnetImportCmd.Flags().IntSliceVar(&bacnetImportDevs, "device", nil, "Import every point of this device (repeatable)")
	gatewaysBacnetImportCmd.Flags().StringSliceVar(&bacnetImportCodes, "point", nil, "Import this point, e.g. 1001/AI:3 (repeatable)")
	gatewaysBacnetImportCmd.Flags().BoolVar(&bacnetNoHistorize, "no-historize", false, "Do not record the values")
	gatewaysBacnetAlarmsCmd.Flags().BoolVar(&bacnetAlarmsAll, "all", false, "Include the cleared alarms of the last 7 days")
	gatewaysBacnetCmd.AddCommand(gatewaysBacnetScanCmd, gatewaysBacnetDevicesCmd, gatewaysBacnetImportCmd, gatewaysBacnetAlarmsCmd)
	tagsCmd.AddCommand(tagsReleaseCmd)
	gatewaysCmd.AddCommand(gatewaysBacnetCmd)
}
