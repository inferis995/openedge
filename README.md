<div align="center">

<img src="docs/img/logo.webp" alt="OpenEdge" width="320"/>

**The open industrial platform for plants and buildings: SCADA, historian, MES, energy, BMS and OT security on one Unified Namespace.**

[![CI](https://github.com/inferis995/openedge/actions/workflows/ci.yml/badge.svg)](https://github.com/inferis995/openedge/actions/workflows/ci.yml)
[![Security](https://github.com/inferis995/openedge/actions/workflows/security.yml/badge.svg)](https://github.com/inferis995/openedge/actions/workflows/security.yml)
[![Release](https://img.shields.io/github/v/release/inferis995/openedge?sort=semver)](https://github.com/inferis995/openedge/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

[Website](https://openedge-landing.vercel.app) · [Documentation](docs/README.md) · [Quick start](docs/getting-started/QUICKSTART.md) · [Changelog](CHANGELOG.md)

<img src="docs/img/screenshots/01-dashboard.webp" alt="OpenEdge dashboard: plant OEE, machines, alarms and the current shift" width="900"/>

</div>

## What it is

OpenEdge connects to the machines of a plant or a building, keeps their
history and turns it into the screens, alarms, reports and workflows that the
people running it need. It is multi-tenant from the ground up, so a system
integrator can run one server for many customers, or install it on a single
PC on the factory floor.

- **IIoT and SCADA**: 14 protocol drivers, a Unified Namespace on MQTT with
  Sparkplug B, synoptics with HTML widgets, trends, an ISA-18.2 alarm console,
  a mobile app with push notifications.
- **MES**: production orders, routings, an operator panel, downtime, OEE, SPC,
  lot genealogy, ISA-88 batches, finite-capacity scheduling, ERP and SAP
  connectors.
- **Buildings and energy**: BACnet and KNX, HVAC fault detection, ISO 50001
  energy management, utilities and airports.
- **OT security and compliance**: NIS2 / IEC 62443 assessments, OT asset
  inventory with zones and conduits, a passive IDS, NIS2 incident handling,
  SIEM export, 21 CFR Part 11 audit trail and e-signatures.
- **AI-ready**: a CLI that is also an MCP server with 275 tools, so an agent
  can read the plant, and build it, through the same API and permissions as a
  person.

## Architecture

```mermaid
flowchart LR
    DEV["PLCs · meters · BMS · RTUs"] <--> DRV["drivers<br/>(driver-manager)"]
    DRV -- "UNS + Sparkplug B" --> MQ[("MQTT broker<br/>one login per tenant")]
    MQ --> API["core-api"]
    MQ --> HIS["engine-historian<br/>history · calc · rules"]
    HIS --> PG[("PostgreSQL<br/>TimescaleDB")]
    API --> PG
    API --> RD[("Redis")]
    UI["web-ui (PWA)"] --> API
    CLI["CLI / MCP server"] --> API
    OTS["ot-sensor (passive)"] --> API
```

Values travel on one tree, `uns/{org}/{site}/{area}/{line}/{machine}/{measure}`,
retained, so every consumer sees the whole plant's state at once. Details:
[docs/getting-started/ARCHITECTURE.md](docs/getting-started/ARCHITECTURE.md).

## Module packs

The core (plant model, drivers, alarms, historian, trends, synoptics, reports,
users, integrations) is always on; the vertical packs are switched on per
organization ([module catalog](docs/reference/MODULES.md)).

| Pack | What it adds |
|---|---|
| **Produzione / MES** | [Orders, downtime, SPC, traceability](docs/modules/MES.md) · [scheduling](docs/modules/SCHEDULING.md) · [batch ISA-88](docs/modules/BATCH.md) · [labor](docs/modules/LABOR.md) · [CMMS](docs/modules/CMMS.md) · [GS1](docs/modules/GS1.md) |
| **Qualità** | [Non-conformities and CAPA](docs/modules/QUALITY_NC.md), SPC, lot genealogy |
| **Edifici / BMS** | [HVAC fault detection](docs/modules/BUILDINGS.md), BACnet schedules and equipment |
| **Energia** | [ISO 50001: meters, tariffs, EnPIs, CO₂, peaks](docs/modules/ENERGY.md) |
| **Utility** | [Telecontrol, water networks, renewables](docs/modules/UTILITY.md) |
| **Aeroporti** | [AODB, gate HVAC, PCA and 400 Hz chargeback](docs/modules/AIRPORT.md) |
| **Analisi avanzata** | [Tag forecasts and machine health](docs/modules/FORECASTING.md) |
| **Compliance** | [Audit trail, e-signatures, retention, HACCP](docs/modules/COMPLIANCE.md) |
| **Sicurezza OT e NIS2** | [Assessment](docs/modules/ASSESSMENT.md) · [assets and zones](docs/modules/OT_ASSETS.md) · [IDS](docs/modules/OT_IDS.md) · [risk](docs/modules/OT_RISK.md) · [incidents](docs/modules/NIS2_INCIDENTS.md) · [SIEM](docs/modules/SIEM.md) |

Drivers: Modbus TCP/RTU, Siemens S7, OPC UA, MQTT, Redis, LoRaWAN, BACnet/IP,
KNX/IP, M-Bus, wireless M-Bus, SNMP, EtherNet/IP, IEC 60870-5-104, DNP3
([docs/drivers](docs/drivers/DRIVERS.md)). The full feature list is in
[docs/reference/FEATURES.md](docs/reference/FEATURES.md).

## Screenshots

<table>
  <tr>
    <td><img src="docs/img/screenshots/02-synoptic.webp" alt="Synoptic with native and HTML widgets"/><br/><sub>Synoptic with an HTML widget</sub></td>
    <td><img src="docs/img/screenshots/03-alarms.webp" alt="ISA-18.2 alarm console"/><br/><sub>Alarm console (ISA-18.2)</sub></td>
  </tr>
  <tr>
    <td><img src="docs/img/screenshots/06-scheduling.webp" alt="Production scheduling Gantt"/><br/><sub>Finite-capacity scheduling</sub></td>
    <td><img src="docs/img/screenshots/07-operator-panel.webp" alt="Operator panel on a tablet"/><br/><sub>Operator panel (tablet)</sub></td>
  </tr>
  <tr>
    <td><img src="docs/img/screenshots/10-energy.webp" alt="Energy dashboard"/><br/><sub>Energy (ISO 50001)</sub></td>
    <td><img src="docs/img/screenshots/12-ot-assessment.webp" alt="NIS2 assessment with scores per domain"/><br/><sub>NIS2 / IEC 62443 assessment</sub></td>
  </tr>
  <tr>
    <td><img src="docs/img/screenshots/11-hvac-fdd.webp" alt="HVAC faults sorted by energy cost"/><br/><sub>HVAC fault detection</sub></td>
    <td><img src="docs/img/screenshots/15-dashboard-dark.webp" alt="Dashboard in dark theme"/><br/><sub>Dark theme</sub></td>
  </tr>
</table>

More in [docs/img/screenshots](docs/img/screenshots/). They show the demo
plant that [`scripts/demo`](scripts/demo/README.md) creates.

## Quick start

**On-prem** (a Linux PC with Docker; Windows: [`windows/`](windows/README.md)):

```bash
git clone https://github.com/inferis995/openedge.git && cd openedge
make start                 # builds and starts the stack
make onprem-tls            # optional: HTTPS with Caddy's internal CA
sudo make install-service  # optional: start at boot (systemd)
```

Open http://localhost:3000.

> [!WARNING]
> The first administrator is `admin` / `admin123` unless you set
> `OPENEDGE_INITIAL_ADMIN_PASSWORD` in `.env` before the first start.
> Change it at the first sign-in.

**VPS or Coolify** (HTTPS with Let's Encrypt, MQTT over TLS on 8883):

```bash
make vps-up                # docker-compose.yml + docker-compose.vps.yml, Traefik
```

On Coolify: New Resource → Docker Compose → `docker-compose.coolify.yml`.
Everything else (ports, environment, monitoring, high availability, backups)
is in [docs/deploy/DEPLOYMENT.md](docs/deploy/DEPLOYMENT.md).

## Security

OpenEdge can write to PLCs, so it is built to be strict: tenant isolation on
every query and on the broker, MFA and SSO, account lockout, per-user
permissions, an audited write path, an outbound-connection policy against
SSRF, signed release images with SBOM and provenance, dependency gates in CI.
Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## Contributing

Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md) and the
[Code of Conduct](CODE_OF_CONDUCT.md).

## License

[MIT](LICENSE)
