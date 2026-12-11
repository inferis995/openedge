# Maintenance management (CMMS)

The module `cmms` (pack **Produzione**, requires `maintenance`, on by
default — [MODULES.md](../reference/MODULES.md)) extends the maintenance windows into a
maintenance management system: an asset registry, work orders from alarms,
HVAC faults, plans and by hand, the technician's flow on the phone, spare
parts, labor and costs, and the reliability figures. Switching
`maintenance` off switches `cmms` off with it.

- Code: [`internal/cmms`](../../internal/cmms) (state machine, MTBF/MTTR and
  backlog, store, plans, report section), handlers in
  [`internal/handlers/cmms.go`](../../internal/handlers/cmms.go), wiring in
  [`services/core-api/buildings.go`](../../services/core-api/buildings.go),
  tables in [`internal/db/buildings.go`](../../internal/db/buildings.go).
- UI: **Manutenzione → Ordini di lavoro** (`/cmms`), **Cespiti e piani**
  (`/cmms/assets`), **Ricambi** (`/cmms/parts`), and on the phone (the PWA,
  [MOBILE.md](MOBILE.md)) **I miei interventi** (`/m/work-orders`, linked from
  the app's home).

## Assets

An asset has a code (unique in the organization), a name, kind, location,
manufacturer, model, serial, installation date, criticality (1–5), and is
**linked** to what the platform knows of it: a machine (`machine_id`), an
HVAC unit of FDD (`equipment_id`), an airport gate (`gate_id`). Its **run
hours** and **cycles** come from tags (often calculated tags: the integral of
a running state, a counter of starts — [CALCULATED_TAGS.md](CALCULATED_TAGS.md)).

Assets and work orders carry the organization's custom fields (a
supplier's contract number, a failure cause, a permit number): forms,
columns, filters, CSV, reports, the work order on the technician's phone
([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)). A work order's fields are the
technicians' to fill unless a field says otherwise; a plan's work order gets
the defaults.

## Work orders

| | |
|---|---|
| `number` | `WO-{year}-{00001}`, per organization |
| `source` | `manual`, `alarm`, `fdd`, `schedule`, `condition` (with `source_ref`, `plan_id`) |
| `kind` | `corrective` (counts for MTBF/MTTR) or `preventive` (from plans) |
| `priority` | `low`, `medium`, `high`, `urgent` |
| `assignee`, `due_at`, `description`, `notes` | |
| checklist, parts, labor, photos, history | below |

States and actions:

```
open ──assign──▶ assigned ──start──▶ in_progress ──complete──▶ completed ──close──▶ closed
  │                 │                 │      ▲                    │
  └──start──────────┼────────────────▶│ hold │ resume             └──reopen──▶ in_progress
  cancel ◀──────────┴── (open, assigned, on_hold) ──▶ cancelled
```

`start` sets `started_at` the first time (and assigns the one who starts an
unassigned order), `complete` needs **every checklist step done** and sets
`completed_at`, `reopen` clears it, `close` sets `closed_at`. Every change is
in the history (`from`, `to`, action, who, note). Members of the
organization open work orders and carry them out; changing their terms or
deleting them is the administrators'.

- **From an alarm**: `POST /api/cmms/work-orders {"source": "alarm",
  "source_ref": <alarm id>}` — the title and description from the alarm, the
  asset of the alarm tag's machine, the priority from the severity.
- **From an HVAC fault**: `POST /api/fdd/faults/{id}/work-order` (or the
  same with `"source": "fdd"`) — the unit's asset, the priority from the
  severity (critical → urgent, warning → high), the recommended action as
  the checklist, the cost and the evidence in the description; the fault
  points at it.
- One active work order per alarm or fault: a second one answers 409 with
  the first one's id.

**Spare parts** (`/api/cmms/parts`): code, name, unit, stock, minimum stock,
unit cost. A part used on a work order leaves the stock (more than the stock
is refused unless `force`); returning it puts it back. Deliveries and
corrections: `POST /parts/{id}/stock {"delta": n}`.

**Labor**: hours per line (at most 24), at the line's rate or the settings'
(`labor_rate`). The work order's `labor_hours`, `labor_cost`, `parts_cost`
and `total_cost` are kept in step.

**Photos**: `POST /work-orders/{id}/photos` (multipart field `photo`, JPEG,
PNG, WebP or HEIC, the type read from the bytes), stored on the server in the
database, at most `photo_max_kb` (5 MB by default; over it 413) and 20 per
work order; served by `GET /work-orders/{id}/photos/{photo}` to the
organization only.

**Signed closing (Compliance pack)**: an organization with the `esignature`
module can require an electronic signature to close a work order (action
`workorder.close`, off by default; **Compliance → Firme elettroniche**). The
close then answers 428 `signature_required` until it carries one, and the web
UI's signature dialog asks for it. The record signed is the work done —
number, title, asset, completion time, notes, the checklist with who ticked
each step, the parts, hours, cost and photos — not the state, so the
signature stays current after the closing and goes stale only if the work is
changed after a reopening. Under the two-person rule the user who completed
the work order cannot sign its closing. A closed work order can also be
approved on its own (`record.approve`, record type `cmms_work_order`).

**Audit trail**: every change goes to the audit trail, by the handlers'
own records (`cmms.work_order.*`) or, for the routes without one (checklist,
labor, a part returned), by the router's change middleware, which names the
route and its parameters. A photo is recorded by id and size, never its bytes.

## The technician on the phone

`/m/work-orders` lists the work orders assigned to me (`?mine=1`), then one
at a time with big buttons: start, tick the checklist, add hours, take a
photo with the phone's camera (`<input capture>`), complete with notes —
the completion stays disabled while a step is open. Nothing but the API above:
the acceptance run carries out the whole flow as an operator.

## Plans

| Kind | Due |
|---|---|
| `calendar` | every `interval_days` since the last completion (or since the plan was made) |
| `run_hours`, `cycles` | when the asset's run hours or cycles tag has advanced `interval_value` since the last completion (the first reading starts the count; a counter that went back was reset and counts from zero) |

Every 5 minutes (on the active server, skipping the organizations without
the module) each enabled plan that is due and has no open work order makes
one (`schedule` or `condition`, `preventive`, its checklist and priority);
completing it restarts the count. A plan never piles up.

## KPIs

`GET /api/cmms/kpis?from=&to=` (default the last 30 days): work orders
opened and completed, corrective and preventive, the preventive share,
labor hours and cost, parts cost, the **backlog** (open, overdue, by
priority and state, mean age in days), and per asset over the period,
from the corrective work orders completed in it:

- **MTTR** = mean of (completed − started), from the opening when never
  started, clipped to the period;
- **MTBF** = (period − total repair time) / failures;
- availability = (period − repair time) / period.

An asset without failures has neither (the period is too short to say).

## On the namespace

`…/{machine}/_events/workorder` for a work order of an asset linked to a
machine: `work_order_id`, `number`, `title`, `event` (`create` or the
action), `status`, `previous`, `priority`, `source`, `source_ref`,
`assignee`, `asset`, `ts` ([ADR 0001](../adr/0001-unified-namespace.md)).

## Reports

Section `cmms_summary` and the shipped template `cmms-monthly`
([REPORTS.md](REPORTS.md)).

## API

All under `/api/cmms`, `RequireModule(cmms)`.

| Method | Path | |
|---|---|---|
| GET/PUT | `/settings` | `labor_rate`, `currency`, `photo_max_kb` |
| GET/POST, GET/PUT/DELETE | `/assets`, `/assets/{id}` | the asset with its work orders and plans |
| GET/POST, PUT/DELETE | `/parts`, `/parts/{id}` | `?low=1` to reorder |
| POST | `/parts/{id}/stock` | `{delta}` |
| GET/POST, PUT/DELETE | `/plans`, `/plans/{id}` | |
| GET/POST | `/work-orders` | `?status=&mine=1&asset_id=&source=&q=` |
| GET/PUT/DELETE | `/work-orders/{id}` | |
| POST | `/work-orders/{id}/actions` | `{action, assignee?, notes?}` |
| POST, PUT | `/work-orders/{id}/checklist`, `/checklist/{item}` | add a step; `{done, note}` |
| POST, DELETE | `/work-orders/{id}/parts`, `/parts/{line}` | `{part_id, qty, force}` |
| POST | `/work-orders/{id}/labor` | `{hours, who?, rate?, note?}` |
| POST, GET, DELETE | `/work-orders/{id}/photos`, `/photos/{photo}` | |
| GET | `/kpis` | |

CLI: `openedge cmms work-orders|create|assign|start|hold|resume|complete|close|reopen|cancel|check|part|labor|photo|assets|parts|plans|kpis`.
MCP: `list_work_orders`, `create_work_order`, `act_on_work_order`,
`list_cmms_assets`, `list_spare_parts`, `get_cmms_kpis` (and
`create_work_order_from_fault` of FDD).

## Switched off

The routes answer 403 `module_disabled`, the plans make nothing, the FDD
fault's "work order" button and endpoint answer that the module is off,
the report section says so. Nothing is deleted.
