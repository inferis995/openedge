package fdd

import (
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// Every rule of the library on synthetic series: a day of a unit working
// normally (no episode), and the same day with the fault the rule is for
// injected in the afternoon (an episode that starts within the fault).
// The series come from a small model of each unit — a coil that moves the
// supply by its valve, a mixing box, an occupancy schedule — with noise.

const day = 24 * 60 // minutes

type state map[string]float64

// scenario returns the values of a unit at minute m; fault says whether the
// fault is injected at that minute.
type scenario func(m int, fault bool, rng *rand.Rand) state

func occupied(m int) bool { return m >= 7*60 && m < 18*60 }

// ahu is an air handling unit in winter (outdoor around 2 °C) or in summer
// (around 31 °C) under a supply controller that keeps 18 °C.
func ahu(summer bool, inject func(m int, s state)) scenario {
	return func(m int, fault bool, rng *rand.Rand) state {
		base, amp := -2.0, 3.0
		if summer {
			base = 31
		}
		ta := base + amp*math.Sin(2*math.Pi*float64(m-9*60)/day)
		occ := 0.0
		if occupied(m) {
			occ = 1
		}
		tr := 21 + 0.1*rng.NormFloat64()
		damper := 30.0
		tm := tr + damper/100*(ta-tr) + 0.1*rng.NormFloat64()
		sp := 18.0
		hv, cv := 0.0, 0.0
		if d := sp - tm; d > 0 {
			hv = math.Min(100, d/0.15)
		} else {
			cv = math.Min(100, -d/0.12)
		}
		ts := tm + 0.15*hv - 0.12*cv + 0.1*rng.NormFloat64()
		s := state{
			"supply_fan": occ, "occupancy": occ, "outdoor_temp": ta, "return_temp": tr, "mixed_temp": tm,
			"outdoor_damper": damper, "outdoor_damper_fb": damper + 0.5*rng.NormFloat64(), "heating_valve": hv,
			"cooling_valve": cv, "supply_temp": ts, "supply_temp_sp": sp, "filter_dp": 120 + 5*rng.NormFloat64(),
			"schedule_value": sp,
		}
		if occ == 0 {
			// Unoccupied: the unit is off, the valves closed.
			s["heating_valve"], s["cooling_valve"], s["supply_temp"] = 0, 0, tm+0.1*rng.NormFloat64()
		}
		if fault {
			inject(m, s)
		}
		return s
	}
}

// fcu is a fan coil keeping its zone at 21 °C while occupied.
func fcu(inject func(m int, s state)) scenario {
	return func(m int, fault bool, rng *rand.Rand) state {
		occ := 0.0
		zt := 17 + 0.1*rng.NormFloat64()
		if occupied(m) {
			occ, zt = 1, 21+0.2*rng.NormFloat64()
		}
		s := state{"fan": occ, "occupancy": occ, "zone_temp": zt, "zone_temp_sp": 21, "heating_valve": 30 * occ,
			"cooling_valve": 0, "schedule_value": 21, "damper": 40, "damper_fb": 40 + 0.5*rng.NormFloat64(),
			"airflow": 400 + 10*rng.NormFloat64(), "airflow_sp": 400}
		if occ == 0 {
			s["zone_temp_sp"], s["schedule_value"] = 16, 16
		}
		if fault {
			inject(m, s)
		}
		return s
	}
}

// plant is a chiller or a boiler running all day.
func plant(inject func(m int, s state)) scenario {
	return func(m int, fault bool, rng *rand.Rand) state {
		s := state{"run": 1, "chw_supply_temp": 7 + 0.1*rng.NormFloat64(), "chw_return_temp": 12 + 0.2*rng.NormFloat64(),
			"setpoint": 7, "hw_supply_temp": 70 + 0.3*rng.NormFloat64(), "hw_return_temp": 55, "outdoor_temp": 5}
		if fault {
			inject(m, s)
		}
		return s
	}
}

// zones is a group of three zones heating in winter.
func zones(inject func(m int, s state)) scenario {
	return func(m int, fault bool, rng *rand.Rand) state {
		s := state{"heating_1": 40, "heating_2": 35, "heating_3": 50, "cooling_1": 0, "cooling_2": 0, "cooling_3": 0, "occupancy": 1}
		if fault {
			inject(m, s)
		}
		return s
	}
}

// boiler is a boiler keeping 70 °C.
func boiler(inject func(m int, s state)) scenario {
	return func(m int, fault bool, rng *rand.Rand) state {
		s := plant(nil)(m, false, rng)
		s["setpoint"] = 70
		if fault {
			inject(m, s)
		}
		return s
	}
}

// faultFrom and faultTo are the afternoon the faults are injected in;
// nightFrom and nightTo the evening of the faults that need the unit
// unoccupied.
const (
	faultFrom, faultTo = 13 * 60, 16 * 60
	nightFrom, nightTo = 20 * 60, 23 * 60
)

// run simulates a day at one sample a minute and replays the rule on it.
func run(t *testing.T, r *Rule, template string, sc scenario, fault bool, params map[string]float64) []Episode {
	return runAt(t, r, template, sc, fault, faultFrom, faultTo, params)
}

func runAt(t *testing.T, r *Rule, template string, sc scenario, fault bool, from, to int, params map[string]float64) []Episode {
	t.Helper()
	rng := rand.New(rand.NewSource(7))
	roles := map[string]int{}
	series := map[int][]calc.Sample{}
	const t0 = int64(1_767_225_600_000) // 2026-01-01T00:00:00Z
	for m := 0; m < day; m++ {
		inFault := fault && m >= from && m < to
		for role, v := range sc(m, inFault, rng) {
			id, ok := roles[role]
			if !ok {
				id = len(roles) + 1
				roles[role] = id
			}
			series[id] = append(series[id], calc.Sample{Ts: t0 + int64(m)*60_000, V: v})
		}
	}
	cond, missing := Build(r, template, roles, params)
	if len(missing) > 0 {
		t.Fatalf("%s: missing %v", r.Key, missing)
	}
	eps, err := Replay(cond, roles, r.ForS, series, t0+3*3600_000, t0+int64(day)*60_000, 60_000)
	if err != nil {
		t.Fatalf("%s: %v (%s)", r.Key, err, cond)
	}
	return eps
}

func TestEveryRuleOnSyntheticSeries(t *testing.T) {
	set := func(kv ...interface{}) func(m int, s state) {
		return func(m int, s state) {
			for i := 0; i < len(kv); i += 2 {
				switch v := kv[i+1].(type) {
				case float64:
					s[kv[i].(string)] = v
				case func(state) float64:
					s[kv[i].(string)] = v(s)
				}
			}
		}
	}
	cases := []struct {
		rule, template string
		sc             func(inject func(int, state)) scenario
		inject         func(int, state)
	}{
		// The coil does nothing: the valve goes to 100 %, the supply stays at the mixed air.
		{"ahu_heating_valve_no_effect", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("heating_valve", 100.0, "supply_temp", func(s state) float64 { return s["mixed_temp"] })},
		{"ahu_cooling_valve_no_effect", TplAHU, func(i func(int, state)) scenario { return ahu(true, i) },
			set("cooling_valve", 100.0, "supply_temp", func(s state) float64 { return s["mixed_temp"] })},
		{"simultaneous_heat_cool", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("cooling_valve", 40.0)},
		// The damper is stuck fully open: the mixed air is the outdoor air.
		{"ahu_economizer_fault", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("mixed_temp", func(s state) float64 { return s["outdoor_temp"] })},
		{"damper_stuck", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("outdoor_damper_fb", 0.0)},
		{"fan_outside_schedule", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("supply_fan", 1.0)},
		{"ahu_supply_temp_deviation", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("supply_temp", 23.0)},
		{"ahu_filter_dp_high", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("filter_dp", 320.0)},
		// The supply sensor freezes while a cold front moves the valve.
		{"ahu_sensor_flatline", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			func(m int, s state) {
				s["supply_temp"] = 18
				s["heating_valve"] = math.Min(100, s["heating_valve"]+float64(m-13*60)/3)
			}},
		{"sensor_out_of_range", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("supply_temp", 85.0)},
		{"setpoint_override_unoccupied", TplAHU, func(i func(int, state)) scenario { return ahu(false, i) },
			set("supply_temp_sp", 24.0)},
		{"simultaneous_heat_cool", TplFCU, fcu, set("cooling_valve", 30.0)},
		{"zone_not_reaching_setpoint", TplFCU, fcu, set("zone_temp", 18.5)},
		{"setpoint_override_unoccupied", TplFCU, fcu, set("zone_temp_sp", 23.0)},
		{"zone_not_reaching_setpoint", TplVAV, fcu, set("zone_temp", 24.0)},
		{"damper_stuck", TplVAV, fcu, set("damper_fb", 90.0)},
		{"vav_airflow_low", TplVAV, fcu, set("damper", 100.0, "airflow", 150.0)},
		{"chiller_supply_deviation", TplChiller, plant, set("chw_supply_temp", 10.0)},
		{"chiller_low_delta_t", TplChiller, plant, set("chw_return_temp", 8.0)},
		{"boiler_supply_deviation", TplBoiler, boiler, set("hw_supply_temp", 58.0)},
		{"boiler_warm_weather", TplBoiler, boiler, set("outdoor_temp", 24.0)},
		{"zones_simultaneous_heat_cool", TplZones, zones, set("cooling_2", 60.0)},
	}
	// Faults that need the unit unoccupied are injected in the evening.
	night := map[string]bool{"fan_outside_schedule/ahu": true, "setpoint_override_unoccupied/ahu": true,
		"setpoint_override_unoccupied/fcu": true}
	seen := map[string]bool{}
	for _, c := range cases {
		r, ok := RuleByKey(c.rule)
		if !ok {
			t.Fatalf("no rule %s", c.rule)
		}
		seen[c.rule] = true
		name := c.rule + "/" + c.template
		from, to := faultFrom, faultTo
		if night[name] {
			from, to = nightFrom, nightTo
		}
		if eps := runAt(t, &r, c.template, c.sc(c.inject), false, from, to, nil); len(eps) != 0 {
			t.Errorf("%s: normal day raised %d episodes, first at minute %d", name, len(eps), (eps[0].Start-1_767_225_600_000)/60_000)
		}
		eps := runAt(t, &r, c.template, c.sc(c.inject), true, from, to, nil)
		if len(eps) == 0 {
			t.Errorf("%s: the injected fault was not detected", name)
			continue
		}
		start := (eps[0].Start - 1_767_225_600_000) / 60_000
		if start < int64(from)-5 || start > int64(to) {
			t.Errorf("%s: detected at minute %d, outside the fault (%d–%d)", name, start, from, to)
		}
		if eps[0].End != 0 && (eps[0].End-1_767_225_600_000)/60_000 < int64(to) {
			t.Errorf("%s: cleared at minute %d, before the fault ended", name, (eps[0].End-1_767_225_600_000)/60_000)
		}
	}
	for _, r := range Rules() {
		if !seen[r.Key] {
			t.Errorf("rule %s has no synthetic test", r.Key)
		}
	}
}

// A rule is not built when a role it needs is not bound, and says which.
func TestBuildSaysWhatIsMissing(t *testing.T) {
	r, _ := RuleByKey("ahu_economizer_fault")
	cond, missing := Build(&r, TplAHU, map[string]int{"supply_fan": 1, "outdoor_temp": 2}, nil)
	if cond != "" || strings.Join(missing, ",") != "mixed_temp,outdoor_damper,return_temp" {
		t.Errorf("cond %q missing %v", cond, missing)
	}
	r, _ = RuleByKey("ahu_filter_dp_high")
	cond, missing = Build(&r, TplAHU, map[string]int{"filter": 3}, map[string]float64{"dp_max": 300, "unknown": 1})
	if cond != "t3 > 0.5" || missing != nil {
		t.Errorf("binary filter switch: %q %v", cond, missing)
	}
	cond, _ = Build(&r, TplAHU, map[string]int{"filter_dp": 4, "supply_fan": 5}, map[string]float64{"dp_max": 300})
	if cond != "t5 > 0.5 && t4 > 300" {
		t.Errorf("parameter not applied: %q", cond)
	}
}

func TestTemplatesListTheirRules(t *testing.T) {
	ahuT, _ := Template(TplAHU)
	if len(ahuT.Rules) < 10 || ahuT.LearnTarget != "supply_temp" {
		t.Errorf("ahu: %d rules, learns %q", len(ahuT.Rules), ahuT.LearnTarget)
	}
	roles := map[string]bool{}
	for _, r := range ahuT.Roles {
		roles[r.ID] = true
	}
	for _, need := range []string{"supply_temp", "heating_valve", "mixed_temp", "filter_dp", "occupancy", "schedule_value"} {
		if !roles[need] {
			t.Errorf("ahu template has no role %s", need)
		}
	}
	z, _ := Template(TplZones)
	if len(z.Roles) != 2*MaxZones+1 {
		t.Errorf("zone group roles %d", len(z.Roles))
	}
	ev := EvidenceRoles(&library[len(library)-1], map[string]int{"heating_1": 1, "cooling_2": 2, "other": 3})
	if len(ev) != 2 {
		t.Errorf("zone evidence %v", ev)
	}
}

func TestEstimate(t *testing.T) {
	price := Price{EURPerKWh: 0.25, Currency: "EUR", Source: "configured"}
	c := Estimate(Waste{Nominal: 0.3}, Power{NominalKW: 40, FanKW: 5}, price)
	if c.WasteKW != 12 || c.CostPerHour != 3 {
		t.Errorf("simultaneous heating and cooling: %+v", c)
	}
	measured := 60.0
	c = Estimate(Waste{Fan: 1, Nominal: 0.2}, Power{NominalKW: 40, FanKW: 5, MeasuredKW: &measured}, price)
	if c.WasteKW != 17 || c.CostPerHour != 4.25 {
		t.Errorf("fan outside schedule with a meter: %+v", c)
	}
}
