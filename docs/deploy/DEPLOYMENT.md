# Deployment

How to install OpenEdge for production: on the customer's machine (on-prem), on a VPS
with Traefik, or on Coolify. High availability, go-live checks and the operator's
daily guide are separate pages:

- [HIGH_AVAILABILITY.md](HIGH_AVAILABILITY.md): active/standby servers
- [GO-LIVE.md](GO-LIVE.md): the checklist before a plant goes live
- [ONPREM_OPERATOR_GUIDE.md](ONPREM_OPERATOR_GUIDE.md): the operator's 10-minute reference

## On-Premise (recommended for factories)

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

## Cloud / SaaS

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


## Coolify (Recommended)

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


## Self-Hosted VPS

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


## Local / On-Prem

```bash
make start     # build + start
make up        # start (images already built)
make down      # stop
make restart   # stop + start
make logs      # follow logs
make clean     # stop + delete all data (irreversible)
```

**Windows** — use `windows/openedge.bat` (interactive menu, no make needed).


## Monitoring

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

## Database schema and migrations

Every schema change is applied at startup by core-api (`runAutoMigrations()` in
`internal/db/db.go`), on new and on existing databases alike: no manual SQL is needed
when upgrading. `migrations/*.sql` is only the base schema PostgreSQL loads once on an
empty data directory; see [migrations/README.md](../../migrations/README.md).
