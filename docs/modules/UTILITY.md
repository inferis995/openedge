# Il pacchetto Utility: telecontrollo, reti idriche, rinnovabili

Un pacchetto verticale ([MODULES.md](../reference/MODULES.md)) per utility e
operatori multi-sito: reti idriche e gas, distribuzione elettrica, impianti
da fonti rinnovabili. Tre moduli, attivi per impostazione predefinita,
spegnibili per organizzazione da un amministratore globale:

| Modulo | Cosa | API | Pagina |
|---|---|---|---|
| `grid` | siti remoti: comunicazione, qualità, ritardi, backlog dello store-and-forward | `/api/utility/sites` | **Utility → Siti remoti** (`/remote-sites`) |
| `water` | distretti: bilancio idrico, portata minima notturna con allarme di perdita; efficienza delle pompe; la libreria idrica dei modelli di apparecchiatura | `/api/utility/water` | **Utility → Reti idriche** (`/water`) |
| `renewables` | impianti FV: performance ratio, rendimenti, disponibilità, sezione di report; rilevamento e import SunSpec su Modbus; il modello della stazione meteo | `/api/utility/pv`, `/api/gateways/:id/sunspec` | **Utility → Fotovoltaico** (`/pv`), pulsante SunSpec su un gateway Modbus |

Ciò su cui il pacchetto si appoggia fa parte del nucleo ed è sempre attivo: i
**driver IEC 60870-5-104 e DNP3** ([DRIVERS.md](../drivers/DRIVERS.md)), i
tag calcolati ([CALCULATED_TAGS.md](CALCULATED_TAGS.md)), il workflow degli
allarmi ISA-18.2 ([ALARMS.md](ALARMS.md)), i report programmati
([REPORTS.md](REPORTS.md)) e i **simboli dello schema unifilare** dei
sinottici.

Con un modulo spento le sue route rispondono `403 module_disabled`, la sua
pagina esce dal menu, i suoi comandi CLI e strumenti MCP segnalano che è
spento, e il suo job salta l'organizzazione (nessuna portata notturna
calcolata, nessun allarme di perdita sollevato). Nulla viene cancellato.

## Siti remoti (`grid`)

`GET /api/utility/sites` elenca ogni sito dell'organizzazione con i suoi
gateway:

| Campo | Da dove viene |
|---|---|
| `status` | `ok`, `degraded` (un tag incerto o cattivo, un backlog in attesa), `down` (il driver segnala errore o offline, o il collegamento di telecontrollo non è connesso), `unknown` (mai segnalato), `disabled`; un sito prende lo stato del suo gateway peggiore |
| `last_contact` | il più recente tra il rapporto di salute del driver, l'ultimo valore arrivato, l'ultima trama dalla stazione |
| `quality` | i tag del gateway per qualità del valore attuale: buona, incerta, cattiva, nessuna |
| `last_source_time`, `last_arrival`, `lag_ms` | l'orario più recente portato da un valore, quando è arrivato, e il ritardo massimo tra i due (una stazione che ha bufferizzato eventi, uno spool in reinvio) |
| `backlog_bytes` | lo spool store-and-forward di un driver di telecontrollo in attesa del broker |
| `link` | per IEC 104 e DNP3: connesso, l'indirizzo in uso (quale della coppia ridondante), ultima trama, ultimo evento, eventi ricevuti, rilevamento |

Gli orari di arrivo sono tenuti in memoria da core-api (ripartono a ogni
riavvio); il collegamento è scritto dai driver in `telecontrol_links` ogni
10 s e a ogni cambiamento, tramite il database, così un sito isolato dal
broker mostra comunque il suo backlog.

**Store-and-forward.** Ogni driver accoda su disco ciò che il broker non può
ricevere e lo reinvia in ordine quando torna disponibile. La coda sta su un
volume per gateway (`openedge-spool-<id gateway>`), che sopravvive agli
aggiornamenti e ai riavvii del driver ed è eliminato con il gateway; oltre
`SPOOL_MAX_BYTES` (64 MB, `.env`) si scartano i valori più vecchi. I valori mantengono l'orario che portano: un evento IEC 104 il
suo CP56Time2a, un evento DNP3 il proprio orario, così dopo un'interruzione
lo storico ha ogni evento all'ora in cui è avvenuto, non a quella in cui è
arrivato.

## Acqua (`water`)

**Distretti.** Un distretto (distretto di misura, DMA) è misurato ai suoi
ingressi e alle sue uscite: tag di misuratori di portata in m³/h
(`measure: "flow"`, predefinito) o di totalizzatori di volume in m³
(`measure: "volume"`).

```json
POST /api/utility/water/districts
{"name": "Distretto Nord", "inputs": [12, 13], "outputs": [14],
 "mnf_threshold_m3h": 5, "night_start_min": 120, "night_end_min": 240,
 "time_zone": "Europe/Rome"}
```

Insieme al distretto viene creato un tag calcolato della sua **portata netta
in ingresso** (`net_inflow_<name>`, ingressi − uscite, m³/h): un valore in
tempo reale per schermate e trend, e il tag su cui è registrato l'allarme di
perdita.

**Bilancio idrico.** `GET …/districts/:id/balance?from&to`: m³ in ingresso,
m³ in uscita, perdite in m³ e % (ingressi − uscite: perdite reali e apparenti
insieme, l'acqua non fatturata del periodo quando le uscite sono le
forniture fatturate), e `coverage`, la quota del periodo in cui ogni
misuratore aveva un valore: il tempo di un gateway scollegato non è portata
zero, è ignoto. Le portate sono integrate nel tempo
([HISTORIAN.md](HISTORIAN.md#come-si-calcola)); i totalizzatori contano il
loro incremento, con azzeramenti e giri del registro. Nulla è contato oltre
adesso, e il tempo dopo l'ultima lettura di un totalizzatore non è ancora
contato per nessun misuratore: con un data logger che trasmette una volta al
giorno, ingressi e uscite sono confrontati sulle stesse ore, e `coverage` dice
quante. Senza dati le cifre sono `null`, non zero.

**Portata minima notturna (MNF).** Tra `night_start_min` e `night_end_min`
(02:00-04:00 per impostazione predefinita, nel fuso del distretto) quasi
nessuno preleva acqua: ciò che continua a entrare è per lo più perdita. La
portata netta in ingresso è mediata su intervalli di `bucket_min` (15)
minuti, pesati nel tempo; gli intervalli in cui un misuratore non ha valore
sono esclusi; il più basso è la MNF della notte, salvata in `water_mnf` con
il suo orario e la media della notte. Dopo ogni notte, ogni dieci minuti
finché non è fatto, il server attivo la calcola per ogni distretto delle
organizzazioni con `water` attivo; se le letture di una notte arrivano dopo
(un data logger che trasmette al mattino), la notte viene ricalcolata, fino a
una settimana indietro. Sopra `mnf_threshold_m3h` solleva un
allarme — `alarm_type` `mnf_leak`, gravità warning, sul tag della portata
netta — che è un normale allarme del workflow: in console, notificato,
riconosciuto con un commento, accantonato, escalato, nei KPI. Una notte di
nuovo sotto la soglia lo fa rientrare. `POST …/districts/:id/mnf/evaluate
{"night": "2026-06-01"}` calcola subito una notte (e solleva o fa rientrare
l'allarme); `GET …/districts/:id/mnf?days=30` elenca le notti.

**Efficienza delle pompe.** `POST /api/utility/water/pump-efficiency
{"alias": "pompa1_kwh_m3", "power_tag_id": 21, "flow_tag_id": 22}` crea un
tag calcolato dell'energia specifica in kWh/m³ (potenza in kW su portata in
m³/h, 0 finché la portata è sotto `min_flow_m3h`, 0,1).

**Libreria idrica.** Modelli di apparecchiatura per pozzi (pompa sommersa,
portata, livello dinamico, pressione, volume totale, potenza, guasto),
serbatoi (livello, portata in ingresso, portata in uscita, valvola di
ingresso, livello alto e basso), stazioni di sollevamento (due pompe,
pressione di aspirazione e mandata, portata, potenza, guasto) e impianti di
trattamento (portata grezza e trattata, torbidità, cloro residuo, pH,
guasto). Lo stesso meccanismo dei modelli degli edifici:
`GET /api/utility/water/templates`, `POST …/templates/match {gateway_id,
prefix}` propone quale tag ricopre quale ruolo, `POST …/templates/synoptic`
disegna il sinottico dell'unità.

## Rinnovabili (`renewables`)

**SunSpec.** Inverter, contatori e batterie che parlano SunSpec Modbus sono
letti dal driver Modbus; il rilevamento legge la loro catena di modelli:

1. `POST /api/gateways/:id/sunspec/discover` (un gateway Modbus): il driver
   trova "SunS" al registro 40000 (o 0, 50000, o `{"base": n}`) e legge ogni
   modello fino al marcatore di fine in `sunspec_models`.
2. `GET /api/gateways/:id/sunspec`: il dispositivo (costruttore, modello,
   matricola, versione) e i suoi modelli con i punti decodificati e scalati:
   common (1), inverter con fattori di scala (101, 102, 103) e in virgola
   mobile (111, 112, 113), dati di targa (120), impostazioni di base (121),
   misure e stato (122), controlli immediati (123), accumulo (124), contatori
   (201, 202, 203, 204). Un punto che il dispositivo non implementa (0x8000,
   0xFFFF, NaN) viene segnalato come tale.
3. `POST /api/gateways/:id/sunspec/import {"models": [103, 203]}` crea tag
   dei punti di monitoraggio di ogni modello (potenza, energia, correnti,
   tensioni, frequenza, fattore di potenza, lato DC, temperatura, stato; per
   un contatore potenze, frequenza, tensione, energia esportata e importata),
   oppure `{"points": [{"model": 103, "point": "W"}]}`. Ogni tag legge
   l'holding register del punto al suo indirizzo a sei cifre (`440084`), con
   il tipo del punto (`int16`, `uint16`, `enum16` come INT; `acc32`, `uint32`
   come DINT; `float32` come REAL) e il suo fattore di scala, letto al
   rilevamento, come scalatura del tag: il valore è nell'unità del punto (W,
   Wh, A, V, Hz). Un dispositivo che cambia un fattore di scala richiede un
   nuovo rilevamento. Un punto `uint16` sopra 32767 viene letto negativo
   (nessuno dei punti importati ci arriva in pratica).

**Stazione meteo.** Un modello di apparecchiatura
(`/api/utility/pv/templates`): irraggiamento sul piano dei moduli e
orizzontale globale (W/m²), temperatura ambiente e dei moduli, velocità del
vento.

**Impianti e loro prestazioni.** Un impianto ha la sua potenza di picco DC in
STC (kWp), un contatore di energia (`energy_tag_id`, in Wh, kWh o MWh) o un
tag di potenza AC (`power_tag_id`, W, kW o MW, integrato), l'irraggiamento
sul piano dei moduli (`irradiance_tag_id`, W/m²) e facoltativamente un
contatore di immissione.
`GET /api/utility/pv/plants/:id/performance?from&to[&by=day&tz=Europe/Rome]`
risponde, secondo IEC 61724-1 (livello base):

| | |
|---|---|
| `energy_kwh` (E) | l'incremento del contatore, o l'integrale della potenza |
| `irradiation_kwh_m2` (H) | l'integrale dell'irraggiamento / 1000 |
| `reference_yield_h` (Yr) | H / G_STC, G_STC = 1 kW/m² |
| `specific_yield_kwh_kwp` (Yf) | E / P0 |
| `performance_ratio` (PR) | Yf / Yr |
| `availability_pct` | il tempo in cui l'impianto ha prodotto (potenza sopra 0) sul tempo con sole (irraggiamento pari o superiore a `threshold_wm2`, 50), con un tag di potenza |
| `export_kwh` | l'incremento del contatore di immissione |

Il performance ratio è quello base: non corretto in temperatura.

**Report.** Un modello di report programmato accetta una sezione
`{"type": "pv_performance", "params": {"plant_id": 3}}`, registrata nel
registro delle sezioni del motore di report (`internal/utility/report.go`): i
valori del periodo come riquadri (energia, irraggiamento, rendimento
specifico, PR, disponibilità, immissione) e una riga per giorno, nel PDF e
nel file Excel. Un impianto di un'altra organizzazione è rifiutato al
salvataggio del modello. Il modello fornito `pv-monthly` parte da questa
sezione.

## Schemi unifilari

La tavolozza dell'editor dei sinottici contiene i simboli di uno schema
unifilare, disegnati secondo IEC 60617: interruttore (un sezionatore con una
croce sul contatto fisso), sezionatore (un interruttore con una barra),
trasformatore a due avvolgimenti, sbarra, linea, contatore. Ciascuno prende
il colore del proprio stato dal suo tag: **in tensione / chiuso** rosso,
**fuori tensione / aperto** verde, **sconosciuto** (nessun valore, o un
valore cattivo) magenta, una linea tratteggiata; `colorOn`, `colorOff`
cambiano i primi due. Un interruttore o un sezionatore è chiuso quando il suo
tag è attivo; con `doublePoint` il suo tag è un doppio punto IEC 104 o un
ingresso double-bit DNP3 (2 chiuso, 1 aperto, 0 e 3 sconosciuto); una
sbarra, una linea o un trasformatore è in tensione sopra `energizedAbove` (0:
un tag di tensione sopra una soglia, o uno stato). Il contatore mostra il
suo valore e la sua unità.

## CLI e MCP

```bash
openedge utility sites
openedge utility water districts
openedge utility water district-create --json '{"name":"Nord","inputs":[12],"outputs":[14],"mnf_threshold_m3h":5}'
openedge utility water balance 1 --from 2026-06-01T00:00:00Z --to 2026-06-02T00:00:00Z
openedge utility water mnf 1
openedge utility water evaluate 1 --night 2026-06-01
openedge utility water pump-efficiency --power 21 --flow 22 --alias pompa1_kwh_m3
openedge utility pv plants
openedge utility pv plant-create --json '{"name":"Tetto","peak_power_kwp":99.4,"energy_tag_id":31,"energy_unit":"Wh","irradiance_tag_id":40}'
openedge utility pv performance 1 --by-day --tz Europe/Rome
openedge utility sunspec discover 7
openedge utility sunspec models 7
openedge utility sunspec import 7 --model 103 --model 203
openedge gateways telecontrol interrogate 9 --wait
openedge gateways telecontrol points 9
openedge gateways telecontrol import 9 --all
```

Strumenti MCP: `list_remote_sites`; `list_water_districts`,
`create_water_district`, `get_water_balance`, `list_night_flows`,
`evaluate_night_flow`, `create_pump_efficiency_tag`; `list_pv_plants`,
`create_pv_plant`, `get_pv_performance`; `discover_sunspec`,
`list_sunspec_models`, `import_sunspec_points`; e per i driver
`interrogate_telecontrol_station`, `list_telecontrol_points`,
`import_telecontrol_points`.

## Verifiche

Test unitari: `internal/iec104` (APCI, ASDU di ogni tipo, CP56Time2a, l'SBO
del client, ridondanza, t1), `internal/dnp3` (CRC, trame di link, trasporto,
oggetti, CROB e uscita analogica, l'avvio del master, conferma degli
unsolicited, SBO), `internal/sunspec` (catena di modelli, fattori di scala,
tag), `internal/utility` (integrali, intervalli, bilancio, MNF, PR,
disponibilità). `test/acceptance/run.sh`: la stazione IEC 104 (c104) e
l'outstation DNP3 (dnp3py) lette, i loro eventi nello storico al proprio
orario, comandi confermati (e rifiutati senza `writes_enabled` o da un'altra
organizzazione), un sito isolato dal broker per 30 s senza perdere nulla; un
inverter e un contatore SunSpec (`sunspecsim.py`) rilevati, importati e letti
tramite il driver Modbus, PR, rendimento e disponibilità di un impianto
confrontati con valori calcolati a mano, la sezione di report; il bilancio
di un distretto, la sua portata notturna che solleva l'allarme e lo fa
rientrare; la vista dei siti remoti; il pacchetto spento (403) e un'altra
organizzazione esclusa.
