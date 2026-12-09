# Quick start

Run OpenEdge on one machine with Docker, sign in and connect the first PLC.
For production installations see [deploy/DEPLOYMENT.md](../deploy/DEPLOYMENT.md).

## Prerequisites

**Docker Desktop** — [download here](https://www.docker.com/products/docker-desktop/)

**`make`**:

| OS | Command |
|----|---------|
| Ubuntu / Debian | `sudo apt install make` |
| RHEL / Fedora | `sudo dnf install make` |
| Mac | `xcode-select --install` |
| Windows | Use `windows/openedge.bat` — no make needed |

## Start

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

## Local Service Ports

| Service | Port |
|---------|------|
| Web UI | 3000 |
| Core API | 8081 |
| MQTT Broker | 18830 |
| PostgreSQL | 5432 |
| Redis | 6379 |

## Configuration

## Environment Variables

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

## SMTP (for invite emails and password reset)

Set in the UI after first login: **System → Settings → Notifications**

| Setting | Example |
|---------|---------|
| SMTP Host | smtp.gmail.com |
| SMTP Port | 587 (STARTTLS) or 465 (TLS) |
| Username | your@gmail.com |
| Password | Gmail App Password |
| From | noreply@yourdomain.com |

Without SMTP, invites and password resets still work — the token URL is logged by core-api and can be sent manually.

## System requirements

| | Minimum | Recommended (100+ tags, 5+ orgs) |
|-|---------|----------------------------------|
| CPU | 2 cores | 4 cores |
| RAM | 4 GB | 8 GB |
| Disk | 20 GB SSD | 100 GB SSD |

## Next steps

- The guided **New plant** wizard in the sidebar creates a site, an area, a gateway and its tags.
- Import tags in bulk: [reference/API.md](../reference/API.md#tag-import-format).
- A realistic demo plant in one command: [scripts/demo](../../scripts/demo/README.md).
- Roles and the customer onboarding flow: [ROLES_AND_ONBOARDING.md](ROLES_AND_ONBOARDING.md).
- Something does not work: [TROUBLESHOOTING.md](TROUBLESHOOTING.md).
