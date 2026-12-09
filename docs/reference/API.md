# REST API

The interactive Swagger UI is served by core-api at `/swagger/index.html`; the
spec is generated from the handlers' annotations into [api/](api/) (`make swagger`, checked
in CI). It covers the core endpoints; every module documents its own routes in its guide
under [docs/modules/](../modules/).

Base URL: `https://your-domain.com` (production) or `http://localhost:8081` (dev)

## Authentication & Profile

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


## Organizations & Invites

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


## Webhooks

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


## i3X Access API (CESMII Standard)

Base path: `/api/i3x/v1/`

Vendor-neutral REST interface compatible with the **CESMII i3X v1** specification.

### ID Format

| Type | Format | Example |
|------|--------|---------|
| Organization | `org-{n}` | `org-1` |
| Site | `site-{n}` | `site-3` |
| Area | `area-{n}` | `area-7` |
| Gateway | `gw-{n}` | `gw-2` |
| Tag / Property | `tag-{n}` | `tag-42` |

### Quality Codes

| Value | Meaning |
|-------|---------|
| `192` | Good |
| `64` | Uncertain |
| `0` | Bad |

### Endpoints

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

### Example — Login and read equipment

```bash
TOKEN=$(curl -s -X POST https://app.yourdomain.com/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin123"}' \
  | python3 -c "import sys,json; print(json.load(sys.stdin)['token'])")

curl -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: 1" \
  https://app.yourdomain.com/api/i3x/v1/equipment
```


## AI-Ops Endpoints

```
GET /api/aiops/summary?hours=24
    Org-wide snapshot: tag stats, alarm counts, gateway totals

GET /api/aiops/anomalies?tag_id=5&window_hours=168&baseline_days=30
    Z-score anomaly detection (threshold: |z| ≥ 2.5)

GET /api/aiops/alarms/digest?hours=24
    Alarm digest grouped by severity
```


## Standard Endpoints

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

## Tag Import Format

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

## WebSocket

```
wss://app.yourdomain.com/ws/realtime
```

Real-time tag values, alarm notifications, system events. One message per tag update, filtered by org.
