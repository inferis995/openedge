package modules

import (
	"reflect"
	"testing"
)

func TestCatalogIsConsistent(t *testing.T) {
	packs := map[string]bool{}
	for _, p := range Packs {
		if packs[p.Key] {
			t.Errorf("pack %q listed twice", p.Key)
		}
		packs[p.Key] = true
		if p.Name.It == "" || p.Name.En == "" {
			t.Errorf("pack %q needs a name in both languages", p.Key)
		}
	}
	seen := map[string]bool{}
	navOwner := map[string]string{}
	for i := range Catalog {
		m := &Catalog[i]
		if m.Key == "" || seen[m.Key] {
			t.Errorf("module key %q empty or repeated", m.Key)
		}
		seen[m.Key] = true
		if m.Name.It == "" || m.Name.En == "" || m.Description.It == "" || m.Description.En == "" {
			t.Errorf("module %q needs a name and a description in both languages", m.Key)
		}
		if !packs[m.Pack] {
			t.Errorf("module %q in unknown pack %q", m.Key, m.Pack)
		}
		if m.Core != (m.Pack == PackCore) {
			t.Errorf("module %q: core modules, and only they, are in the core pack", m.Key)
		}
		for _, p := range m.NavPaths {
			if o, dup := navOwner[p]; dup {
				t.Errorf("page %s claimed by %q and %q", p, o, m.Key)
			}
			navOwner[p] = m.Key
		}
	}
}

func TestDependenciesAreBetweenVerticalModules(t *testing.T) {
	for i := range Catalog {
		m := &Catalog[i]
		for _, r := range m.Requires {
			dep, ok := byKey[r]
			if !ok {
				t.Errorf("module %q requires unknown %q", m.Key, r)
				continue
			}
			if dep.Core || m.Core {
				t.Errorf("module %q requires %q: dependencies are between vertical modules only (the core is always on)", m.Key, r)
			}
		}
		for _, d := range Dependencies(m.Key) {
			if d == m.Key {
				t.Errorf("module %q depends on itself", m.Key)
			}
		}
	}
}

// What the product owner decided is core stays core.
func TestCoreAndPacks(t *testing.T) {
	for _, k := range []string{"trend", "synoptics", "reports", "i3x", "alarms", "historian", "drivers", "edge", "plant", "mqtt", "users", "integrations", "platform"} {
		if !IsCore(k) || Gateable(k) {
			t.Errorf("%q must be core and not gateable", k)
		}
	}
	for _, k := range []string{"dashboard", "map", "tags", "connected-apps"} {
		if !IsCore(k) {
			t.Errorf("legacy page key %q must count as core", k)
		}
	}
	want := map[string][]string{
		PackProduction: {OEE, Shifts, Recipes, Maintenance, KPIs, ProductionOrders, Downtime, Batch, Scheduling, CMMS, Labor, ShiftLog},
		PackQuality:    {Quality, Traceability, QualityNC},
		PackBuildings:  {Equipment, Schedules, FDD, Sequences, BuildingAutomation, Engineering, Occupancy, SpecialSystems},
		PackAirport:    {Airport},
		PackUtility:    {Grid, Water, Renewables, SOE},
		PackAnalytics:  {Forecast},
		PackEnergy:     {Energy, TenantBilling},
		PackCompliance: {DataIntegrity, ESignature, HACCP},
		PackOTSecurity: {Assessment, NIS2Incidents, NIS2Registers, SIEMExport, OTAssets, OTZones, OTIDS, OTRisk},
	}
	for pack, keys := range want {
		if got := PackModules(pack); !reflect.DeepEqual(got, keys) {
			t.Errorf("pack %s = %v, want %v", pack, got, keys)
		}
	}
	if Valid("ha") || Valid("license") {
		t.Error("HA and licenses are not modules")
	}
	if got := Dependencies(OEE); !reflect.DeepEqual(got, []string{Shifts}) {
		t.Errorf("oee requires %v, want [shifts]", got)
	}
	if got := Dependents(Shifts); !reflect.DeepEqual(got, []string{Downtime, OEE}) {
		t.Errorf("shifts needed by %v, want [downtime oee]", got)
	}
	// The MES: downtime feeds the OEE loss tree, lots hang on orders.
	if got := Dependencies(Downtime); !reflect.DeepEqual(got, []string{OEE, Shifts}) {
		t.Errorf("downtime requires %v", got)
	}
	if got := Dependencies(Traceability); !reflect.DeepEqual(got, []string{ProductionOrders}) {
		t.Errorf("traceability requires %v", got)
	}
	// A batch makes an order and records its lots.
	if got := Dependencies(Batch); !reflect.DeepEqual(got, []string{ProductionOrders, Traceability}) {
		t.Errorf("batch requires %v", got)
	}
	// Scheduling plans the orders.
	if got := Dependencies(Scheduling); !reflect.DeepEqual(got, []string{ProductionOrders}) {
		t.Errorf("scheduling requires %v", got)
	}
	if got := Dependents(ProductionOrders); !reflect.DeepEqual(got, []string{Batch, Labor, Scheduling, Traceability}) {
		t.Errorf("production orders needed by %v", got)
	}
	// Labor is clocked on orders; the NCs need nothing (the lots and the
	// SPC are optional links).
	if got := Dependencies(Labor); !reflect.DeepEqual(got, []string{ProductionOrders}) {
		t.Errorf("labor requires %v", got)
	}
	if got := Dependencies(QualityNC); len(got) != 0 {
		t.Errorf("quality_nc requires %v, want nothing", got)
	}
	// Signatures are recorded in the audit trail: no signatures without it.
	if got := Dependencies(ESignature); !reflect.DeepEqual(got, []string{DataIntegrity}) {
		t.Errorf("esignature requires %v", got)
	}
	// Tenant billing allocates the Energia pack's meters.
	if got := Dependencies(TenantBilling); !reflect.DeepEqual(got, []string{Energy}) {
		t.Errorf("tenant_billing requires %v", got)
	}
	if got := Dependencies(Occupancy); len(got) != 0 {
		t.Errorf("occupancy requires %v, want nothing (the automation hooks are optional)", got)
	}
	if got := Dependencies(HACCP); len(got) != 0 {
		t.Errorf("haccp requires %v, want nothing (signatures are optional)", got)
	}
}

func TestResolve(t *testing.T) {
	cases := []struct {
		name                      string
		disabled, enable, disable []string
		want                      []string
	}{
		{"nothing off", nil, nil, nil, []string{}},
		{"core keys never stored", []string{"trend", "synoptics", "map"}, nil, nil, []string{}},
		{"switching off shifts takes oee with it", nil, nil, []string{Shifts}, []string{OEE, Shifts, Downtime}},
		{"a stored set missing a dependent is completed", []string{Shifts}, nil, nil, []string{OEE, Shifts, Downtime}},
		{"switching on oee brings shifts back", []string{OEE, Shifts, Recipes}, []string{OEE}, nil, []string{Recipes}},
		{"switching on shifts leaves oee off", []string{OEE, Shifts}, []string{Shifts}, nil, []string{OEE, Downtime}},
		{"the Qualità pack off takes the batches", nil, nil, []string{Quality, Traceability}, []string{Batch, Quality, Traceability}},
		{"orders off take traceability, scheduling, labor and the batches", nil, nil, []string{ProductionOrders}, []string{ProductionOrders, Batch, Scheduling, Labor, Traceability}},
		{"batches on bring orders and traceability back", []string{ProductionOrders, Batch, Traceability}, []string{Batch}, nil, []string{}},
		{"batches off alone", nil, nil, []string{Batch}, []string{Batch}},
		{"labor on brings orders back", []string{ProductionOrders, Labor}, []string{Labor}, nil, []string{}},
		{"the NCs off alone", nil, nil, []string{QualityNC}, []string{QualityNC}},
		{"traceability on brings orders back", []string{ProductionOrders, Traceability}, []string{Traceability}, nil, []string{}},
		{"scheduling on brings orders back, traceability and the batches stay off", []string{ProductionOrders, Scheduling, Traceability}, []string{Scheduling}, nil, []string{Batch, Traceability}},
		{"scheduling off alone", nil, nil, []string{Scheduling}, []string{Scheduling}},
		{"a whole pack off", nil, nil, []string{Equipment, Schedules, FDD}, []string{Equipment, Schedules, FDD, Engineering}},
		{"equipment off takes fdd and bulk engineering", nil, nil, []string{Equipment}, []string{Equipment, FDD, Engineering}},
		{"bulk engineering off alone", nil, nil, []string{Engineering}, []string{Engineering}},
		{"fdd on brings equipment back", []string{Equipment, FDD}, []string{FDD}, nil, []string{}},
		{"maintenance off takes the cmms", nil, nil, []string{Maintenance}, []string{Maintenance, CMMS}},
		{"the Aeroporti pack off alone", nil, nil, []string{Airport}, []string{Airport}},
		{"energy off takes tenant billing", nil, nil, []string{Energy}, []string{Energy, TenantBilling}},
		{"tenant billing on brings energy back", []string{Energy, TenantBilling}, []string{TenantBilling}, nil, []string{}},
		{"the audit trail off takes the signatures", nil, nil, []string{DataIntegrity}, []string{DataIntegrity, ESignature}},
		{"signatures on bring the audit trail back", []string{DataIntegrity, ESignature}, []string{ESignature}, nil, []string{}},
		{"unknown keys dropped", []string{"nope"}, []string{"nope"}, []string{"nope"}, []string{}},
	}
	for _, c := range cases {
		if got := Resolve(c.disabled, c.enable, c.disable); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOwnerOfRoute(t *testing.T) {
	cases := map[string]string{
		"/api/oee/profiles/:id":                                      OEE,
		"/api/custom-kpis":                                           KPIs,
		"/api/nis2-registers/duties/:key/:occurrence":                NIS2Registers,
		"/api/incidents/:id":                                         NIS2Incidents,
		"/api/equipment/templates":                                   Equipment,
		"/api/gateways/:id/bacnet/devices/:device/schedules":         Schedules,
		"/api/gateways/:id/bacnet/devices/:device/schedules/refresh": Schedules,
		"/api/gateways/:id/bacnet/devices/:device/objects":           "drivers",
		"/api/gateways/:id/bacnet/devices":                           "drivers",
		"/api/gateways/:id":                                          "plant",
		"/api/tags/:id/forecast/refresh":                             Forecast,
		"/api/tags/:id/current":                                      "plant",
		"/api/tags/:id/alarms":                                       "alarms",
		"/api/synoptics/:id":                                         "synoptics",
		"/api/trend-views":                                           "trend",
		"/api/i3x/v1/properties":                                     "i3x",
		"/api/organizations/:id/mqtt-forwards/:fid":                  "mqtt",
		"/api/organizations/:id/modules":                             "platform",
		"/api/energy/meters/:id":                                     Energy,
		"/api/tenant-billing/statements/:id/issue":                   TenantBilling,
		"/api/occupancy/ingest/bookings":                             Occupancy,
		"/api/special-systems/ingest/:key":                           SpecialSystems,
		"/api/production-orders/:id/actions":                         ProductionOrders,
		"/api/erp/connectors/:id/export.csv":                         ProductionOrders,
		"/api/downtime/pareto":                                       Downtime,
		"/api/scheduling/plans/:id/moves":                            Scheduling,
		"/api/quality/characteristics/:id/chart":                     Quality,
		"/api/traceability/lots/:id/trace":                           Traceability,
		"/api/batches/:id/commands":                                  Batch,
		"/api/batch-recipes/:id/versions/:v/actions":                 Batch,
		"/api/batch-equipment/classes":                               Batch,
		"/api/compliance/audit/verify":                               DataIntegrity,
		"/api/compliance/signatures/:id":                             ESignature,
		"/api/haccp/ccps/:id/readings":                               HACCP,
		"/api/nothing-here":                                          "",
	}
	for path, want := range cases {
		if got := OwnerOfRoute(path); got != want {
			t.Errorf("%s: owner %q, want %q", path, got, want)
		}
	}
}
