# Write acceptance

`run.sh` checks, on the device, that a value written through every way the
product offers reaches a PLC, and that what must be refused is refused:

- REST API, i3X, CLI (`openedge tags write`), MCP (`write_tag_value`),
  MQTT `sys/write/{org}/…` and the legacy `cmd/…` topic;
- Modbus TCP (INT, bit in a register, DINT, REAL, coil), S7 (INT, REAL,
  DINT, bit) and OPC UA over SignAndEncrypt/Basic256Sha256 with a user
  login (Int32, Boolean, Double);
- engineering-unit scaling, out-of-range and wrong-type values, a LoRaWAN
  gateway (409), the write-tags permission, the MQTT write setting, commands
  without a timestamp, the audit log, and reconnecting after the PLCs restart.

The real `core-api` and the Modbus, S7 and OPC UA drivers run as processes
against Postgres, Redis and Mosquitto. `plcsim` stands in for the PLCs and
reports what each holds (`GET /state`). Its Modbus (simonvetter/modbus) and
OPC UA (gopcua) servers are independent implementations; its S7 server is
ours, so for S7 the run proves the path and the byte encoding, not
compatibility with a Siemens CPU — that still needs a real one.

```bash
PGUSER=test PGPASSWORD=test test/acceptance/run.sh
```

It also checks the scheduled reports (`docs/modules/REPORTS.md`): `smtpsink.py` is a
test SMTP server that keeps each message, `reportmail.py` reads one back (the
Excel cells, the PDF's text with pypdf, the download links), and the run
checks that a daily report scheduled for the next minute arrives with numbers
equal to the day's history, that signed links work and expire, and that
another organization sees none of it. pypdf goes in the same Python as
bacpypes3 (`OPENEDGE_BACNET_PYTHON`).

CI runs it in the `Write Acceptance` job. TimescaleDB is not needed:
`plain_schema.py` drops the historian's hypertables and aggregates from the
base schema.

It also checks the Energia pack (`docs/modules/ENERGY.md`): `metersim.py` publishes
the readings of simulated meters on their Unified Namespace topics, each
with its own timestamp (a day of quarter hours of a main counter, two line
counters and an HVAC power; 90 days of a counter and an outdoor
temperature; a live power for the peak alarm), the real historian stores
them, and metersim works out on its own what the pack must find — quarter
hours, ARERA bands with Italian holidays and Easter Monday, prices. The run
checks the tree's balance, the bands and the costs to the cent, a baseline
finding a 10 % saving between 9 and 11 %, the peak alarm raised before the
quarter's average reaches the threshold, the monthly report by email, and
another organization kept out (and switched off). metersim needs
paho-mqtt, which the Sparkplug B host's Python already has.

It also checks the advanced buildings (`buildings.sh`, docs/modules/BUILDINGS.md,
docs/modules/RESOURCES.md, docs/modules/CMMS.md): `bldsim.py` is a BACnet device (BACpypes3)
with an air handling unit run by a model, two bays that are booked with their
climate command and their air and power supplies, a lighting circuit and a
conveyor line. The FDD rules of the unit, scaled down in time, stay quiet in
normal operation and find each of five injected faults (and nothing else),
with cost, alarm and namespace events; the filter fault's work order is
carried out by an operator through the mobile API (checklist, part, hours,
photo, completion). The bookings of another system's CSV, read with its own
column names, switch each bay on within its lead time and off after its
window through audited BACnet writes at the gateway's priority, with a late
booking, a cancelled one, an override by hand that expires and a bay whose
command needs a signature; air and power are charged to the booking and the
customer that had the bay, with the savings and the KPIs; a booking is saved
by hand (an overlap told), changed and cancelled, others are pushed with an
API key. A fault of the lighting circuit, a special system of the kind
"other", is an alarm; the three reports, CLI, MCP, the modules switched off
and another organization kept out.

It also checks ISA-88 batch control (`batch.sh`, docs/modules/BATCH.md), after the
Compliance pack: plcsim's reactor (holding registers 120–124: temperature
setpoint, agitator speed, heating command, a temperature that rises to the
setpoint while heating, a done flag; `POST /unit?refuse=1` makes it refuse
its setpoint) is a unit of an equipment class. A master recipe is written,
compared and approved with the QA manager's signature (the author refused),
a batch runs end to end with the formula's values read back from the PLC, a
confirmation out of limits, materials and lots, hold and restart (the safe
value written, the timer stopped), completion, the order and the genealogy,
the release signed once the deviations are closed, the record's chain and its
PDF; a second batch is held by the refused setpoint and aborted, its record
altered behind the database's back is found; the namespace, CLI, MCP, the
module off and another organization kept out.

It also checks the OT security assessments (`assessment.sh`,
docs/modules/ASSESSMENT.md), last: a consultant with the assessor role and no
organization, assigned to the acceptance organization and kept out of
everything else there and of the rival; an assessment with NIS2, IEC
62443-3-3 (two zones at SL 2 and 3) and the quick check; answers from a CSV
through the CLI and per zone through MCP; a photo with its SHA-256, HTML
refused, an upload retried once stored once; the customer's operator reading
and commenting but not answering; compliance, SL-A and gaps by risk; review,
the sign-off refused without an electronic signature and from MCP, then
signed, the snapshot's hash in the audit chain and nothing changing
afterwards; the PDFs' sections in Italian and English, CSV, Excel and JSON;
a re-assessment with its delta and its snapshot chained to the first, a
snapshot changed behind the database found; remediation actions closed by
their owner; another organization kept out and the module switched off.

It also checks the NIS2 incidents and the SIEM export (`nis2.sh`,
docs/modules/NIS2_INCIDENTS.md, docs/modules/SIEM.md), after the assessments: a user of the
organization made security officer and contact of its incident team sets
the identity the notifications carry; the operator opens an incident from an
alarm of the console (once; the rival cannot); with awareness 23 h 10 min
ago the early warning is 50 minutes away and the officer gets one e-mail
warning through the test SMTP relay (the 1 h threshold, not also the 6 h
one); the deadlines (24 h, 72 h, a provisional final report), the
significance decision, the drafts in Italian and English with what is
missing, the notification's PDF read with pypdf; MCP reads a draft, drops an
agent's significance decision and cannot record a submission; the officer
records the submitted early warning with its protocol — its hash in the
audit chain, the report append-only, awareness and deletion locked, the PDF
of what was sent, a change behind the database found; an action closed by
the operator; the CLI's deadlines; a drill out of the KPIs; the consultant
assigned as assessor kept out until in the team, then reading only; the
rival kept out. `siemsink.py` plays a syslog TCP listener (octet counting)
and an HTTP sink that answers 503 while a file exists: a failed sign-in, a
write to a PLC and an incident change arrive in CEF (configuration changes
filtered out), the events wait while the sink is down and arrive once each
after it comes back, the test button, the rival seeing none of the
destinations, both modules switched off for it.
Then the OT asset inventory (`ot_assets.sh`, docs/modules/OT_ASSETS.md): the
consultant assigned again writes, the customer's operator reads; the run's
gateways synced into the inventory (one device at 127.0.0.1 with its Modbus,
S7 and OPC UA, the BACnet device an asset of its own, no credential copied);
the drivers' identify step off by default, then plcsim's S7 CPU giving its
order number, firmware and serial (SZL) and the BACnet simulator its vendor
and model, a second request within the minute refused; a CSV mapped by its
Italian headers that leaves a person's name and criticality alone (its values
wait) and makes two zones; Zeek logs (TSV and JSON) with a CIP identity, the
flows and an Internet address left out; a CSAF advisory matched to the CPU
(order number, firmware in range, KEV), confirmed by the consultant only and
made one remediation action; assets put in zones, the flows across them
findings until a conduit allowing S7 only leaves HTTP alone as a finding;
an assessment taking its zone from the inventory and the SL-T going to it on
request; the PDF report, the CLI and MCP; the rival kept out and the modules
switched off.

Last, the passive IDS and the risk assessment (`ot_ids_risk.sh`,
docs/modules/OT_IDS.md, docs/modules/OT_RISK.md): the consultant registers a sensor and sees
its token once; `pcapgen` writes a cell's traffic with gopacket and the real
`ot-sensor` binary reads it once and ships it to core-api (plain HTTP allowed
for the bench only); a wrong token refused; the first batch learned with
nothing detected and the hosts in the inventory (an LLDP switch); after the
learning period an EWS stopping the PLC over S7 is a critical detection with
its alarm in `alarm_events`, a scan and a new device detected; the operator
reads and does not act, the rival does not see; accepted as expected
behavior the alarm clears and the same stop is quiet; a risk of the cell from
the threat catalog, a countermeasure lowering the residual, the SL-T
suggestion, a treatment action, acceptance refused to an agent, the PDF; the
CLI and MCP; the IDS switched off refusing the sensor's batches.

It also checks the custom fields (`customfields.sh`, docs/modules/CUSTOM_FIELDS.md),
right after the MES: fields defined on orders and lots through the API (a
required job number with its format, a choice with a default, a mould locked
once the order runs, a cost only administrators see), orders created through
the API and through the ERP's CSV with columns mapped to custom fields, the
values refused with their codes, the operator's view and rights, filters,
sort and search of the list, `…/_order` on the namespace with the fields
everybody sees (and again after a change), the confirmation carrying a field
back to the ERP, CSV export and import line by line, a PDF report with
custom columns, the CLI and MCP, a field deleted and restored with its
values, and another organization seeing none of it.

It also checks an account limited to an area (`plant_scope.sh`,
docs/getting-started/ROLES_AND_ONBOARDING.md): two areas of the same site
with a gateway, tags and a machine each, and an administrator limited to the
first. It sees and writes its own area only, and naming the other in a way
that does not look like it is refused too: a number in base 16, a body with
another `Content-Type`, a word and a number, a scene, a condition that reads a
tag by name, a machine by its path, an alarm among the targets of an action.
