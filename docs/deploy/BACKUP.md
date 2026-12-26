# Backup e ripristino

OpenEdge fa da solo il backup del proprio database, lo controlla, lo copia
fuori dal server se glielo si chiede, e una volta al mese prova che si possa
davvero ripristinare. Tutto si configura in **Impostazioni → Sistema →
Backup** (solo amministratori della piattaforma: un backup contiene i dati di
tutte le organizzazioni). Le modifiche valgono da subito, senza riavvii.

Per lavorare dal server, senza interfaccia, ci sono `scripts/backup.sh` e
`scripts/restore.sh`: usano lo stesso formato, quindi un file fatto da una parte
si ripristina dall'altra.

**Cosa c'è nel backup**: tutto il database (configurazione, utenti, storico,
allarmi, documenti). **Cosa non c'è**: il file `.env` del server. Tienine una
copia altrove: senza `ENCRYPTION_KEY` le password salvate nel database non si
leggono più ([che cosa succede](DISASTER_RECOVERY.md#se-la-encryption_key-è-persa)).

## Orario

- L'orario è un'espressione cron a cinque campi nell'**ora del server**: il fuso è
  quello di `TZ` nel `.env` (`Europe/Rome` se non è impostato; UTC se core-api
  gira senza `TZ`). La pagina mostra quale fuso sta usando. Un orario che il
  passaggio all'ora legale salta (le 2:00) quella notte vale alle 3:00.
- Un backup saltato perché il server era spento parte circa 5 minuti dopo
  l'avvio.
- Un backup non riuscito viene ritentato dopo 30 minuti, poi dopo 2 ore, poi
  all'orario normale. Uno interrotto (un blackout, core-api terminato) è un backup non
  riuscito: al riavvio la pagina lo mostra, arriva una notifica e viene ritentato.
- Un backup o un ripristino per volta. In una coppia ad alta affidabilità i
  backup li fa solo il server attivo, sul proprio disco: con una copia remota
  si trovano nello stesso posto quelli di tutti e due.
- Mentre un backup legge il database, la conservazione e la compressione dello
  storico aspettano e ripartono entro 10 minuti dalla fine: insieme a un backup
  fermerebbero letture e scritture dei tag fino alla sua fine. Vale anche per
  `scripts/backup.sh`.

## I file

`openedge_<database>_<AAAAMMGG_hhmmss>.sql.gz`, con accanto un `.sha256`; `.age`
in fondo se cifrato. Il file prende questo nome solo dopo essere stato riletto
fino alla fine: un file con questo nome è completo.

Stanno nel volume Docker `backups` (`/backups` dentro core-api), non in
`./backups` del server, che è la cartella di `scripts/backup.sh`:

```bash
docker compose exec core-api ls -lh /backups                  # elenco
docker compose cp core-api:/backups/<file> .                  # portarne uno fuori
docker compose cp <file> core-api:/backups/                   # metterne uno dentro: compare nella pagina
docker compose exec -u root core-api chown openedge:openedge /backups/<file>   # e core-api lo può leggere
```

Dopo ogni backup riuscito vengono eliminati quelli più vecchi dei giorni di
conservazione. L'ultimo backup buono non viene mai eliminato, nemmeno a mano: gli
altri file della cartella contano solo se sono stati verificati, o se lo sono prima
di eliminare questo.

## Cifratura

Serve quando i backup escono dal server (copia remota, chiavetta, NAS).

```bash
# su un ALTRO computer (https://github.com/FiloSottile/age)
age-keygen -o age-key.txt      # stampa anche la chiave pubblica: age1...
```

Nella pagina va solo la chiave **pubblica** (`age1…`). Il file `age-key.txt` va
conservato in due posti fuori dal server: **senza quello nessuno può leggere i
backup**. La chiave privata viene chiesta al momento del ripristino, usata e
dimenticata. Si possono indicare più chiavi pubbliche, separate da una virgola: ognuna
apre il backup da sola.

## Copia remota (S3)

Dopo ogni backup una copia va su uno storage compatibile con S3 (AWS S3, MinIO,
Backblaze B2, Wasabi, Cloudflare R2…). L'invio è verificato con dimensione e
checksum. Se la copia non riesce, il backup locale resta valido, la pagina e
le notifiche lo dicono, e la copia viene ritentata ai backup successivi per 7
giorni.

| Campo | Cosa mettere |
|---|---|
| Indirizzo | `https://host[:porta]`, senza il bucket. Vuoto per AWS |
| Cartella nel bucket | facoltativa; una diversa per ogni impianto se il bucket è lo stesso |
| Indirizzo del bucket | «Automatico» va quasi sempre bene; «Nel percorso» per gli storage in casa senza DNS dedicato |
| Conservazione remota | giorni; 0 = come i backup locali |

**Prova la connessione** scrive, rilegge ed elimina un file piccolo, prima di
salvare. La chiave segreta è salvata cifrata (serve `ENCRYPTION_KEY` nel `.env`)
e non viene più mostrata.

- Consigliata una chiave che **non può eliminare** (o un bucket con object lock):
  chi entra nel server non può cancellare le copie. In quel caso le copie
  vecchie si eliminano con una regola di scadenza del bucket.
- Uno storage sulla rete interna può essere bloccato dalla politica delle
  connessioni in uscita (Impostazioni → Sicurezza): si autorizza con
  `OPENEDGE_OUTBOUND_ALLOW=<ip>:<porta>` nel `.env`.

## Ripristinare

Da un file dell'elenco, da una copia remota o da un file del proprio computer
(anche i `.zip` delle versioni precedenti). Cosa succede:

1. si controllano il file e lo spazio libero;
2. il backup viene caricato in un **nuovo** database, portato alla versione
   installata e controllato (utenti, storico, numero di righe di ogni tabella);
3. solo allora i due database si scambiano il nome, e core-api si riavvia da
   solo. L'impianto lavora sul database attuale fino a questo momento.

Se qualcosa va storto prima dello scambio, **il database in uso non è stato
toccato** e la pagina dice perché.

Serve spazio, sul disco di PostgreSQL, per una seconda copia del database: se
non basta il ripristino non comincia e dice quanto ne serve. I database di prima
di altri ripristini (qui sotto) occupano il loro spazio finché non si eliminano;
la copia lasciata a metà da un ripristino interrotto viene eliminata al riavvio di
core-api, e comunque prima di misurarlo. Una copia remota o un file del proprio
computer passano dalla cartella dei backup: se lì non ci stanno il ripristino si
ferma e lo dice, prima di riempire il disco.

Si fa un'operazione alla volta: mentre OpenEdge sta facendo un backup, un
ripristino o una prova, `scripts/restore.sh` aspetta che finisca, al massimo 30
minuti (`RESTORE_WAIT_SECONDS`); mentre lavora lo script, OpenEdge risponde che
un'altra operazione è in corso.

### Dopo il ripristino

Il database di prima resta sul server come `<database>_before_restore_<data>`,
finché non lo elimina l'amministratore: anche dopo altri ripristini. Dopo un
ripristino sbagliato e uno giusto, quello scritto dopo l'ultimo backup è solo nel
primo dei due. La pagina li elenca tutti con lo spazio che occupano.

Quando i dati ripristinati sono stati controllati, si eliminano dalla pagina
(oppure con `./scripts/restore.sh --drop-previous <database>`; senza nome, tutti).
Per tornare indietro: `./scripts/restore.sh --undo`, che rimette l'ultimo, o
`--undo <database>` per uno preciso.

I servizi si ricollegano da soli e rileggono la configurazione. Se qualcosa
mostra ancora dati vecchi: «riavvia i servizi» nella pagina, o
`docker compose restart`.

### File grandi

Dal browser il file viene inviato a pezzi da 8 MB: non incontra i limiti di
dimensione o di durata dei proxy (nginx, Traefik, Caddy, Cloudflare) e se cade
la connessione riprende da dove era arrivato: ci prova da solo per mezz'ora, poi
si ferma e **Continua l'invio** lo riprende, finché la finestra resta aperta.
Chiudere la finestra lo annulla; un riavvio di core-api durante l'invio lo fa
ricominciare. Il limite è 100 GB (`BACKUP_UPLOAD_MAX_GB` nel `.env`). Per file
molto grandi è più veloce copiarli nel volume, come sopra, e ripristinarli
dall'elenco.

`POST /api/system/restore` con il file in una sola richiesta funziona ancora, per
gli script: con Traefik (`docker-compose.vps.yml`, Coolify) una richiesta deve
finire entro i suoi 60 secondi, quindi lì conviene l'invio a pezzi.

## Prova di ripristino automatica

Di notte (tra le 0 e le 6, ora del server) l'ultimo backup viene ripristinato in
un database temporaneo, controllato con gli stessi controlli di un ripristino
vero ed eliminato. Di serie una volta al mese; si può scegliere ogni settimana o
mai, e farla partire a mano. Il database in uso non viene toccato.

La durata mostrata è il tempo di ripristino **misurato** su questo server: è il
numero da scrivere nel piano di continuità, e l'elenco delle prove è l'evidenza
che NIS2 e le normative di settore chiedono (`GET /api/system/backup/runs`).

- Senza spazio per una seconda copia la prova non viene eseguita (non è un
  errore) e viene ritentata la notte dopo.
- Con i backup cifrati il server non possiede la chiave privata: verifica quelli
  che ha fatto dall'ultimo avvio, con una chiave usa e getta tenuta solo in
  memoria; altrimenti ne fa uno nuovo e prova quello.

## Accorgersi di un problema

- La pagina mostra l'ultimo backup riuscito, l'errore dell'ultimo non riuscito e
  l'esito dell'ultima prova.
- Un backup automatico o una prova non riusciti, e un ripristino interrotto da un
  arresto del server, arrivano sui canali di Impostazioni → Notifiche.
- Per Prometheus, core-api espone:

| Metrica | Significato |
|---|---|
| `openedge_backup_enabled` | 1 se i backup automatici sono attivi |
| `openedge_backup_last_success_timestamp_seconds` | quando è finito l'ultimo backup riuscito (0: mai) |
| `openedge_backup_last_run_failed` | 1 se l'ultimo backup non è riuscito |
| `openedge_backup_interval_seconds` | l'attesa più lunga tra due backup prevista dall'orario |
| `openedge_backup_offsite_missing` | backup degli ultimi 7 giorni senza copia remota |
| `openedge_backup_restore_test_interval_seconds` | ogni quanto si fa la prova di ripristino (0: disattivata) |
| `openedge_backup_restore_test_last_success_timestamp_seconds` | ultima prova di ripristino riuscita |
| `openedge_backup_restore_test_duration_seconds` | quanto è durata |

`openedge_backup_last_timestamp_seconds` (il file più recente nella cartella) resta
com'era.

## API

Tutte per l'amministratore globale, sotto `/api/system`.

| | |
|---|---|
| `GET /backup/status` | stato, operazione in corso, ultimi esiti |
| `POST /backup/run`, `POST /backup/test` | backup / prova di ripristino. Rispondono alla fine; con `?async=1` subito, e si seguono con `status` |
| `GET /backup/catalog`, `GET /backup/runs`, `GET /backup/audit` | file, operazioni, registro |
| `GET`, `DELETE /backup/files/<file>` | scaricare, eliminare |
| `GET /backup` | fa un backup e lo scarica |
| `GET /backup/remote`, `POST /backup/s3/test` | copie remote, prova della connessione |
| `POST /restore/start` | `{"file"\|"remote"\|"upload": "…", "identity": "<chiave privata>"}` |
| `POST /restore/uploads`, `PUT /restore/uploads/<id>?offset=N`, `DELETE …` | invio a pezzi |
| `POST /restore` | ripristino con il file in una sola richiesta (`file`, `identity`) |
| `DELETE /restore/previous/<database>` | elimina il database di prima del ripristino |
| `GET`, `PUT /backup/settings` | orario e conservazione in forma breve (compatibilità); tutte le voci sono le chiavi `backup_*` di `/settings` |
