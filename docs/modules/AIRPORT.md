# Aeroporti

Il pacchetto **Aeroporti** (modulo `airport` in
[MODULES.md](../reference/MODULES.md), attivo per impostazione predefinita)
porta il piano voli nel controllo dell'edificio: i gate e i loro pontili
d'imbarco sono climatizzati quando un volo ne ha bisogno, non secondo un
orario fisso; l'aria precondizionata (PCA) e l'alimentazione a terra 400 Hz
(GPU) usate a ogni rotazione sono addebitate alla compagnia aerea;
l'illuminazione di pista (AGL) e lo smistamento bagagli (BHS) sono letti come
allarmi; i KPI dell'aeroporto derivano dagli stessi dati. Non aggiunge un
secondo motore: le scritture passano per il percorso di scrittura autorizzato
della piattaforma (BACnet alla priorità del gateway, registrate nell'audit),
gli allarmi sono allarmi ISA-18.2, il report mensile è un modello di report.

- Codice: [`internal/airport`](../../internal/airport) (finestre temporali,
  sessioni delle attrezzature di terra e addebito, acquisizione AODB, store,
  KPI, sezioni di report), handler in
  [`internal/handlers/airport.go`](../../internal/handlers/airport.go), job in
  [`services/core-api/buildings.go`](../../services/core-api/buildings.go),
  tabelle in [`internal/db/buildings.go`](../../internal/db/buildings.go).
- UI: **Aeroporto → Voli** (`/airport`), **Gate e climatizzazione**
  (`/airport/gates`), **PCA e 400 Hz** (`/airport/chargeback`). I sinottici
  acquisiscono i simboli `agl` e `bhs` (sola lettura).
- Modelli di apparecchiatura (pacchetto `airport`): pontile d'imbarco con PCA
  e 400 Hz (`jet_bridge`), circuito AGL, linea BHS.

## Il piano voli (AODB)

Un **volo** è un movimento a un gate: numero, direzione (`A` arrivo, `D`
partenza), data programmata (locale), compagnia, gate, piazzola, tipo di
aeromobile, orario programmato, stimato ed effettivo (on-block per un arrivo,
off-block per una partenza), passeggeri, stato. È identificato da numero,
direzione e data programmata, così lo stesso piano importato due volte non
cambia nulla e un aggiornamento (una nuova stima, un cambio di gate, l'orario
effettivo) modifica solo i campi che contiene.

I **connettori** (`/api/airport/connectors`) leggono l'AODB tramite una
mappatura dei campi (campo OpenEdge → colonna o chiave JSON dell'AODB, un
percorso puntato nel JSON annidato):

| Campo | |
|---|---|
| `flight`, `direction`, `date` | il designatore della compagnia è preso dal numero di volo quando manca `airline` |
| `scheduled`, `estimated`, `actual` | oppure, separatamente, `sta`/`std`, `eta`/`etd`, `ata`/`atd` (la direzione li sceglie; con solo `sta` o solo `std` la direzione ne consegue) |
| `gate`, `stand`, `aircraft_type`, `airline`, `passengers`, `status` | `CNL`, `CX`, `X`, `CANCELLED` cancellano un volo |

- `csv`: `POST /connectors/{id}/import` (text/csv o il campo multipart
  `file`), delimitatore `;`, `,`, tabulazione o `|`;
- `rest`: letto da `url` ogni `interval_min` (JSON, i record in
  `items_path`; un segreto facoltativo inviato come `Authorization: Bearer …`
  o in `auth_header` con `auth_prefix`, salvato cifrato, mai restituito),
  oppure inviato dall'AODB a `POST /connectors/{id}/push`. La lettura segue la
  policy delle connessioni in uscita della piattaforma (docs/modules/MES.md
  "Connessioni in uscita"): `url` non può essere questo server, un indirizzo
  link-local o il servizio di metadati del cloud — rifiutato al salvataggio
  (400) e a ogni lettura, su ogni indirizzo in cui il nome si risolve e a ogni
  redirect — né una rete privata finché `outbound_block_private` è true.

Gli **orari** sono letti nel fuso dell'aeroporto (`timezone` nelle
impostazioni): data-ora complete nel `time_layout` del connettore o nei
formati usuali (RFC 3339, `2006-01-02 15:04`, `02/01/2006 15:04`…), oppure
solo un orario del giorno sulla `date` del record — una stima più di 12 ore
prima dell'orario programmato è del giorno successivo (un ETA alle 00:20 per
le 23:50). Internamente ogni orario è un istante, quindi un volo a cavallo di
un cambio dell'ora dura quanto dura: un arrivo alle 23:30 e una partenza alle
03:30 nella notte del 29 marzo distano tre ore, non quattro.

## Climatizzazione dei gate guidata dai voli

Un gate ha il suo punto HVAC (un valore BACnet comandabile, o qualsiasi tag
scrivibile), i valori di acceso e spento, cosa significa "spento" (`write`
del valore di spento, oppure `release` del comando della piattaforma così che
il punto torni al suo schedule BACnet o al relinquish default), il proprio
anticipo e ritardo se diversi da quelli dell'aeroporto, la sua potenza HVAC
(kW, per il risparmio) e il suo orario fisso (`05:00`–`23:00` per
impostazione predefinita, la base di riferimento del risparmio).

La **finestra** richiesta da un volo, con i minuti delle impostazioni:

| Volo | Occupato | Finestra |
|---|---|---|
| arrivo | orario migliore (effettivo, altrimenti stimato, altrimenti programmato) fino a + `arrival_dwell` | − `lead`, + `lag` |
| partenza | orario migliore − `boarding` fino all'orario migliore | − `lead`, + `lag` |

Le finestre di un gate sono unite quando si sovrappongono o distano meno di
`merge_gap` (un arrivo e la sua partenza formano una sola finestra); i voli
cancellati non richiedono nulla. Un ritardo sposta la finestra: il gate non
viene avviato per il vecchio orario.

L'**esecutore** (ogni 30 s, sul server attivo; subito dopo un override o un
nuovo piano) porta la climatizzazione di ogni gate nello stato in cui deve
essere — accesa dentro una finestra, spenta fuori — quando non lo è già: una
scrittura del valore di acceso o spento, o un release, tramite il percorso di
scrittura della piattaforma (il gateway deve accettare scritture; comandi
BACnet alla `write_priority` del gateway), registrati nell'audit come
`airport:org-{id}` (`tag.write`, `tag.release`), ogni comando registrato con
il suo motivo e il volo (`GET /api/airport/actions`). Un comando fallito viene
ritentato al ciclo successivo.

**Override manuale**: `PUT /api/airport/gates/{id}/mode {"mode": "on"|"off",
"until": "…"}` mantiene il gate acceso o spento (registrato nell'audit,
qualsiasi membro dell'organizzazione); `"auto"` o la fine di `until` lo
restituisce ai voli.

**Scritture firmate (pacchetto Compliance)**: l'esecutore scrive senza
nessuno che firmi. Un gate il cui tag HVAC è tra i tag le cui scritture
richiedono una firma elettronica (`tag.write` con quel tag) è rifiutato al
salvataggio (400), e se l'impostazione arriva dopo ogni comando e release
verso di esso è rifiutato, registrato nell'audit come `tag.write`/`tag.release`
fallito di `airport:org-{id}` e mostrato nel registro del gate; il
dispositivo non viene toccato. Lo stesso vale per l'override manuale, che è
eseguito dall'esecutore.

**Risparmio**: per gate, le ore di funzionamento della climatizzazione (dai
comandi inviati; prima di questi, le finestre pianificate) rispetto all'orario
fisso in un periodo, × la sua potenza, × il prezzo (la tariffa del pacchetto
Energia quando è attivo, altrimenti quella delle impostazioni). L'orario
fisso è l'ora locale nel fuso dell'aeroporto: una notte 22:00–06:00 dura 7 ore
nella notte in cui si passa all'ora legale.

## PCA e 400 Hz

Ogni gate può associare il tag di marcia e il tag di potenza della PCA e
della GPU. Una **sessione** è un intervallo di tempo in cui l'unità ha
funzionato (il suo tag di marcia sopra 0,5, sample and hold; senza di esso, la
sua potenza sopra 0,5 kW), la sua energia è l'integrale della potenza (kW →
kWh). Le sessioni sono **attribuite** alla **rotazione** del gate con cui si
sovrappongono di più (un arrivo e la partenza che lo segue entro 16 ore,
oppure un arrivo o una partenza isolati; un margine pari a 'lead' da entrambi
i lati): il volo addebitato è quello della partenza (altrimenti dell'arrivo),
la compagnia è quella del volo. Una sessione che non si sovrappone ad alcuna
rotazione resta non attribuita.

**Addebito** per compagnia e per volo: energia × prezzo + ore × tariffa
oraria della PCA o della GPU (`pca_rate_per_hour`, `gpu_rate_per_hour`).

## AGL e BHS

`/api/airport/systems`: un circuito AGL o una linea BHS, il suo tag di stato,
gli stati che costituiscono un guasto (`fault_values`) e i testi degli stati.
Uno stato di guasto apre un allarme ISA-18.2 (tipo `agl` o `bhs`, con la
gravità del sistema) sul tag di stato, che rientra quando lo stato esce
dall'insieme dei guasti; controllato ogni 5 s. Non viene mai comandato nulla:
i simboli `agl` e `bhs` dei sinottici mostrano lo stato (in servizio, avviso,
guasto, sconosciuto; `faultValues` e `warnValues` nella configurazione del
widget).

## KPI

`GET /api/airport/kpis?from=&to=`: movimenti e passeggeri (voli cancellati
esclusi), energia (i contatori elettrici generali del pacchetto Energia
quando è attivo, altrimenti il tag contatore di energia delle impostazioni) e
**kWh per passeggero**, **disponibilità dei pontili** per gate (% del tempo
in cui il suo tag di disponibilità era attivo) e in media, **tempo di
risposta ai guasti**: minuti da un allarme `fdd`, `agl` o `bhs` al suo
riconoscimento, e da un guasto HVAC all'avvio e al completamento del suo
ordine di lavoro.

## Report

Sezioni `airport_kpis`, `airport_chargeback`, `airport_hvac_savings` e il
modello fornito `airport-monthly` ([REPORTS.md](REPORTS.md)).

## API

Tutto sotto `/api/airport`, `RequireModule(airport)`, limitato
all'organizzazione del chiamante; le modifiche sono per gli amministratori,
tranne l'override e i passeggeri.

| Metodo | Percorso | |
|---|---|---|
| GET/PUT | `/settings` | fuso, anticipo, ritardo, sosta, imbarco, intervallo di unione (minuti), prezzo, tariffe PCA e GPU, tag dell'energia |
| GET/POST | `/gates` | gate con stato HVAC, stato desiderato, finestra corrente e successiva |
| PUT/DELETE | `/gates/{id}` | |
| PUT | `/gates/{id}/mode` | override manuale |
| GET | `/gates/{id}/plan?from=&to=` | voli, finestre, comandi |
| GET/POST | `/flights` | il tabellone (predefinito −3 h … +24 h); un volo come record |
| PUT | `/flights/{id}/passengers` | passeggeri inseriti a mano |
| DELETE | `/flights/{id}` | |
| GET | `/fields` | i campi della mappatura |
| GET/POST, GET/PUT/DELETE | `/connectors`, `/connectors/{id}` | connettori AODB |
| POST | `/connectors/{id}/run`, `/import`, `/push` | lettura immediata; CSV; JSON |
| GET/POST, PUT/DELETE | `/systems`, `/systems/{id}` | AGL e BHS |
| GET | `/chargeback`, `/savings`, `/kpis`, `/actions` | `?from=&to=` |

CLI: `openedge airport flights|gates|mode|import|pull|chargeback|savings|kpis|systems`.
MCP: `list_flights`, `save_flight`, `list_gates`, `set_gate_hvac_mode`,
`get_airport_chargeback`, `get_airport_savings`, `get_airport_kpis`.

## Modulo spento

Le route rispondono 403 `module_disabled`; l'esecutore, le letture AODB e il
controllo AGL/BHS saltano l'organizzazione (i suoi gate restano come sono);
le sezioni di report segnalano che il modulo è spento. Nulla viene
cancellato.

## Il test di accettazione

`test/acceptance/buildings.sh`: due gate sul dispositivo BACnet di
`bldsim.py` (climatizzazione dei pontili come binary value comandabili), un
piano CSV di quattro movimenti (un arrivo e una partenza in rotazione su G1,
un arrivo su G2 poi ritardato di 20 s, una partenza cancellata) importato due
volte (idempotente) e aggiornato; anticipo 15 s, ritardo 6 s: ogni gate viene
acceso entro il tempo di anticipo (±3 s) e spento dopo la sua finestra, G1
rilasciato (torna al relinquish default), G2 scritto a spento, priorità 10
mantenuta nel dispositivo mentre è acceso, i comandi registrati nell'audit;
un override su G2 per 4 s; la PCA usata su G1 durante la rotazione addebitata
ad AZ101 (la partenza della rotazione), il 400 Hz su G2 a FR200; un guasto
AGL come allarme; i KPI.
