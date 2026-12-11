# Operator labor time

The module `labor` (pack **Produzione**, requires `production_orders`, on by
default — [MODULES.md](../reference/MODULES.md)) records the time people spend on
production orders, their operations and indirect activities, and compares it
with the standard:

- **clocking in and out** from the operator panel (tablet), the phone (the
  PWA, `/m/labor`), a badge or a QR code (a keyboard-wedge reader types the
  code into the field; on a phone the camera reads it where the browser has
  the BarcodeDetector API), the CLI and MCP;
- **several operators on one operation** and **one operator on several
  machines**, the time credited under the organization's **split rule**;
- the entry **stopped at the end of the shift**, the operator warned before;
- **corrections** by supervisors and administrators with a reason, kept with
  the before and after (append-only) and in the audit trail;
- **efficiency** per order and operation (standard against actual), **cost**
  by the hourly rate of the operator or their role (administrators only);
- **CSV export** and the hours on the **ERP confirmations**.

Code: [`internal/labor`](../../internal/labor) (allocation, store, clocking,
corrections, shift end, efficiency, summary, CSV, ERP totals, report
section), [`internal/mesroles`](../../internal/mesroles) (supervisors), handlers
in [`internal/handlers/labor.go`](../../internal/handlers/labor.go), wiring in
[`services/core-api/quality_labor.go`](../../services/core-api/quality_labor.go),
tables in [`internal/db/quality_labor.go`](../../internal/db/quality_labor.go).
UI: **Produzione › Ore operatore** (`/labor`: clocking, register, summary,
efficiency), **Le mie ore** (`/m/labor`, also from the app's home), a card on
the **operator panel**, **Impostazioni › Moduli › Ore operatore**
(`/settings/modules/labor`).

## Operators, roles, activities

- An **operator** is a user of the organization (made on their first
  clocking) or a person with a **badge** and no login, clocked at a shared
  panel. An operator may have a **role** and an **area** (where their time
  goes when the machine has none) and an own **hourly rate**.
- A **role** has an hourly rate; the rate that applies is the operator's,
  else the role's, else the settings' `default_rate`. Rates and costs are
  shown to administrators only, in the API as in the UI.
- An **activity** is `direct` (production), `setup` or `indirect` and is
  clocked on an `operation`, an `order`, a `work_order` (CMMS) or nothing.
  Every organization starts with production, setup, rework, cleaning,
  training, waiting and maintenance; an activity in use is deactivated, not
  deleted.

## Clocking

`POST /api/labor/clock {action, …}`:

| | |
|---|---|
| `action` | `in`, `out`, `switch` (out of everything, in on this) |
| who | the caller, if a user of the organization (the platform's administrator, of no organization, does not clock: 400); `operator_id` (a supervisor of the operator's area, or an administrator); `badge` (any member at a shared panel, unless the settings forbid it: `allow_kiosk`) |
| what | `activity` (code or `activity_id`, production by default), `operation_id` (its order and machine follow), `order_id`, `work_order_id`, `asset_id` |
| out | `entry_id`, or what is named, or every open entry of the operator |

Clocking on what is completed or closed is refused; clocking twice on the
same thing is the same entry (a unique index). The entry records the
machine and its area, the source (`panel`, `mobile`, `badge`, `web`, `cli`,
`api`), and — from the organization's shifts on its clock — the end of the
shift running.

**Codes** (`GET /api/labor/scan?code=`): `OE:OP:<operation id>`,
`OE:ORD:<order id or code>`, `OE:WO:<work order id or number>`,
`OE:ACT:<activity code>`, `OE:M:<machine id>`, `OE:B:<badge>`; any other code
is tried as a badge, an order code, a work order number and an activity
code. Print them as QR codes on the order's traveler, the operation's card,
the badge. The answer names a badge's operator and nothing else.

**The operator panel** shows who is clocked on the machine, a big button to
clock oneself on the machine's running operation (or order) and off, the
shift's end when it is near, and a badge field: a badge clocks its operator
in on the running operation, or out when they are on it already.

## The split rule

How an operator's time is credited while they are clocked on several things
at once (settings `split_rule`):

| Rule | |
|---|---|
| `split` (default) | each moment is shared equally among the entries open at it: the credited total is the operator's time |
| `full` | each entry gets its whole time (one operator tending several machines): the total exceeds the operator's time |
| `exclusive` | clocking on something stops what was running |

Several operators on one operation simply add up. The credited time
(`allocated_s`) is worked out when an entry closes or is corrected, for it
and every entry of the operator it overlaps; an open entry shows its clock
time. A change of rule applies to the entries closed afterwards.

## Shift end

Every minute (`OPENEDGE_LABOR_TICK`) on the active server, for the
organizations with the module on: an entry still open at the end of its
shift is closed there (`auto_stopped`, `stop_reason` `shift_end`; settings
`shift_end_stop`), its operator warned `warn_before_min` (10) before (email
and push, and on the panel); any entry open longer than `max_open_hours`
(12) is closed at that limit (`max_open_hours`), with or without shifts.

**The end of the work** stops it too: when an operation completes, the
entries still open on it are closed then (`stop_reason`
`operation_completed`); when an order is completed or closed, every entry
still open on it (`order_completed`). Nobody is left clocked on work that is
over, its time running on into the efficiency and the hours confirmed to the
ERP.

With several core-api on one database (a pair switching over, several
behind a balancer) each tick of the job is run by one of them (an advisory
lock per job, `cluster.Exclusive`); each stop and warning is conditional on
the entry still being open or not warned, so a tick repeated later finds
the work done.

## Corrections

`PUT /api/labor/entries/{id} {start_at, end_at, activity, order_id,
operation_id, work_order_id, asset_id, note, void, reason}` and
`POST /api/labor/entries` (a forgotten clocking) by a **supervisor of the
entry's area** (`mes_user_roles`, role `labor_supervisor`, an area or the
whole organization) or an administrator — never by the operator. The reason
(3 to 500 characters) is required; the entry is marked `corrected`, its
credited time and its neighbours' are worked out again, and the change is
written to `labor_entry_changes` with who, when, the reason, the entry before
and after (an `UPDATE` of that table is refused by the database) and to the
audit trail (`labor.entry.correct`, `labor.entry.void`, `labor.entry.add`). A
voided entry is kept, credited nothing.

## Efficiency and cost

`GET /api/labor/efficiency?order_id=` (or `?from=&to=`: the orders with
labor in the period):

- **standard** of an operation = (setup time + run time per unit × pieces
  made, good and scrap) × crew (settings `default_crew`, 1); of an order
  without a routing, its ideal cycle × pieces × crew;
- **actual** = the time credited to the operation's `direct` and `setup`
  entries (an open one until now), with the setup apart;
- **efficiency** = standard ÷ actual × 100;
- **cost** = credited hours × rate (administrators).

`GET /api/labor/summary?group_by=operator|activity|order|machine|area|day&from=&to=`
sums direct, setup and indirect hours (entries clipped to the period).

## CSV and ERP

`GET /api/labor/entries.csv` writes the entries the caller sees (`;`,
Italian decimals, a cost column for administrators; cells that would start a
formula are quoted). The **ERP confirmations** carry the labor when the
connector's mapping names its fields (`labor_hours`, `setup_labor_hours`,
`labor_operators`) in `confirmations` or `operation_confirmations` — for a
SAP connector e.g. `"labor_hours": "OpWorkQuantity1"`: the hours credited to
the order or the operation ([MES.md](MES.md#erp-connectors)). A connector
that names none sends what it always sent.

The hours clocked on a **maintenance work order** are added to its labor
(CMMS, at the work order's rate) when the entry closes (settings
`post_to_work_orders`).

## Privacy

What each person sees is decided by the server, not by the page:

- an **operator** sees their own entries, summary and today's hours; the
  panel at a machine shows who is clocked on it now (name and since when);
- a **supervisor** sees and corrects the entries of their areas (or all of
  them, for the whole organization);
- an **administrator** sees everything, with rates and costs.

Someone else's entry is "not found". The namespace carries the operator's
id, never the name. **GDPR**: the entries are personal data of the workers.
Inform them (art. 13 GDPR), keep the purpose to costs, efficiency and the
ERP, and follow the national rules on monitoring at work — in Italy art. 4
of the Workers' Statute (L. 300/1970): an agreement with the workers'
representatives or the labour inspectorate's authorization may be needed.
Set a retention for the entries in your procedures; deleting an
organization deletes them.

## Namespace

`…/{machine}/_events/labor`: `event` (`clock_in`, `clock_out`,
`auto_stop`, `correct`, `void`), `entry_id`, `operator_id`, `activity`,
`kind`, `order`, `operation`, `start`, `end`, `credited_s`, and `summary`:
the operation's `standard_s`, `actual_s`, `setup_s`, `operators`,
`efficiency`, `clocked_now`.

## Reports

Section `labor_summary`: direct, setup and indirect hours by activity, the
efficiency of the period's orders ([REPORTS.md](REPORTS.md)).

## API

All under `RequireModule(labor)`.

| Method | Path | |
|---|---|---|
| GET, PUT | `/api/labor/settings` | PUT: administrators |
| GET | `/api/labor/me` | the caller's operator, open entries, today |
| POST | `/api/labor/clock` | |
| GET | `/api/labor/scan?code=` | |
| GET | `/api/labor/current?asset_id=` | the crew on a machine |
| GET, POST | `/api/labor/entries` | `?from=&to=&operator_id=&order_id=&operation_id=&work_order_id=&asset_id=&open=1&mine=1` |
| GET | `/api/labor/entries.csv` | |
| GET, PUT | `/api/labor/entries/{id}` | with its corrections |
| GET | `/api/labor/summary`, `/api/labor/efficiency` | |
| GET, POST, PUT, DELETE | `/api/labor/activities[/{id}]`, `/roles[/{id}]`, `/operators[/{id}]` | writes: administrators |
| GET, POST, DELETE | `/api/labor/supervisors[/{id}]` | writes: administrators |

CLI: `openedge labor in|out|switch|entries|correct|summary|efficiency|activities|export`.
MCP: `labor_clock`, `list_labor_entries`, `get_labor_summary`,
`get_labor_efficiency`, `list_labor_activities`.

## Switched off

The routes answer 403 `module_disabled`, no entry is stopped or warned, the
ERP confirmations carry no labor, the report section says so, the panel's
card and the menu entries disappear. Nothing is deleted.

## Tests

- `internal/labor`: the split rule against hand-computed intervals, the
  standard and efficiency, who sees and corrects what; against Postgres two
  operators on one operation, one operator on two machines (split and
  exclusive), the shift end warning then stopping an entry, corrections with
  their reason and the append-only record, privacy, efficiency and costs,
  the ERP totals, CSV, another organization.
- `internal/mes/erp`: the labor fields on CSV and JSON confirmations, only
  when mapped.
- `test/acceptance/quality_labor.sh`: two operators and a badge on one
  operation, the efficiency worked out from the entries, the shift end
  (email warning, automatic stop), a correction refused to the operator and
  made with a reason, the operator seeing only their own time, the labor on
  the ERP confirmation, CLI, MCP, another organization and the module off.

## Limits

- One standard crew for every operation (settings); a crew per operation
  or per article is not stored yet.
- The shift is read when the entry starts: a shift changed while an entry is
  open does not move its end.
- An open entry's credited time is its clock time until it closes.
