# Ore operatore

Il modulo `labor` (pacchetto **Produzione**, richiede `production_orders`,
attivo per impostazione predefinita — [MODULES.md](../reference/MODULES.md))
registra il tempo che le persone dedicano agli ordini di produzione, alle
loro fasi e alle attività indirette, e lo confronta con lo standard:

- **timbrature di ingresso e uscita** dal pannello operatore (tablet), dal
  telefono (la PWA, `/m/labor`), da un badge o da un QR code (un lettore in
  emulazione tastiera digita il codice nel campo; su un telefono lo legge la
  fotocamera, dove il browser dispone dell'API BarcodeDetector), dalla CLI e
  da MCP;
- **più operatori su una fase** e **un operatore su più macchine**, con il
  tempo accreditato secondo la **regola di ripartizione** dell'organizzazione;
- la registrazione **chiusa a fine turno**, con l'operatore avvisato prima;
- **correzioni** da parte di capireparto e amministratori con un motivo,
  conservate con il prima e il dopo (solo in aggiunta) e nell'audit trail;
- **efficienza** per ordine e fase (standard contro effettivo), **costo** in
  base alla tariffa oraria dell'operatore o del suo ruolo (solo
  amministratori);
- **export CSV** e le ore sui **consuntivi verso l'ERP**.

Codice: [`internal/labor`](../../internal/labor) (ripartizione, store,
timbrature, correzioni, fine turno, efficienza, riepilogo, CSV, totali ERP,
sezione di report), [`internal/mesroles`](../../internal/mesroles)
(capireparto), handler in
[`internal/handlers/labor.go`](../../internal/handlers/labor.go), cablaggio
in [`services/core-api/quality_labor.go`](../../services/core-api/quality_labor.go),
tabelle in [`internal/db/quality_labor.go`](../../internal/db/quality_labor.go).
UI: **Produzione › Ore operatore** (`/labor`: timbrature, registro,
riepilogo, efficienza), **Le mie ore** (`/m/labor`, anche dalla home
dell'app), una scheda sul **pannello operatore**, **Impostazioni › Moduli ›
Ore operatore** (`/settings/modules/labor`).

## Operatori, ruoli, attività

- Un **operatore** è un utente dell'organizzazione (creato alla sua prima
  timbratura) oppure una persona con un **badge** e senza login, che timbra
  su un pannello condiviso. Un operatore può avere un **ruolo** e un'**area**
  (dove va il suo tempo quando la macchina non ne ha una) e una propria
  **tariffa oraria**.
- Un **ruolo** ha una tariffa oraria; la tariffa applicata è quella
  dell'operatore, altrimenti quella del ruolo, altrimenti `default_rate` delle
  impostazioni. Tariffe e costi sono mostrati solo agli amministratori,
  nell'API come nella UI.
- Un'**attività** è `direct` (produzione), `setup` o `indirect` e si timbra su
  una `operation`, un `order`, un `work_order` (CMMS) o su nulla. Ogni
  organizzazione parte con produzione, attrezzaggio, rilavorazione, pulizia,
  formazione, attesa e manutenzione; un'attività in uso viene disattivata,
  non cancellata.

## Timbrature

`POST /api/labor/clock {action, …}`:

| | |
|---|---|
| `action` | `in`, `out`, `switch` (esce da tutto, entra su questo) |
| chi | il chiamante, se è un utente dell'organizzazione (l'amministratore della piattaforma, senza organizzazione, non timbra: 400); `operator_id` (un capireparto dell'area dell'operatore, o un amministratore); `badge` (qualsiasi membro su un pannello condiviso, salvo divieto nelle impostazioni: `allow_kiosk`) |
| cosa | `activity` (codice o `activity_id`, produzione per impostazione predefinita), `operation_id` (ordine e macchina ne conseguono), `order_id`, `work_order_id`, `asset_id` |
| uscita | `entry_id`, oppure ciò che è indicato, oppure ogni registrazione aperta dell'operatore |

Timbrare su ciò che è completato o chiuso è rifiutato; timbrare due volte
sulla stessa cosa dà la stessa registrazione (un indice univoco). La
registrazione memorizza la macchina e la sua area, l'origine (`panel`,
`mobile`, `badge`, `web`, `cli`, `api`) e — dai turni dell'organizzazione
sul suo orologio — la fine del turno in corso.

**Codici** (`GET /api/labor/scan?code=`): `OE:OP:<operation id>`,
`OE:ORD:<order id or code>`, `OE:WO:<work order id or number>`,
`OE:ACT:<activity code>`, `OE:M:<machine id>`, `OE:B:<badge>`; qualsiasi
altro codice viene provato come badge, codice ordine, numero di ordine di
lavoro e codice attività. Stamparli come QR code sul foglio di lavorazione
dell'ordine, sulla scheda della fase, sul badge. La risposta indica
l'operatore di un badge e nient'altro.

**Il pannello operatore** mostra chi è timbrato sulla macchina, un pulsante
grande per timbrarsi in ingresso e in uscita sulla fase (o sull'ordine) in
corso sulla macchina, la fine del turno quando è vicina, e un campo badge: un
badge timbra il suo operatore in ingresso sulla fase in corso, o in uscita
quando vi è già timbrato.

## La regola di ripartizione

Come viene accreditato il tempo di un operatore mentre è timbrato su più cose
contemporaneamente (impostazione `split_rule`):

| Regola | |
|---|---|
| `split` (predefinita) | ogni istante è diviso in parti uguali tra le registrazioni aperte in quel momento: il totale accreditato è il tempo dell'operatore |
| `full` | ogni registrazione riceve tutto il suo tempo (un operatore che segue più macchine): il totale supera il tempo dell'operatore |
| `exclusive` | timbrare su qualcosa chiude ciò che era in corso |

Più operatori su una fase semplicemente si sommano. Il tempo accreditato
(`allocated_s`) viene calcolato quando una registrazione si chiude o viene
corretta, per essa e per ogni registrazione dell'operatore con cui si
sovrappone; una registrazione aperta mostra il suo tempo di orologio. Un
cambio di regola si applica alle registrazioni chiuse in seguito.

## Fine turno

Ogni minuto (`OPENEDGE_LABOR_TICK`) sul server attivo, per le organizzazioni
con il modulo attivo: una registrazione ancora aperta alla fine del suo turno
viene chiusa lì (`auto_stopped`, `stop_reason` `shift_end`; impostazione
`shift_end_stop`), con il suo operatore avvisato `warn_before_min` (10)
minuti prima (email e push, e sul pannello); qualsiasi registrazione aperta
da più di `max_open_hours` (12) ore viene chiusa a quel limite
(`max_open_hours`), con o senza turni.

**La fine del lavoro** la chiude anch'essa: quando una fase si completa, le
registrazioni ancora aperte su di essa vengono chiuse in quel momento
(`stop_reason` `operation_completed`); quando un ordine è completato o
chiuso, ogni registrazione ancora aperta su di esso (`order_completed`).
Nessuno resta timbrato su un lavoro finito, con il tempo che continua a
scorrere nell'efficienza e nelle ore consuntivate all'ERP.

Con più core-api sullo stesso database (una coppia in failover, più istanze
dietro un bilanciatore) ogni ciclo del job è eseguito da una sola di esse
(un advisory lock per job, `cluster.Exclusive`); ogni chiusura e ogni avviso
sono condizionati al fatto che la registrazione sia ancora aperta o non
ancora avvisata, così un ciclo ripetuto in seguito trova il lavoro già
fatto.

## Correzioni

`PUT /api/labor/entries/{id} {start_at, end_at, activity, order_id,
operation_id, work_order_id, asset_id, note, void, reason}` e
`POST /api/labor/entries` (una timbratura dimenticata) da parte di un
**capireparto dell'area della registrazione** (`mes_user_roles`, ruolo
`labor_supervisor`, un'area o l'intera organizzazione) o di un
amministratore — mai dall'operatore. Il motivo (da 3 a 500 caratteri) è
obbligatorio; la registrazione viene marcata `corrected`, il suo tempo
accreditato e quello delle registrazioni vicine vengono ricalcolati, e la
modifica viene scritta in `labor_entry_changes` con chi, quando, il motivo,
la registrazione prima e dopo (un `UPDATE` di quella tabella è rifiutato dal
database) e nell'audit trail (`labor.entry.correct`, `labor.entry.void`,
`labor.entry.add`). Una registrazione annullata viene conservata, senza
alcun tempo accreditato.

## Efficienza e costo

`GET /api/labor/efficiency?order_id=` (oppure `?from=&to=`: gli ordini con
ore nel periodo):

- **standard** di una fase = (tempo di attrezzaggio + tempo ciclo per unità
  × pezzi prodotti, buoni e scarti) × squadra (impostazione `default_crew`,
  1); di un ordine senza ciclo di lavoro, il suo ciclo ideale × pezzi ×
  squadra;
- **effettivo** = il tempo accreditato alle registrazioni `direct` e `setup`
  della fase (una aperta fino a ora), con l'attrezzaggio separato;
- **efficienza** = standard ÷ effettivo × 100;
- **costo** = ore accreditate × tariffa (amministratori).

`GET /api/labor/summary?group_by=operator|activity|order|machine|area|day&from=&to=`
somma le ore dirette, di attrezzaggio e indirette (registrazioni limitate al
periodo).

## CSV ed ERP

`GET /api/labor/entries.csv` scrive le registrazioni visibili al chiamante
(`;`, decimali all'italiana, una colonna di costo per gli amministratori; le
celle che inizierebbero una formula sono racchiuse tra virgolette). I
**consuntivi verso l'ERP** riportano le ore quando la mappatura del
connettore ne indica i campi (`labor_hours`, `setup_labor_hours`,
`labor_operators`) in `confirmations` o `operation_confirmations` — per un
connettore SAP ad es. `"labor_hours": "OpWorkQuantity1"`: le ore accreditate
all'ordine o alla fase ([MES.md](MES.md#connettori-erp)). Un connettore che
non ne indica nessuno invia ciò che ha sempre inviato.

Le ore timbrate su un **ordine di lavoro di manutenzione** si aggiungono alla
sua manodopera (CMMS, alla tariffa dell'ordine di lavoro) quando la
registrazione si chiude (impostazione `post_to_work_orders`).

## Privacy

Ciò che ogni persona vede è deciso dal server, non dalla pagina:

- un **operatore** vede le proprie registrazioni, il proprio riepilogo e le
  ore di oggi; il pannello di una macchina mostra chi è timbrato su di essa
  in questo momento (nome e da quando);
- un **capireparto** vede e corregge le registrazioni delle sue aree (o di
  tutte, se assegnato all'intera organizzazione);
- un **amministratore** vede tutto, con tariffe e costi.

La registrazione di un'altra persona risulta "non trovata". Il namespace
riporta l'id dell'operatore, mai il nome. **GDPR**: le registrazioni sono
dati personali dei lavoratori. Informarli (art. 13 GDPR), limitare la
finalità a costi, efficienza ed ERP, e rispettare le norme nazionali sul
controllo a distanza — in Italia l'art. 4 dello Statuto dei Lavoratori
(L. 300/1970): può essere necessario un accordo con le rappresentanze
sindacali o l'autorizzazione dell'Ispettorato del Lavoro. Stabilire nelle
proprie procedure un periodo di conservazione delle registrazioni; cancellare
un'organizzazione le cancella.

## Namespace

`…/{machine}/_events/labor`: `event` (`clock_in`, `clock_out`,
`auto_stop`, `correct`, `void`), `entry_id`, `operator_id`, `activity`,
`kind`, `order`, `operation`, `start`, `end`, `credited_s`, e `summary`:
`standard_s`, `actual_s`, `setup_s`, `operators`, `efficiency`,
`clocked_now` della fase.

## Report

Sezione `labor_summary`: ore dirette, di attrezzaggio e indirette per
attività, l'efficienza degli ordini del periodo ([REPORTS.md](REPORTS.md)).

## API

Tutto sotto `RequireModule(labor)`.

| Metodo | Percorso | |
|---|---|---|
| GET, PUT | `/api/labor/settings` | PUT: amministratori |
| GET | `/api/labor/me` | l'operatore del chiamante, registrazioni aperte, oggi |
| POST | `/api/labor/clock` | |
| GET | `/api/labor/scan?code=` | |
| GET | `/api/labor/current?asset_id=` | la squadra su una macchina |
| GET, POST | `/api/labor/entries` | `?from=&to=&operator_id=&order_id=&operation_id=&work_order_id=&asset_id=&open=1&mine=1` |
| GET | `/api/labor/entries.csv` | |
| GET, PUT | `/api/labor/entries/{id}` | con le sue correzioni |
| GET | `/api/labor/summary`, `/api/labor/efficiency` | |
| GET, POST, PUT, DELETE | `/api/labor/activities[/{id}]`, `/roles[/{id}]`, `/operators[/{id}]` | scritture: amministratori |
| GET, POST, DELETE | `/api/labor/supervisors[/{id}]` | scritture: amministratori |

CLI: `openedge labor in|out|switch|entries|correct|summary|efficiency|activities|export`.
MCP: `labor_clock`, `list_labor_entries`, `get_labor_summary`,
`get_labor_efficiency`, `list_labor_activities`.

## Modulo spento

Le route rispondono 403 `module_disabled`, nessuna registrazione viene chiusa
o avvisata, i consuntivi ERP non riportano ore, la sezione di report lo
segnala, la scheda del pannello e le voci di menu scompaiono. Nulla viene
cancellato.

## Test

- `internal/labor`: la regola di ripartizione confrontata con intervalli
  calcolati a mano, lo standard e l'efficienza, chi vede e corregge cosa; su
  Postgres due operatori su una fase, un operatore su due macchine (split ed
  exclusive), l'avviso di fine turno e poi la chiusura di una registrazione,
  correzioni con il loro motivo e il registro solo in aggiunta, privacy,
  efficienza e costi, i totali ERP, CSV, un'altra organizzazione.
- `internal/mes/erp`: i campi delle ore sui consuntivi CSV e JSON, solo
  quando mappati.
- `test/acceptance/quality_labor.sh`: due operatori e un badge su una fase,
  l'efficienza calcolata dalle registrazioni, la fine turno (avviso via
  email, chiusura automatica), una correzione rifiutata all'operatore ed
  eseguita con un motivo, l'operatore che vede solo il proprio tempo, le ore
  sul consuntivo ERP, CLI, MCP, un'altra organizzazione e il modulo spento.

## Limiti

- Una sola squadra standard per tutte le fasi (impostazioni); una squadra per
  fase o per articolo non è ancora memorizzata.
- Il turno è letto all'inizio della registrazione: un turno modificato
  mentre una registrazione è aperta non ne sposta la fine.
- Il tempo accreditato di una registrazione aperta è il suo tempo di
  orologio finché non si chiude.
