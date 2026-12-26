# Esportazione SIEM (pacchetto Sicurezza OT)

Modulo `siem_export` del pacchetto **Sicurezza OT e NIS2** (`ot_security`,
[MODULES.md](../reference/MODULES.md)): gli eventi di OpenEdge rilevanti per
la sicurezza inviati in streaming al SIEM dell'organizzazione (e, per
l'operatore della piattaforma, a un SOC che sorveglia ogni organizzazione),
con una coda persistente e consegna at-least-once.

Codice: [`internal/siem`](../../internal/siem) (encoder, destinazioni,
mittente), la coda e i suoi trigger in
[`internal/db/siem.go`](../../internal/db/siem.go), handler in
[`internal/handlers/siem.go`](../../internal/handlers/siem.go), route e
mittente in [`services/core-api/nis2.go`](../../services/core-api/nis2.go),
UI in **Impostazioni › Moduli › Esportazione SIEM**.

## Cosa viene inviato

| Categoria | Eventi | Fonte | Gravità (0–10) |
|---|---|---|---|
| `auth` | accesso (`login`), **accesso fallito** (`login_failed`), uscita, MFA, riautenticazione per una firma, **blocchi dell'account** (`account_locked`, `account_locked_attempt`) | audit trail; `security_events` | 2 successo, 5 fallimento, 8 blocco |
| `access` | utenti, ruoli e permessi, inviti, chiavi API, app collegate, attivazione dei moduli, assegnazioni degli assessor, il team incidenti | audit trail | 6 |
| `command` | **scritture verso l'impianto**: scritture e release di tag, caricamenti di ricette, comandi batch, schedule BACnet, scritture dei client MQTT, qualsiasi `*.write` | audit trail (i record propri dell'API e dei driver) | 6 |
| `config` | ogni altra modifica tramite l'API (`tags.update`, `rules.create`, i registri NIS2 `nis2.*`, …) | audit trail | 4 |
| `esign` | firme elettroniche | audit trail | 3 |
| `export` | dati esportati o scaricati | audit trail | 4 |
| `audit` | verifica della catena di audit, esecuzioni della conservazione | audit trail | 4–5 |
| `alarm` | un allarme sollevato e ogni cambiamento del suo stato (riconosciuto, rientrato, accantonato…) | `alarm_events` | critical 9, warning 6, info 3 |
| `incident` | modifiche degli incidenti NIS2: creato, aggiornato, significatività, notifica inviata, azioni, evidenze ([NIS2_INCIDENTS.md](NIS2_INCIDENTS.md)) | audit trail (`incident.*`) | in base alla gravità dell'incidente: low 4 … critical 10 |
| `security` | altri `security_events` | `security_events` | la sua gravità |
| `ot_finding` | rilevazioni dei futuri moduli OT (inventario degli asset, vulnerabilità, monitoraggio passivo) | `siem.Enqueue` da Go | quella della rilevazione |

Un record fallito (`success = false`) diverso da un accesso riceve 6. La
mappatura è in SQL (`siem_audit_category`, `siem_audit_severity`) così copre
chiunque scriva nell'audit trail.

## Come vengono accodati gli eventi

Il database accoda ogni evento **nella transazione che lo ha scritto**: un
trigger `AFTER INSERT` su `audit_logs` e `security_events`, un trigger
`AFTER INSERT OR UPDATE OF status` su `alarm_events`, e `siem_enqueue()` per
gli eventi che un modulo solleva da sé (`siem.Enqueue`). Quindi:

- un evento è accodato se e solo se è stato confermato (commit), chiunque lo
  abbia scritto — l'API, un `INSERT` di un driver, un server di un'altra
  versione;
- ogni destinazione abilitata che lo vuole riceve una riga in `siem_queue`
  (la sua organizzazione, o qualsiasi organizzazione per una destinazione di
  piattaforma; le categorie della destinazione, vuote per tutte; la sua
  gravità minima; la destinazione di un'organizzazione solo finché
  l'organizzazione ha il modulo attivo);
- i trigger non fanno mai fallire chi scrive: un errore è un warning nel log
  del database; senza alcuna destinazione costano una ricerca indicizzata.

Ogni evento ha un **uid** stabile (`audit:<id>`, `security:<id>`,
`alarm:<id>:<state>`, uno proprio di un modulo): ciò su cui un ricevente
deduplica.

## Semantica di consegna

- **At least once.** Le righe lasciano la coda solo dopo che la destinazione
  le ha prese in carico: un HTTP 2xx (per Elastic, ogni elemento creato o già
  presente), una scrittura syslog accettata dalla connessione. Un errore
  trattiene il lotto; viene reinviato dopo un backoff (2 s raddoppiati a ogni
  errore consecutivo fino a 5 minuti, ±20 %). Un ricevente può quindi vedere
  un evento due volte — dopo un timeout la cui richiesta era arrivata, o un
  reset della connessione TCP dopo la scrittura — e deduplica sull'uid
  (Elastic lo fa da solo: l'uid è l'`_id` del documento di un `create`, un
  secondo risponde 409, contato come consegnato).
- **Un mittente per destinazione.** Ogni core-api esegue il mittente
  (`OPENEDGE_SIEM_TICK`, ogni secondo); ogni destinazione è svuotata sotto un
  advisory lock PostgreSQL (`cluster.Exclusive`) e le sue righe sono prese
  `FOR UPDATE SKIP LOCKED` nella transazione che le cancella, così server
  dietro un bilanciatore, o entrambi i server di una coppia durante il
  failover, non inviano mai lo stesso lotto contemporaneamente, e la
  destinazione di un server guasto viene svuotata da un altro. Una
  destinazione lenta non blocca le altre (ciascuna è svuotata nella propria
  goroutine, una alla volta per destinazione).
- **Ordine**: per id di coda all'interno di una destinazione (l'ordine di
  commit degli eventi, per destinazione).
- **Contropressione.** La coda di una destinazione contiene al massimo
  `max_queue` eventi (predefinito 100 000). Oltre, la destinazione passa in
  *overflow*: i nuovi eventi sono **scartati e contati** (`dropped_total`)
  finché la coda non scende sotto il 90 %. *Svuota* (purge) svuota una coda
  intenzionalmente, contata allo stesso modo. Un lotto contiene al massimo
  `batch_size` eventi (predefinito 200); uno svuotamento dura al massimo
  10 s, poi prosegue il ciclo successivo.
- **Rifiuti definitivi.** Un HTTP 400 o 422 (una richiesta malformata) e gli
  elementi che un bulk Elastic rifiuta con un 4xx diverso da 409/429 non
  vengono reinviati: sono contati (`rejected_total`) con il motivo
  nell'ultimo errore. Errori di autenticazione e di indirizzo (401, 403,
  404), throttling (429), un payload troppo grande (413, ridurre la
  dimensione del lotto) ed errori del server vengono ritentati: gli eventi
  attendono la correzione.
- **Syslog non ha conferma di ricezione.** Su TCP un ricevente chiuso viene
  rilevato leggendo la connessione dopo ogni lotto (EOF o reset: il lotto
  viene reinviato su una nuova connessione); un ricevente che va in crash
  dopo aver ricevuto i byte può comunque perderli. UDP non ha alcuna
  garanzia di consegna: un datagramma è troncato a 2048 byte (RFC 5426). Per
  avere una garanzia usare TCP/TLS o HTTPS.

## Stato di salute

Per destinazione (UI, `GET /api/siem/destinations`, CLI, MCP): **stato** —
*ok*, *retrying* (errori, meno di 5 consecutivi), *failing* (5 o più),
*overflow*, *idle* (nulla ancora inviato), *disabled* — eventi in coda ed età
del più vecchio, totali inviati, scartati e rifiutati, ultimo successo,
ultimo errore con il suo orario, latenza dell'ultimo lotto, errori
consecutivi e il prossimo tentativo. *Prova* invia subito un evento
sintetico (`siem.test`), fuori dalla coda, e dice se è arrivato e quanto ha
impiegato. *Invia ora* invia la coda senza attendere il backoff.

## Trasporti e formati

| Trasporto | Formati | Note |
|---|---|---|
| `syslog_udp` | `rfc5424`, `cef`, `leef`, `json` | un messaggio per datagramma, ≤ 2048 byte (RFC 5426); porta predefinita 514 |
| `syslog_tcp` | gli stessi | framing RFC 6587: **octet counting** (predefinito) o LF (gli a capo in un messaggio diventano spazi); porta 514 |
| `syslog_tls` | gli stessi | TLS ≥ 1.2, octet counting (RFC 5425); il certificato del server è verificato rispetto alle radici di sistema o alla CA fornita (PEM); nome del server facoltativo; certificato e chiave client facoltativi (mTLS, la chiave salvata cifrata); porta 6514 |
| `https` | `json_lines`, `splunk_hec`, `elastic_bulk` | POST di un lotto; un header di autenticazione (predefinito `Authorization`) con un valore salvato cifrato (`ENCRYPTION_KEY`) e mai più mostrato; CA (PEM) per una PKI privata; redirect non seguiti |

CEF, LEEF e JSON su syslog sono racchiusi in un'intestazione RFC 5424 senza
structured data (`<PRI>1 TIMESTAMP HOST openedge - CATEGORY - CEF:0|…`),
come i SIEM li acquisiscono.

Ogni connessione in uscita passa per la policy delle connessioni in uscita
(`internal/netguard`, [MES.md](MES.md) "Connessioni in uscita"): loopback,
link-local e i servizi di metadati sempre rifiutati, le reti private quando
`outbound_block_private` è attivo, le eccezioni dell'operatore in
`OPENEDGE_OUTBOUND_ALLOW`; verificato al salvataggio della destinazione e a
ogni connessione (DNS rebinding). Un SIEM sulla LAN dell'impianto richiede
`outbound_block_private` spento (predefinito on-prem) o un'eccezione.

### RFC 5424 (`rfc5424`)

`<PRI>1 TIMESTAMP HOSTNAME APP-NAME PROCID MSGID [SD] MSG`

- PRI = facility × 8 + severity; facility **13** (log audit) per
  impostazione predefinita (`options.facility`, 1–23); severity dalla scala
  0–10: ≥ 9 critical (2), 8 error (3), 6–7 warning (4), 4–5 notice (5), 2–3
  informational (6), 0–1 debug (7);
- TIMESTAMP in UTC con i microsecondi; HOSTNAME quello del server o
  `options.hostname`; APP-NAME `openedge`; PROCID `-`; MSGID la categoria;
- un elemento di structured data `[openedge@32473 uid="…" category="…"
  severity="…" event="…" action="…" outcome="…" org_id="…" org="…"
  user="…" src="…" audit_hash="…"]`, con i valori in escape (`"`, `\` e `]`
  prendono una backslash, RFC 5424 §6.3.3). **32473 è il numero di
  enterprise di documentazione di RFC 5612**: inserire in `options.sd_id` il
  private enterprise number IANA della propria organizzazione;
- MSG: il byte order mark UTF-8 (RFC 5424 lo richiede per un messaggio
  UTF-8; `options.bom: false` lo omette), l'evento a parole, poi i dettagli
  in JSON.

### CEF (`cef`)

`CEF:0|OpenEdge|OpenEdge|<version>|<action>|<message>|<severity 0–10>|<extension>`

I campi dell'intestazione mettono in escape `\` e `|` con una backslash; i
valori dell'estensione mettono in escape `\` e `=` e scrivono gli a capo come
`\n`/`\r`.

| Chiave CEF | Campo |
|---|---|
| `rt` | orario dell'evento, millisecondi epoch |
| `cat` | categoria |
| `act` | evento (`login_failed`, `tag.write`, `alarm.active`…) |
| `outcome` | success / failure |
| `externalId` | uid |
| `dvchost` | nome host di OpenEdge |
| `suser`, `suid` | nome utente, id utente |
| `src` | indirizzo di origine (solo quando è un indirizzo IP) |
| `requestClientApplication` | user agent |
| `cs1Label=orgId` `cs1` | id dell'organizzazione |
| `cs2Label=orgName` `cs2` | nome dell'organizzazione |
| `cs3Label=details` `cs3` | dettagli, JSON (≤ 4000 caratteri) |
| `cs4Label=auditHash` `cs4` | l'hash di catena del record di audit |
| `cs5Label=tag` `cs5` | il tag dell'allarme |
| `msg` | l'evento a parole |

### LEEF (`leef`)

`LEEF:2.0|OpenEdge|OpenEdge|<version>|<action>|^|key=value^key=value…`
con `^` come delimitatore dichiarato. I valori mettono in escape `\` e `^`
con una backslash e scrivono tabulazioni e a capo come `\t`, `\n`, `\r`.
Chiavi: `devTime` di QRadar (con `devTimeFormat`
`yyyy-MM-dd'T'HH:mm:ss.SSSX`), `cat`, `sev` (1–10), `usrName`, `src`,
`resource` (il tag di un allarme); e `eventName`, `outcome`, `externalId`,
`orgId`, `orgName`, `details`, `msg`.

### JSON, JSON lines, Splunk HEC, Elastic bulk

Un oggetto JSON per evento, con i nomi di Elastic Common Schema dove ce n'è
uno adatto:

| Campo | Significato |
|---|---|
| `@timestamp` | orario dell'evento (UTC, RFC 3339) |
| `message` | l'evento a parole |
| `event.id` | uid |
| `event.kind` / `event.module` / `event.dataset` | `event` / `openedge` / `openedge.<category>` |
| `event.action`, `event.outcome`, `event.severity` | evento, successo/fallimento, 0–10 |
| `event.category` | categoria ECS dove ce n'è una adatta: `authentication` (auth), `iam` (access), `configuration` (config), `intrusion_detection` (incident) |
| `event.created` | orario dell'evento |
| `user.name`, `user.id` | chi ha agito |
| `source.ip` | indirizzo di origine (solo un indirizzo IP) |
| `user_agent.original` | user agent |
| `organization.id`, `organization.name` | l'organizzazione |
| `observer.vendor/product/version/hostname` | OpenEdge |
| `log.level` | low, medium, high, critical |
| `openedge.category`, `openedge.severity_label`, `openedge.source`, `openedge.action` | campi propri di OpenEdge |
| `openedge.*` | il resto dell'evento: `details`, `audit_id`, `audit_seq`, `audit_hash`, per un allarme `alarm_id`, `tag`, `status`, `alarm_severity`, `message`, `value` … |

- `json` (su syslog) e `json_lines` (HTTPS, `application/x-ndjson`, un
  oggetto per riga): l'oggetto come sopra.
- `splunk_hec`: `{"time": <epoch s.ms>, "host", "source": "openedge",
  "sourcetype": "openedge:security" (options.sourcetype), "index"
  (options.index, se impostato), "event": {…}}` per evento; l'URL è quello
  del collector (`…/services/collector/event`), il token va nella
  credenziale (inviato come `Authorization: Splunk <token>`).
- `elastic_bulk`: per evento `{"create":{"_index":"openedge-security"
  (options.index),"_id":"<uid>"}}` poi l'oggetto; l'URL è `…/_bulk` del
  cluster (lo stesso per OpenSearch); credenziale ad es. `ApiKey <base64>` o
  `Basic <base64>`.

`GET /api/siem/meta` mostra un evento di esempio in ogni formato (anche nella
UI, *Come appare un evento in ogni formato*).

## Chi configura

Gli **amministratori** di un'organizzazione gestiscono le sue destinazioni
(le route richiedono il ruolo admin e il modulo). Un **amministratore
globale** gestisce anche le destinazioni **di piattaforma**
(`?scope=platform`): ricevono gli eventi di ogni organizzazione — e di
nessuna — indipendentemente dai moduli attivi nelle organizzazioni, per il
SOC dell'operatore.

## API

Tutto sotto `/api/siem`, `RequireAuth`, contesto di organizzazione, ruolo
admin, `RequireModule(siem_export)`; `?scope=platform` per quelle di
piattaforma (amministratore globale).

| Metodo | Percorso | Cosa |
|---|---|---|
| GET | `/meta` | trasporti, formati, categorie, evento di esempio in ogni formato |
| GET / POST | `/destinations` | elenco con stato, creazione |
| GET / PUT / DELETE | `/destinations/:id` | segreti in sola scrittura: `auth_value`, `tls_client_key_pem` ("" li rimuove) |
| POST | `/destinations/:id/test` | un evento di prova subito |
| POST | `/destinations/:id/retry` | svuota subito |
| POST | `/destinations/:id/purge` | svuota la coda (contata come scartata) |

Esempio:

```json
{"name": "QRadar", "transport": "syslog_tls", "host": "siem.example.com", "port": 6514,
 "format": "leef", "tls_ca_pem": "-----BEGIN CERTIFICATE-----…", "categories": ["auth", "access", "command", "incident"],
 "min_severity": 4}
```

## CLI e MCP

```bash
openedge siem destinations [--platform]
openedge siem add '{"name":"Splunk","transport":"https","url":"https://splunk.example:8088/services/collector/event","format":"splunk_hec","auth_value":"<token>"}'
openedge siem test 3
openedge siem retry 3
openedge siem delete 3
```

MCP: `list_siem_destinations` (con il loro stato di salute),
`test_siem_destination`.

## Limiti

- Syslog su UDP e TCP non dà garanzie di consegna (vedi sopra); preferire
  TLS o HTTPS.
- Sono possibili duplicati (at least once): deduplicare su `event.id` /
  `uid` (Elastic lo fa).
- L'ordine di una destinazione è l'ordine di commit delle righe della sua
  coda, non i timestamp propri degli eventi tra server diversi (l'orario di
  un allarme è quello in cui è stato sollevato; quello di un record di audit,
  quello in cui è stato scritto).
- Gli eventi scritti quando non esisteva alcuna destinazione non vengono
  inviati in seguito: l'audit trail stesso (con il suo export) resta il
  registro.
- Il parsing nel SIEM (modulo di supporto del dispositivo CEF/LEEF, template
  degli indici) si configura sul SIEM.

## Test

- `internal/siem`: RFC 5424 (intestazione, PRI, escape, BOM), CEF (escape di
  intestazione ed estensione riletto da un parser), LEEF (escape del
  delimitatore), documenti JSON, HEC e bulk, backoff; syslog su TCP e TLS
  (octet counting, un ricevente chiuso, la policy in uscita che rifiuta il
  loopback, un certificato sconosciuto rifiutato), UDP (troncato a 2048) e
  framing LF, HTTP (503 e 401 ritentati, 400 rifiutato, Elastic 409 come
  consegnato, 429 ritentato, rifiuti di elementi contati); su Postgres: i
  trigger accodano accessi, fallimenti, scritture, blocchi e stati degli
  allarmi per organizzazione, categoria e gravità, la destinazione di
  piattaforma prende entrambe le organizzazioni, uno svuotamento verso un
  listener syslog TCP, un sink HTTP giù e poi di nuovo su (backoff, nulla
  inviato nel frattempo, consegnato dopo), due mittenti che condividono il
  database consegnano 300 eventi una volta ciascuno, l'overflow scarta e
  conta, il modulo spento, `Enqueue` da Go, una destinazione cancellata si
  porta via la sua coda.
- `test/acceptance/nis2.sh`: consegna a un listener syslog TCP e a un sink
  HTTP che torna disponibile.
