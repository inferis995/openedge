# MES-lite: production orders, downtime, SPC, traceability, ERP

OpenEdge's MES-lite sits on what the platform already has — the plant model
(machines are the `assets` of the Unified Namespace), the counters and run
states read by the drivers, the OEE engine, the shifts, the ISA-18.2 alarm
workflow and the scheduled reports — and adds what a plant floor needs
between the machines and the ERP: orders with their quantities, stops with
their reasons, statistical process control, lot genealogy and the exchange
with the ERP.

It is four vertical modules (docs/reference/MODULES.md), on by default; the
non-conformities and CAPA ([QUALITY_NC.md](QUALITY_NC.md)) and the operator
labor time ([LABOR.md](LABOR.md)) build on them:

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

Batches executed by ISA-88 master recipes, phase by phase on the units, with
their electronic batch record, are the `batch` module on top of these:
[BATCH.md](BATCH.md).

The code: `internal/mes` (logic and queries), `internal/mes/spc` (the
statistics), `internal/mes/erp` (mapping, CSV, JSON), `internal/db/mes.go`
(tables), `internal/handlers/mes.go` (HTTP), `services/core-api/mes.go`
(routes, runtime, namespace, alarms, ERP scheduler).

## Scheduling

The orders and their routings are planned with finite capacity by the module
`scheduling` ([SCHEDULING.md](SCHEDULING.md)): a Gantt of the machines,
draft plans compared, the published plan writing `planned_start` and
`planned_end` on the orders and their operations (and on `…/_order`), checked
against the floor and replanned from now. It adds to the orders a `priority`
(1–9), a `due_at` and a `release_at`, to the operations `alt_asset_ids` and
`transfer_s` (and their planned start and end).

## Custom fields and articles

Orders, the operations of a routing, lots, stops and quality samples carry
the organization's own fields — a job number, the mould and its cavities, a
lot's expiry date, the batch record reference — defined in **Impostazioni ›
Moduli › Campi personalizzati** and found in the forms, the lists (columns,
filters, sort, search), CSV export and import, reports (`mes_orders`
`custom_columns`/`custom_filters`, the `custom_records` section), the
namespace (`…/_order` `custom`), the ERP mapping (`custom.<key>`), the CLI
and MCP. The item master is **Produzione › Articoli** (`articles`, with
production orders). Everything about them: [CUSTOM_FIELDS.md](CUSTOM_FIELDS.md).

## Data model

Every table carries `org_id`; every query filters on it. Created by
`db.MigrateMES`, idempotent, at every start.

| Table | What |
|---|---|
| `production_orders` | code (unique per organization), item, quantity, unit, machine, line, routing (JSON steps), state, good and scrap quantities, counter tags (good/total/scrap), counter range, ideal cycle time, planned and actual times, source (`manual`, `erp:<connector>`), external reference |
| `production_order_counters` | per order and counter role: the last value read and what it added, resets seen |
| `production_order_operations` | the routing as executed: per operation its position, sequence, stage, name, work center, machine, setup and run time standards, quantity, state, good and scrap, counter tags, ERP operation number, started and completed |
| `production_operation_counters` | per operation and counter role, as for the orders |
| `order_events` | state changes and quantities entered, with user, shift, time; an operation's (`kind` `operation`, `operation_id`) |
| `downtime_reasons` | the organization's reason tree: code, name, parent, category (`planned`/`unplanned`), OEE loss category |
| `downtime_detectors` | per machine: from its state (`…/_state`) or a run tag, minimum duration |
| `downtime_events` | a machine's stop: start, end, order, operation and shift at its start, reason, comment, who justified it, `planned_time` (false outside every shift) |
| `quality_characteristics` | chart, subgroup size, sampling (manual/auto), measure tag (and size tag for p/np), interval, LSL/USL/target, baseline window and its limits, rules, alarm severity, open alarm |
| `quality_samples` | subgroups: values or size and defects, order, lot, rules broken; an automatic one's sampling `slot` (unique per characteristic) |
| `lots`, `lot_links` | lots (raw, intermediate, finished; production and expiry dates for the GS1 label, [GS1.md](GS1.md)) and the edges lot → order (`consumed`) and order → lot (`produced`) |
| `articles` | the item master: code, name, description, unit, GTIN ([GS1.md](GS1.md)), active ([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) |
| `custom` (column) | on orders, operations, lots, stops and samples: the organization's custom fields (JSONB) |
| `erp_connectors`, `erp_imports`, `erp_confirmations`, `erp_operation_confirmations`, `erp_runs` | connectors (`rest`, `csv`, `sap`: config, field mapping, encrypted secret), what each imported (reference + content hash), what each confirmed (once per order, once per operation, with the id the ERP gave it), the log of runs |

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

## Routing, executed step by step

A routing is optional. Given, the order runs **operation by operation**
(ISA-95 job order segments):

```json
[{"step":10,"operation":"taglio","asset_id":3,"setup_s":600,"run_s":2.5},
 {"step":20,"operation":"piega","machine":"Pressa 2","run_s":4},
 {"operation":"sbavatura","parallel":true},
 {"step":30,"operation":"collaudo","work_center":"QC","quantity":100,"external_ref":"0030"}]
```

Each step is an operation: its sequence (`step`; numbered 10, 20, … when
absent), what it does, its work center and machine (`asset_id`, or
`machine` by name), its setup time and its run time per unit (seconds: the
operation's ideal cycle), the quantity to make (the order's by default),
counter tags of its own (`good_tag_id`, `total_tag_id`, `scrap_tag_id`;
an operation on the order's machine without any reads the order's), and the
ERP's operation number. Steps with the same number, or marked `parallel`,
form one **stage** and run side by side. The routing may change until the
order starts; then it is executed and cannot.

```
pending ──(previous stage completed)──▶ ready ──start──▶ running ◀──resume── paused
                                                            │ ──pause──▶ ▲
                                                         complete        │
                                                            ▼            │
                                                        completed ◀─complete
```

- Shifts are read on the organization's clock (its time zone, else the
  server's), for the MES and for the OEE's planned time alike.
- The first stage is **ready** when the order is released or started; when
  every operation of a stage is completed the next stage's become ready.
- **Starting** a ready operation starts the order (resumes it when paused);
  one operation is active on a machine at a time (409), and an order without
  a routing cannot start on a machine where an operation is active.
  Pausing the order pauses its running operations.
- **Quantities**: each operation counts from its machine's counter tags while
  it runs (from the counters' value when it starts or resumes, resets and
  rollovers as for orders), and what is entered by hand; a quantity entered
  on the order goes to its active operation. The order's **good** pieces are
  those of its last stage (the fewest of its parallel operations), its
  **scrap** every operation's, its progress good over the ordered quantity.
- **Completion**: the last stage's last operation completes the order;
  completing the order by hand is refused while an operation is not
  completed. Completing the last operation asks for the order's electronic
  signature when the Compliance pack wants one.
- **OEE per operation**: over the stretches it ran, the stops of its machine
  in them (each stop records the operation active on the machine:
  `downtime_events.operation_id`), its run time per unit as the ideal cycle,
  its own good and scrap. The order's OEE adds its operations up (planned,
  run and ideal times), its quality from its own pieces. The loss tree is
  the machines', as before.
- **ERP**: a routing can come with the imported order (`orders.operations`,
  below) and each operation is confirmed when it completes
  (`confirm_operations`, always for SAP).
- **Namespace**: `…/{machine}/_order` carries the operation active on that
  machine (or the order's current one on the order's machine), and
  `…/_events/order` each operation's transition (`operation.ready`,
  `operation.start`, `operation.pause`, `operation.resume`,
  `operation.complete`, `operation.quantity`).

The order's detail lists its operations with their actions; the operator
panel shows the operation active at the machine with large buttons, or the
operations ready to start there.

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

**Pareto** (`GET /api/downtime/pareto`) groups every stop of a period
(clipped to it, summed in the database) by reason, machine, shift, category or OEE loss, with counts, minutes,
shares and the cumulative curve, and the stops still to justify. **MTBF/MTTR**
(`/api/downtime/reliability`): failures are the unplanned and unjustified
stops; MTTR their mean duration; MTBF the planned time (the shifts, or all of
it without shifts) less every stop, over the failures.

**With the OEE engine**: every five minutes the runtime writes the closed stops
of the last two days into the loss tree of each OEE profile measuring the
machine (a profile whose run-time, produced or good tag is bound to it):
source `downtime`, category the reason's OEE loss, `unjustified_stop` while
nobody justified it, none for a planned stop without a loss category. A
justification given later updates the record. Stops outside the shifts are
not written (no planned time, no loss), as the OEE engine leaves unplanned
hours out.

**Planned production time** is the window less the **union** of the
stretches the line is not meant to produce: outside every shift (a profile
that respects shifts), the maintenance windows and the stops of its
machines justified as planned (a profile that respects maintenance). A
planned stop inside a maintenance window, or past the end of the shift, is
left out once — the time was summed before, the overlap left out twice
(`internal/intervals`). Overlapping shifts count once too. A maintenance
window titled as a changeover (`setup`, `cambio`, `changeover`) stays
planned time: the loss tree records it as a setup loss. A stop's loss in the
tree leaves out its part inside a maintenance window (not planned time, so
not a loss), so the tree never holds more than the availability lost.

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

**Several core-api** (high availability, docs/deploy/HIGH_AVAILABILITY.md, or
several behind a balancer) each receive the values and each runtime takes
the automatic samples. A sample belongs to a **sampling slot** (its time
over the interval, aligned on the epoch, so every core-api agrees) and
`quality_samples` keeps one per characteristic and slot (a unique index):
the first stored wins, the others are dropped without an error, and only it
is judged by the rules — one subgroup per interval and no duplicate alarm.

## Traceability

Lots and orders form a bipartite graph: `consumed` (lot → order) and
`produced` (order → lot). `GET /api/traceability/lots/:id/trace?direction=`
walks it **forward** (where a lot went: the orders that used it and what they
made, and on) or **backward** (what a lot is made of), with a depth limit and
cycles stopped. Each order reached carries its machine's process values over
its run (the first 50 orders). A link may name a lot by code and create it on
the way.

The walk reads only the links it crosses, a level at a time, and the lots and
orders it reached in one query each. Without `depth` it goes 20 links deep
(ten orders up or down the genealogy) and stops at 2,000 lots and orders;
`truncated: true` says the genealogy goes on beyond what was answered (the
page says so: a trace from a lot of the last level continues it).

A lot's GS1 label (QR code and GS1-128) and the scanning of GS1 codes that
opens a lot: [GS1.md](GS1.md).

## Operator panel

`/operator-panel`, for a 10" tablet at the machine (it uses the app's
responsive layout and works installed as the PWA): the machine is chosen once
and remembered on the device; the current order with large start, pause,
resume and complete buttons, its pieces and OEE, quick +1/+10 good and +1/+5
scrap; the released orders to start when none runs; for a routing, the
operation active at the machine with its own buttons, or the operations
ready to start there; the stops to justify; the samples due. Each part is
shown only when its module is on.

## ERP connectors

A connector maps the ERP's fields to OpenEdge's (`GET /api/erp/fields`):

- orders: `code`, `external_ref`, `item`, `item_description`, `quantity`,
  `uom`, `machine` (the machine's name), `line`, `planned_start`,
  `planned_end`, `ideal_cycle_s`, `notes`, and the organization's custom
  fields as `custom.<key>` (orders, operations, confirmations and operation
  confirmations alike; a CSV column headed `custom.<key>` is read without a
  mapping; an imported order gets the fields' defaults, its required fields
  are left to fill: [CUSTOM_FIELDS.md](CUSTOM_FIELDS.md));
- confirmations: `code`, `external_ref`, `item`, `status`, `good`, `scrap`,
  `uom`, `machine`, `started_at`, `completed_at`, `closed_at`, and — only
  when the mapping names them — the labor clocked on the order
  (`labor_hours`, `setup_labor_hours`, `labor_operators`,
  [LABOR.md](LABOR.md)), on operation confirmations too;
- `orders.operations`: where an order's routing is (a JSON array:
  `to_ProductionOrderOperation.results` in an OData v2 order with
  `$expand`; in a CSV, a column holding a JSON array), and `operations` its
  fields: `operation` (the ERP's number, "0010": sequence and reference),
  `name`, `work_center`, `machine`, `setup_s`, `run_s`, `quantity` (an
  operation's machine by its name or its work center's; unknown, the
  operation has none and runs by hand);
- `operation_confirmations`: `code`, `external_ref`, `operation`,
  `operation_name`, `work_center`, `machine`, `good`, `scrap`, `uom`,
  `started_at`, `completed_at`, `final` (the last stage's). Given, only the
  fields named are sent.

A field left out maps to the column (or key) of its own name; a dotted name
reads (and writes) nested JSON.

**REST**: `GET pull_url` answers a JSON list (at `items_path`: `""` the
document, `value` OData v4, `d.results` OData v2); each confirmation is
`POST`ed to `push_url` with an `Idempotency-Key`, each operation's (with
`confirm_operations`) to `operation_push_url` (or `push_url`) with a key of
its own; `confirmation_id_path` names the id in the answer, kept with the
confirmation. The token is kept encrypted (`ENCRYPTION_KEY`; without it a
secret is refused with 409), sent as `Authorization: Bearer …` or in another
header, and never returned. Only http(s) URLs without credentials, and
allowed by the outbound policy (below), are accepted.

**CSV**: upload (`POST /api/erp/connectors/:id/import`, the body or the
multipart field `file`) and download (`GET …/export.csv?mark=true`, the
operations' with `kind=operations`), or files:
the scheduled job reads `*.csv` from `$OPENEDGE_ERP_DIR/{org}/{connector}/in`
(moved to `in/done` when read) and writes `…/out/confirmations-<time>.csv`
(and `…/out/operations-<time>.csv`).
Delimiter `;` by default; numbers as `1.234,5` or `1234.5`; dates in the
connector's layout or the usual ones. Exported cells that would start a
formula are quoted.

**Idempotent**: a record already imported with the same content is skipped; a
changed one updates its order (and its routing) while the order has not
started, and is reported after; an order code that exists from elsewhere is
not touched. A confirmation is sent or exported once per order
(`erp_confirmations`), when the order is closed (or completed,
`confirm_on`), and once per operation when it completes
(`erp_operation_confirmations`; the order of a routing is then not
confirmed again as a whole).

**At most once**: each confirmation is **claimed** in the database before it
is sent (a row keyed by connector and order or operation, `status`
`sending`): of two runs or two core-api that meet, one claim wins and the
other skips it. Then, by what became of the send:

| Outcome | `status` | Sent again? |
|---|---|---|
| the ERP accepted it (2xx) | `sent`, with the ERP's id | never |
| the ERP refused it (another answer), or the request never left (no connection, outbound policy) | row deleted | yes, by the next run |
| the request was written and no answer came (timeout, connection cut, a gateway's `502`/`504`) | `unknown` | **no**: check the ERP, then `POST /api/erp/connectors/:id/requeue` |
| core-api stopped mid-send | stays `sending` | no; requeue counts it as abandoned after 15 minutes |

The same confirmation always carries the same key — `Idempotency-Key:
openedge-{org}-{connector}-{order}` (`…-op-{operation}`) on REST, a fixed
UUID in `ExternalSystemConfirmation` on SAP (below) — so a requeued one can
be recognised by an ERP that deduplicates, or looked up by hand in one that
does not. Go's HTTP client never replays a confirmation on its own. A CSV
file or download is claimed the same way: only the claimed confirmations
are written, a file that cannot be written gives its claims back.

With `interval_s` (≥ 60) the
connector runs on its own; each run is claimed in the database, so with
several core-api one runs it. Runs are logged (`GET …/runs`).

### SAP (OData v2 and v4)

A connector of kind `sap` reads production orders from an OData service of
S/4HANA and posts the confirmations to another. The names below are the
examples of the PP services (`API_PRODUCTION_ORDER_2_SRV`, entity set
`A_ProductionOrder_2`; `API_PROD_ORDER_CONFIRMATION_2_SRV`, `ProdnOrdConf2`):
every one is configurable, and has to be checked against the customer's
system (its `$metadata`).

```json
{"name": "S/4HANA", "kind": "sap", "interval_s": 300, "secret": "…",
 "config": {"confirm_on": "closed", "sap": {
   "odata_version": "v2",
   "order_service_url": "https://s4.example.com/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV",
   "orders_entity_set": "A_ProductionOrder_2",
   "orders_query": "$filter=ProductionPlant eq '1010'&$expand=to_ProductionOrderOperation",
   "confirmation_service_url": "https://s4.example.com/sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV",
   "confirmation_entity_set": "ProdnOrdConf2",
   "confirmation_id_fields": ["ConfirmationGroup", "ConfirmationCount"],
   "client": "100", "auth": "basic", "username": "RFC_OPENEDGE",
   "default_operation": "0010", "final_value": "1"}}}
```

- **Authentication**: `basic` (`username`, the secret is the password) or
  `oauth2` (client credentials: `token_url`, `client_id`, `scope`; the
  secret is the client secret, the access token is fetched once per run).
  The secret is kept encrypted with `ENCRYPTION_KEY` (409 without it) and
  never returned. `client` adds `sap-client` to every call.
- **Orders**: `GET {order_service_url}/{orders_entity_set}?{orders_query}`
  (`$format=json` on v2), following `d.__next` (v2) or `@odata.nextLink`
  (v4) for up to `max_pages` pages; the records are at `d.results` (v2) or
  `value` (v4). Imported as any connector's, idempotently, with their
  routing.
- **Confirmations**: one per operation completed, and one per order
  without a routing on `default_operation` when it is closed (or completed,
  `confirm_on`), marked final. Before the first `POST` the connector fetches
  a **CSRF token** (`GET {confirmation_service_url}/` with
  `x-csrf-token: Fetch`) and keeps the session's cookies; the token and the
  cookies go with every `POST` of the run. A `403` (the token expired, or
  `x-csrf-token: Required`) fetches a new token and posts once more; another
  4xx is SAP refusing the confirmation (its message is in the run's log,
  the confirmation stays pending). The ids SAP gives
  (`confirmation_id_fields`, joined by `/`) are kept: a confirmation is
  posted at most once (see **At most once** above). On v2 every
  confirmation carries a UUID fixed per confirmation in
  `ExternalSystemConfirmation` (`external_key_field`, `-` for none): find
  it in SAP before requeueing an `unknown` one.
- **Values**: OData v2 quantities are strings and dates `/Date(ms)/`, v4
  plain numbers and ISO dates; `final` is written as `final_value` ("X" by
  default) or "" for a partial confirmation. The values of
  `FinalConfirmationType` are those of the domain `AUERU_VS`: "" partial,
  "X" final, "1" automatic final (SAP decides by the quantity). Connectors
  saved before this default changed keep the "1" they were saved with.
- **Mapping** — the defaults, each replaced by a field given:

  | OpenEdge | SAP (example) |
  |---|---|
  | orders `code`, `external_ref` | `ManufacturingOrder` |
  | `item`, `quantity`, `uom` | `Material`, `TotalQuantity`, `ProductionUnit` |
  | `planned_start`, `planned_end` | `MfgOrderPlannedStartDate`, `MfgOrderPlannedEndDate` |
  | `operations` | `to_ProductionOrderOperation.results` (v2), `_ProductionOrderOperation` (v4) |
  | operations `operation`, `name`, `work_center`, `quantity` | `ManufacturingOrderOperation`, `MfgOrderOperationText`, `WorkCenter`, `OpPlannedTotalQuantity` |
  | operation confirmations `code`, `operation` | `OrderID`, `OrderOperation` |
  | `good`, `scrap`, `uom`, `final` | `ConfirmationYieldQuantity`, `ConfirmationScrapQuantity`, `ConfirmationUnit`, `FinalConfirmationType` |

  **Sources** (checked 2026-12): every name above, the entity sets and the
  navigation `to_ProductionOrderOperation` are properties of the v2
  services' metadata as published in SAP's generated clients for them —
  the SAP Cloud SDK for JavaScript packages
  `@sap/cloud-sdk-vdm-production-order-v2-service` (`A_ProductionOrder_2`,
  `A_ProductionOrderOperation_2`) and
  `@sap/cloud-sdk-vdm-production-order-confirmation-v2-service`
  (`ProdnOrdConf2`: `OrderID`, `OrderOperation`, `Sequence`,
  `ConfirmationYieldQuantity`, `ConfirmationScrapQuantity`,
  `ConfirmationUnit`, `FinalConfirmationType`, `ConfirmationGroup`,
  `ConfirmationCount`, `ExternalSystemConfirmation`), version 2.1.0; SAP API
  Business Hub, `API_PRODUCTION_ORDER_2_SRV` and
  `API_PROD_ORDER_CONFIRMATION_2_SRV`
  (https://api.sap.com/api/API_PROD_ORDER_CONFIRMATION_2_SRV). The values of
  the final flag: domain `AUERU_VS` (https://www.sapdatasheet.org/abap/doma/aueru_vs.html).
  The v4 names were not checked against a published v4 metadata: check them
  on the customer's system.

- **Machines**: an operation's machine is the machine named after its work
  center (name the machines after the work centers).

### Outbound connections

Every URL an organization or an administrator gives the platform — the ERP
REST and SAP connectors, the OAuth token URL, the AODB pull
(docs/modules/AIRPORT.md), the webhooks, Slack, Teams, InfluxDB — follows one
policy (`internal/netguard`):

- **always refused**: loopback (the server itself), link-local
  (`169.254.0.0/16`, `fe80::/10`), the cloud metadata services
  (`169.254.169.254`, `fd00:ec2::254`, `100.100.100.200`), multicast,
  unspecified and `0.0.0.0/8`;
- **private networks** (`10/8`, `172.16/12`, `192.168/16`, `100.64/10`,
  `fc00::/7`) refused when the global setting `outbound_block_private` is
  true (`PUT /api/system/settings`, or the switch on Impostazioni ›
  Sicurezza, next to the MQTT forwards' one); without it,
  `OPENEDGE_OUTBOUND_BLOCK_PRIVATE` decides: **false on-prem** (the ERP and
  the AODB are on the plant's LAN), **true** in `docker-compose.vps.yml` and
  `docker-compose.coolify.yml` (a shared server, where the LAN behind it is
  nobody's);
- **exceptions**: `OPENEDGE_OUTBOUND_ALLOW`, the server operator's (an
  environment variable, never an organization's): CIDRs or `ip:port`,
  comma-separated (a sidecar on this host: `127.0.0.1:9000`). The metadata
  services cannot be allowed.

A URL is checked when it is saved (400, saying why) and again at every
connection: the name is resolved and every address it has must pass (one
refused refuses the name), then only those are dialed — a name that
answered a public address when it was saved and a private one now (DNS
rebinding) is refused — and every redirect is dialed through the same
check (at most five, http(s) only).

**HTTP proxy**: `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` (or their
lower-case forms) in core-api's environment are followed, as Go's
`http.ProxyFromEnvironment` reads them (loopback destinations never go
through the proxy). Through a proxy it is the proxy that reaches the
destination, so the destination is checked before the request is handed
over: its name is resolved on this server and every address must pass the
policy above; a name that does not resolve here cannot be checked and is
refused (put it in `NO_PROXY` if it is reachable directly, or make it
resolvable). The proxy itself is the operator's choice, like
`OPENEDGE_OUTBOUND_ALLOW`, so it may sit on loopback or on the LAN: it is
refused only on a metadata address, or on a private network while
`outbound_block_private` is on (a SaaS server whose proxy has a private
address lists it in `OPENEDGE_OUTBOUND_ALLOW`, `ip:port`). The check made
here and the proxy's own lookup of the name are two lookups: a name that
rebinds between them is the proxy's to stop.

## Reports

Section types for the report templates (docs/modules/REPORTS.md), registered by
`internal/mes` (`reports.RegisterSection`) and rendered by the PDF and Excel
writers like any other:

| Type | What |
|---|---|
| `mes_oee` | the organization's OEE over the period (hourly snapshots) and each profile's |
| `mes_orders` | the orders active in the period: quantities, state, source, OEE; `params` `custom_columns` and `custom_filters` add custom fields as columns and filters ([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) |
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
| `uns/{org}/{site}/{area}/{line}/{machine}/_order` | retained: the machine's current order (`order_id`, `code`, `item`, `status`, `quantity`, `good`, `scrap`, `progress`, `started_at`, `planned_start` and `planned_end` of the published plan, `custom`, `ts`) with, for a routing, its `operation` (`id`, `seq`, `name`, `work_center`, `machine`, `status`, `quantity`, `good`, `scrap`, `progress`, `external_ref`, `custom`), `{"status":"none"}` when none is active; `custom` holds the custom fields everybody sees |
| `…/{machine}/_events/order` | each change of state (`event`: start, pause, resume, complete, close, …, with `previous`) and quantities; an operation's on its machine (`operation.start`, `operation.complete`, … with the `operation`) |

`_order` is a reserved level like `_state` and `_oee`: recorded by the
namespace sync (cleared when the machine is renamed or removed) and never
publishable by an edge login.

## API

**Lists a page at a time.** The lists that grow without end — orders, stops,
lots, non-conformities, CAPA, labor entries — answer a page (an array, as
always); a full page in the default order carries the header
`X-Next-Cursor`, and `?cursor=<it>` with the same filters answers the next
one, read from the list's index however deep the page (no `OFFSET`). The
web pages show "Carica altri" under the table. A list sorted by a custom
field answers its first page only (`limit` up to 1,000).

`GET /api/production-orders/current` (the operator panel, every three
seconds) answers the order with its OEE and stops, without its history of
events, its process values and its lots: those are the order's page
(`GET /api/production-orders/:id`).

| Method | Path | Who |
|---|---|---|
| GET | `/api/uns/machines` | members (core): the machines with their state |
| GET, POST | `/api/production-orders` | members, admin |
| GET | `/api/production-orders/current?asset_id=` | members |
| GET, PUT, DELETE | `/api/production-orders/:id` | members, admin, admin |
| POST | `/api/production-orders/:id/actions` `{"action","reason"}` | members |
| POST | `/api/production-orders/:id/quantities` `{"good","scrap","reason"}` | members |
| GET | `/api/production-orders/:id/events` | members |
| GET | `/api/production-orders/:id/operations` | members |
| POST | `/api/production-orders/:id/operations/:op/actions` `{"action","reason"}` | members |
| POST | `/api/production-orders/:id/operations/:op/quantities` `{"good","scrap","reason"}` | members |
| GET | `/api/production-orders/current-operation?asset_id=` | members: the machine's active operation and those ready |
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
| GET | `/api/erp/connectors/:id/export.csv?mark=true&kind=operations` | admin |

Every write is audited (`mes.order.start`, `mes.downtime.justify`, …).

## CLI and MCP

```bash
openedge mes orders list [--status running,paused] [--machine 3]
openedge mes orders create --code OP-1 --item ART-42 --qty 1200 --machine 3 --total-tag 41 --scrap-tag 42 --cycle 2.5
openedge mes orders start|pause|resume|complete|close|release|reopen <id> [--reason …]
openedge mes orders qty <id> --good 10 --scrap 2
openedge mes ops list <order-id>
openedge mes ops start|pause|resume|complete <order-id> <operation-id>
openedge mes ops qty <order-id> <operation-id> --good 10 --scrap 1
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
`add_order_quantity`, `list_order_operations`, `set_operation_status`,
`add_operation_quantity`, `list_downtime`, `justify_downtime`,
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
  JSON, confirmations as CSV and nested JSON, routings imported (OData
  `$expand`, a CSV column), operation confirmations (v2 and v4 values).
- `internal/mes`, routing: stages (sequential and parallel), transitions,
  quantities from the operations; against Postgres a routing of four
  operations with two in parallel run step by step (counters, a stop
  attributed to its operation, the order paused and resumed, completed by
  its last operation), another organization kept out.
- `internal/mes`, SAP: an `httptest` SAP Gateway that enforces the CSRF
  token and its session cookie (v2 and v4, two pages of orders, basic and
  OAuth2, a token expired and fetched again, a wrong password); against
  Postgres an order imported with its routing, run and each operation
  confirmed once with SAP's ids kept, an order without a routing confirmed
  on the default operation, nothing sent twice, 409 without
  `ENCRYPTION_KEY`; a REST connector confirming operations.
- `internal/mes`, high availability: two runtimes on one database sampling
  the same values store one subgroup per slot (variables and p charts).
- `internal/intervals` and `internal/handlers` (Postgres): planned time with
  overlapping, adjacent and contained stretches, a changeover window, the
  shifts; the loss tree clipped by a maintenance window.
- `internal/netguard`: each refused class, the operator's exceptions,
  rebinding, redirects, a name with one bad address among good ones.
- `test/acceptance/mes.sh` (run by `run.sh`): a Modbus line simulated by
  plcsim (piece counter, scrap counter, run state) runs three orders with
  stops, a micro-stop, a counter reset, a pause and scrap; quantities, quality
  and availability per order, the stops and their Pareto, an ERP CSV order
  imported once, closed and confirmed once, a genealogy over two orders, an
  SPC alarm on the console and cleared, the order on the namespace, the PDF
  report, CLI and MCP, and another organization: 403 with the modules off,
  nothing of ours with them on. Also: an order imported from SAP
  (`sapmock.py`, OData v2 that wants basic authentication and a CSRF token
  bound to its session) with three operations on Cella 1, run step by step
  with each operation's pieces from the line, confirmed once per operation
  with a valid token (a further run, the tokens expired, sends nothing);
  connectors and webhooks refused on loopback and the metadata service; the
  planned time of an OEE profile less the union of a maintenance window and
  an overlapping planned stop, worked out from the recorded intervals; a
  second core-api on the same database and one SPC sample per slot.

## Limits

- One active order (or operation of a routing) per machine.
- An order that a batch runs cannot be completed or closed by hand while its
  batch has not ended (409): it completes with the batch
  ([BATCH.md](BATCH.md)).
- A report's orders section lists the first 1,000 orders that ran in the
  period (the totals and OEE of those), saying so when there are more.
- The dashboards many people poll — the OEE overview (`GET /api/oee`) and
  the check of the published plan (`GET /api/scheduling/status`) — are
  computed once for everybody every 10 s (`OPENEDGE_OEE_OVERVIEW_TTL`,
  `OPENEDGE_SCHED_STATUS_TTL`; 0 computes at every request); an older one is
  answered while a new one is computed, never older than a minute.
  Publishing a plan refreshes its check at once.
- Performance at the size of a large plant, what was measured and what was
  changed: [MES_PERFORMANCE.md](../development/MES_PERFORMANCE.md).
- Downtime detection follows one state per machine; a line of several
  machines is several detectors.
- Automatic SPC samples are taken from the values core-api receives: values
  dropped by a full queue under load are not in a subgroup.
- A confirmation is sent at most once: one whose outcome is unknown (or
  that core-api stopped sending) waits for someone to check the ERP and
  requeue it (`POST /api/erp/connectors/:id/requeue`); there is no screen
  for it yet.
- The SAP defaults are the examples of the PP services: field names, the
  final flag's value and the navigation to the operations are to be checked
  on the customer's system. Confirmations carry quantities, not activities
  or times.
- Through an HTTP proxy, a destination is checked by resolving its name on
  this server: one that only the proxy can resolve is refused.
