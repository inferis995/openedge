# Giornale di turno

Il registro elettronico di turno (giornale di centrale, quaderno di reparto):
gli operatori annotano quello che succede nel turno, la piattaforma aggiunge da
sola gli eventi che contano, e a fine turno chi esce scrive la **consegna**
che chi entra **prende in visione**. Le voci non si modificano e non si
cancellano: una correzione è una nuova voce collegata a quella che corregge.

Modulo `shift_log` del pacchetto **Produzione** (`internal/modules`), attivo
per ogni organizzazione salvo che un amministratore globale lo spenga. Usa i
turni definiti in **Produzione → Turni** quando ci sono; senza turni le voci
sono raggruppate per giorno.

- Codice: `internal/shiftlog` (voci, catena di hash, voci automatiche, report),
  `internal/handlers/shiftlog.go` (API), `services/core-api/shiftlog_soe.go`
  (rotte e voci automatiche), `internal/db/shiftlog_soe.go` (tabelle).
- UI: **Produzione → Giornale di turno** (`/shift-log`).
- CLI: `openedge shift-log …`; strumenti MCP più sotto.

## Le voci

Ogni voce ha un **tipo**, una **categoria**, un testo, il sito (facoltativo),
il turno in cui è stata scritta (calcolato dall'ora e dai turni
dell'organizzazione, sul fuso del sito), l'autore e da dove è stata scritta
(`via`: `web`, `mcp`, `api`, `system`).

| Tipo | Chi la scrive | Cosa è |
|---|---|---|
| `note` | un operatore | un'annotazione |
| `auto` | la piattaforma | un evento seguito automaticamente (sotto) |
| `handover` | l'operatore che esce | la consegna turno, con i **punti aperti** |
| `correction` | un operatore | la rettifica di una voce (`ref_id`) |
| `ack` | l'operatore che entra | la presa visione di una consegna (`ref_id`) |

Categorie: `manutenzione`, `allarme`, `evento`, `consegna`, `sicurezza`,
`nota`. Una voce può collegarsi (`links`) a tag, allarmi, macchine
(`equipment`, la tabella `assets`), ordini di lavoro CMMS (`work_order`) e non
conformità (`nc`), al massimo 20, sempre dell'organizzazione (altrimenti
`400`). Gli allegati non ci sono: il meccanismo di allegati della piattaforma
è quello delle non conformità, e non è stato riusato.

Scrivono le voci gli utenti con ruolo `user` e gli amministratori; un
`assessor` legge soltanto.

## Solo in aggiunta e verificabile

- **Nessuna modifica.** Un trigger rifiuta `UPDATE`, `DELETE` e `TRUNCATE`
  su `shift_log_entries` (anche da una connessione diretta al database,
  salvo un proprietario del database che disattivi il trigger). Non ci sono
  rotte per modificare o cancellare.
- **Rettifiche.** `POST /api/shift-log/entries {"kind":"correction","ref_id":12,…}`
  è una nuova voce; la voce rettificata la elenca in `corrected_by` e la
  vista di dettaglio (`GET /entries/:id`) mostra il filo intero. Una presa
  visione non si rettifica.
- **Catena di hash.** Ogni voce ha il numero progressivo della sua
  organizzazione (`seq`), l'hash della voce precedente (`prev_hash`, la prima
  ha l'hash di genesi) e il proprio, `sha256(prev_hash || forma canonica)`.
  La forma canonica è quella del registro di audit (righe `nome=lunghezza:valore`,
  formato `openedge-shiftlog-v1`), calcolata in Go su tutti i campi scritti
  (tipo, categoria, sito, turno, testo, collegamenti, punti aperti, `ref_id`,
  origine, autore, `via`, ora dell'evento e di scrittura al microsecondo).
  Le scritture di una stessa organizzazione sono serializzate (lock di
  transazione), quindi la catena non ha rami.
- **Verifica.** `GET /api/shift-log/verify` (amministratori, `openedge
  shift-log verify`, pulsante **Verifica l'integrità**) ricalcola ogni hash e ogni
  collegamento e indica la prima voce rotta: `hash_mismatch` (una voce
  cambiata), `link_mismatch` o `sequence_gap` (una voce tolta o inserita).
  Usa il vocabolario del verificatore del registro di audit
  (`internal/compliance/chain`).
- **Ancorata all'audit.** Ogni voce scritta da una persona o dall'agente va
  anche nel registro di audit (`shiftlog.note`, `shiftlog.handover`,
  `shiftlog.correction`, `shiftlog.ack`) con il suo `seq` e il suo hash: con il
  pacchetto Compliance quell'hash entra nella catena di audit e nelle sue
  ancore firmate, quindi riscrivere l'intero giornale (catena compresa) non
  basta a nasconderlo. Le voci automatiche derivano da record già nell'audit
  o negli allarmi.

## Consegna turno

1. A fine turno chi esce scrive la consegna (**Consegna turno**, oppure
   `openedge shift-log handover --text … --item … --item …`): un testo e i
   **punti aperti** da passare (uno per riga, al massimo 30). La pagina
   propone i punti aperti dell'ultima consegna, da confermare o togliere.
2. La consegna resta **in attesa di presa visione** (`GET /current`,
   `GET /entries?pending=true`), in evidenza in cima alla pagina.
3. Chi entra la **prende in visione** (`POST /entries/:id/ack {"comment":…}`):
   una nuova voce `ack` con il suo nome e l'ora; la consegna mostra chi e
   quando. Una consegna si prende in visione una volta sola (`409`).

Regole della presa visione:

- **non la fa chi ha scritto la consegna** (`409`, `code: self_acknowledgement`);
- **la fa una persona dalla propria sessione** (interfaccia web o CLI): il
  server MCP, una chiave API o un token delegato via OAuth ricevono `403`
  (`code: not_interactive`). Un agente non prende mai in visione una
  consegna al posto di qualcuno, e il server MCP non offre lo strumento.

## Voci automatiche

Il giornale non è chiamato da nessuno: **segue** quello che la piattaforma
registra comunque, sul server attivo (in alta affidabilità), ogni 10 secondi.

| Impostazione | Da dove | Cosa |
|---|---|---|
| `auto_alarm_ack` | `alarm_events.ack_time` | allarme riconosciuto (da qualsiasi schermata o API), con chi e il commento |
| `auto_critical` | `alarm_events` | allarme con gravità `critical` |
| `auto_interlocks` | `alarm_events` di tipo `interlock`, audit `interlock.bypass`, `interlock.bypass_end`, `interlock.reset` | scatti, bypass e reset degli interblocchi ([SEQUENCES.md](SEQUENCES.md)) |
| `auto_writes` | audit `tag.write` con un utente, `recipe.load` | scritture manuali di una persona (non quelle di regole, sequenze, programmi) e ricette caricate |
| `auto_sequences` | audit `sequence.start`, `sequence.abort` | sequenze avviate e interrotte |
| `auto_schedules` | audit `automation.schedule.override`, `…override_cancel`, `automation.scene.activate/deactivate`, `bacnet.schedule.write` | forzature dei programmi orari, scenari ([AUTOMATION.md](AUTOMATION.md)) |

Tutte attive per impostazione predefinita; le cambia un amministratore
(**Voci automatiche** nella pagina, `PUT /api/shift-log/settings`). Il punto
a cui il giornale è arrivato (numero di catena dell'audit, ora degli allarmi)
è salvato per organizzazione: un riavvio riprende da lì, un'organizzazione che
accende il modulo parte da quel momento senza riempire il passato. Ogni voce
automatica nomina il suo evento (`source`, per esempio `alarm:812:ack`,
`audit:5531`) e un indice unico impedisce di scriverla due volte, anche con due
server.

## API

| Metodo | Percorso | Chi |
|---|---|---|
| `GET` | `/api/shift-log/entries?from&to&site_id&shift_id&category&kind&q&pending&limit&order` | tutti |
| `POST` | `/api/shift-log/entries` (`note`, `correction`, `handover`) | operatori |
| `GET` | `/api/shift-log/entries/:id` (voce, rettifiche, presa visione) | tutti |
| `POST` | `/api/shift-log/entries/:id/ack` | operatori, sessione personale |
| `GET` | `/api/shift-log/current?site_id` (turno in corso, consegne in attesa, ultima consegna) | tutti |
| `GET` | `/api/shift-log/export.csv`, `/export.pdf` (stessi filtri, dalla più vecchia) | tutti |
| `GET` | `/api/shift-log/verify` | amministratori |
| `GET`/`PUT` | `/api/shift-log/settings` | tutti / amministratori |

`from` e `to` accettano RFC 3339 o un giorno (`YYYY-MM-DD`, sul fuso del sito
o dell'organizzazione; `to` come giorno vale fino alla sua fine). Senza `from`
l'elenco copre le ultime 24 ore. `q` cerca nel testo e nei punti aperti.

## Esportazioni e report

- **CSV**: una riga per voce con `seq`, ora dell'evento e di scrittura, sito,
  turno, tipo, categoria, testo, punti aperti, `ref_id`, presa visione,
  collegamenti, autore, `via` e **hash**: l'export si può confrontare con il
  giornale.
- **PDF**: la tabella delle voci, orizzontale, con il motore dei report.
- **Sezione di report `shift_log`**: nei modelli di report
  ([REPORTS.md](REPORTS.md)) le voci del periodo del report; `params`
  facoltativi `{"category": "sicurezza", "site_id": 2, "no_auto": true}`.

## CLI e MCP

```bash
openedge shift-log list --from 2026-12-12 --site 1 --category manutenzione
openedge shift-log add --category manutenzione --text "Sostituito filtro P2" --link tag:12 --link work_order:4
openedge shift-log correct 57 --text "Era la pompa P3"
openedge shift-log handover --site 1 --text "Turno regolare" --item "Verificare P3"
openedge shift-log ack 61 --comment "Preso in carico"
openedge shift-log verify
openedge shift-log export --from 2026-12-01 --to 2026-12-31 --format pdf -o dicembre.pdf
```

Strumenti MCP: `list_shift_log`, `get_shift_log_entry`, `add_shift_log_entry`
(una nota o una rettifica, marcata `via: mcp` e mostrata come «scritta
dall'agente»). L'agente **non** scrive consegne e **non** ne prende visione.
