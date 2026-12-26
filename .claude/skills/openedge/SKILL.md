---
name: openedge
description: OpenEdge Industrial IoT — monitor allarmi, leggi dati real-time, storico pesato nel tempo (medie, statistiche, contatori, esportazioni CSV/Excel, viste del trend, note, impostazioni di salvataggio), anomalie, previsioni (Timestral), quando arriva a un valore e cosa è in arrivo, salute delle macchine, OEE via REST + i3X. Multi-tenant SaaS. CLI (openedge) con MCP server mode: 378 tool, campi personalizzati (i campi dell'azienda su ordini, fasi, lotti, macchine, articoli, cespiti, ordini di lavoro, fermi e campioni: tipi, regole, ruoli, blocchi per stato, modelli per settore; in moduli, elenchi, CSV, report, namespace, ERP), pacchetto Compliance (audit trail a catena di hash con verifica, firme elettroniche 21 CFR Part 11 / Annex 11 in sola lettura via MCP: l'agente non firma mai, HACCP con deviazioni e azioni correttive, conservazione dati con blocco legale, prove di integrità dello storico), diagnostica guasti HVAC (FDD: regole per UTA, ventilconvettori, VAV, gruppi frigo, caldaie e zone, rilevatore che impara, guasti per costo energetico), risorse prenotate (sale, banchine di carico, laboratori…: prenotazioni a mano, da CSV, REST o API, accensione prima e spegnimento dopo, servizi addebitati al cliente, risparmio e KPI), CMMS (ordini di lavoro da allarmi e guasti, cespiti, ricambi, piani su condizione, app del tecnico, MTBF/MTTR), MES-lite (ordini di produzione, fermi con Pareto, SPC, genealogia lotti, connettori ERP), assessment di sicurezza OT NIS2 / IEC 62443 (cataloghi versionati, intervista, SL-A per zona, carenze e piano di rientro, firma con istantanea a catena di hash, rapporti; l'agente non firma), incidenti NIS2 (scadenze 24 h / 72 h / un mese dalla presa di conoscenza, avvisi ai referenti, aiuto alla significatività, bozze delle notifiche in italiano e inglese, incidente da allarme, azioni, esercitazioni, indicatori; l'agente non registra invii né decide la significatività), esportazione SIEM (syslog RFC 5424, CEF, LEEF, JSON, Splunk HEC, Elastic; coda persistente, stato per destinazione), inventario asset OT con vulnerabilità (scoperta da gateway e driver, identità lette dai dispositivi su richiesta, CSV/XLSX e log Zeek/ICSNPP, valori corretti a mano mai sovrascritti, advisory CSAF abbinati con conferma, KEV, esposizione, azioni di rientro) e zone e condotti IEC 62443-3-2 (diagramma, flussi non conformi, SL-T con gli assessment), monitoraggio passivo OT (sensore opzionale su porta mirror che non invia pacchetti, Modbus/S7/EtherNet-IP/BACnet/DNP3/IEC 104/OPC UA, comportamento atteso appreso, rilevamenti di nuovi dispositivi, comunicazioni, comandi di scrittura/arresto/firmware inattesi, flussi tra zone e scansioni come allarmi ISA-18.2, «aggiungi al comportamento atteso»), analisi del rischio IEC 62443-3-2 (minacce OT, probabilità e impatto, contromisure verificate, rischio residuo, SL-T suggerito, mappa di calore, accettazione solo da una persona), non conformità e CAPA (NC da SPC, campioni e lotti in quarantena, una per causa, disposizione firmata che muove il lotto, 8D con 5 perché e Ishikawa, costo della non qualità), ore operatore (timbrature su ordini e fasi da pannello, telefono e badge, fine turno, correzioni motivate, efficienza standard/effettivo, ore sulle conferme ERP), pianificazione a capacità finita (Gantt, regole EDD/priorità/attrezzaggio, scenari, pubblicazione, ripianificazione dal vivo), batch ISA-88 (ricette master con procedura, formula e classi di apparecchiature, versioni approvate con firma, batch eseguiti fase per fase sulle unità con hold/restart/abort, deviazioni e lotti, record di batch elettronico a catena di hash e PDF), energia ISO 50001 (albero dei contatori con bilancio e quota non misurata, fasce F1/F2/F3 e costi per centro di costo, EnPI e baseline con CUSUM, CO₂ Scope 1 e 2, previsione del quarto d'ora e allarme di picco), addebito dei consumi agli inquilini (regole per quota, superficie e consumi, contatori virtuali, F1/F2/F3, rendiconti bloccati e note; anteprima via MCP, l'agente non emette), occupazione degli spazi (stato, persone, prenotazioni, utilizzo e mappa di calore) e sistemi speciali (incendio, intrusione, accessi, TVCC, ascensori, emergenza, altri impianti: cruscotto ed eventi in sola lettura), gestione allarmi ISA-18.2 (console per stato, conferma con commento, accantonamento, escalation e reperibilità, KPI), tag calcolati e regole, interblocchi di supervisione e sequenze di avvio/arresto (l'agente avvia e interrompe una sequenza, non fa reset né bypass di un interblocco), giornale di turno (lettura, note e rettifiche scritte dall'agente e marcate come tali; consegna e presa visione solo degli operatori) e sequenza eventi SOE al millisecondo con l'ora del dispositivo e il first-out (sola lettura), Unified Namespace (esploratore, browse_uns) e Sparkplug B su ogni driver, moduli per organizzazione (core sempre attivo + pacchetti verticali), l'agente costruisce l'impianto oltre a leggerlo. LoRaWAN auto-discovery + tag import + downlink. BACnet/IP (edifici, HVAC, Desigo): scansione rete + import punti, allarmi nativi con conferma al dispositivo, comandi a priorità BACnet, programmi orari e calendari, recupero dello storico dai trend log dei controllori. KNX/IP (domotica e building automation): import indirizzi di gruppo dall'export ETS, monitor del bus, comandi. M-Bus (contatori di calore, acqua, energia): scansione indirizzi primari e secondari, import dei record con unità. SNMP (UPS, PDU, switch): v1/v2c/v3, scansione MIB standard e import, trap e inform come allarmi, SET. EtherNet/IP (Rockwell Logix e dispositivi CIP): tag per nome, membri UDT, letture a pacchetti, caricamento della lista tag. Wireless M-Bus (contatori radio con chiavetta iM871A): decifratura AES-128 con chiavi conservate cifrate, import dei record. IEC 60870-5-104 e DNP3 (telecontrollo di RTU e sottostazioni): interrogazione generale / integrity poll e import dei punti, eventi con il tempo della stazione, comandi select-before-operate. Pacchetto Utility: siti remoti (comunicazione, ritardi, coda store-and-forward), reti idriche (bilancio dei distretti, portata minima notturna con allarme di perdita, efficienza pompe), rinnovabili (SunSpec su Modbus, Performance Ratio IEC 61724, report), simboli unifilari nei sinottici. Tag Shadows (digital twin). Fleet OTA. SSO/OIDC. RBAC granulare. Slack/Teams/PagerDuty. InfluxDB connector. Usa openedge-ops per deploy/configurazione.
version: 8.0.0
tags: [industrial, iot, provisioning, alarms, historian, timeseries, scada, i3x, cesmii, monitoring, multi-tenant, saas, oee, webhooks, security, nis2, infrastructure, health, ota, fleet, lorawan, bacnet, bms, snmp, ethernet-ip, wmbus, iec104, dnp3, utility, water, photovoltaic, sunspec, sso, oidc, rbac, cli, mcp, influxdb, slack, teams, pagerduty]
---

# OpenEdge — Skill di monitoraggio e controllo

Questo documento descrive come un agente AI **legge** un'istanza OpenEdge:
valori real-time, storico, allarmi, OEE, anomalie, stato edge, webhook status.

OpenEdge è una piattaforma **multi-tenant SaaS**: ogni organizzazione (cliente)
è isolata — dati, MQTT, utenti separati. Il global admin (org_id=NULL) vede tutto;
gli org admin e gli utenti vedono solo la propria org.

> Per **installare / configurare / risolvere problemi** usa la skill `openedge-ops.md`.
> Questa è solo per "leggere cosa sta succedendo" e inviare comandi di scrittura.

Leggi tutto prima di fare qualsiasi chiamata API.

---

## Variabili d'ambiente attese

```bash
OPENEDGE_HOST=app.yourdomain.com   # dominio pubblico (o localhost per dev)
OPENEDGE_PORT=443                  # 443 in produzione, 8081 in dev locale
OPENEDGE_PROTOCOL=https            # https in produzione, http in dev
OPENEDGE_USERNAME=admin
OPENEDGE_PASSWORD=admin123         # SOLO se l'installazione non ha impostato
                                   # OPENEDGE_INITIAL_ADMIN_PASSWORD prima del
                                   # primo avvio. In quel caso core-api stampa un
                                   # avviso di sicurezza a ogni bootstrap: quel
                                   # conto e' global admin, legge i dati di ogni
                                   # tenant e scrive setpoint su ogni PLC.
OPENEDGE_ORG_ID=1                  # l'org_id del cliente da monitorare
```

**Multi-tenant**: in produzione ogni org ha il suo `org_id`. Ottienilo da `GET /api/organizations` (global admin) oppure dall'URL della dashboard.

---

## 1. Autenticazione

Tutti gli endpoint (eccetto `/health`, `/ready`, `/api/auth/login`) richiedono un JWT Bearer token e l'header `X-Organization-ID`.

### Login

```
POST {OPENEDGE_PROTOCOL}://{OPENEDGE_HOST}/api/auth/login
Content-Type: application/json

{"username": "{OPENEDGE_USERNAME}", "password": "{OPENEDGE_PASSWORD}"}
```

Risposta:
```json
{
  "token": "eyJ...",
  "user": {
    "id": 1,
    "username": "admin",
    "role": "admin",
    "org_id": null,
    "full_name": "System Administrator"
  }
}
```

`org_id: null` → global admin (vede tutte le org).
`org_id: 5` → org-scoped admin/user (vede solo la sua org).

### Header richiesti su ogni chiamata

```
Authorization: Bearer {TOKEN}
X-Organization-ID: {OPENEDGE_ORG_ID}
Content-Type: application/json   (solo per POST/PUT)
```

### Profilo utente corrente

```
GET /api/auth/me
```
Risposta: `{id, username, role, org_id, full_name, email, permissions: {can_export_data, …}}`

---

## 2. Stato sistema

### Health e readiness

```
GET /health   → {"status": "ok", "ts": 1798108367}
GET /ready    → {"status": "ready", "db": "ok", "redis": "ok", "mqtt": "ok"}
```

### Metriche Prometheus

```
GET /metrics
```
Metriche chiave:
- `openedge_orgs_total` — numero organizzazioni
- `openedge_gateways_total` — gateway totali
- `openedge_tags_total` — tag totali
- `openedge_active_alarms_total` — allarmi attivi
- `openedge_users_total` — utenti totali
- `http_requests_total{method,path,status}` — richieste HTTP
- `http_request_duration_seconds` — latenza HTTP
- `mqtt_messages_received_total` — messaggi MQTT ricevuti

### Diagnostics (admin only)

```
GET /api/system/diagnostics
```
Risposta: CPU%, RAM%, disco%, ping DB, ping Redis, versioni servizi.

---

## 3. Gateway

```
GET /api/gateways[?area_id=7]            # con stato e tag buoni
GET /api/gateways/{id}                   # più la connessione (i segreti sono ********)
GET /api/gateways/{id}/diagnostics       # che cosa dice il driver
POST /api/gateways/{id}/test             # (admin) il server prova a raggiungere il dispositivo
```

```json
{
  "id": 2, "area_id": 7, "name": "PLC-Serbatoio1", "driver_type": "MODBUS_TCP",
  "connection_config": {"host": "192.168.1.10", "port": 502, "slave_id": 1},
  "scan_rate_ms": 1000, "enabled": true,
  "connection_status": "error", "state": "error", "state_error": "dial tcp 192.168.1.10:502: connect: no route to host",
  "tag_counts": {"total": 40, "good": 0, "uncertain": 0, "bad": 40, "waiting": 0, "disabled": 0, "forced": 0}
}
```

`connection_status`:

| Valore | Significato |
|--------|-------------|
| `online` | il driver gira e il dispositivo risponde |
| `error` | il driver gira, il dispositivo non risponde o la configurazione è sbagliata: `state_error` dice che cosa |
| `offline` | il driver non gira |
| `unknown` | non si può dire (Redis non risponde) |

`state` è la parola del driver mentre gira: `online`, `error`, `starting`, `simulated`
(valori generati, nessun dispositivo). Un gateway `simulated` risulta `online`: prima di
parlare dei suoi valori come di misure vere guarda `state`. Con `enabled: false` il
gateway è spento apposta e risulta `offline`.

**La diagnostica è il primo posto dove guardare** quando un valore non è buono. Il
campo `driver` ha: stato, errore e da quando; quante cadute (`drops`); quale
dispositivo di una coppia ridondata (`device`: `primary` o `backup`); i tag per qualità;
i tempi di lettura per ogni ritmo e le letture saltate (`scans[].overruns`); le scritture
riuscite e rifiutate; quanto aspetta il broker (`backlog_bytes`); i tag con problemi, fino
a 200, ciascuno con `reason` e le parole del dispositivo in `message`. Con `current: false`
il driver non gira e quello che si legge è l'ultima cosa che ha detto.

### Stato edge (online/offline dell'edge agent remoto)

```
GET /api/organizations/{org_id}/edge-status
```

Risposta:
```json
{"online": true, "last_ping": "2026-06-13T18:42:00Z"}
```

L'edge agent pubblica un heartbeat ogni 30s su `sys/edge/{org_id}/ping`.
Se mancano più di 90s → `"online": false`.

---

## 4. Tag e valori real-time (docs/modules/TAGS.md)

### Cercare i tag

```
GET /api/tags?q=portata&gateway_id=2&area_id=7&data_type=REAL&enabled=true&forced=true&limit=100&offset=0
GET /api/tags/{id}
```

`q` cerca in nome, indirizzo e descrizione. Le pagine sono al massimo di 1000 tag; quanti
sono in tutto è nell'header `X-Total-Count`. Un tag porta tutta la sua configurazione:
`alias`, `code` (l'indirizzo), `data_type` (il tipo sul dispositivo), `eu_unit`,
`value_labels` (i testi degli stati), `write_access`, `forced_value`, `rev`.

### Leggere i valori

| Strada | Quando |
|--------|--------|
| `GET /api/tags/{id}/current` | un valore: `{"v":42.5,"ts":1766570400000,"q":0}`, con `qr` se non è buono |
| `GET /api/tags/{id}/shadow` | un valore con la sua fonte |
| `GET /api/tags/shadows?ids=1,2,3` oppure `?gateway_id=2` | molti valori insieme |

```json
[
  {"tag_id": 42, "value": 41.2, "quality": 0, "ts": 1766570400000, "source": "live"},
  {"tag_id": 43, "value": 21.3, "quality": 2, "reason": "comm_failure", "ts": 1766570390000, "source": "live"}
]
```

`ts` è in millisecondi. `source`: `live` è l'ultimo valore mandato dal driver, `historic`
l'ultimo dello storico, quando quello corrente non c'è, `unknown` nessuno. I valori sono già in unità
ingegneristiche: non riscalarli.

### La qualità: prima il motivo, poi il numero

`quality` (`q` sui topic): `0` buono, `1` incerto, `2` cattivo. i3X usa la sua scala: `192`,
`64`, `0`. **Un valore cattivo porta con sé l'ultimo valore buono**: il numero non è di
adesso. Va detto così: «la pressione non è buona, il dispositivo non risponde; l'ultima
buona era 21,3 bar». Mai presentarlo come attuale, mai usarlo in un conto. Il motivo c'è
quando il valore non è buono, o quando è buono ma non è del dispositivo (`manual`).

| Motivo (`reason`, `qr`) | Che cosa è successo | Da dove si comincia |
|---|---|---|
| `comm_failure` | il dispositivo non risponde | rete, alimentazione, `state_error` del gateway |
| `device_error` | risponde, e rifiuta il punto o dice che il suo valore non è valido | il `message` nella diagnostica |
| `sensor_failure` | la lettura non può venire da un sensore sano | filo, sonda, convertitore |
| `out_of_range` | oltre il campo configurato, il valore è fermato all'estremo | lo scaling del tag, o il processo |
| `config_error` | l'indirizzo o il tipo non vanno bene per il dispositivo | correggere il tag: da solo non passa |
| `stale` | la sorgente tace da più del tempo ammesso | il dispositivo o la rete che pubblica |
| `no_data` | dall'avvio non è arrivato nulla | indirizzo o topic, dispositivo spento |
| `disabled` | il tag o il gateway è spento apposta | chi l'ha spento (revisioni) |
| `manual` | valore messo a mano: in OpenEdge (qualità buona, `tags get` dice chi, perché e fino a quando) o sul controllore BACnet (incerta) | chi l'ha messo |
| `simulated` | valore generato, non c'è un dispositivo | il gateway è in simulazione |
| `input_not_good` | calcolato da ingressi non buoni | i tag da cui dipende |

Molti tag `comm_failure` insieme sullo stesso gateway sono un guasto solo.

```bash
openedge tags values --gateway 2        # valori con unità, qualità e motivo
openedge tags values --not-good         # solo quelli da guardare, di tutta l'organizzazione
openedge gateways diagnostics 2
```

MCP: `get_tag_values` (`tag_ids`, oppure filtri e `not_good`), `get_tag`, `get_gateway`.

### Scrivere un valore

```
POST /api/tags/{id}/write   {"value": 50}      # in unità ingegneristiche
```

Aspetta la conferma del dispositivo, fino a 20 secondi. **La risposta va letta**: una
scrittura accettata dall'API non è una scrittura arrivata.

| Risposta | Che cosa dire | CLI |
|---|---|---|
| `200` `confirmed: true`, `read_back` | scritto: il dispositivo ha il valore riletto. `message` sono le parole del driver («written at priority 10 and read back») | 0 |
| `202` `not_confirmed` | mandato, senza conferma in tempo: può essere arrivato. Rileggere il tag, **non riscrivere** | 3 |
| `400` `invalid_value` | fuori dai limiti di scrittura, dal campo o dal tipo | 4 |
| `403` `write_admin_only`, `signature_required` o senza permesso | non a questa persona, o serve una firma dall'interfaccia web | 4 |
| `409` `read_only`, `not_writable`, `write_failed`, interblocco | non si può, e `message` dice perché | 4 |
| `503` | non è partito nulla | 4 |

L'ultima colonna è il codice di uscita di `openedge tags write`; 1 è ogni altro errore, 2 un comando scritto male.

Chi può scrivere: serve il permesso `can_write_tags` (gli admin ce l'hanno), e il tag dice la
sua con `write_access`: `operate` (chi ha il permesso), `admin` (solo amministratori), `none`
(nessuno). Un ingresso analogico, un contatore o un tag calcolato non si scrivono mai. Ogni
scrittura è nell'audit trail con il valore riletto.

**Prima di scrivere** l'agente dice tag, valore attuale, valore nuovo e unità, e aspetta il sì.

```bash
openedge tags write 43 1
openedge tags write 43 -- -5            # un valore negativo va dopo --
```

### Forzare un valore

Per una sonda in manutenzione: il valore messo a mano gira ovunque al posto di quello
letto, con qualità buona e motivo `manual`. Allarmi, regole e calcoli lo usano come una
misura vera, quindi quando ne parli di' sempre che è forzato. Il dispositivo **non viene
scritto**. Solo admin.

```
PUT    /api/tags/{id}/force   {"value": 21.5, "minutes": 120, "reason": "sonda in taratura"}
DELETE /api/tags/{id}/force
```

`reason` è obbligatorio. Senza `minutes` resta finché qualcuno la toglie: proponi sempre una
scadenza. `openedge tags force 42 21.5 --minutes 120 --reason "..."`, `tags unforce 42`,
`tags list --forced` per vedere quelle in corso. MCP: `force_tag_value` (`lift: true` la toglie).

### Chi usa un tag, chi lo ha cambiato

```
GET  /api/tags/{id}/usage                      # sinottici, allarmi, ricette, regole, calcoli, OEE...
GET  /api/tags/{id}/revisions                  # chi, quando, da dove, che cosa
POST /api/tags/{id}/revisions/{rev}/restore    # (admin) torna a com'era
```

Prima di spegnere, cambiare o cancellare un tag guarda `usage`. Cancellarne uno in uso
risponde `409 tag_in_use` con l'elenco (`used_by`): mostralo, e usa `force` solo se la persona
conferma dopo averlo visto. Chi salva una modifica può mandare la `rev` che aveva letto: se
nel frattempo il tag è cambiato riceve `409 tag_changed`, rilegge e riprova.

CLI: `openedge tags usage|revisions|restore`. MCP: `get_tag` con
`include: ["usage","revisions","alarms"]`, `restore_tag_revision`.

Cambiare la configurazione di gateway e tag: skill `openedge-ops`, Commissioning.

### WebSocket real-time

```
wss://{OPENEDGE_HOST}/api/ws/realtime?organization_id={OPENEDGE_ORG_ID}
```

Il token va nell'header `Authorization`, o da un browser come secondo
sottoprotocollo (`new WebSocket(url, ["bearer", token])`). L'organizzazione è
quella del token; il parametro serve solo a un amministratore globale. Messaggi:

```json
{"kind": "values", "values": [{"tag_id": 42, "org_id": 1, "v": 43.1, "ts": 1766570400000, "q": 0}]}
{"kind": "alarm", "...": "..."}
```

Arrivano tutti i valori dell'organizzazione finché il client non dice quali mostra, con
`{"tags": [1, 2, 3]}`: da lì riceve i loro valori correnti e poi solo i loro cambiamenti.

### Unified Namespace e Sparkplug B

Ogni valore vive su un albero MQTT, `uns/{org_id}/{sito}/{area}/{linea}/{macchina}/{misura}`,
trattenuto, con `…/_meta` (unità, limiti, tipo, id del tag). La macchina pubblica
`…/{macchina}/_state` (dal tag di stato o via API), `…/_oee` (solo con il modulo OEE),
`…/_events/alarm|state|recipe`; l'area `…/{sito}/{area}/_state` con il turno in corso.

Esplorare (stessa API della pagina *Unified Namespace* della web UI):
```
GET /api/uns/tree                              → i siti
GET /api/uns/tree?path=sito/area/linea/macchina → le misure, con valore, unità, tag_id
GET /api/uns/tree?q=pressione                  → ricerca per percorso, nome, macchina
GET /api/uns/node?path=sito/area/linea/macchina[/misura] → metadati, stato, topic, allarmi
PUT /api/uns/machines/{asset_id}/state {"state":"setup","reason":"cambio stampo"}  (admin, macchina senza tag di stato)
```
CLI: `openedge uns tree [percorso] [--search q]`, `openedge uns node <percorso>`. MCP: `browse_uns`
(`path`, `search`, `details`).

Sparkplug B (ogni driver, attivo di default): gruppo `org-{org_id}`, edge node
`{gateway}_{gateway_id}`, device = la macchina, metrica = la misura con alias = id del tag.
Le nascite non sono trattenute: un host le chiede con NCMD `Node Control/Rebirth`. Un DCMD
(serve un login esterno con permesso di scrittura) passa per gli stessi controlli e audit di
una scrittura API (`sparkplug:org-{id}`). Dettagli: docs/adr/0002-sparkplug-on-every-driver.md.

---

## 5. Storico (Historian)

Che cosa è stato un tag nel passato, quanto è durato, quanto fa in totale, in
file, e come viene salvato. Dettagli: `docs/modules/HISTORIAN.md`; ogni
parametro: `docs/reference/API.md`, *Storico*.

Le regole da sapere prima di leggere un numero:

- **Un valore vale fino al successivo.** Lo storico salva i cambiamenti, non
  ogni lettura: poche righe non sono pochi dati. Una lettura ogni otto ore
  dice quanto valeva il tag per otto ore.
- **Le medie pesano il tempo.** Mai fare la media delle letture scaricate: con
  dati salvati al cambiamento è sbagliata. Chiedere `average` al server.
- **Un buco è un buco.** Da una lettura cattiva o da un gateway scollegato in
  poi il valore non è noto (`null`): non è zero, non si unisce con una linea,
  non entra nelle medie. `percent_good` dice quanta parte del periodo è nota:
  sotto 100, dirlo insieme al numero.
- **Un contatore si chiede con `increase`**, non con massimo meno minimo:
  riconosce azzeramenti e giri del registro. Una potenza diventa energia con
  `integral` (valore × ore). Le ore di marcia sono il tempo nello stato, da
  `/analysis`.
- **Gli orari sono dell'impianto.** `today`, `yesterday`, giorni e mesi sono
  del suo calendario; una data senza fuso è ora locale dell'impianto. Le
  risposte hanno millisecondi dall'epoca e il fuso in `tz`.

### Letture e valori a intervalli

```bash
# un valore all'ora di oggi: media nel tempo, estremi, quanto è noto
curl -s "$OPENEDGE_URL/api/history/query?tag_ids=1,9&start=today&interval=1h&functions=average,min,max,percent_good" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"

# le letture come sono state salvate, con la qualità
curl -s "$OPENEDGE_URL/api/history/query?tag_ids=2&start=now-7d&mode=raw" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"

# consumo al giorno di un contatore, nell'ultimo mese
curl -s "$OPENEDGE_URL/api/history/query?tag_ids=4&start=now-1mo&interval=1d&functions=increase" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"
```

Risposta (`mode=raw`: una colonna `value`; con `interval` una colonna per
funzione, `average`, `min`, …):
```json
{
  "start": 1797503280000, "end": 1798108080000, "now": 1798108080000, "tz": "Europe/Rome",
  "series": [{
    "id": 2, "name": "analisi_8h", "path": "Sede / Reparto / lab", "data_type": "REAL", "unit": "mg/l",
    "line": "linear", "mode": "raw", "source": "raw",
    "times": [1797985757195, 1798014557195, 1798043357195],
    "columns": {"value": [7.9, null, 7.44]},
    "quality": [0, 2, 0],
    "before": {"time": 1797956957195, "value": 8.14, "quality": 0},
    "known_until": 1798108080000
  }]
}
```

| Parametro | |
|---|---|
| `tag_ids` | fino a 50, separati da virgole |
| `start`, `end` | `now-8h`, `today`, `yesterday`, `today-7d`, `now-1mo`, `2026-12-24`, `2026-12-24 18:00`, RFC 3339 (nell'indirizzo il `+` è `%2B`). Senza: le ultime 24 ore. La fine è esclusa |
| `mode` | `auto` (senza niente: le letture se sono poche, altrimenti intervalli per un grafico di `points` punti), `raw`, `interval` |
| `interval` | `30s`, `15m`, `1h`, `8h`, `1d`, `1w`, `1mo`, `1y` |
| `functions` | `average` `min` `max` `range` `stddev` `first` `last` `delta` `increase` `integral` `count` `percent_good` `sample_average` |
| `limit` | per `raw`: letture per tag, 10.000 se non detto, 100.000 al massimo |
| `line` | `linear` o `step`: come si va da una lettura all'altra, al posto di quello del tag |
| `tz` | un altro fuso IANA |

**Quando quale.** `interval` per ogni numero da riferire, confrontare,
sommare o mettere in tabella: un'ora, un turno, un giorno. `raw` quando conta
la singola lettura: che cosa è arrivato e quando, un'analisi di laboratorio,
un cambio di stato, la qualità, un transitorio di pochi minuti. Mai `raw` su
periodi lunghi per poi calcolare: è più lento e il conto viene sbagliato.

**Tag con dati rari** (una lettura ogni otto ore, ogni giorno). Con
`mode=raw` si vedono le letture vere; `before` è l'ultima prima del periodo,
quindi un periodo senza letture ha comunque un valore; una media oraria di
quel tag è il valore tenuto (o la retta, se è una misura), non un'assenza di
dati. Per sapere se trasmette ancora, `/range` e lo storage (sotto).

- `quality` manca quando tutte le letture sono buone; i testi di un tag
  STRING sono in `texts`.
- `source`: che cosa è stato letto (`raw`, o le sintesi `1m`, `1h`, `1d`).
- `truncated: true` e `next`: ci sono altre letture; ripetere con `start` = `next`.
- `known_until`: fin dove il valore è noto.

### Statistiche di un periodo

```bash
curl -s "$OPENEDGE_URL/api/history/analysis?tag_ids=1,3&start=yesterday&end=today" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"

# con una soglia scelta: quanto tempo sopra 70
curl -s -X POST "$OPENEDGE_URL/api/history/analysis" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  -d '{"tag_ids":[1],"start":"yesterday","end":"today","limits":{"1":[{"name":"caldo","value":70,"above":true}]}}'
```

Per ogni tag: letture buone, cattive, incerte; secondi noti e `percent_good`;
silenzio più lungo; media, deviazione e percentili pesati nel tempo; minimo e
massimo con il loro istante; variazione, incremento, integrale; pendenza
oraria; tempo e numero di volte in ogni stato (`states`: le ore di marcia di
una pompa); tempo oltre ogni soglia di allarme del tag; tra più tag,
`correlations` con il ritardo a cui si somigliano di più. Un'analisi risponde
a "com'è andata ieri": una chiamata, senza scaricare letture.

### File CSV ed Excel

```bash
curl -s -o ieri.csv --max-time 900 \
  "$OPENEDGE_URL/api/history/export?tag_ids=1,9&start=yesterday&end=today&lang=it" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"

curl -s -o dicembre.xlsx --max-time 900 \
  "$OPENEDGE_URL/api/history/export?tag_ids=1,9&start=2026-12-01&end=2027-01-01&interval=1h&functions=average,min,max&format=xlsx&lang=it" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"
```

Serve il permesso `can_export_data`. Fino a 200 tag; al massimo 5.000.000 di
righe in CSV, 1.000.000 in Excel. `lang=it` è il CSV che Excel in italiano apre
con un doppio clic (punto e virgola, virgola decimale); `layout` = `long` (una
riga per lettura) o `wide` (una colonna per tag); `labels=false` per i numeri
al posto dei nomi degli stati. Il file arriva solo quando è pronto per
intero: per i grandi passano minuti senza un byte, il client deve aspettare.
Da un agente: non scaricare file per leggerli, chiedere `/query` o
`/analysis`; il file è per la persona.

### Che dati ci sono, interruzioni, note

```bash
curl -s "$OPENEDGE_URL/api/history/range?tag_ids=1,2" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"      # prima e ultima lettura di ogni tag
curl -s "$OPENEDGE_URL/api/history/events?start=today-7d&tz=Europe/Rome" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"      # gateway scollegati e tornati: il perché di quasi tutti i buchi
curl -s "$OPENEDGE_URL/api/history/notes?start=today-30d&tz=Europe/Rome&tag_ids=9" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"      # che cosa è successo, scritto dalle persone
curl -s -X POST "$OPENEDGE_URL/api/history/notes" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  -d '{"start":1798066800000,"tag_id":9,"body":"Filtro cambiato"}'    # end per un periodo; senza tag_id riguarda tutto l'impianto
```

`PUT` e `DELETE /api/history/notes/{id}`: l'autore o un amministratore. Prima
di spiegare un'anomalia si leggono eventi e note dello stesso periodo.

### Come viene salvato un tag

```bash
curl -s "$OPENEDGE_URL/api/history/storage?q=temperatura" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"
curl -s -X PUT "$OPENEDGE_URL/api/history/storage" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  -d '{"tag_ids":[9],"mode":"change","deadband":0.2,"min_interval_ms":1000}'   # admin: si scrive solo ciò che cambia
```

La `GET` (anche con `tag_ids`, `gateway_id`, `limit`, `offset`) dà per ogni
tag le impostazioni, le letture salvate nelle ultime 24 ore e l'ora
dell'ultima. La `PUT` vale per un massimo di 1000 tag, tutti o nessuno,
subito, senza riavvii; quello che è già salvato non cambia.

| Segnale | Impostazione consigliata |
|---|---|
| Misura (temperatura, pressione, livello) | `change` con banda morta pari alla precisione dello strumento, nell'unità del tag |
| Stato, booleano, contatore | `change` senza banda morta; un contatore che conta di continuo, anche `min_interval_ms` 10.000–60.000 |
| Dato raro (analisi, pesata, lettura a turno) | `all`: ogni messaggio è un fatto |
| Segnale veloce (vibrazione, corrente, 100 ms) | `interval` con `min_interval_ms` 1000: un campione al secondo |

`max_interval_s`: anche se nulla cambia, una lettura viene salvata dopo questo
tempo (`null` = il valore dell'installazione, 600 s; 0 = mai). Meglio non
metterlo a 0 su una misura: è la prova che lo strumento era vivo.
`historize: false` smette di salvare: chiederlo sempre alla persona.
`trend_line` = `step` per un setpoint REAL, `linear` per una misura che arriva
come intero.

Il valore dell'installazione lo cambia solo un amministratore globale, e vale
per i tag che non ne hanno uno proprio: `PUT /api/system/settings` con
`{"historian_max_interval_s": 300}` (secondi, 0 = mai, al massimo un anno).

### Viste salvate del trend

```bash
curl -s "$OPENEDGE_URL/api/trend-views" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG"
curl -s -X POST "$OPENEDGE_URL/api/trend-views" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  -d '{"name":"Forno 1","query":"pens=1,9&range=8h&live=1"}'           # 409 name_taken se il nome esiste; "replace": true la sostituisce
```

`query` è l'indirizzo della pagina **Trend** dopo il `?`: `{OPENEDGE_URL}/trend?pens=1,9&range=8h`
è anche il collegamento da dare a una persona. Con `{"id": 7, "name": "Forno A"}`
la vista cambia nome e tiene le sue penne. `DELETE /api/trend-views/{id}`: l'autore
o un amministratore, come per il nome.

### Errori

Il corpo è `{"error": "…", "code": "…"}`. In `query`, `analysis`, `export`,
`range` e `notes` un parametro sconosciuto è un errore; `events`, `storage` e
`trend-views` lo ignorano: controllare che i nomi siano quelli scritti qui.

| Codice | HTTP | Che cosa fare |
|---|---|---|
| `bad_request` | 400 | il testo dice quale parametro |
| `tag_count` | 400 | nessun tag, o più di 50 (200 per i file) |
| `time_zone`, `period` | 400 | fuso inesistente; orario illeggibile, o fine prima dell'inizio |
| `too_many_intervals` | 400 | intervallo più lungo o periodo più breve |
| `tags_not_found` | 403 | tag inesistenti o di un'altra organizzazione, elencati in `tag_ids` |
| `too_much` | 422 | troppi valori: meno tag, periodo più breve, un intervallo |
| `file_too_big` | 422 | `rows` e `max` dicono quante righe: un intervallo, o meno tag |
| `not_kept` | 422 | le letture di quel periodo non si conservano più, `since` dice da quando ci sono: chiedere il file con l'intervallo indicato in `interval`, o più lungo |
| `busy` | 503 | altri file in preparazione: riprovare dopo `Retry-After` |

Un token di sola lettura (`openedge:read`) basta per tutto ciò che legge:
`query`, `analysis` ed `export` anche in `POST`.

CLI: `openedge history query|stats|export|range|events|notes|storage`,
`openedge trends list|show|save|rename|delete|data`,
`openedge settings history-max-interval`. Tool MCP: `query_history`,
`analyze_history`, `export_history`, `get_history_range`,
`list_history_events`, `list_trend_notes`, `save_trend_note`,
`delete_trend_note`, `get_storage_settings`, `set_storage_settings`,
`set_history_max_interval`, `list_trend_views`, `get_trend_view`, `save_trend_view`, `delete_trend_view`,
`get_trend_data`.

### Report programmati (PDF + Excel per email)

Modelli per organizzazione (sezioni `table`, `chart`, `kpi`, `alarms`, `text`)
generati su un periodo (`day`/`week`/`month`/`custom`, `offset` -1 = quello
appena concluso) nel fuso dell'organizzazione o del sito, anche per fascia
oraria (`"calendar": "it-arera-f123"` = F1/F2/F3, o un calendario
dell'organizzazione `calendar:<id>`). Aggregati: `avg min max last sum count
delta integral`, calcolati nel tempo come lo storico: `avg` pesa quanto è
durato ogni valore, `delta` è il consumo di un contatore (kWh, pezzi) dai
registri ai due estremi, azzeramenti compresi, `integral` l'integrale orario
di una potenza (kW → kWh). Programmazioni cron
(5 campi, nel fuso della programmazione), archivio, invio per email (allegati,
o link firmato che scade sopra la soglia). Editing e "genera ora" richiedono
`can_manage_reports` (gli admin ce l'hanno). Dettagli: `docs/modules/REPORTS.md`.

```
GET  /api/reports/meta                          # sezioni, aggregati, calendari e modelli di esempio
GET  /api/reports/templates                     # POST {name, description, definition} per crearne uno
POST /api/reports/templates/{id}/preview        # {"period":{"kind":"day","offset":-1},"format":"pdf"} → file
POST /api/reports/schedules                     # {"template_id":3,"name":"Mensile","cron":"0 7 1 * *","period":{"kind":"month","offset":-1},"recipients":{"user_ids":[4],"emails":["a@b.it"]}}
POST /api/reports/schedules/{id}/run            # genera ora (archivio + email)
GET  /api/reports/archive                       # report generati; /archive/{id}/files/pdf per scaricare
POST /api/reports/archive/{id}/link             # {"format":"pdf","ttl_hours":48} → link firmato
```

Tool MCP: `list_report_templates`, `get_report_template`, `save_report_template`,
`list_report_schedules`, `save_report_schedule`, `run_report`,
`list_report_archive`, `get_report_link`. CLI: `openedge reports …`
(`templates`, `template-save -f`, `preview`, `schedules`, `schedule-save -f`,
`run`, `archive`, `download`, `link`, `presets`).

---

## 6. Allarmi

### Allarmi attivi

```
GET /api/alarms/active
```

Risposta:
```json
[
  {
    "id": 45,
    "tag_id": 42,
    "tag_alias": "Portata_Ingresso",
    "gateway_name": "PLC-Serbatoio1",
    "alarm_type": "high",
    "severity": "critical",
    "message": "Portata massima superata",
    "value_at_trigger": 98.7,
    "threshold": 90.0,
    "trigger_time": "2026-06-13T08:15:00Z",
    "acknowledged": false
  }
]
```

### Storico allarmi

```
GET /api/alarms/history?from=2026-06-12T00:00:00Z&to=2026-06-13T00:00:00Z&severity=critical
```

### Acknowledge allarme

```
POST /api/alarms/{alarm_id}/ack            {"comment": "..."}   # max 500 caratteri; obbligatorio dove l'organizzazione o l'allarme lo chiede (400 comment_required)
POST /api/alarms/ack                       {"ids": [..], "comment": "..."}
```

### Energia ISO 50001 (docs/modules/ENERGY.md, modulo `energy`)

Contatori legati ai tag (contatore di energia: crescita; potenza: integrale), albero con
generali, sottocontatori e virtuali (tag calcolati), bilancio con quota «non misurato».
Giorni calcolati ogni 15 minuti (`energy_daily`, per contatore, fascia e vettore, nel fuso del
sito); per il passato `POST /api/energy/backfill`.

```
GET  /api/energy/meters                          # albero dei contatori; POST/PUT/DELETE (admin)
GET  /api/energy/balance?from=&to=&site_id=      # bilancio: quantità, fasce, costi, non misurato, centri di costo
GET  /api/energy/baselines/{id}/cusum            # baseline ISO 50006: atteso, misurato, risparmio %, CUSUM
GET  /api/energy/enpis/{id}/series?from=&to=     # EnPI giorno per giorno contro la baseline
GET  /api/energy/peaks/forecast                  # quarto d'ora corrente: potenza, media, previsione, soglia
GET  /api/energy/co2?year=2026                   # Scope 1 e 2; /co2/export?format=csv|xlsx per la CSRD
POST /api/energy/backfill {"from":"2026-01-01","to":"2026-11-30"}
```

`coverage` (da 0 a 1) è la parte del periodo di cui si conoscono i valori: sotto
0,95 va detta accanto al totale, che è solo quello della parte nota. Bilanci
idrici e impianti FV danno `null` dove non c'è un dato: non è zero.

MCP: `list_meters`, `save_meter`, `get_energy_balance`, `list_enpis`, `get_enpi`,
`list_energy_baselines`, `save_energy_baseline`, `get_baseline_cusum`, `get_peak_forecast`,
`list_energy_peaks`, `get_co2_inventory`, `list_energy_tariffs`, `save_energy_tariff`,
`backfill_energy`. CLI: `openedge energy meters|balance|enpi|baselines|cusum|forecast|peaks|co2|tariffs|factors|backfill`.
Con il modulo spento: 403 `module_disabled`, e CLI/MCP rispondono «module "energy" is switched off».

### Gestione allarmi ISA-18.2 (docs/modules/ALARMS.md)

Stati: `UNACK` (da confermare), `ACKED`, `RTNUN` (rientrato non confermato: resta in console
finché qualcuno conferma), `NORM`, `SHLVD` (accantonato), `DSUPR` (soppresso: macchina non in
marcia o regola attiva), `OOSRV` (fuori servizio). Priorità 1 (critica) … 4 (bassa).

```
GET  /api/alarms/console?state=UNACK,RTNUN&priority=1,2&area_id=&asset_id=   # la console
GET  /api/alarms/{id}                                                        # dettaglio + registro (chi, quando, perché)
POST /api/alarms/shelve      {"ids": [..], "minutes": 30, "reason": "..."}   # entro il massimo della priorità
POST /api/alarms/unshelve    {"ids": [..]}
POST /api/alarms/out-of-service {"ids": [..], "reason": "..."}               # admin
GET  /api/alarms/kpi?from=&to=                                               # flood, bad actor, chattering, MTTA/MTTR
GET  /api/alarms/oncall/now                                                  # chi è reperibile adesso
GET|POST /api/alarms/escalation-policies, /api/alarms/oncall/schedules       # configurazione (admin)
```

CLI: `openedge alarms console|ack|shelve|unshelve|show|kpi|oncall` (il commento: `openedge alarms ack 45 --comment "…"`).
Tool MCP: `list_alarms_by_state`, `get_alarm_details`, `acknowledge_alarms`, `shelve_alarms`,
`unshelve_alarms`, `get_alarm_kpis`, `get_oncall_now`. Prima di confermare, leggi
`comment_required` della riga: se è vero serve un commento.

Serve il permesso `can_ack_alarms` (gli admin ce l'hanno).

### Un allarme con il suo contesto

```
GET /api/alarms/{alarm_id}   → tag_name, tag_code, unit, gateway_name, area_name, site_name, ack_comment,
                               state, priority, comment_required, shelf, escalation, transitions
```

È la pagina che apre la notifica push sul telefono (`/alarms/{id}`). Un allarme
di un'altra organizzazione risponde 404.

### App mobile, notifiche push e preferiti (docs/modules/MOBILE.md)

L'interfaccia web si installa sul telefono (PWA, home `/m`). Ogni utente sceglie
su quali dispositivi ricevere gli allarmi e quali:

```
GET  /api/push/config                     → {enabled, public_key, reason}
GET  /api/push/subscriptions              → i dispositivi dell'utente
PUT  /api/push/preferences                {"enabled":true,"min_severity":"critical","quiet_enabled":true,
                                           "quiet_start":"22:00","quiet_end":"07:00","quiet_allow_critical":true,
                                           "timezone":"Europe/Rome"}
POST /api/push/test                       → prova sui dispositivi dell'utente
GET  /api/favorites                       → tag e macchine preferiti (con il path UNS)
POST /api/favorites                       {"kind":"tag","tag_id":12} | {"kind":"machine","path":"sito/area/linea/macchina"}
```

L'iscrizione di un dispositivo la fa il browser (Profilo → Notifiche push): da
un agente non si crea. Le push rispettano l'organizzazione dell'allarme (gli
admin globali le ricevono tutte) e le preferenze di ciascun utente.

### Conteggio per gateway

```
GET /api/gateways/{id}/alarms/count
```

---

## 7. i3X Access API (CESMII Standard)

Base path: `/api/i3x/v1/` — usa sempre `X-Organization-ID`.

### ID Format

| Tipo | Formato | Esempio |
|------|---------|---------|
| Org | `org-{n}` | `org-1` |
| Site | `site-{n}` | `site-3` |
| Area | `area-{n}` | `area-7` |
| Gateway | `gw-{n}` | `gw-2` |
| Tag | `tag-{n}` | `tag-42` |

### Quality codes i3X

| Valore | Significato |
|--------|-------------|
| `192` | Good |
| `64` | Uncertain |
| `0` | Bad |

### Gerarchia equipment

```
GET /api/i3x/v1/equipment
```

Risposta:
```json
{
  "items": [
    {
      "id": "gw-2",
      "name": "PLC-Serbatoio1",
      "type": "Equipment",
      "parentId": "area-7",
      "path": "Acme/Sito-Milano/Zona-A/PLC-Serbatoio1",
      "attributes": {
        "driver_type": "MODBUS_TCP",
        "connection_status": "online"
      }
    }
  ],
  "total": 5
}
```

### Properties (tag) con valore live

```
GET /api/i3x/v1/equipment/gw-2/properties
```

Risposta:
```json
{
  "items": [
    {
      "id": "tag-42",
      "name": "Portata_Ingresso",
      "equipmentId": "gw-2",
      "dataType": "Float",
      "historize": true,
      "current": {
        "value": 42.5,
        "quality": 192,
        "timestamp": "2026-06-13T18:43:00Z"
      }
    }
  ],
  "total": 12
}
```

### Write value (permesso di scrittura e i3x_write, oppure role=admin)

```
PUT /api/i3x/v1/properties/tag-43/value
{"value": 1}
```

Stessi controlli, stessa attesa e stessa risposta di `POST /api/tags/{id}/write`
(sezione 4), con i codici in maiuscolo (`NOT_CONFIRMED`, `READ_ONLY`...).

### Allarmi i3X

```
GET /api/i3x/v1/alarms           # attivi
GET /api/i3x/v1/alarms/history   # storico
```

---

## 8. AI-Ops

### Snapshot org

```
GET /api/aiops/summary?hours=24
```

`{org_id, org_name, period_hours, generated_at, active_alarms_count,
critical_alarms_count, total_gateways_count, tags[]}`; per ogni tag `alias`,
`unit`, `gateway_name`, `site_name`, `avg_value` (pesata nel tempo),
`min_value`, `max_value`, `coverage` (percentuale del periodo con un valore:
sotto 100, dirlo), `sample_count`, `alarm_count`, `last_value`, `last_quality`
(0 buona, 1 incerta, 2 cattiva da `last_at`) e `last_at`. `null` = nel periodo
non si sa nulla.
`sample_count` conta le letture salvate: poche letture non sono poca
informazione, un valore fermo ne scrive poche. Per un solo tag, o per un
numero da mettere in un documento, usare `/api/history/analysis` (§5).

### Anomalie

```
GET /api/aiops/anomalies?tag_id=42&window_hours=168&baseline_days=30
```

`{tag_id, tag_alias, unit, status, note, intervals, baseline: {intervals,
usual: {average: {median, spread}, …}}, anomaly_count, anomalies[]}`: media,
minimo e massimo di ogni ora (di un contatore, quanto è salito) contro quelli
abituali delle ore dei `baseline_days` precedenti (7–365; `window_hours` 1–720).
Un'anomalia ha `bucket` (l'ora), `statistic` (`average`, `min`, `max`,
`increase`), `value`, `usual`, `z_score` (`null` se il valore abituale non è mai
cambiato) e `direction` (`high`, `low`).

`status` va letto per primo: solo `ok` con `anomalies` vuoto vuol dire "nessuna
anomalia". `no_data`, `not_enough_data` e `not_applicable` (testi e stati) non
sono una buona notizia: riferire `note`. Prima di chiamarla guasto, guardare le
note del trend e gli eventi dei gateway dello stesso periodo (§5).

### Alarm digest

```
GET /api/aiops/alarms/digest?hours=24
```

`{period_hours, total_fired, still_active, cleared, by_severity:
{critical, warning, info}, alarms[], truncated}`. Con `truncated: true` i
conteggi sono di tutti gli allarmi, l'elenco solo degli ultimi.

### Previsioni dei tag

Ogni tag numerico o digitale con lo storico attivo viene previsto in automatico
(motore statistico sempre presente; Timestral su CPU se il server ha il servizio
`forecaster`). Il **tipo di segnale** (`process`, `cyclic`, `degradation`,
`counter`, `state`) è dedotto dai dati o impostato. Ogni previsione è provata sui
dati già noti contro "ripeti l'ultimo valore":

| status | significato | come presentarla |
|---|---|---|
| `ok` | ha battuto la previsione ingenua | previsione, con la sua fascia P10–P90 |
| `ok` + `stable: true` | pari alla previsione ingenua (±0,05) con fascia che regge | «resta intorno a X», con la fascia: non è un difetto |
| `unreliable` | non l'ha battuta | **non** è una previsione: dirlo |
| `learning` | storico insufficiente | non disponibile |
| `disabled` | spenta da un profilo o dal modulo `forecast` | non disponibile |
| `pending` / `error` | non ancora calcolata / nessun motore ha risposto | non disponibile |

```
GET  /api/forecast/overview                 # tutti i tag dell'org: status, kind, skill, valore a fine orizzonte
GET  /api/tags/42/forecast                  # una previsione: points[] con t, q10, q50, q90
POST /api/tags/42/forecast/refresh          # ricalcola ora (admin)
GET  /api/forecast/profiles?scope=site&scope_id=3
PUT  /api/forecast/profiles                 # (admin) {"scope":"site","scope_id":3,"settings":{"horizon_hours":48}}
```

Ogni previsione `ok` porta anche:

- `risks[]`: le regole d'allarme del tag che potrebbe superare, con
  `likelihood` (`almost_certain` ~90%, `likely` = la mediana la supera,
  `possible` = solo il bordo pessimista, `trend` = vita residua estrapolata
  oltre l'orizzonte) e `at` (quando). Presentare `trend` come "se l'andamento
  continua", mai come certezza.
- `anomaly`: quanti valori arrivati sono finiti fuori dalla previsione
  precedente (`outside` su `checked`) e l'ultimo.
- In `GET /api/forecast/overview`: `summary.at_risk` e `summary.anomalous`.

Le impostazioni (`enabled`, `kind`, `horizon_hours` 1–720, `context_days` 1–365)
si ereditano: organizzazione → sito → area → gateway → tag. Un campo assente
eredita; `settings: {}` rimuove il profilo del livello. `skill` = 1 − errore /
errore della previsione ingenua (0,4 = 40% meglio); `coverage` = quota dei valori
veri dentro la fascia (ideale ≈ 0,8).

**Produzione**: per contatori (energia, volumi, pezzi) e stati (ore attive)
con previsione `ok`, `periods[]` = totali a fine `shift` (se un turno è attivo),
`day`, `month`: `so_far` misurato, `q10/q50/q90` totale a fine periodo,
`extrapolated` se oltre l'orizzonte (dirlo: "stima al ritmo attuale").
`GET /api/forecast/oee`: per profilo OEE l'OEE previsto a fine turno (o giorno)
con `availability`, `performance`, `quality` (stessa formula della pagina OEE),
`produced`, `good`, `planned_hours` (tempo pianificato del periodo), `missing`
(ingressi senza previsione affidabile, lasciati fuori dal calcolo: dirlo;
`planned_time` = niente in programma, nessun OEE).

**Settimane e mesi avanti**: due domande su un tag o un contatore di energia,
senza scegliere un modello. `reach` = quando arriva a un valore (serbatoio
vuoto, filtro intasato, 10.000 ore); `total` = quanto farà in un periodo, e se
supera un limite.

```
GET    /api/forecast/upcoming                          # cosa è in arrivo, dal più vicino (niente da configurare)
GET    /api/forecast/questions/suggestions?tag_id=42   # (o meter_id) cosa si può chiedere, con valori già pronti
GET    /api/forecast/questions/preview?kind=reach&tag_id=42&target=10   # la risposta, senza salvare (basta la sola lettura)
GET    /api/forecast/questions                         # domande salvate con l'ultima risposta
POST   /api/forecast/questions                         # salva: {"kind":"reach","tag_id":42,"target":10,"notify":true,"notify_days":5}
PUT    /api/forecast/questions/7                       # sostituisce (autore o admin)
DELETE /api/forecast/questions/7
```

Totale: `{"kind":"total","meter_id":3,"metric":"cost","period":"month","target":2000}`;
`period` = `week`, `month`, `quarter`, `year` o `custom` con `from`/`to`
(passato o futuro, entro un anno da oggi). Di un periodo concluso `current` è il
totale definitivo (`at` = `period_end`).

`upcoming` unisce soglie d'allarme che si avvicinano, manutenzioni a ore o
cicli, ricambi verso la scorta minima, fine degli ordini in corso
(`facts.late_hours` = ritardo sul piano), energia e costo a fine mese, domande
salvate con qualcosa in arrivo (tutte: `GET /api/forecast/questions`).
`attention: true` = c'è da fare qualcosa.

Come presentare `answer`:

| state | cosa dire |
|---|---|
| `expected` | la data `p50`, con la fascia `p10`–`p90` (8 volte su 10) |
| `unlikely` | «N probabilità su 10» (`probability`), non una data |
| `not_expected` | perché: `reason` = `stable`, `away`, `beyond` |
| `recurrent` | «ci arriva ogni `every_days` giorni»: nessuna data |
| `reached` | c'è già; per un totale, limite già superato |
| `estimated` | il totale `q50`, tra `q10` e `q90` |
| `learning` | **non** è una previsione. `reason`: `short_history` = servono `needed_days` giorni di storia in tutto e ce ne sono `history_days`; `stale` = le letture si sono fermate (`at`): aspettare non serve, controllare dispositivo o gateway; `no_data` = storico vuoto, o nessuna lettura in un periodo concluso (non è zero); `changed` = il tag è cambiato, domanda da rifare |

Dire sempre la fiducia (`trust`: `high`, `medium`, `low`) e, se c'è,
`typical_error`: è l'errore misurato sul passato. Con `low` la data è solo
indicativa. `reason: paused` (ordine in pausa, con qualsiasi stato): la data vale
se riparte adesso. `skipped` = salti esclusi (rabbocchi, azzeramenti): «vale se non ce
ne sono altri». `partial` = in parte del periodo mancano le letture: il totale
vero è più alto. Non conosce festivi e chiusure, e non dà probabilità di guasto:
non inventarle.

**Settimane e mesi avanti**: due domande su un tag o un contatore di energia,
senza scegliere un modello. `reach` = quando arriva a un valore (serbatoio
vuoto, filtro intasato, 10.000 ore); `total` = quanto farà in un periodo, e se
supera un limite.

```
GET    /api/forecast/upcoming                          # cosa è in arrivo, dal più vicino (niente da configurare)
GET    /api/forecast/questions/suggestions?tag_id=42   # (o meter_id) cosa si può chiedere, con valori già pronti
GET    /api/forecast/questions/preview?kind=reach&tag_id=42&target=10   # la risposta, senza salvare (basta la sola lettura)
GET    /api/forecast/questions                         # domande salvate con l'ultima risposta
POST   /api/forecast/questions                         # salva: {"kind":"reach","tag_id":42,"target":10,"notify":true,"notify_days":5}
PUT    /api/forecast/questions/7                       # sostituisce (autore o admin)
DELETE /api/forecast/questions/7
```

Totale: `{"kind":"total","meter_id":3,"metric":"cost","period":"month","target":2000}`;
`period` = `week`, `month`, `quarter`, `year` o `custom` con `from`/`to`
(passato o futuro, entro un anno da oggi). Di un periodo concluso `current` è il
totale definitivo (`at` = `period_end`).

`upcoming` unisce soglie d'allarme che si avvicinano, manutenzioni a ore o
cicli, ricambi verso la scorta minima, fine degli ordini in corso
(`facts.late_hours` = ritardo sul piano), energia e costo a fine mese, domande
salvate con qualcosa in arrivo (tutte: `GET /api/forecast/questions`).
`attention: true` = c'è da fare qualcosa.

Come presentare `answer`:

| state | cosa dire |
|---|---|
| `expected` | la data `p50`, con la fascia `p10`–`p90` (8 volte su 10) |
| `unlikely` | «N probabilità su 10» (`probability`), non una data |
| `not_expected` | perché: `reason` = `stable`, `away`, `beyond` |
| `recurrent` | «ci arriva ogni `every_days` giorni»: nessuna data |
| `reached` | c'è già; per un totale, limite già superato |
| `estimated` | il totale `q50`, tra `q10` e `q90` |
| `learning` | **non** è una previsione. `reason`: `short_history` = servono `needed_days` giorni di storia in tutto e ce ne sono `history_days`; `stale` = le letture si sono fermate (`at`): aspettare non serve, controllare dispositivo o gateway; `no_data` = storico vuoto, o nessuna lettura in un periodo concluso (non è zero); `changed` = il tag è cambiato, domanda da rifare |

Dire sempre la fiducia (`trust`: `high`, `medium`, `low`) e, se c'è,
`typical_error`: è l'errore misurato sul passato. Con `low` la data è solo
indicativa. `reason: paused` (ordine in pausa, con qualsiasi stato): la data vale
se riparte adesso. `skipped` = salti esclusi (rabbocchi, azzeramenti): «vale se non ce
ne sono altri». `partial` = in parte del periodo mancano le letture: il totale
vero è più alto. Non conosce festivi e chiusure, e non dà probabilità di guasto:
non inventarle.

**Macchine** (asset): gruppi di tag della stessa macchina, per qualunque impianto.

```
GET    /api/forecast/assets                 # tutte, con health {score, level, issues, known, members}
GET    /api/forecast/assets/4
POST   /api/forecast/assets                 # (admin) {"name","description","state_tag_id","tag_ids":[...]}
PUT    /api/forecast/assets/4               # (admin) stesso corpo, sostituisce
DELETE /api/forecast/assets/4               # (admin) i tag restano
POST   /api/forecast/assets/from-gateways   # (admin) una per gateway, nomi esistenti lasciati stare
```

`health.score` = 100 meno il problema più grave tra i suoi tag (soglia
`almost_certain` −45, `likely` −30, `possible` −10, vita residua −20/−8, valori
fuori previsione fino a −35); `level`: `good` ≥ 80, `watch` ≥ 50, `critical`,
`unknown` (`score: null`: nessun tag ha ancora una previsione affidabile — non
dire "sana"). Con `state_tag_id` (BOOL, vero in marcia) le previsioni dei suoi
tag imparano solo dai periodi in marcia. Con Timestral i tag di una macchina sono
previsti anche insieme (motore `timestral-asset`), tenuto solo dove fa meglio.

---

## 9. OEE

### Lista profili OEE

```
GET /api/oee/profiles
```

### L'OEE di adesso

```
GET /api/oee        → {"mode": "profiles", "profiles": [{"profile_id": 1, "name": "Linea 1", "snapshot": {…}}], "rollup": {…}}
```

Ogni profilo sulla sua finestra (`window_minutes`) che finisce adesso, e tutte
le linee insieme (`rollup`). Nello `snapshot`: `oee`, `availability`,
`performance`, `quality` in percento (`null` = non noto, non zero), da dove
viene ciascuno (`availability_source`, … : `tag`, `values`, `alarms`, `none` =
niente per misurarlo), `pieces_produced`, `pieces_good`, `pieces_checked` (i
pezzi di cui si conosce l'esito: la qualità è su questi), `planned_minutes`,
`coverage` (percentuale del tempo pianificato di cui si sa se la linea era in
marcia: sotto 100, dirlo), `unplanned` (nessun turno: nessun OEE).

Il conto è nel tempo, come lo storico (§5): disponibilità = tempo in marcia /
tempo pianificato di cui si sa qualcosa; prestazione = tempo che i pezzi
richiedono al ritmo di riferimento / tempo in marcia; qualità = pezzi buoni /
pezzi controllati. I pezzi sono la crescita del contatore, azzeramenti compresi.

### Storico OEE (ora, giorno, turno) e perdite

```
GET /api/oee/history-v2?profile_id=1&from=2026-12-01&to=2026-12-08&bucket=day   # hour | day | shift; senza profile_id: tutte le linee
GET /api/oee/by-shift?profile_id=1&from=2026-12-01&to=2026-12-08
GET /api/oee/loss-tree?profile_id=1&from=2026-12-01&to=2026-12-08               # le perdite, dalla più grande
GET /api/oee/profiles/1/reliability?from=2026-12-01&to=2026-12-08               # MTBF, MTTR
POST /api/oee/recompute {"from":"2026-11-01","to":"2026-12-01"}                 # rifà lo storico (admin, al massimo 31 giorni)
```

Il server rifà da sé ogni ora le ultime 48 ore. Per i giorni più vecchi, dopo
aver corretto un profilo, un turno o un fermo: `openedge oee recompute --from
2026-11-01 --to 2026-12-01`, o il tool `recompute_oee_history`.

---

## 9b. MES-lite: ordini, fermi, SPC, tracciabilità, ERP (docs/modules/MES.md)

Moduli verticali `production_orders` e `downtime` (pacchetto Produzione),
`quality` e `traceability` (pacchetto Qualità). Spenti per l'organizzazione:
403 `module_disabled`, CLI e MCP rispondono *module "x" is switched off*.

```bash
# Macchine con lo stato (core)
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/uns/machines"

# Ordini: lista, dettaglio (OEE dell'ordine, fermi, valori di processo, lotti), azioni
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/production-orders?status=running,paused"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/production-orders/12"
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/production-orders/12/actions" -d '{"action":"pause","reason":"cambio bobina"}'

# Ciclo eseguito fase per fase: fasi dell'ordine (stato, quantità, OEE), avvio e completamento
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/production-orders/12/operations"
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/production-orders/12/operations/31/actions" -d '{"action":"complete"}'

# Fermi da giustificare, giustificazione, Pareto e MTBF/MTTR
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/downtime/events?unjustified=true"
curl -s -X PUT -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/downtime/events/40/justify" -d '{"reason_id":3,"comment":"cuscinetto"}'
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/downtime/pareto?group_by=reason&from=2026-12-01"

# SPC: carta, campione (una regola violata apre un allarme ISA-18.2 tipo spc)
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/quality/characteristics/4/chart"
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/quality/characteristics/4/samples" -d '{"values":[10.02,9.98,10.01]}'

# Pezzi a mano: con client_id, rimandati se la risposta si perde, contano una volta sola
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/production-orders/12/quantities" -d '{"good":10,"scrap":2,"client_id":"turno-A-0912-1"}'

# Report di produzione, scarto con la sua causale, fermo corretto o diviso (responsabili di produzione)
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/production-orders/report?group_by=shift&from=2026-12-01"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/production-orders/scrap-reasons"   # id = defect_id di uno scarto
curl -s -X PUT -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/downtime/events/40" -d '{"end_at":"2026-12-18T10:25:00+01:00","reason":"ripartita prima"}'

# Lotti: elenco, consumo (rifiutato con un code se il lotto non si può usare), correzione dei soli campi indicati
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/traceability/lots?q=RESINA"   # ?code= per il codice esatto
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/traceability/links" -d '{"kind":"consumed","order_id":12,"lot_code":"RESINA-7","quantity":40,"uom":"kg"}'
curl -s -X PUT -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/traceability/lots/7" -d '{"quantity":500,"seen_status":"available"}'

# Genealogia di un lotto
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/traceability/lots/7/trace?direction=backward"
```

Un consumo è rifiutato con `code` `lot_not_found` (400: codice mai ricevuto, di
solito un errore di battitura: chiedi alla persona prima di `create_lot`),
`lot_not_available` (in quarantena, bloccato, consumato…), `lot_expired`,
`lot_quantity` (ne resta meno). Solo la qualità lo fa passare, con il motivo in
`override`: non inventarlo mai. La `quantity` di un lotto è quella ricevuta o
prodotta in tutto (i consumi si tolgono da sé; 0 = non si sa). Solo la qualità
toglie un lotto da quarantena, blocco, scarto o reso.

CLI: `openedge mes orders|ops|downtime|spc|lots|trace|erp …`. MCP: `list_production_orders`,
`get_production_order`, `create_production_order`, `set_production_order_status`,
`add_order_quantity`, `list_order_operations`, `set_operation_status`,
`add_operation_quantity`, `list_downtime`, `justify_downtime`, `get_downtime_pareto`,
`list_downtime_reasons`, `list_quality_characteristics`, `get_spc_chart`,
`add_quality_sample`, `get_lot_trace`, `list_lots`, `record_lot_movement`,
`update_lot` (il lotto è `lot`, il suo codice, o `lot_id`), `update_production_order`,
`get_production_report` (pezzi per turno, ora, giorno, ordine, articolo, macchina, operatore,
causale di scarto), `list_scrap_reasons`, `record_downtime`, `correct_downtime`, `split_downtime`,
`void_downtime`, `list_downtime_changes`, `list_micro_stops`, `list_production_roles`,
`list_erp_connectors`, `test_erp_connector`, `run_erp_connector`, `list_erp_messages`,
`send_erp_message`, `settle_erp_message`, `list_erp_import_errors`.
Annullare un ordine (`cancel`) e correggere o annullare un fermo chiedono il motivo: chiedilo alla
persona, non inventarlo. Chi può farlo lo dicono i ruoli di produzione (403 `production_role`). Sul namespace: `…/{machine}/_order`
(retained, con la fase corrente) e `…/_events/order` (anche `operation.start`,
`operation.complete`, …). Il routing di un ordine è eseguito fase per fase
(pronta → in corso ⇄ in pausa → completata; l'ultima completa l'ordine).
Connettori ERP: REST (OAuth2, basic, API key, paginazione configurabile; preset
Oracle Fusion, NetSuite, Infor M3, Epicor Kinetic, Sage X3), CSV, SAP OData
v2/v4 (token CSRF, basic o OAuth2), Microsoft Dynamics 365 (Business Central,
Finance and Operations) e Odoo (JSON-RPC), conferme per fase una sola volta, parziali, correzioni e storni.
Se un consuntivo non è arrivato: `list_erp_messages` dice che cosa ha risposto l'ERP.
`refused` riparte da sé alla prossima esecuzione, corretta la causa; `unknown` no: chiedi
alla persona se nell'ERP c'è già. Se non c'è, `send_erp_message`; se c'è o l'ha registrato a
mano, `settle_erp_message` con il numero dell'ERP. Mai rimandare un `unknown` di tua
iniziativa: verrebbe contato due volte. Un ordine dell'ERP che non compare è in
`list_erp_import_errors` con il motivo. Le connessioni in uscita (ERP, SAP,
prenotazioni, webhook) non raggiungono loopback, link-local e metadati cloud; le reti
private solo se `outbound_block_private` è falso.

## 9b-quater. Non conformità, CAPA e ore operatore (docs/modules/QUALITY_NC.md, docs/modules/LABOR.md)

Moduli `quality_nc` (pacchetto Qualità) e `labor` (Produzione, richiede
`production_orders`).

```bash
# Le non conformità aperte e scadute; una con disposizione, allegati e storia
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/nc?status=open,investigating&overdue=1"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/nc/12"
# Pareto dei difetti e costo della non qualità
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/nc/pareto?group_by=defect&metric=cost"
# Efficienza delle ore su un ordine (standard contro effettive)
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/labor/efficiency?order_id=42"
```

Una NC si apre a mano o da sola (sottogruppo SPC fuori controllo, campione
fuori specifica, lotto messo in quarantena), una aperta per causa. La
disposizione (uso così com'è, rilavorazione, riparazione, scarto, reso) si
propone e poi si approva con firma elettronica (`nc.disposition`): l'agente
non firma, l'approvazione via MCP risponde `signature_required`; approvata,
muove il lotto (scarti e resi escono, la rilavorazione lo tiene in quarantena
fino alla chiusura). CAPA secondo l'8D: 5 perché, Ishikawa 6M, azioni con
evidenza, verifica di efficacia, chiusura firmata (`capa.close`), rapporto 8D
in PDF (`/api/capa/{id}/8d.pdf`). Le ore: ogni operatore vede solo le sue, i
capireparto quelle dei loro reparti, gli amministratori tutto con i costi.
CLI: `openedge nc …`, `openedge capa …`, `openedge labor …`. MCP:
`list_nonconformities`, `create_nonconformity`, `act_on_nonconformity`,
`set_nc_disposition`, `list_defect_codes`, `list_capas`, `create_capa`,
`update_capa`, `act_on_capa`, `get_quality_kpis`, `labor_clock`,
`list_labor_entries`, `get_labor_summary`, `get_labor_efficiency`,
`list_labor_activities`. Namespace: `…/{machine}/_events/nc` e
`…/_events/labor` (l'operatore per id, mai per nome).

## 9b-quinquies. Sicurezza OT: assessment NIS2 e IEC 62443 (docs/modules/ASSESSMENT.md)

Modulo `assessment` del pacchetto Sicurezza OT e NIS2 (`ot_security`).
Cataloghi versionati: `nis2` (art. 20/21/23, D.Lgs. 138/2024; i riferimenti
non verificati sono marcati incerti), `acn_base` (misure di sicurezza di base
ACN, determinazione 379907/2025: una domanda per requisito con il testo
dell'allegato, 87 per un soggetto importante e 116 per uno essenziale; il
punteggio di `nis2` non le misura), `iec62443_3_3` (SR/RE per zona fino allo
SL-T), `quickcheck` (30 domande per il primo incontro). Il ruolo `assessor`
lavora nelle organizzazioni a cui è assegnato, solo sulle rotte degli
assessment.

```bash
# I cataloghi; un assessment con due zone; le risposte da un CSV
openedge assessment frameworks
openedge assessment create --title "NIS2 Nola" --frameworks nis2,iec62443_3_3 --zone "Cella robot:2" --zone "Rete di controllo:3"
# Misure di base ACN: il tipo di soggetto è quello del profilo NIS2 se --entity manca
openedge assessment create --title "Misure di base ACN" --frameworks acn_base --entity essential   # o important
openedge assessment answer 12 -f risposte.csv      # framework;question_id;zone;value;maturity;notes
# Punteggi, SL-A per FR e zona, carenze per rischio, piano di rientro
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/assessments/12/score"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/assessments/12/gaps"
# Rapporto per la direzione in inglese
openedge assessment report 12 --kind executive --lang en -o sintesi.pdf
```

Risposte sì/parziale/no/N.A. (con maturità 0–5 facoltativa) o maturità 0–5;
conformità % = Σ peso×punteggio / Σ peso; rischio di una carenza = peso ×
(1 − punteggio). Invio in revisione, poi firma e congelamento: firma
elettronica `assessment.approve` con il pacchetto Compliance; l'agente non
firma né congela (nessuno strumento lo fa, il congelamento rifiuta le
richieste MCP). Il congelamento scrive un'istantanea il cui hash è nella
catena dell'audit trail. Rivalutazione con le risposte riportate e il
confronto (`/delta`). Le carenze diventano azioni di rientro (responsabile,
scadenza, stato). MCP: `list_assessment_frameworks`, `list_assessments`,
`create_assessment` (`entity_type` `important`|`essential` per `acn_base`),
`answer_assessment_questions` (zone per nome), `get_assessment_score` (per
`acn_base` guarda `requirements`: soddisfatti sul totale), `list_assessment_gaps`, `export_assessment_report`
(pdf/xlsx nell'archivio con link, json, csv), `create_remediation_actions`,
`list_remediation_actions`. Non è un parere legale né una certificazione.

## 9b-septies. Sicurezza OT: incidenti NIS2 ed esportazione SIEM (docs/modules/NIS2_INCIDENTS.md, docs/modules/SIEM.md)

Moduli `nis2_incidents` e `siem_export` del pacchetto Sicurezza OT e NIS2.
Le scadenze contano da quando l'organizzazione è **venuta a conoscenza**
dell'incidente: pre-notifica entro 24 h, notifica entro 72 h, relazione
intermedia su richiesta del CSIRT, relazione finale entro un mese dalla
notifica (sul calendario dell'organizzazione), relazione sui progressi
**ogni mese** finché l'incidente è in corso. Accanto, due comunicazioni che
non vanno al CSIRT: `gdpr` (violazione di dati personali, al Garante entro
72 h, dovuta anche se l'incidente non è significativo) e `recipients`
(avviso a chi riceve i servizi, senza ingiustificato ritardo). OpenEdge
prepara le bozze e conta il tempo; **l'invio lo fa una persona** (portale
ACN, portale del Garante), che poi registra data e protocollo (contenuto
congelato con impronta nell'audit trail).

```bash
openedge incidents list --status open
openedge incidents create --title "PLC linea 2 riprogrammato" --severity high --category intrusions --aware "2026-12-08 09:40"
openedge incidents from-alarm 4711                       # da un allarme della console
openedge incidents deadlines 12
openedge incidents update 12 --personal-data yes --personal-data-note "Badge di 40 dipendenti" --recipients yes --recipients-who "Clienti della linea 2"
openedge incidents update 12 --personal-data-consequences "Furto d'identità" --recipients-advice "Cambiare la password"   # campi delle due bozze; --personal-data-delay oltre 72 h
openedge incidents draft 12 --stage early_warning --lang it --format pdf -o prenotifica.pdf
openedge incidents draft 12 --stage gdpr --lang it       # bozza per il Garante
openedge incidents settings --set csirt_name="Mario Rossi" --set csirt_email=csirt@example.com --service-levels soglie.json
openedge incidents submitted 12 --stage early_warning --protocol CSIRT-2026-0042   # solo l'utente, con il suo login
openedge siem destinations
openedge siem test 3
```

MCP: `list_incidents`, `create_incident` (con `alarm_event_id`),
`update_incident`, `add_incident_timeline_entry`,
`assess_incident_significance` (solo le risposte), `get_incident_draft`
(json o pdf con link), `save_incident_action`, `get_incident_kpis`,
`list_siem_destinations`, `test_siem_destination`. **L'agente non registra
invii, non decide la significatività e non firma**: prepara, legge, avvisa.
Quando un utente chiede "cosa devo inviare entro stasera?": `list_incidents`
(scadenza più vicina), poi `get_incident_draft` della fase con i campi
mancanti da completare. `update_incident` unisce i campi di `impact` a quelli
già scritti (passa solo quelli nuovi). Se `gdpr` è in stato `condition`,
chiedi all'utente se sono coinvolti dati personali: non dedurlo. I livelli di
servizio attesi (IS-3) e i parametri di accesso anomalo (IS-4) si leggono
con i criteri di significatività: se mancano, proponi di definirli.
## 9b-octies. Sicurezza OT: registri NIS2 (docs/modules/NIS2_REGISTERS.md)

Modulo `nis2_registers` del pacchetto Sicurezza OT e NIS2: ciò che ACN può
chiedere a un soggetto di mostrare. Adempimenti (calendario ACN con fonte e
finestra, variazioni entro 14 giorni, adempimenti propri), documenti
approvati dagli organi di amministrazione (versioni immutabili), fornitori
(rilevanza e perché, clausole, valutazioni), formazione, attività e servizi
con macro-area e categoria. Scrivono amministratori e responsabili della
sicurezza del team incidenti; gli altri leggono.

```bash
openedge nis2 summary
openedge nis2 deadlines --days 60
openedge nis2 duties --state overdue
openedge nis2 duty-set annual_update 2027 --set status=done --set done_on=2027-05-20 --set done_by="Mario Rossi"   # solo l'utente, con il suo login
openedge nis2 change-add --set happened_on=2027-03-01 --set note="Nuova sede legale"
openedge nis2 document-save --set doc_type=policies --set title="Politica di sicurezza" --set measure_codes=GV.PO-01
openedge nis2 version-add 5 --set version=1.0 --file politica.pdf     # l'approvazione solo dalla pagina web
openedge nis2 supplier-save 3 --set relevance=ict --set relevance_reason="gestisce lo SCADA"
openedge nis2 suppliers-import fornitori.csv                          # controllo; --apply scrive
openedge nis2 suppliers-export --columns acn -o fornitori.csv
openedge nis2 training-coverage
openedge nis2 services
openedge nis2 evidence                                                # fatti per codice di misura ACN
openedge nis2 report --format pdf --lang it -o registri.pdf
```

Altri comandi: `settings`, `receipt`, `duty-save`, `documents`, `suppliers`,
`supplier-review`, `training`, `training-save`, `training-file`,
`service-save`, `services-export`; `openedge nis2 --help`.

MCP: `get_nis2_registers` (conteggi, scadenze; `evidence` per i fatti per
misura), `list_nis2_duties`, `update_nis2_duty` (responsabile, nota,
riferimento), `save_nis2_duty` (con `happened_on`: una variazione da
comunicare entro 14 giorni; altrimenti un adempimento proprio),
`list_nis2_documents`, `save_nis2_document` (`new_version`: una bozza),
`list_nis2_suppliers`, `save_nis2_supplier`, `list_nis2_training`,
`save_nis2_training`, `list_nis2_services`, `save_nis2_service`,
`get_nis2_registers_report`. **L'agente non chiude adempimenti, non allega
ricevute, non approva documenti e non registra l'esito di una valutazione**:
prepara e segnala, poi rimanda alla pagina `/nis2`. Non dire mai che i
registri rendono conformi, e riporta le voci `uncertain` come «da
verificare». La rilevanza di un fornitore e la categoria di un servizio le
decide una persona: proponi il motivo, chiedi conferma prima di scrivere.
## 9b-sexies. Sicurezza OT: inventario asset, vulnerabilità, zone e condotti (docs/modules/OT_ASSETS.md)

Moduli `ot_assets` e `ot_zones` (richiede `ot_assets`) del pacchetto
Sicurezza OT e NIS2. Scrivono amministratori e assessor assegnati
all'organizzazione; gli altri utenti leggono. Nessuna scansione di rete:
ciò che OpenEdge sa dei gateway, il passo **identify** dei driver (spento per
gateway finché un amministratore non lo accende; sola lettura; al massimo una
volta al minuto: S7 SZL, EtherNet/IP identity, BACnet device object, SNMP
system/ENTITY-MIB, OPC UA BuildInfo, Modbus FC43), file CSV/XLSX, log
Zeek/Malcolm/ICSNPP caricati.

```bash
openedge ot sync                                    # gateway, dispositivi BACnet, identità lette
openedge ot import inventario.xlsx --map "Tipo=role" --dry-run
openedge ot zeek conn.log modbus.log cip_identity.log
openedge ot advisories ssa-123456.json              # CSAF 2.0 o catalogo KEV di CISA
openedge ot vulns --status suggested                # da confermare o scartare
openedge ot confirm 41 --note "verificato" && openedge ot action 41 --owner 7
openedge ot conduit-create --a 1 --b 4 --direction a_to_b --rule s7comm:102/tcp
openedge ot findings                                # flussi tra zone fuori dai condotti
```

Regole: un valore inserito a mano è **bloccato** e non viene sovrascritto (un
valore diverso resta «da verificare» nella scheda); fonti per affidabilità
manual > identify > csv > openedge > zeek_identity > zeek. Abbinamento CSAF
prudente: produttore uguale (alias inclusi), identità del prodotto (codice
d'ordine, CPE, modello, famiglia), firmware nell'intervallo (fuori: nessun
abbinamento; sconosciuto: affidabilità più bassa); ogni abbinamento è
**suggerito** finché una persona non lo conferma. Esposizione 0–100 = CVSS ×
criticità × KEV × SL-T della zona × raggiungibilità. Una vulnerabilità
confermata diventa un'azione di rientro (`source = vulnerability`). L'SL-T
passa tra zona dell'inventario e zona di un assessment solo su richiesta.
MCP: `list_ot_assets`, `sync_ot_assets`, `import_ot_assets`,
`import_zeek_logs`, `import_csaf_advisories`, `list_ot_vulnerabilities`,
`decide_ot_vulnerability`, `create_vulnerability_action`, `list_ot_zones`,
`save_ot_zone`, `save_ot_conduit`, `check_ot_conformance`,
`identify_ot_gateway`, `export_ot_inventory_report`.

## 9b-septies. Sicurezza OT: IDS passivo e analisi del rischio (docs/modules/OT_IDS.md, docs/modules/OT_RISK.md)

Moduli `ot_ids` (richiede `ot_assets`) e `ot_risk` (richiede `ot_zones`).
Il **sensore** (`services/ot-sensor`, profilo compose `ot-sensor`, spento di
default) ascolta una porta mirror o legge file pcap, non invia mai pacchetti,
riassume ogni minuto flussi (con le funzioni Modbus, S7, CIP, BACnet, DNP3,
IEC 104, OPC UA e la loro categoria: lettura, scrittura, programmazione,
controllo, firmware…), dispositivi (ARP, DHCP, LLDP) ed eventi, e li invia via
HTTPS con il proprio token (mTLS facoltativo) attraverso una coda su disco.
Il primo sensore avvia un periodo di **apprendimento** (7 giorni); poi i
rilevamenti: nuovo dispositivo, nuova comunicazione, nuovo protocollo,
comando che cambia un dispositivo da sorgente inattesa (scrittura alto;
programmazione, arresto, firmware critico), fuori orario (se attivo), flusso
tra zone non ammesso dai condotti, scansione, indirizzo conteso, sensore muto.
Diventano **allarmi** ISA-18.2 (tipo `ot_ids`) e, se un modulo incidenti NIS2
è presente, incidenti. «Aggiungi al comportamento atteso» rende quieto lo stesso
traffico. Gli host visti entrano nell'inventario come fonte `passive`.

Rischio: per zona o condotto uno scenario da un catalogo di ~20 minacce OT,
probabilità e impatti 1–5 (sicurezza, ambiente, produzione, economico,
reputazione) sulle scale dell'organizzazione, rischio iniziale = P × I,
contromisure che contano solo se i fatti le confermano (risposta di
assessment «sì», vulnerabilità rimediata, zona vista da un sensore, o
dichiarata), rischio residuo, SL-T suggerito (basso 1; medio livello
dell'attaccante fino a 2; alto il livello dell'attaccante; critico almeno 3),
azioni di trattamento (`source = risk`), riesami e andamento. L'**accettazione**
di un rischio è di una persona (firma elettronica se richiesta): l'agente
non accetta mai.

```bash
openedge ot ids                                     # sensori, apprendimento, rilevamenti aperti, copertura
openedge ot detections --severity high
openedge ot ack 41 42 --note "verifico" | accept-expected 41 | close 43
openedge ot risks --zone 4 | risk-create --zone 4 --threat T03 | risk-sl | risk-report -o rischio.pdf
```

MCP: `get_ot_ids_summary`, `list_ot_ids_detections`, `decide_ot_ids_detection`,
`list_ot_ids_baseline`, `list_ot_risks`, `list_ot_risk_threats`, `save_ot_risk`,
`get_ot_risk_overview`, `create_ot_risk_action`, `export_ot_risk_report`.

## 9b-ter. Batch ISA-88 (docs/modules/BATCH.md)

Modulo `batch` (pacchetto Produzione, richiede ordini e tracciabilità). Una
**ricetta master** ha formula (parametri con unità, min/max, fissi),
materiali (articoli in ingresso e uscita, tolleranza) e procedura: procedure
di unità su una **classe di apparecchiature** (le cui unità sono macchine con
i tag per chiave), operazioni, fasi in sequenza o in parallelo, con parametri
scaricati sull'unità (`=chiave` per un valore della formula), condizione di
transizione e completamento (scaricamento, condizione su un tag, timer,
conferma dell'operatore con valori da registrare). Versioni: bozza → revisione
→ approvata (firma `batch_recipe.approve`, regola dei due) → obsoleta; si
esegue solo l'approvata. Un **batch** ne copia la versione approvata, sceglie
le unità, i valori della formula entro i limiti, e un ordine di produzione;
stati ISA-88 (idle, running, held, paused, stopping, aborting, complete,
stopped, aborted) e comandi start/hold/restart/pause/resume/stop/abort
validati dal server. Ogni evento va nel **record di batch elettronico**
(append-only, catena di hash, anche nell'audit trail), stampabile in PDF e
rilasciato con firma (`batch.release`) a deviazioni chiuse.

```bash
openedge batch recipes list | show <id> [v] | diff <id> <a> <b> | submit|approve <id> <v>
openedge batch create --recipe 3 --param temp=70 [--unit reattore=12]
openedge batch start|hold|restart|stop|abort <id> [--reason …]
openedge batch confirm <id> <fase> --value ph=7.1
openedge batch material <id> latte --lot LATTE-01 --qty 200
openedge batch record <id>      # exit 3 se la catena è rotta
openedge batch report <id> -o record.pdf
```

MCP: `list_batch_recipes`, `get_batch_recipe`, `get_batch_recipe_diff`,
`set_batch_recipe_status`, `list_batches`, `get_batch`, `create_batch`,
`send_batch_command`, `confirm_batch_phase`, `add_batch_material`,
`add_batch_deviation`, `get_batch_record`, `list_batch_equipment`. Le azioni
che richiedono una firma (approvazione, rilascio) via MCP rispondono
`signature_required`: firma una persona dall'interfaccia. Namespace:
`…/{machine}/_batch` (retained) e `…/_events/batch`.

## 9b-bis. Campi personalizzati e articoli (docs/modules/CUSTOM_FIELDS.md)

Ogni organizzazione aggiunge i propri campi ai record (core, sempre attivo):
`production_order`, `order_operation`, `lot`, `machine`, `article`,
`cmms_asset`, `work_order`, `downtime_event`, `quality_sample`. Tipi: `text`,
`long_text`, `number` (unità, decimali), `integer`, `boolean`, `date`,
`datetime`, `choice` e `multi_choice` (opzioni con colore), `link` (ordine,
lotto, macchina, articolo), `url`, `email`. Regole: obbligatorio, predefinito,
min/max, formato (regex), visibili a tutti o solo agli amministratori,
modificabili dagli operatori, bloccati in certi stati. La chiave non cambia
mai; eliminare un campo conserva i valori (ripristinabili).

```bash
openedge custom-fields create production_order --key commessa --label Commessa --type text --required
openedge custom-fields create production_order --key colore --label Colore --type choice --options "rosso:Rosso:#dc2626,blu:Blu:#2563eb"
openedge custom-fields presets apply plastics           # stampo, cavità, materiale, colore, forza di chiusura
openedge mes orders create --code OP-7 --item ART-42 --qty 500 --set commessa=C-2026-118 --set colore=rosso
openedge mes orders list --filter colore=rosso --sort -cavita
openedge custom-fields set lot 31 scadenza=31/12/2026
openedge custom-fields export production_order > ordini.csv ; openedge custom-fields import production_order ordini.csv
openedge articles create --code ART-42 --name "Staffa" --set cliente=Brembo
```

API: `/api/custom-fields/definitions`, `/values/:entity/:id`, `/export/:entity`,
`/import/:entity`, `/presets`; liste filtrabili con `cf.<chiave>=v`,
`cf.<chiave>.min=`, `cf.<chiave>.max=`, `sort=cf.<chiave>`. Un valore
rifiutato risponde 400 `custom_field_invalid` con `fields[]` (chiave, codice:
`required`, `option`, `regex`, `locked`, `read_only`…). MCP:
`list_custom_fields`, `create_custom_field`, `delete_custom_field`,
`list_custom_field_presets`, `apply_custom_field_preset`, `get_custom_values`,
`set_custom_values`, `list_articles`, `create_article`; `create_production_order`
accetta `custom`, `list_production_orders` accetta `filters` e `sort`. Sul
namespace `…/_order` porta `custom` (solo i campi visibili a tutti); nel
connettore ERP `custom.<chiave>` mappa una colonna ERP su un campo.

## 9b-ter. Pianificazione della produzione (docs/modules/SCHEDULING.md)

Modulo `scheduling` (pacchetto Produzione, richiede `production_orders`):
mette gli ordini aperti sulle macchine a capacità finita — una fase alla volta
per macchina, nel calendario della macchina (turni nel fuso del sito, meno
festivi, finestre di manutenzione, ordini di lavoro CMMS, blocchi, fermi in
corso), le fasi nell'ordine del ciclo con i tempi di attesa, attrezzaggi per
famiglia (matrice), macchine alternative. Regole `edd`, `priority`, `setup`;
direzione `forward` o `backward` (just in time). I piani sono bozze finché non
si pubblicano: la pubblicazione scrive inizio e fine pianificati su fasi e
ordini (pannello operatore, `…/_order` con `planned_start`/`planned_end`).
Leggono tutti; pianificano gli amministratori e i pianificatori scelti nelle
impostazioni.

```bash
openedge mes schedule run --rule edd                 # nuova bozza
openedge mes schedule show published --machine 3     # il piano di una macchina
openedge mes schedule move 12 op:345 --machine 4 --start 2026-12-09T08:00:00+01:00   # 409 con i conflitti se non si può
openedge mes schedule publish 12
openedge mes schedule status                         # il piano pubblicato regge? (fasi in ritardo, sforamenti, macchine ferme)
openedge mes schedule run --replan                   # ripianifica da adesso
openedge mes schedule machines                       # calendario, centro di lavoro e contatori di ogni macchina
openedge mes schedule counters 4 --good-tag 41 --scrap-tag 42   # con questi conta una fase che il piano sposta lì
```

Chiavi delle fasi: `op:<id fase>`, `ord:<id ordine>` per un ordine senza
ciclo. MCP: `list_production_schedules`, `get_production_schedule`,
`run_production_schedule`, `move_scheduled_operation`,
`publish_production_schedule`, `get_schedule_status`,
`list_schedule_machines`, `set_machine_counters` (una macchina senza contatori
non conta da sola le fasi che il piano le dà). API: `/api/scheduling`
(`/plans`, `/plans/:id/moves|pins|run|publish`, `/plans/compare`, `/status`,
`/machines/:id/queue`, `/resources`, `/setup-matrix`, `/blocks`,
`/orders/:id` per priorità e date, `/orders/:id/materials`).

## 9c. Compliance: audit trail, firme elettroniche, conservazione, HACCP (docs/modules/COMPLIANCE.md)

Pacchetto verticale `compliance` con i moduli `data_integrity`, `esignature`
(richiede `data_integrity`) e `haccp`, attivi di default. Spenti: 403
`module_disabled`; CLI e MCP rispondono *module "x" is switched off*.

**L'agente non firma mai.** Una firma elettronica richiede che una persona
reinserisca password (e codice MFA) nell'interfaccia web: le richieste del
server MCP portano `X-OpenEdge-Client: mcp` e il core API rifiuta qualsiasi
firma che arrivi così (`signature_not_interactive`), come da API key o token
OAuth delegato. Un'azione che richiede la firma risponde 428
`signature_required`: dillo all'utente, non riprovare.

```bash
# Stato della catena, verifica (indica il primo anello rotto), ancoraggio firmato
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/compliance/audit/status"
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/compliance/audit/verify"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/compliance/audit/records?action=esign.&limit=50"

# Firme e azioni che le richiedono
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/compliance/signatures?record_type=recipe&record_id=3"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/compliance/signature-actions"

# HACCP: situazione dei CCP, deviazioni in attesa di azione correttiva
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/haccp/status"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/haccp/deviations?status=open"
```

CLI: `openedge compliance status|verify|audit|export|anchor|anchors|signing-key|signatures|signature-actions|signature-action-set|access-reviews|retention|proofs|proof-verify|validation-pack|haccp`
(`compliance verify` esce con 3 se la catena è rotta). MCP (sola lettura):
`verify_audit_chain`, `list_audit_trail`, `list_signatures`,
`list_signature_actions`, `get_haccp_status`, `list_haccp_deviations`,
`list_retention_policies`, `verify_history_integrity`, `list_access_reviews`.

## 9d. Edifici avanzati: guasti HVAC, risorse prenotate, manutenzione (docs/modules/BUILDINGS.md, RESOURCES.md, CMMS.md)

Moduli `fdd` e `resources` (pacchetto Edifici/BMS), `cmms` (pacchetto
Produzione). Un modulo spento risponde 403 `module_disabled`.

```bash
# Guasti HVAC attivi, dal più costoso (€/h), con evidenze e azione consigliata
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/fdd/faults?status=active"
# Un apparecchio sotto diagnosi: modello e ruoli legati ai tag (le regole entrano nel motore delle regole)
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/fdd/equipment" -d '{"name":"UTA 1","template":"ahu","nominal_kw":40,"fan_kw":5,"roles":{"supply_fan":12,"supply_temp":13,"heating_valve":14,"cooling_valve":15}}'
# Ordine di lavoro dal guasto
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/fdd/faults/7/work-order" -d '{}'

# Risorse prenotate: stato, stato dovuto (desired) e finestra di ognuna; le prenotazioni di un giorno
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/resources"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/resources/bookings?from=2026-12-07T00:00:00%2B01:00&to=2026-12-08T00:00:00%2B01:00&resource=SALA-1"
# Una prenotazione (201 nuova, 200 cambiata: stesso external_id, solo i campi dati, null svuota). Dire all'utente gli overlaps e unknown_resource (nessuna risorsa ha quel codice)
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/resources/bookings" -d '{"resource":"SALA-1","title":"Riunione","customer":"Rossi","start":"2026-12-07T09:00:00+01:00","end":"2026-12-07T11:00:00+01:00"}'
# Forzatura a mano: scrive subito sull'impianto (auto la toglie; serve il permesso di scrivere i tag)
curl -s -X PUT -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/resources/3/mode" -d '{"mode":"off","until":"2026-12-08T06:00:00Z"}'
# Servizi usati (corrente, aria…) per cliente e prenotazione; anche /savings e /kpis. Una data sola è la mezzanotte UTC
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/resources/charges?from=2026-11-01T00:00:00%2B01:00&to=2026-12-01T00:00:00%2B01:00"

# Manutenzione: i miei interventi, avanzamento, KPI MTBF/MTTR
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/cmms/work-orders?mine=1"
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/cmms/work-orders/21/actions" -d '{"action":"complete","notes":"filtro sostituito"}'
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/cmms/kpis"
```

Una risorsa è ciò che si prenota (sala, banchina di carico, laboratorio,
ormeggio…) ed è nominata dal suo codice. È accesa prima di ogni prenotazione e
spenta dopo; una prenotazione che comincia adesso la accende. Chi c'è *ora* in
uno spazio, visto dai sensori, è il modulo `occupancy`.

- Un punto è comandato da una sola risorsa. `off_mode: release` vale solo per
  i punti BACnet; la forzatura su `off` scrive comunque `off_value`.
- Finché una risorsa è accesa non si cambia il suo tag di comando e non la si
  cancella: prima la si forza su `off`, o la si salva con `enabled: false`.
- `fixed_start`, `fixed_end` e `fixed_days` (0 domenica … 6 sabato; vuoto: ogni
  giorno) sono l'orario che terrebbe senza prenotazioni, la base del risparmio.
- Un servizio misurato dalla sola potenza è in uso sopra `run_threshold_kw`
  (0,5 kW se non detto).
- Un uso a cavallo di due prenotazioni è diviso al confine: ogni cliente paga la
  sua parte. In `by_booking` le righe senza `booking_id` sono uso che nessuno
  aveva prenotato, una per risorsa.

```bash
openedge resources list                              # stato, stato dovuto e perché, prossima finestra
openedge resources plan SALA-1                       # prenotazioni, finestre e comandi (--id: per id)
openedge resources mode SALA-1 on --until 2h         # auto: torna alle prenotazioni
openedge resources bookings list --from 2026-12-07T00:00:00+01:00 --to 2026-12-08T00:00:00+01:00 --customer Rossi
openedge resources bookings save --resource SALA-1 --title "Riunione" --start "2026-12-07 09:00" --end "2026-12-07 11:00"
openedge resources bookings save --id 12 --estimated-end "2026-12-07 12:00" --clear customer   # cancel 12: annullata
openedge resources connectors import 3 prenotazioni.csv   # guardare errors, notes e unknown_resources
openedge resources services save --id 2 --run-threshold 0.2   # kW oltre i quali è in uso
openedge resources charges --from 2026-11-01T00:00:00+01:00 --to 2026-12-01T00:00:00+01:00
```

CLI: `openedge fdd|cmms …`,
`openedge resources list|plan|mode|save|actions|bookings|services|connectors|charges|savings|kpis`.
MCP: `list_fdd_rules`, `list_fdd_equipment`,
`create_fdd_equipment`, `list_fdd_faults`, `create_work_order_from_fault`,
`replay_fdd_rules`, `list_bookings`, `save_booking`, `list_resources` (con
`resource` o `resource_id`: il suo piano), `set_resource_mode`,
`get_resource_charges`, `get_resource_savings`, `get_resource_kpis` (con
`energy_coverage` e `availability_coverage`, da 0 a 1: di quanto periodo si sa),
`list_work_orders`, `create_work_order`,
`act_on_work_order`, `list_cmms_assets`, `list_spare_parts`, `get_cmms_kpis`.
Sul namespace: `…/{machine}/_faults` (retained), `…/_events/fault`,
`…/_events/workorder`.

### Programmi orari e scenari (docs/modules/AUTOMATION.md)

Modulo `building_automation` (pacchetto Edifici/BMS): programmi orari
settimanali eseguiti dal server su punti di qualsiasi protocollo, calendari
delle festività (preset italiano con Pasquetta), eccezioni, forzature
dell'operatore, scenari e registro delle scritture.

```bash
# Valore in vigore e prossimo evento di ogni programma
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/automation/schedules"
# Forzatura fino al prossimo evento (scritta subito, eventi trattenuti)
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/automation/schedules/3/override" -d '{"value":23,"until_next_event":true,"reason":"riunione"}'
# Attivare uno scenario
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/automation/scenes/2/activate"
```

CLI: `openedge automation schedules|override|apply|scenes|activate|deactivate|calendars|log`.
MCP: `list_automation_schedules`, `get_schedule_value_now`, `override_schedule`,
`list_scenes`, `activate_scene`, `list_automation_calendars`, `list_automation_runs`.
Una regola può attivare uno scenario con l'azione `{"type":"scene","scene_id":2}`.

### Ingegneria massiva (docs/modules/ENGINEERING.md)

Modulo `engineering` (pacchetto Edifici/BMS): modelli di punti istanziati in
blocco da un foglio o da un intervallo (`{name}`, `{device}`, `{n:03}`,
`{offset+1}`), import EDE BACnet e dell'ultima scansione BACnet, marker
Project Haystack dai ruoli, esportazione Zinc/Hayson, importazione di una
griglia, rinomina ed eliminazione in blocco. Sempre prima l'anteprima; applica
solo un amministratore, in un'unica transazione, idempotente.

```bash
# Anteprima di 200 UTA da un modello, su un intervallo
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/engineering/preview" -d '{"template":"uta-px","range":{"from":1,"to":200,"name":"UTA{n:03}","vars":{"device":"{n+1000}","offset":"0"},"gateway":"BMS"},"only_changes":true}'
# Vista Haystack con un filtro
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/haystack/read?filter=equip%20and%20ahu"
```

CLI: `openedge engineering templates|template-save|preview|apply|ede import|haystack export|haystack import|runs`.
MCP (solo letture e anteprime: l'agente non applica mai): `list_engineering_templates`,
`preview_engineering_instances`, `preview_ede_import`, `get_haystack_grid`,
`preview_haystack_import`, `preview_bulk_rename`.
### Giornale di turno e sequenza eventi (docs/modules/SHIFT_LOG.md, docs/modules/SOE.md)

Modulo `shift_log` (pacchetto Produzione): voci solo in aggiunta con catena di
hash, rettifiche come nuove voci collegate, voci automatiche (allarmi critici e
riconosciuti, interblocchi, sequenze, forzature, scritture manuali), consegna
turno con presa visione di chi subentra. Modulo `soe` (pacchetto Utility):
cambi di stato dei tag marcati `soe` e allarmi, ordinati sull'ora del
dispositivo (`ts_source`) con il primo evento di ogni raffica (`first_out`).

```bash
# Voci delle ultime 24 ore; consegne in attesa
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/shift-log/entries"
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/shift-log/entries?pending=true"
# Sequenza eventi di cinque minuti, finestra first-out 500 ms
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" \
  "$OPENEDGE_URL/api/soe/events?from=2026-12-12T09:00:00Z&to=2026-12-12T09:05:00Z&window_ms=500"
```

CLI: `openedge shift-log list|show|add|correct|handover|ack|current|verify|export`,
`openedge soe events|export|tags|flag`.
MCP: `list_shift_log`, `get_shift_log_entry`, `add_shift_log_entry` (nota o
rettifica, marcata `via: mcp`), `list_soe_events`. L'agente non scrive mai una
consegna turno e non ne prende visione: il server rifiuta la presa visione che
non viene dalla sessione di una persona.

### Addebito inquilini, occupazione, sistemi speciali (docs/modules/TENANT_BILLING.md, OCCUPANCY.md, SPECIAL_SYSTEMS.md)

Modulo `tenant_billing` (pacchetto Energia, richiede `energy`): inquilini e
unità con m², contatori dell'Energia per quota o virtuali (generale meno
sottocontatori), parti comuni per m² o per consumi, tariffe monorarie o
F1/F2/F3 con festività, quote fisse e IVA; rendiconti in bozza, emessi
(numerati e bloccati), rettificati con note di credito/debito; PDF e CSV. Non
è fatturazione elettronica. Moduli `occupancy` e `special_systems` (pacchetto
Edifici/BMS): stato e persone per spazio con scenari/forzature
dell'automazione al cambio di stato e analisi di utilizzo; supervisione di
incendio, intrusione, accessi, TVCC, ascensori, emergenza e altri impianti
(`other`) con stati normalizzati e allarmi per priorità (incendio > intrusione > guasto).

```bash
# Anteprima dei rendiconti di novembre (non salvata)
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" -H 'Content-Type: application/json' \
  "$OPENEDGE_URL/api/tenant-billing/preview" -d '{"site_id":1,"from":"2026-11-01","to":"2026-11-30"}'
# Utilizzo degli spazi degli ultimi 28 giorni
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/occupancy/analytics?site_id=1"
# Cruscotto dei sistemi speciali
curl -s -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: $ORG" "$OPENEDGE_URL/api/special-systems/dashboard?site_id=1"
```

CLI: `openedge tenants list|preview|generate|statements|issue|correct|pdf|export`,
`openedge occupancy spaces|events|bookings|analytics`,
`openedge special-systems dashboard|systems|events`.
MCP (sola lettura e anteprima): `list_tenants`, `list_tenant_statements`,
`preview_tenant_statements`, `get_occupancy`, `get_occupancy_analytics`,
`get_special_systems_dashboard`, `list_special_system_events`. L'agente non
emette rendiconti, non fa rettifiche e non invia comandi alle centrali.

---

## 10. Webhooks (stato)

### Lista webhook e ultimo stato

```
GET /api/organizations/{org_id}/webhooks
```

Risposta:
```json
[
  {
    "id": 1,
    "url": "https://acme.com/hook",
    "events": ["alarm.active", "alarm.cleared"],
    "enabled": true,
    "last_triggered_at": "2026-06-13T18:00:00Z",
    "last_status_code": 200,
    "last_error": null
  }
]
```

---

## 11. Audit log (global admin)

```
GET /api/audit/logs?from=2026-06-12T00:00:00Z&to=2026-06-13T00:00:00Z&action=login&success=true&limit=100
```

Risposta:
```json
[
  {
    "id": 1234,
    "username": "admin",
    "action": "login",
    "ip_address": "1.2.3.4",
    "success": true,
    "details": {"org_id": 1},
    "created_at": "2026-06-13T09:00:00Z"
  }
]
```

Azioni disponibili:
```
GET /api/audit/actions
```

---

## 12. Security Center API

```
GET /api/security/overview     # punteggio, NIS2 passed/total, eventi 24h
GET /api/security/events       # feed eventi di sicurezza (?limit=50)
GET /api/security/compliance   # 12 controlli: rischio, incidenti, fornitori e vulnerabilità
                               # restano not_assessed, ma dicono che cosa risulta nei
                               # moduli dell'organizzazione, con `link` alla pagina

GET /api/infrastructure        # tutti i gateway: IP, porta, TLS, stato online
GET /api/db/stats              # dimensione DB, righe historian, dimensioni tabelle

GET /api/releases              # release edge disponibili (super admin)
GET /api/releases/fleet        # stato aggiornamento per-org (super admin)
GET /api/organizations/:id/update  # aggiornamento pending per questa org
```

---

## 13. Health Endpoints (non autenticati)

```
GET /health           # liveness: sempre 200 {"status":"ok","ts":...}
GET /ready            # readiness: 200 se DB+Redis ok ("degraded" senza broker MQTT), 503 se non ok
GET /api/health/detailed   # diagnostica completa (richiede auth)
```

Risposta `/api/health/detailed`:
```json
{
  "db": {"ok": true, "latency_ms": 2, "open_connections": 5, "in_use": 1},
  "redis": {"ok": true, "latency_ms": 1},
  "memory": {"alloc_mb": 45.2, "sys_mb": 120.0, "num_gc": 12},
  "goroutines": 42,
  "uptime_seconds": 86400
}
```

---

## 14. Edge Heartbeat & Stato

```
POST /api/edge/heartbeat          # l'edge agent fa PING ogni 30s
POST /api/edge/update-status      # l'edge riporta lo stato dell'aggiornamento OTA
GET  /api/edge/update-check       # l'edge controlla se ci sono aggiornamenti approvati
```

---

---

## 15. LoRaWAN

### Dispositivi sentiti

```
GET /api/gateways/{gw_id}/lorawan/devices
```

Risposta:
```json
[
  {
    "device_id": "eui-0123456789abcdef",
    "dev_eui": "0123456789ABCDEF",
    "last_seen": "2026-06-20T10:00:00Z",
    "last_rssi": -85.0,
    "last_snr": 7.2,
    "uplink_count": 142,
    "available_fields": {"temperature": "23.4", "humidity": "61.5", "@rssi": "-85"},
    "field_types": {"temperature": "REAL", "humidity": "REAL", "@rssi": "INT"},
    "existing_tags": ["eui-0123456789abcdef/temperature"]
  }
]
```

Un dispositivo entra nell'elenco al primo messaggio che manda. `existing_tags` sono i
codici che hanno già un tag; i campi con `@` sono i dati della radio.

### Creare i tag (admin)

```
POST /api/gateways/{gw_id}/lorawan/devices/import
{
  "devices": [
    {
      "device_id": "eui-0123456789abcdef",
      "fields": [
        {"name": "temperature", "alias": "Temperatura Stanza", "data_type": "REAL", "historize": true},
        {"name": "humidity",    "alias": "Umidità Stanza",    "data_type": "REAL", "historize": true}
      ]
    }
  ]
}
```

Risposta: `{"created": 2, "skipped": 0, "errors": null, "message": "2 tag(s) created, 0 already existed"}`.
Un campo rifiutato non ferma gli altri: leggere `errors`. Il codice del tag è
`{device_id}/{campo}`. Da CLI: `openedge gateways lorawan 2`, poi
`openedge gateways lorawan import 2` per tutti i campi senza tag, o con
`--device` e `--field` per scegliere.

### Downlink (admin)

```
POST /api/gateways/{gw_id}/lorawan/downlink
{"device_id": "eui-0123456789abcdef", "f_port": 2, "payload_hex": "0102FF", "confirmed": false}
```

Il driver passa il messaggio al server di rete (TTN v3 o ChirpStack v4), che lo manda quando
può: molti dispositivi ascoltano solo dopo aver parlato. Serve `dev_eui` solo per un
dispositivo mai sentito. CLI: `openedge gateways lorawan downlink 2 eui-0123456789abcdef 0102FF --port 2`.

---

## 15b. BACnet/IP (edifici: HVAC, quadri, antincendio via gateway)

Un gateway `BACNET_IP` è una rete BACnet/IP: il driver trova i dispositivi con Who-Is
(broadcast, indirizzi diretti in `discovery_targets`, o tramite BBMD con `bbmd_address`),
legge con ReadPropertyMultiple e, con `cov_enabled`, riceve i cambi di valore (COV).

**Allarmi nativi** (`alarms_enabled`, default sì): le notifiche di evento dei dispositivi e
GetEventInformation (ogni `alarm_poll_s`, default 30) diventano allarmi OpenEdge
(`BACNET_HIGH_LIMIT`, `BACNET_FAULT`…; severità dalla priorità BACnet: 0–63 critical,
64–127 warning, il resto info). La conferma data in OpenEdge (`POST /api/alarms/{id}/ack`,
i3X, `acknowledge_alarm`) viene inviata al dispositivo con AcknowledgeAlarm; una conferma data in
Desigo arriva in OpenEdge. Il rientro in normale chiude l'allarme. Perché il dispositivo invii le
notifiche, l'integratore aggiunge l'indirizzo del gateway OpenEdge nella recipient list della
Notification Class; senza, gli allarmi arrivano comunque dalla lettura periodica.

**Comandi** (spenti finché `writes_enabled: true`): `write_tag_value` scrive il present-value a
`write_priority` (8–16, default 10, sotto l'operatore manuale 8 di Desigo); il risultato legge
l'array di priorità e dice se una priorità più alta tiene il punto. `release_bacnet_command`
(`POST /api/tags/{id}/release`) libera lo slot; dove le scritture chiedono la firma elettronica la
chiede anche il rilascio, e lo fa una persona. Solo uscite e valori (AO AV BO BV MSO MSV…): mai
ingressi né antincendio (409).

Codice tag: `dispositivo/tipo:istanza[/proprietà]`, es. `1001/AI:3`, `1001/BV:7`,
`1001/MSV:2/state-text[2]`. Tipi brevi: AI AO AV BI BO BV MSI MSO MSV (o i nomi standard).

```
POST /api/gateways/{gw_id}/bacnet/discover        {"low":1000,"high":1999,"targets":["10.20.1.15"]}  (admin, 202)
GET  /api/gateways/{gw_id}/bacnet/devices         stato scansione + dispositivi trovati
GET  /api/gateways/{gw_id}/bacnet/devices/{dev}/objects?q=AHU   punti del dispositivo
GET  /api/gateways/{gw_id}/bacnet/alarms[?all=1]  allarmi dei dispositivi e stato della conferma nel dispositivo
POST /api/tags/{tag_id}/release                  rilascia il comando (permesso di scrittura)
POST /api/gateways/{gw_id}/bacnet/import          {"devices":[1001]} | {"points":[{"device":1001,"type":"AI","instance":3}]}  (admin)
```

L'import crea un tag per punto (alias = nome oggetto, tipo da categoria: analogico REAL,
binario BOOL, multistato DINT; unità da `units`), saltando quelli già presenti.
Qualità: `fault` → BAD, `out-of-service`/`overridden` → UNCERTAIN.

---

## 15c. Telecontrollo (IEC 60870-5-104, DNP3) e pacchetto Utility (docs/modules/UTILITY.md)

Driver core `IEC_104` (stazione controllata, due indirizzi ridondati) e
`DNP3` (outstation su TCP). Codici tag: IEC 104 `CA/IOA[:tipo][>IOA comando]`
(`1/1001:sp`, `1/1002:dp>5002`, `1/2001:me_nc`, `1/3001:it`, `1/6001:se_nc`),
DNP3 `gruppo/indice[:opzione][>uscita]` (`30/5`, `20/0`, `10/0:pulse`,
`40/1:float`, `1/0:trip_close>12/0`). Gli eventi conservano il tempo della
stazione (storico, namespace, spool). Comandi solo con `writes_enabled`
(altrimenti 409), select-before-operate di default.

```bash
curl -s -X POST "$OPENEDGE_URL/api/gateways/9/telecontrol/discover" -H "Authorization: Bearer $OPENEDGE_TOKEN" -H "X-Organization-ID: $OPENEDGE_ORG_ID"
curl -s "$OPENEDGE_URL/api/gateways/9/telecontrol/points" -H "Authorization: Bearer $OPENEDGE_TOKEN" -H "X-Organization-ID: $OPENEDGE_ORG_ID"
curl -s -X POST "$OPENEDGE_URL/api/gateways/9/telecontrol/import" -d '{"all":true}' -H "Content-Type: application/json" -H "Authorization: Bearer $OPENEDGE_TOKEN" -H "X-Organization-ID: $OPENEDGE_ORG_ID"
```

MCP: `interrogate_telecontrol_station` (chiede alla stazione tutta la sua
immagine), `list_telecontrol_points` (collegamento e punti che la stazione ha
mandato, con qualità, causa e tempo di origine), `import_telecontrol_points`.

Pacchetto Utility (moduli `grid`, `water`, `renewables`, attivi di default;
spenti → 403 `module_disabled`):

| | API | MCP |
|---|---|---|
| Siti remoti: stato di comunicazione, ultimo contatto, qualità, ritardo tempo di origine/arrivo, coda store-and-forward | `GET /api/utility/sites` | `list_remote_sites` |
| Distretti idrici, bilancio, portata minima notturna (allarme `mnf_leak` nel workflow ISA-18.2), efficienza pompe kWh/m³ | `/api/utility/water/districts…`, `/api/utility/water/pump-efficiency` | `list_water_districts`, `create_water_district`, `get_water_balance`, `list_night_flows`, `evaluate_night_flow`, `create_pump_efficiency_tag` |
| Impianti FV: Performance Ratio IEC 61724, produzione specifica, disponibilità; sezione di report `pv_performance` | `/api/utility/pv/plants…/performance` | `list_pv_plants`, `create_pv_plant`, `get_pv_performance` |
| SunSpec su Modbus: catena dei modelli a 40000, import con fattori di scala | `POST /api/gateways/:id/sunspec/discover`, `GET …/sunspec`, `POST …/sunspec/import` | `discover_sunspec`, `list_sunspec_models`, `import_sunspec_points` |

CLI: `openedge utility sites|water|pv|sunspec`,
`openedge gateways telecontrol interrogate|points|import`. Nei sinottici:
simboli unifilari IEC 60617 (interruttore, sezionatore, trasformatore,
sbarra, linea, misura) colorati per stato (in tensione, fuori tensione,
sconosciuto).

## 15c. OpenEdge come server BACnet/IP e OPC UA (docs/modules/PROTOCOL_SERVERS.md)

Il contrario del driver: un altro supervisore o BMS legge (e, se permesso,
comanda) i punti di OpenEdge. Servizio `protocol-server` nel profilo compose
`servers`; per ogni organizzazione tutto spento finché un admin non lo accende,
scritture spente anche a server acceso. Ogni scrittura da un client passa dal
percorso della piattaforma (gateway, scalatura, firma, interblocchi, audit
`bacnet-server:org-N` / `opcua-server:org-N`).

```
GET  /api/protocol-servers/status        # girano? client, sessioni, ultime richieste
GET  /api/protocol-servers/settings
PUT  /api/protocol-servers/settings      # admin: accendere BACnet/OPC UA, porte, istanza, scritture
GET  /api/protocol-servers/points
POST /api/protocol-servers/points/generate   # proposta dai metadati (tipo, scrivibile, percorso UNS)
PUT  /api/protocol-servers/points        # admin
GET|POST /api/protocol-servers/users     # admin: utenti dell'endpoint OPC UA
GET  /api/protocol-servers/certificates  # admin: certificati dei client (in attesa / fidati)
PUT  /api/protocol-servers/certificates/{thumbprint}
```

CLI: `openedge protocol-servers status|settings|points`. MCP (sola lettura):
`get_protocol_servers_status`, `list_protocol_server_points`. Accendere i server,
permettere le scritture, utenti e certificati restano a un amministratore:
l'agente non lo fa.

- BACnet: Who-Is/I-Am, ReadProperty(Multiple), WriteProperty con priorità e
  rilascio, SubscribeCOV. Nessuna autenticazione nel protocollo: rete separata.
- OPC UA: Basic256Sha256 Sign & Encrypt (None solo in laboratorio), utenti
  dell'endpoint (non sono utenti OpenEdge), certificato del client da accettare
  al primo collegamento, `Objects › OpenEdge › sito › area › linea › macchina ›
  misura`, sottoscrizioni. Niente HistoryRead.

---

## 15d. Interblocchi e sequenze (docs/modules/SEQUENCES.md)

Modulo `sequences`. **Non è un sistema di sicurezza**: è supervisione, agisce
attraverso le scritture della piattaforma.

- Un **interblocco** protegge un tag comandabile: i permissivi devono essere
  tutti veri perché passi una scrittura diversa dal valore sicuro (altrimenti
  409 `interlock_blocked`, con le condizioni false); uno scatto scrive il
  valore sicuro e apre un allarme, e con la ritenuta resta finché un operatore
  non fa reset.
- Una **sequenza** è un elenco di passi (scritture, ritardi, attese di una
  condizione, conferme dell'operatore) che avvia o ferma un impianto.

```
GET  /api/interlocks                    # stato: healthy, tripped, latched; condizioni; bypass in corso
GET  /api/interlocks/{id}               # condizioni valutate adesso, registro
GET  /api/sequences                     # passi, esecuzioni in corso, ultima esecuzione
POST /api/sequences/{id}/start          # permesso di scrivere i tag
POST /api/sequences/{id}/abort
```

MCP: `list_interlocks`, `get_interlock`, `list_sequences`, `get_sequence_run`,
`send_sequence_command` (avvia o interrompe: comanda l'impianto, chiedere
conferma alla persona). Reset e bypass di un interblocco sono dell'operatore:
l'agente non li fa. CLI: `openedge interlocks list|show|events|reset|bypass|unbypass`,
`openedge sequences list|show|start|abort|hold|resume|confirm|run|runs`.

---

## 16. Fleet Management (OTA)

### Stato fleet (global admin)

```
GET /api/fleet/status
```

Risposta:
```json
[
  {
    "org_id": 1,
    "org_name": "Acme SpA",
    "online": true,
    "last_ping": "2026-06-20T10:00:00Z",
    "version": "v2.0.0",
    "gateway_count": 5
  }
]
```

### Restart edge di un'org (admin)

```
POST /api/organizations/{org_id}/edge-restart
```

Pubblica `sys/restart/{org_id}` via MQTT → il driver-manager riavvia tutti i driver.

### OTA update edge (admin)

```
POST /api/organizations/{org_id}/edge-update
{"version": "v2.1.0", "image": "ghcr.io/inferis995/openedge-driver-manager:v2.1.0"}
```

Pubblica `sys/update/{org_id}` → il driver-manager fa `docker pull` + `docker restart`.

---

## 17. SSO / OpenID Connect (docs/modules/SSO.md)

Un provider OpenID Connect per organizzazione (Keycloak, Microsoft Entra ID,
Google Workspace, Okta, Authentik, Auth0): discovery, PKCE, state e nonce, ID
token verificato sulle chiavi del provider. Gruppi → ruoli (`admin`, `assessor`,
`user`) a ogni accesso; domini e-mail ammessi (un dominio appartiene a una sola
organizzazione); "solo SSO" toglie la password agli utenti dell'organizzazione,
mai all'amministratore globale.

### Accesso

```
GET /api/auth/sso/oidc/login?email=mario@azienda.it   # oppure ?org=<codice organizzazione>
GET /api/auth/sso/oidc/callback                        # redirect URI da registrare sul provider
GET /api/auth/sso-logout                               # URL di logout del provider (sessione SSO)
```

Errori: il browser torna a `/login#sso_error=<codice>`; i dettagli tecnici solo
nell'audit (`sso_login`) e nei log.

### Configurazione (admin dell'organizzazione)

```
GET    /api/organizations/{id}/sso
PUT    /api/organizations/{id}/sso        # {"issuer_url":"https://kc.azienda.it/realms/fabbrica","client_id":"openedge",
                                          #  "client_secret":"...","allowed_domains":["azienda.it"],"groups_claim":"realm_access.roles",
                                          #  "role_mappings":[{"group":"oe-admin","role":"admin"}],"default_role":"user",
                                          #  "auto_provision":true,"sso_required":false,"enabled":true}
POST   /api/organizations/{id}/sso/test   # prova la discovery dell'issuer
DELETE /api/organizations/{id}/sso
```

Il segreto richiede `ENCRYPTION_KEY`, è salvato cifrato e non viene mai
restituito (`has_client_secret`). Dalla 4.0 le vecchie API `/api/organizations/{id}/sso-providers` non
esistono più; le configurazioni Google/Azure sono state migrate (stesso redirect URI, es. `/api/auth/sso/google/callback`).

---

## 18. RBAC Granulare

Permessi aggiuntivi rispetto ai ruoli base (admin/user):

| Flag | Significato |
|------|-------------|
| `can_write_tags` | Può scrivere valori sui tag |
| `can_ack_alarms` | Può acknowledger gli allarmi |
| `can_export_data` | Può esportare lo storico (CSV, Excel), gli allarmi e l'OEE |
| `can_manage_recipes` | Può gestire ricette |
| `can_manage_shifts` | Può gestire turni |
| `can_view_audit` | Può vedere l'audit log |
| `can_download_installer` | Può scaricare l'edge installer |

### Leggi permessi utente

```
GET /api/users/{user_id}/permissions
```

### Aggiorna permessi (admin)

```
PUT /api/users/{user_id}/permissions
{
  "can_write_tags": true,
  "can_ack_alarms": true,
  "can_export_data": false
}
```

### Account limitati ad alcuni siti o aree

`site_ids` e `area_ids` di un utente limitano tutto ciò che fa, anche attraverso
CLI, i3X e MCP: riceve solo i tag, i valori, gli allarmi e i sinottici della sua
parte. Se le risposte sembrano incomplete può essere questo. Un oggetto di altre
aree risponde 404; ciò che riguarda l'organizzazione intera (utenti, rapporti,
regole, inventario) o tocca anche altre aree risponde 403 con `"code":
"plant_scope"`: dire all'utente che il suo account non arriva lì, non che i dati
mancano, e non cercare un'altra strada. I documenti dell'organizzazione (ordini,
manutenzione, qualità, turni, registri) restano visibili a tutti.

---

## 18b. Moduli (core e pacchetti verticali)

Il core è sempre attivo; i pacchetti verticali — Produzione (`oee`,
`shifts`, `recipes`, `maintenance`, `kpis`), Edifici/BMS (`equipment`,
`schedules`), Analisi avanzata (`forecast`), Sicurezza OT e NIS2 (`assessment`, `ot_assets`, `ot_zones`, `nis2_incidents`, `nis2_registers`, `siem_export`) — si accendono per organizzazione
(global admin). Una chiamata, un comando o un tool di un modulo spento
risponde 403 con `"code": "module_disabled"`: dire all'utente che il modulo è
spento per la sua organizzazione, non che non ci sono dati.

```bash
GET /api/modules/catalog                       # pacchetti e moduli, nomi it/en, dipendenze
GET /api/organizations/{id}/modules            # stato per organizzazione
PUT /api/organizations/{id}/modules            # {"enable":["oee"],"disable":["schedules"]} (global admin)
```

Tool MCP: `list_module_catalog`, `get_org_modules`, `set_org_modules`.
CLI: `openedge modules catalog`, `openedge orgs modules <id> [--enable|--disable chiavi] [--apply]`.
Dettagli in `docs/reference/MODULES.md`.

## 19. OpenEdge CLI

Il CLI `openedge` è il modo più diretto per interagire con la piattaforma da terminale o da script.

### Installazione

```bash
# Build da sorgente
make build-cli          # → bin/openedge
make install-cli        # → /usr/local/bin/openedge (richiede sudo)

# Oppure scarica il binario pre-compilato
curl -sL https://github.com/inferis995/openedge/releases/latest/download/openedge-linux-amd64 \
  -o /usr/local/bin/openedge && chmod +x /usr/local/bin/openedge
```

### Login

```bash
openedge login --url https://app.yourdomain.com
# → richiede username e password, salva il token in ~/.openedge/config.json
```

### Comandi principali

```bash
# Organizzazioni
openedge orgs list
openedge orgs get 1
openedge orgs invite 1 --email user@example.com [--role admin]

# Gateway
openedge gateways list [--area 7] [--driver S7]   # stato e tag buoni
openedge gateways get 2
openedge gateways diagnostics 2                   # che cosa dice il driver, tag con problemi
openedge gateways test 2                          # il server prova a raggiungere il dispositivo
# creare, cambiare, copiare, accendere e spegnere gateway: skill openedge-ops
openedge gateways browse 5 [ns=2;s=Linea1]        # nodi di un server OPC UA
openedge gateways lorawan 2                       # dispositivi LoRaWAN sentiti
openedge gateways bacnet scan 7 --wait            # scansiona la rete BACnet
openedge gateways bacnet devices 7 [1001] [--filter AHU]
openedge gateways bacnet import 7 --device 1001 [--point 1002/AI:3]
openedge gateways bacnet alarms 7 [--all]
openedge tags release 42                          # rilascia un comando BACnet

# Tag
openedge tags list [--gateway 2] [--driver S7] [-q portata] [--forced] [--historized] [--with-alarms] [--in-alarm] [--limit 100 --offset 100]
openedge tags get temperatura                     # valore adesso e configurazione; per nome, numero o percorso ("Sede / Reparto / plc1 / temperatura")
openedge tags values 42 43                        # o --gateway 2, --not-good
openedge tags write 43 1                          # codici di uscita: 0 confermato, 3 senza conferma, 4 non scritto, 1 altro errore
openedge tags force 42 21.5 --minutes 120 --reason "sonda in taratura"
openedge tags unforce 42
openedge tags usage 42                            # chi lo usa
openedge tags revisions 42                        # chi lo ha cambiato
openedge tags alarms 42
# creare, cambiare, cancellare, esportare e importare tag: skill openedge-ops

# Storico (§5)
openedge history query temperatura --start today --interval 1h --functions average,max,percent_good
openedge history query analisi_8h --start now-7d                      # le letture come sono state salvate
openedge history stats temperatura --start yesterday --end today --above 70
openedge history export temperatura livello --start yesterday --end today --lang it -o ieri.csv
openedge history range analisi_8h                                     # prima e ultima lettura
openedge history events --start now-7d                                # gateway collegati e no
openedge history notes add "Cambiato il filtro" --tag temperatura --at "2026-12-24 08:30"
openedge history storage list --gateway 1                             # modo, banda morta, letture al giorno, ultima lettura
openedge history storage set temperatura --mode change --deadband 0.2 # (admin)
openedge trends save "Forno 1" temperatura livello --range 8h --live
openedge trends list
openedge trends data "Forno 1"                                        # i valori delle penne della vista
openedge trends rename "Forno 1" "Forno A"
openedge settings history-retention                                   # giorni conservati (admin globale)
openedge settings history-max-interval                                # ogni quanto si salva un valore fermo (admin globale)

# Allarmi
openedge alarms list [--active] [--severity critical]
openedge alarms ack 45

# Fleet
openedge fleet status
openedge fleet restart 1
openedge fleet update 1 --version v2.1.0

# AI-Ops
openedge aiops summary [--hours 24]
openedge aiops anomalies --tag 42
openedge aiops digest

# Previsioni
openedge forecast list [--status ok] [--site Sorical]
openedge forecast show --tag 42
openedge forecast refresh --tag 42
openedge forecast settings --scope site --id 3                  # legge
openedge forecast settings --scope org --id 1 --horizon 48      # cambia (admin)
openedge forecast settings --scope tag --id 42 --kind degradation
openedge forecast settings --scope gateway --id 7 --enabled inherit
openedge forecast settings --scope site --id 3 --clear
openedge forecast setup                                         # cosa c'è e cosa manca, con il comando per ognuno
openedge forecast production [--site Sorical]                   # OEE a fine turno, totali turno/giorno/mese
openedge forecast upcoming                                      # cosa è in arrivo: ordini, manutenzioni, ricambi, energia
openedge forecast ask --tag 42                                  # cosa si può chiedere di questo tag
openedge forecast ask --tag 42 --reach 10                       # quando arriva a 10?
openedge forecast ask --meter 3 --cost --limit 2000             # la bolletta del mese supera 2.000?
openedge forecast ask --meter 3 --from 2027-01-01 --to 2027-03-31   # quanto in un periodo, anche futuro
openedge forecast ask --tag 42 --reach 10 --save --name "Ordinare il sale" --notify --notify-days 5
openedge forecast questions list
openedge forecast questions update --id 7 --reach 15            # solo i campi dati; un limite che cambia unità viene tolto, e lo dice
openedge forecast questions delete --id 7
openedge shifts list
openedge shifts create --name Mattino --start 06:00 --end 14:00 --days 1,2,3,4,5
openedge shifts update --id 4 --end 13:30                       # solo i campi dati
openedge maintenance create --title "Revisione pompe" --start "2026-11-03 08:00" --end "2026-11-03 12:00"
openedge oee-profiles create --name "Linea 1" --run-tag 119 --produced-tag 120 --good-tag 121 --target-pph 600
openedge oee-profiles update --id 2 --target-oee 80
openedge forecast machines list                                 # salute 0–100 di ogni macchina
openedge forecast machines show --id 4
openedge forecast machines create --name "Compressore 3" --tags 120,121,122 --state-tag 119   # admin
openedge forecast machines update --id 4 --state-tag 0          # toglie il tag di marcia
openedge forecast machines from-gateways                        # una macchina per gateway (admin)

# Health / diagnostics
openedge health
openedge diagnostics
openedge api-keys list           # chiavi delle macchine (calendari, centrali, scatole edge): cosa aprono, scadenza, ultimo uso
openedge api-keys create "Calendario sale" --scope occupancy --expires 365d   # la chiave è mostrata solo ora
openedge api-keys revoke <id>    # la ferma subito, per sempre
openedge system problems         # cosa il server trova rotto in sé stesso (amministratore globale, anche i seguenti)
openedge system backups          # programma, ultimi esiti, prossima copia; --files elenca i file
openedge system backup-now       # fa partire una copia
openedge system schema           # aggiornamenti del database: esito, istruzioni fallite, lavori in background
openedge system notifications    # consegne di ogni canale: in coda, inviate, fallite, ultimo errore
```

### Flag globali

| Flag | Env var | Descrizione |
|------|---------|-------------|
| `--url` | `OPENEDGE_URL` | URL della piattaforma |
| `--token` | `OPENEDGE_TOKEN` | JWT token (override config file) |
| `--org` | `OPENEDGE_ORG_ID` | Organization ID |
| `--json` | — | Output JSON grezzo invece di tabella |
| `--insecure` | `OPENEDGE_INSECURE=true` | Non controlla il certificato TLS (on-prem con certificato proprio) |

**Precedenza**: flag → variabili d'ambiente → `~/.openedge/config.json`.

Gli errori vanno su stderr, una volta sola; il codice di uscita è 0 se tutto è
andato bene, 1 per un errore di OpenEdge o di rete, 2 per un comando scritto
male. Con `--json` l'uscita è la risposta dell'API, intatta: per uno script è
la forma giusta.

---

## 20. MCP Server per AI Agent Integration

Il comando `openedge mcp` avvia un server MCP (Model Context Protocol) — su
stdio per un agente locale (Claude Code, Cursor), o su HTTP con `--http` per un
client remoto. Gli stessi 378 tool su entrambi i trasporti.

Per default (code mode) il server offre solo due tool,
`search` ed `execute`, invece di uno per operazione: l'agente cerca le operazioni che gli
servono e le chiama da uno script JavaScript (`openedge.call(nome, args)`),
che filtra i dati sul server. Pesa circa 650 token invece di 55.000.
`execute` è in sola lettura, salvo `--code-allow-writes`. Con `--mode tools`
(o `OPENEDGE_MCP_MODE=tools`) ci sono i 378 tool, uno per operazione.
Dettagli in `docs/reference/MCP.md`.

### Configurazione in Claude Code

```json
// ~/.claude/settings.json
{
  "mcpServers": {
    "openedge": {
      "command": "openedge",
      "args": ["mcp"],
      "env": {
        "OPENEDGE_URL": "https://app.yourdomain.com",
        "OPENEDGE_TOKEN": "eyJ...",
        "OPENEDGE_ORG_ID": "1"
      }
    }
  }
}
```

Dopo la configurazione, Claude Code vede i due tool del code mode (`search`, `execute`) e 5 prompt guidati
(`daily-digest`, `offline-triage`, `forecast-review`, `forecast-setup`, `commission-gateway`).
Con `"args": ["mcp", "--mode", "tools"]` vede invece i 378 tool nativi. I nomi qui sotto valgono in
entrambi i casi: in code mode si chiamano da `execute` con `openedge.call(nome, argomenti)`.

Uno script per `execute`: i tag di un gateway che nell'ultima ora sono stati
noti per meno del 95 % del tempo.

```js
const stored = openedge.call('get_storage_settings', {gateway_id: 1}).tags.filter(t => t.historize);
const hour = openedge.call('analyze_history', {tags: stored.slice(0, 50).map(t => t.tag_id), start: 'now-1h'});
return hour.tags.filter(t => t.percent_good < 95).map(t => [t.name, t.percent_good]);
```

I tool che **leggono** hanno `readOnlyHint`: il client può usarli senza
chiedere. Gli altri agiscono sull'impianto o lo **costruiscono**: gerarchia,
gateway con il loro driver, tag, tipi definiti dall'utente e pagine sinottiche.
Un agente può quindi mettere in servizio una linea da zero — sito, area,
gateway Modbus, tipo «Motore», dieci istanze, pagina sinottica — senza toccare
l'interfaccia.

| Tool MCP | Equivalente REST |
|----------|-----------------|
| `list_organizations` | GET /api/organizations |
| `list_gateways` | GET /api/gateways (stato e tag buoni) |
| `get_gateway` | GET /api/gateways/{id} + /diagnostics (connessione, problemi dei tag con il motivo) |
| `test_gateway` | POST /api/gateways/{id}/test |
| `list_tags` | GET /api/tags (`search`, `gateway_id`, `area_id`, `driver_type`, `forced`, `in_alarm`...; `total` e una pagina di `tags`) |
| `get_tag` | GET /api/tags/{id} + valore (`include`: usage, revisions, alarms) |
| `get_tag_values` | GET /api/tags/shadows (`tag_ids` o filtri, `not_good`; valore, unità, qualità, motivo) |
| `write_tag_value` | POST /api/tags/{id}/write (risponde che cosa ha fatto il dispositivo) |
| `force_tag_value` | PUT / DELETE /api/tags/{id}/force (`lift: true` la toglie) |
| `list_active_alarms` | GET /api/alarms/active |
| `acknowledge_alarm` | POST /api/alarms/{id}/ack |
| `list_alarms_by_state` | GET /api/alarms/console |
| `get_alarm_details` | GET /api/alarms/{id} |
| `acknowledge_alarms` | POST /api/alarms/ack |
| `shelve_alarms` | POST /api/alarms/shelve |
| `unshelve_alarms` | POST /api/alarms/unshelve |
| `get_alarm_kpis` | GET /api/alarms/kpi |
| `get_oncall_now` | GET /api/alarms/oncall/now |
| `get_fleet_status` | GET /api/fleet/status |
| `fleet_restart` | POST /api/organizations/{id}/edge-restart |
| `list_lorawan_devices` | GET /api/gateways/{id}/lorawan/devices |
| `import_lorawan_tags` | POST /api/gateways/{id}/lorawan/devices/import |
| `send_lorawan_downlink` | POST /api/gateways/{id}/lorawan/downlink |
| `scan_bacnet_network` | POST /api/gateways/{id}/bacnet/discover |
| `list_bacnet_devices` | GET /api/gateways/{id}/bacnet/devices[/{dev}/objects] |
| `import_bacnet_points` | POST /api/gateways/{id}/bacnet/import |
| `list_bacnet_alarms` | GET /api/gateways/{id}/bacnet/alarms |
| `release_bacnet_command` | POST /api/tags/{id}/release |
| `scan_mbus_network` | POST /api/gateways/{id}/mbus/discover (indirizzi primari low-high e/o ricerca secondaria) |
| `list_mbus_meters` | GET /api/gateways/{id}/mbus/meters (contatori, record con valore e unità, stato scansione) |
| `import_mbus_points` | POST /api/gateways/{id}/mbus/import (meters: valori attuali; points: {address, record, name}) |
| `scan_snmp_agent` | POST /api/gateways/{id}/snmp/discover (presets system, interfaces, ups, entity_sensor; roots: OID) |
| `list_snmp_objects` | GET /api/gateways/{id}/snmp/objects (oggetti trovati, nome, valore, codice tag con fattore, unità) |
| `import_snmp_points` | POST /api/gateways/{id}/snmp/import (presets: valori utili; points: {oid, name, data_type, factor, unit}) |
| `list_snmp_traps` | GET /api/gateways/{id}/snmp/traps (trap e inform ricevuti, allarme attivato o rientrato) |
| `upload_enip_tags` | POST /api/gateways/{id}/enip/discover (identità e lista tag del controllore Logix) |
| `list_enip_tags` | GET /api/gateways/{id}/enip/tags (tag, tipi, membri UDT, percorsi leggibili) |
| `import_enip_tags` | POST /api/gateways/{id}/enip/import (tags: nomi; points: {code, name, data_type}) |
| `list_wmbus_meters` | GET /api/gateways/{id}/wmbus/meters (contatori sentiti, RSSI, cifratura, record) |
| `set_wmbus_key` | PUT/DELETE /api/gateways/{id}/wmbus/meters/{meter}/key (chiave AES-128, conservata cifrata; 409 senza ENCRYPTION_KEY) |
| `import_wmbus_points` | POST /api/gateways/{id}/wmbus/import (meters: valori attuali; points: {meter, record, name}) |
| `import_knx_group_addresses` | POST /api/gateways/{id}/knx/import (`ets`: il testo dell'export ETS, CSV o XML, o punti {address, dpt, name, write_address}; preview) |
| `list_knx_bus` | GET /api/gateways/{id}/knx/seen (monitor del bus: indirizzi visti, ultimo valore grezzo, mittente, tag) |
| `list_bacnet_trendlogs` | GET /api/gateways/{id}/bacnet/trendlogs (trend log dei controllori, tag che riempiono, ultimo recupero dopo un'interruzione) |
| `list_bacnet_schedules` | GET /api/gateways/{id}/bacnet/devices/{dev}/schedules (settimana, eccezioni, calendari; refresh rilegge dal controllore) |
| `set_bacnet_schedule` | PUT .../schedules/{schedule\|calendar}/{instance} (comando: permesso di scrittura, writes_enabled, audit) |
| `list_equipment_templates` | GET /api/equipment/templates (UTA, chiller, pompa, quadro, zona antincendio, gruppo elettrogeno) |
| `match_equipment` | POST /api/equipment/match (quale tag fa quale ruolo, dai nomi Desigo/IT/EN, unità e tipo) |
| `create_equipment_synoptic` | POST /api/equipment/synoptic (sinottico dell'impianto con simboli da edificio) |
| `get_aiops_summary` | GET /api/aiops/summary |
| `detect_anomalies` | GET /api/aiops/anomalies |
| `get_alarm_digest` | GET /api/aiops/alarms/digest |
| `check_health` | GET /health + /ready |
| `get_server_state` (amministratore globale; `what`: problems, backups, backup_files, schema, notifications) | GET /api/system/problems, /backup/status, /backup/catalog, /schema, /notifications/status |
| `run_backup` (amministratore globale; parte e risponde subito, si segue con `get_server_state what=backups`) | POST /api/system/backup/run?async=1 |
| `list_api_keys` (chiavi delle macchine: permessi, scadenza, ultimo uso; mai la chiave) | GET /api/organizations/:id/api-keys |
| `delete_api_key` (revoca immediata; prima guarda `last_used_at`. Creare una chiave resta a una persona) | DELETE /api/organizations/:id/api-keys/:key_id |

**Storico e trend** (§5). I tag si indicano per numero, nome o percorso. Le
risposte hanno la qualità in parole (`good`, `uncertain`, `bad`), gli orari ISO
con il fuso, e una dimensione limitata: quando qualcosa è stato accorciato lo
dicono (`note`) e dicono come avere il resto. Mai calcolare a mano ciò che
`functions` o `analyze_history` calcolano nel tempo.

| Tool MCP | Equivalente REST |
|----------|-----------------|
| `query_history` | GET /api/history/query |
| `analyze_history` (soglie con `above`, `below`) | GET /api/history/analysis |
| `export_history` (CSV piccolo come testo; per i grandi dice come scaricarlo) | GET /api/history/export |
| `get_history_range` | GET /api/history/range |
| `list_history_events` | GET /api/history/events |
| `list_trend_notes` / `save_trend_note` / `delete_trend_note` | GET / POST /api/history/notes, PUT / DELETE /api/history/notes/{id} |
| `get_storage_settings` | GET /api/history/storage |
| `set_storage_settings` (admin; `historize: false` solo dopo aver chiesto) | PUT /api/history/storage |
| `set_history_max_interval` (admin globale: ogni quanto si salva un valore fermo, per tutti i tag che non hanno un `max_interval_s`) | PUT /api/system/settings |
| `list_trend_views` / `get_trend_view` / `save_trend_view` (con `view` cambia il nome di una che c'è) / `delete_trend_view` | GET / POST /api/trend-views, DELETE /api/trend-views/{id} |
| `get_trend_data` (i valori delle penne di una vista nel suo periodo) | GET /api/trend-views + /api/history/query |

**Tag calcolati e regole** (docs/modules/CALCULATED_TAGS.md) — un tag calcolato è
un'espressione sui tag dell'organizzazione (per alias, `t42` o
`tag("Nome con spazi")`; finestre `integral(potenza, "15m")` in valore·ore,
`avg/min/max/delta(tag, "1h")`, `counter_delta(contatore, "1h"[, max])`;
`good(tag)`, `quality(tag)`, `age(tag)`), pubblicato sul suo topic UNS e
storicizzato come ogni tag. Una regola è una condizione con durata (`for_ms`),
isteresi (`clear_condition`) e azioni (`alarm`, `write`, `notify`, `webhook`).
Provare sempre l'espressione con `test_expression` / `test_rule` prima di
salvarla; un ciclo di dipendenze è rifiutato (400 `dependency_cycle`).

| Tool MCP | Equivalente REST |
|----------|-----------------|
| `list_calculated_tags` | GET /api/calculated-tags |
| `create_calculated_tag` / `update_calculated_tag` / `delete_calculated_tag` | POST /api/calculated-tags, PUT / DELETE /api/calculated-tags/{id} |
| `test_expression` | POST /api/calculated-tags/test |
| `get_calculated_dependencies` | GET /api/calculated-tags/dependencies |
| `list_rules` | GET /api/rules |
| `create_rule` / `update_rule` / `delete_rule` | POST /api/rules, PUT / DELETE /api/rules/{id} |
| `test_rule` | POST /api/rules/test |
| `get_rule_events` | GET /api/rules/{id}/events |

**Previsioni** — dove vanno i tag:

| Tool MCP | Equivalente REST |
|----------|-----------------|
| `get_forecast_overview` (filtri `status`, `site`) | GET /api/forecast/overview |
| `get_tag_forecast` | GET /api/tags/{id}/forecast |
| `refresh_tag_forecast` | POST /api/tags/{id}/forecast/refresh |
| `get_forecast_settings` | GET /api/forecast/profiles |
| `set_forecast_settings` (cambia solo i campi dati; `inherit`, `clear`) | PUT /api/forecast/profiles |
| `get_forecast_setup` (passi fatto / da fare / facoltativo, con il tool per ognuno) | più GET |
| `get_production_forecast` (filtro `site`) | GET /api/forecast/oee + periods di /api/forecast/overview |
| `get_upcoming_predictions` (filtro `source`) | GET /api/forecast/upcoming |
| `get_forecast_suggestions` (`tag_id` o `meter_id`) | GET /api/forecast/questions/suggestions |
| `preview_forecast_question` (risponde senza salvare; `kind` si può omettere) | GET /api/forecast/questions/preview |
| `list_forecast_questions` | GET /api/forecast/questions |
| `save_forecast_question` (senza `question_id` salva; con, cambia solo i campi dati; `note` = limite tolto) | POST /api/forecast/questions, PUT /api/forecast/questions/{id} |
| `delete_forecast_question` | DELETE /api/forecast/questions/{id} |
| `list_machines` | GET /api/forecast/assets |
| `get_machine` | GET /api/forecast/assets/{id} |
| `save_machine` (senza `machine_id` crea; con, cambia solo i campi dati) | POST /api/forecast/assets, PUT /api/forecast/assets/{id} |
| `delete_machine` | DELETE /api/forecast/assets/{id} |
| `create_machines_from_gateways` | POST /api/forecast/assets/from-gateways |

Prompt guidati: `forecast-review` (cosa è in arrivo, tag che usciranno dalle soglie, tag in degrado),
`forecast-setup` (configura passo per passo, chiede conferma prima di scrivere).

**OEE e perdite**. Il periodo è sempre inviato: senza `from`/`to`
le ultime 24 ore. Una data senza ora è la mezzanotte dell'impianto, quindi esclude quel
giorno (per includere il 10 novembre: `to=2026-11-11`).

| Tool MCP | Equivalente REST |
|----------|-----------------|
| `get_oee_history` (`profile_id` facoltativo: senza = intero stabilimento; `bucket` hour/day/shift) | GET /api/oee/history-v2 |
| `get_oee_by_shift` (`profile_id` facoltativo) | GET /api/oee/by-shift |
| `get_loss_tree` (`profile_id` obbligatorio) | GET /api/oee/loss-tree |
| `get_oee_reliability` (`profile_id` obbligatorio: MTBF, MTTR) | GET /api/oee/profiles/{id}/reliability |
| `recompute_oee_history` (admin: rifà lo storico da `from` a `to`, al massimo 31 giorni per volta, dopo una correzione al profilo, ai turni o ai fermi) | POST /api/oee/recompute |

**Calendario dell'impianto** — turni, manutenzioni, profili OEE (letti dalle
previsioni e dalla pagina OEE). `save_*` senza `id` crea, con `id` cambia solo
i campi dati (il resto resta com'è):

| Tool MCP | Equivalente REST |
|----------|-----------------|
| `list_shifts` / `save_shifts` / `delete_shifts` | /api/shifts (`name`, `start_time`/`end_time` HH:MM, `weekdays` 0=dom…6=sab, `active`) |
| `list_maintenance` / `save_maintenance` / `delete_maintenance` | /api/maintenance (`title`, `start_at`/`end_at` RFC3339 o "2026-11-03 08:00", `reason`) |
| `list_oee_profiles` / `save_oee_profiles` / `delete_oee_profiles` | /api/oee/profiles (`run_time_tag_id`, `produced_tag_id`, `good_tag_id`, `target_pieces_per_hour`, `target_oee`) |

**Configurare le previsioni da zero** (agente o CLI), sempre chiedendo conferma
prima di scrivere: `get_forecast_setup` → `create_machines_from_gateways` →
`save_machine` con `state_tag_id` dove una macchina si ferma → `save_shifts` →
`save_maintenance` (facoltativo) → `save_oee_profiles` dove si contano pezzi →
`set_forecast_settings` per orizzonte/storico di un sito → `get_forecast_setup`.
Orari e tag si chiedono all'utente, non si inventano.

**Provisioning** — costruire l'impianto:

| Tool MCP | Equivalente REST |
|----------|-----------------|
| `list_sites` / `create_site` | GET / POST /api/sites |
| `list_areas` / `create_area` | GET / POST /api/areas |
| `create_gateway` / `update_gateway` | POST /api/gateways, PUT /api/gateways/{id} (di `connection_config` si dà solo quello che cambia; `null` toglie una chiave; un altro `area_id` sposta il gateway) |
| `copy_gateway` | POST /api/gateways/{id}/copy (una macchina uguale: connessione, tag e allarmi; si dice solo che cosa cambia) |
| `delete_gateway` | DELETE /api/gateways/{id} (con tutti i suoi tag e lo storico: `force` se ne ha) |
| `browse_opcua_nodes` / `get_opcua_certificate` | POST /api/gateways/{id}/browse, GET /api/gateways/{id}/opcua-certificate |
| `create_tag` | POST /api/tags |
| `update_tags` | PUT /api/tags/{id} o /api/tags/bulk (`tag_ids`, `set`: tutti o nessuno; `rev` per uno solo) |
| `restore_tag_revision` | POST /api/tags/{id}/revisions/{rev}/restore |
| `delete_tags` | POST /api/tags/bulk-delete (lascia i tag in uso e dice da chi, `force` li cancella; quelli sotto blocco legale restano) |
| `get_tag_sheet` / `import_tags` | GET /api/tags/export, POST /api/tags/import/file (molti tag insieme: anteprima, poi `apply`) |
| `set_tag_alarms` | PUT /api/tags/{id}/alarms |
| `import_html_widget` | POST /api/synoptics (pagina widget HTML; binding `{prop, tag_id, writable}`: `writable` rende la proprietà comandabile con `cwidget.write`, sempre con conferma dell'operatore; API della pagina in docs/modules/HTML_WIDGETS.md) |

**Sinottici** — pagine SCADA:

| Tool MCP | Equivalente REST |
|----------|-----------------|
| `list_synoptics` / `get_synoptic` | GET /api/synoptics[/{id}] |
| `create_synoptic` | POST /api/synoptics |
| `update_synoptic` | PUT /api/synoptics/{id} |
| `delete_synoptic` | DELETE /api/synoptics/{id} |

### Protocollo

- JSON-RPC 2.0, su **stdio** (default) o su **HTTP** (`--http`)
- stdio: un messaggio JSON per riga (accetta in entrata anche il framing
  `Content-Length`). Log su stderr, risposte su stdout.
- Versioni del protocollo: `2026-07-28`, `2025-11-25`, `2025-06-18`,
  `2025-03-26`, `2024-11-05`

### Server MCP remoto (`--http`)

Su stdio il server è un processo locale e prende l'identità di chi lo ha
avviato: un token, letto una volta dall'ambiente. Su HTTP il server è
condiviso e **l'identità arriva con ogni richiesta** — il bearer token del
chiamante costruisce il client verso il core API, quindi org scoping e
permessi continuano a valere per ciascun chiamante.

```bash
openedge mcp --http 127.0.0.1:9090 --url https://app.yourdomain.com

# Token statico (Claude Code, Cursor, uno script):
claude mcp add --transport http openedge http://127.0.0.1:9090/mcp \
  --header "Authorization: Bearer eyJ..."
```

Con OAuth, invece di incollare un token:

```bash
openedge mcp --http 0.0.0.0:9090 \
  --url https://app.yourdomain.com \
  --auth-server https://app.yourdomain.com \
  --public-url https://mcp.yourdomain.com
```

| Endpoint | Cosa fa |
|----------|---------|
| `POST /mcp` | Le chiamate JSON-RPC. 401 senza bearer, 202 per le notifiche |
| `GET /mcp` | 405 — questo server non apre stream lato server |
| `DELETE /mcp` | 204 — non ci sono sessioni da chiudere |
| `GET /healthz` | Liveness |
| `GET /.well-known/oauth-protected-resource` | RFC 9728, solo con `--auth-server` |

Dettagli che contano:

- Un 401 dal core API (token scaduto) diventa un **401 dell'endpoint MCP** con
  `WWW-Authenticate`, così il client rinnova invece di ritentare all'infinito.
  Un 403 resta un risultato del tool: è una decisione presa su un token valido.
- L'header `Origin` è rifiutato per default (`--allow-origin` per aprirlo).
  I client non-browser non lo inviano, quindi non ne risentono.
- `X-Organization-ID` passa al core API, ma è il JWT a decidere cosa si vede.

### Test manuale del server MCP

```bash
# stdio
export OPENEDGE_URL=http://localhost:8081 OPENEDGE_TOKEN=eyJ... OPENEDGE_ORG_ID=1
echo '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}' | openedge mcp

# HTTP
openedge mcp --http 127.0.0.1:9090 --url http://localhost:8081 &
curl -s -X POST http://127.0.0.1:9090/mcp -H "Authorization: Bearer $TOKEN" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | jq '.result.tools | length'
```

### OAuth 2.1 — dare accesso senza dare un token

Il core API è anche un authorization server. Un client remoto si registra da
solo, manda l'utente a fare login su OpenEdge, e riceve un token limitato a
quello che l'utente ha approvato.

| Endpoint | RFC |
|----------|-----|
| `GET /.well-known/oauth-authorization-server` | 8414 (discovery) |
| `POST /oauth/register` | 7591 (dynamic client registration) |
| `GET \| POST /oauth/authorize` | login + consenso, PKCE S256 obbligatorio |
| `POST /oauth/token` | `authorization_code` e `refresh_token` |
| `POST /oauth/revoke` | 7009 |

- Scope: `openedge:read` e `openedge:write`. Il **write è applicato** in
  `middleware.RequireAuth`: un token read-only prende 403 su POST/PUT/PATCH/DELETE.
  Passano solo le POST che non scrivono: `/api/history/query`, `analysis` ed
  `export`, `/api/calculated-tags/test`, `/api/rules/test`, le anteprime di
  `/api/engineering` e di `/api/tenant-billing`, il link di un report, la
  verifica di una prova di integrità.
- I token da login con password non hanno lo scope claim: valgono quanto i
  permessi dell'utente.
- Access token 1 ora, refresh token 30 giorni con **rotazione**. Un codice o un
  refresh token riusato revoca tutti i token di quel client per quell'utente.
- `OPENEDGE_PUBLIC_URL` va impostato in produzione: finisce nel documento di
  discovery e nei redirect.

---

## Prompt di esempio per l'agente

```
"Leggi il valore corrente di tutti i tag del gateway PLC-Serbatoio1 nell'org 3"
"Ci sono allarmi Critical attivi nell'organizzazione 2?"
"Rileva anomalie sul tag Pressione_Rete (id=42) nell'ultima settimana"
"Genera un digest degli allarmi delle ultime 24 ore"
"Media, minimo e massimo della temperatura del forno per turno, ieri" (query_history: interval 8h)
"Quante ore ha girato la pompa questa settimana, e quante volte è partita?" (analyze_history: tempo in ogni stato)
"Quanto ha contato il contatore di energia ogni giorno di dicembre?" (query_history: interval 1d, functions increase)
"Quanto tempo la pressione è rimasta sopra 6 bar da lunedì?" (analyze_history: above 6)
"L'analisi di laboratorio arriva ancora? Quando è stata l'ultima?" (get_history_range)
"Perché manca un pezzo di storico ieri notte?" (list_history_events, poi list_trend_notes)
"Preparami il CSV della temperatura di ieri per Excel in italiano" (export_history, lang it)
"Quali tag salvano più letture al giorno? Proponi una banda morta" (get_storage_settings, poi set_storage_settings dopo conferma)
"Salva una vista del trend con le penne del forno, ultime 8 ore" (save_trend_view)
"Quali tag dell'org 2 usciranno dalle soglie nelle prossime 24 ore?"
"Le batterie dei logger di Sorical: quali scenderanno sotto 3,3 V e quando?"
"Quando si svuota il serbatoio della soda? E quanto consumeremo questo mese?"
"Cosa ci aspetta nelle prossime due settimane? Quali ordini finiranno in ritardo?"
"Avvisami 5 giorni prima che il compressore arrivi a 10.000 ore"
"Imposta l'orizzonte di previsione a 72 ore per tutto il sito 3"
"L'edge è online per l'org 5?"
"Calcola l'OEE dell'ultimo turno per il profilo Linea-A"
"I webhook dell'org 3 stanno consegnando? Qual è l'ultimo status code?"
"Mostrami gli ultimi 10 eventi di audit per l'utente mario"
"Scrivi valore 1 sul tag Pompa_On (tag-43) del gateway PLC-Serbatoio1"
"Lista i dispositivi LoRaWAN del gateway 4 e importa la temperatura come tag"
"Invia un downlink al dispositivo eui-abc fport=2 payload=0102 sul gateway 4"
"Scansiona la rete BACnet del gateway 7 e importa tutti i punti della UTA 1001"
"Quali allarmi BACnet sono aperti sul gateway 7? Conferma quello della UTA 1001"
"Porta il setpoint 1001/AV:1 a 21 °C, poi rilascia il comando"
"Metti la UTA 1001 in comfort il sabato dalle 8 alle 12" (list_bacnet_schedules, poi set_bacnet_schedule)
"Aggiungi l'8 dicembre al calendario festività del dispositivo 1001"
"Crea i sinottici di tutte le UTA del gateway 7" (match_equipment per ogni dispositivo, poi create_equipment_synoptic)
"Quali tag non sono buoni adesso, e perché?"
"Il gateway PLC-Serbatoio1 è in errore: che cosa dice il driver?"
"Chi ha cambiato lo scaling del tag 42? Rimettilo com'era ieri"
"Forza la temperatura del forno 2 a 180 per un'ora, la sonda è in taratura"
"Qual è lo stato della fleet? Ci sono edge offline?"
"Fai restart dell'edge dell'org 1"
"Come aggiungo openedge mcp a Claude Code?"

# Costruire un impianto da zero
"Crea il sito Stabilimento-Nord, l'area Linea-1 e un gateway Modbus TCP su
 192.168.1.50 porta 502 con scansione ogni 500 ms"
"Definisci un tipo Motore con Run, Fault e Speed 0-1500 rpm scalata da 0-27648,
 con allarme critico sul Fault"
"Istanzia il tipo Motore dieci volte sul gateway 3, da Pompa01 a Pompa10"
"Aggiungi il membro Ore al tipo Motore e dimmi quanti tag hai creato"
"Crea una pagina sinottica Linea-1 con un indicatore per il Run di ogni pompa"
```
