# Calculated tags and rules

A **calculated tag** is a tag whose value is an expression over other tags of
the same organization: the energy of a line from its power, an efficiency, the
pieces made in the last hour from a counter that rolls over. A **rule** is a
condition over tags, held for a while, that does something: raises an alarm,
writes a tag, sends a notification, calls a webhook — and undoes it when it
clears.

Both are part of the core (module `automation` in `internal/modules`): always
on, for every organization. The vertical packs (energy, MES, utilities, HVAC
fault detection) configure them; they do not reimplement them.

- Code: `internal/calc` (language, window functions, dependency graph, rule
  state machine, engine), `services/engine-historian/calc.go` (where it
  runs), `internal/handlers/calculated.go` and `rules.go` (API),
  `services/core-api/rules.go` (the rules' actions).
- UI: **Impianto → Tag calcolati** (`/calculated-tags`) and **Operatività →
  Regole** (`/rules`).
- CLI: `openedge calc …` and `openedge rules …`; MCP tools below.

## How it works

```
driver ──uns/{org}/…/{measure}──▶ engine-historian ──▶ tag_history
                                    │  calc engine (sharded)
                                    │   evaluates what reads the tag,
                                    │   in topological order
                                    ▼
             uns/{org}/{site}/{area}/_unassigned/calculated/{alias}  (retained)
                                    │
                                    └──▶ engine-historian (history), core-api (live
                                         value, screens), forwards, i3X
```

- A calculated tag is an **ordinary row of `tags`**, on the area's gateway of
  driver type `CALCULATED` (made by the API the first time an area gets a
  calculated tag; no driver runs for it). So it has a Unified Namespace topic
  (`…/_unassigned/calculated/{alias}`, or under its machine when it is bound
  to one), `_meta`, history, trend, synoptics, forwards, i3X and **alarm
  rules** like any tag. Its value is in engineering units already (`eu: true`).
- **engine-historian evaluates.** It sees every value of the platform: each
  one is handed to the engine, which answers at once for a tag nothing reads
  (one map lookup). What reads the tag is evaluated — calculated tags in
  topological order, then the rules — and a calculated value is published
  retained on the tag's own topic, QoS 1, as a driver would. It comes back to
  the historian and is stored like any value; core-api stores it as the live
  value and sends it to the screens.
- **Sharded like the historian.** The tags that read each other (a connected
  component of the dependency graph) live on one worker; different
  components run in parallel. A chain settles in one pass, and nothing is
  shared between workers.
- **Definitions** are compiled once. The API asks the engine to reload
  (`sys/command/calc-reload`) after every change, and it reloads every
  minute anyway; what did not change keeps its program and its state.
- **High availability.** Only the active server evaluates
  (`internal/cluster`; a single server is always active). A standby keeps the
  latest values warm and does nothing else; when it becomes active it reads
  where each rule stood from the database.
- **Windows** (`avg(tag, "1h")`…) keep the samples they need in memory, up to
  the longest window over the tag plus the value held when it opens, at most
  20,000 samples per tag. A new window is filled from `tag_history` first, so
  an average over the last hour is one from the start, not from the restart.
- **Status.** The last value, quality, evaluation time and error of each
  calculated tag (`calc_status`) and rule (`rule_state`) are written every
  five seconds, in two statements whatever their number.
- **Sparkplug B** (docs/adr/0002-sparkplug-on-every-driver.md): the area's
  gateway of calculated tags is an edge node like every driver's gateway,
  `spBv1.0/org-{org}/…/calculated_{gateway id}/{machine}`, run by the
  historian on the active server — its own MQTT session with its NDEATH as
  will, births with unit and type, DDATA by exception, re-birth when tags
  are added or changed, NDEATH when the server stops evaluating (standby,
  stop) or `SPARKPLUG_ENABLED=false`. Values go out through the same
  `sparkplug.Publisher` as a driver's, so the platform's publish mode applies
  (`sparkplug_only`: no namespace value, the historian stores the metric). A
  DCMD to a calculated tag is refused like any write to it.
- The gateways of calculated tags say `online` every 30 s while a server
  evaluates them (`sys/health/{org}/{gateway}`), and their tags' alarm rules
  are judged by the historian with `internal/alarms`, as a driver judges its
  own.

## The expression language

A sandboxed expression ([expr](https://github.com/expr-lang/expr), MIT): no
builtins but the ones below, no loops, no access to anything but the tags the
expression names, at most 4,096 characters, 500 nodes, 64 tags, and a memory
budget per evaluation.

### Naming tags

| Form | Meaning |
|---|---|
| `potenza` | the tag of the organization whose alias is `potenza` (exactly, or else ignoring case) |
| `tag("Potenza linea 1")` | an alias that is not an identifier |
| `t42`, `tag(42)` | tag 42 (it must be the organization's) |

Two tags with the same alias (on different gateways) must be named by id.
Names are resolved **once, when the definition is saved**, and kept with it
(`bindings`): renaming a tag later does not break the expression. A tag of
another organization cannot be named, by id or by alias: the definition is
refused (`400`), and the engine refuses one written into the database by hand.

A boolean tag reads as 1 or 0.

### Operators

`+ - * / % **`, `== != < <= > >=`, `&& || !` (also `and or not`),
`a ? b : c`, `let k = potenza / 1000; k * 2`, parentheses.

### Functions

| Function | Result |
|---|---|
| `abs(x)` `ceil(x)` `floor(x)` `sqrt(x)` `exp(x)` `log(x)` `log10(x)` `sign(x)` | |
| `round(x)`, `round(x, 2)` | to the nearest, or to 2 decimals |
| `pow(x, y)` | x to the y |
| `min(a, b, …)` `max(a, b, …)` | of numbers |
| `clamp(x, lo, hi)` | x kept within lo…hi |
| `quality(tag)` | 0 good, 1 uncertain, 2 bad (or no value) |
| `good(tag)` | the tag's quality is good |
| `age(tag)` | seconds since the tag's last value |

### Window functions

The first argument is a tag, the second a window from `"1s"` to `"24h"`
(`"90s"`, `"15m"`, `"1h"`, `"1d"`). A value holds until the next one (sample
and hold — how the historian stores a tag: on change, past a deadband).
Samples of bad quality open a gap: they count in no sum and no average.

| Function | Result |
|---|---|
| `avg(tag, "15m")` | time-weighted average |
| `min(tag, "1h")`, `max(tag, "1h")` | smallest, largest value held in the window |
| `delta(tag, "1h")` | latest value minus the value held when the window opened |
| `integral(tag, "15m")` | integral in **value·hours**: kW → kWh, m³/h → m³ (× 3600 for value·seconds) |
| `counter_delta(tag, "1h")` | how much a counter advanced, across rollovers and resets |
| `counter_delta(tag, "1h", 65535)` | the same, the counter's largest value given |

`counter_delta`: a counter that goes down wrapped around or was reset. With
its largest value given (65535 for a 16-bit register, 999999 for a six-digit
meter) it wrapped: it advanced by `max − previous + 1 + current`. Without, it
wrapped when the previous value was within the last 10 % of a 16- or 32-bit
counter, and was reset to zero otherwise (it advanced by `current`).

### Quality

The result is as good as the worst input it **read**: an input of bad quality
(or with no value yet) makes it bad, an uncertain one uncertain. Inputs the
expression did not read do not count: `good(flow) ? flow : 0` is good while
`flow` is bad. A division by zero or any other non-finite result is bad. A bad
value is published with `q: 2` and stored as a gap in the history, like a
driver's.

### Triggers

- `on_change` (default): evaluated when one of its inputs changes; published
  only when its value or quality changed.
- `periodic` with `period_ms` (500 ms to 24 h): evaluated every period,
  aligned to it (every minute on the minute), whatever its inputs do, and
  published every time — for totals and averages that must appear on a clock.

A calculated tag can read calculated tags (chains); a **cycle is refused**
when saved (`400`, `code: dependency_cycle`, the cycle named:
`dependency cycle: t14 → t16 → t15 → t14`).

## Examples

```text
# Energy of a line over the last 15 minutes, from its power in kW (kWh), every 15 minutes
integral(potenza_linea_1, "15m")                          periodic, 900000 ms

# Energy of the day so far would be a counter: the meter's own register
counter_delta(contatore_energia, "1h", 999999)            periodic, 3600000 ms

# Efficiency of a motor, in %, only while it runs
potenza_in > 0.5 ? clamp(100 * potenza_out / potenza_in, 0, 100) : 0

# Pieces made in the last hour from a 16-bit counter that rolls over
counter_delta(contapezzi, "1h")

# COP of a heat pump (thermal over electrical power)
let pth = portata * 4.186 * (t_mandata - t_ritorno); pth / max(potenza_el, 0.1)

# Average of the last 5 minutes, ignoring a sensor that went bad
good(temperatura) ? avg(temperatura, "5m") : avg(temperatura_backup, "5m")

# A tag whose alias has spaces, and one named by id
tag("Pressione ingresso") - t42
```

## Rules

A rule is a **condition** (the same language, true when non-zero), optional
**`for_ms`** (how long it must hold), an optional **clear condition**
(hysteresis) with **`clear_for_ms`**, a **`throttle_ms`**, a **severity** and
**actions**.

```
inactive ──condition true──▶ pending ──true for `for`──▶ active
    ▲                          │                           │
    └──────condition false─────┘                 clear condition true
                                                 for `clear for`
                                                           ▼
   pending ◀──────────────condition true─────────────── cleared
```

- Without a duration a true condition activates at once.
- Without a clear condition the rule clears when the condition is false.
  `temperatura > 80` cleared by `temperatura < 75` does not chatter at 80.
- An input of bad quality changes nothing: the rule stays where it is until
  the condition can be judged again.
- Throttle: a rule that activates again within `throttle_ms` of the last time
  it fired goes active without running its actions (and its clearing runs
  none either).
- Rules use the server's clock; a rule over a window is re-evaluated every
  second, a pending one when its duration is up.

### Actions

| `type` | Fields | What it does |
|---|---|---|
| `alarm` | `tag_id`, `severity`, `message` | opens an alarm (`alarm_events`, type `rule`) filed under the tag when the rule activates, clears it when the rule clears; it is listed, acknowledged, notified, sent to webhooks and to the namespace (`…/_events/alarm`) like every alarm |
| `write` | `tag_id`, `value`, `when` | writes the value through the platform's write path: the tag's gateway must accept writes, the value is scaled to the device, the write is audited as `rule:org-{id}` and expires like any write |
| `notify` | `severity`, `message`, `channels`, `when` | sends to the notification channels (`email`, `telegram`, `slack`, `teams`, `pagerduty`; none listed: every enabled one) |
| `webhook` | `webhook_id`, `when` | posts `rule.active` / `rule.cleared` to one of the organization's webhooks (signed as every webhook); without `webhook_id` to every webhook subscribed to those events |

`when` is `active` (default), `cleared` or `both`. At most 10 actions.

**Who does what.** engine-historian judges the rules and records every
transition in `rule_events` (with the rule's new state in `rule_state`, one
transaction), then tells core-api on `sys/rules/{org}/event`. core-api claims
the transition once (`handled_at`) — from the message, or from a sweep every
15 s for what a message did not bring — and carries out the actions with what
only it has. A transition not acted on within two minutes is marked expired:
a setpoint written minutes late is worse than one not written. What each
action did is in `rule_events.outcome` (`GET /api/rules/{id}/events`, the
Transitions dialog).

Rules are stored per organization; `template` is reserved for the rule
templates the vertical packs ship. The FDD module (docs/modules/BUILDINGS.md) writes
its rules with `template` `fdd:{unit}:{rule}` and one action of type `fdd`
(the module opens and clears the fault, its alarm and its events): the rules
API refuses to change or delete them (`409`, `code: fdd_rule`) and refuses
an `fdd` action in anyone else's rule.

## API

All under `RequireAuth` and the organization of the request; reads and tests
for every member, changes for administrators. Every query is scoped to the
organization.

| Method | Path | |
|---|---|---|
| GET | `/api/calculated-tags` | list: definition, inputs, last value, quality, evaluation, error |
| GET | `/api/calculated-tags/{tag_id}` | one |
| POST | `/api/calculated-tags` | create: `alias`, `area_id`, `expression`, `unit`, `decimals`, `trigger`, `period_ms`, `asset_id`, `historize`, `deadband`, `enabled`, `description` |
| PUT | `/api/calculated-tags/{tag_id}` | change (only the fields given; not the area) |
| DELETE | `/api/calculated-tags/{tag_id}` | delete the tag and its history; `409 in_use` while something reads it |
| POST | `/api/calculated-tags/test` | `{expression, tag_id?}`: evaluated now on the live values and the history, nothing saved |
| GET | `/api/calculated-tags/dependencies` | nodes, edges and evaluation order; `?tag_id=` keeps what it reads and what reads it |
| GET/POST | `/api/rules` | list / create |
| GET/PUT/DELETE | `/api/rules/{id}` | one / replace / delete (an alarm it holds open is cleared) |
| GET | `/api/rules/{id}/events` | the latest transitions and their outcome |
| POST | `/api/rules/test` | `{condition, clear_condition?}` evaluated now |

Errors are `400` with `code`: `invalid_expression` (with the position),
`dependency_cycle` (with `cycle`), `invalid_definition`. Writing to a
calculated tag is refused (`409`): it is computed, not written.

## CLI and MCP

```bash
openedge calc list
openedge calc test 'integral(potenza, "15m")'
openedge calc create --area 3 --alias energia_linea --unit kWh --expr 'integral(potenza, "15m")' --period 15m
openedge calc update 120 --expr 'integral(potenza, "1h")'
openedge calc deps 120
openedge rules create --name "Temperatura alta" --condition 'temp > 80' --clear 'temp < 75' --for 5m \
  --action '{"type":"alarm","tag_id":12,"severity":"critical"}' --action '{"type":"write","tag_id":40,"value":1}'
openedge rules events 7
```

MCP tools: `list_calculated_tags`, `create_calculated_tag`,
`update_calculated_tag`, `delete_calculated_tag`, `test_expression`,
`get_calculated_dependencies`, `list_rules`, `create_rule`, `update_rule`,
`delete_rule`, `test_rule`, `get_rule_events`.

## Load

`test/load/run.sh` takes a fourth field per scenario, the number of
calculated tags (`100000:4000:60:10000`): loadgen makes them on the load
area, each reading one of the first tags — one in ten
`integral(t, "15m")` every minute, one in four `avg(t, "5m")` and the rest
`t * 2 + 1`, on change — so every value of those tags is evaluated and
published again as a calculated value, the worst case.

The engine itself costs **1.3 µs per value of a tag a calculated tag reads**
(hand-over to the worker and evaluation, the same mix, 4 workers) and **7 ns
per value of any other tag** (`go test -bench Engine ./internal/calc/`): at
4,000 values/s that is well under 1 % of a core.

What the calculated tags do cost is their values: each is published, stored
and shown like a driver's. 100,000 tags at 4,000 values/s for 60 s, on the
4-vCPU machine running the whole stack and the load generator, shared with other workloads
during these runs (two runs, in the order shown):

| Run | Calculated tags | Stored | Backlog peak | Caught up after | Latency p50 / p95 | Calculated values |
|---|---:|---:|---:|---:|---:|---:|
| 1 (load average 11–14) | 0 | 240,000 / 240,000 | 57,821 | 15.5 s | 2,897 / 16,795 ms | |
| 1 | 10,000 | 239,992 / 239,992 | 73,288 | 8.4 s | 7,742 / 15,931 ms | 29,000 evaluated and stored |
| 1 | 0 (removed) | 239,920 / 239,920 | 44,261 | 14.4 s | 1,590 / 9,876 ms | |
| 2 (load average 4–7) | 10,000 | 240,000 / 240,000 | 35,707 | 5.4 s | 5,152 / 8,607 ms | 28,000 evaluated, 26,000 stored |
| 2 | 0 (removed) | 239,999 / 239,999 | 5,483 | 0.8 s | 716 / 1,274 ms | |

- **Nothing is lost** and the 4,000 values/s are taken in every run; the
  history catches up within seconds of the end.
- With 10,000 calculated tags changing with their inputs, about 300
  calculated values a second (7 % more) are ingested on top of the 4,000.
  At 4,000/s this machine is at the edge of its capacity
  (docs/deploy/HIGH_AVAILABILITY.md: "a little over 4,000 values a second"), so the
  backlog during the run and the publish-to-history latency go up (run 2:
  backlog 5,483 → 35,707, p50 0.7 → 5.2 s). The capacity left for driver
  values shrinks by what the calculated tags produce.
- To keep that small: a periodic trigger for a total or an average (one
  value a minute instead of one per input change), a deadband on the
  calculated tag, or no history for an intermediate result of a chain.

## Limits and what is not there yet

- Calculated tags are evaluated on the server, not on an edge box: a box
  does not receive them.
- A window covers at most 24 h and 20,000 samples per tag.
- A connected component of the graph is one worker: ten thousand calculated
  tags all reading one common tag are evaluated on one goroutine.
- A rule's write value is a constant.
