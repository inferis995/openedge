# Production scheduling: finite capacity, Gantt, live re-planning

The module `scheduling` (pack **Produzione**, requires `production_orders`,
on by default — [MODULES.md](../reference/MODULES.md)) puts the open production orders
on the machines with **finite capacity**: one operation at a time per
machine, inside each machine's working time, in the order of each routing's
stages, with setups and transfer times. Plans are drafts until published;
drafts are compared ("what if"); the published plan writes the planned start
and end of the orders and their operations, which the operators see in their
panel and on the namespace, and is checked continuously against what the
floor does.

It reuses what the platform has: the orders and their routings executed
operation by operation ([MES.md](MES.md)), the machines of the Unified
Namespace, the shifts, the organization's and the sites' time zones
(`internal/orgzone`), the interval arithmetic of the OEE's planned time
(`internal/intervals`), the maintenance windows and the CMMS work orders
([CMMS.md](CMMS.md)), the downtime detection, the lots on hand, the
organization's custom fields ([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) and the
holiday calendar of the reports' tariff bands.

- Code: [`internal/scheduling`](../../internal/scheduling) (calendar, engine,
  plan checks and KPIs, store), handlers in
  [`internal/handlers/scheduling.go`](../../internal/handlers/scheduling.go),
  routes in [`services/core-api/scheduling.go`](../../services/core-api/scheduling.go),
  tables in [`internal/db/scheduling.go`](../../internal/db/scheduling.go).
- UI: **Produzione › Pianificazione** (`/scheduling`), **Impostazioni ›
  Moduli › Pianificazione** (`/settings/modules/scheduling`), the "Next in the
  plan" card of the operator panel.

## Resources and their time

A **resource** is a machine (`assets`). Each machine has, in
`sched_resources` (Macchine e calendari tab):

| | |
|---|---|
| calendar | `shifts`: the organization's shifts (all, or the ones chosen); `24x7` |
| efficiency | % of the standard speed: run time ÷ efficiency |
| work center | machines of the same work center are alternatives for that center's operations |
| active | left out of planning (a running operation still keeps it) |

A machine's **working time** over the plan's window is its shifts, read on
the clock of its site (else its organization, else the server:
`orgzone`), **less** the union (`intervals`) of:

- the organization's **holidays** (fixed `MM-DD`, single dates, Easter and
  Easter Monday: the reports' holiday calendar), whole local days;
- the **maintenance windows** (module `maintenance`), of the organization
  or the platform: the whole plant;
- the planner's **blocks** (`sched_blocks`): a machine, or the whole plant,
  unavailable (planned maintenance, a trial, a cleaning);
- the **CMMS work orders** (module `cmms`) open, assigned or on hold on an
  asset linked to the machine and due in the window: the machine is kept
  for them `maintenance_minutes` (120) before they are due; one in progress
  holds it from now;
- an **open stop** of the machine (module `downtime`): taken as lasting
  `stop_minutes` (30) more from now.

With the `shifts` module off every machine works around the clock (as the
OEE's planned time without shifts). The Gantt draws what is off shift as
grey and each band (holiday, maintenance, block, CMMS, stop) hatched.

## What is scheduled

Every order of the organization `planned`, `released`, `running` or
`paused`:

- an order with a **routing**: its operations
  (`production_order_operations`), each **stage** after the whole stage
  before (parallel steps share a stage), at least the operation's
  **transfer time** (`transfer_s`: transport, cooling, drying) after it;
- an order **without** a routing: one operation, the order itself, on its
  machine (`ord:<id>`; a routing's operation is `op:<id>`).

An operation's **candidates** are its machine, its **alternative machines**
(`alt_asset_ids`), the machines of its work center (or named after it, as
the ERP import names them). Its duration is the **setup** plus the **run**:
run time per unit × the quantity still to make (quantity − good) ÷ the
machine's efficiency. An operation without a standard time gets
`default_op_minutes` (60) and a warning. A **completed** operation holds no
machine; a **running or paused** one stays on its machine from its start,
its end from the work left (a stop or a slow run shows up as an overrun).

**Setups are sequence-dependent**: an order's **family** is its item, a
custom field of the order (`family_source = custom:<key>`) or nothing.
Between two operations on a machine the setup is the **setup matrix**'s
entry for that change (`sched_setup_matrix`: from a family to another, `*`
for any, on one machine or on all), else none when the families are the
same (`same_family_no_setup`), else the operation's standard setup. A
machine's setup state when the plan starts is the family of what it made
last.

Each order has a **priority** (1 highest … 9, default 5), a **due date**
(`due_at`; the ERP's planned end while no plan was published, then kept as
its due date) and a **release date** (`release_at`, nothing starts before
it), edited on the Orders tab, the API, the CLI. Optional **materials**
(`sched_order_materials`: item and quantity) are checked against the lots on
hand (available or released, less what was consumed) in the order the plan
starts the orders: a shortage is a **warning**, never a block (module
`traceability` keeps the lots).

## The scheduler

`internal/scheduling` does no I/O: `Build` loads a `Problem`, `Schedule`
returns the assignments, the conflicts and the KPIs. It is deterministic
(the same problem, in any order, gives the same plan: every tie is broken
by a total order) and fast.

- **Forward** (from now): a non-delay dispatcher. Among the operations
  whose previous stage is placed, those that could start first compete and
  the **rule** picks one: `edd` (earliest due date, then priority),
  `priority` (then due date), `setup` (the shortest setup on the machine,
  then due date: the same families stay together). The operation goes to
  the candidate machine where it **ends first**, in the earliest gap of the
  machine's timeline that fits it whole — insertion into gaps is checked so
  that the next operation's setup still holds. Work pauses off shift and
  resumes at the next shift; once started, an operation holds its machine
  until it ends.
- **Backward** (just in time): each order with a due date is placed as
  late as it can be, last stage first, ending on its due date; an order
  that cannot make it from now, without a due date, or with work already
  fixed, is scheduled forward after.
- **Pinned** operations (moved by the planner, or pinned on purpose) and
  running ones stay where they are; the rest flows around them.
- An operation that cannot be placed is **unscheduled**, with why:
  `no_resource`, `horizon` (the machines' calendars end first:
  `horizon_days`, 60), `predecessor`.

Benchmark (`go test ./internal/scheduling -bench .`, 5,000 operations of
1,000 five-stage orders, each stage with an alternative, on 50 machines
working two shifts a day, one core of a 2.1 GHz Xeon): EDD 0.50 s, priority
0.57 s, shortest setup 0.83 s, backward 0.03 s. `TestFiveThousandOperationsInSeconds`
fails above 5 s.

**KPIs** per plan: operations placed and not, orders on time and late,
total and largest lateness, utilization (planned work ÷ working hours from
now to the plan's end) overall and per machine, setups and their hours,
makespan, each order's start, end and lateness.

**Conflicts**: errors (two operations overlapping on a machine, a stage
before the previous one ends, a machine that cannot do it, a move onto off
time, into the past or beyond the calendar) stop a plan from being
published and a move from being made; warnings (late, before the release
date, not placed, no standard time, material short) are shown.

## Plans

`sched_plans`: **draft** (as many as wanted: scenarios), **published** (at
most one per organization), **archived** (published before).

- **New plan**: the scheduler runs on the open orders now, with a rule and
  a direction (defaults in the settings), into a draft.
- **Recompute** a draft (another rule or direction too): its pinned
  operations stay.
- **Move** an operation of a draft to a machine and a start: refused with
  its conflicts when it has an error; accepted, it is **pinned**. The Gantt
  checks the move while the bar is dragged (the same rules, in the
  browser); the server checks it again with the setup matrix.
- **Compare** two plans: KPIs side by side, each order's end in both.
- **Publish** a draft: refused while it has errors or plans work in what is
  now the past (recompute it); the published plan before is archived; each
  operation gets `planned_start`/`planned_end` (and one not yet started the
  machine the plan chose), each order its first start and last end. The
  operator panel shows the machine's queue (`GET /machines/:id/queue`), the
  namespace's `…/{machine}/_order` carries `planned_start` and
  `planned_end` for the order and its operation.
- **Replan from now**: a draft from the published plan — its pinned
  operations and those starting inside the **freeze** window
  (`freeze_hours`) stay, running ones stay on their machines with their work
  left, the rest is scheduled again from now.

## Live: is the published plan still feasible?

`GET /status` (the page checks it every 30 s, a banner says when not) sets
the published plan against the MES now:

| Issue | |
|---|---|
| `behind` (error) | an operation planned to start more than `late_tolerance_min` (15) ago has not |
| `overrun` | a running operation will end later than planned by more than the tolerance (its work left, the machine's calendar, an open stop) |
| `capacity` / `precedence` (error) | the overrun runs into the next operation |
| `deviation` | an operation runs on another machine than planned |
| `downtime` | a machine with planned work is stopped |
| `new_work` | operations that are not in the plan (new orders) |

Not feasible means: replan from now.

## Who

Reading (plans, Gantt, status, queues) is every member's: the operators see
what comes next. **Planning** — computing, moving, pinning, publishing,
the orders' terms, the machines' calendars, the matrix, the blocks — is the
administrators' and the **planners**' the administrators name in the
settings (`planners`: users of the organization). The settings are the
administrators'. Every write is audited (`scheduling.plan.publish`,
`scheduling.plan.move`, …). Every table carries `org_id`, every query
filters on it: another organization's plans, orders, machines and queues
answer 404 or nothing.

## API

All under `/api/scheduling` (module `scheduling`: `403 module_disabled`
when off).

| Method | Path | Who |
|---|---|---|
| GET | `/me` | members: `can_plan` |
| GET, PUT | `/settings` | members, admin |
| GET | `/resources` · PUT `/resources/:asset_id` | members · planners |
| GET, PUT | `/setup-matrix` (the whole matrix) | members, planners |
| GET, POST | `/blocks` · DELETE `/blocks/:id` | members, planners · planners |
| PUT | `/orders/:id` `{priority, due_at, release_at, clear_due, clear_release}` | planners |
| GET, PUT | `/orders/:id/materials` | members, planners |
| PUT | `/operations/:id` `{alt_asset_ids, transfer_s}` | planners |
| GET, POST | `/plans` `{name, rule, direction, replan, based_on}` | members, planners |
| GET | `/plans/:id` (`published` for the published one) | members |
| PUT, DELETE | `/plans/:id` | planners |
| POST | `/plans/:id/run` `{rule, direction}` | planners |
| POST | `/plans/:id/moves` `{key, resource, start, dry_run}` | planners (409 with `conflicts`) |
| POST | `/plans/:id/pins` `{key, pinned}` | planners |
| POST | `/plans/:id/publish` | planners (409 with `conflicts`) |
| GET | `/plans/compare?a=&b=` | members |
| GET | `/status` | members |
| GET | `/machines/:id/queue` | members |

## CLI and MCP

```bash
openedge mes schedule list
openedge mes schedule run [--rule edd|priority|setup] [--direction forward|backward] [--name …] [--replan]
openedge mes schedule show [plan-id|published] [--machine 3] [--order OP-1] [--limit 100]
openedge mes schedule rerun <plan-id> [--rule …]
openedge mes schedule move <plan-id> <op:…|ord:…> --machine 3 --start 2026-12-09T08:00:00+01:00 [--dry-run]
openedge mes schedule pin|unpin <plan-id> <key>
openedge mes schedule publish <plan-id>
openedge mes schedule status
openedge mes schedule compare <plan-a> <plan-b>
```

MCP tools: `list_production_schedules`, `get_production_schedule`,
`run_production_schedule`, `move_scheduled_operation`,
`publish_production_schedule`, `get_schedule_status`.

## Tests

- `internal/scheduling`: the calendar (work across the night, backward,
  the end of a shift), precedence and transfer times, one operation at a
  time and the calendar, the three rules, alternative machines and their
  speed, pinned and running operations, backward just in time with its
  forward fallback, what cannot be placed and why, the setup matrix and the
  machine's last family, move validation (capacity, resource, calendar,
  precedence, late as a warning), determinism with the input shuffled, and
  5,000 operations on 50 machines in seconds (with a benchmark).
- Against Postgres (`OPENEDGE_TEST_DSN`): a week of an organization in
  Europe/Rome (shifts on its clock, a maintenance window, a holiday), the
  plan computed twice the same, moves refused and made, a run keeping the
  pinned one, publishing (planned times, the ERP's due date kept),
  the queue, the plan's health going infeasible as the floor runs late,
  replan from now, a stale draft refused, compare, materials, efficiency and
  24/7 calendars, and another organization reading, moving, publishing
  nothing of ours.
- `services/cli`: the tools' endpoints, the plan cut down for an agent, a
  refused move's conflicts, the module off.
- Web UI (vitest): the calendar and the live move check, the time scale;
  the Gantt drawn virtualized (a thousand machines), the keyboard (arrows,
  Shift+arrows to move, Enter, Escape, P), a drag with its live conflicts,
  read-only for operators.
- `test/acceptance/scheduling.sh` (run by `run.sh`): two presses, an order
  with a routing and one without, the plan, moves refused (capacity,
  precedence, machine) and made, a run keeping the pinned move, publishing
  (planned times in the database and on `…/_order`, the panel's queue), the
  order started on the floor and seen running, the press stopped (its state)
  making the plan infeasible, replanning from now and publishing again,
  planners, the CLI and MCP, the rival organization: 403 with the module off,
  nothing of ours with it on.

## Limits

- The scheduler is a heuristic: good, fast and explainable plans, not
  proven optimal ones. A plan is not re-optimized behind the planner's back:
  replanning is an action.
- Capacity is one operation at a time per machine; operators, tools and
  moulds are not resources of their own (a machine per mould, or blocks,
  stand in).
- A running operation's work left comes from its good pieces: without
  counters (or quantities entered) it does not shrink, and the status
  allows it the late tolerance before calling it an overrun.
- The client's live check uses the operation's standard setup on another
  machine; the server's, with the setup matrix, is the one that counts.
- Materials are a warning against the lots on hand; there is no MRP.
