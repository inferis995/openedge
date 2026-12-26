package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Wireless M-Bus gateways: meters heard, their keys, import tags.

var gatewaysWmbusCmd = &cobra.Command{
	Use:   "wmbus",
	Short: "Wireless M-Bus gateways: meters heard, their keys, import tags",
}

var (
	wmbusImpMeters []string
	wmbusImpPoints []string
	wmbusNoHist    bool
	wmbusDelKey    bool
)

var gatewaysWmbusMetersCmd = &cobra.Command{
	Use:   "meters <gateway-id>",
	Short: "Meters heard: id, manufacturer, type, RSSI, whether encrypted and decrypted, records (the tag address is id/key)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/gateways/" + args[0] + "/wmbus/meters")
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var gatewaysWmbusKeyCmd = &cobra.Command{
	Use:   "key <gateway-id> <meter-id> [<32 hex digits>]",
	Short: "Give a meter its AES-128 key (stored encrypted, never shown back), or --delete it",
	Args:  cobra.RangeArgs(2, 3),
	Run: func(cmd *cobra.Command, args []string) {
		path := "/api/gateways/" + args[0] + "/wmbus/meters/" + args[1] + "/key"
		if wmbusDelKey {
			if _, err := GetClient().RawDelete(path); err != nil {
				PrintError("%v", err)
			}
			PrintSuccess("Key of meter %s deleted", args[1])
			return
		}
		if len(args) < 3 {
			PrintError("give the key: 32 hex digits")
		}
		var out map[string]interface{}
		if err := GetClient().Put(path, map[string]string{"key": args[2]}, &out); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("Key of meter %s stored", args[1])
	},
}

var gatewaysWmbusImportCmd = &cobra.Command{
	Use:   "import <gateway-id>",
	Short: "Make tags: --meter 12345678 (its current values) or --point 12345678/0[=name] (one record)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := wmbusImportBody(wmbusImpMeters, wmbusImpPoints, !wmbusNoHist)
		if err != nil {
			PrintError("%v", err)
		}
		raw, err := GetClient().RawPost("/api/gateways/"+args[0]+"/wmbus/import", body)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

func wmbusImportBody(meters, points []string, historize bool) (map[string]interface{}, error) {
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
		meter, rec, ok := strings.Cut(spec, "/")
		n, err := strconv.Atoi(rec)
		if !ok || err != nil || len(meter) != 8 {
			return nil, fmt.Errorf("point %q: want meter/record, e.g. 12345678/0", p)
		}
		list = append(list, map[string]interface{}{"meter": meter, "record": n, "name": name})
	}
	if len(list) > 0 {
		body["points"] = list
	}
	return body, nil
}

// ---- MCP ---------------------------------------------------------------------

func wmbusTools() []mcpTool {
	gw := func(what string) interface{} { return propInt("The " + what + " gateway ID") }
	return []mcpTool{
		{
			Name: "list_wmbus_meters",
			Description: "The meters a wireless M-Bus gateway heard: id (eight digits), manufacturer, medium, radio mode, " +
				"RSSI, security (5: AES-CBC, -1: ELL AES-CTR), has_key, decrypted, error, records with value and unit " +
				"(tag code = id/key, the key being the record's header, 0C13), telegrams, last_seen; keys_storable says whether the server can store keys.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("wireless M-Bus"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "set_wmbus_key",
			Description: "Give an encrypted wireless M-Bus meter its AES-128 key (32 hex digits, from the meter's supplier): " +
				"stored encrypted with the server's ENCRYPTION_KEY (409 without one) and never shown back; the driver " +
				"decrypts from the next telegram. delete true forgets it.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("wireless M-Bus"),
				"meter":      propStr("The meter's id, eight digits"),
				"key":        propStr("The key, 32 hex digits"),
				"delete":     propBool("Forget the key instead"),
			}, []string{"gateway_id", "meter"}),
		},
		{
			Name: "import_wmbus_points",
			Description: "Make tags of wireless M-Bus records: meters [id] takes each meter's current values " +
				"(instantaneous, storage 0), points [{meter, record, name?}] single records.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("wireless M-Bus"),
				"meters":     propAny("Meter ids, e.g. [\"12345678\"]"),
				"points":     propAny("Records: [{meter, record, name?}]"),
				"historize":  propBool("Record the values (default true)"),
			}, []string{"gateway_id"}),
		},
	}
}

func (s *mcpServer) wmbusTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_wmbus_meters", "set_wmbus_key", "import_wmbus_points":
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
	case "list_wmbus_meters":
		out, err = s.toolGet(base + "/wmbus/meters")
	case "set_wmbus_key":
		meter := strArg(args, "meter")
		if len(meter) != 8 {
			return "", true, fmt.Errorf("meter: the eight digits of its id")
		}
		path := base + "/wmbus/meters/" + meter + "/key"
		if boolArg(args, "delete") {
			out, err = s.toolDelete(path)
			if err == nil {
				out = fmt.Sprintf("the key of meter %s is deleted", meter)
			}
			break
		}
		if strArg(args, "key") == "" {
			return "", true, fmt.Errorf("key is required (32 hex digits)")
		}
		out, err = s.toolPut(path, map[string]string{"key": strArg(args, "key")})
	case "import_wmbus_points":
		body := toolArgs(args, "meters", "points", "historize")
		if body["meters"] == nil && body["points"] == nil {
			return "", true, fmt.Errorf("give meters or points")
		}
		out, err = s.toolPost(base+"/wmbus/import", body)
	}
	return out, true, err
}

func init() {
	gatewaysWmbusKeyCmd.Flags().BoolVar(&wmbusDelKey, "delete", false, "Forget the meter's key")
	gatewaysWmbusImportCmd.Flags().StringSliceVar(&wmbusImpMeters, "meter", nil, "A meter's current values (repeatable)")
	gatewaysWmbusImportCmd.Flags().StringSliceVar(&wmbusImpPoints, "point", nil, "One record: meter/record[=name] (repeatable)")
	gatewaysWmbusImportCmd.Flags().BoolVar(&wmbusNoHist, "no-historize", false, "Do not record the values")
	gatewaysWmbusCmd.AddCommand(gatewaysWmbusMetersCmd, gatewaysWmbusKeyCmd, gatewaysWmbusImportCmd)
	gatewaysCmd.AddCommand(gatewaysWmbusCmd)
}
