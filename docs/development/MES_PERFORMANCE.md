# MES at the size of a large plant: measured

What the MES ([MES.md](../modules/MES.md) and its modules: scheduling, batch,
non-conformities and CAPA, labor, custom fields) does with a year of a
large plant behind it and fifty people using it at once, what was found
slow or wrong, what was changed, and the numbers before and after.

## The test

`test/load/mes.sh` (the harness is `test/load/mesload`) runs the stack
natively — Postgres, Redis, Mosquitto, core-api — seeds an organization and
loads it:

| What | How much |
|---|---:|
| Sites, areas, machines (+ batch reactors) | 5, 20, 200 (+ 10) |
| Production orders, with five-operation routings and five custom fields | 50,000 (250,000 operations) |
| Order and operation events | 660,000 |
| Lots, genealogy links | 500,000, 952,000 |
| Stops (80 % justified) | 200,000 |
| SPC characteristics, subgroups | 400, 2,000,000 |
| Non-conformities (defects, events), CAPA | 100,000, 5,000 |
| Labor entries (200 operators) | 500,000 |
| Batches with a complete, verifiable electronic batch record | 2,000 (32,000 record events) |
| ERP imports, confirmations, runs | 30,000, 23,650, 5,000 |

The structure with rules (reason tree, defect catalog, custom fields,
detectors, the ERP connector, one batch through the engine) is made through
the API; the volume with `INSERT … SELECT generate_series`, the batch
records chained with the engine's own hash (`batch.EventHash`). The
database is 1.4 GB.

Then, for three minutes: **50 users** opening the MES's pages — lists,
details, dashboards and Paretos, the operator panel's calls, CSV exports,
PDF reports — with a think time of 0.2–1 s each, while **200 machine
counters** publish one to three pieces a second each on the Unified
Namespace (good, total, scrap and run state, as drivers do; a machine in ten
stops for a minute) and the runtime counts them on the running operations.
Before the users, the **scheduler** plans the 2,500 released and planned
orders (13,100 operations on 200 machines, earliest due date, forward)
three times and publishes the plan.

One 4-vCPU, 16 GB machine runs everything (Postgres with 256 MB of shared
buffers, as `postgres/postgresql.conf`). Times in ms, p50 / p95 / p99.

## Before and after

Before: the code as it was (master before this change); after: with the
changes below. Same seeded database (a copy of it for each run), same
load. The run before is without the two lot traces: with them, core-api
was killed for lack of memory within a minute (each trace read the
organization's whole genealogy, a million links, into memory).

| Endpoint | Kind | Before | After |
|---|---|---:|---:|
| orders list | list | 619 / 894 / 1006 | 16 / 80 / 134 |
| orders list running | list | 94 / 267 / 372 | 17 / 79 / 149 |
| orders list search | list | 237 / 422 / 451 | 142 / 229 / 289 |
| orders list custom filter | list | 135 / 311 / 338 | 29 / 106 / 213 |
| orders list custom sort | list | 287 / 440 / 554 | 137 / 231 / 245 |
| order detail | detail | 290 / 737 / 982 | 61 / 215 / 358 |
| order operations | detail | 335 / 759 / 958 | 54 / 202 / 295 |
| order events | detail | 76 / 312 / 385 | 12 / 70 / 116 |
| articles list | list | 88 / 244 / 369 | 15 / 57 / 102 |
| machines | list | 44 / 188 / 270 | 7 / 46 / 84 |
| panel current order | panel | 305 / 764 / 1189 | 53 / 197 / 346 |
| panel current operation | panel | 114 / 368 / 473 | 17 / 97 / 191 |
| panel stops to justify | panel | 61 / 180 / 266 | 13 / 64 / 99 |
| panel samples due | panel | 76 / 304 / 368 | 17 / 62 / 112 |
| panel crew | panel | 60 / 258 / 323 | 10 / 67 / 122 |
| panel machine queue | panel | 46 / 212 / 286 | 10 / 62 / 83 |
| panel reasons | panel | 37 / 145 / 294 | 5 / 40 / 69 |
| downtime list | list | 223 / 458 / 569 | 28 / 88 / 130 |
| downtime list machine | list | 90 / 252 / 318 | 23 / 93 / 203 |
| downtime detail | detail | 50 / 183 / 200 | 8 / 46 / 61 |
| downtime pareto 7d | dashboard | 278 / 621 / 791 | 15 / 79 / 154 |
| downtime pareto 30d machine | dashboard | 324 / 656 / 713 | 29 / 113 / 154 |
| downtime pareto 365d | dashboard | 389 / 807 / 1002 ¹ | 170 / 264 / 310 |
| downtime reliability 30d | dashboard | 375 / 685 / 931 | 32 / 109 / 183 |
| spc characteristics | list | 99 / 396 / 502 | 19 / 74 / 188 |
| spc chart | detail | 87 / 322 / 431 | 19 / 90 / 141 |
| spc chart 365d | detail | 95 / 262 / 340 | 24 / 81 / 118 |
| lots list | list | 296 / 629 / 812 | 10 / 54 / 79 |
| lots search | list | 590 / 835 / 1705 | 15 / 57 / 91 |
| lot detail | detail | 63 / 234 / 432 | 8 / 52 / 103 |
| lot trace forward | detail | out of memory | 138 / 388 / 492 |
| lot trace backward | detail | out of memory | 102 / 404 / 482 |
| nc list | list | 296 / 590 / 690 | 49 / 130 / 191 |
| nc list open | list | 174 / 420 / 525 | 59 / 138 / 175 |
| nc detail | detail | 127 / 412 / 582 | 20 / 105 / 186 |
| nc kpis | dashboard | 436 / 848 / 944 | 165 / 301 / 389 |
| nc pareto defect | dashboard | 293 / 516 / 601 | 159 / 252 / 294 |
| capa list | list | 193 / 459 / 470 | 54 / 123 / 177 |
| capa detail | detail | 93 / 286 / 461 | 14 / 65 / 96 |
| labor entries | list | 250 / 573 / 728 | 87 / 216 / 278 |
| labor entries operator | list | 114 / 303 / 342 | 43 / 138 / 189 |
| labor summary | dashboard | 225 / 543 / 655 | 92 / 187 / 239 |
| labor efficiency order | detail | 89 / 324 / 509 | 15 / 97 / 148 |
| batches list | list | 120 / 360 / 526 | 37 / 98 / 131 |
| batch detail | detail | 147 / 576 / 750 | 20 / 123 / 192 |
| batch record | detail | 106 / 220 / 297 | 14 / 108 / 195 |
| scheduling status | dashboard | 2036 / 3181 / 4225 | 4 / 25 / 222 |
| scheduling plans | list | 273 / 583 / 641 | 72 / 155 / 216 |
| OEE overview | dashboard | 4431 / 6860 / 7688 | 4 / 36 / 148 |
| ERP connectors | list | 42 / 133 / 150 | 6 / 46 / 78 |
| ERP runs | list | 49 / 242 / 273 | 9 / 54 / 95 |
| CSV orders export (50,000 orders, 2.8 MB) | export | 1476 / 2877 / 3646 | 585 / 1183 / 1286 |
| CSV labor export (7 days) | export | 763 / 1274 / 1566 | 355 / 693 / 795 |
| ERP confirmations export | export | 3106 / 5189 / 6169 ² | 46 / 106 / 149 |
| shift report (PDF: orders, stops, SPC, OEE) | report | 46085 / 52138 / 56609 | 1954 / 3440 / 3904 |
| month report (PDF: orders, stops) | report | 1555 / 2159 / 2360 ³ | 573 / 1054 / 1115 |
| 8D (PDF) | report | 657 / 2154 / 2701 | 142 / 797 / 1184 |
| batch record (PDF) | report | 503 / 1036 / 1269 | 71 / 170 / 220 |

¹ and wrong: the Pareto read the newest 5,000 stops of the period, nine
days of this plant's year. ² and wrong, see below. ³ and wrong: it listed
none of the month's orders (see below).

Throughput: 7,191 requests in three minutes before, 13,302 after — the same
50 users wait less and do more.

| | Before | After |
|---|---|---|
| Scheduler: plan of 13,100 operations on 200 machines | 3.1–3.3 s, read 0.5 s | 3.0–3.2 s, read 0.4 s |
| Plan published (planned times on 2,500 orders and 13,100 operations) | 1.0 s | 1.2 s |
| Pieces published by the counters / counted on the running operations | 64,800 / not all ⁴ | 63,000 / 63,000 (100 %) |

⁴ Before, the runtime applied the readings one at a time on one goroutine
and dropped those that did not fit its queue; at the end of a burst the
last readings were dropped for good: 77 % of the pieces were counted in a
run of the same load with the other fixes in.

Targets: list and detail p95 under 300 ms, dashboards under 800 ms. Every
list and detail is under 300 ms at p95 except the lot traces (388, 404 ms:
a trace reads the process values of up to 50 orders from the history) and
the CSV exports and PDF reports, which are downloads; every dashboard is
under 800 ms.

## What was slow, and what changed

- **Lot trace** read every link of the organization (lots and orders
  joined) into memory at each request, then each lot and order reached one
  query each: with a million links, seconds and hundreds of MB per trace,
  and the server killed under a few at once. It now walks only the links it
  crosses, a level at a time (`lot_links` by `lot_id`/`order_id`), loads the
  lots and orders reached in one query each, stops at 20 links deep and
  2,000 nodes by default (`truncated` says the genealogy goes on), and reads
  process values for the first 50 orders.
- **Orders list**: sorted every order of the organization (status rank,
  planned start) at each request, and had no pagination (the newest 200,
  nothing more reachable but by search). An index in the list's own order
  (`idx_production_orders_list`) answers a page directly; a cursor
  (`X-Next-Cursor`, `?cursor=`) continues it, read from the index however
  deep. Trigram indexes on code, item, description and external reference
  answer the search.
- **Lists of stops, lots, NCs, CAPA, labor entries, batches**: indexes in
  their newest-first order (`(org_id, time DESC, id DESC)`) and a cursor on
  each; trigram indexes for the lots' and NCs' search (the lots' search read
  500,000 rows).
- **Downtime Pareto and MTBF/MTTR** read the period's stops with every join
  and kept the newest 5,000 — a year of a large plant is 200,000: the
  Pareto of a month or a year was wrong. They now sum every stop of the
  period in the database, by machine, reason and shift (clipped to the
  period as before), on an index of the stops by their end.
- **OEE overview** computed every line's OEE from its window of history at
  each request (4–7 s at this load), and every dashboard, kiosk and panel
  polls it. It is now computed once for everybody at most every 10 s, and a
  value up to a minute old is answered while the next one is computed
  (`internal/memo`). The same for the **check of the published plan**
  (`/api/scheduling/status`), which rebuilt the whole scheduling problem
  each time; publishing a plan refreshes it at once. The machines' setup
  state the scheduler reads (what each machine started last) sorted every
  operation ever started; it now looks up each machine's last one by index.
- **Operator panel**: `current` computed the order's whole page (events,
  process values from the history, lots) every three seconds per tablet; it
  now computes the OEE and the stops only.
- **Reports**: the orders section listed the organization's newest 1,000
  orders and kept those of the period — with a backlog planned ahead, a
  month's report showed none — then computed each one's summary (twenty
  queries each, process values included). It now reads the orders that ran
  in the period and computes their OEE together in a fixed number of
  queries (`mes.OrdersOEE`, checked equal to the order's own summary by the
  tests).
- **ERP confirmations**: the pending confirmations were the organization's
  newest 1,000 closed orders filtered by connector in Go, with a query per
  order: a connector's older orders were never confirmed once other orders
  outnumbered them. They are now read by connector, oldest first, in one
  query.
- **Counters** (see ⁴): the readings of counter tags keep only the latest
  per tag (a counter is cumulative: nothing is lost) and four workers apply
  them, one tag at a time each.
- **CSV export** of records with custom fields is streamed to the browser as
  it is read instead of built in memory first.
- **Logging**: core-api logged every message it published on the
  namespace (the machines' orders, states and OEE, several a second each):
  those are no longer logged one by one.

The indexes are created at start (`db.MigrateMESPerformance`, idempotent):
on an existing database the first start builds them, seconds each at this
size.

## Several core-api (high availability)

Every periodic job was checked for running twice when two core-api share
the database (a pair switching over, several behind a balancer):

| Job | How it runs once per item |
|---|---|
| NC due dates, escalations, effectiveness checks | one server a tick (advisory lock, `cluster.Exclusive`); each reminder a conditional update |
| Labor entries stopped at shift end, warnings | one server a tick; each stop and warning conditional on the entry |
| Maintenance plans' work orders | one server a tick — two made a plan's work order twice before |
| Stops written to the OEE loss tree | one server a tick; upserts |
| Automatic NCs (SPC, samples, quarantined lots) | a unique key per cause and open NC |
| Batch engine | each batch under `FOR UPDATE SKIP LOCKED`, each download claimed |
| ERP runs and confirmations | each run and each confirmation claimed in the database |
| Counters, stops, SPC samples | row locks; one open stop per machine (unique index); one sample per slot |
| Check of the published plan | read only |

## Reproduce

```bash
PGUSER=test PGPASSWORD=test test/load/mes.sh                       # full size, 50 users, 3 minutes
SCALE=0.1 USERS=20 DURATION=1m test/load/mes.sh                     # a tenth
```

`mesload -dsn … -api … bench -only "lot trace"` runs part of the endpoints,
`-skip` leaves some out; `mesload -dsn … explain` lists the statements that
took the most time (pg_stat_statements).
