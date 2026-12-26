# Energia (ISO 50001)

Il pacchetto **Energia** (modulo `energy` in
[`MODULES.md`](../reference/MODULES.md), attivo per impostazione predefinita
come ogni modulo) è la gestione dell'energia costruita sui blocchi propri
della piattaforma. Non aggiunge un secondo motore: un contatore è un tag, un
contatore virtuale è un tag calcolato
([CALCULATED_TAGS.md](CALCULATED_TAGS.md)), fasce e giorni sono quelli dei
calendari dei report ([REPORTS.md](REPORTS.md)), l'allarme di picco è un
allarme ISA-18.2 ([ALARMS.md](ALARMS.md)), il report mensile è un modello di
report. Ciò che aggiunge è quanto ISO 50001 e ISO 50006 chiedono in più:
l'albero dei contatori e il suo bilancio, vettori e fattori di conversione,
tariffe e centri di costo, EnPI e le loro baseline, CO₂ per scope, la
previsione del picco al quarto d'ora.

- Codice: [`internal/energy`](../../internal/energy) (puro: vettori e
  fattori, albero e bilancio, tariffe, regressione e CUSUM, previsione del
  picco; con il database: store, l'aggregazione `energy_daily`, query, i job,
  le sezioni di report, l'export CO₂), handler in
  [`internal/handlers/energy.go`](../../internal/handlers/energy.go), tabelle
  in [`internal/db/energy.go`](../../internal/db/energy.go), cablaggio in
  [`services/core-api/energy.go`](../../services/core-api/energy.go).
- UI: **Energia → Cruscotto energia** (`/energy`), **Contatori energia**
  (`/energy/meters`), **Impostazioni → Moduli → Tariffe e fattori**
  (`/settings/modules/energy`; il vecchio `/energy/settings` reindirizza lì).
- CLI: `openedge energy …`; strumenti MCP più sotto.

## Contatori

Un contatore appartiene a un sito (e facoltativamente a un'area), ha un
**vettore** ed è associato a un **tag**:

| Modalità | Tag | Quantità di un periodo |
|---|---|---|
| `counter` | un contatore di energia (kWh, Sm³, m³) | il suo incremento, il `delta` dei report. Tra due letture il consumo è distribuito in modo uniforme: di un contatore letto ogni otto ore, ogni ora ha la sua parte. Un contatore che scende è stato azzerato o ha fatto il giro, e ciò che mostra dopo viene contato; ciò che ha contato mentre il gateway era scollegato è la differenza tra i registri prima e dopo |
| `power` | una grandezza di portata (kW, Sm³/h) | il suo integrale nel tempo, l'`integral` dei report (valore × ore), sul solo tempo in cui il valore è noto |

`multiplier` converte l'unità del tag in quella del vettore (0,001 per Wh,
un rapporto di TA). Tipi:

- `general`: un punto di fornitura (il contatore del distributore, un quadro
  generale);
- `sub`: sotto un contatore padre, stesso vettore e stesso sito;
- `virtual`: associato a un **tag calcolato** — l'aritmetica tra contatori
  (`t12 - t13 - t14`, una somma di tre linee) è un'espressione di
  `internal/calc`, valutata, storicizzata e pubblicata come qualsiasi tag.

Ogni totale dice **quanta parte del periodo è nota** (`coverage`, da 0 a 1,
con `known_hours` e `period_hours`): se un contatore non ha dati per due
giorni su trenta il totale è dei ventotto noti, e sotto il 95 % lo si legge
accanto al numero, nei report e nel PDF.

L'albero viene verificato al salvataggio: nessun ciclo, un figlio ha il
vettore e il sito del padre, ogni tag e il sito appartengono
all'organizzazione (il tag di un'altra organizzazione è rifiutato con
`400`). Il tag di un contatore deve essere storicizzato: tutto viene
calcolato dallo storico.

### Bilancio e quota non misurata

Per ogni contatore con figli, **non misurato** è la quantità del padre meno
la somma di quelle dei figli — perdite e carichi senza un sotto-contatore —
in ogni unità, per fascia e in costo, con la sua quota sul padre in %.

I **centri di costo** ripartiscono il consumo senza contare nulla due volte:
la quota propria di ciascun contatore (la sua lettura meno quella dei figli;
l'intera lettura di una foglia) va al suo centro di costo, o al più vicino
risalendo l'albero, o a *Non assegnato*. I centri di costo di un vettore
sommano esattamente i suoi contatori radice.

I **totali per vettore** sono le radici dell'albero. I totali di energia
finale e primaria, TEP e CO₂ contano solo i vettori di scope 1 e 2 (vedi
sotto): aria compressa e vapore prodotti in sito da elettricità e gas sono
mostrati ma non sommati di nuovo.

## Vettori e fattori

| Vettore | Unità | Scope predefinito |
|---|---|---|
| `electricity` | kWh | 2 |
| `natural_gas` | Sm³ | 1 |
| `heat` (teleriscaldamento) | kWh | 2 |
| `water` | m³ | 0 (una risorsa, nessuna conversione) |
| `compressed_air` | Nm³ | 0 (prodotta in sito) |
| `steam` | kg | 0 (prodotto in sito; vapore acquistato: scope 2 con il fattore del fornitore) |

Ogni vettore ha, **per anno**, fattori per unità nativa: kWh (energia
finale), fattore di energia primaria (per kWh), TEP, kg CO₂ location-based
e, facoltativamente, market-based, il suo scope e la **fonte** dei numeri.
La migrazione inserisce i valori predefiniti italiani per il 2022–2025 come
righe senza organizzazione, senza mai sovrascriverli in seguito:

| | Predefinito | Fonte (annotata su ogni riga) |
|---|---|---|
| TEP elettricità | 0,187 tep/MWh | delibera AEEG EEN 3/08 |
| Fattore di energia primaria elettricità | 2,42 (fP,tot) | DM 26/06/2015 «Requisiti minimi» |
| CO₂ location elettricità | 0,257 → 0,235 kg/kWh (2022 → 2025) | ISPRA, fattori di consumo — indicativi, verificare l'ultima edizione |
| CO₂ market elettricità | 0,457 → 0,435 kg/kWh | AIB European Residual Mixes — indicativi |
| Gas naturale | 9,59 kWh/Sm³ (PCI 34,5 MJ/Sm³), fP 1,05, 0,000836 tep/Sm³, 1,94 kg CO₂/Sm³ | parametri standard nazionali (MASE/ISPRA), circolare MiSE 18/12/2014 |
| Calore | fP 1,5, 0,086 tep/MWh, 0,25 kg CO₂/kWh | valori predefiniti in assenza dei valori dichiarati dal gestore della rete |

Sono punti di partenza: un'organizzazione sovrascrive qualsiasi vettore e
anno (**Tariffe e fattori → Fattori**, `PUT /api/energy/factors`), tornando
al predefinito cancellando la propria riga; l'amministratore globale
modifica le righe della piattaforma (`"platform": true`). Un anno senza riga
prende l'ultimo anno precedente.

## Tariffe e costi

Una tariffa dà un prezzo a un vettore per **fascia** in un periodo di
validità (`valid_from` … `valid_to`, entrambi inclusi, aperto se vuoto), per
tutti i siti o per uno. Le sue fasce sono un **calendario dei report**: la
preimpostazione ARERA F1/F2/F3 (`it-arera-f123`: F1 lun–ven 08–19; F2
lun–ven 07–08 e 19–23, sabato 07–23; F3 il resto, domeniche e festività
nazionali incluso il Lunedì dell'Angelo) o qualsiasi calendario creato
dall'organizzazione nei report (`calendar:<id>`). `prices` sono per unità
nativa (€/kWh, €/Sm³) per chiave di fascia; `fixed_per_unit` si aggiunge a
ogni fascia (oneri di rete e di sistema, accise pagate per unità).

Il costo di una fascia è la sua quantità × (prezzo della fascia + quota
fissa). Per ogni contatore e giorno la tariffa è: stesso vettore, valida quel
giorno, quella del sito prima di quella dell'organizzazione, quella iniziata
per ultima. Un vettore senza tariffa viene suddiviso in fasce secondo il
calendario predefinito dell'organizzazione (impostazioni) e non ha costo.

**Profili a 15 minuti**: `GET /api/energy/meters/:id/profile?day=`
restituisce i 96 (92, 100) quarti d'ora di un giorno di un contatore:
quantità e, per l'elettricità, i kW medi. Un contatore letto meno spesso del
quarto d'ora ha il consumo distribuito tra una lettura e l'altra.

## Il job `energy_daily`

Ciò che ogni contatore ha misurato ogni giorno in ogni fascia, in ogni unità
(quantità, kWh, kWh primari, TEP, CO₂ location e market), con il suo costo e
la tariffa usata: tutto il resto (bilanci, centri di costo, EnPI, baseline,
CO₂, il cruscotto, i report) legge queste righe, così un mese di cento
contatori sono qualche migliaio di righe anziché milioni di campioni.

- Un **giorno** è un giorno di calendario nel fuso orario del sito (le
  impostazioni dei report: il fuso del sito, altrimenti quello
  dell'organizzazione; poi il fuso proprio del sito e dell'organizzazione;
  altrimenti quello del server): 23 o 25 ore nei giorni del cambio dell'ora,
  con i bordi delle fasce in ora locale ogni giorno. Il taglio cade
  esattamente sul bordo della fascia, qualunque sia: il consumo tra la
  lettura delle 07:50 e quella delle 08:10 va per metà a F2 e per metà a F1.
- **Ogni 15 minuti** (`OPENEDGE_ENERGY_DAILY_MINUTES`) oggi e ieri vengono
  ricalcolati. Un giorno viene riscritto per intero, in un'unica
  transazione; un giorno di cui non ci sono più le letture né le sintesi
  resta com'è, non diventa vuoto.
- **Letture in ritardo**: ogni ora si guarda se nei giorni passati sono
  arrivate letture nuove (un gateway che consegna ciò che aveva conservato,
  un file importato) e quei giorni si ricalcolano, fino a 35 giorni indietro
  (`OPENEDGE_ENERGY_LATE_DAYS`, 0 = mai) e finché le letture sono conservate.
- **Ricalcolo su richiesta**: `POST /api/energy/backfill {"from", "to"}`
  (entrambi inclusi, al massimo 800 giorni), `openedge energy backfill`, lo
  strumento MCP `backfill_energy`, il pulsante nelle impostazioni — dopo aver
  aggiunto contatori o tariffe o importato storico. Sincrono: risponde con i
  giorni e le righe scritti.
- **Alta disponibilità**: il job gira solo sul server attivo
  (`internal/cluster`, in osservazione come lo scheduler dei report); le
  scritture sono idempotenti.
- Le organizzazioni con il modulo spento vengono saltate.

Le variabili calcolate dai tag (sotto) sono salvate giorno per giorno dallo
stesso job.

## EnPI e baseline (ISO 50006)

Le **variabili** spiegano il consumo, un valore al giorno:

| `source` | Valore di un giorno |
|---|---|
| `tag` | l'aggregato giornaliero di un tag (`delta` di un contapezzi, `integral`, `avg`, `sum`, `max`, `min`, `last`) |
| `hdd` | gradi giorno di riscaldamento: max(0, base − temperatura esterna media), base 18 °C per impostazione predefinita (impostazioni, o per variabile) |
| `cdd` | gradi giorno di raffrescamento: max(0, media − base), base 22 °C per impostazione predefinita |
| `manual` | inserito a mano (`PUT /api/energy/variables/:id/values`); un valore resta in vigore fino al successivo (m², posti letto, visitatori, passeggeri) |

Un **EnPI** è l'energia di un insieme di contatori divisa per una variabile
(kWh/pezzo, kWh/m², kWh/visitatore, kWh/passeggero, kWh/GG) — o la sola
energia senza variabile — giorno per giorno e sul periodo, e rispetto alla sua
baseline quando ne ha una (`improvement_pct`).

Una **baseline** è una regressione lineare dell'energia giornaliera di un
insieme di contatori sulle sue variabili (nessuna: la media; una o più: OLS
multivariata), stimata su un periodo di riferimento `[train_from, train_to)`
al salvataggio o alla ristima. Contano solo i giorni con letture e un valore
di ogni variabile. Il modello porta l'intercetta e i coefficienti, **R²** (e
R² corretto), RMSE con n − p gradi di libertà e **CV(RMSE)** = RMSE / media
(ASHRAE Guideline 14), ed è **accettato** quando R² ≥ `r2_min` (0,75) e
CV(RMSE) ≤ `cv_rmse_max` (20 % su dati giornalieri); altrimenti viene
indicato il motivo. Da `report_from` in poi, ogni giorno ha la sua energia
**attesa**, la **deviazione** (misurata − attesa) e il **CUSUM** (la loro
somma progressiva): una linea che scende è un risparmio; i risparmi del
periodo sono attesa − misurata, in unità e in %.

L'energia è nell'unità del vettore quando i contatori ne condividono uno,
altrimenti in kWh.

## CO₂ (Scope 1 e 2)

Dalle radici dell'albero, sito per sito e vettore per vettore: quantità,
kWh, kWh primari, TEP, t CO₂ location-based e market-based (location quando
un vettore non ha fattore market), lo scope e la fonte del fattore. Lo Scope
1 è la CO₂ location dei vettori di scope 1; lo Scope 2 è fornito in entrambi
i modi.

`GET /api/energy/co2/export?year=2026&format=csv|xlsx` lo scrive per il
report di sostenibilità (CSRD, ESRS E1): una riga per sito e vettore, poi i
totali di Scope 1, Scope 2 ed energia. Il CSV usa virgole e decimali con il
punto (per gli strumenti); la cartella di lavoro contiene numeri veri.

## Picco di potenza

I distributori fatturano, e i contratti limitano, la **potenza media su
ciascun quarto d'ora**. Per ogni contatore elettrico con un `contracted_kw`
o un `peak_threshold_kw` (che prevale) e una potenza — il suo
`power_tag_id`, il proprio tag in modalità `power`, o la derivata del suo
contatore — il job prevede, ogni 10 secondi
(`OPENEDGE_ENERGY_PEAK_TICK_SECONDS`), la media del quarto d'ora corrente se
il carico resta com'è ora:

```
forecast = (energy so far + power now × time left) / 15 min
```

(potenza mantenuta da un campione all'altro, incluso l'ultimo prima del
quarto d'ora). Quando la previsione raggiunge la soglia — dopo
`peak_min_elapsed_s` del quarto d'ora (120 s per impostazione predefinita: i
primi secondi prevedono da troppo poco) — viene sollevato un **allarme**: una
riga di `alarm_events` di tipo `energy_peak` registrata sotto il tag di
potenza, `warning` (o `critical` quando la previsione raggiunge la potenza
contrattuale), con il contatore, il quarto d'ora ed entrambi i valori nel
messaggio. Segue il percorso degli allarmi della piattaforma: la console
ISA-18.2 (riconoscimento con commento, accantonamento, fuori servizio),
notifiche, escalation, webhook, `…/_events/alarm` sul namespace, i KPI. Viene
sollevato quando c'è ancora tempo per distaccare carichi: prima che la media
del quarto d'ora stessa raggiunga la soglia. Rientra quando la previsione
scende del 5 % sotto la soglia, o quando il quarto d'ora termina.

Alla fine di ogni quarto d'ora la sua media viene registrata in
`energy_peaks` con la previsione più alta, la soglia e se è stata superata:
`GET /api/energy/peaks` (dal più alto), il cruscotto, la sezione di report
`energy_peaks`. Sono sorvegliati e registrati solo i contatori con una
soglia o una potenza contrattuale.

## Namespace

Retained, dal server attivo, quando cambiano e comunque almeno ogni cinque
minuti (`docs/adr/0001-unified-namespace.md`; `_energy` è un livello
riservato come `_state`):

```
uns/{org}/{site}/_energy           a site's summary
uns/{org}/{site}/{area}/_energy    an area's, for meters placed in an area
```

```json
{"org_id": 2, "site_id": 3, "site": "Sede", "day": "2026-12-07",
 "today": {"electricity": {"quantity": 1834.5, "unit": "kWh", "kwh": 1834.5, "cost": 342.1}},
 "kwh": 1834.5, "cost": 342.1, "co2_kg": 431.1,
 "power_kw": 812.0, "quarter_forecast_kw": 640.3, "quarter_threshold_kw": 700, "ts": 1765105200000}
```

`today` sono le radici dell'albero (un sotto-contatore è dentro il padre),
fino all'ultimo passaggio di `energy_daily` (15 minuti); la potenza e la
previsione sono quelle dei contatori sorvegliati, dall'ultimo passaggio del
controllo di picco. Le organizzazioni con il modulo spento non pubblicano
nulla. Come lo `_state` dell'area, questi topic non sono registrati in
`uns_retained`: rinominare un sito lascia il vecchio riepilogo finché lo
store retained del broker non viene svuotato.

## Report

Il pacchetto registra **tipi di sezione** di report (`internal/reports`
`RegisterSection`), con le loro impostazioni nei `params` della sezione
(`site_id` — per impostazione predefinita il sito dell'intestazione —,
`carrier`, `enpi_id`, `baseline_id`, `meter_id`, `top`):

| Sezione | Cosa mostra |
|---|---|
| `energy_cost` | centri di costo × fasce: quantità ed € per fascia e in totale, la riga dei totali, riquadri (energia, costo, prezzo medio) |
| `energy_balance` | l'albero dei contatori: totale, fasce, costo, quantità non misurata e % |
| `energy_co2` | vettori per sito: quantità, kWh, primaria, TEP, CO₂ location/market; riquadri Scope 1, Scope 2, primaria, TEP |
| `enpi` | un EnPI (valore, valore di baseline, miglioramento) e la sua baseline (attesa, misurata, risparmi, R², CV(RMSE), la tabella e il grafico del CUSUM) |
| `energy_yoy` | ogni contatore radice rispetto allo stesso periodo dell'anno prima |
| `energy_peaks` | i quarti d'ora più alti del periodo |

Un'organizzazione con il modulo spento riceve una riga che lo segnala al
posto dei valori. Modelli forniti (`GET /api/reports/meta`, pulsanti
nell'editor dei report): `energy-monthly-cost-centers` (il report mensile per
centro di costo con F1/F2/F3), `energy-diagnosis-102` (la sintesi di una
diagnosi energetica nella struttura del D.Lgs. 102/2014 e delle linee guida
ENEA: dati generali, vettori, modello energetico, centri di costo, confronto
anno su anno, picchi, EnPI, interventi di miglioramento) ed `energy-yoy`.
Sono generati, pianificati, archiviati e inviati via email dal motore di
report come qualsiasi altro.

## API

Tutto sotto `/api/energy`, con `RequireAuth`, il contesto di organizzazione
e `RequireModule("energy")`; letture per ogni membro, modifiche per gli
amministratori. Ogni query è limitata all'organizzazione: gli id di un'altra
organizzazione rispondono 404.

| Metodo | Percorso | |
|---|---|---|
| GET | `/meta` | vettori, tipi, modalità, fonti delle variabili, calendari preimpostati, tipi di sezione |
| GET / PUT | `/settings` | calendario predefinito, basi dei gradi giorno, soglie, allarme di picco |
| GET / POST | `/meters` | |
| GET / PUT / DELETE | `/meters/:id` | un contatore con sotto-contatori risponde 409 |
| GET | `/meters/:id/profile?day=` | profilo a 15 minuti |
| GET | `/balance?from=&to=&site_id=` | l'albero, i vettori, i centri di costo, le fasce, i totali (giorni, `to` escluso; per impostazione predefinita il mese corrente) |
| GET | `/dashboard?from=&to=&site_id=` | il bilancio e i giorni per vettore |
| GET | `/co2?year=` (o `from`/`to`) | Scope 1 e 2 |
| GET | `/co2/export?year=&format=csv\|xlsx` | l'inventario come file |
| GET / PUT | `/factors` | i fattori della piattaforma e dell'organizzazione / salvarne uno |
| DELETE | `/factors/:id` | ritorno al predefinito |
| GET / POST, PUT / DELETE `/:id` | `/tariffs` | |
| GET / POST, PUT / DELETE `/:id` | `/variables` | |
| GET / PUT | `/variables/:id/values` | valori giornalieri (inseriti a mano) |
| GET / POST, PUT / DELETE `/:id` | `/enpis` | |
| GET | `/enpis/:id/series?from=&to=` | |
| GET / POST, GET / PUT / DELETE `/:id` | `/baselines` | il modello viene stimato al salvataggio |
| POST | `/baselines/:id/refit` | |
| GET | `/baselines/:id/cusum?from=&to=` | per impostazione predefinita da `report_from` a oggi |
| GET | `/peaks?from=&to=&meter_id=&limit=` | quarti d'ora registrati |
| GET | `/peaks/forecast` | il quarto d'ora corrente dei contatori sorvegliati |
| POST | `/backfill` | `{from, to}` |

Gli errori sono `400` con `error` (una validazione), `404`, `409`
(`in_use`).

## CLI e MCP

```bash
openedge energy meters
openedge energy meter-save -f meter.json           # --id N replaces
openedge energy balance --from 2026-11-01 --to 2026-12-01 --site 1
openedge energy enpi 3 --from 2026-11-01
openedge energy baselines
openedge energy cusum 2
openedge energy forecast
openedge energy peaks --from 2026-11-01 --limit 20
openedge energy co2 --year 2026 --export xlsx -o co2-2026.xlsx
openedge energy tariffs
openedge energy tariff-save -f tariffa.json
openedge energy factors
openedge energy backfill --from 2026-01-01 --to 2026-11-30
```

Strumenti MCP: `list_meters`, `save_meter`, `get_energy_balance`,
`list_enpis`, `get_enpi`, `list_energy_baselines`, `save_energy_baseline`,
`get_baseline_cusum`, `get_peak_forecast`, `list_energy_peaks`,
`get_co2_inventory`, `list_energy_tariffs`, `save_energy_tariff`,
`backfill_energy`. Con il modulo spento, un comando o uno strumento fallisce
con *module "energy" is switched off for this organization*.

## Tabelle

`energy_settings`, `energy_meters`, `energy_factors` (con le righe della
piattaforma, `org_id` NULL), `energy_tariffs`, `energy_daily` (contatore,
giorno, fascia), `energy_variables`, `energy_variable_daily`,
`energy_enpis`, `energy_baselines`, `energy_peaks`, `energy_peak_state`:
tutte con `org_id`, create in modo idempotente da `MigrateEnergy` a partire
da `runAutoMigrations`. Spegnere il modulo non cancella nulla.

## Test

- `internal/energy`: il bilancio con la sua quota non misurata e i centri di
  costo che sommano alla radice, i controlli dell'albero, la conversione dei
  vettori e la scelta dei fattori per organizzazione e anno, un giorno
  suddiviso in fasce nei giorni da 23 e 25 ore (potenza e contatore in Wh),
  la scelta della tariffa, la regressione (coefficienti esatti, CV(RMSE)
  calcolato a mano, rumore, rifiuti), un risparmio del 10 % trovato dal
  CUSUM, la previsione al quarto d'ora da una potenza e da un contatore e la
  decisione sull'allarme (sollevato prima che la media raggiunga la soglia,
  isteresi, tempo minimo trascorso); su Postgres (`OPENEDGE_TEST_DSN`): un
  giorno lavorativo a Roma attraverso l'aggregazione reale (fasce, costi,
  non misurato, centri di costo), CO₂ dalle radici, il CSV e l'Excel,
  un'altra organizzazione che non riesce a leggere, associare o agganciare
  contatori sotto i nostri, il job di picco che solleva e fa rientrare
  tramite gli hook degli allarmi, registra il quarto d'ora e salta
  un'organizzazione con il modulo spento.
- `test/acceptance/run.sh`: `metersim.py` pubblica un giorno di un
  contatore generale, due contatori di linea e una potenza HVAC sui loro
  topic del namespace (letture con i propri timestamp, salvate dallo storico
  reale) e calcola per conto proprio ciò che deve risultare; il bilancio
  dell'albero, la ripartizione F1/F2/F3, i costi e i centri di costo
  coincidono al centesimo; 90 giorni di un contatore e di una temperatura
  esterna con un risparmio del 10 % negli ultimi 30 vengono ricalcolati, la
  baseline sui gradi giorno è accettata e trova il risparmio tra il 9 e
  l'11 %; una potenza in tempo reale solleva l'allarme `energy_peak` sulla
  console ISA-18.2 mentre la media del quarto d'ora è ancora sotto la
  soglia, e il riepilogo `_energy` del sito è sul namespace; il modello
  mensile fornito viene generato e inviato via email tramite il motore di
  report (il sink SMTP) con gli stessi euro nell'Excel e nel PDF; l'export
  CO₂; un'altra organizzazione non vede, non associa e non legge nessuno dei
  nostri contatori, e con il modulo spento riceve `403 module_disabled`,
  nessuna pagina energia tra i suoi moduli, e una CLI e un MCP che lo
  segnalano.
