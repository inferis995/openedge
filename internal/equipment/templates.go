// Package equipment knows the equipment of a building's plant — air handling
// units, chillers, pumps, electrical panels, fire zones, generators — as
// templates: the roles a unit's points play (supply temperature, supply fan,
// filter alarm…), how to recognize each among a unit's tags, and where each
// goes on a synoptic. Given the tags of one unit it proposes which tag plays
// which role, and draws the unit's synoptic from that.
//
// Recognition reads names: Siemens Desigo's abbreviations (TSu, TRa, FanSu,
// Flt…), the Italian and English words a site uses, the unit and the kind of
// value. It proposes; the person confirms or corrects before anything is
// made.
package equipment

// A synoptic colours what runs, what stands still and its readings by itself
// (services/web-ui/src/components/synoptics/plantColors.ts). A template says a
// colour only where the lamp or the pipe means something of its own.
const (
	faultColor    = "#D82018" // a lamp that lights up for a fault or an alarm
	severeColor   = "#D57113"
	warningColor  = "#F09800"
	excludedColor = "#54626A"
	hotColor      = "#B5574A"
	coldColor     = "#3E7CB1"
)

// Kind is what kind of value a role takes.
type Kind string

// Kinds of value, from the tag's data type.
const (
	Analog     Kind = "analog"     // REAL, INT
	Binary     Kind = "binary"     // BOOL
	MultiState Kind = "multistate" // DINT with state texts
)

// Role is one point of a unit.
type Role struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"` // Italian, as an operator reads it
	LabelEN  string   `json:"label_en"`
	Patterns []string `json:"-"` // case-insensitive regular expressions on the tag's name
	Units    []string `json:"-"` // display units that confirm it (°C, %, kW…)
	Kinds    []Kind   `json:"kinds"`
	Required bool     `json:"required"`
	// On the synoptic: the widget, its place and size on the template's
	// canvas, and its configuration.
	Widget string                 `json:"widget"`
	X, Y   int                    `json:"-"`
	W, H   int                    `json:"-"`
	Config map[string]interface{} `json:"-"`
	// Commandable roles get a setpoint or button; on BACnet the platform
	// still decides whether the point may be commanded.
	Command bool `json:"command,omitempty"`
}

// Static is a drawing a template carries whatever the tags: ducts, titles.
type Static struct {
	Widget string
	Label  string
	X, Y   int
	W, H   int
	Config map[string]interface{}
}

// Template is a kind of equipment.
type Template struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	NameEN      string `json:"name_en"`
	Description string `json:"description"`
	// Pack is the vertical pack the template belongs to: "" for the
	// building templates (Edifici/BMS), water, renewables (Utility).
	Pack    string   `json:"pack,omitempty"`
	Roles   []Role   `json:"roles"`
	Static  []Static `json:"-"`
	CanvasW int      `json:"-"`
	CanvasH int      `json:"-"`
}

// Recurring name fragments. Desigo writes points as Plant'Part'Point
// (AHU01'TSu); other sites use underscores, dots or spaces. The patterns are
// matched against the name with those separators reduced to one form.
const (
	sep = `(^|[^a-z0-9])`
	end = `([^a-z0-9]|$)`
)

func w(r *Role, widget string, x, y, wd, h int, cfg map[string]interface{}) Role {
	r.Widget, r.X, r.Y, r.W, r.H, r.Config = widget, x, y, wd, h, cfg
	return *r
}

// Templates are the equipment OpenEdge knows.
var Templates = []Template{
	ahu(), chiller(), pump(), panel(), fireZone(), genset(),
	well(), tank(), pumpingStation(), treatmentPlant(), meteoStation(),
}

// Find returns a template by id.
func Find(id string) (Template, bool) {
	for i := range Templates {
		if Templates[i].ID == id {
			return Templates[i], true
		}
	}
	return Template{}, false
}

func ahu() Template {
	val := map[string]interface{}{"decimals": 1}
	return Template{
		ID: "ahu", Name: "Unità trattamento aria (UTA)", NameEN: "Air handling unit",
		Description: "Mandata e ripresa, serrande, filtro, recuperatore, batterie, umidificatore, ventilatori",
		CanvasW:     1280, CanvasH: 640,
		Static: []Static{
			{Widget: "label", Label: "UTA", X: 40, Y: 24, W: 600, H: 40, Config: map[string]interface{}{"fontSize": 26, "bold": true, "textAlign": "left"}},
			{Widget: "duct", Label: "Mandata", X: 40, Y: 200, W: 1000, H: 44, Config: map[string]interface{}{"ductType": "supply"}},
			{Widget: "duct", Label: "Ripresa", X: 40, Y: 440, W: 1000, H: 44, Config: map[string]interface{}{"ductType": "extract", "flowDirection": "left"}},
		},
		Roles: []Role{
			w(&Role{ID: "outdoor_temp", Label: "Temperatura esterna", LabelEN: "Outdoor temperature", Kinds: []Kind{Analog},
				Patterns: []string{sep + `(toa|tout|test|toutd)` + end, `outdoor.?(air.?)?temp`, `temp.*(estern|outdoor)`, sep + `oat` + end}, Units: []string{"°C"}},
				"value", 40, 110, 120, 56, val),
			w(&Role{ID: "outdoor_damper", Label: "Serranda aria esterna", LabelEN: "Outdoor air damper", Kinds: []Kind{Analog, Binary},
				Patterns: []string{`(dmp|damper|serr).{0,4}(oa|out|est|ext)`, `(oa|out|est|ext).{0,4}(dmp|damper|serr)`}, Units: []string{"%"}},
				"damper", 70, 180, 70, 84, map[string]interface{}{"showPosition": true}),
			w(&Role{ID: "filter", Label: "Filtro sporco", LabelEN: "Filter dirty", Kinds: []Kind{Binary, Analog},
				Patterns: []string{sep + `(flt|filt|filter|filtro)`, `dp.?(flt|filt)`}},
				"filter", 180, 176, 50, 92, nil),
			w(&Role{ID: "heat_recovery", Label: "Recuperatore", LabelEN: "Heat recovery", Kinds: []Kind{Binary, Analog},
				Patterns: []string{`(hrec|recup|hru|wheel|ruota)`}},
				"recovery", 260, 182, 80, 80, nil),
			w(&Role{ID: "heating_valve", Label: "Valvola batteria calda", LabelEN: "Heating coil valve", Kinds: []Kind{Analog, Binary},
				Patterns: []string{`(vlv|valv|y).{0,4}(hcl|heat|risc|cald|hc)` + end, `(heat|risc|cald).{0,6}(vlv|valv|valve)`, `batt.{0,6}cald`}, Units: []string{"%"}},
				"coil", 380, 176, 60, 92, map[string]interface{}{"coilType": "heating", "showPosition": true}),
			w(&Role{ID: "cooling_valve", Label: "Valvola batteria fredda", LabelEN: "Cooling coil valve", Kinds: []Kind{Analog, Binary},
				Patterns: []string{`(vlv|valv|y).{0,4}(ccl|cool|raff|fred|cc)` + end, `(cool|raff|fred).{0,6}(vlv|valv|valve)`, `batt.{0,6}fred`}, Units: []string{"%"}},
				"coil", 470, 176, 60, 92, map[string]interface{}{"coilType": "cooling", "showPosition": true}),
			w(&Role{ID: "humidifier", Label: "Umidificatore", LabelEN: "Humidifier", Kinds: []Kind{Binary, Analog},
				Patterns: []string{`(humidif|umidif|hmd)`}},
				"humidifier", 560, 176, 60, 92, nil),
			w(&Role{ID: "supply_fan", Label: "Ventilatore mandata", LabelEN: "Supply fan", Kinds: []Kind{Binary, MultiState}, Required: true,
				Patterns: []string{`(fan|vent).{0,3}(su|mand|sup|sf)`, sep + `sf` + end, `supply.?fan`, `vent(ilatore)?.{0,3}mand`}},
				"fan", 660, 172, 80, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "supply_temp", Label: "Temperatura mandata", LabelEN: "Supply air temperature", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{sep + `(tsu|tmand|tsa|sat)` + end, `supply.?(air.?)?temp`, `temp.*mand`, sep + `t.?mand`}, Units: []string{"°C"}},
				"value", 780, 110, 130, 56, val),
			w(&Role{ID: "supply_hum", Label: "Umidità mandata", LabelEN: "Supply air humidity", Kinds: []Kind{Analog},
				Patterns: []string{sep + `(husu|umand|hsu|rhsu)` + end, `supply.?(air.?)?hum`, `umid.*mand`}, Units: []string{"%RH", "%"}},
				"value", 930, 110, 120, 56, val),
			w(&Role{ID: "supply_temp_sp", Label: "Setpoint mandata", LabelEN: "Supply temperature setpoint", Kinds: []Kind{Analog}, Command: true,
				Patterns: []string{sep + `(tsusp|tsu.?sp|tmand.?sp|sat.?sp)` + end, `supply.?temp.?s(e)?tp`, `setp.*mand`}, Units: []string{"°C"}},
				"setpoint", 1080, 190, 130, 72, map[string]interface{}{"confirmWrite": true, "decimals": 1}),
			w(&Role{ID: "return_temp", Label: "Temperatura ripresa", LabelEN: "Return air temperature", Kinds: []Kind{Analog},
				Patterns: []string{sep + `(tra|trip|tret|rat)` + end, `return.?(air.?)?temp`, `temp.*rip`}, Units: []string{"°C"}},
				"value", 780, 350, 130, 56, val),
			w(&Role{ID: "return_hum", Label: "Umidità ripresa", LabelEN: "Return air humidity", Kinds: []Kind{Analog},
				Patterns: []string{sep + `(hura|urip|hra|rhra)` + end, `return.?(air.?)?hum`, `umid.*rip`}, Units: []string{"%RH", "%"}},
				"value", 930, 350, 120, 56, val),
			w(&Role{ID: "return_fan", Label: "Ventilatore ripresa", LabelEN: "Return fan", Kinds: []Kind{Binary, MultiState},
				Patterns: []string{`(fan|vent).{0,3}(ra|rip|ex|ret|rf|eh)` + end, sep + `rf` + end, `(return|exhaust|extract).?fan`, `vent(ilatore)?.{0,3}rip`}},
				"fan", 660, 412, 80, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "mode", Label: "Modo di funzionamento", LabelEN: "Operating mode", Kinds: []Kind{MultiState, Analog},
				Patterns: []string{`(opmod|op.?mode|oper.*mod|modo|plant.?mode)`}},
				"value", 1080, 100, 150, 56, nil),
			w(&Role{ID: "fault", Label: "Allarme cumulativo", LabelEN: "Common alarm", Kinds: []Kind{Binary},
				Patterns: []string{`(alm|alarm|allarm|fault|guast|trip)`}},
				"indicator", 1100, 300, 80, 70, map[string]interface{}{"colorOn": faultColor}),
		},
	}
}

func chiller() Template {
	val := map[string]interface{}{"decimals": 1}
	return Template{
		ID: "chiller", Name: "Gruppo frigo (chiller)", NameEN: "Chiller",
		Description: "Marcia, temperature acqua refrigerata, carico, setpoint, allarme",
		CanvasW:     1280, CanvasH: 520,
		Static: []Static{
			{Widget: "label", Label: "Gruppo frigo", X: 40, Y: 24, W: 600, H: 40, Config: map[string]interface{}{"fontSize": 26, "bold": true, "textAlign": "left"}},
			{Widget: "pipe", X: 380, Y: 200, W: 420, H: 14, Config: map[string]interface{}{"color": coldColor}},
			{Widget: "pipe", X: 380, Y: 320, W: 420, H: 14, Config: map[string]interface{}{"color": hotColor}},
		},
		Roles: []Role{
			w(&Role{ID: "run", Label: "Marcia", LabelEN: "Running", Kinds: []Kind{Binary, MultiState}, Required: true,
				Patterns: []string{`(run|marcia|oper|status|stato|onoff|on.?off|fb)` + end}},
				"chiller", 200, 200, 160, 130, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "chw_supply_temp", Label: "Temperatura mandata acqua", LabelEN: "Chilled water supply", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(chw.?s|chwst|tsu|tmand|leaving|lwt|t.?out|uscita|mand)`}, Units: []string{"°C"}},
				"value", 820, 180, 140, 56, val),
			w(&Role{ID: "chw_return_temp", Label: "Temperatura ritorno acqua", LabelEN: "Chilled water return", Kinds: []Kind{Analog},
				Patterns: []string{`(chw.?r|chwrt|tra|trit|entering|ewt|t.?in|ingresso|rit)`}, Units: []string{"°C"}},
				"value", 820, 300, 140, 56, val),
			w(&Role{ID: "setpoint", Label: "Setpoint acqua", LabelEN: "Water setpoint", Kinds: []Kind{Analog}, Command: true,
				Patterns: []string{`(sp|setp|setpoint)`}, Units: []string{"°C"}},
				"setpoint", 1000, 180, 130, 72, map[string]interface{}{"confirmWrite": true, "decimals": 1}),
			w(&Role{ID: "load", Label: "Carico", LabelEN: "Load", Kinds: []Kind{Analog},
				Patterns: []string{`(load|carico|capac|cap)`}, Units: []string{"%"}},
				"bargraph", 200, 360, 160, 30, map[string]interface{}{"min": 0, "max": 100, "showBarValue": true}),
			w(&Role{ID: "fault", Label: "Allarme", LabelEN: "Alarm", Kinds: []Kind{Binary},
				Patterns: []string{`(alm|alarm|allarm|fault|guast|trip|blocc)`}},
				"indicator", 1000, 300, 80, 70, map[string]interface{}{"colorOn": faultColor}),
		},
	}
}

func pump() Template {
	return Template{
		ID: "pump", Name: "Pompa", NameEN: "Pump",
		Description: "Marcia, comando, velocità, pressione differenziale, guasto",
		CanvasW:     960, CanvasH: 420,
		Static: []Static{
			{Widget: "label", Label: "Pompa", X: 40, Y: 24, W: 500, H: 40, Config: map[string]interface{}{"fontSize": 26, "bold": true, "textAlign": "left"}},
			{Widget: "pipe", X: 40, Y: 203, W: 640, H: 14},
		},
		Roles: []Role{
			w(&Role{ID: "run", Label: "Marcia", LabelEN: "Running", Kinds: []Kind{Binary, MultiState}, Required: true,
				Patterns: []string{`(run|marcia|fb|feedback|status|stato)` + end, `(pmp|pump|pompa)`}},
				"pump", 300, 160, 100, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "command", Label: "Comando", LabelEN: "Command", Kinds: []Kind{Binary}, Command: true,
				Patterns: []string{`(cmd|command|comando|start|enable|abil)`}},
				"button", 720, 100, 110, 46, nil),
			w(&Role{ID: "speed", Label: "Velocità", LabelEN: "Speed", Kinds: []Kind{Analog},
				Patterns: []string{`(spd|speed|veloc|freq|hz|vfd|inverter)`}, Units: []string{"%", "Hz", "rpm"}},
				"gauge", 450, 120, 120, 120, map[string]interface{}{"min": 0, "max": 100}),
			w(&Role{ID: "dp", Label: "Pressione differenziale", LabelEN: "Differential pressure", Kinds: []Kind{Analog},
				Patterns: []string{`(dp|diff|press|pdiff)`}, Units: []string{"bar", "kPa", "Pa", "mbar"}},
				"value", 720, 200, 130, 56, map[string]interface{}{"decimals": 2}),
			w(&Role{ID: "fault", Label: "Guasto", LabelEN: "Fault", Kinds: []Kind{Binary},
				Patterns: []string{`(alm|alarm|allarm|fault|guast|trip|blocc)`}},
				"indicator", 720, 290, 80, 70, map[string]interface{}{"colorOn": faultColor}),
		},
	}
}

func panel() Template {
	val := func(d int) map[string]interface{} { return map[string]interface{}{"decimals": d} }
	return Template{
		ID: "panel", Name: "Quadro elettrico / multimetro", NameEN: "Electrical panel / power meter",
		Description: "Tensioni, correnti, potenze, energia, fattore di potenza, frequenza",
		CanvasW:     1100, CanvasH: 460,
		Static: []Static{
			{Widget: "label", Label: "Quadro elettrico", X: 40, Y: 24, W: 600, H: 40, Config: map[string]interface{}{"fontSize": 26, "bold": true, "textAlign": "left"}},
		},
		Roles: []Role{
			w(&Role{ID: "voltage", Label: "Tensione", LabelEN: "Voltage", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(volt|tens|u.?l|v.?l|uln|ull|vln|vll)`}, Units: []string{"V", "kV"}},
				"value", 40, 100, 150, 60, val(0)),
			w(&Role{ID: "current", Label: "Corrente", LabelEN: "Current", Kinds: []Kind{Analog},
				Patterns: []string{`(curr|corr|amp|i.?l)`}, Units: []string{"A"}},
				"value", 220, 100, 150, 60, val(1)),
			w(&Role{ID: "power", Label: "Potenza attiva", LabelEN: "Active power", Kinds: []Kind{Analog}, Required: true,
				Patterns: []string{`(pwr|power|poten|kw)` + end, `act.?pow`}, Units: []string{"kW", "W", "MW"}},
				"gauge", 420, 90, 150, 150, map[string]interface{}{"min": 0, "max": 100}),
			w(&Role{ID: "energy", Label: "Energia", LabelEN: "Energy", Kinds: []Kind{Analog},
				Patterns: []string{`(energ|kwh|consum|meter)`}, Units: []string{"kWh", "MWh", "Wh"}},
				"value", 620, 100, 180, 60, val(0)),
			w(&Role{ID: "pf", Label: "Fattore di potenza", LabelEN: "Power factor", Kinds: []Kind{Analog},
				Patterns: []string{`(pf|cos.?phi|cosfi|fattore)`}, Units: []string{"cos φ"}},
				"value", 40, 200, 150, 60, val(2)),
			w(&Role{ID: "frequency", Label: "Frequenza", LabelEN: "Frequency", Kinds: []Kind{Analog},
				Patterns: []string{`(freq|hz)`}, Units: []string{"Hz"}},
				"value", 220, 200, 150, 60, val(2)),
			w(&Role{ID: "breaker", Label: "Interruttore", LabelEN: "Breaker", Kinds: []Kind{Binary, MultiState},
				Patterns: []string{`(brk|breaker|interr|cb|sezion)`}},
				"indicator", 620, 200, 90, 70, nil),
		},
	}
}

// fireZone is read only: a supervisor never commands a fire system. No role
// is commandable, and the widgets are indicators.
func fireZone() Template {
	ind := func(on string) map[string]interface{} {
		return map[string]interface{}{"colorOn": on}
	}
	return Template{
		ID: "fire_zone", Name: "Zona antincendio (sola lettura)", NameEN: "Fire zone (read only)",
		Description: "Allarme, preallarme, guasto, esclusione: solo visualizzazione",
		CanvasW:     900, CanvasH: 360,
		Static: []Static{
			{Widget: "label", Label: "Zona antincendio, sola lettura", X: 40, Y: 24, W: 700, H: 40, Config: map[string]interface{}{"fontSize": 26, "bold": true, "textAlign": "left"}},
		},
		Roles: []Role{
			w(&Role{ID: "alarm", Label: "Allarme incendio", LabelEN: "Fire alarm", Kinds: []Kind{Binary, MultiState}, Required: true,
				Patterns: []string{`(fire|incend|alarm|allarm)` + end, `fire.?alarm`}},
				"indicator", 60, 120, 120, 110, ind(faultColor)),
			w(&Role{ID: "prealarm", Label: "Preallarme", LabelEN: "Pre-alarm", Kinds: []Kind{Binary},
				Patterns: []string{`(pre.?al|preallarm)`}},
				"indicator", 240, 120, 120, 110, ind(severeColor)),
			w(&Role{ID: "fault", Label: "Guasto", LabelEN: "Fault", Kinds: []Kind{Binary},
				Patterns: []string{`(fault|guast|trouble)`}},
				"indicator", 420, 120, 120, 110, ind(warningColor)),
			w(&Role{ID: "disabled", Label: "Esclusa", LabelEN: "Disabled", Kinds: []Kind{Binary},
				Patterns: []string{`(disab|esclu|isolat|off.?line|inhib)`}},
				"indicator", 600, 120, 120, 110, ind(excludedColor)),
		},
	}
}

func genset() Template {
	return Template{
		ID: "genset", Name: "Gruppo elettrogeno / UPS", NameEN: "Generator / UPS",
		Description: "Marcia, rete presente, carburante, batteria, by-pass, allarme",
		CanvasW:     1000, CanvasH: 420,
		Static: []Static{
			{Widget: "label", Label: "Gruppo elettrogeno / UPS", X: 40, Y: 24, W: 700, H: 40, Config: map[string]interface{}{"fontSize": 26, "bold": true, "textAlign": "left"}},
		},
		Roles: []Role{
			w(&Role{ID: "run", Label: "In marcia", LabelEN: "Running", Kinds: []Kind{Binary, MultiState}, Required: true,
				Patterns: []string{`(run|marcia|gen.?on|engine)` + end}},
				"motor", 60, 110, 120, 100, map[string]interface{}{"showStatus": true}),
			w(&Role{ID: "mains", Label: "Rete presente", LabelEN: "Mains present", Kinds: []Kind{Binary},
				Patterns: []string{`(mains|rete|utility|grid)`}},
				"indicator", 240, 120, 100, 80, nil),
			w(&Role{ID: "fuel", Label: "Livello carburante", LabelEN: "Fuel level", Kinds: []Kind{Analog},
				Patterns: []string{`(fuel|carbur|gasol|diesel|tank)`}, Units: []string{"%", "l"}},
				"tank", 400, 90, 90, 150, map[string]interface{}{"min": 0, "max": 100, "showPercentage": true}),
			w(&Role{ID: "battery", Label: "Batteria", LabelEN: "Battery", Kinds: []Kind{Analog},
				Patterns: []string{`(batt|soc|charge|carica)`}, Units: []string{"%", "V"}},
				"bargraph", 540, 140, 160, 30, map[string]interface{}{"min": 0, "max": 100, "showBarValue": true}),
			w(&Role{ID: "bypass", Label: "By-pass", LabelEN: "Bypass", Kinds: []Kind{Binary},
				Patterns: []string{`(bypass|by.?pass)`}},
				"indicator", 760, 120, 100, 80, map[string]interface{}{"colorOn": severeColor}),
			w(&Role{ID: "fault", Label: "Allarme", LabelEN: "Alarm", Kinds: []Kind{Binary},
				Patterns: []string{`(alm|alarm|allarm|fault|guast|trip)`}},
				"indicator", 760, 240, 100, 80, map[string]interface{}{"colorOn": faultColor}),
		},
	}
}
