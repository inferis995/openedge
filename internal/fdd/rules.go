package fdd

import (
	"fmt"
	"strings"
)

// The rule library. Each rule is a condition of the rules engine written
// from the unit's bindings; window parameters are in seconds, the
// persistence (for_s) is the rule's `for`.
//
// The conditions are written to stay quiet in normal operation: a coil that
// does not move the supply temperature is a fault only when the supply is
// also away from its setpoint; a frozen sensor is a fault only when what
// should move it (a valve, the outdoor air) moved.

func param(key string, def float64, unit, it, en string) Param {
	return Param{Key: key, Default: def, Unit: unit, It: it, En: en}
}

var (
	pWindow = func(def float64) Param {
		return param("window_s", def, "s", "Finestra di osservazione", "Observation window")
	}
	pDev = func(def float64) Param {
		return param("dev", def, "°C", "Scostamento ammesso", "Allowed deviation")
	}
)

var library = []Rule{
	{
		Key: "ahu_heating_valve_no_effect", Templates: []string{TplAHU}, Severity: "warning", ForS: 900,
		NameIt: "Valvola caldo aperta senza effetto", NameEn: "Heating valve open without effect",
		DescIt:   "La valvola della batteria calda è aperta oltre la soglia, la mandata resta sotto il setpoint e non si muove.",
		DescEn:   "The heating coil valve is open past the threshold, the supply stays below its setpoint and does not move.",
		ActionIt: "Verificare l'attuatore e la valvola (bloccata chiusa?), la pompa e la temperatura dell'acqua calda.",
		ActionEn: "Check the actuator and the valve (stuck closed?), the pump and the hot water temperature.",
		Params: []Param{param("valve_min", 80, "%", "Apertura minima della valvola", "Minimum valve opening"), pDev(2),
			param("band", 1, "°C", "Variazione massima della mandata", "Maximum supply change"), pWindow(900)},
		Roles: []string{"supply_fan", "heating_valve", "supply_temp", "supply_temp_sp"},
		Waste: Waste{Nominal: 0.10},
		build: func(b *builder) (string, []string) {
			w := b.win("window_s")
			ts, sp := b.t("supply_temp"), b.t("supply_temp_sp")
			cond := fmt.Sprintf("min(%s, %s) >= %s && %s < %s - %s && %s < %s", b.t("heating_valve"), w, b.p("valve_min"),
				ts, sp, b.p("dev"), b.spread("supply_temp", w), b.p("band"))
			return b.withFan(cond, "supply_fan"), nil
		},
	},
	{
		Key: "ahu_cooling_valve_no_effect", Templates: []string{TplAHU}, Severity: "warning", ForS: 900,
		NameIt: "Valvola freddo aperta senza effetto", NameEn: "Cooling valve open without effect",
		DescIt:   "La valvola della batteria fredda è aperta oltre la soglia, la mandata resta sopra il setpoint e non si muove.",
		DescEn:   "The cooling coil valve is open past the threshold, the supply stays above its setpoint and does not move.",
		ActionIt: "Verificare l'attuatore e la valvola (bloccata chiusa?), la pompa e l'acqua refrigerata.",
		ActionEn: "Check the actuator and the valve (stuck closed?), the pump and the chilled water.",
		Params: []Param{param("valve_min", 80, "%", "Apertura minima della valvola", "Minimum valve opening"), pDev(2),
			param("band", 1, "°C", "Variazione massima della mandata", "Maximum supply change"), pWindow(900)},
		Roles: []string{"supply_fan", "cooling_valve", "supply_temp", "supply_temp_sp"},
		Waste: Waste{Nominal: 0.10},
		build: func(b *builder) (string, []string) {
			w := b.win("window_s")
			ts, sp := b.t("supply_temp"), b.t("supply_temp_sp")
			cond := fmt.Sprintf("min(%s, %s) >= %s && %s > %s + %s && %s < %s", b.t("cooling_valve"), w, b.p("valve_min"),
				ts, sp, b.p("dev"), b.spread("supply_temp", w), b.p("band"))
			return b.withFan(cond, "supply_fan"), nil
		},
	},
	{
		Key: "simultaneous_heat_cool", Templates: []string{TplAHU, TplFCU}, Severity: "critical", ForS: 600,
		NameIt: "Riscaldamento e raffreddamento simultanei", NameEn: "Simultaneous heating and cooling",
		DescIt:   "Le valvole caldo e freddo dello stesso apparecchio sono aperte insieme.",
		DescEn:   "The heating and the cooling valves of the same unit are open together.",
		ActionIt: "Verificare la sequenza di regolazione (banda morta tra caldo e freddo), i setpoint e le valvole che trafilano.",
		ActionEn: "Check the control sequence (dead band between heating and cooling), the setpoints and leaking valves.",
		Params:   []Param{param("threshold", 10, "%", "Apertura oltre la quale una valvola è aperta", "Opening above which a valve is open")},
		Roles:    []string{"supply_fan|fan", "heating_valve", "cooling_valve"},
		Waste:    Waste{Nominal: 0.30},
		build: func(b *builder) (string, []string) {
			cond := fmt.Sprintf("%s > %s && %s > %s", b.t("heating_valve"), b.p("threshold"), b.t("cooling_valve"), b.p("threshold"))
			return b.withFan(cond, "supply_fan", "fan"), nil
		},
	},
	{
		Key: "ahu_economizer_fault", Templates: []string{TplAHU}, Severity: "warning", ForS: 1200,
		NameIt: "Economizzatore fuori controllo", NameEn: "Economizer fault",
		DescIt:   "La temperatura dell'aria miscelata non è quella che la posizione della serranda esterna dà fra aria esterna e di ripresa.",
		DescEn:   "The mixed air temperature is not what the outdoor damper position gives between outdoor and return air.",
		ActionIt: "Verificare le serrande (bloccate, tiranteria), l'attuatore e la sonda dell'aria miscelata.",
		ActionEn: "Check the dampers (stuck, linkage), the actuator and the mixed air sensor.",
		Params: []Param{param("tolerance", 2.5, "°C", "Tolleranza sull'aria miscelata", "Mixed air tolerance"),
			param("min_spread", 4, "°C", "Differenza minima esterna-ripresa", "Minimum outdoor-return difference")},
		Roles: []string{"supply_fan", "outdoor_damper", "outdoor_temp", "return_temp", "mixed_temp"},
		Waste: Waste{Nominal: 0.20},
		build: func(b *builder) (string, []string) {
			ta, tr, tm, d := b.t("outdoor_temp"), b.t("return_temp"), b.t("mixed_temp"), b.t("outdoor_damper")
			cond := fmt.Sprintf("abs(%s - %s) >= %s && abs(%s - (%s + %s / 100 * (%s - %s))) > %s",
				ta, tr, b.p("min_spread"), tm, tr, d, ta, tr, b.p("tolerance"))
			return b.withFan(cond, "supply_fan"), nil
		},
	},
	{
		Key: "damper_stuck", Templates: []string{TplAHU, TplVAV}, Severity: "warning", ForS: 900,
		NameIt: "Serranda bloccata", NameEn: "Damper stuck",
		DescIt:   "La posizione letta della serranda non segue il comando.",
		DescEn:   "The damper's read position does not follow its command.",
		ActionIt: "Verificare l'attuatore della serranda, la tiranteria e l'alimentazione.",
		ActionEn: "Check the damper actuator, the linkage and the power supply.",
		Params:   []Param{param("dev", 15, "%", "Scarto ammesso fra comando e posizione", "Allowed command-position gap")},
		Roles:    []string{"outdoor_damper|damper", "outdoor_damper_fb|damper_fb"},
		Waste:    Waste{Nominal: 0.10},
		build: func(b *builder) (string, []string) {
			cmd, fb := "outdoor_damper", "outdoor_damper_fb"
			if b.template == TplVAV {
				cmd, fb = "damper", "damper_fb"
			}
			return fmt.Sprintf("abs(%s - %s) > %s", b.t(cmd), b.t(fb), b.p("dev")), nil
		},
	},
	{
		Key: "fan_outside_schedule", Templates: []string{TplAHU, TplFCU}, Severity: "warning", ForS: 1800,
		NameIt: "Ventilatore acceso fuori orario", NameEn: "Fan running outside its schedule",
		DescIt:   "Il ventilatore è in marcia mentre il programma orario (BACnet) dice non occupato.",
		DescEn:   "The fan runs while the (BACnet) schedule says unoccupied.",
		ActionIt: "Verificare il comando manuale o la forzatura del ventilatore, il programma orario e il calendario delle festività.",
		ActionEn: "Check for a manual command or override of the fan, the schedule and the holiday calendar.",
		Roles:    []string{"supply_fan|fan", "occupancy"},
		Waste:    Waste{Fan: 1.0, Nominal: 0.20},
		build: func(b *builder) (string, []string) {
			fan := b.first("supply_fan", "fan")
			if fan == "" {
				return "", nil
			}
			return fmt.Sprintf("%s && %s < 0.5", b.on(fan), b.t("occupancy")), nil
		},
	},
	{
		Key: "ahu_supply_temp_deviation", Templates: []string{TplAHU}, Severity: "warning", ForS: 1200,
		NameIt: "Temperatura di mandata lontana dal setpoint", NameEn: "Supply temperature away from setpoint",
		DescIt:   "Con il ventilatore in marcia la temperatura di mandata resta lontana dal setpoint.",
		DescEn:   "With the fan running the supply temperature stays away from its setpoint.",
		ActionIt: "Verificare la regolazione (parametri PID), le batterie, le valvole e la sonda di mandata.",
		ActionEn: "Check the control loop (PID tuning), the coils, the valves and the supply sensor.",
		Params:   []Param{pDev(3)},
		Roles:    []string{"supply_fan", "supply_temp", "supply_temp_sp"},
		Waste:    Waste{Nominal: 0.05},
		build: func(b *builder) (string, []string) {
			cond := fmt.Sprintf("abs(%s - %s) > %s", b.t("supply_temp"), b.t("supply_temp_sp"), b.p("dev"))
			return b.withFan(cond, "supply_fan"), nil
		},
	},
	{
		Key: "ahu_filter_dp_high", Templates: []string{TplAHU}, Severity: "warning", ForS: 600,
		NameIt: "Filtro intasato", NameEn: "Filter clogged",
		DescIt:   "La pressione differenziale sul filtro supera il massimo (o il pressostato del filtro è scattato).",
		DescEn:   "The filter's differential pressure is over its maximum (or the filter switch tripped).",
		ActionIt: "Sostituire o pulire il filtro; verificare il pressostato.",
		ActionEn: "Replace or clean the filter; check the pressure switch.",
		Params:   []Param{param("dp_max", 250, "Pa", "Pressione differenziale massima", "Maximum differential pressure")},
		Roles:    []string{"supply_fan", "filter_dp|filter"},
		Waste:    Waste{Fan: 0.15},
		build: func(b *builder) (string, []string) {
			var cond string
			switch {
			case b.has("filter_dp"):
				cond = fmt.Sprintf("%s > %s", b.t("filter_dp"), b.p("dp_max"))
			case b.has("filter"):
				cond = b.on("filter")
			default:
				return "", []string{"filter_dp|filter"}
			}
			return b.withFan(cond, "supply_fan"), nil
		},
	},
	{
		Key: "ahu_sensor_flatline", Templates: []string{TplAHU}, Severity: "warning", ForS: 600,
		NameIt: "Sonda di mandata bloccata", NameEn: "Supply sensor flatlined",
		DescIt:   "La temperatura di mandata non cambia mentre le valvole o l'aria esterna si muovono: la sonda è bloccata.",
		DescEn:   "The supply temperature does not change while the valves or the outdoor air move: the sensor is stuck.",
		ActionIt: "Verificare la sonda di mandata, il cablaggio e il modulo d'ingresso del controllore.",
		ActionEn: "Check the supply sensor, its wiring and the controller's input module.",
		Params: []Param{param("eps", 0.05, "°C", "Variazione sotto la quale la sonda è ferma", "Change below which the sensor is still"),
			param("valve_move", 20, "%", "Movimento significativo di una valvola", "Significant valve movement"),
			param("oat_move", 3, "°C", "Variazione significativa dell'aria esterna", "Significant outdoor change"), pWindow(7200)},
		Roles: []string{"supply_fan", "supply_temp", "heating_valve", "cooling_valve", "outdoor_temp"},
		Waste: Waste{Nominal: 0.05},
		build: func(b *builder) (string, []string) {
			w := b.win("window_s")
			var moved []string
			for _, r := range []string{"heating_valve", "cooling_valve"} {
				if b.has(r) {
					moved = append(moved, fmt.Sprintf("%s > %s", b.spread(r, w), b.p("valve_move")))
				}
			}
			if b.has("outdoor_temp") {
				moved = append(moved, fmt.Sprintf("%s > %s", b.spread("outdoor_temp", w), b.p("oat_move")))
			}
			if len(moved) == 0 {
				return "", []string{"heating_valve|cooling_valve|outdoor_temp"}
			}
			cond := fmt.Sprintf("%s < %s && (%s)", b.spread("supply_temp", w), b.p("eps"), strings.Join(moved, " || "))
			return b.withFan(cond, "supply_fan"), nil
		},
	},
	{
		Key: "sensor_out_of_range", Templates: []string{TplAHU}, Severity: "critical", ForS: 300,
		NameIt: "Sonda fuori campo", NameEn: "Sensor out of range",
		DescIt:   "Una sonda di temperatura legge fuori dal campo fisico (sonda interrotta o in corto). Una lettura di qualità cattiva non decide nulla: per quella ci sono gli allarmi di comunicazione.",
		DescEn:   "A temperature sensor reads outside its physical range (an open or shorted sensor). A reading of bad quality decides nothing: the communication alarms are for that.",
		ActionIt: "Verificare la sonda indicata nelle evidenze e il suo collegamento.",
		ActionEn: "Check the sensor named in the evidence and its connection.",
		Params: []Param{param("supply_lo", 0, "°C", "Minimo mandata", "Supply minimum"), param("supply_hi", 60, "°C", "Massimo mandata", "Supply maximum"),
			param("other_lo", -40, "°C", "Minimo altre sonde", "Other sensors minimum"), param("other_hi", 60, "°C", "Massimo altre sonde", "Other sensors maximum")},
		Roles: []string{"supply_temp", "return_temp", "outdoor_temp", "mixed_temp"},
		Waste: Waste{},
		build: func(b *builder) (string, []string) {
			oor := func(role, lo, hi string) string {
				t := b.t(role)
				return fmt.Sprintf("(%s < %s || %s > %s)", t, b.p(lo), t, b.p(hi))
			}
			parts := []string{oor("supply_temp", "supply_lo", "supply_hi")}
			for _, r := range []string{"return_temp", "outdoor_temp", "mixed_temp"} {
				if b.has(r) {
					parts = append(parts, oor(r, "other_lo", "other_hi"))
				}
			}
			return strings.Join(parts, " || "), nil
		},
	},
	{
		Key: "zone_not_reaching_setpoint", Templates: []string{TplFCU, TplVAV}, Severity: "warning", ForS: 2700,
		NameIt: "Zona lontana dal setpoint", NameEn: "Zone not reaching its setpoint",
		DescIt:   "Durante l'occupazione la temperatura della zona resta lontana dal setpoint.",
		DescEn:   "While occupied the zone temperature stays away from its setpoint.",
		ActionIt: "Verificare valvole e serrande del terminale, la portata d'aria, i carichi della zona e la sonda ambiente.",
		ActionEn: "Check the terminal's valves and damper, the airflow, the zone's loads and the room sensor.",
		Params:   []Param{pDev(1.5)},
		Roles:    []string{"zone_temp", "zone_temp_sp", "occupancy", "fan"},
		Waste:    Waste{Nominal: 0.10},
		build: func(b *builder) (string, []string) {
			cond := fmt.Sprintf("abs(%s - %s) > %s", b.t("zone_temp"), b.t("zone_temp_sp"), b.p("dev"))
			if b.has("occupancy") {
				cond = b.on("occupancy") + " && " + cond
			}
			return cond, nil
		},
	},
	{
		Key: "vav_airflow_low", Templates: []string{TplVAV}, Severity: "warning", ForS: 900,
		NameIt: "Portata VAV insufficiente", NameEn: "VAV airflow too low",
		DescIt:   "Con la serranda tutta aperta la portata resta sotto il setpoint.",
		DescEn:   "With the damper fully open the airflow stays below its setpoint.",
		ActionIt: "Verificare la pressione nel canale, la sonda di portata e la serranda.",
		ActionEn: "Check the duct static pressure, the airflow sensor and the damper.",
		Params: []Param{param("ratio", 0.7, "", "Frazione minima del setpoint", "Minimum fraction of the setpoint"),
			param("damper_min", 90, "%", "Serranda considerata tutta aperta", "Damper considered fully open")},
		Roles: []string{"damper", "airflow", "airflow_sp"},
		Waste: Waste{Nominal: 0.05},
		build: func(b *builder) (string, []string) {
			return fmt.Sprintf("%s >= %s && %s < %s * %s", b.t("damper"), b.p("damper_min"), b.t("airflow"), b.p("ratio"), b.t("airflow_sp")), nil
		},
	},
	{
		Key: "setpoint_override_unoccupied", Templates: []string{TplAHU, TplFCU, TplVAV}, Severity: "warning", ForS: 1800,
		NameIt: "Setpoint forzato fuori occupazione", NameEn: "Setpoint overridden outside occupancy",
		DescIt:   "Fuori occupazione il setpoint non segue il programma orario BACnet (o resta a un valore di comfort).",
		DescEn:   "Outside occupancy the setpoint does not follow the BACnet schedule (or stays at a comfort value).",
		ActionIt: "Rilasciare la forzatura del setpoint (priorità BACnet) e verificare il programma orario.",
		ActionEn: "Release the setpoint override (BACnet priority) and check the schedule.",
		Params: []Param{param("dev", 0.5, "°C", "Scarto dal programma", "Gap from the schedule"),
			param("unoccupied_max", 18, "°C", "Setpoint massimo fuori occupazione", "Maximum unoccupied setpoint")},
		Roles: []string{"supply_temp_sp|zone_temp_sp", "schedule_value", "occupancy"},
		Waste: Waste{Nominal: 0.15},
		build: func(b *builder) (string, []string) {
			sp := "zone_temp_sp"
			if b.template == TplAHU {
				sp = "supply_temp_sp"
			}
			switch {
			case b.has("schedule_value") && b.has("occupancy"):
				return fmt.Sprintf("%s < 0.5 && abs(%s - %s) > %s", b.t("occupancy"), b.t(sp), b.t("schedule_value"), b.p("dev")), nil
			case b.has("schedule_value"):
				return fmt.Sprintf("abs(%s - %s) > %s", b.t(sp), b.t("schedule_value"), b.p("dev")), nil
			case b.has("occupancy"):
				return fmt.Sprintf("%s < 0.5 && %s > %s", b.t("occupancy"), b.t(sp), b.p("unoccupied_max")), nil
			}
			b.t(sp)
			return "", []string{"schedule_value|occupancy"}
		},
	},
	{
		Key: "chiller_supply_deviation", Templates: []string{TplChiller}, Severity: "warning", ForS: 1800,
		NameIt: "Acqua refrigerata sopra il setpoint", NameEn: "Chilled water above setpoint",
		DescIt:   "Con il gruppo in marcia la mandata dell'acqua refrigerata resta sopra il setpoint.",
		DescEn:   "With the chiller running the chilled water supply stays above its setpoint.",
		ActionIt: "Verificare la carica del refrigerante, gli scambiatori, la portata d'acqua e i limiti di capacità.",
		ActionEn: "Check the refrigerant charge, the heat exchangers, the water flow and the capacity limits.",
		Params:   []Param{pDev(1.5)},
		Roles:    []string{"run", "chw_supply_temp", "setpoint"},
		Waste:    Waste{Nominal: 0.10},
		build: func(b *builder) (string, []string) {
			return fmt.Sprintf("%s && %s - %s > %s", b.on("run"), b.t("chw_supply_temp"), b.t("setpoint"), b.p("dev")), nil
		},
	},
	{
		Key: "chiller_low_delta_t", Templates: []string{TplChiller}, Severity: "warning", ForS: 3600,
		NameIt: "Salto termico basso (low ΔT)", NameEn: "Low delta T",
		DescIt:   "La differenza fra ritorno e mandata dell'acqua refrigerata è sotto il minimo: troppa portata per il carico.",
		DescEn:   "The chilled water return-supply difference is below the minimum: too much flow for the load.",
		ActionIt: "Verificare le valvole a tre vie e i bypass, la portata delle pompe e le batterie sporche.",
		ActionEn: "Check three-way valves and bypasses, the pumps' flow and dirty coils.",
		Params:   []Param{param("min_dt", 2.5, "°C", "Salto termico minimo", "Minimum delta T")},
		Roles:    []string{"run", "chw_supply_temp", "chw_return_temp"},
		Waste:    Waste{Nominal: 0.15},
		build: func(b *builder) (string, []string) {
			return fmt.Sprintf("%s && %s - %s < %s", b.on("run"), b.t("chw_return_temp"), b.t("chw_supply_temp"), b.p("min_dt")), nil
		},
	},
	{
		Key: "boiler_supply_deviation", Templates: []string{TplBoiler}, Severity: "warning", ForS: 1800,
		NameIt: "Acqua calda sotto il setpoint", NameEn: "Hot water below setpoint",
		DescIt:   "Con la caldaia in marcia la mandata resta sotto il setpoint.",
		DescEn:   "With the boiler running the supply stays below its setpoint.",
		ActionIt: "Verificare il bruciatore, la combustione, la portata e la sonda di mandata.",
		ActionEn: "Check the burner, the combustion, the flow and the supply sensor.",
		Params:   []Param{pDev(5)},
		Roles:    []string{"run", "hw_supply_temp", "setpoint"},
		Waste:    Waste{Nominal: 0.10},
		build: func(b *builder) (string, []string) {
			return fmt.Sprintf("%s && %s - %s > %s", b.on("run"), b.t("setpoint"), b.t("hw_supply_temp"), b.p("dev")), nil
		},
	},
	{
		Key: "boiler_warm_weather", Templates: []string{TplBoiler}, Severity: "warning", ForS: 3600,
		NameIt: "Caldaia accesa con clima caldo", NameEn: "Boiler running in warm weather",
		DescIt:   "La caldaia è in marcia con l'aria esterna sopra il limite di riscaldamento.",
		DescEn:   "The boiler runs with the outdoor air above the heating limit.",
		ActionIt: "Verificare il limite estivo (curva climatica), le richieste di calore e il programma orario.",
		ActionEn: "Check the summer limit (heating curve), the heat demands and the schedule.",
		Params:   []Param{param("t_max", 20, "°C", "Limite di riscaldamento", "Heating limit")},
		Roles:    []string{"run", "outdoor_temp"},
		Waste:    Waste{Nominal: 0.50},
		build: func(b *builder) (string, []string) {
			return fmt.Sprintf("%s && %s > %s", b.on("run"), b.t("outdoor_temp"), b.p("t_max")), nil
		},
	},
	{
		Key: "zones_simultaneous_heat_cool", Templates: []string{TplZones}, Severity: "warning", ForS: 1800,
		NameIt: "Zone che si scaldano e si raffreddano insieme", NameEn: "Zones heating and cooling at once",
		DescIt:   "Nello stesso gruppo una zona riscalda mentre un'altra raffredda.",
		DescEn:   "In the same group one zone heats while another cools.",
		ActionIt: "Allineare i setpoint delle zone e le bande morte; verificare zone esposte o sonde mal posizionate.",
		ActionEn: "Align the zones' setpoints and dead bands; check exposed zones or misplaced sensors.",
		Params:   []Param{param("threshold", 10, "%", "Apertura oltre la quale una valvola è aperta", "Opening above which a valve is open")},
		Roles:    []string{"heating_*", "cooling_*", "occupancy"},
		Waste:    Waste{Nominal: 0.20},
		build: func(b *builder) (string, []string) {
			var heat, cool []string
			for i := 1; i <= MaxZones; i++ {
				if r := fmt.Sprintf("heating_%d", i); b.has(r) {
					heat = append(heat, b.t(r))
				}
				if r := fmt.Sprintf("cooling_%d", i); b.has(r) {
					cool = append(cool, b.t(r))
				}
			}
			if len(heat) == 0 || len(cool) == 0 || len(heat)+len(cool) < 2 {
				return "", []string{"heating_1", "cooling_1"}
			}
			agg := func(ts []string) string {
				if len(ts) == 1 {
					return ts[0]
				}
				return "max(" + strings.Join(ts, ", ") + ")"
			}
			cond := fmt.Sprintf("%s > %s && %s > %s", agg(heat), b.p("threshold"), agg(cool), b.p("threshold"))
			if b.has("occupancy") {
				cond = b.on("occupancy") + " && " + cond
			}
			return cond, nil
		},
	},
}
