# Sequenza eventi (SOE)

La sequenza eventi (*sequence of events*) è l'elenco ordinato, ad alta
risoluzione, dei cambi di stato dei punti digitali e degli allarmi: dopo uno
scatto serve a capire **cosa è successo per primo**. OpenEdge la costruisce
sull'**ora del dispositivo** quando il protocollo la porta, al microsecondo
quando c'è, e segnala chiaramente gli eventi che hanno solo l'ora di arrivo.

Modulo `soe` del pacchetto **Utility** (`internal/modules`), attivo per ogni
organizzazione salvo che un amministratore globale lo spenga.

- Codice: `internal/soe` (registratore, ordinamento, first-out, export),
  `internal/handlers/soe.go` (API), `services/core-api/shiftlog_soe.go`
  (registratore e rotte), `internal/db/shiftlog_soe.go` (tabelle).
- UI: **Utility → Sequenza eventi (SOE)** (`/soe`).
- CLI: `openedge soe …`; strumento MCP `list_soe_events` (sola lettura).

> Non è un registratore di perturbazioni certificato né sostituisce l'SOE di
> una RTU o di un relè di protezione: ordina quello che i dispositivi
> mandano alla piattaforma, con la precisione dell'ora che mandano.

## Quali punti

- **I tag marcati `soe`**: un flag per tag (`tags.soe`), pensato per i punti
  binari e a stati (interruttori, sezionatori, scatti, protezioni, stati di
  marcia). Lo impostano gli amministratori: **Punti registrati** nella pagina,
  `PUT /api/soe/tags/:id {"soe": true}`, `openedge soe flag 12`. Un tag
  analogico si può marcare, ma ogni variazione del valore diventa un evento.
- **Gli allarmi** dell'organizzazione: comparsa, rientro e riconoscimento
  (`alarm_events`), con un filtro per escluderli.

Il registratore gira in core-api: vede ogni valore del namespace e tiene quelli
dei tag `soe` delle organizzazioni con il modulo attivo, **solo quando il valore
cambia** rispetto all'ultimo visto. Un valore *retained* (quello che il broker
ripete a chi si collega) fissa lo stato senza diventare un evento; il primo
valore dopo l'avvio diventa un evento solo se porta l'ora del dispositivo (è un
evento spontaneo, non una lettura). Gli eventi vanno in `soe_events`, indicizzata
su `(org_id, ts)`; lo stesso cambio visto da due server (alta affidabilità) o
ripetuto è scritto una volta (indice unico su tag, ora, valore).

## L'ora: del dispositivo o di arrivo

Il payload dei valori sul namespace (`models.TagPayload`) ha un campo
**facoltativo** `sts`: l'ora del dispositivo in **microsecondi** dall'epoch
Unix. `ts` resta quello di sempre, in millisecondi. Chi non conosce `sts` lo
ignora; senza `sts` (un protocollo senza ora del dispositivo) vale `ts`.

```json
{"tag_id": 812, "org_id": 3, "v": false, "ts": 1797069600123, "q": 0, "sts": 1797069600123000}
```

| Protocollo | Ora del dispositivo | Precisione | Nel payload |
|---|---|---|---|
| IEC 60870-5-104 | CP56Time2a dei tipi con tempo (M_SP_TB_1, M_DP_TB_1, …) | ms | `sts` |
| DNP3 | tempo degli eventi (varianti con tempo) | ms | `sts` |
| OPC UA | `SourceTimestamp` del valore letto | 100 ns, conservato al µs | `sts` |
| BACnet | nessuna per i valori (COV e letture); le notifiche di evento hanno un timestamp ma diventano allarmi | — | ora di arrivo |
| M-Bus, wireless M-Bus | l'ora che il contatore dà ai suoi record, se la dà | quella del contatore | `sts` |
| MQTT | quella nel messaggio, se `time_path` dice dove | quella del messaggio | `sts` |
| LoRaWAN | l'ora in cui la rete ha ricevuto il messaggio | ms | `sts` |
| Sparkplug B | timestamp delle metriche in ms, non distinto dall'ora del gateway | ms | ora di arrivo |
| Modbus, S7, EtherNet/IP, KNX, SNMP, Redis | nessuna | — | ora di arrivo |

L'evento porta `ts_source`: `true` se `ts` è l'ora del dispositivo, `false` se
è l'ora in cui l'edge l'ha ricevuto (il `ts` del payload, in ms; in mancanza
l'ora di arrivo a core-api). `received_at` è sempre l'ora di arrivo a core-api.
Gli allarmi hanno l'ora in cui la piattaforma li ha registrati: `ts_source`
`false`. L'interfaccia mostra la fonte dell'ora di ogni riga («dispositivo» /
«arrivo») e, nella configurazione dei punti, se il protocollo del tag la
fornisce.

Una sequenza costruita sull'ora di arrivo mostra l'ordine in cui i valori sono
arrivati, che su un collegamento lento o con un buffer non è l'ordine in cui
sono successi: per l'analisi di uno scatto conviene usare punti con l'ora del
dispositivo.

## Ordine e first-out

Gli eventi sono ordinati per ora (del dispositivo quando c'è); a parità, viene
prima quello ricevuto prima, e il cambio di stato prima dell'allarme che ha
fatto scattare. Un evento con l'ora del dispositivo arrivato in ritardo prende
il suo posto.

Una **raffica** è una serie di eventi ciascuno entro la **finestra** (1 s
predefinito, da 0 a 1 h, `window_ms`) dal precedente. Il primo evento di ogni
raffica è il **first-out** (`first_out: true`, evidenziato): la causa
probabile di quelli che seguono. Ogni evento porta il numero della raffica
(`burst`) e il ritardo dal suo primo evento (`delta_us`). Con finestra 0 ogni
evento è una raffica a sé.

## API

| Metodo | Percorso | Chi |
|---|---|---|
| `GET` | `/api/soe/events?from&to&site_id&area_id&gateway_id&tag_ids&window_ms&alarms&limit` | tutti |
| `GET` | `/api/soe/export.csv`, `/export.pdf` (stessi parametri) | tutti |
| `GET` | `/api/soe/tags?flagged=true` | tutti |
| `PUT` | `/api/soe/tags/:id {"soe": true|false}` | amministratori |

`from` e `to` in RFC 3339 (anche con frazioni di secondo); senza, l'ultima ora;
al massimo 31 giorni e 10 000 eventi (`truncated: true` oltre).

## Esportazioni e report

- **CSV**: raffica, first-out, ora al microsecondo, fonte dell'ora
  (`device`/`received`), Δ in ms, ora di arrivo, tipo, sito, area, gateway,
  protocollo, tag, evento, valore, precedente, qualità.
- **PDF**: la stessa tabella con il motore dei report, il first-out marcato ★.
- **Sezione di report `soe`** ([REPORTS.md](REPORTS.md)): `params`
  facoltativi `{"site_id": 2, "window_ms": 500, "alarms": true}`.

## CLI e MCP

```bash
openedge soe tags --flagged
openedge soe flag 812            # --off per togliere il flag
openedge soe events --from 2026-12-12T09:00:00Z --to 2026-12-12T09:05:00Z --window-ms 500
openedge soe export --from 2026-12-12T09:00:00Z --to 2026-12-12T09:05:00Z --format csv -o scatto.csv
```

Strumento MCP: `list_soe_events` (sola lettura).
