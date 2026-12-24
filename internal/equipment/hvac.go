package equipment

// The terminal units and the heat source of a building, next to the AHU and
// the chiller: fan coil, VAV box, boiler. HVAC fault detection
// (internal/fdd) reads the same roles. And what serves the people and the
// goods in it: a bay with its climate, air and power (a loading bay, a lab,
// a berth), a lighting circuit, a conveyor line.

func init() {
	Templates = append(Templates, fanCoil(), vavBox(), boiler(), servicedBay(), lightingCircuit(), conveyorLine())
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

// The names of a bay's services: its climate, its air (compressed or
// conditioned) and its power supply. The short ones are whole words or start
// one: a stair holds no air, a return ("ripresa") no socket ("presa").
const (
	wordStart   = `(^|[^a-z])`
	wordEnd     = `([^a-z]|$)`
	climateName = `(hvac|clima[a-z]*|` + wordStart + `(ahu|uta|vent[a-z]*))`
	airName     = wordStart + `(air|aria)` + wordEnd
	supplyName  = `(power.?supply|aliment[a-z]*|corrente|socket|outlet|` + wordStart + `pres[ae]` + wordEnd + `)`
)

// What a service's point says after the name: that it runs, how much it
// draws, that it is asked to.
const (
	runWord     = `(run|marcia|stat[eou]|on` + end + `)`
	powerWord   = `(kw|pow|pot)`
	commandName = `(cmd|comando|command|enable|abil|on.?off|start)`
)

func servicedBay() Template {
	val := map[string]interface{}{"decimals": 1}
	return Template{
		ID: "serviced_bay", Name: "Postazione con servizi (clima, aria, corrente)", NameEN: "Serviced bay (climate, air, power)",
		Description: "Climatizzazione, aria e corrente di una postazione: marcia e potenza di ciascuna, comando del clima, disponibilità",
		CanvasW:     1100, CanvasH: 460,
		Static: []Static{
			{Widget: "label", Label: "Postazione", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
			{Widget: "duct", Label: "Aria", X: 40, Y: 200, W: 620, H: 44, Config: map[string]interface{}{"ductType": "supply"}},
		},
		Roles: []Role{
			w(&Role{ID: "hvac_cmd", Label: "Comando climatizzazione", LabelEN: "Climate command", Kinds: []Kind{Binary, Analog, MultiState}, Command: true, Required: true,
				Patterns: []string{climateName + `.{0,8}` + commandName, commandName + `[a-z]*.{0,8}` + climateName}},
				"button", 80, 300, 120, 44, nil),
			w(&Role{ID: "hvac_run", Label: "Climatizzazione in marcia", LabelEN: "Climate running", Kinds: []Kind{Binary, MultiState},
				Patterns: []string{climateName + `.{0,8}` + runWord}},
				"fan", 100, 170, 80, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "hvac_power", Label: "Potenza climatizzazione", LabelEN: "Climate power", Kinds: []Kind{Analog},
				Patterns: []string{climateName + `.{0,8}` + powerWord}, Units: []string{"kW", "W"}},
				"value", 80, 90, 120, 56, val),
			w(&Role{ID: "air_run", Label: "Aria in marcia", LabelEN: "Air supply running", Kinds: []Kind{Binary, MultiState},
				Patterns: []string{airName + `.{0,14}` + runWord}},
				"fan", 400, 170, 80, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "air_power", Label: "Potenza aria", LabelEN: "Air supply power", Kinds: []Kind{Analog},
				Patterns: []string{airName + `.{0,14}` + powerWord}, Units: []string{"kW", "W"}},
				"value", 380, 90, 120, 56, val),
			w(&Role{ID: "elec_run", Label: "Alimentazione elettrica attiva", LabelEN: "Power supply on", Kinds: []Kind{Binary, MultiState},
				Patterns: []string{supplyName + `.{0,8}` + runWord}},
				"indicator", 750, 180, 60, 60, map[string]interface{}{"colorOn": "#22c55e", "colorOff": "#64748b"}),
			w(&Role{ID: "elec_power", Label: "Potenza alimentazione elettrica", LabelEN: "Power supply load", Kinds: []Kind{Analog},
				Patterns: []string{supplyName + `.{0,8}` + powerWord}, Units: []string{"kW", "W"}},
				"value", 720, 90, 120, 56, val),
			w(&Role{ID: "available", Label: "Postazione disponibile", LabelEN: "Bay available", Kinds: []Kind{Binary},
				Patterns: []string{`(avail|dispon|ready|pront[oa])`}},
				"indicator", 940, 300, 80, 70, map[string]interface{}{"colorOn": "#22c55e", "colorOff": "#ef4444"}),
		},
	}
}

const lightName = `(light|luc[ei]` + wordEnd + `|illumin|circuit)`

func lightingCircuit() Template {
	return Template{
		ID: "lighting_circuit", Name: "Circuito di illuminazione", NameEN: "Lighting circuit",
		Description: "Stato del circuito, livello di luminosità, lampade guaste: in sola lettura",
		CanvasW:     960, CanvasH: 360,
		Static: []Static{
			{Widget: "label", Label: "Illuminazione", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
		},
		Roles: []Role{
			w(&Role{ID: "state", Label: "Stato circuito", LabelEN: "Circuit state", Kinds: []Kind{MultiState, Binary, Analog}, Required: true,
				Patterns: []string{lightName + `.{0,10}(stat[eou]|on` + end + `|acces)`, `stat[eou][a-z]*.{0,4}` + lightName}},
				"lighting", 80, 120, 120, 120, nil),
			w(&Role{ID: "step", Label: "Livello di luminosità", LabelEN: "Brightness level", Kinds: []Kind{Analog, MultiState},
				Patterns: []string{`(step|gradin|bright|luminos|dimm)`}},
				"value", 300, 120, 120, 56, map[string]interface{}{"decimals": 0}),
			w(&Role{ID: "lamps_failed", Label: "Lampade guaste", LabelEN: "Failed lamps", Kinds: []Kind{Analog},
				Patterns: []string{`lamp.{0,6}(fail|gua|fault)`, `(fail|gua|fault)[a-z]*.{0,4}lamp`}},
				"value", 460, 120, 120, 56, map[string]interface{}{"decimals": 0}),
		},
	}
}

const conveyorName = `(` + sep + `linea?|convey|convogl|nastr|belt|rullier|trasport)`

func conveyorLine() Template {
	return Template{
		ID: "conveyor_line", Name: "Linea di trasporto", NameEN: "Conveyor line",
		Description: "Stato della linea, pezzi all'ora, inceppamenti: in sola lettura",
		CanvasW:     960, CanvasH: 360,
		Static: []Static{
			{Widget: "label", Label: "Linea di trasporto", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 24, "color": "#e2e8f0"}},
		},
		Roles: []Role{
			w(&Role{ID: "state", Label: "Stato linea", LabelEN: "Line state", Kinds: []Kind{MultiState, Binary, Analog}, Required: true,
				Patterns: []string{conveyorName + `.{0,10}(stat[eou]|run|marcia)`, `stat[eou][a-z]*.{0,4}` + conveyorName}},
				"conveyor", 80, 140, 300, 80, map[string]interface{}{"warnValues": []int{2}, "faultValues": []int{3}}),
			w(&Role{ID: "rate", Label: "Pezzi all'ora", LabelEN: "Items per hour", Kinds: []Kind{Analog},
				Patterns: []string{`(through.?put|cadenza|rate` + end + `)`, `(coll[io]|pacchi|pezzi|items?|parcels?|pallets?|pcs|pz).{0,5}[^a-z](h|hour|ora)` + end}},
				"value", 460, 140, 140, 56, map[string]interface{}{"decimals": 0}),
			w(&Role{ID: "jam", Label: "Inceppamento", LabelEN: "Jam", Kinds: []Kind{Binary},
				Patterns: []string{`(jam|incepp|block|blocc)`}},
				"indicator", 660, 140, 70, 70, map[string]interface{}{"colorOn": "#ef4444", "colorOff": "#22c55e"}),
		},
	}
}
