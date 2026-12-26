# Sistemi speciali

Modulo `special_systems`, pacchetto **Edifici/BMS**. Supervisione in un solo
modello normalizzato dei sistemi speciali di un edificio:

| Tipo | Sistema |
|---|---|
| `fire` | rivelazione incendi |
| `intrusion` | antintrusione |
| `access` | controllo accessi |
| `cctv` | TVCC / VMS |
| `elevator` | ascensori |
| `emergency_lighting` | illuminazione di emergenza |
| `other` | altro impianto |

`other` è per un impianto che nessuno dei tipi sopra descrive: una linea di
trasporto, un circuito di illuminazione, una cella frigorifera. Ha lo stesso
modello, gli stessi stati e lo stesso cruscotto degli altri. Per i circuiti di
illuminazione e le linee di trasporto ci sono anche due modelli di
apparecchiatura (`lighting_circuit`, `conveyor_line`) e due simboli dei
sinottici (`lighting`, `conveyor`), che mostrano marcia, avviso e guasto. I
valori di avviso e di guasto sono nella configurazione del widget (`warnValues`,
`faultValues`): il modello `conveyor_line` mette 2 e 3; senza, il circuito di
illuminazione usa 2 e 3, il nastro nessuno.

> **Supervisione, non sistema certificato.** OpenEdge non è una centrale di
> rivelazione incendi né la sostituisce: la conformità **EN 54 / UNI 9795**,
> l'allarme agli occupanti, l'evacuazione e la chiamata ai soccorsi restano
> della centrale. Questo modulo mostra e storicizza quello che la centrale
> dice, e lo porta negli allarmi della piattaforma.

## Modello

- **Sistema**: tipo, sito, nome, produttore, la mappatura degli eventi in
  arrivo, le regole di stato comuni, i comandi (spenti per default).
- **Punto**: zona, rivelatore, dispositivo, centrale, porta, lettore,
  telecamera, ascensore, lampada, area. Ha un **codice** (come lo chiama il
  sistema negli eventi: `Z12`, `1.034`, `D-03`), una posizione, un tag di
  stato (facoltativo), regole di stato proprie, la telecamera che lo inquadra.
- **Telecamera**: solo collegamenti al VMS — URL dell'immagine istantanea,
  del flusso (HLS, o RTSP convertito in HLS dal VMS) e della pagina della
  telecamera nel client del VMS. Nessun video è registrato o trasmesso da
  OpenEdge.

## Da dove viene lo stato

1. **Da un tag**, di qualsiasi protocollo: il registro di zona della centrale
   letto in Modbus da un gateway, un oggetto BACnet, un tag MQTT decodificato
   da un payload JSON (il driver MQTT con il percorso JSON), un nodo OPC UA.
   Un osservatore legge i tag ogni 5 s (`OPENEDGE_SPECIAL_SYSTEMS_TICK`) sul
   server attivo e applica le regole quando il valore cambia. I tag di testo
   vanno bene: lo stato può essere una parola.
2. **Da eventi** che il sistema (o il suo gateway) invia con una chiave API che
   ha il permesso *Sistemi speciali* (`special-systems`,
   [API.md](../reference/API.md#chiavi-api)):

   ```bash
   curl -X POST https://openedge.example.com/api/special-systems/ingest/centrale-a \
     -H 'X-API-Key: oe_xxxxxxxx_…' -H 'Content-Type: application/json' \
     -d '{"zone": {"id": "Z12"}, "event": {"state": "FIRE ALARM", "desc": "Rivelatore 1.034"}, "ts": "2026-12-12T08:00:00Z"}'
   ```

   `centrale-a` è la **chiave di ingresso** del sistema; la mappatura dice
   dove leggere il codice del punto (`point_path: zone.id`), lo stato
   (`state_path: event.state`), il testo e l'ora (RFC 3339 o epoch in ms). Un
   array è un lotto di eventi, applicati in ordine di tempo. Con
   `auto_create` un codice sconosciuto crea il punto; altrimenti è riportato
   come sconosciuto. Un amministratore può provare la mappatura dalla pagina
   (`POST /systems/:id/events`).

## Normalizzazione

Ogni valore diventa uno di: `normal`, `alarm`, `fault`, `disabled`, `test`,
`isolated`. Nell'ordine:

1. le regole del punto, poi quelle del sistema: `match` è il valore come
   testo (`2`, `ALARM`, senza distinzione di maiuscole), `bit:N` (bit N di un
   intero impostato) o `*` (qualsiasi altro), con un testo facoltativo;
2. un numero senza regola: `0` normale, altro allarme (contatto semplice);
3. le parole comuni, italiane e inglesi: un ripristino è normale
   ("allarme rientrato", "restore"), una prova è prova ("prova allarme"), un
   guasto è guasto anche se contiene "incendio" ("guasto allarme incendio"),
   poi isolato, escluso/disabilitato/bypass, allarme (incendio, intrusione,
   porta forzata, persona intrappolata, preallarme), normale (ok, riposo,
   inserito, disinserito).

## Allarmi e priorità

Uno stato che richiede attenzione apre un allarme ISA-18.2 (`alarm_type`
`special_<tipo>`) che segue il percorso di ogni allarme: console, conferma,
notifiche, escalation, namespace ([ALARMS.md](ALARMS.md)). La gravità segue
la regola **incendio > intrusione > guasto**:

| Stato | incendio | intrusione | accessi, ascensori, TVCC, altro impianto | illuminazione di emergenza |
|---|---|---|---|---|
| allarme | critical (P1) | high (P2) | medium (P3) | medium (P3) |
| guasto | medium (P3) | low (P4) | low (P4) | medium (P3) |
| escluso / isolato | medium (P3) | low (P4) | low (P4) | low (P4) |
| prova, normale | nessun allarme | | | |

Il passaggio da allarme a guasto chiude il primo allarme e ne apre un altro;
il ritorno a normale (o in prova) lo chiude. Un punto letto da tag archivia
l'allarme sotto il suo tag; uno da eventi sotto un tag del sistema creato nel
gateway dei tag calcolati del sito (nessun driver lo interroga).

## Cruscotto

`GET /api/special-systems/dashboard?site_id=`: i sistemi con lo stato peggiore
e i conteggi, i punti in **allarme o guasto** (prima i più gravi), quelli
**esclusi, isolati o in prova**, gli ultimi eventi, e per ogni punto la
telecamera collegata (immagine e link al VMS). La pagina **Edifici/BMS →
Sistemi speciali** si aggiorna ogni 5 secondi.

## Comandi

Un comando (reset, tacitazione, riconoscimento sulla centrale) esiste solo se:

1. un amministratore lo definisce sul sistema (tag e valore da scrivere) e
   **abilita i comandi** del sistema (l'abilitazione è registrata nell'audit);
2. chi lo invia è amministratore e ha il permesso di scrittura dei tag.

La scrittura passa dal percorso della piattaforma (gateway che accetta
scritture, firma elettronica se richiesta, **interblocchi**, scala, conferma
del driver) ed è registrata nell'audit con l'esito, anche se rifiutata. Il
server MCP **non offre** comandi.

## API

| Metodo | Percorso | Chi |
|---|---|---|
| GET | `/api/special-systems/meta`, `/dashboard`, `/systems[/:id]`, `/points`, `/cameras`, `/events` | ogni membro |
| POST/PUT/DELETE | `/systems[/:id]`, `/points[/:id]`, `/cameras[/:id]` | amministratori |
| POST | `/systems/:id/events` | amministratori (prova della mappatura) |
| POST | `/systems/:id/commands/:key` | amministratori con scrittura dei tag, comandi abilitati |
| POST | `/api/special-systems/ingest/:key` | chiave API `special-systems` (`X-API-Key`) |

## CLI e MCP

- CLI: `openedge special-systems dashboard|systems|events`.
- MCP (sola lettura): `get_special_systems_dashboard`, `list_special_system_events`.
