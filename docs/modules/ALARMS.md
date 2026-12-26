# Gestione degli allarmi (ISA-18.2 / IEC 62682)

Gli allarmi fanno parte del nucleo (modulo `alarms` in `internal/modules`):
sempre attivi, per ogni organizzazione. I driver, le regole
(`docs/modules/CALCULATED_TAGS.md`) e i dispositivi BACnet li sollevano e li
fanno rientrare come prima; in più la piattaforma gestisce il ciclo di vita
degli allarmi di ISA-18.2 / IEC 62682: riconoscimento con commento,
accantonamento (shelving), fuori servizio, soppressione per progetto,
priorità con tempi di risposta, la razionalizzazione di ciascun allarme,
escalation con turni di reperibilità, e gli indicatori di prestazione del
sistema di allarme.

- Codice: `internal/alarms` (le regole: macchina a stati e impostazioni in
  `isa.go`, tempistiche in `escalation.go`, turni in `oncall.go`, indicatori
  in `kpi.go`, tutto puro e testato con un orologio finto),
  `internal/alarms/workflow` (il database e il worker),
  `internal/handlers/alarm_workflow.go` (API),
  `services/core-api/alarm_workflow.go` (cablaggio: namespace, WebSocket,
  webhook, canali di notifica), `internal/db/alarm_workflow.go`
  (migrazione).
- UI: **Monitoraggio → Allarmi** (la console), **Impostazioni → Notifiche →
  Escalation e reperibilità** (`/settings/notifications/escalation`; il
  vecchio `/alarm-escalation` reindirizza lì), **Report e analisi → KPI
  allarmi** (`/alarm-kpis`), e la sezione *Razionalizzazione* di ciascun
  allarme nella finestra degli allarmi del tag.
- CLI: `openedge alarms console|ack|shelve|unshelve|show|kpi|oncall`;
  strumenti MCP più sotto.

## Stati

Una riga di `alarm_events` è un'**occorrenza**. La sua colonna `status`
mantiene i valori che ha sempre avuto (`ACTIVE`, `ACKNOWLEDGED`, `CLEARED`)
per chiunque legga e scriva; lo stato ISA-18.2 è derivato da `clear_time`,
`ack_time`, `ack_required` e `hidden_by`:

| Stato | Significato | |
|---|---|---|
| `UNACK` | attivo, non riconosciuto | status `ACTIVE` |
| `ACKED` | attivo, riconosciuto | status `ACKNOWLEDGED` |
| `RTNUN` | rientrato alla normalità, non riconosciuto: resta in console finché qualcuno non lo riconosce | status `CLEARED`, `ack_time` NULL |
| `NORM` | rientrato e riconosciuto (o senza necessità di riconoscimento) | status `CLEARED` |
| `SHLVD` | accantonato: messo da parte da un operatore per un certo tempo, con un motivo | sovrapposizione |
| `DSUPR` | soppresso per progetto: la sua macchina non è in marcia, o una regola lo stabilisce | sovrapposizione |
| `OOSRV` | fuori servizio: rimosso da un amministratore (manutenzione) | sovrapposizione |

```
            raise                 ack                  clear
  NORM ───────────▶ UNACK ───────────────▶ ACKED ─────────────▶ NORM
                      │                                          ▲
                      │ clear                         ack        │
                      └────────▶ RTNUN ──────────────────────────┘
                                 (ack_required; otherwise NORM)

  close (administrator, with a note): any open state ──▶ NORM
```

Le sovrapposizioni appartengono al **punto di allarme** — una definizione, o
l'allarme di un tag di un certo tipo quando nessuna definizione lo descrive
(quello di una regola, di un dispositivo BACnet, di una caratteristica SPC,
tipo `spc`, [MES.md](MES.md#spc); di un guasto HVAC, tipo `fdd`,
[BUILDINGS.md](BUILDINGS.md); di un sistema speciale, tipi `special_<tipo>`,
[SPECIAL_SYSTEMS.md](SPECIAL_SYSTEMS.md)) — non a una singola occorrenza: un
punto accantonato resta accantonato quando rientra e scatta di nuovo. Fuori
servizio prevale su accantonato, che prevale su soppresso. Mentre è nascosta
un'occorrenza mantiene il suo stato di base (mostrato di nuovo quando la
sovrapposizione termina), non compare nella console predefinita, non viene
notificata e non va in escalation. Un'occorrenza sollevata mentre è nascosta
viene registrata con `annunciated = false` e non conta nei KPI; una che
torna a schermo ancora attiva viene annunciata in quel momento (i canali di
notifica ne vengono informati) e la sua escalation parte.

Un commento è al massimo di 500 caratteri. Il riconoscimento richiede un
commento per le priorità elencate dall'organizzazione
(`ack_comment_priorities`) e per le definizioni che lo chiedono
(`ack_comment_required`): altrimenti `400 comment_required`. Un allarme fuori
servizio non può essere riconosciuto (`out_of_service`); uno accantonato sì.

`rtn_ack_required` (attivo per impostazione predefinita) è ciò che produce
`RTNUN`: se spento, un allarme rientrato semplicemente termina.
L'impostazione si applica alle nuove occorrenze quando vengono sollevate.

### Dati esistenti

La migrazione (`MigrateAlarmWorkflow`, idempotente) aggiunge le colonne e
mappa ciò che c'è: le righe già rientrate e mai riconosciute ricevono
`ack_required = false` (sono state concluse con le vecchie regole e non
devono inondare la console come `RTNUN`), ogni riga riceve la priorità dalla
sua gravità, e il registro delle transizioni parte con gli scatti, i
riconoscimenti e i rientri degli ultimi 90 giorni.

Salvare gli allarmi di un tag (`PUT /api/tags/{id}/alarms`) ora aggiorna le
definizioni **sul posto per id**: un allarme mantiene il suo id, così la sua
occorrenza aperta, il suo accantonamento, il suo storico e la copia su un
dispositivo edge restano collegati. Vengono cancellate solo le definizioni
omesse, e i loro allarmi aperti fatti rientrare (`cleared_by` l'utente,
`clear_note` "alarm definition deleted"). In passato veniva cancellato e
ricreato l'intero insieme, facendo rientrare ogni allarme aperto del tag.

## Chi e quando: il registro

`alarm_transitions` registra ogni transizione con chi l'ha eseguita, quando e
perché:

| `action` | Scritta da |
|---|---|
| `raise`, `clear`, `ack`, `close` | un trigger su `alarm_events`, chiunque scriva la riga (driver, regole, dispositivi BACnet, il controllo di perdita di comunicazione, core-api) |
| `shelve`, `unshelve`, `out_of_service`, `return_to_service` | core-api (`by` l'utente, o `system` con `expired`) |
| `suppress`, `unsuppress` | il worker di core-api (`by` system, il motivo: `machine setup`, `rule "x" active`) |
| `escalate` | il worker, con il livello, la policy e i destinatari raggiunti (`detail`) |
| `note` | un utente (`POST /api/alarms/{id}/notes`) |

Riconoscimenti, accantonamenti, messe fuori servizio, chiusure e ogni
modifica di configurazione sono anche nell'audit log (`alarm.ack`,
`alarm.shelve`, `alarm.out_of_service`, `alarm.close`, `alarm.settings`,
`alarm.escalation_policy.*`, `alarm.oncall_*`), la traccia a prova di
manomissione del pacchetto Compliance ([COMPLIANCE.md](COMPLIANCE.md)).
Un'organizzazione può richiedere una firma elettronica per chiudere un
allarme (`alarm.close`): la chiusura risponde allora 428 finché la richiesta
non ne porta una. Una deviazione HACCP solleva un allarme critico di tipo
`haccp_ccp` sul tag del suo punto di controllo.

## Priorità e razionalizzazione

Priorità da 1 (critica) a 4 (bassa). Una definizione imposta la propria o la
prende dalla gravità (critical 1, high 2, warning 3, info 4); l'allarme di una
regola la prende dalla sua gravità. Ogni priorità ha un **tempo di risposta**
(per il riconoscimento; predefinito 5, 15, 30, 60 minuti) e un
**accantonamento massimo** (predefinito 1, 4, 8, 24 ore); una definizione può
impostare un proprio tempo di risposta. La console segnala come *in ritardo*
un allarme non riconosciuto entro il suo tempo.

Le definizioni contengono la razionalizzazione del master alarm database di
ISA-18.2: `cause`, `consequence`, `corrective_action`, `priority`,
`response_time_s`, `ack_comment_required`, `escalation_policy_id`,
`suppress_when_not_running`, `suppress_rule_id`.
`GET /api/alarms/definitions` elenca l'intero database dell'organizzazione,
con `rationalized` true quando priorità, causa, conseguenza e azione
correttiva sono tutte impostate. L'operatore le vede nei dettagli
dell'allarme e in ogni messaggio di escalation.

## Accantonamento, fuori servizio, soppressione

- **Accantonare** (operatori con il permesso di riconoscimento): `POST
  /api/alarms/shelve {"ids": [..] | "targets": [{"tag_id", "definition_id"
  | "alarm_type"}], "minutes" | "duration_s", "reason"}`. Il motivo è
  obbligatorio; una durata superiore al massimo della priorità è rifiutata
  (`shelve_too_long`). Il worker termina un accantonamento quando il tempo è
  scaduto (`unshelve` da `system`, `expired`). `POST /api/alarms/unshelve` lo
  termina in anticipo.
- **Fuori servizio** (amministratori): `POST /api/alarms/out-of-service
  {"ids" | "targets", "reason", "until"?}`, `POST
  /api/alarms/return-to-service`. Nessun limite di tempo salvo che venga
  indicato `until`.
- **Soppresso per progetto**, per definizione:
  - `suppress_when_not_running`: finché la **macchina** del tag
    dell'allarme (`assets`, la prima per id che contiene il tag) è in uno
    stato diverso da `running` — il suo tag di stato, o lo stato impostato
    tramite `PUT /api/uns/machines/{id}/state`, lo stesso stato che il
    namespace pubblica su `…/{machine}/_state`. Una macchina di cui nessuno
    conosce lo stato non sopprime: un allarme non viene mai nascosto per
    supposizione.
  - `suppress_rule_id`: finché quella **regola**
    (`docs/modules/CALCULATED_TAGS.md`) è attiva — qualsiasi espressione sui
    tag dell'organizzazione, con una durata e un'isteresi, ad es.
    `velocita < 10 || tag("in avviamento") == 1`.

  Il worker le valuta ogni due secondi e a ogni scatto.

## Escalation

Una **policy di escalation** dell'organizzazione: livelli, ciascuno con un
ritardo dal momento in cui l'allarme è comparso a schermo e chi avvisare —
utenti (via email), turni di reperibilità (chi è reperibile in quel
momento), canali di notifica (`email`, `telegram`, `slack`, `teams`,
`pagerduty`, quelli della piattaforma) e indirizzi email — ripetuti altre
`repeat_count` volte, ciascuna `repeat_interval_s` secondi dopo l'ultimo
livello. Si ferma quando l'allarme viene riconosciuto, e anche quando rientra
con `stop_on_clear` (predefinito); un allarme accantonato, soppresso o messo
fuori servizio smette di andare in escalation e riparte dal livello 1 se
torna a schermo ancora non riconosciuto.

Un allarme va in escalation secondo la policy della sua definizione,
altrimenti secondo la prima policy abilitata dell'organizzazione (per id) le
cui `priorities` contengono la sua priorità (un elenco vuoto: tutte). Un
allarme non coperto da alcuna policy viene solo notificato come prima, sui
canali della piattaforma. Il livello 1 con ritardo 0 aggiunge i destinatari
della policy a quella notifica.

Il worker gira solo sul server attivo (`internal/cluster`, in osservazione:
non assume mai il ruolo) e prende in carico ogni escalation scaduta
`FOR UPDATE SKIP LOCKED`, così due server non inviano mai due volte lo
stesso livello. Un server che era spento invia il livello a cui è arrivata
l'escalation, non ogni livello saltato. Le email passano per il relay SMTP
della piattaforma (Sistema → Notifiche); una finestra di manutenzione
dell'organizzazione silenzia i canali.

```json
{"name": "Critici", "priorities": [1, 2], "enabled": true, "stop_on_clear": true,
 "repeat_count": 1, "repeat_interval_s": 1800,
 "levels": [
   {"delay_s": 0,   "schedule_ids": [1]},
   {"delay_s": 900, "user_ids": [4], "channels": ["slack", "pagerduty"]},
   {"delay_s": 2700, "emails": ["direttore@cliente.it"]}]}
```

## Consegna delle notifiche

Ogni notifica è prima scritta nel database (`notification_outbox`), poi
consegnata: un riavvio di core-api non la perde. Ogni canale ha la sua coda e i
suoi worker, quindi un server SMTP che non risponde non ritarda Slack, Teams o
le notifiche sui telefoni.

- **Tentativi.** Un errore temporaneo (rete, timeout, SMTP 4xx, HTTP 429 o 5xx)
  viene ritentato dopo 10 secondi, poi a intervalli crescenti fino a 2 minuti,
  per 4 ore. Un rifiuto definitivo (password sbagliata, URL inesistente) non
  viene ritentato. Una notifica consegnata in ritardo lo dice nel testo.
- **Coda limitata.** 2000 notifiche in attesa per canale, 10000 per gli allarmi
  critici: oltre, le nuove vengono scartate e contate. Il limite al minuto vale
  per ogni organizzazione, e quello degli allarmi critici è separato.
- **Allarmi sollevati mentre core-api era fermo.** Entro 30 secondi dal ritorno
  vengono notificati quelli ancora aperti e non riconosciuti delle ultime 24
  ore. Uno nato e rientrato nel frattempo resta nello storico, senza notifica.
- **Una volta, salvo un arresto brusco.** Se il processo viene ucciso mentre un
  messaggio parte, dopo due minuti il messaggio viene inviato di nuovo.
- **Finestre di manutenzione.** Silenziano la propria organizzazione; una senza
  organizzazione, creata dall'amministratore della piattaforma, le silenzia
  tutte.

Impostazioni → Sistema → Notifiche mostra per ogni canale quante notifiche
aspettano, quante sono partite o fallite nelle ultime 24 ore e l'ultimo errore
(`GET /api/system/notifications/status`, solo amministratore globale; metriche
`openedge_notifications_total` e `openedge_notifications_pending`).

## Reperibilità

Un **turno di reperibilità** fa ruotare i suoi partecipanti (utenti
dell'organizzazione, in ordine) per giorno o per settimana, con il cambio a
un'ora locale (`handoff_time`, e `handoff_weekday` per quello settimanale, 0
domenica … 6 sabato) nel suo fuso orario, a partire da `start_date`. I giorni
sono contati sul calendario del fuso, mai come intervalli di 24 ore: a
cavallo dei cambi dell'ora legale un cambio alle 08:00 resta alle 08:00 e
quel turno dura 23 o 25 ore; un cambio dentro l'ora saltata dagli orologi è
comunque un confine. Le **sostituzioni** mettono qualcun altro in
reperibilità per un periodo (uno scambio, una ferie); vince l'ultima
inserita.

`GET /api/alarms/oncall/now?schedule_id=&at=` indica chi è reperibile ora (o
in un dato istante), con email, inizio e fine.

## KPI

`GET /api/alarms/kpi?from=&to=&site_id=&area_id=` (le ultime 24 ore per
impostazione predefinita) sugli allarmi **sollevati** nel periodo e
**annunciati**:

| Indicatore | |
|---|---|
| `avg_per_10min`, `avg_per_hour`, `avg_per_day` | per postazione operatore (`operator_positions`); ISA-18.2: accettabile ~1 / 6 / 144, gestibile ~2 / 12 / 288 |
| `max_per_10min`, `max_per_hour` | i picchi |
| `percent_time_in_flood` | % degli intervalli di 10 minuti (da `from`) con più di `flood_threshold` (10) allarmi; obiettivo < 1 % |
| `top`, `top10_percent` | i dieci punti di allarme più frequenti (bad actor) e la loro quota; obiettivo < 5 % |
| `chattering` | punti con `chatter_count` (3) attivazioni entro `chatter_window_s` (60 s) |
| `fleeting_count`, `fleeting` | rientrati entro `fleeting_seconds` (2 s) |
| `stale_count`, `stale` | attivi ora da più di `stale_hours` (24 h) |
| `standing_count` | attivi ora (non nascosti) |
| `mtta_s`, `mttr_s`, `acked_within_target_pct` | tempo medio di riconoscimento e di rientro; % riconosciuti entro il tempo di risposta |
| `shelved_count`, `suppressed_count`, `out_of_service_count` | punti fuori dallo schermo ora |

Le soglie sono impostazioni dell'organizzazione. Gli stessi indicatori
entrano in un report programmato con il tipo di sezione **`alarm_kpi`**
(`docs/modules/REPORTS.md`): riquadri e le tabelle dei bad actor e degli
allarmi chattering, in PDF ed Excel.

## Tempo reale, namespace, webhook

L'URL di un webhook segue la policy delle connessioni in uscita della
piattaforma (docs/modules/MES.md "Connessioni in uscita"): non questo
server, un indirizzo link-local o un servizio di metadati del cloud, né una
rete privata finché `outbound_block_private` è true; verificato al
salvataggio e di nuovo a ogni consegna.

Ogni transizione viene pubblicata:

- sul **WebSocket** in tempo reale (`/api/ws/realtime`), accanto ai valori
  dei tag, come `{"kind": "alarm", …}` con il payload sotto (la console si
  ricarica alla sua ricezione; un messaggio con un `kind` non è mai un valore
  di tag);
- sullo **Unified Namespace**, `…/{machine}/_events/alarm`, non retained. Il
  payload mantiene tutti i campi che aveva (`event_id, tag_id, measure,
  status, previous, alarm_type, severity, message, value, threshold, by,
  ts`) e aggiunge `state`, `previous_state`, `transition`, `priority`,
  `comment`, `until` (la fine di un accantonamento, ms), `escalation_level`,
  `definition_id`. Sparkplug B non è interessato;
- ai **webhook** iscritti a `alarm.acknowledged`, `alarm.shelved`
  (accantonato o fuori servizio), `alarm.unshelved`, `alarm.escalated`,
  oltre a `alarm.active` e `alarm.cleared` come prima.

```json
{"event_id": 812, "tag_id": 4, "measure": "temperatura", "status": "ACKNOWLEDGED", "previous": "ACTIVE",
 "state": "ACKED", "previous_state": "UNACK", "transition": "ack", "priority": 1,
 "by": "mrossi", "comment": "bypass aperto", "ts": 1765060000000}
```

## API

Tutto sotto `RequireAuth` e l'organizzazione della richiesta
(`X-Organization-ID` per un amministratore globale); ogni query è limitata a
essa. Letture per ogni membro; riconoscimento, note e accantonamento
richiedono il permesso di riconoscimento (`can_ack_alarms`; gli
amministratori sempre); fuori servizio, chiusura e configurazione richiedono
un amministratore.

| Metodo | Percorso | |
|---|---|---|
| GET | `/api/alarms/console` | `state`, `priority`, `site_id`, `area_id`, `asset_id`, `tag_id`, `q`, `include_hidden` |
| GET | `/api/alarms/{id}` | un allarme: da dove proviene (tag, unità, gateway, area, sito — la pagina mobile e i deep link delle push), il suo stato, razionalizzazione, accantonamento, escalation e registro |
| POST | `/api/alarms/{id}/ack` | `{"comment"}` facoltativo salvo quando richiesto; risponde con `state` |
| POST | `/api/alarms/ack` | `{"ids", "comment"}`, ogni allarme risponde per conto proprio |
| POST | `/api/alarms/{id}/notes` | `{"note"}` |
| POST | `/api/alarms/{id}/close` | `{"note"}` (amministratori) |
| POST | `/api/alarms/shelve`, `/api/alarms/unshelve` | come sopra |
| POST | `/api/alarms/out-of-service`, `/api/alarms/return-to-service` | amministratori |
| GET | `/api/alarms/shelved` | accantonamenti e messe fuori servizio aperti |
| GET | `/api/alarms/definitions` | il master alarm database |
| GET | `/api/alarms/kpi` | gli indicatori |
| GET/PUT | `/api/alarms/settings` | le impostazioni dell'organizzazione (PUT: solo i campi indicati) |
| GET/POST, GET/PUT/DELETE | `/api/alarms/escalation-policies`, `…/{id}` | |
| GET/POST, GET/PUT/DELETE | `/api/alarms/oncall/schedules`, `…/{id}` | |
| POST, DELETE | `/api/alarms/oncall/schedules/{id}/overrides`, `…/{oid}` | `{"user_id", "starts_at", "ends_at", "reason"}` |
| GET | `/api/alarms/oncall/now` | `schedule_id`, `at` |

Gli errori sono `400` con `code`: `comment_required`,
`nothing_to_acknowledge`, `out_of_service`, `shelve_too_long`,
`reason_required`, `note_required`, `invalid_policy`, `invalid_schedule`,
`invalid_settings`; l'allarme, la policy o il turno di un'altra
organizzazione è `404`. Il riconoscimento i3X
(`POST /api/i3x/v1/alarms/{id}/acknowledge`) passa per lo stesso percorso e
accetta lo stesso `comment` facoltativo.

## CLI e MCP

```bash
openedge alarms console --state UNACK,RTNUN --priority 1,2
openedge alarms ack 812 813 --comment "bypass aperto"
openedge alarms shelve 812 --minutes 30 --reason "sensore in taratura"
openedge alarms show 812
openedge alarms kpi --hours 168
openedge alarms oncall
```

Strumenti MCP: `list_alarms_by_state`, `get_alarm_details`,
`acknowledge_alarms`, `shelve_alarms`, `unshelve_alarms`, `get_alarm_kpis`,
`get_oncall_now`; `acknowledge_alarm` accetta un `comment` facoltativo.

## Limiti

- L'escalation raggiunge gli utenti indicati da un livello (direttamente o
  tramite reperibilità) via email e, quando Web Push è attivo
  (docs/modules/MOBILE.md), sui telefoni che hanno iscritto,
  indipendentemente dalle loro preferenze push: li ha scelti la policy. La
  piattaforma non ha un numero di telefono o un indirizzo di chat per utente.
  I canali (Telegram, Slack, Teams, PagerDuty) sono quelli
  dell'organizzazione, come configurati in Sistema → Notifiche.
- Un allarme chiuso a mano la cui condizione è ancora vera nel suo driver non
  viene sollevato di nuovo finché non rientra e si ripresenta: il driver lo
  sta ancora seguendo.
- I KPI lavorano in memoria sugli allarmi del periodo (al massimo 500.000).
- `alarm_transitions` è conservata come l'audit log; non viene ridotta con
  la conservazione dello storico.
