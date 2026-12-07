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

It also checks the scheduled reports (`docs/REPORTS.md`): `smtpsink.py` is a
test SMTP server that keeps each message, `reportmail.py` reads one back (the
Excel cells, the PDF's text with pypdf, the download links), and the run
checks that a daily report scheduled for the next minute arrives with numbers
equal to the day's history, that signed links work and expire, and that
another organization sees none of it. pypdf goes in the same Python as
bacpypes3 (`OPENEDGE_BACNET_PYTHON`).

CI runs it in the `Write Acceptance` job. TimescaleDB is not needed:
`plain_schema.py` drops the historian's hypertables and aggregates from the
base schema.

It also checks the Energia pack (`docs/ENERGY.md`): `metersim.py` publishes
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
