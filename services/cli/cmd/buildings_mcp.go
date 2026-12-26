package cmd

import (
	"fmt"
	"net/url"
	"strconv"
)

// ---- MCP: HVAC fault detection, the CMMS ---------------------------------------

// bldPeriodProps adds a tool's from and to.
func bldPeriodProps(p map[string]interface{}) map[string]interface{} {
	p["from"] = propStr("Start, RFC 3339 with its offset; a date alone is midnight UTC")
	p["to"] = propStr("End, RFC 3339 with its offset; a date alone is midnight UTC")
	return p
}

func buildingsTools() []mcpTool {
	return append([]mcpTool{
		{Name: "list_fdd_rules", Description: "The HVAC fault detection rule library (module fdd): per template (ahu, fcu, vav, chiller, boiler, " +
			"zone_group) the rules with their severity, persistence (for_s), parameters, the roles they read, the share of power a fault " +
			"wastes and the recommended action.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "list_fdd_equipment", Description: "The units FDD watches: template, bound tags per role, nominal and fan power, active faults " +
			"and their hourly cost. With equipment_id: one unit with each rule's status (ok, missing roles, disabled), condition and state, " +
			"and its learned model of normal behavior.",
			InputSchema: jsonSchema(map[string]interface{}{"equipment_id": propInt("One unit")})},
		{Name: "create_fdd_equipment", Description: "Watch a unit: name, template and roles bound to tags ({role: tag_id}; list_fdd_rules and " +
			"the templates name the roles). Every rule of the template whose roles are bound runs at once in the rules engine.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"name": propStr("Unit name"), "template": propStr("ahu, fcu, vav, chiller, boiler or zone_group"),
				"roles": propAny("Object role → tag id"), "nominal_kw": propAny("Nominal power, kW"), "fan_kw": propAny("Fans' power, kW"),
				"asset_id": propInt("The machine it is (for the namespace)"), "params": propAny("Parameters for every rule {key: value}")},
				[]string{"name", "template", "roles"})},
		{Name: "list_fdd_faults", Description: "HVAC faults: the active ones sorted by estimated hourly energy cost (highest first), each with " +
			"its unit, severity, start, waste (kW), price and its source (Energia tariff or configured), confidence (learned ones), " +
			"recommended action, evidence (tags and time window) and work order.",
			InputSchema: jsonSchema(map[string]interface{}{"status": propStr("active or cleared"), "equipment_id": propInt("Only this unit")})},
		{Name: "create_work_order_from_fault", Description: "Open an HVAC fault's work order in the CMMS (module cmms): asset, priority from " +
			"the severity, the recommended action as checklist, the evidence in the description. 409 with the existing one if already open.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"fault_id": propInt("The fault"), "assignee": propStr("Technician")}, []string{"fault_id"})},
		{Name: "replay_fdd_rules", Description: "Judge a unit's rules on its history as the engine would have (default 24 h, at most 168): the " +
			"episodes each rule would have raised. Nothing is stored: to check a unit's bindings and parameters.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"equipment_id": propInt("The unit"), "hours": propAny("How far back")}, []string{"equipment_id"})},
		{Name: "list_work_orders", Description: "Maintenance work orders (module cmms): number, title, asset, source (manual, alarm, fdd, " +
			"schedule, condition), priority, status, assignee, labor and parts cost; active first. With work_order_id: one with its " +
			"checklist, parts, labor, photos and history.",
			InputSchema: jsonSchema(map[string]interface{}{"work_order_id": propInt("One work order"), "status": propStr("States, comma-separated"),
				"mine": propBool("Only those assigned to me"), "asset_id": propInt("Only this asset")})},
		{Name: "create_work_order", Description: "Open a work order: by hand (title, asset, priority, assignee, checklist) or from an alarm " +
			"(source alarm, source_ref the alarm id: filled from it).",
			InputSchema: jsonSchema(map[string]interface{}{"title": propStr("Title"), "description": propStr("Description"),
				"asset_id": propInt("Asset"), "priority": propStr("low, medium, high, urgent"), "assignee": propStr("Technician"),
				"checklist": propAny("Array of steps"), "source": propStr("manual (default) or alarm"), "source_ref": propInt("The alarm id")})},
		{Name: "act_on_work_order", Description: "Move a work order: assign (assignee), start, hold, resume, complete (every checklist step " +
			"done; notes), close, reopen, cancel.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"work_order_id": propInt("The work order"), "action": propStr("The action"),
				"assignee": propStr("For assign"), "notes": propStr("Notes")}, []string{"work_order_id", "action"})},
		{Name: "list_cmms_assets", Description: "The maintained assets: code, name, machine, HVAC unit or booked resource, criticality, run hours and cycles, open work orders.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "list_spare_parts", Description: "Spare parts with their stock, minimum and unit cost (low: only those at or under their minimum).",
			InputSchema: jsonSchema(map[string]interface{}{"low": propBool("Only those to reorder")})},
		{Name: "get_cmms_kpis", Description: "Maintenance KPIs over a period: work orders opened and completed, preventive share, backlog " +
			"(open, overdue, by priority), labor and parts cost, MTBF and MTTR per asset.",
			InputSchema: jsonSchema(bldPeriodProps(map[string]interface{}{}))},
	}, bookedResourceTools()...)
}

// bldQuery copies string arguments into a query.
func bldQuery(args map[string]interface{}, keys ...string) string {
	q := url.Values{}
	for _, k := range keys {
		if v := strArg(args, k); v != "" {
			q.Set(k, v)
		}
		if v := intArg(args, k); v > 0 && q.Get(k) == "" {
			q.Set(k, strconv.Itoa(v))
		}
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

func (s *mcpServer) buildingsTool(name string, args map[string]interface{}) (string, bool, error) {
	for _, tool := range []func(string, map[string]interface{}) (string, bool, error){s.fddTool, s.bookedResourceTool, s.cmmsTool} {
		if out, ok, err := tool(name, args); ok {
			return out, true, err
		}
	}
	return "", false, nil
}

func (s *mcpServer) fddTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_fdd_rules":
		out, err := s.toolGet("/api/fdd/rules")
		return out, true, err
	case "list_fdd_equipment":
		if id := intArg(args, "equipment_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/fdd/equipment/%d", id))
			return out, true, err
		}
		out, err := s.toolGet("/api/fdd/equipment")
		return out, true, err
	case "create_fdd_equipment":
		out, err := s.toolPost("/api/fdd/equipment", pick(args, "name", "template", "roles", "nominal_kw", "fan_kw", "asset_id", "params"))
		return out, true, err
	case "list_fdd_faults":
		out, err := s.toolGet("/api/fdd/faults" + bldQuery(args, "status", "equipment_id"))
		return out, true, err
	case "create_work_order_from_fault":
		id, err := needID(args, "fault_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/fdd/faults/%d/work-order", id), pick(args, "assignee"))
		return out, true, err
	case "replay_fdd_rules":
		id, err := needID(args, "equipment_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/fdd/equipment/%d/replay", id), pick(args, "hours"))
		return out, true, err
	}
	return "", false, nil
}

func (s *mcpServer) cmmsTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_work_orders":
		if id := intArg(args, "work_order_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/cmms/work-orders/%d", id))
			return out, true, err
		}
		q := bldQuery(args, "status", "asset_id")
		if b, ok := args["mine"].(bool); ok && b {
			if q == "" {
				q = "?mine=1"
			} else {
				q += "&mine=1"
			}
		}
		out, err := s.toolGet("/api/cmms/work-orders" + q)
		return out, true, err
	case "create_work_order":
		out, err := s.toolPost("/api/cmms/work-orders", pick(args, "title", "description", "asset_id", "priority", "assignee",
			"checklist", "source", "source_ref"))
		return out, true, err
	case "act_on_work_order":
		id, err := needID(args, "work_order_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/cmms/work-orders/%d/actions", id), pick(args, "action", "assignee", "notes"))
		return out, true, err
	case "list_cmms_assets":
		out, err := s.toolGet("/api/cmms/assets")
		return out, true, err
	case "list_spare_parts":
		path := "/api/cmms/parts"
		if b, ok := args["low"].(bool); ok && b {
			path += "?low=1"
		}
		out, err := s.toolGet(path)
		return out, true, err
	case "get_cmms_kpis":
		out, err := s.toolGet("/api/cmms/kpis" + bldQuery(args, "from", "to"))
		return out, true, err
	}
	return "", false, nil
}
