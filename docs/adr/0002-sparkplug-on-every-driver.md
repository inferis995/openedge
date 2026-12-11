# ADR 0002 — Sparkplug B on every driver

- Status: accepted (Unified Namespace part 2)
- Date: 2026-12
- Builds on: [0001 — the Unified Namespace](0001-unified-namespace.md)

## Context

Sparkplug B is what SCADA and MES hosts (Ignition, the Eclipse Tahu hosts,
HiveMQ's and Cirrus Link's tools) expect from an edge: births that declare
every metric, data by exception, deaths a host can trust, and commands. Before
this change only some drivers spoke it, each with its own copy of the client
(S7's `DualPublisher`, five `initSparkplugClient`s), it was off by default for
the industrial drivers, and what they published was not what a host accepts:

- the group was `{org slug}-{site slug}`, granted site by site, and two
  organizations could produce the same one (`acme` + site `a-b`, `acme-a` +
  site `b`);
- births were retained, NBIRTH was never paired with a will (the driver's
  single MQTT connection carries its `sys/health` will), and a killed driver
  died silently for every host;
- metrics had no alias, no unit, no range; INT and DINT were declared with
  types their values did not always fit;
- DCMD was taken by the drivers themselves, parsed as JSON, matched by alias
  across the gateway, with no check of the gateway's write setting, the
  value's range, the engineering-unit conversion or the audit that every other
  write path has.

## Decision

### One edge node, in `internal/sparkplug`, for every driver

`sparkplug.Publisher` is what every driver publishes a value with (Modbus, S7,
OPC UA, MQTT, Redis, BACnet, KNX, M-Bus, LoRaWAN): the namespace topic of the
tag (retained, as in 0001) and the tag's metric on the gateway's
`sparkplug.EdgeNode`. The drivers read; the publisher and the edge node hold
all of the protocol. The driver-specific clients and the drivers' DCMD
handlers are gone.

On by default; `SPARKPLUG_ENABLED=false` turns it off for a driver (and
driver-manager passes the variable on). The platform's **publish mode**
(System → MQTT, `publish_mode`) still decides value by value:

| mode             | namespace (`uns/…`) | Sparkplug (`spBv1.0/…`) |
|------------------|---------------------|-------------------------|
| `dual` (default) | yes                 | yes                     |
| `legacy_only`    | yes                 | births and deaths only  |
| `sparkplug_only` | no                  | yes                     |

### The mapping from the namespace

```
uns/{org}/{site}/{area}/{line}/{machine}/{measure}
spBv1.0/org-{org}/DDATA/{gateway}_{gateway id}/{machine}     metric {measure}, alias {tag id}
```

| Sparkplug  | is                                   | why |
|------------|--------------------------------------|-----|
| group      | `org-{org id}`                       | the organization, by id as `uns/{org}`: one exact grant per tenant, survives a rename, never reused |
| edge node  | `{gateway}_{gateway id}`             | the driver of one gateway, i.e. one MQTT session with its own will. The id after `_` (a level of the namespace never contains one) keeps two gateways of one name apart and lets the platform read the gateway off the topic |
| device     | `{machine}`                          | the UNS machine level: a machine the gateway reads (an asset), or the gateway's own placeholder machine for the tags of no machine. Two machines of the same level on one gateway: the second gets `_{asset id}` |
| metric     | `{measure}`, alias = tag id          | the UNS measure level; DDATA carries the alias alone |

The births carry what `_meta` says, in the conventional keys: `engUnit`,
`engLow`/`engHigh` (a scaled tag's range), plus `tagId`, `description` (the
tag's name) and `unsTopic`. A device's DBIRTH also has `Device Info/Name`,
`/Type`, `/Description` and `/Namespace` (its UNS topic); the NBIRTH has
`bdSeq`, `Node Control/Rebirth` and `Node Info/Gateway`, `/Gateway Id`,
`/Protocol`, `/Namespace`. Their aliases are above 2^40, out of the range of
tag ids.

Types: BOOL → Boolean, INT and DINT → Int32, REAL → Double (the same number
the namespace carries: a Float would round a meter's reading), STRING →
String; a scaled tag is a Double whatever its raw type.

### The session

- The edge node has **its own MQTT connection**, with the driver's login and
  client id `+"-spb"`. MQTT gives a connection one will; the driver's is its
  `sys/health` "offline", which the platform's gateway state rests on, and
  the edge node's must be its NDEATH.
- The will is the NDEATH of the session's `bdSeq`, QoS 1, not retained. Every
  connection is a new session: the edge node does not let paho reconnect with
  the old will (`mqtt.Config.Manual`), it dials again with the next `bdSeq`
  and is born again. A graceful stop publishes the NDEATH itself before
  disconnecting.
- NBIRTH is `seq` 0, every message after it counts up mod 256 on the node's
  single stream (DBIRTH, DDATA, DDEATH). Births are **not retained**
  (Sparkplug 3.0); a host that connects later asks with
  `NCMD Node Control/Rebirth`, which the edge node answers with NBIRTH and
  every DBIRTH.
- **Report by exception**: a DDATA only when a measure's value or quality
  changed since the last one sent. What changes while the node is
  disconnected or its devices dead goes out with the next birth.
- **DDEATH / DBIRTH follow the gateway**: the edge node listens to its own
  gateway's `sys/health/{org}/{gateway}` (non-retained messages: a retained
  one is a previous run's). `online` brings the devices back with their
  values, `offline` or `error` kills them. Drivers that know sooner tell the
  publisher directly (`Publisher.SetOnline`).
- A configuration that changed (tags added, moved, renamed, a unit changed)
  re-births the node: a host learns the new set and aliases. A renamed
  gateway is a new edge node, the old one dies.

### Writes: DCMD on the path of `_set`

core-api subscribes to `spBv1.0/+/DCMD/+/+` and carries out a DCMD as it
carries out a namespace `_set`: the metric must be a measure of that device of
that edge node of that organization (by alias = tag id, or by name), the
gateway must accept writes, the value must fit the tag and its engineering
range; it is audited as `sparkplug:org-{id}` and handed to the driver on
`cmd/write/{gateway}`. A DCMD with the retained flag is refused, audited, and
removed. The drivers never take a DCMD themselves.

### Broker grants

Every Sparkplug grant names the organization's group, `org-{id}`:

- the **edge login** of an organization (its drivers on a box): send
  NBIRTH/NDEATH/NDATA/DBIRTH/DDEATH/DDATA on `spBv1.0/org-{id}/…` (the
  historian's cloud forwarder's swapped form too), receive NCMD/DCMD there,
  never send one;
- **read-only logins** (the web UI, external systems): receive the
  edge-originated types of `spBv1.0/org-{id}/…` only;
- the **write grant** of an external login (the same switch as `_set`): send
  DCMD and NCMD on `spBv1.0/org-{id}/…` only.

The acceptance run proves it: another organization's host with the write
grant receives none of this organization's births and its DCMD reaches
nothing; neither does a read-only login's nor the edge's.

### The historian

The historian stores a value once. In `dual` mode the drivers' metrics are the
same values the namespace carries, so it reads them only in `sparkplug_only`,
by alias = tag id, scoped to the gateway of the edge node and the organization
of the group. Edge nodes that are not OpenEdge's (another group shape) are
read by metric name as before.

### Calculated tags

A gateway of calculated tags (driver type `CALCULATED`, docs/modules/CALCULATED_TAGS.md)
has no driver: engine-historian, which computes its values, runs its edge node
with the same `sparkplug.Publisher`, on the active server only.

## Consequences

- A Sparkplug host sees every plant of an organization with no configuration:
  its machines as devices, its measures with units and ranges, live by
  exception, and a death it can trust within the broker's keepalive.
- One MQTT connection more per driver.
- A host that wants the births of a node already up asks for them (NCMD); the
  births are no longer replayed by the broker.
- The `bdSeq` restarts at 0 when a driver restarts: the NDEATH that ended its
  previous run already closed that session.
- Sparkplug's `STATE` (the primary host) is not used by the edge nodes and not
  granted to external logins.
- Interoperability is tested against an implementation that is not ours:
  `test/acceptance/sparkplug_host.py` decodes with Eclipse Tahu's schema and
  encodes with pysparkplug (births, data, deaths, will, rebirth and DCMD for
  Modbus and BACnet).
