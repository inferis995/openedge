# MES-lite: production orders, downtime, SPC, traceability, ERP

OpenEdge's MES-lite sits on what the platform already has — the plant model
(machines are the `assets` of the Unified Namespace), the counters and run
states read by the drivers, the OEE engine, the shifts, the ISA-18.2 alarm
workflow and the scheduled reports — and adds what a plant floor needs
between the machines and the ERP: orders with their quantities, stops with
their reasons, statistical process control, lot genealogy and the exchange
with the ERP.

It is four vertical modules (docs/MODULES.md), on by default:

| Pack | Module | Requires | API | Pages |
|---|---|---|---|---|
| Produzione | `production_orders` | | `/api/production-orders`, `/api/erp` | `/production-orders`, `/operator-panel`, `/settings/integrations/erp` |
| Produzione | `downtime` | `oee` (and so `shifts`) | `/api/downtime` | `/downtime` |
| Qualità | `quality` | | `/api/quality` | `/spc` |
| Qualità | `traceability` | `production_orders` | `/api/traceability` | `/traceability` |

`downtime` requires `oee` because its stops feed the OEE loss tree and its
planned stops leave the OEE's planned time; `traceability` requires
`production_orders` because lots are consumed and produced by orders. An
organization with a module off gets `403 module_disabled` on its routes, its
background work skips it (counters, detection, automatic samples, the ERP
scheduler, the loss tree), the CLI and MCP say *module "x" is switched off*,
and its menu entries and panel sections disappear. Data is kept.

The code: `internal/mes` (logic and queries), `internal/mes/spc` (the
statistics), `internal/mes/erp` (mapping, CSV, JSON), `internal/db/mes.go`
(tables), `internal/handlers/mes.go` (HTTP), `services/core-api/mes.go`
(routes, runtime, namespace, alarms, ERP scheduler).

## Data model

Every table carries `org_id`; every query filters on it. Created by
`db.MigrateMES`, idempotent, at every start.

| Table | What |
|---|---|
| `production_orders` | code (unique per organization), item, quantity, unit, machine, line, routing (JSON steps), state, good and scrap quantities, counter tags (good/total/scrap), counter range, ideal cycle time, planned and actual times, source (`manual`, `erp:<connector>`), external reference |
| `production_order_counters` | per order and counter role: the last value read and what it added, resets seen |
| `order_events` | state changes and quantities entered, with user, shift, time |
| `downtime_reasons` | the organization's reason tree: code, name, parent, category (`planned`/`unplanned`), OEE loss category |
| `downtime_detectors` | per machine: from its state (`…/_state`) or a run tag, minimum duration |
| `downtime_events` | a machine's stop: start, end, order and shift at its start, reason, comment, who justified it, `planned_time` (false outside every shift) |
| `quality_characteristics` | chart, subgroup size, sampling (manual/auto), measure tag (and size tag for p/np), interval, LSL/USL/target, baseline window and its limits, rules, alarm severity, open alarm |
| `quality_samples` | subgroups: values or size and defects, order, lot, rules broken |
| `lots`, `lot_links` | lots (raw, intermediate, finished) and the edges lot → order (`consumed`) and order → lot (`produced`) |
| `erp_connectors`, `erp_imports`, `erp_confirmations`, `erp_runs` | connectors (config, field mapping, encrypted token), what each imported (reference + content hash), what each confirmed (once per order), the log of runs |

`oee_loss_events.source` gains `downtime`; `oee_loss_categories` gains
`unjustified_stop`.

## Production orders

States after ISA-95 (job order dispatch status):

```
planned ──release──▶ released ──start──▶ running ◀──resume── paused
   └────────────start───────────────────▲   │ ──pause──▶ ▲
                                        complete         │
                                            ▼            │
                              completed ──reopen─────────┘
                                  │
                                close ──▶ closed
```

At most one order is active (running or paused) on a machine: starting a
second one answers 409. Start, pause, resume and complete are the operator's
(any member of the organization, audited); creating, changing and deleting
orders is the administrators'.

**Quantities** come from the machine's counter tags while the order runs, and
from what is entered by hand (a correction may be negative; the totals never
go below zero). Any two of total, good and scrap give the third. Each start
and resume takes the counters' current value (core-api's real-time cache) as
its starting point, so what the machine counted before, or while the order was
paused, is not the order's. A counter that goes down was reset (a PLC
restart): what it shows since then is counted. With the counter's largest
value (`counter_max`, 65535 for a 16-bit register) a drop of more than half
the range is a rollover. Every reading is applied under a row lock, so two
core-api reading the same values count each piece once.

**OEE of an order** (`GET /api/production-orders/:id`): over the time it ran
(its running stretches, pauses left out), planned stops (a reason of category
planned) leave the planned time, unplanned ones and those still to justify are
the availability loss; performance is ideal cycle × pieces over run time;
quality is good over total. The detail also carries the stops, the history,
the lots and the **process values** of the machine's tags over the run (min,
average, max, count from the history).

**Routing** is optional: a list of steps (`[{"step":10,"operation":"taglio","asset_id":3}]`)
kept with the order and passed back to the ERP.

## Downtime

A machine's stops are detected by its detector:

- `state`: its state on the namespace (`…/{machine}/_state`, from its state
  tag or the API). `running` runs; `unknown` says nothing; anything else
  (`stopped`, `setup`, `fault`…) is a stop, and the word is kept with it.
- `run_tag`: a tag true or non-zero while the machine runs.

A stop becomes an event once it lasts `min_seconds`, dated when it began;
shorter ones are micro-stops (a performance loss, not downtime). An event is
opened in the database while the machine is stopped (one per machine, by a
unique index), so a restart of core-api picks it up and closes it when the
machine runs again. Each event gets the machine's active order and the shift
running at its start; a stop outside every shift (`planned_time = false`) is
left out of the analyses unless asked (`all_time=true`).

The operator justifies a stop with a reason of the organization's tree (the
panel shows the leaves as big buttons). `POST /api/downtime/reasons/seed`
loads an example tree (breakdowns mechanical/electrical, material shortage,
quality, changeover, cleaning, break, planned maintenance).

**Pareto** (`GET /api/downtime/pareto`) groups a period's stops (clipped to
it) by reason, machine, shift, category or OEE loss, with counts, minutes,
shares and the cumulative curve, and the stops still to justify. **MTBF/MTTR**
(`/api/downtime/reliability`): failures are the unplanned and unjustified
stops; MTTR their mean duration; MTBF the planned time (the shifts, or all of
it without shifts) less every stop, over the failures.

**With the OEE engine**: every five minutes the runtime writes the closed stops
of the last two days into the loss tree of each OEE profile measuring the
machine (a profile whose run-time, produced or good tag is bound to it):
source `downtime`, category the reason's OEE loss, `unjustified_stop` while
nobody justified it, none for a planned stop without a loss category. A
justification given later updates the record. A profile that respects
maintenance also leaves the planned stops of its machines out of its planned
production time, as it does with maintenance windows. Stops outside the
shifts are not written (no planned time, no loss), as the OEE engine leaves
unplanned hours out.

## SPC

A characteristic has a chart:

| Chart | Plots | Subgroup |
|---|---|---|
| X̄-R | means, ranges | 2–25 values (best 2–10) |
| X̄-S | means, standard deviations | 2–25 values (best ≥ 10) |
| I-MR | individuals, moving ranges | 1 value |
| p | fraction defective | defectives out of a size that may vary |
| np | number defective | defectives out of a constant size |
| c | defects | defects per unit of constant size |

**Limits** are computed from the subgroups of a **baseline** window (`POST
…/baseline {"from","to"}`), when the process was in control, and kept: the
subgroups after it are judged against them. Without a baseline the chart shows
trial limits from the points shown and raises no alarm. The factors come from
the d2/d3 table (ASTM E2587) and the gamma function for c4; the unit tests
check them, the limits of every chart and the capability against values
computed independently in Python (`internal/mes/spc/testdata`).

**Capability** (variables charts): Cp, Cpk from the within-subgroup sigma
(R̄/d2, s̄/c4, MR̄/1.128), Pp, Ppk from the overall standard deviation; with
one specification limit only Cpk/Ppk on that side.

**Rules**: Nelson 1–8 (beyond 3σ; 9 on one side; 6 trending; 14 alternating;
2 of 3 beyond 2σ; 4 of 5 beyond 1σ; 15 within 1σ; 8 beyond 1σ) or Western
Electric (1, 5, 6 and 8 on one side). A point of the dispersion chart beyond
its limits counts as rule 1. Each rule is judged on the window ending at the
new subgroup.

**Alarms**: a subgroup that breaks a rule opens an alarm (type `spc`, the
characteristic's severity) on the characteristic's tag — an ordinary
`alarm_events` row, so the ISA-18.2 workflow handles it like any other:
console, acknowledgement with comment, shelving, escalation, notifications,
webhooks, the namespace event. A subgroup back in control clears it. A
characteristic without a tag records its violations but raises no alarm.

**Sampling**: manual (the tablet, the API, the CLI), or automatic from the
measure tag every `interval_s`: for variables charts the last n values read;
for p/np the increase of the defectives counter (tag) over that of the
inspected counter (size tag); for c the increase of the defects counter.
`GET /api/quality/due` lists the manual characteristics whose interval has
passed: what the panel asks the operator to fill.

## Traceability

Lots and orders form a bipartite graph: `consumed` (lot → order) and
`produced` (order → lot). `GET /api/traceability/lots/:id/trace?direction=`
walks it **forward** (where a lot went: the orders that used it and what they
made, and on) or **backward** (what a lot is made of), with a depth limit and
cycles stopped. Each order reached carries its machine's process values over
its run. A link may name a lot by code and create it on the way.

## Operator panel

`/operator-panel`, for a 10" tablet at the machine (it uses the app's
responsive layout and works installed as the PWA): the machine is chosen once
and remembered on the device; the current order with large start, pause,
resume and complete buttons, its pieces and OEE, quick +1/+10 good and +1/+5
scrap; the released orders to start when none runs; the stops to justify; the
samples due. Each part is shown only when its module is on.

## ERP connectors

A connector maps the ERP's fields to OpenEdge's (`GET /api/erp/fields`):

- orders: `code`, `external_ref`, `item`, `item_description`, `quantity`,
  `uom`, `machine` (the machine's name), `line`, `planned_start`,
  `planned_end`, `ideal_cycle_s`, `notes`;
- confirmations: `code`, `external_ref`, `item`, `status`, `good`, `scrap`,
  `uom`, `machine`, `started_at`, `completed_at`, `closed_at`.

A field left out maps to the column (or key) of its own name; a dotted name
reads (and writes) nested JSON.

**REST**: `GET pull_url` answers a JSON list (at `items_path`: `""` the
document, `value` OData v4, `d.results` OData v2); each confirmation is
`POST`ed to `push_url` with an `Idempotency-Key`. The token is kept encrypted
(`ENCRYPTION_KEY`), sent as `Authorization: Bearer …` or in another header,
and never returned. Only http(s) URLs without credentials are accepted.

**CSV**: upload (`POST /api/erp/connectors/:id/import`, the body or the
multipart field `file`) and download (`GET …/export.csv?mark=true`), or files:
the scheduled job reads `*.csv` from `$OPENEDGE_ERP_DIR/{org}/{connector}/in`
(moved to `in/done` when read) and writes `…/out/confirmations-<time>.csv`.
Delimiter `;` by default; numbers as `1.234,5` or `1234.5`; dates in the
connector's layout or the usual ones. Exported cells that would start a
formula are quoted.

**Idempotent**: a record already imported with the same content is skipped; a
changed one updates its order while the order has not started, and is
reported after; an order code that exists from elsewhere is not touched. A
confirmation is sent or exported once per order (`erp_confirmations`), when
the order is closed (or completed, `confirm_on`). With `interval_s` (≥ 60)
the connector runs on its own; each run is claimed in the database, so with
several core-api one runs it. Runs are logged (`GET …/runs`).

### Adding SAP later (not implemented)

An SAP connector is a REST connector with an OData transport:

1. **Read** production orders from the OData service (S/4HANA
   `API_PRODUCTION_ORDER_2_SRV`, entity `A_ProductionOrder_2`):
   `pull_url` = the entity set with `$filter` on the plant and the status,
   `items_path` = `d.results` (v2) or `value` (v4), and a mapping like
   `{"code":"ManufacturingOrder","item":"Material","quantity":"TotalQuantity","uom":"ProductionUnit","planned_start":"MfgOrderPlannedStartDate","machine":"WorkCenter"}`
   (OData v2 dates `/Date(ms)/` are read already).
2. **Confirm** through `API_PROD_ORDER_CONFIRMATION_2_SRV`
   (`ProdnOrdConf2`): needs a CSRF token (`GET` with `x-csrf-token: fetch`,
   then the token and the session cookie on the `POST`), the operation and
   the yield/scrap fields (`ConfirmationYieldQuantity`,
   `ConfirmationScrapQuantity`). That handshake is the only new code: a
   `kind: "sap"` in `store_erp.go` whose `pushREST` fetches the token first.
3. **Authentication**: basic or OAuth client credentials (a token fetched
   before the calls), kept in the connector's encrypted secret.
4. `machine` maps from the work center: name the machines after their work
   centers, or add a mapping table.

## Reports

Section types for the report templates (docs/REPORTS.md), registered by
`internal/mes` (`reports.RegisterSection`) and rendered by the PDF and Excel
writers like any other:

| Type | What |
|---|---|
| `mes_oee` | the organization's OEE over the period (hourly snapshots) and each profile's |
| `mes_orders` | the orders active in the period: quantities, state, source, OEE |
| `mes_downtime` | stops, minutes, to justify, MTBF/MTTR, Pareto by reason (table and chart; `top`) |
| `mes_spc` | each characteristic: subgroups, out of control, mean, Cp, Cpk, Pp, Ppk |
| `mes_interconnection` | per machine: tags and protocol, data in the period (first, last, how many), orders received from the ERP, confirmations returned, commands sent |
| `mes_energy_savings` | the energy savings of the 5.0 credit: with the Energia module on for the organization, the Energy pack's `enpi` section (EnPI against its baseline, when `params` names `enpi_id` or `baseline_id`) and `energy_yoy` (consumption against the year before, `site_id`, `carrier`); with it off or not installed, what to attach instead |

The sections are registered with the report engine's `reports.RegisterSection`
(the same registry the Energia pack uses); their settings travel in
`params`: `{"machines": [3, 4], "characteristics": [7]}` narrow a section (none:
all), and the machines and characteristics are checked against the
organization when the template is saved. Shipped templates (`RegisterTemplate`):
`mes-shift-production` (OEE, orders, downtime Pareto, SPC, alarms) and
`tax-credit-interconnection`, the evidence for the Industria 4.0 /
Transizione 5.0 tax credit: the machines' interconnection with the factory's
information system — automatic data acquisition, orders received from the
ERP, confirmations returned, with dates and times — and the energy savings,
to be attached to the technical appraisal. A section of a switched-off module
says so in the document.

## Unified Namespace

| Topic | What |
|---|---|
| `uns/{org}/{site}/{area}/{line}/{machine}/_order` | retained: the machine's current order (`order_id`, `code`, `item`, `status`, `quantity`, `good`, `scrap`, `progress`, `started_at`, `ts`), `{"status":"none"}` when none is active |
| `…/{machine}/_events/order` | each change of state (`event`: start, pause, resume, complete, close, …, with `previous`) and quantities |

`_order` is a reserved level like `_state` and `_oee`: recorded by the
namespace sync (cleared when the machine is renamed or removed) and never
publishable by an edge login.

## API

| Method | Path | Who |
|---|---|---|
| GET | `/api/uns/machines` | members (core): the machines with their state |
| GET, POST | `/api/production-orders` | members, admin |
| GET | `/api/production-orders/current?asset_id=` | members |
| GET, PUT, DELETE | `/api/production-orders/:id` | members, admin, admin |
| POST | `/api/production-orders/:id/actions` `{"action","reason"}` | members |
| POST | `/api/production-orders/:id/quantities` `{"good","scrap","reason"}` | members |
| GET | `/api/production-orders/:id/events` | members |
| GET, POST | `/api/downtime/events` | members |
| GET | `/api/downtime/events/:id` | members |
| PUT | `/api/downtime/events/:id/justify` `{"reason_id","comment"}` | members |
| GET, POST, PUT, DELETE | `/api/downtime/reasons[/:id]`, POST `/reasons/seed` | members, admin |
| GET, PUT, DELETE | `/api/downtime/detectors[/:id]` | members, admin |
| GET | `/api/downtime/pareto?group_by=&asset_id=&shift_id=&from=&to=` | members |
| GET | `/api/downtime/reliability?asset_id=&from=&to=` | members |
| GET, POST, PUT, DELETE | `/api/quality/characteristics[/:id]` | members, admin |
| GET | `/api/quality/characteristics/:id/chart?from=&to=&limit=` | members |
| POST | `/api/quality/characteristics/:id/samples` | members |
| POST | `/api/quality/characteristics/:id/baseline` | admin |
| GET | `/api/quality/due?asset_id=` | members |
| GET, POST, PUT, DELETE | `/api/traceability/lots[/:id]` | members (delete: admin) |
| GET | `/api/traceability/lots/:id/trace?direction=&depth=&values=` | members |
| POST, DELETE | `/api/traceability/links[/:id]` | members (delete: admin) |
| GET | `/api/erp/fields`, `/api/erp/connectors[/:id]`, `/api/erp/connectors/:id/runs` | members |
| POST, PUT, DELETE | `/api/erp/connectors[/:id]` | admin |
| POST | `/api/erp/connectors/:id/run`, `/api/erp/connectors/:id/import` | admin |
| GET | `/api/erp/connectors/:id/export.csv?mark=true` | admin |

Every write is audited (`mes.order.start`, `mes.downtime.justify`, …).

## CLI and MCP

```bash
openedge mes orders list [--status running,paused] [--machine 3]
openedge mes orders create --code OP-1 --item ART-42 --qty 1200 --machine 3 --total-tag 41 --scrap-tag 42 --cycle 2.5
openedge mes orders start|pause|resume|complete|close|release|reopen <id> [--reason …]
openedge mes orders qty <id> --good 10 --scrap 2
openedge mes downtime list [--machine 3] [--unjustified]
openedge mes downtime justify <event-id> --reason <reason-id> [--comment …]
openedge mes downtime pareto [--by reason|machine|shift|category|loss] [--from … --to …]
openedge mes downtime reasons
openedge mes spc list | chart <id> | sample <id> --values 10.02,9.98,10.01
openedge mes trace <lot-id|lot-code> [--backward]
openedge mes erp list | run <id> | import <id> orders.csv | export <id> [--mark]
```

MCP tools: `list_production_orders`, `get_production_order`,
`create_production_order`, `set_production_order_status`,
`add_order_quantity`, `list_downtime`, `justify_downtime`,
`get_downtime_pareto` (with MTBF/MTTR), `list_downtime_reasons`,
`list_quality_characteristics`, `get_spc_chart`, `add_quality_sample`,
`get_lot_trace`.

## Tests

- `internal/mes/spc`: factors, limits of the six charts, capability and the
  eight rules against `testdata/vectors.json` (Python's `statistics` and
  `math`, a separate rule checker: `testdata/gen_vectors.py`).
- `internal/mes`: the order state machine, counter accounting with resets and
  rollovers, the order OEE, downtime detection (micro-stops, restore,
  minimum), Pareto and MTBF/MTTR, genealogy (forward, backward, depth,
  cycles); against Postgres (`OPENEDGE_TEST_DSN`): an order's life with a
  counter reset and a pause, stops justified and written to the loss tree, an
  SPC alarm raised and cleared, a trace, a CSV round trip, and another
  organization seeing none of it.
- `internal/mes/erp`: mapping, CSV with Italian columns and numbers, OData v2
  JSON, confirmations as CSV and nested JSON.
- `test/acceptance/mes.sh` (run by `run.sh`): a Modbus line simulated by
  plcsim (piece counter, scrap counter, run state) runs three orders with
  stops, a micro-stop, a counter reset, a pause and scrap; quantities, quality
  and availability per order, the stops and their Pareto, an ERP CSV order
  imported once, closed and confirmed once, a genealogy over two orders, an
  SPC alarm on the console and cleared, the order on the namespace, the PDF
  report, CLI and MCP, and another organization: 403 with the modules off,
  nothing of ours with them on.

## Limits

- One active order per machine; a routing is kept, not executed step by step.
- Downtime detection follows one state per machine; a line of several
  machines is several detectors.
- A stop overlapping a maintenance window and justified as planned is left
  out of the OEE's planned time twice.
- Automatic SPC samples are taken from the values core-api receives: values
  dropped by a full queue under load are not in a subgroup.
- The ERP REST client trusts the URL an organization's administrator gives:
  it cannot reach anything the core-api host cannot, but it is not limited to
  public addresses.
