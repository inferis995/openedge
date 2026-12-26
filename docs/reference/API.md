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
GET  /api/i3x/v1/properties/:id/history           # Letture di una proprietà: from, to (l'ultima ora), limit (500, al massimo 5000)
GET  /api/i3x/v1/alarms                           # Allarmi attivi in formato i3X
GET  /api/i3x/v1/alarms/history                   # Storico allarmi in formato i3X
```

Questa scala vale solo per l'interfaccia i3X; tutte le altre API usano 0
buona, 1 incerta, 2 cattiva ([HISTORIAN.md](../modules/HISTORIAN.md#qualità-e-buchi)).
Per medie, statistiche ed esportazioni c'è [Storico](#storico): la proprietà
i3X dà le singole letture. Quando sono più di `limit` dà le più recenti, con
`truncated` e in `next` il valore di `to` per quelle prima; `before` è la
lettura con cui il periodo comincia.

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
    Istantanea dell'organizzazione: medie nel tempo, estremi, parte del periodo nota e ultima
    lettura di ogni tag, conteggi degli allarmi, totali dei gateway

GET /api/aiops/anomalies?tag_id=5&window_hours=168&baseline_days=30
    Le ore in cui un tag è stato lontano dai suoi valori abituali (sotto)

GET /api/aiops/alarms/digest?hours=24
    Riepilogo degli allarmi raggruppati per gravità; `truncated` quando gli allarmi elencati
    non sono tutti
```

`anomalies` confronta media, minimo e massimo di ogni ora della finestra (di un
contatore, quanto è salito) con gli stessi delle ore dei `baseline_days`
precedenti: `z_score` è la distanza dalla mediana in deviazioni robuste, e conta
da 3,5 in su. `window_hours` va da 1 a 720, `baseline_days` da 7 a 365. Ogni
anomalia dice l'ora (`bucket`, `until`), quale `statistic`, il valore, quello
abituale (`usual`) e la direzione (`high`, `low`); `z_score` è `null` se il
valore abituale non è mai cambiato. **Solo `status: "ok"` con un elenco vuoto
vuol dire che non è successo niente**: `no_data`, `not_enough_data` e
`not_applicable` (testi e stati) dicono che non si può sapere, e `note` il
perché.


## Storico

Che cosa viene salvato e come si calcola: [HISTORIAN.md](../modules/HISTORIAN.md).

```
GET    /api/history/query                 # Letture, o valori calcolati su intervalli
GET    /api/history/analysis              # Statistiche, stati, soglie, correlazioni
GET    /api/history/export                # File CSV o Excel (permesso can_export_data)
GET    /api/history/range                 # Prima e ultima lettura di ogni tag
GET    /api/history/events                # Collegamenti e scollegamenti dei gateway
GET    /api/history/notes                 # Note di un periodo
POST   /api/history/notes                 # Nuova nota
PUT    /api/history/notes/:id             # Modifica (autore o amministratore)
DELETE /api/history/notes/:id
GET    /api/history/storage               # Come viene salvato ogni tag, letture in 24 ore, ultima lettura
PUT    /api/history/storage               # Modifica, fino a 1000 tag insieme (amministratori)
GET    /api/trend-views                   # Viste salvate del trend
POST   /api/trend-views                   # Salva una vista; con id cambia il nome di una che c'è
DELETE /api/trend-views/:id               # (autore o amministratore)
```

`query`, `analysis` ed `export` si chiamano con `GET` e parametri
nell'indirizzo, o con `POST` e un corpo JSON con gli **stessi nomi**, per
elenchi di tag troppo lunghi per un indirizzo. In queste, in `range` e in
`notes` un nome sconosciuto è un errore `400`: un parametro scritto male non
dà una risposta plausibile e sbagliata. `events`, `storage` e `trend-views` lo
ignorano: controllare i nomi. Un token di sola lettura (`openedge:read`) può
usare tutte le `GET`, e le `POST` di `query`, `analysis` ed `export`.

### Periodo

| Parametro | Valori |
|---|---|
| `start`, `end` | RFC 3339 (`2026-12-24T18:00:00+01:00`); una data o un'ora locale (`2026-12-24`, `2026-12-24 18:00`); `now`, `now-8h`, `today`, `yesterday`, `today-7d`, `now-1mo`. Predefiniti: `end` = adesso, `start` = 24 ore prima della fine |
| `tz` | fuso IANA delle ore locali e dei giorni. Predefinito: quello del sito se i tag sono di un solo sito, altrimenti dell'organizzazione. Per `events` e `notes`, che non hanno tag, quello dell'organizzazione, o quello che i suoi siti hanno in comune, o UTC |

In un indirizzo il `+` del fuso va scritto `%2B`. L'inizio è compreso, la
fine no.

### `/api/history/query`

| Parametro | |
|---|---|
| `tag_ids` | fino a 50, separati da virgole |
| `mode` | `auto` (predefinito): ciò che serve a un grafico largo `points` punti, cioè le letture se sono poche, altrimenti intervalli con media, minimo e massimo · `raw`: le letture come sono state salvate, senza guardare `interval` e `functions` · `interval`: le funzioni chieste, pesate nel tempo |
| `points` | per `auto`, predefinito 1000 |
| `interval` | un numero e `ms`, `s`, `m`, `h`, `d`, `w`, `mo`, `y`: `30s`, `15m`, `1h`, `1d`, `1mo`. Giorni, settimane e mesi sono del calendario dell'impianto. Al massimo 100.000 per tag |
| `functions` | `average`, `min`, `max`, `range`, `stddev`, `first`, `last`, `delta`, `increase`, `integral`, `count`, `percent_good`, `sample_average` |
| `limit` | per `raw`: letture per tag, predefinito 10.000, al massimo 100.000 |
| `line` | `linear` o `step` al posto della linea del tag |

```bash
curl -s "$URL/api/history/query?tag_ids=1&start=yesterday&end=today&interval=8h&functions=average,min,max,percent_good" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: 2"
```

```json
{
  "start": 1797980400000, "end": 1798066800000, "now": 1798107861419, "tz": "Europe/Rome",
  "series": [{
    "id": 1, "name": "temperatura", "path": "Sede / Reparto / plc1", "data_type": "REAL", "unit": "°C",
    "line": "linear", "mode": "interval", "interval": "8h", "source": "raw",
    "times": [1797980400000, 1798009200000, 1798038000000],
    "columns": {"average": [59.0069, 60.6673, 59.6859], "min": [48.669, 48.421, 48.647],
                "max": [95.079, 91.269, 71.335], "percent_good": [100, 100, 100]},
    "before": {"time": 1797980399219, "value": 52.053, "quality": 0},
    "known_until": 1798066800000
  }]
}
```

- I tempi sono millisecondi dall'epoca; `times[i]` è l'inizio dell'intervallo
  `i`, o l'istante della lettura. `columns` ha una lista per funzione; con le
  letture una sola, `value`. `null` in una colonna: non è noto.
- `quality` (0 buona, 1 incerta, 2 cattiva) c'è quando qualche lettura non è
  buona; `texts` per i tag STRING.
- `before` è l'ultima lettura prima del periodo: il valore con cui comincia.
- `known_until`: fin dove il valore è noto (la fine, adesso, o l'inizio di
  un'interruzione).
- `source`: che cosa è stato letto, `raw`, `1m`, `1h` o `1d`.
- `truncated` e `next`, in `raw`: ci sono altre letture; si ripete la
  richiesta con `start` = `next`.

### `/api/history/analysis`

Periodo, `tag_ids` (fino a 50), `line`, `bins` (barre dell'istogramma, 24).
Per ogni tag: letture buone, cattive e incerte, secondi noti e `percent_good`,
silenzio più lungo, media, deviazione e percentili pesati nel tempo, minimo e
massimo con il loro istante, variazione, incremento, integrale, pendenza
oraria con R², istogramma in ore, tempo in ogni stato, tempo oltre ogni soglia
di allarme configurata; per più tag, `correlations` con il ritardo a cui si
somigliano di più. Con una `POST` si aggiungono soglie proprie:

```json
{"tag_ids": [1], "start": "yesterday", "end": "today",
 "limits": {"1": [{"name": "caldo", "value": 70, "above": true}]}}
```

### `/api/history/export`

Periodo e `tag_ids` (fino a 200), più:

| Parametro | |
|---|---|
| `format` | `csv` (predefinito) o `xlsx` |
| `interval`, `functions`, `line` | come sopra; senza `interval` il file ha le letture |
| `layout` | `long`, una riga per tag e istante (predefinito per le letture); `wide`, una colonna per tag (predefinito per gli intervalli) |
| `labels` | `true` (predefinito): i nomi degli stati; `false`: i numeri |
| `lang` | `en` o `it`: `it` è il CSV che Excel in italiano apre da solo |
| `separator`, `decimal`, `times` | `comma`, `semicolon`, `tab` · `point`, `comma` · `iso`, `local`: cambiano un dettaglio di `lang` |

```bash
curl -s -o ieri.csv "$URL/api/history/export?tag_ids=1,2&start=yesterday&end=today&lang=it" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: 2" --max-time 900
```

L'intestazione `X-Rows` dice quante righe ha il file, `Content-Disposition`
il nome. Il file arriva solo quando è pronto per intero: il client deve
aspettare.

### Impostazioni di salvataggio

```bash
curl -s -X PUT "$URL/api/history/storage" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: 2" -H "Content-Type: application/json" \
  -d '{"tag_ids": [9], "historize": true, "mode": "change", "deadband": 0.2, "min_interval_ms": 1000, "max_interval_s": null}'
# → {"updated": 1}
```

Si scrive solo ciò che cambia; tutti i tag o nessuno. `max_interval_s`:
`null` = quello dell'installazione, 0 = mai. `mode: "interval"` richiede
`min_interval_ms`. `trend_line`: `auto`, `linear`, `step`. La `GET` accetta
`tag_ids`, `gateway_id`, `q`, `limit` (200, al massimo 1000) e `offset`.

### Note e viste

Una nota è `{"start": 1798066800000, "end": null, "tag_id": 9, "body": "Filtro
cambiato"}`: `start` ed `end` in millisecondi, senza `tag_id` riguarda tutti i
trend, `body` fino a 2000 caratteri.

Una vista è `{"name": "Forno 1", "query": "pens=1,9&range=8h&lay=pen"}`: un
nome fino a 100 caratteri e la parte dell'indirizzo della pagina Trend dopo il
`?`. Se il nome esiste già la risposta è `409` con `code: "name_taken"`;
`"replace": true` la sostituisce. `{"id": 7, "name": "Forno A"}` dà un altro
nome a una vista e non tocca il resto. Una vista la cambiano e la eliminano il
suo autore e gli amministratori.

### Errori

Il corpo è sempre `{"error": "…", "code": "…"}`.

| Codice | HTTP | Che cosa fare |
|---|---|---|
| `bad_request` | 400 | parametro sconosciuto o valore non valido: il testo dice quale |
| `tag_count` | 400 | nessun tag, o troppi |
| `time_zone`, `period` | 400 | fuso inesistente; orario non leggibile, o fine prima dell'inizio |
| `too_many_intervals` | 400 | intervallo più lungo o periodo più breve |
| `tags_not_found` | 403 | tag inesistenti o di un'altra organizzazione, elencati in `tag_ids` |
| `too_much` | 422 | troppi valori in una risposta: meno tag o periodo più breve |
| `file_too_big` | 422 | `rows` e `max` dicono quante righe sarebbero: un intervallo, meno tag, o `csv` |
| `not_kept` | 422 | solo per i file: il periodo comincia prima di `since` (millisecondi), da quando si conservano letture così fitte; prima ci sono valori ogni `interval` o più |
| `busy` | 503 | altri due file in preparazione: riprovare dopo `Retry-After` |
| `name_taken` | 409 | solo per le viste |
| `read_failed` | 500 | il motivo è nel log di core-api |

La durata dello storico è `historian_retention_days` in `PUT
/api/system/settings`; accorciarla cancella dati e chiede
`"confirm_retention_reduction": true` (altrimenti `409`,
`retention_reduction_unconfirmed`). `historian_max_interval_s`, nella stessa
richiesta, è ogni quanti secondi si salva un valore che non cambia per i tag
senza un `max_interval_s` proprio: 600 se nessuno l'ha cambiato, 0 = mai, al
massimo 31.536.000. Le due impostazioni valgono per tutta l'installazione e le
cambia solo un amministratore globale.


## Endpoint standard

```
GET  /health                              # Il processo è vivo (200 anche durante un aggiornamento del database)
GET  /ready                              # 503 con il motivo senza database o Redis, o finché lo schema del database non è aggiornato; 200 con "degraded" e il motivo senza broker
GET  /metrics                            # Metriche Prometheus

# Tag (docs/modules/TAGS.md)
GET  /api/tags?gateway_id=3              # Elenco dei tag; POST crea, PUT e DELETE su /:id
PUT  /api/tags/bulk                      # Gli stessi campi su più tag, tutti o nessuno (404 con missing se qualcuno non c'è più)
POST /api/tags/bulk-delete               # Cancella più tag: lascia quelli in uso (in_use, senza force) e sotto blocco legale (held)
GET  /api/tags/:id/current               # Valore in tempo reale, con qualità e motivo
GET  /api/tags/shadows?ids=1,2           # Ultimo valore noto di molti tag, anche se vecchio: value, quality, reason, ts, source (live, historic, unknown)
POST /api/tags/:id/write                 # Scrittura confermata dal dispositivo; /release restituisce un punto BACnet
PUT  /api/tags/:id/force                 # Valore messo a mano, con motivo e scadenza; DELETE lo toglie
GET  /api/tags/:id/usage                 # Chi usa il tag
GET  /api/tags/:id/revisions             # Le modifiche; POST /:rev/restore torna a una di esse
GET  /api/tags/export?gateway_id=3       # Foglio Excel (o format=csv); /import/template ne dà uno vuoto
POST /api/tags/import/file               # Foglio Excel o CSV: anteprima riga per riga, poi applicazione
POST /api/tags/import                    # Elenco di indirizzi come testo (formato qui sotto)

# Gateway (docs/drivers/README.md)
GET  /api/gateways                       # Gateway con connection_status; POST crea, PUT e DELETE su /:id
POST /api/gateways/:id/test              # Prova la connessione: success, code (answers, no_answer, opcua_failed, blocked…), message
POST /api/gateways/:id/copy              # Un altro gateway uguale, con i tag e gli allarmi
GET  /api/gateways/:id/diagnostics       # Stato del driver, tempi di lettura, scritture, tag con problemi

# Allarmi
GET  /api/alarms/active                  # Allarmi attivi
GET  /api/alarms/history                 # Storico allarmi
POST /api/alarms/:id/ack                 # Conferma di un allarme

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
GET  /api/reports/alarms.csv?start=&end= # Esportazione degli allarmi (RFC 3339; lo storico dei tag: /api/history/export)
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
Pompa_On         : BOOL AT 00001;
```

**Siemens S7:**
```
DB1_REAL4 : REAL AT DB1.DBD4;
DB1_INT0  : INT  AT DB1.DBW0;
M0_0      : BOOL AT M0.0;
```

Tipi: `BOOL`, `INT`, `UINT`, `DINT`, `UDINT`, `LINT`, `ULINT`, `REAL`, `LREAL`,
`STRING`, e i nomi equivalenti di altri prodotti (`WORD`, `FLOAT`, `INT32`…).

## WebSocket

```
wss://app.yourdomain.com/api/ws/realtime
```

Il token si passa come sottoprotocollo: `["bearer", "<token>"]`. Arriva quello
che succede nell'organizzazione di chi si collega:

```json
{"kind": "values", "values": [{"tag_id": 812, "v": 21.5, "ts": 1797069600123, "q": 0}]}
{"kind": "alarm", "event_id": 77, "status": "active", …}
```

`q` è la qualità (0 buono, 1 incerto, 2 cattivo), `qr` il motivo quando non è
buono ([Driver](../drivers/README.md#quello-che-ogni-driver-fa-allo-stesso-modo)).
I valori arrivano raggruppati, l'ultimo di ogni tag. Chi mostra pochi tag dice
quali, e riceve subito il loro valore attuale e poi solo i loro cambiamenti:

```json
{"tags": [812, 813]}
```
