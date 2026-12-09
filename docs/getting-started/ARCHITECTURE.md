# Architecture

OpenEdge is a set of small services around one MQTT broker and one
PostgreSQL database. Drivers read the field devices and publish every value
on the **Unified Namespace**; the rest of the platform consumes the namespace.

```mermaid
flowchart LR
    subgraph field["Field"]
        DEV["PLCs, RTUs, meters,<br/>BMS controllers, UPS"]
        SPAN["SPAN / mirror port"]
    end

    subgraph edge["Edge (plant PC or the server itself)"]
        DM["driver-manager<br/>starts the drivers, OTA, heartbeat"]
        DRV["drivers<br/>Modbus · S7 · OPC UA · MQTT · BACnet · KNX<br/>M-Bus · wM-Bus · SNMP · EtherNet/IP<br/>IEC 104 · DNP3 · LoRaWAN · Redis"]
        OTS["ot-sensor<br/>passive OT monitoring (optional)"]
        DM --> DRV
    end

    subgraph core["OpenEdge server"]
        MQ[("Mosquitto<br/>DynSec, one login per organization")]
        API["core-api<br/>REST · WebSocket · i3X · OAuth<br/>alarms, MES, modules"]
        HIS["engine-historian<br/>history · calculated tags · rules"]
        PG[("PostgreSQL + TimescaleDB")]
        RD[("Redis<br/>live values, cache")]
        FC["forecaster<br/>(optional)"]
        UI["web-ui<br/>React PWA"]
    end

    CLI["openedge CLI<br/>MCP server (275 tools)"]
    EXT["ERP · SAP · SIEM · webhooks<br/>InfluxDB · Slack/Teams · e-mail"]

    DEV <--> DRV
    SPAN --> OTS
    DRV -- "uns/{org}/{site}/{area}/{line}/{machine}/{measure}<br/>+ Sparkplug B" --> MQ
    MQ -- "cmd/write (audited setpoints)" --> DRV
    MQ --> API
    MQ --> HIS
    HIS --> PG
    API --> PG
    API --> RD
    API --> FC
    OTS -- "HTTPS, own token" --> API
    UI --> API
    CLI --> API
    API --> EXT
```

## Data flow

1. A **driver** polls its device (or receives its events), applies the
   engineering-unit scaling and publishes each value, retained, on its topic
   of the Unified Namespace: `uns/{org}/{site}/{area}/{line}/{machine}/{measure}`
   ([ADR 0001](../adr/0001-unified-namespace.md)). The same values go out as
   Sparkplug B, one edge node per gateway ([ADR 0002](../adr/0002-sparkplug-on-every-driver.md)).
2. **engine-historian** writes the history (TimescaleDB hypertables and
   continuous aggregates), evaluates the calculated tags and the rules
   ([CALCULATED_TAGS.md](../modules/CALCULATED_TAGS.md)).
3. **core-api** keeps the live values in Redis, pushes them to the browsers
   over WebSocket, runs the alarm workflow, OEE, MES, energy and the other
   modules, and serves the REST API, i3X and the OAuth server for the MCP
   clients.
4. A write (from the UI, the API, i3X, MQTT `…/_set`, the CLI or a rule) is
   checked, scaled, audited and handed to the tag's driver on
   `cmd/write/{gateway}`.

## Multi-tenancy

Every query is scoped by organization (`org_id`), taken from the JWT and never
from a header the client controls. Each organization has its own MQTT login,
confined by the broker's ACLs to its own `uns/{org_id}/#` tree. A global
administrator (role `admin`, no organization) manages the organizations; each
organization's administrators manage their users and plant. See
[ROLES_AND_ONBOARDING.md](ROLES_AND_ONBOARDING.md).

## Unified Namespace

Every value lives on one MQTT tree, retained, so a client that connects reads
the whole plant's current state at once. Next to the values: `…/_meta` (unit,
limits, type), `…/{machine}/_meta`, `…/{machine}/_events/alarm` and
`…/{measure}/_set` for the logins allowed to write. A machine also publishes
its state (`…/_state`), its OEE (`…/_oee`), its current production order
(`…/_order`, [MES.md](../modules/MES.md)), the batch running on it (`…/_batch`,
[BATCH.md](../modules/BATCH.md)), its HVAC faults (`…/_faults`,
[BUILDINGS.md](../modules/BUILDINGS.md)) and its work orders; an area its shift.
The **Unified Namespace** page of the web UI browses the tree with live
values (`openedge uns tree`, MCP `browse_uns`).

## Repository layout

```
services/      core-api, engine-historian, driver-manager, driver-* (14 protocols),
               cli (CLI + MCP server), forecaster, ot-sensor, web-ui
internal/      shared Go packages: handlers, db (all migrations), topics, uns, alarms,
               calc, mes, energy, otassets, compliance, …
migrations/    base schema for a NEW database (see migrations/README.md)
docs/          this documentation
deploy/        VPS cloud-init, Coolify Traefik config, HA scripts
monitoring/    Prometheus, Alertmanager, Grafana, Loki, Promtail (profile "monitoring")
mosquitto/ postgres/ caddy/   service configuration
scripts/       backup/restore, update, preflight, dependency gates, demo seed
windows/       Windows service, kiosk and management menu
systemd/       Linux service unit
test/          acceptance (real drivers + simulators), e2e, config, load, HA, upgrade
site/          the public landing page
.claude/skills/, plugins/, .claude-plugin/   AI agent skills and the Claude Code plugin
docker-compose*.yml   base stack and the VPS, Coolify, GHCR, HA and serial overlays
```
