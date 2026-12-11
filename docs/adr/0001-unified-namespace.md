# ADR 0001 — The Unified Namespace

- Status: accepted (part 1; part 2 below and in [0002](0002-sparkplug-on-every-driver.md))
- Date: 2026-12
- Replaces: the `data/{org}/{site}/{area}/{gateway}/{alias}` topics

## Context

Every driver published its values on `data/{orgName}/{site}/{area}/{gateway}/{alias}`,
QoS 1, not retained, with the topic spelled out by `fmt.Sprintf` in a dozen
places. The tree described where a value was *read* (which gateway), not what
it *is* (which machine), so moving a PLC to another gateway changed every
topic of its machine. A client that connected later saw nothing until each
value changed. Nothing said what a value meant (unit, limits, type) without
asking the REST API, and there was no way to write through MQTT that a broker
grant could scope per login.

No external system was connected to `data/…` yet, so the tree is replaced,
not doubled: nothing publishes or subscribes `data/` any more.

## Decision

### One tree, built and read in one place

```
uns/{org}/{site}/{area}/{line}/{machine}/{measure}            value (retained)
uns/{org}/{site}/{area}/{line}/{machine}/{measure}/_meta      measure metadata (retained)
uns/{org}/{site}/{area}/{line}/{machine}/{measure}/_set       write request
uns/{org}/{site}/{area}/{line}/{machine}/_meta                machine metadata (retained)
uns/{org}/{site}/{area}/{line}/{machine}/_events/{kind}       machine events (alarm, …)
uns/{org}/{site}/{area}/{line}/{machine}/_state               machine state (retained)
uns/{org}/{site}/{area}/{line}/{machine}/_oee                 machine OEE (retained, module oee)
uns/{org}/{site}/{area}/{line}/{machine}/_order               current production order (retained, module production_orders, docs/modules/MES.md)
uns/{org}/{site}/{area}/{line}/{machine}/_faults              active HVAC faults and their hourly cost (retained, module fdd, docs/modules/BUILDINGS.md)
uns/{org}/{site}/{area}/_events/{kind}                        area events (shift, …)
uns/{org}/{site}/{area}/_state                                area state: the shift (retained)
```

`internal/topics` (`uns.go`) is the only code that builds or parses these
topics (`Node.Measure`, `Node.Meta`, `Node.Event`, `ParseUNS`, …).
`internal/uns` decides which topic each tag gets, from the database. Every
service uses them: the drivers, core-api, engine-historian, the forwards, the
edge sync, the load generator.

### `{org}` is the organization's numeric id

Not its name or slug:

- **Renaming an organization moves nothing and breaks nothing.** The broker
  grants (`uns/{id}/#`) and every topic stay as they are.
- **Nothing leaks to a successor.** Ids are never reused (`SERIAL`), so a new
  organization that takes a deleted one's name cannot inherit its retained
  messages or its grants. With a slug it would have: the broker keeps a
  retained message until someone clears it.
- **The grant is exact and cheap.** `uns/{id}/#` covers exactly one tenant; no
  name variant, no uniqueness check between slugs.

The same choice `sys/health/{org_id}/…` and `sys/alarms/{org_id}/…` already made.
Every other level is a name: the tree is meant to be read by people and by
the systems they connect.

### Names become levels with `topics.Segment`

`naming.Slug` (trimmed, lower case, spaces, `_` and `/` turned into `-`), then
made MQTT-safe: `+` and `#` become `-`, control characters (NUL included) are
dropped, a leading `$` becomes `-`, an empty name becomes `unnamed`.

**A level starting with `_` is the platform's.** `Segment` never produces a
`_` anywhere (the slug turns it into `-`), so the reserved levels
(`_meta`, `_set`, `_events`, `_state`, `_oee`, `_energy`, `_order`, `_faults`, `_unassigned`, `_default`) can
never collide with a site, an area, a line, a machine or a measure, whatever
people name them, and `ParseUNS` tells them apart by that alone.

### `{line}` and `{machine}`

- **A tag bound to a machine** (an asset, `assets`/`asset_tags`, the
  "Machines" page) lives under the machine:
  `{machine's site}/{machine's area}/{machine's line}/{machine}/{measure}`.
  The gateway plays no part, so **moving a PLC or a tag to another gateway does
  not change the topic of a machine's tags** (proved by the acceptance run).
  - `assets` gets three optional columns: `area_id`, `line`, `equipment_type`.
    The line is a property of the machine (not of the area): minimal, and a
    line is in practice the machines on it.
  - A machine with no line goes under `_default`.
  - A machine with no area yet is **placed once**: the namespace sync pins
    `assets.area_id` to its first tag's area the first time it sees it. From
    then on it stays there whatever happens to the gateways.
  - A tag in several machines belongs, for the namespace, to the one with the
    lowest id (one has to win, and always the same).
- **A tag of no machine** lives under its gateway, as a placeholder machine on
  a placeholder line: `{site}/{area}/_unassigned/{gateway}/{measure}`. Its
  topic follows the gateway; binding it to a machine moves it (old topics are
  cleared, see below).
- **Two tags of one machine whose names reduce to the same level** would share
  a topic and overwrite each other's retained value. The first by id keeps the
  name, the others get `_{tag id}` after it (`pressure_42`): `_` cannot occur
  in a name, so this cannot collide either.

Renaming a site, an area, a line, a machine or a tag does change topics — they
are names, by design. The sync clears the old ones.

### Retained state

Every value is published **retained**, QoS 1 (`uns.PublishValue`): a client
that connects reads the current value of every measure at once. The payload is
the platform's `models.TagPayload` as before (`tag_id`, `org_id`, `v`, `ts`,
`q`, `eu`), so the historian's and core-api's logic is unchanged; the unit and
the rest are in `_meta`.

A retained message stays on the broker until it is cleared, so the topics
that no longer name anything must be cleared (an empty retained payload):

- core-api's **namespace sync** (`uns.Syncer`) records every retained topic it
  knows in `uns_retained` (no foreign key: the row must outlive its tag);
- a pass computes what the configuration calls for, clears what is recorded
  but no longer called for, and publishes the metadata that changed (digests,
  so a pass that changes nothing publishes nothing);
- a tag that moved gets its last value (from Redis) republished on the new
  topic at once, its gateway is asked to reload, and the old topic is cleared
  **twice** (again 10 s later, in case the driver published once more before
  reloading);
- a pass runs at start-up, every 5 minutes, and half a second after any
  successful change through the API to tags, gateways, machines, sites, areas,
  organizations or alarm rules (a gin middleware; writes to machines are left
  out). The organizations that no longer exist are cleared entirely;
- passes over one organization are serialized across servers by a Postgres
  advisory lock, and skipped on a standby (read-only database) or without a
  broker.

### Metadata

Published retained by core-api (the sync), never by an edge:

- `…/{measure}/_meta`: `tag_id`, name, unit, data type, decimals, `min`/`max`
  (the engineering range when the tag is scaled), `limits` (its alarm rules),
  `protocol` (the gateway's driver type), `address`, `historized`, `machine`,
  `topic`;
- `…/{machine}/_meta`: name, description, `type` (the equipment type, or
  `gateway` for the placeholder machine), asset or gateway id, and its
  `points` (measure, tag id, name, unit, data type).

### Events

`uns.PublishEvent` publishes events **not retained** (an event is news; the
state is in the values, the history in the platform). Alarm transitions are
published now under the alarm's machine, `…/{machine}/_events/alarm`:
`{event_id, tag_id, measure, status, previous, alarm_type, severity, message,
value, threshold, by, ts}` — `ACTIVE` (from `NORMAL`), `CLEARED`,
`ACKNOWLEDGED` (by whom). Part 2 adds the machine's state, its OEE, the
shift and the recipes (below). The alarm workflow (docs/modules/ALARMS.md) adds,
keeping every field above, the ISA-18.2 `state` and `previous_state`, the
`transition` (raise, clear, ack, close, shelve, unshelve, suppress,
unsuppress, out_of_service, return_to_service, escalate), `priority`,
`comment`, `until` and `escalation_level`.

### Writes: `…/{measure}/_set`

core-api subscribes to the tree and carries out a write request after the
same checks as every other write path (the tag on that topic, its gateway
accepts writes, the value fits the tag and its engineering range), audits it
as `uns:org-{id}` and hands it to the driver on `cmd/write/{gateway}`. The
payload is `{"value": x, "ts": ms}` (also `v`, `timestamp`) or the bare value.

Who may publish one is **the broker's** decision:

- an external login gets the write grant only when an administrator says so
  (`can_write` on `mqtt_external_clients`, `POST
  /api/organizations/{id}/mqtt-clients/{clientId}/write`, the pen button in
  Organizations → Infrastructure → MQTT): a separate dynsec role,
  `org-{id}-writer-role`, that sends only `uns/{id}/+/+/+/+/+/_set`;
- a write request is **never left retained**: core-api clears the `_set`
  topic as soon as it receives a request. One published with the retained
  flag arrives as a live message (MQTT clears the flag on delivery to an
  existing subscriber), is carried out once and removed; one replayed by the
  broker on (re)subscription (retained flag set) is refused, audited, and
  removed. A setpoint is never re-sent at a restart.

### Broker grants

- **Read-only logins** (the web UI, external systems): subscribe and receive
  `uns/{org}/#` only — subscribing to another organization's tree, or to
  `uns/#`, is refused outright — except the write requests, which a reader has
  no business seeing.
- **Write grant**: as above.
- **The edge/driver login** of an organization: publishes values only, i.e.
  topics at the depth of a value (`uns/{org}/+/+/+/+/+`), minus what a
  machine says about itself (`_meta`, `_state`, `_oee`, `_order`, `_faults`); never metadata, events
  or write requests.
- **The platform's services** keep their own account (unchanged).
- core-api and the historian accept a value only on **its tag's own topic**
  (`uns.Directory.Check`): an organization's login publishing another
  organization's tag id under its own tree reaches nothing.

### Boxes (edge sync)

A box does not mirror the machines, so it cannot compute the topics. The
configuration it downloads carries each tag's topic (`uns_topics`), stored in
`uns_topic_pins` and used by the box's drivers as is. When a pin changes the
box clears the old topic on its own broker (or the bridge would hand the stale
retained value back to the platform on every reconnection) and asks the
gateway's driver to reload. The bridge carries `uns/# out`.

### Forwards

A forward to an external broker carries the namespace tree under its own
prefix: `{prefix}{site}/{area}/{line}/{machine}/{measure}`
(`topics.Relative`), with the site/area/gateway filter as before.

### Unchanged

`sys/…` topics and `cmd/…` write commands are as they were. Sparkplug B
follows the namespace since part 2: [0002](0002-sparkplug-on-every-driver.md).

## Consequences

- One function per shape; a topic cannot drift between a publisher and a
  consumer.
- A cold client gets the plant's state at once; a SCADA can be configured from
  `_meta` alone.
- The broker holds one retained message per measure and two per tag with
  metadata: about 200 bytes each, 40 MB for 100,000 tags. The load test was
  run with retained values on (docs/deploy/HIGH_AVAILABILITY.md).
- Retained clearing depends on core-api's sync; a topic published by
  something the sync never recorded is not cleared.
- Renaming a site, an area or a machine changes topics; consumers that
  subscribe by name see the new tree, those that subscribe `uns/{org}/#` see
  everything regardless.

## Part 2

### Sparkplug B on every driver

[ADR 0002](0002-sparkplug-on-every-driver.md): group `org-{org}`, edge node
`{gateway}_{id}`, device = the machine level, metric = the measure level with
the tag id as alias.

### Machines and areas

Published by core-api (`services/core-api/uns_events.go`), recorded by the
sync like the metadata so that a machine or an area renamed or gone has them
cleared:

- `…/{machine}/_state`, retained: `{asset_id, machine, state, since, source,
  tag_id, value, reason, by, shift, ts}`. From the machine's **state tag**
  (`assets.state_tag_id`: `running` when true, `stopped` when false,
  `unknown` with a bad quality), or, for a machine without one, from the
  **API**: `PUT /api/uns/machines/{id}/state {"state": "setup", "reason":
  "…"}` (administrators; a word of 2–32 letters, kept in
  `uns_machine_states`, audited as `machine.state`). A machine with a state
  tag answers 409: its tag decides. Each change is also an event,
  `…/{machine}/_events/state`.
- `…/{machine}/_oee`, retained, every minute: the OEE of each enabled
  profile, under the machine of its first tag (produced, run time, good),
  over the profile's window: `oee`, `availability`, `performance`,
  `quality`, the planned minutes, the pieces, the target; a machine with
  several profiles carries the others in `others`. **Only for organizations
  with the `oee` module on** — it is a vertical module.
- `…/{site}/{area}/_state`, retained: the shift the area is in (`{shift:
  {id, name, start, end} | null, ts}`, from the organization's shifts), and
  `…/{site}/{area}/_events/shift` when it changes. The machines' `_state`
  carries the shift too.
- `…/{site}/_energy` and `…/{site}/{area}/_energy`, retained: the energy
  summary of a site and of an area (today's energy by carrier with its cost
  and CO₂, the power and quarter-hour forecast of the watched meters),
  published by core-api's energy jobs. **Only for organizations with the
  `energy` module on** ([ENERGY.md](../modules/ENERGY.md)).
- `…/{machine}/_events/recipe`: a recipe loaded on the machine's tags
  (`recipe_id`, `recipe`, `run_id`, `status`, `by`, `tag_ids`) — the
  production context the platform has. There is no work-order table to
  publish from.

### The explorer

`GET /api/uns/tree?path=site/area/line/machine` lists one level of the tree
(measures with their current value from Redis), `?q=` searches the measures,
`GET /api/uns/node?path=…` gives a machine's or a measure's details
(metadata, state, topics, alarms). The web UI's page *Unified Namespace*
(core, menu Impianto/Plant) browses it lazily with live values from the
realtime WebSocket; `openedge uns tree|node` and the MCP tool `browse_uns`
read the same API. The machines' area, line and equipment type are chosen in
the machine form (Previsioni → Macchine).

### A faster first sync

The first pass publishes every measure's `_meta` and every machine's: 100,000
documents for 100,000 tags. They went out one at a time, each waiting for its
PUBACK. They now go out in batches (`mqtt.Client.PublishBatch`, up to 1,000 in
flight); clears too. Measured with `test/load/loadgen -tags 100000 -sync`
(local Postgres and Mosquitto, one core-api pass, `uns_retained` empty), two
runs each:

| | whole pass | publishing | per second |
|-|-----------:|-----------:|-----------:|
| one at a time | 18.7 s, 18.8 s | 15.8 s, 10.5 s | 5,300 |
| batched       |  9.7 s,  9.8 s |  5.9 s,  5.8 s | 10,200 |

The rest of the pass is the database: reading and placing the tags (1.7 s)
and recording the 200,000 topics it knows of (1.8 s). A second pass with nothing to do
takes 1.9 s.

### Faults and work orders

Advanced buildings (docs/modules/BUILDINGS.md, docs/modules/CMMS.md) publish under the
machine an HVAC unit or a maintained asset is linked to:

- `…/{machine}/_faults`, retained: the machine's active faults with their
  total hourly cost (`count`, `cost_per_hour`, `currency`, `faults[]`: id,
  unit, rule, name, severity, since, cost), from the FDD module; recorded by
  the namespace sync with the other machine leaves, so a machine renamed or
  gone has it cleared; the edge login may not publish it.
- `…/{machine}/_events/fault`: a fault opened or cleared (`fault_id`,
  `equipment`, `rule`, `name`, `source` rule or learned, `event`, `status`,
  `severity`, `cost_per_hour`, `confidence`, `since`, `ts`).
- `…/{machine}/_events/workorder`: a work order created or moved
  (`work_order_id`, `number`, `title`, `event`, `status`, `previous`,
  `priority`, `source`, `source_ref`, `assignee`, `asset`, `ts`), from the
  CMMS.

`_faults` is a reserved level like the others: `Segment` never produces it,
`ParseUNS` reads it as `KindFaults`.
