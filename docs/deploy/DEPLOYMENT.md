# Installazione

Come installare OpenEdge per la produzione: sulla macchina del cliente
(on-prem), su un VPS con Traefik o su Coolify. Alta affidabilità, controlli di
go-live e guida quotidiana dell'operatore sono pagine separate:

- [HIGH_AVAILABILITY.md](HIGH_AVAILABILITY.md): server attivo/standby
- [GO-LIVE.md](GO-LIVE.md): la checklist prima che un impianto vada in produzione
- [DISASTER_RECOVERY.md](DISASTER_RECOVERY.md): backup, ripristino, server perso, aggiornamenti
- [ONPREM_OPERATOR_GUIDE.md](ONPREM_OPERATOR_GUIDE.md): il riferimento da 10 minuti per l'operatore

## On-premise (consigliato per gli stabilimenti)

Tutto gira sulla macchina Linux o Windows del cliente. Nessuna dipendenza dal
cloud.

**Linux (consigliato)**
```bash
# 1. Clonare e configurare
git clone https://github.com/inferis995/openedge.git /opt/openedge
cd /opt/openedge
make setup-env          # crea .env con tutti i segreti generati per questo server

# 2. Primo avvio (compila le immagini, avvia i servizi)
make start

# 3. Attivare TLS (facoltativo ma consigliato)
make onprem-tls         # Caddy con CA interna, HTTPS su :443

# 4. Installare come servizio di sistema (avvio automatico al boot)
sudo make install-service

# 5. Backup: quelli automatici sono già attivi (ogni notte alle 03:00, docs/deploy/BACKUP.md).
#    Una seconda copia in ./backups, da aggiungere a cron:
./scripts/backup.sh 30  # conserva 30 giorni
```

**Windows**
```powershell
.\windows\openedge.bat start
# crea .env con i segreti, compila le immagini, avvia

# Da un PowerShell con privilegi elevati nella cartella del repository:
.\windows\install-service.ps1
# Registra OpenEdge come servizio Windows (avvio al boot, prima del login)
```
Che cosa è supportato su Windows, e che cosa no: [windows/README.md](../../windows/README.md).

## Cloud / SaaS

Due opzioni, a seconda che l'edge giri sullo stesso server o su macchine
separate in stabilimento:

**Solo server** (gli edge agent si collegano da remoto via MQTT TLS):
```bash
make vps-up          # Traefik + Let's Encrypt; sull'host solo 80, 443 e 8883
```

Il monitoraggio **non** ne fa parte: `make vps-up-monitoring` lo aggiunge e
pubblica Grafana su `grafana.$PUBLIC_HOST`, che richiede un proprio record DNS
e una propria password. Serve Docker Compose 2.24 o successivo: `make vps-up`
lo verifica e lo segnala.

**Tutto in uno** (driver-manager sullo stesso VPS: demo, piccole installazioni):
```bash
make vps-up-edge     # aggiunge driver-manager allo stack del VPS
```

Per l'installazione su Coolify: usare `docker-compose.coolify.yml`. Attivare il
profilo `edge` per includere driver-manager nella stessa istanza Coolify.


## Coolify (consigliato)

Coolify gestisce automaticamente HTTPS, Let's Encrypt e il reverse proxy.

**1. Installare Coolify su un VPS** (un Hetzner CX22 da circa 4 €/mese va benissimo):
```bash
curl -fsSL https://cdn.coollabs.io/coolify/install.sh | bash
# Aprire https://YOUR-VPS-IP:8000 e creare l'account Coolify
```

**2. Configurare il DNS**: `app.yourdomain.com → A → YOUR-VPS-IP`

**3. Installare in Coolify**:
- New Project → New Resource → Public Repository, ramo `master`, Build Pack
  "Docker Compose", file `/docker-compose.coolify.yml`. Non basta incollare il
  file: servono le cartelle `mosquitto/` e `migrations/` del repository
- Impostare nella UI di Coolify `PUBLIC_HOST`, `POSTGRES_PASSWORD`,
  `MQTT_ADMIN_PASSWORD`, `REDIS_PASSWORD`, `JWT_SECRET`, `ENCRYPTION_KEY`
  (esattamente 32 caratteri: `openssl rand -hex 16`) e
  `OPENEDGE_INITIAL_ADMIN_PASSWORD`
- Impostare il dominio su `https://app.yourdomain.com` → Deploy

**4. MQTT/TLS (porta 8883)**: incollare `deploy/coolify-traefik-mqtt.yml` in:
- Coolify → Settings → Traefik → Dynamic Configuration
- Coolify → Settings → Traefik → Port Mappings → aggiungere `8883:8883`

Risultato: `https://app.yourdomain.com` (UI) + `mqtts://app.yourdomain.com:8883` (dispositivi edge).

**5. Tutto in uno** (facoltativo: driver-manager su Coolify):
aggiungere `COMPOSE_PROFILES=edge` alle variabili d'ambiente nella UI di
Coolify, poi ripetere il deploy.


## VPS self-hosted

Un solo comando installa Docker, configura il firewall, imposta il servizio
systemd e avvia tutto:

```bash
git clone https://github.com/inferis995/openedge.git
cd openedge
bash deploy/cloud-init.sh
# Chiede dominio, e-mail, password dell'amministratore, poi procede da solo
```

Oppure a mano con l'overlay cloud:

```bash
cp .env.cloud.example .env
# Modificare PUBLIC_HOST e ACME_EMAIL
docker compose -f docker-compose.yml -f docker-compose.vps.yml up -d
```


## Locale / on-prem

```bash
make start     # compila + avvia
make up        # avvia (immagini già compilate)
make down      # ferma
make restart   # ferma + avvia
make logs      # segue i log
make clean     # ferma + cancella tutti i dati (irreversibile)
```

**Windows**: usare `windows/openedge.bat` (menu interattivo, `make` non serve).

### Con le immagini pubblicate, senza compilare

Le stesse immagini firmate del rilascio, su ogni server. In `.env` la versione,
`OPENEDGE_IMAGE_TAG=4.0.0`, e la cartella alla stessa versione (`git checkout v4.0.0`):

```bash
docker compose -f docker-compose.yml -f docker-compose.ghcr.yml pull
docker compose -f docker-compose.yml -f docker-compose.ghcr.yml up -d
```

Da lì in poi `make update` passa al rilascio più recente. Senza accesso a GitHub, un
registro interno si indica con `OPENEDGE_IMAGE_REGISTRY=registro.interno/openedge-`.

### Su un server senza internet

Le reti degli impianti spesso non arrivano a internet. Si prepara un file solo, con le
immagini di un rilascio e tutto il resto, su un PC che ci arriva e che ha Docker:

```bash
make offline-bundle RELEASE=4.0.0                    # tutti i driver, HTTPS e monitoraggio
make offline-bundle RELEASE=4.0.0 DRIVERS="modbus s7" WITH="forecast" OUTPUT=/media/chiavetta
```

Se sul PC c'è `cosign` controlla anche le firme delle immagini. Sul server serve solo
Docker con il plugin compose (2.24.4 o più recente); `make`, git e internet no:

```bash
tar -xf openedge-4.0.0-offline-amd64.tar
sudo openedge-4.0.0-offline-amd64/install.sh          # in /opt/openedge, o la cartella indicata
```

Controlla che la copia sia integra, carica le immagini, genera le password, avvia e
mostra l'accesso. **Con il pacchetto di una versione più recente lo stesso comando
aggiorna**: fa prima un backup e torna indietro da solo se la nuova versione non
funziona, come `make update` ([Aggiornare e tornare indietro](DISASTER_RECOVERY.md#aggiornare-e-tornare-indietro)).

Il file `.tar.sha256` accanto al pacchetto serve a chi lo riceve per altra via:
`sha256sum -c openedge-4.0.0-offline-amd64.tar.sha256`. I pesi del modello Timestral
si portano a parte ([Previsioni](../modules/FORECASTING.md#server-senza-internet)).

### Le immagini di PostgreSQL, Redis, Mosquitto e Caddy

Hanno una versione precisa nei file compose e cambiano con gli aggiornamenti di
OpenEdge. Per usarne un'altra senza toccare i file: `TIMESCALEDB_IMAGE`,
`REDIS_IMAGE`, `MOSQUITTO_IMAGE`, `CADDY_IMAGE` in `.env`. TimescaleDB può solo andare
avanti: un'immagine più vecchia della versione che è nel database non lo apre.


## Esportazioni lunghe dietro un proxy

Un'esportazione dello storico viene preparata per intero prima di essere
inviata ([HISTORIAN.md](../modules/HISTORIAN.md#esportare)): milioni di righe
sono minuti in cui sulla connessione non passa un byte. Il server web di
OpenEdge aspetta 15 minuti su `/api/history/export`, un'ora su backup e
ripristino; Traefik e Caddy, come li configura OpenEdge, non hanno un limite.
Un altro proxy davanti, sì, e di solito è di 60 secondi: il download finisce
con un `504`.

```nginx
# nginx del cliente davanti a OpenEdge
location = /api/history/export {
    proxy_pass         https://openedge.interno;
    proxy_set_header   Host $host;
    proxy_read_timeout 15m;
    proxy_buffering    off;
}
```

Su HAProxy è `timeout server 15m` nel backend, su un bilanciatore cloud
l'*idle timeout*. Dove non si può alzare (alcune CDN si fermano a 100
secondi) conviene esportare un periodo più breve o valori a intervalli, che
sono molte meno righe, oppure usare `openedge history export` dalla rete
interna.

Il file sta nella cartella temporanea del container di core-api finché non è
stato inviato: un CSV di 5 milioni di righe occupa circa 500 MB.

## Monitoraggio

core-api controlla da solo il server e avvisa sui canali di Impostazioni →
Notifiche. Il profilo `monitoring` aggiunge misure, grafici, log e una
quarantina di regole di avviso:

```bash
make monitoring-up           # on-prem: Prometheus, Grafana, Alertmanager, Loki, Alloy e 3 exporter
make vps-up-monitoring       # VPS: lo stesso, con i requisiti aggiuntivi
make monitoring-test-alert   # manda un avviso di prova ai canali configurati
make monitoring-down         # ferma il monitoraggio, non l'impianto
```

Dove arrivano gli avvisi si decide con le variabili `ALERTMANAGER_*` di `.env`:
[Monitoraggio e avvisi](MONITORING.md), che dice anche cosa fare per ognuno.

Sul VPS il monitoraggio è **su richiesta** come on-prem: `make vps-up` non lo
avvia. Con il profilo attivo, Grafana è pubblicato su
`https://grafana.YOUR_DOMAIN`, che richiede **un proprio record DNS A** e un
vero `GRAFANA_ADMIN_PASSWORD` in `.env`: `scripts/preflight.sh
--with-monitoring` rifiuta il segnaposto, perché quel Grafana è raggiungibile
da internet e può interrogare il datasource.

Metriche di core-api (`/metrics`) che dicono se qualcosa intorno non risponde:

| Metrica | |
|---|---|
| `openedge_mqtt_connected`, `openedge_redis_connected` | 1 quando il collegamento c'è |
| `openedge_mqtt_subscriptions_pending` | iscrizioni che il broker non ha ancora confermato: 0 a regime |
| `openedge_live_values_dropped_total` | valori in tempo reale scartati perché ne arrivavano più di quanti se ne trattino (lo storico non ne risente) |
| `openedge_websocket_messages_dropped_total` | messaggi non inviati a browser troppo lenti |
| `openedge_notifications_total{channel,result}`, `openedge_notifications_pending` | notifiche inviate, ritentate, fallite, in attesa |
| `openedge_panics_recovered_total{where}` | errori interni che non hanno fermato il processo: sono difetti, da segnalare |

## Quando il broker o Redis non rispondono

core-api si avvia e lavora anche senza: API, storico e configurazione restano
disponibili. Al ritorno del broker iscrizioni, metadati dello Unified Namespace,
allarmi e comandi riprendono da soli, senza riavvii.

- **Senza broker** `/ready` risponde 200 con `"status":"degraded"` e il motivo.
- **Senza Redis** `/ready` risponde 503 e i gateway risultano *sconosciuti*, non
  fuori linea; i valori in tempo reale tornano da soli quando Redis risponde di
  nuovo.
- **Password di Redis** (`REDIS_PASSWORD`): la genera `make setup-env`, anche su
  un'installazione che non l'aveva. Per cambiarla basta scriverne un'altra in
  `.env` e ripetere `make up`: Redis tiene solo i valori correnti.
- **Volume di Mosquitto perso o broker nuovo**: i login MQTT di organizzazioni,
  interfaccia web e sistemi esterni, con password e permessi, vengono ricreati
  dal database entro un minuto. Il database e la `ENCRYPTION_KEY` bastano.
- **Modifiche alla configurazione fatte senza broker**: ogni driver confronta la
  propria configurazione con il database una volta al minuto e si aggiorna da
  solo.

## Che cosa può fare un driver

Un driver parla con apparecchi che OpenEdge non controlla. Se un apparecchio
compromesso ne sfruttasse un difetto, dal driver si raggiungerebbe solo quello
che il driver usa:

| | che cosa riceve |
|---|---|
| Database | un ruolo suo, `<database>_openedge_driver`: legge gateway, tag e soglie, scrive allarmi, scansioni e registro delle attività. Non vede utenti, password, token né le altre tabelle; delle impostazioni vede solo quelle dei driver |
| `ENCRYPTION_KEY` | mai. Riceve una chiave ricavata da quella per il suo gateway (`GATEWAY_KEY`): apre la password del suo apparecchio, il suo certificato OPC UA, le chiavi dei suoi contatori, e nient'altro |
| Broker | il login dell'organizzazione del gateway (`DRIVER_MQTT_CREDENTIALS`) |
| Redis | niente: non riceve la password (il driver Redis usa quella dell'apparecchio che legge) |
| Server | nessun privilegio Linux (`cap_drop: ALL`, `no-new-privileges`), utente non root, disco in sola lettura tranne la sua coda, al massimo 512 processi |

Il ruolo lo crea `driver-manager` al primo avvio, con una password ricavata da
quella del server: non c'è niente da configurare, e cambiando la password del
database cambia anche questa. I permessi sulle tabelle nuove arrivano con gli
aggiornamenti, e dopo un ripristino si ridanno da soli.

Se il ruolo del server non può creare ruoli (un PostgreSQL gestito da altri), i
driver usano il login del server e il log di `driver-manager` lo dice: dare
`CREATEROLE` a quel ruolo, oppure `DRIVER_DB_CREDENTIALS=platform` se va bene
così. Un driver può leggere indirizzi e impostazioni di tutti i gateway del
database, non solo del suo, ma non le loro password, che sono cifrate con la
chiave di ciascuno. Senza una `ENCRYPTION_KEY` di 32 caratteri le password
restano in chiaro: si cifrano da sole al primo avvio con la chiave.

## Schema del database e migrazioni

Ogni modifica allo schema viene applicata all'avvio da core-api
(`runAutoMigrations()` in `internal/db/db.go`), sui database nuovi come su
quelli esistenti: non serve SQL manuale per aggiornare. `migrations/*.sql` è
solo lo schema di base che PostgreSQL carica una volta su una cartella dati
vuota; vedere [migrations/README.md](../../migrations/README.md).

Durante un aggiornamento:

- `GET /health` risponde 200 appena il processo è avviato; `GET /ready`
  risponde 503, con il motivo, finché le migrazioni non sono finite. **Per
  sapere se un aggiornamento è riuscito si guarda `/ready`**, non `/health`.
- Le migrazioni girano su una connessione dedicata, una sola istanza alla
  volta, senza limite di durata per istruzione. Se una tabella è bloccata (per
  esempio da un `pg_dump` in corso) aspettano pochi secondi alla volta, per non
  fermare gli altri, e riprovano; il log dice quale sessione tiene il blocco.
- Gli indici sulle tabelle grandi e la sigillatura di un lungo log di audit
  proseguono in background dopo l'avvio.

**Se un'istruzione fallisce** le altre vengono eseguite comunque e
l'aggiornamento risulta *incompleto*: `/ready` resta 503, il log del server
elenca le istruzioni fallite e core-api riprova da solo (dopo 30 secondi, poi
fino a ogni 5 minuti). Nel frattempo si può accedere, leggere i dati,
confermare gli allarmi, fare e ripristinare un backup; la raccolta dei dati
continua, e con lei regole, sequenze, lotti e programmi orari già in corso. Per
questo passano anche le richieste che fermano qualcosa: interrompere o mettere
in attesa una sequenza; sospendere, fermare o interrompere un lotto; restituire
un punto BACnet; togliere il bypass di un interblocco, la forzatura di un
programma orario o uno scenario; spegnere o rimettere in automatico il clima di
un gate. Ogni altra modifica viene rifiutata con 503
(`"code": "schema_incomplete"`), perché potrebbe perdersi o non lasciare
traccia nel log di audit. L'amministratore di piattaforma vede istruzioni ed
errori in **Impostazioni → Sistema → Diagnostica**, scheda *Schema del database*
(`GET /api/system/schema`); lo storico delle esecuzioni è nella tabella
`schema_migrations`. `OPENEDGE_ALLOW_INCOMPLETE_SCHEMA=true` nel `.env`
accetta comunque le modifiche.

**Un ruolo di database che non possiede le tabelle** non può eseguire le
migrazioni: lo fa il proprietario, indicato in `DB_MIGRATION_USER` e
`DB_MIGRATION_PASSWORD`. Vedere
[COMPLIANCE.md](../modules/COMPLIANCE.md#il-server-con-un-ruolo-suo).

**Tornare a una versione precedente**: core-api non si avvia su un database già
migrato da una versione **major** più recente, e lo dice nel log. Rimettere la
versione più recente, oppure ripristinare il backup fatto prima
dell'aggiornamento. `OPENEDGE_ALLOW_NEWER_SCHEMA=true` lo avvia lo stesso, a
proprio rischio. Le versioni che non registrano ancora `schema_migrations`
(fino alla 4.0.0-rc.1) non fanno questo controllo.
