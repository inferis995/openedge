# Script

Script operativi. Ognuno inizia con un commento che dice cosa fa e come
eseguirlo.

| Script | Cosa fa |
|---|---|
| `backup.sh` | Backup del database in `backups/`, riletto e con checksum; cifrato con age se `BACKUP_AGE_RECIPIENT` è impostato (`make backup-now`) |
| `restore.sh` | Ripristina un backup con lo stack acceso, provandolo prima in un database nuovo (`make restore BACKUP=…`, `restore-test`, `restore-undo`) |
| `backup-full.sh`, `restore-full.sh` | Un archivio cifrato con tutto quello che serve per ricostruire il server, e la ricostruzione (`make backup-full`, `make restore-full`) |
| `backup-to-usb.sh` | Copia gli ultimi backup su un disco USB o un NAS montato, e li rilegge (`make backup-to-usb`) |
| `update-onprem.sh` | Aggiorna l'installazione, e torna indietro se la nuova versione non funziona (`make update`, `update-rollback`) |
| `setup-env.sh` | Crea `.env` e ne genera le password; ciò che è già impostato resta com'è (`make setup-env`) |
| `offline-bundle.sh`, `offline-install.sh` | Un file solo per installare o aggiornare un server senza internet (`make offline-bundle`) |
| `preflight.sh` | Controlla `.env`: `--onprem` o `--cloud`, altrimenti lo capisce da solo (`make preflight`, `make vps-up`) |
| `lib/common.sh` | Funzioni comuni agli script qui sopra |
| `install-kiosk-linux.sh` | Trasforma un PC Linux in un chiosco sulla web UI (`make kiosk-linux`) |
| `govulncheck-gate.sh`, `npm-audit-gate.sh` | Controlli sulle dipendenze eseguiti dalla CI ([docs/development/DEPENDENCY-SECURITY.md](../docs/development/DEPENDENCY-SECURITY.md)) |
| `eu-scaling-alarm-review.sql` | Revisione in sola lettura prima di aggiornare un impianto con la scalatura in unità ingegneristiche ([docs/reference/EU_SCALING.md](../docs/reference/EU_SCALING.md)) |
| `demo/` | Popola un impianto dimostrativo realistico ([demo/README.md](demo/README.md)) |

Backup, ripristino e aggiornamento, passo per passo:
[docs/deploy/DISASTER_RECOVERY.md](../docs/deploy/DISASTER_RECOVERY.md). La loro prova
su uno stack vero è `test/backup/run.sh`.

Servizio Windows, chiosco e menu di gestione: [`windows/`](../windows/README.md).

## eu-scaling-alarm-review.sql

```bash
psql "$DATABASE_URL" -f scripts/eu-scaling-alarm-review.sql
```
