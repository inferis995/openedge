# Assessment: NIS2 and IEC 62443 (Sicurezza OT pack)

The **Sicurezza OT e NIS2** pack (`ot_security` in [MODULES.md](../reference/MODULES.md))
starts with one module, `assessment`: OT security assessments of an
organization, run inside OpenEdge by an integrator or a consultant, for a
customer that uses OpenEdge on its plants or for an organization created only
to hold its assessment.

> **What this is not.** An assessment made with this module is a technical
> and organizational evaluation based on interviews and sampled evidence. It
> is **not legal advice**, not a certification of conformity to the NIS2
> Directive or to the Italian D.Lgs. 138/2024, and not an IEC 62443
> certification (which needs an evaluation by a certification body). The
> catalogs say where their references could not be checked (see
> [Catalogs and sources](#catalogs-and-sources)).

Code: [`internal/assessment`](../../internal/assessment) (catalogs, scoring,
snapshot, store, report sections, exports), tables in
[`internal/db/assessment.go`](../../internal/db/assessment.go), handlers in
[`internal/handlers/assessment.go`](../../internal/handlers/assessment.go),
routes in [`services/core-api/assessment.go`](../../services/core-api/assessment.go),
CLI and MCP in [`services/cli/cmd/assessment.go`](../../services/cli/cmd/assessment.go),
UI under **Sicurezza OT** in the menu.

The second block of the pack adds the OT asset inventory with its
vulnerabilities and the IEC 62443-3-2 zones and conduits ([OT_ASSETS.md](OT_ASSETS.md)):
an assessment's zone can refer to an inventory zone (`zone_ref`, picked when
the assessment is created or linked from the zone), the SL-T passing between
them only on request; the technical report carries the inventory, the
vulnerabilities by zone and the zone diagram; confirmed vulnerabilities
become remediation actions (`source = vulnerability`). The third block adds
the NIS2 24/72-hour incident procedure and the SIEM export (modules
`nis2_incidents`, [NIS2_INCIDENTS.md](NIS2_INCIDENTS.md), and `siem_export`,
[SIEM.md](SIEM.md)): an incident's response actions are remediation actions
with `source = 'incident'`, kept out of the assessment's list of actions,
and its lessons learned name the assessment and the questions whose gaps it
revealed. The last block adds passive network monitoring
([OT_IDS.md](OT_IDS.md)) and the risk assessment of zones and conduits
([OT_RISK.md](OT_RISK.md)): an answer of an assessment can be a risk's
countermeasure (it counts while it is "yes"), the technical report carries
the heat map with the suggested SL-T and the risk register, treatment
actions are remediation actions (`source = risk`). An answer carries `links`
(assets, zones, platform evidence).

## Who does what

| Who | What |
|---|---|
| Global administrator | everything, in any organization; assigns assessors to organizations |
| An organization's administrator | runs its organization's assessments; assigns its own users as assessors |
| **Assessor** (`role = assessor`) | runs the assessments of the organizations it is **assigned** to, and of its own organization if it has one; elsewhere it is an ordinary user |
| A user assigned as assessor | the same, in the organization it is assigned to |
| The organization's other users | read the assessments and their results, download the reports, comment; the owner of a remediation action moves its status |

The **assessor** role is a user role like `admin` and `user` (Impostazioni ›
Utenti). An assessor usually belongs to the consultancy's own organization,
or to none; a global administrator assigns it to the customers' organizations
(**Impostazioni › Moduli › Assessment › Valutatori**, `POST
/api/assessments/assignments`). The assignment opens the **assessment
routes** of that organization (`X-Organization-ID`) and nothing else: the
tags, alarms, dashboard of the customer stay closed to it.

Every query is scoped by organization; another organization's ids answer 404.

## Lifecycle

1. **Create**: title, frameworks, zones with their target security level
   (SL-T 1–4, for IEC 62443), scope (sites, areas, lines, a description),
   language of the reports (it/en), lead assessor and assessors. Each
   framework is **copied** into the assessment as it is now, with the
   organization's own questions.
2. **Interview** (`/assessments/{id}/interview`): one question at a time —
   see [The interview](#the-interview).
3. **Review**: *Invia in revisione* stops the answers; *Riapri* sends it back.
4. **Sign-off and freeze**: with the Compliance pack's `esignature` module on,
   an **electronic signature** (`assessment.approve`, required by default,
   meanings approved/reviewed/responsible; the two-person rule can be set so
   that the lead assessor cannot sign it off); otherwise a simple approval
   by the person freezing it, with a note. Only a person in their own session
   signs off: the MCP server, API keys and delegated tokens are refused.
5. **Frozen**: an immutable snapshot (below); nothing of the assessment
   changes any more (the database refuses it); it is never deleted.
6. **Re-assessment**: a new assessment with the same scope, zones and
   frameworks (at the version shipped now, with the organization's current
   questions), the previous answers **carried over** as a starting point
   (marked *riportata* until answered again, so the interview is quick), and
   a **delta** against the previous one.

### The snapshot

Freezing writes, in one transaction:

- the canonical JSON of the assessment (`openedge-assessment-v1`): number,
  title, scope, method, assessors, the frameworks with the SHA-256 of the
  catalog copy used, zones, every answer, the evidence list with each file's
  SHA-256, the scores, the approval, the time;
- its hash: `SHA-256("openedge-assessment-v1\n" ‖ prev_hash ‖ "\n" ‖ JSON)`,
  where `prev_hash` is the hash of the organization's previous snapshot (64
  zeros for the first): the organization's assessments form a chain;
- an audit record `assessment.freeze` whose details carry that hash, so the
  hash enters the **audit trail's own chain** ([COMPLIANCE.md](COMPLIANCE.md));
  the snapshot keeps the audit record's sequence number and hash.

`GET /api/assessments/snapshots/verify` walks the organization's snapshots:
each one's content must give its hash, link to the one before, and be in the
audit trail. A snapshot changed behind the database's back is named
(`hash_mismatch`, `link_mismatch`, `content_mismatch`). Snapshots are
append-only (a trigger refuses updates); the answers, comments, evidence,
zones and frameworks of a frozen assessment cannot be written.

## The interview

Made for a tablet in a plant and for a keyboard in a meeting room:

- one question at a time: references (uncertain ones marked *da
  verificare*), the question, the answer buttons, *how to assess*, the
  evidence expected and the remediation hint, notes, photos and files,
  comments; the list of questions by framework, zone and domain with their
  state; the progress; a filter (all, to assess, flagged);
- **keyboard**: `Y`/`S` yes, `P` partial, `N` no, `X`/`A` not applicable,
  `0`–`5` maturity, `→` `J` `Enter` next, `←` `K` previous, `U` next to
  assess, `F` flag, `-` skip, `E` notes, `Esc` out of a field, `Ctrl+Enter`
  next from a field, `?` help; after an answer it moves on by itself
  (switchable);
- **autosave and offline**: answers go to an outbox on the device
  (`localStorage`) and are sent in the background, merged per question, with
  retries (1 s … 1 min); photos and files are kept in IndexedDB when the
  network is missing and uploaded with a client id (a retry stores the file
  once). The interview itself is kept on the device, so it opens without
  network. The header says *Salvato*, *Salvataggio…* or *Offline · N in
  attesa*;
- **several assessors** at once: each answer carries the time it was given
  on the device; an answer older than the one already on the server is not
  applied and comes back as a conflict (the last answer given wins);
- the camera (`capture`) for photos of cabinets, labels, screens.

## Scoring

For an answer: **s** = 1 for *yes*, 0.5 for *partial*, 0 for *no*; a
maturity question: level / 5. *Not applicable*, skipped and unanswered
questions do not count. Each question has a **weight** 1–5.

| Figure | Formula |
|---|---|
| Compliance % (domain, framework, zone, overall) | Σ (weight × s) / Σ weight × 100, over the answered questions |
| Maturity 0–5 | Σ (weight × m) / Σ weight, m = the maturity recorded, or 5 × s |
| Coverage % | (answered + not applicable) / applicable × 100 |
| Gap of a question | 1 − s (when s < 1) |
| **Risk** of a gap | weight × gap (0–5): high ≥ 3, medium ≥ 1.5, low below |
| **SL-A** of an FR in a zone (IEC 62443-3-3) | the highest level L ≤ SL-T such that every requirement (SR/RE) of the FR with level ≤ L is met — *yes*, *not applicable* or maturity ≥ 4 |
| Horizon of a gap | effort low → quick wins (≤ 1 month), medium → within 3 months, high → within 12 months |
| Effort estimate | 2, 8, 25 person-days for a full gap of effort low, medium, high; × the gap |

Gaps are listed by risk, then weight, then lower effort first. An answer may
carry a maturity on a yes/partial/no question too (shown, used in the
maturity figure). The applicable questions of an IEC 62443-3-3 zone are those
up to its SL-T: an SL 2 zone is not asked the SL 3 and SL 4 enhancements.

The effort figures are planning estimates to be confirmed with the customer,
not quotes.

## Catalogs and sources

Catalogs are YAML files embedded in the binary
([`internal/assessment/catalogs`](../../internal/assessment/catalogs)), loaded
and validated at start-up (a catalog that does not validate stops the
server: keys, versions, unique ids, both languages of every text, weights,
answer types, effort/cost classes, references to declared sources, levels).
Each question has: id, framework references, domain, weight, answer type
(`ynp`: yes/partial/no/n.a. with an optional maturity, or `maturity` 0–5),
question, guidance, evidence expected, remediation hint (Italian and
English), effort and cost class, and, for IEC 62443, the level from which it
applies. A new version of a catalog needs no migration: an assessment keeps
the copy it was created with; a re-assessment takes the new one, carrying
answers by id (and by the ids a question `replaces`).

An organization adds its own questions to a framework (Impostazioni ›
Moduli › Assessment; ids start with `C-`): they are added to the assessments
created afterwards, in a domain of the framework or in *Domande
dell'organizzazione*.

### NIS2 (`nis2`, 39 questions)

Domains: governance (Art. 20), the ten measures of Art. 21(2)(a)–(j), the
significant-incident reporting (Art. 23), scope and national duties.

| Source | Use | Certainty |
|---|---|---|
| Directive (EU) 2022/2555, OJ L 333, 27.12.2022 | Art. 2, 3, 12, 20(1)–(2), 21(1)–(4), 23(1), 23(3), 23(4)(a)–(d) | checked against the text |
| D.Lgs. 4 settembre 2024, n. 138 | art. 23 (management bodies), 24 (risk-management measures), 25 (incident notification) | articles checked; **paragraph numbering to verify**; art. 7 (yearly registration on the ACN platform), art. 3 and annexes: **marked uncertain** |
| ACN determinations on the baseline specifications (n. 164179/2025; n. 379907/2025, applicable from 15 January 2026) | baseline measures for important (annex 1) and essential (annex 2) entities, baseline significant incidents (annexes 3–4) | **not reproduced**: the individual requirement codes are to be checked on the annexes in force; the reference to annexes 3–4 is marked uncertain |
| Framework Nazionale per la Cybersecurity e la Data Protection (2025) / NIST CSF 2.0 | categories (GV.OC, GV.RM, GV.RR, GV.PO, GV.OV, GV.SC, ID.AM, ID.RA, ID.IM, PR.AA, PR.AT, PR.DS, PR.PS, PR.IR, DE.CM, DE.AE, RS.MA, RS.AN, RS.CO, RC.RP, RC.CO) | category level only |
| Implementing Regulation (EU) 2024/2690 | annex sections as good-practice guidance | binding only for the entity types of its Art. 1; **section numbers to verify** |

Four questions carry an uncertain reference; the catalog's notes and the
reports say so. Wording, guidance and remediation are ours, written for an
industrial organization (PLCs, SCADA, remote access of builders, backups of
programs).

### IEC 62443-3-3 (`iec62443_3_3`, 100 questions, per zone)

Every system requirement SR 1.1–7.8 and its requirement enhancements, by
foundational requirement FR1–FR7, each at the security level from which it
applies (SL 1–4). **Only the SR/RE identifiers and short titles are
referenced; the wording is ours**: the standard's text is copyrighted and
must be read in a licensed copy. The allocation of each SR/RE to a level
follows our reading of the standard's allocation table; the eight least
certain entries (SR 2.6, 2.11, 3.3 RE 2, 3.4, 3.7, 3.8, 3.9, 4.2) are
marked *da verificare*. Zones and SL-T follow IEC 62443-3-2.

### Quick check (`quickcheck`, 30 questions)

For a first meeting: governance, assets, network, access, protection,
backup, detection and incidents, suppliers; each question referencing the
NIS2 measure or the IEC 62443-3-3 requirement it anticipates. Answers are the
interviewee's statements, to be checked in a full assessment.

## Reports and exports

Through the report registry ([REPORTS.md](REPORTS.md)): ten section types
(`assessment_overview`, `assessment_summary`, `assessment_domains`,
`assessment_sl`, `assessment_gaps`, `assessment_roadmap`,
`assessment_delta`, `assessment_method`, `assessment_answers`,
`assessment_evidence`, with `params {"assessment_id": n, "limit": n,
"brief": bool}`) and two shipped templates:

- **`assessment-executive`** — the executive summary: scope and method, the
  summary in words and tiles, compliance per domain (radar), SL-A against
  SL-T per FR and zone (radar and tables), the top 10 gaps, the roadmap,
  the comparison with the previous assessment, the limits;
- **`assessment-technical`** — the technical report: all of it, with the
  sources, every gap, and the annexes of all answers (references, answer,
  notes, evidence count) and of the evidence (file, question, size,
  SHA-256).

Both have the organization's name and logo on the cover (organization
settings), a status line (draft or signed off, by whom, and the snapshot's
hash), in Italian or English. `GET /api/assessments/{id}/report.pdf?kind=
executive|technical&lang=it|en&format=pdf|xlsx` downloads one; `POST
/api/assessments/{id}/report` puts it in the report archive with a signed
link (what the CLI and the MCP server hand to a person). Every generation is
audited (`report.generate`, with the files' SHA-256).

Exports: `export.csv?what=answers|gaps` (UTF-8 with BOM, `;` in Italian),
`export.xlsx` (summary, domains, SL, gaps, answers, evidence, actions — real
numbers, filters, frozen header) and `export.json` (format
`openedge-assessment-export-v1`: organization, assessment, frameworks with
sources, zones, executive summary, scores, every question with its answer,
evidence, actions, delta, snapshot) for the organization's own document
templates.

## Remediation actions

Each gap can become a **remediation action** (owner, due date, status
open/in progress/done/cancelled, horizon, risk, effort, notes): one per gap
(asking again finds it), due by the gap's horizon (30, 90, 365 days). The
owner must be a user of the organization or one of its assessors; the owner
moves the status, assessors and administrators change the rest. Actions are
also made by hand.

Why not CAPA actions or CMMS work orders: a CAPA action needs a CAPA and its
8D (module `quality_nc`), a work order an asset and the maintenance module.
Neither fits a governance gap of an organization that may use no other
module — a consultancy-only organization. `remediation_actions` is generic
(its `source` names where an action comes from) and will also hold the
actions of the vulnerabilities and incidents of the next blocks.

## Dashboard

**Sicurezza OT › Assessment NIS2 / IEC 62443**: for the organization, the
latest assessment's compliance, maturity, gaps (high risk), open and overdue
actions, the trend of the signed-off assessments; for a global administrator
or an assessor with several customers, a table **per customer** and the
trend of each (`GET /api/assessments/dashboard?scope=all`).

## API

All under `/api/assessments`, `RequireAuth`, the organization context (with
the assessor's assignment) and `RequireModule(assessment)`.

| Method | Path | Who | What |
|---|---|---|---|
| GET | `/me` | all | role, writer in the organization, the organizations the caller may work in |
| GET | `/frameworks`, `/frameworks/:key` | all | catalogs (with the organization's questions) |
| GET | `/dashboard?scope=all` | all | per customer |
| GET | `/snapshots/verify` | all | the snapshot chain |
| GET / POST / DELETE | `/assignments[/:user_id]` | all / admin / admin | assessors |
| GET / POST / PUT / DELETE | `/custom-questions[/:cid]` | all / writers | the organization's questions |
| GET | `/people` | all | who an action can be given to |
| GET / POST / PUT / DELETE | `/actions[/:aid]` | all / writers / writers and owner / writers | remediation actions |
| GET / POST | `` | all / writers | list, create |
| GET / PUT / DELETE | `/:id` | all / writers / admin | delete only when not frozen |
| GET | `/:id/interview` | all | assessment, frameworks, zones, answers, score in one call |
| PUT | `/:id/answers` | writers | `{answers: [{framework, question_id, zone_id, value, maturity, notes, flagged, skipped, client_at}]}`, at most 500 |
| GET | `/:id/score`, `/:id/gaps`, `/:id/delta`, `/:id/snapshot` | all | |
| POST | `/:id/actions` | writers | actions from gaps `{keys, owner_id, min_risk}` |
| GET / POST | `/:id/comments` | all | |
| GET / POST / GET / DELETE | `/:id/evidence[/:eid]` | all / writers / all / writers | multipart `file`, `framework`, `question_id`, `zone_id`, `note`, `client_id`; ≤ 25 MB; photos, PDF, text, CSV, Office, zip (SVG, HTML and executables refused) |
| POST | `/:id/submit`, `/:id/reopen`, `/:id/reassess` | writers | |
| POST | `/:id/freeze` | writers, in person | `{note, signature?}` |
| GET | `/:id/report.pdf` | all | `kind`, `lang`, `format` |
| POST | `/:id/report` | writers | into the report archive |
| GET | `/:id/export.csv`, `.xlsx`, `.json` | all | |

## CLI and MCP

```bash
openedge assessment frameworks [nis2|iec62443_3_3|quickcheck]
openedge assessment create --title "NIS2 Nola" --frameworks nis2,iec62443_3_3 --zone "Cella robot:2" --zone "Rete di controllo:3"
openedge assessment answer 12 -f answers.csv          # framework;question_id;zone;value;maturity;notes (or JSON)
openedge assessment answer 12 --question NIS2-GOV-01 --value no --notes "nessuna delibera"
openedge assessment score 12 | gaps 12 | delta 13
openedge assessment submit 12 | reopen 12 | reassess 12
openedge assessment report 12 --kind executive --lang en -o sintesi.pdf
openedge assessment export 12 --format xlsx -o assessment.xlsx
openedge assessment actions --assessment 12 | actions-from-gaps 12 --owner 7 --min-risk 1.5
openedge assessment assessors | assign 9 | verify
```

Nothing in the CLI signs off: the sign-off is done in the web UI.

MCP tools: `list_assessment_frameworks`, `list_assessments`,
`create_assessment`, `answer_assessment_questions` (zones by name),
`get_assessment_score` (with `delta`), `list_assessment_gaps`,
`export_assessment_report` (pdf/xlsx into the archive with a link; json; csv),
`create_remediation_actions`, `list_remediation_actions`. **The MCP server
never signs off nor freezes**: no tool does, a `signature` in a tool's
arguments is dropped, and the freeze refuses requests marked
`X-OpenEdge-Client: mcp`.

## Limits

- The figures are as good as the answers: interviews and sampled evidence,
  not a technical audit of every device.
- SL-A is an estimate from the answers, not an IEC 62443 certification.
- The NIS2 catalog maps the Italian transposition and the ACN
  determinations at the level stated above; requirement-level conformity to
  the determinations must be checked on their annexes in force.
- Effort and cost classes are orders of magnitude for planning.
- Evidence files are kept in the database (like the NC and CAPA
  attachments): size them in the backups.

## Tests

- `internal/assessment`: catalogs load and validate (and a broken one does
  not), custom questions; scoring formulas, unanswered and skipped, SL-A per
  FR and zone, delta; the snapshot's canonical form and hash chain (a changed,
  removed or re-hashed snapshot found); against Postgres
  (`OPENEDGE_TEST_DSN`): who writes (admin, assigned assessor, not the
  customer's user), scope and zones checked, answers checked and the offline
  conflict, evidence types and idempotent uploads, submit and freeze (the
  snapshot in the audit chain, nothing written afterwards, a changed snapshot
  found), re-assessment and delta, actions from gaps (one per gap, the owner
  moves the status), dashboard, reports in both languages and exports,
  organization isolation, the organization deleted with its frozen
  assessments.
- `services/cli`: the tools listed, none signs, zones by name, CSV/JSON
  answers.
- `services/web-ui`: the interview's items, progress, keyboard, patches and
  outbox (`src/lib/assessment.test.ts`); the interview page — keyboard
  answers with autosave, offline outbox sent when the network is back,
  opening from the device, read-only when frozen
  (`src/pages/assessment/InterviewPage.test.tsx`).
- `test/acceptance/assessment.sh` (sourced by `run.sh`): the consultant
  assessor assigned to one organization and kept out of everything else,
  creation, CSV answers through the CLI, per-zone answers through MCP,
  evidence, the customer read-only, figures, review, the signed sign-off
  (428, never from MCP), the snapshot in the audit chain, the PDFs' sections
  in both languages, exports, re-assessment and delta, a tampered snapshot
  found, actions, another organization kept out, the module off.
