# Interblocchi e sequenze

> **Non è un sistema di sicurezza.** Gli interblocchi e le sequenze di
> OpenEdge sono **di supervisione**: agiscono attraverso il percorso di
> scrittura della piattaforma, su valori che arrivano dalla rete, su un
> server. Nessun SIL, nessun tempo di risposta garantito, nessuna
> certificazione IEC 61508 / IEC 61511. Le funzioni di sicurezza (arresti di
> emergenza, pressostati di sicurezza, termostati antigelo cablati, interblocchi
> che proteggono persone e macchine) restano nel PLC o nel PLC di sicurezza.
> Quello che fanno questi interblocchi è impedire che la **piattaforma** dia un
> comando sbagliato, e portare in uno stato sicuro ciò che la piattaforma stessa
> comanda.

Modulo `sequences` del pacchetto **Edifici/BMS** (`internal/modules`), attivo
per ogni organizzazione salvo che un amministratore globale lo spenga. Pensato
per l'automazione degli edifici e la supervisione degli impianti: UTA,
centrali termiche e frigorifere, pompe e ventilatori.

- Codice: `internal/sequences` (macchine a stati, motore, controllo delle
  scritture), `internal/handlers/sequences.go` e `interlock_guard.go` (API e
  controllo), `services/core-api/sequences.go` (dove gira),
  `internal/db/sequences.go` (tabelle).
- UI: **Edifici/BMS → Interblocchi** (`/interlocks`) e **Sequenze**
  (`/sequences`, esecuzione in `/sequences/runs/{id}`).
- CLI: `openedge interlocks …` e `openedge sequences …`; strumenti MCP più
  sotto.

## Interblocchi

Un interblocco protegge un **tag di destinazione** (il comando di una pompa,
di un ventilatore, di una valvola) e ha un **valore sicuro** (di solito 0:
fermo, chiuso).

- **Permissivi**: condizioni che devono essere **tutte vere** perché la
  piattaforma scriva sul tag un valore diverso da quello sicuro. Esempio: il
  ventilatore di mandata si avvia solo con la serranda aperta
  (`serranda_fc == 1`).
- **Scatti** (trip): condizioni che, vere per il loro **ritardo** (debounce,
  `delay_ms`), **scrivono il valore sicuro** e **sollevano un allarme**.
  Esempio: termostato antigelo sotto 5 °C per 3 s → ventilatore fermo.
- **Ritenuta** (`latching`, predefinita): uno scatto resta finché un
  operatore con il permesso di scrivere i tag non fa **reset**, e il reset è
  rifiutato (`409`, `code: interlock_trip_active`) finché uno scatto è ancora
  vero. Senza ritenuta l'interblocco rientra da solo quando tutti gli scatti
  sono falsi, e l'allarme rientra con lui.
- **Bypass**: un operatore sospende l'interblocco per un tempo limitato
  (da 1 minuto al massimo dell'interblocco, `max_bypass_ms`, predefinito 8 h,
  al più 7 giorni), **con un motivo**. È registrato nell'audit e nel registro
  dell'interblocco, e **un allarme resta aperto finché dura**. In bypass
  l'interblocco non blocca le scritture e non scatta; alla scadenza torna
  attivo da solo (e se uno scatto è vero in quel momento, scatta).

```
regolare ──scatto vero per il suo ritardo (non in bypass)──▶ scattato (valore sicuro, allarme)
scattato ──senza ritenuta: tutti gli scatti falsi──▶ regolare (allarme rientrato)
scattato ──con ritenuta: reset dell'operatore, tutti gli scatti falsi──▶ regolare
```

### Il controllo delle scritture

**Ogni scrittura della piattaforma** verso il tag protetto passa dal
controllo, qualunque sia l'origine: la scrittura dalle schermate e dall'API
(`POST /api/tags/{id}/write`, quindi anche CLI e MCP), i3X, il caricamento di
una ricetta e lo scarico di un batch, e il percorso di core-api usato dalle
regole, dalle sequenze, dagli scatti, dal `_set` dello Unified Namespace,
dalle scritture MQTT, Sparkplug, dalle risorse prenotate, dai programmi orari
e dagli scenari. Il controllo sta accanto alla scalatura in ciascuno di questi punti;
un test (`internal/sequences/wiring_test.go`) fallisce se un file che
pubblica una scrittura con un valore non lo chiama.

- Il **valore sicuro è sempre ammesso**: fermare è sempre possibile.
- In **bypass** tutto è ammesso.
- Un interblocco **scattato** rifiuta tutto il resto, nominando lo scatto.
- Altrimenti ogni permissivo è valutato **in quel momento** sui valori
  attuali; uno falso, o che non si può valutare (qualità cattiva, nessun
  valore: **fail closed**), rifiuta la scrittura.

La scrittura rifiutata risponde `409` con

```json
{"code": "interlock_blocked", "interlock_id": 4, "interlock": "Ventilatore mandata UTA1",
 "condition": "serranda aperta", "reason": "permissive is false",
 "error": "interlock_blocked: interlock \"Ventilatore mandata UTA1\": serranda aperta: permissive is false"}
```

ed è registrata nel registro dell'interblocco (`blocked`, con chi scriveva)
e, per le scritture di core-api, nell'audit come `{origine}:org-{id}`. Una
regola che scrive vede il rifiuto nell'esito della sua azione; un passo di
sequenza lo tratta come un timeout (sotto).

Il **rilascio** di un comando BACnet (`POST /api/tags/{id}/release`) non
scrive un valore e non è controllato: restituisce il punto alla logica del
controllore.

Uno scatto la cui condizione ha ingressi di qualità cattiva per impostazione
predefinita **non** scatta (è "non noto"); con `trip_on_bad_quality` conta
come vero (fail-safe). Se la scrittura del valore sicuro fallisce (driver
irraggiungibile) viene ritentata ogni 10 s finché l'interblocco resta
scattato, e la schermata lo mostra.

## Sequenze

Una sequenza è un elenco ordinato di **passi**, per avviamenti e arresti.
Esempio, avvio UTA:

| Passo | Scritture | Attesa | Attendi finché | Timeout | Al timeout |
|---|---|---|---|---|---|
| Apri serrande | `serranda_cmd = 1` | | `serranda_fc == 1` | 60 s | sospendi |
| Avvia ventilatore | `ventilatore_cmd = 1` | 5 s | `pressostato_aria == 1` | 30 s | interrompi |
| Abilita riscaldamento (conferma operatore) | `valvola_risc_abil = 1` | | | | |

Scritture all'interruzione: `ventilatore_cmd = 0`, `serranda_cmd = 0`.

Ogni passo:

1. se `confirm`, attende la **conferma dell'operatore** (con un messaggio);
2. **scrive** i suoi valori, attraverso il percorso di scrittura della
   piattaforma (controlli, scalatura, interblocchi, audit come
   `sequence:org-{id}`);
3. aspetta il **ritardo** (`delay_ms`);
4. aspetta la **condizione** (`wait_until`), con un **timeout**
   facoltativo; al timeout esegue `on_timeout`:
   - `hold` (predefinito): l'esecuzione si **sospende**; *Riprendi* attende
     di nuovo la condizione, con il timeout che riparte;
   - `abort`: l'esecuzione **fallisce** e scrive le scritture
     d'interruzione;
   - `continue`: il passo resta segnato *timeout* e si passa al successivo.

   Lo stesso vale per una **scrittura rifiutata** (un interblocco, un gateway
   che non scrive): con `hold`, *Riprendi* invia di nuovo le scritture.

Un timeout o un fallimento **solleva un allarme** (registrato sotto
`alarm_tag_id` o il primo tag scritto), che rientra quando l'esecuzione riprende, si
completa o viene interrotta dall'operatore; quello di un'esecuzione fallita
rientra all'avvio successivo.

Comandi: **avvia**, **sospendi**, **riprendi**, **interrompi** (con le
scritture d'interruzione), **conferma**. Una sola esecuzione alla volta per
sequenza (`409`, `code: sequence_busy`), salvo `allow_concurrent`.
L'esecuzione porta con sé la definizione con cui è partita: modificare la
sequenza non cambia un'esecuzione in corso.

```
in corso ──sospendi / timeout (hold) / scrittura rifiutata (hold) / riavvio (hold)──▶ sospesa
sospesa ──riprendi──▶ in corso
in corso, sospesa ──interrompi──▶ interrotta (scritture d'interruzione)
in corso ──timeout (abort) / scrittura rifiutata (abort)──▶ fallita (scritture d'interruzione)
in corso ──ultimo passo fatto──▶ completata
```

Il **registro dell'esecuzione** ha ogni evento (avvio, inizio e fine di ogni
passo, scritture con il loro esito, timeout, comandi con l'utente, cambio di
motore) e ogni passo ha i suoi orari di inizio e fine e il risultato di ogni
scrittura.

### Regole che avviano una sequenza

Una regola (docs/modules/CALCULATED_TAGS.md) ha l'azione `sequence`:

```json
{"type": "sequence", "sequence_id": 3, "command": "start", "when": "active"}
```

`command` è `start` (predefinito) o `abort`. core-api la esegue come le altre
azioni, una sola volta per transizione (`handled_at`), con origine
`rule:org-{id} rule {id} ({nome})`. Se la sequenza è già in corso l'esito
dell'azione lo dice e non ne parte un'altra.

## Le condizioni

Sono espressioni del linguaggio dei **tag calcolati**
([CALCULATED_TAGS.md](CALCULATED_TAGS.md)): stessi nomi (`serranda_fc`,
`t42`, `tag("Pressione mandata")`), operatori, funzioni, `quality()`,
`good()`, `age()`; i nomi sono risolti al salvataggio e conservati con la
definizione. Una condizione è vera quando il risultato è diverso da zero.
**Le funzioni di finestra non sono accettate** (`avg`, `integral`, …): si
calcola il valore in un tag calcolato e la condizione legge quel tag.
`age(tag) < 30` è il modo di esigere un valore recente.

Le condizioni sono valutate ogni secondo sui **valori attuali** che core-api
conserva (Redis): un valore vecchio resta il valore attuale finché il driver
non ne manda un altro o non lo marca di qualità cattiva.

## Dove gira, e una volta sola

**Il motore gira in core-api**, non in engine-historian dove girano le
regole: agisce attraverso il percorso di scrittura (controlli, scalatura,
firme, audit) e la diffusione degli allarmi che sono di core-api, e il
controllo dei permissivi va fatto nel processo che riceve la scrittura.

- **Alta disponibilità.** Agisce solo il **server attivo** di una coppia
  (`internal/cluster`); lo standby non valuta e non scrive.
- **Interblocchi, una volta sola.** Un server alla volta li valuta a ogni
  tick (`cluster.Exclusive`), ciascuno sotto il lock della riga del suo
  stato; lo scatto è salvato **prima** di scrivere il valore sicuro, quindi
  nessun altro server lo riscrive.
- **Esecuzioni, una volta sola.** Ogni esecuzione appartiene al motore che la
  lavora (`owner`); i motori pubblicano un heartbeat (`sequence_engines`) e
  lasciano stare le esecuzioni di un motore vivo. Ogni passo lavora sotto il
  lock della riga dell'esecuzione (`FOR UPDATE SKIP LOCKED`) e **rivendica le
  sue scritture nello stesso commit** che le decide (fase `writing`); le
  scritture partono dopo il commit, e il loro esito è registrato dopo.
  Nessun secondo motore le rimanda.
- **Riavvio e failover.** Quando l'heartbeat del proprietario è vecchio di
  più di 15 s, il motore successivo prende l'esecuzione e applica
  `on_restart` della sequenza: `hold` (predefinito: l'esecuzione si
  sospende e un operatore decide), `resume` (prosegue; il timeout dell'attesa
  in corso riparte), `abort` (interrompe con le scritture d'interruzione e
  un allarme). Un motore che si è fermato **tra la rivendicazione e la
  registrazione** delle scritture lascia il passo in `writing`: chi lo
  riprende non le rimanda e passa alla condizione d'attesa, che è proprio il
  riscontro che dice se l'impianto ha eseguito. Un comando dell'operatore su
  un'esecuzione lasciata da un motore fermo è la sua decisione: l'esecuzione
  è ripresa senza applicare `on_restart`.
- Con il modulo spento per un'organizzazione i suoi interblocchi non sono
  valutati **né applicati alle scritture**, e le sue esecuzioni si fermano
  dove sono.

## Permessi

| Azione | Chi |
|---|---|
| Leggere interblocchi, sequenze, esecuzioni, registri | ogni membro dell'organizzazione |
| Creare, modificare, eliminare interblocchi e sequenze | amministratori |
| Reset, bypass, fine bypass; avviare, sospendere, riprendere, interrompere, confermare | chi può scrivere i tag (`can_write_tags`), come i comandi di un batch |

Ogni modifica e ogni comando sono nell'audit (`interlock.*`,
`sequence.*`), con l'esito.

## API

Tutto sotto `RequireAuth`, l'organizzazione della richiesta e il modulo
`sequences`.

| Metodo | Percorso | |
|---|---|---|
| GET | `/api/interlocks` | elenco con stato, ultima valutazione di ogni condizione, bypass |
| GET | `/api/interlocks/{id}` | uno, con ogni condizione valutata ora (`live`) |
| POST / PUT / DELETE | `/api/interlocks`, `/api/interlocks/{id}` | definizione: `name`, `target_tag_id`, `safe_value`, `permissives`, `trips` (`name`, `expression`, `delay_ms`), `latching`, `trip_on_bad_quality`, `severity`, `max_bypass_ms`, `enabled` |
| GET | `/api/interlocks/{id}/events` | registro: `trip`, `safe_write`, `cleared`, `reset`, `bypass`, `bypass_end`, `bypass_expired`, `blocked` |
| POST | `/api/interlocks/{id}/reset` | reset |
| POST | `/api/interlocks/{id}/bypass` | `{minutes, reason}` |
| DELETE | `/api/interlocks/{id}/bypass` | fine del bypass |
| GET | `/api/sequences` | elenco con le esecuzioni in corso e l'ultima |
| GET / POST / PUT / DELETE | `/api/sequences`, `/api/sequences/{id}` | definizione: `name`, `steps` (`name`, `writes` `[{tag_id, value}]`, `delay_ms`, `wait_until`, `timeout_ms`, `on_timeout`, `confirm`, `confirm_message`), `abort_writes`, `allow_concurrent`, `on_restart`, `severity`, `alarm_tag_id`, `enabled`; eliminare è rifiutato con un'esecuzione in corso |
| POST | `/api/sequences/{id}/start` | avvia (`409 sequence_busy`, `sequence_disabled`) |
| POST | `/api/sequences/{id}/abort` | interrompe le esecuzioni in corso |
| GET | `/api/sequence-runs` | esecuzioni, le più recenti prima (`?sequence_id=`) |
| GET | `/api/sequence-runs/{id}` | un'esecuzione: passi, fasi, scritture, orari, registro |
| POST | `/api/sequence-runs/{id}/commands` | `{command: hold \| resume \| abort \| confirm}` |

Errori: `400` `invalid_definition` / `invalid_expression`, `409`
`interlock_blocked`, `interlock_trip_active`, `interlock_not_tripped`,
`sequence_busy`, `sequence_disabled`, `invalid_command`.

## CLI e MCP

```bash
openedge interlocks list
openedge interlocks show 4
openedge interlocks bypass 4 --minutes 60 --reason "taratura della serranda"
openedge interlocks unbypass 4
openedge interlocks reset 4
openedge interlocks events 4
openedge sequences list
openedge sequences start 3
openedge sequences runs --sequence 3
openedge sequences run 17
openedge sequences confirm 17      # anche: hold, resume
openedge sequences abort 3
```

Strumenti MCP: `list_interlocks`, `get_interlock`, `list_sequences`,
`get_sequence_run`, `send_sequence_command` (`start` o `abort`). Come per i
comandi di un batch, l'agente può avviare e interrompere una sequenza; **non
può fare reset né bypass di un interblocco**: togliere una protezione è una
decisione di una persona, presa dalla UI o dalla CLI.
