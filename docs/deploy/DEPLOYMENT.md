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

# 5. Backup (da aggiungere a cron)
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
- New Project → Add Resource → Docker Compose → incollare `docker-compose.coolify.yml`
- Impostare le variabili d'ambiente nella UI di Coolify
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

### Le immagini di PostgreSQL, Redis, Mosquitto e Caddy

Hanno una versione precisa nei file compose e cambiano con gli aggiornamenti di
OpenEdge. Per usarne un'altra senza toccare i file: `TIMESCALEDB_IMAGE`,
`REDIS_IMAGE`, `MOSQUITTO_IMAGE`, `CADDY_IMAGE` in `.env`. TimescaleDB può solo andare
avanti: un'immagine più vecchia della versione che è nel database non lo apre.


## Monitoraggio

### On-prem
```bash
make monitoring-up     # avvia Prometheus + Grafana + AlertManager + Loki + 4 exporter
make monitoring-down   # ferma
make monitoring-logs   # segue i log
```

### VPS / cloud
Il monitoraggio è **su richiesta**, esattamente come on-prem: i sette servizi
stanno dietro `profiles: ["monitoring"]`, quindi `make vps-up` non li avvia.

```bash
make vps-up-monitoring   # aggiunge --profile monitoring e verifica i requisiti aggiuntivi
```

Con il profilo attivo, Grafana è pubblicato su `https://grafana.YOUR_DOMAIN`,
che richiede **un proprio record DNS A** e un vero `GRAFANA_ADMIN_PASSWORD` in
`.env`: `scripts/preflight.sh --with-monitoring` rifiuta il segnaposto, perché
quel Grafana è raggiungibile da internet e può interrogare il datasource.

| Servizio | URL on-prem | Credenziali |
|---------|-------------|-------------|
| Grafana | http://localhost:3001 | admin / `GRAFANA_ADMIN_PASSWORD` |
| Prometheus | http://localhost:9090 | — |
| AlertManager | http://localhost:9093 | — |

**Regole di allarme (10 attive)**:
- CoreAPIDown, APIHighLatency (p99 >2s), DBConnectionsHigh
- PostgresDown, RedisDown, MQTTBrokerDown
- DiskSpaceLow (<15%), DiskSpaceCritical (<5%), HighMemoryUsage (>90%), RedisEvictingKeys

Dashboard predisposte automaticamente:
- **OpenEdge Operations**: frequenza/latenza/errori delle API, connessioni al DB, Redis, messaggi MQTT/s, log
- **Infrastructure**: CPU, RAM, disco, rete, I/O del disco, dimensioni delle tabelle PostgreSQL

## Schema del database e migrazioni

Ogni modifica allo schema viene applicata all'avvio da core-api
(`runAutoMigrations()` in `internal/db/db.go`), sui database nuovi come su
quelli esistenti: non serve SQL manuale per aggiornare. `migrations/*.sql` è
solo lo schema di base che PostgreSQL carica una volta su una cartella dati
vuota; vedere [migrations/README.md](../../migrations/README.md).
