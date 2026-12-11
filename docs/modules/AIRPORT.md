# Airports

The **Aeroporti** pack (module `airport` in [MODULES.md](../reference/MODULES.md), on by
default) puts the flight plan into the building's control: the gates and
their passenger boarding bridges are conditioned when a flight needs them,
not on a fixed timetable; the preconditioned air (PCA) and 400 Hz ground
power (GPU) used at each turn are billed to the airline; the airfield
lighting (AGL) and the baggage handling (BHS) are read as alarms; the
airport's KPIs come out of the same data. It adds no second engine: writes go
through the platform's authorized write path (BACnet at the gateway's
priority, audited), alarms are ISA-18.2 alarms, the monthly report is a
report template.

- Code: [`internal/airport`](../../internal/airport) (time windows, ground
  equipment sessions and chargeback, AODB ingestion, store, KPIs, report
  sections), handlers in [`internal/handlers/airport.go`](../../internal/handlers/airport.go),
  jobs in [`services/core-api/buildings.go`](../../services/core-api/buildings.go),
  tables in [`internal/db/buildings.go`](../../internal/db/buildings.go).
- UI: **Aeroporto → Voli** (`/airport`), **Gate e climatizzazione**
  (`/airport/gates`), **PCA e 400 Hz** (`/airport/chargeback`). The synoptics
  gain the `agl` and `bhs` symbols (read only).
- Equipment templates (pack `airport`): passenger boarding bridge with PCA
  and 400 Hz (`jet_bridge`), AGL circuit, BHS line.

## The flight plan (AODB)

A **flight** is one movement at a gate: number, direction (`A` arrival, `D`
departure), scheduled date (local), airline, gate, stand, aircraft type,
scheduled, estimated and actual time (on-block for an arrival, off-block for
a departure), passengers, status. It is keyed by number, direction and
scheduled date, so the same plan imported twice changes nothing and an
update (a new estimate, a gate change, the actual time) changes only the
fields it carries.

**Connectors** (`/api/airport/connectors`) read the AODB through a field
mapping (OpenEdge field → the AODB's column or JSON key, a dotted path into
nested JSON):

| Field | |
|---|---|
| `flight`, `direction`, `date` | the airline designator is taken from the flight number when there is no `airline` |
| `scheduled`, `estimated`, `actual` | or, separately, `sta`/`std`, `eta`/`etd`, `ata`/`atd` (the direction picks them; with only `sta` or only `std` the direction follows) |
| `gate`, `stand`, `aircraft_type`, `airline`, `passengers`, `status` | `CNL`, `CX`, `X`, `CANCELLED` cancel a flight |

- `csv`: `POST /connectors/{id}/import` (text/csv or the multipart field
  `file`), delimiter `;`, `,`, tab or `|`;
- `rest`: pulled from `url` every `interval_min` (JSON, the records at
  `items_path`; an optional secret sent as `Authorization: Bearer …` or in
  `auth_header` with `auth_prefix`, stored encrypted, never read back), or
  pushed by the AODB to `POST /connectors/{id}/push`. The pull follows the
  platform's outbound policy (docs/modules/MES.md "Outbound connections"): `url`
  may not be this server, a link-local address or the cloud metadata
  service — refused when saved (400) and at every pull, on every address
  the name resolves to and every redirect — nor a private network while
  `outbound_block_private` is true.

**Times** are read in the airport's zone (`timezone` in the settings): full
date-times in the connector's `time_layout` or the usual ones (RFC 3339,
`2006-01-02 15:04`, `02/01/2006 15:04`…), or a time of the day alone on the
record's `date` — an estimate more than 12 hours before the scheduled time is
the next day (an ETA of 00:20 for 23:50). Inside, every time is an instant,
so a flight across a change of the clocks lasts what it lasts: an arrival at
23:30 and a departure at 03:30 on the night of 29 March are three hours
apart, not four.

## Flight-driven gate HVAC

A gate has its HVAC point (a commandable BACnet value, or any writable tag),
the on and off values, what "off" means (`write` the off value, or
`release` the platform's command so the point goes back to its BACnet
schedule or relinquish default), its own lead and lag if not the airport's,
its HVAC power (kW, for the saving) and its fixed timetable (`05:00`–`23:00`
by default, the baseline of the saving).

The **window** a flight calls for, with the settings' minutes:

| Flight | Occupied | Window |
|---|---|---|
| arrival | best time (actual, else estimated, else scheduled) to + `arrival_dwell` | − `lead`, + `lag` |
| departure | best time − `boarding` to best time | − `lead`, + `lag` |

A gate's windows are merged when they overlap or are closer than
`merge_gap` (an arrival and its departure make one window); cancelled
flights call for nothing. A delay moves the window: the gate is not started
for the old time.

The **executor** (every 30 s, on the active server; at once after an
override or a new plan) puts each gate's HVAC in the state it should be in —
on within a window, off outside — when it is not already: a write of the on
or off value, or a release, through the platform's write path (the gateway
must accept writes; BACnet commands at the gateway's `write_priority`),
audited as `airport:org-{id}` (`tag.write`, `tag.release`), each command
logged with its reason and flight (`GET /api/airport/actions`). A command
that fails is tried again at the next tick.

**Manual override**: `PUT /api/airport/gates/{id}/mode {"mode": "on"|"off",
"until": "…"}` holds the gate on or off (audited, any member of the
organization); `"auto"` or the end of `until` gives it back to the flights.

**Signed writes (Compliance pack)**: the executor writes with nobody to
sign. A gate whose HVAC tag is among the tags whose writes need an
electronic signature (`tag.write` with that tag) is refused when saved (400),
and if the setting comes later every command and release to it is refused,
audited as a failed `tag.write`/`tag.release` of `airport:org-{id}` and shown
in the gate's log; the device is left alone. The same holds for the manual
override, which the executor carries out.

**Saving**: per gate, the hours the HVAC ran (from the commands sent; before
any, the planned windows) against the fixed timetable over a period, × its
power, × the price (the Energia pack's tariff when it is on, else the
settings'). The fixed timetable is wall-clock time in the airport's zone: a
22:00–06:00 night lasts 7 hours on the night the clocks go forward.

## PCA and 400 Hz

Each gate may bind the PCA's and the GPU's running tag and power tag. A
**session** is a stretch of time the unit ran (its running tag above 0.5,
sample and hold; without one, its power above 0.5 kW), its energy the
integral of its power (kW → kWh). Sessions are **attributed** to the
gate's **turn** they overlap most (an arrival and the departure that follows
it within 16 hours, or a lone arrival or departure; 'lead' of slack either
side): the flight charged is the departure's (else the arrival's), the
airline the flight's. A session no turn overlaps is unattributed.

**Chargeback** per airline and per flight: energy × price + hours × the
PCA's or the GPU's hourly rate (`pca_rate_per_hour`, `gpu_rate_per_hour`).

## AGL and BHS

`/api/airport/systems`: an AGL circuit or a BHS line, its state tag, the
states that are a fault (`fault_values`) and the texts of the states. A
fault state opens an ISA-18.2 alarm (type `agl` or `bhs`, the system's
severity) under the state tag, cleared when the state leaves the fault set;
checked every 5 s. Nothing is ever commanded: the symbols `agl` and `bhs`
of the synoptics show the state (in service, warning, fault, unknown;
`faultValues` and `warnValues` in the widget's configuration).

## KPIs

`GET /api/airport/kpis?from=&to=`: movements and passengers (cancelled
flights left out), energy (the Energia pack's general electricity meters
when it is on, else the settings' energy counter tag) and **kWh per
passenger**, **bridge availability** per gate (% of the time its available
tag was on) and on average, **fault response**: minutes from an `fdd`, `agl`
or `bhs` alarm to its acknowledgement, and from an HVAC fault to its work
order's start and completion.

## Reports

Sections `airport_kpis`, `airport_chargeback`, `airport_hvac_savings` and the
shipped template `airport-monthly` ([REPORTS.md](REPORTS.md)).

## API

All under `/api/airport`, `RequireModule(airport)`, scoped to the caller's
organization; changes for administrators except the override and the
passengers.

| Method | Path | |
|---|---|---|
| GET/PUT | `/settings` | zone, lead, lag, dwell, boarding, merge gap (minutes), price, PCA and GPU rates, energy tag |
| GET/POST | `/gates` | gates with their HVAC state, desired state, current and next window |
| PUT/DELETE | `/gates/{id}` | |
| PUT | `/gates/{id}/mode` | manual override |
| GET | `/gates/{id}/plan?from=&to=` | flights, windows, commands |
| GET/POST | `/flights` | the board (default −3 h … +24 h); one flight as a record |
| PUT | `/flights/{id}/passengers` | passengers by hand |
| DELETE | `/flights/{id}` | |
| GET | `/fields` | the mapping's fields |
| GET/POST, GET/PUT/DELETE | `/connectors`, `/connectors/{id}` | AODB connectors |
| POST | `/connectors/{id}/run`, `/import`, `/push` | pull now; CSV; JSON |
| GET/POST, PUT/DELETE | `/systems`, `/systems/{id}` | AGL and BHS |
| GET | `/chargeback`, `/savings`, `/kpis`, `/actions` | `?from=&to=` |

CLI: `openedge airport flights|gates|mode|import|pull|chargeback|savings|kpis|systems`.
MCP: `list_flights`, `save_flight`, `list_gates`, `set_gate_hvac_mode`,
`get_airport_chargeback`, `get_airport_savings`, `get_airport_kpis`.

## Switched off

The routes answer 403 `module_disabled`; the executor, the AODB pulls and
the AGL/BHS watcher skip the organization (its gates are left as they are);
the report sections say the module is off. Nothing is deleted.

## The acceptance run

`test/acceptance/buildings.sh`: two gates on `bldsim.py`'s BACnet device
(bridge HVAC as commandable binary values), a CSV plan of four movements (an
arrival and departure turned on G1, an arrival on G2 then delayed by 20 s,
a cancelled departure) imported twice (idempotent) and updated; lead 15 s,
lag 6 s: each gate is switched on within the lead time (±3 s) and off after
its window, G1 released (back to its relinquish default), G2 written off,
priority 10 held in the device while on, the commands audited; an override
on G2 for 4 s; the PCA used on G1 during the turn billed to AZ101 (the
turn's departure), the 400 Hz on G2 to FR200; an AGL fault as an alarm; the
KPIs.
