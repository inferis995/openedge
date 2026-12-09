# Drivers: SNMP, EtherNet/IP, wireless M-Bus, IEC 60870-5-104, DNP3

Five drivers of the core `drivers` module ([MODULES.md](../reference/MODULES.md)): always
on, never gated. Each runs one gateway as its own container, spawned by
driver-manager like every driver, publishes through the shared
`internal/sparkplug.Publisher` (the tag's Unified Namespace topic, retained,
and a Sparkplug B metric of the gateway's edge node, ADR
[0001](../adr/0001-unified-namespace.md) and [0002](../adr/0002-sparkplug-on-every-driver.md)),
spools to disk when the broker is away, reports `sys/health/{org}/{gateway}`,
runs the tags' alarm rules, and takes writes on `cmd/write/{gateway}` only
after core-api's checks.

| | SNMP | EtherNet/IP | wireless M-Bus | IEC 60870-5-104 | DNP3 |
|-|------|-------------|----------------|-----------------|------|
| Driver type | `SNMP` | `ETHERNET_IP` | `WMBUS` | `IEC_104` | `DNP3` |
| Image | `driver-snmp` | `driver-enip` | `driver-wmbus` | `driver-iec104` | `driver-dnp3` |
| Tag code | `1.3.6.1.2.1.33.1.2.5.0*0.1` | `Program:Main.Recipe.Steps[3].Temp`, `@1/1/7` | `12345678/0` | `1/1001:sp`, `1/1002:dp>5002` | `30/5`, `10/0:pulse`, `1/0>12/0` |
| Find and import | walk (presets, OIDs) | tag list upload | meters heard | general interrogation | integrity poll |
| Writes | SET, `writes_enabled` | Write Tag, `writes_enabled` | none (meters) | C_SC, C_DC, C_SE with select-before-operate, `writes_enabled` | CROB, analog output, select-before-operate or direct, `writes_enabled` |
| Events | traps and informs → alarms | — | — | spontaneous, CP56Time2a kept | unsolicited and polled, their time kept |
| Library | [gosnmp](https://github.com/gosnmp/gosnmp) v1.47 (BSD-2) | [gologix](https://github.com/danomagnum/gologix) v0.44 (MIT) for the session, Forward Open and tag list; the services encoded in `internal/enip` | `internal/wmbus` (framing, link and transport layers, AES), `internal/mbus` (records) | `internal/iec104` | `internal/dnp3` |
| Checked against | pysnmp (`test/acceptance/snmpsim.py`) | cpppo's Logix simulator | `test/acceptance/wmbussim.py` (pycryptodome) over a pseudo-terminal | c104 (lib60870-C), `iec104sim.py` | dnp3py, `dnp3sim.py` |

The protocol packages have tests against those independent implementations
(`internal/snmp/sim_test.go`, `internal/enip/sim_test.go`,
`internal/wmbus/sim_test.go`, `internal/iec104/sim_test.go`,
`internal/dnp3/sim_test.go`, run when `OPENEDGE_BACNET_PYTHON` names the
acceptance venv), and `test/acceptance/run.sh` runs the drivers end to end.

The telecontrol drivers (IEC 104, DNP3) also write the state of their link
to `telecontrol_links` every 10 s and at every change — connected, the
address in use, the last frame, the last event and the delay of its source
time, and the store-and-forward backlog of their spool — which the remote
sites view of the Utility pack shows ([UTILITY.md](../modules/UTILITY.md)).

## SNMP

UPS, PDUs, switches, the meters of electrical panels. **One gateway is one
agent.**

```json
{"host": "192.168.1.40", "version": "3", "username": "ops",
 "auth_protocol": "SHA256", "auth_passphrase": "…", "priv_protocol": "AES", "priv_passphrase": "…",
 "trap_port": 1162, "writes_enabled": false}
```

| Field | Default | |
|---|---|---|
| `host`, `port` | —, 161 | the agent |
| `version` | `2c` | `1`, `2c`, `3` |
| `community`, `write_community` | `public`, the read one | v1/v2c |
| `username`, `security_level` | —, from the passphrases given | v3 USM: `noAuthNoPriv`, `authNoPriv`, `authPriv` |
| `auth_protocol`, `auth_passphrase` | `SHA` | `MD5`, `SHA`, `SHA224`, `SHA256`, `SHA384`, `SHA512` (8 characters at least) |
| `priv_protocol`, `priv_passphrase` | `AES` | `DES`, `AES`, `AES192`, `AES256`, `AES192C`, `AES256C` |
| `context_name` | | v3 |
| `timeout_ms`, `retries` | 2000, 1 | per request |
| `max_oids`, `max_repetitions` | 30, 20 | OIDs in a GET, repetitions of a GETBULK |
| `writes_enabled` | false | SET |
| `trap_port` | 0 (off) | 1024–65535: receive traps and informs (the driver runs as a user, not root) |
| `trap_community`, `trap_sources` | the read community, `host` | what a trap must carry, where it may come from (addresses, CIDRs, `*`) |
| `trap_alarms`, `standard_traps` | —, true | rules, below |

**Reading.** Every scan the driver GETs every tag's OID, `max_oids` to a
request. A v1 agent fails a whole request for one object it does not have
(`noSuchName`): that request is asked again OID by OID, so one wrong tag does
not take the others down. Numbers (`INTEGER`, `Counter32/64`, `Gauge32`,
`TimeTicks`, opaque floats, and text that is a number: many PDUs give
`"230.4"`) are multiplied by the code's factor; a `BOOL` tag is true for 1
(TruthValue, `ifOperStatus` up) and false otherwise; a `STRING` tag takes the
text (binary as `00:1B:2C`). A timeout marks the gateway in error and its
tags bad; the next scan connects again (a v3 engine is discovered again).

**Tag code.** The instance's OID, then optionally `*factor` (the MIB's unit:
`upsBatteryVoltage` is in 0.1 V DC, `…*0.1`) and `:type` for the type a SET
sends (`int`, `uint` = Gauge32, `string`, `bool01`; by default INTEGER for
numbers, TruthValue 1/2 for BOOL, OCTET STRING for text). `trap:<rule>[/<instance>]`
is a trap alarm's state, kept by the driver.

**Walk.** `POST /api/gateways/{id}/snmp/discover {"presets": [...], "roots": [...]}`:
GETBULK (GETNEXT on v1) of the presets' subtrees — `system` (SNMPv2-MIB),
`interfaces` (IF-MIB ifTable), `ups` (UPS-MIB, RFC 1628), `entity_sensor`
(ENTITY-SENSOR-MIB with entPhysicalName) — and of any OID (an enterprise
MIB), at most 5000 objects. No MIB files are loaded: the objects of those
MIBs are known by name, unit and factor; an interface's counters are named
after its `ifDescr`, a sensor after its `entPhysicalName` with the factor of
its own `entPhySensorScale` and `entPhySensorPrecision` and the unit of its
`entPhySensorType`. `GET …/snmp/objects` lists them with the tag each makes;
`POST …/snmp/import {"presets": ["ups"], "points": [{"oid", "name", "data_type", "factor", "unit"}]}`
makes tags (a preset: its useful objects — the battery, input and output
values, the alarms present; an interface's state and traffic; the sensors).

**Traps and informs.** With `trap_port` the driver listens on that UDP port
and runs on the host network (driver-manager), since devices send their
traps to the box's address; point them at it (or redirect 162 to the port).
Version 1 and 2c traps with the trap community, v3 traps and informs with
the gateway's user; informs are answered. Every trap is kept in `snmp_traps`
(the last 1000 a gateway), listed by `GET …/snmp/traps`. Rules make alarms of
them:

| Rule | Raised by | Cleared by | Instance |
|---|---|---|---|
| `linkDown` | linkDown | linkUp | the `ifIndex` varbind |
| `upsAlarm` | upsTrapAlarmEntryAdded | upsTrapAlarmEntryRemoved | the well-known alarm (`upsAlarmLowBattery`…), with its severity |
| `upsOnBattery`, `coldStart`, `warmStart`, `authenticationFailure` | the trap | — (an event) | |

A gateway adds its own in `trap_alarms`:
`[{"name": "door", "raise": "1.3.6.1.4.1.x.0.1", "clear": "1.3.6.1.4.1.x.0.2", "instance_oid": "…", "instance_from": "value|index", "severity": "critical", "message": "Porta aperta"}]`
(they come before the standard ones; `standard_traps: false` drops those).
A v1 trap of an SMIv2 notification (`enterprise.0.specific`, RFC 3584)
matches the notification's OID. The alarm lives on a BOOL tag `trap:<rule>/<instance>`,
made the first time: an OpenEdge alarm (`alarm_events`, type `SNMP_TRAP`,
notified, acknowledged like any other, published as the machine's
`_events/alarm` in the namespace), and the tag's value is true while it is
raised. They follow the alarm workflow ([ALARMS.md](../modules/ALARMS.md)) like any other: a
priority from the severity (critical 1, warning 3, info 4), the ISA-18.2
states — a clearing trap leaves an unacknowledged alarm in RTNUN until an
operator acknowledges it —, the transitions log of `GET /api/alarms/{id}`,
shelving, escalation. An event is raised and cleared at once and needs no
acknowledgement (`ack_required` false): it is in the history, not on the
console. Alarm rules on the drivers' tags go through `alarms.Manager`.

**Writes.** Off unless `writes_enabled`; core-api answers 409 before, the
driver checks again. SET with the write community or the v3 user, then a GET
reads it back; audited by the driver as `snmp.set`.

**Security.** The communities and v3 passphrases are part of the gateway's
`connection_config`, like the other drivers' credentials.

## EtherNet/IP (CIP)

Rockwell ControlLogix and CompactLogix by tag name; any EtherNet/IP device by
CIP attribute.

```json
{"host": "192.168.1.50", "path": "1,0", "writes_enabled": false}
```

| Field | Default | |
|---|---|---|
| `host`, `port` | —, 44818 | |
| `path` | `1,0` | the route to the CPU (backplane, slot); `slot: 3` is `1,3`; `""` for a device not in a chassis (a 5380's integrated port, Micro800, a drive) |
| `timeout_ms` | 3000 | |
| `writes_enabled` | false | |

**Connection.** One CIP connection (Large Forward Open, standard Forward Open
when refused), connected explicit messaging; closed (Forward Close) on stop,
opened again after a failure.

**Tag code.** A Logix symbolic path — `Motor_Speed`, `Program:Main.Counter`,
`Recipe.Steps[3].Temperature` (a UDT member, an array element), `Matrix[1,2]`,
`Status.5` (bit 5 of an integer: a BOOL) — and optionally `:TYPE` when the
tag's data type does not say it (`SINT`, `USINT`, `UINT`, `UDINT`, `LINT`,
`ULINT`, `LREAL`, `DWORD`…, `STRING`, `SHORT_STRING`). `@class/instance/attribute[:TYPE]`
(decimal or `0x` hex) is a generic attribute, read by Get_Attribute_Single,
written by Set_Attribute_Single: `@1/1/7:SHORT_STRING` is any device's product
name.

**Reading.** Every scan reads all tags: Read Tag requests packed into Multiple
Service Packets as many as the connection carries (requests and answers both
within its size); a device without Multiple Service Packet is asked one tag
at a time. Every atomic type is decoded (`BOOL`, `SINT`…`ULINT`, `REAL`,
`LREAL`, `BYTE`…`LWORD`), and text: the Logix `STRING` structure, CIP
`STRING` and `SHORT_STRING`. A whole structure is not read: its members are
tags. A tag the controller does not have is bad, the others read.

**Writes.** Off unless `writes_enabled`. Write Tag with the type the
controller answered with (read once first); a bit by Read-Modify-Write
(the other bits untouched, whatever the program does meanwhile); an attribute
by Set_Attribute_Single; the value read back; audited as `enip.write`.
Out-of-range values (300 for a SINT) are refused by the driver.

**Tag list.** `POST /api/gateways/{id}/enip/discover` reads the identity
object (product name, vendor, revision, serial) and, from a Logix, the Symbol
object of the controller and of every program, with each structure's
template (members, their types, nested structures, arrays).
`GET …/enip/tags` lists them with their *leaves* — the paths that read one
value (`Motor.Speed`, `Levels[0]`) — and `POST …/enip/import {"tags": ["Motor"], "points": [{"code", "name", "data_type"}]}`
makes tags: a controller tag (a structure: each atomic member; an array: its
first element), or any code. A device that is not a Logix has no tag list:
its identity is still recorded.

## Wireless M-Bus (EN 13757-4, OMS)

Water, heat, gas and electricity meters and heat cost allocators that
transmit by radio, received by a USB stick on the box.

```json
{"device": "/dev/ttyUSB0", "mode": "T1"}
```

| Field | Default | |
|---|---|---|
| `transport` | `serial` | or `tcp` (a stick behind a serial-to-TCP server: `host`, `port`) |
| `device` | — | the stick's port; driver-manager maps it into the container (with the dialout group), as for M-Bus |
| `stick` | `im871a` | IMST iM871A HCI (iM871A, iM170A, iU891A in wM-Bus mode) |
| `mode` | `T1` | `T1`, `C1` (frame format B), `S1` |
| `baud` | 57600 | |
| `stale_s` | 900 | a meter silent this long has its tags marked bad |
| `max_meters` | 500 | meters remembered (a neighbourhood is full of meters nobody wants); meters with a key or tags always are |

**Receiving.** The driver opens the port, sets the stick's radio mode with the
RSSI after each telegram (DEVMGMT SET_CONFIG, not saved in the stick) and
takes every WMBUSMSG_IND: the link layer (manufacturer, the meter's eight
digits, version, device type), the extended link layer (CI 0x8C, and 0x8D
with AES-128-CTR, the payload CRC checking the key), the transport layer
(short header 0x7A, long header 0x72 — a radio converter's meter —, none 0x78)
and its security mode: 0, or 5 (AES-128-CBC, IV from the address and the
access number, the `2F 2F` check). The application layer is decoded by
`internal/mbus`: the same records, units and names as wired M-Bus. Compact
frames (CI 0x79) and security mode 7 are not decoded yet (the meter shows
the error). Another stick's framing is a `wmbus.Stick` (setup requests and a
decoder) added to `internal/wmbus/stick.go`.

**Meters.** Every meter heard is in `wmbus_meters` — identity, radio mode,
RSSI, security, whether its telegrams decrypt (or why not), the records of
the last telegram, telegrams heard, first and last seen — written when
something changes and at most every 30 s otherwise.
`GET /api/gateways/{id}/wmbus/meters`, `POST …/wmbus/import {"meters": ["12345678"], "points": [{"meter", "record", "name"}]}`
(a meter: its current values, as for M-Bus).

**Keys.** `PUT …/wmbus/meters/{id}/key {"key": "32 hex digits"}` (separators
allowed). Stored in `wmbus_keys` encrypted with `ENCRYPTION_KEY` (AES-GCM,
`internal/crypto`), never shown back; **409 when the server has no
`ENCRYPTION_KEY`**: a key is never stored in the clear. The driver decrypts
them with the same key (driver-manager passes it) from its next reload.
`DELETE` forgets one. Administrators only.

**Tag code.** `12345678/0`: the meter and the record's index. A meter is read
only: a write answers 409.

## IEC 60870-5-104

Telecontrol of substations, RTUs, water and gas networks. **One gateway is
one controlled station** (one common address), reached at one or two
addresses of a redundancy group.

```json
{"host": "10.20.0.5", "backup_host": "10.20.1.5", "common_address": 7,
 "time_zone": "Europe/Rome", "writes_enabled": false}
```

| Field | Default | |
|---|---|---|
| `host`, `port` | —, 2404 | the station |
| `backup_host`, `backup_port` | —, `port` | the other address of the redundancy group |
| `common_address` | 1 | the station's ASDU address (1-65534) |
| `originator` | 0 | originator address of the commands |
| `k`, `w` | 12, 8 | unacknowledged I-frames sent; received before an S-frame (w ≤ k) |
| `t0_s`, `t1_s`, `t2_s`, `t3_s` | 30, 15, 10, 20 | connection, acknowledgement, our acknowledgement (t2 < t1), idle test |
| `gi_interval_s` | 900 | general interrogation (also at every connection and when the station reinitializes; 0: only then) |
| `ci_interval_s` | 900 | counter interrogation (0 off) |
| `time_zone` | `UTC` | zone of the station's CP56Time2a (an IANA name) |
| `clock_sync` | false | C_CS_NA_1 after STARTDT |
| `select_before_operate` | true | commands select, then execute |
| `command_timeout_s` | 10 | each confirmation, and the termination |
| `writes_enabled` | false | commands |

**Link.** The driver connects to `host` (`backup_host` when it does not
answer or the connection fails: one connection is started at a time, as in
the standard's redundancy group), sends STARTDT, keeps the k/w windows and
the t1/t2/t3 timers (TESTFR on an idle link, the connection closed when an
I-frame or a U-frame is not acknowledged within t1), and interrogates the
station: a general interrogation (QOI 20) and a counter interrogation (RQT
general) at every connection, so nothing is missed across a switch or an
outage, then at their intervals.

**Data.** M_SP, M_DP, M_ME_NA (normalized, read as -1…1), M_ME_NB
(scaled), M_ME_NC (short float), M_IT (integrated totals) and their CP56Time2a
variants (M_SP_TB, M_DP_TB, M_ME_TD/TE/TF, M_IT_TB), single objects and
sequences (SQ=1). A spontaneous object (cause 3) or a time-tagged one is an
**event**: always published, with the station's time, which the namespace,
the history and the store-and-forward spool keep; an interrogated value is
published when it changes. The quality descriptor becomes the tag's
quality: IV bad; NT, SB, BL, OV (and a counter's CA, CY) uncertain; a
double point's indeterminate states (0, 3) bad. The tags go bad while no
connection is started.

**Tag code.** `CA/IOA[:type][>command IOA]`: `1/1001:sp`, `1/1002:dp`,
`1/2001:me_nc`, `1/3001:it`; without type the tag takes whatever the station
sends at that address. Types: `sp`, `dp`, `me_na`, `me_nb`, `me_nc`, `it`,
and the command-only `sc`, `dc`, `se_na`, `se_nb`, `se_nc`. `1/1002:dp>5002`
reads a disconnector's state at 1002 and commands it at 5002. A BOOL single
point reads true when on; a BOOL double point when on (2), an INT one is its
state 0-3.

**Commands.** Off unless `writes_enabled` (core-api answers 409 before, the
driver checks again). The command goes with the type: `sp`/`sc` → C_SC_NA_1,
`dp`/`dc` → C_DC_NA_1 (true on, false off), `me_na`/`se_na` → C_SE_NA_1,
`me_nb`/`se_nb` → C_SE_NB_1, `me_nc`/`se_nc` → C_SE_NC_1; with no type the
data type decides (BOOL single command, REAL short float, INT/DINT scaled).
With `select_before_operate` the driver selects (S/E 1), waits for the
positive activation confirmation, executes (S/E 0), waits for its
confirmation and for the activation termination: a negative confirmation or
none within the timeout fails the command, a station that sends no
termination is reported as such. The result (`cmd/write/result/{gateway}`)
and the audit (`iec104.command`) say how far it went.

**Points.** `POST /api/gateways/{id}/telecontrol/discover` interrogates the
station; `GET …/telecontrol/points` lists every object it sent (address,
type, value, quality flags, cause, source time) with the link's state;
`POST …/telecontrol/import {"all": true}` or `{"points": [{"address": "1/2001", "name": "Portata"}]}`
makes tags with the type each point came with, `{"points": [{"code": "1/5001:sc"}]}`
any code.

## DNP3

Outstations over TCP: RTUs, reclosers, pumping stations, meters. **One
gateway is one outstation.**

```json
{"host": "10.30.0.9", "master_address": 1, "outstation_address": 10,
 "event_poll_s": 5, "unsolicited": true, "writes_enabled": false}
```

| Field | Default | |
|---|---|---|
| `host`, `port` | —, 20000 | the outstation |
| `master_address`, `outstation_address` | 1, 10 | link addresses (0-65519, different) |
| `integrity_interval_s` | 3600 | class 0123 poll (also at connection and after a restart; 0: only then) |
| `event_poll_s` | 5 | class 1/2/3 poll (0: unsolicited responses only) |
| `unsolicited` | true | enable unsolicited responses (with `event_poll_s` 0 it must be on) |
| `time_sync` | `lan` | when the outstation asks (NEED_TIME): `lan` (record current time, write g50v3), `nonlan` (delay measurement, write g50v1), `none` |
| `response_timeout_s` | 5 | |
| `select_before_operate` | true | SELECT then OPERATE; false: DIRECT OPERATE |
| `pulse_ms` | 1000 | a CROB pulse's on time |
| `writes_enabled` | false | commands |

**Session.** Link frames (FT3, CRC-16/DNP on every block), transport
segments, application fragments with their sequence numbers; responses of
several fragments and confirmations (CON) as asked. At connection the
master disables unsolicited responses, polls classes 1, 2, 3 and 0, clears
DEVICE_RESTART (write g80v1 index 7) and polls again, synchronizes the
clock when the outstation asks, then enables unsolicited responses.
Unsolicited responses are confirmed (UNS); one announcing a restart brings
an integrity poll.

**Data.** Binary inputs (g1v1 packed, g1v2) and their events (g2v1, g2v2
with time, g2v3 with the common time of occurrence g51), double-bit inputs
(g3, g4), binary output status (g10, g11), counters (g20 v1/2/5/6, events
g22 v1/2/5/6), frozen counters (g21, g23), analog inputs (g30 v1-6, events
g32 v1-8), analog output status (g40, g42). An event is always published
with its own time when its variation carries one (the arrival time
otherwise); a static value when it changes. Flags: not ONLINE or COMM_LOST
bad; RESTART, REMOTE/LOCAL_FORCED, CHATTER_FILTER, OVER_RANGE,
REFERENCE_ERR, ROLLOVER, DISCONTINUITY uncertain; a double-bit input
intermediate or indeterminate bad. Packed and flagless variations are good.

**Tag code.** `group/index[:option][>output]`: `1/0` (binary input), `3/2`
(double-bit), `10/4` (binary output: written by a CROB to 4), `12/7` (a
command-only CROB), `20/0`, `21/0` (counter, frozen counter), `30/5` (analog
input), `40/1:float` (analog output: g41v3), `41/3:int16` (command-only), and
an input with its output: `1/0>12/0`, `1/0:trip_close>0`. CROB options:
`latch` (LATCH_ON/OFF, default), `pulse` (PULSE_ON/OFF of `pulse_ms`),
`trip_close` (CLOSE/TRIP with PULSE_ON); analog output: `int32` (default for
INT/DINT tags), `int16`, `float` (default for REAL), `double`.

**Commands.** Off unless `writes_enabled`; an input without an output is
refused (409). SELECT then OPERATE (each must echo the object with status
SUCCESS: a LOCAL, NOT_SUPPORTED… status fails the command, an OPERATE never
follows a refused SELECT) or DIRECT OPERATE; then an integrity poll reads the
output back. Audited as `dnp3.command`.

**Points.** As for IEC 104: `POST …/telecontrol/discover` (an integrity
poll), `GET …/telecontrol/points` (address `group/index`, the variation seen,
value, flags, static or event, source time), `POST …/telecontrol/import`.

**Library.** Neither protocol uses one: `internal/iec104` and
`internal/dnp3` are written from IEC 60870-5-101/104 and IEEE 1815-2012. The
Go IEC 104 libraries found (go-iecp5, unreleased since 2022, and a wrapper of
a fork of it) have no select-before-operate or redundancy; the maintained
DNP3 stacks are C++ (opendnp3, archived) or Rust behind C bindings, and the
product builds without CGO. Both are checked against independent
implementations: c104 (lib60870-C) as the IEC 104 station
(`test/acceptance/iec104sim.py`, `internal/iec104/sim_test.go`) and dnp3py
(pure Python) as the outstation (`test/acceptance/dnp3sim.py`,
`internal/dnp3/sim_test.go`). dnp3py sends analog and binary events without
a time (g32v1, g2v1) and counter events with one (g22v5): the source time
check of the acceptance run uses a counter.

## API, CLI, MCP

| | API | CLI | MCP |
|-|-----|-----|-----|
| SNMP | `POST /api/gateways/:id/snmp/discover`, `GET …/snmp/objects`, `POST …/snmp/import`, `GET …/snmp/traps` | `openedge gateways snmp walk|objects|import|traps` | `scan_snmp_agent`, `list_snmp_objects`, `import_snmp_points`, `list_snmp_traps` |
| EtherNet/IP | `POST /api/gateways/:id/enip/discover`, `GET …/enip/tags`, `POST …/enip/import` | `openedge gateways enip upload|tags|import` | `upload_enip_tags`, `list_enip_tags`, `import_enip_tags` |
| wM-Bus | `GET /api/gateways/:id/wmbus/meters`, `PUT|DELETE …/wmbus/meters/:meter/key`, `POST …/wmbus/import` | `openedge gateways wmbus meters|key|import` | `list_wmbus_meters`, `set_wmbus_key`, `import_wmbus_points` |
| IEC 104, DNP3 | `POST /api/gateways/:id/telecontrol/discover`, `GET …/telecontrol/points`, `POST …/telecontrol/import` | `openedge gateways telecontrol interrogate|points|import` | `interrogate_telecontrol_station`, `list_telecontrol_points`, `import_telecontrol_points` |

Every route is scoped to the gateway's organization (another organization's
gateway is 404); discovery, import and keys are for administrators. The
broker grants an organization's drivers `sys/snmp/discover/{gateway}` and
`sys/enip/discover/{gateway}`, `sys/iec104/discover/{gateway}`,
`sys/dnp3/discover/{gateway}` (and `sys/sunspec/discover/{gateway}` for the
Modbus driver) for its own gateways only. In the web UI the
gateway form has a section for each, and the gateway's row a button to its
panel (Objects and Traps, Tags, Meters, Points).

## The identify step (OT asset inventory)

The S7, EtherNet/IP, BACnet, SNMP, OPC UA and Modbus TCP drivers answer
`sys/identify/{gateway}` with a read-only identity read of the device they
talk to — S7 SZL 0x0011/0x001C, the CIP identity object, the BACnet device
object, the SNMP system group and ENTITY-MIB, the OPC UA BuildInfo, Modbus
Read Device Identification (function 43) — at most once a minute, and record
it in `ot_identity_reads` for the OT asset inventory. core-api asks only for
the gateways an administrator switched it on for (off by default):
[OT_ASSETS.md](../modules/OT_ASSETS.md#the-drivers-identify-step).
