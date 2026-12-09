# Energy (ISO 50001)

The **Energia** pack (module `energy` in [`MODULES.md`](../reference/MODULES.md), on by
default like every module) is energy management on top of the platform's
own blocks. It adds no second engine: a meter is a tag, a virtual meter is a
calculated tag ([CALCULATED_TAGS.md](CALCULATED_TAGS.md)), bands and days
are the report calendars' ([REPORTS.md](REPORTS.md)), the peak alarm is an
ISA-18.2 alarm ([ALARMS.md](ALARMS.md)), the monthly report is a report
template. What it adds is what ISO 50001 and ISO 50006 ask on top: the
meter tree and its balance, carriers and conversion factors, tariffs and
cost centers, EnPIs and their baselines, CO₂ by scope, the quarter-hour
peak forecast.

- Code: [`internal/energy`](../../internal/energy) (pure: carriers and
  factors, tree and balance, tariffs, regression and CUSUM, peak forecast;
  with the database: store, the `energy_daily` aggregation, queries, the
  jobs, the report sections, the CO₂ export), handlers in
  [`internal/handlers/energy.go`](../../internal/handlers/energy.go), tables in
  [`internal/db/energy.go`](../../internal/db/energy.go), wiring in
  [`services/core-api/energy.go`](../../services/core-api/energy.go).
- UI: **Energia → Cruscotto energia** (`/energy`), **Contatori energia**
  (`/energy/meters`), **Impostazioni → Moduli → Tariffe e fattori**
  (`/settings/modules/energy`; the old `/energy/settings` redirects there).
- CLI: `openedge energy …`; MCP tools below.

## Meters

A meter belongs to a site (and optionally an area), has a **carrier** and
is bound to a **tag**:

| Mode | Tag | Quantity of a period |
|---|---|---|
| `counter` | an energy counter (kWh, Sm³, m³) | its growth, the reports' `delta`: the reading before the period is the start, a counter that goes down was reset or rolled over and what it shows after is counted |
| `power` | a rate (kW, Sm³/h) | its time integral, the reports' `integral` (value × hours, per historian bucket) |

`multiplier` turns the tag's unit into the carrier's (0.001 for Wh, a CT
ratio). Kinds:

- `general`: a supply point (the utility's meter, a main switchboard);
- `sub`: under a parent meter, same carrier and same site;
- `virtual`: bound to a **calculated tag** — the arithmetic between meters
  (`t12 - t13 - t14`, a sum of three lines) is an expression of
  `internal/calc`, evaluated, historized and published like any tag.

The tree is checked when saved: no cycle, a child has its parent's carrier
and site, every tag and the site belong to the organization (another
organization's tag is refused with `400`). A meter's tag must be
historized: everything is computed from the history.

### Balance and the unmetered share

For every meter with children, **non misurato** (unmetered) is the
parent's quantity minus the sum of its children's — losses and loads
without a sub-meter — in every unit, by band and in cost, with its share of
the parent in %.

**Cost centers** split the consumption without counting anything twice:
each meter's own share (its reading minus its children's; a leaf's whole
reading) goes to its own cost center, or to the nearest one up the tree, or
to *Non assegnato*. The cost centers of a carrier add up exactly to its
root meters.

**Totals by carrier** are the roots of the tree. The totals of final and
primary energy, TEP and CO₂ count only carriers of scope 1 and 2 (see
below): compressed air and steam made on site from electricity and gas are
shown but not added again.

## Carriers and factors

| Carrier | Unit | Scope by default |
|---|---|---|
| `electricity` | kWh | 2 |
| `natural_gas` | Sm³ | 1 |
| `heat` (district heating) | kWh | 2 |
| `water` | m³ | 0 (a resource, no conversion) |
| `compressed_air` | Nm³ | 0 (made on site) |
| `steam` | kg | 0 (made on site; bought steam: scope 2 with the supplier's factor) |

Each carrier has, **per year**, factors per native unit: kWh (final
energy), primary energy factor (per kWh), TEP, kg CO₂ location-based and,
optionally, market-based, its scope and the **source** of the numbers. The
migration seeds Italian defaults for 2022–2025 as rows without an
organization, never overwriting them later:

| | Default | Source (noted with each row) |
|---|---|---|
| Electricity TEP | 0.187 tep/MWh | delibera AEEG EEN 3/08 |
| Electricity primary factor | 2.42 (fP,tot) | DM 26/06/2015 «Requisiti minimi» |
| Electricity CO₂ location | 0.257 → 0.235 kg/kWh (2022 → 2025) | ISPRA, consumption factors — indicative, check the latest edition |
| Electricity CO₂ market | 0.457 → 0.435 kg/kWh | AIB European Residual Mixes — indicative |
| Natural gas | 9.59 kWh/Sm³ (PCI 34.5 MJ/Sm³), fP 1.05, 0.000836 tep/Sm³, 1.94 kg CO₂/Sm³ | national standard parameters (MASE/ISPRA), circolare MiSE 18/12/2014 |
| Heat | fP 1.5, 0.086 tep/MWh, 0.25 kg CO₂/kWh | defaults without the network operator's declared values |

They are starting points: an organization overrides any carrier and year
(**Tariffe e fattori → Fattori**, `PUT /api/energy/factors`), going back to
the default by deleting its own row; the global administrator changes the
platform's rows (`"platform": true`). A year without a row takes the
latest year before it.

## Tariffs and costs

A tariff prices a carrier by **band** over a validity (`valid_from` …
`valid_to`, both included, open when empty), for every site or for one.
Its bands are a **report calendar**: the ARERA F1/F2/F3 preset
(`it-arera-f123`: F1 Mon–Fri 08–19; F2 Mon–Fri 07–08 and 19–23, Saturday
07–23; F3 the rest, Sundays and national holidays including Easter Monday)
or any calendar the organization made in the reports (`calendar:<id>`).
`prices` are per native unit (€/kWh, €/Sm³) by band key; `fixed_per_unit`
is added to every band (network and system charges, excise paid per unit).

The cost of a band is its quantity × (price of the band + fixed part). For
each meter and day the tariff is: same carrier, valid that day, the site's
own before the organization's, the one that started last. A carrier with
no tariff is cut into bands by the organization's default calendar
(settings) and has no cost.

**15-minute profiles**: `GET /api/energy/meters/:id/profile?day=` gives a
meter's 96 (92, 100) quarter hours of a day from the historian's minute
buckets: quantity and, for electricity, the average kW.

## The `energy_daily` job

What each meter measured each day in each band, in every unit (quantity,
kWh, primary kWh, TEP, CO₂ location and market), with its cost and the
tariff used: everything else (balances, cost centers, EnPIs, baselines,
CO₂, the dashboard, the reports) reads these rows, so a month of a hundred
meters is a few thousand rows rather than millions of samples.

- A **day** is a calendar day in the site's time zone (the report
  settings: the site's zone, else the organization's; then the site's and
  the organization's own time zone; else the server's):
  23 or 25 hours on the days the clocks change, with the band edges in
  local time on every day. Each historian bucket (an hour, or a minute
  when a band edge is not on the hour) belongs to the band it starts in, as
  in the reports. A counter reading belongs to the bucket it was taken in:
  the growth up to a reading at 08:00:00 is counted in F1's 08:00 bucket —
  a meter recording its readings at the end of each period (07:59:59) or a
  polling a few seconds apart keeps the band edge exact.
- **Every 15 minutes** (`OPENEDGE_ENERGY_DAILY_MINUTES`) today and
  yesterday are computed again (yesterday's last readings may arrive
  late). A day is rewritten whole, in one transaction.
- **Backfill on demand**: `POST /api/energy/backfill {"from", "to"}` (both
  included, at most 800 days), `openedge energy backfill`, the MCP tool
  `backfill_energy`, the button in the settings — after adding meters or
  tariffs or importing history. Synchronous: it answers with the days and
  rows written.
- **High availability**: the job runs on the active server only
  (`internal/cluster`, observed like the report scheduler); writes are
  idempotent.
- Organizations with the module off are skipped.

The variables computed from tags (below) are stored day by day by the same
job.

## EnPIs and baselines (ISO 50006)

**Variables** explain consumption, one value a day:

| `source` | Value of a day |
|---|---|
| `tag` | a tag's daily aggregate (`delta` of a piece counter, `integral`, `avg`, `sum`, `max`, `min`, `last`) |
| `hdd` | heating degree-days: max(0, base − mean outdoor temperature), base 18 °C by default (settings, or per variable) |
| `cdd` | cooling degree-days: max(0, mean − base), base 22 °C by default |
| `manual` | typed in (`PUT /api/energy/variables/:id/values`); a value holds until the next one (m², beds, passengers) |

An **EnPI** is the energy of a set of meters divided by a variable
(kWh/piece, kWh/m², kWh/passenger, kWh/GG) — or the energy alone without
one — day by day and over the period, and against its baseline when it has
one (`improvement_pct`).

A **baseline** is a linear regression of the daily energy of a set of
meters on its variables (none: the mean; one or several: multivariable
OLS), fitted on a baseline period `[train_from, train_to)` when it is saved
or refitted. Only days with readings and a value of every variable count.
The model carries the intercept and coefficients, **R²** (and adjusted
R²), RMSE with n − p degrees of freedom and **CV(RMSE)** = RMSE / mean
(ASHRAE Guideline 14), and is **accepted** when R² ≥ `r2_min` (0.75) and
CV(RMSE) ≤ `cv_rmse_max` (20 % on daily data); otherwise the reason is
given. From `report_from` on, each day has its **expected** energy, the
**deviation** (measured − expected) and the **CUSUM** (their running sum): a
line going down is a saving; the period's savings are expected − measured,
in units and in %.

The energy is in the carrier's unit when the meters share one, in kWh
otherwise.

## CO₂ (Scope 1 and 2)

From the roots of the tree, site by site and carrier by carrier: quantity,
kWh, primary kWh, TEP, t CO₂ location-based and market-based (location
when a carrier has no market factor), the scope and the factor's source.
Scope 1 is the scope-1 carriers' location CO₂; Scope 2 is given both ways.

`GET /api/energy/co2/export?year=2026&format=csv|xlsx` writes it for the
sustainability report (CSRD, ESRS E1): one row per site and carrier, then
the Scope 1, Scope 2 and energy totals. The CSV uses commas and dot
decimals (for tools); the workbook has real numbers.

## Peak demand

Distributors bill, and contracts cap, the **average power over each
quarter hour**. For every electricity meter with a `contracted_kw` or a
`peak_threshold_kw` (which wins) and a power — its `power_tag_id`, its own
tag in `power` mode, or its counter's rate — the job forecasts, every 10
seconds (`OPENEDGE_ENERGY_PEAK_TICK_SECONDS`), the current quarter's
average if the load stays as now:

```
forecast = (energy so far + power now × time left) / 15 min
```

(power held from sample to sample, the last one before the quarter
included). When the forecast reaches the threshold — after
`peak_min_elapsed_s` of the quarter (120 s by default: the first seconds
forecast from too little) — an **alarm** is raised: an `alarm_events` row of
type `energy_peak` filed under the power tag, `warning` (or `critical` when
the forecast reaches the contracted power), with the meter, the quarter and
both figures in its message. It goes through the platform's alarm path: the
ISA-18.2 console (acknowledge with a comment, shelve, out of service),
notifications, escalation, webhooks, `…/_events/alarm` on the namespace,
the KPIs. It is raised while there is still time to shed load: before the
quarter's average itself reaches the threshold. It clears when the
forecast drops 5 % below the threshold, or when the quarter ends.

At the end of each quarter its average is recorded in `energy_peaks` with
the highest forecast, the threshold and whether it was exceeded:
`GET /api/energy/peaks` (highest first), the dashboard, the `energy_peaks`
report section. Only meters with a threshold or a contracted power are
watched and recorded.

## Namespace

Retained, by the active server, when they change and every five minutes at
least (`docs/adr/0001-unified-namespace.md`; `_energy` is a reserved level
like `_state`):

```
uns/{org}/{site}/_energy           a site's summary
uns/{org}/{site}/{area}/_energy    an area's, for meters placed in an area
```

```json
{"org_id": 2, "site_id": 3, "site": "Sede", "day": "2026-12-07",
 "today": {"electricity": {"quantity": 1834.5, "unit": "kWh", "kwh": 1834.5, "cost": 342.1}},
 "kwh": 1834.5, "cost": 342.1, "co2_kg": 431.1,
 "power_kw": 812.0, "quarter_forecast_kw": 640.3, "quarter_threshold_kw": 700, "ts": 1765105200000}
```

`today` is the roots of the tree (a sub-meter is inside its parent), as
far as the last `energy_daily` pass (15 minutes); the power and the
forecast are the watched meters', from the last peak pass. Organizations
with the module off publish nothing. Like the area `_state`, these topics
are not recorded in `uns_retained`: renaming a site leaves its old summary
until the broker's retained store is cleared.

## Reports

The pack registers report **section types** (`internal/reports`
`RegisterSection`), with their settings in the section's `params`
(`site_id` — the header's site by default —, `carrier`, `enpi_id`,
`baseline_id`, `meter_id`, `top`):

| Section | What it shows |
|---|---|
| `energy_cost` | cost centers × bands: quantity and € per band and in total, the total row, tiles (energy, cost, average price) |
| `energy_balance` | the meter tree: total, bands, cost, unmetered quantity and % |
| `energy_co2` | carriers by site: quantity, kWh, primary, TEP, CO₂ location/market; tiles Scope 1, Scope 2, primary, TEP |
| `enpi` | an EnPI (value, baseline value, improvement) and its baseline (expected, measured, savings, R², CV(RMSE), the CUSUM table and chart) |
| `energy_yoy` | each root meter against the same period a year before |
| `energy_peaks` | the highest quarter hours of the period |

An organization with the module off gets a line saying so instead of the
figures. Shipped templates (`GET /api/reports/meta`, buttons in the report
editor): `energy-monthly-cost-centers` (the monthly report per cost center
with F1/F2/F3), `energy-diagnosis-102` (the summary of an energy diagnosis
in the structure of D.Lgs. 102/2014 and the ENEA guidelines: general data,
carriers, energy model, cost centers, year over year, peaks, EnPIs,
improvement measures) and `energy-yoy`. They are generated, scheduled,
archived and emailed by the report engine like any other.

## API

All under `/api/energy`, with `RequireAuth`, the organization context and
`RequireModule("energy")`; reads for every member, changes for
administrators. Every query is scoped to the organization: another
organization's ids answer 404.

| Method | Path | |
|---|---|---|
| GET | `/meta` | carriers, kinds, modes, variable sources, preset calendars, section types |
| GET / PUT | `/settings` | default calendar, degree-day bases, thresholds, peak alarm |
| GET / POST | `/meters` | |
| GET / PUT / DELETE | `/meters/:id` | a meter with sub-meters answers 409 |
| GET | `/meters/:id/profile?day=` | 15-minute profile |
| GET | `/balance?from=&to=&site_id=` | the tree, carriers, cost centers, bands, totals (days, `to` excluded; this month by default) |
| GET | `/dashboard?from=&to=&site_id=` | the balance and the days by carrier |
| GET | `/co2?year=` (or `from`/`to`) | Scope 1 and 2 |
| GET | `/co2/export?year=&format=csv\|xlsx` | the inventory as a file |
| GET / PUT | `/factors` | the platform's and the organization's factors / save one |
| DELETE | `/factors/:id` | back to the default |
| GET / POST, PUT / DELETE `/:id` | `/tariffs` | |
| GET / POST, PUT / DELETE `/:id` | `/variables` | |
| GET / PUT | `/variables/:id/values` | daily values (typed in) |
| GET / POST, PUT / DELETE `/:id` | `/enpis` | |
| GET | `/enpis/:id/series?from=&to=` | |
| GET / POST, GET / PUT / DELETE `/:id` | `/baselines` | the model is fitted when saved |
| POST | `/baselines/:id/refit` | |
| GET | `/baselines/:id/cusum?from=&to=` | from `report_from` to today by default |
| GET | `/peaks?from=&to=&meter_id=&limit=` | recorded quarter hours |
| GET | `/peaks/forecast` | the current quarter of the watched meters |
| POST | `/backfill` | `{from, to}` |

Errors are `400` with `error` (a validation), `404`, `409` (`in_use`).

## CLI and MCP

```bash
openedge energy meters
openedge energy meter-save -f meter.json           # --id N replaces
openedge energy balance --from 2026-11-01 --to 2026-12-01 --site 1
openedge energy enpi 3 --from 2026-11-01
openedge energy baselines
openedge energy cusum 2
openedge energy forecast
openedge energy peaks --from 2026-11-01 --limit 20
openedge energy co2 --year 2026 --export xlsx -o co2-2026.xlsx
openedge energy tariffs
openedge energy tariff-save -f tariffa.json
openedge energy factors
openedge energy backfill --from 2026-01-01 --to 2026-11-30
```

MCP tools: `list_meters`, `save_meter`, `get_energy_balance`, `list_enpis`,
`get_enpi`, `list_energy_baselines`, `save_energy_baseline`,
`get_baseline_cusum`, `get_peak_forecast`, `list_energy_peaks`,
`get_co2_inventory`, `list_energy_tariffs`, `save_energy_tariff`,
`backfill_energy`. With the module off, a command or tool fails with
*module "energy" is switched off for this organization*.

## Tables

`energy_settings`, `energy_meters`, `energy_factors` (with the platform's
rows, `org_id` NULL), `energy_tariffs`, `energy_daily` (meter, day, band),
`energy_variables`, `energy_variable_daily`, `energy_enpis`,
`energy_baselines`, `energy_peaks`, `energy_peak_state`: all with
`org_id`, created idempotently by `MigrateEnergy` from
`runAutoMigrations`. Switching the module off deletes nothing.

## Tests

- `internal/energy`: the balance with its unmetered share and cost
  centers adding up to the root, the tree's checks, carrier conversion and
  the choice of factors by organization and year, a day split into bands
  on the 23- and 25-hour days (power and counter in Wh), the choice of the
  tariff, the regression (exact coefficients, CV(RMSE) by hand, noise,
  refusals), a 10 % saving found by the CUSUM, the quarter-hour forecast
  from a power and from a counter and the alarm decision (raise before the
  average reaches the threshold, hysteresis, min elapsed); against
  Postgres (`OPENEDGE_TEST_DSN`): a Rome working day through the real
  aggregation (bands, costs, unmetered, cost centers), CO₂ from the roots,
  the CSV and Excel, another organization unable to read, bind or hang
  meters under ours, the peak job raising and clearing through the alarm
  hooks, recording the quarter and skipping an organization with the
  module off.
- `test/acceptance/run.sh`: `metersim.py` publishes a day of a main
  counter, two line counters and an HVAC power on their namespace topics
  (readings with their own timestamps, stored by the real historian) and
  works out on its own what must come out; the tree's balance, the
  F1/F2/F3 split, the costs and the cost centers match it to the cent; 90
  days of a counter and an outdoor temperature with a 10 % saving in the
  last 30 are backfilled, the degree-day baseline is accepted and finds the
  saving between 9 and 11 %; a live power raises the `energy_peak` alarm
  on the ISA-18.2 console while the quarter's average is still under the
  threshold, and the site's `_energy` summary is on the namespace; the
  shipped monthly template is generated and emailed through the report
  engine (the SMTP sink) with the same euros in the Excel and the PDF; the
  CO₂ export; another organization sees, binds and reads none of our
  meters, and with the module off gets `403 module_disabled`, no energy
  pages in its modules, and a CLI and an MCP that say so.
