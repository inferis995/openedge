# Rilevamento e diagnosi dei guasti HVAC (FDD)

Il modulo `fdd` del pacchetto **Edifici/BMS**
([MODULES.md](../reference/MODULES.md), richiede `equipment`, attivo per
impostazione predefinita) trova i guasti dell'impianto HVAC di un edificio —
unità di trattamento aria, ventilconvettori, cassette VAV, gruppi frigo,
caldaie, gruppi di zone — e dice quanto costa ciascuno all'ora, cosa fare e
su cosa si basa. Non aggiunge un secondo motore:

- le **regole** sono condizioni del motore delle regole
  ([CALCULATED_TAGS.md](CALCULATED_TAGS.md)), valutate da engine-historian
  come ogni regola, con la loro persistenza;
- un guasto è un **allarme ISA-18.2** di tipo `fdd` ([ALARMS.md](ALARMS.md)),
  riconosciuto, accantonato, escalato e notificato come ogni allarme;
- il suo **costo** viene dalle tariffe del pacchetto **Energia** quando quel
  modulo è attivo ([ENERGY.md](ENERGY.md)), altrimenti da un prezzo
  configurato;
- un clic apre il suo **ordine di lavoro** nel CMMS ([CMMS.md](CMMS.md));
- la **sezione di report** `fdd_faults` e il modello fornito
  `fdd-faults-by-cost` passano per il registro dei report
  ([REPORTS.md](REPORTS.md)).

Codice: [`internal/fdd`](../../internal/fdd) (libreria, costruzione delle
condizioni, rielaborazione sullo storico, costo, rilevatore che apprende,
store, sezione di report), handler in
[`internal/handlers/fdd.go`](../../internal/handlers/fdd.go), cablaggio e job
in [`services/core-api/buildings.go`](../../services/core-api/buildings.go),
tabelle in [`internal/db/buildings.go`](../../internal/db/buildings.go). UI:
**Edifici → Guasti HVAC** (`/fdd`) e **Apparecchi diagnosticati**
(`/fdd/equipment`).

In fondo alla pagina: [BACnet/IP](#bacnetip), il driver che legge e comanda la
rete di un edificio, [KNXnet/IP](#knxnetip), quello del bus KNX, e
[M-Bus](#m-bus), quello dei contatori.

## Unità, modelli e ruoli

Un'**unità** è un'apparecchiatura: un nome, un **modello** (`ahu`, `fcu`,
`vav`, `chiller`, `boiler`, `zone_group`), i suoi **ruoli** associati a tag
(`supply_temp` → tag 12, `heating_valve` → tag 14…), la sua potenza nominale
e la potenza dei suoi ventilatori (kW, per il costo), facoltativamente la
macchina che rappresenta (per il namespace), un contatore di energia
(pacchetto Energia) e se il rilevatore che apprende la sorveglia.

I ruoli sono quelli dei modelli di apparecchiatura (`internal/equipment`:
`supply_temp`, `supply_temp_sp`, `heating_valve`… dell'UTA; i modelli di
ventilconvettore, cassetta VAV e caldaia sono stati aggiunti con questo
modulo) più i pochi che servono solo alle regole: `mixed_temp`,
`outdoor_damper_fb`, `filter_dp`, `occupancy` (lo stato dello schedule
BACnet o di un punto di occupazione) e `schedule_value` (il valore che lo
schedule BACnet scrive, per riconoscere una forzatura). Un gruppo di zone
associa `heating_1…8` e `cooling_1…8`. `POST /api/fdd/match` propone le
associazioni dai punti di un gateway (lo stesso riconoscimento di nomi e
unità dei modelli di apparecchiatura, abbreviazioni Desigo comprese); la
persona conferma.

Salvare un'unità scrive ogni regola del suo modello i cui ruoli sono
associati come regola di automazione (`template` `fdd:{unit}:{rule}`, la sua
condizione con i tag dell'unità, `for` = la persistenza della regola, rientro
dopo un quarto di essa — al massimo cinque minuti — e un'azione di tipo
`fdd`); una regola a cui manca un ruolo indica quale (`missing:
mixed_temp`), una regola disattivata esce dal motore. L'API delle regole
rifiuta di modificare o cancellare queste regole (`409 fdd_rule`) e nessun
altro può scrivere un'azione `fdd`: si modificano per unità,
`PUT /api/fdd/equipment/{id}/rules/{key}` (`enabled`, `severity`, `for_s`,
`params`).

## Un guasto

Quando il motore segnala che una regola è diventata **attiva**, core-api
(`runRuleAction`) apre il guasto, salvo che ne sia già attivo uno per
quell'unità e quella regola:

| Campo | |
|---|---|
| `severity` | quella della regola (o l'impostazione dell'unità) |
| `started_at` | quando la condizione ha iniziato a essere vera (attivazione − persistenza) |
| `waste_kw` | la quota della potenza dell'unità attribuita alla regola: `nominal × N + fans × F` |
| `price_eur_kwh`, `price_source` | `energy`: la tariffa elettrica del sito dell'unità (o dell'organizzazione) valida quel giorno, nella fascia del momento, quota fissa compresa; `configured`: i €/kWh delle impostazioni FDD |
| `cost_per_hour` | `waste_kw × price` |
| `evidence` | i tag della regola (ruolo, alias, unità), la finestra temporale in cui guardarli (`from` = inizio − la finestra della regola), la condizione |
| `action_it/en` | l'azione raccomandata |
| `alarm_event_id` | l'allarme ISA-18.2 (tipo `fdd`) registrato sotto il primo tag delle evidenze, diffuso come ogni allarme |
| `work_order_id` | l'ordine di lavoro CMMS, una volta aperto |

Quando il pacchetto Energia è attivo e l'unità ha un contatore che legge una
potenza, la potenza del contatore sostituisce quella nominale. Con il
pacchetto spento (o senza tariffa) la stima ricade sul prezzo configurato: un
guasto non fallisce mai per mancanza di un prezzo.

L'FDD non scrive mai sull'impianto: un guasto raccomanda un'azione, una
persona o un ordine di lavoro la esegue. Non c'è nessuna firma da chiedere
qui; la chiusura dell'ordine di lavoro può essere firmata
(docs/modules/CMMS.md).

Quando la regola **rientra**, il guasto diventa `cleared` e il suo allarme
rientra. I guasti attivi sono elencati per costo orario, dal più alto
(`GET /api/fdd/faults`); `cost_so_far` è il costo orario per le ore di
attività.

## Il rilevatore che apprende

Generico, senza tarature per sito: ogni unità è modellata sul **proprio
storico**. Per un'UTA, una regressione lineare della temperatura di mandata
su ciò che la determina (le valvole caldo e freddo, l'aria esterna o
miscelata, il setpoint — quelli associati); per un ventilconvettore o una
VAV, la temperatura della zona sul suo setpoint e sulle valvole o sulla
serranda; per un gruppo frigo o una caldaia, l'acqua di mandata sul suo
setpoint e sul ritorno.

- **Addestramento**: gli ultimi `learning_days` (14) giorni di storico in
  intervalli di 5 minuti (medie pesate nel tempo, sample and hold), solo
  mentre l'unità è in marcia (ventilatore o stato di marcia), stimati con
  minimi quadrati iterativamente ripesati con pesi di Huber, così i guasti
  già presenti nello storico pesano poco. I residui danno un centro e una
  scala robusti (mediana, 1,4826 × MAD). Almeno 200 intervalli; il modello è
  conservato con l'unità e riaddestrato una volta al giorno.
- **Valutazione**: ogni pochi minuti i residui degli ultimi intervalli
  diventano z-score robusti; **tre consecutivi oltre 4 σ dallo stesso lato**
  sono una deviazione, un guasto `learned_deviation` (origine `learned`) con
  una **confidenza** in 0…1: quanto bene il modello spiega l'unità (R² da 0,3
  a 0,9), su quanti dati ha appreso, quanto oltre il limite. Rientrato entro
  3 σ, il guasto rientra.
- **Spiegabile**: le evidenze riportano il valore atteso come somma di
  contributi con nome (`baseline`, `heating_valve`, `outdoor_temp`…), il
  valore misurato e la deviazione in σ. Un modello con R² sotto 0,5 non
  valuta nulla.
- **Economico**: un sistema lineare 6×6 per iterazione su qualche migliaio
  di righe, una volta al giorno per unità.

Validato su dati simulati in `internal/fdd/learn_test.go`: due settimane di
un'UTA con rumore e sei ore di un guasto di batteria nello storico; i
coefficienti risultano quelli dell'impianto, un giorno normale non solleva
nulla, una deriva di 2,5 °C di una sonda è segnalata entro tre intervalli
con una confidenza superiore a 0,6.

## Persistenza e rielaborazione sullo storico

`POST /api/fdd/equipment/{id}/replay {"hours": 24}` valuta le regole
dell'unità sul suo storico esattamente come farebbe il motore (stessa
espressione, stesse finestre, stessa macchina a stati con la persistenza) e
restituisce gli episodi che ciascuna avrebbe sollevato: per verificare
associazioni e parametri di un'unità prima di fidarsene. I test unitari
eseguono ogni regola della libreria allo stesso modo su serie sintetiche
(`internal/fdd/rules_test.go`: un giorno di funzionamento normale non solleva
nulla, il guasto iniettato nel pomeriggio viene trovato entro il giorno).

## Sul namespace

Per un'unità associata a una macchina
([ADR 0001](../adr/0001-unified-namespace.md)):

- `…/{machine}/_events/fault`: ogni guasto aperto o rientrato (`fault_id`,
  `equipment`, `rule`, `name`, `source`, `event`, `status`, `severity`,
  `cost_per_hour`, `currency`, `confidence`, `since`, `ts`);
- `…/{machine}/_faults`, retained: i guasti attivi e il loro costo orario
  totale (`count`, `cost_per_hour`, `currency`, `faults[]`), ripubblicato
  ogni minuto quando cambia.

## API

Tutto sotto `/api/fdd`, `RequireModule(fdd)`, limitato all'organizzazione
del chiamante; le modifiche spettano agli amministratori.

| Metodo | Percorso | |
|---|---|---|
| GET | `/templates` | modelli con i loro ruoli e regole |
| GET | `/rules` | la libreria |
| POST | `/match` | `{gateway_id, prefix, template}`: associazioni proposte |
| GET/PUT | `/settings` | `price_eur_kwh`, `currency`, `learning_enabled`, `learning_days` |
| GET/POST | `/equipment` | unità; creazione (`name`, `template`, `roles`, `params`, `nominal_kw`, `fan_kw`, `asset_id`, `meter_id`, `learning`, `rules: {key: {enabled, severity, for_s, params}}`) |
| GET/PUT/DELETE | `/equipment/{id}` | una con le sue regole e il suo modello; sostituzione; cancellazione (le sue regole escono dal motore, i suoi allarmi rientrano) |
| PUT | `/equipment/{id}/rules/{key}` | una regola dell'unità |
| POST | `/equipment/{id}/replay` | le regole sullo storico |
| POST | `/equipment/{id}/learn` | riaddestra subito e valuta |
| GET | `/faults?status=&equipment_id=&from=&to=` | guasti, gli attivi per costo |
| GET | `/faults/{id}` | uno |
| POST | `/faults/{id}/work-order` | il suo ordine di lavoro CMMS (modulo `cmms`; 403 se spento, 409 con quello aperto) |

CLI: `openedge fdd rules|templates|equipment|create|faults|work-order|replay|learn`.
MCP: `list_fdd_rules`, `list_fdd_equipment`, `create_fdd_equipment`,
`list_fdd_faults`, `create_work_order_from_fault`, `replay_fdd_rules`.

## Modulo spento

Le route rispondono 403 `module_disabled`; le transizioni delle regole di
un'organizzazione senza il modulo non aprono nulla (l'esito lo segnala); il
job di apprendimento e i riepiloghi `_faults` la saltano; la sezione di
report segnala che il modulo è spento. Spegnere `equipment` spegne anche
`fdd`. Nulla viene cancellato.

## Il test di accettazione

`test/acceptance/buildings.sh`: `bldsim.py` (BACpypes3) esegue il modello di
un'UTA come dispositivo BACnet letto tramite il driver reale. Con la
persistenza ridotta a 4 s e le finestre a 20 s, 45 s di funzionamento
normale non sollevano alcun guasto; poi cinque guasti iniettati uno alla
volta (riscaldamento e raffreddamento simultanei, ventilatore fuori orario,
filtro intasato, retroazione della serranda bloccata, sonda di mandata
congelata mentre un fronte freddo sposta l'aria esterna) sono ciascuno
rilevato dalla propria regola e da nessun'altra, con il suo costo, il suo
allarme `fdd` e i suoi eventi sul namespace, e rientrano quando rimossi.

## Riferimento delle regole

Parametri predefiniti; le finestre sono in secondi. I ruoli sono indicati per
nome; `a|b` significa l'uno o l'altro. Ogni parametro e la persistenza
possono essere modificati per unità.

### `ahu_heating_valve_no_effect` — Valvola caldo aperta senza effetto

La valvola della batteria calda è aperta oltre la soglia, la mandata resta sotto il setpoint e non si muove.

- Modelli: ahu · gravità **warning** · persistenza 900 s
- Condizione (ahu): `supply_fan > 0.5 && min(heating_valve, "900s") >= 80 && supply_temp < supply_temp_sp - 2 && (max(supply_temp, "900s") - min(supply_temp, "900s")) < 1`
- Parametri: `valve_min` 80 %, `dev` 2 °C, `band` 1 °C, `window_s` 900 s
- Spreco: 0,1 × nominale
- Azione: Verificare l'attuatore e la valvola (bloccata chiusa?), la pompa e la temperatura dell'acqua calda.

### `ahu_cooling_valve_no_effect` — Valvola freddo aperta senza effetto

La valvola della batteria fredda è aperta oltre la soglia, la mandata resta sopra il setpoint e non si muove.

- Modelli: ahu · gravità **warning** · persistenza 900 s
- Condizione (ahu): `supply_fan > 0.5 && min(cooling_valve, "900s") >= 80 && supply_temp > supply_temp_sp + 2 && (max(supply_temp, "900s") - min(supply_temp, "900s")) < 1`
- Parametri: `valve_min` 80 %, `dev` 2 °C, `band` 1 °C, `window_s` 900 s
- Spreco: 0,1 × nominale
- Azione: Verificare l'attuatore e la valvola (bloccata chiusa?), la pompa e l'acqua refrigerata.

### `simultaneous_heat_cool` — Riscaldamento e raffreddamento simultanei

Le valvole caldo e freddo dello stesso apparecchio sono aperte insieme.

- Modelli: ahu, fcu · gravità **critical** · persistenza 600 s
- Condizione (ahu): `supply_fan > 0.5 && heating_valve > 10 && cooling_valve > 10`
- Parametri: `threshold` 10 %
- Spreco: 0,3 × nominale
- Azione: Verificare la sequenza di regolazione (banda morta tra caldo e freddo), i setpoint e le valvole che trafilano.

### `ahu_economizer_fault` — Economizzatore fuori controllo

La temperatura dell'aria miscelata non è quella che la posizione della serranda esterna dà fra aria esterna e di ripresa.

- Modelli: ahu · gravità **warning** · persistenza 1200 s
- Condizione (ahu): `supply_fan > 0.5 && abs(outdoor_temp - return_temp) >= 4 && abs(mixed_temp - (return_temp + outdoor_damper / 100 * (outdoor_temp - return_temp))) > 2.5`
- Parametri: `tolerance` 2,5 °C, `min_spread` 4 °C
- Spreco: 0,2 × nominale
- Azione: Verificare le serrande (bloccate, tiranteria), l'attuatore e la sonda dell'aria miscelata.

### `damper_stuck` — Serranda bloccata

La posizione letta della serranda non segue il comando.

- Modelli: ahu, vav · gravità **warning** · persistenza 900 s
- Condizione (ahu): `abs(outdoor_damper - outdoor_damper_fb) > 15`
- Parametri: `dev` 15 %
- Spreco: 0,1 × nominale
- Azione: Verificare l'attuatore della serranda, la tiranteria e l'alimentazione.

### `fan_outside_schedule` — Ventilatore acceso fuori orario

Il ventilatore è in marcia mentre il programma orario (BACnet) dice non occupato.

- Modelli: ahu, fcu · gravità **warning** · persistenza 1800 s
- Condizione (ahu): `supply_fan > 0.5 && occupancy < 0.5`
- Parametri: nessuno
- Spreco: 0,2 × nominale + 1 × ventilatori
- Azione: Verificare il comando manuale o la forzatura del ventilatore, il programma orario e il calendario delle festività.

### `ahu_supply_temp_deviation` — Temperatura di mandata lontana dal setpoint

Con il ventilatore in marcia la temperatura di mandata resta lontana dal setpoint.

- Modelli: ahu · gravità **warning** · persistenza 1200 s
- Condizione (ahu): `supply_fan > 0.5 && abs(supply_temp - supply_temp_sp) > 3`
- Parametri: `dev` 3 °C
- Spreco: 0,05 × nominale
- Azione: Verificare la regolazione (parametri PID), le batterie, le valvole e la sonda di mandata.

### `ahu_filter_dp_high` — Filtro intasato

La pressione differenziale sul filtro supera il massimo (o il pressostato del filtro è scattato).

- Modelli: ahu · gravità **warning** · persistenza 600 s
- Condizione (ahu): `supply_fan > 0.5 && filter_dp > 250`
- Parametri: `dp_max` 250 Pa
- Spreco: 0,15 × ventilatori
- Azione: Sostituire o pulire il filtro; verificare il pressostato.

### `ahu_sensor_flatline` — Sonda di mandata bloccata

La temperatura di mandata non cambia mentre le valvole o l'aria esterna si muovono: la sonda è bloccata.

- Modelli: ahu · gravità **warning** · persistenza 600 s
- Condizione (ahu): `supply_fan > 0.5 && (max(supply_temp, "7200s") - min(supply_temp, "7200s")) < 0.05 && ((max(heating_valve, "7200s") - min(heating_valve, "7200s")) > 20 || (max(cooling_valve, "7200s") - min(cooling_valve, "7200s")) > 20 || (max(outdoor_temp, "7200s") - min(outdoor_temp, "7200s")) > 3)`
- Parametri: `eps` 0,05 °C, `valve_move` 20 %, `oat_move` 3 °C, `window_s` 7200 s
- Spreco: 0,05 × nominale
- Azione: Verificare la sonda di mandata, il cablaggio e il modulo d'ingresso del controllore.

### `sensor_out_of_range` — Sonda fuori campo

Una sonda di temperatura legge fuori dal campo fisico (sonda interrotta o in corto). Una lettura di qualità cattiva non decide nulla: per quella ci sono gli allarmi di comunicazione.

- Modelli: ahu · gravità **critical** · persistenza 300 s
- Condizione (ahu): `(supply_temp < 0 || supply_temp > 60) || (return_temp < -40 || return_temp > 60) || (outdoor_temp < -40 || outdoor_temp > 60) || (mixed_temp < -40 || mixed_temp > 60)`
- Parametri: `supply_lo` 0 °C, `supply_hi` 60 °C, `other_lo` -40 °C, `other_hi` 60 °C
- Spreco: —
- Azione: Verificare la sonda indicata nelle evidenze e il suo collegamento.

### `zone_not_reaching_setpoint` — Zona lontana dal setpoint

Durante l'occupazione la temperatura della zona resta lontana dal setpoint.

- Modelli: fcu, vav · gravità **warning** · persistenza 2700 s
- Condizione (fcu): `occupancy > 0.5 && abs(zone_temp - zone_temp_sp) > 1.5`
- Parametri: `dev` 1,5 °C
- Spreco: 0,1 × nominale
- Azione: Verificare valvole e serrande del terminale, la portata d'aria, i carichi della zona e la sonda ambiente.

### `vav_airflow_low` — Portata VAV insufficiente

Con la serranda tutta aperta la portata resta sotto il setpoint.

- Modelli: vav · gravità **warning** · persistenza 900 s
- Condizione (vav): `damper >= 90 && airflow < 0.7 * airflow_sp`
- Parametri: `ratio` 0,7 , `damper_min` 90 %
- Spreco: 0,05 × nominale
- Azione: Verificare la pressione nel canale, la sonda di portata e la serranda.

### `setpoint_override_unoccupied` — Setpoint forzato fuori occupazione

Fuori occupazione il setpoint non segue il programma orario BACnet (o resta a un valore di comfort).

- Modelli: ahu, fcu, vav · gravità **warning** · persistenza 1800 s
- Condizione (ahu): `occupancy < 0.5 && abs(supply_temp_sp - schedule_value) > 0.5`
- Parametri: `dev` 0,5 °C, `unoccupied_max` 18 °C
- Spreco: 0,15 × nominale
- Azione: Rilasciare la forzatura del setpoint (priorità BACnet) e verificare il programma orario.

### `chiller_supply_deviation` — Acqua refrigerata sopra il setpoint

Con il gruppo in marcia la mandata dell'acqua refrigerata resta sopra il setpoint.

- Modelli: chiller · gravità **warning** · persistenza 1800 s
- Condizione (chiller): `run > 0.5 && chw_supply_temp - setpoint > 1.5`
- Parametri: `dev` 1,5 °C
- Spreco: 0,1 × nominale
- Azione: Verificare la carica del refrigerante, gli scambiatori, la portata d'acqua e i limiti di capacità.

### `chiller_low_delta_t` — Salto termico basso (low ΔT)

La differenza fra ritorno e mandata dell'acqua refrigerata è sotto il minimo: troppa portata per il carico.

- Modelli: chiller · gravità **warning** · persistenza 3600 s
- Condizione (chiller): `run > 0.5 && chw_return_temp - chw_supply_temp < 2.5`
- Parametri: `min_dt` 2,5 °C
- Spreco: 0,15 × nominale
- Azione: Verificare le valvole a tre vie e i bypass, la portata delle pompe e le batterie sporche.

### `boiler_supply_deviation` — Acqua calda sotto il setpoint

Con la caldaia in marcia la mandata resta sotto il setpoint.

- Modelli: boiler · gravità **warning** · persistenza 1800 s
- Condizione (boiler): `run > 0.5 && setpoint - hw_supply_temp > 5`
- Parametri: `dev` 5 °C
- Spreco: 0,1 × nominale
- Azione: Verificare il bruciatore, la combustione, la portata e la sonda di mandata.

### `boiler_warm_weather` — Caldaia accesa con clima caldo

La caldaia è in marcia con l'aria esterna sopra il limite di riscaldamento.

- Modelli: boiler · gravità **warning** · persistenza 3600 s
- Condizione (boiler): `run > 0.5 && outdoor_temp > 20`
- Parametri: `t_max` 20 °C
- Spreco: 0,5 × nominale
- Azione: Verificare il limite estivo (curva climatica), le richieste di calore e il programma orario.

### `zones_simultaneous_heat_cool` — Zone che si scaldano e si raffreddano insieme

Nello stesso gruppo una zona riscalda mentre un'altra raffredda.

- Modelli: zone_group · gravità **warning** · persistenza 1800 s
- Condizione (zone_group): `occupancy > 0.5 && max(heating_1, heating_2) > 10 && max(cooling_1, cooling_2) > 10`
- Parametri: `threshold` 10 %
- Spreco: 0,2 × nominale
- Azione: Allineare i setpoint delle zone e le bande morte; verificare zone esposte o sonde mal posizionate.

## BACnet/IP

Regolatori, UTA, gruppi frigo, contatori e supervisori che parlano BACnet/IP
(ASHRAE 135, UDP 47808). Un gateway è una rete: legge tutti i dispositivi che
i suoi tag nominano, anche dietro un router BACnet (MS/TP).

### Prima, sui dispositivi

1. Ogni dispositivo ha un numero (*device instance*) unico in tutta la rete, e
   la stessa porta UDP di OpenEdge.
2. I dispositivi si trovano con un broadcast, che non passa da una sottorete
   all'altra. Per una rete diversa: `bbmd_address`, se c'è un BBMD che accetta
   *foreign device*, oppure l'indirizzo di ciascuno in `device_addresses`.
3. Per ricevere gli allarmi appena succedono, l'indirizzo di OpenEdge va nella
   *recipient list* delle Notification Class. Senza, arrivano lo stesso
   all'interrogazione successiva (`alarm_poll_s`).
4. Per comandare, la priorità scelta (`write_priority`) deve essere libera: il
   programma del regolatore di solito scrive alla 16, l'operatore alla 8.

### Connessione

```json
{"local_ip": "10.0.0.2", "cov_enabled": true, "writes_enabled": true}
```

Vuota va bene per leggere una rete dove i dispositivi rispondono al broadcast.

| Campo | Predefinito | |
|---|---|---|
| `local_ip`, `local_port` | tutte, 47808 | la scheda di rete e la porta da cui si parla |
| `broadcast_address` | quello della scheda | dove si chiede chi c'è |
| `bbmd_address`, `bbmd_ttl_s` | —, 600 | il BBMD a cui registrarsi e per quanto (30–65535 s); la registrazione si rinnova da sola |
| `device_instance` | — | il dispositivo dei tag che non ne nominano uno |
| `host` | — | l'indirizzo di quel dispositivo, se non lo si vuole cercare |
| `device_addresses` | — | indirizzi fissi: `{"1001": "10.0.0.5"}` o `1001=10.0.0.5, 1002=10.0.0.9@12:0a` |
| `discovery_targets` | — | altri indirizzi a cui chiedere chi c'è, uno per uno |
| `discovery_wait_s` | 5 | quanto si aspettano le risposte in una scansione (1–120) |
| `timeout_ms`, `retries` | 3000, 2 | quanto si aspetta una risposta, e quante volte si richiede |
| `cov_enabled`, `cov_lifetime_s` | no, 300 | farsi avvisare dei cambiamenti (COV), e la durata dell'iscrizione (60–86400 s) |
| `writes_enabled`, `write_priority` | no, 10 | permettere i comandi, e a quale priorità (8–16) |
| `alarms_enabled`, `alarm_poll_s` | sì, 30 | prendere gli allarmi dei dispositivi, e ogni quanto chiederli (5–3600 s; 0: solo le notifiche) |
| `alarm_auto_tags` | sì | creare il tag di un punto in allarme che non ne ha uno |
| `trend_recovery`, `trend_recovery_h` | sì, 72 | riempire i vuoti dello storico dai Trend Log, fino a quante ore indietro (1–168) |
| `network_mode` | `host` | il driver sta sulla rete della macchina, per sentire i broadcast. `bridge`: sulla rete di Docker, e basta solo se i dispositivi hanno un indirizzo scritto o c'è un BBMD |

Un indirizzo si scrive `10.0.0.5`, con `:porta` se non è 47808 e con
`@rete:mac` per un dispositivo dietro un router. `backup`, `simulation` e
`stale_after_s` valgono come per ogni driver
([README.md](../drivers/README.md)).

### Indirizzi

`dispositivo/tipo:istanza`, e `/proprietà` se non è il valore attuale.

| Indirizzo | |
|---|---|
| `1001/AI:3` | il valore (*present-value*) dell'ingresso analogico 3 del dispositivo 1001 |
| `AV:12` | senza dispositivo: quello di `device_instance` |
| `1001/analog-value:12`, `1001/2:12` | il tipo per nome o per numero, anche proprietario |
| `1001/AI:3/reliability` | un'altra proprietà, per nome o per numero |
| `1001/AV:1/priority-array[8]` | un elemento di una lista: il comando dell'operatore |
| `1001/MSV:1/state-text[2]` | il testo dello stato 2 |

| Oggetto | Tipo del tag |
|---|---|
| `AI` `AO` `AV`, `loop`, `pulse-converter` | `REAL` |
| `LAV` | `LREAL` |
| `BI` `BO` `BV` | `BOOL` |
| `MSI` `MSO` `MSV` (dallo stato 1), `IV` | `DINT` |
| `PIV`, `ACC` | `UDINT` |
| `CSV` | `STRING` |

Un analogico accetta ogni tipo numerico. Un tipo che non può contenere il
punto viene rifiutato al salvataggio, con quello da usare.

**Scansione.** Dal gateway si chiede alla rete chi c'è e che punti ha: nome,
descrizione, unità, testi degli stati. I punti scelti diventano tag tutti
insieme o, se uno non va bene, nessuno. La lettura intanto continua.

### Letture

Ogni tag si legge al suo tempo. I punti di un dispositivo si chiedono insieme,
in messaggi grandi quanto lui accetta; se non conosce la lettura multipla si
chiedono uno alla volta. I dispositivi si leggono in parallelo: uno lento o
spento non ritarda gli altri.

- Un dispositivo che tace rende `comm_failure` solo i suoi tag. Si cerca di
  nuovo dopo 5 secondi, poi a pause sempre più lunghe fino a un minuto, e
  subito se si annuncia. Il gateway è scollegato quando non risponde nessuno.
- Un oggetto o una proprietà che non c'è, o un indirizzo dove risponde un
  dispositivo con un altro numero, è `config_error`.
- Un punto in *fault* è cattivo, con la sua *reliability*: `sensor_failure` se
  è il sensore (assente, fuori campo, filo rotto, in corto), `comm_failure` se
  il regolatore ha perso il modulo, altrimenti `device_error`.
- Un punto forzato a mano o fuori servizio è incerto, `manual`.

**COV.** Con `cov_enabled` il dispositivo manda i cambiamenti e il punto non si
interroga più al suo tempo. L'iscrizione si rinnova a metà della sua durata, e
subito se il dispositivo si riavvia. Per sicurezza una parte dei punti si legge
comunque ogni 20 secondi, tutti entro 5 minuti: così si scopre un dispositivo
spento e si corregge un avviso perso. I punti che il dispositivo non vuole
segnalare (molti hanno un numero massimo di iscrizioni) si leggono al loro
tempo.

### Scritture

Spente finché non si mette `writes_enabled`. Si comanda il valore attuale di
uscite e valori (`AO` `AV` `BO` `BV` `MSO` `MSV` `IV` `PIV` `LAV` `CSV`), mai
di ingressi e oggetti antincendio (*life safety*).

Il comando va alla priorità configurata e resta lì finché non si **rilascia**:
allora il punto torna a chi lo tiene a una priorità più bassa, o al suo valore
di riposo. Le priorità da 1 a 7 (sicurezza, apparecchi critici, tempi minimi)
non sono di un supervisore e non si possono scegliere.

Dopo ogni scrittura si rileggono il valore e le priorità, per al più 2 secondi:
anche quando il dispositivo non ha confermato, perché può aver eseguito lo stesso.
Se una priorità più alta tiene il punto, la scrittura risulta non riuscita e
dice quale e con che valore; il comando resta nel dispositivo e avrà effetto
quando quella si libera. Ogni comando è nel registro delle attività.

### Allarmi, Trend Log, programmi orari

**Allarmi.** Gli allarmi dei dispositivi (*event notification* e l'elenco
degli eventi attivi) diventano allarmi di OpenEdge con l'ora del dispositivo,
e rientrano quando l'oggetto torna normale. La gravità viene dalla priorità
dell'evento: fino a 63 critica, fino a 127 avviso, oltre informativa. Un
riconoscimento fatto qui arriva al dispositivo, e viceversa. Si chiedono ai
dispositivi che almeno un tag legge.

**Trend Log.** Quando un dispositivo torna a rispondere, quello che ha
registrato nel frattempo dei punti dei tag entra nello storico con l'ora del
dispositivo e la sorgente `bacnet_trendlog`. Si riempie soltanto il vuoto,
fino a `trend_recovery_h` ore indietro: rifarlo non crea doppioni. Il
dispositivo non dice il suo fuso orario: si ricava dal suo orologio, che deve
essere giusto.

**Programmi orari.** Schedule e Calendar si leggono e si cambiano dentro il
dispositivo (modulo `schedules`, [Moduli](../reference/MODULES.md)): la
settimana, le eccezioni, le date. Dopo una modifica si rileggono, e quello che
si vede è quello che il dispositivo tiene. Serve `writes_enabled`.

### Limiti

- Solo BACnet/IP su IPv4: non BACnet/SC né BACnet Ethernet. MS/TP attraverso
  un router.
- Una porta UDP per rete: due gateway sulla stessa macchina usano `local_ip` o
  `local_port` diversi.
- Si comanda soltanto il valore attuale, non le altre proprietà.
- Al più 20000 punti per dispositivo in una scansione.

### Verificato con

BACpypes3, implementazione indipendente del protocollo: letture e scritture di
ogni tipo, messaggi corti (128 e 206 byte), un dispositivo senza lettura
multipla, uno in un altro fuso orario, COV, allarmi, Trend Log, programmi
orari, scansione, dispositivo spento e riacceso. La registrazione a un BBMD è
provata solo con un BBMD simulato nei test, i router soltanto con messaggi di
esempio. Un dispositivo vero non è ancora stato provato: prima dell'uso in
impianto conviene leggere un regolatore, comandare un punto senza conseguenze
e rilasciarlo.

## KNXnet/IP

Un impianto KNX letto e comandato attraverso un'interfaccia KNX IP
(tunnelling) o i router KNX IP (routing). Un gateway è un'interfaccia, con
tutto il bus che si vede da lì. Il bus non si interroga: un dispositivo manda
il suo valore quando cambia, e un indirizzo di gruppo vale l'ultimo valore che
gli è stato mandato.

### Prima, in ETS

1. **Un tunnel libero.** L'interfaccia ne ha un numero fisso, spesso da uno a
   cinque, e ogni programma collegato ne occupa uno: ETS, una
   visualizzazione, OpenEdge. Ogni tunnel ha il suo indirizzo individuale.
2. **Tunnelling senza KNX IP Secure.** Se l'interfaccia accetta solo tunnel
   sicuri la connessione viene rifiutata.
3. **Il flag di lettura (L)** sull'oggetto di gruppo che deve rispondere quando
   lo si interroga, uno solo per indirizzo. Senza, il valore arriva soltanto
   quando il dispositivo lo manda.
4. **Le tabelle filtro** degli accoppiatori di linea: un indirizzo usato solo
   da OpenEdge non risulta da nessuna parte e non passa da una linea
   all'altra. Si aggiunge in ETS a un dispositivo fittizio della linea
   dell'interfaccia.
5. **L'esportazione degli indirizzi di gruppo** (tasto destro su «Indirizzi di
   gruppo» → Esporta), in XML o CSV: sul bus un indirizzo non dice né il suo
   nome né il suo tipo.

### Connessione

```json
{"host": "192.168.1.10", "writes_enabled": true}
```

```json
{"mode": "routing", "local_ip": "192.168.1.50", "individual_address": "1.1.250"}
```

| Campo | Predefinito | |
|---|---|---|
| `mode` | `tunnel` | `tunnel` (un'interfaccia KNX IP) o `routing` (i router KNX IP, in multicast) |
| `host`, `port` | —, 3671 | l'interfaccia, per `tunnel` |
| `route_back` | `false` | fra OpenEdge e l'interfaccia c'è un NAT: le risposte tornano da dove è venuta la domanda |
| `local_ip` | scelto dal sistema | l'indirizzo di questa macchina da cui parlare, se ne ha più di uno. Per `routing` conviene scriverlo |
| `multicast_group` | 224.0.23.12 | il gruppo dei router, per `routing` |
| `individual_address` | 15.15.250 | l'indirizzo di OpenEdge sul bus, per `routing`: libero, e della linea del router. In un tunnel lo dà l'interfaccia |
| `telegrams_per_s` | 20 | quanti telegrammi al secondo può causare il driver, da 1 a 50. Una lettura ne conta due |
| `read_on_start` | `true` | alla connessione chiede il valore di ogni indirizzo |
| `writes_enabled` | `false` | permette i comandi |
| `monitor` | `true` | tiene l'elenco degli indirizzi visti sul bus |
| `network_mode` | `host` | il driver sta sulla rete della macchina. `bridge`: sulla rete di Docker, e servono `tunnel` e `route_back` |

`backup`, `simulation` e `stale_after_s` valgono come per ogni driver
([README.md](../drivers/README.md)).

### Indirizzi

L'indirizzo di gruppo, `:` e il tipo di dato. Il bus non dice il tipo: scritto
sbagliato, il valore è sbagliato.

| Indirizzo | |
|---|---|
| `1/2/3:9.001` | una temperatura |
| `1/4/1:1.001>1/4/0` | letto su `1/4/1` (lo stato) e comandato su `1/4/0` |
| `1/515:9.001`, `2563:9.001` | lo stesso indirizzo nella forma a due livelli e in quella libera |
| `1/2/3:DPST-9-1` | il tipo come lo scrive ETS |

| Tipo di dato | Tipo del tag | |
|---|---|---|
| 1 | `BOOL` | |
| 2, 3 | `INT` | comando con priorità (0–3), passo di un dimmer (0–15) |
| 5.001, 5.003 | `REAL` | percentuale, angolo |
| 5, 6 | `INT` | un byte, senza o con segno |
| 7, 8 | `UINT`, `INT` | due byte. I tempi in decine e centinaia di ms (7.003, 7.004, 8.003, 8.004) sono in ms, in un `DINT`; 8.010 è una percentuale, in un `REAL` |
| 9 | `REAL` | due byte in virgola mobile: temperatura, umidità, lux |
| 10, 11, 19 | `STRING` | `Mon 08:30:00`, `2026-12-24`, `2026-12-24 08:30:00` |
| 12, 13 | `UDINT`, `DINT` | contatori ed energia. 13.002 (portata) è un `REAL` |
| 14 | `REAL` | quattro byte in virgola mobile: potenza, tensione |
| 16 | `STRING` | 14 caratteri |
| 17, 18 | `INT` | una scena, da 1 a 64 come in ETS. Con 18, da 129 a 192 la memorizza invece di richiamarla |
| 20, 21, 22 | `INT`, `INT`, `UINT` | un modo (20.102: 1 comfort, 2 standby, 3 economia, 4 protezione), dei bit |
| 29 | `LINT` | energia, otto byte |
| 232 | `DINT` | un colore, `0xRRGGBB` |

Un tipo numerico si può sempre leggere anche in un `REAL`. Un tag che non può
contenere i valori del suo tipo di dato viene rifiutato al salvataggio, con la
spiegazione.

### Creare i tag

Dalla pagina del gateway, con `openedge gateways knx import` o con
`POST /api/gateways/{id}/knx/import`, si carica il file esportato da ETS: ogni
indirizzo diventa un tag con il suo nome, il tipo e l'unità. Quelli che un tag
ce l'hanno già si saltano; se il nome è già di un altro tag si aggiunge
l'indirizzo; quelli senza tipo in ETS, o con uno che non si legge, sono
elencati a parte. Stato e comando in ETS sono due indirizzi: la coppia
(`>`) si scrive a mano.

**Il monitor del bus** (`openedge gateways knx seen`, `GET …/knx/seen`) mostra ogni
indirizzo passato sul bus, anche senza tag: gli ultimi byte, chi li ha
mandati, quante volte. Si aggiorna ogni 10 secondi. È il modo per trovare
quello che manca in ETS e per controllare che un sensore trasmetta.

### Letture

**Alla connessione** il driver chiede il valore di ogni indirizzo, uno dopo
l'altro, al ritmo di `telegrams_per_s`: con 20, dieci indirizzi al secondo,
un minuto per 600. Il bus porta circa 40 telegrammi al secondo per tutti: alzare
il ritmo toglie spazio ai pulsanti. Aggiungere un tag non riapre il tunnel e
non richiede quello che si sa già.

**Un indirizzo che non risponde** non è un errore: di solito non ha il flag di
lettura. Il suo tag resta in attesa finché il dispositivo non manda un valore.

**Un tag con il suo `scan_rate_ms`** viene chiesto a quel ritmo, oltre ad
ascoltare; il tempo di lettura del gateway invece non conta. Serve per i
dispositivi che non trasmettono da soli. Qui il silenzio è un errore: due
domande di fila senza risposta sono `comm_failure`. Per accorgersi di un
sensore che ha smesso di trasmettere senza caricare il bus c'è
`stale_after_s`.

**Il codice `7FFF`**, che nei tipi 9 (e 8.010) vuol dire «non ho un valore», è
`sensor_failure`. Un valore di un'altra lunghezza da quella del tipo scritto
nell'indirizzo è `config_error`.

**Quando cade il collegamento** tutti i tag diventano `comm_failure` e il
driver riprova, prima dopo un secondo e poi al più ogni 30. Quando torna
richiede tutto: chi risponde è di nuovo buono, chi non risponde torna con
l'ultimo valore noto, ma incerto (`stale`), finché non parla. Un'interfaccia
spenta si nota in due secondi se c'è qualcosa da chiedere o da scrivere,
altrimenti in non più di 70. Se ha esaurito i tunnel o non è collegata al bus,
la diagnostica del gateway lo dice.

### Comandi

Con `writes_enabled` un valore si manda all'indirizzo di comando. L'interfaccia
conferma che il telegramma è andato sul bus e che qualcuno l'ha preso: se non
succede, il comando risulta non riuscito. Poi si guarda l'indirizzo di stato:

- se dice il valore mandato, il comando è confermato. Se in un secondo non
  dice nulla, lo si chiede;
- se dice altro, il comando risulta non riuscito, con il valore che c'è.
  Tapparelle e dimmer (tipi 5) con lo stato separato fanno eccezione: ci
  mettono del tempo, e il valore arriva quando arrivano;
- se nessuno risponde, l'esito dice soltanto che il telegramma è partito. È il
  caso delle scene.

Un valore si arrotonda a quello che il tipo può portare: 21,53 °C viaggia come
21,54. In routing non c'è conferma: vale solo quello che dice lo stato.

### Limiti

- Non KNX IP Secure né KNX Data Secure, e niente tunnelling su TCP: solo UDP.
- Niente interfacce USB o seriali: serve un'interfaccia o un router IP.
- I tipi di dato che non sono in tabella (4, 15, 26, 27, 206 e gli altri
  composti) non si leggono.
- Il driver non risponde alle letture degli altri dispositivi.
- Un gateway KNX non compare con marca e modello nell'inventario OT.

### Verificato con

xknx 4.1, implementazione indipendente del protocollo: tunnelling, routing,
lettura di ogni tipo, comandi, stato, interfaccia spenta e riaccesa, e i valori
di tutti i suoi tipi numerici confrontati con i nostri (tranne 13.002, dove
xknx segue un'altra scala da quella delle specifiche). Un'interfaccia simulata
nei test, che controlla ogni telegramma, per conferme perse, telegrammi
ripetuti o fuori ordine, tunnel esauriti, NAT, bus scollegato. Un impianto vero
non è ancora stato provato: prima dell'uso conviene leggere qualche indirizzo,
confrontarlo con il monitor di gruppo di ETS e comandare una luce.

## M-Bus

Contatori di calore, acqua, gas ed elettricità collegati a un bus a due fili
(EN 13757-2 e -3), letti attraverso un convertitore di livello in rete o su
porta seriale. Un gateway è un bus. Per i contatori via radio c'è il
[wireless M-Bus](../drivers/DRIVERS.md#wireless-m-bus-en-13757-4-oms).

### Prima, sul bus

1. **Il convertitore di livello** alimenta il bus e basta per un certo numero
   di contatori. In rete deve essere un server TCP che passa i byte così come
   sono (*TCP server*, *raw*, trasparente), con la porta seriale a 8 bit,
   parità pari, 1 bit di stop.
2. **La velocità** è una sola per tutto il bus, di solito 2400. Con il
   convertitore in rete si imposta anche lì, uguale.
3. **Un indirizzo primario diverso** per ogni contatore, da 1 a 250. Appena
   installati ce l'hanno tutti a 0: finché non si cambia si leggono con
   l'indirizzo secondario, le otto cifre scritte sul contatore.
4. **Un solo master.** Nessun altro programma può leggere lo stesso bus.
5. **I contatori a batteria** contano le letture: alcuni ne accettano poche al
   giorno, poi non rispondono più fino al giorno dopo. Il numero è nel manuale,
   e il tempo di lettura del gateway ne deve tenere conto.

### Connessione

```json
{"host": "10.0.0.9", "port": 10001, "baud": 2400}
```

```json
{"transport": "serial", "device": "/dev/ttyUSB0", "baud": 2400}
```

| Campo | Predefinito | |
|---|---|---|
| `transport` | `tcp` | `tcp` (convertitore in rete) o `serial` |
| `host`, `port` | —, 10001 | il convertitore in rete |
| `device` | — | la porta seriale: `/dev/ttyUSB0`, meglio `/dev/serial/by-id/…`, che non cambia con l'ordine delle prese |
| `baud` | 2400 | da 300 a 38400. Con il convertitore in rete serve a sapere quanto dura una risposta |
| `timeout_ms` | dalla velocità, almeno 1000 | quanto si aspetta che un contatore cominci a rispondere (100–10000) |
| `time_zone` | `UTC` | il fuso orario degli orologi dei contatori, come `Europe/Rome` |

`backup`, `simulation` e `stale_after_s` valgono come per ogni driver
([README.md](../drivers/README.md)).

### Indirizzi

`contatore/dato`.

| Indirizzo | |
|---|---|
| `5/0` | il primo dato della risposta del contatore con indirizzo primario 5 |
| `12345678/0` | lo stesso, con l'indirizzo secondario: le otto cifre del contatore |
| `5/0413` | il dato con l'intestazione `04 13`, ovunque si trovi nella risposta |
| `12345678/8C1006` | l'energia della tariffa 1: DIF `8C`, DIFE `10`, VIF `06` |

L'**intestazione** di un dato sono i suoi byte DIF, DIFE, VIF e VIFE, in
esadecimale, come nel manuale del contatore: dice la grandezza, l'unità, il
mese, la tariffa. È il modo più sicuro di nominarlo, perché non dipende
dall'ordine. Il posto (da 0) è quello che usa l'importazione.

| Dato | Tipo del tag |
|---|---|
| numeri fino a 6 cifre o 24 bit, virgola mobile | `REAL` |
| 8 cifre o 32 bit e oltre | `LREAL` |
| 64 bit senza decimali | `LINT`, `ULINT` |
| date, matricole, testi | `STRING` |

Con l'intestazione nell'indirizzo, un numero su un tag `STRING` o una data su
un tag numerico vengono rifiutati al salvataggio. I valori sono già nell'unità
che si vede nell'elenco (kWh o MJ, m³, W, m³/h, °C, bar): non serve lo scaling.

**Scansione.** «Scansiona il bus», dal pulsante Contatori del gateway, prova
tutti gli indirizzi primari, poi trova gli altri contatori per numero, una
cifra alla volta: così escono anche due contatori con lo stesso indirizzo
primario. A 2400 baud la prima parte dura qualche minuto, la seconda dipende da
quanti sono i contatori. Intanto la lettura dei tag continua, a turno. Si sceglie un contatore intero
(i suoi valori attuali: non i mesi passati, le tariffe, i massimi, le date)
oppure i singoli dati, e diventano tag tutti insieme.

### Letture

I contatori si leggono uno alla volta, e una lettura serve tutti i tag di quel
contatore. Prima di ogni lettura il contatore viene riportato all'inizio
(SND_NKE), altrimenti alcuni ripetono per sempre la risposta di prima. Se la
risposta è in più telegrammi si leggono tutti.

- **Al più una lettura ogni 10 secondi** per contatore, qualunque tempo
  chiedano i tag. Per i contatori a batteria un'ora è un tempo sensato; per
  quelli alimentati dal bus, un minuto.
- **Un contatore che non risponde** è `comm_failure` solo nei suoi tag, dopo
  una seconda domanda. Si riprova dopo 10 secondi, poi 20, 40, fino a 5
  minuti; gli altri mantengono il loro ritmo.
- **Una risposta rovinata** (somma di controllo sbagliata, due contatori che
  parlano insieme) si chiede di nuovo, fino a tre volte, poi è `comm_failure`.
- **Se non risponde nessuno** è il bus: il gateway è in errore, si riapre la
  connessione e si prova un contatore per volta. Appena uno risponde si
  leggono tutti.
- **Un dato** vuoto, con cifre che non sono cifre (il contatore mostra
  `EEEE`) o dichiarato non valido è `device_error`, `sensor_failure` se è un
  numero in virgola mobile che non è un numero. Gli altri dati del telegramma
  sono buoni. Un dato che il contatore non ha è `config_error`.
- **Lo stato del contatore** vale per tutti i suoi dati: guasto permanente,
  cattivi; batteria scarica, guasto temporaneo o contatore occupato, incerti,
  con `device_error`. Una perdita o un allarme del contatore non toccano la
  misura.
- **L'ora** è quella del contatore quando la manda per quel dato: un
  valore di fine mese ha la data di fine mese, nel fuso di `time_zone`. Un
  orologio mai regolato non viene creduto.

I valori del costruttore (VIF `7F` e `FF`) si leggono come numeri grezzi, e
quelli con un codice che non è nella norma dicono quale. L'uno e l'altro si
possono usare, sapendo dal manuale che cosa sono; un contatore intero non li
importa.

### Limiti

- I contatori si leggono soltanto: niente cambio di indirizzo o di velocità,
  niente azzeramenti, niente comando di valvole.
- La struttura fissa dei primi contatori M-Bus (CI `73`), i telegrammi con il
  byte più significativo per primo (CI `76`) e quelli cifrati non si leggono:
  il tag dice quale formato ha risposto.
- L'indirizzo secondario sono le otto cifre: due contatori con lo stesso numero
  e costruttore diverso si leggono solo con l'indirizzo primario.
- Le date di tipo M (con il fuso orario dentro) non si leggono.

### Verificato con

pyMeterBus, implementazione indipendente del protocollo: le risposte di un bus
simulato con quattro contatori, indirizzi primari e secondari, risposte in più
telegrammi, scansione. Gli esempi della norma, e un bus simulato nei test
(`internal/mbus/mbussim`) che controlla ogni byte che riceve, per contatori
muti o lenti, collisioni, somme sbagliate, convertitori che chiudono la
connessione. Un contatore vero non è ancora stato provato, e nemmeno la porta
seriale di un convertitore vero: prima dell'uso in impianto conviene confrontare
i valori con quelli sul display.
