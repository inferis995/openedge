# OT risk assessment (IEC 62443-3-2) — Sicurezza OT pack

The module `ot_risk` (requires `ot_zones`) of the **Sicurezza OT e NIS2** pack
([MODULES.md](../reference/MODULES.md)): the detailed risk assessment of the zones and
conduits ([OT_ASSETS.md](OT_ASSETS.md)) that IEC 62443-3-2 asks for (ZCR 5),
in a simple and explainable way, next to the assessments
([ASSESSMENT.md](ASSESSMENT.md)) and the passive IDS ([OT_IDS.md](OT_IDS.md)).

> **What this is not.** A method to make the reasoning explicit and
> repeatable, not a certified one and not a quantitative analysis: the
> numbers are ordinal levels a person chooses on the organization's own
> scales; the SL-T is a suggestion with its reasons, the decision stays
> with who knows the plant. Safety (IEC 61511 / HAZOP) is an input, not
> something this replaces.

Code: [`internal/otrisk`](../../internal/otrisk) (scales, the threat catalog
[`catalog/threats.json`](../../internal/otrisk/catalog/threats.json), the computation,
countermeasures, SL-T, reviews, report sections), handlers in
[`internal/handlers/ot_risk.go`](../../internal/handlers/ot_risk.go), routes in
[`services/core-api/ot_ids_risk.go`](../../services/core-api/ot_ids_risk.go),
UI under **Sicurezza OT › Analisi del rischio** and **Impostazioni › Moduli ›
Analisi del rischio OT**.

## Who does what

As in the rest of the pack: an administrator of the organization, a global
administrator and an assessor assigned to the organization write; the
organization's other users read. **Accepting a risk** is a person's act in
their own session: an electronic signature (`ot_risk.accept`, required by
default) when the Compliance pack's `esignature` module is on, an approval
recorded with name, time and note otherwise. The MCP server and API keys
never accept a risk (403 `signature_not_interactive`), and no MCP tool exists for it.

## The method

For each **zone** or **conduit**, one risk per threat scenario:

1. **Threat** — from the catalog (about twenty OT threats written for this
   product: ransomware on the supervision, vendor remote access, PLC logic
   changed, flooding, insider, removable media, default credentials, known
   vulnerabilities, supply chain, forged commands on unauthenticated
   protocols, ARP spoofing, wireless, physical access, the SIS, theft of
   projects, cloud/IIoT, misconfiguration, obsolescence, time tampering,
   monitoring gaps), each with a default likelihood and impacts, the
   **attacker level** that would carry it out (1 casual … 4 extended
   resources, as IEC 62443-3-3 defines the SLs), the foundational
   requirements (FR1–FR7) it concerns and typical countermeasures. The
   organization adds its own threats. A scenario can be written freely too.
2. **Likelihood** 1–5 and **impact** 1–5 per category — safety,
   environment, production, financial, reputation — on the organization's
   **scales** (each level with a name and a description it rewrites in its
   own words). The impact of a risk is its worst category.
3. **Inherent risk** = likelihood × impact (1–25), in **bands** (low ≤ 4,
   medium ≤ 9, high ≤ 16, critical ≤ 25 by default; renamed and moved by the
   organization).
4. **Countermeasures** lower the likelihood (prevention, detection) or the
   impact (containment, recovery) by one or two levels, never below 1. Each
   says whether it **counts now and why**:

   | Kind | In effect when |
   |---|---|
   | `assessment` | the linked answer of an assessment is "yes" (full credit); "partial" (one level less); otherwise not — the answers offered are those of the assessments whose zones refer to the zone, and the organization-wide answers of the latest assessment |
   | `vulnerability` | the linked confirmed vulnerability's remediation action is done, or the match was dismissed |
   | `ids` | the IDS module is on and a sensor saw an asset of the zone (or of a conduit's zones) in the last 24 hours |
   | `manual` | always: a person declares it |

5. **Residual risk** = the lowered likelihood × the lowered impact, compared
   with the **tolerable** level (6 by default).
6. **Aggravating factors**: confirmed vulnerabilities in the zone not yet
   remediated, known exploited (KEV) or critical (CVSS ≥ 9), suggest one
   level more of likelihood (shown, not applied).
7. **Treatment**: reduce (with **treatment actions** in the pack's
   remediation actions, `source = risk`, due in 30 days for a critical
   residual, 90 high, 180 medium, 365 otherwise), accept, transfer, avoid.
   A risk above the tolerable level with no open action and no valid
   acceptance is **to be decided**.
8. **Acceptance** holds for the residual risk as it was accepted, until a
   date (the review period, 12 months by default): when the residual
   changes (a countermeasure stops counting, a vulnerability appears), the
   acceptance **lapses** and says so.

Every risk shows how it was computed (`inherent = 4 × 5 = 20 (critical)`,
`−1 likelihood: …`, `residual = 3 × 3 = 9 (medium)`).

## SL-T from risk

For each zone (with the conduits that reach it), the SL-T its risks call
for, from the **inherent** risk (the countermeasures are what the SL-T is
meant to require) and the threat's attacker level:

| Inherent band | SL-T |
|---|---|
| low | 1 |
| medium | the attacker's level, up to 2 |
| high | the attacker's level |
| critical | the attacker's level, at least 3 |

The zone's suggestion is the highest of its risks, with the risk that
drives it and each risk's reasoning; compared with the zone's SL-T it is
*to be raised*, *consistent* or *above what the risk calls for*. A writer
applies it to the zone in one click (the zone's SL-T then flows to the
assessments' zones only on request, as in [OT_ASSETS.md](OT_ASSETS.md)).
Custom bands map to the four by their position.

## Register, heat map, trend

- The **register**: every risk, worst residual first, with zone or conduit,
  scenario, likelihood × impact, inherent and residual, treatment, actions,
  acceptance (valid, lapsed) or *to be decided*.
- The **heat map**: 5 × 5 (likelihood rows, impact columns), inherent and
  residual side by side, each cell with its count and its risks.
- **Reviews** freeze the register (each risk's scores, the counts by band,
  the sums); the **trend** shows the sums of inherent and residual risk and
  the risks above the tolerable level review after review, with the
  register now as the last point.

## Reports

Through the report registry ([REPORTS.md](REPORTS.md)), with `params
{"assessment_id": n, "limit": n}` (with an assessment: the risks of the
inventory zones its zones refer to):

| Section | What |
|---|---|
| `ot_risk_heatmap` | the two heat maps (drawn in the PDF, coloured by band) and the SL-T suggested per zone with the driving risk |
| `ot_risk_register` | tiles (risks, high or critical inherent, residual above tolerable, accepted) and the register |

The template **`ot-risk-assessment`** puts them together (landscape);
`GET /api/ot-risk/report.pdf?lang=&format=` downloads it,
`POST /api/ot-risk/report` keeps it in the archive with a signed link. The
assessment's **technical report** (`assessment-technical`) carries both
sections after the inventory's, before its annexes.

## API

`/api/ot-risk` (`RequireModule(ot_risk)`, `RequireAuth`, the assessments'
organization context).

| Method | Path | What |
|---|---|---|
| GET | `/ot-risk/me` | writer |
| GET / PUT | `/ot-risk/settings` | the scales: `likelihood` (5 levels), `impacts` (categories with 5 levels), `bands`, `tolerable`, `review_months` |
| GET / POST / PUT / DELETE | `/ot-risk/threats[/:tid]` | the catalog and the organization's threats (`ORG-01`…) |
| GET / POST | `/ot-risk/risks` | the register (`zone_id`, `conduit_id`, `band`, `status`, `q`) with its summary; create (`zone_id` or `conduit_id`, `threat_key`, `title`, `scenario`, `consequences`, `likelihood`, `impacts`, `countermeasures`, `treatment`, `owner_id`; what is missing comes from the threat) |
| GET / PUT / DELETE | `/ot-risk/risks/:rid` | one risk with its computation and actions |
| POST | `/ot-risk/risks/:rid/accept` | `{note, until}`: a person's acceptance (signature when required) |
| POST | `/ot-risk/risks/:rid/revoke` | withdraw it |
| POST | `/ot-risk/risks/:rid/actions` | `{title, owner_id, due_at}` → a remediation action |
| GET | `/ot-risk/countermeasure-options` | `zone_id` or `conduit_id`: answers, vulnerabilities, IDS coverage to link |
| GET | `/ot-risk/heatmap` | inherent and residual (`zone_id`) |
| GET / POST | `/ot-risk/sl`, `/ot-risk/sl/:zid/apply` | the suggestions; apply one |
| GET / POST / GET | `/ot-risk/reviews[/:vid]` | the trend; freeze a review; one review |
| GET / POST | `/ot-risk/report.pdf`, `/ot-risk/report` | the report |

## CLI and MCP

```bash
openedge ot risks --zone 4 | risk 7 | threats | heatmap | risk-sl
openedge ot risk-create --zone 4 --threat T03 --likelihood 2 --impacts "production=4,safety=4"
openedge ot risk-action 7 --owner 12 | risk-review --title "Riesame 2026" | risk-report --lang en -o rischio.pdf
```

MCP tools: `list_ot_risks`, `list_ot_risk_threats`, `save_ot_risk`,
`get_ot_risk_overview`, `create_ot_risk_action`, `export_ot_risk_report`.
None accepts a risk.

## Limits

- Ordinal scales multiplied: a 4 × 2 and a 2 × 4 are the same score; the
  bands, not the numbers, carry the meaning. Countermeasure credits are a
  person's judgement (one or two levels), checked against facts only for
  the linked kinds.
- The SL-T rule is one reasonable reading of IEC 62443-3-2 ZCR 5, written
  down so it can be argued with; it does not replace the standard's
  requirement to document the reasoning for each zone.
- An assessment answer counts as the answer is now, whatever assessment it
  belongs to (a signed-off one included); IDS coverage says a sensor sees
  the zone, not that every path into it is watched.
- Scales are per organization; changing them recomputes every risk (the
  reviews keep the scores they froze).

## Tests

- `internal/otrisk` (unit): the catalog complete in both languages, the
  scales' validation, bands and custom bands, inherent and residual with
  countermeasures in and out of effect, never below 1, the SL-T rule, the
  heat map, the zones' suggestions.
- `internal/otrisk` (Postgres): a risk from a threat on a zone, a reader and
  a zone-less risk refused, the countermeasure options (an assessment's
  answer through the zone's reference, IDS coverage), the answer counting
  then not ("partial"), acceptance then lapsed when the residual changes,
  revoked, a treatment action in the remediation actions, the SL-T
  suggested (SIS, attacker 4) and applied, a review and the trend, the
  organization's own threat, a KEV vulnerability as aggravating factor and
  its remediation as countermeasure, another organization kept out, the
  PDF and Excel in both languages, the technical template's sections.
- `services/web-ui`: the residual preview, custom bands, hour ranges
  (`src/lib/otIdsRisk.test.ts`).
