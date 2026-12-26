# Controllo batch (ISA-88)

OpenEdge esegue i batch come li descrive ISA-88 (IEC 61512), sopra il
MES-lite ([MES.md](MES.md)): una **ricetta master** dice cosa produrre e come
— la sua procedura, la sua formula, l'apparecchiatura di cui ha bisogno, i
materiali che consuma e produce — ed è versionata, revisionata e approvata
con una firma elettronica; un **batch** esegue una copia della versione
approvata (la ricetta di controllo) sulle unità dell'impianto, fase per
fase, scaricando i parametri delle fasi sui PLC tramite il percorso di
scrittura della piattaforma e completandole su una condizione di tag, un
timer o la conferma dell'operatore; tutto ciò che accade viene scritto nel
**batch record elettronico** (EBR), solo in aggiunta e concatenato tramite
hash, che il QA rivede e rilascia con la sua firma e stampa in PDF.

È il modulo `batch` del pacchetto Produzione
([MODULES.md](../reference/MODULES.md)), attivo per impostazione predefinita,
che richiede `production_orders` (un batch produce un ordine) e
`traceability` (i suoi materiali sono lotti). Un'organizzazione con il
modulo spento riceve `403 module_disabled`, il suo motore la salta, CLI e
MCP rispondono *module "batch" is switched off*, le voci di menu
scompaiono; i dati vengono conservati.

Il codice: `internal/batch` (modello, macchina a stati, store, motore,
record, report, firme), `internal/db/batch.go` (tabelle),
`internal/handlers/batch.go` (HTTP), `services/core-api/batch.go` (route,
motore, namespace), `services/cli/cmd/batch.go` (CLI e MCP),
`services/web-ui/src/pages/Batch*.tsx` e `src/components/batch` (UI).

## Il modello

```
master recipe (code, product)
  └─ version n  (draft → review → approved → obsolete)
       ├─ formula      parameters: key, name, unit, type, default, min, max, fixed
       ├─ materials    key, article, input|output, quantity for the batch size, phase, tolerance %
       └─ procedure
            └─ unit procedure  on an equipment class  (sequence / parallel)
                 └─ operation                          (sequence / parallel)
                      └─ phase                         (sequence / parallel / after)
                           ├─ parameters   tag ← value   written when it starts
                           ├─ condition    the transition: it starts only when it holds
                           ├─ complete     download | tag condition | timer | operator confirmation
                           ├─ record       values the operator enters (min/max: out of them is a deviation)
                           ├─ timeout_s    beyond it, a deviation
                           └─ on_hold / on_restart / on_stop / on_abort   values written then
```

Le **classi di apparecchiatura** (*Produzione › Unità batch*) sono ciò di cui
ha bisogno una unit procedure: un reattore, un miscelatore, una
riempitrice. Una classe indica **chiavi di tag** (`sp`, `cmd`, `done`,
`pv`…); le sue **unità** sono le macchine dell'organizzazione (gli asset del
namespace), ciascuna delle quali indica quale dei suoi tag corrisponde a
ogni chiave. Una ricetta parla di chiavi, mai di tag: una ricetta master
gira su qualsiasi unità della classe, e il batch associa ogni unit procedure
a un'unità (l'unica della sua classe, o quella scelta). Una unit procedure
la cui unità non ha un tag per una chiave che usa non può essere associata
(`400 unit_tags_missing`). Una fase può anche indicare direttamente un tag
(`tag_id`), per un impianto con una sola unità.

**Ordine di esecuzione.** A ogni livello — unit procedure, operazioni, fasi
— un elemento viene eseguito dopo quello che lo precede, salvo che sia
marcato `parallel`: allora viene eseguito insieme a esso, come i passi di un
ciclo di lavoro ([MES.md](MES.md)). Una fase inizia quando ogni fase dello
stadio precedente è completa (attraverso operazioni e unit procedure) e la
sua `condition` di transizione è vera. `after` descrive qualsiasi altro
grafo (le fasi che attende, per chiave); un ciclo è rifiutato.

**Valori.** Un valore scritto o confrontato è un letterale oppure `=key`, il
valore del batch per un parametro di formula. I valori di formula sono
verificati rispetto al loro tipo e ai loro limiti alla creazione del batch e
a ogni loro modifica; un parametro `fixed` non cambia.

## Versioni della ricetta

```
draft ──submit──▶ review ──approve──▶ approved ──obsolete──▶ obsolete
  ▲                  │                    │
  └──────reject──────┘          (approving the next version)
```

- Una **bozza** (draft) si modifica liberamente e si salva anche incompleta;
  ciò che le impedisce la revisione è elencato (`problems`), e `submit` la
  rifiuta finché ce n'è (`400 recipe_invalid` con l'elenco).
- Una versione in **revisione** (review) è bloccata; `reject` (con un motivo)
  la rimanda indietro.
- **Approve** la rende l'unica versione eseguibile: la versione approvata
  precedente diventa **obsoleta** nella stessa transazione. Solo la versione
  approvata viene eseguita; una obsoleta resta per i batch che l'hanno
  eseguita.
- `POST …/versions` crea la bozza successiva da una versione (al massimo una
  bozza o revisione alla volta); una bozza che non ha eseguito alcun batch
  può essere cancellata, una ricetta con una versione approvata no (renderla
  obsoleta).
- Il contenuto di ogni versione (procedura, dimensione, unità, prodotto) ha
  un hash; ogni passo del workflow è conservato con chi, quando, il
  commento, l'hash e la firma (`batch_recipe_history`, solo in aggiunta).
- **Confronto** (`GET …/compare?a=&b=`): ogni parametro, materiale, unit
  procedure, operazione, fase o impostazione aggiunta, rimossa o modificata,
  con un percorso leggibile (`formula.temp.max`,
  `unit_procedures.up1.operations.prep.phases.heat.parameters[0].value`), e
  l'ordine degli elementi quando è cambiato.

## Batch

Un batch si crea dalla versione approvata di una ricetta
(`POST /api/batches`): il suo codice (generato `RECIPE-yymmdd-NNN` quando
non indicato), la sua dimensione (quella della ricetta per impostazione
predefinita; i materiali vengono scalati di conseguenza), l'unità di ogni
unit procedure, i valori di formula che differiscono dai predefiniti (entro
i loro limiti), e l'**ordine di produzione** che produce: uno indicato,
oppure uno nuovo (codice = codice del batch, item = il prodotto della
ricetta, origine `batch`; come un ordine dall'ERP, riceve i valori
predefiniti dei campi personalizzati e i suoi campi obbligatori restano da
compilare, [CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) — nella genealogia i lotti
sono agganciati agli ordini, e l'ordine segue i suoi batch: avviato (o
ripreso) con un batch; completato quando i batch completi ne hanno fatto la
quantità e non ne restano altri da eseguire, così un ordine può essere fatto
in **più batch**; messo in pausa quando un batch viene fermato o abortito e
nessun altro è in corso. Con la quantità dell'ordine in un'unità diversa da
quella dei batch, o non ancora raggiunta, lo completa una persona. Creare o
avviare un batch di un ordine completato o chiuso è rifiutato
(`409 order_closed`); completare o chiudere l'ordine a mano mentre un batch
non è terminato è rifiutato (409). La ricetta di controllo — la procedura approvata con i tag delle unità
scelte — è conservata con il batch: modificare in seguito la ricetta master
o le classi non modifica un batch.

### Stati e comandi (ISA-88)

```
idle ──start──▶ running ──hold──▶ held ──restart──▶ running
                  │  ▲                 
               pause resume           running/held/paused ──stop──▶ stopping ──▶ stopped
                  ▼  │                running/held/paused/stopping ──abort──▶ aborting ──▶ aborted
                 paused ──hold──▶ held
running ──(every phase complete)──▶ complete          idle ──stop/abort──▶ stopped/aborted
```

La macchina a stati è quella del server: un comando che lo stato non
consente risponde `409 batch_transition`. Un batch è **attivo** dal suo
avvio alla sua fine, e un'unità esegue un solo batch attivo alla volta
(`409 unit_busy`).

- **start**: partono le prime fasi. Ogni fase scrive i suoi parametri
  sull'unità e attende la conferma di ricezione di ciascun driver.
- **hold**: le fasi in corso vanno nel loro stato sicuro (vengono scritti i
  loro valori `on_hold`) e smettono di contare; **restart** le riprende
  (`on_restart`), e i download falliti vengono reinviati.
- **pause**: ciò che è in corso termina, nulla di nuovo parte; **resume**.
- **stop**: una fine ordinata — le fasi in corso si fermano con i loro
  valori `on_stop`; il batch termina *stopped*, non completo.
- **abort**: la fine immediata — le fasi in corso scrivono i loro valori
  `on_abort`; il batch termina *aborted*.

Una fase attraversa gli stessi stati. **Completamento**: `download` (una
volta confermata la ricezione dei suoi valori), `tag` (la sua condizione sul
tag dell'unità è vera), `timer` (secondi, o un parametro di formula, contati
dal download, escluso il tempo in hold), `confirm` (l'operatore conferma,
inserendo i valori che la fase registra). Una fase che supera il suo
`timeout_s` apre una deviazione e continua.

### Il motore

Il motore di core-api lavora i batch attivi ogni secondo (e subito dopo un
comando o una conferma; `OPENEDGE_BATCH_TICK` cambia il periodo). Ogni batch
è lavorato in una transazione che ne trattiene la riga (`FOR UPDATE SKIP
LOCKED`): con più core-api
([HIGH_AVAILABILITY.md](../deploy/HIGH_AVAILABILITY.md)) ogni batch è
lavorato da uno solo alla volta e ogni download viene **preso in carico**
una sola volta prima di essere inviato. I valori sono scritti fuori dalla
transazione tramite lo stesso percorso del caricamento di una ricetta
(permessi e limiti del tag, unità ingegneristiche, tipo, interblocchi, la
conferma del dispositivo entro 20 s), poi registrati. Un download rifiutato
dall'unità, o che non riceve risposta, mette in hold la fase e il batch con
una **deviazione critica**; una presa in carico più vecchia di tre minuti (il
server che la inviava si è fermato) viene abbandonata allo stesso modo. Le
condizioni sui tag leggono i valori correnti di core-api (il namespace).

### Deviazioni

Aperte dal motore — un valore registrato fuori dai suoi limiti (*major*),
una fase oltre il suo tempo (*minor*), valori che l'unità non ha accettato
(*critical*), un materiale oltre la sua tolleranza (*minor*) — o segnalate da
un operatore (*minor*, *major*, *critical*, eventualmente su una fase).
Ciascuna resta aperta finché qualcuno che gestisce le ricette (QA) non la
chiude con la sua risoluzione. Il record di un batch con una deviazione
aperta non può essere rilasciato.

### Materiali e lotti

`POST /api/batches/:id/materials {"material","lot_code"|"lot_id","quantity","phase"}`
registra un lotto per un materiale della ricetta: un **ingresso** deve
essere un lotto in magazzino, dell'articolo del materiale
(`409 wrong_material`), disponibile (`409 lot_not_available` in
quarantena, bloccato o consumato), non scaduto (`409 lot_expired`) e con
abbastanza materiale (`409 lot_quantity`); un'**uscita** è il lotto prodotto (un
nuovo codice lo crea; se nessuno è indicato, il lotto proprio del batch
`<batch code>[-<material>]`). Ciascuno è un collegamento dell'ordine del
batch (`lot_links`, docs/modules/MES.md), così la genealogia va da un lotto
di materia prima al batch e a ciò che ha prodotto, e ritorno;
`GET /api/batches/lots/:lot` elenca i batch di un lotto.

### Rilascio

Quando il batch è terminato (completo, fermato o abortito) e le sue
deviazioni sono chiuse, il QA rivede il record e lo **rilascia**
(`POST …/release`), con firma (`batch.release`): la firma è legata alla
lunghezza e all'hash di testa del record in quel momento. Un record
rilasciato non accetta più nulla.

## Il batch record elettronico

Ogni modifica di un batch è un **evento** del suo record, scritto nella
transazione della modifica: la sua creazione (ricetta, versione e relativo
hash, dimensione, unità, formula, valori modificati, ordine), ogni comando
(con motivo e firma), ogni stato, ogni transizione di fase, ogni download e
scrittura con il valore di ogni tag e la conferma del driver, ogni conferma
con i valori registrati, ogni modifica di parametro, deviazione e relativa
chiusura, materiale e lotto, nota, l'aggiornamento dell'ordine, il rilascio.

- **Solo in aggiunta**: il database rifiuta `UPDATE` e `DELETE` su
  `batch_events` (un trigger; un proprietario del database può comunque
  aggirarlo, come per l'audit trail — è la catena a mostrarlo).
- **Concatenato**: ogni evento porta `prev_hash` e `hash = sha256(prev_hash
  "\n" header "\n" data)`, l'intestazione con batch, sequenza, tipo, fase,
  autore e orario (UTC, microsecondi), i dati in JSON canonico; il batch
  conserva la testa (`ebr_seq`, `ebr_hash`), così anche un evento rimosso in
  coda viene trovato. `GET /api/batches/:id/record` restituisce gli eventi e
  la loro verifica: il primo evento il cui collegamento, sequenza o hash non
  torna.
- **Nell'audit trail**: ogni evento è anche un record di audit
  (`batch.<kind>`) nella catena di hash propria dell'organizzazione
  ([COMPLIANCE.md](COMPLIANCE.md)).
- **PDF**: `GET /api/batches/:id/report.pdf?lang=it|en` genera il record
  tramite il motore di report ([REPORTS.md](REPORTS.md)): identificazione,
  formula, fasi con i loro orari e valori, materiali e lotti, deviazioni e
  loro risoluzioni, le firme elettroniche (approvazione della versione,
  comandi, conferme, rilascio) e ogni evento con il suo hash, e se la
  catena è integra.

### Sezioni di report

| Tipo | Cosa |
|---|---|
| `batch_record` | l'intero record di un batch (`params.batch_id`, verificato rispetto all'organizzazione) |
| `batch_list` | i batch avviati o terminati nel periodo (`params.recipe_id` per restringere) |

Modello fornito `batch-production` (i batch del periodo).

## Firme elettroniche (21 CFR Part 11)

Quattro azioni del catalogo delle firme ([COMPLIANCE.md](COMPLIANCE.md)),
configurate per organizzazione come le altre:

| Azione | Record firmato | Predefinito |
|---|---|---|
| `batch_recipe.approve` | il contenuto della versione (hash) | **richiesta**, regola dei quattro occhi: l'autore della versione non la approva |
| `batch.command` | il batch, il comando e il suo motivo | spenta |
| `batch.confirm` | la fase e i valori registrati | spenta |
| `batch.release` | il record fino al rilascio (lunghezza e hash di testa) | **richiesta**, regola dei quattro occhi: chi ha avviato il batch non lo rilascia |

Una richiesta che necessita di firma risponde `428 signature_required`; la
web UI apre da sé la finestra di firma. Il server MCP e le chiavi API non
firmano mai. I download delle fasi sono scritture autorizzate dall'avvio del
batch: non vengono richieste una per una (`tag.write`).

## Unified Namespace

Su ogni unità (macchina) su cui gira un batch:

| Topic | Cosa |
|---|---|
| `uns/{org}/{site}/{area}/{line}/{machine}/_batch` | retained: il batch in esecuzione sull'unità (`batch_id`, `code`, `recipe`, `version`, `product`, `order`, `status`, `unit_procedure`, `progress`, `phases` dell'unità con il loro `state` e `waiting`, `started_at`, `ts`); `{"status":"none"}` una volta terminato |
| `…/{machine}/_events/batch` | ogni comando, cambio di stato, transizione di fase (`phase`), deviazione, materiale, rilascio: `event`, `status`, `previous` |

`_batch` è un livello riservato come `_order`: registrato dalla
sincronizzazione del namespace (cancellato quando la macchina viene
rinominata o rimossa) e mai pubblicabile da un login edge.

## Chi fa cosa

| Chi | Cosa |
|---|---|
| qualsiasi membro | legge tutto; registra materiali; segnala deviazioni; note |
| operatore (`can_write_tags`) | crea batch; start, hold, restart, pause, resume, stop, abort; modifica i valori di formula entro i limiti; conferma le fasi |
| ingegnere / QA (`can_manage_recipes`) | ricette e relativo workflow (approvazione firmata); chiude le deviazioni; rilascia i record (firmati) |
| amministratore | tutto, e le classi di apparecchiatura |

## UI

- **Produzione › Batch** (`/batches`): i batch, prima quelli attivi, con ciò
  che richiede attenzione (fasi da confermare, deviazioni aperte); un nuovo
  batch da una ricetta approvata (unità, dimensione, formula con i suoi
  limiti, ordine). Il batch (`/batches/:id`): pulsanti di comando con una
  conferma (e il motivo per hold, restart, stop, abort), la procedura in
  tempo reale — unit procedure, operazioni, le fasi di uno stadio
  affiancate, colorate per stato, timer, download, la fase in attesa
  dell'operatore con la sua richiesta e i valori da inserire —, la formula,
  materiali e lotti, deviazioni, il record con la sua verifica, il PDF, il
  rilascio.
- **Produzione › Ricette master** (`/batch-recipes`): le ricette; le versioni
  di una ricetta, l'editor di una bozza — la procedura come albero
  (aggiungere, spostare, cancellare unit procedure, operazioni, fasi; i
  parametri della fase, il completamento, la condizione, i valori da
  registrare, i valori di hold/restart/stop/abort), la formula e i materiali
  come tabelle —, i problemi da risolvere, i pulsanti del workflow, il
  confronto tra due versioni, lo storico.
- **Produzione › Unità batch** (`/batch-equipment`): le classi, le loro
  chiavi, le loro unità e il tag di ciascuna chiave.
- **Pannello operatore** (`/operator-panel`): il batch in esecuzione sulla
  macchina, le sue fasi lì, le richieste da confermare e i comandi, con
  pulsanti grandi per il tablet.

## API

| Metodo | Percorso | Chi |
|---|---|---|
| GET | `/api/batch-equipment/classes[/:id]` | membri |
| POST, PUT, DELETE | `/api/batch-equipment/classes[/:id]` | admin |
| GET | `/api/batch-recipes?q=`, `/api/batch-recipes/:id` (con il suo storico) | membri |
| POST, PUT, DELETE | `/api/batch-recipes[/:id]` | `can_manage_recipes` |
| POST | `/api/batch-recipes/validate {"procedure"}` | membri: i problemi |
| GET | `/api/batch-recipes/:id/versions/:v`, `/api/batch-recipes/:id/compare?a=&b=` | membri |
| POST | `/api/batch-recipes/:id/versions {"from"}` | `can_manage_recipes` |
| PUT, DELETE | `/api/batch-recipes/:id/versions/:v` | `can_manage_recipes` (una bozza) |
| POST | `/api/batch-recipes/:id/versions/:v/actions {"action","comment"}` | `can_manage_recipes` (approve: firmata) |
| GET | `/api/batches?status=&recipe_id=&asset_id=&order_id=&q=`, `/api/batches/:id` | membri |
| GET | `/api/batches/active?asset_id=` | membri: i batch su un'unità, con le loro fasi |
| POST | `/api/batches` | `can_write_tags` |
| POST | `/api/batches/:id/commands {"command","reason"}` | `can_write_tags` |
| PUT | `/api/batches/:id/parameters {"values","reason"}` | `can_write_tags` (idle, held, paused) |
| POST | `/api/batches/:id/phases/:phase/confirm {"values","comment"}` | `can_write_tags` |
| POST | `/api/batches/:id/materials`, `/deviations`, `/comments` | membri |
| POST | `/api/batches/:id/deviations/:dev/close {"resolution"}` | `can_manage_recipes` |
| GET | `/api/batches/:id/record`, `/api/batches/:id/report.pdf?lang=` | membri |
| POST | `/api/batches/:id/release {"comment"}` | `can_manage_recipes` (firmato) |
| GET | `/api/batches/lots/:lot` | membri |

Gli errori portano un `code`: `recipe_invalid` (con `problems`),
`version_locked`, `version_transition`, `version_open`,
`no_approved_version`, `version_not_approved`, `unit_required`,
`unit_not_in_class`, `unit_tags_missing`, `parameter_out_of_limits`,
`parameter_fixed`, `batch_transition`, `unit_busy`, `phase_not_waiting`,
`record_invalid`, `lot_not_found`, `wrong_material`, `lot_not_available`,
`lot_expired`, `lot_quantity`, `order_closed`, `open_deviations`, `batch_not_ended`, `batch_released`, `class_in_use`,
`recipe_in_use`.

## CLI e MCP

```bash
openedge batch recipes list | show <id> [version] | diff <id> <a> <b>
openedge batch recipes submit|reject|approve|obsolete <id> <version> [--comment …]
openedge batch list [--status running,held] [--recipe 3]
openedge batch create --recipe 3 [--code …] [--size 200] [--unit reattore=12] [--param temp=70] [--order 9]
openedge batch start|hold|restart|pause|resume|stop|abort <id> [--reason …]
openedge batch show <id>
openedge batch confirm <id> <phase> [--value ph=7.1] [--comment …]
openedge batch material <id> <material> --lot LATTE-01 --qty 200
openedge batch deviation <id> "descrizione" [--severity major] [--phase heat]
openedge batch record <id>          # exit 3 when the chain is broken
openedge batch report <id> [--lang en] [-o file.pdf]
```

Strumenti MCP: `list_batch_recipes`, `get_batch_recipe`,
`get_batch_recipe_diff`, `set_batch_recipe_status`, `list_batches`,
`get_batch`, `create_batch`, `send_batch_command`, `confirm_batch_phase`,
`add_batch_material`, `add_batch_deviation`, `get_batch_record`,
`list_batch_equipment`. Un'azione che richiede una firma è rifiutata tramite
MCP (`signature_required`): la firma una persona nella web UI.

## Test

- `internal/batch` (unitari): la macchina a stati e il workflow delle
  versioni, la validazione di una procedura (ogni regola), l'ordine di
  esecuzione (sequenza, parallelo a ogni livello, `after`, cicli), valori e
  confronti, valori registrati e limiti di formula, il confronto tra due
  versioni, l'hash degli eventi (forma canonica, andata e ritorno nel
  database, ogni campo considerato).
- `internal/batch` (Postgres, `OPENEDGE_TEST_DSN`): il workflow di una
  ricetta (bozza incompleta, rifiuto con un motivo, approvazione, la
  versione successiva che rende obsoleta la precedente, lo storico solo in
  aggiunta, un'altra organizzazione esclusa); la vita di un batch end to end
  con un PLC finto e un orologio controllato (limiti di formula,
  associazione delle unità, il suo ordine, materiali e lotti, una conferma
  fuori limiti, download con i valori della formula, una condizione su tag,
  un timer che non conta durante l'hold, valori di hold e restart,
  completamento, l'ordine che segue, genealogia, rilascio rifiutato poi
  firmato, i tipi del record, catena, record di audit, solo in aggiunta, un
  evento alterato trovato, il PDF); un download rifiutato che mette in hold
  il batch, restart, abort con i suoi valori, l'ordine in pausa, il
  namespace notificato; due motori sullo stesso database che scaricano una
  volta sola.
- `services/web-ui` (vitest): i comandi offerti e la loro conferma con un
  motivo, la procedura in tempo reale con la fase in attesa, la conferma con
  un valore fuori limiti, gli helper dell'editor.
- `test/acceptance/batch.sh` (eseguito da `run.sh`): il reattore di plcsim
  (setpoint, agitatore, comando di riscaldamento, temperatura, fine) esegue
  una ricetta master approvata con la firma del responsabile QA (l'autore
  rifiutato), un batch end to end con i valori della formula riletti dal
  PLC, un pH fuori limiti, materiali e lotti, hold e restart,
  completamento, genealogia, rilascio con deviazioni aperte rifiutato poi
  firmato, la catena e il PDF; un secondo batch messo in hold da un setpoint
  rifiutato e abortito, il suo record alterato e trovato; il namespace, CLI,
  MCP; il modulo spento per un'altra organizzazione e nulla del nostro
  visibile a essa.

## Limiti

- Un'unità esegue un solo batch attivo alla volta; una fase gira sull'unità
  della sua unit procedure.
- Le condizioni sui tag confrontano numeri (un booleano è 0/1); un tag di
  testo non può essere una condizione.
- Il motore lavora ogni secondo: una fase si completa entro circa un secondo
  dalla sua condizione (più la scansione del driver).
- La macchina a stati di un'unità nel PLC (la logica di fase ISA-88 nel
  controllore) è pilotata tramite i valori che la ricetta scrive
  (`parameters`, `on_hold`…); non esiste un handshake integrato oltre alla
  conferma del driver e alla condizione di completamento.
- Un batch il cui ordine ha un ciclo di lavoro non ne pilota le fasi:
  l'ordine viene avviato e completato nel suo insieme.
