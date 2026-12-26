# Ingegneria massiva

Il modulo `engineering` del pacchetto **Edifici/BMS**
([MODULES.md](../reference/MODULES.md), richiede `equipment`, attivo per
impostazione predefinita) serve a ingegnerizzare edifici e impianti grandi —
centinaia di UTA, migliaia di punti — senza crearli un tag alla volta:

- **modelli di punti** istanziati in blocco, da un foglio (CSV/XLSX, una riga
  per istanza) o da un intervallo numerico;
- **import EDE BACnet** (il formato B.I.G.-EU), oppure dell'ultima scansione
  BACnet di un gateway;
- **Project Haystack 4**: marker derivati dai ruoli delle apparecchiature,
  esportazione Zinc e JSON (Hayson), importazione di una griglia, e un
  sottoinsieme in sola lettura dell'API HTTP Haystack;
- **rinomina, ritaggatura ed eliminazione in blocco**.

Ogni operazione fa prima un'**anteprima** (cosa verrebbe creato, cambiato,
lasciato com'è o rifiutato, riga per riga, con il motivo) e poi, se richiesto
da un amministratore, la **applica in un'unica transazione**: o tutto o
niente. Riapplicare lo stesso input non cambia nulla.

Codice: [`internal/engineering`](../../internal/engineering) (modelli,
segnaposto, piano, EDE, mappatura Haystack, store, operazioni in blocco),
[`internal/engineering/haystack`](../../internal/engineering/haystack) (Zinc,
Hayson, filtri), handler in
[`internal/handlers/engineering.go`](../../internal/handlers/engineering.go),
rotte in [`services/core-api/engineering.go`](../../services/core-api/engineering.go),
tabelle in [`internal/db/engineering.go`](../../internal/db/engineering.go).
UI: **Edifici → Ingegneria massiva** (`/engineering`).

## Cosa crea e come lo ritrova

Il modulo non introduce un secondo modello dell'impianto, riusa quello del
core:

| Oggetto | Dove | Chiave stabile |
|---|---|---|
| un'**istanza** di apparecchiatura (UTA01) | una macchina (`assets`), con `equipment_type` = il modello (`ahu`), l'area e la linea: la colloca nel namespace come `uns/{org}/{sito}/{area}/{linea}/{macchina}/…` ([ADR 0001](../adr/0001-unified-namespace.md)) | il nome nell'organizzazione |
| un **punto** | un tag sul gateway, con i suoi allarmi (`alarm_definitions`) e le etichette dei valori (`value_labels`), membro della macchina (`asset_tags`) | il gateway e l'indirizzo (più il percorso JSON), come l'import da foglio ([`internal/tagsheet`](../../internal/tagsheet)); un indirizzo BACnet in forma canonica, quindi `1001/analog-input:1` e `1001/AI:1` sono lo stesso punto |

Quello che il core non ha va in due tabelle accanto: `eng_machines` (il
modello da cui è stata fatta la macchina, le variabili dell'istanza, i suoi
marker Haystack) ed `eng_points` (il ruolo del punto, se è scrivibile, la
descrizione, i suoi marker Haystack). Seguono la macchina e il tag: eliminati
loro, spariscono anche queste righe.

Quindi: riapplicare lo stesso foglio dà zero modifiche; cambiare lo schema dei
nomi in un modello **aggiorna** gli stessi tag (ritrovati per indirizzo), non
ne crea dei doppioni; un tag esistente sullo stesso indirizzo viene adottato
(aggiornato) invece di essere duplicato. Il nome di un tag non è una chiave: si
può rinominare liberamente.

**Quello che la sorgente non dice non cambia.** Storicizzazione, banda morta,
modalità e intervalli di memorizzazione, linea, unità, decimali e scalatura
lasciati fuori da un modello, da un EDE o da una griglia Haystack restano come
sono su un tag che esiste; su un tag nuovo valgono le impostazioni predefinite,
con la storicizzazione attiva. Per togliere, per esempio, la scalatura a un
tag si modifica il tag.

Le unità della diagnostica guasti (`fdd_equipment`, [BUILDINGS.md](BUILDINGS.md))
restano a parte: i tag fatti qui si associano a un'unità FDD come ogni altro
tag (`POST /api/fdd/match` ne riconosce i ruoli dai nomi).

## Modelli di punti

Un modello è un JSON salvato per organizzazione (`eng_templates`, per
`key`):

```json
{
  "key": "uta-px",
  "name": "UTA con controllore PX",
  "equipment": "ahu",
  "protocol": "BACNET_IP",
  "machine_name": "{name}",
  "line": "",
  "haystack": ["rooftop"],
  "points": [
    {"role": "supply_temp", "name": "{name}_TSu", "address": "{device}/AI:{offset+1}",
     "data_type": "REAL", "unit": "°C", "decimals": 1,
     "alarms": [{"type": "high", "threshold": 35, "severity": "warning", "delay_s": 60}]},
    {"role": "supply_fan", "name": "{name}_FanSu", "address": "{device}/BI:{offset+1}",
     "data_type": "BOOL", "states": {"0": "Spento", "1": "Acceso"}},
    {"role": "supply_temp_sp", "name": "{name}_TSuSp", "address": "{device}/AV:{offset+1}",
     "data_type": "REAL", "unit": "°C", "writable": true},
    {"role": "humidifier", "name": "{name}_Hum", "address": "{device}/BO:{hum}",
     "data_type": "BOOL", "optional": true}
  ]
}
```

Ogni punto ha: il **ruolo** (quelli dei modelli di apparecchiatura,
[`internal/equipment`](../../internal/equipment): `supply_temp`,
`heating_valve`…; uno non noto è ammesso), lo schema del **nome** e
dell'**indirizzo** (e del percorso JSON per MQTT), tipo di dato, unità,
decimali, **scalatura** (`raw_min`, `raw_max`, `eu_min`, `eu_max`, `clamp`),
**memorizzazione** (`historize`, `deadband`, `historize_mode`,
`historize_min_interval_ms`, `historize_max_interval_s`, `trend_line`, come in
un tag: la modalità `interval` richiede l'intervallo minimo), **scrivibile**,
**etichette dei valori**, **allarmi predefiniti** (quelli del core: `high`,
`low`, `high_high`, `low_low` con soglia, `bool_true`, `bool_false`; uno per
tipo per tag, aggiornato alla riapplicazione), marker Haystack propri, e
`optional`: un punto facoltativo viene saltato nelle istanze che lasciano
vuota una delle sue variabili (una UTA senza umidificatore) invece di essere
un errore.

`protocol` vincola il driver del gateway (un modello BACnet su un gateway
Modbus è rifiutato riga per riga). Per gli indirizzi BACnet l'anteprima
controlla la sintassi `[device/]tipo:istanza[/proprietà]`.

`GET /api/engineering/templates/draft?equipment=ahu&protocol=BACNET_IP`
propone una **bozza** dal modello di apparecchiatura: un punto per ruolo,
tipizzato dal genere del ruolo, con la prima unità del ruolo, scrivibile se
il ruolo è un comando, e indirizzi BACnet consecutivi per tipo di oggetto
(`{device}/AI:{base+0}`, `{device}/AI:{base+1}`…); per gli altri protocolli
un indirizzo per punto da fornire come variabile (`{supply_temp}`).

### Segnaposto

| Scrittura | Significato |
|---|---|
| `{name}` | il nome dell'istanza |
| `{n}` | il numero dell'istanza (la riga del foglio, o il contatore dell'intervallo) |
| `{device}`, `{qualsiasi}` | una variabile: una colonna del foglio, o una variabile dell'intervallo |
| `{offset+12}`, `{offset-1}` | una variabile intera più (o meno) una costante |
| `{n:03}`, `{n+100:04}` | con zeri a sinistra fino a quella larghezza |
| `{{`, `}}` | una graffa letterale |

Una variabile non definita, o l'aritmetica su un valore non intero, è un
errore che la nomina: un indirizzo non viene mai espanso a metà.

### Istanze

**Da foglio** (CSV con `;`, `,` o tabulazione, oppure XLSX — lo stesso
lettore dell'import tag): la prima riga non vuota è l'intestazione. Colonne
riconosciute (italiano o inglese, maiuscole e accenti indifferenti): `nome`
(obbligatoria), `gateway` (id o nome), `sito`, `area` (id o nome), `linea`,
`descrizione`; ogni altra colonna è una variabile (`Device ID` diventa
`{device_id}`). Un gateway o un'area con un nome ripetuto in più siti va
indicato con la colonna `sito` o con l'id.

```csv
nome;gateway;area;device;offset;hum
UTA01;BMS Nord;Piano 1;1001;0;5
UTA02;BMS Nord;Piano 2;1002;0;
```

**Da intervallo**: `{"from": 1, "to": 200, "name": "UTA{n:03}", "vars":
{"device": "{n+1000}", "offset": "0"}, "gateway": "BMS Nord"}`.

Al massimo 5000 istanze e 100 000 punti per operazione: un edificio più
grande si fa in più passate (la riapplicazione è idempotente).

## Anteprima, applicazione, rapporto

`POST /api/engineering/preview` (stesso corpo per `/apply`):

```json
{"template": "uta-px", "sheet_base64": "…", "defaults": {"gateway_id": 3, "area_id": 7},
 "only_changes": true, "limit": 2000}
```

(oppure `"sheet"` come testo, `"instances": [...]`, `"range": {...}`, o un
modello in linea con `"definition": {...}`). La risposta ha il riepilogo
(apparecchiature e tag da creare, modificare, invariati, non validi; allarmi),
le righe con l'esito, i campi che cambiano (`alias`, `unit`, `states`,
`machine`, `alarms`, `haystack`…) o i problemi (codice, campo, riga del
foglio), e le variabili che il modello usa e che nessuna istanza fornisce.
L'elenco delle righe si ferma a `limit` (2000); il riepilogo le conta tutte.

`/apply` è per gli amministratori: se anche una sola riga non è valida non
scrive niente (`422` con l'anteprima); altrimenti scrive tutto in una
transazione, registra l'operazione in `eng_runs` (chi, quando, sorgente,
riepilogo; `GET /api/engineering/runs`) e solo dopo il commit chiede ai
driver dei gateway coinvolti di ricaricare i tag (`sys/command/reload/{id}`).

La pagina guida in tre passi: **sorgente** (modello e istanze, EDE,
scansione BACnet, griglia Haystack, rinomina, eliminazione) → **anteprima**
(riepilogo, problemi, righe con prima/dopo; "solo ciò che cambia") →
**rapporto** (esito e ultime operazioni).

## Import EDE BACnet

`POST /api/engineering/ede/preview` e `/ede/apply`:

```json
{"main": "<file EDE>", "state_texts": "<testi di stato>", "units": "<unità>",
 "options": {"gateway_id": 4, "machines": true, "recognize": true, "alarms": true,
             "name_from": "object-name", "devices": [1001, 1002], "area_id": 7}}
```

(oppure `main_base64`… per un file in un'altra codifica). Il lettore accetta:

- separatore `;` o `,` (o tabulazione), scelto da quello che divide di più le righe;
- le righe d'intestazione del modello B.I.G.-EU (`PROJECT_NAME`,
  `VERSION_OF_LAYOUT`…) e la riga delle colonne commentata (`# keyname;device
  obj.-instance;…`); senza di essa, l'ordine standard delle colonne;
- le colonne standard: keyname, device obj.-instance, object-name,
  object-type (numero, nome o sigla: `0`, `analog-input`, `AI`),
  object-instance, description, present-value-default, min/max present value,
  settable, supports COV, hi-limit, low-limit, state-text-reference,
  unit-code, vendor-specific-address;
- numeri con la virgola o il punto decimale; file UTF-8 o Windows-1252.

`historize` (`true` o `false`) nelle opzioni vale per tutti i punti del file;
senza, i tag nuovi sono storicizzati e quelli esistenti restano come sono. Lo
stesso per l'unità di un oggetto senza unit-code.

La traduzione: tipo di oggetto → tipo di dato (`BOOL` per i binari, `DINT`
per i multistato e gli interi, `REAL` per gli analogici, `STRING`);
unit-code → l'unità del file delle unità se c'è, altrimenti il simbolo
dell'unità ingegneristica BACnet (`62` → `°C`); state-text-reference → le
etichette (per un binario testo 1 = inattivo `0`, testo 2 = attivo `1`; per
un multistato gli stati 1…n); settable → scrivibile; con `alarms`, hi-limit e
low-limit → allarmi `high` e `low` sui punti analogici. Gli oggetti senza
valore (dispositivo, classi di notifica, schedule…) non diventano tag
(`skipped`).

Con `machines` ogni dispositivo diventa una macchina con il nome
dell'oggetto dispositivo, nell'area `area_id` (o in quella del gateway); con `recognize` il riconoscimento dei modelli di
apparecchiatura (gli stessi nomi, abbreviazioni Desigo comprese, e unità di
`POST /api/equipment/match`) propone il modello della macchina e il ruolo di
ciascun punto.

`POST /api/engineering/bacnet/preview` e `/bacnet/apply` fanno lo stesso con
l'**ultima scansione** del gateway BACnet (`bacnet_devices`,
`bacnet_objects`) al posto di un file EDE: gli oggetti di output e di valore
sono considerati scrivibili, le etichette sono quelle lette dal dispositivo.

## Project Haystack

### Marker dai ruoli

I marker di apparecchiature e punti vengono da una **mappatura che è un
dato**, non codice:
[`haystack_roles.json`](../../internal/engineering/haystack_roles.json)
dà, per ogni modello di apparecchiatura (`equip:ahu` → `ahu`), e per ogni
ruolo (`supply_temp` → `discharge air temp sensor`, `chiller.setpoint` →
`chilled water temp sp`) i suoi marker. Un'organizzazione può sovrascrivere
qualsiasi voce (`GET`/`PUT /api/engineering/haystack/mapping`, `{"scope":
"supply_temp", "markers": ["supply", "air", "temp", "sensor"]}`; `markers:
null` torna al predefinito).

Un punto ha sempre `point`, i marker del suo ruolo, e — se il ruolo non dice
`sensor`, `cmd` o `sp` — `cmd` se è scrivibile, `sensor` altrimenti. Ogni
punto e ogni macchina può aggiungere marker propri o toglierne uno della
mappatura scrivendolo `-nome` (`PUT /api/engineering/points/{tag}/haystack`,
`PUT /api/engineering/machines/{id}/haystack`, `{"markers": ["critical",
"-sensor"]}`), e i modelli possono portare marker propri per punto e per
apparecchiatura.

### Esportazione

`GET /api/engineering/haystack/export?format=zinc|json&site_id=&gateway_id=&machine_id=&filter=`
scrive siti, apparecchiature e punti come griglia Haystack 4:

| Entità | Tag |
|---|---|
| sito | `id` `@s.{id}`, `dis`, `navName`, `site` |
| apparecchiatura | `id` `@e.{id}`, `dis`, `navName`, `equip` e i marker del modello, `siteRef`, `oeTemplate`, `oeType` |
| punto | `id` `@p.{tag}`, `dis`, `navName`, `point` e i marker, `kind` (`Number`, `Bool`, `Str`), `unit`, `his` se storicizzato (altrimenti `oeHis` `F`), `writable`, `siteRef`, `equipRef`, `enum` (binari), `oeCode`, `oeGateway`, `oeRole`, `oeStates` (`1=Auto,2=Eco`), e per BACnet `bacnetCur` (`AI3`) e `bacnetDevice` |

I tag `oe…` sono personalizzati: servono a reimportare la griglia senza
perdere niente.

### Importazione

`POST /api/engineering/haystack/preview` e `/haystack/apply`:

```json
{"content": "<griglia Zinc o Hayson>", "options": {"gateway_id": 4, "area_id": 7,
 "address_tag": "addr", "device": 1001}}
```

Le righe `equip` diventano macchine (nome da `navName` o `dis`, modello da
`oeType` o dai marker), le righe `point` tag sul gateway scelto, nella
macchina del loro `equipRef`. L'indirizzo viene da `oeCode`, altrimenti da
`bacnetCur` (con `bacnetDevice` o `device`), altrimenti dal tag indicato da
`address_tag`; un punto senza indirizzo è un errore della sua riga. Il tipo
viene da `kind` (un tag numerico che esiste tiene il suo: una griglia dice
`Number`, non quale numero), le etichette da `oeStates` o da `enum`, il ruolo da `oeRole`
o, in mancanza, dal ruolo della mappatura i cui marker il punto ha tutti
(il più specifico, tra quelli del modello della macchina). `his` attiva la
storicizzazione e `oeHis` `F` la spegne; senza nessuno dei due, un tag nuovo è
storicizzato e uno esistente resta com'è. I marker oltre a
quelli della mappatura diventano marker propri del punto. I siti della
griglia non vengono creati: le macchine vanno nell'area scelta (o in quella
del gateway).

### Il sottoinsieme supportato

Il lettore Zinc legge una griglia (`ver:"3.0"`, metadati della griglia e
delle colonne, righe) con: marker `M`, null `N` o cella vuota, `T`/`F`,
stringhe con gli escape, numeri con unità (`21.5°C`, `INF`, `-INF`, `NaN`),
ref con nome (`@p.1 "Mandata"`), URI. Hayson: gli stessi tipi (`_kind`
`marker`, `number`, `ref`, `uri`), o un semplice array di oggetti.

Rifiuta con un errore che dice cosa e dove: date, ore e date-ore, coordinate,
liste, dict e griglie annidate, XStr, `NA`, `R` (remove), simboli, più griglie
in uno stesso flusso.

### API Haystack in sola lettura

| Rotta | |
|---|---|
| `GET /api/haystack/about` | `about`: versione Haystack 4, prodotto, server |
| `GET /api/haystack/read?filter=…&limit=…` | `read` per filtro; senza filtro tutte le entità |

Rispondono in Hayson, o in Zinc con `?format=zinc` o `Accept: text/zinc`. Le
regole sono quelle di ogni API: token, organizzazione, modulo attivo. I
filtri supportati sono: nome di tag (`equip`), `not nome`, confronti `==`,
`!=`, `<`, `<=`, `>`, `>=` con ref, stringhe, numeri con unità, `true` e
`false`, `and`, `or` e parentesi (`point and siteRef==@s.1`, `equip and
(ahu or fcu)`). I percorsi (`siteRef->area`) non sono supportati. Non ci sono
le altre operazioni (`nav`, `hisRead`, `watch*`, `pointWrite`…): per i valori
e lo storico si usano le API del core.

## Rinomina, ritaggatura ed eliminazione in blocco

Un **selettore** sceglie i tag: `gateway_id`, `machine_id`, `machine`
(nome della macchina che contiene…), `template`, `role`, `alias` (nome del
tag che contiene…, o espressione regolare con `regex`), `tag_ids`. Un
selettore vuoto non seleziona nulla; più di 50 000 tag sono rifiutati.

- `POST /api/engineering/rename/preview` e `/rename/apply`: `{"selector":
  {...}, "field": "alias"|"machine", "find": "_TSu", "replace": ".TSu",
  "regex": false, "add_markers": ["critical"], "remove_markers":
  ["sensor"]}`. Per ogni tag (o macchina) prima e dopo; un nome vuoto,
  troppo lungo o una macchina con un nome già usato sono errori, e un errore
  blocca tutto.
- `POST /api/engineering/delete/preview` e `/delete/apply`: `{"selector":
  {...}, "machines": true, "expect": 4}`. L'anteprima elenca i tag (e, con
  `machines`, le macchine che resterebbero senza tag); l'applicazione
  richiede in `expect` esattamente il numero mostrato, e rifiuta se nel
  frattempo la selezione è cambiata. Con i tag se ne va il loro storico.

## Permessi

Le anteprime, l'esportazione, la mappatura e il registro sono di chi vede il
modulo; ogni `apply`, il salvataggio e l'eliminazione dei modelli, la
mappatura e i marker sono per gli **amministratori**
(`RequireRole(admin)`). Tutto è confinato all'organizzazione del token:
gateway, aree e macchine di un'altra organizzazione sono "sconosciuti".

## CLI e MCP

```bash
openedge engineering templates                         # i modelli
openedge engineering templates --equipment ahu         # bozza da un modello di apparecchiatura
openedge engineering template-save uta-px.json         # salva un modello (admin)
openedge engineering preview --template uta-px --sheet istanze.xlsx
openedge engineering preview --template uta-px --range 1:200 --name 'UTA{n:03}' \
    --var 'device={n+1000}' --var 'offset=0' --gateway 'BMS Nord'
openedge engineering apply   --template uta-px --sheet istanze.xlsx      # (admin)
openedge engineering ede import --gateway-id 4 ede.csv --states st.csv --units u.csv \
    --machines --recognize [--apply]
openedge engineering haystack export --format zinc --filter 'equip and ahu' -o impianto.zinc
openedge engineering haystack import --gateway-id 4 griglia.zinc [--apply]
openedge engineering runs
```

Il server MCP offre sei tool, tutti in **sola lettura o anteprima**:
`list_engineering_templates`, `preview_engineering_instances`,
`preview_ede_import`, `get_haystack_grid`, `preview_haystack_import`,
`preview_bulk_rename`. Applicare un piano che può creare, cambiare o
eliminare migliaia di tag resta una decisione di una persona, presa dopo aver
letto l'anteprima, dalla pagina o dalla CLI.

## Limiti noti

- I siti di una griglia Haystack non vengono creati, e l'importazione mette
  i punti su un solo gateway per volta.
- Un'eliminazione cancella i tag e lo storico; non c'è un cestino.
- La scrivibilità di un punto è un dato di ingegneria (e il marker
  `writable`): se il dispositivo accetta i comandi lo decidono, come sempre,
  il gateway (per BACnet `writes_enabled`) e i permessi.
