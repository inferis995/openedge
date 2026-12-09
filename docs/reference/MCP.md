# MCP server

The same binary speaks [Model Context Protocol](https://modelcontextprotocol.io),
so Claude Code — or any MCP client — can read plant data and act on it.
**Two hundred and seventy-five tools**, covering tags, alarms (console by state, acknowledgement, shelving, KPIs, on-call), gateways, sites, areas, synoptics and HTML
widgets, equipment templates (a unit's synoptic drawn from its points), fleet, LoRaWAN,
BACnet (scan, import, alarms, commands, schedules and calendars, trend logs), KNX (ETS import, bus monitor), M-Bus (meter scan and import), SNMP (walk, import, traps), EtherNet/IP (tag list upload and import), wireless M-Bus (meters, keys, import), IEC 104 and DNP3 (interrogation, points, import), the Utility pack (remote sites, water districts and night flow, PV performance, SunSpec), HVAC fault detection, the airport (flights, gate HVAC, PCA and 400 Hz chargeback, KPIs), work orders and maintenance KPIs, OEE and losses, production orders, production plans (run, read, move, publish, live status), downtime, SPC and lot traces, non-conformities and CAPA, OT security assessments (NIS2, IEC 62443: frameworks, bulk answers, scores and gaps, reports, remediation actions — the MCP server never signs them off), NIS2 incidents (record, deadlines, drafts of the notifications, significance answers, actions, KPIs — the MCP server never records a submission nor decides significance), SIEM destinations and their health, the OT asset inventory (sync, CSV and Zeek imports, CSAF advisories, vulnerabilities to confirm, remediation actions, zones, conduits and conformance, the identify step), the passive IDS (detections to acknowledge or accept as expected behavior, the baseline) and the OT risk assessment (risks per zone and conduit, threats, heat map and suggested SL-T, treatment actions — the MCP server never accepts a risk), operator labor time, ISA-88 batches (master recipes and their versions, batches, commands, phase confirmations, materials, deviations, the batch record), forecasts and machines, shifts and
maintenance, scheduled reports, energy (meters and balance, EnPIs and baselines, peak forecast, CO₂, tariffs), the Compliance pack (audit chain verification, audit trail, signatures and the actions that need one, HACCP status and deviations, retention, history integrity, access reviews — read-only: the MCP server never signs), calculated tags and rules, the module catalog, and the AI-Ops endpoints.

**Local — stdio.** The client starts the process and talks over its standard
input and output. In Claude Code:

```bash
claude mcp add openedge -- openedge mcp
```

**Remote — Streamable HTTP.** For a client that is not on the same machine:

```bash
openedge mcp --http 127.0.0.1:9090 \
  --auth-server https://your-openedge.com \
  --public-url https://mcp.example.com \
  --allow-origin https://claude.ai
```

Each request carries its own bearer token and is executed as **that** caller —
identity is per request, never process-wide, so one server can serve several
users without any of them inheriting another's access.

Authentication is OAuth 2.1 against core-api: RFC 8414 discovery at
`/.well-known/oauth-authorization-server`, RFC 7591 dynamic client
registration, PKCE (S256) required, refresh-token rotation, and a replay of a
rotated token revoking the whole family. Two scopes:

| Scope | Grants |
|---|---|
| `openedge:read` | every read tool |
| `openedge:write` | writing tag values, acknowledging alarms, creating and deleting objects |

A token without `openedge:write` gets `403 insufficient_scope` on any mutating
request — enforced in the API middleware, not in the tool descriptions, so it
holds however the model is prompted.

`--allow-origin` is empty by default and **any** browser Origin is rejected
until you name one. That is deliberate: an MCP server on localhost with no
Origin check can be driven by any page the user happens to have open.
