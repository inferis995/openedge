# OT asset inventory, vulnerabilities, zones and conduits (Sicurezza OT pack)

The second block of the **Sicurezza OT e NIS2** pack (`ot_security` in
[MODULES.md](../reference/MODULES.md)), next to the assessments ([ASSESSMENT.md](ASSESSMENT.md)):

| Module | What |
|---|---|
| `ot_assets` | the inventory of the OT assets, its discovery (OpenEdge, the devices' own identity, CSV/XLSX, Zeek/ICSNPP logs), the flows between assets, the CSAF advisories matched to the assets, the exposure, remediation actions |
| `ot_zones` (requires `ot_assets`) | IEC 62443-3-2 zones and conduits, the diagram, the link to the assessments' zones, the conformance of the observed flows |

Code: [`internal/otassets`](../../internal/otassets) (merge rules, discovery,
CSV/XLSX, Zeek, CSAF, version ranges and matching, exposure, zones and
conformance, report sections), [`internal/otident`](../../internal/otident)
(the drivers' identify step), [`internal/s7/szl.go`](../../internal/s7/szl.go),
tables in [`internal/db/ot_assets.go`](../../internal/db/ot_assets.go), handlers in
[`internal/handlers/ot_assets.go`](../../internal/handlers/ot_assets.go) and
[`ot_zones.go`](../../internal/handlers/ot_zones.go), routes in
[`services/core-api/ot_assets.go`](../../services/core-api/ot_assets.go), CLI and
MCP in [`services/cli/cmd/ot_assets.go`](../../services/cli/cmd/ot_assets.go), UI
under **Sicurezza OT** in the menu (Inventario asset OT, Vulnerabilità OT,
Zone e condotti) and in Impostazioni › Moduli › Inventario OT.

> **What this is not.** No network is scanned by OpenEdge, and no packet is
> captured by this module (the optional passive sensor of [OT_IDS.md](OT_IDS.md)
> only listens on a mirror port): discovery reads what the platform already holds, what a driver
> asks the one device it already talks to (only when an administrator
> switches it on), and files a person uploads. A matched vulnerability is a
> suggestion until a person confirms it; the exposure score is a ranking
> aid, not a risk assessment.

## Who does what

As in the Assessment module: an **administrator** of the organization, a
global administrator and an **assessor** assigned to the organization
(`assessment_assignments`) write — in another organization an assessor is
an assessor and nothing more, whatever its role at home
(`handlers.AssessmentOrgContext`); the organization's other users **read**
everything (inventory, vulnerabilities, zones, diagram, reports). Another
organization's ids answer 404.

## The asset

Name, vendor, model, product family, order number, firmware and hardware
versions, serial number, CPE, IP and MAC addresses, hostname, protocols and
ports, **role** (PLC, HMI, RTU, IED, SCADA server, historian, engineering
workstation, gateway, switch, router, firewall, wireless, drive, robot,
safety controller, controller, sensor, meter, UPS, server, workstation,
printer, camera, other), **criticality** 1–5, site, area, line, owner,
**zone**, **lifecycle** (in service, spare, decommissioned), end of support,
notes, the organization's **custom fields** (entity `ot_asset`,
[CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)), photos and documents (the types the
assessment's evidence takes, ≤ 25 MB).

An asset is **linked**, not copied, to what OpenEdge already has: the
**gateway** that talks to it (and, for a gateway with several devices, the
device: `bacnet:1001`), the **maintenance asset** of the CMMS
(`cmms_assets`) and the **machine** (`assets`).

## Discovery and merge rules

Every source gives **observations**; each is merged into one asset, with the
source, its own first and last seen and its confidence kept in
`ot_asset_sources`, and each field's source in the asset's `field_sources`.

| Source | Confidence | What |
|---|---|---|
| `manual` | 100 | a person's value (UI, API, CLI): the field is **locked** |
| `identify` | 90 | what the device said of itself (the drivers' identify step) |
| `csv` | 80 | a CSV/XLSX file a person imported |
| `openedge` | 70 (85 for what a driver read from the device) | the gateways' configuration; BACnet devices found by a Who-Is; the EtherNet/IP identity of an upload; the SNMP system group of a walk |
| `zeek_identity` | 60 | an identity seen on the wire (ICSNPP `cip_identity`, `bacnet_discovery`, Modbus device identification) |
| `passive` | 50 | what the IDS's passive sensor saw on the wire: MAC, address, DHCP/LLDP name, role from LLDP or the protocol served, protocols and ports ([OT_IDS.md](OT_IDS.md)) |
| `zeek` | 40 | an address seen in the Zeek logs |

**Matching an observation to an asset**, in order: the gateway and device;
the vendor's serial number; the MAC address; the IP address (when only one
asset has it and its MAC does not say it is another device); for a file a
person filled in, the exact name. A decommissioned asset is matched only by
gateway or serial number: an address given to a new device makes a new
asset.

**Merging**:

- an empty value changes nothing;
- a **locked** field (set by a person) is never overwritten: a different
  value waits as **pending** on the asset's page, where a person accepts or
  ignores it (or unlocks the field to give it back to discovery). A CSV
  import can be told explicitly to overwrite (the field stays a person's);
- an unlocked field takes a value from a source at least as trusted as the
  one that set it, or from the same source (a newer read): the device's own
  firmware wins over a spreadsheet's, a spreadsheet's over a passive log's;
- the name an asset was given is not replaced by another source's name
  (only an address used as a name is);
- protocols and ports add up, never go;
- a person's fields — criticality, zone, owner, lifecycle, end of support,
  notes — are only set by a person or a file (on a new asset, on a field
  nobody set by hand, or with the overwrite option); dragging an asset into
  a zone on the diagram is a person's choice too.

### What OpenEdge knows (Sincronizza da OpenEdge)

Each gateway is a device: its address and port from the configuration (a
whitelist of keys, never its credentials), the protocol, a role and vendor
when the driver implies them (S7: a Siemens PLC; IEC 104 and DNP3: an RTU),
its site and area. BACnet gateways give one asset per device found
(`bacnet_devices`). MQTT, LoRaWAN, wireless M-Bus and calculated gateways
give none (no device address). The sync runs on request and, for the
organizations that have an inventory, every 30 minutes.

### The drivers' identify step

Read-only, one or a few requests to the device the gateway already talks
to, on request: **off by default for every gateway**
(`ot_identify_settings`); an administrator switches it on in Impostazioni ›
Moduli › Inventario OT, with an interval (hour, 6 hours, day, week, month).
core-api asks the driver (`sys/identify/{gateway}`) when it is due or when
a person clicks *Leggi ora*; the driver answers **at most once a minute**,
whatever it is asked, and records what it read in `ot_identity_reads`; the
next sync merges it.

| Driver | What is read |
|---|---|
| S7 | SZL 0x0011 (order number, hardware, firmware V x.y.z) and 0x001C (station and module names, module type, serial number, plant designation, location) |
| EtherNet/IP | identity object (class 1): vendor, product name, revision, serial number |
| BACnet | device object of every device found: object-name, vendor-name, model-name, firmware-revision, application-software-version, description, location, serial-number (where present) |
| SNMP | system group (sysDescr, sysObjectID, sysName, sysLocation) and ENTITY-MIB entity 1 (manufacturer, model, serial, hardware, firmware, software revisions) |
| OPC UA | Server › ServerStatus › BuildInfo: manufacturer, product, software version, build |
| Modbus TCP | Read Device Identification (function 43 / MEI 14), basic and regular objects, on a short connection of its own; many PLCs answer "illegal function": recorded, nothing else happens. Modbus RTU on a serial line is not asked |

### CSV and XLSX

A CSV (comma, semicolon or tab, UTF-8 with or without BOM) or the first
sheet of an XLSX. The header row is the first with at least two cells; each
column is mapped to a field by its header, in Italian or English (*Nome*,
*Produttore*, *Indirizzo IP*, *Ruolo*, *Criticità*, *Zona*, *Porte*…), a
mapping the preview shows and a person corrects. Then the rows are imported:
roles are read from common words (*pannello operatore* → HMI, *EWS* →
engineering workstation), criticality from 1–5 or words (*alta*, *critical*),
ports from `502, 102/tcp, 161/udp (snmp)`, a zone by name (made when it does
not exist, SL-T 2), site and area by name. A row with no name, IP, MAC,
hostname or serial number is reported and left out. At most 50 000 rows, 20 MB.

### Zeek, Malcolm and ICSNPP logs

Uploaded files — TSV with Zeek's `#fields` header or JSON one object per
line, gzip or not, up to 512 MB per import:

| Log | What it gives |
|---|---|
| `conn` | hosts (with MACs when `orig_l2_addr`/`resp_l2_addr` are logged), the ports they answer on (not when the connection was refused), the service (Zeek's, or the port's), the **flows** |
| `known_hosts`, `known_services` | hosts and their services |
| `known_devices`, `dhcp` | MACs, addresses and host names |
| `software` | the software a host announced (kept with the source) |
| `cip_identity` (ICSNPP EtherNet/IP) | vendor, product, revision, serial number, device type → role |
| `bacnet_discovery` (ICSNPP BACnet) | the I-Am's vendor (Who-Is senders are not devices) |
| Modbus device identification | vendor, product code, revision, model |
| `modbus*`, `s7comm*`, `cotp`, `enip`, `cip*`, `bacnet*`, `dnp3*`, `iec104`, `profinet*`, `opcua*`, `omron_fins`, `ethercat`, `ge_srtp`, `hart_ip`… | the protocol each server speaks, a role where the protocol implies it (S7 → PLC, DNP3/IEC 104 → RTU), flows |

Hosts are merged by MAC, then IP. Only private, shared (100.64/10),
link-local and unique-local addresses become assets (an option keeps the
public ones); broadcast, multicast and loopback never. A **flow** is kept per
source, destination, port, transport and service, with its connections,
bytes and first and last time; imports add up.

## Vulnerabilities

### Advisories

**CSAF 2.0** documents (OASIS): Siemens ProductCERT, Schneider Electric,
Rockwell Automation, CISA's ICS advisories and others publish their
advisories in it. They are uploaded as files, or fetched from a **URL**: a
CSAF document, a ROLIE feed (its 50 newest documents), a provider's
`index.txt`, or CISA's KEV catalog. A URL is **off until switched on**;
on, it is read once a day and on request, every request through the
outbound policy (`internal/netguard`: no loopback, metadata or — when the
server says so — private addresses, redirects checked too).

From an advisory: tracking id, title, publisher, release dates; the product
tree flattened to one product per leaf — vendor, family, product name, an
exact version or a **version range** (`product_version_range`, as `vers:`
or as text), the identification helpers (CPE, model numbers/order numbers,
SKUs); `full_product_names` with the range in the name ("… versions prior
to V4.10"); relationships ("firmware X installed on Y") as the component on
its platform; and per vulnerability the CVE, CWE, CVSS v3 and v4 (the
highest of each), the products affected (known, first, last affected) and
fixed, the remediations (vendor fix, mitigation, workaround…), and **KEV**
when an exploit-status threat or a reference says so. CISA's **KEV
catalog** (JSON) can be imported too: its CVEs are marked KEV wherever they
appear. An advisory imported again (same tracking id) is updated in place:
the decisions on its matches stay.

### Matching

Conservative, with its reasons shown:

1. the **vendor** must be the asset's (normalized: case, punctuation,
   company suffixes, aliases such as Allen-Bradley = Rockwell); an asset
   with no vendor is not matched;
2. the **product**: the CPE's product (70 points), an order number in the
   product's model numbers with their wildcards (60), the model equal to the
   product name (50), one containing the other (35), the family (25), the
   significant words of the names (20); none: no match;
3. the **version**: the firmware in the affected range (+30) or equal to
   the exact version (+30); outside the range or different: **no match**;
   the firmware unknown or not comparable: no points (the suggestion shows
   it); "all versions": +20; no version in the advisory: +15;
4. a product listed as **fixed** that the asset is, in its range or
   version: no match;
5. vendor +10; a suggestion needs **40** points (out of 100).

Versions compare segment by segment (numbers as numbers, words as words,
`V`, `R`, `FW` dropped, `SP`/`HF`/`Update` as words, a missing segment lower
than any): `V2.9.4 < 2.9.7`, `4.5 SP2 > 4.5 SP1 > 4.5`, `11.001 < 11.002`.
Ranges follow the `vers` specification (equal and not-equal decide alone;
the rest sorted, a first `<`, a last `>`, and each `>`… `<` pair are
intervals) and the free forms vendors write (`< V3.2`, `<= 2.9 SP1`, `All
versions < V3.0`, `V2.0 - V2.5`, `before V3.2`, `V1.1 and later`).

A match is **suggested**; a person **confirms** or **dismisses** it (with a
note). Matching runs again on every import, sync and change of an asset:
a suggestion that no longer matches (the firmware was updated) goes, a
confirmed or dismissed match stays.

### Exposure

For a vulnerability on an asset, 0–100:

    CVSS × 10 × C × K × Z × R  (at most 100)

| Factor | Value |
|---|---|
| CVSS | v4 when given, else v3; 5 when the advisory gives none |
| C (criticality) | 0.5 + 0.125 × (criticality − 1): 0.5 … 1 |
| K (KEV) | 1.5 for a known exploited vulnerability, else 1 |
| Z (zone) | 0.85 + 0.1 × the zone's SL-T: 0.95 … 1.25 (a zone that needs more protection weighs more); 1 without a zone |
| R (reachability) | 0.7 for a zone with no conduit and no flow from another zone; 1 through conduits (or without a zone); 1.25 when flows from another zone reach it outside the conduits |

An asset's exposure is that of its highest CVSS among its vulnerabilities
not dismissed (KEV when any is); a zone's is its highest asset's.

### Remediation actions

A **confirmed** vulnerability becomes a remediation action of the
Assessment module's table (`remediation_actions`, `source = vulnerability`,
the match in `ot_match_id`): one per match (asking again finds it), titled
with the CVE and the asset, described with the advisory, the CVSS, KEV, the
product and the remediations; due in 30 days for a known exploited or
critical one, 90 for a high one, 365 otherwise; risk = exposure / 20 (the
0–5 scale of the assessments' gaps). They are listed with the assessment's
actions (Sicurezza OT › Azioni di rientro), where owners move them.

## Zones and conduits (IEC 62443-3-2)

A **zone**: name, description, **SL-T** 1–4, site and area, its assets, its
box on the diagram. A **conduit** connects two zones: name, **direction**
(A → B, B → A, both: who may open connections), **rules** — service, port,
transport, any part empty meaning any; no rule: any traffic — the asset
that **enforces** it (a firewall), its own SL-T, a description.

The **diagram** (Zone e condotti): zones as boxes holding their assets,
conduits as lines with arrows for their direction, flows between zones
without a conduit as red dashed lines, red borders for zones and conduits
with non-conformant flows, a red dot on assets with vulnerabilities. A
writer drags an asset into another zone (or out to the tray of assets
without a zone; from the tray into a zone), moves and resizes zones, asks
for an **automatic layout** (zones joined by conduits next to each other,
boxes sized for their assets); the layout is saved when a drag ends. The
diagram exports to **SVG** and **PNG** with the colours of the theme on
screen (light or dark).

### Conformance

Each flow of the Zeek logs between two assets of **two different zones** is
checked against the conduits between those zones:

| Finding | When |
|---|---|
| `no_conduit` | no conduit joins the two zones |
| `direction` | conduits join them, none in the flow's direction (the client's zone towards the server's) |
| `protocol_not_allowed` | a conduit in that direction exists, none of whose rules allow the flow's service, port and transport |

Inside a zone everything may talk; an address with no asset, or an asset
with no zone, is not placed yet and is not checked. The findings are listed
and drawn on the diagram; they feed the exposure's reachability.

### The assessments' zones

An assessment's zone can **refer** to an inventory zone (`zone_ref`): picked
from the inventory's zones when the assessment is created (name, SL-T and
reference), or linked afterwards from the zone's panel. The assessment keeps
its own zone list — an organization with no inventory (a consultancy-only
one) works as before. The **SL-T flows only by an explicit action**, either
way: *SL-T → assessment* copies the inventory zone's into the assessment's
zone (not once the assessment is signed off), *Usa SL-T dell'assessment*
copies the assessment's into the inventory's. A zone deleted from the
inventory loses its references from the assessments in progress; a signed-off
assessment keeps its snapshot as it was.

## Reports

Through the report registry ([REPORTS.md](REPORTS.md)), with `params
{"assessment_id": n, "limit": n, "brief": bool}` (with an assessment: the
inventory zones its zones refer to; without, or when none does, the whole
inventory):

| Section | What |
|---|---|
| `ot_asset_inventory` | tiles (assets, without a zone, out of support, values to check), the roles, the table of assets |
| `ot_vulnerabilities_by_zone` | per zone: SL-T, assets, confirmed and to check, critical, high, KEV, highest exposure (table and chart); the vulnerabilities by exposure with their remediation |
| `ot_zones_conduits` | the **diagram** (drawn in the PDF), the conduits, the non-conformant flows |

The template **`ot-security-inventory`** puts the three together (landscape,
organization's name and logo); `GET /api/ot-assets/report.pdf?lang=&format=`
downloads it, `POST /api/ot-assets/report` keeps it in the report archive
with a signed link. The assessment's **technical report**
(`assessment-technical`) carries the three sections before its annexes.

## API

`/api/ot-assets` (`RequireModule(ot_assets)`) and `/api/ot-zones`
(`RequireModule(ot_zones)`), both with `RequireAuth` and the assessments'
organization context. Writes need a writer (above); everybody in the
organization reads.

| Method | Path | What |
|---|---|---|
| GET | `/ot-assets/me` | writer in the organization |
| GET | `/ot-assets/options` | sites, areas, gateways, maintenance assets, machines, zones, people, roles (for the pickers) |
| GET / POST | `/ot-assets` | list (`q`, `role`, `zone_id`, `no_zone`, `lifecycle`, `source`, `site_id`, `min_criticality`, `vulnerable`, `pending`, `limit`, `offset`), create |
| GET / PUT / DELETE | `/ot-assets/:id` | the asset with sources, files, flows, vulnerabilities; change (the fields given are locked); delete |
| POST | `/ot-assets/:id/resolve` | `{field, source, action: accept|dismiss|unlock}` |
| POST / GET / DELETE | `/ot-assets/:id/files[/:fid]` | photos and documents |
| GET | `/ot-assets/export.csv` | the list as CSV (`;` in Italian) |
| POST | `/ot-assets/sync` | what OpenEdge knows, then the matching |
| POST | `/ot-assets/import/preview` | multipart `file`, or `{filename, content}`: headers, first rows, suggested mapping |
| POST | `/ot-assets/import/:iid/commit` | `{mapping: {"0": "name", …}, overwrite_locked}` |
| POST | `/ot-assets/import/zeek` | multipart `files` (or `{files: [{filename, content}]}`), `include_public` |
| GET | `/ot-assets/imports`, `/ot-assets/flows` | imports; flows (`asset_id`, `zone_id`, `service`) |
| GET / PUT / POST | `/ot-assets/identify[/:gateway_id[/run]]` | the gateways' identify step: list, `{enabled, interval_hours}`, ask now (429 within the minute, 400 while it is off) |
| GET / POST / GET / DELETE | `/ot-assets/advisories[/:aid]` | advisories; import (multipart `files`, `{filename, content}` or the CSAF document as body) |
| GET / POST / PUT / DELETE / POST | `/ot-assets/feeds[/:fid[/fetch]]` | URLs (off until switched on), fetch now |
| GET | `/ot-assets/vulnerabilities` | matches (`status`, `asset_id`, `zone_id`, `advisory_id`, `min_confidence`, `kev`) |
| POST | `/ot-assets/vulnerabilities/match` | match again |
| PUT | `/ot-assets/vulnerabilities/:mid` | `{status: confirmed|dismissed|suggested, note}` |
| POST | `/ot-assets/vulnerabilities/:mid/action` | `{owner_id, due_at}` → the remediation action |
| GET / POST | `/ot-assets/report.pdf`, `/ot-assets/report` | the report |
| GET / POST / GET / PUT / DELETE | `/ot-zones[/:id]` | zones |
| POST | `/ot-zones/assets` | `{asset_ids, zone_id}` (0: no zone) |
| GET / POST / PUT / DELETE | `/ot-zones/conduits[/:cid]` | conduits |
| GET / PUT | `/ot-zones/diagram`, `/ot-zones/layout` | the diagram; `{zones: {id: {x, y, w, h}}}` |
| GET | `/ot-zones/findings` | the conformance |
| GET | `/ot-zones/assessment-zones` | the assessments' zones and their references |
| POST | `/ot-zones/:id/link`, `/ot-zones/:id/sync-sl` | `{assessment_zone_id, unlink}`; `{assessment_zone_id, direction: to_assessment|from_assessment}` |

## CLI and MCP

```bash
openedge ot sync
openedge ot import inventario.xlsx --map "Tipo=role" [--overwrite] [--dry-run]
openedge ot zeek conn.log modbus.log cip_identity.log [--include-public]
openedge ot assets --role plc --vulnerable | asset 12
openedge ot advisories ssa-123456.json icsa-26-001-01.json   # or no file: the list
openedge ot vulns --status suggested --kev | confirm 41 --note "verificato" | dismiss 42 | action 41 --owner 7
openedge ot identify | identify 3 --on --run
openedge ot zones | zone-create --name "Cella robot" --sl 2 | zone-assets 4 12 13
openedge ot conduits | conduit-create --a 1 --b 4 --direction a_to_b --rule s7comm:102/tcp --rule https
openedge ot findings
openedge ot report --lang en -o inventory.pdf | export -o assets.csv
```

MCP tools: `list_ot_assets`, `sync_ot_assets`, `import_ot_assets` (CSV
text, preview then commit with the agent's mapping), `import_zeek_logs`,
`import_csaf_advisories`, `list_ot_vulnerabilities`,
`decide_ot_vulnerability`, `create_vulnerability_action`, `list_ot_zones`,
`save_ot_zone`, `save_ot_conduit`, `check_ot_conformance`,
`identify_ot_gateway`, `export_ot_inventory_report`.

## Limits

- **Matching** is as good as the inventory: an asset without vendor or
  without a product identity is not matched; a firmware unknown gives
  suggestions of lower confidence; vendors' version schemes that compare
  neither as numbers nor as words (dates, build hashes) are "not
  comparable" and left to a person. CPE matching compares vendor and
  product, not the CPE's other parts. CSAF `product_version_range` in
  forms other than `vers:` and the free forms above is kept as text and not
  used for matching.
- **Feeds**: one document, a ROLIE feed (50 newest), an `index.txt` (50
  last lines) or the KEV catalog; the provider metadata (`provider-metadata.json`)
  and the signatures of CSAF documents (`.asc`) are not read.
- **Identify**: one data unit per S7 list (enough for 0x0011 and 0x001C);
  BACnet: at most 200 devices per run; Modbus RTU, KNX, M-Bus, IEC 104 and
  DNP3 have no identify step; drivers write their reads to the database
  (an edge box that cannot reach it records nothing).
- **Zeek**: the logs are read as uploaded (no rotation handling across
  imports beyond adding the counts); flows are kept between plant
  addresses only (unless public addresses are included); service
  detection relies on Zeek's analyzers and on well-known ports.
- **Conformance** checks flows between zoned assets; it does not
  understand NAT, VLANs or routes: a firewall in between is the conduit's
  `enforced_by`, not a device the flows pass through.
- **Exposure** is a ranking aid with the factors above, not a risk
  assessment (no likelihood, no business impact beyond criticality).
- The diagram is drawn for tens of zones and hundreds of assets; a zone
  with more assets than its box holds shows "+N".

## Tests

- `internal/otassets` (unit): versions and ranges (vers and free forms),
  CSAF parsing on Siemens-, Schneider- and CISA-shaped samples (products by
  branch, by full name with the range in the name, relationships, CPE, KEV
  by threat and reference, CVSS v3/v4), matching (order number, alias,
  CPE, fixed versions, out of range, unknown firmware, other vendor,
  decommissioned), Zeek parsing (TSV conn.log with MACs, rejected
  connections, JSON cip_identity and bacnet_discovery, protocol logs,
  public and broadcast addresses left out, flows), merge rules and asset
  matching, CSV/XLSX mapping, conformance, exposure.
- `internal/otassets` (Postgres, `OPENEDGE_TEST_DSN`): the migration next to
  another block's remediation source, sync from gateways, BACnet devices,
  EtherNet/IP upload and identity reads, a person's edit kept against
  discovery and CSV with pending values, CSV preview and commit with zones,
  Zeek import with flows, advisories matched, confirmed, turned into one
  remediation action, re-imported with the decision kept, a suggestion gone
  after a firmware update, zones, conduits and findings, layout, the link to
  an assessment's zone and SL-T both ways (refused when signed off), the PDF
  in both languages with the diagram, the technical template, another
  organization and a reader kept out, the identify settings (off by
  default, once a minute, due by interval).
- `internal/s7`: SZL 0x0011 and 0x001C answers; `internal/otident`: Modbus
  device identification answers, the once-a-minute rule.
- `services/cli`: the tools listed, the CSV import through MCP (preview,
  then commit with the agent's mapping), conduit rules and mappings.
- `services/web-ui`: rules, layout without overlap, border-to-border lines,
  connected ordering (`src/lib/otAssets.test.ts`).
- `test/acceptance/ot_assets.sh` (sourced by `run.sh`): sync from the run's
  gateways, the identify step from plcsim's S7 CPU (SZL) and the BACnet
  simulator's device object, a CSV with a person's value kept, Zeek logs
  with flows, a CSAF advisory matched to the CPU, confirmed and turned into
  a remediation action, a zone/conduit violation found, the report, the CLI
  and MCP, the assessor assigned to the organization writing and the
  customer's user reading, another organization kept out, the module off.
