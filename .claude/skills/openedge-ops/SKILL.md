---
name: openedge-ops
description: OpenEdge Operations — installa, configura e gestisce OpenEdge in produzione. Chiede sempre all'utente cosa vuole fare prima di agire. Supporta self-hosted/on-prem (Linux+Windows), on-prem multi-tenant dietro VPN Tailscale, VPS con Traefik, Coolify, edge profile. Commissioning da CLI (org, siti, aree, gateway, import tag da foglio, decoder MQTT, utenti). Data logger MQTT con payload binari (preset MiDo, storico nel pacchetto). Storico: che cosa salvare di ogni tag, spazio su disco, durata, esportazioni dietro un proxy. Include driver industriali (Modbus/S7/OPC-UA/MQTT/LoRaWAN/BACnet-IP/KNX/M-Bus/IEC 104/DNP3), OpenEdge come server BACnet/IP e OPC UA (profilo servers), SSO OpenID Connect per organizzazione (Keycloak, Entra ID, Google, Okta), connettori ERP (SAP, Dynamics 365, Odoo, REST generico, preset Oracle/Infor/Epicor/Sage), moduli e pacchetti per organizzazione, checklist di go-live, multi-tenant, backup e ripristino, monitoring professionale (Prometheus+Grafana+AlertManager+Loki+3 exporter), OTA updates, security, MFA TOTP con recovery codes e mfa_required per org. Previsioni dei tag e salute delle macchine (motore statistico sempre attivo, Timestral su CPU opzionale con profilo compose forecast). ACL MQTT isolate per tenant.
version: 11.0.0
tags: [industrial, iot, commissioning, tailscale, vpn, mqtt-decoder, mido, data-logger, tag-import, devops, docker, deploy, coolify, traefik, vps, on-prem, self-hosted, multi-tenant, install, troubleshoot, mqtt, webhooks, backup, monitoring, health-checks, ota-updates, security, lorawan, mfa, totp, 2fa, recovery-codes, releases, sbom, cosign, cra, upgrade]
requires: [docker, curl, git]
---

# OpenEdge Ops — Skill operativa

Skill per **installare, configurare e risolvere problemi** di OpenEdge in produzione.

> **Regola #1**: prima di fare qualsiasi cosa, chiedi all'utente cosa vuole installare/fare.
> Non assumere nulla. Usa il flusso di onboarding qui sotto.

---

## Onboarding — Chiedi sempre queste domande prima di procedere

Se l'utente non specifica esattamente cosa vuole, fai queste domande nell'ordine:

### Step 1 — Modalità di deployment

```
Dove vuoi installare OpenEdge?

1. Self-hosted / On-prem  — tutto gira sulla tua macchina (fabbrica, ufficio, PC industriale)
                            Nessuna dipendenza cloud. Funziona anche air-gap.
1b. On-prem + VPN Tailscale — una VM tua, clienti che entrano via Tailscale con il loro
                            utente (multi-tenant). HTTPS valido senza dominio, nessuna
                            porta aperta su internet. → Deploy E
2. VPS / Cloud            — server dedicato con IP pubblico (Hetzner, OVH, DigitalOcean, ecc.)
                            HTTPS automatico con Let's Encrypt + Traefik.
3. Coolify                — piattaforma PaaS self-hosted. Gestisce HTTPS e deploy automaticamente.
                            Raccomandato per chi vuole il cloud senza gestire Traefik a mano.
```

### Step 1b — Server-only o All-in-one (solo se VPS o Coolify)

```
Vuoi che i driver industriali girino sullo stesso server (all-in-one)
oppure su macchine di fabbrica separate (server-only)?

1. Server-only (raccomandato per SaaS multi-tenant)
   — il server cloud gestisce solo API, UI e database
   — gli edge fisici (driver-manager) girano su macchine separate in fabbrica
   — ogni org scarica il proprio edge installer ZIP dalla UI

2. All-in-one (utile per demo, dev, o deployment piccoli)
   — driver-manager gira direttamente sul VPS/Coolify
   — non servono macchine edge separate
   — attiva il profilo `edge` nel compose
```

### Step 2 — Sistema operativo (solo se on-prem)

```
Che sistema operativo ha la macchina?

1. Linux  (Ubuntu 22+, Debian 12+, RHEL 8+) — raccomandato
2. Windows (Windows 10/11 o Windows Server 2019+)
```

### Step 3 — HTTPS (solo se on-prem Linux)

```
Hai bisogno di HTTPS?

1. Sì — rete locale o fabbrica (Caddy genera CA interna, nessun internet richiesto)
2. No  — sviluppo locale, HTTP su :3000 è sufficiente
```

### Step 4 — Dominio / hostname

```
Qual è il nome host o dominio che vuoi usare?

- On-prem LAN:  openedge.local  (o l'IP della macchina, es. 192.168.1.100)
- VPS/cloud:    app.tuazienda.com
- Coolify:      openedge.tuazienda.com
```

### Step 5 — Monitoraggio (opzionale)

```
Vuoi abilitare il monitoring (Prometheus + Grafana + Loki)?
- Grafana dashboard per metriche container, DB, MQTT, API response time
- Richiede ~500 MB RAM aggiuntivi
```

---

Una volta raccolte le risposte, segui la sezione corrispondente qui sotto.

---

> **Prima consegna a un cliente**: dopo l'installazione segui la checklist
> `docs/deploy/GO-LIVE.md` (password di default, backup provato, ripristino,
> monitoraggio, versione fissata su un tag `:X.Y.Z`).

## Deploy A — Self-hosted Linux (raccomandato per on-prem)

**Prerequisiti**: Docker 24+, Docker Compose plugin, `make`, `git`, `openssl`

```bash
# 1. Installa Docker (se non presente)
curl -fsSL https://get.docker.com | bash
newgrp docker   # oppure rilogga

# 2. Clona il repo
git clone https://github.com/inferis995/openedge.git /opt/openedge
cd /opt/openedge

# 3. Setup automatico .env (genera JWT, DB password, MQTT password)
make setup-env
# Opzionale: nano .env per personalizzare PUBLIC_HOST, OPENEDGE_INITIAL_ADMIN_PASSWORD

# 4. Build e avvio (include TUTTI i driver: Modbus/S7/OPC-UA/MQTT/Redis/LoRaWAN)
make start
```

Output atteso:
```
OpenEdge is starting up.
  Web UI:   http://localhost:3000
  Core API: http://localhost:8081
  Login:    admin / <password generata>
```

La password dell'admin è generata da `make setup-env` e sta in `.env`
(`OPENEDGE_INITIAL_ADMIN_PASSWORD`). È un **global admin**: vede ogni organizzazione.

**Con HTTPS (raccomandato anche in LAN)**:
```bash
# Imposta il nome host in .env prima di avviare
echo "PUBLIC_HOST=openedge.local" >> .env   # o IP: 192.168.1.100

make onprem-tls
# Caddy emette un certificato dalla sua CA interna (nessun internet richiesto)

# Esporta la CA e installala una volta su ogni PC operatore
make export-root-ca
# Crea: openedge-root-ca.crt
# Windows: doppio click → Installa in "Autorità di certificazione radice attendibili"
# macOS:   doppio click → Portachiavi di Sistema → fidati del certificato
# Linux:   sudo cp openedge-root-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates
```

**Auto-start al boot**:
```bash
sudo make install-service
# Registra come servizio systemd — riavvia automaticamente dopo crash o reboot
```

**Verifica**:
```bash
curl http://localhost:8081/health    # {"status":"ok"}
curl http://localhost:8081/ready     # {"status":"ready","db":"ok","redis":"ok","mqtt":"ok"} ("degraded" + motivo senza broker)
docker compose ps                    # tutti i container Up (healthy)
```

---

## Deploy B — Self-hosted Windows

**Prerequisiti**: Docker Desktop, PowerShell 5+, Git for Windows

```powershell
# 1. Clona il repo
git clone https://github.com/inferis995/openedge.git C:\OpenEdge
cd C:\OpenEdge

# 2. Avvia (menu interattivo — no make richiesto)
.\windows\openedge.bat
# Seleziona "Start" dal menu (genera i segreti in .env, compila, avvia)

# 3. Installa come Windows Service (auto-start al boot, prima del login)
#    Da PowerShell elevato (Esegui come amministratore):
Set-ExecutionPolicy -Scope Process Bypass -Force
.\windows\install-service.ps1
# Scarica WinSW (hash SHA256 verificato), registra servizio "OpenEdge"

# Verifica:
Get-Service OpenEdge   # Status: Running
# UI: http://localhost:3000
```

**Disinstalla**:
```powershell
.\windows\install-service.ps1 -Uninstall
```

---

## Deploy E — On-prem multi-tenant dietro VPN Tailscale

Quando: una VM tua (cloud o ufficio) e dei clienti che devono vedere **solo la
loro organizzazione**, senza esporre niente su internet e senza dominio.

L'app è la stessa (multi-tenant sempre attivo). Cambia solo chi fa l'HTTPS:
`tailscale serve` al posto di Traefik/Let's Encrypt.

```bash
# 1. Prerequisiti: Docker, git, make, openssl, jq, mosquitto-clients; Tailscale già nella tailnet
curl -fsSL https://get.docker.com | sh
apt-get install -y git make openssl jq mosquitto-clients

# 2. Nella console Tailscale: DNS → MagicDNS ON e "HTTPS Certificates" ON.
sudo tailscale set --hostname=openedge
TS_HOST=$(tailscale status --json | jq -r '.Self.DNSName' | sed 's/\.$//')   # openedge.<tailnet>.ts.net

# 3. OpenEdge, con UI e broker solo su localhost
git clone https://github.com/inferis995/openedge.git /opt/openedge && cd /opt/openedge
make setup-env
cat >> .env <<EOF
WEB_UI_PORT=127.0.0.1:3000
MQTT_BIND=127.0.0.1
PUBLIC_HOST=$TS_HOST
OPENEDGE_PUBLIC_URL=https://$TS_HOST
EOF
sed -i "s|^ALLOWED_ORIGINS=.*|ALLOWED_ORIGINS=https://$TS_HOST|" .env
make start
sudo make install-service INSTALL_DIR=/opt/openedge

# 4. HTTPS via Tailscale verso l'interfaccia
sudo tailscale serve --bg 3000
tailscale serve status        # → https://openedge.<tailnet>.ts.net → http://127.0.0.1:3000
```

Verifica che solo Tailscale esponga OpenEdge:

```bash
ss -tlnp | grep -v '127.0.0.1\|\[::1\]'   # restano solo sshd e tailscaled
```

Accesso dei clienti:
1. Console Tailscale → Machines → `openedge` → **Share** → invito via email/link.
   Il cliente accetta con il suo account Tailscale (gratuito) e vede **solo
   quella macchina**, non la tua rete.
2. In OpenEdge: crea l'organizzazione del cliente e i suoi utenti
   (`openedge users create --org <id> --role user`). Entrano su
   `https://openedge.<tailnet>.ts.net` con le **loro** credenziali.

Note:
- `ALLOWED_ORIGINS` deve essere esattamente `https://<TS_HOST>`. Se manca, il
  browser carica la pagina ma ogni chiamata all'API viene bloccata (CORS).
- `MQTT_BIND=127.0.0.1` tiene il broker interno (18830, 9001) fuori dalla rete:
  con i driver sulla stessa VM nessun edge esterno ne ha bisogno, e il browser
  arriva a 9001 tramite il proxy `/mqtt` dell'interfaccia.
- Il servizio systemd (`make install-service`) avvia lo stack base, che
  include già `driver-manager`: i driver dei gateway ripartono al riavvio.

---

## Deploy C — VPS con Traefik + Let's Encrypt

**Prerequisiti**: VPS con IP pubblico, dominio puntato all'IP, porte 80/443/8883 aperte

> **Prima di avviare qualsiasi cosa in produzione**: `make preflight` (on-prem) o
> `make preflight-vps`.
> Rifiuta l'avvio se un segreto è ancora il segnaposto del repository, se
> `ENCRYPTION_KEY` non è esattamente 32 byte (a qualsiasi altra lunghezza viene
> ignorata e le credenziali dei broker finiscono in chiaro nel database), se
> `BACKUP_SCHEDULE` non è quotato (il backup non parte mai) o se `PUBLIC_HOST`
> è ancora quello d'esempio. `make vps-up` lo esegue da solo.
>
> **DNS**: un record A per `PUBLIC_HOST`. Il monitoring (Prometheus, Grafana,
> Loki, exporter) **non parte per default** — sta dietro `profiles: ["monitoring"]`.
> Se lo attivi con `make vps-up-monitoring` serve un secondo record A per
> `grafana.PUBLIC_HOST`, altrimenti Traefik ritenta fino al rate limit di
> Let's Encrypt e ritarda anche il certificato del dominio principale.

```bash
# Opzione 1 — Script automatico (raccomandato)
git clone https://github.com/inferis995/openedge.git
cd openedge
bash deploy/cloud-init.sh
# Chiede: dominio, email Let's Encrypt, password admin
# Fa tutto: installa Docker, ufw, systemd, genera secrets, avvia stack

# Opzione 2 — Manuale
cp .env.cloud.example .env
nano .env  # imposta: PUBLIC_HOST, ACME_EMAIL, POSTGRES_PASSWORD, MQTT_ADMIN_PASSWORD, JWT_SECRET
make vps-up
```

**Verifica**:
```bash
make vps-status
# oppure:
curl https://app.tuazienda.com/health
```

**MQTT TLS** (per edge device che si connettono al cloud):
```
Porta: 8883 (mqtts://app.tuazienda.com:8883)
Traefik gestisce TLS automaticamente.
```

### All-in-one (server + edge sulla stessa macchina)

Se vuoi che i driver girino direttamente sul VPS (senza edge fisici separati):

```bash
make vps-up-edge
# Avvia: Traefik + core + driver-manager, e costruisce anche le immagini dei driver
```

Per l'avvio al boot il servizio systemd deve usare lo stesso profilo:
`docker compose -f docker-compose.yml -f docker-compose.vps.yml --profile edge up -d`.
Quello scritto da `deploy/cloud-init.sh` **non** ha `--profile edge`: dopo un
riavvio `driver-manager` non partirebbe e i gateway smetterebbero di leggere.

### Server only (raccomandato per SaaS multi-tenant)

```bash
make vps-up
# Gli edge fisici si connettono via MQTT TLS :8883
# Ogni org scarica il proprio edge installer ZIP dalla UI
```

---

## Deploy D — Coolify

**Prerequisiti**: istanza Coolify su VPS, dominio puntato, porte 80/443/8883 aperte

```
Passo 1 — Installa Coolify (se non presente)
  curl -fsSL https://cdn.coollabs.io/coolify/install.sh | bash
  Apri https://IP-VPS:8000 → crea account

Passo 2 — Punta DNS
  app.tuazienda.com → A → IP_DEL_VPS

Passo 3 — Deploy in Coolify
  New Project → New Resource → Public Repository
    https://github.com/inferis995/openedge, branch master,
    Build Pack "Docker Compose", file /docker-compose.coolify.yml
  NON incollare il compose: le immagini si costruiscono dai sorgenti e
  servono mosquitto/ e migrations/ del repository.
  Variabili: PUBLIC_HOST (senza https://), POSTGRES_PASSWORD,
    MQTT_ADMIN_PASSWORD, REDIS_PASSWORD, JWT_SECRET, ENCRYPTION_KEY (esattamente 32
    caratteri: openssl rand -hex 16), OPENEDGE_INITIAL_ADMIN_PASSWORD, TZ
  web-ui instrada https://PUBLIC_HOST con le sue label Traefik.
  Deploy. Devono girare anche engine-historian (storico) e, con il profilo
  edge, driver-manager; i servizi driver-* restano fermi (replicas: 0):
  sono solo le immagini da cui driver-manager avvia i driver.

Passo 4 — MQTT/TLS porta 8883
  Coolify → Settings → Traefik → Dynamic Configuration
  Incolla: deploy/coolify-traefik-mqtt.yml (sostituisci YOUR_DOMAIN)
  Coolify → Settings → Traefik → Port Mappings → aggiungi 8883:8883
```

### All-in-one su Coolify

Per avere driver-manager sullo stesso server Coolify, attiva il profilo `edge`:
- In Coolify → Resource → Environment: aggiungi variable `COMPOSE_PROFILES=edge`
- Oppure testa in locale: `make coolify-up-edge`

Il profilo `edge` costruisce anche le immagini `industrial-driver-*`. I driver
si attaccano alla rete del `driver-manager` (quella del progetto Coolify, dove
sta mosquitto): una rete diversa è isolata da Docker e il driver non potrebbe
pubblicare nulla. `DRIVER_NETWORK=<nome>` la forza se serve.

---

## File compose — struttura

| File | Uso |
|------|-----|
| `docker-compose.yml` | Self-hosted/on-prem. Tutti i driver inclusi. TLS con `--profile tls`. Monitoring con `--profile monitoring` |
| `docker-compose.vps.yml` | VPS con Traefik + Let's Encrypt. Monitoring sempre attivo. Driver-manager con `--profile edge` (`make vps-up-edge`) |
| `docker-compose.coolify.yml` | Coolify — standalone. Driver-manager con `--profile edge` |

**Profili opzionali di `docker-compose.yml`** (nessuno parte senza il suo profilo):

| Profilo | Cosa avvia | Quando |
|---|---|---|
| `tls` | Caddy con CA interna (HTTPS on-prem) | `make onprem-tls` |
| `monitoring` | Prometheus, Grafana, AlertManager, Loki, exporter | `make monitoring-up` |
| `forecast` | Timestral su CPU per le previsioni | modulo `forecast` |
| `ot-sensor` | sensore IDS passivo (porta SPAN/mirror) | modulo `ot_ids` (docs/modules/OT_IDS.md) |
| `servers` | OpenEdge come server BACnet/IP e OPC UA | vedi "Server BACnet e OPC UA" sotto |

**Driver inclusi automaticamente** (nessun file extra necessario):
Modbus TCP · Siemens S7 · OPC-UA · MQTT · Redis · **LoRaWAN** · **BACnet/IP** · **KNX/IP** · **M-Bus** · **SNMP** · **EtherNet/IP** · **wM-Bus** · **IEC 60870-5-104** · **DNP3** — tutti buildati con `make start`.
Il driver-manager li avvia quando crei un gateway, un container per gateway. Connessione,
indirizzi e collaudo: "Commissioning: gateway e tag". Qui sotto, quello che riguarda
l'installazione e le particolarità di ogni protocollo.

**BACnet/IP**: il container del driver usa la rete dell'host (deve sentire i broadcast
Who-Is/I-Am sulla porta UDP 47808 della LAN dell'edificio) e raggiunge Postgres e il broker
sulle porte pubblicate in loopback (`HOST_NET_DB_*`, `HOST_NET_MQTT_*`, default
127.0.0.1:5432 e :18830; sugli edge 15432 e 11883). Con `"network_mode":"bridge"` resta sulla
rete Docker: in quel caso servono `discovery_targets` o un `bbmd_address`. Un solo gateway
BACnet per host sulla porta 47808 (un secondo usa `local_port` diverso e BBMD/indirizzi diretti).
Comandi spenti finché `writes_enabled: true` nel gateway (priorità `write_priority` 8–16, default 10;
mai ingressi né antincendio). Allarmi nativi attivi per default: per le notifiche push l'integratore
Desigo aggiunge `IP_host:47808` del gateway alla recipient list della Notification Class; altrimenti
bastano GetEventInformation ogni `alarm_poll_s` secondi.
Recupero storico attivo per default (`trend_recovery`, finestra massima `trend_recovery_h`, default 72,
1–168): quando un controllore torna raggiungibile (o il driver riparte) il driver legge con ReadRange i
suoi Trend Log che registrano i punti dei tag e mette in `tag_history` (source `bacnet_trendlog`) i
valori del buco, con il loro orario. Il fuso orario del controllore deve coincidere con quello del
container (`TZ`). Esito: `openedge gateways bacnet trendlogs <gw>`.

**KNX/IP**: tunnelling verso un'interfaccia KNX/IP (`host`, porta 3671) o `"mode":"routing"` sul
multicast 224.0.23.12 di un router KNX/IP (`individual_address` del driver, default 15.15.250). Il container
usa la rete dell'host come BACnet (`"network_mode":"bridge"` per restare sulla rete Docker, con `route_back`
se l'interfaccia è dietro NAT). Codice tag = `indirizzo:DPT`, es. `1/1/1:9.001`; con indirizzo di comando
diverso dallo stato `1/2/1:1.001>1/2/0`. Indirizzi da ETS (Indirizzi di gruppo → Esporta, CSV o XML):
UI → Gateway → "Indirizzi di gruppo", o `openedge gateways knx import <gw> export.xml`. Monitor del bus
(`openedge gateways knx seen <gw>`) per gli indirizzi non presenti nell'export. Al massimo
`telegrams_per_s` (default 20) telegrammi al secondo; comandi spenti finché `writes_enabled: true`.
DPT supportati: 1-3, 5-14, 16-22, 29, 232.

**Alta disponibilità (attivo/standby)**: due server, il Postgres dello standby replica in streaming
quello dell'attivo (`docker-compose.ha.yml`, `OPENEDGE_HA_MODE=replica`, `OPENEDGE_NODE_NAME`,
`HA_PEER_IP`, `HA_REPLICATION_PASSWORD`, `OPENEDGE_HA_PEER_DSN`). Attivo = il server il cui database è il
primario: i driver girano solo lì. `deploy/ha/primary-init.sh` sul primario, `deploy/ha/standby-init.sh` sullo
standby (anche per far rientrare un server dopo un failover), keepalived con `deploy/ha/keepalived.conf.example`
e `ha-notify.sh` (promuove il database di chi prende l'IP virtuale). Bilanciatore: health check su
`/health/ha` (200 attivo, 503 standby). Stato: `openedge system ha`. Guida: docs/deploy/HIGH_AVAILABILITY.md.

**Prova di carico**: `PGUSER=… PGPASSWORD=… test/load/run.sh 100000:2000:60` (tag:valori al secondo:secondi)
avvia uno stack nativo e misura storico, ritardo, latenza e CPU.
**M-Bus**: contatori di calore, acqua, gas ed energia su bus M-Bus cablato, tramite convertitore di livello
seriale-su-TCP (`host`, `port` 10001) o porta seriale del box (`"transport":"serial"`, `device`
`/dev/ttyUSB0`: il driver-manager la passa al container). `baud` 2400 di default, `timeout_ms` 1000.
Codice tag = `contatore/dato`: il contatore è l'indirizzo primario (`5`) o le 8 cifre di quello
secondario (`12345678`, per i contatori lasciati all'indirizzo 0), il dato è la sua intestazione DIF/VIF
(`5/0413`) o il suo posto nella risposta (`5/0`). L'intestazione è più sicura: non dipende dall'ordine. Scansione dal pannello "Contatori" o
`openedge gateways mbus scan <gw> --wait`, poi `openedge gateways mbus import <gw> --meter 5`. Unità
normalizzate: kWh, MJ, m³, W, m³/h, °C, K, bar, h. Ciclo di scansione minimo 10 s; per i contatori a
batteria 15 minuti o più. Sola lettura: nessun comando.

**SNMP** (UPS, PDU, switch, quadri): un gateway = un agente. `host`, `port` 161, `version` 1/2c/3; v1/v2c
`community` (e `write_community`), v3 `username`, `auth_protocol` (MD5, SHA, SHA224…SHA512), `auth_passphrase`,
`priv_protocol` (DES, AES, AES192, AES256…), `priv_passphrase`. Codice tag = OID dell'istanza con il fattore
della MIB: `1.3.6.1.2.1.33.1.2.5.0*0.1`. Scansione (GETBULK) dal pannello "Oggetti" o
`openedge gateways snmp walk <gw> --preset ups --wait`, poi `openedge gateways snmp import <gw> --preset ups`.
Trap e inform: `trap_port` (1024-65535, es. 1162; il driver non è root: sugli apparati impostare quella porta o
reindirizzare la 162) → il driver gira sulla rete dell'host; linkDown/linkUp, allarmi UPS-MIB, UPS a batteria e
riavvii diventano allarmi su tag `trap:<regola>/<istanza>`; regole proprie in `trap_alarms`. SET solo con
`writes_enabled: true`. Guida: docs/drivers/DRIVERS.md.

**EtherNet/IP** (Rockwell ControlLogix/CompactLogix e dispositivi CIP): `host`, `port` 44818, `path` "1,0"
(backplane, slot; vuoto per Micro800, inverter e ogni dispositivo che non sta in un rack). Codice tag = nome
simbolico: `Motor_Speed`, `Program:Main.Ricetta.Passi[3].Temp`, `Stato.5` (bit); attributi CIP con il loro tipo,
`@1/1/7:SHORT_STRING`. Letture a pacchetti (Multiple Service Packet) su una connessione (Forward Open).
Lista tag dal pannello "Tag" o `openedge gateways enip upload <gw> --wait`, poi
`openedge gateways enip import <gw> --tag Motor`. Scritture solo con `writes_enabled: true`.

**Wireless M-Bus** (contatori radio): chiavetta IMST iM871A sulla porta USB del box (`device` `/dev/ttyUSB0`:
il driver-manager la passa al container) o dietro un server seriale-TCP (`"transport":"tcp"`, `host`, `port`);
`mode` T1 (default), C1, S1. Codice tag = `contatore/dato`, es. `12345678/0C13` (intestazione DIF/VIF).
`stale_after_s` sempre: è l'unico modo di accorgersi di un contatore che non trasmette più. I contatori cifrati (AES-128 modo 5
o ELL) hanno bisogno della chiave del fornitore: pannello "Contatori" o
`openedge gateways wmbus key <gw> 12345678 <32 cifre hex>`; serve `ENCRYPTION_KEY` sul server (409 altrimenti),
la chiave è conservata cifrata e non viene mai mostrata. Sola lettura.

**IEC 60870-5-104** (RTU, sottostazioni): un gateway = una stazione controllata. `host`, `port` 2404,
`backup_host` (secondo indirizzo del gruppo ridondato), `common_address`, `time_zone` delle etichette
CP56Time2a, `gi_interval_s`/`ci_interval_s`; codice tag `CA/IOA[:tipo][>IOA comando]` (`1/1001:sp`).
**DNP3** su TCP: `host`, `port` 20000, `master_address` 1, `outstation_address` 10, `event_poll_s`,
`unsolicited`; codice `gruppo/indice` (`30/5`, `10/0:pulse`). Per entrambi: pannello "Punti" o
`openedge gateways telecontrol interrogate|points|import`; comandi solo con `writes_enabled`
(select-before-operate). Lo stato del collegamento e la coda di store-and-forward sono nella pagina
Utility → Siti remoti (docs/modules/UTILITY.md).

**Inoltro MQTT per organizzazione**: Impostazioni → Integrazioni → Inoltro MQTT (o
`openedge forwards create <org> "MES fornitore" --host broker.cliente.it --user u --password p --prefix sede/bms --site 3`).
Invia solo i valori di quell'organizzazione (eventualmente solo alcuni siti) al broker del destinatario, JSON
`{"tag","tag_id","v","ts","q","unit"}` su `prefisso/sito/area/gateway/tag`; solo in uscita. Da preferire al Cloud Sync
globale (che inoltra tutto il server) su server condivisi; sui SaaS impostare `mqtt_forward_block_private=true`.

**Chiavi API delle macchine** (calendari, sistemi di prenotazione, centrali antincendio/antintrusione): Impostazioni → Sicurezza → Chiavi API, o
`openedge --org <id> api-keys create "Calendario sale" --scope occupancy --expires 365d` (`resources` per le risorse prenotate, `special-systems` per una centrale).
Una chiave per sistema, con il solo permesso che serve e una scadenza; il testo è mostrato una volta sola. Quella di una
scatola edge (`edge`) la crea il pacchetto di installazione e non scade: legge le password dei gateway, non usarla per altro.
Gli amministratori sono avvisati 14 e 2 giorni prima della fine: crea la nuova, sostituiscila nel sistema, poi `api-keys revoke`.

**Connessioni in uscita** (connettori ERP/SAP e delle prenotazioni, webhook, Slack/Teams, InfluxDB): mai loopback, link-local e
metadati cloud (169.254.169.254); reti private solo se `outbound_block_private` è falso (default on-prem: falso; i compose
VPS/Coolify impostano `OPENEDGE_OUTBOUND_BLOCK_PRIVATE=true`). Eccezioni dell'operatore: `OPENEDGE_OUTBOUND_ALLOW`
(CIDR o ip:porta, ad es. un sidecar sullo stesso host), mai i metadati.

**Login MQTT dei driver**: sul server centrale ogni driver entra nel broker con il login della sua
organizzazione (`DRIVER_MQTT_CREDENTIALS=organization`, default nei compose), che può ricevere solo i
comandi dei gateway di quell'organizzazione e non può inviarne. `platform` torna al login
dell'amministratore. Gli edge usano sempre il loro login locale.

**Permessi dei driver**: ogni driver entra nel database con un ruolo suo
(`<database>_openedge_driver`, creato da `driver-manager` con una password ricavata da quella del server:
niente da configurare), che non vede utenti, password né token; dei segreti cifrati apre solo quelli del
suo gateway (`GATEWAY_KEY`, ricavata da `ENCRYPTION_KEY`, che resta sul server); gira senza root, senza privilegi Linux e
con il disco in sola lettura. Se nel log di `driver-manager` compare "the drivers use the server's own
database login", il ruolo del server non può creare ruoli: dargli `CREATEROLE` (o
`DRIVER_DB_CREDENTIALS=platform`). Per un driver scritto da altri: può scrivere solo in
`/var/lib/openedge/spool` e in `/tmp`.

**OPC UA sicuro** (`connection_config` del gateway, o UI → Gateway → Sicurezza):
- `security_mode`: `None` · `Sign` · `SignAndEncrypt` · `Auto` (il più sicuro offerto dal server)
- `security_policy`: `Basic256Sha256` (consigliato), `Aes128_Sha256_RsaOaep`, `Aes256_Sha256_RsaPss`, … o `Auto`
- `auth_mode`: `Anonymous` · `Username` (+ `username`/`password`) · `Certificate`
- Con Sign/SignAndEncrypt o `Certificate` il gateway usa un **certificato client** creato una volta e salvato nel DB
  (`opcua_client_identities`). Il server deve fidarsene: scaricalo con
  `GET /api/gateways/{id}/opcua-certificate?format=der` (UI: "Scarica certificato") e importalo nella trust list del
  server, oppure accettalo dalla lista dei rifiutati dopo il primo tentativo. `tls_cert`/`tls_private_key` (in PEM)
  sostituiscono il certificato generato.
- Se il server non offre la combinazione scelta, il driver lo dice nei log con l'elenco degli endpoint disponibili
  (non ripiega su None).
- **Certificato del server**: alla prima connessione firmata/cifrata il gateway memorizza l'impronta del certificato
  del server e rifiuta un certificato diverso in seguito. Dopo un rinnovo voluto: UI "Azzera la fiducia" o
  `openedge gateways opcua-trust-reset <id>`. In alternativa `server_thumbprint` nel `connection_config` la fissa.

---

## Server BACnet e OPC UA (profilo `servers`)

OpenEdge può farsi leggere (e, se permesso, comandare) da un altro supervisore o
BMS: come dispositivo BACnet/IP e come server OPC UA. Tutto spento di default.
Dettagli: `docs/modules/PROTOCOL_SERVERS.md`.

```bash
# .env (lo stesso token per core-api e protocol-server)
PROTOCOL_SERVER_TOKEN=$(openssl rand -hex 32)
PROTOCOL_SERVER_HOSTNAME=bms-gw.stabilimento.local   # nome con cui i client raggiungono la macchina
PROTOCOL_SERVER_BACNET_PORT=47808
PROTOCOL_SERVER_OPCUA_PORT=4840

docker compose --profile servers up -d protocol-server
openedge protocol-servers status
```

Poi, da admin dell'organizzazione: Impostazioni → Integrazioni → Server BACnet e
OPC UA → accendi il server → Punti → "Genera" → Utenti (solo OPC UA, password ≥ 12
caratteri) → al primo collegamento accetta il certificato del client in
"Certificati". Le **scritture** si permettono a parte e solo sui punti
scrivibili; passano da interblocchi, scalatura e audit.

- Senza `PROTOCOL_SERVER_TOKEN` ogni scrittura dai client viene rifiutata.
- Discovery BACnet in broadcast: serve `network_mode: host`; altrimenti il BMS
  punta direttamente all'indirizzo del dispositivo.
- Un dispositivo BACnet e un endpoint OPC UA per organizzazione, porte diverse;
  le porte delle organizzazioni oltre la prima vanno aggiunte a mano al compose.
- Sui compose VPS/Coolify le porte non sono pubblicate. BACnet/IP non ha
  autenticazione: rete separata o firewall.
- Alta affidabilità: serve solo il nodo attivo.

## Connettori ERP

SAP S/4HANA, Microsoft Dynamics 365 (Business Central, Finance & Operations),
Odoo, REST generico (OAuth2 client credentials, basic, chiave API, paginazione)
e CSV/cartella; preset per Oracle Fusion, Oracle NetSuite, Infor M3, Epicor
Kinetic e Sage X3 (provati solo su simulatori). Si configurano dall'interfaccia
(MES → Connettori ERP) o con la CLI: `openedge mes erp presets` li elenca,
`openedge mes erp create -f connector.json` ne crea uno.
I segreti richiedono `ENCRYPTION_KEY` (409 senza) e non vengono mai mostrati; gli
URL seguono la policy delle connessioni in uscita. Dettagli: `docs/modules/MES.md`.

---

## Variabili d'ambiente chiave

```bash
# Sicurezza — auto-generati da 'make setup-env'
JWT_SECRET=<stringa 32+ char>
POSTGRES_PASSWORD=<password forte>
MQTT_ADMIN_PASSWORD=<password forte>

# Database
POSTGRES_DB=industrial_edge
POSTGRES_USER=industrial_user

# Host
PUBLIC_HOST=app.tuazienda.com     # dominio o IP
ACME_EMAIL=tua@email.com          # solo VPS/Coolify

# Cifra i segreti nel DB (password degli apparecchi nei gateway, connettori ERP,
# OIDC, chiavi OPC UA, wM-Bus, push).
# Senza, il salvataggio di un segreto risponde 409. Generala una volta e non
# cambiarla: i segreti già salvati non si leggerebbero più, e i gateway con una
# password andrebbero in errore finché non la si riscrive.
ENCRYPTION_KEY=<openssl rand -hex 16>

# Admin iniziale (default: admin123 — cambia dopo il primo login)
OPENEDGE_INITIAL_ADMIN_PASSWORD=<password>

# URL pubblico. Finisce nel documento di discovery OAuth e nei redirect del
# login: se non è impostato viene ricavato dalla richiesta, che è giusto dietro
# un proxy che imposta X-Forwarded-Proto/Host e produce link irraggiungibili
# dietro uno che non lo fa. Impostalo appena hai un dominio.
OPENEDGE_PUBLIC_URL=https://app.tuazienda.com
```

`make setup-env` (anche dentro `make start` e `make update`) (`scripts/setup-env.sh`) genera JWT_SECRET, POSTGRES_PASSWORD, MQTT_ADMIN_PASSWORD, REDIS_PASSWORD, ENCRYPTION_KEY, GRAFANA_ADMIN_PASSWORD e OPENEDGE_INITIAL_ADMIN_PASSWORD, solo dove mancano.

Altre, da impostare solo quando servono:

| Variabile | A che cosa serve |
|---|---|
| `COMPOSE_FILE` | i file compose dell'installazione, separati da `:`. `make`, gli script e il servizio systemd usano quelli. `make vps-up` lo scrive da solo; su una coppia HA o con una porta seriale si aggiunge a mano |
| `MOSQUITTO_MEM_LIMIT` | 512m di serie: il broker tiene fino a 50.000 valori per ogni client con una sessione persistente |
| `HISTORIAN_SPOOL_MAX_BYTES`, `HISTORIAN_SPOOL_MAX_DAYS` | quanto lo storico tiene su disco mentre PostgreSQL non risponde: 2 GB (circa 14 ore a 1.000 valori/s), 7 giorni |
| `REDIS_MAXMEMORY` | memoria di Redis, da alzare con decine di migliaia di tag |
| `DB_MIGRATION_USER`, `DB_MIGRATION_PASSWORD` | il ruolo proprietario delle tabelle, quando core-api lavora con uno che non le può cambiare (`docs/modules/COMPLIANCE.md`): serve alle migrazioni e ai backup |
| `TRUSTED_PROXIES` | gli indirizzi di un proxy su un'altra macchina: senza, tutti i suoi utenti contano come uno solo nei limiti di accesso |

---

## Monitoring

### Architettura

| Deploy | Monitoring |
|--------|-----------|
| Self-hosted / On-prem | Opzionale — `make monitoring-up` |
| VPS / Cloud | Opzionale — `make vps-up-monitoring` |
| Coolify | Configurabile manualmente post-deploy |

### On-prem — avvio monitoring

```bash
make monitoring-up
# Avvia: Prometheus, Grafana, AlertManager, Loki, Alloy
#        + postgres-exporter, redis-exporter, node-exporter
```

| Servizio | URL | Credenziali |
|---------|-----|-------------|
| Grafana | http://localhost:3001 | admin / `GRAFANA_ADMIN_PASSWORD` da .env |
| Prometheus | http://localhost:9090 | — |
| AlertManager | http://localhost:9093 | — |

Dashboard provisionati automaticamente:
- **OpenEdge Operations** — API rate/latency/errors, DB connections, Redis, MQTT msg/s, log panel
- **Infrastructure** — CPU, RAM, carico, disco, disk I/O, dimensione del database

### Metriche raccolte

| Exporter | Cosa misura |
|----------|------------|
| `core-api` | HTTP rate, latency p50/p95/p99, errors, goroutines; il broker MQTT (`broker_*`): client connessi, messaggi/s, scartati, memoria |
| `postgres-exporter` | Connessioni, transazioni lunghe, job TimescaleDB, replica |
| `engine-historian` | Valori salvati e persi, coda, collegamento a database e broker |
| `redis-exporter` | Memoria, hit rate, eviction, commands/s |
| `node-exporter` | CPU, RAM, disco, orologio |

### Alert: regole e destinatari

Le regole sono in `monitoring/alert.rules.yml`; cosa controlla ognuna e cosa
fare quando scatta è in `docs/deploy/MONITORING.md`.

I canali si configurano in `.env` (`ALERTMANAGER_EMAIL_TO` + `ALERTMANAGER_SMTP_*`,
`ALERTMANAGER_SLACK_WEBHOOK`, `ALERTMANAGER_TEAMS_WEBHOOK`,
`ALERTMANAGER_TELEGRAM_BOT_TOKEN` + `ALERTMANAGER_TELEGRAM_CHAT_ID`,
`ALERTMANAGER_WEBHOOK_URL`, `ALERTMANAGER_PAGERDUTY_KEY`), poi:
```bash
make monitoring-up            # applica
make monitoring-test-alert    # avviso di prova: dice canale per canale se è arrivato
```

Senza il profilo, core-api avvisa comunque (canali di Impostazioni → Notifiche)
se si fermano database, broker o storico, se il disco si riempie o se i backup
non si fanno.

### VPS — Grafana accessibile via HTTPS

In VPS mode, Grafana è esposto via Traefik su `https://grafana.tuadominio.com`.
Password configurata in `.env` → `GRAFANA_ADMIN_PASSWORD` (auto-generata da `make setup-env`).

---

## Backup & Restore

```bash
# Backup immediato (pg_dump nel container postgres)
make backup-now
# oppure: ./scripts/backup.sh 30  (mantieni 30 giorni)

# Tutto il necessario per rifare il server (database, .env con le chiavi, broker,
# certificati, Grafana): un archivio cifrato, con age o con una passphrase
make backup-full                      # OUTPUT=/mnt/nas per scriverlo altrove

# Copia gli ultimi backup su USB o NAS montato, e li rilegge. Si ferma se la
# destinazione è sul disco del server: di solito è un NAS che non è montato
make backup-to-usb USB=/media/chiavetta

# Restore: con lo stack acceso, in un database nuovo; lo scambio avviene solo se la
# copia è completa. Il database di prima resta fino a restore-drop-previous, anche
# dopo altri ripristini
make restore-list
make restore-test BACKUP=<file>       # prova soltanto, non tocca nulla
make restore BACKUP=<file>            # IDENTITY=age-key.txt se cifrato
make restore-undo                     # rimette il database di prima (uno più vecchio:
                                      # ./scripts/restore.sh --undo <database>)

# Server perso: su una macchina nuova, repo alla stessa versione, senza .env
./scripts/restore-full.sh openedge-full_<data>.tar.age --identity age-key.txt
```

Runbook, tempi misurati, cron e prova mensile: `docs/deploy/DISASTER_RECOVERY.md`.
Non esiste il ritorno a un istante preciso (nessun archivio dei WAL): si torna
all'ora di un backup. Mentre OpenEdge fa un backup o una prova, `restore.sh`
aspetta che finisca. I database di prima (`<db>_before_restore_…`) non si
eliminano da soli: chiedi all'utente prima di farlo, uno per uno dalla pagina o
tutti con `make restore-drop-previous`.

I backup automatici si configurano nell'interfaccia (Impostazioni → Sistema →
Backup, `docs/deploy/BACKUP.md`): attivi di serie alle 03:00 ora del server, con
cifratura age, copia remota S3, prova di ripristino mensile. Stanno nel volume
`backups` (`docker compose exec core-api ls /backups`), non in `./backups`. Il
ripristino dall'interfaccia carica il file in un nuovo database, lo controlla e
solo allora lo scambia con quello in uso, che resta come
`<db>_before_restore_<data>`; poi core-api si riavvia da solo.

---

## Upgrade sicuro

```bash
make update-check    # mostra cosa cambia senza applicare
make update          # backup → nuova versione → riavvio → controlli (YES=1 per cron, TO=v4.0.1)
make update-rollback # torna alla versione di prima dell'ultimo aggiornamento
```

Se la nuova versione non diventa sana, o i valori non arrivano più nello storico, lo
script torna da solo a quella di prima. Il database non torna indietro senza chiederlo.
Rifiuta di partire se i file dell'installazione sono stati modificati a mano: le
modifiche vanno in `.env` o `docker-compose.override.yml`. In una coppia HA, prima lo
standby; poi keepalived si ferma sullo standby e si aggiorna l'attivo con
`./scripts/update-onprem.sh --standby-paused` (`docs/deploy/HIGH_AVAILABILITY.md`).

**Aggiornamento alla 4.0** (versione maggiore, azione richiesta):
- le vecchie API `sso-providers` sono sostituite da `/api/organizations/:id/sso`
  (OpenID Connect). Le configurazioni Google/Azure esistenti migrano da sole con
  lo stesso callback; un Azure senza tenant migra **spento** (va completato) e un
  Google senza dominio migra con la creazione automatica degli utenti spenta;
- leggere la sezione `Changed (action may be needed)` del CHANGELOG prima di
  aggiornare un cliente.

---

## Gestione organizzazioni (multi-tenant)

### Crea nuova org (solo global admin)

```bash
openedge orgs create "Acme Corp" --json
# oppure: openedge api POST /api/organizations '{"name":"Acme Corp"}'
```

Un org admin riceve 403: crea e gestisce utenti, gateway e tag della **sua**
organizzazione, non nuove organizzazioni.

Al momento della creazione il sistema crea automaticamente:
- Utente MQTT dedicato (`org-{id}`) in Mosquitto DynSec
- ACL sul proprio Unified Namespace `uns/{org_id}/#` (lettura; scrittura solo su `…/_set` per le utenze esterne abilitate)
- Credenziali MQTT salvate in `org_mqtt_credentials`, cifrate con `ENCRYPTION_KEY`

### Campi personalizzati dell'organizzazione

Dopo aver creato l'organizzazione, chiedi all'utente quali informazioni
tiene sui suoi ordini, lotti, macchine e articoli (commessa, cliente,
stampo, scadenza, allergeni, batch record…) e configurale come campi
personalizzati (Impostazioni › Moduli › Campi personalizzati, o
`openedge custom-fields create|presets apply …`): un modello pronto per
settore (`general`, `food`, `automotive`, `plastics`, `pharma`) è un buon
punto di partenza. Se l'ERP manda già questi dati, mappali nel connettore
(`custom.<chiave>`). La ricerca testuale nei campi usa l'estensione
`pg_trgm` (presente nell'immagine TimescaleDB e nei pacchetti PostgreSQL):
senza, funziona ma senza indice. Dettagli: docs/modules/CUSTOM_FIELDS.md.

### Invita org admin

```bash
curl -X POST https://app.tuazienda.com/api/organizations/3/invites \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Organization-ID: 3" \
  -H "Content-Type: application/json" \
  -d '{"email": "mario@acme.com", "role": "admin"}'
# L'utente riceve email con link di registrazione (valido 7 giorni)
# Ruoli: "admin" (dell'organizzazione) o "user" (sola lettura). Altri valori → 400.
# Da CLI: openedge orgs invite 3 --email mario@acme.com --role admin
```

### Crea un utente senza email (niente SMTP)

```bash
openedge users create --org 3 --username mario.rossi --password '<almeno 12 caratteri>' --role user
```

| Ruolo | Vede | Può |
|---|---|---|
| global admin (`org_id` NULL) | tutte le org, Sistema, backup | tutto |
| `admin` con org | solo la sua org | gateway, tag, allarmi, utenti della sua org |
| `user` con org | solo la sua org | sola lettura; riconosce gli allarmi |

Le pagine di sistema sono rifiutate dal server (`RequireGlobalAdmin`), non solo
nascoste dal menu.

**Limitare un account ad alcuni siti o aree** (operatore di linea, manutentore
di un edificio): `openedge users create … --area 3`, poi `openedge users limit
<utente> --site 1 --area 3` o `--all` per togliere i limiti. Il server li applica
a ogni richiesta: tag, valori dal vivo, storico, allarmi, sinottici, ricette,
comandi, notifiche, i3X e agenti MCP. Restano comuni i documenti
dell'organizzazione (ordini, manutenzione, qualità, turni, registri); ciò che
riguarda l'organizzazione intera (utenti, rapporti, regole, inventario,
MQTT del browser) risponde `403` con codice `plant_scope`: non è
un guasto. Un sito o un'area che è l'unico limite di qualcuno non si elimina
(`409`, dice di chi). Per clienti diversi usa organizzazioni diverse, non aree.
Tabella completa: `docs/getting-started/ROLES_AND_ONBOARDING.md`.

### Moduli e pacchetti (solo global admin)

OpenEdge ha un **core sempre attivo** (edge, tutti i driver, impianto, allarmi,
storico, trend, sinottici, report, MQTT, i3X, integrazioni, utenti) e
**pacchetti verticali** da accendere o spegnere per organizzazione:

| Pacchetto | Moduli (tra parentesi: richiede) |
|---|---|
| `production` | `oee`(shifts) `shifts` `recipes` `maintenance` `kpis` `production_orders` `downtime`(oee) `batch`(production_orders, traceability) `scheduling` `cmms`(maintenance) `labor` `shift_log` |
| `buildings` | `equipment` `schedules` `fdd`(equipment) `sequences` `building_automation` `engineering`(equipment) `occupancy` `resources` `special_systems` |
| `energy` | `energy` `tenant_billing`(energy) |
| `utility` | `grid` `water` `renewables` `soe` |
| `quality` | `quality` `traceability`(production_orders) `quality_nc` |
| `compliance` | `data_integrity` `esignature`(data_integrity) `haccp` |
| `ot_security` | `assessment` `nis2_incidents` `nis2_registers` `siem_export` `ot_assets` `ot_zones` `ot_ids` `ot_risk` |
| `analytics` | `forecast` |

Il core comprende anche `automation` (regole) e `protocol_servers`. Niente
licenze: tutto gratuito e tutto acceso per una nuova organizzazione. Spegnere
conserva i dati; un modulo si spegne con quelli che richiede e accenderlo
riaccende le sue dipendenze. Per un primo cliente conviene spegnere i pacchetti
che non usa: menu più corto, meno superficie. Dettagli: `docs/reference/MODULES.md`.

```bash
openedge modules catalog
openedge orgs modules 3                              # stato
openedge orgs modules 3 --disable buildings --apply  # chiave di pacchetto o di modulo
openedge orgs modules 3 --enable oee --apply
```

Da interfaccia: Organizzazioni → Impostazioni → Moduli. Un org admin vede lo
stato ma non lo cambia; le API di un modulo spento rispondono 403
`module_disabled` agli utenti dell'organizzazione.

### Lista / aggiorna / elimina

```bash
curl -H "Authorization: Bearer $TOKEN" https://app.tuazienda.com/api/organizations
curl -X PUT  https://app.tuazienda.com/api/organizations/3 -H "Authorization: Bearer $TOKEN" -d '{"name":"Acme Aggiornato"}'
curl -X DELETE https://app.tuazienda.com/api/organizations/3 -H "Authorization: Bearer $TOKEN"

# Forza MFA per tutti gli utenti di un'org (solo global admin)
curl -X PUT https://app.tuazienda.com/api/organizations/3/mfa-required \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"mfa_required": true}'
# → utenti senza MFA configurato vengono bloccati al login con messaggio "configura MFA dal browser"
```

---

## MFA / Autenticazione a due fattori

### Per org (admin enforcement)

| Scenario | Comportamento |
|----------|--------------|
| `mfa_required=false` (default) | MFA opzionale per ogni utente |
| `mfa_required=true` + utente ha TOTP | Login normale con codice OTP |
| `mfa_required=true` + utente senza TOTP | Login bloccato, messaggio "configura MFA" |
| SSO (OpenID Connect) | MFA delegato al provider — TOTP OpenEdge non richiesto |

### Gestione MFA utente via API

```bash
BASE=https://app.tuazienda.com
AUTH=(-H "Authorization: Bearer $TOKEN")

# Stato MFA dell'utente corrente
curl "${AUTH[@]}" $BASE/api/auth/mfa/status

# Setup — genera secret e QR URL
curl -X POST "${AUTH[@]}" $BASE/api/auth/mfa/setup

# Attiva — verifica primo codice, restituisce 8 codici di recupero
curl -X POST "${AUTH[@]}" $BASE/api/auth/mfa/enable \
  -H "Content-Type: application/json" -d '{"code":"123456"}'
# Risposta: {"message":"MFA attivato","recovery_codes":["A1B2-C3D4-E5F6",...]}

# Rigenera codici di recupero (brucia i vecchi)
curl -X POST "${AUTH[@]}" $BASE/api/auth/mfa/recovery-codes

# Disattiva (richiede password)
curl -X DELETE "${AUTH[@]}" $BASE/api/auth/mfa/disable \
  -H "Content-Type: application/json" -d '{"password":"mia-password"}'
```

### Codici di recupero

- Generati automaticamente all'attivazione MFA: **8 codici** formato `XXXX-XXXX-XXXX`
- Mostrati **una sola volta** — salvare in un posto sicuro
- Ognuno è **usa-e-getta**: una volta usato viene marcato come consumato
- Rigenera con `POST /api/auth/mfa/recovery-codes` (invalida tutti i vecchi)
- Funzionano sia dal browser che dalla CLI

**Telefono e codici persi**: un amministratore azzera la verifica dell'utente
da Utenti → scudo, o con `openedge users reset-mfa <utente>` (`DELETE
/api/users/:id/mfa`). Prima fatti confermare dall'utente, di persona o al
telefono, che la richiesta è sua: dopo, per entrare basta la password. Non è tra
gli strumenti MCP: lo decide una persona. Account bloccato per troppi tentativi:
`openedge users unlock <utente>`.

---

## Single sign-on (OpenID Connect)

Un provider per organizzazione: Keycloak, Microsoft Entra ID, Google Workspace,
Okta, Authentik, Auth0. Guida passo passo: `docs/modules/SSO.md`.

1. Sul provider: crea un client "web" con redirect URI
   `https://<OPENEDGE_PUBLIC_URL>/api/auth/sso/oidc/callback` (la pagina la mostra,
   copiabile) e, per i ruoli, un mapper dei gruppi (Keycloak: `realm_access.roles`
   o un mapper `groups`).
2. In OpenEdge (admin dell'organizzazione): Impostazioni → Utenti → Accesso →
   preset del provider, issuer, client id e segreto (richiede `ENCRYPTION_KEY`),
   domini e-mail ammessi, gruppi → ruoli, creazione automatica degli utenti →
   "Prova il provider" → salva.
3. "Solo SSO" toglie la password agli utenti dell'organizzazione; l'amministratore
   globale conserva sempre password + MFA per rientrare.

- `OPENEDGE_PUBLIC_URL` deve essere impostato: il redirect URI deriva da lì.
- Issuer condivisi (accounts.google.com, Entra `common`) richiedono i domini ammessi.
- Un dominio e-mail appartiene a una sola organizzazione.
- Chi entra solo con SSO non ha password locale: per le firme elettroniche serve
  impostarne una.

## Edge Installer (deploy edge remoto)

L'org admin scarica un ZIP pre-configurato dalla UI (Infrastructure → Download Edge Installer) o via API:

```bash
curl -o edge-installer.zip \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Organization-ID: 3" \
  https://app.tuazienda.com/api/organizations/3/edge-installer
```

Il cliente esegue solo:
```bash
unzip edge-installer.zip && cd edge && ./install.sh
```

ZIP contiene: `docker-compose.yml`, `.env` pre-compilato con credenziali MQTT org, `install.sh`, `install.ps1`.

---

## Release, aggiornamenti e verifica

Riferimenti: `docs/development/RELEASES.md` (versioni, canali, come si fa una release,
verifica) e `SECURITY.md` (versioni supportate, segnalazioni, CRA).

### Che versione gira?

```bash
openedge version                       # CLI + server a cui sei loggato
curl -s -H "Authorization: Bearer $TOKEN" https://app.tuazienda.com/api/system/version
docker compose exec core-api ./core-api --version
docker compose logs core-api | grep '\[openedge\]'   # prima riga di ogni servizio
```

UI: Impostazioni → sotto il titolo, "Interfaccia x · Server y" (se differiscono,
il browser ha un bundle vecchio: ricarica).

### Quale tag di immagine usare (chiedi all'utente)

| Tag | Per chi |
|---|---|
| `:X.Y.Z` | produzione con versione bloccata (consigliato) |
| `:stable` / `:latest` | cloud, chi aggiorna ogni mese |
| `:lts` / `:X.Y-lts` | on-prem che aggiorna di rado: solo fix di sicurezza per 12 mesi |

Mai `:sha-…` o immagini del master in produzione: non sono firmate né su un canale.

### Aggiornare

- **On-prem**: `make update-check` (cosa cambierebbe) → `make update`; indietro con
  `make update-rollback`. Con le immagini firmate invece di compilare:
  `OPENEDGE_IMAGE_TAG=X.Y.Z` in `.env` e l'overlay `docker-compose.ghcr.yml`.
- **Server senza internet**: su un PC con internet e Docker
  `make offline-bundle RELEASE=X.Y.Z [DRIVERS="modbus s7"] [WITH="forecast"]`, poi sul
  server `tar -xf openedge-X.Y.Z-offline-amd64.tar` e `sudo openedge-X.Y.Z-offline-amd64/install.sh`:
  installa, oppure aggiorna ciò che c'è con backup e ritorno automatico
  (`docs/deploy/DEPLOYMENT.md`).
- **Box edge**: OTA (sezione sotto). Un box è legato alla versione del server
  che ha generato il suo installer (`DRIVER_IMAGE_TAG`).
- Prima di un salto di più versioni: leggere in CHANGELOG le sezioni
  `Changed (action may be needed)` di ogni versione intermedia.

### Verificare firma e SBOM prima di installare

```bash
IDENTITY='^https://github\.com/inferis995/openedge/\.github/workflows/build\.yml@refs/tags/v'
ISSUER=https://token.actions.githubusercontent.com
cosign verify ghcr.io/inferis995/openedge-core-api:3.21.0 \
  --certificate-identity-regexp "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
gh attestation verify oci://ghcr.io/inferis995/openedge-core-api:3.21.0 --repo inferis995/openedge
```

Gli SBOM CycloneDX (Go, npm, una per immagine) sono allegati alla release
GitHub con `SHA256SUMS` firmato; per un cliente che deve tracciare i componenti
(CRA, NIS2) sono quelli da consegnare.

Box edge con internet: `OPENEDGE_VERIFY_SIGNATURES=true` nel `.env` → driver e
OTA non firmati vengono rifiutati. NON attivarlo su un server con immagini
costruite in locale (`make start`): non sono firmate e verrebbero tutte
rifiutate; né su un box senza accesso a internet (cosign deve raggiungere
Sigstore).

### Vulnerabilità

Mai in una issue pubblica: GitHub → Security → Report a vulnerability
(`SECURITY.md`). Se una vulnerabilità è **sfruttata attivamente**, il CRA
impone early warning entro 24 h e notifica entro 72 h a CSIRT/ENISA: avvisa
subito il maintainer, la procedura è in `SECURITY.md`.

### Fare una release (maintainer)

1. CHANGELOG: `## [Unreleased]` → `## [X.Y.Z] - AAAA-MM-GG`, nuovo
   `## [Unreleased]` vuoto sopra (PR).
2. CI verde sul commit, incluso "Upgrade N-1 → N".
3. `git tag -a vX.Y.Z -m "OpenEdge X.Y.Z"` (LTS: aggiungere `-m "Channel: lts"`)
   e `git push origin vX.Y.Z`. Il workflow Release fa immagini, firme, SBOM e
   release GitHub. Non spostare né cancellare tag pubblicati.

---

## OTA Edge Updates

```
Super admin → Impostazioni → Sistema → Versioni → "Pubblica versione"
  Richiede: versione, URL artifact, SHA256 checksum (64 char hex)
  Crea approvazione "pending" per ogni org automaticamente

Org admin → avviso "Aggiornamento … disponibile" in cima alle pagine → "Controlla e approva"

Edge agent (driver-manager) → ogni 5 min controlla /api/edge/update-check
  Se approved=true: scarica → verifica SHA256 → applica → health check
  Se applicazione o health check falliscono: riporta apply_failed (NESSUN
  rollback automatico: il box resta sulla versione precedente o va ripristinato
  a mano dal backup)

Con OPENEDGE_VERIFY_SIGNATURES=true nel .env del box, un'immagine OTA (o di un
driver) senza la firma cosign del workflow di release viene rifiutata
(ERR_DRIVER_IMAGE_SIGNATURE). Vedi "Release, aggiornamenti e verifica".

Stato flotta: UI → Releases → Fleet Status
```

---

## Configurazione SMTP

```bash
# Da UI: System → Settings → Notifications → Email
# oppure via API:
curl -X PUT https://app.tuazienda.com/api/system/settings \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "notif_email_enabled": "true",
    "notif_email_smtp_host": "smtp.gmail.com",
    "notif_email_smtp_port": "587",
    "notif_email_use_tls": "false",
    "notif_email_username": "noreply@tuazienda.com",
    "notif_email_password": "gmail-app-password",
    "notif_email_from": "noreply@tuazienda.com",
    "notif_email_to": "alerts@tuazienda.com"
  }'
```

Lo stesso relay invia i **report programmati** (`docs/modules/REPORTS.md`): per i
report grandi l'email porta un link firmato invece degli allegati, e il link
usa `OPENEDGE_PUBLIC_URL` (senza, i file vanno sempre in allegato). Fuso
orario dei report, conservazione in archivio e soglia del link si impostano per
organizzazione da Report → Impostazioni
(`PUT /api/reports/settings`).

---

## Notifiche (Slack / Teams / PagerDuty)

```bash
# Slack
curl -X PUT https://app.tuazienda.com/api/system/settings \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"notif_slack_enabled":"true","notif_slack_webhook_url":"https://hooks.slack.com/..."}'

# Microsoft Teams
curl -X PUT https://app.tuazienda.com/api/system/settings \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"notif_teams_enabled":"true","notif_teams_webhook_url":"https://outlook.office.com/webhook/..."}'

# PagerDuty
curl -X PUT https://app.tuazienda.com/api/system/settings \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"notif_pagerduty_enabled":"true","notif_pagerduty_routing_key":"abc123..."}'

# Test canale
curl -X POST https://app.tuazienda.com/api/system/notifications/test \
  -H "Authorization: Bearer $TOKEN"
```

### Notifiche push sul telefono (app mobile, docs/modules/MOBILE.md)

Canale `push`, sempre attivo se il server ha le chiavi VAPID. Chiedi all'utente:

1. **HTTPS** con un certificato di cui i telefoni si fidano (on-prem: `make
   onprem-tls` e la CA interna installata sui telefoni, oppure un certificato
   proprio). Su http l'app non si installa e le push non funzionano.
2. **`ENCRYPTION_KEY`** (32 caratteri) su core-api: al primo avvio genera le
   chiavi VAPID e salva la privata cifrata (`push_vapid`). Senza, push spento con
   il motivo nel profilo. Non cambiare la chiave dopo: le push si fermano (log
   chiaro) finché non si rimette quella vecchia.
3. **Uscita verso internet** dal server verso i servizi push dei browser
   (`fcm.googleapis.com`, `updates.push.services.mozilla.com`,
   `web.push.apple.com`, `*.push.apple.com`, `*.notify.windows.com`). Un on-prem
   isolato non può inviare push.
4. **iPhone/iPad**: iOS 16.4+ e l'app aggiunta alla schermata Home (Safari →
   Condividi → Aggiungi alla schermata Home).

Variabili facoltative: `OPENEDGE_PUSH_SUBJECT=mailto:ops@tuazienda.com`
(consigliata in produzione), `OPENEDGE_PUSH_ALLOWED_ENDPOINTS` (solo per un
servizio push self-hosted). Per spegnere il canale a tutti:
`{"notif_push_enabled":"false"}` nelle impostazioni di sistema.

Ogni utente attiva le notifiche dal proprio dispositivo: Profilo → Notifiche
push → Attiva, poi **Invia una prova**.

---

## Commissioning: gateway e tag

Con la CLI o con i tool MCP (tra parentesi) si fa tutto quello che si fa dalle pagine
Gateway e Tag. Una configurazione sbagliata viene rifiutata quando si salva, con parole che
dicono come correggerla: leggile, non riprovare a caso.

Prima di cominciare chiedi: protocollo, indirizzo del dispositivo, l'elenco dei punti (o se
il dispositivo sa darlo), ogni quanto servono i valori, quali punti si comandano e da chi.

### 1. Il gateway

Un gateway è un dispositivo, un bus o un broker.

```bash
openedge gateways create --area 3 --name PLC1 --driver S7 --host 192.168.1.20 --config '{"rack":0,"slot":1}'
openedge gateways test 1             # (test_gateway) il server prova a raggiungere il dispositivo
openedge gateways diagnostics 1      # (get_gateway) che cosa dice il driver, dopo qualche secondo
```

| Driver | Connessione (`--config`) | Indirizzo di un tag | Pagina |
|---|---|---|---|
| `S7` | `{"host":"192.168.1.20","rack":0,"slot":1}` | `DB10.DBD4`, `DB10.DBX0.3`, `M10.0`, `IW64` | docs/drivers/S7.md |
| `MODBUS_TCP` | `{"host":"192.168.1.10","slave_id":1}`; seriale: `{"transport":"rtu","device":"/dev/ttyUSB0","baud_rate":9600}` | `40001`, `HR40070`, `40010.3` (bit), `3/40001` (unità 3) | docs/drivers/MODBUS.md |
| `OPC_UA` | `{"endpoint":"opc.tcp://192.168.1.30:4840","security_mode":"SignAndEncrypt","auth_mode":"Username","username":"u","password":"p"}` | `ns=2;s=Linea1.Temp` | docs/drivers/OPCUA.md |
| `ETHERNET_IP` | `{"host":"192.168.1.50","path":"1,0"}` | `Motor_Speed`, `Program:Main.Passi[3].Temp` | docs/drivers/DRIVERS.md |
| `MQTT` | `{"host":"broker.example.com","username":"u","password":"p"}`; senza `host` è il broker della piattaforma | il topic intero, più `json_path` | docs/drivers/MQTT.md |
| `REDIS` | `{"host":"192.168.1.60","db":0}` | `linea1:temp`, `linea1#temp` (campo di un hash) | docs/drivers/REDIS.md |
| `LORAWAN` | `{"server_type":"chirpstack","host":"192.168.1.70","application_id":"12"}` | `cella-1/temperature`, `cella-1/@rssi` | docs/drivers/LORAWAN.md |
| `BACNET_IP` | `{"cov_enabled":true}` | `1001/AI:3` | docs/modules/BUILDINGS.md |
| `KNX_IP` | `{"host":"192.168.1.90"}` | `1/2/3:9.001`, `1/2/1:1.001>1/2/0` | docs/modules/BUILDINGS.md |
| `MBUS` | `{"host":"192.168.1.35","port":10001}` | `5/0413`, `12345678/0413` | docs/modules/BUILDINGS.md |
| `WMBUS` | `{"device":"/dev/ttyUSB0","mode":"T1","stale_after_s":900}` | `12345678/0C13` | docs/drivers/DRIVERS.md |
| `SNMP` | `{"host":"192.168.1.40","version":"2c","community":"public"}` | `1.3.6.1.2.1.33.1.2.5.0*0.1` | docs/drivers/DRIVERS.md |
| `IEC_104` | `{"host":"192.168.1.80","common_address":1}` | `1/1001:sp`, `1/1001:sp>5002` | docs/drivers/DRIVERS.md |
| `DNP3` | `{"host":"192.168.1.81","master_address":1,"outstation_address":10}` | `30/5`, `1/0>12/0` | docs/drivers/DRIVERS.md |

Ogni cosa ha un nome solo, uguale per tutti: `host`, `port`, `username`, `password`, `tls`
(`endpoint` per OPC UA, `device` per una porta seriale). La pagina del driver ha tutte le
chiavi e quello che va preparato **sul dispositivo** (PUT/GET e blocchi non ottimizzati su
S7-1200/1500, certificato da accettare su OPC UA, permessi sul broker): è la causa più comune
di un gateway che non legge, quindi dillo prima.

`--host`, `--port`, `--stale-after-s`, `--simulation` e `--backup` hanno la loro opzione; il
resto va in `--config`. Le password rilette sono `********`: rimandate così restano com'erano.

Chiavi che valgono per ogni driver:

| Chiave | A che cosa serve |
|---|---|
| `stale_after_s` | Dopo quanti secondi di silenzio un valore non è più buono (`stale`). Dove è il dispositivo a parlare (MQTT, LoRaWAN, KNX, wireless M-Bus, BACnet COV) senza questo nessuno si accorge di un sensore muto. Regola: due invii persi più un margine (un logger ogni 8 ore: 61200). Si può mettere anche su un tag |
| `simulation` | `true`: nessun dispositivo, valori plausibili nel campo di ogni tag, marcati `simulated`. Per preparare pagine e allarmi e per la formazione. **Va tolta prima di andare in produzione** |
| `backup` | Che cosa cambia sul secondo dispositivo di una coppia ridondata: `{"host":"10.0.0.2"}`. Se quello in uso tace per 10 secondi si passa all'altro |

**Dieci macchine uguali**: si fa bene la prima, tag e allarmi compresi, e si copia
(`copy_gateway`). Si dice solo che cosa cambia; o si copia tutto o niente.

```bash
openedge gateways copy 1 --name "Pompa 2" --set host=192.168.1.21 --names P01=P02 --addresses DB10.=DB11.
```

Un gateway si sposta in un'altra area della stessa organizzazione con
`openedge gateways set 1 --area 5` (`update_gateway` con `area_id`): tag, storico e allarmi
restano, i topic dei valori cambiano. Chi li legge dal broker va avvisato prima.

### 2. I tag

La strada giusta dipende da quanti sono e da che cosa sa dire il dispositivo:

- **Il dispositivo dà l'elenco.** OPC UA: `openedge gateways browse 5` (`browse_opcua_nodes`).
  Gli altri cercano e creano i tag da soli: `openedge gateways bacnet|knx|mbus|wmbus|snmp|enip|telecontrol|lorawan --help`,
  `openedge utility sunspec`.
- **Tanti, da un elenco del cliente.** Un foglio CSV o Excel:

  ```bash
  openedge tags export 1 --template --out tag.csv   # (get_tag_sheet) intestazioni e quattro esempi per quel driver
  openedge tags import 1 tag.csv                    # (import_tags) anteprima: che cosa farà ogni riga
  openedge tags import 1 tag.csv --apply            # tutto o niente
  ```

  Bastano Nome, Indirizzo e Tipo; ogni altra impostazione ha la sua colonna, in italiano o in
  inglese. Una colonna che manca non cambia nulla: `tags export` senza `--template` dà i tag che
  ci sono già, da correggere e reimportare. Mostra l'anteprima alla persona prima di `--apply`.
- **Uno.**

  ```bash
  openedge tags create --gateway 1 --alias Pressione --code DB10.DBW4 --data-type INT \
    --scaling-enabled --scaling-raw-max 27648 --scaling-eu-max 10 --eu-unit bar \
    --raw-fault-low -4864 --raw-fault-high 32511 --historize --write-access none
  ```

- **Lo stesso cambiamento su molti** (`update_tags`): `openedge tags set $(openedge tags list --gateway 1 --ids) --scan-rate-ms 500`.
  Tutti o nessuno.

Che cosa decidere per ogni punto (docs/modules/TAGS.md, docs/reference/EU_SCALING.md):

| Impostazione | Domanda |
|---|---|
| `data_type` | Il tipo **sul dispositivo**. Un INT con conversione ha comunque i decimali |
| `scaling_*`, `eu_unit`, `eu_decimals` | Il dispositivo dà conteggi o già l'unità? `linear`, `sqrt` (portata da differenza di pressione), `table` (serbatoio o sensore con la sua taratura) |
| `raw_fault_low`, `raw_fault_high` | Che cosa legge con il filo staccato? Oltre quei limiti il valore è cattivo invece di sembrare molto basso |
| `value_labels` | Uno stato? I suoi testi: `'0=Fermo;1=In marcia;2=Guasto'` |
| `scan_rate_ms` | Più lento o più veloce del gateway (da 50 ms a un giorno)? Vuoto: come il gateway |
| `write_access`, `write_min`, `write_max` | Si comanda? `none` per le misure, `operate` per chi ha il permesso di scrittura, `admin` solo per gli amministratori; ed entro quali limiti |
| `historize`, `historize_mode`, `historize_deadband` | Serve nel tempo? Ogni cambiamento (`change`), ogni lettura (`all`) o un valore per intervallo (`interval`) |

Gli allarmi di un tag: `openedge tags alarms 12 --set '[...]'` (`set_tag_alarms`).

### 3. Le scritture

Leggere non basta per comandare. Per BACnet, KNX, SNMP, EtherNet/IP, IEC 104 e DNP3 le
scritture sono spente finché la connessione ha `"writes_enabled": true`; per tutti conta
`write_access` del tag. Prova ogni comando una volta, con qualcuno davanti alla macchina:
`openedge tags write` dice se il dispositivo ha il valore riletto.

### 4. Prima di andare in produzione

1. `openedge gateways list`: tutti `online`, nessuno `simulated`, tutti i tag buoni.
2. `openedge tags values --not-good`: vuoto, o ogni riga ha una spiegazione. `config_error` si
   corregge sul tag, non passa da solo. I motivi: skill `openedge`, sezione 4.
3. `openedge gateways diagnostics <id>`: nessuna lettura saltata. Se ce ne sono, il tempo di
   lettura è più corto di quanto il dispositivo regge: alzare `scan_rate_ms` ai valori lenti.
4. `openedge tags list --forced`: nessun valore forzato rimasto dalle prove.
5. Confrontare qualche valore, uno per tipo di conversione, con il display della macchina: la
   scala sbagliata di dieci volte si vede solo così.
6. Staccare un sensore, dove si può: il tag deve diventare cattivo, non andare a zero.
7. Dove parla il dispositivo, `stale_after_s` impostato.
8. Ogni comando provato; `write_access` a `none` o `admin` dove non deve scrivere un operatore.
9. Per una coppia ridondata: spegnere il primo e vedere `device: backup` nella diagnostica.

Poi docs/deploy/GO-LIVE.md per il resto dell'installazione.

### 5. Dopo

- Spegnere e riaccendere senza perdere niente: `openedge gateways disable|enable`, `openedge tags disable|enable`.
- Cancellare un gateway cancella i suoi tag e il loro storico: vuole `--force`, e il sì di una persona.
- Chi ha cambiato un tag e com'era prima: `openedge tags revisions 12`, `openedge tags restore 12 3`.
- La stessa chiave su molti gateway: `openedge gateways configure --site 1 --driver MQTT --set '{"stale_after_s":86400}'`,
  poi `--apply`.

---

## Data logger MQTT con payload binari (decoder, MiDo)

Per dispositivi che non mandano JSON — frame binari/base64/hex, più letture in
un messaggio, invio ogni poche ore con lo storico — il gateway MQTT ha un
**decoder**: un preset (`mido`) o una funzione JavaScript `decode(msg)`.

```bash
openedge decoders presets
# Prova su un messaggio vero, nulla viene salvato:
mosquitto_sub -h <broker> -u <user> -P <pass> -t '<topic>' -C 1 > msg.txt
openedge decoders test --preset mido --payload-file msg.txt --topic '<topic>'
```

Gateway (broker esterno + preset + storico):

```bash
openedge gateways create --area <id> --name "MiDo Cariati" --driver MQTT \
  --host broker.example.com --stale-after-s 86400 --config '{
  "username":"<user>","password":"<pass>","client_id":"openedge-<org>-<area>",
  "decoder_preset":"mido","alarms_on_history":true}'
```

| Chiave | Effetto |
|---|---|
| `decoder_preset` / `decoder_script` | Come leggere il payload. Validati al salvataggio. |
| `stale_after_s` | Secondi senza dati prima che i tag non siano più buoni (`stale`). Mettilo ben sopra l'intervallo di invio, così un invio saltato non fa scattare nulla (invio ogni 4-6 h: 86400, un giorno). Assente: nessun controllo. |
| `alarms_on_history` | Allarmi valutati su tutte le letture del pacchetto con i loro orari; notificato solo ciò che è ancora attivo all'ultima lettura (o la fine di uno già notificato). |
| `client_id` | Il nome con cui il broker riconosce il driver e gli tiene i messaggi. Unico: due client con lo stesso nome si scollegano a vicenda. Senza, ne ha già uno suo. |

Tag: più tag sullo **stesso topic**, distinti dal **percorso JSON** (il campo
della lettura decodificata). Importali da foglio:

```
Nome;Indirizzo;Tipo;Storicizza;Unità;Decimali;Percorso JSON
P1_AN1;site/863266053566249/dataup/up;REAL;true;;2;in7
P1_AN2;site/863266053566249/dataup/up;REAL;true;;2;in8
P1_BATTERIA;site/863266053566249/dataup/up;REAL;true;V;2;batteria
```

```bash
openedge tags import <gateway-id> foglio.csv            # anteprima riga per riga
openedge tags import <gateway-id> foglio.csv --apply    # tutto o niente
```

Preset MiDo: `in<N>` per ogni ingresso (AN1/AN2 sono gli ingressi annunciati
con quell'etichetta nel messaggio AN — verifica con `decoders test` su un AN
prima di importare), `batteria`, `rssi`, `sqi`, bit di stato e di allarme.
Ogni lettura è storicizzata al suo orario; il valore corrente resta il più
recente anche se un pacchetto vecchio arriva dopo.

---

## Storico: che cosa salvare, spazio, durata, esportazioni

Dettagli: `docs/modules/HISTORIAN.md`. Lo storico è sempre attivo e salva i
**cambiamenti**; da decidere con l'utente sono tre cose: quanto a lungo
tenerlo, che cosa salvare dei segnali veloci, e se davanti a OpenEdge c'è un
altro proxy.

### Che cosa salvare

Chiedi quali segnali ci sono e imposta per gruppi (da amministratore, vale
subito, senza riavvii):

| Segnale | Impostazione | Comando |
|---|---|---|
| Misure analogiche | al cambiamento, banda morta pari alla precisione dello strumento (nell'unità del tag) | `openedge history storage set <tag>... --mode change --deadband 0.2` |
| Stati, allarmi, contatori | al cambiamento, senza banda morta (è l'impostazione iniziale) | |
| Dati rari: analisi, pesate, letture a turno, sensori a batteria | ogni messaggio | `openedge history storage set <tag>... --mode all` |
| Segnali veloci: vibrazioni, correnti a 100 ms | un campione per intervallo | `openedge history storage set <tag>... --mode interval --min-interval 1s` |

Una misura ferma viene salvata comunque ogni 10 minuti: è la prova che lo
strumento era vivo, e costa poco. Il tempo si cambia per un tag con
`--max-interval`, per tutta l'installazione con `openedge settings
history-max-interval 30m`. Un tag che trasmette ogni otto
ore non ha bisogno di niente: ogni suo messaggio viene salvato.

### Quanto spazio

Conta le **letture salvate al giorno per tag**, non i tag:

| Letture salvate | Un tag, un anno |
|---|---|
| 1 al secondo | circa 450 MB |
| 1 al minuto | circa 40 MB |
| 1 ogni 5 minuti | circa 10 MB |
| 1 ogni 10 minuti (valore fermo) | circa 5 MB |
| 3 al giorno | meno di 1 MB |

Sotto: circa 180 byte per lettura nei primi 7 giorni e circa 10 dopo la
compressione, più la sintesi di ogni minuto in cui c'è almeno una lettura
(circa 200 byte, circa 50 dopo 7 giorni): per questo passare da una lettura al
secondo a una al minuto risparmia dieci volte, non sessanta.

Esempio: 300 tag, di cui 200 misure che cambiano ogni minuto, 20 segnali
salvati ogni secondo e 80 stati → 200 × 40 MB + 20 × 450 MB + 80 × 5 MB ≈
18 GB all'anno. Lascia libero almeno altrettanto per i backup, che contengono
lo storico, e per il ripristino, che lo tiene due volte.

Su un impianto già in funzione si misura:

```bash
# i dieci tag che scrivono di più nelle ultime 24 ore
openedge history storage list --limit 1000 --json \
  | jq -r '.tags | sort_by(-.readings_24h)[:10][] | "\(.readings_24h)\t\(.path) / \(.name)"'

# quanto occupano letture e sintesi
docker compose exec postgres psql -U industrial_user -d industrial_edge -c "
  SELECT hypertable_name AS tabella, pg_size_pretty(hypertable_size(format('%I.%I', hypertable_schema, hypertable_name)::regclass)) AS spazio
  FROM timescaledb_information.hypertables WHERE hypertable_name = 'tag_history'
  UNION ALL
  SELECT view_name, pg_size_pretty(hypertable_size(format('%I.%I', materialization_hypertable_schema, materialization_hypertable_name)::regclass))
  FROM timescaledb_information.continuous_aggregates"
```

Quando il disco cresce troppo: prima una banda morta (o `--min-interval 1m`)
ai pochi tag in cima all'elenco, poi la durata. Mai cancellare righe a mano:
le sintesi e le prove di integrità non tornerebbero.

### Quanto a lungo

```bash
openedge settings history-retention            # 365 giorni, se nessuno l'ha cambiata
openedge settings history-retention 730        # due anni; 0 = per sempre
openedge settings history-retention 180 --delete-older   # accorciare cancella: chiedere conferma alla persona
```

La durata vale per tutta l'installazione e per letture e sintesi al minuto; le
sintesi orarie restano tre volte tanto, quelle giornaliere per sempre. Un
report di tre anni fa per giorno si può quindi fare anche con un anno di
letture. Con il pacchetto Compliance contano le sue politiche e i blocchi
legali (`docs/modules/COMPLIANCE.md`): prima di accorciare, guardarle.

### Esportazioni dietro un proxy

Un file dello storico viene preparato **per intero** e poi inviato: milioni di
righe sono minuti senza un byte sulla connessione. Il server web di OpenEdge
aspetta 15 minuti, Traefik e Caddy come li configura OpenEdge non hanno un
limite. Un proxy, una CDN o un bilanciatore **del cliente** di solito taglia a
60 secondi: il sintomo è un `504` su `/api/history/export`.

```nginx
# nginx del cliente davanti a OpenEdge
location = /api/history/export {
    proxy_pass         https://openedge.interno;
    proxy_set_header   Host $host;
    proxy_read_timeout 15m;
    proxy_buffering    off;
}
```

HAProxy: `timeout server 15m` nel backend; bilanciatore cloud: *idle timeout*.
Dove non si può alzare: un periodo più breve, valori a intervalli
(`--interval 15m`), o `openedge history export` dalla rete interna. Il file
sta in `/tmp` del container di core-api finché non è inviato: circa 500 MB per
5 milioni di righe. Un `503` con `Retry-After` vuol dire che altri due file
sono in preparazione.

### Lo storico non si riempie

1. `openedge tags get <tag>`: il valore corrente arriva? Se no è il driver o il
   gateway (*Driver MQTT: niente dati*, *Driver non parte*).
2. `openedge history storage list <tag>`: è salvato (`STORED`)? Quando è stata
   l'ultima lettura? Un valore fermo dentro la banda morta scrive solo ogni 10
   minuti.
3. `openedge history events --start today`: il gateway si è scollegato?
   `OpenEdge was off` = era spento il server: i valori finiscono lì e
   riprendono quando torna, un buco e non un errore.
4. `docker compose logs --since 1h engine-historian`: database o broker non
   raggiungibili (le letture aspettano su disco e vengono salvate dopo),
   letture rifiutate, orologio sbagliato (più di 5 minuti nel futuro o una
   data impossibile: si usa l'ora di arrivo, metrica `wrong_clock`), letture di
   un registro più vecchie della conservazione (lasciate fuori, `too_old`).

---

## Previsioni dei tag (Timestral)

Dettagli: `docs/modules/FORECASTING.md`. Le previsioni sono **attive di default** con
il motore statistico in Go: non serve installare niente. Timestral è un
miglioramento opzionale, gira sul processore e i dati non escono dal server.

Chiedi all'utente se vuole attivare Timestral, e con quale modello (default
`Timestral-28M`, 2 GB di RAM per il container; tabella dei requisiti in
`docs/modules/FORECASTING.md` → "Installare il modello Timestral"). Se sì:

```bash
make forecast-up                 # on-prem: FORECASTER_URL nel .env, avvio, riavvio core-api
make forecast-up STACK=vps       # VPS con Traefik
make forecast-status             # {"status": "ok", ...} quando i pesi sono caricati
make forecast-logs
make forecast-down               # torna al solo motore statistico
```

Coolify: attiva il profilo compose `forecast` e imposta
`FORECASTER_URL=http://forecaster:8000` nelle variabili della risorsa, poi
redeploy. Server senza internet: `make forecast-import-model DIR=./Timestral-28M`
con `TIMESTRAL_MODEL=/models/Timestral-28M` e `HF_HUB_OFFLINE=1`.

- Il primo avvio scarica i pesi da Hugging Face nel volume `forecaster-models`.
  Server senza internet: copiare i pesi nel volume e `HF_HUB_OFFLINE=1`.
- **Licenza**: codice di inferenza Apache-2.0, pesi "Modified MIT". Farla
  leggere all'utente prima di installare presso clienti grandi.
- Per tag core-api tiene il motore che ha fatto meglio sullo storico: con
  Timestral acceso il motore statistico resta come confronto e riserva.
- Spegnere tutto: `FORECAST_ENABLED=false` su core-api. Per una sola
  organizzazione (global admin): Organizzazioni → Impostazioni → Moduli →
  Analisi avanzata → Previsioni, oppure `openedge orgs modules <id> --disable forecast --apply`.
- Impostazioni per livello (orizzonte, tipo di segnale): pagina Analisi →
  Previsioni → Impostazioni, oppure CLI `openedge forecast settings`.
- Macchine: Previsioni → Macchine → *Crea dai gateway* (o
  `openedge forecast machines from-gateways`) come partenza, poi un tag di
  marcia BOOL per macchina dove c'è: le previsioni imparano solo da quando gira.
- Settimane avanti: Previsioni → *In arrivo* mostra da solo ordini in corso,
  manutenzioni a ore, ricambi verso la scorta minima ed energia a fine mese
  (dai moduli attivi: CMMS, Ordini di produzione, Energia), e risponde a
  «quando arriva a…?» e «quanto farà entro…?». Niente da installare: servono
  almeno 3 giorni di storico, e la fiducia cresce con i giorni. In messa in
  servizio, salvare con notifica le domande che contano per il cliente
  (`openedge forecast ask --tag N --reach X --save --notify`).
- Configurazione completa, da interfaccia (Previsioni → Impostazioni, guida
  passo per passo) o da CLI: `openedge forecast setup` dice cosa manca e il
  comando per farlo (`shifts`, `maintenance`, `oee-profiles`, `forecast
  machines`, `forecast settings`). Da agente: prompt MCP `forecast-setup`.
- Metriche Prometheus: `openedge_forecast_run_seconds`,
  `openedge_forecast_results_total{status,engine}`,
  `openedge_forecast_engine_errors_total`.

## ACL MQTT per tenant

Ogni organizzazione ha due ruoli sul broker (edge e sola lettura per browser e
sistemi esterni), costruiti dai suoi siti e gateway e chiusi da un "nega tutto
il resto": un tenant non legge né scrive i topic di un altro, su qualsiasi
broker. core-api li ricostruisce all'avvio e ogni minuto se cambiano siti o
gateway (log `mqtt roles: rebuilt`). Nomi di organizzazioni o siti con `+`/`#`,
o che finirebbero sugli stessi topic di un'altra organizzazione, sono rifiutati
(409).

Unified Namespace e Sparkplug B sono indicizzati dall'id dell'organizzazione:
`uns/{org_id}/#` e il gruppo Sparkplug `org-{org_id}` (`spBv1.0/org-{org_id}/#`).
Un login esterno di sola lettura riceve entrambi; con il permesso di scrittura
(Organizzazioni → Infrastruttura → MQTT, la penna) può anche pubblicare i `_set`
del namespace e i DCMD/NCMD Sparkplug della sua organizzazione — mai di un'altra.

## Sparkplug B sui driver

Ogni driver è un edge node Sparkplug B, attivo di default: gruppo `org-{org_id}`,
edge node `{gateway}_{gateway_id}`, device = la macchina dello Unified Namespace.
Ha una sua connessione MQTT (client id del driver + `-spb`, stesso login) con
l'NDEATH come will. Per spegnerlo su un driver: `SPARKPLUG_ENABLED=false`
nell'ambiente di driver-manager (lo passa ai driver). La modalità di pubblicazione
(Sistema → MQTT) decide cosa esce: `dual` (namespace + Sparkplug, default),
`legacy_only` (solo namespace), `sparkplug_only` (solo Sparkplug: lo storico allora
legge le metriche Sparkplug). Un host (Ignition, Tahu) che si collega dopo chiede
le nascite con NCMD `Node Control/Rebirth`. Dettagli:
docs/adr/0002-sparkplug-on-every-driver.md.

---

## Troubleshooting

### Tag non buoni o valori fermi

```bash
openedge gateways diagnostics <id>       # stato, errore, tag con problemi e motivo
openedge tags values --not-good          # di tutta l'organizzazione
```

Il motivo dice da dove si comincia:

- `comm_failure` su tutti i tag di un gateway → rete, alimentazione, `host` e `port`. L'errore del
  driver è nella diagnostica.
- `config_error` → l'indirizzo o il tipo di quel tag. Resta così finché non lo correggi.
- `device_error` → il dispositivo risponde e rifiuta: permessi, nodo o tag non leggibile. Le sue
  parole sono in `message`.
- `stale` → il dispositivo tace, o `stale_after_s` è più corto del suo ritmo di invio.
- `no_data` → non è mai arrivato nulla: topic o indirizzo sbagliato, dispositivo spento.
- Gateway `offline` → il driver non gira: "Driver non parte", qui sotto.

### Driver MQTT: niente dati

```bash
openedge gateways diagnostics <id>
docker logs --since 1h driver-mqtt-<id>
```

- `not authorized` → utente e password del broker nel gateway.
- timeout o refused → l'uscita verso `host:port` è bloccata (`nc -zv <host> 1883`).
- tag `device_error` con un decoder → prova quel messaggio con `openedge decoders test`.
- collegato, ma i tag restano in attesa → i topic dei tag non sono quelli su cui il dispositivo
  pubblica (`mosquitto_sub -t '<prefisso>/#' -v`), o l'utente non può leggerli: alcuni broker
  accettano la richiesta e non mandano nulla.

### Container non parte

```bash
docker compose ps                      # stato tutti i container
docker compose logs -f core-api        # log API
docker compose logs -f mosquitto       # log MQTT
docker compose logs -f postgres        # log DB
```

### Driver non parte

```bash
docker images | grep industrial-driver  # verifica immagini presenti
make start                              # rebuild tutto se mancano immagini
docker compose logs -f driver-manager  # log driver-manager
docker logs driver-s7-5                # log di un driver: driver-<protocollo>-<id del gateway>
```

### Edge offline

```bash
# 1. Verifica heartbeat Redis
docker compose exec redis sh -c 'redis-cli --no-auth-warning -a "$REDIS_PASSWORD" get edge:ping:3'

# 2. Edge status via API
curl -H "Authorization: Bearer $TOKEN" https://app.tuazienda.com/api/organizations/3/edge-status

# 3. Log MQTT
docker compose logs mosquitto | grep "org-3"
```

### DB lento

```bash
docker compose exec postgres psql -U industrial_user -d industrial_edge \
  -c "SELECT count(*), state FROM pg_stat_activity GROUP BY state;"
docker compose restart core-api   # libera connection pool
```

### Reset completo (SOLO DEV — cancella tutti i dati)

```bash
make clean && make start
```

---

## Comandi rapidi

```bash
make start           # prima installazione — build + start
make onprem-tls      # HTTPS con CA interna
make up              # start (immagini già presenti)
make down            # stop
make restart         # stop + start
make logs            # tutti i log in real-time
make install-service # systemd auto-start al boot
make export-root-ca  # esporta CA per browser operatori
make backup-now      # backup immediato del database
make backup-full     # archivio cifrato per ricostruire il server
make update          # upgrade, con ritorno automatico se non funziona
make monitoring-up   # Prometheus + Grafana + Loki
make vps-up          # VPS — server only (edge su macchine separate)
make vps-up-edge     # VPS — all-in-one (server + driver-manager + immagini driver)
make build-cli       # CLI → bin/openedge  (make install-cli → /usr/local/bin)
make coolify-up      # Coolify — server only
make coolify-up-edge # Coolify — all-in-one
make help            # lista completa comandi
```

---

---

## OpenEdge CLI — installazione e configurazione

Il CLI `openedge` è il binario da riga di comando che si usa per gestire la piattaforma
senza aprire il browser. Si installa **una volta sola** sulla macchina dell'operatore.

### Installazione da sorgente (su macchina con il repo clonato)

```bash
cd /path/to/openedge
make build-cli        # compila → bin/openedge
make install-cli      # copia in /usr/local/bin/openedge (richiede sudo)
```

### Installazione binario pre-compilato (su qualsiasi macchina)

```bash
# Linux amd64
curl -sL https://github.com/inferis995/openedge/releases/latest/download/openedge-linux-amd64 \
  -o /usr/local/bin/openedge && chmod +x /usr/local/bin/openedge

# macOS arm64 (Apple Silicon)
curl -sL https://github.com/inferis995/openedge/releases/latest/download/openedge-darwin-arm64 \
  -o /usr/local/bin/openedge && chmod +x /usr/local/bin/openedge
```

### Login — on-prem HTTP

```bash
openedge login --url http://192.168.1.100:3000
# → chiede username e password interattivamente
# → salva token in ~/.openedge/config.json
```

### Login — on-prem HTTPS con Caddy internal CA (self-signed)

```bash
# Opzione A: importa il CA cert nel sistema (soluzione corretta per uso continuativo)
make export-root-ca          # dalla macchina server → crea caddy-root-ca.crt
# poi sul client:
# macOS:  doppio click → Portachiavi di Sistema → fidati per TLS
# Linux:  sudo cp caddy-root-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates
# Windows: doppio click → Installa in "Autorità di Certificazione Radice Attendibili"
openedge login --url https://myedge.local

# Opzione B: skip TLS una-tantum (solo per reti fidate, es. LAN factory)
openedge login --url https://myedge.local --insecure
# il flag insecure=true viene SALVATO nel config — non serve ripassarlo mai più
```

### Login — SaaS / VPS (HTTPS Let's Encrypt, certificato trusted)

```bash
openedge login --url https://app.miazienda.com
```

### Login — CI/CD o script non interattivo

```bash
openedge login --url https://app.miazienda.com --username admin --password "$OPENEDGE_PASSWORD"
# oppure con env vars (no config file, ideale per container):
export OPENEDGE_URL=https://app.miazienda.com
export OPENEDGE_TOKEN=eyJ...
export OPENEDGE_ORG_ID=1
openedge gateways list   # funziona senza login
```

### Login con MFA attivo (TOTP / Google Authenticator)

Il CLI gestisce automaticamente il flusso MFA a 2 step:

```bash
openedge login --url https://app.miazienda.com
# Username: admin
# Password: ••••••••
# Codice MFA (6 cifre o codice di recupero): 123456   ← prompt automatico se MFA è attivo
# ✓ Logged in as admin (global admin)
```

**Se l'org ha `mfa_required=true` e l'utente non ha ancora configurato MFA:**
```bash
# Errore: "Il tuo amministratore richiede MFA. Configuralo da browser: https://app.../profile"
# → l'utente deve andare sul browser e attivare MFA dal profilo prima di usare la CLI
```

**Codici di recupero** (se l'utente ha perso il telefono):
```bash
openedge login --url https://app.miazienda.com
# Codice MFA (6 cifre o codice di recupero): A1B2-C3D4-E5F6
# ✓ Il codice di recupero viene bruciato (usa-e-getta)
```

### Verifica connessione

```bash
openedge whoami          # utente, ruolo, organizzazione, URL, controllo del certificato
openedge health          # verifica che API + DB + Redis siano up
openedge system problems # autocontrollo del server: database, broker, storico, dischi, backup, orologio
openedge system backups  # esito delle ultime copie e prossima; backup-now ne fa partire una
openedge system schema   # aggiornamento del database riuscito?
```

### Gestione configurazione

```bash
openedge config show                     # mostra tutto (token mascherato)
openedge config set url https://nuovo.com  # cambia URL senza re-login
openedge config set org 3               # cambia org attiva
openedge config set insecure true       # abilita skip TLS permanente
openedge logout                         # cancella credenziali (equivale a config reset)
```

### Comandi operativi più usati

```bash
# Struttura — lettura
openedge orgs list
openedge sites list --org 1
openedge areas list --site 2
openedge gateways list [--area 3]

# Struttura — creazione (ogni create con --json stampa l'oggetto, id incluso)
openedge orgs create "Cliente Srl"                        # solo global admin
openedge sites create "Stabilimento" --org 1
openedge areas create <site-id> "Reparto A"
openedge gateways create --area 3 --name PLC1 --driver MODBUS_TCP --host 192.168.1.10
openedge gateways copy 1 --name PLC2 --set host=192.168.1.11 --names P01=P02
openedge tags import <gateway-id> foglio.csv [--apply]
# Edifici grandi: N apparecchiature da un modello di punti (docs/modules/ENGINEERING.md)
openedge engineering preview --template uta-px --sheet istanze.xlsx      # anteprima
openedge engineering apply   --template uta-px --sheet istanze.xlsx      # tutto o niente
openedge engineering ede import --gateway-id <id> ede.csv --states st.csv --machines --recognize [--apply]
# Risorse prenotate: sale, banchine di carico, laboratori… (docs/modules/RESOURCES.md). Con un tag di comando
# una risorsa è comandata appena salvata: "enabled": false nel JSON finché le prenotazioni non ci sono
openedge api PUT /api/resources/settings '{"timezone":"Europe/Rome","lead_min":30,"lag_min":10,"price_kwh":0.2}'
openedge resources services save --code POWER --name Corrente --price 0.3   # poi il suo id nel JSON delle risorse
openedge resources save -f sala.json                       # --id N: la sostituisce per intero; un tag di comando per risorsa
openedge resources connectors import <id> prenotazioni.csv  # le prenotazioni di un altro sistema (il connettore si crea dalla UI o via API); unknown_resources: codici senza risorsa
openedge resources list                                    # stato dovuto e perché
openedge resources actions                                 # i comandi inviati e il loro esito
openedge users create --org 1 --username mario --password '<12+>' --role user
openedge decoders test --preset mido --payload-file msg.txt --topic '<topic>'

# Qualsiasi endpoint, con le credenziali della CLI
openedge api GET /api/sites
openedge api PUT /api/organizations/3/mfa-required '{"mfa_required":true}'

# Lettura tag
openedge tags list --gateway 2
openedge tags get 42                    # valore e configurazione
openedge tags values --gateway 2        # valori, qualità e motivo
openedge tags values --not-good

# Scrittura tag (richiede admin o can_write_tags=true); esce 0 se il dispositivo ha confermato
openedge tags write 43 1

# Storico (medie pesate nel tempo; ogni opzione: openedge history query --help)
openedge history query 42 --start yesterday --end today --interval 1h
openedge history stats 42 --start yesterday --end today
openedge history export 42 43 --start 2026-12-01 --end 2027-01-01 --lang it -o dicembre.csv
openedge history storage list --gateway 2      # come viene salvato ogni tag, letture al giorno, ultima lettura
openedge settings history-retention            # giorni conservati (admin globale)
openedge settings history-max-interval         # ogni quanto si salva un valore fermo (admin globale)
openedge oee recompute --from 2026-12-01 --to 2026-12-15   # rifà lo storico OEE dopo una correzione

# Allarmi
openedge alarms list --active
openedge alarms list --severity critical
openedge alarms ack 45

# Fleet
openedge fleet status                   # tutte le org: online/offline, versione
openedge fleet restart 1               # riavvia edge org 1
openedge fleet update 1 --version v2.1.0  # OTA update edge org 1

# AI-Ops
openedge aiops summary --hours 24
openedge aiops anomalies --tag 42
openedge aiops digest

# Output JSON per script/jq
openedge tags list --gateway 2 --json | jq '.[].alias'
```

### MCP server per Claude Code / Cursor

```bash
# Aggiungi a ~/.claude/settings.json
{
  "mcpServers": {
    "openedge": {
      "command": "openedge",
      "args": ["mcp"],
      "env": {
        "OPENEDGE_URL": "https://app.miazienda.com",
        "OPENEDGE_TOKEN": "eyJ...",
        "OPENEDGE_ORG_ID": "1"
      }
    }
  }
}
```

Dopo il riavvio di Claude Code, i tool OpenEdge appaiono direttamente nella chat
(`list_gateways`, `get_tag_values`, `list_active_alarms`, ecc.).

### MCP server remoto (per client che non girano su questa macchina)

La configurazione qui sopra lancia un processo locale che usa **il tuo** token.
Per un server condiviso serve il trasporto HTTP, dove l'identità arriva con
ogni richiesta:

```bash
# systemd unit, accanto al core API
openedge mcp --http 127.0.0.1:9090 \
  --url http://127.0.0.1:8081 \
  --auth-server https://app.miazienda.com \
  --public-url https://mcp.miazienda.com
```

Poi esponi `https://mcp.miazienda.com` col reverse proxy verso `127.0.0.1:9090`.
Verifica prima di collegare qualsiasi client:

```bash
curl -s https://mcp.miazienda.com/healthz
curl -s https://mcp.miazienda.com/.well-known/oauth-protected-resource | jq .
curl -si -X POST https://mcp.miazienda.com/mcp -d '{}' | grep -i www-authenticate
```

L'ultimo comando deve rispondere `401` con un header `WWW-Authenticate` che
punta al `resource_metadata`. Se manca, `--auth-server` non è impostato e i
client dovranno portarsi dietro un token statico.

**Cosa questo NON fa**: un server MCP dà a un agente degli *strumenti*. Non
mostra i sinottici né l'interfaccia dentro il client. La schermata di login
OAuth, invece, è la tua.

### OAuth — dare accesso a un client senza dargli un token

`OPENEDGE_PUBLIC_URL` deve essere impostato: finisce nel documento di discovery
e nei redirect del login.

```bash
curl -s https://app.miazienda.com/.well-known/oauth-authorization-server | jq .
```

- Scope `openedge:read` / `openedge:write`. Un token read-only viene rifiutato
  con 403 su ogni POST/PUT/PATCH/DELETE che modifica qualcosa; le POST che
  leggono soltanto (storico, prove, anteprime) passano.
- Access token 1 ora, refresh 30 giorni con rotazione.
- La registrazione dei client è aperta (RFC 7591) e passa dal rate limiter del
  login. Un client registrato senza un utente che lo approva non accede a nulla.
- Per vedere chi ha autorizzato cosa:

```sql
SELECT c.client_name, u.username, r.scope, r.created_at, r.revoked_at
  FROM oauth_refresh_tokens r
  JOIN oauth_clients c ON c.client_id = r.client_id
  JOIN users u ON u.id = r.user_id
 ORDER BY r.created_at DESC LIMIT 20;
```

Per togliere l'accesso a un client:

```sql
UPDATE oauth_refresh_tokens SET revoked_at = NOW()
 WHERE client_id = '<client_id>' AND revoked_at IS NULL;
```

L'access token già emesso resta valido fino alla scadenza (max un'ora): è un
JWT autoconsistente, verificato solo sulla firma e sulla scadenza, e non c'è
modo di richiamarlo prima. Se serve una revoca immediata l'unica leva è
cambiare `JWT_SECRET` e riavviare — che invalida **tutte** le sessioni di
tutti, non solo quel client.

> `users.token_version` è nei claim e `middleware.RequireAuth` lo confronta con
> la colonna. Cambiare la password (propria o da admin), o il ruolo/l'org di un
> utente, lo incrementa e ritira **tutte** le sessioni di quell'utente.

---

## Esempi di prompt per l'agente

```
"Voglio installare OpenEdge sulla mia macchina Linux in fabbrica"
"Come installo OpenEdge su Windows per uso interno?"
"Installa OpenEdge su questo VPS con dominio app.miazienda.com"
"Voglio usare Coolify — come lo deplopo?"
"Crea una nuova organizzazione per il cliente Rossi Srl"
"Invita mario@rossi.com come admin dell'org 5"
"Configura Slack per le notifiche di allarme"
"Il driver del gateway 7 non parte — diagnostica"
"Fai un backup del DB"
"Quanto disco serve per due anni di storico di 300 tag?"
"Il disco si riempie: quali tag scrivono troppo?"
"L'esportazione dal trend si ferma dopo un minuto con un 504"
"L'edge dell'org 4 è offline — cosa faccio?"
"Abilita il monitoring con Grafana"
"Aggiorna OpenEdge all'ultima versione"
"Installa la CLI sulla mia macchina"
"Installa OpenEdge on-prem e dai accesso al cliente via Tailscale"
"Collega 68 data logger MiDo dal broker MQTT del cliente"
"Importa i tag da questo foglio sul gateway 12"
"Metti in servizio questo PLC S7-1500: ecco l'elenco dei segnali"
"Ho altre nove pompe uguali a questa, cambia solo l'indirizzo"
"Controlla che il gateway 12 sia pronto per andare in produzione"
"Prepara l'area 4 in simulazione, il quadro arriva fra due settimane"
"Come configuro la CLI per on-prem con certificato self-signed?"
"Aggiungi openedge come MCP server in Claude Code"

```
