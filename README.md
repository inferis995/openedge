<div align="center">

<table border="0" cellspacing="0" cellpadding="0">
  <tr>
    <td align="center" valign="middle" width="160">
      <img src="img/foto.png" alt="OpenEdge" width="130"/>
    </td>
    <td align="center" valign="middle" width="40"></td>
    <td align="center" valign="middle" width="220">
      <img src="img/icona.png" alt="OpenEdge Logo" width="180"/>
    </td>
  </tr>
</table>

# OpenEdge Industrial Edge Middleware

**Multi-Tenant SaaS Industrial IoT Platform**

[![Website](https://img.shields.io/badge/Website-Landing_Page-ccff00?style=flat&logo=vercel)](https://openedge-landing.vercel.app)
[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat&logo=go)](https://golang.org/)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Docker](https://img.shields.io/badge/Docker-Multi--arch-2496ED?style=flat&logo=docker)](https://www.docker.com/)
[![CESMII i3X](https://img.shields.io/badge/CESMII-i3X%20v1-orange?style=flat)](https://www.cesmii.org/)

⚡ **High-Performance** • 🏭 **Industrial-Grade** • 🔒 **Secure** • 🌐 **Mobile**
- **Installable app (PWA)** — the web UI on the phone's home screen, no app store: a mobile home with alarms to acknowledge, favorite values live, favorite machines and gateway status; acknowledgement with a comment; works offline for the app shell ([docs/modules/MOBILE.md](docs/modules/MOBILE.md))
- **Push notifications of alarms** — Web Push per user and per device, with the user's lowest severity and quiet hours, scoped to the organization; a tap opens the alarm (HTTPS; iOS 16.4+ from the home screen)

**Multi-Tenant SaaS**

**[🌐 Visit the Landing Page →](https://openedge-landing.vercel.app)**

</div>

---

## Screenshots

<table>
  <tr>
    <td align="center"><b>Dashboard</b></td>
    <td align="center"><b>Gateways</b></td>
    <td align="center"><b>Tags</b></td>
  </tr>
  <tr>
    <td><img src="img/01-dashboard.png" alt="Dashboard" width="260"/></td>
    <td><img src="img/02-gateways.png" alt="Gateways" width="260"/></td>
    <td><img src="img/03-tags.png" alt="Tags" width="260"/></td>
  </tr>
  <tr>
    <td align="center"><b>Trend</b></td>
    <td align="center"><b>Alarms</b></td>
    <td align="center"><b>Recipes</b></td>
  </tr>
  <tr>
    <td><img src="img/04-trend.png" alt="Trend" width="260"/></td>
    <td><img src="img/05-alarms.png" alt="Alarms" width="260"/></td>
    <td><img src="img/06-recipes.png" alt="Recipes" width="260"/></td>
  </tr>
  <tr>
    <td align="center"><b>KPIs</b></td>
    <td align="center"><b>CESMII i3X</b></td>
    <td align="center"><b>MQTT Monitor</b></td>
  </tr>
  <tr>
    <td><img src="img/07-kpis.png" alt="KPIs" width="260"/></td>
    <td><img src="img/08-i3x.png" alt="CESMII i3X" width="260"/></td>
    <td><img src="img/09-mqtt.png" alt="MQTT Monitor" width="260"/></td>
  </tr>
  <tr>
    <td align="center"><b>Historian</b></td>
    <td align="center"><b>Maintenance</b></td>
    <td align="center"><b>Diagnostics</b></td>
  </tr>
  <tr>
    <td><img src="img/10-historian.png" alt="Historian" width="260"/></td>
    <td><img src="img/11-maintenance.png" alt="Maintenance" width="260"/></td>
    <td><img src="img/12-diagnostics.png" alt="Diagnostics" width="260"/></td>
  </tr>
</table>

---

## Overview

**OpenEdge** is a production-ready, multi-tenant SaaS platform for Industrial IoT. It bridges the gap between field devices (PLCs, sensors) and cloud systems — providing real-time data collection, alarm management, OEE analytics, and a vendor-neutral REST API compatible with the **CESMII i3X v1** standard.

Each customer organization is fully isolated: siloed data, siloed MQTT credentials, siloed users. The global admin manages organizations; each org's admin manages their own users and infrastructure autonomously.

### Key Features

**Data & Control**
- **Active/standby servers** — streaming replication, drivers only on the active server, failover by promoting the standby's database (docs/deploy/HIGH_AVAILABILITY.md)
- **Multi-Protocol Drivers** — Modbus TCP, Siemens S7, OPC UA, MQTT, Redis, LoRaWAN, BACnet/IP (network scan and point import, native alarms acknowledged back to the device, commands at a BACnet priority, schedules, history recovered from trend logs), KNX/IP (tunnelling or routing, group addresses imported from the ETS project, bus monitor, commands), M-Bus (heat, water and electricity meters through a level converter: primary and secondary address scan, records with units), SNMP (UPS, PDUs, switches: v1/v2c/v3, walk of the standard MIBs and import, traps and informs as alarms, SET), EtherNet/IP (Rockwell Logix tags by name, UDT members, batched reads, tag list upload, generic CIP attributes), wireless M-Bus (radio meters through an iM871A stick, AES-128 decryption with keys stored encrypted), IEC 60870-5-104 (telecontrol of substations and RTUs: redundant addresses, interrogation, events with the station's time, select-before-operate commands), DNP3 over TCP (integrity and event polls, unsolicited responses, CROB and analog outputs) — see [docs/drivers/DRIVERS.md](docs/drivers/DRIVERS.md)
- **Utility pack** — remote sites (communication, delays, store-and-forward backlog), water districts (balance, minimum night flow with a leak alarm, pump efficiency, the water equipment library), renewables (SunSpec discovery on Modbus, performance ratio after IEC 61724, report), single-line diagram symbols — see [docs/modules/UTILITY.md](docs/modules/UTILITY.md)
- **Real-Time Processing** — Sub-second latency with Redis caching and WebSocket push
- **Time-Series Database** — TimescaleDB with automatic retention policies
- **Write Commands** — Bidirectional PLC control via MQTT (i3X write permission)
- **Sparkplug B on every driver** — each gateway an edge node (`spBv1.0/org-{org}/…`), machines as devices, measures as aliased metrics with units; births, report by exception, deaths (will), rebirth, DCMD writes checked and audited like every write ([docs/adr/0002-sparkplug-on-every-driver.md](docs/adr/0002-sparkplug-on-every-driver.md))

**Alarms & Analytics**
- **Advanced Alarm System** — Configurable thresholds, delays, hysteresis, per-tag ACK
- **Alarm management (ISA-18.2 / IEC 62682)** — Alarm console by state and priority, acknowledgement with mandatory comments, shelving, out of service, suppression by machine state or rule, escalation policies with on-call rotations, rationalization (cause, consequence, corrective action), alarm KPIs (flood, bad actors, chattering, MTTA/MTTR) ([docs/modules/ALARMS.md](docs/modules/ALARMS.md))
- **OEE Engine** — Multi-profile, shift-aware, ISO 22400 Six Big Losses
- **HVAC fault detection (FDD)** — 18 rules for AHUs, fan coils, VAVs, chillers, boilers and zones on the rules engine, a detector that learns each unit's normal behaviour, faults with an hourly energy cost, evidence and recommended action, sorted by cost, one click to a work order ([docs/modules/BUILDINGS.md](docs/modules/BUILDINGS.md))
- **Airports** — flight plan from the AODB, gate and bridge HVAC driven by the flights through audited BACnet writes, PCA and 400 Hz billed to the airlines, AGL and BHS as alarms, kWh per passenger ([docs/modules/AIRPORT.md](docs/modules/AIRPORT.md))
- **CMMS** — assets linked to equipment, work orders from alarms, faults, plans and by hand, checklists, spare parts and stock, labor and costs, condition-based plans, the technician's app with photos, MTBF/MTTR ([docs/modules/CMMS.md](docs/modules/CMMS.md))
- **MES-lite** — ISA-95 production orders with pieces from the machine's counters, routings executed operation by operation (per-operation quantities, OEE, stops and ERP confirmations), an operator panel for the tablet, downtime detected and justified (reason tree, Pareto, MTBF/MTTR, OEE loss tree), SPC (X̄-R, X̄-S, I-MR, p, np, c, Cp/Cpk, Nelson rules as alarms), lot genealogy, ERP connectors (REST, CSV, SAP OData v2/v4 with CSRF and OAuth2), shift and Industria 4.0/5.0 interconnection reports ([docs/modules/MES.md](docs/modules/MES.md))
- **OT security assessments (NIS2, IEC 62443)** — the Sicurezza OT pack's first module: versioned catalogs (NIS2 Art. 20/21/23 and the Italian D.Lgs. 138/2024, IEC 62443-3-3 per zone and target security level, a 30-question quick check) with sources and what is uncertain, a keyboard-fast interview that works offline on a tablet with photos and files, several assessors, a new `assessor` role working in the customers' organizations it is assigned to, compliance and maturity per domain, achieved SL per FR, gaps by risk with a roadmap and remediation actions, sign-off with an electronic signature and a snapshot hash-chained into the audit trail, re-assessment with its delta, executive and technical PDFs in Italian and English, CSV/Excel/JSON exports ([docs/modules/ASSESSMENT.md](docs/modules/ASSESSMENT.md)). An assessment aid, not legal advice nor a certification.
- **NIS2 incidents and SIEM export** — the Sicurezza OT pack's incident register with the reporting timeline of NIS2 Art. 23 and the Italian D.Lgs. 138/2024 art. 25 counted from awareness (early warning 24 h, notification 72 h, intermediate report on request, final report one month after the notification on the organization's calendar, progress report while still ongoing), countdowns and warnings to the incident team through e-mail, push, Telegram, Slack, Teams, PagerDuty, a significance helper (Art. 23(3), the ACN baseline incidents marked to verify), the ENISA RSIT taxonomy, a "what to send now" panel with Italian and English drafts as PDF and JSON with the organization's identity, submissions recorded by hand with their protocol and frozen into the audit chain, incidents from alarms, response actions, evidence, lessons learned linked to the assessment, drills, KPIs ([docs/modules/NIS2_INCIDENTS.md](docs/modules/NIS2_INCIDENTS.md)); and security events (sign-ins and failures, lockouts, permissions, configuration, writes to PLCs, signatures, alarms, incidents) streamed to a SIEM over syslog RFC 5424 UDP/TCP/TLS, CEF, LEEF, JSON lines, Splunk HEC, Elastic bulk, at least once from a persistent queue with one sender per destination across servers ([docs/modules/SIEM.md](docs/modules/SIEM.md)). Not legal advice; OpenEdge never submits to the authority.
- **OT asset inventory, vulnerabilities, zones and conduits** — the Sicurezza OT pack's second block: one inventory of PLCs, HMIs, RTUs, switches, firewalls and workstations from what OpenEdge knows of its gateways, the identity drivers read from the devices on request (S7 SZL, EtherNet/IP identity, BACnet device object, SNMP, OPC UA BuildInfo, Modbus FC43; off per gateway until switched on), CSV/XLSX files mapped in a preview and passive Zeek/Malcolm/ICSNPP logs with the flows between assets — each value with its source, and nothing a person corrected overwritten; CSAF 2.0 advisories (files or URLs through the outbound policy) matched conservatively by vendor, product and firmware range for a person to confirm, CVSS v3/v4, KEV, an exposure score and remediation actions; IEC 62443-3-2 zones and conduits on a drag-and-drop diagram exported to SVG/PNG, the flows that cross zones outside the conduits as findings, SL-T shared with the assessments' zones on request ([docs/modules/OT_ASSETS.md](docs/modules/OT_ASSETS.md)). No packet capture, no network scan.
- **Passive OT monitoring and risk assessment** — the Sicurezza OT pack's last block: an optional sensor on a SPAN/mirror port (pure Go, never sends a packet, compose profile `ot-sensor`) decodes Modbus/TCP, S7comm, EtherNet/IP-CIP, BACnet/IP, DNP3, IEC 60870-5-104 and OPC UA function codes plus ARP/DHCP/LLDP and ships per-minute summaries over HTTPS with its own token (optional mTLS) through a disk queue; core-api learns the expected behavior per organization and zone, then detects new devices, new talkers and protocols, write/program/stop/firmware commands from unexpected sources, cross-zone flows without a conduit and scans, as ISA-18.2 alarms (and NIS2 incidents when such a module is wired), with acknowledge and "add to expected behavior"; the hosts seen join the inventory as a passive source ([docs/modules/OT_IDS.md](docs/modules/OT_IDS.md)). The risk assessment per IEC 62443-3-2 (ZCR 5): threat scenarios per zone and conduit from a catalog of OT threats, configurable 1–5 likelihood and impact scales, inherent and residual risk with countermeasures checked against the assessments, the vulnerabilities and the IDS's coverage, an explained SL-T suggestion, acceptance by electronic signature or approval, treatment actions, heat map, register and trend, in the assessment's technical report ([docs/modules/OT_RISK.md](docs/modules/OT_RISK.md)). Not a certified IDS.
- **Non-conformities and CAPA** — NCs from SPC signals, failed samples and quarantined lots (one per cause) or by hand, defect catalog, disposition (use as is, rework, repair, scrap, return) that moves the lot and is signed under Part 11, CAPA after 8D with 5 Whys and Ishikawa, actions with evidence, effectiveness check, 8D report PDF, Pareto and cost of poor quality, reminders and escalation ([docs/modules/QUALITY_NC.md](docs/modules/QUALITY_NC.md))
- **GS1 identification** — GTIN on the articles, production and expiry dates on the lots, labels with a GS1 Digital Link QR code and a GS1-128 barcode, scanning of GS1 codes to open a lot ([docs/modules/GS1.md](docs/modules/GS1.md))
- **Operator labor time** — clocking on orders, operations and indirect activities from the panel, the phone and badge or QR codes, several operators per operation and machines per operator (split rule), stop at shift end, supervisors' corrections with a reason, efficiency against the routing's standard, cost by role (administrators only), CSV and labor on the ERP confirmations ([docs/modules/LABOR.md](docs/modules/LABOR.md))
- **ISA-88 batches** — master recipes (unit procedures, operations, phases in sequence or parallel, formula with limits, materials, equipment classes mapped to the machines), versions with review, signed approval and comparison; batches run phase by phase on the units through the drivers' acknowledged writes, completed on a tag condition, a timer or the operator's confirmation, with hold/restart/stop/abort, deviations, lots and genealogy; an electronic batch record chained by hash, its PDF and its signed release; the operator panel's batch card ([docs/modules/BATCH.md](docs/modules/BATCH.md))
- **Production scheduling** — finite-capacity scheduler (EDD, priority, shortest setup; forward and backward, thousands of operations in a second) on the machines' calendars from the shifts in the site's time zone, less holidays, maintenance windows, CMMS work orders and blocks; alternative machines, sequence-dependent setups by family, transfer times; draft plans compared, published to the orders, the operator panel and the namespace; a virtualized Gantt by machine or by order with drag and drop and keyboard moves checked live; the published plan checked against the floor and replanned from now ([docs/modules/SCHEDULING.md](docs/modules/SCHEDULING.md))
- **AI-Ops Endpoints** — Z-score anomaly detection, alarm digest, org snapshot
- **Custom KPIs** — Operator-defined metrics with window aggregation
- **CSV Reports** — History, alarms, audit log exports
- **Scheduled reports** — PDF and Excel from per-organization templates (tables, charts, KPIs, alarms), by day/week/month and by tariff band (F1/F2/F3), archived and emailed on a cron ([docs/modules/REPORTS.md](docs/modules/REPORTS.md))
- **Energy management (ISO 50001)** — Meter tree with balance and unmetered share, carriers with conversion and CO₂ factors per year, tariffs by F1/F2/F3 band and cost centers, EnPIs and ISO 50006 baselines (regression on degree-days and production, R², CV(RMSE), CUSUM), Scope 1 and 2 CO₂ export for CSRD, quarter-hour peak demand forecast with an ISA-18.2 alarm, monthly and energy-diagnosis reports ([docs/modules/ENERGY.md](docs/modules/ENERGY.md))

**Multi-Tenant SaaS**
- **Organization Isolation** — Data, MQTT, users all scoped per org
- **Per-Org MQTT Auth** — Automatic Mosquitto DynSec provisioning on org creation
- **Edge Installer ZIP** — Download pre-configured edge package (no manual setup)
- **Edge Status** — Real-time online/offline via Redis heartbeat
- **Self-Service Onboarding** — Invite flow with email + one-time link (7-day TTL)
- **Password Reset** — Email-based reset with 1-hour token
- **Webhooks** — HMAC-SHA256 signed HTTP callbacks on 5 event types
- **Audit Log** — Full action trail with IP, user-agent, JSON details
- **Tag Shadows** — Last-known value always available (source: live/historic) — edge can go offline without losing last state
- **SSO / OIDC** — Google and Azure AD (Microsoft Entra) single sign-on; automatic user provisioning by email domain
- **Granular RBAC** — Per-user permission flags: write_tags, ack_alarms, export_data, manage_recipes, manage_shifts, view_audit, download_installer
- **Self-Service Invites** — Email invite flow with one-time link (7-day TTL), no admin involvement needed after setup

**Deployment & Observability**
- **HTTPS + MQTT/TLS** — Single Let's Encrypt cert via Traefik (no manual cert management)
- **Coolify Ready** — One-click deploy on Coolify with automatic HTTPS
- **Cloud-Init Script** — One-command VPS setup (`bash deploy/cloud-init.sh`)
- **Multi-Arch Docker** — linux/amd64 + linux/arm64 (Raspberry Pi, industrial PCs)
- **Rootless Containers** — All services run as non-root
- **Prometheus + Grafana** — Pre-built dashboard, Loki log aggregation
- **CESMII i3X Access API** — Standard vendor-neutral REST interface
- **Edge Profile** — `--profile edge` on VPS and Coolify composes adds driver-manager for all-in-one deployments
- **Slack / Teams / PagerDuty** — Native notification channels in addition to email and Telegram

**Custom fields**
- **Your own fields, no code** — on orders, operations, lots, machines, articles, maintenance assets and work orders, stops and quality samples: 12 types (choices with colours, links to orders, lots, machines and articles…), required, defaults, formats, roles, locks after a state, sections; starter sets for food, automotive, plastics and pharma. In every form and list (columns, filters, sort, search), CSV, reports, the namespace, the ERP mapping, the CLI and MCP ([docs/modules/CUSTOM_FIELDS.md](docs/modules/CUSTOM_FIELDS.md))

**Security & Compliance**
- **MFA / 2FA** — TOTP (Google Authenticator, Authy), QR code setup, 8 recovery codes, org-level enforcement (`mfa_required`)
- **Security posture self-check** — 12 automated checks on the deployment's own data (MFA on admins, audit logging, MQTT over TLS, edge versions), each mapped to a NIS2 Art. 21(2) point, with a JSON export. This is a posture report, not a compliance suite: there is no asset register, no incident filing workflow and no supplier scoring.
- **SSO / OIDC** — Google and Azure AD single sign-on with automatic user provisioning
- **Granular RBAC** — Per-user permission flags: write_tags, ack_alarms, export_data, manage_recipes, manage_shifts, view_audit, download_installer
- **Account Lockout** — 5-strike 30-min lock, last-login IP tracking, security event feed
- **Audit Trail** — Full action log with IP, user-agent, action, success/failure: every sign-in, every change made through the API and every export
- **Compliance pack (21 CFR Part 11, EU GMP Annex 11, HACCP)** — tamper-evident audit trail (hash chain per organization written by the database, UPDATE/DELETE refused, verification that names the first broken link, signed daily anchors kept outside the database), electronic signatures on configurable actions (recipe release and load, GxP setpoints, alarm close, order completion, HACCP corrective actions, record approval) with re-authentication and MFA, meaning and two-person rule, account policy and periodic access review, retention policies with legal hold and signed archives, history integrity proofs, HACCP critical control points with deviations as alarms and a log for inspections, an IQ/OQ validation pack template ([docs/modules/COMPLIANCE.md](docs/modules/COMPLIANCE.md)). A set of tools for a validated system, not a certification.
- **Infrastructure Dashboard** — Real-time inventory: all gateways with IP, port, TLS status, online state
- **GDPR Ready** — Cookie consent banner, Privacy Policy, Terms of Service pages included

**Platform Management**
- **OTA Updates** — Secure over-the-air edge agent updates with SHA256 verification, org-admin approval flow, auto-rollback
- **Health Monitoring** — Liveness/readiness probes, MQTT watchdog with auto-reconnect, edge heartbeat
- **Data Management** — Named Docker volumes, PostgreSQL tuning, historian retention (configurable), backup/restore scripts
- **Fleet Management** — Global admin fleet view: all orgs with edge online/offline status, last ping, agent version
- **InfluxDB v2 Connector** — Continuous export to InfluxDB (configurable batch size + flush interval, watermark-based, zero data loss)
- **SCADA Editor** — Clock widget: 12h/24h, show date, color; Setpoint: unit, decimals, min/max/step, confirm dialog

---

## Table of Contents

- [Quick Start (Local Dev)](#quick-start-local-dev)
- [Repository Layout](#repository-layout)
- [Architecture](#architecture)
- [Roles & Permissions](#roles--permissions)
- [Configuration](#configuration)
- [Deployment](#deployment)
  - [On-Premise (recommended for factories)](#on-premise-recommended-for-factories)
  - [Cloud / SaaS](#cloud--saas)
  - [Coolify (Recommended)](#coolify-recommended)
  - [Self-Hosted VPS](#self-hosted-vps)
  - [Local / On-Prem](#local--on-prem)
- [Customer Onboarding Flow](#customer-onboarding-flow)
- [API Reference](#api-reference)
  - [Authentication & Profile](#authentication--profile)
  - [Organizations & Invites](#organizations--invites)
  - [Webhooks](#webhooks)
  - [i3X Access API](#i3x-access-api-cesmii-standard)
  - [AI-Ops Endpoints](#ai-ops-endpoints)
  - [Standard Endpoints](#standard-endpoints)
- [CLI, MCP Server & AI Agent Skills](#cli-mcp-server--ai-agent-skills)
- [Monitoring Stack](#monitoring-stack)
- [Troubleshooting](#troubleshooting)

---

## Repository Layout

```
openedge/
├── services/            # core-api (Go), web-ui (React), cli, drivers (mqtt/modbus/s7/opcua/lorawan)
├── internal/            # backend condiviso: handlers, db, mqtt, inventory, notifications
├── docs/                # guide operative + docs/modules/examples/ (template sinottici HTML)
├── deploy/              # manifest di deploy (vedi anche docker-compose.*.yml in root)
├── monitoring/          # Prometheus + Grafana + Alertmanager + Loki (profilo opzionale)
├── mosquitto/ postgres/ caddy/  # configurazioni dei servizi
├── scripts/             # backup/restore, preflight, audit gates
├── windows/             # openedge.bat + guide Windows
├── systemd/             # unit file per on-prem Linux
├── migrations/          # migrazioni DB versionate
├── .claude/skills/      # skill AI: openedge (monitor/control), openedge-ops (deploy)
├── install-skills.sh    # installa le skill su Claude Code / OpenCode
└── docker-compose.yml   # profilo base; .vps/.coolify/.ghcr/.serial per i target
```

---

## Quick Start (Local Dev)

### Prerequisites

**Docker Desktop** — [download here](https://www.docker.com/products/docker-desktop/)

**`make`**:

| OS | Command |
|----|---------|
| Ubuntu / Debian | `sudo apt install make` |
| RHEL / Fedora | `sudo dnf install make` |
| Mac | `xcode-select --install` |
| Windows | Use `windows/openedge.bat` — no make needed |

### Start

```bash
git clone https://github.com/inferis995/openedge.git
cd openedge

make start           # build images + start all services
# Wait ~30s
curl http://localhost:8081/ready
# {"status":"ready","db":"ok","redis":"ok"}
```

Open **http://localhost:3000** — Login: `admin` / `admin123`

> Change the default password immediately after first login.

### Local Service Ports

| Service | Port |
|---------|------|
| Web UI | 3000 |
| Core API | 8081 |
| MQTT Broker | 18830 |
| PostgreSQL | 5432 |
| Redis | 6379 |

---

## Architecture

```
Internet
   │
   ├─ HTTPS :443  ──▶  Traefik (TLS termination + Let's Encrypt)
   └─ MQTTS :8883 ──▶  Traefik TCP ──▶  Mosquitto :1883

                         ┌──────────────────────────────────────┐
                         │            OpenEdge Core              │
                         │                                       │
                         │  Web UI (nginx)  ──▶  Core API (Go)  │
                         │                         │             │
                         │              ┌──────────┼──────────┐  │
                         │              │          │          │  │
                         │          Postgres    Redis     Mosquitto│
                         │         TimescaleDB   Cache    DynSec  │
                         └──────────────────────────────────────┘
                                         │
                              (per-org MQTT credentials)
                                         │
                         ┌───────────────▼──────────────────┐
                         │         Edge (customer site)      │
                         │                                   │
                         │  driver-manager ──▶  drivers:     │
                         │                      • Modbus TCP │
                         │                      • Siemens S7 │
                         │                      • OPC UA     │
                         │                      • MQTT       │
                         │                      • Redis      │
                         └───────────────────────────────────┘
```

**Multi-tenant isolation**: each organization has its own MQTT user (`org-{id}`), its own Unified Namespace tree (`uns/{org_id}/#`, the only one its logins can read), and JWT org_id claim. Data is always filtered server-side by org_id — no cross-tenant leakage is possible.

**Unified Namespace**: every value lives on one MQTT tree, `uns/{org_id}/{site}/{area}/{line}/{machine}/{measure}`, retained (a client that connects reads the whole plant's current state at once), with `…/_meta` (unit, limits, type), `…/{machine}/_meta`, `…/{machine}/_events/alarm` and `…/{measure}/_set` for logins allowed to write. Tags bound to a machine keep their topic when the PLC moves to another gateway. A machine publishes its state (`…/_state`), its OEE (`…/_oee`, OEE module), its current production order (`…/_order`, docs/modules/MES.md), the batch running on it (`…/_batch`, `…/_events/batch`, docs/modules/BATCH.md), its HVAC faults (`…/_faults`, `…/_events/fault`, docs/modules/BUILDINGS.md), its work orders (`…/_events/workorder`) and its recipe loads; an area its shift (`…/{area}/_state`). The **Unified Namespace** page of the web UI browses the tree with live values (`openedge uns tree`, MCP `browse_uns`). See [docs/adr/0001-unified-namespace.md](docs/adr/0001-unified-namespace.md).

---

## Roles & Permissions

```
Global Admin (role=admin, org_id=NULL)
 ├── Sees and manages ALL organizations
 ├── Creates/deletes organizations
 ├── Accesses system settings, audit log, backup/restore
 └── Cannot be scoped to a single org

Org Admin (role=admin, org_id=N)
 ├── Sees ONLY their organization (siloed)
 ├── Invites and manages users in their org
 ├── Configures gateways, tags, alarms, recipes, shifts
 ├── Downloads edge installer ZIP
 ├── Manages webhooks
 └── Cannot access other orgs or system settings

Org User (role=user, org_id=N)
 ├── Read-only: dashboard, trends, alarms, KPIs, OEE
 ├── Can acknowledge alarms
 └── Cannot create, edit, or delete any configuration

Assessor (role=assessor, org_id=N or NULL)
 ├── Runs OT security assessments in its own organization and in the ones it is assigned to
 ├── Reaches an assigned organization through the assessment routes only
 ├── Reaches its incidents only as a member of its incident team (docs/modules/NIS2_INCIDENTS.md)
 └── Elsewhere an Org User (docs/modules/ASSESSMENT.md)
```

### What org admin can do without calling you

Everything from the **Infrastructure** panel (server icon in sidebar):
- Invite users by email → they receive a link and create their own account
- Download the pre-configured edge installer ZIP (no manual .env editing)
- Add/edit/delete gateways and tags
- Configure alarm thresholds per tag
- Create recipes (named setpoints)
- Manage webhooks for external integrations
- View edge online/offline status in real time

---

## Configuration

### Environment Variables

```bash
# Security — generate with: openssl rand -base64 32
JWT_SECRET=<32+ char random string>

# Database
POSTGRES_DB=industrial_edge
POSTGRES_USER=industrial_user
POSTGRES_PASSWORD=<strong password>

# MQTT
MQTT_ADMIN_USER=core-api
MQTT_ADMIN_PASSWORD=<strong password>

# Public hostname (used for HTTPS, MQTT/TLS, invite links)
PUBLIC_HOST=app.yourdomain.com
ACME_EMAIL=you@email.com           # for Let's Encrypt notifications

# Optional: set initial admin password (otherwise admin123)
OPENEDGE_INITIAL_ADMIN_PASSWORD=<password>
```

`make start` auto-generates `.env` from `.env.example` for local dev.

### SMTP (for invite emails and password reset)

Set in the UI after first login: **System → Settings → Notifications**

| Setting | Example |
|---------|---------|
| SMTP Host | smtp.gmail.com |
| SMTP Port | 587 (STARTTLS) or 465 (TLS) |
| Username | your@gmail.com |
| Password | Gmail App Password |
| From | noreply@yourdomain.com |

Without SMTP, invites and password resets still work — the token URL is logged by core-api and can be sent manually.

---

## Deployment

### On-Premise (recommended for factories)

Everything runs on the customer's Linux or Windows machine. No cloud dependency.

**Linux (recommended)**
```bash
# 1. Clone and configure
git clone https://github.com/inferis995/openedge.git /opt/openedge
cd /opt/openedge
make setup-env          # creates .env with random JWT_SECRET

# 2. First run (builds images, starts services)
make start

# 3. Enable TLS (optional but recommended)
make onprem-tls         # Caddy with internal CA, HTTPS on :443

# 4. Install as system service (auto-starts at boot)
sudo make install-service

# 5. Backup (add to cron)
./scripts/backup.sh 30  # keeps 30 days
```

**Windows**
```powershell
# From an elevated PowerShell in the repo folder:
.\windows\install-service.ps1
# Registers OpenEdge as a Windows Service (starts at boot, before login)
```

### Cloud / SaaS

Two options depending on whether the edge runs on the same server or on separate factory machines:

**Server only** (edge agents connect remotely via MQTT TLS):
```bash
make vps-up          # Traefik + Let's Encrypt; only 80, 443 and 8883 on the host
```

Monitoring is **not** part of that: `make vps-up-monitoring` adds it and publishes
Grafana at `grafana.$PUBLIC_HOST`, which needs its own DNS record and its own
password. Needs Docker Compose 2.24 or later — `make vps-up` checks and says so.

**All-in-one** (driver-manager on the same VPS — demos, small deployments):
```bash
make vps-up-edge     # adds driver-manager to the VPS stack
```

For Coolify deployment: use `docker-compose.coolify.yml`. Activate the `edge` profile to include driver-manager on the same Coolify instance.

---

### Coolify (Recommended)

Coolify handles HTTPS, Let's Encrypt, and reverse proxy automatically.

**1. Install Coolify on a VPS** (Hetzner CX22 ~4€/month works great):
```bash
curl -fsSL https://cdn.coollabs.io/coolify/install.sh | bash
# Open https://YOUR-VPS-IP:8000 and create your Coolify account
```

**2. Point DNS**: `app.yourdomain.com → A → YOUR-VPS-IP`

**3. Deploy in Coolify**:
- New Project → Add Resource → Docker Compose → paste `docker-compose.coolify.yml`
- Set environment variables in the Coolify UI
- Set domain to `https://app.yourdomain.com` → Deploy

**4. MQTT/TLS (port 8883)** — paste `deploy/coolify-traefik-mqtt.yml` in:
- Coolify → Settings → Traefik → Dynamic Configuration
- Coolify → Settings → Traefik → Port Mappings → add `8883:8883`

Result: `https://app.yourdomain.com` (UI) + `mqtts://app.yourdomain.com:8883` (edge devices).

**5. All-in-one** (optional — driver-manager on Coolify):
Add `COMPOSE_PROFILES=edge` to environment variables in Coolify UI, then redeploy.

---

### Self-Hosted VPS

One command installs Docker, configures firewall, sets up systemd service, and starts everything:

```bash
git clone https://github.com/inferis995/openedge.git
cd openedge
bash deploy/cloud-init.sh
# Prompts for domain, email, admin password — then fully automated
```

Or manually with the cloud overlay:

```bash
cp .env.cloud.example .env
# Edit PUBLIC_HOST and ACME_EMAIL
docker compose -f docker-compose.yml -f docker-compose.vps.yml up -d
```

---

### Local / On-Prem

```bash
make start     # build + start
make up        # start (images already built)
make down      # stop
make restart   # stop + start
make logs      # follow logs
make clean     # stop + delete all data (irreversible)
```

**Windows** — use `windows/openedge.bat` (interactive menu, no make needed).

---

### System Requirements

| | Minimum | Recommended (100+ tags, 5+ orgs) |
|-|---------|----------------------------------|
| CPU | 2 cores | 4 cores |
| RAM | 4 GB | 8 GB |
| Disk | 20 GB SSD | 100 GB SSD |

---

## Customer Onboarding Flow

Everything is automated — zero manual work per customer after initial setup.

```
Global admin creates org in UI
         │
         ▼
System auto-provisions:
  • Mosquitto DynSec user (org-{id}) with ACL for uns/{org_id}/#
  • Org MQTT credentials stored in DB
         │
         ▼
Org admin invites users (Infrastructure → Invites → enter email)
         │
         ▼
User receives email with one-time link (/accept-invite?token=...)
         │
         ▼
User sets their password → account created → logs in → sees only their org
```

**Edge device setup** (also zero manual config for customer):
1. Org admin clicks "Download Edge Installer"
2. Gets a ZIP with `docker-compose.yml` + `.env` pre-filled with their MQTT credentials
3. Runs `docker compose up -d` on their industrial PC
4. Edge appears as "Online" in their dashboard within 30 seconds

---

## API Reference

Base URL: `https://your-domain.com` (production) or `http://localhost:8081` (dev)

### Authentication & Profile

```bash
# Login
POST /api/auth/login
{"username": "admin", "password": "admin123"}
# → {"token": "eyJ...", "user": {...}}

# Get own profile
GET /api/auth/me
Authorization: Bearer <token>

# Change password
PUT /api/auth/me/password
{"old_password": "...", "new_password": "..."}

# Forgot password (sends email, always returns 200)
POST /api/auth/forgot-password
{"email": "user@example.com"}

# Reset password with token from email
POST /api/auth/reset-password
{"token": "...", "new_password": "..."}

# Accept org invite (public, no auth required)
POST /api/auth/accept-invite
{"token": "...", "username": "myname", "password": "..."}
```

All protected endpoints require:
```
Authorization: Bearer <token>
X-Organization-ID: <org_id>    # omit for global admin (sees all)
```

---

### Organizations & Invites

```bash
# List organizations (global admin only)
GET /api/organizations

# Create organization
POST /api/organizations
{"name": "Acme Corp", "description": "..."}

# Invite a user to an org (org admin only)
POST /api/organizations/:id/invites
{"email": "user@example.com", "role": "user"}
# → sends email with /accept-invite?token=... link (7-day TTL)

# Edge installer ZIP (org admin only)
GET /api/organizations/:id/edge-installer
# → downloads pre-configured ZIP with docker-compose + .env

# Edge online/offline status
GET /api/organizations/:id/edge-status
# → {"online": true, "last_ping": "2026-06-13T18:00:00Z"}
```

---

### Webhooks

Receive HTTP POST callbacks when platform events occur. Payloads are signed with HMAC-SHA256 (`X-OpenEdge-Signature` header).

```bash
# List webhooks for an org
GET /api/organizations/:id/webhooks

# Create webhook
POST /api/organizations/:id/webhooks
{"url": "https://your-service.com/hook", "events": ["alarm.active", "alarm.cleared"]}
# → {"id": 1, "secret": "wh_sec_abc123..."}   ← secret shown ONCE

# Delete webhook
DELETE /api/organizations/:id/webhooks/:webhook_id
```

**Supported events**: `alarm.active`, `alarm.cleared`, `tag.write`, `edge.online`, `edge.offline`

**Where a webhook may point** (the outbound policy every user-configured
connection follows — webhooks, ERP and SAP connectors, the AODB pull,
Slack/Teams, InfluxDB; `internal/netguard`): never this server (loopback),
link-local addresses or the cloud metadata services (`169.254.169.254`,
`fd00:ec2::254`), multicast or unspecified ones; private networks only while
`outbound_block_private` is false (the default on-prem; the SaaS compose
files set `OPENEDGE_OUTBOUND_BLOCK_PRIVATE=true`, the global setting wins).
The URL is checked when it is saved (400) and every address is checked again
at each delivery, on each address the name resolves to and on each redirect,
so a name that later resolves elsewhere (DNS rebinding) is refused then. The
operator may allow exceptions with `OPENEDGE_OUTBOUND_ALLOW` (CIDRs or
`ip:port`; never the metadata services).

**Verifying signatures**:
```python
import hmac, hashlib
expected = hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
assert request.headers["X-OpenEdge-Signature"] == f"sha256={expected}"
```

Delivery: 3 retries with exponential backoff (1s, 2s, 4s). Status and last error stored per webhook.

---

### i3X Access API (CESMII Standard)

Base path: `/api/i3x/v1/`

Vendor-neutral REST interface compatible with the **CESMII i3X v1** specification.

#### ID Format

| Type | Format | Example |
|------|--------|---------|
| Organization | `org-{n}` | `org-1` |
| Site | `site-{n}` | `site-3` |
| Area | `area-{n}` | `area-7` |
| Gateway | `gw-{n}` | `gw-2` |
| Tag / Property | `tag-{n}` | `tag-42` |

#### Quality Codes

| Value | Meaning |
|-------|---------|
| `192` | Good |
| `64` | Uncertain |
| `0` | Bad |

#### Endpoints

```
GET  /api/i3x/v1/equipment                        # Asset hierarchy (org→site→area→gateway)
GET  /api/i3x/v1/equipment/:id                    # Single equipment node
GET  /api/i3x/v1/equipment/:id/properties         # Tags for a gateway with live values
GET  /api/i3x/v1/equipment/:id/properties/:propId # Single property with live value
GET  /api/i3x/v1/properties                       # All tags in the organization
GET  /api/i3x/v1/properties/:id                   # Single property with live value
PUT  /api/i3x/v1/properties/:id/value             # Write value to tag (i3x_write or admin)
GET  /api/i3x/v1/alarms                           # Active alarms in i3X format
GET  /api/i3x/v1/alarms/history                   # Alarm history in i3X format
```

#### Example — Login and read equipment

```bash
TOKEN=$(curl -s -X POST https://app.yourdomain.com/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin123"}' \
  | python3 -c "import sys,json; print(json.load(sys.stdin)['token'])")

curl -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: 1" \
  https://app.yourdomain.com/api/i3x/v1/equipment
```

---

### AI-Ops Endpoints

```
GET /api/aiops/summary?hours=24
    Org-wide snapshot: tag stats, alarm counts, gateway totals

GET /api/aiops/anomalies?tag_id=5&window_hours=168&baseline_days=30
    Z-score anomaly detection (threshold: |z| ≥ 2.5)

GET /api/aiops/alarms/digest?hours=24
    Alarm digest grouped by severity
```

---

### Standard Endpoints

```
GET  /health                              # Server health
GET  /ready                              # Full readiness (DB + Redis)
GET  /metrics                            # Prometheus metrics

# Tags
GET  /api/tags                           # List tags
GET  /api/tags/:id/current               # Real-time value
POST /api/tags/import                    # Bulk import (PLC address format)
GET  /api/tags/export?gateway_id=3       # Export tags

# Gateways
GET  /api/gateways                       # Gateways with connection_status

# Alarms
GET  /api/alarms/active                  # Active alarms
GET  /api/alarms/history                 # Alarm history
POST /api/alarms/:id/ack                 # Acknowledge alarm

# History
GET  /api/history/stats                  # Aggregated statistics

# System (admin only)
GET  /api/system/settings                # System settings
PUT  /api/system/settings                # Update settings
GET  /api/system/diagnostics             # CPU, disk, DB, Redis status
GET  /api/system/backup                  # Export backup
POST /api/system/restore                 # Restore from backup

# Audit log (global admin only)
GET  /api/audit/logs                     # Action trail with filters
GET  /api/audit/actions                  # List of action types

# Reports
GET  /api/reports/history.csv            # Historical data export
GET  /api/reports/alarms.csv             # Alarms export
GET  /api/reports/templates              # Scheduled reports: templates, schedules, archive (docs/modules/REPORTS.md)
GET  /api/energy/balance                 # Energy: meter tree, bands, costs, unmetered share; /meters, /tariffs, /baselines, /co2, /peaks/forecast (docs/modules/ENERGY.md)
GET  /api/push/config                    # Web Push: server key; /api/push/subscriptions, /preferences, /test (docs/modules/MOBILE.md)
GET  /api/favorites                      # The caller's favorite tags and machines (mobile home)
GET  /api/alarms/:id                     # One alarm with tag, gateway, area, site; POST /api/alarms/:id/ack takes {"comment"}
POST /api/reports/schedules/:id/run      # Generate and send now
```

### Tag Import Format

```
POST /api/tags/import
{"gateway_id": 3, "historize": true, "content": "..."}
```

**Modbus TCP:**
```
Portata_Ingresso : REAL AT 40001;
Livello_Vasca    : REAL AT 40003;
Pompa_On         : BOOL AT 00001.0;
```

**Siemens S7:**
```
DB1_REAL4 : REAL AT DB1.DBD4;
DB1_INT0  : INT  AT DB1.DBW0;
M0_0      : BOOL AT M0.0;
```

Supported types: `BOOL`, `INT`, `UINT`, `DINT`, `UDINT`, `REAL`, `STRING`, `WORD`

### WebSocket

```
wss://app.yourdomain.com/ws/realtime
```

Real-time tag values, alarm notifications, system events. One message per tag update, filtered by org.

---

## CLI, MCP Server & AI Agent Skills

Three ways to drive OpenEdge without the web UI. They stack: the CLI is a
command-line client, the MCP server is that same client speaking the Model
Context Protocol, and the skills are what teach an agent to use it well.

### The CLI

```bash
make install-cli                              # builds and installs to /usr/local/bin
openedge login --url https://your-openedge.com
```

Credentials are exchanged for a JWT and stored in `~/.openedge/config.json`;
`openedge logout` removes it. Against an on-prem deployment with a certificate
from Caddy's internal CA, install the exported root CA first (`make
export-root-ca`) or the client will refuse the connection — which is the correct
behaviour, not a bug to work around.

| Area | Commands |
|---|---|
| Session | `login` · `logout` · `whoami` · `config show` · `config reset` |
| Tags | `tags list` · `tags get` · `tags write` · `tags history` · `tags shadows` |
| Alarms | `alarms list` · `alarms ack` |
| Gateways | `gateways list` · `gateways get` · `gateways test` · `gateways lorawan` |
| Organizations | `orgs list` · `orgs get` · `orgs invite` |
| Fleet | `fleet status` · `fleet restart` · `fleet update` |
| Analytics | `aiops summary` · `aiops anomalies` · `aiops digest` |
| Diagnostics | `health` · `diagnostics` |
| Settings | `settings retain` · `settings publish-mode` · `settings write-max-age` |
| GIS | `gateways position` · `areas boundary` |
| Modules | `orgs modules` |
| MES | `mes orders` · `mes ops` · `mes downtime` · `mes spc` · `mes trace` · `mes erp` |
| Buildings, airport, maintenance | `fdd faults` · `fdd equipment` · `airport flights` · `airport gates` · `airport chargeback` · `cmms work-orders` · `cmms kpis` |
| Compliance | `compliance verify` · `compliance audit` · `compliance anchor` · `compliance signatures` · `compliance retention` · `compliance haccp` · `compliance validation-pack` |
| MCP | `mcp` — see below |

Every path the CLI calls is checked against the routes the server actually
registers — see `TestEveryCLICallHasARoute` in `test/config/routes_test.go`, and
read its comment for what that check does and does not prove.

### The MCP server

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

### The skills

Two skills that teach an agent this platform's vocabulary — its topic
layout, its multi-tenant rules, the order operations must happen in. Already in
the repo in directory form (auto-discovered by Claude Code **and** OpenCode,
no content duplicated):

```
.claude/skills/openedge/SKILL.md        # monitor and control
.claude/skills/openedge-ops/SKILL.md    # deploy and operate
```

Claude Code picks up `.claude/skills/` automatically when the repository is
open. To install them as a plugin from anywhere:

```bash
plugin marketplace add inferis995/openedge
plugin install openedge@openedge
```

OpenCode auto-discovers the same directories when the repo is open. For global
use, copy the directories into its skills folder:

```bash
cp -r .claude/skills/openedge ~/.config/opencode/skills/
cp -r .claude/skills/openedge-ops ~/.config/opencode/skills/
```

#### `openedge` — monitor and control

Reading, and the writes an operator makes: current values, alarms, history,
anomalies, OEE, tag shadows, and the i3X standard interface. It knows that a
value carries a **quality** and that a stale one must not be presented as good.

```
"Leggi il valore corrente di tutti i tag del gateway PLC-1"
"Ci sono allarmi Critical attivi nell'org 3?"
"Rileva anomalie sul tag Pressione_Rete dell'ultima settimana"
"Genera un digest degli allarmi delle ultime 24 ore"
"Scrivi valore 1 sul tag Pompa_On (richiede i3x_write)"
"Quanti edge sono online per l'org Acme Corp?"
```

#### `openedge-ops` — deploy and operate

The one to start with on a fresh machine. It **asks before it acts** — which
deployment mode, which operating system, whether you want HTTPS, which
hostname, whether to enable monitoring — and only then runs anything. It covers
self-hosted Linux and Windows, VPS with Traefik, Coolify, and the edge profile,
plus organization and user administration, plant modelling, backups,
OTA updates and troubleshooting.

```
"Installa OpenEdge su questo VPS con Coolify"
"Crea una nuova organizzazione per il cliente Acme Corp"
"Invita mario@acme.com come admin dell'org 3"
"Importa questi tag S7: DB1_REAL4:REAL:DB1.DBD4, M0_0:BOOL:M0.0"
"Il driver del gateway non parte — diagnostica e risolvi"
"Configura il webhook su https://acme.com/hook per alarm.active"
```

The two are complementary and safe to install together: `openedge` answers
questions about a running plant, `openedge-ops` changes the system it runs on.

#### Installazione skill (`install-skills.sh`)

Quando il repo è aperto, Claude Code e OpenCode scoprono già `.claude/skills/`
da sole. Per averle globali (fuori dal repo):

```bash
./install-skills.sh                  # Claude Code + OpenCode
./install-skills.sh --claude-only    # solo ~/.claude/skills
./install-skills.sh --opencode-only  # solo ~/.config/opencode/skills
```

Da qualsiasi terminale, senza clonare il repo:

```bash
curl -sSL https://raw.githubusercontent.com/inferis995/openedge/master/install-skills.sh | bash
```

![install-skills.sh in azione](docs/img/install-skills-terminal.png)

---

## Monitoring Stack

### On-prem
```bash
make monitoring-up     # start Prometheus + Grafana + AlertManager + Loki + 4 exporters
make monitoring-down   # stop
make monitoring-logs   # follow logs
```

### VPS / Cloud
Monitoring is **opt-in**, exactly as on-prem: the seven services sit behind
`profiles: ["monitoring"]`, so `make vps-up` does not start them.

```bash
make vps-up-monitoring   # adds --profile monitoring, and checks the extras
```

With the profile on, Grafana is published at `https://grafana.YOUR_DOMAIN` —
which needs **its own DNS A record**, and a real `GRAFANA_ADMIN_PASSWORD` in
`.env`: `scripts/preflight.sh --with-monitoring` refuses the placeholder,
because that Grafana is reachable from the internet and can query the
datasource.

| Service | On-prem URL | Credentials |
|---------|-------------|-------------|
| Grafana | http://localhost:3001 | admin / `GRAFANA_ADMIN_PASSWORD` |
| Prometheus | http://localhost:9090 | — |
| AlertManager | http://localhost:9093 | — |

**Alert rules (10 active)**:
- CoreAPIDown, APIHighLatency (p99 >2s), DBConnectionsHigh
- PostgresDown, RedisDown, MQTTBrokerDown
- DiskSpaceLow (<15%), DiskSpaceCritical (<5%), HighMemoryUsage (>90%), RedisEvictingKeys

Dashboards auto-provisioned:
- **OpenEdge Operations** — API rate/latency/errors, DB connections, Redis, MQTT msg/s, logs
- **Infrastructure** — CPU, RAM, disk, network, disk I/O, PostgreSQL table sizes

---

## Database Migrations

All migrations run automatically on startup via `runAutoMigrations()` — no manual SQL needed, including on existing databases being upgraded.

Migration files in `migrations/` follow the pattern `YYYYMMDD_description.sql`. For a fresh deployment, PostgreSQL also runs them via `docker-entrypoint-initdb.d`.

---

## Troubleshooting

**"JWT_SECRET environment variable is required"**
```bash
echo "JWT_SECRET=$(openssl rand -hex 32)" >> .env && make restart
```

**Driver container doesn't start after creating a gateway**
```bash
docker images | grep industrial-driver   # check images exist
make start                               # builds images if missing
```

**Login fails with "Invalid Credentials"**
```bash
docker compose logs core-api | grep "Bootstrap"
# If no admin was seeded: make clean && make start
```

**Edge shows "Offline" in dashboard**
```bash
# Check edge is publishing heartbeats every 30s to sys/edge/{org_id}/ping
# Check MQTT credentials match what's in the edge .env
docker compose logs mosquitto | grep "org-"
```

**Webhook deliveries failing**
```bash
# Check webhook URL is publicly reachable
# Check signature verification in your receiver
curl -X POST https://your-receiver.com/hook -d '{"test":true}'
# Last error is stored per webhook — check via GET /api/organizations/:id/webhooks
```

**Follow logs**
```bash
make logs                           # all services
docker compose logs -f core-api     # API only
docker compose logs -f mosquitto    # MQTT broker
```

**Full reset (deletes all data)**
```bash
make clean && make start
```

---

## Contributing

1. Fork the repository
2. Create a feature branch: `git checkout -b feature/my-feature`
3. Commit and push
4. Open a Pull Request

Issues: https://github.com/inferis995/openedge/issues

---

## License

MIT License — see [LICENSE](LICENSE).

---

<div align="center">
Made with ❤️ for the Industrial IoT Community
</div>
