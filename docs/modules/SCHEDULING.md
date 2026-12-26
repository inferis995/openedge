# Pianificazione della produzione: capacità finita, Gantt, ripianificazione in tempo reale

Il modulo `scheduling` (pacchetto **Produzione**, richiede
`production_orders`, attivo per impostazione predefinita —
[MODULES.md](../reference/MODULES.md)) colloca gli ordini di produzione
aperti sulle macchine a **capacità finita**: una fase alla volta per
macchina, dentro il tempo di lavoro di ciascuna macchina, nell'ordine degli
stadi di ogni ciclo di lavoro, con attrezzaggi e tempi di trasferimento. I
piani restano bozze finché non vengono pubblicati; le bozze si confrontano
("what if"); il piano pubblicato scrive l'inizio e la fine pianificati degli
ordini e delle loro fasi, che gli operatori vedono nel loro pannello e sul
namespace, e viene verificato continuamente rispetto a ciò che accade in
reparto.

Riusa ciò che la piattaforma già ha: gli ordini e i loro cicli eseguiti fase
per fase ([MES.md](MES.md)), le macchine dello Unified Namespace, i turni, i
fusi orari dell'organizzazione e dei siti (`internal/orgzone`), l'aritmetica
degli intervalli del tempo pianificato dell'OEE (`internal/intervals`), le
finestre di manutenzione e gli ordini di lavoro CMMS ([CMMS.md](CMMS.md)), il
rilevamento dei fermi, i lotti disponibili, i campi personalizzati
dell'organizzazione ([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) e il calendario
delle festività delle fasce tariffarie dei report.

- Codice: [`internal/scheduling`](../../internal/scheduling) (calendario,
  motore, controlli e KPI del piano, store), handler in
  [`internal/handlers/scheduling.go`](../../internal/handlers/scheduling.go),
  route in [`services/core-api/scheduling.go`](../../services/core-api/scheduling.go),
  tabelle in [`internal/db/scheduling.go`](../../internal/db/scheduling.go).
- UI: **Produzione › Pianificazione** (`/scheduling`), **Impostazioni ›
  Moduli › Pianificazione** (`/settings/modules/scheduling`), la scheda
  "Prossimi nel piano" del pannello operatore.

## Risorse e loro tempo

Una **risorsa** è una macchina (`assets`). Ogni macchina ha, in
`sched_resources` (scheda Macchine e calendari):

| | |
|---|---|
| calendario | `shifts`: i turni dell'organizzazione (tutti, o quelli scelti); `24x7` |
| efficienza | % della velocità standard: tempo ciclo ÷ efficienza |
| centro di lavoro | le macchine dello stesso centro di lavoro sono alternative per le fasi di quel centro |
| attiva | esclusa dalla pianificazione (una fase in corso la mantiene comunque) |
| contatori | `counters`: i tag dei buoni, del totale e degli scarti della macchina e il valore massimo del contatore. Con questi conta una fase che il piano sposta lì, o che non ha contatori suoi: quelli del ciclo valgono sulla macchina del ciclo, quelli dell'ordine sulla macchina dell'ordine |

Cambiare i contatori di una macchina, o pubblicare un piano, aggiorna le fasi
ancora in attesa: ognuna conta con i contatori della macchina su cui è. Un
ordine o una fase che esce dal piano pubblicato (perché cambia macchina o
ciclo, o perché il piano nuovo non gli trova posto) perde le date che il piano
gli aveva dato; restano quelle indicate insieme alla modifica.

Il **tempo di lavoro** di una macchina nella finestra del piano sono i suoi
turni, letti sull'orologio del suo sito (altrimenti della sua organizzazione,
altrimenti del server: `orgzone`), **meno** l'unione (`intervals`) di:

- le **festività** dell'organizzazione (fisse `MM-DD`, date singole, Pasqua
  e Lunedì dell'Angelo: il calendario delle festività dei report), interi
  giorni locali;
- le **finestre di manutenzione** (modulo `maintenance`),
  dell'organizzazione o della piattaforma: l'intero impianto;
- i **blocchi** del pianificatore (`sched_blocks`): una macchina, o l'intero
  impianto, non disponibile (manutenzione programmata, una prova, una
  pulizia);
- gli **ordini di lavoro CMMS** (modulo `cmms`) aperti, assegnati o sospesi
  su un cespite collegato alla macchina e in scadenza nella finestra: la
  macchina viene riservata per essi `maintenance_minutes` (120) minuti prima
  della scadenza; uno in corso la occupa da adesso;
- un **fermo aperto** della macchina (modulo `downtime`): considerato della
  durata di altri `stop_minutes` (30) minuti da adesso.

Con il modulo `shifts` spento ogni macchina lavora 24 ore su 24 (come il
tempo pianificato dell'OEE senza turni). Il Gantt disegna in grigio ciò che è
fuori turno e tratteggiata ogni fascia (festività, manutenzione, blocco,
CMMS, fermo).

## Cosa viene pianificato

Ogni ordine dell'organizzazione `planned`, `released`, `running` o `paused`:

- un ordine con un **ciclo di lavoro**: le sue fasi
  (`production_order_operations`), ogni **stadio** dopo l'intero stadio
  precedente (i passi paralleli condividono uno stadio), almeno il **tempo
  di trasferimento** della fase (`transfer_s`: trasporto, raffreddamento,
  essiccazione) dopo di esso;
- un ordine **senza** ciclo: una sola fase, l'ordine stesso, sulla sua
  macchina (`ord:<id>`; una fase di un ciclo è `op:<id>`).

Le **candidate** di una fase sono la sua macchina, le sue **macchine
alternative** (`alt_asset_ids`), le macchine del suo centro di lavoro (o con
il suo nome, come le nomina l'import dall'ERP). La sua durata è
l'**attrezzaggio** più la **lavorazione**: tempo ciclo per unità × la
quantità ancora da produrre (quantità − buoni) ÷ l'efficienza della macchina.
Una fase senza tempo standard riceve `default_op_minutes` (60) e un avviso.
Una fase **completata** non occupa macchine; una **in corso o in pausa**
resta sulla sua macchina dal suo inizio, con la fine calcolata dal lavoro
rimanente (un fermo o una lavorazione lenta compaiono come sforamento).

**Gli attrezzaggi dipendono dalla sequenza**: la **famiglia** di un ordine è
il suo item, un campo personalizzato dell'ordine
(`family_source = custom:<key>`) o nulla. Tra due fasi su una macchina
l'attrezzaggio è la voce della **matrice di attrezzaggio** per quel cambio
(`sched_setup_matrix`: da una famiglia a un'altra, `*` per qualsiasi, su una
macchina o su tutte), altrimenti nessuno quando le famiglie coincidono
(`same_family_no_setup`), altrimenti l'attrezzaggio standard della fase. Lo
stato di attrezzaggio di una macchina all'inizio del piano è la famiglia di
ciò che ha prodotto per ultimo.

Ogni ordine ha una **priorità** (1 la più alta … 9, predefinita 5), una
**data di consegna** (`due_at`; la fine pianificata dall'ERP finché non è
stato pubblicato alcun piano, poi mantenuta come data di consegna: una fine
nuova inviata dall'ERP, o indicata da sola, sposta la consegna e non le date
del piano) e una **data di rilascio** (`release_at`, nulla inizia prima), modificate nella
scheda Ordini, dall'API, dalla CLI. I **materiali** facoltativi
(`sched_order_materials`: item e quantità) sono verificati rispetto ai lotti
disponibili (disponibili o rilasciati, non scaduti, meno quanto consumato)
nell'ordine in cui il piano avvia gli ordini; ciò che un ordine ha già
consumato non gli serve più. Una mancanza è un **avviso**, mai un blocco
(il modulo `traceability` gestisce i lotti).

## Lo scheduler

`internal/scheduling` non fa I/O: `Build` carica un `Problem`, `Schedule`
restituisce le assegnazioni, i conflitti e i KPI. È deterministico (lo stesso
problema, in qualsiasi ordine, dà lo stesso piano: ogni parità è risolta da
un ordinamento totale) e veloce.

- **In avanti** (da adesso): un dispatcher non-delay. Tra le fasi il cui
  stadio precedente è stato collocato, competono quelle che potrebbero
  iniziare per prime e la **regola** ne sceglie una: `edd` (data di consegna
  più vicina, poi priorità), `priority` (poi data di consegna), `setup`
  (l'attrezzaggio più breve sulla macchina, poi data di consegna: le stesse
  famiglie restano insieme). La fase va sulla macchina candidata dove
  **termina prima**, nel primo spazio libero della linea temporale della
  macchina che la contiene interamente — l'inserimento negli spazi è
  verificato in modo che l'attrezzaggio della fase successiva resti valido.
  Il lavoro si sospende fuori turno e riprende al turno successivo; una volta
  avviata, una fase occupa la sua macchina fino alla fine.
- **All'indietro** (just in time): ogni ordine con una data di consegna è
  collocato il più tardi possibile, a partire dall'ultimo stadio, terminando
  alla sua data di consegna; un ordine che non può farcela da adesso, senza
  data di consegna, o con lavoro già fissato, viene pianificato in avanti
  dopo.
- Le fasi **bloccate** (spostate dal pianificatore, o bloccate di
  proposito) e quelle in corso restano dove sono; il resto si dispone
  intorno a esse.
- Una fase che non può essere collocata è **non pianificata**, con il
  motivo: `no_resource`, `horizon` (i calendari delle macchine finiscono
  prima: `horizon_days`, 60), `predecessor`.

Benchmark (`go test ./internal/scheduling -bench .`, 5.000 fasi di 1.000
ordini a cinque stadi, ogni stadio con un'alternativa, su 50 macchine che
lavorano su due turni al giorno, un core di uno Xeon a 2,1 GHz): EDD 0,50 s,
priorità 0,57 s, attrezzaggio minimo 0,83 s, all'indietro 0,03 s.
`TestFiveThousandOperationsInSeconds` fallisce oltre 5 s.

**KPI** per piano: fasi collocate e non, ordini in tempo e in ritardo,
ritardo totale e massimo, utilizzo (lavoro pianificato ÷ ore lavorative da
adesso alla fine del piano) complessivo e per macchina, attrezzaggi e loro
ore, makespan, inizio, fine e ritardo di ogni ordine.

**Conflitti**: gli errori (due fasi sovrapposte su una macchina, uno stadio
prima della fine del precedente, una macchina che non può eseguirla, uno
spostamento su tempo non lavorativo, nel passato o oltre il calendario)
impediscono di pubblicare un piano e di effettuare uno spostamento; gli
avvisi (in ritardo, prima della data di rilascio, non collocata, senza tempo
standard, materiale mancante) vengono mostrati.

## Piani

`sched_plans`: **bozza** (quante se ne vogliono: scenari), **pubblicato** (al
massimo uno per organizzazione), **archiviato** (pubblicato in precedenza).

- **Nuovo piano**: lo scheduler gira sugli ordini aperti adesso, con una
  regola e una direzione (predefinite nelle impostazioni), in una bozza.
- **Ricalcola** una bozza (anche con un'altra regola o direzione): le sue
  fasi bloccate restano.
- **Sposta** una fase di una bozza su una macchina e un inizio: rifiutato
  con i suoi conflitti quando ha un errore; accettato, la fase diventa
  **bloccata**. Il Gantt verifica lo spostamento mentre la barra viene
  trascinata (le stesse regole, nel browser); il server lo verifica di nuovo
  con la matrice di attrezzaggio.
- **Confronta** due piani: KPI affiancati, la fine di ogni ordine in
  entrambi.
- **Pubblica** una bozza: rifiutato finché ha errori o pianifica lavoro in
  quello che ora è il passato (ricalcolarla); il piano pubblicato prima viene
  archiviato; ogni fase riceve `planned_start`/`planned_end`, ogni ordine il
  suo primo inizio e la sua ultima fine. Una fase non ancora avviata va sulla
  macchina scelta dal piano e conta con i contatori di quella; la macchina
  che lascia diventa una sua alternativa, così un piano successivo può
  riportarcela. Il pannello operatore mostra la coda della
  macchina (`GET /machines/:id/queue`), `…/{machine}/_order` del namespace
  riporta `planned_start` e `planned_end` per l'ordine e la sua fase.
- **Ripianifica da adesso**: una bozza dal piano pubblicato — le sue fasi
  bloccate e quelle che iniziano dentro la finestra di **congelamento**
  (`freeze_hours`) restano, quelle in corso restano sulle loro macchine con il
  lavoro rimanente, il resto viene ripianificato da adesso.

## In tempo reale: il piano pubblicato è ancora fattibile?

`GET /status` (la pagina lo controlla ogni 30 s, un banner avvisa quando non
lo è) confronta il piano pubblicato con il MES in questo momento:

| Problema | |
|---|---|
| `behind` (errore) | una fase pianificata per iniziare più di `late_tolerance_min` (15) minuti fa non è iniziata |
| `overrun` | una fase in corso terminerà più tardi del previsto oltre la tolleranza (il suo lavoro rimanente, il calendario della macchina, un fermo aperto) |
| `capacity` / `precedence` (errore) | lo sforamento invade la fase successiva |
| `deviation` | una fase gira su una macchina diversa da quella pianificata |
| `downtime` | una macchina con lavoro pianificato è ferma |
| `new_work` | fasi che non sono nel piano (nuovi ordini) |

Non fattibile significa: ripianificare da adesso.

## Chi

La lettura (piani, Gantt, stato, code) è di ogni membro: gli operatori vedono
cosa viene dopo. La **pianificazione** — calcolo, spostamenti, blocchi delle
fasi, pubblicazione, i termini degli ordini, i calendari delle macchine, la
matrice, i blocchi di indisponibilità — spetta agli amministratori e ai
**pianificatori** che gli amministratori indicano nelle impostazioni
(`planners`: utenti dell'organizzazione) o a cui hanno dato il ruolo di
pianificatore o di responsabile di produzione su tutta l'organizzazione
([MES.md](MES.md#ruoli)). Le impostazioni spettano agli
amministratori. Ogni scrittura è registrata nell'audit
(`scheduling.plan.publish`, `scheduling.plan.move`, …). Ogni tabella porta
`org_id`, ogni query filtra su di esso: piani, ordini, macchine e code di
un'altra organizzazione rispondono 404 o nulla.

## API

Tutto sotto `/api/scheduling` (modulo `scheduling`: `403 module_disabled`
quando è spento).

| Metodo | Percorso | Chi |
|---|---|---|
| GET | `/me` | membri: `can_plan` |
| GET, PUT | `/settings` | membri, admin |
| GET | `/resources` · PUT `/resources/:asset_id` (`counters` assente: invariati) | membri · pianificatori |
| GET, PUT | `/setup-matrix` (l'intera matrice) | membri, pianificatori |
| GET, POST | `/blocks` · DELETE `/blocks/:id` | membri, pianificatori · pianificatori |
| PUT | `/orders/:id` `{priority, due_at, release_at, clear_due, clear_release}` | pianificatori |
| GET, PUT | `/orders/:id/materials` | membri, pianificatori |
| PUT | `/operations/:id` `{alt_asset_ids, transfer_s}` | pianificatori |
| GET, POST | `/plans` `{name, rule, direction, replan, based_on}` | membri, pianificatori |
| GET | `/plans/:id` (`published` per quello pubblicato) | membri |
| PUT, DELETE | `/plans/:id` | pianificatori |
| POST | `/plans/:id/run` `{rule, direction}` | pianificatori |
| POST | `/plans/:id/moves` `{key, resource, start, dry_run}` | pianificatori (409 con `conflicts`) |
| POST | `/plans/:id/pins` `{key, pinned}` | pianificatori |
| POST | `/plans/:id/publish` | pianificatori (409 con `conflicts`) |
| GET | `/plans/compare?a=&b=` | membri |
| GET | `/status` | membri |
| GET | `/machines/:id/queue` | membri |

## CLI e MCP

```bash
openedge mes schedule list
openedge mes schedule run [--rule edd|priority|setup] [--direction forward|backward] [--name …] [--replan]
openedge mes schedule show [plan-id|published] [--machine 3] [--order OP-1] [--limit 100]
openedge mes schedule rerun <plan-id> [--rule …]
openedge mes schedule move <plan-id> <op:…|ord:…> --machine 3 --start 2026-12-09T08:00:00+01:00 [--dry-run]
openedge mes schedule pin|unpin <plan-id> <key>
openedge mes schedule publish <plan-id>
openedge mes schedule status
openedge mes schedule compare <plan-a> <plan-b>
openedge mes schedule machines
openedge mes schedule counters <machine-id> [--good-tag 41] [--total-tag 0] [--scrap-tag 42] [--counter-max 65535]   # 0 toglie il contatore
```

Strumenti MCP: `list_production_schedules`, `get_production_schedule`,
`run_production_schedule`, `move_scheduled_operation`,
`publish_production_schedule`, `get_schedule_status`,
`list_schedule_machines`, `set_machine_counters`.

## Test

- `internal/scheduling`: il calendario (lavoro a cavallo della notte,
  all'indietro, la fine di un turno), precedenze e tempi di trasferimento,
  una fase alla volta e il calendario, le tre regole, macchine alternative e
  loro velocità, fasi bloccate e in corso, all'indietro just in time con il
  ripiego in avanti, ciò che non può essere collocato e perché, la matrice di
  attrezzaggio e l'ultima famiglia della macchina, validazione degli
  spostamenti (capacità, risorsa, calendario, precedenza, ritardo come
  avviso), determinismo con l'input rimescolato, e 5.000 fasi su 50 macchine
  in pochi secondi (con un benchmark).
- Su Postgres (`OPENEDGE_TEST_DSN`): una settimana di un'organizzazione in
  Europe/Rome (turni sul suo orologio, una finestra di manutenzione, una
  festività), il piano calcolato due volte identico, spostamenti rifiutati ed
  effettuati, un ricalcolo che mantiene quello bloccato, la pubblicazione
  (orari pianificati, la data di consegna dell'ERP mantenuta), la coda, lo
  stato del piano che diventa non fattibile quando il reparto va in ritardo,
  la ripianificazione da adesso, una bozza obsoleta rifiutata, il confronto,
  i materiali, efficienza e calendari 24/7, e un'altra organizzazione che non
  legge, non sposta e non pubblica nulla del nostro.
- `services/cli`: gli endpoint degli strumenti, il piano ridotto per un
  agente, i conflitti di uno spostamento rifiutato, il modulo spento.
- Web UI (vitest): il calendario e la verifica in tempo reale dello
  spostamento, la scala temporale; il Gantt disegnato in modo virtualizzato
  (mille macchine), la tastiera (frecce, Shift+frecce per spostare, Invio,
  Esc, P), un trascinamento con i suoi conflitti in tempo reale, sola lettura
  per gli operatori.
- `test/acceptance/scheduling.sh` (eseguito da `run.sh`): due presse, un
  ordine con un ciclo e uno senza, il piano, spostamenti rifiutati (capacità,
  precedenza, macchina) ed effettuati, un ricalcolo che mantiene lo
  spostamento bloccato, la pubblicazione (orari pianificati nel database e su
  `…/_order`, la coda del pannello), l'ordine avviato in reparto e visto in
  corso, la pressa ferma (il suo stato) che rende il piano non fattibile, la
  ripianificazione da adesso e una nuova pubblicazione, i pianificatori, la
  CLI e MCP, l'organizzazione concorrente: 403 con il modulo spento, nulla
  del nostro con il modulo attivo.

## Limiti

- Lo scheduler è un'euristica: piani buoni, veloci e spiegabili, non
  dimostrabilmente ottimi. Un piano non viene riottimizzato alle spalle del
  pianificatore: ripianificare è un'azione esplicita.
- La capacità è una fase alla volta per macchina; operatori, attrezzi e
  stampi non sono risorse a sé (una macchina per stampo, o i blocchi, ne
  fanno le veci).
- Il lavoro rimanente di una fase in corso deriva dai suoi pezzi buoni:
  senza contatori (o quantità inserite) non diminuisce, e lo stato le
  concede la tolleranza di ritardo prima di considerarla uno sforamento.
- La verifica in tempo reale del client usa l'attrezzaggio standard della
  fase su un'altra macchina; quella del server, con la matrice di
  attrezzaggio, è quella che conta.
- I materiali sono un avviso rispetto ai lotti disponibili; non c'è un MRP.
