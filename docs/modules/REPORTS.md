# Scheduled reports

Reports are part of the core (`reports` in [`MODULES.md`](../reference/MODULES.md)): every
organization has them, nothing to switch on. Next to the CSV exports and the
monthly service report, an organization can define **templates**, have them
generated on a **schedule** as **PDF and Excel**, keep them in an **archive**
and **email** them — attached, or as a signed link when they are large.

Code: [`internal/reports`](../../internal/reports) (periods, bands, cron,
aggregates, PDF and Excel rendering, queue), handlers in
[`internal/handlers/scheduled_reports.go`](../../internal/handlers/scheduled_reports.go),
tables in [`internal/db/reports.go`](../../internal/db/reports.go), UI under
**Report → Report programmati**.

## Templates

A template is a JSON document, stored per organization
(`report_templates.definition`). It is generic on purpose: the energy
monthly report with F1/F2/F3 columns, an OEE shift report and a HACCP
temperature log are all a header and a list of sections, so a vertical pack
can ship a template without new code.

```json
{
  "title": "Report energia mensile",
  "language": "it",
  "orientation": "portrait",
  "header": { "show_organization": true, "show_logo": true, "site_id": 1, "subtitle": "Stabilimento Nord" },
  "calendar": "it-arera-f123",
  "sections": [
    { "type": "kpi", "title": "Consumi", "tiles": [
        { "label": "Energia F1", "tag_id": 12, "aggregate": "delta", "band": "F1", "unit": "kWh" } ] },
    { "type": "table", "title": "Per fascia", "tags": [12, 13], "aggregates": ["delta"], "by_band": true, "decimals": 1 },
    { "type": "chart", "title": "Consumo giornaliero", "tags": [12], "chart": "bar", "aggregate": "delta", "interval": "day" },
    { "type": "alarms", "title": "Allarmi", "severities": ["critical"], "top": 10, "list": true, "limit": 50 },
    { "type": "text", "title": "Note", "text": "Report di {{organization}}, {{period}}." }
  ]
}
```

| Section | What it shows |
|---|---|
| `table` | one row per tag, one column per aggregate; with `by_band` also one column per band and a row with the hours of each band |
| `chart` | `line` or `bar` (`stacked`), one series per tag (at most 12), a point per hour or per day (`interval`: `auto` is hours up to two days, days beyond); a pack's section may also draw a `radar` (one axis per label) |
| `kpi` | tiles: a tag's aggregate over the whole period or over one band |
| `alarms` | counts by severity, acknowledged and still active, the tags with most alarms (`top`), the list (`list`, at most `limit`) |
| `alarm_kpi` | the alarm system's performance over the period (ISA-18.2, [ALARMS.md](ALARMS.md)): alarms per operator per 10 minutes, peak, % of time in flood, top-10 share, MTTA, MTTR, stale, standing, shelved, out of service, fleeting as tiles; the bad actors and the chattering alarms as tables |
| `text` | free text; `{{organization}}`, `{{site}}`, `{{period}}`, `{{title}}` are filled in |
| `mes_oee`, `mes_orders`, `mes_downtime`, `mes_spc`, `mes_interconnection`, `mes_energy_savings` | the MES sections ([MES.md](MES.md#reports)): OEE, orders, downtime Pareto with MTBF/MTTR, SPC summary, the machines' interconnection evidence for the tax credit, and the energy-savings section; `params` `{"machines": […], "characteristics": […]}` narrow them |
| `fdd_faults` | the HVAC faults active in the period, costliest first, with what each cost over it and the recommended actions ([BUILDINGS.md](BUILDINGS.md)); `params` `{"equipment_id": n}` narrows it |
| `airport_kpis`, `airport_chargeback`, `airport_hvac_savings` | the airport's KPIs (kWh per passenger, availability, response times), PCA and 400 Hz per airline, the flight-driven HVAC's saving per gate ([AIRPORT.md](AIRPORT.md)) |
| `cmms_summary` | work orders, backlog, labor and parts cost, MTBF and MTTR per asset ([CMMS.md](CMMS.md)) |
| `quality_8d` | one discipline (`params` `{"capa_id": n, "d": 1..8}`) of a CAPA's 8D report; the shipped template `capa-8d` has the eight ([QUALITY_NC.md](QUALITY_NC.md)) |
| `quality_nc_summary` | non-conformities, the defect Pareto, the cost of poor quality by month, CAPA on time ([QUALITY_NC.md](QUALITY_NC.md)) |
| `assessment_overview`, `assessment_summary`, `assessment_domains`, `assessment_sl`, `assessment_gaps`, `assessment_roadmap`, `assessment_delta`, `assessment_method`, `assessment_answers`, `assessment_evidence` | an OT security assessment (`params` `{"assessment_id": n, "limit": n, "brief": bool}`): cover and scope, the summary, scores per domain, SL-A against SL-T per zone (radar), gaps by risk, the roadmap, the comparison with the previous one, method and sources, the annexes of answers and evidence; the shipped templates `assessment-executive` and `assessment-technical` ([ASSESSMENT.md](ASSESSMENT.md)) |
| `nis2_incident_report` | one stage's notification of a NIS2 incident (`params` `{"incident_id": n, "stage": "early_warning\|notification\|intermediate\|final\|progress", "report_id": n}`): the entity's identity and the stage's fields filled from the record with what is missing, the deadlines; with `report_id`, the frozen snapshot of what was sent with its fingerprint; the shipped template `nis2-incident-report` ([NIS2_INCIDENTS.md](NIS2_INCIDENTS.md)) |
| `nis2_incident_kpis` | the organization's NIS2 incidents in the report's period, drills left out: totals, by category and severity, deadlines met per stage |
| `ot_asset_inventory`, `ot_vulnerabilities_by_zone`, `ot_zones_conduits` | the OT asset inventory (`params` `{"assessment_id": n, "limit": n, "brief": bool}`: the zones an assessment's zones refer to, or the whole inventory): the assets with their sources, the vulnerabilities per zone with exposure and KEV, the zone and conduit diagram (drawn in the PDF) with the non-conformant flows; the shipped template `ot-security-inventory`, and the three in `assessment-technical` ([OT_ASSETS.md](OT_ASSETS.md)) |
| `ot_risk_heatmap`, `ot_risk_register` | the OT risk assessment (`params` `{"assessment_id": n, "limit": n}`): the inherent and residual heat maps (drawn in the PDF, coloured by band) with the SL-T suggested per zone, and the risk register; the shipped template `ot-risk-assessment`, and both in `assessment-technical` after the inventory's ([OT_RISK.md](OT_RISK.md)) |
| `labor_summary` | operator hours (direct, setup, indirect) by activity and the efficiency of the period's orders ([LABOR.md](LABOR.md)) |

A vertical pack adds its own section types (`RegisterSection` in
[`internal/reports/sections.go`](../../internal/reports/sections.go)): the
type is accepted in templates, checked and rendered by the pack into the
same tables, tiles and charts, with its settings in the section's `params`.
The Energia pack adds `energy_cost`, `energy_balance`, `energy_co2`, `enpi`,
`energy_yoy` and `energy_peaks` ([ENERGY.md](ENERGY.md)); the MES adds the
`mes_*` sections above ([MES.md](MES.md#reports)); FDD, the airport and the
CMMS add `fdd_faults`, `airport_*` and `cmms_summary` with the shipped
templates `fdd-faults-by-cost`, `airport-monthly` and `cmms-monthly`; the Compliance pack adds
`haccp_log`, the HACCP log for inspections (monitoring records, deviations
with their corrective actions and electronic signatures, verifications,
monitoring gaps; `params` `{"ccps": […], "records": "all"|"deviations"}`), and ships
the `haccp-daily-log` template ([COMPLIANCE.md](COMPLIANCE.md#haccp)). Every
generated report is recorded in the audit trail (`report.generate`) with the
SHA-256 of its files. A section may also check,
when the template is saved, that what its `params` name is the
organization's (`SectionKind.Check`).

**Aggregates**: `avg` (mean of the samples), `min`, `max`, `last`, `sum`,
`count`, `delta` (growth of a counter such as an energy meter or a piece
counter: the reading before the period is the starting point; a counter that
goes down is taken as reset and what it shows after is counted), `integral`
(time integral per hour of a rate: kW in, kWh out; hours without readings
count zero).

Every tag of a template must belong to the organization; a tag deleted later
shows as `tag #N (rimosso)` with no values. Limits: 40 sections, 50 tags per
section, 24 tiles.

Shipped starting points (`GET /api/reports/meta`, buttons in the UI): daily
overview, energy monthly F1/F2/F3, HACCP temperature log. The tags are left
for the user to pick. A pack ships its own (`RegisterTemplate`): the
Energia pack's monthly report per cost center, the energy diagnosis summary
(D.Lgs. 102/2014) and the year over year, which need no tags.

## Periods and time zones

A schedule (or a run) covers a period: `day`, `week` (Monday to Sunday),
`month` or `custom` (`from`/`to`, dates or RFC 3339, `to` exclusive, at most
400 days). `offset` is 0 for the current period, -1 for the one that has just
ended — what a scheduled report almost always wants.

Periods are calendar units in the report's time zone, built from the calendar
(never by adding hours): the day of the spring change has 23 hours, the
autumn one 25, March 743 hours in Rome. The zone is, in order: the
schedule's, the header site's (`site_timezones` in the settings), the
organization's (`timezone` in the settings), then the site's and the
organization's own time zone (`sites.timezone`, `organizations.timezone`, set
in Impostazioni › Organizzazione and in the site's edit dialog), the
server's. With none of them set it is the server's zone, as before the last
two existed.

## Time bands

A **calendar** cuts time into bands: rules over weekday and wall-clock time
(the first that covers a minute wins), a default band, holidays (fixed dates
`MM-DD`, single dates `YYYY-MM-DD`, Easter, Easter Monday) that are either a
band of their own (`holiday_band`) or follow the rules of a weekday
(`holiday_as`, Sunday by default). Rules are applied day by day in local
time, so "08:00–19:00" is eleven hours on every day of the year.

Shipped presets: `it-arera-f123` (ARERA F1 Mon–Fri 08–19; F2 Mon–Fri 07–08
and 19–23, Saturday 07–23; F3 the rest, Sundays and national holidays
including Easter Monday) and `peak-offpeak`. An organization copies one and
changes it (Settings → Calendari), and a template names it as `calendar:<id>`.

```json
{
  "bands": [{"key": "F1"}, {"key": "F2"}, {"key": "F3"}],
  "rules": [
    {"days": [1,2,3,4,5], "from": "08:00", "to": "19:00", "band": "F1"},
    {"days": [1,2,3,4,5], "from": "07:00", "to": "08:00", "band": "F2"},
    {"days": [1,2,3,4,5], "from": "19:00", "to": "23:00", "band": "F2"},
    {"days": [6], "from": "07:00", "to": "23:00", "band": "F2"}
  ],
  "default_band": "F3",
  "holiday_band": "F3",
  "holidays": {"fixed": ["01-01","01-06","04-25","05-01","06-02","08-15","11-01","12-08","12-25","12-26"], "easter_monday": true}
}
```

## How the numbers are computed

Reports read the historian's continuous aggregates (`tag_history_1h`, or
`tag_history_1m` when a cut point is not on a whole hour: a band at 07:30, a
zone half an hour off UTC). Without TimescaleDB the same buckets are computed
from `tag_history`. A bucket never straddles a cut point (period edge, band
edge, chart point), so each band gets exactly its own readings; averages are
weighted by the number of samples. A month of 50 tags is 36 000 hourly rows.

## Rendering

- **PDF**: `signintech/gopdf` (MIT, pure Go, no CGO, no headless browser),
  Go fonts from `golang.org/x/image` (BSD). Charts are vector drawings;
  footer with page n of N; Italian or English figures (`1.234,56`).
- **Excel**: `excelize`. The report sheet holds real numbers with a number
  format (the reader can sum and filter); each chart is a native Excel chart
  over its data, which is on a sheet of its own.

## Schedules, queue and high availability

A schedule has a 5-field cron (`0 6 * * *`, `0 7 1 * *`, `*/15 * * * *`,
`@daily`…) evaluated in its time zone: a time inside the spring-forward gap
is skipped that day, one in the repeated autumn hour runs once.

Every 30 seconds each server: queues the due schedules
(`SELECT … FOR UPDATE SKIP LOCKED`, so with two servers on one database each
schedule is queued once), then claims jobs the same way (`report_jobs`, a
15-minute lease: a server that dies mid-job leaves it to the other). A
standby server (`internal/cluster`) does neither. A run that fails is retried
after 1, 2, 4, 8 minutes, five attempts in all. A report is generated and
archived once: if only the email failed, the retry sends the archived files
again. A schedule that missed runs (the server was down) runs once, for its
latest missed time.

## Archive

Every generated report is kept with its files **in the database**
(`report_archive`, `report_files`), so both servers of a pair see the same
archive and a backup carries it. `retention_days` (365 by default) removes
older ones once an hour.

## Delivery

By email, through the SMTP relay of the alarm notifications (Settings →
Notifications → Email, `notif_email_enabled` must be on). Recipients are
users of the organization (their address — users who came through an invite
have one) and other addresses. Without a relay the report stays in the
archive marked `not_sent`.

Above `link_threshold_kb` (5 MB by default; 0 = always) the email carries a
**signed download link** per file instead of attachments:
`/api/reports/download/<token>`, valid `link_ttl_hours` (168 by default). The
token names one archived file and an expiry, signed with HMAC-SHA256 under a
key derived from `JWT_SECRET`; nothing is stored and no sign-in is needed.
Deleting the report revokes it. Links need `OPENEDGE_PUBLIC_URL` (the address
recipients reach the server at); without it emails always attach the files.
A user can also make a link from the archive (`POST …/archive/:id/link`).

## Permissions

Everyone in the organization lists and downloads the archive, previews saved
templates and reads templates and schedules. Creating, changing, deleting and
running take the `can_manage_reports` permission (Users → Permessi), which
administrators have. Every query is scoped to the organization of the token:
another organization's ids answer 404.

## API

All under `/api/reports`, with `RequireAuth` and the organization context.

| Method | Path | Who | What |
|---|---|---|---|
| GET | `/meta` | all | section types, aggregates, preset calendars, shipped templates |
| GET / PUT | `/settings` | all / manage | time zone, site zones, retention, link threshold and lifetime |
| GET | `/recipients` | manage | the organization's users and their address |
| GET / POST | `/calendars` | all / manage | band calendars (and the presets) |
| GET / PUT / DELETE | `/calendars/:id` | all / manage / manage | |
| GET / POST | `/templates` | all / manage | |
| GET / PUT / DELETE | `/templates/:id` | all / manage / manage | deleting removes its schedules, not its archive |
| POST | `/templates/:id/preview` | all | `{period, format}` → the file, nothing archived |
| POST | `/preview` | manage | `{definition, period, format}`: an unsaved template |
| POST | `/templates/:id/run` | manage | `{period, formats, recipients}` → queued job (202) |
| GET / POST | `/schedules` | all / manage | |
| GET / PUT / DELETE | `/schedules/:id` | all / manage / manage | |
| POST | `/schedules/:id/run` | manage | run now → queued job (202) |
| GET | `/jobs`, `/jobs/:id` | all | the queue |
| GET | `/archive`, `/archive/:id` | all | |
| GET | `/archive/:id/files/:format` | all | download (`pdf`, `xlsx`) |
| POST | `/archive/:id/link` | all | `{format, ttl_hours \| ttl_seconds}` → `{path, expires_at}` |
| DELETE | `/archive/:id` | manage | |
| GET | `/download/:token` | anyone with the link | 410 when expired or altered |

Schedule body:

```json
{ "template_id": 3, "name": "Energia mensile", "cron": "0 7 1 * *", "timezone": "Europe/Rome",
  "period": {"kind": "month", "offset": -1}, "formats": ["pdf", "xlsx"],
  "recipients": {"user_ids": [4], "emails": ["energy@cliente.it"]}, "enabled": true }
```

## CLI and MCP

```bash
openedge reports presets                         # sections, aggregates, calendars, shipped templates
openedge reports templates                       # list
openedge reports template-save -f energia.json   # create ({name, description, definition}); --id N replaces
openedge reports preview 3 --period month --offset -1 -o energia.pdf
openedge reports schedules
openedge reports schedule-save -f schedule.json
openedge reports run --schedule 2                # now: archived and emailed
openedge reports run --template 3 --period day --email a@x.it
openedge reports archive
openedge reports download 15 --format xlsx -o report.xlsx
openedge reports link 15 --format pdf --ttl-hours 48
```

MCP tools: `list_report_templates`, `get_report_template`,
`save_report_template`, `list_report_schedules`, `save_report_schedule`,
`run_report`, `list_report_archive`, `get_report_link`.

## Tests

- `internal/reports`: periods across DST and month ends, ARERA bands (working
  day, Saturday, Sunday, holidays, Easter Monday, the 23- and 25-hour days, a
  month's totals), a band across the missing hour, Easter dates, cron
  (DST gap skipped, repeated hour once, day fields), aggregates (weighted
  mean, counter with reset, by band), a whole document rendered to PDF and
  Excel with the numbers read back; against Postgres
  (`OPENEDGE_TEST_DSN`): two servers on one queue run each job once and
  queue a due schedule once, retry with backoff from the archived files, the
  store scoped by organization, links that expire.
- `test/acceptance/run.sh`: a daily schedule set for the next minute sends,
  through a test SMTP server, a PDF and an Excel whose numbers are those of
  the day's history (read back with pypdf and from the workbook); above the
  threshold the email carries links that download without signing in, an
  altered link is refused, a short one expires; another organization's
  administrator sees and downloads nothing.
