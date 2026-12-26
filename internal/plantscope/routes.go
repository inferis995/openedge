package plantscope

import "strings"

// Access is what a limited account gets from a route.
type Access int

const (
	// Whole routes answer about, or act on, the organization as a whole: a
	// total, a report, a setting. They are refused to a limited account,
	// because nothing in the request or in the answer says which part of it
	// is the account's. It is also what a route nobody classified gets.
	Whole Access = iota
	// Part routes are open: what the request names is checked, and what
	// belongs elsewhere is taken out of a JSON answer. What carries no
	// reference to the plant — a production order, a work order, a shift —
	// is the organization's, and stays.
	Part
)

// Route is the rule of the routes under a path. The longest path wins, and
// at the same length the one that names the method.
type Route struct {
	Method string // "" for all; "!GET" for all but reading
	Path   string
	Access Access
	// Params, Query and Body say which object a path parameter, a query
	// parameter or a field of the body is the id of (documents.go). Tags,
	// gateways, areas and sites named by their usual keys (tag_id, area_ids,
	// …) are found without being listed.
	Params map[string]string
	Query  map[string]string
	Body   map[string]string
	// Needs is a query parameter without which the answer would be about the
	// whole organization; "a|b" for one of two. A site named here must be the
	// account's with all its areas: the answer adds them up.
	Needs string
	// I3X: ids are written the way of the i3X interface ("tag-12").
	I3X bool
	// Rows is the table the rows of the answer are of, when their "id" is all
	// that tells whose they are; of this very path, not of those under it.
	// Refs is the same for a field of an object at any depth, under them too
	// ({"profile_id": "oee_profiles"}).
	Rows string
	Refs map[string]string
	// Partly: an object of Params that is partly about elsewhere may be read,
	// without that part: a drawing of the whole line shows the account's
	// tanks. Elsewhere such an object is refused: a sequence without some of
	// its steps would say something false.
	Partly bool
	// Files: the answer may be something other than JSON (a file, a picture)
	// which cannot be corrected here, because the handler narrows it or
	// because it is about the object the request names. Without it such an
	// answer is refused.
	Files bool
	// Raw: the answer is a stream the handler narrows itself (the WebSocket).
	Raw bool
}

func id(table string) map[string]string { return map[string]string{"id": table} }

var (
	ccp     = map[string]string{"ccp_id": "haccp_ccps"}
	machine = map[string]string{"asset_id": "assets"}
	meter   = map[string]string{"meter_id": "energy_meters"}
	booked  = map[string]string{"resource_id": "resources"}
)

// Routes is the rule of every authenticated route. A test in core-api checks
// that none is missing (TestEveryRouteHasAPlantScope).
//
// When you add a route: if its rows carry tag_id, gateway_id, area_id or
// site_id, Part is enough. If it adds values up, or has a LIMIT, narrow the
// query with plantscope.From(c) and then declare it Part. Otherwise Whole.
var Routes = []Route{
	// The account itself, and what every page needs.
	{Path: "/api/auth", Access: Part},
	{Path: "/api/oauth", Access: Part},
	{Path: "/api/modules", Access: Part},
	{Path: "/api/health/detailed", Access: Whole},
	{Path: "/api/push", Access: Part},
	{Path: "/api/favorites", Access: Part},
	{Path: "/api/trend-views", Access: Part},
	{Path: "/api/organizations", Access: Whole},
	{Method: "GET", Path: "/api/organizations", Access: Part},
	{Method: "GET", Path: "/api/organizations/:id/api-keys", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/edge-installer", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/edge-agents", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/edge-status", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/mqtt-clients", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/mqtt-forwards", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/webhooks", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/sso", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/update", Access: Whole},
	{Method: "GET", Path: "/api/organizations/:id/logo", Access: Part, Files: true},
	{Path: "/api/system", Access: Whole},
	{Path: "/api/system/version", Access: Part},

	// The plant.
	{Path: "/api/sites", Access: Part, Params: id("sites"), Rows: "sites"},
	{Method: "POST", Path: "/api/sites", Access: Whole},
	{Method: "DELETE", Path: "/api/sites", Access: Whole},
	{Path: "/api/areas", Access: Part, Params: id("areas"), Rows: "areas"},
	{Path: "/api/gateways", Access: Part, Params: id("gateways")},
	{Method: "GET", Path: "/api/gateways/:id/opcua-certificate", Access: Part, Params: id("gateways"), Files: true},
	{Path: "/api/tags", Access: Part, Params: id("tags")},
	{Path: "/api/tags/bulk", Access: Part, Body: map[string]string{"ids": "tags"}},
	{Path: "/api/tags/bulk-delete", Access: Part, Body: map[string]string{"ids": "tags"}},
	{Path: "/api/tags/import/template", Access: Part, Files: true},
	{Path: "/api/tags/export", Access: Part, Files: true}, // of the gateway it names
	{Path: "/api/decoders", Access: Part},
	{Path: "/api/calculated-tags", Access: Whole},
	{Method: "GET", Path: "/api/calculated-tags", Access: Part, Params: id("tags")},
	{Method: "GET", Path: "/api/calculated-tags/dependencies", Access: Whole},
	{Path: "/api/rules", Access: Whole},
	// The tags are named, in the address or in the body, and the queries
	// behind the lists are narrowed (history.Visible).
	{Path: "/api/history", Access: Part},
	{Path: "/api/history/export", Access: Part, Files: true},
	{Path: "/api/history/notes", Access: Part, Params: id("trend_notes")},
	{Path: "/api/ws/realtime", Access: Part, Raw: true},
	// The broker's login for browsers reads the whole organization's topics.
	{Path: "/api/mqtt/ui-credentials", Access: Whole},
	{Path: "/api/i3x/v1/equipment", Access: Part, I3X: true, Params: map[string]string{"id": "gateways", "propId": "tags"}},
	{Path: "/api/i3x/v1/properties", Access: Part, I3X: true, Params: id("tags"), Query: map[string]string{"equipment_id": "gateways"},
		Body: map[string]string{"ids": "tags"}},
	{Path: "/api/i3x/v1/alarms", Access: Part, I3X: true, Params: id("alarm_events"), Query: map[string]string{"equipment_id": "gateways"}},
	{Path: "/api/uns", Access: Whole},
	{Path: "/api/uns/machines", Access: Part, Params: id("assets"), Rows: "assets"},
	{Path: "/api/synoptics", Access: Part, Params: id("synoptics"), Rows: "synoptics", Partly: true},
	{Path: "/api/equipment", Access: Part},
	{Path: "/api/dashboard", Access: Part},
	{Path: "/api/custom-kpis", Access: Part, Params: id("custom_kpis"), Rows: "custom_kpis"},

	// Alarms.
	{Path: "/api/alarms", Access: Part, Params: id("alarm_events"),
		Body: map[string]string{"ids": "alarm_events", "event_id": "alarm_events", "definition_id": "alarm_definitions", "shelf_ids": "alarm_shelves"}},
	{Path: "/api/alarms/history/all", Access: Whole},
	{Method: "!GET", Path: "/api/alarms/settings", Access: Whole},
	{Method: "!GET", Path: "/api/alarms/escalation-policies", Access: Whole},
	{Method: "!GET", Path: "/api/alarms/oncall", Access: Whole},
	{Method: "GET", Path: "/api/alarms/escalation-policies", Access: Part},
	{Method: "GET", Path: "/api/alarms/oncall", Access: Part},
	{Path: "/api/maintenance", Access: Whole},
	{Method: "GET", Path: "/api/maintenance", Access: Part},

	// Commands that go through a stored object.
	{Path: "/api/recipes", Access: Part, Params: id("recipes"), Rows: "recipes", Partly: true},
	{Path: "/api/sequences", Access: Part, Params: id("sequences"), Rows: "sequences"},
	{Path: "/api/sequence-runs", Access: Part, Params: id("sequence_runs"), Refs: map[string]string{"sequence_id": "sequences"}},
	{Path: "/api/interlocks", Access: Part, Params: id("interlocks"), Rows: "interlocks"},
	{Path: "/api/automation", Access: Part},
	{Path: "/api/automation/schedules", Access: Part, Params: id("automation_schedules"), Rows: "automation_schedules",
		Body: map[string]string{"scene_id": "automation_scenes"}},
	{Path: "/api/automation/scenes", Access: Part, Params: id("automation_scenes"), Rows: "automation_scenes"},
	{Path: "/api/automation/runs", Access: Whole},
	{Path: "/api/batches", Access: Part, Params: id("batches"), Rows: "batches", Files: true,
		Body: map[string]string{"recipe_id": "batch_recipes", "units": "assets"}},
	{Path: "/api/batch-recipes", Access: Part, Params: id("batch_recipes"), Rows: "batch_recipes"},
	{Path: "/api/batch-equipment/classes", Access: Part, Params: id("batch_equipment_classes"), Rows: "batch_equipment_classes",
		Partly: true, Refs: machine, Body: machine},

	// Production figures by line.
	{Path: "/api/oee", Access: Part, Refs: map[string]string{"profile_id": "oee_profiles"}},
	{Path: "/api/oee/recompute", Access: Whole},
	{Path: "/api/oee/test-tag", Access: Part, Params: id("tags")},
	{Path: "/api/oee/profiles", Access: Part, Params: id("oee_profiles")},
	{Path: "/api/oee/alert-rules", Access: Part, Params: id("oee_alert_rules"), Rows: "oee_alert_rules", Query: map[string]string{"profile_id": "oee_profiles"},
		Body: map[string]string{"profile_id": "oee_profiles"}},
	{Path: "/api/oee/history-v2", Access: Part, Query: map[string]string{"profile_id": "oee_profiles"}, Needs: "profile_id"},
	{Path: "/api/oee/by-shift", Access: Part, Query: map[string]string{"profile_id": "oee_profiles"}, Needs: "profile_id"},
	{Path: "/api/oee/loss-tree", Access: Part, Query: map[string]string{"profile_id": "oee_profiles"}, Needs: "profile_id"},
	{Path: "/api/oee/export", Access: Part, Query: map[string]string{"profile_id": "oee_profiles"}, Needs: "profile_id", Files: true},
	{Path: "/api/oee/export/profiles.csv", Access: Part, Files: true},
	{Path: "/api/energy", Access: Whole},
	{Method: "GET", Path: "/api/energy/meta", Access: Part},
	{Method: "GET", Path: "/api/energy/settings", Access: Part},
	{Path: "/api/energy/meters", Access: Part, Params: id("energy_meters"), Body: map[string]string{"parent_id": "energy_meters"}},
	{Method: "GET", Path: "/api/energy/variables", Access: Part, Params: id("energy_variables")},
	{Path: "/api/energy/balance", Access: Part, Needs: "site_id"},
	{Path: "/api/energy/dashboard", Access: Part, Needs: "site_id"},
	{Path: "/api/forecast", Access: Part, Refs: map[string]string{"profile_id": "oee_profiles", "meter_id": "energy_meters"}},
	{Path: "/api/forecast/questions", Access: Part, Params: id("forecast_questions"), Query: meter, Body: meter, Refs: meter},
	{Path: "/api/forecast/assets", Access: Part, Params: id("assets"), Rows: "assets"},

	// Documents of the organization: orders, maintenance, quality, people,
	// safety. Who may open them is the role's business, not the area's; what
	// names a tag, an area or a site of elsewhere is left out all the same.
	{Path: "/api/shifts", Access: Part},
	{Path: "/api/shift-log", Access: Part},
	{Path: "/api/shift-log/entries", Access: Part, Params: id("shift_log_entries")},
	{Path: "/api/downtime", Access: Part},
	{Path: "/api/downtime/events", Access: Part, Params: id("downtime_events"), Body: machine},
	{Path: "/api/downtime/detectors", Access: Part, Params: id("downtime_detectors"), Rows: "downtime_detectors", Body: machine},
	{Path: "/api/production-orders", Access: Part, Params: id("production_orders"), Files: true},
	{Path: "/api/production-orders/roles", Access: Part},
	{Path: "/api/production-orders/scrap-reasons", Access: Part},
	{Path: "/api/erp", Access: Part},
	{Path: "/api/articles", Access: Part, Files: true},
	{Path: "/api/gs1", Access: Part, Files: true},
	{Path: "/api/traceability", Access: Part, Files: true},
	{Path: "/api/scheduling", Access: Part},
	{Path: "/api/quality", Access: Part},
	{Path: "/api/quality/characteristics", Access: Part, Params: id("quality_characteristic"), Rows: "quality_characteristic", Body: machine},
	{Path: "/api/nc", Access: Part, Files: true},
	{Path: "/api/capa", Access: Part, Files: true},
	{Path: "/api/labor", Access: Part, Files: true},
	{Path: "/api/labor/entries", Access: Part, Params: id("labor_entries")},
	{Path: "/api/labor/operators", Access: Part, Params: id("labor_operators")},
	{Path: "/api/cmms", Access: Part, Files: true},
	{Path: "/api/cmms/assets", Access: Part, Params: id("cmms_assets"), Rows: "cmms_assets", Body: map[string]string{"machine_id": "assets"}},
	// The handler looks at whose machine or asset the record is.
	{Path: "/api/custom-fields", Access: Part, Files: true},
	{Method: "!GET", Path: "/api/custom-fields/definitions", Access: Whole},
	{Method: "!GET", Path: "/api/custom-fields/order", Access: Whole},
	{Method: "!GET", Path: "/api/custom-fields/presets", Access: Whole},
	{Path: "/api/haccp", Access: Part, Files: true, Query: ccp, Body: ccp, Refs: ccp},
	{Path: "/api/haccp/deviations", Access: Part, Params: id("haccp_deviations"), Query: ccp, Refs: ccp},
	{Path: "/api/haccp/ccps", Access: Part, Params: id("haccp_ccps"), Rows: "haccp_ccps"},
	{Path: "/api/compliance", Access: Whole},
	{Path: "/api/compliance/signatures", Access: Part, Files: true},
	{Method: "GET", Path: "/api/compliance/signature-actions", Access: Part},
	{Method: "GET", Path: "/api/compliance/account-policy", Access: Part},
	{Path: "/api/assessments", Access: Part, Files: true},
	{Path: "/api/incidents", Access: Part, Files: true, Body: map[string]string{"alarm_event_id": "alarm_events"}},
	{Path: "/api/nis2-registers", Access: Part, Files: true},
	{Path: "/api/ot-assets", Access: Part, Params: id("ot_assets"),
		Body: map[string]string{"machine_id": "assets", "cmms_asset_id": "cmms_assets", "zone_id": "ot_zones"}},
	{Path: "/api/ot-assets/vulnerabilities", Access: Part, Params: map[string]string{"mid": "ot_vuln_matches"}, Refs: map[string]string{"asset_id": "ot_assets"}},
	{Path: "/api/ot-zones", Access: Part, Params: map[string]string{"id": "ot_zones", "cid": "ot_conduits"},
		Body: map[string]string{"asset_ids": "ot_assets", "zone_id": "ot_zones", "zone_a": "ot_zones", "zone_b": "ot_zones", "enforced_by_asset_id": "ot_assets"},
		Refs: map[string]string{"zone_a": "ot_zones", "zone_b": "ot_zones", "src_zone_id": "ot_zones", "dst_zone_id": "ot_zones"}},
	{Path: "/api/ot-ids", Access: Part, Params: map[string]string{"sid": "ot_ids_sensors", "did": "ot_ids_detections"},
		Refs: map[string]string{"sensor_id": "ot_ids_sensors"}},
	{Path: "/api/ot-risk", Access: Part},

	// The whole organization, or the whole installation.
	{Path: "/api/aiops", Access: Whole},
	{Path: "/api/audit", Access: Whole},
	{Path: "/api/config", Access: Whole},
	{Path: "/api/db", Access: Whole},
	{Path: "/api/edge", Access: Whole},
	{Path: "/api/engineering", Access: Whole},
	{Path: "/api/fdd", Access: Whole},
	{Method: "GET", Path: "/api/fdd/equipment", Access: Part, Params: id("fdd_equipment"), Rows: "fdd_equipment"},
	{Path: "/api/fleet", Access: Whole},
	{Path: "/api/haystack", Access: Whole},
	{Path: "/api/infrastructure", Access: Whole},
	{Path: "/api/inventory", Access: Whole},
	{Path: "/api/occupancy", Access: Whole},
	{Method: "GET", Path: "/api/occupancy/spaces", Access: Part, Params: id("occupancy_spaces"), Rows: "occupancy_spaces"},
	{Method: "GET", Path: "/api/occupancy/analytics", Access: Part, Needs: "site_id", Refs: map[string]string{"space_id": "occupancy_spaces"}},
	{Path: "/api/protocol-servers", Access: Whole},
	{Path: "/api/releases", Access: Whole},
	{Path: "/api/reports", Access: Whole},
	{Path: "/api/reports/alarms.csv", Access: Part, Files: true},
	// What is booked, and when, is its own; the figures, the settings and the
	// systems the bookings come from are the organization's. A booking names
	// its resource by a code: the handler looks at whose it is.
	{Path: "/api/resources", Access: Whole},
	{Method: "GET", Path: "/api/resources", Access: Part, Rows: "resources"},
	{Path: "/api/resources/:id", Access: Part, Params: id("resources")},
	{Path: "/api/resources/bookings", Access: Part},
	{Method: "GET", Path: "/api/resources/actions", Access: Part, Query: booked, Refs: booked},
	{Path: "/api/resources/connectors", Access: Whole},
	{Path: "/api/resources/charges", Access: Whole},
	{Path: "/api/resources/savings", Access: Whole},
	{Path: "/api/resources/kpis", Access: Whole},
	{Path: "/api/security", Access: Whole},
	{Path: "/api/siem", Access: Whole},
	{Path: "/api/soe", Access: Whole},
	{Method: "GET", Path: "/api/soe/events", Access: Part, Needs: "area_id|site_id"},
	{Method: "GET", Path: "/api/soe/export.csv", Access: Part, Needs: "area_id|site_id", Files: true},
	{Method: "GET", Path: "/api/soe/export.pdf", Access: Part, Needs: "area_id|site_id", Files: true},
	{Path: "/api/special-systems", Access: Whole},
	{Method: "GET", Path: "/api/special-systems/meta", Access: Part},
	{Method: "GET", Path: "/api/special-systems/systems", Access: Part, Params: id("special_systems"), Rows: "special_systems"},
	{Method: "GET", Path: "/api/special-systems/cameras", Access: Part},
	{Method: "GET", Path: "/api/special-systems/dashboard", Access: Part, Needs: "site_id"},
	{Method: "GET", Path: "/api/special-systems/events", Access: Part, Needs: "site_id"},
	{Method: "POST", Path: "/api/special-systems/systems/:id/commands", Access: Part, Params: id("special_systems")},
	{Path: "/api/tenant-billing", Access: Whole},
	{Path: "/api/users", Access: Whole},
	{Path: "/api/utility", Access: Whole},
}

// Rule finds the rule of a route, by its method and its path as registered
// on the router (with its :params). ok is false when there is none.
func Rule(method, path string) (rule *Route, ok bool) {
	best := -1
	xs := segments(path)
	for i := range Routes {
		r := &Routes[i]
		if !r.appliesTo(method) {
			continue
		}
		ps := segments(r.Path)
		if !covers(ps, xs) {
			continue
		}
		score := 2 * len(ps)
		if r.Method != "" {
			score++
		}
		if score > best {
			rule, best = r, score
		}
	}
	return rule, rule != nil
}

func (r *Route) appliesTo(method string) bool {
	switch r.Method {
	case "":
		return true
	case "!GET":
		return method != "GET" && method != "HEAD"
	case "GET":
		return method == "GET" || method == "HEAD"
	}
	return r.Method == method
}

func segments(path string) []string { return strings.Split(strings.Trim(path, "/"), "/") }

// covers compares two registered paths: a parameter covers a parameter,
// whatever each calls it, and never a fixed word, so /tags/:id does not
// decide for /tags/export.
func covers(prefix, path []string) bool {
	if len(prefix) > len(path) {
		return false
	}
	for i, p := range prefix {
		if strings.HasPrefix(p, ":") != strings.HasPrefix(path[i], ":") {
			return false
		}
		if !strings.HasPrefix(p, ":") && p != path[i] {
			return false
		}
	}
	return true
}
