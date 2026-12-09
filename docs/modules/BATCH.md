# Batch control (ISA-88)

OpenEdge runs batches the way ISA-88 (IEC 61512) describes them, on top of
the MES-lite ([MES.md](MES.md)): a **master recipe** says what to make and
how — its procedure, its formula, the equipment it needs, the materials it
takes in and gives out — and is versioned, reviewed and approved with an
electronic signature; a **batch** executes a copy of the approved version
(the control recipe) on the plant's units, phase by phase, downloading the
phases' parameters to the PLCs through the platform's own write path and
completing them on a tag condition, a timer or the operator's confirmation;
everything that happens is written into the **electronic batch record**
(EBR), append-only and chained by hash, which QA reviews and releases with
its signature and prints as a PDF.

It is the module `batch` of the Produzione pack ([MODULES.md](../reference/MODULES.md)),
on by default, needing `production_orders` (a batch makes an order) and
`traceability` (its materials are lots). An organization with it off gets
`403 module_disabled`, its engine skips it, the CLI and MCP say *module
"batch" is switched off*, its menu entries disappear; data is kept.

The code: `internal/batch` (model, state machine, store, engine, record,
reports, signatures), `internal/db/batch.go` (tables),
`internal/handlers/batch.go` (HTTP), `services/core-api/batch.go` (routes,
engine, namespace), `services/cli/cmd/batch.go` (CLI and MCP),
`services/web-ui/src/pages/Batch*.tsx` and `src/components/batch` (UI).

## The model

```
master recipe (code, product)
  └─ version n  (draft → review → approved → obsolete)
       ├─ formula      parameters: key, name, unit, type, default, min, max, fixed
       ├─ materials    key, article, input|output, quantity for the batch size, phase, tolerance %
       └─ procedure
            └─ unit procedure  on an equipment class  (sequence / parallel)
                 └─ operation                          (sequence / parallel)
                      └─ phase                         (sequence / parallel / after)
                           ├─ parameters   tag ← value   written when it starts
                           ├─ condition    the transition: it starts only when it holds
                           ├─ complete     download | tag condition | timer | operator confirmation
                           ├─ record       values the operator enters (min/max: out of them is a deviation)
                           ├─ timeout_s    beyond it, a deviation
                           └─ on_hold / on_restart / on_stop / on_abort   values written then
```

**Equipment classes** (*Produzione › Unità batch*) are what a unit
procedure needs: a reactor, a mixer, a filler. A class names **tag keys**
(`sp`, `cmd`, `done`, `pv`…); its **units** are the organization's machines
(the assets of the namespace), each saying which of its tags each key is. A
recipe speaks of keys, never of tags: one master recipe runs on any unit of
the class, and the batch binds each unit procedure to one unit (the only one
of its class, or the one chosen). A unit procedure whose unit lacks a tag for
a key it uses cannot be bound (`400 unit_tags_missing`). A phase may also
name a tag directly (`tag_id`), for a plant with one unit.

**Order of execution.** At each level — unit procedures, operations,
phases — an element runs after the one before it, unless it is marked
`parallel`: then it runs alongside it, as the steps of a routing do
([MES.md](MES.md)). A phase starts once every phase of the stage before it
is complete (across operations and unit procedures) and its transition
`condition` holds. `after` draws any other graph (the phases it waits for, by
key); a cycle is refused.

**Values.** A value written or compared is a literal or `=key`, the batch's
value of a formula parameter. Formula values are checked against their type
and limits when the batch is made and whenever they change; a `fixed`
parameter does not change.

## Recipe versions

```
draft ──submit──▶ review ──approve──▶ approved ──obsolete──▶ obsolete
  ▲                  │                    │
  └──────reject──────┘          (approving the next version)
```

- A **draft** is edited freely and saved even incomplete; what keeps it from
  review is listed (`problems`), and `submit` refuses it until there is none
  (`400 recipe_invalid` with the list).
- A version in **review** is locked; `reject` (with a reason) sends it back.
- **Approve** makes it the only executable version: the previous approved
  version becomes **obsolete** in the same transaction. Only the approved
  version runs; an obsolete one stays for the batches that ran it.
- `POST …/versions` makes the next draft from a version (at most one draft
  or review at a time); a draft that ran no batch can be deleted, a recipe
  with an approved version cannot (make it obsolete).
- Each version's content (procedure, size, unit, product) has a hash; each
  step of the workflow is kept with who, when, the comment, the hash and the
  signature (`batch_recipe_history`, append-only).
- **Compare** (`GET …/compare?a=&b=`): each parameter, material, unit
  procedure, operation, phase or setting added, removed or changed, by a
  readable path (`formula.temp.max`, `unit_procedures.up1.operations.prep.phases.heat.parameters[0].value`),
  and the order of the elements when it changed.

## Batches

A batch is made from a recipe's approved version (`POST /api/batches`):
its code (generated `RECIPE-yymmdd-NNN` when not given), its size (the
recipe's by default; the materials scale to it), the unit of each unit
procedure, the formula values that differ from the defaults (within their
limits), and the **production order** it makes: one given, or a new one
(code = batch code, item = the recipe's product, source `batch`; like an
ERP's order, it gets the custom fields' defaults and its required fields are
left to fill, [CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) — lots
hang on orders in the genealogy, and the order follows the batch (started
with it, completed when it ends, paused when it is aborted; completing or
closing it by hand while the batch has not ended is refused, 409). The control
recipe — the approved procedure with the tags of the units chosen — is kept
with the batch: changing the master recipe or the classes later does not
change a batch.

### States and commands (ISA-88)

```
idle ──start──▶ running ──hold──▶ held ──restart──▶ running
                  │  ▲                 
               pause resume           running/held/paused ──stop──▶ stopping ──▶ stopped
                  ▼  │                running/held/paused/stopping ──abort──▶ aborting ──▶ aborted
                 paused ──hold──▶ held
running ──(every phase complete)──▶ complete          idle ──stop/abort──▶ stopped/aborted
```

The state machine is the server's: a command the state does not allow
answers `409 batch_transition`. A batch is **active** from its start to its
end, and a unit runs one active batch at a time (`409 unit_busy`).

- **start**: the first phases start. Each phase writes its parameters to
  the unit and waits for each driver's acknowledgement.
- **hold**: the running phases go to their safe state (their `on_hold`
  values written) and stop counting; **restart** brings them back
  (`on_restart`), and downloads that failed are sent again.
- **pause**: what is running finishes, nothing new starts; **resume**.
- **stop**: an orderly end — the running phases stop with their `on_stop`
  values; the batch ends *stopped*, not complete.
- **abort**: the end now — the running phases write their `on_abort`
  values; the batch ends *aborted*.

A phase goes through the same states. **Completion**: `download` (once its
values are acknowledged), `tag` (its condition on the unit's tag holds),
`timer` (seconds, or a formula parameter, counted from the download, held
time left out), `confirm` (the operator confirms, entering the values it
records). A phase over its `timeout_s` opens a deviation and keeps running.

### The engine

core-api's engine works the active batches every second (and at once after
a command or a confirmation; `OPENEDGE_BATCH_TICK` changes the period). Each
batch is worked in a transaction that holds its row (`FOR UPDATE SKIP
LOCKED`): with several core-api ([HIGH_AVAILABILITY.md](../deploy/HIGH_AVAILABILITY.md))
each batch is worked by one at a time and each download is **claimed** once
before it is sent. Values are written outside the transaction through the
same path as a recipe load (gateway check, engineering-unit scaling, type,
the driver's acknowledgement within 5 s), then recorded. A download the unit
refuses, or that gets no answer, holds the phase and the batch with a
**critical deviation**; a claim older than a minute (the server sending it
stopped) is given up the same way. Tag conditions read core-api's current
values (the namespace).

### Deviations

Opened by the engine — a value recorded out of its limits (*major*), a
phase over its time (*minor*), values the unit did not take (*critical*), a
material beyond its tolerance (*minor*) — or reported by an operator
(*minor*, *major*, *critical*, optionally on a phase). Each stays open until
someone who manages recipes (QA) closes it with its resolution. The record
of a batch with an open deviation cannot be released.

### Materials and lots

`POST /api/batches/:id/materials {"material","lot_code"|"lot_id","quantity","phase"}`
records a lot against a material of the recipe: an **input** must be a lot
in the warehouse, of the material's article (`409 wrong_material`) and
available (`409 lot_not_available` in quarantine, blocked or consumed); an
**output** is the lot made (a new code creates it; none given, the batch's
own lot `<batch code>[-<material>]`). Each one is a link of the batch's
order (`lot_links`, docs/modules/MES.md), so the genealogy walks from a raw lot to
the batch and to what it made, and back; `GET /api/batches/lots/:lot` lists
the batches of a lot.

### Release

When the batch has ended (complete, stopped or aborted) and its deviations
are closed, QA reviews the record and **releases** it (`POST …/release`),
signed (`batch.release`): the signature is linked to the record's length
and head hash at that moment. A released record takes nothing more.

## The electronic batch record

Every change of a batch is an **event** of its record, written in the
transaction of the change: its creation (recipe, version and its hash,
size, units, formula, overrides, order), each command (with reason and
signature), each state, each phase's transition, each download and write
with the value of every tag and the driver's acknowledgement, each
confirmation with the values recorded, each parameter change, deviation and
its closing, material and lot, note, the order following, the release.

- **Append-only**: the database refuses `UPDATE` and `DELETE` on
  `batch_events` (a trigger; a database owner can still bypass it, as for
  the audit trail — the chain is what shows it).
- **Chained**: each event carries `prev_hash` and `hash = sha256(prev_hash
  "\n" header "\n" data)`, the header the batch, sequence, kind, phase,
  author and time (UTC, microseconds), the data canonical JSON; the batch
  keeps the head (`ebr_seq`, `ebr_hash`), so an event removed at the end is
  found too. `GET /api/batches/:id/record` returns the events and their
  verification: the first event whose link, sequence or hash does not hold.
- **In the audit trail**: each event is also an audit record
  (`batch.<kind>`) in the organization's own hash chain
  ([COMPLIANCE.md](COMPLIANCE.md)).
- **PDF**: `GET /api/batches/:id/report.pdf?lang=it|en` renders the record
  through the report engine ([REPORTS.md](REPORTS.md)): identification,
  formula, phases with their times and values, materials and lots,
  deviations and their resolutions, the electronic signatures (version
  approval, commands, confirmations, release) and every event with its
  hash, and whether the chain is intact.

### Report sections

| Type | What |
|---|---|
| `batch_record` | one batch's whole record (`params.batch_id`, checked against the organization) |
| `batch_list` | the batches started or ended in the period (`params.recipe_id` to narrow) |

Shipped template `batch-production` (the batches of the period).

## Electronic signatures (21 CFR Part 11)

Four actions of the signature catalog ([COMPLIANCE.md](COMPLIANCE.md)),
configured per organization like the others:

| Action | Record signed | Default |
|---|---|---|
| `batch_recipe.approve` | the version's content (hash) | **required**, two-person rule: the version's author does not approve it |
| `batch.command` | the batch, the command and its reason | off |
| `batch.confirm` | the phase and the values recorded | off |
| `batch.release` | the record up to the release (length and head hash) | **required**, two-person rule: who started the batch does not release it |

A request that needs a signature answers `428 signature_required`; the web
UI opens the signature dialog by itself. The MCP server and API keys never
sign. Phase downloads are writes the batch's start authorized: they are not
asked one by one (`tag.write`).

## Unified Namespace

On each unit (machine) a batch runs on:

| Topic | What |
|---|---|
| `uns/{org}/{site}/{area}/{line}/{machine}/_batch` | retained: the batch running on the unit (`batch_id`, `code`, `recipe`, `version`, `product`, `order`, `status`, `unit_procedure`, `progress`, `phases` of the unit with their `state` and `waiting`, `started_at`, `ts`); `{"status":"none"}` once it has ended |
| `…/{machine}/_events/batch` | each command, state change, phase transition (`phase`), deviation, material, release: `event`, `status`, `previous` |

`_batch` is a reserved level like `_order`: recorded by the namespace sync
(cleared when the machine is renamed or removed) and never publishable by
an edge login.

## Who does what

| Who | What |
|---|---|
| any member | read everything; record materials; report deviations; notes |
| operator (`can_write_tags`) | create batches; start, hold, restart, pause, resume, stop, abort; change formula values within limits; confirm phases |
| engineer / QA (`can_manage_recipes`) | recipes and their workflow (approval signed); close deviations; release records (signed) |
| administrator | everything, and the equipment classes |

## UI

- **Produzione › Batch** (`/batches`): the batches, active first, with what
  needs attention (phases to confirm, deviations open); a new batch from an
  approved recipe (unit, size, formula with its limits, order). The batch
  (`/batches/:id`): command buttons with a confirmation (and the reason for
  hold, restart, stop, abort), the live procedure — unit procedures,
  operations, the phases of a stage side by side, coloured by state, timers,
  downloads, the phase waiting for the operator with its prompt and the
  values to enter —, the formula, materials and lots, deviations, the record
  with its verification, the PDF, the release.
- **Produzione › Ricette master** (`/batch-recipes`): the recipes; a
  recipe's versions, the editor of a draft — the procedure as a tree (add,
  move, delete unit procedures, operations, phases; the phase's parameters,
  completion, condition, values to record, hold/restart/stop/abort values),
  the formula and the materials as tables —, the problems to solve, the
  workflow buttons, the comparison of two versions, the history.
- **Produzione › Unità batch** (`/batch-equipment`): the classes, their
  keys, their units and the tag of each key.
- **Pannello operatore** (`/operator-panel`): the batch running on the
  machine, its phases there, the prompts to confirm and the commands, with
  big buttons for the tablet.

## API

| Method | Path | Who |
|---|---|---|
| GET | `/api/batch-equipment/classes[/:id]` | members |
| POST, PUT, DELETE | `/api/batch-equipment/classes[/:id]` | admin |
| GET | `/api/batch-recipes?q=`, `/api/batch-recipes/:id` (with its history) | members |
| POST, PUT, DELETE | `/api/batch-recipes[/:id]` | `can_manage_recipes` |
| POST | `/api/batch-recipes/validate {"procedure"}` | members: the problems |
| GET | `/api/batch-recipes/:id/versions/:v`, `/api/batch-recipes/:id/compare?a=&b=` | members |
| POST | `/api/batch-recipes/:id/versions {"from"}` | `can_manage_recipes` |
| PUT, DELETE | `/api/batch-recipes/:id/versions/:v` | `can_manage_recipes` (a draft) |
| POST | `/api/batch-recipes/:id/versions/:v/actions {"action","comment"}` | `can_manage_recipes` (approve: signed) |
| GET | `/api/batches?status=&recipe_id=&asset_id=&order_id=&q=`, `/api/batches/:id` | members |
| GET | `/api/batches/active?asset_id=` | members: the batches on a unit, with their phases |
| POST | `/api/batches` | `can_write_tags` |
| POST | `/api/batches/:id/commands {"command","reason"}` | `can_write_tags` |
| PUT | `/api/batches/:id/parameters {"values","reason"}` | `can_write_tags` (idle, held, paused) |
| POST | `/api/batches/:id/phases/:phase/confirm {"values","comment"}` | `can_write_tags` |
| POST | `/api/batches/:id/materials`, `/deviations`, `/comments` | members |
| POST | `/api/batches/:id/deviations/:dev/close {"resolution"}` | `can_manage_recipes` |
| GET | `/api/batches/:id/record`, `/api/batches/:id/report.pdf?lang=` | members |
| POST | `/api/batches/:id/release {"comment"}` | `can_manage_recipes` (signed) |
| GET | `/api/batches/lots/:lot` | members |

Errors carry a `code`: `recipe_invalid` (with `problems`), `version_locked`,
`version_transition`, `version_open`, `no_approved_version`,
`version_not_approved`, `unit_required`, `unit_not_in_class`,
`unit_tags_missing`, `parameter_out_of_limits`, `parameter_fixed`,
`batch_transition`, `unit_busy`, `phase_not_waiting`, `record_invalid`,
`lot_not_found`, `wrong_material`, `lot_not_available`, `open_deviations`,
`batch_not_ended`, `batch_released`, `class_in_use`, `recipe_in_use`.

## CLI and MCP

```bash
openedge batch recipes list | show <id> [version] | diff <id> <a> <b>
openedge batch recipes submit|reject|approve|obsolete <id> <version> [--comment …]
openedge batch list [--status running,held] [--recipe 3]
openedge batch create --recipe 3 [--code …] [--size 200] [--unit reattore=12] [--param temp=70] [--order 9]
openedge batch start|hold|restart|pause|resume|stop|abort <id> [--reason …]
openedge batch show <id>
openedge batch confirm <id> <phase> [--value ph=7.1] [--comment …]
openedge batch material <id> <material> --lot LATTE-01 --qty 200
openedge batch deviation <id> "descrizione" [--severity major] [--phase heat]
openedge batch record <id>          # exit 3 when the chain is broken
openedge batch report <id> [--lang en] [-o file.pdf]
```

MCP tools: `list_batch_recipes`, `get_batch_recipe`, `get_batch_recipe_diff`,
`set_batch_recipe_status`, `list_batches`, `get_batch`, `create_batch`,
`send_batch_command`, `confirm_batch_phase`, `add_batch_material`,
`add_batch_deviation`, `get_batch_record`, `list_batch_equipment`. An action
that needs a signature is refused through MCP (`signature_required`): a
person signs it in the web UI.

## Tests

- `internal/batch` (unit): the state machine and the version workflow, the
  validation of a procedure (every rule), the order of execution (sequence,
  parallel at each level, `after`, cycles), values and comparisons, values
  recorded and formula limits, the comparison of two versions, the event
  hash (canonical form, round trip through the database, every field
  counted).
- `internal/batch` (Postgres, `OPENEDGE_TEST_DSN`): a recipe's workflow
  (incomplete draft, rejection with a reason, approval, the next version
  making the previous obsolete, the history append-only, another
  organization kept out); a batch's life end to end with a fake PLC and a
  controlled clock (formula limits, unit binding, its order, materials and
  lots, a confirmation out of limits, downloads with the formula's values,
  a tag condition, a timer that does not count while held, hold and restart
  values, completion, the order following, genealogy, release refused then
  signed, the record's kinds, chain, audit records, append-only, an altered
  event found, the PDF); a download refused holding the batch, restart,
  abort with its values, the order paused, the namespace notified; two
  engines on one database downloading once.
- `services/web-ui` (vitest): the commands offered and their confirmation
  with a reason, the live procedure with the phase waiting, the
  confirmation with a value out of limits, the editor's helpers.
- `test/acceptance/batch.sh` (run by `run.sh`): plcsim's reactor (setpoint,
  agitator, heating command, temperature, done) runs a master recipe
  approved with the QA manager's signature (the author refused), a batch end
  to end with the formula's values read back from the PLC, a pH out of
  limits, materials and lots, hold and restart, completion, genealogy,
  release with deviations open refused then signed, the chain and the PDF;
  a second batch held by a refused setpoint and aborted, its record altered
  and found; the namespace, CLI, MCP; the module off for another
  organization and nothing of ours visible to it.

## Limits

- A unit runs one active batch at a time; a phase runs on its unit
  procedure's unit.
- Tag conditions compare numbers (a boolean is 0/1); a text tag cannot be a
  condition.
- The engine ticks every second: a phase completes within about a second
  of its condition (plus the driver's scan).
- A unit's state machine in the PLC (ISA-88 phase logic in the controller)
  is driven through values the recipe writes (`parameters`, `on_hold`…);
  there is no built-in handshake beyond the driver's acknowledgement and the
  completion condition.
- A batch whose order has a routing does not drive its operations: the
  order is started and completed as a whole.
