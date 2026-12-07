package equipment

// The terminal units and the heat source of a building, next to the AHU and
// the chiller: fan coil, VAV box, boiler. And the airport library (pack
// "airport"): the passenger boarding bridge with its preconditioned air
// (PCA) and 400 Hz ground power unit (GPU), an AGL circuit, a BHS line.
// HVAC fault detection (internal/fdd) reads the same roles.

// PackAirport is the template pack of the Aeroporti pack.
const PackAirport = "airport"

func init() {
	Templates = append(Templates, fanCoil(), vavBox(), boiler(), jetBridge(), aglCircuit(), bhsLine())
}

var zoneTempRole = Role{ID: "zone_temp", Label: "Temperatura ambiente", LabelEN: "Zone temperature", Kinds: []Kind{Analog}, Required: true,
	Patterns: []string{sep + `(tr|troom|tzn|zat|rt|tamb)` + end, `(room|zone|space).?temp`, `temp.*(amb|stanz|local|zona)`}, Units: []string{"°C"}}

var zoneSetpointRole = Role{ID: "zone_temp_sp", Label: "Setpoint ambiente", LabelEN: "Zone setpoint", Kinds: []Kind{Analog}, Command: true,
	Patterns: []string{sep + `(trsp|tr.?sp|zat.?sp|rt.?sp|sp.?amb)` + end, `(room|zone|space).?(temp.?)?s(e)?tp`, `setp.*(amb|zona)`}, Units: []string{"°C"}}

var occupancyRole = Role{ID: "occupancy", Label: "Occupazione / programma", LabelEN: "Occupancy / schedule", Kinds: []Kind{Binary, MultiState, Analog},
	Patterns: []string{`(occ|occup|presen|sched|prog.?orar)`}}

func fanCoil() Template {
	val := map[string]interface{}{"decimals": 1}
	return Template{
		ID: "fcu", Name: "Ventilconvettore", NameEN: "Fan coil unit",
		Description: "Ventilatore, valvole caldo e freddo, temperatura e setpoint ambiente, occupazione",
		CanvasW:     960, CanvasH: 420,
		Static: []Static{
			{Widget: "label", Label: "Ventilconvettore", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "duct", Label: "Mandata", X: 40, Y: 180, W: 760, H: 44, Config: map[string]interface{}{"ductType": "supply"}},
		},
		Roles: []Role{
			w(&Role{ID: "fan", Label: "Ventilatore", LabelEN: "Fan", Kinds: []Kind{Binary, MultiState, Analog}, Required: true,
				Patterns: []string{`(fan|vent)`}}, "fan", 600, 150, 80, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "heating_valve", Label: "Valvola caldo", LabelEN: "Heating valve", Kinds: []Kind{Analog, Binary},
				Patterns: []string{`(vlv|valv|y).{0,4}(h|heat|risc|cald)` + end, `(heat|risc|cald).{0,6}(vlv|valv|valve)`}, Units: []string{"%"}},
				"coil", 200, 156, 60, 92, map[string]interface{}{"coilType": "heating", "showPosition": true}),
			w(&Role{ID: "cooling_valve", Label: "Valvola freddo", LabelEN: "Cooling valve", Kinds: []Kind{Analog, Binary},
				Patterns: []string{`(vlv|valv|y).{0,4}(c|cool|raff|fred)` + end, `(cool|raff|fred).{0,6}(vlv|valv|valve)`}, Units: []string{"%"}},
				"coil", 300, 156, 60, 92, map[string]interface{}{"coilType": "cooling", "showPosition": true}),
			w(&zoneTempRole, "value", 760, 60, 130, 56, val),
			w(&zoneSetpointRole, "setpoint", 760, 260, 130, 72, map[string]interface{}{"confirmWrite": true, "decimals": 1}),
			w(&occupancyRole, "indicator", 40, 300, 80, 70, map[string]interface{}{"colorOn": "#22c55e", "colorOff": "#64748b"}),
		},
	}
}

func vavBox() Template {
	val := map[string]interface{}{"decimals": 1}
	return Template{
		ID: "vav", Name: "Cassetta VAV", NameEN: "VAV box",
		Description: "Serranda (comando e ritorno), portata e setpoint, temperatura e setpoint ambiente",
		CanvasW:     960, CanvasH: 420,
		Static: []Static{
			{Widget: "label", Label: "VAV", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "duct", Label: "Mandata", X: 40, Y: 180, W: 760, H: 44, Config: map[string]interface{}{"ductType": "supply"}},
		},
		Roles: []Role{
			w(&Role{ID: "damper", Label: "Serranda (comando)", LabelEN: "Damper command", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(dmp|damper|serr).{0,4}(cmd|pos|y|out)?` + end}, Units: []string{"%"}},
				"damper", 200, 160, 70, 84, map[string]interface{}{"showPosition": true}),
			w(&Role{ID: "damper_fb", Label: "Serranda (ritorno)", LabelEN: "Damper feedback", Kinds: []Kind{Analog},
				Patterns: []string{`(dmp|damper|serr).{0,6}(fb|feedb|rit|act)`}, Units: []string{"%"}},
				"value", 200, 300, 120, 56, val),
			w(&Role{ID: "airflow", Label: "Portata d'aria", LabelEN: "Airflow", Kinds: []Kind{Analog},
				Patterns: []string{`(flow|portata|vol)` + end, `air.?flow`}, Units: []string{"m3/h", "m³/h", "l/s", "L/s"}},
				"value", 400, 60, 130, 56, map[string]interface{}{"decimals": 0}),
			w(&Role{ID: "airflow_sp", Label: "Setpoint portata", LabelEN: "Airflow setpoint", Kinds: []Kind{Analog},
				Patterns: []string{`(flow|portata).{0,4}(sp|setp)`}, Units: []string{"m3/h", "m³/h", "l/s", "L/s"}},
				"value", 400, 300, 130, 56, map[string]interface{}{"decimals": 0}),
			w(&zoneTempRole, "value", 760, 60, 130, 56, val),
			w(&zoneSetpointRole, "setpoint", 760, 260, 130, 72, map[string]interface{}{"confirmWrite": true, "decimals": 1}),
			w(&occupancyRole, "indicator", 40, 300, 80, 70, map[string]interface{}{"colorOn": "#22c55e", "colorOff": "#64748b"}),
		},
	}
}

func boiler() Template {
	val := map[string]interface{}{"decimals": 1}
	return Template{
		ID: "boiler", Name: "Caldaia", NameEN: "Boiler",
		Description: "Marcia, temperature di mandata e ritorno, setpoint, allarme",
		CanvasW:     1100, CanvasH: 460,
		Static: []Static{
			{Widget: "label", Label: "Caldaia", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "pipe", X: 300, Y: 180, W: 420, H: 14, Config: map[string]interface{}{"color": "#ef4444"}},
			{Widget: "pipe", X: 300, Y: 300, W: 420, H: 14, Config: map[string]interface{}{"color": "#3b82f6"}},
		},
		Roles: []Role{
			w(&Role{ID: "run", Label: "Marcia", LabelEN: "Running", Kinds: []Kind{Binary, MultiState}, Required: true,
				Patterns: []string{`(run|marcia|burner|bruc|oper|status|stato|onoff|fb)` + end}},
				"boiler", 150, 170, 100, 130, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "hw_supply_temp", Label: "Temperatura mandata acqua", LabelEN: "Hot water supply", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(hw.?s|hwst|tsu|tmand|leaving|lwt|t.?out|uscita|mand)`}, Units: []string{"°C"}},
				"value", 760, 150, 140, 56, val),
			w(&Role{ID: "hw_return_temp", Label: "Temperatura ritorno acqua", LabelEN: "Hot water return", Kinds: []Kind{Analog},
				Patterns: []string{`(hw.?r|hwrt|tra|trit|entering|ewt|t.?in|ingresso|rit)`}, Units: []string{"°C"}},
				"value", 760, 280, 140, 56, val),
			w(&Role{ID: "setpoint", Label: "Setpoint mandata", LabelEN: "Supply setpoint", Kinds: []Kind{Analog}, Command: true,
				Patterns: []string{`(sp|setp|setpoint)`}, Units: []string{"°C"}},
				"setpoint", 930, 150, 130, 72, map[string]interface{}{"confirmWrite": true, "decimals": 1}),
			w(&Role{ID: "outdoor_temp", Label: "Temperatura esterna", LabelEN: "Outdoor temperature", Kinds: []Kind{Analog},
				Patterns: []string{sep + `(toa|tout|test|oat)` + end, `outdoor.?temp`, `temp.*(estern|outdoor)`}, Units: []string{"°C"}},
				"value", 40, 90, 120, 56, val),
			w(&Role{ID: "fault", Label: "Blocco", LabelEN: "Lockout", Kinds: []Kind{Binary},
				Patterns: []string{`(alm|alarm|allarm|fault|guast|trip|blocc)`}},
				"indicator", 930, 300, 80, 70, map[string]interface{}{"colorOn": "#ef4444", "colorOff": "#22c55e"}),
		},
	}
}

func jetBridge() Template {
	val := map[string]interface{}{"decimals": 1}
	return Template{
		ID: "jet_bridge", Name: "Pontile d'imbarco con PCA e 400 Hz", NameEN: "Passenger boarding bridge with PCA and 400 Hz", Pack: PackAirport,
		Description: "Climatizzazione del pontile, aria precondizionata (PCA) e convertitore 400 Hz (GPU): marcia e potenza, disponibilità",
		CanvasW:     1100, CanvasH: 460,
		Static: []Static{
			{Widget: "label", Label: "Gate", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "duct", Label: "Pontile", X: 40, Y: 200, W: 900, H: 44, Config: map[string]interface{}{"ductType": "supply"}},
		},
		Roles: []Role{
			w(&Role{ID: "hvac_cmd", Label: "Comando climatizzazione pontile", LabelEN: "Bridge HVAC command", Kinds: []Kind{Binary, Analog, MultiState}, Command: true, Required: true,
				Patterns: []string{`(hvac|clima|ahu|uta|vent).{0,8}(cmd|com|enable|abil|onoff|start)`, `(bridge|pontil|pbb).{0,8}(hvac|clima)`}},
				"button", 60, 300, 120, 44, nil),
			w(&Role{ID: "pca_run", Label: "PCA in marcia", LabelEN: "PCA running", Kinds: []Kind{Binary, MultiState},
				Patterns: []string{`pca.{0,6}(run|marcia|on|stato|status)`, `precond.{0,10}(run|marcia)`}},
				"fan", 300, 160, 80, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "pca_power", Label: "Potenza PCA", LabelEN: "PCA power", Kinds: []Kind{Analog},
				Patterns: []string{`pca.{0,6}(kw|pow|pot)`}, Units: []string{"kW", "W"}},
				"value", 420, 90, 120, 56, val),
			w(&Role{ID: "gpu_run", Label: "400 Hz in marcia", LabelEN: "400 Hz running", Kinds: []Kind{Binary, MultiState},
				Patterns: []string{`(gpu|400.?hz|fc400).{0,6}(run|marcia|on|stato|status)`}},
				"indicator", 620, 170, 60, 60, map[string]interface{}{"colorOn": "#22c55e", "colorOff": "#64748b"}),
			w(&Role{ID: "gpu_power", Label: "Potenza 400 Hz", LabelEN: "400 Hz power", Kinds: []Kind{Analog},
				Patterns: []string{`(gpu|400.?hz|fc400).{0,6}(kw|pow|pot)`}, Units: []string{"kW", "W"}},
				"value", 720, 90, 120, 56, val),
			w(&Role{ID: "available", Label: "Pontile disponibile", LabelEN: "Bridge available", Kinds: []Kind{Binary},
				Patterns: []string{`(avail|dispon|ready|pronto)`}},
				"indicator", 900, 300, 80, 70, map[string]interface{}{"colorOn": "#22c55e", "colorOff": "#ef4444"}),
		},
	}
}

func aglCircuit() Template {
	return Template{
		ID: "agl_circuit", Name: "Circuito AGL (aiuti visivi luminosi)", NameEN: "AGL circuit (airfield ground lighting)", Pack: PackAirport,
		Description: "Stato del circuito, gradino di luminosità, lampade guaste: in sola lettura",
		CanvasW:     960, CanvasH: 360,
		Static: []Static{
			{Widget: "label", Label: "AGL", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
		},
		Roles: []Role{
			w(&Role{ID: "state", Label: "Stato circuito", LabelEN: "Circuit state", Kinds: []Kind{MultiState, Binary, Analog}, Required: true,
				Patterns: []string{`(agl|ccr|circ|light|luci).{0,10}(state|stato|status)`, `(state|stato|status)`}},
				"agl", 80, 120, 120, 120, nil),
			w(&Role{ID: "step", Label: "Gradino di luminosità", LabelEN: "Brightness step", Kinds: []Kind{Analog, MultiState},
				Patterns: []string{`(step|gradin|bright|lumin)`}},
				"value", 300, 120, 120, 56, map[string]interface{}{"decimals": 0}),
			w(&Role{ID: "lamps_failed", Label: "Lampade guaste", LabelEN: "Failed lamps", Kinds: []Kind{Analog},
				Patterns: []string{`(lamp|lamps).{0,6}(fail|gua|fault)`}},
				"value", 460, 120, 120, 56, map[string]interface{}{"decimals": 0}),
		},
	}
}

func bhsLine() Template {
	return Template{
		ID: "bhs_line", Name: "Linea BHS (smistamento bagagli)", NameEN: "BHS line (baggage handling)", Pack: PackAirport,
		Description: "Stato della linea, bagagli all'ora, inceppamenti: in sola lettura",
		CanvasW:     960, CanvasH: 360,
		Static: []Static{
			{Widget: "label", Label: "BHS", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
		},
		Roles: []Role{
			w(&Role{ID: "state", Label: "Stato linea", LabelEN: "Line state", Kinds: []Kind{MultiState, Binary, Analog}, Required: true,
				Patterns: []string{`(bhs|line|linea|conv|nastro).{0,10}(state|stato|status)`, `(state|stato|status)`}},
				"bhs", 80, 140, 300, 80, nil),
			w(&Role{ID: "rate", Label: "Bagagli all'ora", LabelEN: "Bags per hour", Kinds: []Kind{Analog},
				Patterns: []string{`(bag|bagagl|rate|throughput)`}},
				"value", 460, 140, 140, 56, map[string]interface{}{"decimals": 0}),
			w(&Role{ID: "jam", Label: "Inceppamento", LabelEN: "Jam", Kinds: []Kind{Binary},
				Patterns: []string{`(jam|incepp|block|blocc)`}},
				"indicator", 660, 140, 70, 70, map[string]interface{}{"colorOn": "#ef4444", "colorOff": "#22c55e"}),
		},
	}
}
