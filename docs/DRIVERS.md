# Drivers: SNMP, EtherNet/IP, wireless M-Bus

Three drivers of the core `drivers` module ([MODULES.md](MODULES.md)): always
on, never gated. Each runs one gateway as its own container, spawned by
driver-manager like every driver, publishes through the shared
`internal/sparkplug.Publisher` (the tag's Unified Namespace topic, retained,
and a Sparkplug B metric of the gateway's edge node, ADR
[0001](adr/0001-unified-namespace.md) and [0002](adr/0002-sparkplug-on-every-driver.md)),
spools to disk when the broker is away, reports `sys/health/{org}/{gateway}`,
runs the tags' alarm rules, and takes writes on `cmd/write/{gateway}` only
after core-api's checks.

| | SNMP | EtherNet/IP | wireless M-Bus |
|-|------|-------------|----------------|
| Driver type | `SNMP` | `ETHERNET_IP` | `WMBUS` |
| Image | `driver-snmp` | `driver-enip` | `driver-wmbus` |
| Tag code | `1.3.6.1.2.1.33.1.2.5.0*0.1` | `Program:Main.Recipe.Steps[3].Temp`, `@1/1/7` | `12345678/0` |
| Find and import | walk (presets, OIDs) | tag list upload | meters heard |
| Writes | SET, `writes_enabled` | Write Tag, `writes_enabled` | none (meters) |
| Events | traps and informs → alarms | — | — |
| Library | [gosnmp](https://github.com/gosnmp/gosnmp) v1.47 (BSD-2) | [gologix](https://github.com/danomagnum/gologix) v0.44 (MIT) for the session, Forward Open and tag list; the services encoded in `internal/enip` | `internal/wmbus` (framing, link and transport layers, AES), `internal/mbus` (records) |
| Checked against | pysnmp (`test/acceptance/snmpsim.py`) | cpppo's Logix simulator | `test/acceptance/wmbussim.py` (pycryptodome) over a pseudo-terminal |

The protocol packages have tests against those independent implementations
(`internal/snmp/sim_test.go`, `internal/enip/sim_test.go`,
`internal/wmbus/sim_test.go`, run when `OPENEDGE_BACNET_PYTHON` names the
acceptance venv), and `test/acceptance/run.sh` runs the drivers end to end.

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
raised. They follow the alarm workflow ([ALARMS.md](ALARMS.md)) like any other: a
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

## API, CLI, MCP

| | API | CLI | MCP |
|-|-----|-----|-----|
| SNMP | `POST /api/gateways/:id/snmp/discover`, `GET …/snmp/objects`, `POST …/snmp/import`, `GET …/snmp/traps` | `openedge gateways snmp walk|objects|import|traps` | `scan_snmp_agent`, `list_snmp_objects`, `import_snmp_points`, `list_snmp_traps` |
| EtherNet/IP | `POST /api/gateways/:id/enip/discover`, `GET …/enip/tags`, `POST …/enip/import` | `openedge gateways enip upload|tags|import` | `upload_enip_tags`, `list_enip_tags`, `import_enip_tags` |
| wM-Bus | `GET /api/gateways/:id/wmbus/meters`, `PUT|DELETE …/wmbus/meters/:meter/key`, `POST …/wmbus/import` | `openedge gateways wmbus meters|key|import` | `list_wmbus_meters`, `set_wmbus_key`, `import_wmbus_points` |

Every route is scoped to the gateway's organization (another organization's
gateway is 404); discovery, import and keys are for administrators. The
broker grants an organization's drivers `sys/snmp/discover/{gateway}` and
`sys/enip/discover/{gateway}` for its own gateways only. In the web UI the
gateway form has a section for each, and the gateway's row a button to its
panel (Objects and Traps, Tags, Meters).
