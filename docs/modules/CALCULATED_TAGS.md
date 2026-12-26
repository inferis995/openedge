# Tag calcolati e regole

Un **tag calcolato** è un tag il cui valore è un'espressione su altri tag
della stessa organizzazione: l'energia di una linea dalla sua potenza,
un'efficienza, i pezzi prodotti nell'ultima ora da un contatore che si
riazzera. Una **regola** è una condizione sui tag, mantenuta per un certo
tempo, che fa qualcosa: solleva un allarme, scrive un tag, invia una
notifica, chiama un webhook — e lo annulla quando rientra.

Entrambi fanno parte del nucleo (modulo `automation` in `internal/modules`):
sempre attivi, per ogni organizzazione. I pacchetti verticali (energia, MES,
utility, rilevamento guasti HVAC) li configurano; non li reimplementano.

- Codice: `internal/calc` (linguaggio, funzioni di finestra, grafo delle
  dipendenze, macchina a stati delle regole, motore),
  `services/engine-historian/calc.go` (dove gira),
  `internal/handlers/calculated.go` e `rules.go` (API),
  `services/core-api/rules.go` (le azioni delle regole).
- UI: **Impianto → Tag calcolati** (`/calculated-tags`) e **Operatività →
  Regole** (`/rules`).
- CLI: `openedge calc …` e `openedge rules …`; strumenti MCP più sotto.

## Come funziona

```mermaid
flowchart LR
    D[driver] -- "uns/{org}/…/{measure}" --> H[engine-historian]
    H --> TH[(tag_history)]
    H --> C["calc engine (sharded)<br/>evaluates what reads the tag,<br/>in topological order"]
    C -- retained --> T["uns/{org}/{site}/{area}/_unassigned/calculated/{alias}"]
    T --> H2["engine-historian (history)"]
    T --> API["core-api (live value, screens)"]
    T --> F[forwards, i3X]
```

- Un tag calcolato è una **normale riga di `tags`**, sul gateway dell'area di
  tipo driver `CALCULATED` (creato dall'API la prima volta che un'area riceve
  un tag calcolato; nessun driver gira per esso). Ha quindi un topic dello
  Unified Namespace (`…/_unassigned/calculated/{alias}`, o sotto la sua
  macchina quando vi è associato), `_meta`, storico, trend, sinottici,
  inoltri, i3X e **regole di allarme** come qualsiasi tag. Il suo valore è
  già in unità ingegneristiche (`eu: true`).
- **È engine-historian a valutare.** Vede ogni valore della piattaforma:
  ciascuno è passato al motore, che risponde subito per un tag che nessuno
  legge (una ricerca in una mappa). Ciò che legge il tag viene valutato —
  i tag calcolati in ordine topologico, poi le regole — e un valore calcolato
  viene pubblicato retained sul topic del tag stesso, QoS 1, come farebbe un
  driver. Torna allo storico e viene salvato come qualsiasi valore; core-api
  lo salva come valore attuale e lo invia alle schermate.
- **Suddiviso come lo storico.** I tag che si leggono a vicenda (una
  componente connessa del grafo delle dipendenze) stanno su un solo worker;
  componenti diverse girano in parallelo. Una catena si assesta in un solo
  passaggio, e nulla è condiviso tra i worker.
- Le **definizioni** sono compilate una volta. L'API chiede al motore di
  ricaricare (`sys/command/calc-reload`) dopo ogni modifica, e il motore
  ricarica comunque ogni minuto; ciò che non è cambiato mantiene il suo
  programma e il suo stato.
- **Alta disponibilità.** Valuta solo il server attivo (`internal/cluster`;
  un server singolo è sempre attivo). Uno standby mantiene aggiornati gli
  ultimi valori e non fa altro; quando diventa attivo legge dal database lo
  stato di ciascuna regola.
- Le **finestre** (`avg(tag, "1h")`…) coprono sempre tutta la loro
  lunghezza, qualunque sia la frequenza del tag. In memoria restano gli
  ultimi campioni, al massimo 20.000 per tag; quelli più vecchi diventano
  blocchi (area, minimo, massimo, primo e ultimo valore, avanzamento del
  contatore, tempo noto) lunghi 1/2880 della finestra più lunga sul tag: 30
  secondi per 24 ore, un secondo sotto i 48 minuti. Il risultato è quello di
  tutti i campioni; solo il blocco in cui la finestra si apre conta per la
  parte che vi cade dentro.
- Una nuova finestra viene riempita da `tag_history`, così una media
  sull'ultima ora è tale fin dall'inizio, non dal riavvio. Un valore arrivato
  in ritardo (un gateway che consegna ciò che aveva conservato) va al suo
  posto fra i campioni; quando cade fra i blocchi, un minuto dopo le finestre
  del tag vengono rilette dallo storico.
- **Stato.** L'ultimo valore, la qualità, l'orario di valutazione e l'errore
  di ogni tag calcolato (`calc_status`) e regola (`rule_state`) vengono
  scritti ogni cinque secondi, in due istruzioni qualunque sia il loro
  numero.
- **Sparkplug B** (docs/adr/0002-sparkplug-on-every-driver.md): il gateway
  dei tag calcolati dell'area è un edge node come il gateway di ogni driver,
  `spBv1.0/org-{org}/…/calculated_{gateway id}/{machine}`, gestito dallo
  storico sul server attivo — una propria sessione MQTT con il suo NDEATH
  come will, birth con unità e tipo, DDATA per eccezione, re-birth quando
  vengono aggiunti o modificati tag, NDEATH quando il server smette di
  valutare (standby, arresto) o `SPARKPLUG_ENABLED=false`. I valori escono
  tramite lo stesso `sparkplug.Publisher` di un driver, quindi si applica la
  modalità di pubblicazione della piattaforma (`sparkplug_only`: nessun
  valore sul namespace, lo storico salva la metrica). Un DCMD verso un tag
  calcolato è rifiutato come qualsiasi scrittura verso di esso.
- I gateway dei tag calcolati segnalano `online` ogni 30 s finché un server
  li valuta (`sys/health/{org}/{gateway}`), e le regole di allarme dei loro
  tag sono valutate dallo storico con `internal/alarms`, come un driver
  valuta le proprie.

## Il linguaggio delle espressioni

Un'espressione in sandbox ([expr](https://github.com/expr-lang/expr), MIT):
nessuna funzione predefinita oltre a quelle sotto, nessun ciclo, nessun
accesso a nulla se non ai tag che l'espressione nomina, al massimo 4.096
caratteri, 500 nodi, 64 tag, e un budget di memoria per valutazione.

### Nominare i tag

| Forma | Significato |
|---|---|
| `potenza` | il tag dell'organizzazione il cui alias è `potenza` (esattamente, altrimenti ignorando maiuscole e minuscole) |
| `tag("Potenza linea 1")` | un alias che non è un identificatore |
| `t42`, `tag(42)` | il tag 42 (deve appartenere all'organizzazione) |

Due tag con lo stesso alias (su gateway diversi) devono essere nominati per
id. I nomi sono risolti **una volta, al salvataggio della definizione**, e
conservati con essa (`bindings`): rinominare un tag in seguito non rompe
l'espressione. Un tag di un'altra organizzazione non può essere nominato, né
per id né per alias: la definizione è rifiutata (`400`), e il motore rifiuta
una definizione scritta a mano nel database.

Un tag booleano vale 1 o 0.

### Operatori

`+ - * / % **`, `== != < <= > >=`, `&& || !` (anche `and or not`),
`a ? b : c`, `let k = potenza / 1000; k * 2`, parentesi.

### Funzioni

| Funzione | Risultato |
|---|---|
| `abs(x)` `ceil(x)` `floor(x)` `sqrt(x)` `exp(x)` `log(x)` `log10(x)` `sign(x)` | |
| `round(x)`, `round(x, 2)` | all'intero più vicino, o a 2 decimali |
| `pow(x, y)` | x elevato alla y |
| `min(a, b, …)` `max(a, b, …)` | di numeri |
| `clamp(x, lo, hi)` | x mantenuto entro lo…hi |
| `quality(tag)` | 0 buona, 1 incerta, 2 cattiva (o nessun valore) |
| `good(tag)` | la qualità del tag è buona |
| `age(tag)` | secondi dall'ultimo valore del tag |

### Funzioni di finestra

Il primo argomento è un tag, il secondo una finestra da `"1s"` a `"24h"`
(`"90s"`, `"15m"`, `"1h"`, `"1d"`). Un valore resta in vigore fino al
successivo (sample and hold — come lo storico salva un tag: al cambiamento,
oltre una banda morta). I campioni di qualità cattiva aprono un vuoto: non
contano in nessuna somma e in nessuna media. Se una parte della finestra non
è nota (un vuoto, o un tag che ha meno storia della finestra) il risultato
riguarda la parte nota ed è **incerto**; se non è noto nulla è **cattivo**.

| Funzione | Risultato |
|---|---|
| `avg(tag, "15m")` | media pesata nel tempo |
| `min(tag, "1h")`, `max(tag, "1h")` | valore più piccolo, più grande in vigore nella finestra |
| `delta(tag, "1h")` | ultimo valore meno il valore in vigore all'apertura della finestra |
| `integral(tag, "15m")` | integrale in **valore·ore**: kW → kWh, m³/h → m³ (× 3600 per valore·secondi) |
| `counter_delta(tag, "1h")` | di quanto è avanzato un contatore, attraverso riazzeramenti e reset |
| `counter_delta(tag, "1h", 65535)` | lo stesso, indicando il valore massimo del contatore |

`counter_delta`: un contatore che scende si è riazzerato per overflow o è
stato resettato. Con il suo valore massimo indicato (65535 per un registro a
16 bit, 999999 per un contatore a sei cifre) si è riazzerato per overflow: è
avanzato di `max − previous + 1 + current`. Senza, si è riazzerato per
overflow quando il valore precedente era nell'ultimo 10 % di un contatore a
16 o 32 bit, ed è stato resettato a zero altrimenti (è avanzato di
`current`).

### Qualità

Il risultato è buono quanto il peggiore degli input che ha **letto**: un
input di qualità cattiva (o ancora senza valore) lo rende cattivo, uno
incerto, o una finestra nota solo in parte, lo rende incerto. Gli input che
l'espressione non ha letto non contano: `good(flow) ? flow : 0` è buono mentre `flow` è cattivo. Una
divisione per zero o qualsiasi altro risultato non finito è cattivo. Un
valore cattivo viene pubblicato con `q: 2` e salvato come un vuoto nello
storico, come quello di un driver.

### Attivazione

- `on_change` (predefinita): valutato quando uno dei suoi input cambia;
  pubblicato solo quando il suo valore o la sua qualità sono cambiati.
- `periodic` con `period_ms` (da 500 ms a 24 h): valutato a ogni periodo,
  allineato a esso (ogni minuto allo scoccare del minuto), qualunque cosa
  facciano i suoi input, e pubblicato ogni volta — per totali e medie che
  devono comparire a orario.

Un tag calcolato può leggere altri tag calcolati (catene); un **ciclo è
rifiutato** al salvataggio (`400`, `code: dependency_cycle`, con il ciclo
indicato: `dependency cycle: t14 → t16 → t15 → t14`).

## Esempi

```text
# Energy of a line over the last 15 minutes, from its power in kW (kWh), every 15 minutes
integral(potenza_linea_1, "15m")                          periodic, 900000 ms

# Energy of the day so far would be a counter: the meter's own register
counter_delta(contatore_energia, "1h", 999999)            periodic, 3600000 ms

# Efficiency of a motor, in %, only while it runs
potenza_in > 0.5 ? clamp(100 * potenza_out / potenza_in, 0, 100) : 0

# Pieces made in the last hour from a 16-bit counter that rolls over
counter_delta(contapezzi, "1h")

# COP of a heat pump (thermal over electrical power)
let pth = portata * 4.186 * (t_mandata - t_ritorno); pth / max(potenza_el, 0.1)

# Average of the last 5 minutes, ignoring a sensor that went bad
good(temperatura) ? avg(temperatura, "5m") : avg(temperatura_backup, "5m")

# A tag whose alias has spaces, and one named by id
tag("Pressione ingresso") - t42
```

## Regole

Una regola è una **condizione** (lo stesso linguaggio, vera quando diversa
da zero), un **`for_ms`** facoltativo (per quanto deve mantenersi), una
**condizione di rientro** facoltativa (isteresi) con **`clear_for_ms`**, un
**`throttle_ms`**, una **gravità** e delle **azioni**.

```
inactive ──condition true──▶ pending ──true for `for`──▶ active
    ▲                          │                           │
    └──────condition false─────┘                 clear condition true
                                                 for `clear for`
                                                           ▼
   pending ◀──────────────condition true─────────────── cleared
```

- Senza durata una condizione vera si attiva subito.
- Senza condizione di rientro la regola rientra quando la condizione è
  falsa. `temperatura > 80` con rientro su `temperatura < 75` non oscilla a
  80.
- Un input di qualità cattiva non cambia nulla: la regola resta dov'è finché
  la condizione non può essere valutata di nuovo.
- Throttle: una regola che si riattiva entro `throttle_ms` dall'ultima volta
  in cui è scattata diventa attiva senza eseguire le sue azioni (e neppure il
  suo rientro ne esegue).
- Le regole usano l'orologio del server; una regola su una finestra viene
  rivalutata ogni secondo, una in attesa quando la sua durata è trascorsa.

### Azioni

| `type` | Campi | Cosa fa |
|---|---|---|
| `alarm` | `tag_id`, `severity`, `message` | apre un allarme (`alarm_events`, tipo `rule`) registrato sotto il tag quando la regola si attiva, lo fa rientrare quando la regola rientra; viene elencato, riconosciuto, notificato, inviato ai webhook e al namespace (`…/_events/alarm`) come ogni allarme |
| `write` | `tag_id`, `value`, `when` | scrive il valore tramite il percorso di scrittura della piattaforma: il gateway del tag deve accettare scritture, il valore viene scalato per il dispositivo, la scrittura è registrata nell'audit come `rule:org-{id}` e scade come qualsiasi scrittura |
| `notify` | `severity`, `message`, `channels`, `when` | invia ai canali di notifica (`email`, `telegram`, `slack`, `teams`, `pagerduty`; se nessuno è elencato: tutti quelli abilitati) |
| `webhook` | `webhook_id`, `when` | invia `rule.active` / `rule.cleared` a uno dei webhook dell'organizzazione (firmato come ogni webhook); senza `webhook_id` a ogni webhook iscritto a quegli eventi |
| `scene` | `scene_id`, `value`, `when` | attiva uno scenario dell'organizzazione (modulo `building_automation`, [Programmi orari e scenari](AUTOMATION.md)); con `value` `false` lo disattiva, ripristinando i valori precedenti se lo scenario li conserva |

`when` è `active` (predefinito), `cleared` o `both`. Al massimo 10 azioni.

**Chi fa cosa.** engine-historian valuta le regole e registra ogni
transizione in `rule_events` (con il nuovo stato della regola in
`rule_state`, in un'unica transazione), poi avvisa core-api su
`sys/rules/{org}/event`. core-api prende in carico la transizione una sola
volta (`handled_at`) — dal messaggio, o da una scansione ogni 15 s per ciò
che un messaggio non ha portato — ed esegue le azioni con ciò che solo lui
possiede. Una transizione non gestita entro due minuti viene marcata come
scaduta: un setpoint scritto con minuti di ritardo è peggio di uno non
scritto. Ciò che ha fatto ogni azione è in `rule_events.outcome`
(`GET /api/rules/{id}/events`, la finestra delle transizioni).

Le regole sono salvate per organizzazione; `template` è riservato ai modelli
di regola forniti dai pacchetti verticali. Il modulo FDD
(docs/modules/BUILDINGS.md) scrive le sue regole con `template`
`fdd:{unit}:{rule}` e un'azione di tipo `fdd` (il modulo apre e chiude il
guasto, il suo allarme e i suoi eventi): l'API delle regole rifiuta di
modificarle o cancellarle (`409`, `code: fdd_rule`) e rifiuta un'azione
`fdd` nella regola di chiunque altro.

## API

Tutto sotto `RequireAuth` e l'organizzazione della richiesta; letture e
prove per ogni membro, modifiche per gli amministratori. Ogni query è
limitata all'organizzazione.

| Metodo | Percorso | |
|---|---|---|
| GET | `/api/calculated-tags` | elenco: definizione, input, ultimo valore, qualità, valutazione, errore |
| GET | `/api/calculated-tags/{tag_id}` | uno |
| POST | `/api/calculated-tags` | creazione: `alias`, `area_id`, `expression`, `unit`, `decimals`, `trigger`, `period_ms`, `asset_id`, `historize`, `deadband`, `enabled`, `description` |
| PUT | `/api/calculated-tags/{tag_id}` | modifica (solo i campi indicati; non l'area) |
| DELETE | `/api/calculated-tags/{tag_id}` | cancella il tag e il suo storico; `409 in_use` finché qualcosa lo legge |
| POST | `/api/calculated-tags/test` | `{expression, tag_id?}`: valutata subito sui valori attuali e sullo storico, nulla salvato |
| GET | `/api/calculated-tags/dependencies` | nodi, archi e ordine di valutazione; `?tag_id=` mantiene ciò che legge e ciò che lo legge |
| GET/POST | `/api/rules` | elenco / creazione |
| GET/PUT/DELETE | `/api/rules/{id}` | una / sostituzione / cancellazione (un allarme che tiene aperto viene fatto rientrare) |
| GET | `/api/rules/{id}/events` | le ultime transizioni e il loro esito |
| POST | `/api/rules/test` | `{condition, clear_condition?}` valutate subito |

Gli errori sono `400` con `code`: `invalid_expression` (con la posizione),
`dependency_cycle` (con `cycle`), `invalid_definition`. Scrivere su un tag
calcolato è rifiutato (`409`): viene calcolato, non scritto.

## CLI e MCP

```bash
openedge calc list
openedge calc test 'integral(potenza, "15m")'
openedge calc create --area 3 --alias energia_linea --unit kWh --expr 'integral(potenza, "15m")' --period 15m
openedge calc update 120 --expr 'integral(potenza, "1h")'
openedge calc deps 120
openedge rules create --name "Temperatura alta" --condition 'temp > 80' --clear 'temp < 75' --for 5m \
  --action '{"type":"alarm","tag_id":12,"severity":"critical"}' --action '{"type":"write","tag_id":40,"value":1}'
openedge rules events 7
```

Strumenti MCP: `list_calculated_tags`, `create_calculated_tag`,
`update_calculated_tag`, `delete_calculated_tag`, `test_expression`,
`get_calculated_dependencies`, `list_rules`, `create_rule`, `update_rule`,
`delete_rule`, `test_rule`, `get_rule_events`.

## Carico

`test/load/run.sh` accetta un quarto campo per scenario, il numero di tag
calcolati (`100000:4000:60:10000`): loadgen li crea nell'area di carico,
ciascuno legge uno dei primi tag — uno su dieci `integral(t, "15m")` ogni
minuto, uno su quattro `avg(t, "5m")` e il resto `t * 2 + 1`, al cambiamento
— così ogni valore di quei tag viene valutato e ripubblicato come valore
calcolato, il caso peggiore.

Il motore in sé costa **1,3 µs per valore di un tag letto da un tag
calcolato** (passaggio al worker e valutazione, lo stesso mix, 4 worker) e
**7 ns per valore di qualsiasi altro tag**
(`go test -bench Engine ./internal/calc/`): a 4.000 valori/s è ben meno
dell'1 % di un core.

Ciò che costano davvero i tag calcolati sono i loro valori: ciascuno viene
pubblicato, salvato e mostrato come quello di un driver. 100.000 tag a
4.000 valori/s per 60 s, sulla macchina a 4 vCPU che esegue l'intero stack e
il generatore di carico, condivisa con altri carichi di lavoro durante
queste prove (due prove, nell'ordine mostrato):

| Prova | Tag calcolati | Salvati | Picco di backlog | Recuperato dopo | Latenza p50 / p95 | Valori calcolati |
|---|---:|---:|---:|---:|---:|---:|
| 1 (load average 11–14) | 0 | 240.000 / 240.000 | 57.821 | 15,5 s | 2.897 / 16.795 ms | |
| 1 | 10.000 | 239.992 / 239.992 | 73.288 | 8,4 s | 7.742 / 15.931 ms | 29.000 valutati e salvati |
| 1 | 0 (rimossi) | 239.920 / 239.920 | 44.261 | 14,4 s | 1.590 / 9.876 ms | |
| 2 (load average 4–7) | 10.000 | 240.000 / 240.000 | 35.707 | 5,4 s | 5.152 / 8.607 ms | 28.000 valutati, 26.000 salvati |
| 2 | 0 (rimossi) | 239.999 / 239.999 | 5.483 | 0,8 s | 716 / 1.274 ms | |

- **Non si perde nulla** e i 4.000 valori/s vengono acquisiti in ogni prova;
  lo storico recupera entro pochi secondi dalla fine.
- Con 10.000 tag calcolati che cambiano con i loro input, circa 300 valori
  calcolati al secondo (il 7 % in più) vengono acquisiti oltre ai 4.000. A
  4.000/s questa macchina è al limite della sua capacità
  (docs/deploy/HIGH_AVAILABILITY.md: "poco più di 4.000 valori al
  secondo"), quindi il backlog durante la prova e la latenza dalla
  pubblicazione allo storico aumentano (prova 2: backlog 5.483 → 35.707, p50
  0,7 → 5,2 s). La capacità residua per i valori dei driver si riduce di
  quanto producono i tag calcolati.
- Per contenerlo: un'attivazione periodica per un totale o una media (un
  valore al minuto invece di uno per ogni cambiamento degli input), una banda
  morta sul tag calcolato, o nessuno storico per un risultato intermedio di
  una catena.

## Limiti e ciò che ancora manca

- I tag calcolati sono valutati sul server, non su un dispositivo edge: un
  dispositivo edge non li riceve.
- Una finestra copre al massimo 24 h e 20.000 campioni per tag.
- Una componente connessa del grafo è un solo worker: diecimila tag
  calcolati che leggono tutti un tag comune vengono valutati su una sola
  goroutine.
- Il valore di scrittura di una regola è una costante.
