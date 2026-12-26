# MES-lite: ordini di produzione, fermi, SPC, tracciabilità, ERP

Il MES-lite di OpenEdge si appoggia su ciò che la piattaforma già possiede —
il modello d'impianto (le macchine sono gli `assets` dello Unified
Namespace), i contatori e gli stati di marcia letti dai driver, il motore
OEE, i turni, il workflow degli allarmi ISA-18.2 e i report programmati — e
aggiunge ciò che serve al reparto tra le macchine e l'ERP: ordini con le
loro quantità, fermi con le loro causali, controllo statistico di processo,
genealogia dei lotti e lo scambio con l'ERP.

Sono quattro moduli verticali (docs/reference/MODULES.md), attivi per
impostazione predefinita; le non conformità e le CAPA
([QUALITY_NC.md](QUALITY_NC.md)) e le ore operatore
([LABOR.md](LABOR.md)) si basano su di essi:

| Pacchetto | Modulo | Richiede | API | Pagine |
|---|---|---|---|---|
| Produzione | `production_orders` | | `/api/production-orders`, `/api/erp` | `/production-orders`, `/production-report`, `/operator-panel`, `/settings/integrations/erp`, `/settings/modules/production` |
| Produzione | `downtime` | `oee` (e quindi `shifts`) | `/api/downtime` | `/downtime` |
| Qualità | `quality` | | `/api/quality` | `/spc` |
| Qualità | `traceability` | `production_orders` | `/api/traceability` | `/traceability` |

`downtime` richiede `oee` perché i suoi fermi alimentano l'albero delle
perdite OEE e i suoi fermi pianificati escono dal tempo pianificato
dell'OEE; `traceability` richiede `production_orders` perché i lotti sono
consumati e prodotti dagli ordini. Un'organizzazione con un modulo spento
riceve `403 module_disabled` sulle sue route, il lavoro in background la
salta (contatori, rilevamento, campioni automatici, lo scheduler ERP,
l'albero delle perdite), CLI e MCP rispondono *module "x" is switched off*,
e le sue voci di menu e sezioni del pannello scompaiono. I dati vengono
conservati.

I batch eseguiti da ricette master ISA-88, fase per fase sulle unità, con il
loro batch record elettronico, sono il modulo `batch` costruito sopra questi:
[BATCH.md](BATCH.md).

Il codice: `internal/mes` (logica e query), `internal/mes/spc` (la
statistica), `internal/mes/erp` (mappatura, CSV, JSON), `internal/db/mes.go`
(tabelle), `internal/handlers/mes.go` (HTTP), `services/core-api/mes.go`
(route, runtime, namespace, allarmi, scheduler ERP).

## Pianificazione

Gli ordini e i loro cicli di lavoro sono pianificati a capacità finita dal
modulo `scheduling` ([SCHEDULING.md](SCHEDULING.md)): un Gantt delle
macchine, piani in bozza confrontati, il piano pubblicato che scrive
`planned_start` e `planned_end` sugli ordini e sulle loro fasi (e su
`…/_order`), verificato rispetto al reparto e ripianificato da adesso.
Aggiunge agli ordini una `priority` (1–9), un `due_at` e un `release_at`,
alle fasi `alt_asset_ids` e `transfer_s` (e il loro inizio e fine
pianificati).

## Campi personalizzati e articoli

Ordini, fasi di un ciclo, lotti, fermi e campioni di qualità portano i campi
propri dell'organizzazione — un numero di commessa, lo stampo e le sue
cavità, la data di scadenza di un lotto, il riferimento al batch record —
definiti in **Impostazioni › Moduli › Campi personalizzati** e presenti nei
moduli, negli elenchi (colonne, filtri, ordinamento, ricerca), nell'export e
import CSV, nei report (`mes_orders` `custom_columns`/`custom_filters`, la
sezione `custom_records`), nel namespace (`custom` di `…/_order`), nella
mappatura ERP (`custom.<key>`), nella CLI e in MCP. L'anagrafica articoli è
**Produzione › Articoli** (`articles`, con gli ordini di produzione). Tutto
su di essi: [CUSTOM_FIELDS.md](CUSTOM_FIELDS.md).

## Modello dei dati

Ogni tabella porta `org_id`; ogni query filtra su di esso. Create da
`db.MigrateMES`, in modo idempotente, a ogni avvio.

| Tabella | Cosa |
|---|---|
| `production_orders` | codice (unico per organizzazione), item, quantità, unità, macchina, linea, ciclo (passi JSON), stato, quantità buone e scarti, tag dei contatori (buoni/totali/scarti), fondo scala del contatore, tempo ciclo ideale, orari pianificati ed effettivi, origine (`manual`, `erp:<connector>`), riferimento esterno |
| `production_order_counters` | per ordine e ruolo del contatore: l'ultimo valore letto e quanto ha aggiunto, azzeramenti rilevati |
| `production_order_operations` | il ciclo così come eseguito: per fase la posizione, sequenza, stadio, nome, centro di lavoro, macchina, tempi standard di attrezzaggio e lavorazione, quantità, stato, buoni e scarti, tag dei contatori, numero di fase ERP, avvio e completamento |
| `production_operation_counters` | per fase e ruolo del contatore, come per gli ordini |
| `order_events` | cambi di stato e quantità inserite, con utente, turno, orario; quelli di una fase (`kind` `operation`, `operation_id`) |
| `downtime_reasons` | l'albero delle causali dell'organizzazione: codice, nome, padre, categoria (`planned`/`unplanned`), categoria di perdita OEE |
| `downtime_detectors` | per macchina: dal suo stato (`…/_state`) o da un tag di marcia, durata minima |
| `downtime_events` | il fermo di una macchina: inizio, fine, ordine, fase e turno al suo inizio, causale, commento, chi l'ha giustificato, `planned_time` (false fuori da ogni turno) |
| `production_counts` | i pezzi contati, in intervalli di 15 minuti per ordine, fase e macchina: ciò che legge il report di produzione |
| `downtime_changes` | ogni modifica di un fermo, com'era prima e dopo, chi, quando e perché; non si cancella con il fermo |
| `downtime_micro_stops` | i fermi più brevi della durata minima: quanti e quanti secondi, per macchina e ora |
| `mes_user_roles` | i ruoli di produzione, qualità e ore, per area o su tutta l'organizzazione |
| `quality_characteristics` | carta, dimensione del sottogruppo, campionamento (manuale/automatico), tag di misura (e tag della dimensione per p/np), intervallo, LSL/USL/obiettivo, finestra di riferimento e suoi limiti, regole, gravità dell'allarme, allarme aperto |
| `quality_samples` | sottogruppi: valori o dimensione e difetti, ordine, lotto, regole violate; lo `slot` di campionamento di uno automatico (unico per caratteristica) |
| `lots`, `lot_links` | lotti (materia prima, semilavorato, finito; date di produzione e di scadenza per l'etichetta GS1, [GS1.md](GS1.md)) e gli archi lotto → ordine (`consumed`) e ordine → lotto (`produced`) |
| `articles` | l'anagrafica articoli: codice, nome, descrizione, unità, GTIN ([GS1.md](GS1.md)), attivo ([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) |
| `custom` (colonna) | su ordini, fasi, lotti, fermi e campioni: i campi personalizzati dell'organizzazione (JSONB) |
| `erp_connectors`, `erp_imports`, `erp_messages`, `erp_import_errors`, `erp_runs` | connettori (`rest`, `csv`, `sap`: configurazione, mappatura dei campi, segreto cifrato), ciò che ciascuno ha importato (riferimento + hash del contenuto), ogni messaggio mandato (ordine o fase, tipo, quantità, esito, errore, id assegnato dall'ERP), gli ordini dell'ERP non presi con il motivo, il registro delle esecuzioni |

`oee_loss_events.source` acquisisce `downtime`; `oee_loss_categories`
acquisisce `unjustified_stop`.

## Ordini di produzione

Stati secondo ISA-95 (job order dispatch status):

```
planned ──release──▶ released ──start──▶ running ◀──resume── paused
   └────────────start───────────────────▲   │ ──pause──▶ ▲
                                        complete         │
                                            ▼            │
                              completed ──reopen─────────┘
                                  │
                                close ──▶ closed

planned, released, running, paused ──cancel──▶ cancelled ──reopen──▶ planned o paused
```

Su una macchina è attivo al massimo un ordine (in corso o in pausa):
avviarne un secondo risponde 409. Avvio, pausa, ripresa e completamento
spettano all'operatore, il resto dipende dal [ruolo](#ruoli); tutto è
registrato nell'audit.

**Modificare** un ordine (dalla sua pagina, dall'API, da CLI e MCP): finché
non è partito si cambia tutto; dopo, solo quantità, date pianificate, ciclo
ideale e note. **Annullare** un ordine chiede il motivo, libera la macchina,
annulla le fasi non finite e lo toglie dal piano; i pezzi fatti restano nella
sua storia. Un ordine annullato si riapre: torna in pausa se era partito,
pianificato se no. Si annulla fino al completamento: uno completato si chiude
o si riapre. La pausa può dire il suo motivo.

Un ordine senza contatori propri conta con quelli della sua macchina
(**Pianificazione**, o `set_machine_counters`): vale anche per gli ordini
importati da un ERP.

Le **quantità** provengono dai tag dei contatori della macchina mentre
l'ordine è in corso, e da ciò che viene inserito a mano (una correzione può
essere negativa; i totali non scendono mai sotto zero). Due qualsiasi tra
totale, buoni e scarti danno il terzo. Ogni avvio e ripresa prende il valore
corrente dei contatori (la cache in tempo reale di core-api) come punto di
partenza, così ciò che la macchina ha contato prima, o mentre l'ordine era
in pausa, non appartiene all'ordine. Ogni lettura viene applicata sotto un
lock di riga, così due core-api che leggono gli stessi valori contano ogni
pezzo una sola volta.

Un contatore che **scende** resta in attesa della lettura successiva: se
torna al valore di prima (una comunicazione caduta che ha letto zero) non è
successo nulla; se riparte dal valore basso è stato azzerato (un riavvio del
PLC) e ciò che mostra da lì in poi viene contato. Con il valore massimo del
contatore (`counter_max`, 65535 per un registro a 16 bit) un calo di oltre
metà del campo è un giro del contatore. Un calo fino a un decimo è un valore
corretto sulla macchina: non conta nulla. Quando l'ordine va in pausa o
finisce, un calo ancora in attesa viene deciso subito: è un giro solo se il
contatore era vicino al fondo del campo, altrimenti un azzeramento. Se alla
ripresa il contatore torna al valore che aveva prima del calo, quel calo era
una lettura sbagliata e non si riconta nulla.

**Scarti e rilavorati.** Uno scarto inserito a mano può dire la sua causale
(`defect_id`), dal catalogo che la produzione condivide con la qualità
(**Impostazioni › Moduli › Produzione**). I **rilavorati** (`rework`) sono
pezzi buoni che lo sono diventati solo dopo un'altra lavorazione: sono già
contati tra i buoni, e servono a calcolare i buoni al primo colpo. Una causale
già usata non si elimina, si toglie solo dall'uso.

Sulle **quantità inserite a mano**:

- con il solo contatore del totale i pezzi sono già contati come buoni: uno
  scarto inserito a mano li toglie dai buoni. Con gli altri contatori lo
  scarto si aggiunge a ciò che la macchina conta;
- `client_id` (facoltativo) dà un nome all'inserimento: rimandato con lo
  stesso identificativo, perché la risposta si è persa, viene registrato una
  volta sola, anche se intanto l'ordine è stato chiuso. Lo stesso
  identificativo con altre quantità risponde 409. Il pannello operatore e la
  pagina degli ordini lo usano: un inserimento a cui il server non ha
  risposto viene rimandato da solo finché risponde, e intanto un avviso lo
  dice e i pulsanti di quell'ordine (altri pezzi, pausa, completamento)
  restano fermi, anche uscendo dalla pagina e tornandoci. Ricaricare il
  browser fa perdere l'inserimento in attesa: prima di ripeterlo si guarda
  se nello storico dell'ordine c'è già.

**OEE di un ordine** (`GET /api/production-orders/:id`): sul tempo in cui è
stato in corso (i suoi tratti di marcia, pause escluse), i fermi
pianificati (una causale di categoria planned) escono dal tempo
pianificato, quelli non pianificati e quelli ancora da giustificare sono la
perdita di disponibilità; la prestazione è ciclo ideale × pezzi sul tempo di
marcia; la qualità è buoni su totale. Il dettaglio riporta anche i fermi, lo
storico, i lotti e i **valori di processo** dei tag della macchina durante
l'esecuzione (min, media, max, conteggio dallo storico).

## Ciclo di lavoro, eseguito passo per passo

Un ciclo di lavoro è facoltativo. Se presente, l'ordine viene eseguito
**fase per fase** (job order segment ISA-95):

```json
[{"step":10,"operation":"taglio","asset_id":3,"setup_s":600,"run_s":2.5},
 {"step":20,"operation":"piega","machine":"Pressa 2","run_s":4},
 {"operation":"sbavatura","parallel":true},
 {"step":30,"operation":"collaudo","work_center":"QC","quantity":100,"external_ref":"0030"}]
```

Ogni passo è una fase: la sua sequenza (`step`; numerata 10, 20, … quando
assente), cosa fa, il suo centro di lavoro e la sua macchina (`asset_id`, o
`machine` per nome), il suo tempo di attrezzaggio e il suo tempo di
lavorazione per unità (secondi: il ciclo ideale della fase), la quantità da
produrre (quella dell'ordine per impostazione predefinita), tag dei
contatori propri (`good_tag_id`, `total_tag_id`, `scrap_tag_id`; una fase
sulla macchina dell'ordine che non ne ha legge quelli dell'ordine), e il
numero di fase dell'ERP. I passi con lo stesso numero, o marcati
`parallel`, formano uno **stadio** e vengono eseguiti affiancati. Il ciclo
può cambiare finché l'ordine non viene avviato; poi viene eseguito e non può
più cambiare. Cambiare l'ordine prima dell'avvio (la quantità, il ciclo)
aggiorna le sue fasi sul posto: una fase che resta conserva la
pianificazione, le macchine alternative, i campi personalizzati e la macchina
scelta dal piano, salvo che il ciclo ne chieda un'altra: allora esce dal
piano pubblicato e dalle bozze, perde le date che il piano le aveva dato e va
pianificata di nuovo.

I **contatori di una fase** sono, nell'ordine: i suoi (`good_tag_id`, …),
finché resta sulla macchina a cui appartengono; quelli dell'ordine, sulla
macchina dell'ordine; quelli **della macchina** (Pianificazione → Macchine,
[SCHEDULING.md](SCHEDULING.md)). Una fase che il piano sposta su una macchina
senza contatori non conta da sola: i pezzi si inseriscono a mano. Un tag
cancellato nel frattempo viene ignorato.

```
pending ──(previous stage completed)──▶ ready ──start──▶ running ◀──resume── paused
                                                            │ ──pause──▶ ▲
                                                         complete        │
                                                            ▼            │
                                                        completed ◀─complete
```

- I turni sono letti sull'orologio dell'organizzazione (il suo fuso orario,
  altrimenti quello del server), allo stesso modo per il MES e per il tempo
  pianificato dell'OEE.
- Il primo stadio è **ready** quando l'ordine viene rilasciato o avviato;
  quando ogni fase di uno stadio è completata, quelle dello stadio
  successivo diventano ready.
- **Avviare** una fase ready avvia l'ordine (lo riprende se in pausa); su
  una macchina è attiva una sola fase alla volta (409), e un ordine senza
  ciclo non può essere avviato su una macchina dove è attiva una fase.
  Mettere in pausa l'ordine mette in pausa le sue fasi in corso.
- **Quantità**: ogni fase conta dai tag dei contatori della sua macchina
  mentre è in corso (dal valore dei contatori all'avvio o alla ripresa,
  azzeramenti e giri come per gli ordini), e da ciò che viene inserito a
  mano; una quantità inserita sull'ordine va alla sua fase attiva. I pezzi
  **buoni** dell'ordine sono quelli del suo ultimo stadio (il minore tra le
  sue fasi parallele), i suoi **scarti** quelli di ogni fase, il suo
  avanzamento buoni sulla quantità ordinata.
- **Completamento**: l'ultima fase dell'ultimo stadio completa l'ordine;
  completare l'ordine a mano è rifiutato finché una fase non è completata.
  Completare l'ultima fase richiede la firma elettronica dell'ordine quando
  il pacchetto Compliance la prevede.
- **OEE per fase**: sui tratti in cui è stata in corso, i fermi della sua
  macchina in essi (ogni fermo registra la fase attiva sulla macchina:
  `downtime_events.operation_id`), il suo tempo di lavorazione per unità
  come ciclo ideale, i suoi buoni e scarti. L'OEE dell'ordine somma le sue
  fasi (tempi pianificati, di marcia e ideali), la qualità dai suoi pezzi.
  L'albero delle perdite resta quello delle macchine, come prima.
- **ERP**: un ciclo può arrivare con l'ordine importato
  (`orders.operations`, sotto) e ogni fase viene consuntivata quando si
  completa (`confirm_operations`, sempre per SAP).
- **Namespace**: `…/{machine}/_order` riporta la fase attiva su quella
  macchina (o quella corrente dell'ordine sulla macchina dell'ordine), e
  `…/_events/order` ogni transizione di fase (`operation.ready`,
  `operation.start`, `operation.pause`, `operation.resume`,
  `operation.complete`, `operation.quantity`).

Il dettaglio dell'ordine elenca le sue fasi con le loro azioni; il pannello
operatore mostra la fase attiva alla macchina con pulsanti grandi, o le fasi
pronte per essere avviate lì.

Una fase completata per errore si **riapre** (`reopen`, responsabili di
produzione): torna in pausa, le fasi pronte dopo di lei tornano in attesa.
Se una fase successiva è già partita, risponde 409.

## Report di produzione

**Produzione › Report di produzione** (`GET /api/production-orders/report`):
i pezzi buoni, gli scarti e i rilavorati di un periodo, con la qualità
(buoni / tutti) e i buoni al primo colpo ((buoni − rilavorati) / tutti),
raggruppati per turno, ora, giorno, ordine, articolo, macchina, operatore o
causale di scarto. Per ordine e per articolo anche i pezzi pianificati e
quelli fatti in tutto. Si scarica in CSV; la stessa cosa per turno è la
sezione `mes_production` dei report programmati.

- I pezzi sono sommati in intervalli di 15 minuti nel momento in cui vengono
  contati (`production_counts`): un turno che comincia a metà di un quarto
  d'ora si divide lì solo al quarto d'ora.
- Di un ordine con un ciclo i buoni sono quelli dell'ultimo stadio, gli scarti
  quelli di ogni fase; per macchina, ogni macchina ha i suoi.
- Per operatore e per causale contano solo i pezzi inseriti a mano: un
  contatore non dice né chi né perché. Gli scarti contati dalla macchina
  stanno in "Senza causale".

## Ruoli

Gli amministratori possono tutto; gli altri utenti sono **operatori**. Un
ruolo di produzione (**Impostazioni › Moduli › Produzione**), su un'area o su
tutta l'organizzazione, cambia ciò che si può fare:

| Ruolo | Può |
|---|---|
| operatore (senza ruolo) | avviare, mettere in pausa, riprendere, completare; registrare pezzi; segnalare e giustificare fermi |
| `production_manager` | anche creare, modificare, annullare, riaprire, chiudere ed eliminare ordini, riaprire fasi, correggere, dividere e annullare fermi; su tutta l'organizzazione anche le causali e il piano |
| `planner` | anche creare, modificare, annullare, riaprire ed eliminare ordini; su tutta l'organizzazione anche il piano |
| `production_viewer` | solo vedere |

Un ruolo su un'area vale per gli ordini e i fermi delle macchine di quell'area
(un ordine senza macchina chiede il ruolo su tutta l'organizzazione). Quello
che non è permesso risponde `403` con `code` `production_role`. I ruoli li
assegnano gli amministratori; non danno accesso ad aree che l'account non
vede.

## Fermi

I fermi di una macchina sono rilevati dal suo rilevatore:

- `state`: il suo stato sul namespace (`…/{machine}/_state`, dal suo tag di
  stato o dall'API). `running` è in marcia; `unknown` non dice nulla;
  qualsiasi altro valore (`stopped`, `setup`, `fault`…) è un fermo, e la
  parola viene conservata con esso.
- `run_tag`: un tag vero o diverso da zero mentre la macchina è in marcia.

Un fermo diventa un evento quando dura `min_seconds`, datato dal momento in
cui è iniziato; quelli più brevi sono microfermate (una perdita di
prestazione, non un fermo). Un evento viene aperto nel database mentre la
macchina è ferma (uno per macchina, tramite un indice univoco), così un
riavvio di core-api lo riprende e lo chiude quando la macchina torna in
marcia. Ogni evento riceve l'ordine attivo della macchina e il turno in
corso al suo inizio; un fermo fuori da ogni turno
(`planned_time = false`) è escluso dalle analisi salvo richiesta
(`all_time=true`).

L'operatore giustifica un fermo con una causale dell'albero
dell'organizzazione (il pannello mostra le foglie come pulsanti grandi).
`POST /api/downtime/reasons/seed` carica un albero di esempio (guasti
meccanici/elettrici, mancanza materiale, qualità, cambio formato, pulizia,
pausa, manutenzione programmata).

Il **Pareto** (`GET /api/downtime/pareto`) raggruppa ogni fermo di un
periodo (limitato a esso, sommato nel database) per causale, macchina,
turno, categoria o perdita OEE, con conteggi, minuti, quote e la curva
cumulata, e i fermi ancora da giustificare. **MTBF/MTTR**
(`/api/downtime/reliability`): i guasti sono i fermi non pianificati e non
giustificati; MTTR la loro durata media; MTBF il tempo pianificato (i turni,
o tutto il tempo senza turni) meno ogni fermo, sui guasti.

**Correggere un fermo.** Un fermo che nessuno ha rilevato si registra a mano,
con inizio, fine e causale. Un responsabile di produzione ne corregge gli
orari, lo **divide** in due (la prima parte tiene la causale, la seconda è da
giustificare) o lo **annulla**. Correggere e annullare chiedono il motivo.
Due fermi della stessa macchina non si sovrappongono (409). Ogni modifica,
giustificazioni comprese, resta in `downtime_changes` con chi, quando, perché
e com'era prima (`GET /api/downtime/changes`, "Storico modifiche" nella
pagina). L'albero delle perdite OEE si aggiorna da sé.

I **micro-fermi** (più brevi di `min_seconds`) non si giustificano: se ne
tengono il numero e i secondi per macchina e ora
(`GET /api/downtime/micro-stops`, in fondo all'analisi dei fermi).

**Con il motore OEE**: ogni cinque minuti il runtime scrive i fermi chiusi
degli ultimi due giorni nell'albero delle perdite di ogni profilo OEE che
misura la macchina (un profilo il cui tag di tempo di marcia, di prodotti o
di buoni è associato a essa): origine `downtime`, categoria la perdita OEE
della causale, `unjustified_stop` finché nessuno lo giustifica, nessuna per
un fermo pianificato senza categoria di perdita. Una giustificazione data in
seguito aggiorna il record. I fermi fuori dai turni non vengono scritti
(nessun tempo pianificato, nessuna perdita), così come il motore OEE esclude
le ore non pianificate.

Il **tempo di produzione pianificato** è la finestra meno l'**unione** dei
tratti in cui la linea non deve produrre: fuori da ogni turno (un profilo
che rispetta i turni), le finestre di manutenzione e i fermi delle sue
macchine giustificati come pianificati (un profilo che rispetta la
manutenzione). Un fermo pianificato dentro una finestra di manutenzione, o
oltre la fine del turno, viene escluso una sola volta — prima il tempo
veniva sommato, e la sovrapposizione esclusa due volte
(`internal/intervals`). Anche i turni sovrapposti contano una volta. Una
finestra di manutenzione intitolata come cambio formato (`setup`, `cambio`,
`changeover`) resta tempo pianificato: l'albero delle perdite la registra
come perdita di attrezzaggio. La perdita di un fermo nell'albero esclude la
sua parte dentro una finestra di manutenzione (non è tempo pianificato,
quindi non è una perdita), così l'albero non contiene mai più della
disponibilità persa.

## SPC

Una caratteristica ha una carta:

| Carta | Rappresenta | Sottogruppo |
|---|---|---|
| X̄-R | medie, escursioni | 2–25 valori (ideale 2–10) |
| X̄-S | medie, deviazioni standard | 2–25 valori (ideale ≥ 10) |
| I-MR | valori individuali, escursioni mobili | 1 valore |
| p | frazione di difettosi | difettosi su una dimensione che può variare |
| np | numero di difettosi | difettosi su una dimensione costante |
| c | difetti | difetti per unità di dimensione costante |

I **limiti** sono calcolati dai sottogruppi di una finestra **di
riferimento** (`POST …/baseline {"from","to"}`), quando il processo era sotto
controllo, e conservati: i sottogruppi successivi vengono giudicati rispetto
a essi. Senza una finestra di riferimento la carta mostra limiti di prova
dai punti visualizzati e non solleva allarmi. I fattori provengono dalla
tabella d2/d3 (ASTM E2587) e dalla funzione gamma per c4; i test unitari li
verificano, insieme ai limiti di ogni carta e alla capacità, rispetto a
valori calcolati in modo indipendente in Python
(`internal/mes/spc/testdata`).

**Capacità** (carte per variabili): Cp, Cpk dalla sigma entro i sottogruppi
(R̄/d2, s̄/c4, MR̄/1,128), Pp, Ppk dalla deviazione standard complessiva; con
un solo limite di specifica solo Cpk/Ppk da quel lato.

**Regole**: Nelson 1–8 (oltre 3σ; 9 da un lato; 6 in tendenza; 14 alternati;
2 su 3 oltre 2σ; 4 su 5 oltre 1σ; 15 entro 1σ; 8 oltre 1σ) o Western
Electric (1, 5, 6 e 8 da un lato). Un punto della carta di dispersione oltre
i suoi limiti conta come regola 1. Ogni regola viene valutata sulla finestra
che termina con il nuovo sottogruppo.

**Allarmi**: un sottogruppo che viola una regola apre un allarme (tipo
`spc`, con la gravità della caratteristica) sul tag della caratteristica —
una normale riga di `alarm_events`, così il workflow ISA-18.2 lo gestisce
come qualsiasi altro: console, riconoscimento con commento, accantonamento,
escalation, notifiche, webhook, l'evento sul namespace. Un sottogruppo
tornato sotto controllo lo fa rientrare. Una caratteristica senza tag
registra le sue violazioni ma non solleva allarmi.

**Campionamento**: manuale (il tablet, l'API, la CLI), o automatico dal tag
di misura ogni `interval_s`: per le carte per variabili gli ultimi n valori
letti; per p/np l'incremento del contatore dei difettosi (tag) su quello del
contatore degli ispezionati (tag della dimensione); per c l'incremento del
contatore dei difetti. `GET /api/quality/due` elenca le caratteristiche
manuali il cui intervallo è trascorso: ciò che il pannello chiede di
compilare all'operatore.

**Più core-api** (alta disponibilità, docs/deploy/HIGH_AVAILABILITY.md, o
più istanze dietro un bilanciatore) ricevono ciascuna i valori e ciascun
runtime preleva i campioni automatici. Un campione appartiene a uno **slot
di campionamento** (il suo orario sull'intervallo, allineato sull'epoch, così
ogni core-api concorda) e `quality_samples` ne conserva uno per
caratteristica e slot (un indice univoco): vince il primo salvato, gli altri
vengono scartati senza errore, e solo quello viene giudicato dalle regole —
un sottogruppo per intervallo e nessun allarme duplicato.

## Tracciabilità

Lotti e ordini formano un grafo bipartito: `consumed` (lotto → ordine) e
`produced` (ordine → lotto). `GET /api/traceability/lots/:id/trace?direction=`
lo percorre **in avanti** (dove è andato un lotto: gli ordini che lo hanno
usato e ciò che hanno prodotto, e così via) o **all'indietro** (di cosa è
fatto un lotto), con un limite di profondità e i cicli interrotti. Ogni
ordine raggiunto riporta i valori di processo della sua macchina durante
l'esecuzione (i primi 50 ordini).

La **quantità di un lotto** è quella ricevuta o prodotta in tutto: ciò che
gli ordini ne consumano viene tolto da sé quando si controlla quanto ne
resta. Zero vuol dire che non si sa quanta ce n'è.

Un collegamento indica il lotto per `lot_id` o per codice. Un lotto
**prodotto** con un codice nuovo viene creato e contiene ciò che vi è stato
prodotto, anche in più volte. Se invece il lotto era già registrato con una
quantità, ciò che si produce prima la riempie, poi la fa crescere. Quello che
la qualità ha scartato, o una correzione al ribasso, non torna indietro,
nemmeno se la produzione viene cancellata e registrata di nuovo. Un movimento
conta nell'unità che il lotto aveva quando è stato registrato, anche se poi
l'unità del lotto viene corretta. Un lotto **consumato** deve potersi usare:

| `code` | Perché è rifiutato |
|---|---|
| `lot_not_found` (400) | nessun lotto con questo codice: di solito è un errore di battitura. `"create_lot": true` lo crea, per il materiale mai ricevuto a sistema, con la quantità ricevuta in `lot_quantity` se la si conosce |
| `lot_not_available` (409) | in quarantena, bloccato, consumato, scartato o reso |
| `lot_expired` (409) | scaduto (l'ultimo giorno è valido), secondo la data dell'organizzazione |
| `lot_quantity` (409) | ne resta meno di quanto indicato: se ce n'è di più si corregge la quantità ricevuta o prodotta in tutto (**Modifica** nella pagina). Un lotto con quantità 0, cioè sconosciuta, o in un'altra unità, non viene confrontato |

Un responsabile qualità o un amministratore può farlo consumare lo stesso
indicando il motivo in `override` (non per un codice sconosciuto): il motivo
resta sul collegamento e nell'audit.

**Modificare un lotto.** `PUT /api/traceability/lots/:id` cambia solo i campi
indicati: quelli assenti restano come sono (una data si toglie con `""`). Con
`seen_status`, lo stato che si è letto, la modifica è rifiutata se nel
frattempo è cambiato (`409`, `lot_moved`). Solo la qualità (il ruolo
Responsabile qualità o un amministratore), altrimenti `403`, `code`
`quality_role`:

- porta un lotto fuori da quarantena, blocco, scarto o reso, e ne cambia
  codice, articolo, tipo, quantità, unità e date finché è fermo;
- dà altro tempo a un lotto scaduto, o gli cambia codice.

Fornitore, note e campi personalizzati restano a tutti. Con il modulo
`quality_nc` un lotto trattenuto da una non conformità aperta esce solo con
la sua disposizione (`409`, `lot_in_nc`). L'audit registra stato, quantità,
scadenza e codice prima e dopo.

Cancellare un collegamento toglie al lotto prodotto ciò che gli aveva
aggiunto, e così cancellare l'ordine che l'aveva prodotto. Un collegamento, o
un lotto con i suoi collegamenti, resta leggibile nell'audit quando viene
cancellato (lotto, ordine, quantità, chi lo aveva registrato); quelli
registrati da un batch non si cancellano, né con il lotto né con l'ordine
(`409`, `link_in_batch`).

Il percorso legge solo i collegamenti che attraversa, un livello alla volta,
e i lotti e gli ordini raggiunti con una query ciascuno. Senza `depth`
scende di 20 collegamenti (dieci ordini a monte o a valle nella genealogia)
e si ferma a 2.000 lotti e ordini; `truncated: true` indica che la
genealogia prosegue oltre quanto restituito (la pagina lo segnala: una
traccia da un lotto dell'ultimo livello la prosegue).

L'etichetta GS1 di un lotto (QR code e GS1-128) e la scansione dei codici
GS1 che apre un lotto: [GS1.md](GS1.md).

## Pannello operatore

`/operator-panel`, per un tablet da 10" alla macchina (usa il layout
responsive dell'app e funziona installato come PWA): la macchina viene
scelta una volta e ricordata sul dispositivo; l'ordine corrente con grandi
pulsanti di avvio, pausa, ripresa e completamento, i suoi pezzi e l'OEE,
rapidi +1/+10 buoni e +1/+5 scarti; gli ordini rilasciati da avviare quando
nessuno è in corso, toccandoli o leggendone il codice con un lettore; un
tastierino per una quantità qualsiasi, la causale dello scarto e i
rilavorati; un fermo da segnalare; per un ciclo, la fase attiva alla macchina con i propri
pulsanti, o le fasi pronte da avviare lì; i fermi da giustificare; i
campioni dovuti. Ogni parte viene mostrata solo quando il suo modulo è
attivo.

## Connettori ERP

Un connettore mappa i campi dell'ERP su quelli di OpenEdge
(`GET /api/erp/fields`):

- ordini: `code`, `external_ref`, `item`, `item_description`, `quantity`,
  `uom`, `machine` (il nome della macchina), `line`, `planned_start`,
  `planned_end`, `ideal_cycle_s`, `notes`, e i campi personalizzati
  dell'organizzazione come `custom.<key>` (allo stesso modo per ordini,
  fasi, consuntivi e consuntivi di fase; una colonna CSV intestata
  `custom.<key>` viene letta senza mappatura; un ordine importato riceve i
  valori predefiniti dei campi, i suoi campi obbligatori restano da
  compilare: [CUSTOM_FIELDS.md](CUSTOM_FIELDS.md));
- consuntivi: `code`, `external_ref`, `item`, `status`, `good`, `scrap`,
  `uom`, `machine`, `started_at`, `completed_at`, `closed_at`, e — solo
  quando la mappatura li indica — le ore timbrate sull'ordine
  (`labor_hours`, `setup_labor_hours`, `labor_operators`,
  [LABOR.md](LABOR.md)), anche sui consuntivi di fase;
- `orders.operations`: dove si trova il ciclo di un ordine (un array JSON:
  `to_ProductionOrderOperation.results` in un ordine OData v2 con
  `$expand`; in un CSV, una colonna che contiene un array JSON), e
  `operations` i suoi campi: `operation` (il numero dell'ERP, "0010":
  sequenza e riferimento), `name`, `work_center`, `machine`, `setup_s`,
  `run_s`, `quantity` (la macchina di una fase per nome o per quello del suo
  centro di lavoro; se sconosciuta, la fase non ne ha e si esegue a mano);
- `operation_confirmations`: `code`, `external_ref`, `operation`,
  `operation_name`, `work_center`, `machine`, `good`, `scrap`, `uom`,
  `started_at`, `completed_at`, `final` (quello dell'ultimo stadio). Se
  indicati, vengono inviati solo i campi nominati.

Un campo omesso viene mappato sulla colonna (o chiave) con il suo stesso
nome; un nome puntato legge (e scrive) JSON annidato.

**REST**: `GET pull_url` risponde con un elenco JSON (in `items_path`: `""`
il documento, `value` OData v4, `d.results` OData v2); ogni consuntivo viene
inviato con `POST` a `push_url` con un `Idempotency-Key`, quello di ogni fase
(con `confirm_operations`) a `operation_push_url` (o `push_url`) con una
propria chiave; `confirmation_id_path` indica l'id nella risposta,
conservato con il consuntivo. Il token è conservato cifrato
(`ENCRYPTION_KEY`; senza di essa un segreto è rifiutato con 409), inviato
come `Authorization: Bearer …` o in un altro header, e mai restituito. Sono
accettati solo URL http(s) senza credenziali, e consentiti dalla policy
delle connessioni in uscita (sotto).

Il connettore REST è generico, e i preset e il tipo `dynamics` sono costruiti
sopra di esso:

- **autenticazione** (`auth`): il token in un header (predefinito, come
  sopra), `basic` (`username`, il segreto è la password), `oauth2` (sotto) o
  `none`; `api_key_header` invia in più il **secondo segreto**
  (`secret2`, cifrato come il primo, mai restituito: `has_secret2`) in
  quell'header (`x-api-key` di Epicor); `headers` sono header fissi non
  segreti (`Prefer: transient`), mai `Authorization` o `Cookie`;
- **lettura**: `pull_method` `GET` (predefinito) o `POST` con `pull_body`
  (un'API di query: SuiteQL di NetSuite);
- **paginazione** (`paging.mode`): `next_link` (l'URL della pagina dopo in
  `next_path`: `@odata.nextLink`, `d.__next`, `links[rel=next].href`),
  `offset` (`offset_param`/`limit_param`, fino a una pagina corta o a
  `has_more_path` falso: `hasMore` di Oracle), `page` (`page_param` da
  `page_start`); `limit` per pagina (100), `max_pages` (50). Un percorso
  legge anche un elemento di una lista: `results.0.records`, o quello con
  una chiave data: `links[rel=next].href`;
- **consuntivi**: `push_url` e `operation_push_url` accettano `{code}`,
  `{external_ref}` e `{operation}` (`…/workOrder/{external_ref}/!transform/…`);
  `push_encoding` `json` (il corpo) o `query` (i campi come parametri
  dell'URL: le transazioni MI di Infor M3); `mapped_only` invia solo i
  campi nominati dalla mappatura (un'entità OData rifiuta gli altri);
  `confirmation_extra` aggiunge campi fissi (`dataAreaId`,
  `OrganizationCode`); `confirmation_error_path` tratta come rifiuto una
  risposta 2xx con un valore lì (M3 risponde 200 con `errorMessage`);
  `confirmation_id_path` `header:Location` legge l'id dall'ultimo segmento
  dell'header `Location` (NetSuite risponde 204).

**OAuth2** (`auth: "oauth2"`, `oauth2`): `token_url`, `client_id`,
`scope`; `grant` `client_credentials` (predefinito; Microsoft Entra ID,
Oracle IAM, SAP BTP) o `password` (l'account di servizio di Infor ION:
`username` è `saak`, il secondo segreto è `sask`); `client_auth` `basic`
(predefinito), `body` (`client_id`/`client_secret` nel form) o
`private_key_jwt` (RFC 7523: un JWT firmato con il segreto, una chiave
privata PEM, `algorithm` PS256/RS256/ES256 e `key_id`; `jwt_scope_claim`
mette lo scope nel JWT come lista: il flusso machine-to-machine di
NetSuite). Il segreto è il client secret (o la chiave). Il token è tenuto in
memoria fino a un minuto prima della scadenza (`expires_in`) ed è condiviso
dalle esecuzioni; un `401` dell'ERP lo scarta e la chiamata viene ripetuta
una volta con un token nuovo (la richiesta rifiutata non è stata eseguita).
Lo stesso meccanismo serve SAP (`auth: "oauth2"`) e Dynamics 365.

**CSV**: upload (`POST /api/erp/connectors/:id/import`, il corpo o il campo
multipart `file`) e download (`GET …/export.csv?mark=true`, quelli delle
fasi con `kind=operations`), oppure file: il job pianificato legge `*.csv`
da `$OPENEDGE_ERP_DIR/{org}/{connector}/in` (spostati in `in/done` una volta
letti) e scrive `…/out/confirmations-<time>.csv` (e
`…/out/operations-<time>.csv`). Delimitatore `;` per impostazione
predefinita; numeri come `1.234,5` o `1234.5`; date nel formato del
connettore o in quelli usuali. Le celle esportate che inizierebbero una
formula sono racchiuse tra virgolette.

**Idempotente**: un record già importato con lo stesso contenuto viene
saltato; uno modificato aggiorna il suo ordine (e il suo ciclo) finché
l'ordine non è stato avviato, e dopo viene segnalato; un codice ordine che
esiste da un'altra fonte non viene toccato. Un record che non si può usare
(quantità illeggibile, macchina sconosciuta) resta tra gli **ordini non
presi** (`erp_import_errors`) con il motivo, finché non arriva corretto.

### Scambio con l'ERP

Un consuntivo parte quando l'ordine viene chiuso (o completato,
`confirm_on`), e per ogni fase quando questa si completa
(`confirm_operations`; l'ordine di un ciclo non viene allora consuntivato di
nuovo nel suo insieme). Ogni messaggio è una riga di `erp_messages` con le
sue quantità: ciò che manca da dire all'ERP è ciò che è stato fatto meno ciò
che i messaggi arrivati hanno già detto.

| Tipo (`kind`) | Quando |
|---|---|
| `partial` | con `partial_confirmations`, a ogni esecuzione mentre il lavoro è in corso, se ci sono pezzi nuovi |
| `final` | il lavoro è finito: il resto, anche zero |
| `correction` | le quantità sono cambiate dopo: la differenza, anche negativa |
| `reversal` | lo storno di un messaggio precedente, quando le quantità sono scese e l'ERP sa stornare |

- **Quantità** (`confirm_quantities`): `difference` (predefinito), i pezzi
  fatti dall'ultimo messaggio; `total`, tutti quelli fatti finora. SAP vuole
  le differenze; Odoo i totali con il metodo `write`, le differenze con
  `create`. Le ore di manodopera vanno una volta sola, con il finale. Il
  campo `kind` si manda solo se la mappatura lo nomina.
- **Storni**: con SAP la function import `cancel_function` (predefinita
  `CancelProdnOrdConf` su v2; `-` per nessuna) con la chiave della conferma;
  con un ERP REST `reversal_url` (`{confirmation}` è l'id dato dall'ERP), un
  `POST` con `code`, `external_ref`, `operation` e `confirmation`. I messaggi
  arrivati si stornano dall'ultimo al primo finché serve, poi parte un nuovo
  consuntivo. Senza storno parte la differenza negativa; SAP non ne accetta,
  e il messaggio resta da sistemare a mano.
- **Correzioni**: un ordine o una fase si può riaprire anche dopo il
  consuntivo; la correzione parte quando torna finito. Non si può finché un
  suo messaggio è senza risposta.

**Al massimo una volta**: ogni messaggio viene **preso in carico** nel
database prima di essere inviato: di due esecuzioni o due core-api che si
incontrano, una vince e l'altra lo salta. Poi, a seconda di come è andato
l'invio:

| Esito | `status` | Reinviato? |
|---|---|---|
| l'ERP lo ha accettato (2xx) | `sent`, con l'id dell'ERP | mai |
| l'ERP lo ha rifiutato (un'altra risposta), o la richiesta non è mai partita (nessuna connessione, policy in uscita) | `refused`, con l'errore | sì, alla prossima esecuzione, con le quantità di quel momento |
| la richiesta è stata scritta e non è arrivata risposta (timeout, connessione interrotta, `502`/`504` di un gateway) | `unknown` | **no**, e nemmeno altro su quell'ordine: verificare l'ERP, poi rimandarlo o segnarlo come sistemato |
| core-api si è fermato durante l'invio | `sending`, dopo 15 minuti `unknown` | no |
| rimesso in coda da una persona | `queued` | sì, uguale a prima |
| registrato nell'ERP a mano | `handled` | mai: le sue quantità contano come comunicate |

In **Impostazioni › Integrazioni › Connettori ERP**, la scheda **Da
sistemare** elenca i consuntivi non arrivati e gli ordini non presi, ciascuno
con il suo motivo; un amministratore rimanda un singolo messaggio (parte
subito) o lo segna come sistemato, con il numero che ha nell'ERP. **Messaggi
inviati** è lo storico. **Prova il collegamento**, dal menu di un connettore,
prova l'accesso e legge la prima pagina di ordini come li interpreta la
mappatura, senza importare né registrare nulla; l'invio si prova solo con SAP
(il servizio risponde e dà il token CSRF), perché altrove una prova
registrerebbe un consuntivo vero.

Lo stesso messaggio porta sempre la stessa chiave: `Idempotency-Key:
openedge-{org}-{connector}-{order}` (`…-op-{operation}`; dal secondo
messaggio in poi con il suo numero in coda) su REST, un UUID fisso in
`ExternalSystemConfirmation` su SAP (sotto), così uno rimandato può essere
riconosciuto da un ERP che deduplica, o cercato a mano in uno che non lo fa.
Il client HTTP di Go non ripete mai un messaggio di sua iniziativa. Un file
CSV o un download prende in carico allo stesso modo; se il file non può
essere scritto i suoi messaggi risultano rifiutati e vanno nel prossimo.

Con `interval_s` (≥ 60) il connettore gira da solo; ogni esecuzione viene
presa in carico nel database, così con più core-api la esegue uno solo. Le
esecuzioni sono registrate (`GET …/runs`).

### SAP (OData v2 e v4)

Un connettore di tipo `sap` legge gli ordini di produzione da un servizio
OData di S/4HANA e invia i consuntivi a un altro. I nomi sotto sono gli
esempi dei servizi PP (`API_PRODUCTION_ORDER_2_SRV`, entity set
`A_ProductionOrder_2`; `API_PROD_ORDER_CONFIRMATION_2_SRV`,
`ProdnOrdConf2`): ciascuno è configurabile, e va verificato sul sistema del
cliente (il suo `$metadata`).

```json
{"name": "S/4HANA", "kind": "sap", "interval_s": 300, "secret": "…",
 "config": {"confirm_on": "closed", "sap": {
   "odata_version": "v2",
   "order_service_url": "https://s4.example.com/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV",
   "orders_entity_set": "A_ProductionOrder_2",
   "orders_query": "$filter=ProductionPlant eq '1010'&$expand=to_ProductionOrderOperation",
   "confirmation_service_url": "https://s4.example.com/sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV",
   "confirmation_entity_set": "ProdnOrdConf2",
   "confirmation_id_fields": ["ConfirmationGroup", "ConfirmationCount"],
   "client": "100", "auth": "basic", "username": "RFC_OPENEDGE",
   "default_operation": "0010", "cancel_function": "CancelProdnOrdConf"}}}
```

- **Autenticazione**: `basic` (`username`, il segreto è la password) o
  `oauth2` (client credentials: `token_url`, `client_id`, `scope`; il
  segreto è il client secret, l'access token viene ottenuto una volta per
  esecuzione). Il segreto è conservato cifrato con `ENCRYPTION_KEY` (409
  senza di essa) e mai restituito. `client` aggiunge `sap-client` a ogni
  chiamata.
- **Ordini**: `GET {order_service_url}/{orders_entity_set}?{orders_query}`
  (`$format=json` su v2), seguendo `d.__next` (v2) o `@odata.nextLink` (v4)
  per al massimo `max_pages` pagine; i record sono in `d.results` (v2) o
  `value` (v4). Importati come quelli di qualsiasi connettore, in modo
  idempotente, con il loro ciclo.
- **Consuntivi**: uno per ogni fase completata, e uno per ogni ordine senza
  ciclo su `default_operation` quando viene chiuso (o completato,
  `confirm_on`), marcato come finale. Prima del primo `POST` il connettore
  ottiene un **token CSRF** (`GET {confirmation_service_url}/` con
  `x-csrf-token: Fetch`) e conserva i cookie della sessione; il token e i
  cookie accompagnano ogni `POST` dell'esecuzione. Un `403` (token scaduto,
  o `x-csrf-token: Required`) ottiene un nuovo token e invia ancora una
  volta; un altro 4xx è SAP che rifiuta il consuntivo (il suo messaggio è nel
  registro dell'esecuzione e sul messaggio, che resta rifiutato). Gli id
  assegnati da SAP (`confirmation_id_fields`, uniti da `/`) vengono
  conservati: un consuntivo viene inviato al massimo una volta (vedi **Al
  massimo una volta** sopra). Su v2 ogni consuntivo porta un UUID fisso per
  consuntivo in `ExternalSystemConfirmation` (`external_key_field`, `-` per
  nessuno): cercarlo in SAP prima di rimettere in coda uno `unknown`.
- **Storni**: `POST {confirmation_service_url}/{cancel_function}` con i
  `confirmation_id_fields` come parametri
  (`?ConfirmationGroup='…'&ConfirmationCount='…'`) e il token CSRF. Il nome
  della function import non è stato verificato su un sistema vero: va
  controllato nel `$metadata` del cliente.
- **Valori**: in OData v2 le quantità sono stringhe e le date `/Date(ms)/`,
  in v4 numeri semplici e date ISO; `final` viene scritto come
  `final_value` ("X" per impostazione predefinita) o "" per un consuntivo
  parziale. I valori di `FinalConfirmationType` sono quelli del dominio
  `AUERU_VS`: "" parziale, "X" finale, "1" finale automatico (decide SAP in
  base alla quantità). I connettori salvati prima che questo predefinito
  cambiasse mantengono l'"1" con cui sono stati salvati.
- **Mappatura** — i predefiniti, ciascuno sostituito da un campo indicato:

  | OpenEdge | SAP (esempio) |
  |---|---|
  | ordini `code`, `external_ref` | `ManufacturingOrder` |
  | `item`, `quantity`, `uom` | `Material`, `TotalQuantity`, `ProductionUnit` |
  | `planned_start`, `planned_end` | `MfgOrderPlannedStartDate`, `MfgOrderPlannedEndDate` |
  | `operations` | `to_ProductionOrderOperation.results` (v2), `_ProductionOrderOperation` (v4) |
  | fasi `operation`, `name`, `work_center`, `quantity` | `ManufacturingOrderOperation`, `MfgOrderOperationText`, `WorkCenter`, `OpPlannedTotalQuantity` |
  | consuntivi di fase `code`, `operation` | `OrderID`, `OrderOperation` |
  | `good`, `scrap`, `uom`, `final` | `ConfirmationYieldQuantity`, `ConfirmationScrapQuantity`, `ConfirmationUnit`, `FinalConfirmationType` |

  **Fonti** (verificate 2026-12): ogni nome sopra, gli entity set e la
  navigazione `to_ProductionOrderOperation` sono proprietà dei metadati dei
  servizi v2 così come pubblicati nei client generati da SAP per essi — i
  pacchetti SAP Cloud SDK for JavaScript
  `@sap/cloud-sdk-vdm-production-order-v2-service` (`A_ProductionOrder_2`,
  `A_ProductionOrderOperation_2`) e
  `@sap/cloud-sdk-vdm-production-order-confirmation-v2-service`
  (`ProdnOrdConf2`: `OrderID`, `OrderOperation`, `Sequence`,
  `ConfirmationYieldQuantity`, `ConfirmationScrapQuantity`,
  `ConfirmationUnit`, `FinalConfirmationType`, `ConfirmationGroup`,
  `ConfirmationCount`, `ExternalSystemConfirmation`), versione 2.1.0; SAP
  API Business Hub, `API_PRODUCTION_ORDER_2_SRV` e
  `API_PROD_ORDER_CONFIRMATION_2_SRV`
  (https://api.sap.com/api/API_PROD_ORDER_CONFIRMATION_2_SRV). I valori del
  flag finale: dominio `AUERU_VS`
  (https://www.sapdatasheet.org/abap/doma/aueru_vs.html). I nomi v4 non sono
  stati verificati su metadati v4 pubblicati: verificarli sul sistema del
  cliente.

- **Macchine**: la macchina di una fase è la macchina che porta il nome del
  suo centro di lavoro (dare alle macchine il nome dei centri di lavoro).

### Microsoft Dynamics 365

Un connettore di tipo `dynamics` legge gli ordini di produzione da Dynamics
365 e vi invia i consuntivi, in OData v4, autenticato con Microsoft Entra
ID (client credentials: `https://login.microsoftonline.com/{tenant}/oauth2/v2.0/token`,
scope `https://api.businesscentral.dynamics.com/.default` o
`{base_url}/.default`). Gira sulla macchina del connettore REST: pagine
seguite con `@odata.nextLink` (al massimo `max_pages`), token in cache,
solo i campi mappati nei consuntivi, ogni consuntivo preso in carico,
inviato una volta e conservato con l'id che l'ERP gli ha dato.

**Business Central** (`variant: "business_central"`): gli ordini sono letti
da `{base_url}/{api_path}/companies({company_id})/{orders_entity}`, dove
`base_url` è `https://api.businesscentral.dynamics.com/v2.0/{tenant_id}/{environment}`
(sostituibile, per esempio on-prem). L'API standard v2.0 non espone gli
ordini di produzione: il predefinito è l'API analytics,
`api/microsoft/analytics/v1.0` con `manufacturingProductionOrders` (campi
`no`, `sourceNo`, `description`, `quantity`, `startingDate`, `endingDate`,
`status`). Per i consuntivi lo standard non ha un endpoint: il cliente
pubblica una **API page** (per esempio sul giornale di output), e il
connettore vi invia con `confirmation_api_path` (il suo
`api/{publisher}/{group}/{version}`) e `confirmation_entity`; senza
un'entità non viene inviato nulla.

```json
{"name": "Business Central", "kind": "dynamics", "interval_s": 600, "secret": "<client secret>",
 "config": {"confirm_on": "closed", "dynamics": {
   "variant": "business_central",
   "tenant_id": "contoso.onmicrosoft.com", "client_id": "00000000-0000-0000-0000-000000000000",
   "environment": "production", "company_id": "11111111-2222-3333-4444-555555555555",
   "orders_query": "$filter=status eq 'Released'",
   "confirmation_api_path": "api/contoso/mes/v1.0", "confirmation_entity": "outputLines"}},
 "mapping": {"confirmations": {"code": "orderNo", "good": "outputQuantity", "scrap": "scrapQuantity"}}}
```

**Finance and Operations / Supply Chain Management** (`variant:
"finance_operations"`): `base_url` è quello dell'ambiente
(`https://contoso.operations.dynamics.com`); gli ordini sono letti da
`{base_url}/data/ProductionOrderHeaders` (`orders_entity`), con
`cross-company=true` (`cross_company`) e un filtro `dataAreaId eq '…'`
(`data_area_id`, aggiunto a `orders_query`). I consuntivi vanno all'entità
dati che il cliente indica (`confirmation_entity`, e
`operation_confirmation_entity` per quelli di fase: per esempio un'entità
del giornale di dichiarazione di finito o di route card), con `dataAreaId`
aggiunto (`confirmation_extra` per gli altri campi fissi, come il nome del
giornale).

```json
{"name": "D365 SCM", "kind": "dynamics", "interval_s": 600, "secret": "<client secret>",
 "config": {"confirm_operations": true, "dynamics": {
   "variant": "finance_operations", "tenant_id": "contoso.onmicrosoft.com",
   "client_id": "00000000-0000-0000-0000-000000000000",
   "base_url": "https://contoso.operations.dynamics.com", "data_area_id": "usmf",
   "orders_query": "$filter=ProductionOrderStatus eq Microsoft.Dynamics.DataEntities.ProdStatus'Released'",
   "confirmation_entity": "<entità del giornale>", "confirmation_id_fields": ["JournalNumber", "LineNumber"]},
   "confirmation_extra": {"JournalNameId": "RAF"}}}
```

- **Lato ERP**: una *app registration* in Microsoft Entra ID con un client
  secret; in Business Central la registrazione nella pagina *Microsoft
  Entra applications* con i permessi sulle tabelle lette e scritte; in
  F&O la registrazione nella pagina *Microsoft Entra ID applications*
  legata a un utente con i ruoli necessari. Gli URL passano per la policy
  delle connessioni in uscita.
- **Mappatura** — i predefiniti, ciascuno sostituito da un campo indicato:

  | OpenEdge | Business Central (analytics) | Finance and Operations |
  |---|---|---|
  | `code`, `external_ref` | `no` | `ProductionOrderNumber` |
  | `item`, `item_description` | `sourceNo`, `description` | `ItemNumber` |
  | `quantity` | `quantity` | `ScheduledQuantity` |
  | `planned_start`, `planned_end` | `startingDate`, `endingDate` | `ScheduledStartDate`, `ScheduledEndDate` |
  | consuntivi `code`, `good`, `scrap` | `orderNo`, `outputQuantity`, `scrapQuantity` (esempi per una API page) | `ProductionOrderNumber`, `ReportedGoodQuantity`, `ReportedErrorQuantity` (esempi) |

  **Fonti** (verificate 2026-12): Microsoft Learn, *manufacturingProductionOrder
  resource type* e *Get manufacturingProductionOrders* (API analytics di
  Business Central); *Endpoints for the APIs for Dynamics 365 Business
  Central*; Common Data Model, `ProdProductionOrderHeaderEntity`
  (`ProductionOrderNumber`, `ItemNumber`, `ScheduledQuantity`,
  `ScheduledStartDate`, `ScheduledEndDate`). I campi dei consuntivi sono
  esempi: dipendono dall'entità scelta dal cliente.

### Odoo

Un connettore di tipo `odoo` usa l'API esterna di Odoo in **JSON-RPC**
(`POST {url}/jsonrpc`): `common.authenticate` con database, login e **API
key** (il segreto, cifrato; `uid` evita l'autenticazione se noto) e
`object.execute_kw` per il resto.

```json
{"name": "Odoo", "kind": "odoo", "interval_s": 300, "secret": "<API key>",
 "config": {"confirm_operations": true, "odoo": {
   "url": "https://acme.odoo.com", "database": "acme-prod", "login": "mes@acme.example",
   "domain": "[[\"state\",\"in\",[\"confirmed\",\"progress\",\"to_close\"]]]",
   "date_fields": "auto", "confirm_model": "mrp.production", "confirm_method": "write"}}}
```

- **Ordini**: `mrp.production` (`model`) con `search_read`, il `domain`
  dato, una pagina alla volta (`page_size` 200, `offset`, ordinati per id,
  al massimo `max_pages`); i suoi **work order** (`mrp.workorder`, con
  `workorders: "off"` per non leggerli) diventano il ciclo:
  numero della fase = id del work order, nome, centro di lavoro (la
  macchina con lo stesso nome). Un many2one arriva come `[id, nome]`:
  `product_id.1` è il nome del prodotto (`[CODICE] Nome`). I `false` di
  Odoo (campo vuoto) sono letti come assenti, le date come UTC.
- **Odoo 16, 17, 18**: le date pianificate si chiamano
  `date_planned_start`/`date_planned_finished` fino alla 16,
  `date_start`/`date_finished` dalla 17; con `date_fields: "auto"` il
  connettore lo chiede a `fields_get`, oppure `v16`/`v17`.
- **Consuntivi**: quello di un ordine è `confirm_model.confirm_method`
  (`mrp.production.write` di `qty_producing`, il predefinito), quello di
  una fase `operation_confirm_model.operation_confirm_method`
  (`mrp.workorder.write` di `qty_produced`); `create` crea invece un record
  (i valori dalla mappatura e da `confirmation_extra`) e Odoo ne risponde
  l'id. L'id conservato è `modello/id`. Un errore JSON-RPC (accesso,
  validazione) è un rifiuto: il consuntivo torna in coda; una risposta
  persa dopo l'invio è `unknown` come per ogni connettore. Il connettore
  **non** chiude l'ordine in Odoo (`button_mark_done`): resta una scelta
  del cliente.
- **Lato ERP**: un utente dedicato con i diritti di Produzione (lettura
  degli ordini e dei work order, scrittura delle quantità) e una sua API
  key (*Preferenze › Sicurezza dell'account › Nuova API key*).

| OpenEdge | Odoo |
|---|---|
| `code`, `external_ref` | `name`, `id` |
| `item`, `quantity`, `uom` | `product_id.1`, `product_qty`, `product_uom_id.1` |
| `planned_start`, `planned_end` | `date_start`, `date_finished` (17+) o `date_planned_start`, `date_planned_finished` (16) |
| `operations` | i work order: `id`, `name`, `workcenter_id.1` |
| consuntivi `good` | `qty_producing` (ordine), `qty_produced` (work order) |

### Preset per altri ERP

Un **preset** è un punto di partenza per un ERP noto: solo dati (URL,
paginazione, autenticazione, mappatura, endpoint dei consuntivi) applicati
a un connettore `rest` (o `csv`) quando viene creato, con i segnaposto
`{…}` riempiti da `preset_params`; poi il connettore si modifica come
qualsiasi altro (il preset resta annotato in `config.preset`). I valori dati
nel connettore vincono su quelli del preset. `GET /api/erp/presets` li
elenca, con i parametri e cosa sono i due segreti; `openedge mes erp
presets` pure.

```json
{"name": "Fusion", "kind": "rest", "interval_s": 900, "secret": "<password>",
 "config": {"preset": "oracle_fusion", "username": "MES_INTEGRATION"},
 "preset_params": {"host": "acme.fa.us2.oraclecloud.com", "organization": "M1"}}
```

**I preset sono provati solo contro simulatori** (`internal/mes`, test
`TestPresetsValidate` e `TestRESTPaging`), non contro i sistemi veri: i nomi
delle risorse e dei campi vanno verificati sul sistema del cliente prima
della messa in servizio.

| Preset | Parametri | Ordini | Consuntivi | Autenticazione |
|---|---|---|---|---|
| `oracle_fusion` | `host`, `organization` | `GET /fscmRestApi/resources/11.13.18.05/workOrders` con `expand=WorkOrderOperation`, `items`, `offset`/`limit` fino a `hasMore` falso | per fase, `POST …/operationTransactions` (`TransactionType` `COMPLETE`) | basic (o OAuth2 di Oracle IAM) |
| `netsuite` | `account`, `client_id`, `certificate_id` | `POST /services/rest/query/v1/suiteql` (SuiteQL sulle `WorkOrd`, `Prefer: transient`), `items`, `links[rel=next]` | `POST /services/rest/record/v1/workOrder/{external_ref}/!transform/workOrderCompletion`, id dall'header `Location` | OAuth2 client credentials M2M, `private_key_jwt` PS256 |
| `infor_m3` | `ion_url`, `token_url`, `client_id`, `service_account`, `facility` | `GET {ion_url}/M3/m3api-rest/v2/execute/PMS100MI/Select`, `results.0.records`, date `YYYYMMDD` | ordine `PMS050MI/RptReceipt`, fase `PMS070MI/RptOperation`, campi in query, `errorMessage` come rifiuto | OAuth2 password grant dell'ION API |
| `epicor_kinetic` | `base_url`, `company` | `GET /api/v2/odata/{company}/Erp.BO.JobEntrySvc/JobEntries` (`$expand=JobOpers`), `value`, `@odata.nextLink` | `POST /api/v2/efx/{company}/OpenEdge/ReportQuantity` (una Epicor Function) | basic + `x-api-key` (secondo segreto) |
| `sage_x3` | — | CSV (`;`, date `YYYYMMDD`): `MFGNUM`, `ITMREF`, `EXTQTY`, `UOM`, `STRDAT`, `ENDDAT` | CSV: `MFGNUM`, `ITMREF`, `CPLQTY`, `REJQTY`, `UOM`, `IPTDAT` | file nella cartella del connettore |

Cosa deve configurare il cliente, lato ERP:

- **Oracle Fusion Cloud SCM**: un utente d'integrazione con i ruoli di
  lettura degli ordini di lavoro e di registrazione delle transazioni di
  operazione (o un'applicazione confidenziale in Oracle IAM per OAuth2:
  `auth: "oauth2"`, `oauth2.token_url`, `client_id`, `scope`);
  `organization` è il codice dell'organizzazione di produzione. Aggiungere
  al `q=` dell'URL degli ordini il filtro di stato desiderato. Gli ordini
  senza fasi non hanno un endpoint nel preset (`push_url` da indicare).
- **Oracle NetSuite**: abilitare *REST Web Services* e *OAuth 2.0*; creare
  un'*Integration record* con il flusso *Client Credentials (Machine to
  Machine)* (il suo client ID è `client_id`); caricare un certificato nel
  *OAuth 2.0 Client Credentials Setup* legandolo a un ruolo con accesso agli
  ordini di lavoro e alle loro chiusure (il suo ID è `certificate_id`, la
  chiave privata PEM è il segreto). `account` è l'ID dell'account nella
  forma dell'host (`1234567`, `1234567-sb1`). Il formato delle date di
  SuiteQL segue le preferenze dell'utente (`date_layout`, `1/2/2006` nel
  preset).
- **Infor CloudSuite / M3**: creare in ION API un *backend service* e
  scaricare il file `.ionapi`: `iu` + tenant è `ion_url`, `pu` + `ot` è
  `token_url`, `ci` è `client_id`, `cs` è il segreto, `saak` è
  `service_account`, `sask` è il secondo segreto; `facility` è il
  FACI. I programmi MI (`PMS100MI`, `PMS050MI`, `PMS070MI`) e i loro campi
  vanno verificati con *MI Test* sul sistema del cliente.
- **Epicor Kinetic**: un'API key (*API Key Maintenance*, legata a un
  *Access Scope* con `Erp.BO.JobEntrySvc` e la funzione) e un utente
  d'integrazione; i consuntivi passano per una **Epicor Function** che il
  cliente scrive (libreria `OpenEdge`, funzione `ReportQuantity`, con i
  parametri `JobNum`, `OprSeq`, `Quantity`, `ScrapQuantity`) e che registra
  la quantità con le regole dell'azienda (Labor o Job Receipt), perché un
  consuntivo diretto via `Erp.BO.LaborSvc` richiede una sequenza di
  chiamate di stato.
- **Sage X3**: un modello di esportazione sugli ordini di produzione e uno
  di importazione per la dichiarazione di produzione (*Suivi de
  production*), in CSV con `;`, letti e scritti nella cartella del
  connettore (`$OPENEDGE_ERP_DIR/{org}/{connector}/in` e `…/out`),
  spostati da un lavoro pianificato del cliente o da una cartella
  condivisa. Le API GraphQL di X3 non coprono in modo uniforme la
  produzione tra le versioni: il CSV è la via comune.

### Connessioni in uscita

Ogni URL che un'organizzazione o un amministratore fornisce alla piattaforma
— i connettori ERP REST, SAP, Dynamics 365 e Odoo, gli URL dei preset,
l'URL del token OAuth, i connettori delle prenotazioni
([RESOURCES.md](RESOURCES.md#i-connettori)), i webhook, Slack, Teams,
InfluxDB — segue un'unica policy (`internal/netguard`):

- **sempre rifiutati**: loopback (il server stesso), link-local
  (`169.254.0.0/16`, `fe80::/10`), i servizi di metadati del cloud
  (`169.254.169.254`, `fd00:ec2::254`, `100.100.100.200`), multicast,
  indirizzo non specificato e `0.0.0.0/8`;
- **reti private** (`10/8`, `172.16/12`, `192.168/16`, `100.64/10`,
  `fc00::/7`) rifiutate quando l'impostazione globale
  `outbound_block_private` è true (`PUT /api/system/settings`, o
  l'interruttore in Impostazioni › Sicurezza, accanto a quello degli
  inoltri MQTT); senza di essa decide `OPENEDGE_OUTBOUND_BLOCK_PRIVATE`:
  **false on-prem** (l'ERP e il sistema delle prenotazioni sono sulla LAN
  dell'impianto), **true** in `docker-compose.vps.yml` e
  `docker-compose.coolify.yml` (un server condiviso, dove la LAN che sta
  dietro non è di nessuno);
- **eccezioni**: `OPENEDGE_OUTBOUND_ALLOW`, dell'operatore del server (una
  variabile d'ambiente, mai di un'organizzazione): CIDR o `ip:port`,
  separati da virgola (un sidecar su questo host: `127.0.0.1:9000`). I
  servizi di metadati non possono essere consentiti.

Un URL viene verificato al salvataggio (400, con il motivo) e di nuovo a
ogni connessione: il nome viene risolto e ogni indirizzo che ha deve passare
(uno rifiutato fa rifiutare il nome), poi vengono contattati solo quelli —
un nome che al salvataggio rispondeva con un indirizzo pubblico e ora con
uno privato (DNS rebinding) viene rifiutato — e ogni redirect passa per lo
stesso controllo (al massimo cinque, solo http(s)).

**Proxy HTTP**: `HTTP_PROXY`, `HTTPS_PROXY` e `NO_PROXY` (o le loro forme
minuscole) nell'ambiente di core-api vengono seguiti, così come li legge
`http.ProxyFromEnvironment` di Go (le destinazioni loopback non passano mai
per il proxy). Attraverso un proxy è il proxy a raggiungere la destinazione,
quindi la destinazione viene verificata prima di consegnare la richiesta: il
suo nome viene risolto su questo server e ogni indirizzo deve superare la
policy sopra; un nome che qui non si risolve non può essere verificato e
viene rifiutato (inserirlo in `NO_PROXY` se è raggiungibile direttamente, o
renderlo risolvibile). Il proxy stesso è una scelta dell'operatore, come
`OPENEDGE_OUTBOUND_ALLOW`, quindi può stare su loopback o sulla LAN: viene
rifiutato solo su un indirizzo di metadati, o su una rete privata finché
`outbound_block_private` è attivo (un server SaaS il cui proxy ha un
indirizzo privato lo elenca in `OPENEDGE_OUTBOUND_ALLOW`, `ip:port`). Il
controllo fatto qui e la risoluzione del nome da parte del proxy sono due
risoluzioni distinte: un nome che cambia indirizzo tra le due spetta al
proxy bloccarlo.

## Report

Tipi di sezione per i modelli di report (docs/modules/REPORTS.md), registrati
da `internal/mes` (`reports.RegisterSection`) e generati dai writer PDF ed
Excel come qualsiasi altro:

| Tipo | Cosa |
|---|---|
| `mes_oee` | l'OEE dell'organizzazione nel periodo (istantanee orarie) e quello di ciascun profilo |
| `mes_production` | i pezzi di ogni turno (buoni, scarti, rilavorati, qualità, buoni al primo colpo) e gli scarti per causale (`top`) |
| `mes_orders` | gli ordini attivi nel periodo: quantità, stato, origine, OEE; `params` `custom_columns` e `custom_filters` aggiungono campi personalizzati come colonne e filtri ([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) |
| `mes_downtime` | fermi, minuti, da giustificare, MTBF/MTTR, Pareto per causale (tabella e grafico; `top`) |
| `mes_spc` | ogni caratteristica: sottogruppi, fuori controllo, media, Cp, Cpk, Pp, Ppk |
| `mes_interconnection` | per macchina: tag e protocollo, dati nel periodo (primo, ultimo, quanti), ordini ricevuti dall'ERP, consuntivi restituiti, comandi inviati |
| `mes_energy_savings` | i risparmi energetici del credito 5.0: con il modulo Energia attivo per l'organizzazione, la sezione `enpi` del pacchetto Energia (EnPI rispetto alla sua baseline, quando `params` indica `enpi_id` o `baseline_id`) ed `energy_yoy` (consumo rispetto all'anno prima, `site_id`, `carrier`); con il modulo spento o non installato, cosa allegare al suo posto |

Le sezioni sono registrate con `reports.RegisterSection` del motore di
report (lo stesso registro usato dal pacchetto Energia); le loro
impostazioni viaggiano in `params`: `{"machines": [3, 4],
"characteristics": [7]}` restringono una sezione (nessuno: tutte), e
macchine e caratteristiche vengono verificate rispetto all'organizzazione al
salvataggio del modello. Modelli forniti (`RegisterTemplate`):
`mes-shift-production` (OEE, pezzi per turno, ordini, Pareto dei fermi, SPC, allarmi) e
`tax-credit-interconnection`, le evidenze per il credito d'imposta Industria
4.0 / Transizione 5.0: l'interconnessione delle macchine con il sistema
informativo di fabbrica — acquisizione automatica dei dati, ordini ricevuti
dall'ERP, consuntivi restituiti, con date e orari — e i risparmi energetici,
da allegare alla perizia tecnica. Una sezione di un modulo spento lo segnala
nel documento.

## Unified Namespace

| Topic | Cosa |
|---|---|
| `uns/{org}/{site}/{area}/{line}/{machine}/_order` | retained: l'ordine corrente della macchina (`order_id`, `code`, `item`, `status`, `quantity`, `good`, `scrap`, `progress`, `started_at`, `planned_start` e `planned_end` del piano pubblicato, `custom`, `ts`) con, per un ciclo, la sua `operation` (`id`, `seq`, `name`, `work_center`, `machine`, `status`, `quantity`, `good`, `scrap`, `progress`, `external_ref`, `custom`), `{"status":"none"}` quando nessuno è attivo; `custom` contiene i campi personalizzati visibili a tutti |
| `…/{machine}/_events/order` | ogni cambio di stato (`event`: start, pause, resume, complete, close, …, con `previous`) e le quantità; quelli di una fase sulla sua macchina (`operation.start`, `operation.complete`, … con la `operation`) |

`_order` è un livello riservato come `_state` e `_oee`: registrato dalla
sincronizzazione del namespace (cancellato quando la macchina viene
rinominata o rimossa) e mai pubblicabile da un login edge.

## API

**Elenchi una pagina alla volta.** Gli elenchi che crescono senza fine —
ordini, fermi, lotti, non conformità, CAPA, registrazioni delle ore —
rispondono con una pagina (un array, come sempre); una pagina piena
nell'ordine predefinito porta l'header `X-Next-Cursor`, e `?cursor=<it>` con
gli stessi filtri restituisce la successiva, letta dall'indice dell'elenco
per quanto profonda sia la pagina (niente `OFFSET`). Le pagine web mostrano
"Carica altri" sotto la tabella. Un elenco ordinato per un campo
personalizzato restituisce solo la prima pagina (`limit` fino a 1.000).

`GET /api/production-orders/current` (il pannello operatore, ogni tre
secondi) restituisce l'ordine con il suo OEE e i suoi fermi, senza lo
storico degli eventi, i valori di processo e i lotti: quelli sono nella
pagina dell'ordine (`GET /api/production-orders/:id`).

| Metodo | Percorso | Chi |
|---|---|---|
| GET | `/api/uns/machines` | membri (nucleo): le macchine con il loro stato |
| GET, POST | `/api/production-orders` | membri, pianificatori |
| GET | `/api/production-orders/report?group_by=&asset_id=&order_id=&from=&to=` | membri |
| GET | `/api/production-orders/access`, `/api/downtime/access` | membri: che cosa può fare chi chiama |
| GET, POST, DELETE | `/api/production-orders/roles[/:id]` `{"user_id","role","area_id"}` | membri, admin |
| GET, POST, PUT, DELETE | `/api/production-orders/scrap-reasons[/:id]` (`?all=1`), POST `/scrap-reasons/seed` | membri, responsabili di tutta l'organizzazione |
| GET | `/api/production-orders/current?asset_id=` | membri |
| GET, PUT, DELETE | `/api/production-orders/:id` | membri, pianificatori |
| POST | `/api/production-orders/:id/actions` `{"action","reason"}` | operatori; `cancel` e `reopen` pianificatori; `close` responsabili |
| POST | `/api/production-orders/:id/quantities` `{"good","scrap","rework","defect_id","reason","client_id"}` | operatori |
| GET | `/api/production-orders/:id/events` | membri |
| GET | `/api/production-orders/:id/operations` | membri |
| POST | `/api/production-orders/:id/operations/:op/actions` `{"action","reason"}` | operatori; `reopen` responsabili |
| POST | `/api/production-orders/:id/operations/:op/quantities` `{"good","scrap","rework","defect_id","reason","client_id"}` | operatori |
| GET | `/api/production-orders/current-operation?asset_id=` | membri: la fase attiva della macchina e quelle pronte |
| GET, POST | `/api/downtime/events` | membri, operatori |
| GET | `/api/downtime/events/:id` | membri |
| PUT | `/api/downtime/events/:id/justify` `{"reason_id","comment"}` | operatori |
| PUT | `/api/downtime/events/:id` `{"start_at","end_at","reason"}` | responsabili |
| POST | `/api/downtime/events/:id/split` `{"at","reason"}`, `/api/downtime/events/:id/void` `{"reason"}` | responsabili |
| GET | `/api/downtime/changes?event_id=&asset_id=&from=&to=`, `/api/downtime/micro-stops?asset_id=&from=&to=` | membri |
| GET, POST, PUT, DELETE | `/api/downtime/reasons[/:id]`, POST `/reasons/seed` | membri, responsabili di tutta l'organizzazione |
| GET, PUT, DELETE | `/api/downtime/detectors[/:id]` | membri, admin |
| GET | `/api/downtime/pareto?group_by=&asset_id=&shift_id=&from=&to=` | membri |
| GET | `/api/downtime/reliability?asset_id=&from=&to=` | membri |
| GET, POST, PUT, DELETE | `/api/quality/characteristics[/:id]` | membri, admin |
| GET | `/api/quality/characteristics/:id/chart?from=&to=&limit=` | membri |
| POST | `/api/quality/characteristics/:id/samples` | membri |
| POST | `/api/quality/characteristics/:id/baseline` | admin |
| GET | `/api/quality/due?asset_id=` | membri |
| GET, POST, PUT, DELETE | `/api/traceability/lots[/:id]` (elenco: `?q=` un testo, `?code=` il codice esatto, `?kind=`) | membri (cancellazione: admin; lotti fermi o scaduti: qualità) |
| GET | `/api/traceability/lots/:id/trace?direction=&depth=&values=` | membri |
| POST, DELETE | `/api/traceability/links[/:id]` `{"kind","order_id","lot_code"\|"lot_id","quantity","uom","create_lot","lot_quantity","override"}` | membri (cancellazione: admin; `override`: qualità) |
| GET | `/api/erp/fields`, `/api/erp/presets`, `/api/erp/connectors[/:id]`, `/api/erp/connectors/:id/runs` | membri |
| POST, PUT, DELETE | `/api/erp/connectors[/:id]` | admin |
| POST | `/api/erp/connectors/:id/run`, `/api/erp/connectors/:id/import`, `/api/erp/connectors/:id/test`, `/api/erp/connectors/:id/requeue` | admin |
| GET | `/api/erp/messages?status=&connector_id=&order_id=&q=&before=&limit=`, `/api/erp/import-errors?connector_id=` | membri |
| POST | `/api/erp/messages/:id/resend`, `/api/erp/messages/:id/settle` | admin |
| DELETE | `/api/erp/import-errors/:id` | admin |
| GET | `/api/erp/connectors/:id/export.csv?mark=true&kind=operations` | admin |

Ogni scrittura è registrata nell'audit (`mes.order.start`,
`mes.downtime.justify`, …).

## CLI e MCP

```bash
openedge mes orders list [--status running,paused] [--machine 3]
openedge mes orders create --code OP-1 --item ART-42 --qty 1200 --machine 3 --total-tag 41 --scrap-tag 42 --cycle 2.5
openedge mes orders update <id> [--qty 1500] [--planned-end 2026-12-18T14:00:00+01:00] …
openedge mes orders start|pause|resume|complete|close|release|reopen|cancel <id> [--reason …]
openedge mes orders qty <id> --good 10 --scrap 2 [--defect <causale>] [--rework 1] [--client-id turno-A-1]   # rimandato con lo stesso nome conta una volta sola
openedge mes ops list <order-id>
openedge mes report [--by shift|hour|day|order|item|machine|operator|reason] [--machine 3] [--from … --to …]
openedge mes scrap-reasons list | add --code BAV --name Bava | delete <id>
openedge mes roles list | add --user 7 --role production_manager [--area 2] | remove <id>
openedge mes ops start|pause|resume|complete|reopen <order-id> <operation-id>
openedge mes ops qty <order-id> <operation-id> --good 10 --scrap 1
openedge mes downtime list [--machine 3] [--unjustified]
openedge mes downtime justify <event-id> --reason <reason-id> [--comment …]
openedge mes downtime record --machine 3 --start … --end … [--reason <reason-id>]
openedge mes downtime correct <event-id> [--start …] [--end …] --reason "…"
openedge mes downtime split <event-id> --at … | void <event-id> --reason "…"
openedge mes downtime changes | micro-stops [--machine 3] [--from … --to …]
openedge mes downtime pareto [--by reason|machine|shift|category|loss] [--from … --to …]
openedge mes downtime reasons
openedge mes spc list | chart <id> | sample <id> --values 10.02,9.98,10.01
openedge mes lots list [-q RESINA] [--kind raw|intermediate|finished]
openedge mes lots consume <lot-code> --order <id> --qty 40 [--uom kg] [--create --received 500] [--override "…"]
openedge mes lots produce <lot-code> --order <id> --qty 100 [--item ART-42] [--kind finished]
openedge mes lots set <lot-code> [--qty 500] [--status quarantine] [--expiry 2027-03-31] [--seen-status available] …
openedge mes trace <lot-code> [--backward]        # con --id, il lotto è indicato dal suo id
openedge mes erp list | presets | run <id> | import <id> orders.csv | export <id> [--mark]
openedge mes erp create -f connettore.json   # anche con "config": {"preset": …} e "preset_params"
openedge mes erp test <id>                    # accesso e primi ordini, senza importare né registrare
openedge mes erp messages [--status all] [--order <id>] | import-errors
openedge mes erp resend <messaggio> | settle <messaggio> --erp-id 00001004/1 --note "…" | dismiss <errore>
```

Strumenti MCP: `list_production_orders`, `get_production_order`,
`create_production_order`, `set_production_order_status`,
`add_order_quantity`, `list_order_operations`, `set_operation_status`,
`add_operation_quantity`, `list_downtime`, `justify_downtime`,
`get_downtime_pareto` (con MTBF/MTTR), `list_downtime_reasons`,
`list_quality_characteristics`, `get_spc_chart`, `add_quality_sample`,
`get_lot_trace`, `list_lots`, `record_lot_movement`, `update_lot` (il lotto si
indica con il suo codice, `lot`, anche se è fatto di sole cifre, o con
`lot_id`), `update_production_order`, `get_production_report`,
`list_scrap_reasons`, `record_downtime`, `correct_downtime`, `split_downtime`,
`void_downtime`, `list_downtime_changes`, `list_micro_stops`,
`list_production_roles`, `list_erp_connectors`, `test_erp_connector`,
`run_erp_connector`, `list_erp_messages`, `send_erp_message`,
`settle_erp_message`, `list_erp_import_errors`. I ruoli e le causali li cambia una persona, dalla
pagina o dalla CLI.

## Test

- `internal/mes/spc`: fattori, limiti delle sei carte, capacità e le otto
  regole rispetto a `testdata/vectors.json` (`statistics` e `math` di
  Python, un verificatore delle regole separato:
  `testdata/gen_vectors.py`).
- `internal/mes`: la macchina a stati dell'ordine, la contabilità dei
  contatori con azzeramenti e giri, l'OEE dell'ordine, il rilevamento dei
  fermi (microfermate, ripristino, minimo), Pareto e MTBF/MTTR, genealogia
  (in avanti, all'indietro, profondità, cicli); su Postgres
  (`OPENEDGE_TEST_DSN`): la vita di un ordine con un azzeramento del
  contatore e una pausa, fermi giustificati e scritti nell'albero delle
  perdite, un allarme SPC sollevato e rientrato, una traccia, un'andata e
  ritorno CSV, e un'altra organizzazione che non vede nulla di tutto ciò.
- `internal/mes/erp`: mappatura, CSV con colonne e numeri all'italiana, JSON
  OData v2, consuntivi come CSV e JSON annidato, cicli importati (OData
  `$expand`, una colonna CSV), consuntivi di fase (valori v2 e v4).
- `internal/mes`, cicli: stadi (sequenziali e paralleli), transizioni,
  quantità dalle fasi; su Postgres un ciclo di quattro fasi con due in
  parallelo eseguito passo per passo (contatori, un fermo attribuito alla sua
  fase, l'ordine messo in pausa e ripreso, completato dalla sua ultima fase),
  un'altra organizzazione esclusa.
- `internal/mes`, SAP: un SAP Gateway `httptest` che impone il token CSRF e
  il suo cookie di sessione (v2 e v4, due pagine di ordini, basic e OAuth2,
  un token scaduto e ottenuto di nuovo, una password errata); su Postgres un
  ordine importato con il suo ciclo, eseguito e ogni fase consuntivata una
  volta con gli id di SAP conservati, un ordine senza ciclo consuntivato
  sulla fase predefinita, nulla inviato due volte, 409 senza
  `ENCRYPTION_KEY`; un connettore REST che consuntiva le fasi.
- `internal/mes`, Dynamics 365, Odoo e preset: un Entra ID e un Business
  Central `httptest` (token in cache e rinnovato dopo un 401, due pagine
  `@odata.nextLink`, un consuntivo con i soli campi mappati e il suo id),
  la vista Finance and Operations (URL, `dataAreaId`, scope); la
  paginazione REST `offset`/`hasMore`, `page` e `links[rel=next]` con una
  lettura in `POST`; ogni preset riempito è un connettore valido senza
  segnaposto; l'asserzione `private_key_jwt` (PS256, `kid`, scope); un Odoo
  JSON-RPC (`authenticate`, `fields_get` 16 e 17, pagine di
  `mrp.production` con i work order, `write`, un rifiuto); su Postgres un
  ordine Odoo con due work order consuntivati una volta ciascuno e uno senza
  consuntivato sull'ordine, nulla inviato due volte.
- `internal/mes`, alta disponibilità: due runtime sullo stesso database che
  campionano gli stessi valori salvano un sottogruppo per slot (carte per
  variabili e p).
- `internal/intervals` e `internal/handlers` (Postgres): tempo pianificato
  con tratti sovrapposti, adiacenti e contenuti, una finestra di cambio
  formato, i turni; l'albero delle perdite limitato da una finestra di
  manutenzione.
- `internal/netguard`: ogni classe rifiutata, le eccezioni dell'operatore,
  rebinding, redirect, un nome con un indirizzo non valido tra quelli
  validi.
- `test/acceptance/mes.sh` (eseguito da `run.sh`): una linea Modbus simulata
  da plcsim (contapezzi, contatore scarti, stato di marcia) esegue tre
  ordini con fermi, una microfermata, un azzeramento del contatore, una
  pausa e scarti; quantità, qualità e disponibilità per ordine, i fermi e il
  loro Pareto, un ordine CSV dall'ERP importato una volta, chiuso e
  consuntivato una volta, una genealogia su due ordini, un allarme SPC in
  console e rientrato, l'ordine sul namespace, il report PDF, CLI e MCP, e
  un'altra organizzazione: 403 con i moduli spenti, nulla del nostro con i
  moduli attivi. Inoltre: un ordine importato da SAP (`sapmock.py`, OData v2
  che richiede autenticazione basic e un token CSRF legato alla sua
  sessione) con tre fasi su Cella 1, eseguito passo per passo con i pezzi di
  ogni fase dalla linea, consuntivato una volta per fase con un token valido
  (un'ulteriore esecuzione, con i token scaduti, non invia nulla); connettori
  e webhook rifiutati su loopback e sul servizio di metadati; il tempo
  pianificato di un profilo OEE meno l'unione di una finestra di
  manutenzione e di un fermo pianificato sovrapposto, calcolato dagli
  intervalli registrati; un secondo core-api sullo stesso database e un
  campione SPC per slot.

## Limiti

- Il pannello operatore riconosce chi ha fatto l'accesso, non un badge o un
  PIN: su un tablet condiviso i pezzi risultano dell'account del tablet. Il
  badge vale per le ore ([LABOR.md](LABOR.md)).
- Un tratto senza dati (la comunicazione caduta) non è distinto da una
  macchina ferma o in marcia: il fermo aperto prima del buco resta aperto
  finché torna un valore.
- La perdita di velocità è dentro la prestazione dell'OEE: non è divisa tra
  micro-fermi e ciclo rallentato.
- Un solo ordine attivo (o fase di un ciclo) per macchina.
- Un ordine eseguito da un batch non può essere completato o chiuso a mano
  finché il suo batch non è terminato (409). Quando i batch hanno prodotto la
  sua quantità si completa da solo; altrimenti si completa a mano dopo
  l'ultimo ([BATCH.md](BATCH.md)).
- La sezione ordini di un report elenca i primi 1.000 ordini eseguiti nel
  periodo (con i totali e l'OEE di quelli), segnalandolo quando ce ne sono
  di più.
- I cruscotti interrogati da molte persone — la panoramica OEE
  (`GET /api/oee`) e la verifica del piano pubblicato
  (`GET /api/scheduling/status`) — sono calcolati una volta per tutti ogni
  10 s (`OPENEDGE_OEE_OVERVIEW_TTL`, `OPENEDGE_SCHED_STATUS_TTL`; 0 calcola a
  ogni richiesta); se ne restituisce uno più vecchio mentre se ne calcola uno
  nuovo, mai più vecchio di un minuto. Pubblicare un piano ne aggiorna
  subito la verifica.
- Prestazioni alla scala di un grande impianto, cosa è stato misurato e cosa
  è stato cambiato: [MES_PERFORMANCE.md](../development/MES_PERFORMANCE.md).
- Il rilevamento dei fermi segue uno stato per macchina; una linea di più
  macchine richiede più rilevatori.
- I campioni SPC automatici sono presi dai valori che core-api riceve: i
  valori scartati da una coda piena sotto carico non entrano in un
  sottogruppo.
- Un messaggio all'ERP viene inviato al massimo una volta: uno senza risposta
  aspetta che una persona verifichi l'ERP e lo rimandi o lo segni come
  sistemato. Finché aspetta, su quell'ordine non parte altro.
- I consuntivi parziali seguono l'intervallo del connettore, non i singoli
  pezzi. Lo storno SAP è provato solo contro un simulatore.
- I predefiniti SAP sono gli esempi dei servizi PP: nomi dei campi, valore
  del flag finale e navigazione verso le fasi vanno verificati sul sistema
  del cliente. I consuntivi riportano quantità, non attività o tempi.
- Attraverso un proxy HTTP, una destinazione viene verificata risolvendo il
  suo nome su questo server: una che solo il proxy sa risolvere viene
  rifiutata.
