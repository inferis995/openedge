# API REST

La Swagger UI interattiva è servita da core-api su `/swagger/index.html`; la
specifica è generata dalle annotazioni degli handler in [api/](api/) (`make swagger`,
verificato in CI). Copre gli endpoint del core; ogni modulo documenta le proprie route
nella sua guida in [docs/modules/](../modules/).

URL di base: `https://your-domain.com` (produzione) o `http://localhost:8081` (sviluppo)

## Autenticazione e profilo

```bash
# Login
POST /api/auth/login
{"username": "admin", "password": "admin123"}
# → {"token": "eyJ...", "user": {...}}

# Profilo personale
GET /api/auth/me
Authorization: Bearer <token>

# Cambio password
PUT /api/auth/me/password
{"old_password": "...", "new_password": "..."}

# Password dimenticata (invia l'e-mail, risponde sempre 200)
POST /api/auth/forgot-password
{"email": "user@example.com"}

# Reset della password con il token ricevuto via e-mail
POST /api/auth/reset-password
{"token": "...", "new_password": "..."}

# Accettazione di un invito (pubblico, senza autenticazione)
POST /api/auth/accept-invite
{"token": "...", "username": "myname", "password": "..."}
```

Tutti gli endpoint protetti richiedono:
```
Authorization: Bearer <token>
X-Organization-ID: <org_id>    # da omettere per l'amministratore globale (vede tutto)
```

Un account limitato ad alcuni siti o aree
([che cosa vede](../getting-started/ROLES_AND_ONBOARDING.md#account-limitati-ad-alcuni-siti-o-aree))
riceve risposte già ridotte alla sua parte. Ciò che non gli appartiene non
esiste (`404`); ciò che riguarda tutta l'organizzazione, o tocca anche altre
aree, è rifiutato:

```json
{"code": "plant_scope", "whole_organization": true, "error": "Forbidden: ..."}
```

```bash
# Limitare un utente (amministratore). Le due liste sostituiscono quelle di prima;
# vuote tolgono il limite. full_name e org_id vanno sempre ripetuti.
PUT /api/users/:id
{"full_name": "Mario Rossi", "org_id": 2, "site_ids": [1], "area_ids": [3]}
```

## Chiavi API

Le macchine (un calendario, una centrale antincendio, una scatola edge) chiamano
OpenEdge con l'intestazione `X-API-Key` invece che con il login di una persona.
Una chiave è di un'organizzazione, apre solo ciò per cui è fatta e può avere una
scadenza:

| Permesso | Che cosa apre |
|---|---|
| `occupancy` | l'invio delle prenotazioni ([OCCUPANCY.md](../modules/OCCUPANCY.md)) |
| `resources` | l'invio delle prenotazioni delle risorse ([RESOURCES.md](../modules/RESOURCES.md)) |
| `special-systems` | l'invio degli eventi di una centrale ([SPECIAL_SYSTEMS.md](../modules/SPECIAL_SYSTEMS.md)) |
| `edge` | ciò che serve a una scatola edge: la configurazione dei gateway, password comprese, lo stato e gli aggiornamenti. Il pacchetto di installazione ne crea già una, senza scadenza |

```bash
# Elenco, senza il testo delle chiavi (amministratore dell'organizzazione)
GET /api/organizations/:id/api-keys

# Nuova chiave: il testo è nel campo "key", solo in questa risposta
POST /api/organizations/:id/api-keys
{"name": "Calendario sale", "scopes": ["occupancy"], "expires_at": "2027-06-30T00:00:00Z"}

# Revoca, immediata e definitiva
DELETE /api/organizations/:id/api-keys/:key_id
```

La pagina è *Impostazioni › Sicurezza › Chiavi API*; dalla riga di comando
`openedge api-keys list|create|revoke`. Gli amministratori dell'organizzazione
ricevono un avviso (e-mail e telefono) 14 e 2 giorni prima della scadenza di una
chiave. Per cambiarla senza fermare l'invio: crearne una nuova, metterla nel
sistema che la usa, controllare che *Ultimo uso* si aggiorni e revocare la
vecchia. Una chiave scaduta o revocata riceve 401, una senza il permesso 403, e
la risposta dice perché. Creazioni e revoche sono nel registro delle attività.

## Organizzazioni e inviti

```bash
# Elenco delle organizzazioni (solo amministratore globale)
GET /api/organizations

# Creazione di un'organizzazione
POST /api/organizations
{"name": "Acme Corp", "description": "..."}

# Invito di un utente in un'organizzazione (solo amministratore di organizzazione)
POST /api/organizations/:id/invites
{"email": "user@example.com", "role": "user"}
# → invia un'e-mail con il link /accept-invite?token=... (validità 7 giorni)

# ZIP dell'installer edge (solo amministratore di organizzazione)
GET /api/organizations/:id/edge-installer
# → scarica lo ZIP già configurato con docker-compose + .env

# Stato online/offline dell'edge
GET /api/organizations/:id/edge-status
# → {"online": true, "last_ping": "2026-06-13T18:00:00Z"}
```


## Webhook

Ricevere callback HTTP POST quando avvengono eventi della piattaforma. I payload sono firmati con HMAC-SHA256 (header `X-OpenEdge-Signature`).

```bash
# Elenco dei webhook di un'organizzazione
GET /api/organizations/:id/webhooks

# Creazione di un webhook
POST /api/organizations/:id/webhooks
{"url": "https://your-service.com/hook", "events": ["alarm.active", "alarm.cleared"]}
# → {"id": 1, "secret": "wh_sec_abc123..."}   ← il secret è mostrato UNA sola volta

# Eliminazione di un webhook
DELETE /api/organizations/:id/webhooks/:webhook_id
```

**Eventi supportati**: `alarm.active`, `alarm.cleared`, `tag.write`, `edge.online`, `edge.offline`

**Dove può puntare un webhook** (la politica in uscita che segue ogni
connessione configurata dall'utente: webhook, connettori ERP (REST, SAP,
Dynamics 365, Odoo), connettori delle prenotazioni, Slack/Teams, InfluxDB;
`internal/netguard`): mai questo server (loopback), indirizzi link-local o i
servizi di metadati cloud (`169.254.169.254`, `fd00:ec2::254`), indirizzi
multicast o non specificati;
reti private solo finché `outbound_block_private` è false (il default on-prem;
i file compose SaaS impostano `OPENEDGE_OUTBOUND_BLOCK_PRIVATE=true`, vince
l'impostazione globale). L'URL viene controllato al salvataggio (400) e ogni
indirizzo viene ricontrollato a ogni consegna, su ogni indirizzo in cui si
risolve il nome e a ogni redirect, così un nome che in seguito si risolve
altrove (DNS rebinding) viene rifiutato in quel momento. L'operatore può
consentire eccezioni con `OPENEDGE_OUTBOUND_ALLOW` (CIDR o `ip:port`; mai i
servizi di metadati).

**Verifica delle firme**:
```python
import hmac, hashlib
expected = hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
assert request.headers["X-OpenEdge-Signature"] == f"sha256={expected}"
```

Consegna: 3 tentativi con backoff esponenziale (1 s, 2 s, 4 s). Stato e ultimo errore sono salvati per ogni webhook.


## API di accesso i3X (standard CESMII)

Percorso di base: `/api/i3x/v1/`

Interfaccia REST indipendente dal fornitore, compatibile con la specifica **CESMII i3X v1**.

### Formato degli ID

| Tipo | Formato | Esempio |
|------|--------|---------|
| Organizzazione | `org-{n}` | `org-1` |
| Sito | `site-{n}` | `site-3` |
| Area | `area-{n}` | `area-7` |
| Gateway | `gw-{n}` | `gw-2` |
| Tag / proprietà | `tag-{n}` | `tag-42` |

### Codici di qualità

| Valore | Significato |
|-------|---------|
| `192` | Buona |
| `64` | Incerta |
| `0` | Cattiva |

### Endpoints

```
GET  /api/i3x/v1/equipment                        # Gerarchia degli asset (org→site→area→gateway)
GET  /api/i3x/v1/equipment/:id                    # Singolo nodo di equipment
GET  /api/i3x/v1/equipment/:id/properties         # Tag di un gateway con i valori live
GET  /api/i3x/v1/equipment/:id/properties/:propId # Singola proprietà con il valore live
GET  /api/i3x/v1/properties                       # Tutti i tag dell'organizzazione
GET  /api/i3x/v1/properties/:id                   # Singola proprietà con il valore live
PUT  /api/i3x/v1/properties/:id/value             # Scrittura di un valore sul tag (i3x_write o admin)
GET  /api/i3x/v1/alarms                           # Allarmi attivi in formato i3X
GET  /api/i3x/v1/alarms/history                   # Storico allarmi in formato i3X
```

### Esempio: login e lettura degli equipment

```bash
TOKEN=$(curl -s -X POST https://app.yourdomain.com/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin123"}' \
  | python3 -c "import sys,json; print(json.load(sys.stdin)['token'])")

curl -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: 1" \
  https://app.yourdomain.com/api/i3x/v1/equipment
```


## Endpoint AI-Ops

```
GET /api/aiops/summary?hours=24
    Istantanea dell'organizzazione: statistiche dei tag, conteggi degli allarmi, totali dei gateway

GET /api/aiops/anomalies?tag_id=5&window_hours=168&baseline_days=30
    Rilevamento anomalie con z-score (soglia: |z| ≥ 2.5)

GET /api/aiops/alarms/digest?hours=24
    Riepilogo degli allarmi raggruppati per gravità
```


## Endpoint standard

```
GET  /health                              # Il processo è vivo (200 anche durante un aggiornamento del database)
GET  /ready                              # 503 con il motivo senza database o Redis, o finché lo schema del database non è aggiornato; 200 con "degraded" e il motivo senza broker
GET  /metrics                            # Metriche Prometheus

# Tags
GET  /api/tags                           # Elenco dei tag
GET  /api/tags/:id/current               # Valore in tempo reale
POST /api/tags/import                    # Importazione in blocco (formato indirizzi PLC)
GET  /api/tags/export?gateway_id=3       # Esportazione dei tag

# Gateways
GET  /api/gateways                       # Gateway con connection_status

# Allarmi
GET  /api/alarms/active                  # Allarmi attivi
GET  /api/alarms/history                 # Storico allarmi
POST /api/alarms/:id/ack                 # Conferma di un allarme

# Storico
GET  /api/history/stats                  # Statistiche aggregate

# Sistema (solo admin)
GET  /api/system/settings                # Impostazioni di sistema
PUT  /api/system/settings                # Aggiornamento delle impostazioni
GET  /api/system/diagnostics             # Stato di CPU, disco, DB, Redis
GET  /api/system/problems                # Autocontrollo del server: cosa è rotto e cosa è rientrato
GET  /api/system/schema                  # Schema del database: stato, istruzioni fallite, lavori in background, ultime esecuzioni (amministratore di piattaforma)
GET  /api/system/backup                  # Fa un backup e lo scarica
GET  /api/system/backup/status           # Stato dei backup e operazione in corso
POST /api/system/restore/start           # Ripristino (tutte le route: deploy/BACKUP.md)
GET  /api/system/notifications/status    # Coda, invii ed errori di ogni canale di notifica
POST /api/system/notifications/test      # Messaggio di prova su ogni canale attivo

# Log di audit (solo amministratore globale)
GET  /api/audit/logs                     # Registro delle azioni con filtri
GET  /api/audit/actions                  # Elenco dei tipi di azione

# Report
GET  /api/reports/history.csv            # Esportazione dei dati storici
GET  /api/reports/alarms.csv             # Esportazione degli allarmi
GET  /api/reports/templates              # Report programmati: modelli, pianificazioni, archivio (docs/modules/REPORTS.md)
GET  /api/energy/balance                 # Energia: albero dei contatori, fasce, costi, quota non misurata; /meters, /tariffs, /baselines, /co2, /peaks/forecast (docs/modules/ENERGY.md)
GET  /api/forecast/upcoming               # Cosa è in arrivo: soglie, manutenzioni, ricambi, ordini, energia; /questions, /questions/preview, /questions/suggestions (docs/modules/FORECASTING.md)
GET  /api/push/config                    # Web Push: chiave del server; /api/push/subscriptions, /preferences, /test (docs/modules/MOBILE.md)
GET  /api/favorites                      # Tag e macchine preferiti di chi chiama (home mobile)
GET  /api/alarms/:id                     # Un allarme con tag, gateway, area, sito; POST /api/alarms/:id/ack accetta {"comment"}
POST /api/reports/schedules/:id/run      # Genera e invia subito
```

## Formato di importazione dei tag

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

Tipi supportati: `BOOL`, `INT`, `UINT`, `DINT`, `UDINT`, `REAL`, `STRING`, `WORD`

## WebSocket

```
wss://app.yourdomain.com/ws/realtime
```

Valori dei tag in tempo reale, notifiche di allarme, eventi di sistema. Un messaggio per ogni aggiornamento di tag, filtrato per organizzazione.
