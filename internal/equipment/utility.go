package equipment

// The Utility pack's equipment: the water library (wells, tanks, pumping
// stations, treatment plants) and the renewables' weather station. Same
// mechanism as the building templates: roles recognized from the tags'
// names and units, a synoptic drawn from them.

// Packs a template belongs to.
const (
	PackBuildings  = "buildings"
	PackWater      = "water"
	PackRenewables = "renewables"
)

// ForPack lists the templates of the packs given.
func ForPack(packs ...string) []Template {
	want := map[string]bool{}
	for _, p := range packs {
		want[p] = true
	}
	out := []Template{}
	for i := range Templates {
		if want[Templates[i].PackKey()] {
			out = append(out, Templates[i])
		}
	}
	return out
}

// PackKey is the template's pack (the building templates have none set).
func (t *Template) PackKey() string {
	if t.Pack == "" {
		return PackBuildings
	}
	return t.Pack
}

var (
	flowUnits  = []string{"m3/h", "m³/h", "l/s", "L/s", "mc/h"}
	levelUnits = []string{"m", "%", "cm"}
	pressUnits = []string{"bar", "kPa", "mbar", "m"}
)

func well() Template {
	return Template{
		ID: "well", Name: "Pozzo", NameEN: "Well", Pack: PackWater,
		Description: "Pompa sommersa, portata, livello dinamico, pressione, volume, guasto",
		CanvasW:     960, CanvasH: 460,
		Static: []Static{
			{Widget: "label", Label: "Pozzo", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "pipe", X: 230, Y: 120, W: 500, H: 14},
		},
		Roles: []Role{
			w(&Role{ID: "pump_run", Label: "Pompa in marcia", LabelEN: "Pump running", Kinds: []Kind{Binary, MultiState}, Required: true,
				Patterns: []string{`(pmp|pump|pompa).*(run|marcia|stato|status)`, `(run|marcia)` + end}},
				"pump", 120, 260, 100, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "flow", Label: "Portata", LabelEN: "Flow", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(flow|portata|q_|fq)`}, Units: flowUnits},
				"value", 560, 60, 130, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "level", Label: "Livello dinamico", LabelEN: "Dynamic level", Kinds: []Kind{Analog},
				Patterns: []string{`(level|livello|lvl|soggiac)`}, Units: levelUnits},
				"bargraph", 300, 300, 160, 30, nil),
			w(&Role{ID: "pressure", Label: "Pressione", LabelEN: "Pressure", Kinds: []Kind{Analog},
				Patterns: []string{`(press|pt_|prs)`}, Units: pressUnits},
				"gauge", 420, 160, 110, 110, map[string]interface{}{"min": 0, "max": 16}),
			w(&Role{ID: "volume", Label: "Volume totale", LabelEN: "Total volume", Kinds: []Kind{Analog},
				Patterns: []string{`(volume|totali|totaliz|vol_)`}, Units: []string{"m3", "m³", "mc"}},
				"value", 720, 60, 150, 56, map[string]interface{}{"decimals": 0}),
			w(&Role{ID: "power", Label: "Potenza", LabelEN: "Power", Kinds: []Kind{Analog},
				Patterns: []string{`(power|potenza|kw` + end + `)`}, Units: []string{"kW", "W"}},
				"value", 720, 160, 130, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "fault", Label: "Guasto", LabelEN: "Fault", Kinds: []Kind{Binary},
				Patterns: []string{`(alm|alarm|allarm|fault|guast|trip|blocc)`}},
				"indicator", 720, 280, 80, 70, map[string]interface{}{"colorOn": "#ef4444", "colorOff": "#22c55e"}),
		},
	}
}

func tank() Template {
	return Template{
		ID: "tank", Name: "Serbatoio", NameEN: "Tank", Pack: PackWater,
		Description: "Livello, portate in ingresso e uscita, valvola di carico, allarmi di livello",
		CanvasW:     960, CanvasH: 460,
		Static: []Static{
			{Widget: "label", Label: "Serbatoio", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "pipe", X: 40, Y: 150, W: 300, H: 14},
			{Widget: "pipe", X: 520, Y: 360, W: 300, H: 14},
		},
		Roles: []Role{
			w(&Role{ID: "level", Label: "Livello", LabelEN: "Level", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(level|livello|lvl)`}, Units: levelUnits},
				"tank", 380, 100, 120, 260, map[string]interface{}{"min": 0, "max": 100}),
			w(&Role{ID: "inflow", Label: "Portata in ingresso", LabelEN: "Inflow", Kinds: []Kind{Analog},
				Patterns: []string{`(in|ingress|entrata|carico|inlet).*(flow|portata)`, `(flow|portata).*(in|ingress|inlet)`}, Units: flowUnits},
				"value", 60, 90, 140, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "outflow", Label: "Portata in uscita", LabelEN: "Outflow", Kinds: []Kind{Analog},
				Patterns: []string{`(out|uscita|scarico|mandata|outlet).*(flow|portata)`, `(flow|portata).*(out|uscita|outlet)`}, Units: flowUnits},
				"value", 640, 300, 140, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "inlet_valve", Label: "Valvola di carico", LabelEN: "Inlet valve", Kinds: []Kind{Binary, Analog},
				Patterns: []string{`(valv|vlv|xv|saracines)`}},
				"valve", 230, 120, 70, 70, nil),
			w(&Role{ID: "high", Label: "Livello alto", LabelEN: "High level", Kinds: []Kind{Binary},
				Patterns: []string{`(high|alto|max|hh|troppo|overflow|sfior)`}},
				"indicator", 720, 90, 80, 70, map[string]interface{}{"colorOn": "#f59e0b", "colorOff": "#334155"}),
			w(&Role{ID: "low", Label: "Livello basso", LabelEN: "Low level", Kinds: []Kind{Binary},
				Patterns: []string{`(low|basso|min|ll|secco|dry)`}},
				"indicator", 720, 180, 80, 70, map[string]interface{}{"colorOn": "#ef4444", "colorOff": "#334155"}),
		},
	}
}

func pumpingStation() Template {
	return Template{
		ID: "pumping_station", Name: "Stazione di pompaggio", NameEN: "Pumping station", Pack: PackWater,
		Description: "Due pompe, pressioni di aspirazione e mandata, portata, potenza, guasto",
		CanvasW:     960, CanvasH: 460,
		Static: []Static{
			{Widget: "label", Label: "Stazione di pompaggio", X: 40, Y: 24, W: 600, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "pipe", X: 40, Y: 223, W: 840, H: 14},
		},
		Roles: []Role{
			w(&Role{ID: "pump1", Label: "Pompa 1", LabelEN: "Pump 1", Kinds: []Kind{Binary, MultiState}, Required: true,
				Patterns: []string{`(p|pmp|pump|pompa)[ _]?(1|01|a)` + end, `(pmp|pump|pompa)1`}},
				"pump", 260, 180, 100, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "pump2", Label: "Pompa 2", LabelEN: "Pump 2", Kinds: []Kind{Binary, MultiState},
				Patterns: []string{`(p|pmp|pump|pompa)[ _]?(2|02|b)` + end, `(pmp|pump|pompa)2`}},
				"pump", 420, 180, 100, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "suction", Label: "Pressione di aspirazione", LabelEN: "Suction pressure", Kinds: []Kind{Analog},
				Patterns: []string{`(suct|aspir|in).*(press|p` + end + `)`, `(press).*(aspir|suct)`}, Units: pressUnits},
				"value", 60, 120, 140, 56, map[string]interface{}{"decimals": 2}),
			w(&Role{ID: "discharge", Label: "Pressione di mandata", LabelEN: "Discharge pressure", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(disch|mandat|out).*(press|p` + end + `)`, `(press).*(mandat|disch)`}, Units: pressUnits},
				"gauge", 600, 90, 110, 110, map[string]interface{}{"min": 0, "max": 16}),
			w(&Role{ID: "flow", Label: "Portata", LabelEN: "Flow", Kinds: []Kind{Analog},
				Patterns: []string{`(flow|portata)`}, Units: flowUnits},
				"value", 760, 120, 130, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "power", Label: "Potenza assorbita", LabelEN: "Power", Kinds: []Kind{Analog},
				Patterns: []string{`(power|potenza|kw` + end + `)`}, Units: []string{"kW", "W"}},
				"value", 760, 300, 130, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "fault", Label: "Guasto", LabelEN: "Fault", Kinds: []Kind{Binary},
				Patterns: []string{`(alm|alarm|allarm|fault|guast|trip|blocc)`}},
				"indicator", 600, 300, 80, 70, map[string]interface{}{"colorOn": "#ef4444", "colorOff": "#22c55e"}),
		},
	}
}

func treatmentPlant() Template {
	return Template{
		ID: "treatment_plant", Name: "Potabilizzatore", NameEN: "Water treatment plant", Pack: PackWater,
		Description: "Portate in ingresso e uscita, torbidità, cloro residuo, pH, guasto",
		CanvasW:     960, CanvasH: 420,
		Static: []Static{
			{Widget: "label", Label: "Potabilizzatore", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "pipe", X: 40, Y: 203, W: 860, H: 14},
		},
		Roles: []Role{
			w(&Role{ID: "inflow", Label: "Portata grezza", LabelEN: "Raw water flow", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(in|ingress|grezz|raw).*(flow|portata)`, `(flow|portata).*(in|raw|grezz)`}, Units: flowUnits},
				"value", 60, 120, 140, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "outflow", Label: "Portata trattata", LabelEN: "Treated water flow", Kinds: []Kind{Analog},
				Patterns: []string{`(out|uscita|tratt|treated).*(flow|portata)`, `(flow|portata).*(out|tratt|treated)`}, Units: flowUnits},
				"value", 760, 120, 140, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "turbidity", Label: "Torbidità", LabelEN: "Turbidity", Kinds: []Kind{Analog},
				Patterns: []string{`(turb|torbid|ntu)`}, Units: []string{"NTU", "FNU"}},
				"value", 260, 280, 130, 56, map[string]interface{}{"decimals": 2}),
			w(&Role{ID: "chlorine", Label: "Cloro residuo", LabelEN: "Residual chlorine", Kinds: []Kind{Analog},
				Patterns: []string{`(chlor|cloro|cl2|free_cl)`}, Units: []string{"mg/l", "mg/L", "ppm"}},
				"value", 420, 280, 130, 56, map[string]interface{}{"decimals": 2}),
			w(&Role{ID: "ph", Label: "pH", LabelEN: "pH", Kinds: []Kind{Analog},
				Patterns: []string{sep + `ph` + end}, Units: []string{"pH"}},
				"value", 580, 280, 110, 56, map[string]interface{}{"decimals": 2}),
			w(&Role{ID: "fault", Label: "Guasto", LabelEN: "Fault", Kinds: []Kind{Binary},
				Patterns: []string{`(alm|alarm|allarm|fault|guast|trip|blocc)`}},
				"indicator", 760, 280, 80, 70, map[string]interface{}{"colorOn": "#ef4444", "colorOff": "#22c55e"}),
		},
	}
}

func meteoStation() Template {
	return Template{
		ID: "meteo_station", Name: "Stazione meteo", NameEN: "Weather station", Pack: PackRenewables,
		Description: "Irraggiamento sul piano dei moduli e orizzontale, temperature ambiente e moduli, vento",
		CanvasW:     960, CanvasH: 360,
		Static: []Static{
			{Widget: "label", Label: "Stazione meteo", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
		},
		Roles: []Role{
			w(&Role{ID: "poa", Label: "Irraggiamento sul piano dei moduli", LabelEN: "Plane-of-array irradiance", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(poa|plane|piano|tilt|inclin)`, `(irr|irrad|sol)`}, Units: []string{"W/m2", "W/m²"}},
				"gauge", 60, 100, 130, 130, map[string]interface{}{"min": 0, "max": 1400}),
			w(&Role{ID: "ghi", Label: "Irraggiamento orizzontale", LabelEN: "Global horizontal irradiance", Kinds: []Kind{Analog},
				Patterns: []string{`(ghi|horiz|orizz|global)`}, Units: []string{"W/m2", "W/m²"}},
				"value", 240, 120, 150, 56, map[string]interface{}{"decimals": 0}),
			w(&Role{ID: "ambient", Label: "Temperatura ambiente", LabelEN: "Ambient temperature", Kinds: []Kind{Analog},
				Patterns: []string{`(amb|air|aria|outdoor|est)`}, Units: []string{"°C", "C"}},
				"value", 420, 120, 150, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "module_temp", Label: "Temperatura moduli", LabelEN: "Module temperature", Kinds: []Kind{Analog},
				Patterns: []string{`(mod|panel|pannell|cell|back)`}, Units: []string{"°C", "C"}},
				"value", 600, 120, 150, 56, map[string]interface{}{"decimals": 1}),
			w(&Role{ID: "wind", Label: "Velocità del vento", LabelEN: "Wind speed", Kinds: []Kind{Analog},
				Patterns: []string{`(wind|vento|ws` + end + `)`}, Units: []string{"m/s", "km/h"}},
				"value", 780, 120, 150, 56, map[string]interface{}{"decimals": 1}),
		},
	}
}
