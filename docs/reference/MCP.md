# Server MCP

Lo stesso eseguibile parla il [Model Context Protocol](https://modelcontextprotocol.io),
così Claude Code, o qualsiasi client MCP, può leggere i dati dell'impianto e
agire su di essi. **361 tool**, uno per operazione, che per default l'agente
raggiunge con due soli tool ([code mode](#due-modalità-tool-e-code-mode)), e che coprono: tag e
gateway ([sotto](#tag-e-gateway)), storico
(letture, medie e statistiche pesate nel tempo, file, note, impostazioni di
salvataggio) e viste salvate del trend, allarmi
(console per stato, conferma, shelving, KPI, reperibilità), siti,
aree, sinottici e widget HTML, modelli di equipment (il sinottico di un'unità
disegnato dai suoi punti), flotta, LoRaWAN, BACnet (scansione, importazione,
allarmi, comandi, calendari e schedule, trend log), KNX (importazione ETS, bus
monitor), M-Bus (scansione e importazione dei contatori), SNMP (walk,
importazione, trap), EtherNet/IP (caricamento ed importazione dell'elenco
tag), wireless M-Bus (contatori, chiavi, importazione), IEC 104 e DNP3
(interrogazione, punti, importazione), il pacchetto Utility (siti remoti,
distretti idrici e portata notturna, prestazioni fotovoltaiche, SunSpec),
diagnostica guasti HVAC, programmi orari e scenari (valore in vigore,
forzature, attivazione, calendari, registro), le risorse prenotate (prenotazioni,
stato e piano di ogni risorsa, forzatura a mano, servizi addebitati, risparmio, KPI), ordini di lavoro e KPI di manutenzione, OEE e perdite,
ordini di produzione, piani di produzione (calcolo, lettura, spostamento,
pubblicazione, stato live), fermi, SPC e tracciabilità dei lotti, non
conformità e CAPA, assessment di sicurezza OT (NIS2, IEC 62443: framework,
risposte in blocco, punteggi e carenze, rapporti, azioni di rientro; il server
MCP non li firma mai), incidenti NIS2 (registrazione, scadenze, bozze delle
notifiche, risposte sulla significatività, azioni, KPI; il server MCP non
registra mai un invio né decide la significatività), i registri NIS2
(adempimenti, documenti, fornitori, formazione, servizi), lo stato del server
(autocontrollo, backup, schema del database, notifiche; una copia si può far
partire, il ripristino resta a una persona), destinazioni SIEM e il
loro stato, l'inventario degli asset OT (sincronizzazione, importazioni CSV e
Zeek, advisory CSAF, vulnerabilità da confermare, azioni di rientro, zone,
condotti e conformità, la fase di identificazione), l'IDS passivo
(rilevamenti da confermare o da accettare come comportamento atteso, la
baseline) e la valutazione del rischio OT (rischi per zona e condotto,
minacce, mappa di calore e SL-T suggerito, azioni di trattamento; il server
MCP non accetta mai un rischio), i tempi di lavoro degli operatori, i batch
ISA-88 (ricette master e loro versioni, batch, comandi, conferme di fase,
materiali, deviazioni, il batch record), previsioni e macchine, le domande
sulle settimane avanti e cosa è in arrivo, turni e
manutenzione, report programmati, energia (contatori e bilancio, EnPI e
baseline, previsione dei picchi, CO₂, tariffe), il pacchetto Compliance
(verifica della catena di audit, audit trail, firme e azioni che ne
richiedono una, stato e deviazioni HACCP, conservazione, integrità dello
storico, revisioni degli accessi; in sola lettura: il server MCP non firma
mai), tag calcolati e regole, interblocchi e sequenze (lettura, avvio e
interruzione di una sequenza; il server MCP non fa mai reset né bypass di un
interblocco), l'ingegneria massiva (modelli di punti, anteprime di
istanziazione, di import EDE e di griglie Haystack, rinomina in blocco, la
vista Project Haystack con filtri; solo letture e anteprime: il server MCP non
applica mai un piano), il giornale di turno (lettura, note e rettifiche, marcate come
scritte dall'agente; il server MCP non scrive mai una consegna turno né ne
prende visione), la sequenza eventi (sola lettura), i server BACnet e OPC UA
di OpenEdge (stato, impostazioni e punti esposti, in sola lettura: accenderli
e permettere le scritture resta a un amministratore), l'addebito dei consumi agli
inquilini (inquilini, rendiconti e anteprima del calcolo; il server MCP non
emette mai un rendiconto né una nota), l'occupazione degli spazi e il loro
utilizzo, i sistemi speciali (cruscotto ed eventi; nessun comando alle
centrali), il catalogo dei moduli e
gli endpoint AI-Ops.

**Locale: stdio.** Il client avvia il processo e comunica attraverso il suo
standard input e output. In Claude Code:

```bash
claude mcp add openedge -- openedge mcp
```

Un messaggio JSON per riga, come vuole il trasporto stdio di MCP. In entrata
è accettata anche l'intestazione `Content-Length`.

## Due modalità: tool e code mode

Con `--mode` (o `OPENEDGE_MCP_MODE`) si sceglie cosa vede l'agente.

| Modalità | Tool offerti | Peso di `tools/list` |
|---|---|---|
| `code` (predefinita) | `search` ed `execute` | circa 2,6 KB, 650 token |
| `tools` | un tool per operazione, 361 tool | circa 250 KB, 62.000 token |
| `all` | entrambi | la somma |

**Code mode** segue l'approccio descritto da
[Cloudflare](https://blog.cloudflare.com/code-mode-mcp/) e da
[Anthropic](https://www.anthropic.com/engineering/code-execution-with-mcp):
invece di caricare tutte le definizioni, l'agente le cerca quando gli servono
e scrive un piccolo programma che le chiama.

- `search` trova le operazioni del catalogo: per parole chiave (`query`), per
  nome (`names`, con la definizione completa) o con JavaScript eseguito sul
  catalogo (`code`).
- `execute` esegue JavaScript in cui `openedge.call(nome, argomenti)` chiama
  un'operazione e restituisce il suo JSON. Filtri, unioni e conteggi avvengono
  sul server: all'agente torna solo il risultato dello script.

```js
// Tag degli allarmi critici attivi, senza passare l'elenco intero al modello
const a = openedge.call('list_active_alarms', {});
a.filter(x => x.severity === 'critical').map(x => x.tag_name)
```

Lo script gira in [goja](https://github.com/dop251/goja), un interprete
JavaScript dentro il processo: niente file, rete, `require` o timer. L'unica
uscita è `openedge.call`, che passa dallo stesso percorso dei tool classici,
con il token e l'organizzazione del chiamante: valgono tutti i controlli di
core-api, scope compresi, e l'agente continua a non poter firmare. Al massimo
100 chiamate e 60 secondi per esecuzione.

**`execute` è in sola lettura per default.** Dentro uno script il client non
vede le singole chiamate e non può farle confermare all'utente, quindi ogni
operazione che non è di sola lettura viene rifiutata prima di arrivare alle
API. Per permettere le scritture su un'installazione:

```bash
openedge mcp --code-allow-writes
```

In quel caso `execute` si annuncia come distruttivo e il client chiede
conferma per ogni esecuzione.

Per avere un tool per operazione (per esempio con un client che non esegue
bene gli script): `openedge mcp --mode tools`.

## Tag e gateway

| Tool | |
|---|---|
| `list_tags`, `get_tag` | cercare i tag; uno con le sue impostazioni e il valore, e a richiesta chi lo usa, le revisioni, gli allarmi |
| `get_tag_values` | valori correnti con unità, qualità e motivo, ora ed età; `not_good` dà solo quelli da guardare |
| `write_tag_value` | scrive e aspetta il dispositivo: la risposta dice se il valore è stato riletto, se manca la conferma o perché è stato rifiutato |
| `force_tag_value` | un valore al posto di quello letto, con un motivo e una scadenza; `lift` lo toglie |
| `create_tag`, `update_tags`, `restore_tag_revision`, `set_tag_alarms` | un tag; le stesse impostazioni su molti, tutti o nessuno; il ritorno a una revisione; gli allarmi |
| `get_tag_sheet`, `import_tags` | molti tag con un foglio: prima l'anteprima riga per riga, poi `apply` |
| `delete_tags` | cancella uno o più tag; lascia quelli in uso e dice da chi, finché `force` non è vero, e quelli sotto un blocco legale |
| `list_gateways`, `get_gateway`, `test_gateway` | lo stato, le impostazioni con la diagnostica del driver, la prova della connessione |
| `create_gateway`, `update_gateway`, `copy_gateway`, `delete_gateway` | della connessione si dà solo quello che cambia; la copia porta con sé tag e allarmi |
| `browse_opcua_nodes`, `get_opcua_certificate`, `list_lorawan_devices`, `import_lorawan_tags`, `send_lorawan_downlink` | quello che è proprio di OPC UA e LoRaWAN |

Un tag si indica per numero, nome o percorso. Gli schemi portano i campi, i
valori ammessi e i limiti di ogni impostazione.
Scrivere, forzare, cancellare e mandare un downlink sono annunciati come
distruttivi: il client chiede conferma.

## Risposte dei tool

- JSON compatto, senza indentazione (circa un terzo di byte in meno).
- Oltre 100.000 byte (`--max-output` o `OPENEDGE_MCP_MAX_OUTPUT`) la risposta
  viene accorciata e **resta JSON valido**: gli elenchi più lunghi perdono
  elementi interi in fondo, e la risposta diventa `{"truncated": {"note":
  "…", "cut": [{"list": "$.series[0].rows", "shown": 1200, "of": 5000}]},
  "result": …}`. Chi legge sa che cosa manca e quanto.
- Le stesse parole ovunque: la qualità è `good`, `uncertain`, `bad`; gli
  orari di valori e storico sono ISO 8601 con il fuso dell'impianto
  (`2026-12-24T08:30:00+01:00`); un valore che non è noto è `null`, mai 0.
- Un errore (API che rifiuta, argomento sbagliato) ha `isError: true` e la
  risposta delle API, così il modello lo riconosce e si corregge. Gli
  strumenti dello storico e del trend rifiutano anche un argomento che non
  hanno, e dicono quali hanno.
- Il significato di `org_id`, comune a tutti i tool di un'organizzazione, è
  spiegato una volta nelle `instructions` del server invece che in ogni tool.

## Storico e trend

| Tool | |
|---|---|
| `query_history` | letture (`mode: "raw"`) o valori a intervalli di uno o più tag; senza `interval` sceglie da sé che cosa serve per vedere l'andamento |
| `analyze_history` | statistiche del periodo, tempo in ogni stato e oltre le soglie, correlazioni |
| `export_history` | un CSV piccolo come testo, o il comando e l'indirizzo per scaricare quello grande |
| `get_history_range` | prima e ultima lettura di ogni tag |
| `list_history_events` | connessioni e disconnessioni dei gateway |
| `get_storage_settings`, `set_storage_settings` | come viene salvato ogni tag e quante letture fa al giorno; la modifica richiede un amministratore |
| `set_history_max_interval` | ogni quanto si salva un valore che non cambia, per tutta l'installazione; richiede un amministratore globale |
| `list_trend_notes`, `save_trend_note`, `delete_trend_note` | note sul trend |
| `list_trend_views`, `get_trend_view`, `save_trend_view`, `delete_trend_view` | viste salvate; `save_trend_view` con `view` cambia il nome di una che c'è |
| `get_trend_data` | i valori delle penne di una vista nel suo periodo |

I tag si indicano per numero, nome o percorso. Una domanda ha una risposta di
dimensione limitata: 100 righe predefinite, 500 per letture e intervalli, al
massimo 5000 (`max_rows`); quando ce ne sono altre la risposta dice da dove
ripartire o quale intervallo usare.

```js
// Ore sopra 70 °C e percentuale di tempo con dati, per ogni temperatura
const t = openedge.call('get_storage_settings', {search: 'temp'}).tags;
openedge.call('analyze_history', {tags: t.map(x => x.tag_id), start: 'yesterday', end: 'today', above: [70]})
```

Come si calcola e che cosa è un buco: [HISTORIAN.md](../modules/HISTORIAN.md).

## Versioni del protocollo

Il server parla le revisioni dalla `2024-11-05` alla `2026-07-28`. Per la
`2026-07-28`, che è senza stato, risponde a `server/discover`, mette
`resultType` in ogni risultato e `ttlMs` / `cacheScope` sugli elenchi di tool
e prompt. Offre cinque prompt guidati.

## Server remoto (Streamable HTTP)

Per un client che non è sulla stessa macchina:

```bash
openedge mcp --http 127.0.0.1:9090 \
  --auth-server https://your-openedge.com \
  --public-url https://mcp.example.com \
  --allow-origin https://claude.ai
```

Ogni richiesta porta il proprio bearer token ed è eseguita come **quel**
chiamante: l'identità è per richiesta, mai per processo, quindi un server può
servire più utenti senza che nessuno erediti gli accessi di un altro.

L'autenticazione è OAuth 2.1 verso core-api: discovery RFC 8414 su
`/.well-known/oauth-authorization-server`, registrazione dinamica dei client
RFC 7591, PKCE (S256) obbligatorio, rotazione dei refresh token, e il riuso di
un token già ruotato revoca l'intera famiglia. Due scope:

| Scope | Concede |
|---|---|
| `openedge:read` | tutto ciò che si legge: valori, storico, statistiche, esportazioni, allarmi, report, configurazione. Anche le domande che passano da una `POST` senza salvare niente: storico, analisi ed esportazioni, la prova di un'espressione o di una regola, le anteprime dell'ingegneria massiva e dei rendiconti degli inquilini, il link di un report, la verifica di una prova di integrità, la prova della connessione di un gateway, i nodi di un server OPC UA |
| `openedge:write` | scrittura dei valori dei tag, conferma degli allarmi, creazione, modifica ed eliminazione di oggetti. Lo chiedono anche `verify_audit_chain`, che annota la verifica nell'audit trail, e `list_bacnet_schedules` con `refresh`, che interroga di nuovo il controllore |

Un token senza `openedge:write` riceve `403 insufficient_scope` su qualsiasi
richiesta che modifica dati: il controllo è nel middleware delle API (le `POST`
che leggono soltanto sono un elenco chiuso, `readingPosts` in
`internal/middleware/auth.go`), non nelle descrizioni dei tool, quindi regge
comunque venga istruito il modello.
Lo stesso vale per un account
[limitato ad alcuni siti o aree](../getting-started/ROLES_AND_ONBOARDING.md#account-limitati-ad-alcuni-siti-o-aree):
l'agente che lavora con quell'account vede e comanda solo la sua parte
dell'impianto.

`--allow-origin` è vuoto per default e **qualsiasi** Origin del browser viene
rifiutato finché non se ne indica uno. È voluto: un server MCP su localhost
senza controllo dell'Origin può essere pilotato da qualsiasi pagina l'utente
abbia aperta.
