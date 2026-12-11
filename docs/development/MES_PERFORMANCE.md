# Il MES alla scala di un grande stabilimento: le misure

Cosa fa il MES ([MES.md](../modules/MES.md) e i suoi moduli: schedulazione,
batch, non conformità e CAPA, tempi di lavoro, campi personalizzati) con alle
spalle un anno di un grande stabilimento e cinquanta persone che lo usano
contemporaneamente, cosa è risultato lento o sbagliato, cosa è stato
cambiato, e i numeri prima e dopo.

## Il test

`test/load/mes.sh` (l'harness è `test/load/mesload`) esegue lo stack in modo
nativo (Postgres, Redis, Mosquitto, core-api), crea un'organizzazione e la
carica:

| Cosa | Quanto |
|---|---:|
| Siti, aree, macchine (+ reattori batch) | 5, 20, 200 (+ 10) |
| Ordini di produzione, con cicli di cinque operazioni e cinque campi personalizzati | 50.000 (250.000 operazioni) |
| Eventi di ordini e operazioni | 660.000 |
| Lotti, collegamenti di genealogia | 500.000, 952.000 |
| Fermi (80 % giustificati) | 200.000 |
| Caratteristiche SPC, sottogruppi | 400, 2.000.000 |
| Non conformità (difetti, eventi), CAPA | 100.000, 5.000 |
| Timbrature (200 operatori) | 500.000 |
| Batch con un batch record elettronico completo e verificabile | 2.000 (32.000 eventi di record) |
| Importazioni ERP, consuntivi, esecuzioni | 30.000, 23.650, 5.000 |

La struttura con regole (albero delle causali, catalogo dei difetti, campi
personalizzati, rilevatori, il connettore ERP, un batch passato dal motore) è
creata tramite le API; il volume con `INSERT … SELECT generate_series`, i
batch record concatenati con l'hash del motore stesso (`batch.EventHash`). Il
database pesa 1,4 GB.

Poi, per tre minuti: **50 utenti** aprono le pagine del MES (elenchi,
dettagli, dashboard e Pareto, le chiamate del pannello operatore,
esportazioni CSV, report PDF) con un tempo di riflessione di 0,2–1 s
ciascuno, mentre **200 contatori di macchina** pubblicano da uno a tre pezzi
al secondo ciascuno sullo Unified Namespace (buoni, totali, scarti e stato di
marcia, come fanno i driver; una macchina su dieci si ferma per un minuto) e
il runtime li conta sulle operazioni in corso. Prima degli utenti, lo
**schedulatore** pianifica i 2.500 ordini rilasciati e pianificati (13.100
operazioni su 200 macchine, data di consegna più vicina, in avanti) tre volte
e pubblica il piano.

Un'unica macchina da 4 vCPU e 16 GB esegue tutto (Postgres con 256 MB di
shared buffers, come in `postgres/postgresql.conf`). Tempi in ms, p50 / p95 /
p99.

## Prima e dopo

Prima: il codice com'era (master prima di questa modifica); dopo: con le
modifiche descritte sotto. Stesso database popolato (una sua copia per ogni
esecuzione), stesso carico. L'esecuzione "prima" è senza le due tracciature
di lotto: con quelle, core-api veniva terminato per memoria insufficiente
entro un minuto (ogni tracciatura leggeva in memoria l'intera genealogia
dell'organizzazione, un milione di collegamenti).

I nomi degli endpoint e i tipi sono quelli dell'harness (`-only`, `-skip`).

| Endpoint | Tipo | Prima | Dopo |
|---|---|---:|---:|
| orders list | list | 619 / 894 / 1006 | 16 / 80 / 134 |
| orders list running | list | 94 / 267 / 372 | 17 / 79 / 149 |
| orders list search | list | 237 / 422 / 451 | 142 / 229 / 289 |
| orders list custom filter | list | 135 / 311 / 338 | 29 / 106 / 213 |
| orders list custom sort | list | 287 / 440 / 554 | 137 / 231 / 245 |
| order detail | detail | 290 / 737 / 982 | 61 / 215 / 358 |
| order operations | detail | 335 / 759 / 958 | 54 / 202 / 295 |
| order events | detail | 76 / 312 / 385 | 12 / 70 / 116 |
| articles list | list | 88 / 244 / 369 | 15 / 57 / 102 |
| machines | list | 44 / 188 / 270 | 7 / 46 / 84 |
| panel current order | panel | 305 / 764 / 1189 | 53 / 197 / 346 |
| panel current operation | panel | 114 / 368 / 473 | 17 / 97 / 191 |
| panel stops to justify | panel | 61 / 180 / 266 | 13 / 64 / 99 |
| panel samples due | panel | 76 / 304 / 368 | 17 / 62 / 112 |
| panel crew | panel | 60 / 258 / 323 | 10 / 67 / 122 |
| panel machine queue | panel | 46 / 212 / 286 | 10 / 62 / 83 |
| panel reasons | panel | 37 / 145 / 294 | 5 / 40 / 69 |
| downtime list | list | 223 / 458 / 569 | 28 / 88 / 130 |
| downtime list machine | list | 90 / 252 / 318 | 23 / 93 / 203 |
| downtime detail | detail | 50 / 183 / 200 | 8 / 46 / 61 |
| downtime pareto 7d | dashboard | 278 / 621 / 791 | 15 / 79 / 154 |
| downtime pareto 30d machine | dashboard | 324 / 656 / 713 | 29 / 113 / 154 |
| downtime pareto 365d | dashboard | 389 / 807 / 1002 ¹ | 170 / 264 / 310 |
| downtime reliability 30d | dashboard | 375 / 685 / 931 | 32 / 109 / 183 |
| spc characteristics | list | 99 / 396 / 502 | 19 / 74 / 188 |
| spc chart | detail | 87 / 322 / 431 | 19 / 90 / 141 |
| spc chart 365d | detail | 95 / 262 / 340 | 24 / 81 / 118 |
| lots list | list | 296 / 629 / 812 | 10 / 54 / 79 |
| lots search | list | 590 / 835 / 1705 | 15 / 57 / 91 |
| lot detail | detail | 63 / 234 / 432 | 8 / 52 / 103 |
| lot trace forward | detail | memoria esaurita | 138 / 388 / 492 |
| lot trace backward | detail | memoria esaurita | 102 / 404 / 482 |
| nc list | list | 296 / 590 / 690 | 49 / 130 / 191 |
| nc list open | list | 174 / 420 / 525 | 59 / 138 / 175 |
| nc detail | detail | 127 / 412 / 582 | 20 / 105 / 186 |
| nc kpis | dashboard | 436 / 848 / 944 | 165 / 301 / 389 |
| nc pareto defect | dashboard | 293 / 516 / 601 | 159 / 252 / 294 |
| capa list | list | 193 / 459 / 470 | 54 / 123 / 177 |
| capa detail | detail | 93 / 286 / 461 | 14 / 65 / 96 |
| labor entries | list | 250 / 573 / 728 | 87 / 216 / 278 |
| labor entries operator | list | 114 / 303 / 342 | 43 / 138 / 189 |
| labor summary | dashboard | 225 / 543 / 655 | 92 / 187 / 239 |
| labor efficiency order | detail | 89 / 324 / 509 | 15 / 97 / 148 |
| batches list | list | 120 / 360 / 526 | 37 / 98 / 131 |
| batch detail | detail | 147 / 576 / 750 | 20 / 123 / 192 |
| batch record | detail | 106 / 220 / 297 | 14 / 108 / 195 |
| scheduling status | dashboard | 2036 / 3181 / 4225 | 4 / 25 / 222 |
| scheduling plans | list | 273 / 583 / 641 | 72 / 155 / 216 |
| OEE overview | dashboard | 4431 / 6860 / 7688 | 4 / 36 / 148 |
| ERP connectors | list | 42 / 133 / 150 | 6 / 46 / 78 |
| ERP runs | list | 49 / 242 / 273 | 9 / 54 / 95 |
| CSV orders export (50.000 ordini, 2,8 MB) | export | 1476 / 2877 / 3646 | 585 / 1183 / 1286 |
| CSV labor export (7 giorni) | export | 763 / 1274 / 1566 | 355 / 693 / 795 |
| ERP confirmations export | export | 3106 / 5189 / 6169 ² | 46 / 106 / 149 |
| shift report (PDF: ordini, fermi, SPC, OEE) | report | 46085 / 52138 / 56609 | 1954 / 3440 / 3904 |
| month report (PDF: ordini, fermi) | report | 1555 / 2159 / 2360 ³ | 573 / 1054 / 1115 |
| 8D (PDF) | report | 657 / 2154 / 2701 | 142 / 797 / 1184 |
| batch record (PDF) | report | 503 / 1036 / 1269 | 71 / 170 / 220 |

¹ e sbagliato: il Pareto leggeva i 5.000 fermi più recenti del periodo, nove
giorni dell'anno di questo stabilimento. ² e sbagliato, vedi sotto. ³ e
sbagliato: non elencava nessuno degli ordini del mese (vedi sotto).

Throughput: 7.191 richieste in tre minuti prima, 13.302 dopo: gli stessi 50
utenti aspettano meno e fanno di più.

| | Prima | Dopo |
|---|---|---|
| Schedulatore: piano di 13.100 operazioni su 200 macchine | 3,1–3,3 s, lettura 0,5 s | 3,0–3,2 s, lettura 0,4 s |
| Piano pubblicato (tempi pianificati su 2.500 ordini e 13.100 operazioni) | 1,0 s | 1,2 s |
| Pezzi pubblicati dai contatori / contati sulle operazioni in corso | 64.800 / non tutti ⁴ | 63.000 / 63.000 (100 %) |

⁴ Prima, il runtime applicava le letture una alla volta su una sola goroutine
e scartava quelle che non entravano nella sua coda; alla fine di una raffica
le ultime letture andavano perse definitivamente: in un'esecuzione con lo
stesso carico e le altre correzioni applicate veniva contato il 77 % dei
pezzi.

Obiettivi: elenchi e dettagli con p95 sotto i 300 ms, dashboard sotto gli
800 ms. Ogni elenco e dettaglio è sotto i 300 ms al p95 tranne le
tracciature di lotto (388, 404 ms: una tracciatura legge dallo storico i
valori di processo di fino a 50 ordini) e le esportazioni CSV e i report PDF,
che sono download; ogni dashboard è sotto gli 800 ms.

## Cosa era lento, e cosa è cambiato

- **Tracciatura dei lotti**: a ogni richiesta leggeva in memoria ogni
  collegamento dell'organizzazione (lotti e ordini uniti), poi per ogni lotto
  e ordine raggiunto una query ciascuno: con un milione di collegamenti,
  secondi e centinaia di MB per tracciatura, e il server terminato con poche
  richieste contemporanee. Ora percorre solo i collegamenti che attraversa,
  un livello alla volta (`lot_links` per `lot_id`/`order_id`), carica lotti e
  ordini raggiunti con una query ciascuno, si ferma per default a 20 livelli
  di profondità e 2.000 nodi (`truncated` indica che la genealogia prosegue),
  e legge i valori di processo dei primi 50 ordini.
- **Elenco degli ordini**: a ogni richiesta ordinava ogni ordine
  dell'organizzazione (rango di stato, inizio pianificato) e non aveva
  paginazione (i 200 più recenti, il resto raggiungibile solo cercando). Un
  indice nell'ordine stesso dell'elenco (`idx_production_orders_list`)
  risponde direttamente a una pagina; un cursore (`X-Next-Cursor`,
  `?cursor=`) la prosegue, letto dall'indice a qualsiasi profondità. Indici
  trigram su codice, articolo, descrizione e riferimento esterno rispondono
  alla ricerca.
- **Elenchi di fermi, lotti, NC, CAPA, timbrature, batch**: indici nel loro
  ordine dal più recente (`(org_id, time DESC, id DESC)`) e un cursore su
  ciascuno; indici trigram per la ricerca di lotti e NC (la ricerca dei lotti
  leggeva 500.000 righe).
- **Pareto dei fermi e MTBF/MTTR**: leggevano i fermi del periodo con tutti i
  join e tenevano i 5.000 più recenti; un anno di un grande stabilimento ne fa
  200.000: il Pareto di un mese o di un anno era sbagliato. Ora sommano nel
  database ogni fermo del periodo, per macchina, causale e turno (ritagliati
  sul periodo come prima), su un indice dei fermi per data di fine.
- **Panoramica OEE**: calcolava a ogni richiesta l'OEE di ogni linea dalla
  sua finestra di storico (4–7 s con questo carico), e ogni dashboard, chiosco
  e pannello la interroga periodicamente. Ora viene calcolata una volta per
  tutti al massimo ogni 10 s, e un valore vecchio fino a un minuto viene
  restituito mentre si calcola il successivo (`internal/memo`). Lo stesso per
  il **controllo del piano pubblicato** (`/api/scheduling/status`), che
  ricostruiva ogni volta l'intero problema di schedulazione; pubblicare un
  piano lo aggiorna subito. Lo stato di setup delle macchine letto dallo
  schedulatore (cosa ha avviato per ultimo ogni macchina) ordinava ogni
  operazione mai avviata; ora cerca per indice l'ultima di ogni macchina.
- **Pannello operatore**: `current` calcolava l'intera pagina dell'ordine
  (eventi, valori di processo dallo storico, lotti) ogni tre secondi per
  tablet; ora calcola solo l'OEE e i fermi.
- **Report**: la sezione ordini elencava i 1.000 ordini più recenti
  dell'organizzazione e teneva quelli del periodo (con un portafoglio
  pianificato in anticipo, il report di un mese non ne mostrava nessuno), poi
  calcolava il riepilogo di ciascuno (venti query ciascuno, valori di
  processo compresi). Ora legge gli ordini eseguiti nel periodo e ne calcola
  insieme l'OEE con un numero fisso di query (`mes.OrdersOEE`, verificato dai
  test uguale al riepilogo del singolo ordine).
- **Consuntivi ERP**: i consuntivi in attesa erano i 1.000 ordini chiusi più
  recenti dell'organizzazione filtrati per connettore in Go, con una query per
  ordine: gli ordini più vecchi di un connettore non venivano mai consuntivati
  quando gli altri ordini li superavano di numero. Ora sono letti per
  connettore, dal più vecchio, con una sola query.
- **Contatori** (vedi ⁴): delle letture dei tag contatore si tiene solo
  l'ultima per tag (un contatore è cumulativo: non si perde nulla) e quattro
  worker le applicano, un tag alla volta ciascuno.
- **Esportazione CSV** dei record con campi personalizzati: viene inviata al
  browser in streaming man mano che viene letta, invece di essere costruita
  prima in memoria.
- **Log**: core-api scriveva nel log ogni messaggio pubblicato sul namespace
  (ordini, stati e OEE delle macchine, diversi al secondo ciascuno): non
  vengono più registrati uno per uno.

Gli indici sono creati all'avvio (`db.MigrateMESPerformance`, idempotente):
su un database esistente li costruisce il primo avvio, pochi secondi
ciascuno a questa dimensione.

## Più core-api (alta affidabilità)

Ogni job periodico è stato verificato contro la doppia esecuzione quando due
core-api condividono il database (una coppia durante uno scambio, più istanze
dietro un bilanciatore):

| Job | Come gira una sola volta per elemento |
|---|---|
| Scadenze, escalation e verifiche di efficacia delle NC | un server per ciclo (advisory lock, `cluster.Exclusive`); ogni promemoria è un aggiornamento condizionale |
| Timbrature chiuse a fine turno, avvisi | un server per ciclo; ogni chiusura e avviso è condizionato sulla timbratura |
| Ordini di lavoro dei piani di manutenzione | un server per ciclo; prima, due istanze creavano due volte l'ordine di lavoro di un piano |
| Fermi scritti nell'albero delle perdite OEE | un server per ciclo; upsert |
| NC automatiche (SPC, campioni, lotti in quarantena) | una chiave univoca per causa e NC aperta |
| Motore dei batch | ogni batch con `FOR UPDATE SKIP LOCKED`, ogni download rivendicato |
| Esecuzioni e consuntivi ERP | ogni esecuzione e ogni consuntivo rivendicati nel database |
| Contatori, fermi, campioni SPC | lock di riga; un solo fermo aperto per macchina (indice univoco); un campione per intervallo |
| Controllo del piano pubblicato | sola lettura |

## Riprodurre

```bash
PGUSER=test PGPASSWORD=test test/load/mes.sh                       # dimensione piena, 50 utenti, 3 minuti
SCALE=0.1 USERS=20 DURATION=1m test/load/mes.sh                     # un decimo
```

`mesload -dsn … -api … bench -only "lot trace"` esegue una parte degli
endpoint, `-skip` ne esclude alcuni; `mesload -dsn … explain` elenca le
istruzioni che hanno richiesto più tempo (pg_stat_statements).
