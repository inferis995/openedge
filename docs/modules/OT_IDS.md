# Passive OT monitoring (IDS) — Sicurezza OT pack

The module `ot_ids` (requires `ot_assets`) of the **Sicurezza OT e NIS2** pack
([MODULES.md](../reference/MODULES.md)), next to the assessments ([ASSESSMENT.md](ASSESSMENT.md)),
the inventory, zones and conduits ([OT_ASSETS.md](OT_ASSETS.md)) and the risk
assessment ([OT_RISK.md](OT_RISK.md)).

An optional **sensor** listens on a SPAN/mirror port, summarizes what it sees
each minute and sends it to core-api; core-api learns the plant's **expected
behavior** and raises **detections** of what departs from it, as alarms of
the ISA-18.2 path and, when a NIS2 incident module is present, as incidents.

> **What this is not.** Not a certified IDS, not an IPS: it never blocks,
> never answers, never sends a packet on the plant network. It reads seven
> industrial protocols to the depth needed to name a function and its
> category, not to validate them; it does not reassemble TCP streams, does
> not decrypt anything, has no signatures of known attacks and no threat
> intelligence. It is an aid to seeing what talks to what, with what
> commands, compared with what was normal — worth what the learning period
> was worth.

Code: the sensor [`services/ot-sensor`](../../services/ot-sensor) with
[`internal/otsensor`](../../internal/otsensor) (capture, aggregation, queue,
shipping, a frame builder for tests) and
[`internal/otwire`](../../internal/otwire) (the batch format and the protocol
decoders, standard library only); core-api's side in
[`internal/otids`](../../internal/otids) (sensors, ingestion, baseline,
detections, alarms, coverage), tables in
[`internal/db/ot_ids_risk.go`](../../internal/db/ot_ids_risk.go), handlers in
[`internal/handlers/ot_ids.go`](../../internal/handlers/ot_ids.go), routes in
[`services/core-api/ot_ids_risk.go`](../../services/core-api/ot_ids_risk.go),
CLI and MCP in [`services/cli/cmd/ot_ids_risk.go`](../../services/cli/cmd/ot_ids_risk.go),
UI under **Sicurezza OT › Rilevamenti di rete** and **Impostazioni › Moduli ›
Sensori IDS**.

## The sensor

A small Go service, pure Go (gopacket's `layers` and `pcapgo`, BSD-3; no
libpcap, no cgo), with its own image and the compose profile `ot-sensor`,
**off by default**:

```bash
OT_SENSOR_URL=https://openedge.example.com OT_SENSOR_TOKEN=oes_… OT_SENSOR_INTERFACE=eth1 \
  docker compose --profile ot-sensor up -d ot-sensor
# or, on a box of its own:  ot-sensor -i eth1      ot-sensor --pcap-dir /var/captures
# a capture file, once:     ot-sensor --pcap plant.pcap --once
```

| Source | How |
|---|---|
| a mirror port (`OT_SENSOR_INTERFACE`) | an `AF_PACKET` socket that only receives, in promiscuous mode (`CAP_NET_RAW`, `CAP_NET_ADMIN`; the compose service drops every other capability and runs read-only with the host's network). Linux only. The kernel's dropped frames are reported |
| rotating captures (`OT_SENSOR_PCAP_DIR`) | the files a `tcpdump -G/-C` or a dumpcap ring buffer writes (pcap or pcapng, Ethernet), each read once it has not changed for 30 s, in name order; what was read is remembered |
| files (`--pcap a.pcap,b.pcapng`) | read once; with `--once` the sensor ships everything and exits |

It decodes Ethernet (with VLAN tags), IPv4/IPv6, TCP, UDP, ICMP echo, ARP,
DHCP and LLDP, and the industrial protocols by port or, on an unusual port,
by their first bytes:

| Protocol | What is named |
|---|---|
| Modbus/TCP | function code and unit id (several ADUs per segment); Diagnostics sub-functions that restart or silence a device; Read Device Identification; Schneider UMAS (function 90) start/stop and program download/upload; exceptions from the server |
| S7comm (ISO-on-TCP) | ROSCTR job functions (read/write var, request download, download block, upload, PI service — insert/delete block vs start —, PLC stop, setup communication), user data groups (programmer commands, force, read SZL, security/password, set clock); COTP connect; S7comm-plus recognized, not decoded |
| EtherNet/IP and CIP | encapsulation commands (List Identity, Register Session…), the CIP service of SendRRData/SendUnitData, inside Unconnected Send and Multiple Service Packet: read/write tag, set attribute, reset/start/stop, forward open/close; writes to the non-volatile storage object as firmware |
| BACnet/IP | BVLC, NPDU (routed or not), the confirmed and unconfirmed services: writeProperty, reinitializeDevice, deviceCommunicationControl, atomicWriteFile, who-Is/i-Am, time synchronization… |
| DNP3 (TCP/UDP) | the application function of each first fragment of a primary frame and the outstation address: read, write, select/operate, direct operate, cold/warm restart, stop/start application, file transfer, activate configuration… |
| IEC 60870-5-104 | U-frames (STARTDT, STOPDT, TESTFR) and the type id of I-frames with the common address: commands (single, double, regulating step, set points) on activation, interrogation, clock sync, reset process, file transfer |
| OPC UA (binary) | message types; with the security policy None the service of each request (Read, Write, Call, Browse, AddNodes, CreateSession…). Signed or encrypted channels show their message types only |

Each function has a **category**: read, write, program, control, firmware,
diagnostic, discovery, session, monitor, other. Write, program, control and
firmware **change a device**: the IDS watches who sends them.

Every window (`OT_SENSOR_WINDOW`, 60 s) the sensor makes a **batch**:

- **flows**: client, server, port, transport, protocol, packets and bytes
  each way, connection attempts, resets from the server, first and last
  time, the functions asked with their counts (at most 64 per flow); the
  client is the side that sent the SYN, or the one remembered for the
  conversation, or the one not on a well-known port;
- **devices**: MAC and address from ARP, traffic, DHCP (host name, vendor
  class, the address acknowledged or requested), LLDP (system name and
  description, capabilities, management address, port). A MAC seen with
  more than four addresses is a router's: those addresses keep no MAC;
- **events**: an address claimed by two MACs in the window;
- **stats**: packets, bytes, frames dropped by the kernel, malformed ones,
  frames decoded per protocol, the queue's size and the batches lost.

A quiet minute still sends a batch: it is the sensor's heartbeat.

### Shipping

Batches go to `POST /api/ot-ids/ingest` over **HTTPS** (plain HTTP is
refused unless `OT_SENSOR_ALLOW_HTTP=1` on a test bench), gzip, with the
sensor's token (`Authorization: Bearer oes_…`, `OT_SENSOR_TOKEN` or
`OT_SENSOR_TOKEN_FILE`). A private CA: `OT_SENSOR_CA_FILE`. **Mutual TLS**:
`OT_SENSOR_CERT_FILE` and `OT_SENSOR_KEY_FILE`; pin the certificate's SHA-256
on the sensor in OpenEdge and a request without it is refused. When core-api
sits behind a proxy that checks client certificates, the proxy forwards the
certificate in a header named by `OT_IDS_CLIENT_CERT_HEADER` on core-api
(Traefik: `X-Forwarded-Tls-Client-Cert`; PEM or base64 DER, URL-escaped or
not); without it only a certificate core-api sees itself counts.

The **queue** is a directory (`OT_SENSOR_QUEUE_DIR`, a volume in compose):
one file per batch, sent oldest first, removed once core-api has it. While
core-api cannot be reached the sensor retries from 2 s to 5 minutes; beyond
`OT_SENSOR_QUEUE_MAX_MB` (512) the oldest batches are dropped and counted.
A batch core-api refuses for good (malformed, too large) is set aside in
`rejected/` (the last 20). A batch sent twice is applied once.

## Sensors in OpenEdge

Impostazioni › Moduli › Sensori IDS (an administrator or an assessor
assigned to the organization; the others read): name, the **area** its
alarms are filed under (the organization's first by default), the zone it
watches, the token — **shown once**, kept as a hash, rotated in one click —,
the pinned certificate, on/off. Per sensor: health (online, late, silent,
never connected, off), last report, address and version, batches, frames
dropped, batches waiting in its queue.

A sensor silent longer than `offline_minutes` (10) is a detection
(`sensor_offline`, with its alarm), closed by itself when the sensor
reports again.

## The expected behavior

The first sensor of an organization starts a **learning period**
(`learning_days`, 7): what is seen is learned, nothing is detected (except
flows between zones that the conduits do not allow, which are a policy and
not an anomaly). A person ends it, starts another for the organization or
for one **zone** (a new cell, a change of the line), optionally forgetting
what was learned before (what a person accepted stays).

The baseline (`ot_ids_baseline`) holds, per organization with the zone of
the assets involved:

| Kind | Key |
|---|---|
| `pair` | source → destination (a broadcast or multicast destination is `*`), with the local hours it talked in |
| `protocol` | the pair's protocol on a port and transport |
| `op` | the pair's function that changes a device (write, program, control, firmware), with its name and category |
| `device` | a MAC and an address |
| `scanner`, `ip_conflict`, `cross_zone` | only when a person accepts a detection of that kind |

Each entry is `learned` or `accepted` (by whom, with a note); seen again it
counts and its last seen moves. Deleting an entry makes it a detection the
next time (outside a learning period).

## Detections

| Kind | When | Severity |
|---|---|---|
| `new_device` | a MAC or address never seen (plant addresses only) | warning |
| `new_pair` | a source talks to a destination for the first time (a flow nobody answered is not a conversation) | warning; high when one end is outside the plant's addresses |
| `new_protocol` | a known pair uses a protocol or port never seen between them | warning; high for an industrial protocol |
| `dangerous_op` | a write, program, control or firmware function never seen from this source to this destination | high for a write, critical otherwise |
| `off_hours` | (when switched on) a pair talks at a local hour it never did, after at least 10 observations | warning |
| `cross_zone` | a flow between assets of two zones that no conduit allows (no conduit, against its direction, a service/port its rules do not allow), the conformance check of [OT_ASSETS.md](OT_ASSETS.md) on each flow | high; warning for a protocol not allowed |
| `scan` | in one window a source left `scan_targets` (20) destinations unanswered, or reached `scan_hosts` (10) hosts never contacted on one port | high |
| `ip_conflict` | an address claimed by two MACs (ARP) | high |
| `sensor_offline` | above | warning |

A detection keeps its **evidence** (the flow's packets and bytes, whether it
was answered, the functions with their counts, the hour and the usual
hours, the conduit, the targets of a scan, the MACs), the assets and zones
of both ends. One detection per cause stays open: a repeat counts and moves
the last seen.

A writer can:

- **acknowledge** it (its alarm is acknowledged too);
- **add it to the expected behavior** ("aggiungi al comportamento atteso"):
  what it saw joins the baseline as accepted — the pair and protocol, the
  function, the device, the hour, the scanner, the conflict, the cross-zone
  flow — its alarm clears and the same traffic is quiet afterwards. For a
  cross-zone flow the better fix is usually a conduit (the dialog says so);
- **close** it (alarm cleared; the same cause opens a new one), or reopen it;
- all of these on several at once.

### Alarms

A new detection at or above `alarm_min_severity` (warning) is an alarm of
type `ot_ids` with the detection's severity, through `alarm_events` and the
path every alarm takes (notifications, escalation, on-call, the alarm
console, webhooks). The alarm is filed under a tag of the sensor's area: the
area's gateway of calculated tags (made the first time, as the calculated
tags make it) gets one tag per sensor, `ot-ids/sensor-<id>`, which no driver
polls and no formula computes. An organization with no area records the
detections without alarms.

### Incidents (NIS2)

The IDS does not depend on an incident module: the module registers itself
with `otids.SetIncidentOpener`. The NIS2 incident module
([NIS2_INCIDENTS.md](NIS2_INCIDENTS.md), `nis2.IDSIncidentOpener`) does, for
the organizations that have `nis2_incidents` on: detections at or above
`incident_min_severity` (none by default) open an incident, and the
detection's dialog offers *Apri incidente NIS2*. The incident has source
`ot_finding`, the severity mapped (warning → medium), the detection's id,
kind and sensor in its source reference and its alarm linked, the source and
destination OT assets as affected assets (with their role and zone), a
public source address as an indicator; the detection keeps the incident's
id. Without the module the setting is disabled and the endpoint answers 409
`no_incident_module`.

## The inventory

The hosts seen (`ot_ids_hosts`) join the OT inventory as a discovery source,
`passive` (confidence 50: above Zeek's bare addresses, below a device's
identity read on the wire), with the merge rules of
[OT_ASSETS.md](OT_ASSETS.md): MAC, address, the host name from DHCP or
LLDP, the role from LLDP's capabilities (switch, router, wireless) or from
the protocol a host serves (S7 → PLC, DNP3 and IEC 104 → RTU), the
protocols and ports it answers on. A host is merged when new or changed and
at most every six hours otherwise. The flows between plant addresses join
the inventory's flows (without an import), so the zones' diagram, the
conformance and the exposure see them.

A zone is **covered** when a sensor saw at least one of its assets in the
last 24 hours; the risk assessment uses it as a countermeasure.

## Settings

`learning_days` (0–90), `off_hours`, `scan_targets`, `scan_hosts`,
`alarm_min_severity` and `incident_min_severity` (info, warning, high,
critical, none), `offline_minutes`, `retention_days` (closed and accepted
detections older than this are deleted; the batches' record after a week).

## API

`/api/ot-ids` (`RequireModule(ot_ids)`): `RequireAuth` and the assessments'
organization context, except the ingestion (the sensor's token says the
sensor and its organization, then the same module gate).

| Method | Path | What |
|---|---|---|
| POST | `/ot-ids/ingest` | a sensor's batch (gzip JSON); 401 unknown token, 403 `sensor_disabled`, `client_certificate_required`, `module_disabled` |
| GET | `/ot-ids/me`, `/ot-ids/summary` | writer; sensors, learning, open detections by severity and kind, baseline by kind, hosts, coverage |
| GET / PUT | `/ot-ids/settings` | the settings |
| POST | `/ot-ids/learn` | `{zone_id, days, forget}` (days 0 ends it) |
| GET / POST / PUT / DELETE / POST | `/ot-ids/sensors[/:sid[/token]]` | sensors; the token is in the answer of POST and of `/token` only |
| GET | `/ot-ids/detections` | `status` (active = open,acknowledged), `kind`, `severity` (at least), `sensor_id`, `zone_id`, `asset_id`, `q`, `since`, `limit`, `offset` |
| GET / POST | `/ot-ids/detections/:did[/action]` | `{action: acknowledge|whitelist|close|reopen, note}` |
| POST | `/ot-ids/detections/bulk` | `{ids, action, note}` |
| POST | `/ot-ids/detections/:did/incident` | open the incident (409 without an incident module) |
| GET / DELETE | `/ot-ids/baseline[/:bid]` | `kind`, `zone_id`, `origin`, `q` |

## CLI and MCP

```bash
openedge ot ids                                   # sensors, learning, open detections, coverage
openedge ot detections --severity high --kind dangerous_op
openedge ot ack 41 42 --note "verifico" | accept-expected 41 | close 43
openedge ot sensors | sensor-create --name "Switch cella 1" --area 3 | sensor-token 2
openedge ot baseline --kind op | learn --zone 4 --days 7 --forget
```

MCP tools: `get_ot_ids_summary`, `list_ot_ids_detections`,
`decide_ot_ids_detection`, `list_ot_ids_baseline`. The MCP server does not
make sensors or tokens.

## Limits

- **Decoding** is per packet, without TCP reassembly: a request split over
  segments is named from its first one; a truncated one may be missed;
  out-of-order capture is read as it comes. OPC UA services are read only on
  channels with the security policy None; S7comm-plus (S7-1200/1500) is
  recognized, not decoded; PROFINET, EtherCAT, FINS, MELSEC are named by
  port only, without functions.
- **Mirror ports** drop frames under load (counted when the kernel does;
  the switch's drops are invisible); a SPAN of one VLAN sees one VLAN.
- **Learning** learns whatever happens during it, attacks included: run it
  in a normal period and review the baseline (the functions that change a
  device are listed with their category). Off-hours detection uses the
  organization's report time zone.
- **Scans** are detected per window and per source: a slow scan spread over
  hours, or from many sources, is not.
- **ARP** conflicts are seen only for the ARP the mirror carries.
- Hosts and flows are kept for plant addresses (private, link-local,
  shared); a public address appears as the other end of a detection, not as
  an asset.
- The sensor's binary links gopacket (BSD-3) and golang.org/x/net and x/sys
  (BSD-3); gopacket's module file also names netlink (Apache-2.0) for its
  own tests, which is not built into the sensor.

## Tests

- `internal/otwire`: each decoder on hand-built messages — Modbus (two ADUs
  in a segment, exceptions, UMAS stop, diagnostics, foreign bytes), S7 (stop,
  write, download, insert block, read SZL, replies ignored, COTP connect,
  S7comm-plus), EtherNet/IP (write tag, reset, a read inside Unconnected
  Send, List Identity, firmware), BACnet (writeProperty, who-Is, routed
  reinitializeDevice, an ack ignored), DNP3 (direct operate, cold restart,
  secondary frames ignored), IEC 104 (STARTDT, single command, interrogation,
  a confirmation ignored), OPC UA (policy None then Write; encrypted).
- `internal/otsensor`: frames built with gopacket — flows oriented by the
  SYN, Modbus on an unusual port by its bytes, DNP3, a refused port, a ping,
  an address claimed by two MACs, DHCP and LLDP devices, a router's MAC; a
  pcap file written with gopacket read once and shipped over HTTPS through
  the queue (a first refusal kept and retried), plain HTTP refused, the
  queue's bound.
- `internal/otids` (unit): learning then quiet, new protocol, dangerous
  commands (write high, stop critical), new pairs (public end high),
  cross-zone (protocol not allowed, direction), new devices, address
  conflict, accepted entries quiet, scans and an accepted scanner, off
  hours, broadcast keys.
- `internal/otids` (Postgres, `OPENEDGE_TEST_DSN`, end to end): a sensor and
  its token, pcap files written with gopacket read by the real sensor and
  shipped over HTTPS to the real ingestion handler with its token
  middleware and module gate; learning, the hosts in the inventory as a
  passive source (LLDP switch, DHCP host name, a person's name kept), the
  passive flows, coverage; after learning a PLC stop from the EWS, a new
  device, a scan and a cross-zone flow detected, the alarm in `alarm_events`
  under the sensor's tag, repeats counted, a batch sent twice applied once,
  another organization and a reader kept out, acknowledge and accept with
  the alarm following and the stop quiet afterwards; a wrong token, a
  switched-off sensor, a pinned certificate, the module off, a rotated
  token refused; a silent sensor detected and closed; the incident hook.
- `internal/nis2` (Postgres): a detection opening an incident of source
  `ot_finding` with its OT assets and alarm; the module off answering
  `no_incident_module`; remediation actions taking every block's source.
- `services/cli`: the tools listed and annotated, bulk decisions, no tool
  accepts a risk.
- `test/acceptance/ot_ids_risk.sh`: the real sensor binary on a pcap written
  by `test/acceptance/pcapgen`, against the running core-api.
