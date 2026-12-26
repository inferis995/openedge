package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

func sleepSeconds(n int) { time.Sleep(time.Duration(n) * time.Second) }

func decodeJSONString(s string, v interface{}) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("empty")
	}
	return json.Unmarshal([]byte(s), v)
}

// ---- MCP: telecontrol and the Utility pack ---------------------------------------

func utilityTools() []mcpTool {
	gw := func(what string) interface{} { return propInt("The " + what + " gateway ID") }
	period := map[string]interface{}{
		"from": propStr("Start, RFC 3339 (default: 24 hours before to)"),
		"to":   propStr("End, RFC 3339 (default: now)"),
	}
	with := func(base map[string]interface{}, extra map[string]interface{}) map[string]interface{} {
		out := map[string]interface{}{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	return []mcpTool{
		{
			Name: "interrogate_telecontrol_station",
			Description: "Ask an IEC 104 or DNP3 gateway's driver for the station's whole image: a general and counter " +
				"interrogation (IEC 104) or an integrity poll (DNP3). Runs in the background; list_telecontrol_points " +
				"shows the points reported.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": gw("IEC 104 or DNP3")}, []string{"gateway_id"}),
		},
		{
			Name: "list_telecontrol_points",
			Description: "An IEC 104 or DNP3 gateway's link (connected, server address in use, last frame, last event and " +
				"its source time, delay, store-and-forward backlog) and the points the station reported: address " +
				"(CA/IOA or group/index), type (M_ME_TF_1, g32v7…), value, quality and its flags (IV, NT, SB, BL, OV; " +
				"ONLINE, COMM_LOST…), cause, source time; imported marks those already tags.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("IEC 104 or DNP3"),
				"q":          propStr("Only points whose address or type contains this"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "import_telecontrol_points",
			Description: "Make tags on an IEC 104 or DNP3 gateway: all (every point reported), points [{address, name?, " +
				"data_type?}] as reported, or [{code, name?, data_type?}] any code: IEC 104 CA/IOA[:type][>command IOA] " +
				"(1/1001:sp, 1/1002:dp>5002, 1/6001:se_nc), DNP3 group/index[:option][>output] (30/0, 10/0:pulse, " +
				"40/1:float, 1/0:trip_close>12/0). Commands go out only with writes_enabled on the gateway.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("IEC 104 or DNP3"),
				"all":        propBool("Every point the station reported"),
				"points":     propAny("[{address, name?, data_type?}] or [{code, name?, data_type?}]"),
				"historize":  propBool("Record the values (default true)"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "list_remote_sites",
			Description: "Remote sites (Utility pack, grid module): per site and gateway the communication status (ok, " +
				"degraded, down, unknown), last contact, tags by quality (good, uncertain, bad, none), the newest source " +
				"time against its arrival (delay, ms) and the store-and-forward backlog of telecontrol drivers.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "list_water_districts",
			Description: "Water districts (Utility pack, water module): input and output meters, net inflow tag, night window, minimum night flow threshold.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "create_water_district",
			Description: "Create a water district: name, inputs and outputs (tag ids of flow meters in m³/h, or totalizers in " +
				"m³ with measure volume), mnf_threshold_m3h (a minimum night flow above it raises a leak alarm), night " +
				"window night_start_min/night_end_min (minutes of the day, 120-240 by default), time_zone. A calculated " +
				"tag of the net inflow is made with it.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"name":              propStr("District name"),
				"inputs":            propAny("Input meter tag ids"),
				"outputs":           propAny("Output meter tag ids"),
				"measure":           propStr("flow (m³/h, default) or volume (m³ totalizers)"),
				"mnf_threshold_m3h": propNum("Leak alarm threshold on the minimum night flow"),
				"night_start_min":   propInt("Night window start, minutes of the day"),
				"night_end_min":     propInt("Night window end, minutes of the day"),
				"time_zone":         propStr("IANA zone, Europe/Rome by default"),
			}, []string{"name", "inputs"}),
		},
		{
			Name:        "get_water_balance",
			Description: "A district's water balance over a period: input m³, output m³, loss m³ and % (non-revenue water; null without data), coverage: the share of the period every meter has data for.",
			InputSchema: jsonSchemaRequired(with(period, map[string]interface{}{"district_id": propInt("District ID")}), []string{"district_id"}),
		},
		{
			Name:        "list_night_flows",
			Description: "A district's minimum night flow (MNF, m³/h) night by night, with the time of the minimum, the night's average and whether it was over the threshold.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"district_id": propInt("District ID"), "days": propInt("Nights (30)")}, []string{"district_id"}),
		},
		{
			Name: "evaluate_night_flow",
			Description: "Compute a district's minimum night flow for a night now and raise (over the threshold) or clear the " +
				"leak alarm in the ISA-18.2 workflow; normally the server does it after each night.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"district_id": propInt("District ID"), "night": propStr("Date, 2006-01-02 (today)")}, []string{"district_id"}),
		},
		{
			Name:        "create_pump_efficiency_tag",
			Description: "Make a calculated tag of a pump's specific energy in kWh/m³ from its power (kW) and flow (m³/h) tags; 0 while the flow is under min_flow_m3h.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"alias": propStr("The new tag's name"), "power_tag_id": propInt("Power tag (kW)"), "flow_tag_id": propInt("Flow tag (m³/h)"),
				"min_flow_m3h": propNum("Idle below this flow (0.1)"),
			}, []string{"alias", "power_tag_id", "flow_tag_id"}),
		},
		{
			Name:        "list_pv_plants",
			Description: "Photovoltaic plants (Utility pack, renewables module): peak power, energy, power, irradiance and export tags.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "create_pv_plant",
			Description: "Create a PV plant: name, peak_power_kwp (DC at STC), energy_tag_id (a counter; energy_unit Wh, kWh " +
				"or MWh) or power_tag_id (power_unit W, kW, MW), irradiance_tag_id (plane of array, W/m²), export_tag_id, " +
				"threshold_wm2 (sun for availability, 50).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"name": propStr("Plant name"), "peak_power_kwp": propNum("kWp"),
				"energy_tag_id": propInt("Energy counter tag"), "energy_unit": propStr("Wh, kWh, MWh"),
				"power_tag_id": propInt("AC power tag"), "power_unit": propStr("W, kW, MW"),
				"irradiance_tag_id": propInt("POA irradiance tag (W/m²)"), "export_tag_id": propInt("Export meter tag"),
				"export_unit": propStr("Wh, kWh, MWh"), "threshold_wm2": propNum("Irradiance counted as sun (50)"),
			}, []string{"name", "peak_power_kwp", "irradiance_tag_id"}),
		},
		{
			Name: "get_pv_performance",
			Description: "A PV plant's performance over a period (IEC 61724-1): energy kWh, irradiation kWh/m², reference " +
				"yield, specific yield kWh/kWp, performance ratio, availability %, export, null when not known; the coverage fields are the " +
				"share of the period with data; by_day adds each day.",
			InputSchema: jsonSchemaRequired(with(period, map[string]interface{}{
				"plant_id": propInt("Plant ID"), "by_day": propBool("Day by day too"), "tz": propStr("Zone of the days"),
			}), []string{"plant_id"}),
		},
		{
			Name:        "discover_sunspec",
			Description: "Ask a Modbus gateway's driver to walk the SunSpec model chain of its device (at 40000, 0 or 50000, or base). list_sunspec_models shows the result.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": gw("Modbus"), "base": propInt("Base register")}, []string{"gateway_id"}),
		},
		{
			Name: "list_sunspec_models",
			Description: "The SunSpec models a Modbus device has (common 1, inverters 101-103 and 111-113, 120-124, meters " +
				"201-204) with their points decoded and scaled, and the device's manufacturer, model and serial.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": gw("Modbus")}, []string{"gateway_id"}),
		},
		{
			Name: "import_sunspec_points",
			Description: "Make Modbus tags from SunSpec models: models [103] (their monitoring points: power, energy, " +
				"currents, voltages, frequency, DC, temperature, state) or points [{model, point, name?}]; each tag gets " +
				"the point's address, type and scale factor.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": gw("Modbus"), "models": propAny("Model ids"), "points": propAny("[{model, point, name?}]"),
				"prefix": propStr("Tag name prefix (sunspec)"),
			}, []string{"gateway_id"}),
		},
	}
}

func periodArgs(args map[string]interface{}, extra url.Values) string {
	q := url.Values{}
	for _, k := range []string{"from", "to", "tz"} {
		if v := strArg(args, k); v != "" {
			q.Set(k, v)
		}
	}
	for k, v := range extra {
		q[k] = v
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

//nolint:gocyclo // one case per tool
func (s *mcpServer) utilityTool(name string, args map[string]interface{}) (string, bool, error) {
	need := func(k string) (int, error) {
		v := intArg(args, k)
		if v <= 0 {
			return 0, fmt.Errorf("%s is required", k)
		}
		return v, nil
	}
	switch name {
	case "interrogate_telecontrol_station", "list_telecontrol_points", "import_telecontrol_points":
		gw, err := need("gateway_id")
		if err != nil {
			return "", true, err
		}
		base := fmt.Sprintf("/api/gateways/%d", gw)
		switch name {
		case "interrogate_telecontrol_station":
			out, perr := s.toolPost(base+"/telecontrol/discover", map[string]interface{}{})
			return out, true, perr
		case "list_telecontrol_points":
			path := base + "/telecontrol/points"
			if q := strArg(args, "q"); q != "" {
				path += "?q=" + url.QueryEscape(q)
			}
			out, gerr := s.toolGet(path)
			return out, true, gerr
		}
		body := toolArgs(args, "all", "points", "historize")
		if body["all"] == nil && body["points"] == nil {
			return "", true, fmt.Errorf("give all or points")
		}
		out, err := s.toolPost(base+"/telecontrol/import", body)
		return out, true, err
	case "list_remote_sites":
		out, err := s.toolGet("/api/utility/sites")
		return out, true, err
	case "list_water_districts":
		out, err := s.toolGet("/api/utility/water/districts")
		return out, true, err
	case "create_water_district":
		out, err := s.toolPost("/api/utility/water/districts", toolArgs(args, "name", "inputs", "outputs", "measure",
			"mnf_threshold_m3h", "night_start_min", "night_end_min", "time_zone"))
		return out, true, err
	case "get_water_balance", "list_night_flows", "evaluate_night_flow":
		id, err := need("district_id")
		if err != nil {
			return "", true, err
		}
		base := fmt.Sprintf("/api/utility/water/districts/%d", id)
		var out string
		switch name {
		case "get_water_balance":
			out, err = s.toolGet(base + "/balance" + periodArgs(args, nil))
		case "list_night_flows":
			days := intArg(args, "days")
			if days <= 0 {
				days = 30
			}
			out, err = s.toolGet(fmt.Sprintf("%s/mnf?days=%d", base, days))
		default:
			out, err = s.toolPost(base+"/mnf/evaluate", toolArgs(args, "night"))
		}
		return out, true, err
	case "create_pump_efficiency_tag":
		out, err := s.toolPost("/api/utility/water/pump-efficiency", toolArgs(args, "alias", "power_tag_id", "flow_tag_id", "min_flow_m3h"))
		return out, true, err
	case "list_pv_plants":
		out, err := s.toolGet("/api/utility/pv/plants")
		return out, true, err
	case "create_pv_plant":
		out, err := s.toolPost("/api/utility/pv/plants", toolArgs(args, "name", "peak_power_kwp", "energy_tag_id",
			"energy_unit", "power_tag_id", "power_unit", "irradiance_tag_id", "export_tag_id", "export_unit", "threshold_wm2"))
		return out, true, err
	case "get_pv_performance":
		id, err := need("plant_id")
		if err != nil {
			return "", true, err
		}
		var extra url.Values
		if b, _ := args["by_day"].(bool); b {
			extra = url.Values{"by": {"day"}}
		}
		out, err := s.toolGet(fmt.Sprintf("/api/utility/pv/plants/%d/performance", id) + periodArgs(args, extra))
		return out, true, err
	case "discover_sunspec", "list_sunspec_models", "import_sunspec_points":
		gw, err := need("gateway_id")
		if err != nil {
			return "", true, err
		}
		base := fmt.Sprintf("/api/gateways/%d/sunspec", gw)
		var out string
		switch name {
		case "discover_sunspec":
			out, err = s.toolPost(base+"/discover", toolArgs(args, "base"))
		case "list_sunspec_models":
			out, err = s.toolGet(base)
		default:
			body := toolArgs(args, "models", "points", "prefix")
			if body["models"] == nil && body["points"] == nil {
				return "", true, fmt.Errorf("give models or points")
			}
			out, err = s.toolPost(base+"/import", body)
		}
		return out, true, err
	}
	return "", false, nil
}
