# Non-conformities and CAPA

The module `quality_nc` (pack **Qualità**, on by default, requires nothing —
[MODULES.md](../reference/MODULES.md)) records what went wrong once, follows it to a
decision about the material and to the cause, and keeps the evidence:

- **non-conformities (NC)** opened by people (an operator at the machine, a
  customer complaint, a supplier, an audit) or by the platform (an SPC
  subgroup out of statistical control, a sample out of its specification, a
  lot put in quarantine), one open NC per cause;
- the **disposition** of the quantity affected — use as is, rework, repair,
  scrap, return to supplier — approved (signed when the Compliance pack wants
  it) and applied to the **lot** through the traceability's own lot logic;
- **CAPA** after 8D: from one or many NCs, root cause analysis with the
  **5 Whys** and the **Ishikawa** (6M) diagram, containment, corrective and
  preventive actions with owners, due dates and evidence, the
  **effectiveness check** after N days, a signed closing and the **8D report**
  as a PDF through the report registry;
- **owners and due dates** with reminders and escalation by email and push;
- the **KPIs**: NCs by status, Pareto by defect, machine, article, supplier,
  source or 6M category, the **cost of poor quality**, CAPA closed on time.

Code: [`internal/qms`](../../internal/qms) (state machines, lot effect, store,
KPIs, due dates, report sections, signed records),
[`internal/mesroles`](../../internal/mesroles) (quality managers),
handlers in [`internal/handlers/quality_nc.go`](../../internal/handlers/quality_nc.go),
wiring in [`services/core-api/quality_labor.go`](../../services/core-api/quality_labor.go),
tables in [`internal/db/quality_labor.go`](../../internal/db/quality_labor.go).
UI: **Qualità › Non conformità** (`/quality/nc`), **CAPA** (`/quality/capa`),
**Cruscotto qualità** (`/quality/dashboard`), **Impostazioni › Moduli ›
Qualità e CAPA** (`/settings/modules/quality`), a card on the operator panel,
the lot's state on **Tracciabilità**.

## Who does what

| | Any member | NC/CAPA owner | Quality manager or administrator |
|---|---|---|---|
| Open an NC, add photos and defects | ✓ | ✓ | ✓ |
| Change an NC (while open: its reporter) | | ✓ | ✓ |
| Investigate, propose the disposition, close | | ✓ | ✓ |
| Assign, approve or reject the disposition, cancel | | | ✓ |
| Open a CAPA, close it, cancel it | | | ✓ |
| Write the 8D, plan, verify, record the check | | ✓ | ✓ |
| Complete a CAPA action with its evidence | action owner | ✓ | ✓ |
| Defect catalog | | | ✓ |
| Settings, quality managers | | | administrators |

Quality managers are users given the role (`mes_user_roles`, role
`quality_manager`) in the settings page or with `POST /api/nc/managers`.

## Non-conformities

| | |
|---|---|
| `number` | `NC-{year}-{00001}`, per organization |
| `source` | `spc`, `sample_failed`, `lot_quarantine` (automatic); `operator`, `customer`, `supplier`, `audit`, `internal` |
| `severity` | `minor`, `major`, `critical`: the due date by default (settings `due_days`) |
| what it names | the order and operation, the lot (by id or code), the machine, the SPC characteristic and sample, the article, the supplier, the customer — each checked to be the organization's; the order's article and machine, the lot's item, supplier and unit fill themselves in |
| `qty_affected`, `uom`, `unit_cost`, `other_cost` | the quantity to dispose of and what it costs |
| defects | codes of the organization's catalog with their quantities |
| photos and documents | JPEG, PNG, WebP, HEIC, PDF, text, the type read from the bytes, at most `attachment_max_kb` (5 MB) and 20 |
| `owner`, `due_at` | who follows it and by when |
| `occurrences` | how many times the cause came back while it was open |
| custom fields | entity `nonconformity` ([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) |

States:

```
open ──investigate──▶ investigating ──propose──▶ disposition ──approve──▶ approved ──close──▶ closed
  │                       │    ▲                    │ reject
  └──────propose──────────┼────┼────────────────────┘
  └── close (nothing to dispose: no quantity, no lot) ──────────────────────────────────▶ closed
  cancel (open, investigating, disposition; a reason) ─────────────────────────────────▶ cancelled
```

Every change is in the NC's history (append-only: an `UPDATE` of
`quality_nc_events` is refused by the database) and in the audit trail
(`quality.nc.*`).

### Automatic NCs, one per cause

| Cause | Opens | Dedupe key |
|---|---|---|
| an SPC subgroup that breaks a rule ([MES.md](MES.md#spc)) | `spc`, the characteristic's machine, the sample's order and lot, the rules broken | `spc:{characteristic}` |
| a subgroup with values beyond LSL/USL | `sample_failed`, the quantity = the values out | `sample:{characteristic}` |
| a lot put in quarantine (by hand, the API, the CLI, an import) | `lot_quarantine`, the lot's quantity, item and supplier | `lot:{lot}`, and none while any NC is open on the lot |

A unique index keeps one open NC per key: when the cause comes back while
its NC is open, the NC gets one more occurrence (and the history says
which sample) instead of a second NC — also with two core-api judging the
same sample. Closing or cancelling the NC frees the key. Each rule can be
switched off (settings `auto_spc`, `auto_sample_failed`,
`auto_lot_quarantine`); the automatic NCs take `auto_severity`.

An NC that names a lot puts it in quarantine (`quarantine_on_open`), through
the traceability's lot logic — so the lot's own hook sees an NC already open
and opens no other.

### Disposition and the lot

A disposition is a set of lines (`decision`, `qty`, `cost`, `notes`) whose
quantities add up to the quantity affected (any, when none was given).
Scrap and returns cost their quantity × the NC's unit cost unless a cost is
given; rework and repair cost what is entered. A return needs the NC's
supplier.

Approving it applies it to the lot (`internal/qms.PlanLotEffect`, recorded
on the NC as `lot_effect` and in the lot's notes):

| What is left | Lot |
|---|---|
| nothing (all scrapped or returned) | quantity 0, state `scrapped` (`returned` when all of it went back) |
| something, rework or repair to do, or another NC open on the lot | quantity less scrap and returns, stays `quarantine` |
| something, all of it used as it is | quantity less scrap and returns, `released` |

Closing the NC releases a lot it held in quarantine once no other NC is open
on it. A lot gains the states `scrapped` and `returned` (the migration
widens the lots' check).

**Electronic signature (Compliance pack).** Approving a disposition is the
action `nc.disposition` (record `nonconformity`: the NC's article, lot,
quantity, defects and lines): with the `esignature` module on it is
**required by default** and answers `428 signature_required` until the
request carries a signature (password and TOTP when the account has MFA);
the web UI's signature dialog asks for it. Under the two-person rule (of the
signature settings, or the module's own `two_person`) whoever proposed the
disposition cannot approve it. The MCP server never signs: an agent's
approval is refused with `signature_required`. With `esignature` off no
signature is asked.

## CAPA

| D | Discipline | Where |
|---|---|---|
| D1 | team | `team`, `owner_id`, `due_at` |
| D2 | problem | `problem`, the NCs (`nc_ids`) |
| D3 | containment | `containment`, actions of kind `containment` |
| D4 | root cause | `whys` (5 Whys, up to 7 steps), `ishikawa` (causes by 6M: man, machine, method, material, measurement, environment), `root_cause` |
| D5–D6 | corrective actions | actions of kind `corrective`: owner, due date, evidence, attachments |
| D7 | prevention and check | actions of kind `preventive`, the effectiveness check after `effectiveness_days` |
| D8 | closure | `recognition`, the signed closing |

States: `open ─analyze→ analysis ─plan→ actions ─verify→ verification`
(the effectiveness check: `effective` → `close` → `closed`;
`not_effective` → back to `analysis`), `cancel` from any state but closed.
`plan` needs the root cause, `verify` every action done or cancelled and at
least one corrective or preventive done (an action is done with its
evidence: text or an attachment), the check is recorded once its date has
come, `close` needs it effective. Closing is the signed action `capa.close`
(required by default with `esignature` on).

**8D report.** `GET /api/capa/{id}/8d.pdf?lang=it|en` fills the shipped
template `capa-8d` (eight sections of type `quality_8d`, `params`
`{"capa_id": n, "d": 1..8}`) and renders it with the report engine, like any
report; its generation is audited (`report.generate`, with the SHA-256). The
same section can be used in any template.

## Due dates, reminders, escalation

Every five minutes (`OPENEDGE_QUALITY_DUE_TICK`) on the active server, for
the organizations with the module on:

- an NC, CAPA or open action past its due date: its owner is told once
  (email through the platform's SMTP relay and Web Push);
- still overdue `escalate_after_days` (3) later: the quality managers and
  the administrators are told once, and the NC's history says so;
- a CAPA whose effectiveness check is due: its owner (or the managers) is
  told once.

A new owner, or a new due date, re-arms the reminders. Assignments are
notified at once.

## KPIs

`GET /api/nc/kpis?from=&to=` (90 days by default): NCs opened, closed, open
and overdue now, by source and severity, average days to close, quantity,
the **cost of poor quality** (scrap, rework and repair, returns, other) in
total and by month; CAPA opened, closed, closed on time (by their due date)
and its rate, actions done on time, effectiveness rate.
`GET /api/nc/pareto?group_by=defect|machine|article|supplier|source|category&metric=count|qty|cost`
sorts the groups (the unnamed last) with shares and the cumulative curve.
A defect's cost is the NC's cost shared among its defects by quantity.

## Namespace

`…/{machine}/_events/nc` for an NC of a machine: `nc_id`, `number`, `title`,
`event` (`create`, `occurrence`, `update`, `propose` or the action),
`status`, `previous`, `severity`, `source`, `defects`, `qty`, `uom`, `lot`,
`order`, `occurrences`, `custom` (the fields everybody sees), `ts`.

## Reports

Sections `quality_8d` (above) and `quality_nc_summary` (tiles, the defect
Pareto, the cost of poor quality by month) and the shipped templates
`capa-8d` and `quality-monthly` ([REPORTS.md](REPORTS.md)).

## API

All under `RequireModule(quality_nc)`.

| Method | Path | |
|---|---|---|
| GET | `/api/nc/me` | the caller's role |
| GET, PUT | `/api/nc/settings` | PUT: administrators |
| GET | `/api/nc/people` | the organization's users (owners) |
| GET, POST, DELETE | `/api/nc/managers[/{id}]` | quality managers; POST and DELETE administrators |
| GET, POST, PUT, DELETE | `/api/nc/defects[/{id}]`, POST `/defects/seed` | the catalog; a code in use is deactivated |
| GET, POST | `/api/nc` | `?status=&source=&severity=&asset_id=&lot_id=&order_id=&mine=1&overdue=1&q=&from=&to=` and custom field filters |
| GET, PUT, DELETE | `/api/nc/{id}` | DELETE: administrators, never an NC with an approved disposition |
| PUT | `/api/nc/{id}/disposition` | `{lines, note}` |
| POST | `/api/nc/{id}/actions` | `{action, note, owner_id, due_at}` |
| POST, GET, DELETE | `/api/nc/{id}/attachments[/{att}]` | multipart field `file` |
| GET | `/api/nc/kpis`, `/api/nc/pareto` | |
| GET, POST | `/api/capa` | `?status=&mine=1&nc_id=&overdue=1&q=` |
| GET, PUT | `/api/capa/{id}` | the disciplines |
| POST | `/api/capa/{id}/transition` | `{action, result, notes}` |
| POST, PUT, DELETE | `/api/capa/{id}/actions[/{aid}]` | |
| POST, GET, DELETE | `/api/capa/{id}/attachments[/{att}]`, `/api/capa/{id}/actions/{aid}/attachments[/{att}]` | |
| GET | `/api/capa/{id}/8d.pdf` | |

CLI: `openedge nc list|show|create|dispose|assign|investigate|approve|reject|close|cancel|defects|kpis|pareto`,
`openedge capa list|show|create|root-cause|action|done|analyze|plan|verify|effectiveness|close|cancel|8d`.
MCP: `list_nonconformities`, `create_nonconformity`, `act_on_nonconformity`,
`set_nc_disposition`, `list_defect_codes`, `list_capas`, `create_capa`,
`update_capa`, `act_on_capa`, `get_quality_kpis`.

## Switched off

The routes answer 403 `module_disabled`, no NC opens by itself, the due-date
job skips the organization, the report sections say so, the operator
panel's card and the menu entries disappear. Nothing is deleted.

## Tests

- `internal/qms`: the NC and CAPA state machines, the disposition checks,
  the lot effect, the Pareto; against Postgres (`OPENEDGE_TEST_DSN`) the
  whole life: automatic NCs one per cause, the lot in quarantine and moved
  by the disposition, the two-person rule, a CAPA to its 8D document, the
  KPIs to the cent, the reminders and escalation once, another organization
  reaching nothing.
- `test/acceptance/quality_labor.sh`: an SPC violation on a lot opens the NC
  and quarantines the lot, the disposition is refused without a signature
  and signed with password and TOTP, scrap leaves the lot, the rework holds
  it until closing, the CAPA through its steps to the 8D PDF (read back with
  pypdf), reminders and escalation by email, the namespace, CLI, MCP,
  another organization and the module switched off.

## Limits

- A disposition on a lot an order has already **consumed** is recorded with
  its cost, and the lot stays consumed (released, it could be consumed a
  second time): what it went into is found with the genealogy forward
  ([MES.md](MES.md) Traceability).
- The due-date job (reminders, escalations, effectiveness checks) runs on
  one core-api a tick when several share the database (an advisory lock),
  and each reminder is sent once (a conditional update).
- The disposition moves a lot's quantity and state; it does not change an
  order's counted pieces (the order's scrap comes from its counters and the
  operator).
- The cost of a rework is entered, not taken from the labor clocked on it.
- Reminders go to users with an email address and, with push on, their
  devices; an owner without either is not reached.
