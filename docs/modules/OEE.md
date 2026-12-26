# OEE e KPI di produzione

Quanto rende una linea (**OEE**, ISO 22400) e i numeri che un reparto vuole
sempre davanti (**KPI personalizzati**): tutti calcolati dallo storico dei tag,
pesando ogni valore per il tempo in cui è rimasto e non per il numero di
letture. Una macchina il cui segnale di marcia viene salvato solo quando cambia
ha lo stesso OEE di una letta ogni secondo.

Moduli `oee` e `kpis` del pacchetto **Produzione** (`internal/modules`); `oee`
richiede `shifts`.

- Codice: `internal/handlers/oee*.go` (`oee_compute.go` è il calcolo),
  `internal/handlers/custom_kpis.go`, sul motore di `internal/history`.
- UI: **Impostazioni → Moduli → OEE** (linee, andamento, turni, perdite,
  avvisi, siti), il riquadro della dashboard, `/tv/oee` per uno schermo in
  reparto, **Report e analisi → KPI Produzione** (`/kpis`).

## Come si calcola

Tutto si conta dentro il **tempo pianificato**: la finestra meno il tempo fuori
dai turni (`respect_shifts`) e meno la manutenzione e i fermi giustificati come
pianificati (`respect_maintenance`). Si tolgono i tratti di tempo, non i loro
totali: un fermo durante la pausa non conta. I cambi formato (una finestra di
manutenzione con `setup`, `cambio` o `changeover` nel titolo) restano tempo
pianificato, e sono una perdita. Senza tempo pianificato non c'è OEE:
`unplanned`.

| Fattore | Formula | Serve |
|---|---|---|
| Disponibilità | tempo in marcia ÷ tempo pianificato noto | il tag di marcia |
| Prestazioni | pezzi ÷ (pezzi all'ora attesi × tempo in marcia) | il contatore dei pezzi e la cadenza |
| Qualità | pezzi buoni ÷ pezzi controllati | i due contatori |

`OEE = disponibilità × prestazioni × qualità` di ciò che è misurato; i fattori
che mancano sono in `missing`.

- **Marcia.** Il tag di marcia vale "in marcia" sopra lo zero (un BOOL acceso,
  una velocità), o fra `run_from` e `run_to` quando il profilo li indica (lo
  stato 3 di una macchina a stati, più di 10 m/min).
- **Senza tag di marcia** la disponibilità è una stima, e la risposta lo dice
  (`availability_source`): `values`, per quanto tempo i tag dell'area sono
  rimasti nei valori che hanno di solito, oppure `alarms`, il tempo senza
  allarmi critici aperti. I valori abituali sono quelli del 90 % centrale del
  tempo degli ultimi 30 giorni, reimparati ogni giorno, esclusi i periodi in
  allarme.
- **Contatori.** I pezzi sono l'aumento del contatore dal valore che aveva
  all'inizio: azzeramenti e giri sono contati. Quelli fatti mentre il gateway
  era irraggiungibile, che il contatore mostra quando torna, sono nei pezzi
  prodotti; nelle prestazioni no, perché non si sa in quanto tempo sono stati
  fatti. Quando dei pezzi buoni si sa per meno tempo che dei prodotti, la
  qualità è quella dei pezzi di quel tempo: `pieces_checked` dice quanti sono
  (nei file, "Pezzi controllati").
- **Tempo non noto.** Un gateway irraggiungibile non è una linea ferma e
  nemmeno una linea in marcia: quel tempo resta fuori, e `coverage` dice quanta
  parte del pianificato è nota. Se non si sa nulla la fonte è `no-data` e la
  cifra è `null`, mai 100 %.
- **Oltre il 100 %.** Una cadenza attesa troppo bassa o più pezzi buoni che
  prodotti danno 100 % e una nota: `above_target`, `good_exceeds_produced`.
  `run_time_not_measured` avverte che le prestazioni sono calcolate su tutto il
  tempo pianificato, perché nulla dice quando la linea era in marcia.
- **Più linee insieme** (il totale, un'area, un sito): si sommano i minuti e i
  pezzi, non si fa la media delle percentuali. L'obiettivo comune è quello
  delle linee, pesato per il loro tempo pianificato. `window_minutes` è 0
  quando le linee hanno finestre diverse.

Un esempio: turno di 8 ore, pausa pianificata di 30 minuti, linea ferma 2 ore.
Il tempo pianificato è 7,5 ore, quello in marcia 5,5: la disponibilità è
73,3 %.

## Lo storico

Ogni ora core-api ricalcola le ultime 48 ore di ogni linea: un gateway che
torna in linea consegna ciò che aveva conservato, e i periodi già scritti
cambiano di conseguenza. Per periodi più vecchi, o dopo aver cambiato una
linea, un turno o un fermo, c'è **Ricalcola i giorni passati** nel menu della
pagina (gli ultimi 90), oppure `POST /api/oee/recompute` con
`{"from": "2026-03-01", "to": "2026-03-08"}`. Solo per gli amministratori; una
richiesta alle API copre al massimo 31 giorni.

Le righe sono di un'ora, di un giorno o di un turno, sull'orario
dell'organizzazione. Un turno di notte è uno solo, del giorno in cui inizia,
anche quando cambia l'ora: 9 ore a ottobre, 7 a marzo. Ogni riga conserva i
minuti e i pezzi da cui vengono le percentuali.

Le **perdite** (`oee_loss_events`) vengono dagli allarmi critici, dai fermi del
modulo `downtime` ([MES.md](MES.md#fermi)) e dai cambi formato. Un minuto si
perde una volta: due allarmi aperti insieme sono un fermo solo, e quello che
cade fuori dal tempo pianificato non è una perdita.

Gli **avvisi** ("OEE della linea sotto il 70 % per 2 ore") sono controllati ogni
cinque minuti sulle ore dello storico e, finché durano, ripetuti ogni due ore
sui canali di notifica. Un'ora non nota non fa scattare niente.

## API

Tutte sotto `/api/oee`, con il modulo attivo. I periodi (`from`, `to`)
accettano un istante RFC 3339, un orario locale dell'impianto (`2026-03-01`,
`2026-03-01 06:00`) o relativo (`now-24h`, `today-7d`).

| Rotta | Risposta |
|---|---|
| `GET /` | ogni linea adesso (`profiles`), e tutte insieme (`rollup`) |
| `GET /hierarchy` | lo stesso per sito, area e linea |
| `GET /history`, `/profiles/:id/history` | gli ultimi sette giorni |
| `GET /history-v2?bucket=hour\|day&profile_id=` | `{tz, from, to, rows}` |
| `GET /by-shift?profile_id=` | lo stesso, per turno |
| `POST /recompute` | ricalcola un periodo, al massimo 31 giorni (`openedge oee recompute`, MCP `recompute_oee_history`) |
| `GET /loss-tree?profile_id=` | minuti persi per categoria |
| `GET /profiles/:id/reliability` | MTBF e MTTR, `null` senza guasti |
| `GET /test-tag/:id?role=running\|counter` | che cosa dice un tag negli ultimi giorni, prima di sceglierlo |
| `GET, POST, PUT, DELETE /profiles`, `/alert-rules` | linee e avvisi (scrivono gli amministratori) |
| `GET /export/{history,by-shift,losses,profiles}.csv` | gli stessi dati in un file, `lang=it\|en` |

Una cifra che non è nota è `null` in tutte le risposte e una cella vuota nei
file, che riportano gli orari dell'impianto con il fuso nell'intestazione.

Sullo Unified Namespace l'OEE di ogni macchina è su `…/{machine}/_oee`, con
retain ([ADR 0001](../adr/0001-unified-namespace.md)).

## KPI personalizzati

Un KPI è un tag, una funzione dello storico e un periodo:

| `aggregation` | Che cosa è |
|---|---|
| `increase` | quanto è salito un contatore, compresi gli azzeramenti e ciò che ha contato mentre il gateway era irraggiungibile |
| `avg` | la media pesata per il tempo |
| `min`, `max`, `last` | il minimo, il massimo, il valore di adesso |
| `delta` | il valore di adesso meno quello all'inizio |
| `integral` | valore per ore: da kW a kWh |
| `sum`, `count` | la somma e il numero delle letture valide |

Il periodo (`period`) è `rolling`, gli ultimi `window_minutes`, oppure `day`,
`week` o `month`: dall'inizio del giorno, della settimana o del mese
sull'orario dell'organizzazione. Il confronto (`delta_pct`) è con lo stesso
tratto del periodo precedente, e manca quando di quello si sa meno della metà.

`GET /api/custom-kpis` dà di ogni KPI attivo la cifra corrente in `current`:
`value`, `previous`, `unit`, `decimals`, `from`, `to`, `coverage`. Quando non
c'è un valore, `value` è `null` e `note` dice perché: `no_data` (nessuna
lettura nel periodo), `offline` (il tag non ha un valore valido), `error`. Un
tag di testo si può solo contare (`count`).

## Variabili d'ambiente

| Variabile | Predefinito | |
|---|---|---|
| `OPENEDGE_OEE_OVERVIEW_TTL` | `10s` | per quanto la stessa risposta vale per tutti gli schermi; `0` ricalcola a ogni richiesta |
