# Programmi orari e scenari

Modulo `building_automation` del pacchetto **Edifici/BMS**: l'automazione
degli edifici eseguita dal server, indipendente dal protocollo. Un programma
orario scrive i punti scelti agli orari della settimana, con calendari delle
festività ed eccezioni; uno scenario scrive più punti in ordine, con attese
tra un passo e l'altro, e può ripristinare i valori precedenti; l'operatore
può forzare un valore per un tempo; ogni scrittura finisce nel registro.

I punti possono essere di qualsiasi protocollo: Modbus, KNX, OPC UA, MQTT,
BACnet, S7… Ogni scrittura segue il **percorso di scrittura della
piattaforma**, lo stesso del caricamento di una ricetta:

- il gateway del tag deve accettare scritture;
- il valore, in unità ingegneristiche, è riportato in scala per il
  dispositivo e controllato rispetto al tipo del tag;
- il driver conferma la scrittura e, dove può, la rilegge dal dispositivo
  (`cmd/write/result/{gateway}`): un valore non confermato entro 10 s è un
  errore;
- un tag le cui scritture richiedono la firma elettronica (pacchetto
  Compliance) è rifiutato;
- ogni scrittura è registrata nell'audit come `schedule:org-{id}` o
  `scene:org-{id}` (azione `tag.write`), con il motivo (programma, evento,
  chi l'ha avviata).

I programmi orari BACnet (modulo `schedules`, [Moduli](../reference/MODULES.md))
modificano invece il programma **dentro** un controllore BACnet; questo
modulo è l'equivalente lato server, per qualsiasi punto.

## Calendari

Un calendario è un elenco di giorni dell'organizzazione (festività,
chiusure, giorni speciali), usato dalle eccezioni di più programmi. Le voci:

| `kind` | Campi | Giorni |
|---|---|---|
| `date` | `date` `YYYY-MM-DD` | un giorno |
| `range` | `date`, `to` `YYYY-MM-DD` | dal primo all'ultimo, inclusi (al massimo due anni) |
| `yearly` | `date` `MM-DD`, `to` `MM-DD` facoltativo | ogni anno; un intervallo può scavalcare il 31 dicembre (`12-24` → `01-06`) |
| `easter` | `offset` | Pasqua più `offset` giorni: `0` Pasqua, `1` Lunedì dell'Angelo, `-2` Venerdì santo, `60` Corpus Domini |

Il preset `it-holidays` contiene le festività nazionali italiane: Capodanno,
Epifania, Pasqua e Pasquetta (calcolate per ogni anno), 25 aprile, 1° maggio,
2 giugno, Ferragosto, Ognissanti, Immacolata, Natale e Santo Stefano. Una
copia si crea con `POST /api/automation/calendars {"preset": "it-holidays"}`
e si modifica come ogni calendario (il patrono si aggiunge come `yearly`).

Un calendario usato da un programma non si può eliminare (`409`).

## Programmi orari

Un programma ha:

- **tipo di valore** (`value_type`): `number`, `bool` (acceso/spento),
  `enum` (numeri con etichetta, `options`) o `text`; deve essere adatto ai
  tag comandati (un `bool` può comandare un tag `BOOL` o numerico, scritto
  come 1/0; un `text` solo un tag `STRING`);
- **destinazioni**: uno o più tag (`tag_ids`) e/o uno scenario (`scene_id`,
  solo per i programmi `bool`: acceso attiva lo scenario, spento lo
  disattiva);
- **settimana** (`weekly`): sette giorni, dal lunedì, ognuno con i suoi
  eventi `{time: "HH:MM", value}`;
- **eccezioni** (`exceptions`): i giorni di un calendario (`calendar_id`)
  oppure un giorno o un intervallo (`date`, `to`), ognuna con i propri eventi
  e una priorità (`priority`, da 1, la più alta, a 16);
- **valore predefinito** (`default_value`), facoltativo;
- **validità** (`effective_from`, `effective_to`), facoltativa;
- **fuso orario**: `timezone`, altrimenti quello del sito (`site_id`),
  poi dell'organizzazione, poi del server;
- **riallineamento all'avvio** (`resync_on_start`).

### Che valore vale in un momento

- Un giorno esegue gli eventi dell'eccezione con la priorità più alta (il
  numero più basso; a parità, la prima in elenco) fra quelle che lo
  contengono, altrimenti quelli del suo giorno della settimana.
  **Un'eccezione sostituisce l'intera giornata**: un'eccezione senza eventi
  è una giornata in cui non cambia nulla (vale il valore della sera prima, o
  il predefinito).
- Il valore di un evento vale fino all'evento successivo, anche oltre la
  mezzanotte e attraverso i giorni senza eventi.
- Con un **valore predefinito** ogni giorno riparte invece da quello alle
  00:00 (come lo `Schedule_Default` BACnet), a meno che il giorno non abbia
  un evento alle 00:00. Una ripartenza che non cambia il valore non viene
  scritta.
- Fuori dalle date di validità il programma non è in vigore: nessun valore,
  nessuna scrittura.

### Ora legale

Gli orari sono orari dell'orologio del fuso del programma. Ogni orario
diventa un istante con `time.Date` per il proprio giorno, mai sommando ore
a un altro istante: un evento alle 07:00 è alle 07:00 anche il giorno del
cambio d'ora. Nel giorno in cui l'ora salta (ultima domenica di marzo, dalle
02:00 alle 03:00) un evento alle 02:30 avviene al momento del salto (le
03:00); nel giorno in cui un'ora si ripete (ultima domenica di ottobre) un
evento alle 02:30 avviene una sola volta, la prima.

Il calcolo di "valore in vigore" e "prossimo evento" è una funzione pura
(`internal/automation/program.go`) coperta da test: cambio d'ora di
primavera e d'autunno, eventi a mezzanotte, eccezioni sopra la settimana,
eccezioni sovrapposte, date di validità.

### Esecuzione: una volta sola, anche con più server

Ogni core-api esegue il motore ogni 10 s (`OPENEDGE_AUTOMATION_TICK`); il
lavoro lo fa solo il server attivo di una coppia attivo/standby
(`internal/cluster`) e, fra più server sullo stesso database, uno alla volta
(lock consultivo, `cluster.Exclusive`). In più ogni evento viene
**rivendicato nel database prima di essere scritto**: il programma tiene
l'ultimo istante gestito (`last_fired_at`) e lo sposta con un
compare-and-set; solo chi lo sposta scrive gli eventi di quell'intervallo.
Un evento è quindi scritto una volta sola, comunque si comportino i server.

- Un evento è scritto al primo giro che lo vede, di norma entro 10 s.
- Un evento visto con più di 2 minuti di ritardo
  (`OPENEDGE_AUTOMATION_GRACE`, nessun server era in funzione) è scritto in
  ritardo (origine `catch_up`) solo dai programmi con `resync_on_start`;
  per gli altri è registrato come perso (`missed`).
- **Avvio e failover.** Il motore registra il proprio battito
  (`automation_engine`); se nessun server ha eseguito il motore per più di
  2 minuti, il primo giro è un avvio o un failover e i programmi con
  `resync_on_start` scrivono il valore che dovrebbe essere in vigore ora
  (origine `resync`, forzatura compresa). Un secondo server che si avvia
  mentre il primo lavora non riscrive nulla.
- Un programma creato o modificato considera gestiti gli eventi passati:
  scrive dal prossimo evento. "Applica ora" (`POST …/apply`) scrive subito il
  valore in vigore.

### Forzatura dell'operatore

`POST /api/automation/schedules/{id}/override` con `value` e una durata:
`minutes`, `until_next_event: true` oppure `until` (al massimo 31 giorni),
più un `reason` facoltativo. Il valore è scritto subito; gli eventi del
programma sono trattenuti (registrati come `skipped`) fino alla scadenza;
alla scadenza il programma riprende e il suo valore in vigore è scritto
(origine `resume`), una volta sola. `DELETE …/override` termina la forzatura
subito. Forzatura e fine forzatura sono nell'audit
(`automation.schedule.override`, `automation.schedule.override_cancel`) con
l'utente, il valore, la scadenza e il motivo.

## Scenari

Uno scenario è un insieme di passi `{tag_id, value, delay_ms}` scritti in
ordine: `delay_ms` è l'attesa prima del passo (al massimo 10 minuti per
passo, un'ora in tutto; i passi consecutivi senza attesa sono scritti
insieme). Con `restore_on_deactivate` all'attivazione vengono memorizzati i
valori attuali dei tag e alla disattivazione vengono riscritti.

Uno scenario si attiva:

- dall'interfaccia, dall'API (`POST /api/automation/scenes/{id}/activate`,
  `…/deactivate`), dalla CLI e via MCP;
- da un programma orario `bool` che lo comanda;
- da una **regola**, con l'azione `scene`
  ([Tag calcolati e regole](CALCULATED_TAGS.md#azioni)):
  `{"type": "scene", "scene_id": 3, "when": "active"}` lo attiva,
  `{"type": "scene", "scene_id": 3, "value": false, "when": "cleared"}` lo
  disattiva. La regola deve appartenere alla stessa organizzazione dello
  scenario; uno scenario usato da una regola o da un programma non si può
  eliminare (`409`).

Una richiesta attende al massimo 15 s: uno scenario con attese più lunghe
continua in background (`202`) e il suo esito compare nel registro.

## Registro ed errori

Ogni esecuzione è una riga di `automation_runs`: programma o scenario,
origine (`schedule`, `catch_up`, `resync`, `override`, `resume`, `manual`,
`rule`, `deactivate`), chi o cosa l'ha avviata, valore, esito per tag
(confermato, o l'errore del driver), stato (`ok`, `partial`, `failed`,
`skipped`, `missed`). Le righe più vecchie di 180 giorni sono cancellate.

Una scrittura fallita invia una notifica (severità `warning`) ai canali
dell'organizzazione (e-mail, Telegram, Slack, Teams, PagerDuty), come le
altre notifiche della piattaforma; il programma mostra l'ultimo esito.

## API

Tutto sotto `RequireAuth`, l'organizzazione della richiesta e il modulo
`building_automation`; ogni query è limitata all'organizzazione. Letture per
ogni membro; definizioni per gli amministratori; forzature, "applica ora" e
attivazione degli scenari scrivono sull'impianto e richiedono il permesso di
scrittura dei tag (`write_tags`).

| Metodo | Percorso | |
|---|---|---|
| GET | `/api/automation/calendar-presets` | i calendari forniti (festività italiane) |
| GET/POST | `/api/automation/calendars` | elenco / creazione (anche da `preset`) |
| GET/PUT/DELETE | `/api/automation/calendars/{id}` | uno con i giorni di `?year=` / modifica / eliminazione |
| GET/POST | `/api/automation/schedules` | elenco con valore in vigore e prossimo evento / creazione |
| GET/PUT/DELETE | `/api/automation/schedules/{id}` | uno / modifica / eliminazione (il registro resta) |
| GET | `/api/automation/schedules/{id}/preview?from=&to=` | i cambi nell'intervallo (predefinito 7 giorni, massimo 62) |
| POST/DELETE | `/api/automation/schedules/{id}/override` | forzatura / fine forzatura |
| POST | `/api/automation/schedules/{id}/apply` | scrive ora il valore in vigore |
| GET/POST | `/api/automation/scenes` | elenco / creazione |
| GET/PUT/DELETE | `/api/automation/scenes/{id}` | uno / modifica / eliminazione |
| POST | `/api/automation/scenes/{id}/activate`, `…/deactivate` | attivazione / disattivazione |
| GET | `/api/automation/runs?kind=&ref_id=&limit=` | il registro, dal più recente |

Esempio di programma per un ufficio, con le festività:

```json
{
  "name": "Uffici piano 1",
  "value_type": "number",
  "tag_ids": [120, 121],
  "site_id": 2,
  "resync_on_start": true,
  "weekly": [
    [{"time": "07:00", "value": 21}, {"time": "19:00", "value": 16}],
    [{"time": "07:00", "value": 21}, {"time": "19:00", "value": 16}],
    [{"time": "07:00", "value": 21}, {"time": "19:00", "value": 16}],
    [{"time": "07:00", "value": 21}, {"time": "19:00", "value": 16}],
    [{"time": "07:00", "value": 21}, {"time": "18:00", "value": 16}],
    [], []
  ],
  "exceptions": [
    {"name": "Festività", "calendar_id": 1, "priority": 5, "events": []},
    {"name": "Chiusura estiva", "date": "2027-08-09", "to": "2027-08-20", "priority": 10,
     "events": [{"time": "00:00", "value": 12}]}
  ]
}
```

## Interfaccia

Menu **Edifici/BMS**: *Programmi orari* (elenco con valore in vigore e
prossimo evento; per ogni programma la settimana su una griglia di 24 ore,
le eccezioni, i cambi dei prossimi 7 giorni, i pulsanti *Forza*, *Termina
forzatura* e *Applica ora*, il registro), *Scenari* (passi, attesa, ordine,
attivazione), *Calendari festività* (voci, preset italiano, giorni
dell'anno) e *Registro automazione*. Nell'editor delle regole compare
l'azione *Scenario*.

## CLI e MCP

```bash
openedge automation schedules            # valore in vigore e prossimo evento
openedge automation schedules 3          # uno, con i prossimi 7 giorni
openedge automation override 3 23 --minutes 90 --reason "riunione"
openedge automation override 3 --cancel
openedge automation apply 3
openedge automation scenes
openedge automation activate 2
openedge automation deactivate 2
openedge automation calendars 1 --year 2027
openedge automation log --kind scene
```

Tool MCP: `list_automation_schedules`, `get_schedule_value_now`,
`override_schedule`, `list_scenes`, `activate_scene`,
`list_automation_calendars`, `list_automation_runs`.

## Limiti

- Al massimo 48 eventi al giorno, 100 eccezioni, 100 tag per programma; 100
  passi per scenario.
- Un'eccezione sostituisce l'intera giornata (non si fonde con la settimana
  per fasce orarie come le eccezioni BACnet).
- Non è prevista l'esportazione di un programma in un programma orario
  BACnet di un dispositivo: per quello si usa il modulo `schedules`.
