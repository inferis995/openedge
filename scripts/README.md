# Scripts

Operational scripts. Each one starts with a comment that says what it does
and how to run it.

| Script | What it does |
|---|---|
| `backup.sh` | `pg_dump` of the database into `backups/`, rotated only after a good dump (`make backup-now`) |
| `backup-to-usb.sh` | Copies the latest backups to a USB drive (`make backup-to-usb`) |
| `restore.sh` | Restores a dump (`make restore BACKUP=…`) |
| `update-onprem.sh` | Updates an on-prem installation (`make update`) |
| `preflight.sh` | Checks `.env` and the host before a VPS start (`make vps-up`) |
| `install-kiosk-linux.sh` | Turns a Linux PC into a kiosk on the web UI (`make kiosk-linux`) |
| `govulncheck-gate.sh`, `npm-audit-gate.sh` | Dependency gates run by CI ([docs/development/DEPENDENCY-SECURITY.md](../docs/development/DEPENDENCY-SECURITY.md)) |
| `eu-scaling-alarm-review.sql` | Read-only review before upgrading a plant with engineering-unit scaling ([docs/reference/EU_SCALING.md](../docs/reference/EU_SCALING.md)) |
| `clean_mqtt.bat` | Windows: clears the broker's retained messages |
| `demo/` | Seeds a realistic demo plant ([demo/README.md](demo/README.md)) |

Windows service, kiosk and management menu: [`windows/`](../windows/README.md).

## eu-scaling-alarm-review.sql

```bash
psql "$DATABASE_URL" -f scripts/eu-scaling-alarm-review.sql
```
