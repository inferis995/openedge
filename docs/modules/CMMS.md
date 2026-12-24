# Gestione della manutenzione (CMMS)

Il modulo `cmms` (pacchetto **Produzione**, richiede `maintenance`, attivo per
impostazione predefinita — [MODULES.md](../reference/MODULES.md)) estende le
finestre di manutenzione in un sistema di gestione della manutenzione: un
registro dei cespiti, ordini di lavoro da allarmi, guasti HVAC, piani e
manuali, il flusso del tecnico sul telefono, ricambi, manodopera e costi, e
gli indicatori di affidabilità. Spegnere `maintenance` spegne anche `cmms`.

- Codice: [`internal/cmms`](../../internal/cmms) (macchina a stati,
  MTBF/MTTR e backlog, store, piani, sezione di report), handler in
  [`internal/handlers/cmms.go`](../../internal/handlers/cmms.go), cablaggio in
  [`services/core-api/buildings.go`](../../services/core-api/buildings.go),
  tabelle in [`internal/db/buildings.go`](../../internal/db/buildings.go).
- UI: **Manutenzione → Ordini di lavoro** (`/cmms`), **Cespiti e piani**
  (`/cmms/assets`), **Ricambi** (`/cmms/parts`), e sul telefono (la PWA,
  [MOBILE.md](MOBILE.md)) **I miei interventi** (`/m/work-orders`, collegato
  dalla home dell'app).

## Cespiti

Un cespite ha un codice (unico nell'organizzazione), un nome, tipo,
ubicazione, costruttore, modello, matricola, data di installazione,
criticità (1–5), ed è **collegato** a ciò che la piattaforma ne conosce: una
macchina (`machine_id`), un'unità HVAC dell'FDD (`equipment_id`), una risorsa
prenotata (`resource_id`, [RESOURCES.md](RESOURCES.md)). Le sue **ore di
funzionamento** e i suoi **cicli** provengono da tag (spesso tag calcolati:
l'integrale di uno stato di marcia, un contatore di avviamenti —
[CALCULATED_TAGS.md](CALCULATED_TAGS.md)).

Cespiti e ordini di lavoro portano i campi personalizzati
dell'organizzazione (il numero di contratto di un fornitore, una causa di
guasto, un numero di permesso): moduli, colonne, filtri, CSV, report,
l'ordine di lavoro sul telefono del tecnico
([CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)). I campi di un ordine di lavoro sono
compilati dai tecnici, salvo diversa indicazione del campo; l'ordine di
lavoro di un piano riceve i valori predefiniti.

## Ordini di lavoro

| | |
|---|---|
| `number` | `WO-{year}-{00001}`, per organizzazione |
| `source` | `manual`, `alarm`, `fdd`, `schedule`, `condition` (con `source_ref`, `plan_id`) |
| `kind` | `corrective` (conta per MTBF/MTTR) o `preventive` (dai piani) |
| `priority` | `low`, `medium`, `high`, `urgent` |
| `assignee`, `due_at`, `description`, `notes` | |
| checklist, ricambi, manodopera, foto, storico | vedi sotto |

Stati e azioni:

```
open ──assign──▶ assigned ──start──▶ in_progress ──complete──▶ completed ──close──▶ closed
  │                 │                 │      ▲                    │
  └──start──────────┼────────────────▶│ hold │ resume             └──reopen──▶ in_progress
  cancel ◀──────────┴── (open, assigned, on_hold) ──▶ cancelled
```

`start` imposta `started_at` la prima volta (e assegna l'ordine non
assegnato a chi lo avvia), `complete` richiede **tutti i passi della
checklist completati** e imposta `completed_at`, `reopen` lo azzera, `close`
imposta `closed_at`. Ogni modifica è nello storico (`from`, `to`, azione,
chi, nota). I membri dell'organizzazione aprono ed eseguono gli ordini di
lavoro; modificarne i termini o cancellarli spetta agli amministratori.

- **Da un allarme**: `POST /api/cmms/work-orders {"source": "alarm",
  "source_ref": <alarm id>}` — titolo e descrizione dall'allarme, il cespite
  della macchina del tag dell'allarme, la priorità dalla gravità.
- **Da un guasto HVAC**: `POST /api/fdd/faults/{id}/work-order` (o lo stesso
  con `"source": "fdd"`) — il cespite dell'unità, la priorità dalla gravità
  (critical → urgent, warning → high), l'azione raccomandata come checklist,
  il costo e le evidenze nella descrizione; il guasto punta all'ordine.
- Un solo ordine di lavoro attivo per allarme o guasto: un secondo risponde
  409 con l'id del primo.

**Ricambi** (`/api/cmms/parts`): codice, nome, unità, giacenza, scorta
minima, costo unitario. Un ricambio usato su un ordine di lavoro esce dalla
giacenza (oltre la giacenza è rifiutato salvo `force`); restituirlo lo
rimette in giacenza. Carichi e rettifiche:
`POST /parts/{id}/stock {"delta": n}`.

**Manodopera**: ore per riga (al massimo 24), alla tariffa della riga o a
quella delle impostazioni (`labor_rate`). `labor_hours`, `labor_cost`,
`parts_cost` e `total_cost` dell'ordine di lavoro sono tenuti allineati.

**Foto**: `POST /work-orders/{id}/photos` (campo multipart `photo`, JPEG,
PNG, WebP o HEIC, con il tipo letto dai byte), salvate sul server nel
database, al massimo `photo_max_kb` (5 MB per impostazione predefinita; oltre
413) e 20 per ordine di lavoro; servite da
`GET /work-orders/{id}/photos/{photo}` solo all'organizzazione.

**Chiusura firmata (pacchetto Compliance)**: un'organizzazione con il modulo
`esignature` può richiedere una firma elettronica per chiudere un ordine di
lavoro (azione `workorder.close`, spenta per impostazione predefinita;
**Compliance → Firme elettroniche**). La chiusura risponde allora 428
`signature_required` finché non ne porta una, e la finestra di firma della
web UI la richiede. Il record firmato è il lavoro svolto — numero, titolo,
cespite, ora di completamento, note, la checklist con chi ha spuntato ogni
passo, i ricambi, le ore, il costo e le foto — non lo stato, così la firma
resta valida dopo la chiusura e diventa obsoleta solo se il lavoro viene
modificato dopo una riapertura. Con la regola dei quattro occhi l'utente che
ha completato l'ordine di lavoro non può firmarne la chiusura. Un ordine di
lavoro chiuso può anche essere approvato separatamente (`record.approve`,
tipo di record `cmms_work_order`).

**Audit trail**: ogni modifica va nell'audit trail, tramite i record propri
degli handler (`cmms.work_order.*`) o, per le route che non ne hanno
(checklist, manodopera, un ricambio restituito), tramite il middleware delle
modifiche del router, che registra la route e i suoi parametri. Una foto è
registrata per id e dimensione, mai i suoi byte.

## Il tecnico sul telefono

`/m/work-orders` elenca gli ordini di lavoro assegnati a me (`?mine=1`), poi
uno alla volta con pulsanti grandi: avvia, spunta la checklist, aggiungi ore,
scatta una foto con la fotocamera del telefono (`<input capture>`), completa
con note — il completamento resta disabilitato finché un passo è aperto.
Solo l'API descritta sopra: il test di accettazione esegue l'intero flusso
come operatore.

## Piani

| Tipo | Scadenza |
|---|---|
| `calendar` | ogni `interval_days` dall'ultimo completamento (o dalla creazione del piano) |
| `run_hours`, `cycles` | quando il tag delle ore di funzionamento o dei cicli del cespite è avanzato di `interval_value` dall'ultimo completamento (la prima lettura avvia il conteggio; un contatore tornato indietro è stato azzerato e conta da zero) |

Ogni 5 minuti (sul server attivo, saltando le organizzazioni senza il modulo)
ogni piano abilitato e scaduto che non ha un ordine di lavoro aperto ne crea
uno (`schedule` o `condition`, `preventive`, con la sua checklist e la sua
priorità); completarlo fa ripartire il conteggio. Un piano non accumula mai
ordini.

## KPI

`GET /api/cmms/kpis?from=&to=` (predefinito: gli ultimi 30 giorni): ordini di
lavoro aperti e completati, correttivi e preventivi, la quota preventiva, ore
e costo di manodopera, costo dei ricambi, il **backlog** (aperti, scaduti, per
priorità e stato, età media in giorni), e per cespite nel periodo, dagli
ordini correttivi completati in esso:

- **MTTR** = media di (completamento − avvio), dall'apertura se mai avviato,
  limitata al periodo;
- **MTBF** = (periodo − tempo totale di riparazione) / guasti;
- disponibilità = (periodo − tempo di riparazione) / periodo.

Un cespite senza guasti non ha né l'uno né l'altro (il periodo è troppo breve
per dirlo).

## Sul namespace

`…/{machine}/_events/workorder` per un ordine di lavoro di un cespite
collegato a una macchina: `work_order_id`, `number`, `title`, `event`
(`create` o l'azione), `status`, `previous`, `priority`, `source`,
`source_ref`, `assignee`, `asset`, `ts`
([ADR 0001](../adr/0001-unified-namespace.md)).

## Report

Sezione `cmms_summary` e il modello fornito `cmms-monthly`
([REPORTS.md](REPORTS.md)).

## API

Tutto sotto `/api/cmms`, `RequireModule(cmms)`.

| Metodo | Percorso | |
|---|---|---|
| GET/PUT | `/settings` | `labor_rate`, `currency`, `photo_max_kb` |
| GET/POST, GET/PUT/DELETE | `/assets`, `/assets/{id}` | il cespite con i suoi ordini di lavoro e piani |
| GET/POST, PUT/DELETE | `/parts`, `/parts/{id}` | `?low=1` per i ricambi da riordinare |
| POST | `/parts/{id}/stock` | `{delta}` |
| GET/POST, PUT/DELETE | `/plans`, `/plans/{id}` | |
| GET/POST | `/work-orders` | `?status=&mine=1&asset_id=&source=&q=` |
| GET/PUT/DELETE | `/work-orders/{id}` | |
| POST | `/work-orders/{id}/actions` | `{action, assignee?, notes?}` |
| POST, PUT | `/work-orders/{id}/checklist`, `/checklist/{item}` | aggiunge un passo; `{done, note}` |
| POST, DELETE | `/work-orders/{id}/parts`, `/parts/{line}` | `{part_id, qty, force}` |
| POST | `/work-orders/{id}/labor` | `{hours, who?, rate?, note?}` |
| POST, GET, DELETE | `/work-orders/{id}/photos`, `/photos/{photo}` | |
| GET | `/kpis` | |

CLI: `openedge cmms work-orders|create|assign|start|hold|resume|complete|close|reopen|cancel|check|part|labor|photo|assets|parts|plans|kpis`.
MCP: `list_work_orders`, `create_work_order`, `act_on_work_order`,
`list_cmms_assets`, `list_spare_parts`, `get_cmms_kpis` (e
`create_work_order_from_fault` dell'FDD).

## Modulo spento

Le route rispondono 403 `module_disabled`, i piani non creano nulla, il
pulsante e l'endpoint "ordine di lavoro" del guasto FDD rispondono che il
modulo è spento, la sezione di report lo segnala. Nulla viene cancellato.
