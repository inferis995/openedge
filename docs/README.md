# OpenEdge documentation

Start with **Getting started**; each module has its own guide. Some guides are
in Italian, the language of the plants they were first written for.

## Getting started

| | |
|---|---|
| [Quick start](getting-started/QUICKSTART.md) | Run the stack with Docker, sign in, configure |
| [Architecture](getting-started/ARCHITECTURE.md) | Services, data flow, multi-tenancy, Unified Namespace, repository layout |
| [Roles and onboarding](getting-started/ROLES_AND_ONBOARDING.md) | Global admin, org admin, user, assessor; inviting a customer |
| [Troubleshooting](getting-started/TROUBLESHOOTING.md) | The common problems and their fixes |

## Deploy and operate

| | |
|---|---|
| [Deployment](deploy/DEPLOYMENT.md) | On-prem (Linux, Windows), TLS, VPS with Traefik, Coolify, monitoring |
| [High availability](deploy/HIGH_AVAILABILITY.md) | An active/standby pair with streaming replication |
| [Go-live checklist](deploy/GO-LIVE.md) | What to check before a plant goes into production |
| [Operator guide](deploy/ONPREM_OPERATOR_GUIDE.md) | The 10-minute reference for the plant floor |

## Modules

| Pack | Guides |
|---|---|
| Core | [Alarms (ISA-18.2)](modules/ALARMS.md) · [Calculated tags and rules](modules/CALCULATED_TAGS.md) · [Reports](modules/REPORTS.md) · [HTML widgets](modules/HTML_WIDGETS.md) · [Mobile app (PWA)](modules/MOBILE.md) · [Custom fields](modules/CUSTOM_FIELDS.md) |
| Produzione / MES | [MES-lite](modules/MES.md) · [Scheduling](modules/SCHEDULING.md) · [Batch (ISA-88)](modules/BATCH.md) · [Labor time](modules/LABOR.md) · [CMMS](modules/CMMS.md) · [GS1](modules/GS1.md) |
| Qualità | [Non-conformities and CAPA](modules/QUALITY_NC.md) · SPC and traceability in [MES](modules/MES.md) |
| Edifici / BMS | [HVAC fault detection](modules/BUILDINGS.md) |
| Energia | [Energy (ISO 50001)](modules/ENERGY.md) |
| Utility | [Telecontrol, water, renewables](modules/UTILITY.md) |
| Aeroporti | [Airports](modules/AIRPORT.md) |
| Analisi avanzata | [Forecasting](modules/FORECASTING.md) |
| Compliance | [Audit trail, e-signatures, retention, HACCP](modules/COMPLIANCE.md) |
| Sicurezza OT e NIS2 | [Assessment](modules/ASSESSMENT.md) · [OT assets and zones](modules/OT_ASSETS.md) · [Passive IDS](modules/OT_IDS.md) · [Risk assessment](modules/OT_RISK.md) · [NIS2 incidents](modules/NIS2_INCIDENTS.md) · [SIEM export](modules/SIEM.md) |

## Drivers

[Drivers](drivers/DRIVERS.md): Modbus TCP/RTU, Siemens S7, OPC UA, MQTT, Redis,
LoRaWAN, BACnet/IP, KNX/IP, M-Bus, wireless M-Bus, SNMP, EtherNet/IP,
IEC 60870-5-104, DNP3.

## Reference

| | |
|---|---|
| [Features](reference/FEATURES.md) | Everything OpenEdge does, by area |
| [Module catalog](reference/MODULES.md) | Core, vertical packs, what each switches on |
| [REST API](reference/API.md) | Authentication, organizations, webhooks, i3X, endpoints; Swagger spec in [reference/api/](reference/api/) |
| [CLI and agent skills](reference/CLI.md) | The `openedge` command line and the Claude Code / OpenCode skills |
| [MCP server](reference/MCP.md) | 275 tools over stdio or Streamable HTTP, OAuth 2.1 |
| [EU scaling](reference/EU_SCALING.md) | Engineering-unit conversion and the upgrade review |

## Architecture decisions

- [ADR 0001: the Unified Namespace](adr/0001-unified-namespace.md)
- [ADR 0002: Sparkplug B on every driver](adr/0002-sparkplug-on-every-driver.md)

## Development

| | |
|---|---|
| [Contributing](../CONTRIBUTING.md) | Setup, checks, pull requests |
| [Releases](development/RELEASES.md) | Channels, cutting a release, verifying signatures |
| [Release acceptance](development/RELEASE-ACCEPTANCE.md) | The on-prem acceptance run |
| [Dependency security](development/DEPENDENCY-SECURITY.md) | Keeping dependencies patched |
| [MES performance](development/MES_PERFORMANCE.md) | Measurements at the size of a large plant |
| [Demo plant](../scripts/demo/README.md) | Seed a realistic plant for demos and screenshots |
