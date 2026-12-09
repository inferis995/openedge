# NIS2 incidents (Sicurezza OT pack)

Module `nis2_incidents` of the **Sicurezza OT e NIS2** pack (`ot_security`,
[MODULES.md](../reference/MODULES.md)): the register of an organization's incidents with
the reporting timeline of Art. 23 of Directive (EU) 2022/2555 (NIS2) and of
art. 25 of the Italian D.Lgs. 138/2024, the drafts of each notification, the
record of what was submitted, the response actions and the lessons learned.

> **What this is not.** OpenEdge works the deadlines out from the record and
> prepares the drafts; it does **not** decide whether an incident is
> significant (a person does, with a helper), it does **not** submit anything
> to the authority (the ACN platform has no public API: the user submits on
> the portal and records here when and with which protocol number), and it is
> **not legal advice**. Everything marked *da verificare* below must be
> checked against the texts in force.

Code: [`internal/nis2`](../../internal/nis2) (deadlines, significance helper,
taxonomy, drafts, store, warnings, report sections), tables in
[`internal/db/nis2.go`](../../internal/db/nis2.go), handlers in
[`internal/handlers/nis2_incidents.go`](../../internal/handlers/nis2_incidents.go),
routes and the warnings job in [`services/core-api/nis2.go`](../../services/core-api/nis2.go),
CLI and MCP in [`services/cli/cmd/nis2.go`](../../services/cli/cmd/nis2.go), UI
under **Sicurezza OT › Incidenti NIS2** and **Impostazioni › Moduli ›
Incidenti NIS2**. The SIEM export, the pack's other module of this block, is
in [SIEM.md](SIEM.md).

## Who does what

| Who | What |
|---|---|
| Global administrator | everything, in any organization |
| The organization's administrators | manage the incidents, the settings and the incident team |
| **Security officers** (members of the organization's incident team with *officer*) | manage the incidents: record, classify, decide significance, record submissions, actions |
| **Contacts** of the team | receive the deadline warnings |
| The organization's other users | read the incidents, **report** new ones (from an alarm too), add to the timeline and the evidence; the owner of an action moves its status |
| A user assigned to the organization as **assessor** (a consultant, [ASSESSMENT.md](ASSESSMENT.md)) | nothing, unless the organization adds it to its incident team: then what the team gives it |

**Decision: a capability, not a new role.** "Security officer" is membership
of the organization's incident team (`nis2_team`, *Impostazioni › Moduli ›
Incidenti NIS2 › Team incidenti*), not a value of `users.role`. An
organization picks its officers among its users without changing their role
(a plant manager stays a user elsewhere), the same person can be officer in
one organization only, and the role check that the pack's other modules
extend is left alone. The assessor role is reused only for what it already
means: a consultant assigned to the organization. The incident routes use the
assessment's organization context (`handlers.AssessmentOrgContext`), so an
assessor working in a customer's organization is an assessor there whatever
its role at home — an administrator of the consultancy is not an
administrator of the customer — and incidents stay closed to it unless the
customer puts it in the team: an assessment does not open the incidents.

Every query is scoped by organization; another organization's ids answer 404.

## The record

An incident has: number (`INC-YYYY-NNNN`), title, description, status
(open, investigating, contained, recovered, closed, *dismissed* — "not an
incident", with a reason), severity (low … critical), category and type of the
taxonomy, root cause, **detection time**, **awareness time** (*venuto a
conoscenza*: the clock starts here), estimated start, end of handling,
reporter and contact, handler, affected services and description, **assets**
(kind service/site/asset/system, label, optional site, and `asset_id` — an
optional reference to an asset of the OT asset inventory (`ot_assets`,
[OT_ASSETS.md](OT_ASSETS.md)), checked to be the organization's; the label
stays if the asset is removed), **impact** (services
disrupted, users affected, duration, geographic spread, estimated financial
loss, cross-border with the Member States, people's safety, whether an
unlawful or malicious act is suspected), **IoCs** (ip, domain, url, hash,
file, email, account, process, other), the significance assessment, the
timeline, evidence files (up to 50 MB: photos, PDF, Office, zip, text, CSV,
logs, JSON, pcap/pcapng, evtx — HTML, SVG and executables refused; forensic
files are served as downloads only), response actions, the reports sent,
lessons learned with the link to an assessment.

**Drills.** An incident marked *drill* runs like a real one — deadlines,
warnings (marked *[ESERCITAZIONE]*), drafts, simulated submissions — and is
left out of every KPI. Whether an incident is a drill cannot change once a
report was recorded.

**From an alarm.** On an alarm of the ISA-18.2 console (*Allarmi › an
alarm › Crea incidente*), `POST /api/incidents/from-alarm` opens the
incident with the alarm's context: title and description from the tag and the
message, detected when the alarm was raised, severity from the alarm's, the
site and the tag as affected assets, the alarm's details in `source_ref`, an
entry in the timeline. An alarm opens one incident: asking again returns the
same one (200). Any member may do it — an operator in front of the console.
A generic event (a SIEM, an OT finding) opens one through `POST
/api/incidents` with `source` and `source_ref`.

**From an IDS detection.** The passive IDS ([OT_IDS.md](OT_IDS.md)) opens an
incident of source `ot_finding` for a detection — by itself from the
severity its settings name, or with *Apri incidente NIS2* on the detection —
with the detection's id in `source_ref`, its alarm linked, and the source and
destination OT assets as affected assets.

## Classification: the taxonomy

The shipped taxonomy follows the **Reference Security Incident Taxonomy
(RSIT)** of the ENISA-hosted Reference Security Incident Taxonomy Working
Group (derived from the eCSIRT.net taxonomy; ENISA, *Reference Incident
Classification Taxonomy — Task Force status and way forward*, 2018;
<https://github.com/enisaeu/Reference-Security-Incident-Taxonomy-Task-Force>).
Categories and types keep RSIT's own keys (`abusive-content`,
`malicious-code`, `information-gathering`, `intrusion-attempts`,
`intrusions`, `availability`, `information-content-security`, `fraud`,
`vulnerable`, `other`, `test`; types such as `infected-system`,
`system-compromise`, `unauthorised-information-modification`, `outage`),
with labels and OT examples of ours. **The RSIT revision mirrored is *da
verificare*.** Root causes are the five categories of ENISA's annual incident
reports: system failures, natural phenomena, human errors, malicious actions,
third-party failures.

An organization may replace the taxonomy (JSON in the settings: categories
with key, Italian and English names and types; root causes); it is validated
(keys, both languages, no duplicates). Incidents keep their keys; a key that
no longer exists shows as such.

## Significance

Art. 23(3) of the Directive: an incident is significant if it **(a)** has
caused or is capable of causing severe operational disruption of the services
or financial loss for the entity concerned, or **(b)** has affected or is
capable of affecting other natural or legal persons by causing considerable
material or non-material damage. The helper (*Significatività* tab, `PUT
/api/incidents/{id}/significance`) asks yes / no / don't know on:

| Group | Criteria | Source | Certainty |
|---|---|---|---|
| Directive | severe operational disruption; financial loss; considerable damage to others | Dir. (EU) 2022/2555 Art. 23(3)(a)–(b) | checked against the text |
| ACN | **IS-1** loss of confidentiality towards the outside of the entity's digital data; **IS-2** loss of integrity with external impact; **IS-3** breach of the expected service levels the entity defined (measure DE.CM-01); **IS-4** (essential entities only) a further baseline incident of annex 4 | ACN determination no. 164179/2025, annexes 3 (important) and 4 (essential) "incidenti significativi di base"; later determinations (e.g. no. 379887 of 19.12.2025, no. 379907/2025) | ***da verificare***: wording paraphrased; IS-4's content not verified; check the annexes in force |
| Guidance | direct financial loss above € 500 000 or 5 % of turnover; death or considerable damage to health; successful suspected malicious unauthorised access capable of severe disruption | Implementing Regulation (EU) 2024/2690 Art. 3 | binding only for the entity types of its Art. 1 (DNS, cloud, data centres, MSP/MSSP…); **thresholds *da verificare*** |

The suggestion: a *yes* to a binding criterion → *likely significant*; a
binding criterion still unanswered, or a *yes* only to guidance → *to look
into*; otherwise *likely not significant*. The **decision** is a person's
(*È significativo* / *Non è significativo*), recorded with name, time and
rationale in the record and the timeline. While undecided the clock runs: the
deadlines count from awareness, not from the decision. Recording a submission
on an undecided incident makes it significant (reporting it is treating it
so). An incident judged not significant has no deadlines; it cannot be judged
so after a report was recorded.

## The reporting timeline

Art. 23(4) of the Directive (art. 25 D.Lgs. 138/2024; ***paragraph numbering
of art. 25 da verificare***), counted from when the entity **became aware**
of the significant incident:

| Stage | Due | Source |
|---|---|---|
| **Early warning** (*pre-notifica*) | without undue delay and in any event within **24 hours** of becoming aware; says whether an unlawful or malicious act is suspected and whether a cross-border impact is possible | Art. 23(4)(a) |
| **Incident notification** (*notifica*) | within **72 hours** of becoming aware; updates the early warning, initial assessment (severity, impact), IoCs where available | Art. 23(4)(b) |
| **Intermediate report** (*relazione intermedia*) | **on request** of the CSIRT (or the competent authority): relevant status updates — due by the date asked (recorded with *Registra la richiesta*) | Art. 23(4)(c) |
| **Final report** (*relazione finale*) | not later than **one month after the submission of the incident notification**: detailed description (severity, impact), type of threat or root cause, mitigation measures applied and ongoing, cross-border impact | Art. 23(4)(d) |
| **Progress report** (*relazione sui progressi*) | if the incident is **still ongoing** when the final report is due: a progress report then, and the final report **within one month of the end of handling** | Art. 23(4)(e); Italian name and paragraph ***da verificare*** |

How the dates are worked out (`internal/nis2/deadlines.go`):

- **Hours are elapsed time** from the instant of awareness: 24 h after
  10:00 CEST on the Saturday before the October change is 09:00 CET on
  Sunday. A change of daylight saving time moves the wall clock of a
  deadline, never its instant.
- **A month is a calendar month** on the organization's calendar
  (`organizations.timezone`, `internal/orgzone`; the server's zone when none
  is set), same wall-clock time, **clamped to the last day of the month**
  (31 January → 28/29 February) rather than spilling into March as
  `time.AddDate` would. The result is never later than a reading that lets
  the period run to the end of that day (Regulation (EEC, Euratom) No
  1182/71 on periods, dates and time limits — *whether and how it applies to
  these national deadlines is da verificare*): the deadline shown is the
  conservative one.
- The **final report** counts from the notification **actually submitted**;
  until it is, from the notification's deadline, marked *stima*. While the
  incident is ongoing it is shown due at that date *if handling ends by
  then*; the progress report is shown *se ancora in corso* and becomes due
  (and overdue) if the incident is still being handled at that date; the
  final report then waits for the end of handling (*Fine della gestione*,
  stamped when the status moves to recovered or closed).
- States: *pending*, *overdue*, *met* (submitted on time: the first
  submission of a stage counts), *late*, *waiting* (its date depends on
  something not happened yet), *condition* (the progress report before its
  date). The **next deadline** is the overdue or pending one due first.

Awareness cannot change once a report was recorded (the reports were
counted from it).

### Warnings

A job (`OPENEDGE_NIS2_TICK`, every minute; on the active server, one server a
tick) warns the **contacts** of the incident team (and the incident's
handler; without any, the organization's administrators) at the
organization's thresholds before each required deadline (default **6 h and
1 h**, *Impostazioni › Moduli › Incidenti NIS2 › Avvisi*) and when a deadline
passes. Each warning goes out once per deadline and threshold whichever
server sends it (`incident_deadline_alerts`); when several thresholds are
reached at once (an incident recorded 23 hours after awareness) only the most
urgent is sent. Channels: e-mail through the platform's SMTP relay to the
contacts' addresses, Web Push to their phones, and Telegram, Slack, Teams,
PagerDuty as configured in *Impostazioni › Notifiche* (a channel not
configured is no error). The warning is written in the timeline with its
result. Drills are warned too, marked as such. A maintenance window of the
organization silences the chat channels (as for alarms), not the e-mail.

## What to send now

The incident page opens on the stage to prepare now, with its deadline and
countdown, what the stage is for, and the **draft**: the entity's identity
(legal name, NIS2 entity type, sector and subsector, **ACN identification
code**, VAT number, point of contact — *Impostazioni › Moduli › Incidenti
NIS2*) and the fields the stage requires, filled from the record. Required
fields left empty are marked **MANCANTE** and counted; the page warns when the
organization's identity is incomplete. Every stage can be picked from the
strip of deadlines.

| Stage | Fields (required in bold) |
|---|---|
| Early warning | **reference, title, awareness, detection, short description, suspected unlawful or malicious act, possible cross-border impact**; preliminary category, services and systems affected |
| Notification | **description and update, malicious act, cross-border impact, severity, impact, category and type, services and systems affected**; root cause if known, IoCs where available, measures taken |
| Intermediate / progress | **status, relevant updates since the last report** (the timeline), **updated impact, measures applied and ongoing**; expected end (progress) |
| Final | **detailed description, severity, impact, type of threat, root cause, mitigation measures applied, cross-border impact**; ongoing measures, end of handling, IoCs, lessons learned |

The draft comes as **PDF** (report registry, template
`nis2-incident-report`, section `nis2_incident_report`; the organization's
name and logo; in Italian or English), **JSON** (format
`openedge-nis2-report-v1`) and **plain text** to paste into the portal's
form. The list of fields of the ACN portal's forms is not public in a form we
could check: the drafts carry what Art. 23(4) asks; **matching them to the
portal's current form is *da verificare***.

### Recording a submission

After submitting on the ACN portal (or by PEC, e-mail, phone), a manager
records it: stage, language, **submission time**, **protocol number**,
channel, note (`POST /api/incidents/{id}/reports`). In one transaction:

- the draft **as it is now** and the submission are frozen as canonical JSON
  (`incident_reports.content`) with its SHA-256
  (`SHA-256("openedge-nis2-report-v1\n" ‖ content)`);
- an audit record `incident.report.submit` naming the hash is written, so the
  hash enters the **audit trail's chain** ([COMPLIANCE.md](COMPLIANCE.md));
  the report keeps the record's sequence number and hash;
- the timeline says so.

Reports are append-only (a trigger refuses updates); an incident with
reports is never deleted (it is closed or dismissed); a file a report names
is not deleted. `GET /api/incidents/{id}/reports/{rid}` answers what was sent
and whether its content still gives its hash and the audit trail names it
(*Verifica* in the UI); `…/report.pdf` is the PDF of what was sent.
**Only a person in their own session records a submission**: the MCP server,
API keys and delegated tokens are refused (403, `not_interactive`).

## Response, close, lessons learned

**Actions** (containment, eradication, recovery, improvement) are rows of the
pack's generic `remediation_actions` table with `source = 'incident'`,
`incident_id` and `phase`: owner, due date, status; the owner moves the
status. They feed the drafts (*measures taken / applied / ongoing*). They are
not listed among the assessment's actions (*Azioni di rientro*): they are the
incident team's.

**Lessons learned** (CAPA-like): summary, root-cause analysis, what worked,
what to improve, and the **gaps** the incident revealed as questions of an
assessment ([ASSESSMENT.md](ASSESSMENT.md), e.g. `NIS2-B-01`), with the
linked assessment. They go into the final report.

## KPIs

`GET /api/incidents/kpis?from&to` (default the last year, by detection time;
**drills left out**, counted apart; dismissed ones by status only): total,
open, significant; by category, severity, status, root cause; **time to
detect** (detection − estimated start), **time to awareness** (awareness −
detection), **time to notify** per stage (submission − awareness) as count,
mean, median, max in minutes; **deadlines met** per stage (met, late, overdue,
rate). The report section `nis2_incident_kpis` puts them in a scheduled
report ([REPORTS.md](REPORTS.md)).

## API

All under `/api/incidents`, `RequireAuth`, the assessment's organization
context and `RequireModule(nis2_incidents)`.

| Method | Path | Who | What |
|---|---|---|---|
| GET | `/me`, `/meta` | members | role; taxonomy, criteria, stages, statuses |
| GET / PUT | `/settings` | members / managers | identity, warnings, taxonomy (`reset_taxonomy`) |
| GET / PUT / DELETE | `/team[/:user_id]` | members / managers | `{officer, contact}` |
| GET | `/people`, `/kpis` | members | |
| POST | `/significance/suggest` | members | the helper's reading of answers |
| GET / POST | `` | members | list (`status=open\|…`, `severity`, `drill`, `q`), create |
| POST | `/from-alarm` | members | `{alarm_event_id, …}`: 201 new, 200 the existing one |
| GET / PUT / DELETE | `/:id` | members / managers / managers | delete only without reports |
| PUT | `/:id/significance` | managers | `{answers, significant?, rationale}` |
| POST | `/:id/intermediate-request` | managers | `{requested_at, due_at, note}` |
| GET / POST | `/:id/timeline` | members | `{kind, text, at}` |
| GET / POST / GET / DELETE | `/:id/evidence[/:eid]` | members / members / members / managers | multipart `file`, `note`, `client_id` |
| GET / POST / PUT / DELETE | `/:id/actions[/:aid]` | members / managers / managers and owner / managers | |
| GET | `/:id/drafts/:stage` | members | `lang=it\|en` |
| GET | `/:id/drafts/:stage/report.pdf` | members | |
| POST | `/:id/drafts/:stage/archive` | members | the PDF into the report archive with a signed link |
| GET / POST | `/:id/reports` | members / managers in person | list; record a submission |
| GET | `/:id/reports/:rid[/report.pdf]` | members | what was sent, verified |
| GET | `/:id/export.json` | members | the whole incident (`openedge-nis2-incident-export-v1`) |

Changes are audited as `incident.*` (with the incident's number, severity,
status, drill), which the SIEM export files under the *incident* category.

## CLI and MCP

```bash
openedge incidents list --status open
openedge incidents create --title "PLC linea 2 riprogrammato" --severity high --category intrusions --aware "2026-12-08 09:40"
openedge incidents from-alarm 4711
openedge incidents deadlines 12
openedge incidents significance 12 --answer op_disruption=yes --answer financial_loss=unknown --decide yes --rationale "linea ferma"
openedge incidents draft 12 --stage early_warning --lang it --format pdf -o prenotifica.pdf
openedge incidents submitted 12 --stage early_warning --protocol CSIRT-2026-0042 --at "2026-12-08 18:05"
openedge incidents action-add 12 "Isolare la stazione di ingegneria" --phase containment --owner 7
openedge incidents kpis
```

`openedge incidents submitted` records, with the user's own login, a
submission the user made on the portal (a person's act); the CLI submits
nothing.

MCP tools: `list_incidents`, `create_incident` (with `alarm_event_id`: from
an alarm), `update_incident`, `add_incident_timeline_entry`,
`assess_incident_significance` (answers only), `get_incident_draft`
(json, or pdf into the archive with a link), `save_incident_action`,
`get_incident_kpis`, and the SIEM's `list_siem_destinations`,
`test_siem_destination`. **The MCP server never records a submission, never
decides significance and never signs**: no tool does, a `significant` or a
`signature` in a tool's arguments is dropped, and the submission route
refuses requests marked `X-OpenEdge-Client: mcp`.

## Limits

- Not legal advice; the user decides significance and submits.
- No integration with the ACN portal (no public API): drafts to copy or
  attach, submissions recorded by hand.
- The ACN baseline significant incidents, the paragraph numbering of art. 25
  D.Lgs. 138/2024, the Italian name of the progress report, the thresholds of
  Implementing Regulation 2024/2690, the RSIT revision and the portal's form
  fields are ***da verificare*** (above).
- Sector-specific regimes that apply instead of or besides NIS2 (DORA for
  financial entities, the Perimetro di sicurezza nazionale cibernetica, GDPR
  personal-data breaches to the Garante within 72 hours) are not modelled:
  an incident that is also a personal-data breach needs its own notification.
- The UI enters affected assets as text; the reference to an inventory
  asset (`asset_id`) is set through the API, CLI and MCP for now.
- Evidence is kept in the database: size it in the backups.

## Tests

- `internal/nis2`: the timeline (24/72 h across both changes of daylight
  saving time, months clamped at the end of the month and on two calendars,
  every state, final and progress reports for an incident ongoing or
  resolved, intermediate on request), warning thresholds, the significance
  helper (binding, guidance, essential-only), the taxonomy, drafts (missing
  fields, both languages, IoCs) and KPIs (drills out); against Postgres
  (`OPENEDGE_TEST_DSN`): who manages and who reports, an assessor kept out
  until in the team, settings, deadlines and the warnings at the thresholds
  (once, the most urgent, the module off, overdue), the significance
  decision, a submission frozen into the audit chain (refused to a user,
  immutable, a change behind the database's back found), awareness and
  deletion locked by a report, actions (the owner moves only the status),
  evidence (types, idempotent uploads, pcap), an incident from an alarm
  (once; another organization's alarm not found), drills out of the KPIs,
  the PDFs in both languages, another organization kept out.
- `services/cli`: the tools listed, none records, decides or signs.
- `services/web-ui`: countdowns, tones, the stage to send now, the helper,
  forms (`src/lib/incidents.test.ts`); the incident page — what to send now
  with the missing fields, recording a submission, a reporter reading only
  (`src/pages/incidents/IncidentDetailPage.test.tsx`).
- `test/acceptance/nis2.sh` (sourced by `run.sh`): see
  [test/acceptance/README.md](../../test/acceptance/README.md).
