# Script

Script operativi. Ognuno inizia con un commento che dice cosa fa e come
eseguirlo.

| Script | Cosa fa |
|---|---|
| `backup.sh` | `pg_dump` del database in `backups/`, con rotazione solo dopo un dump riuscito (`make backup-now`) |
| `backup-to-usb.sh` | Copia gli ultimi backup su un disco USB (`make backup-to-usb`) |
| `restore.sh` | Ripristina un dump (`make restore BACKUP=…`) |
| `update-onprem.sh` | Aggiorna un'installazione on-prem (`make update`) |
| `preflight.sh` | Controlla `.env` e l'host prima di un avvio su VPS (`make vps-up`) |
| `install-kiosk-linux.sh` | Trasforma un PC Linux in un chiosco sulla web UI (`make kiosk-linux`) |
| `govulncheck-gate.sh`, `npm-audit-gate.sh` | Controlli sulle dipendenze eseguiti dalla CI ([docs/development/DEPENDENCY-SECURITY.md](../docs/development/DEPENDENCY-SECURITY.md)) |
| `eu-scaling-alarm-review.sql` | Revisione in sola lettura prima di aggiornare un impianto con la scalatura in unità ingegneristiche ([docs/reference/EU_SCALING.md](../docs/reference/EU_SCALING.md)) |
| `demo/` | Popola un impianto dimostrativo realistico ([demo/README.md](demo/README.md)) |

Servizio Windows, chiosco e menu di gestione: [`windows/`](../windows/README.md).

## eu-scaling-alarm-review.sql

```bash
psql "$DATABASE_URL" -f scripts/eu-scaling-alarm-review.sql
```
