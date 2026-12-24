# Campi personalizzati

Ogni produttore tiene sui propri record qualcosa che nessun prodotto prevede:
un numero di commessa e un codice articolo del cliente sull'ordine, lo
stampo e le sue cavità, la data di scadenza e gli allergeni di un lotto, il
batch record a cui appartiene un ordine farmaceutico, la forza di chiusura
di una pressa. I campi personalizzati permettono a un'organizzazione di
aggiungerli da sé — niente codice, nessuna modifica al database — e di
ritrovarli ovunque vada il record: moduli, elenchi, filtri, ricerca, CSV,
report, il namespace, l'ERP, la CLI e MCP.

I campi personalizzati fanno parte del nucleo (`platform` in
[MODULES.md](../reference/MODULES.md)): ogni organizzazione li ha. I campi di
un'entità il cui modulo è spento vengono conservati e semplicemente non
proposti finché il modulo non viene riattivato.

Codice: [`internal/customfields`](../../internal/customfields) (definizioni,
valori, validazione, query degli elenchi, CSV, la sezione di report, modelli
pronti), handler in
[`internal/handlers/custom_fields.go`](../../internal/handlers/custom_fields.go)
e [`articles.go`](../../internal/handlers/articles.go), tabelle in
[`internal/db/custom_fields.go`](../../internal/db/custom_fields.go), route
in [`services/core-api/custom_fields.go`](../../services/core-api/custom_fields.go).
UI: **Impostazioni › Moduli › Campi personalizzati**
(`/settings/modules/custom-fields`), il renderer condiviso in
`services/web-ui/src/components/custom-fields`.

## Tipi di entità

| Entità | Record | Modulo | Stati (per i blocchi) | Scritta dai membri |
|---|---|---|---|---|
| `production_order` | ordini di produzione | `production_orders` | planned, released, running, paused, completed, closed | no |
| `order_operation` | le fasi di un ciclo di lavoro | `production_orders` | pending, ready, running, paused, completed | sì |
| `lot` | lotti | `traceability` | available, quarantine, released, blocked, consumed, scrapped, returned | sì |
| `machine` | le macchine dell'impianto (`assets`) | nucleo | — | no |
| `article` | l'anagrafica articoli (`articles`, nuova) | `production_orders` | — | no |
| `cmms_asset` | cespiti di manutenzione | `cmms` | — | no |
| `work_order` | ordini di lavoro di manutenzione | `cmms` | open … cancelled | sì |
| `downtime_event` | fermi macchina | `downtime` | — | sì |
| `quality_sample` | sottogruppi SPC | `quality` | — | sì |
| `nonconformity` | non conformità ([QUALITY_NC.md](QUALITY_NC.md)) | `quality_nc` | open, investigating, disposition, approved, closed, cancelled | sì |
| `capa` | CAPA ([QUALITY_NC.md](QUALITY_NC.md)) | `quality_nc` | open, analysis, actions, verification, closed, cancelled | no |

`production_order`, `lot`, `machine` e `article` possono essere la
destinazione di un campo **collegamento**.

**Articoli.** Il MES aveva solo codici articolo. `articles` è
un'anagrafica articoli minima — codice (unico per organizzazione), nome,
descrizione, unità, attivo — tutto il resto che un'azienda tiene su un
articolo (cliente, disegno, materiale, durata di conservazione) è un campo
personalizzato. Pagina **Produzione › Articoli** (`/articles`), API
`/api/articles` (modulo `production_orders`), import CSV che crea gli
articoli che non conosce (`code;nome;unità;<fields>`).

## Tipi di campo

| Tipo | Salvato come | Regole |
|---|---|---|
| `text` | stringa (una riga, ≤ 1000) | lunghezza min/max, regex (RE2, valore intero) |
| `long_text` | stringa (≤ 10 000) | lunghezza min/max, regex |
| `number` | numero, arrotondato a `decimals` | unità, decimali (0–6), min, max |
| `integer` | numero intero | min, max |
| `boolean` | true / false | — |
| `date` | `YYYY-MM-DD` | — |
| `datetime` | RFC 3339 in UTC | — |
| `choice` | il valore dell'opzione | opzioni: valore, etichetta (it/en), colore |
| `multi_choice` | elenco di valori di opzione, nell'ordine delle opzioni | opzioni; numero min/max |
| `link` | id di un record di `link_entity` (dell'organizzazione) | — |
| `url` | indirizzo http(s) | — |
| `email` | indirizzo | — |

I valori sono letti in modo tollerante dal testo (un CSV, un ERP, un
modulo): `1.234,5` e `1234.5`, `31/12/2026`, `sì`/`no`, un'opzione per
valore o per etichetta in entrambe le lingue, una scelta multipla come
`a|b`, un collegamento per id o per codice del record. Sono salvati in
un'unica forma canonica.

Ogni campo ha inoltre: **obbligatorio**, **predefinito** (assegnato a un
nuovo record), **aiuto** (it/en), **sezione** (i moduli raggruppano i campi
per sezione), **posizione** (trascinare per riordinare), **visible_roles**
(vuoto: tutti; `["admin"]`: solo amministratori), **editable_roles** e
**locked_states**.

## Chiavi, versioni, cancellazione

- La **chiave** (`commessa`, `data_scadenza`) è il nome sotto cui il valore è
  salvato, nell'API, nel CSV, nelle mappature ERP e in MQTT. Non cambia mai:
  rinominare l'etichetta non tocca mai i dati. Una chiave, una volta usata in
  un'entità, non viene mai assegnata a un altro campo.
- Ogni modifica di una definizione ne incrementa la **versione** ed è
  conservata in `custom_field_definition_versions` (creazione, modifica,
  cancellazione, ripristino), con chi e quando; una modifica fatta su una
  versione più vecchia risponde 409.
- Il **tipo** può cambiare solo finché nessun record ha un valore (409
  altrimenti: creare un nuovo campo).
- **Cancellare** un campo è una cancellazione logica: esce da moduli,
  elenchi, payload, report ed export; i valori restano sui record. La pagina
  delle impostazioni mostra quanti record hanno un valore prima di
  cancellare. **Ripristinare** riporta il campo e i suoi valori. La chiave di
  un campo non può essere riusata finché è cancellato (ripristinarlo
  invece).

## Chi vede e modifica cosa

- Un campo è **visibile** a tutti, o solo agli amministratori. Un utente non
  riceve mai i valori di un campo che non vede — né in un record, un elenco,
  un CSV, un report, né sul namespace (che porta solo i campi visibili a
  tutti).
- **Modificabile**: gli amministratori modificano ogni campo che vedono. Un
  utente (un operatore) modifica un campo che indica `user` in
  `editable_roles`, oppure — quando il campo non ne indica nessuno — i campi
  dei record scritti dai membri (fasi, lotti, ordini di lavoro, fermi,
  campioni). I campi di un ordine, di un articolo, di una macchina o di un
  cespite spettano agli amministratori, salvo che il campo indichi che gli
  operatori possono compilarlo (ad es. un campo compilato dal pannello
  operatore).
- **Bloccato dopo uno stato**: negli stati elencati il valore non cambia più,
  per nessuno (il riferimento al batch record una volta completato l'ordine,
  lo stampo una volta in produzione). Lo stato che conta è quello del record
  prima della scrittura.
- **Obbligatorio** è richiesto a chi crea il record a mano. I record che la
  piattaforma crea da sé — un ordine dall'ERP, un fermo rilevato dalla
  macchina, un campione preso da un tag, un lotto creato strada facendo da un
  collegamento, un ordine di lavoro di un piano di manutenzione — ricevono i
  valori predefiniti e lasciano i campi obbligatori da compilare in seguito.
  Svuotare un campo obbligatorio è rifiutato.
- Reinviare un valore così com'è non fallisce mai (un modulo invia l'intero
  record).

## Dove si trovano i campi

**Memorizzazione.** Una colonna JSONB `custom` su ogni tabella di record
(`production_orders`, `production_order_operations`, `lots`, `assets`,
`articles`, `cmms_assets`, `cmms_work_orders`, `downtime_events`,
`quality_samples`) con un indice GIN (`jsonb_path_ops`). Un trigger mantiene
`custom_field_values`, una copia tipizzata dei valori scalari (`num` per
numeri e collegamenti, `txt` per testi, date, opzioni, booleani; una riga
per opzione di una scelta multipla), indicizzata su
`(org_id, entity, key, num)`, `(org_id, entity, key, txt)` e con un indice
trigram su `txt`. L'applicazione non la scrive mai.

**Un'unica validazione.** Ogni scrittura passa per `customfields.Apply`:
l'API propria dei record (`"custom": {…}` nel corpo di un ordine, un lotto,
una macchina, un articolo, un cespite, un ordine di lavoro, un fermo manuale
o la sua giustificazione, un campione, una fase di un ciclo), la route
generica dei valori, la CLI e MCP (che chiamano l'API), l'import dall'ERP,
l'import CSV e il pannello operatore. I valori rifiutati rispondono 400:

```json
{"error": "custom fields: colore: \"verde\" is not one of the options", "code": "custom_field_invalid",
 "fields": [{"key": "colore", "label": "Colore", "code": "option", "message": "\"verde\" is not one of the options"}]}
```

Codici: `unknown`, `required`, `type`, `min`, `max`, `regex`, `option`,
`link`, `locked`, `read_only`, `too_long`, `too_big` (64 KB per record).

**Moduli.** Il renderer condiviso (`CustomFieldsForm`) disegna i campi di una
finestra di creazione o modifica nelle loro sezioni — il nuovo ordine,
lotto, articolo, cespite, ordine di lavoro, macchina; la giustificazione di
un fermo; il modulo di campionamento — e `CustomFieldsCard` li mostra e li
modifica sulla pagina di un record: il dettaglio dell'ordine, una fase del
ciclo, il lotto selezionato, l'ordine di lavoro (anche sul telefono del
tecnico), un cespite, una macchina, e l'ordine corrente del pannello
operatore (controlli grandi; i campi degli operatori modificabili, gli altri
in sola lettura, un campo bloccato con il suo lucchetto).

**Elenchi.** Ordini, articoli, lotti, cespiti, ordini di lavoro e fermi
offrono i campi come colonne (nascoste finché non vengono scelte in
**Colonne**), un menu **Filtri campi** (una scelta, sì/no, un testo
contenuto, limiti di un numero o di una data, un collegamento) e
l'ordinamento dall'intestazione di una colonna. Filtri e ordinamento si
applicano sul server, su tutti i record:

```
GET /api/production-orders?cf.colore=rosso|blu&cf.peso.min=10&cf.consegna.max=2026-12-31&sort=-cf.peso&q=ferrari
```

`cf.<key>=v` (uno tra, `|`; un testo contiene v), `cf.<key>.min=`,
`cf.<key>.max=`, `cf.<key>.has=1|0`; `sort=cf.<key>` (`-` decrescente). La
ricerca testuale dell'elenco (`q`) cerca anche nei campi di testo e di
scelta.

**CSV.** `GET /api/custom-fields/export/:entity` (si applicano i filtri
dell'elenco; `;` e un BOM per Excel; etichette nella lingua richiesta;
numeri e date all'italiana) e `POST /api/custom-fields/import/:entity` (una
colonna `id` o il codice del record — `code`/`codice`, `name`/`nome`,
`number`/`numero` — poi una colonna per campo, per chiave o etichetta in
entrambe le lingue; una cella vuota cancella un valore; ogni riga verificata
e scritta per conto proprio e riportata nell'esito). Pulsanti **Esporta
CSV** / **Importa CSV** sugli elenchi.

**Report.** Un tipo di sezione `custom_records` (*Elenco con campi
personalizzati*): i record di un'entità nel periodo, i campi scelti come
colonne, filtrati per campi (`params`: `entity`, `columns`, `filters` come la
query dell'elenco senza `cf.`, `sort`, `limit`, `all_time`). La sezione
`mes_orders` accetta `custom_columns` e `custom_filters`. Si possono indicare
solo campi visibili a tutti; altrimenti il modello è rifiutato. I numeri
mantengono il loro valore per Excel.

**Namespace.** `…/{machine}/_order` e gli eventi `…/_events/order` portano
i campi dell'ordine visibili a tutti sotto `custom`, e quelli di una fase
sotto `operation.custom`; `…/_events/workorder` quelli dell'ordine di
lavoro. Una modifica dei valori di un ordine ripubblica `…/_order`.

**ERP.** Una mappatura indica i campi personalizzati come `custom.<key>` in
`orders`, `operations` (ogni fase di un ciclo importato), `confirmations` e
`operation_confirmations`; una colonna CSV intestata `custom.<key>` viene
letta anche senza mappatura. `GET /api/erp/fields` elenca i campi
dell'organizzazione per ordini e fasi (`custom_orders`,
`custom_operations`); la pagina del connettore li mostra accanto a quelli
standard. I valori dell'ERP sono letti in modo tollerante (numeri e date
all'italiana, un'opzione per etichetta) e verificati; un record con un
valore errato viene segnalato e non importato. SAP OData funziona allo
stesso modo (una mappatura verso una proprietà OData).

**CLI e MCP.**

```bash
openedge custom-fields entities | list <entity> [--deleted]
openedge custom-fields create production_order --key colore --label Colore --type choice --options "rosso:Rosso:#dc2626,blu:Blu"
openedge custom-fields update <id> --label "Colore finitura" | delete <id> [--yes] | restore <id>
openedge custom-fields presets [apply plastics]
openedge custom-fields get production_order 42
openedge custom-fields set production_order 42 commessa=C-118 colore=rosso note=   # key= clears; JSON values accepted
openedge custom-fields export production_order > ordini.csv
openedge custom-fields import production_order ordini.csv
openedge articles list [--filter cliente=Brembo] | create --code ART-42 --set cliente=Brembo
openedge mes orders create … --set commessa=C-118 ; openedge mes orders list --filter colore=rosso --sort -peso
```

Strumenti MCP: `list_custom_fields`, `create_custom_field`,
`delete_custom_field`, `list_custom_field_presets`,
`apply_custom_field_preset`, `get_custom_values`, `set_custom_values`,
`list_articles`, `create_article`; `create_production_order` accetta
`custom`, `list_production_orders` accetta `filters` e `sort`.

## Pagina delle impostazioni

**Impostazioni › Moduli › Campi personalizzati** (amministratori): i tipi di
entità a sinistra con il loro numero di campi (un modulo spento lo segnala),
i campi di quello scelto nel loro ordine — trascinare (o usare le frecce) per
riordinare; ciascuno con tipo, chiave, record con un valore, chi lo vede, gli
stati che lo bloccano. **Nuovo campo** / modifica apre l'editor: etichetta in
italiano e in inglese, la chiave proposta dall'etichetta (fissa una volta
creata), tipo, le regole del tipo, l'elenco delle opzioni (etichetta it/en,
colore, ordine, incolla un elenco; un'opzione in uso non può essere
rimossa), obbligatorio, predefinito, aiuto, sezione, chi lo vede e lo
modifica, gli stati che lo bloccano, le versioni — e a destra
un'**anteprima dal vivo** del campo come apparirà, da amministratore o da
operatore, con le sue regole in funzione. La cancellazione chiede conferma
indicando il numero di record che mantengono il loro valore; i campi
cancellati sono elencati con **Ripristina**. Un'entità vuota spiega a cosa
servono i campi, con esempi.

**Modelli pronti** aggiunge un insieme di partenza con un clic (mai da sé, e
mai sopra un campo che l'organizzazione già ha): `general` (Commessa,
Cliente, Priorità; Cliente sull'articolo), `food` (scadenza del lotto, i 14
allergeni, temperatura di conservazione; durata di conservazione),
`automotive` (codice articolo del cliente, revisione del disegno, livello
PPAP), `plastics` (stampo, cavità, materiale, colore; la forza di chiusura
della pressa), `pharma` (riferimento al batch record bloccato una volta
completato, date di scadenza e di riesame).

## API

| Metodo | Percorso | Chi |
|---|---|---|
| GET | `/api/custom-fields/entities` | membri |
| GET | `/api/custom-fields/definitions?entity=&deleted=1` | membri (i campi che vedono), admin (tutti, utilizzo, cancellati) |
| POST | `/api/custom-fields/definitions` | admin |
| GET, PUT, DELETE | `/api/custom-fields/definitions/:id` (PUT accetta `expect_version`) | membri, admin, admin |
| POST | `/api/custom-fields/definitions/:id/restore` | admin |
| GET | `/api/custom-fields/definitions/:id/usage`, `/history` | admin |
| PUT | `/api/custom-fields/order` `{"entity","ids"}` | admin |
| GET, POST | `/api/custom-fields/presets`, `/presets/:key` | admin |
| GET | `/api/custom-fields/lookup?entity=&q=&ids=` | membri |
| GET, PUT | `/api/custom-fields/values/:entity/:id` `{"custom":{…}}` | membri (si applicano i ruoli di ciascun campo) |
| GET | `/api/custom-fields/export/:entity?lang=&cf.…` | il permesso di export |
| POST | `/api/custom-fields/import/:entity` | admin |
| GET, POST, PUT, DELETE | `/api/articles[/:id]?q=&cf.…&sort=` | membri, admin |

Ogni scrittura è registrata nell'audit
(`custom_fields.create|update|delete|restore|reorder|preset`,
`custom_fields.values.set`, `custom_fields.import|export`, `article.*`).

## Prestazioni

Gli elenchi restano veloci con 100.000 ordini di un'organizzazione (e 20.000
di un'altra), 20 campi personalizzati ciascuno (5 scelte, 5 numeri, 4 testi,
2 date, 2 booleani, un intero, una scelta multipla), l'elenco così come lo
richiede la pagina degli ordini (LIMIT 200), PostgreSQL 16, 4 vCPU, cache
calda (`internal/customfields/load_test.go`, eseguito a mano con
`OPENEDGE_CF_LOAD=1`):

| Query | Righe | Mediana | Più lenta |
|---|---:|---:|---:|
| nessun filtro (la pagina all'apertura) | 200 | 27,9 ms | 28,9 ms |
| scelta = rosso | 200 | 27,8 ms | 29,1 ms |
| scelta = rosso \| blu e un booleano | 200 | 20,0 ms | 26,9 ms |
| numero tra 100 e 120 | 200 | 50,3 ms | 58,2 ms |
| data a marzo | 200 | 65,0 ms | 68,6 ms |
| testo contiene 'DIS-1234' | 33 | 3,5 ms | 3,8 ms |
| ricerca 'cliente 1234' | 50 | 27,3 ms | 28,5 ms |
| ordinamento per numero | 200 | 45,3 ms | 46,2 ms |
| ordinamento per numero, decrescente | 200 | 43,4 ms | 50,2 ms |
| ordinamento per testo | 200 | 39,3 ms | 43,6 ms |
| ordinamento per scelta | 200 | 47,9 ms | 50,0 ms |
| filtro su scelta + ordinamento per numero | 200 | 44,0 ms | 44,4 ms |
| scelta multipla contiene | 200 | 35,1 ms | 45,7 ms |

Scrivere i 100.000 ordini con i loro 20 campi ha richiesto 22,5 s (≈ 4.400
ordini/s, trigger compreso): 2,44 milioni di valori tipizzati; la tabella
degli ordini occupa 95 MB, i valori tipizzati con i loro indici 340 MB.

**Strategia degli indici.** L'uguaglianza su una scelta, un numero, un
collegamento, un booleano o una data è un contenimento JSONB
(`custom @> '{"colore":"rosso"}'`) risolto dall'indice GIN della tabella dei
record; limiti, "contiene" su un testo, "ha un valore" e la ricerca leggono
`custom_field_values` tramite i suoi indici B-tree
(`(org_id, entity, key, num|txt)`) e il suo indice trigram, e tornano come
`id IN (…)`. L'ordinamento legge il valore dal JSONB del record (le righe
dell'organizzazione sono lette una volta, si tengono le prime 200). Ogni
indice inizia con l'organizzazione, così i dati di un tenant non rallentano
mai gli elenchi di un altro. `internal/customfields/db_test.go` verifica con
`EXPLAIN` che ogni tipo di filtro sia risolvibile dal suo indice. Senza
`pg_trgm` (l'immagine TimescaleDB e i pacchetti PostgreSQL lo includono;
crearlo richiede il diritto `CREATE` sul database) la ricerca funziona
comunque, leggendo i valori dell'organizzazione: l'aggiornamento del database
lo segnala come avviso, non come errore.

## Test

- `internal/customfields`: la conversione e il rifiuto di ogni tipo,
  obbligatori e predefiniti, regex, min/max, ruoli (visibile, modificabile,
  le entità dei membri), blocchi dopo uno stato, i valori dei campi
  cancellati conservati, la clausola dell'elenco, modelli pronti,
  formattazione CSV; su Postgres (`OPENEDGE_TEST_DSN`): il ciclo di vita
  delle definizioni (versioni, rinomina, tipo fissato con valori,
  cancellazione logica e ripristino con i valori, storico, riordino), la
  copia tipizzata del trigger, organizzazioni tenute separate (definizioni,
  valori, collegamenti, la copia tipizzata, un modulo spento), risultati di
  filtri, ordinamento e ricerca, gli indici nei piani di esecuzione, export
  e import CSV riga per riga, modelli pronti; il test di carico.
- `internal/mes`: campi obbligatori, predefiniti e bloccati di un ordine, un
  utente a cui è rifiutato un campo degli amministratori, la mappatura CSV
  dell'ERP dai campi di ordine e ciclo ai campi personalizzati (e una
  colonna `custom.<key>`), il consuntivo che ne riporta uno, filtro, ricerca
  e ordinamento dell'elenco, lotti (obbligatori a mano, non strada facendo),
  un'altra organizzazione.
- web UI (vitest): le regole lato client (formato, ruoli, controlli, ciò che
  un modulo invia), il renderer (ogni tipo, errori, campi in sola lettura e
  bloccati, valori con colori e collegamenti), la pagina delle impostazioni
  (elenco, stato vuoto, editor con chiave dall'etichetta, opzioni e anteprima
  dal vivo, cancellazione con utilizzo).
- `test/acceptance/customfields.sh`: campi definiti tramite l'API; ordini
  creati tramite l'API e tramite il CSV dell'ERP con colonne mappate; errori
  di validazione; la vista e i diritti dell'operatore; filtri, ordinamento e
  ricerca; il payload del namespace; un campo bloccato; il consuntivo ERP;
  export e import CSV; un report PDF con colonne personalizzate; CLI e MCP;
  cancellazione e ripristino; un'altra organizzazione che non vede nulla di
  tutto ciò.

## Limiti

- Al massimo 100 campi attivi per tipo di entità, 200 opzioni per scelta,
  64 KB di valori per record.
- Gli elenchi restituiscono al massimo la loro dimensione di pagina (200
  ordini per impostazione predefinita) dopo i filtri e l'ordinamento del
  server; l'export CSV prende fino a 100.000 record.
- Un collegamento punta a ordini, lotti, macchine e articoli
  dell'organizzazione.
- I valori non sono storicizzati a ogni modifica; l'audit trail registra chi
  ha modificato quali campi di quale record.
