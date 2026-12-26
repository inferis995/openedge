package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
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

var (
	bacnetSchedRefresh bool
	bacnetSchedFile    string
)

var gatewaysBacnetSchedulesCmd = &cobra.Command{
	Use:   "schedules <gateway-id> <device-instance>",
	Short: "A device's schedules and calendars (--refresh reads them from the controller first)",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		base := "/api/gateways/" + args[0] + "/bacnet/devices/" + args[1] + "/schedules"
		if bacnetSchedRefresh {
			if _, err := client.RawPost(base+"/refresh", map[string]interface{}{}); err != nil {
				PrintError("%v", err)
			}
			time.Sleep(5 * time.Second)
		}
		raw, err := client.RawGet(base)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var gatewaysBacnetTrendLogsCmd = &cobra.Command{
	Use:   "trendlogs <gateway-id>",
	Short: "The devices' trend logs, the tag each fills after an outage, and the last recovery",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/gateways/" + args[0] + "/bacnet/trendlogs")
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var gatewaysBacnetScheduleSetCmd = &cobra.Command{
	Use:   "schedule-set <gateway-id> <device-instance> <schedule|calendar> <instance> --file doc.json",
	Short: "Write a schedule (weekly, exceptions) or a calendar (dates) from a JSON document, as schedules prints it",
	Args:  cobra.ExactArgs(4),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := os.ReadFile(bacnetSchedFile) //nolint:gosec // a file the user names
		if err != nil {
			PrintError("%v", err)
		}
		var doc map[string]interface{}
		if err := json.Unmarshal(raw, &doc); err != nil {
			PrintError("%s: %v", bacnetSchedFile, err)
		}
		path := "/api/gateways/" + args[0] + "/bacnet/devices/" + args[1] + "/schedules/" + args[2] + "/" + args[3]
		var out map[string]interface{}
		if err := GetClient().Put(path, doc, &out); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("Sent: the driver writes it and reads it back (openedge gateways bacnet schedules %s %s)", args[0], args[1])
	},
}

var tagsReleaseCmd = &cobra.Command{
	Use:   "release <tag-id>",
	Short: "Give back the command OpenEdge holds on a BACnet point (its priority slot is emptied)",
	Long: `Empties the slot OpenEdge holds in the priority array of a BACnet point, which
goes back to a lower priority or to its default. The exit codes are those of
"tags write".`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		orderAndExit(fmt.Sprintf("/api/tags/%d/release", tagID(args[0])), map[string]interface{}{})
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
			Name: "list_bacnet_trendlogs",
			Description: "A BACnet gateway's trend logs (the history each controller keeps of its points): what each " +
				"records, the tag it fills, and the last recovery. When a device answers again after an outage, the " +
				"driver reads the records of the hole back from these logs into the history (source bacnet_trendlog): " +
				"recovered_from/recovered_to is the hole, recovered how many values went in.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The BACnet gateway ID"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_bacnet_schedules",
			Description: "A BACnet device's schedules and calendars: the week (times and values per day, Monday first, null " +
				"= release), the exceptions (a date, a range or a calendar's days, with values and priority) and the " +
				"calendars' dates. refresh has the controller asked again (wait a few seconds, then list again; not with a read-only token).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The BACnet gateway ID"),
				"device":     propInt("The device instance"),
				"refresh":    propBool("Read them from the controller now"),
			}, []string{"gateway_id", "device"}),
		},
		{
			Name: "set_bacnet_schedule",
			Description: "Change a schedule (send the whole doc as list_bacnet_schedules gives it, with weekly and exceptions " +
				"edited) or a calendar (dates). It is a command: the write permission, commands enabled on the gateway, " +
				"audited; the driver writes it, reads it back, and list_bacnet_schedules then shows write_status. Times " +
				"\"HH:MM\" in order, dates \"YYYY-MM-DD\" (* for any), values in the schedule's value_type.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The BACnet gateway ID"),
				"device":     propInt("The device instance"),
				"kind":       propStr("schedule or calendar"),
				"instance":   propInt("The schedule's or calendar's instance"),
				"doc":        propAny("The document: {weekly, exceptions} for a schedule, {dates} for a calendar"),
			}, []string{"gateway_id", "device", "kind", "instance", "doc"}),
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
				"multi-state DINT) with its unit. Points that are already tags are skipped.",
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
	case "list_bacnet_trendlogs":
		if gw <= 0 {
			return "", true, fmt.Errorf("gateway_id is required")
		}
		out, err := s.toolGet(fmt.Sprintf("/api/gateways/%d/bacnet/trendlogs", gw))
		return out, true, err
	case "list_bacnet_schedules":
		dev := intArg(args, "device")
		if gw <= 0 || dev < 0 {
			return "", true, fmt.Errorf("gateway_id and device are required")
		}
		base := fmt.Sprintf("/api/gateways/%d/bacnet/devices/%d/schedules", gw, dev)
		if refresh, _ := args["refresh"].(bool); refresh {
			if _, err := s.toolPost(base+"/refresh", map[string]interface{}{}); err != nil {
				return "", true, err
			}
		}
		out, err := s.toolGet(base)
		return out, true, err
	case "set_bacnet_schedule":
		kind := strArg(args, "kind")
		doc, ok := args["doc"].(map[string]interface{})
		if gw <= 0 || (kind != "schedule" && kind != "calendar") || !ok {
			return "", true, fmt.Errorf("gateway_id, kind (schedule|calendar) and doc are required")
		}
		var out map[string]interface{}
		if err := s.client.Put(fmt.Sprintf("/api/gateways/%d/bacnet/devices/%d/schedules/%s/%d",
			gw, intArg(args, "device"), kind, intArg(args, "instance")), doc, &out); err != nil {
			return "", true, err
		}
		b, _ := json.Marshal(out)
		return string(b), true, nil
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
	gatewaysBacnetSchedulesCmd.Flags().BoolVar(&bacnetSchedRefresh, "refresh", false, "Read them from the controller first")
	gatewaysBacnetScheduleSetCmd.Flags().StringVar(&bacnetSchedFile, "file", "", "The JSON document")
	gatewaysBacnetCmd.AddCommand(gatewaysBacnetScanCmd, gatewaysBacnetDevicesCmd, gatewaysBacnetImportCmd, gatewaysBacnetAlarmsCmd,
		gatewaysBacnetSchedulesCmd, gatewaysBacnetScheduleSetCmd, gatewaysBacnetTrendLogsCmd)
	tagsCmd.AddCommand(tagsReleaseCmd)
	gatewaysCmd.AddCommand(gatewaysBacnetCmd)
}
