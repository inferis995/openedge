package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// ---- MCP: gateways -----------------------------------------------------------

func gatewayTools() []mcpTool {
	gatewayArg := func(p map[string]interface{}) interface{} {
		p["gateway_id"] = propInt("The gateway")
		return jsonSchemaRequired(p, []string{"gateway_id"})
	}
	// connection is the settings every driver has; each has more of its own.
	connection := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "object", "properties": schemas(connectionFields, true), "description": desc}
	}
	replacement := func(desc string) map[string]interface{} {
		p := jsonSchemaRequired(map[string]interface{}{"from": propStr("The part to change"), "to": propStr("What it becomes")}, []string{"from", "to"}).(map[string]interface{})
		p["description"] = desc
		return p
	}
	create := schemas(gatewayFields, true)
	create["connection_config"] = connection("How to reach the device: these settings and those of its driver")
	update := schemas(gatewayFields, true)
	update["connection_config"] = connection("Only the connection settings to change; null takes one away")
	return []mcpTool{
		{Name: "list_gateways", Description: "Gateways with their driver, state and tags by quality. For why a gateway or its tags are not good use get_gateway.",
			InputSchema: jsonSchema(map[string]interface{}{"area_id": propInt("Only this area's"),
				"driver_type": propIn("string", "Only this driver", models.DriverTypes()),
				"fields":      propIn("string", "compact (default) or full, every setting", []string{"compact", "full"})})},
		{Name: "get_gateway", Description: "One gateway: its settings, its connection (secrets masked) and the diagnostics of its driver: whether the " +
			"device answers and since when, how long the readings take at each rate, the tags that are not good and why, the writes that failed.",
			InputSchema: gatewayArg(map[string]interface{}{})},
		{Name: "create_gateway", Description: "Create a gateway, the connection to a device. A wrong connection is refused with the reason. Then test_gateway, " +
			"and get_gateway for its diagnostics. SNMP, EtherNet/IP, BACnet, KNX, IEC 104 and DNP3 write only with writes_enabled true. " +
			"MQTT without host reads the platform's own broker. connection_config by driver:\n" + driverTable(connectionExamples),
			InputSchema: jsonSchemaRequired(create, []string{"name", "area_id", "driver_type", "connection_config"})},
		{Name: "update_gateway", Description: "Change the settings given of a gateway; the others stay, also inside connection_config. enabled false stops it, " +
			"another area_id of the same organization moves it with its tags and their history.",
			InputSchema: gatewayArg(update)},
		{Name: "copy_gateway", Description: "A second gateway like one that exists, for a machine like the first: its connection with the passwords, its tags with all " +
			"their settings, and their alarms, all or nothing. Say only what differs. Returns the new gateway with how many tags and alarms it has.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": propInt("The gateway to copy"),
				"name":                 propStr("Name of the copy"),
				"area_id":              propInt("The area of the copy (default: the same)"),
				"connection_config":    connection("Only the connection settings that differ, usually host; null takes one away"),
				"enabled":              propBool("false: the copy is not read until it is enabled (default true)"),
				"replace_in_names":     replacement("Part of the tags' names and descriptions to change, as P01 to P02"),
				"replace_in_addresses": replacement("Part of the tags' addresses to change, as DB10. to DB11.")}, []string{"gateway_id", "name"})},
		{Name: "delete_gateway", Description: "Delete a gateway with its tags and their history. With any tag it is refused unless force is true.",
			InputSchema: gatewayArg(map[string]interface{}{"force": propBool("Even if it has tags")})},
		{Name: "test_gateway", Description: "Try to reach a gateway's device from the server: {success, message}.",
			InputSchema: gatewayArg(map[string]interface{}{})},
		{Name: "browse_opcua_nodes", Description: "What is under a node of an OPC UA gateway's server: node_id (the code of a tag), name, class, data type.",
			InputSchema: gatewayArg(map[string]interface{}{"node_id": propStr("The node to open (default: the root)")})},
		{Name: "get_opcua_certificate", Description: "The client certificate an OPC UA gateway presents to its server (thumbprint, application URI, PEM). " +
			"With security Sign/SignAndEncrypt or certificate login the server must trust it: give it to the server's administrator.",
			InputSchema: gatewayArg(map[string]interface{}{})},
		{Name: "list_lorawan_devices", Description: "The devices a LoRaWAN gateway has heard: signal, uplinks, the fields each sends with their last value " +
			"(available_fields), the type that suits each (field_types) and the ones that have a tag (existing_tags).",
			InputSchema: gatewayArg(map[string]interface{}{})},
		{Name: "import_lorawan_tags", Description: "Make tags of the fields LoRaWAN devices send (list_lorawan_devices).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": propInt("The gateway"),
				"devices": map[string]interface{}{"type": "array", "items": jsonSchemaRequired(map[string]interface{}{
					"device_id": propStr("The device"),
					"fields": map[string]interface{}{"type": "array", "items": jsonSchemaRequired(map[string]interface{}{
						"name":      propStr("The field, as temperature"),
						"alias":     propStr("Name of the tag (default: device and field)"),
						"data_type": propIn("string", "Default: the one that suits the field", models.DataTypeNames()),
						"historize": propBool("Store the values (default false)")}, []string{"name"})}},
					[]string{"device_id", "fields"})}},
				[]string{"gateway_id", "devices"})},
		{Name: "send_lorawan_downlink", Description: "Send a command to a LoRaWAN device, which takes it the next time it listens.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": propInt("The gateway"), "device_id": propStr("The device"),
				"dev_eui":     propStr("Only for a device the gateway has not heard yet"),
				"f_port":      propIn("integer", "LoRaWAN port", nil, 1, 223),
				"payload_hex": propStr("1 to 242 bytes in hexadecimal"),
				"confirmed":   propBool("Ask the device to confirm (default false)")},
				[]string{"gateway_id", "device_id", "f_port", "payload_hex"})},
	}
}

// gatewayTool runs the tools about gateways. The second result is false for a
// tool that is not one of them.
func (s *mcpServer) gatewayTool(name string, args map[string]interface{}) (string, bool, error) {
	var out string
	var err error
	switch name {
	case "list_gateways":
		out, err = s.listGateways(args)
	case "create_gateway":
		body := maps.Clone(args)
		delete(body, "org_id")
		out, err = s.toolPost("/api/gateways", body)
	case "get_gateway", "update_gateway", "copy_gateway", "delete_gateway", "test_gateway", "browse_opcua_nodes", "get_opcua_certificate",
		"list_lorawan_devices", "import_lorawan_tags", "send_lorawan_downlink":
		var id int
		if id, err = needID(args, "gateway_id"); err == nil {
			out, err = s.oneGatewayTool(name, id, args)
		}
	default:
		return "", false, nil
	}
	return out, true, err
}

func (s *mcpServer) listGateways(args map[string]interface{}) (string, error) {
	list, err := listGateways(s.client, intArg(args, "area_id"), strArg(args, "driver_type"))
	if err != nil {
		return "", err
	}
	if strArg(args, "fields") == "full" {
		return answer(list, nil)
	}
	type compact struct {
		ID         int          `json:"id"`
		Name       string       `json:"name"`
		AreaID     int          `json:"area_id"`
		DriverType string       `json:"driver_type"`
		State      string       `json:"state"`
		Tags       *gatewayTags `json:"tags,omitempty"`
	}
	out := make([]compact, len(list))
	for i := range list {
		g := &list[i]
		out[i] = compact{g.ID, g.Name, g.AreaID, g.DriverType, gatewayState(g.Enabled, g.ConnectionStatus, g.State, g.StateError), g.TagCounts}
	}
	return answer(out, nil)
}

func (s *mcpServer) oneGatewayTool(name string, id int, args map[string]interface{}) (string, error) {
	path := fmt.Sprintf("/api/gateways/%d", id)
	switch name {
	case "get_gateway":
		var g gatewayInfo
		if err := s.client.Get(path, &g); err != nil {
			return "", err
		}
		diagnostics, err := s.client.RawGet(path + "/diagnostics")
		return answer(map[string]interface{}{"gateway": g, "diagnostics": json.RawMessage(diagnostics)}, err)
	case "update_gateway":
		set := maps.Clone(args)
		for _, k := range []string{"org_id", "gateway_id", "connection_config"} {
			delete(set, k)
		}
		conn, _ := args["connection_config"].(map[string]interface{})
		if len(set) == 0 && len(conn) == 0 {
			return "", errors.New("give at least one setting to change")
		}
		raw, err := updateGateway(s.client, id, set, conn)
		return string(raw), err
	case "copy_gateway":
		return s.toolPost(path+"/copy", pick(args, "name", "area_id", "connection_config", "enabled", "replace_in_names", "replace_in_addresses"))
	case "delete_gateway":
		if err := deleteGateway(s.client, id, boolArg(args, "force")); err != nil {
			return "", err
		}
		return fmt.Sprintf("gateway %d deleted", id), nil
	case "test_gateway":
		return s.toolPost(path+"/test", nil)
	case "browse_opcua_nodes":
		return s.toolPost(path+"/browse", pick(args, "node_id"))
	case "get_opcua_certificate":
		return s.toolGet(path + "/opcua-certificate")
	case "list_lorawan_devices":
		return s.toolGet(path + "/lorawan/devices")
	case "import_lorawan_tags":
		return s.toolPost(path+"/lorawan/devices/import", pick(args, "devices"))
	default: // send_lorawan_downlink
		return s.toolPost(path+"/lorawan/downlink", pick(args, "device_id", "dev_eui", "f_port", "payload_hex", "confirmed"))
	}
}
