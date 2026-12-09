# Modules and packs

OpenEdge is one application. It has a **core**, always on, and **vertical
packs** of modules that a global administrator switches on or off for each
organization. There are no licences, prices, expiry dates or limits: every
module is free, and every module is on for a new organization.

The single source of truth is the catalog in
[`internal/modules/modules.go`](../../internal/modules/modules.go). Everything
else reads it: the API gate, the background jobs, the web UI menu and Modules
page, the CLI, the MCP server and the route test.

## The core (always on)

| Key | What |
|---|---|
| `platform` | organizations, system settings, custom fields ([CUSTOM_FIELDS.md](../modules/CUSTOM_FIELDS.md)), dashboard, diagnostics, security, audit, health |
| `edge` | edge boxes with store-and-forward, installer, OTA updates, fleet |
| `plant` | sites, areas, gateways, tags, map, inventory |
| `drivers` | Modbus, S7, OPC UA, MQTT, LoRaWAN, BACnet, KNX, M-Bus, SNMP, EtherNet/IP, wireless M-Bus, IEC 60870-5-104, DNP3 ([DRIVERS.md](../drivers/DRIVERS.md)) and future drivers |
| `alarms` | alarms (ISA-18.2: console, acknowledgement with comments, shelving, out of service, suppression, escalation, on-call, KPIs — [ALARMS.md](../modules/ALARMS.md)), notifications |
| `automation` | calculated tags and rules (`docs/modules/CALCULATED_TAGS.md`) |
| `historian` | tag history, events, exports |
| `trend` | charts and saved trend views |
| `synoptics` | SCADA mimic pages |
| `reports` | CSV exports, the service report, scheduled PDF/Excel reports ([REPORTS.md](../modules/REPORTS.md)) |
| `mqtt` | per-organization MQTT logins and forwarding to external brokers |
| `mobile` | the installable app (PWA), push notifications of alarms, favorites ([MOBILE.md](../modules/MOBILE.md)) |
| `i3x` | the CESMII i3X API (configuration in Impostazioni › Integrazioni › i3X, the explorer in Sistema › Strumenti sviluppatore) |
| `integrations` | InfluxDB, connected apps (OAuth/MCP), API keys, webhooks |
| `users` | users, permissions, invites, SSO, MFA |

Core modules are never gated. High availability is platform configuration
(`docs/deploy/HIGH_AVAILABILITY.md`), not a module.

## The vertical packs

| Pack | Module | Requires | API | Pages |
|---|---|---|---|---|
| Produzione (`production`) | `oee` | `shifts` | `/api/oee` | `/settings/modules/oee-profiles` |
| | `shifts` | | `/api/shifts` | `/shifts` |
| | `recipes` | | `/api/recipes` | `/recipes` |
| | `maintenance` | | `/api/maintenance` | `/maintenance` |
| | `kpis` | | `/api/custom-kpis` | `/kpis` |
| | `production_orders` | | `/api/production-orders`, `/api/erp`, `/api/articles` | `/production-orders`, `/operator-panel`, `/articles`, `/settings/integrations/erp` ([MES.md](../modules/MES.md)) |
| | `downtime` | `oee` | `/api/downtime` | `/downtime` ([MES.md](../modules/MES.md)) |
| | `batch` | `production_orders`, `traceability` | `/api/batches`, `/api/batch-recipes`, `/api/batch-equipment` | `/batches`, `/batch-recipes`, `/batch-equipment`, a card of the operator panel ([BATCH.md](../modules/BATCH.md)) |
| | `scheduling` | `production_orders` | `/api/scheduling` | `/scheduling`, `/settings/modules/scheduling` ([SCHEDULING.md](../modules/SCHEDULING.md)) |
| | `cmms` | `maintenance` | `/api/cmms` | `/cmms`, `/cmms/assets`, `/cmms/parts`, `/m/work-orders` ([CMMS.md](../modules/CMMS.md)) |
| | `labor` | `production_orders` | `/api/labor` | `/labor`, `/m/labor`, `/settings/modules/labor` ([LABOR.md](../modules/LABOR.md)) |
| Edifici/BMS (`buildings`) | `equipment` | | `/api/equipment` | buttons in the BACnet panel |
| | `schedules` | | `/api/gateways/:id/bacnet/devices/:device/schedules` | button in the BACnet panel |
| | `fdd` | `equipment` | `/api/fdd` | `/fdd`, `/fdd/equipment` ([BUILDINGS.md](../modules/BUILDINGS.md)) |
| Analisi avanzata (`analytics`) | `forecast` | | `/api/forecast`, `/api/tags/:id/forecast` | `/forecasts` |
| Utility (`utility`, [UTILITY.md](../modules/UTILITY.md)) | `grid` | | `/api/utility/sites` | `/remote-sites` |
| | `water` | | `/api/utility/water` | `/water` |
| | `renewables` | | `/api/utility/pv`, `/api/gateways/:id/sunspec` | `/pv`, SunSpec button on a Modbus gateway |
| Energia (`energy`) | `energy` | | `/api/energy` | `/energy`, `/energy/meters`, `/settings/modules/energy` ([ENERGY.md](../modules/ENERGY.md)) |
| Qualità (`quality`) | `quality` | | `/api/quality` | `/spc` ([MES.md](../modules/MES.md)) |
| | `traceability` | `production_orders` | `/api/traceability` | `/traceability` ([MES.md](../modules/MES.md)) |
| | `quality_nc` | | `/api/nc`, `/api/capa` | `/quality/nc`, `/quality/capa`, `/quality/dashboard`, `/settings/modules/quality` ([QUALITY_NC.md](../modules/QUALITY_NC.md)) |
| Aeroporti (`airport`) | `airport` | | `/api/airport` | `/airport`, `/airport/gates`, `/airport/chargeback` ([AIRPORT.md](../modules/AIRPORT.md)) |
| Compliance (`compliance`, [COMPLIANCE.md](../modules/COMPLIANCE.md)) | `data_integrity` | | `/api/compliance/audit`, `/api/compliance/retention`, `/api/compliance/integrity`, `/api/compliance/validation-pack` | `/compliance/audit`, `/settings/modules/retention`, `/compliance/validation` |
| | `esignature` | `data_integrity` | `/api/compliance/signatures`, `/api/compliance/signature-actions`, `/api/compliance/account-policy`, `/api/compliance/access-reviews` | `/compliance/signatures`, the signature dialog of every signed action |
| | `haccp` | | `/api/haccp` | `/haccp`, `/haccp/reading` |
| Sicurezza OT e NIS2 (`ot_security`, [ASSESSMENT.md](../modules/ASSESSMENT.md), [OT_ASSETS.md](../modules/OT_ASSETS.md), [OT_IDS.md](../modules/OT_IDS.md), [OT_RISK.md](../modules/OT_RISK.md)) | `assessment` | | `/api/assessments` | `/assessments`, `/assessments/actions`, `/settings/modules/assessment` |
| | `ot_assets` | | `/api/ot-assets` | `/ot/assets`, `/ot/vulnerabilities`, `/settings/modules/ot-assets` |
| | `ot_zones` | `ot_assets` | `/api/ot-zones` | `/ot/zones` |
| | `nis2_incidents` | | `/api/incidents` | `/incidents`, `/settings/modules/nis2`, the *Crea incidente* button of an alarm ([NIS2_INCIDENTS.md](../modules/NIS2_INCIDENTS.md)) |
| | `siem_export` | | `/api/siem` | `/settings/modules/siem` ([SIEM.md](../modules/SIEM.md)) |
| | `ot_ids` | `ot_assets` | `/api/ot-ids` | `/ot/ids`, `/settings/modules/ot-ids` ([OT_IDS.md](../modules/OT_IDS.md)) |
| | `ot_risk` | `ot_zones` | `/api/ot-risk` | `/ot/risk`, `/settings/modules/ot-risk` ([OT_RISK.md](../modules/OT_RISK.md)) |

`oee` requires `shifts`: hourly OEE rows are stamped with the shift, the
by-shift view and `respect_shifts` read them. `downtime` requires `oee`: its
stops feed the OEE loss tree and its planned stops leave the planned time.
`traceability` requires `production_orders`: lots are consumed and produced
by orders. `labor` requires `production_orders`: its time is clocked on
orders and their operations. `quality_nc` needs nothing: the lots and the
SPC it opens NCs from are optional links. `batch` requires both: a batch makes a production order and its
materials are lots. `scheduling` requires `production_orders`: it plans the orders. `fdd` requires `equipment`: its units are equipment templates'
roles. `cmms` requires `maintenance`: it extends the maintenance windows
into work orders, assets and plans. `esignature` requires `data_integrity`: a signature is a record of
the audit trail. `haccp` needs neither: its corrective actions are signed
when `esignature` is on. `assessment` needs nothing: its sign-off is an
electronic signature when `esignature` is on, a simple approval otherwise.
`nis2_incidents` needs nothing: an incident links to an assessment and its
actions share the assessment's `remediation_actions` table, both optional.
`siem_export` needs nothing: it reads the audit trail and the alarms of the
core. `ot_zones` requires `ot_assets`: a zone holds
the inventory's assets and its conformance reads their flows; the assessments' zones refer to inventory zones only when both modules are on. `ot_ids` requires `ot_assets`: its hosts and flows join the inventory and its detections name the inventory's assets and zones. `ot_risk` requires `ot_zones`: a risk is a zone's or a conduit's; the IDS's coverage and the assessments' answers are optional countermeasures. Other links are optional and
are not dependencies (OEE leaves maintenance windows out only when the
profile asks; forecasts use shifts and maintenance as a calendar when they
are there).

## Where a module's pages live

One home per page, by what the page is for:

- **Operational data** — what people fill in or look at while the plant
  runs — stays in the module's group of the main menu: recipes, the shifts
  calendar, production orders, downtime, the FDD equipment. Shifts and
  recipes are edited by supervisors during the week (the
  `can_manage_shifts` and `can_manage_recipes` permissions), not configured
  once, so they are in Produzione and not in the settings.
- **Configuration** — set once by an administrator or an integrator, then
  left alone — lives in Impostazioni › Moduli: the energy tariffs and
  factors (`/settings/modules/energy`), data retention
  (`/settings/modules/retention`) and the OEE profiles
  (`/settings/modules/oee-profiles`: how the OEE of each machine is
  computed) and the custom fields of every module's records
  (`/settings/modules/custom-fields`, core: the fields of a switched-off
  module's records are kept and not offered). They are not repeated in the
  main menu.
- **Developer tools** — the i3X explorer, which browses and writes through
  the API by hand — live in Impostazioni › Sistema › Strumenti sviluppatore
  (`/settings/system/developer`, administrators only). The i3X
  configuration (status, address, credentials, documentation) stays in
  Integrazioni.

Old addresses redirect (`/oee-profiles`, `/i3x`, `/i3x/explorer`, …: the
list is `services/web-ui/src/pages/settings/redirects.ts`), so bookmarks and
links in e-mails keep working.

## What "off" means

- **API**: every route of the module answers `403` with
  `{"error": "...", "code": "module_disabled", "module": "<key>"}`
  (`middleware.RequireModule`). Global administrators are never gated: the
  setting describes what an organization's own users may use.
- **Background jobs**: the jobs of a vertical module skip the organizations
  that switched it off (`modules.OrgsWithout`): forecasts are not computed,
  OEE snapshots, losses and alert rules are not evaluated, the energy days,
  the peak demand alarm and the `…/_energy` summaries are not computed, orders count
  no pieces, stops are not detected nor written to the loss tree, automatic SPC
  samples are not taken, ERP connectors do not run, maintenance
  windows silence no notification, a switched-off `shifts` or `maintenance`
  does not shape forecasts or planned time, a district of an organization
  without `water` has no night flow computed and raises no leak alarm, an
  FDD rule's transition opens no fault and the learning detector and the
  `…/_faults` summaries skip the organization, the airport's gates are not
  commanded, its AODB connectors not pulled and its AGL/BHS states raise no
  alarm, the CMMS plans make no work order, no non-conformity opens by itself and
no NC or CAPA reminder is sent without `quality_nc`, no labor entry is
stopped at the end of its shift and no ERP confirmation carries labor
without `labor`, the
  audit chain of an organization without `data_integrity` is not verified nor
  anchored and its retention policies and integrity proofs do not run, no
  access review is opened without `esignature`, no control point is monitored
  without `haccp`, a silent sensor of an organization without `ot_ids` raises nothing and its sensors' batches are refused (403 `module_disabled`); the assessment and risk modules have no job (its routes and its
  report sections answer that it is switched off); no NIS2 deadline warning
  is sent without `nis2_incidents`; an organization's SIEM destinations queue
  nothing without `siem_export` (the platform-wide destinations of the global
  administrator still receive its events). Core jobs always run. The audit trail itself is chained by
  the database whatever the modules: switching `data_integrity` off hides the
  verification, not the chain.
- **Dashboard**: the OEE, shift, maintenance and custom-KPI blocks are left
  out for an organization without those modules.
- **Web UI**: the module's pages leave the menu, the settings area, the quick search and the
  breadcrumb, a typed URL goes back to the dashboard, and its buttons
  (equipment synoptic, BACnet schedules) are not offered.
- **Reports**: an energy section, or the HACCP log, of a report template
  says the module is switched off instead of showing figures.
- **Signatures**: with `esignature` off no action asks for a signature.
- **CLI and MCP**: a command or tool of a switched-off module fails with
  *module "x" is switched off for this organization*, never with empty data.
- **Data is kept.** Switching a module off deletes nothing; switching it back
  on shows everything again.

## Storage

`organization_modules (org_id, module_key, enabled)`: no row means enabled.
Only vertical modules are written. Rows that older versions stored for keys
that are now core (`trend`, `synoptics`, `reports`, `i3x`, `map`, …) are
ignored everywhere.

## API

| Method | Path | Who | What |
|---|---|---|---|
| GET | `/api/modules/catalog` | any signed-in user | packs and modules: names (it/en), pack, core, requires, pages, API prefixes |
| GET | `/api/organizations/:id/modules` | the organization's users, global admin | every module with `enabled` |
| PUT | `/api/organizations/:id/modules` | global admin | change the vertical modules |

The PUT body takes either or both forms:

```json
{"disabled": ["recipes", "equipment"]}
{"enable": ["oee"], "disable": ["schedules"]}
```

`disabled` replaces the whole set; `enable`/`disable` change the current
one. Enabling a module enables what it requires; disabling a module disables
what requires it. A core key answers `400`. The answer is the resulting
state, as GET gives it.

## CLI and MCP

```bash
openedge modules catalog
openedge orgs modules 3                              # state
openedge orgs modules 3 --disable buildings --apply  # a pack key or module keys
openedge orgs modules 3 --enable oee --apply         # shifts comes with it
```

MCP tools: `list_module_catalog`, `get_org_modules`, `set_org_modules`
(`enable`/`disable` take module or pack keys).

## Adding a module or a pack

1. Add the pack to `Packs` and the module to `Catalog` in
   `internal/modules/modules.go`: key, names and descriptions in Italian and
   English, pack, `Requires`, `NavPaths`, `APIPrefixes`. A constant for the
   key if code gates on it.
2. Mount `middleware.RequireModule(database, modules.YourKey)` on its routes
   in `services/core-api/main.go`, on the group or on single routes inside a
   core group.
3. Make its background jobs skip `modules.OrgsWithout(ctx, db, key)`.
4. Hide its buttons with `useOrgModules(orgId)?.has(key)` where they live in a
   core page; pages listed in `NavPaths` are filtered by the menu already.

`TestEveryRouteBelongsToAModule` (services/core-api) fails when a route is
owned by no module, when a vertical module's route is not gated by it, when a
core route is gated, or when a catalog prefix matches no route.
