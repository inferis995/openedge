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
