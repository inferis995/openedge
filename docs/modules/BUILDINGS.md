# HVAC fault detection and diagnostics (FDD)

The module `fdd` of the **Edifici/BMS** pack ([MODULES.md](../reference/MODULES.md),
requires `equipment`, on by default) finds the faults of a building's HVAC
plant — air handling units, fan coils, VAV boxes, chillers, boilers, groups
of zones — and says what each one costs per hour, what to do about it and
what it rests on. It adds no second engine:

- the **rules** are conditions of the rules engine ([CALCULATED_TAGS.md](CALCULATED_TAGS.md)),
  judged by engine-historian like every rule, with their persistence;
- a fault is an **ISA-18.2 alarm** of type `fdd` ([ALARMS.md](ALARMS.md)),
  acknowledged, shelved, escalated and notified like every alarm;
- its **cost** comes from the **Energia** pack's tariffs when that module is
  on ([ENERGY.md](ENERGY.md)), from a configured price otherwise;
- one click opens its **work order** in the CMMS ([CMMS.md](CMMS.md));
- the **report section** `fdd_faults` and the shipped template
  `fdd-faults-by-cost` go through the report registry ([REPORTS.md](REPORTS.md)).

Code: [`internal/fdd`](../../internal/fdd) (library, building the conditions,
replay, cost, learning detector, store, report section), handlers in
[`internal/handlers/fdd.go`](../../internal/handlers/fdd.go), wiring and jobs in
[`services/core-api/buildings.go`](../../services/core-api/buildings.go), tables
in [`internal/db/buildings.go`](../../internal/db/buildings.go). UI: **Edifici →
Guasti HVAC** (`/fdd`) and **Apparecchi diagnosticati** (`/fdd/equipment`).

## Units, templates and roles

A **unit** is one piece of equipment: a name, a **template** (`ahu`, `fcu`,
`vav`, `chiller`, `boiler`, `zone_group`), its **roles** bound to tags
(`supply_temp` → tag 12, `heating_valve` → tag 14…), its nominal power and
its fans' power (kW, for the cost), optionally the machine it is (for the
namespace), an energy meter (Energia pack) and whether the learning detector
watches it.

The roles are the equipment templates' (`internal/equipment`: the AHU's
`supply_temp`, `supply_temp_sp`, `heating_valve`…; the fan coil, VAV box and
boiler templates were added with this module) plus the few only the rules
need: `mixed_temp`, `outdoor_damper_fb`, `filter_dp`, `occupancy` (the BACnet
schedule's or an occupancy point's state) and `schedule_value` (the value the
BACnet schedule writes, to tell an override). A zone group binds
`heating_1…8` and `cooling_1…8`. `POST /api/fdd/match` proposes the bindings
from a gateway's points (the same name and unit recognition as the equipment
templates, Desigo's abbreviations included); the person confirms.

Saving a unit writes each rule of its template whose roles are bound as an
automation rule (`template` `fdd:{unit}:{rule}`, its condition with the
unit's tags, `for` = the rule's persistence, clearing after a quarter of it
— at most five minutes — and one action of type `fdd`); a rule with a role
missing says which (`missing: mixed_temp`), a rule switched off leaves the
engine. The rules API refuses to change or delete these rules (`409
fdd_rule`) and nobody else may write an `fdd` action: they are changed per
unit, `PUT /api/fdd/equipment/{id}/rules/{key}` (`enabled`, `severity`,
`for_s`, `params`).

## A fault

When the engine says a rule became **active**, core-api (`runRuleAction`)
opens the fault, unless one is active already for that unit and rule:

| Field | |
|---|---|
| `severity` | the rule's (or the unit's setting) |
| `started_at` | when the condition began to hold (activation − persistence) |
| `waste_kw` | the rule's share of the unit's power: `nominal × N + fans × F` |
| `price_eur_kwh`, `price_source` | `energy`: the electricity tariff of the unit's site (or the organization's) valid that day, in the band of the moment, fixed part included; `configured`: the FDD settings' €/kWh |
| `cost_per_hour` | `waste_kw × price` |
| `evidence` | the rule's tags (role, alias, unit), the time window to look at them (`from` = start − the rule's window), the condition |
| `action_it/en` | the recommended action |
| `alarm_event_id` | the ISA-18.2 alarm (type `fdd`) filed under the first tag of the evidence, fanned out like every alarm |
| `work_order_id` | the CMMS work order, once opened |

When the Energia pack is on and the unit has a meter that reads a power,
the meter's power replaces the nominal power. With the pack off (or without
a tariff) the estimate degrades to the configured price: a fault never fails
for want of a price.

FDD never writes to the plant: a fault recommends an action, a person or a
work order carries it out. There is no signature to ask for here; the work
order's closing can be signed (docs/modules/CMMS.md).

When the rule **clears**, the fault is `cleared`, its alarm cleared. The
active faults list by hourly cost, highest first (`GET /api/fdd/faults`);
`cost_so_far` is the hourly cost over the hours active.

## The learning detector

Generic, with no per-site tuning: each unit is modelled on **its own
history**. For an AHU, a linear regression of the supply temperature on
what drives it (the heating and cooling valves, the outdoor or mixed air,
the setpoint — the ones bound); for a fan coil or VAV, the zone temperature
on its setpoint and valves or damper; for a chiller or boiler, the supply
water on its setpoint and return.

- **Training**: the last `learning_days` (14) of history in 5-minute
  buckets (time-weighted averages, sample and hold), only while the unit
  runs (fan or run state), fitted by iteratively reweighted least squares
  with Huber weights, so the faults already in the history weigh little.
  The residuals give a robust center and scale (median, 1.4826 × MAD). At
  least 200 buckets; the model is kept with the unit and retrained once a
  day.
- **Judging**: every few minutes the latest buckets' residuals become robust
  z-scores; **three in a row beyond 4 σ on the same side** is a deviation, a
  fault `learned_deviation` (source `learned`) with a **confidence** in 0…1:
  how well the model explains the unit (R² from 0.3 to 0.9), how much it
  learned from, how far beyond the limit. Back within 3 σ it clears.
- **Explainable**: the evidence carries the expected value as the sum of
  named contributions (`baseline`, `heating_valve`, `outdoor_temp`…), the
  measured value and the deviation in σ. A model whose R² is under 0.5 judges
  nothing.
- **Cheap**: a 6×6 linear system per iteration over a few thousand rows,
  once a day per unit.

Validated on simulated data in `internal/fdd/learn_test.go`: two weeks of an
AHU with noise and six hours of a coil fault in the history; the
coefficients come out as the plant's, a normal day raises nothing, a 2.5 °C
sensor drift is flagged within three buckets with a confidence over 0.6.

## Persistence and replay

`POST /api/fdd/equipment/{id}/replay {"hours": 24}` judges the unit's rules
on its history exactly as the engine would (same expression, same windows,
same state machine with the persistence) and answers the episodes each would
have raised: to check a unit's bindings and parameters before trusting it.
The unit tests run every rule of the library the same way on synthetic
series (`internal/fdd/rules_test.go`: a day of normal operation raises
nothing, the fault injected in the afternoon is found within it).

## On the namespace

For a unit bound to a machine ([ADR 0001](../adr/0001-unified-namespace.md)):

- `…/{machine}/_events/fault`: each fault opened or cleared (`fault_id`,
  `equipment`, `rule`, `name`, `source`, `event`, `status`, `severity`,
  `cost_per_hour`, `currency`, `confidence`, `since`, `ts`);
- `…/{machine}/_faults`, retained: the active faults and their total hourly
  cost (`count`, `cost_per_hour`, `currency`, `faults[]`), republished every
  minute when it changes.

## API

All under `/api/fdd`, `RequireModule(fdd)`, scoped to the caller's
organization; changes for administrators.

| Method | Path | |
|---|---|---|
| GET | `/templates` | templates with their roles and rules |
| GET | `/rules` | the library |
| POST | `/match` | `{gateway_id, prefix, template}`: proposed bindings |
| GET/PUT | `/settings` | `price_eur_kwh`, `currency`, `learning_enabled`, `learning_days` |
| GET/POST | `/equipment` | units; create (`name`, `template`, `roles`, `params`, `nominal_kw`, `fan_kw`, `asset_id`, `meter_id`, `learning`, `rules: {key: {enabled, severity, for_s, params}}`) |
| GET/PUT/DELETE | `/equipment/{id}` | one with its rules and model; replace; delete (its rules leave the engine, its alarms clear) |
| PUT | `/equipment/{id}/rules/{key}` | one rule of the unit |
| POST | `/equipment/{id}/replay` | the rules on the history |
| POST | `/equipment/{id}/learn` | retrain now and judge |
| GET | `/faults?status=&equipment_id=&from=&to=` | faults, active by cost first |
| GET | `/faults/{id}` | one |
| POST | `/faults/{id}/work-order` | its CMMS work order (module `cmms`; 403 when off, 409 with the open one) |

CLI: `openedge fdd rules|templates|equipment|create|faults|work-order|replay|learn`.
MCP: `list_fdd_rules`, `list_fdd_equipment`, `create_fdd_equipment`,
`list_fdd_faults`, `create_work_order_from_fault`, `replay_fdd_rules`.

## Switched off

The routes answer 403 `module_disabled`; the rule transitions of an
organization without the module open nothing (the outcome says so); the
learning job and the `_faults` summaries skip it; the report section says
the module is off. Switching `equipment` off switches `fdd` off with it.
Nothing is deleted.

## The acceptance run

`test/acceptance/buildings.sh`: `bldsim.py` (BACpypes3) runs an AHU model as
a BACnet device read through the real driver. With the persistence scaled
down to 4 s and the windows to 20 s, 45 s of normal operation raise no
fault; then five faults injected one at a time (simultaneous heating and
cooling, fan outside its schedule, filter clogged, damper feedback stuck,
supply sensor frozen while a cold front moves the outdoor air) are each
detected by its rule and nothing else, with its cost, its `fdd` alarm and its
namespace events, and clear when removed.

## Rule reference

Default parameters; windows are in seconds. Roles shown by name; `a|b`
means either. Every parameter and the persistence can be changed per unit.

### `ahu_heating_valve_no_effect` — Heating valve open without effect

The heating coil valve is open past the threshold, the supply stays below its setpoint and does not move.

- Templates: ahu · severity **warning** · persistence 900 s
- Condition (ahu): `supply_fan > 0.5 && min(heating_valve, "900s") >= 80 && supply_temp < supply_temp_sp - 2 && (max(supply_temp, "900s") - min(supply_temp, "900s")) < 1`
- Parameters: `valve_min` 80 %, `dev` 2 °C, `band` 1 °C, `window_s` 900 s
- Waste: 0.1 × nominal
- Action: Check the actuator and the valve (stuck closed?), the pump and the hot water temperature.

### `ahu_cooling_valve_no_effect` — Cooling valve open without effect

The cooling coil valve is open past the threshold, the supply stays above its setpoint and does not move.

- Templates: ahu · severity **warning** · persistence 900 s
- Condition (ahu): `supply_fan > 0.5 && min(cooling_valve, "900s") >= 80 && supply_temp > supply_temp_sp + 2 && (max(supply_temp, "900s") - min(supply_temp, "900s")) < 1`
- Parameters: `valve_min` 80 %, `dev` 2 °C, `band` 1 °C, `window_s` 900 s
- Waste: 0.1 × nominal
- Action: Check the actuator and the valve (stuck closed?), the pump and the chilled water.

### `simultaneous_heat_cool` — Simultaneous heating and cooling

The heating and the cooling valves of the same unit are open together.

- Templates: ahu, fcu · severity **critical** · persistence 600 s
- Condition (ahu): `supply_fan > 0.5 && heating_valve > 10 && cooling_valve > 10`
- Parameters: `threshold` 10 %
- Waste: 0.3 × nominal
- Action: Check the control sequence (dead band between heating and cooling), the setpoints and leaking valves.

### `ahu_economizer_fault` — Economizer fault

The mixed air temperature is not what the outdoor damper position gives between outdoor and return air.

- Templates: ahu · severity **warning** · persistence 1200 s
- Condition (ahu): `supply_fan > 0.5 && abs(outdoor_temp - return_temp) >= 4 && abs(mixed_temp - (return_temp + outdoor_damper / 100 * (outdoor_temp - return_temp))) > 2.5`
- Parameters: `tolerance` 2.5 °C, `min_spread` 4 °C
- Waste: 0.2 × nominal
- Action: Check the dampers (stuck, linkage), the actuator and the mixed air sensor.

### `damper_stuck` — Damper stuck

The damper's read position does not follow its command.

- Templates: ahu, vav · severity **warning** · persistence 900 s
- Condition (ahu): `abs(outdoor_damper - outdoor_damper_fb) > 15`
- Parameters: `dev` 15 %
- Waste: 0.1 × nominal
- Action: Check the damper actuator, the linkage and the power supply.

### `fan_outside_schedule` — Fan running outside its schedule

The fan runs while the (BACnet) schedule says unoccupied.

- Templates: ahu, fcu · severity **warning** · persistence 1800 s
- Condition (ahu): `supply_fan > 0.5 && occupancy < 0.5`
- Parameters: none
- Waste: 0.2 × nominal + 1 × fans
- Action: Check for a manual command or override of the fan, the schedule and the holiday calendar.

### `ahu_supply_temp_deviation` — Supply temperature away from setpoint

With the fan running the supply temperature stays away from its setpoint.

- Templates: ahu · severity **warning** · persistence 1200 s
- Condition (ahu): `supply_fan > 0.5 && abs(supply_temp - supply_temp_sp) > 3`
- Parameters: `dev` 3 °C
- Waste: 0.05 × nominal
- Action: Check the control loop (PID tuning), the coils, the valves and the supply sensor.

### `ahu_filter_dp_high` — Filter clogged

The filter's differential pressure is over its maximum (or the filter switch tripped).

- Templates: ahu · severity **warning** · persistence 600 s
- Condition (ahu): `supply_fan > 0.5 && filter_dp > 250`
- Parameters: `dp_max` 250 Pa
- Waste: 0.15 × fans
- Action: Replace or clean the filter; check the pressure switch.

### `ahu_sensor_flatline` — Supply sensor flatlined

The supply temperature does not change while the valves or the outdoor air move: the sensor is stuck.

- Templates: ahu · severity **warning** · persistence 600 s
- Condition (ahu): `supply_fan > 0.5 && (max(supply_temp, "7200s") - min(supply_temp, "7200s")) < 0.05 && ((max(heating_valve, "7200s") - min(heating_valve, "7200s")) > 20 || (max(cooling_valve, "7200s") - min(cooling_valve, "7200s")) > 20 || (max(outdoor_temp, "7200s") - min(outdoor_temp, "7200s")) > 3)`
- Parameters: `eps` 0.05 °C, `valve_move` 20 %, `oat_move` 3 °C, `window_s` 7200 s
- Waste: 0.05 × nominal
- Action: Check the supply sensor, its wiring and the controller's input module.

### `sensor_out_of_range` — Sensor out of range

A temperature sensor reads outside its physical range (an open or shorted sensor). A reading of bad quality decides nothing: the communication alarms are for that.

- Templates: ahu · severity **critical** · persistence 300 s
- Condition (ahu): `(supply_temp < 0 || supply_temp > 60) || (return_temp < -40 || return_temp > 60) || (outdoor_temp < -40 || outdoor_temp > 60) || (mixed_temp < -40 || mixed_temp > 60)`
- Parameters: `supply_lo` 0 °C, `supply_hi` 60 °C, `other_lo` -40 °C, `other_hi` 60 °C
- Waste: —
- Action: Check the sensor named in the evidence and its connection.

### `zone_not_reaching_setpoint` — Zone not reaching its setpoint

While occupied the zone temperature stays away from its setpoint.

- Templates: fcu, vav · severity **warning** · persistence 2700 s
- Condition (fcu): `occupancy > 0.5 && abs(zone_temp - zone_temp_sp) > 1.5`
- Parameters: `dev` 1.5 °C
- Waste: 0.1 × nominal
- Action: Check the terminal's valves and damper, the airflow, the zone's loads and the room sensor.

### `vav_airflow_low` — VAV airflow too low

With the damper fully open the airflow stays below its setpoint.

- Templates: vav · severity **warning** · persistence 900 s
- Condition (vav): `damper >= 90 && airflow < 0.7 * airflow_sp`
- Parameters: `ratio` 0.7 , `damper_min` 90 %
- Waste: 0.05 × nominal
- Action: Check the duct static pressure, the airflow sensor and the damper.

### `setpoint_override_unoccupied` — Setpoint overridden outside occupancy

Outside occupancy the setpoint does not follow the BACnet schedule (or stays at a comfort value).

- Templates: ahu, fcu, vav · severity **warning** · persistence 1800 s
- Condition (ahu): `occupancy < 0.5 && abs(supply_temp_sp - schedule_value) > 0.5`
- Parameters: `dev` 0.5 °C, `unoccupied_max` 18 °C
- Waste: 0.15 × nominal
- Action: Release the setpoint override (BACnet priority) and check the schedule.

### `chiller_supply_deviation` — Chilled water above setpoint

With the chiller running the chilled water supply stays above its setpoint.

- Templates: chiller · severity **warning** · persistence 1800 s
- Condition (chiller): `run > 0.5 && chw_supply_temp - setpoint > 1.5`
- Parameters: `dev` 1.5 °C
- Waste: 0.1 × nominal
- Action: Check the refrigerant charge, the heat exchangers, the water flow and the capacity limits.

### `chiller_low_delta_t` — Low delta T

The chilled water return-supply difference is below the minimum: too much flow for the load.

- Templates: chiller · severity **warning** · persistence 3600 s
- Condition (chiller): `run > 0.5 && chw_return_temp - chw_supply_temp < 2.5`
- Parameters: `min_dt` 2.5 °C
- Waste: 0.15 × nominal
- Action: Check three-way valves and bypasses, the pumps' flow and dirty coils.

### `boiler_supply_deviation` — Hot water below setpoint

With the boiler running the supply stays below its setpoint.

- Templates: boiler · severity **warning** · persistence 1800 s
- Condition (boiler): `run > 0.5 && setpoint - hw_supply_temp > 5`
- Parameters: `dev` 5 °C
- Waste: 0.1 × nominal
- Action: Check the burner, the combustion, the flow and the supply sensor.

### `boiler_warm_weather` — Boiler running in warm weather

The boiler runs with the outdoor air above the heating limit.

- Templates: boiler · severity **warning** · persistence 3600 s
- Condition (boiler): `run > 0.5 && outdoor_temp > 20`
- Parameters: `t_max` 20 °C
- Waste: 0.5 × nominal
- Action: Check the summer limit (heating curve), the heat demands and the schedule.

### `zones_simultaneous_heat_cool` — Zones heating and cooling at once

In the same group one zone heats while another cools.

- Templates: zone_group · severity **warning** · persistence 1800 s
- Condition (zone_group): `occupancy > 0.5 && max(heating_1, heating_2) > 10 && max(cooling_1, cooling_2) > 10`
- Parameters: `threshold` 10 %
- Waste: 0.2 × nominal
- Action: Align the zones' setpoints and dead bands; check exposed zones or misplaced sensors.
