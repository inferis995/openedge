# Custom fields

Every manufacturer keeps something on its records that no product ships
with: a job number and a customer part number on the order, the mould and
its cavities, a lot's expiry date and allergens, the batch record a pharma
order belongs to, the clamping force of a press. Custom fields let an
organization add them itself — no code, no database change — and find them
everywhere the record goes: forms, lists, filters, search, CSV, reports, the
namespace, the ERP, the CLI and MCP.

Custom fields are part of the core (`platform` in [MODULES.md](../reference/MODULES.md)):
every organization has them. The fields of an entity whose module is off are
kept and simply not offered until the module is on again.

Code: [`internal/customfields`](../../internal/customfields) (definitions,
values, validation, list queries, CSV, the report section, presets),
handlers in [`internal/handlers/custom_fields.go`](../../internal/handlers/custom_fields.go)
and [`articles.go`](../../internal/handlers/articles.go), tables in
[`internal/db/custom_fields.go`](../../internal/db/custom_fields.go), routes in
[`services/core-api/custom_fields.go`](../../services/core-api/custom_fields.go).
UI: **Impostazioni › Moduli › Campi personalizzati**
(`/settings/modules/custom-fields`), the shared renderer in
`services/web-ui/src/components/custom-fields`.

## Entity types

| Entity | Records | Module | States (for locks) | Members write it |
|---|---|---|---|---|
| `production_order` | production orders | `production_orders` | planned, released, running, paused, completed, closed | no |
| `order_operation` | the operations of a routing | `production_orders` | pending, ready, running, paused, completed | yes |
| `lot` | lots | `traceability` | available, quarantine, released, blocked, consumed, scrapped, returned | yes |
| `machine` | the plant's machines (`assets`) | core | — | no |
| `article` | the item master (`articles`, new) | `production_orders` | — | no |
| `cmms_asset` | maintenance assets | `cmms` | — | no |
| `work_order` | maintenance work orders | `cmms` | open … cancelled | yes |
| `downtime_event` | machine stops | `downtime` | — | yes |
| `quality_sample` | SPC subgroups | `quality` | — | yes |
| `nonconformity` | non-conformities ([QUALITY_NC.md](QUALITY_NC.md)) | `quality_nc` | open, investigating, disposition, approved, closed, cancelled | yes |
| `capa` | CAPA ([QUALITY_NC.md](QUALITY_NC.md)) | `quality_nc` | open, analysis, actions, verification, closed, cancelled | no |

`production_order`, `lot`, `machine` and `article` can be the target of a
**link** field.

**Articles.** The MES had item codes only. `articles` is a minimal item
master — code (unique per organization), name, description, unit, active —
everything else a company keeps on an article (customer, drawing, material,
shelf life) is a custom field. Page **Produzione › Articoli** (`/articles`),
API `/api/articles` (module `production_orders`), CSV import that creates
the articles it does not know (`code;nome;unità;<fields>`).

## Field types

| Type | Stored as | Rules |
|---|---|---|
| `text` | string (one line, ≤ 1000) | min/max length, regex (RE2, whole value) |
| `long_text` | string (≤ 10 000) | min/max length, regex |
| `number` | number, rounded to `decimals` | unit, decimals (0–6), min, max |
| `integer` | whole number | min, max |
| `boolean` | true / false | — |
| `date` | `YYYY-MM-DD` | — |
| `datetime` | RFC 3339 in UTC | — |
| `choice` | the option's value | options: value, label (it/en), colour |
| `multi_choice` | list of option values, in the options' order | options; min/max count |
| `link` | id of a record of `link_entity` (the organization's) | — |
| `url` | http(s) address | — |
| `email` | address | — |

Values are read leniently from text (a CSV, an ERP, a form): `1.234,5` and
`1234.5`, `31/12/2026`, `sì`/`no`, an option by its value or its label in
either language, a multiple choice as `a|b`, a link by id or by the record's
code. They are stored in one canonical form.

Each field also has: **required**, **default** (given to a new record),
**help** (it/en), **section** (forms group fields by it), **position**
(drag to reorder), **visible_roles** (empty: everybody; `["admin"]`:
administrators only), **editable_roles** and **locked_states**.

## Keys, versions, deletion

- The **key** (`commessa`, `data_scadenza`) is what the value is stored
  under, in the API, CSV, ERP mappings and MQTT. It never changes: renaming
  the label never touches data. A key, once used in an entity, is never
  given to another field.
- Every change of a definition bumps its **version** and is kept in
  `custom_field_definition_versions` (create, update, delete, restore), with
  who and when; an edit made over an older version answers 409.
- The **type** can change only while no record has a value (409 otherwise:
  make a new field).
- **Deleting** a field is a soft delete: it leaves forms, lists, payloads,
  reports and exports; the values stay on the records. The settings page
  shows how many records have a value before deleting. **Restoring** brings
  the field and its values back. A field's key cannot be reused while it is
  deleted (restore it instead).

## Who sees and changes what

- A field is **visible** to everybody, or to administrators only. A user
  never receives the values of a field it does not see — not in a record, a
  list, a CSV, a report, nor on the namespace (which carries only the fields
  everybody sees).
- **Editable**: administrators change every field they see. A user (an
  operator) changes a field that names `user` in `editable_roles`, or — when
  the field names none — the fields of the records members write (operations,
  lots, work orders, stops, samples). An order's, an article's, a machine's
  or an asset's fields are the administrators' unless the field says
  operators may fill it (e.g. a field the operator panel fills).
- **Locked after a state**: in the states listed the value no longer
  changes, for anybody (a batch record reference once the order is
  completed, the mould once it runs). The state that counts is the record's
  before the write.
- **Required** is asked of whoever creates the record by hand. Records the
  platform makes by itself — an order from the ERP, a stop detected from the
  machine, a sample taken from a tag, a lot created on the way by a link, a
  work order of a maintenance plan — get the defaults and leave required
  fields to be filled later. Clearing a required field is refused.
- Sending back a value as it is never fails (a form sends the whole record).

## Where the fields are

**Storage.** A `custom` JSONB column on each record table (`production_orders`,
`production_order_operations`, `lots`, `assets`, `articles`, `cmms_assets`,
`cmms_work_orders`, `downtime_events`, `quality_samples`) with a GIN index
(`jsonb_path_ops`). A trigger keeps `custom_field_values`, a typed copy of
the scalar values (`num` for numbers and links, `txt` for texts, dates,
options, booleans; one row per option of a multiple choice), indexed by
`(org_id, entity, key, num)`, `(org_id, entity, key, txt)` and a trigram
index on `txt`. The application never writes it.

**One validation.** Every writer goes through `customfields.Apply`: the
records' own API (`"custom": {…}` in the body of an order, a lot, a machine,
an article, an asset, a work order, a manual stop or its justification, a
sample, an operation of a routing), the generic values route, the CLI and
MCP (which call the API), the ERP import, the CSV import and the operator
panel. Refused values answer 400:

```json
{"error": "custom fields: colore: \"verde\" is not one of the options", "code": "custom_field_invalid",
 "fields": [{"key": "colore", "label": "Colore", "code": "option", "message": "\"verde\" is not one of the options"}]}
```

Codes: `unknown`, `required`, `type`, `min`, `max`, `regex`, `option`,
`link`, `locked`, `read_only`, `too_long`, `too_big` (64 KB per record).

**Forms.** The shared renderer (`CustomFieldsForm`) draws the fields of a
create or edit dialog in their sections — the new order, lot, article,
asset, work order, machine; the justification of a stop; the sampling form
— and `CustomFieldsCard` shows and edits them on a record's page: the order
detail, an operation of the routing, the selected lot, the work order (also
on the technician's phone), an asset, a machine, and the operator panel's
current order (large controls; the operators' fields editable, the others
read-only, a locked field with its lock).

**Lists.** Orders, articles, lots, assets, work orders and stops offer the
fields as columns (hidden until chosen in **Colonne**), a **Filtri campi**
menu (a choice, yes/no, a contained text, bounds of a number or a date, a
link) and sorting by a column's header. Filters and sort apply on the
server, over every record:

```
GET /api/production-orders?cf.colore=rosso|blu&cf.peso.min=10&cf.consegna.max=2026-12-31&sort=-cf.peso&q=ferrari
```

`cf.<key>=v` (one of, `|`; a text contains v), `cf.<key>.min=`,
`cf.<key>.max=`, `cf.<key>.has=1|0`; `sort=cf.<key>` (`-` descending). The
list's text search (`q`) also searches the text and choice fields.

**CSV.** `GET /api/custom-fields/export/:entity` (the list's filters
apply; `;` and a BOM for Excel; labels in the language asked; numbers and
dates the Italian way) and `POST /api/custom-fields/import/:entity` (a
column `id` or the record's code — `code`/`codice`, `name`/`nome`,
`number`/`numero` — then a column per field, by key or label in either
language; an empty cell clears a value; each line checked and written on
its own and reported). Buttons **Esporta CSV** / **Importa CSV** on the
lists.

**Reports.** A section type `custom_records` (*Elenco con campi
personalizzati*): an entity's records of the period, chosen fields as
columns, filtered by fields (`params`: `entity`, `columns`, `filters` as the
list's query without `cf.`, `sort`, `limit`, `all_time`). The `mes_orders`
section takes `custom_columns` and `custom_filters`. Only fields everybody
sees can be named; the template is refused otherwise. Numbers keep their
value for Excel.

**Namespace.** `…/{machine}/_order` and the `…/_events/order` events carry
the order's fields everybody sees under `custom`, and an operation's under
`operation.custom`; `…/_events/workorder` the work order's. A change of an
order's values republishes `…/_order`.

**ERP.** A mapping names custom fields as `custom.<key>` in `orders`,
`operations` (each operation of an imported routing), `confirmations` and
`operation_confirmations`; a CSV column headed `custom.<key>` is read even
without a mapping. `GET /api/erp/fields` lists the organization's fields of
orders and operations (`custom_orders`, `custom_operations`); the
connector's page shows them next to the standard ones. The ERP's values are
read leniently (Italian numbers and dates, an option by its label) and
checked; a record with a bad value is reported and not imported. SAP
OData works the same way (a mapping to an OData property).

**CLI and MCP.**

```bash
openedge custom-fields entities | list <entity> [--deleted]
openedge custom-fields create production_order --key colore --label Colore --type choice --options "rosso:Rosso:#dc2626,blu:Blu"
openedge custom-fields update <id> --label "Colore finitura" | delete <id> [--yes] | restore <id>
openedge custom-fields presets [apply plastics]
openedge custom-fields get|set <entity> <id> [key=value …]      # key= clears; JSON values accepted
openedge custom-fields export|import <entity> [file.csv]
openedge articles list [--filter cliente=Brembo] | create --code ART-42 --set cliente=Brembo
openedge mes orders create … --set commessa=C-118 ; openedge mes orders list --filter colore=rosso --sort -peso
```

MCP tools: `list_custom_fields`, `create_custom_field`, `delete_custom_field`,
`list_custom_field_presets`, `apply_custom_field_preset`, `get_custom_values`,
`set_custom_values`, `list_articles`, `create_article`; `create_production_order`
takes `custom`, `list_production_orders` takes `filters` and `sort`.

## Settings page

**Impostazioni › Moduli › Campi personalizzati** (administrators): the entity
types on the left with their number of fields (a switched-off module says
so), the fields of the one chosen in their order — drag (or the arrows) to
reorder; each with its type, key, records with a value, who sees it, the
states that lock it. **Nuovo campo** / edit opens the editor: label in
Italian and English, the key proposed from the label (fixed once created),
type, the rules of the type, the option list (label it/en, colour, order,
paste a list; an option in use cannot be removed), required, default, help,
section, who sees and changes it, the states that lock it, the versions —
and on the right a **live preview** of the field as it will look, as an
administrator or an operator, with its rules at work. Deleting asks with
the count of records that keep their value; deleted fields are listed with
**Ripristina**. An empty entity explains what fields are for, with examples.

**Modelli pronti** adds a starter set with one click (never by itself, and
never over a field the organization has): `general` (Commessa, Cliente,
Priorità; Cliente on the article), `food` (lot expiry, the 14 allergens,
storage temperature; shelf life), `automotive` (customer part number,
drawing revision, PPAP level), `plastics` (mould, cavities, material,
colour; the press's clamping force), `pharma` (batch record reference locked
once completed, expiry and retest dates).

## API

| Method | Path | Who |
|---|---|---|
| GET | `/api/custom-fields/entities` | members |
| GET | `/api/custom-fields/definitions?entity=&deleted=1` | members (the fields they see), admin (all, usage, deleted) |
| POST | `/api/custom-fields/definitions` | admin |
| GET, PUT, DELETE | `/api/custom-fields/definitions/:id` (PUT takes `expect_version`) | members, admin, admin |
| POST | `/api/custom-fields/definitions/:id/restore` | admin |
| GET | `/api/custom-fields/definitions/:id/usage`, `/history` | admin |
| PUT | `/api/custom-fields/order` `{"entity","ids"}` | admin |
| GET, POST | `/api/custom-fields/presets`, `/presets/:key` | admin |
| GET | `/api/custom-fields/lookup?entity=&q=&ids=` | members |
| GET, PUT | `/api/custom-fields/values/:entity/:id` `{"custom":{…}}` | members (each field's roles apply) |
| GET | `/api/custom-fields/export/:entity?lang=&cf.…` | the export permission |
| POST | `/api/custom-fields/import/:entity` | admin |
| GET, POST, PUT, DELETE | `/api/articles[/:id]?q=&cf.…&sort=` | members, admin |

Every write is audited (`custom_fields.create|update|delete|restore|reorder|preset`,
`custom_fields.values.set`, `custom_fields.import|export`, `article.*`).

## Performance

The lists stay fast with 100,000 orders of one organization (and 20,000 of
another), 20 custom fields each (5 choices, 5 numbers, 4 texts, 2 dates, 2
booleans, an integer, a multiple choice), the list as the orders page asks
it (LIMIT 200), PostgreSQL 16, 4 vCPU, warm cache
(`internal/customfields/load_test.go`, run by hand with `OPENEDGE_CF_LOAD=1`):

| Query | Rows | Median | Slowest |
|---|---:|---:|---:|
| no filter (the page as it opens) | 200 | 27.9 ms | 28.9 ms |
| choice = rosso | 200 | 27.8 ms | 29.1 ms |
| choice = rosso \| blu and a boolean | 200 | 20.0 ms | 26.9 ms |
| number between 100 and 120 | 200 | 50.3 ms | 58.2 ms |
| date in March | 200 | 65.0 ms | 68.6 ms |
| text contains 'DIS-1234' | 33 | 3.5 ms | 3.8 ms |
| search 'cliente 1234' | 50 | 27.3 ms | 28.5 ms |
| sort by a number | 200 | 45.3 ms | 46.2 ms |
| sort by a number, descending | 200 | 43.4 ms | 50.2 ms |
| sort by a text | 200 | 39.3 ms | 43.6 ms |
| sort by a choice | 200 | 47.9 ms | 50.0 ms |
| choice filter + number sort | 200 | 44.0 ms | 44.4 ms |
| multiple choice contains | 200 | 35.1 ms | 45.7 ms |

Writing the 100,000 orders with their 20 fields took 22.5 s (≈ 4,400
orders/s, the trigger included): 2.44 million typed values; the orders
table is 95 MB, the typed values with their indexes 340 MB.

**Index strategy.** Equality on a choice, a number, a link, a boolean or a
date is a JSONB containment (`custom @> '{"colore":"rosso"}'`) answered by
the GIN index of the record table; bounds, "contains" on a text, "has a
value" and the search read `custom_field_values` through its B-tree indexes
(`(org_id, entity, key, num|txt)`) and its trigram index, and come back as
`id IN (…)`. Sorting reads the value from the record's JSONB (the
organization's rows are read once, the top 200 kept). Every index starts
with the organization, so one tenant's data never slows another's lists.
`internal/customfields/db_test.go` checks with `EXPLAIN` that each kind of
filter is answerable from its index. Without `pg_trgm` (the TimescaleDB
image and the PostgreSQL packages ship it) the search still works, reading
the organization's values.

## Tests

- `internal/customfields`: every type's coercion and refusal, required and
  defaults, regex, min/max, roles (visible, editable, the members' entities),
  locks after a state, the values of deleted fields kept, the list clause,
  presets, CSV formatting; against Postgres (`OPENEDGE_TEST_DSN`): the
  definitions' life (versions, rename, type fixed with values, soft delete
  and restore with the values, history, reorder), the trigger's typed copy,
  organizations kept apart (definitions, values, links, the typed copy, a
  module switched off), filters, sort and search results, the indexes in
  the plans, CSV export and import line by line, presets; the load test.
- `internal/mes`: an order's required, defaulted and locked fields, a user
  refused an administrators' field, the ERP CSV mapping order and routing
  fields to custom fields (and a `custom.<key>` column), the confirmation
  carrying one back, the list's filter/search/sort, lots (required by hand,
  not on the way), another organization.
- web UI (vitest): the client rules (format, roles, checks, what a form
  sends), the renderer (every type, errors, read-only and locked fields,
  values with colours and links), the settings page (list, empty state,
  editor with key from label, options and live preview, deletion with usage).
- `test/acceptance/customfields.sh`: fields defined through the API; orders
  created through the API and through the ERP's CSV with mapped columns;
  validation errors; the operator's view and rights; filters, sort and
  search; the namespace payload; a locked field; the ERP confirmation; CSV
  export and import; a PDF report with custom columns; CLI and MCP; delete
  and restore; another organization seeing none of it.

## Limits

- At most 100 active fields per entity type, 200 options per choice, 64 KB
  of values per record.
- Lists return at most their page size (200 orders by default) after the
  server's filters and sort; the CSV export takes up to 100,000 records.
- A link points at the organization's orders, lots, machines and articles.
- Values are not historized per change; the audit trail records who changed
  which fields of which record.
