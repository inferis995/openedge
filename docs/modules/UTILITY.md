# The Utility pack: telecontrol, water networks, renewables

A vertical pack ([MODULES.md](../reference/MODULES.md)) for utilities and multi-site
operators: water and gas networks, electricity distribution, renewable
plants. Three modules, on by default, switched off per organization by a
global administrator:

| Module | What | API | Page |
|---|---|---|---|
| `grid` | remote sites: communication, quality, delays, store-and-forward backlog | `/api/utility/sites` | **Utility → Siti remoti** (`/remote-sites`) |
| `water` | districts: water balance, minimum night flow with a leak alarm; pump efficiency; the water library of equipment templates | `/api/utility/water` | **Utility → Reti idriche** (`/water`) |
| `renewables` | PV plants: performance ratio, yields, availability, report section; SunSpec discovery and import on Modbus; the weather station template | `/api/utility/pv`, `/api/gateways/:id/sunspec` | **Utility → Fotovoltaico** (`/pv`), SunSpec button on a Modbus gateway |

What the pack stands on is the core and is always on: the **IEC 60870-5-104
and DNP3 drivers** ([DRIVERS.md](../drivers/DRIVERS.md)), the calculated tags
([CALCULATED_TAGS.md](CALCULATED_TAGS.md)), the ISA-18.2 alarm workflow
([ALARMS.md](ALARMS.md)), the scheduled reports ([REPORTS.md](REPORTS.md))
and the **single-line diagram symbols** of the synoptics.

With a module off its routes answer `403 module_disabled`, its page leaves
the menu, its CLI commands and MCP tools say it is switched off, and its
job skips the organization (no night flow computed, no leak alarm raised).
Nothing is deleted.

## Remote sites (`grid`)

`GET /api/utility/sites` lists each site of the organization with its
gateways:

| Field | Where it comes from |
|---|---|
| `status` | `ok`, `degraded` (a tag uncertain or bad, a backlog waiting), `down` (the driver reports error or offline, or the telecontrol link is not connected), `unknown` (never reported), `disabled`; a site takes its worst gateway's |
| `last_contact` | the latest of the driver's health report, the last value that arrived, the last frame from the station |
| `quality` | the gateway's tags by the quality of their live value: good, uncertain, bad, none |
| `last_source_time`, `last_arrival`, `lag_ms` | the newest time a value carried, when it arrived, and the largest delay between the two (a station that buffered events, a spool being resent) |
| `backlog_bytes` | the store-and-forward spool of a telecontrol driver waiting for the broker |
| `link` | for IEC 104 and DNP3: connected, the address in use (which of the redundant pair), last frame, last event, events received, discovery |

The arrival times are kept by core-api in memory (they start again at a
restart); the link is written by the drivers to `telecontrol_links` every
10 s and at every change, through the database, so a site cut off from the
broker still shows its backlog.

**Store-and-forward.** Every driver spools to disk what the broker cannot
take (`SPOOL_DIR`, `SPOOL_MAX_BYTES`) and resends it in order when it comes
back. Values keep the time they carry: an IEC 104 event its CP56Time2a, a
DNP3 event its own time, so the history after an outage has every event at
the time it happened, not at the time it arrived.

## Water (`water`)

**Districts.** A district (district metered area) is metered at its inputs
and outputs: tags of flow meters in m³/h (`measure: "flow"`, default) or of
volume totalizers in m³ (`measure: "volume"`).

```json
POST /api/utility/water/districts
{"name": "Distretto Nord", "inputs": [12, 13], "outputs": [14],
 "mnf_threshold_m3h": 5, "night_start_min": 120, "night_end_min": 240,
 "time_zone": "Europe/Rome"}
```

A calculated tag of the district's **net inflow** (`net_inflow_<name>`,
inputs − outputs, m³/h) is made with it: a live value for screens and
trends, and the tag the leak alarm is filed under.

**Water balance.** `GET …/districts/:id/balance?from&to`: input m³, output
m³, losses m³ and % (inputs − outputs: real and apparent losses together,
the non-revenue water of the period when the outputs are the billed
deliveries), and `coverage`, the share of the period every meter had a
value for. Flows are integrated over time holding each value until the
next (history is stored by exception); totalizers count their growth, a
reset counting from zero.

**Minimum night flow (MNF).** Between `night_start_min` and `night_end_min`
(02:00-04:00 by default, in the district's zone) almost nobody draws
water: what still flows in is mostly leakage. The net inflow is averaged
over buckets of `bucket_min` (15) minutes, time-weighted; buckets where a
meter has no value are left out; the lowest is the night's MNF, stored in
`water_mnf` with its time and the night's average. After each night, every
ten minutes until it is done, the active server computes it for each
district of the organizations with `water` on. Above `mnf_threshold_m3h` it
raises an alarm — `alarm_type` `mnf_leak`, severity warning, on the net
inflow tag — that is an ordinary alarm of the workflow: on the console,
notified, acknowledged with a comment, shelved, escalated, in the KPIs. A
night back under the threshold clears it. `POST …/districts/:id/mnf/evaluate
{"night": "2026-06-01"}` computes a night now (and raises or clears);
`GET …/districts/:id/mnf?days=30` lists the nights.

**Pump efficiency.** `POST /api/utility/water/pump-efficiency
{"alias": "pompa1_kwh_m3", "power_tag_id": 21, "flow_tag_id": 22}` makes a
calculated tag of the specific energy in kWh/m³ (power in kW over flow in
m³/h, 0 while the flow is under `min_flow_m3h`, 0.1).

**Water library.** Equipment templates for wells (submersible pump, flow,
dynamic level, pressure, total volume, power, fault), tanks (level, inflow,
outflow, inlet valve, high and low level), pumping stations (two pumps,
suction and discharge pressure, flow, power, fault) and treatment plants
(raw and treated flow, turbidity, residual chlorine, pH, fault). The same
mechanism as the buildings' templates: `GET /api/utility/water/templates`,
`POST …/templates/match {gateway_id, prefix}` proposes which tag plays which
role, `POST …/templates/synoptic` draws the unit's synoptic.

## Renewables (`renewables`)

**SunSpec.** Inverters, meters and batteries that speak SunSpec Modbus are
read by the Modbus driver; discovery reads their model chain:

1. `POST /api/gateways/:id/sunspec/discover` (a Modbus gateway): the
   driver finds "SunS" at register 40000 (or 0, 50000, or `{"base": n}`) and
   reads every model to the end marker into `sunspec_models`.
2. `GET /api/gateways/:id/sunspec`: the device (manufacturer, model,
   serial, version) and its models with their points decoded and scaled:
   common (1), inverters with scale factors (101, 102, 103) and in floating
   point (111, 112, 113), nameplate (120), basic settings (121),
   measurements and status (122), immediate controls (123), storage (124),
   meters (201, 202, 203, 204). A point the device does not implement
   (0x8000, 0xFFFF, NaN) is marked so.
3. `POST /api/gateways/:id/sunspec/import {"models": [103, 203]}` makes
   tags of each model's monitoring points (power, energy, currents,
   voltages, frequency, power factor, DC side, temperature, state; a meter's
   powers, frequency, voltage, energy exported and imported), or
   `{"points": [{"model": 103, "point": "W"}]}`. Each tag reads the point's
   holding register at its six-digit address (`440084`), with the type of
   the point (`int16`, `uint16`, `enum16` as INT; `acc32`, `uint32` as DINT;
   `float32` as REAL) and its scale factor, read at discovery, as the tag's
   scaling: the value is in the point's unit (W, Wh, A, V, Hz). A device
   that changes a scale factor needs the discovery again. A `uint16` point
   above 32767 reads negative (none of the imported points get there in
   practice).

**Weather station.** An equipment template (`/api/utility/pv/templates`):
plane-of-array and global horizontal irradiance (W/m²), ambient and module
temperature, wind speed.

**Plants and their performance.** A plant has its DC peak power at STC
(kWp), an energy counter (`energy_tag_id`, in Wh, kWh or MWh) or an AC power
tag (`power_tag_id`, W, kW or MW, integrated), the plane-of-array irradiance
(`irradiance_tag_id`, W/m²) and optionally an export meter.
`GET /api/utility/pv/plants/:id/performance?from&to[&by=day&tz=Europe/Rome]`
answers, after IEC 61724-1 (basic):

| | |
|---|---|
| `energy_kwh` (E) | the counter's growth, or the power's integral |
| `irradiation_kwh_m2` (H) | the irradiance's integral / 1000 |
| `reference_yield_h` (Yr) | H / G_STC, G_STC = 1 kW/m² |
| `specific_yield_kwh_kwp` (Yf) | E / P0 |
| `performance_ratio` (PR) | Yf / Yr |
| `availability_pct` | the time the plant produced (power above 0) over the time with sun (irradiance at or above `threshold_wm2`, 50), with a power tag |
| `export_kwh` | the export meter's growth |

The performance ratio is the basic one: not corrected for temperature.

**Report.** A scheduled report template takes a section
`{"type": "pv_performance", "params": {"plant_id": 3}}`, registered with the
report engine's section registry (`internal/utility/report.go`): the
period's figures as tiles (energy, irradiation, specific yield, PR,
availability, export) and a row per day, in the PDF and the Excel file. A
plant of another organization is refused when the template is saved. The
shipped template `pv-monthly` starts from it.

## Single-line diagrams

The synoptic editor's palette has the symbols of a single-line diagram,
drawn after IEC 60617: circuit breaker (a switch with a cross at its fixed
contact), disconnector (a switch with a bar), two-winding transformer,
busbar, line, meter. Each takes the colour of its state from its tag:
**energized / closed** red, **de-energized / open** green, **unknown**
(no value, or a bad one) magenta, a line dashed; `colorOn`, `colorOff`
change the first two. A breaker or a disconnector is closed when its tag is
on; with `doublePoint` its tag is an IEC 104 double point or a DNP3
double-bit input (2 closed, 1 open, 0 and 3 unknown); a busbar, a line or a
transformer is energized above `energizedAbove` (0: a voltage tag over a
threshold, or a status). The meter shows its value and unit.

## CLI and MCP

```bash
openedge utility sites
openedge utility water districts
openedge utility water district-create --json '{"name":"Nord","inputs":[12],"outputs":[14],"mnf_threshold_m3h":5}'
openedge utility water balance 1 --from 2026-06-01T00:00:00Z --to 2026-06-02T00:00:00Z
openedge utility water mnf 1
openedge utility water evaluate 1 --night 2026-06-01
openedge utility water pump-efficiency --power 21 --flow 22 --alias pompa1_kwh_m3
openedge utility pv plants
openedge utility pv plant-create --json '{"name":"Tetto","peak_power_kwp":99.4,"energy_tag_id":31,"energy_unit":"Wh","irradiance_tag_id":40}'
openedge utility pv performance 1 --by-day --tz Europe/Rome
openedge utility sunspec discover 7
openedge utility sunspec models 7
openedge utility sunspec import 7 --model 103 --model 203
openedge gateways telecontrol interrogate 9 --wait
openedge gateways telecontrol points 9
openedge gateways telecontrol import 9 --all
```

MCP tools: `list_remote_sites`; `list_water_districts`,
`create_water_district`, `get_water_balance`, `list_night_flows`,
`evaluate_night_flow`, `create_pump_efficiency_tag`; `list_pv_plants`,
`create_pv_plant`, `get_pv_performance`; `discover_sunspec`,
`list_sunspec_models`, `import_sunspec_points`; and for the drivers
`interrogate_telecontrol_station`, `list_telecontrol_points`,
`import_telecontrol_points`.

## Checked by

Unit tests: `internal/iec104` (APCI, ASDU of every type, CP56Time2a, the
client's SBO, redundancy, t1), `internal/dnp3` (CRC, link frames, transport,
objects, CROB and analog output, the master's startup, unsolicited
confirmation, SBO), `internal/sunspec` (model chain, scale factors, tags),
`internal/utility` (integrals, buckets, balance, MNF, PR, availability).
`test/acceptance/run.sh`: the IEC 104 station (c104) and the DNP3
outstation (dnp3py) read, their events in the history at their own time,
commands confirmed (and refused without `writes_enabled` or from another
organization), a site cut off the broker for 30 s losing nothing; a SunSpec
inverter and meter (`sunspecsim.py`) discovered, imported and read through
the Modbus driver, a plant's PR, yield and availability against values
computed by hand, the report section; a district's balance, its night flow
raising the alarm and clearing it; the remote sites view; the pack switched
off (403) and another organization kept out.
