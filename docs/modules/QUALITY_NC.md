# Non conformità e CAPA

Il modulo `quality_nc` (pacchetto **Qualità**, attivo per impostazione
predefinita, non richiede nulla — [MODULES.md](../reference/MODULES.md))
registra ciò che è andato storto una volta, lo segue fino a una decisione sul
materiale e alla causa, e conserva le evidenze:

- **non conformità (NC)** aperte da persone (un operatore alla macchina, un
  reclamo cliente, un fornitore, un audit) o dalla piattaforma (un sottogruppo
  SPC fuori controllo statistico, un campione fuori specifica, un lotto messo
  in quarantena), una NC aperta per causa;
- la **disposizione** della quantità coinvolta — uso tal quale,
  rilavorazione, riparazione, scarto, reso al fornitore — approvata (firmata
  quando il pacchetto Compliance lo richiede) e applicata al **lotto**
  tramite la logica dei lotti propria della tracciabilità;
- **CAPA** secondo l'8D: da una o più NC, analisi delle cause radice con i
  **5 Perché** e il diagramma di **Ishikawa** (6M), contenimento, azioni
  correttive e preventive con responsabili, scadenze ed evidenze, la
  **verifica di efficacia** dopo N giorni, una chiusura firmata e il
  **report 8D** in PDF tramite il registro dei report;
- **responsabili e scadenze** con promemoria ed escalation via email e push;
- i **KPI**: NC per stato, Pareto per difetto, macchina, articolo,
  fornitore, origine o categoria 6M, il **costo della non qualità**, CAPA
  chiuse in tempo.

Codice: [`internal/qms`](../../internal/qms) (macchine a stati, effetto sul
lotto, store, KPI, scadenze, sezioni di report, record firmati),
[`internal/mesroles`](../../internal/mesroles) (responsabili qualità),
handler in [`internal/handlers/quality_nc.go`](../../internal/handlers/quality_nc.go),
cablaggio in [`services/core-api/quality_labor.go`](../../services/core-api/quality_labor.go),
tabelle in [`internal/db/quality_labor.go`](../../internal/db/quality_labor.go).
UI: **Qualità › Non conformità** (`/quality/nc`), **CAPA** (`/quality/capa`),
**Cruscotto qualità** (`/quality/dashboard`), **Impostazioni › Moduli ›
Qualità e CAPA** (`/settings/modules/quality`), una scheda sul pannello
operatore, lo stato del lotto in **Tracciabilità**.

## Chi fa cosa

| | Qualsiasi membro | Responsabile NC/CAPA | Responsabile qualità o amministratore |
|---|---|---|---|
| Aprire una NC, aggiungere foto e difetti | ✓ | ✓ | ✓ |
| Modificare una NC (finché aperta: chi l'ha segnalata) | | ✓ | ✓ |
| Analizzare, proporre la disposizione, chiudere | | ✓ | ✓ |
| Assegnare, approvare o respingere la disposizione, annullare | | | ✓ |
| Aprire una CAPA, chiuderla, annullarla | | | ✓ |
| Compilare l'8D, pianificare, verificare, registrare la verifica | | ✓ | ✓ |
| Completare un'azione CAPA con la sua evidenza | responsabile dell'azione | ✓ | ✓ |
| Catalogo dei difetti | | | ✓ |
| Impostazioni, responsabili qualità | | | amministratori |

I responsabili qualità sono utenti a cui è assegnato il ruolo
(`mes_user_roles`, ruolo `quality_manager`) nella pagina delle impostazioni o
con `POST /api/nc/managers`.

## Non conformità

| | |
|---|---|
| `number` | `NC-{year}-{00001}`, per organizzazione |
| `source` | `spc`, `sample_failed`, `lot_quarantine` (automatiche); `operator`, `customer`, `supplier`, `audit`, `internal` |
| `severity` | `minor`, `major`, `critical`: determina la scadenza predefinita (impostazione `due_days`) |
| cosa indica | l'ordine e la fase, il lotto (per id o codice), la macchina, la caratteristica e il campione SPC, l'articolo, il fornitore, il cliente — ciascuno verificato come appartenente all'organizzazione; articolo e macchina dell'ordine, item, fornitore e unità del lotto si compilano da soli |
| `qty_affected`, `uom`, `unit_cost`, `other_cost` | la quantità da disporre e quanto costa |
| difetti | codici del catalogo dell'organizzazione con le loro quantità |
| foto e documenti | JPEG, PNG, WebP, HEIC, PDF, testo, con il tipo letto dai byte, al massimo `attachment_max_kb` (5 MB) e 20 |
| `owner`, `due_at` | chi la segue ed entro quando |
| `occurrences` | quante volte la causa si è ripresentata mentre era aperta |
| campi personalizzati | entità `nonconformity` ([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)) |

Stati:

```
open ──investigate──▶ investigating ──propose──▶ disposition ──approve──▶ approved ──close──▶ closed
  │                       │    ▲                    │ reject
  └──────propose──────────┼────┼────────────────────┘
  └── close (nothing to dispose: no quantity, no lot) ──────────────────────────────────▶ closed
  cancel (open, investigating, disposition; a reason) ─────────────────────────────────▶ cancelled
```

Ogni modifica è nello storico della NC (solo in aggiunta: un `UPDATE` di
`quality_nc_events` è rifiutato dal database) e nell'audit trail
(`quality.nc.*`).

### NC automatiche, una per causa

| Causa | Apre | Chiave di deduplicazione |
|---|---|---|
| un sottogruppo SPC che viola una regola ([MES.md](MES.md#spc)) | `spc`, la macchina della caratteristica, ordine e lotto del campione, le regole violate | `spc:{characteristic}` |
| un sottogruppo con valori oltre LSL/USL | `sample_failed`, la quantità = i valori fuori | `sample:{characteristic}` |
| un lotto messo in quarantena (a mano, dall'API, dalla CLI, da un import) | `lot_quarantine`, quantità, item e fornitore del lotto | `lot:{lot}`, e nessuna finché c'è una NC aperta sul lotto |

Un indice univoco mantiene una sola NC aperta per chiave: quando la causa si
ripresenta mentre la sua NC è aperta, la NC riceve un'occorrenza in più (e lo
storico indica quale campione) invece di una seconda NC — anche con due
core-api che valutano lo stesso campione. Chiudere o annullare la NC libera
la chiave. Ogni regola può essere spenta (impostazioni `auto_spc`,
`auto_sample_failed`, `auto_lot_quarantine`); le NC automatiche prendono
`auto_severity`.

Una NC che indica un lotto lo mette in quarantena (`quarantine_on_open`),
tramite la logica dei lotti della tracciabilità — così l'hook del lotto vede
una NC già aperta e non ne apre un'altra.

### Disposizione e lotto

Una disposizione è un insieme di righe (`decision`, `qty`, `cost`, `notes`)
le cui quantità sommano la quantità coinvolta (qualsiasi, se non indicata).
Scarti e resi costano la loro quantità × il costo unitario della NC, salvo
che sia indicato un costo; rilavorazione e riparazione costano quanto
inserito. Un reso richiede il fornitore della NC.

Approvarla la applica al lotto (`internal/qms.PlanLotEffect`, registrato
sulla NC come `lot_effect` e nelle note del lotto):

| Cosa resta | Lotto |
|---|---|
| nulla (tutto scartato o reso) | quantità 0, stato `scrapped` (`returned` se è stato tutto reso) |
| qualcosa, con rilavorazione o riparazione da fare, o un'altra NC aperta sul lotto | quantità meno scarti e resi, resta `quarantine` |
| qualcosa, tutto usato tal quale | quantità meno scarti e resi, `released` |

NC e lotto cambiano insieme, una volta sola: se nel frattempo la NC è
cambiata (già approvata, riproposta, annullata), l'azione è rifiutata (`409`)
e va riletta.

Un lotto di quantità sconosciuta (0) segue le righe della disposizione: è
scartato o reso quando di ciò che si è trovato non si tiene nulla.

Chiudere la NC rilascia un lotto che teneva in quarantena, quando su di esso
non resta aperta nessun'altra NC. A mano lo rilascia solo la qualità, e non
finché una NC aperta lo trattiene ([MES.md](MES.md#tracciabilità)). Un lotto
acquisisce gli stati `scrapped` e
`returned` (la migrazione amplia il vincolo di controllo dei lotti).

**Firma elettronica (pacchetto Compliance).** Approvare una disposizione è
l'azione `nc.disposition` (record `nonconformity`: articolo, lotto,
quantità, difetti e righe della NC): con il modulo `esignature` attivo è
**richiesta per impostazione predefinita** e risponde `428
signature_required` finché la richiesta non porta una firma (password e TOTP
quando l'account ha l'MFA); la finestra di firma della web UI la richiede.
Con la regola dei quattro occhi (delle impostazioni di firma, o
`two_person` del modulo stesso) chi ha proposto la disposizione non può
approvarla. Il server MCP non firma mai: l'approvazione di un agente è
rifiutata con `signature_required`. Con `esignature` spento non viene
richiesta alcuna firma.

## CAPA

| D | Disciplina | Dove |
|---|---|---|
| D1 | team | `team`, `owner_id`, `due_at` |
| D2 | problema | `problem`, le NC (`nc_ids`) |
| D3 | contenimento | `containment`, azioni di tipo `containment` |
| D4 | causa radice | `whys` (5 Perché, fino a 7 passi), `ishikawa` (cause per 6M: manodopera, macchina, metodo, materiale, misura, ambiente), `root_cause` |
| D5–D6 | azioni correttive | azioni di tipo `corrective`: responsabile, scadenza, evidenza, allegati |
| D7 | prevenzione e verifica | azioni di tipo `preventive`, la verifica di efficacia dopo `effectiveness_days` |
| D8 | chiusura | `recognition`, la chiusura firmata |

Stati: `open ─analyze→ analysis ─plan→ actions ─verify→ verification`
(la verifica di efficacia: `effective` → `close` → `closed`;
`not_effective` → di nuovo `analysis`), `cancel` da qualsiasi stato tranne
closed. `plan` richiede la causa radice, `verify` ogni azione completata o
annullata e almeno una correttiva o preventiva completata (un'azione si
completa con la sua evidenza: testo o un allegato), la verifica si registra
una volta giunta la sua data, `close` richiede che sia efficace. La chiusura
è l'azione firmata `capa.close` (richiesta per impostazione predefinita con
`esignature` attivo).

**Report 8D.** `GET /api/capa/{id}/8d.pdf?lang=it|en` compila il modello
fornito `capa-8d` (otto sezioni di tipo `quality_8d`, `params`
`{"capa_id": n, "d": 1..8}`) e lo genera con il motore di report, come
qualsiasi report; la sua generazione è registrata nell'audit
(`report.generate`, con lo SHA-256). La stessa sezione può essere usata in
qualsiasi modello.

## Scadenze, promemoria, escalation

Ogni cinque minuti (`OPENEDGE_QUALITY_DUE_TICK`) sul server attivo, per le
organizzazioni con il modulo attivo:

- una NC, una CAPA o un'azione aperta oltre la scadenza: il suo responsabile
  viene avvisato una volta (email tramite il relay SMTP della piattaforma e
  Web Push);
- ancora scaduta `escalate_after_days` (3) giorni dopo: i responsabili
  qualità e gli amministratori vengono avvisati una volta, e lo storico della
  NC lo registra;
- una CAPA la cui verifica di efficacia è dovuta: il suo responsabile (o i
  responsabili qualità) viene avvisato una volta.

Un nuovo responsabile, o una nuova scadenza, riattiva i promemoria. Le
assegnazioni sono notificate subito.

## KPI

`GET /api/nc/kpis?from=&to=` (90 giorni per impostazione predefinita): NC
aperte, chiuse, aperte e scadute ora, per origine e gravità, giorni medi di
chiusura, quantità, il **costo della non qualità** (scarti, rilavorazioni e
riparazioni, resi, altro) in totale e per mese; CAPA aperte, chiuse, chiuse in
tempo (rispetto alla scadenza) e il relativo tasso, azioni completate in
tempo, tasso di efficacia.
`GET /api/nc/pareto?group_by=defect|machine|article|supplier|source|category&metric=count|qty|cost`
ordina i gruppi (quelli senza nome per ultimi) con le quote e la curva
cumulata. Il costo di un difetto è il costo della NC ripartito tra i suoi
difetti in base alla quantità.

## Namespace

`…/{machine}/_events/nc` per una NC di una macchina: `nc_id`, `number`,
`title`, `event` (`create`, `occurrence`, `update`, `propose` o l'azione),
`status`, `previous`, `severity`, `source`, `defects`, `qty`, `uom`, `lot`,
`order`, `occurrences`, `custom` (i campi visibili a tutti), `ts`.

## Report

Sezioni `quality_8d` (sopra) e `quality_nc_summary` (riquadri, il Pareto dei
difetti, il costo della non qualità per mese) e i modelli forniti `capa-8d`
e `quality-monthly` ([REPORTS.md](REPORTS.md)).

## API

Tutto sotto `RequireModule(quality_nc)`.

| Metodo | Percorso | |
|---|---|---|
| GET | `/api/nc/me` | il ruolo del chiamante |
| GET, PUT | `/api/nc/settings` | PUT: amministratori |
| GET | `/api/nc/people` | gli utenti dell'organizzazione (responsabili) |
| GET, POST, DELETE | `/api/nc/managers[/{id}]` | responsabili qualità; POST e DELETE amministratori |
| GET, POST, PUT, DELETE | `/api/nc/defects[/{id}]`, POST `/defects/seed` | il catalogo; un codice in uso viene disattivato |
| GET, POST | `/api/nc` | `?status=&source=&severity=&asset_id=&lot_id=&order_id=&mine=1&overdue=1&q=&from=&to=` e filtri sui campi personalizzati |
| GET, PUT, DELETE | `/api/nc/{id}` | DELETE: amministratori, mai una NC con disposizione approvata |
| PUT | `/api/nc/{id}/disposition` | `{lines, note}` |
| POST | `/api/nc/{id}/actions` | `{action, note, owner_id, due_at}` |
| POST, GET, DELETE | `/api/nc/{id}/attachments[/{att}]` | campo multipart `file` |
| GET | `/api/nc/kpis`, `/api/nc/pareto` | |
| GET, POST | `/api/capa` | `?status=&mine=1&nc_id=&overdue=1&q=` |
| GET, PUT | `/api/capa/{id}` | le discipline |
| POST | `/api/capa/{id}/transition` | `{action, result, notes}` |
| POST, PUT, DELETE | `/api/capa/{id}/actions[/{aid}]` | |
| POST, GET, DELETE | `/api/capa/{id}/attachments[/{att}]`, `/api/capa/{id}/actions/{aid}/attachments[/{att}]` | |
| GET | `/api/capa/{id}/8d.pdf` | |

CLI: `openedge nc list|show|create|dispose|assign|investigate|approve|reject|close|cancel|defects|kpis|pareto`,
`openedge capa list|show|create|root-cause|action|done|analyze|plan|verify|effectiveness|close|cancel|8d`.
MCP: `list_nonconformities`, `create_nonconformity`, `act_on_nonconformity`,
`set_nc_disposition`, `list_defect_codes`, `list_capas`, `create_capa`,
`update_capa`, `act_on_capa`, `get_quality_kpis`.

## Modulo spento

Le route rispondono 403 `module_disabled`, nessuna NC si apre da sola, il job
delle scadenze salta l'organizzazione, le sezioni di report lo segnalano, la
scheda del pannello operatore e le voci di menu scompaiono. Nulla viene
cancellato.

## Test

- `internal/qms`: le macchine a stati di NC e CAPA, i controlli sulla
  disposizione, l'effetto sul lotto, il Pareto; su Postgres
  (`OPENEDGE_TEST_DSN`) l'intero ciclo di vita: NC automatiche una per causa,
  il lotto in quarantena e movimentato dalla disposizione, la regola dei
  quattro occhi, una CAPA fino al suo documento 8D, i KPI al centesimo, i
  promemoria e l'escalation una sola volta, un'altra organizzazione che non
  raggiunge nulla.
- `test/acceptance/quality_labor.sh`: una violazione SPC su un lotto apre la
  NC e mette il lotto in quarantena, la disposizione è rifiutata senza firma
  e firmata con password e TOTP, lo scarto esce dal lotto, la rilavorazione
  lo trattiene fino alla chiusura, la CAPA attraverso le sue fasi fino al PDF
  8D (riletto con pypdf), promemoria ed escalation via email, il namespace,
  CLI, MCP, un'altra organizzazione e il modulo spento.

## Limiti

- Una disposizione su un lotto che un ordine ha già **consumato** viene
  registrata con il suo costo, e il lotto resta consumato (rilasciato,
  potrebbe essere consumato una seconda volta): ciò in cui è finito si trova
  con la genealogia in avanti ([MES.md](MES.md), Tracciabilità).
- Il job delle scadenze (promemoria, escalation, verifiche di efficacia)
  gira su un solo core-api per ciclo quando più istanze condividono il
  database (un advisory lock), e ogni promemoria viene inviato una sola volta
  (un aggiornamento condizionato).
- La disposizione modifica quantità e stato di un lotto; non cambia i pezzi
  contati di un ordine (gli scarti dell'ordine vengono dai suoi contatori e
  dall'operatore).
- Il costo di una rilavorazione è inserito, non ricavato dalle ore timbrate
  su di essa.
- I promemoria vanno agli utenti con un indirizzo email e, con le push
  attive, ai loro dispositivi; un responsabile privo di entrambi non viene
  raggiunto.
