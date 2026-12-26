# Previsioni

Due strumenti, un solo modulo (`forecast`):

- **ogni tag** ha una previsione automatica delle prossime ore, con le soglie
  d'allarme a rischio, la salute delle macchine e i totali di turno (fasi 1–4);
- **[settimane e mesi avanti](#fase-5--settimane-e-mesi-avanti-fatta)**: una domanda in parole semplici («quando si
  svuota?», «quanto consumeremo questo mese?») e tutto quello che i dati
  dell'impianto dicono da soli (ordini, manutenzioni, ricambi, energia).

Motore statistico sempre attivo, Timestral opzionale.

## Obiettivo

Prevedere l'andamento di qualsiasi tag — sensori di processo, macchine, contatori,
stati, batterie — senza codice per cliente. Il comportamento lo decide il **tipo di
segnale** del tag, dedotto dai dati e correggibile per organizzazione, sito, area,
gateway o singolo tag.

Principi:

1. **Generico.** Nessun riferimento a un settore o a un dispositivo nel codice. I
   pacchetti di settore (rete idrica, compressori…) sono dati: profili predefiniti.
2. **Mai una previsione inaffidabile mostrata come buona.** Ogni previsione è
   confrontata sui dati passati con una previsione ingenua; se non la batte è
   marcata *poco affidabile* e l'interfaccia lo dice.
3. **Il modello è sostituibile.** core-api parla con un'interfaccia; Timestral è il
   primo motore, una previsione statistica in Go è sempre disponibile.
4. **I dati non escono dal server.** Il modello gira in locale, su CPU.
5. **Opzionale.** Senza il servizio `forecaster` l'app funziona come prima, con le
   previsioni statistiche.

## Architettura

```mermaid
flowchart TD
    R["core-api · forecast.Runner<br/>(ogni N minuti)"] --> L["legge tag_history (aggregati Timescale)<br/>classifica il segnale, ricampiona"]
    L --> S["Forecaster «statistical»<br/>(Go, sempre presente)"]
    L --> T["Forecaster «timestral»<br/>(HTTP → servizio forecaster, opzionale)"]
    S --> B["backtest (stesso motore sui dati già noti) → affidabilità"]
    T --> B
    B --> TF[("tag_forecasts<br/>una riga per tag, ultima previsione")]
    TF -- "GET /api/tags/:id/forecast" --> TR["Trend: fascia di previsione dopo «adesso»"]
    TF -- "GET /api/forecast/overview" --> P[pagina Previsioni]
```

### Tipi di segnale (`kind`)

| kind | riconosciuto da | cosa si prevede |
|---|---|---|
| `process` | default per numerici | valore, fascia P10–P90 |
| `cyclic` | autocorrelazione forte a 24 h o 7 g | valore con stagionalità |
| `degradation` | tendenza netta rispetto al rumore, poca stagionalità | valore e tendenza (fase 2: vita residua) |
| `counter` | non decresce quasi mai (reset ammessi) | il ritmo (differenze), poi il totale |
| `state` | BOOL o solo 0/1 | quota di tempo a 1 per intervallo |

### Profilo di previsione ed ereditarietà

`forecast_profiles(org_id, scope, scope_id, settings jsonb)` con `scope` in
`org | site | area | gateway | tag`. Le impostazioni effettive di un tag sono la
fusione dal livello più generale al più specifico; ogni campo assente eredita.

```json
{ "enabled": true, "kind": "auto", "horizon_hours": 24, "context_days": 28,
  "state_tag_id": null }
```

Default (nessun profilo): attivo su tag numerici storicizzati, `kind` automatico,
orizzonte 24 h.

### Frequenza (risoluzione)

Scelta dai dati: il passo è il più piccolo tra 1 min, 5 min, 15 min, 1 h, 1 g che
non sia più fine dell'intervallo tipico tra le misure. Un Modbus a 1 s lavora a
1–15 min, un data logger che manda ogni 8 h a 1 h o 1 g. Il contesto è limitato
a 2048 passi, l'orizzonte a 512.

### Affidabilità (backtest)

L'ultimo tratto lungo quanto l'orizzonte viene nascosto, previsto con lo stesso
motore e confrontato con i valori veri:

- `skill = 1 − MAE(modello) / MAE(previsione ingenua)` — > 0 batte l'ingenua;
- `coverage` — quota dei valori veri dentro la fascia P10–P90 (ideale 0,8).

`status`: `ok` (skill > 0), `unreliable` (skill ≤ 0), `learning` (storico
insufficiente), `error`.

## Fasi

### Fase 1 — fondamenta (fatta)
- [x] Piano
- [x] Migrazioni: `forecast_profiles`, `tag_forecasts`
- [x] `internal/forecast`: serie, ricampionamento, classificazione, previsione
      statistica, backtest, fusione profili, interfaccia `Forecaster`, client HTTP
- [x] Runner in core-api (pianificazione, lotti, timeout, metriche Prometheus)
- [x] API: `GET /api/tags/:id/forecast`, `POST /api/tags/:id/forecast/refresh`,
      `GET|PUT /api/forecast/profiles`
- [x] Servizio `services/forecaster` (Python, Timestral su CPU), profilo compose
      `forecast`, `FORECASTER_URL` in core-api
- [x] Trend: fascia di previsione e indicatore di affidabilità
- [x] Tag: scheda *Previsione* (attiva, tipo, orizzonte, stato attuale)
- [x] Test e documentazione d'esercizio
- [x] Modello predefinito: Timestral-28M (cambiabile con `TIMESTRAL_MODEL`, vedi "Installare il modello")
- [x] Pagina **Previsioni** (Analisi → Previsioni): riepilogo per stato, elenco
      filtrabile, dettaglio con storico e previsione, impostazioni per
      organizzazione, sito, area e gateway con ereditarietà
- [x] Modulo `forecast` tra le pagine visibili: spento per un'organizzazione,
      non si calcola nulla per lei e l'interfaccia lo nasconde

### Fase 2 — previsioni operative (fatta)

Su ogni tag con una previsione **affidabile** (mai su una poco affidabile):

- [x] **Allarme previsto.** La previsione è confrontata con le regole
      d'allarme già configurate sul tag (`alarm_definitions`: soglie alta,
      altissima, bassa, bassissima; stati attivo/non attivo per i digitali).
      Nessuna configurazione in più. Probabilità letta dalla fascia:

      | likelihood | quando | |
      |---|---|---|
      | `almost_certain` | anche il bordo ottimista (P10 per una soglia alta) la supera | ~90% |
      | `likely` | la mediana la supera | più probabile che no |
      | `possible` | solo il bordo pessimista (P90) la supera | ~10–50% |

      Una regola già superata adesso non è una previsione (ci pensa il sistema
      d'allarmi). Quando una regola diventa `likely` o `almost_certain` parte
      **una** notifica sui canali degli allarmi (email, Telegram, Slack…),
      come avviso: soggetto `previsione/<tag>`, nessuna riga in `alarm_events`.
- [x] **Vita residua** per i segnali `degradation`: se la soglia è oltre
      l'orizzonte, la tendenza della mediana viene seguita fino a lei (al
      massimo un anno): `likelihood: trend`, `extrapolated: true`. È
      un'estrapolazione, e l'interfaccia la presenta come tale ("se
      l'andamento continua").
- [x] **Anomalie.** A ogni giro i valori arrivati sono confrontati con la
      previsione precedente: anomalo un valore oltre mezza fascia fuori da
      P10–P90 (circa fuori P1–P99). Più robusto dello z-score di
      `/api/aiops/anomalies`, perché tiene conto di cicli e tendenze.
- [x] Dove si vedono: pagina Previsioni (riquadri *A rischio soglia* e *Fuori
      previsione*, colonna *Rischio*, dettaglio), scheda Previsione del tag,
      API (`risks`, `anomaly`, `summary.at_risk`, `summary.anomalous`), CLI
      (`openedge forecast list --status at_risk`), MCP
      (`get_forecast_overview` con `status: at_risk`).

### Fase 3 — macchine (fatta)

Una **macchina** (asset) è un gruppo di tag della stessa organizzazione: i
sensori di un compressore, di una pompa, di una linea. Vale per qualunque
impianto: il gruppo lo decide chi lo configura, non il codice.

- [x] **Tabelle** `assets` (`org_id`, nome unico per organizzazione,
      `state_tag_id` facoltativo) e `asset_tags`. Un tag può stare in più
      macchine, solo della sua organizzazione (verificato dall'API).
- [x] **Stato di marcia.** Con un tag di stato (BOOL, vero quando la macchina
      gira) i periodi da ferma sono tolti dalla storia di ogni tag della
      macchina prima di imparare (`MaskStopped`): una pompa ferma la notte non
      insegna al modello che la pressione crolla ogni notte. Il tag di stato
      stesso non viene mascherato.
- [x] **Covariate note in futuro**, dal calendario dell'organizzazione: ora del
      giorno (seno/coseno), fine settimana, turno attivo (`shifts`) e
      manutenzione programmata (`maintenance_windows`). Le riceve Timestral
      (`known_covariates`); il motore statistico le ignora, la stagionalità la
      vede già nella storia.
- [x] **Previsione congiunta.** Se il motore lo sa fare (Timestral, via
      `values` a più righe) i tag di una macchina sono previsti insieme, così
      un sensore aiuta a prevedere l'altro (motore `timestral-asset`). Per ogni
      tag il risultato congiunto si tiene solo se batte, nel backtest, quello
      del tag da solo.
- [x] **Indice di salute** 0–100: 100 meno la penalità del problema più grave
      tra i tag della macchina — una macchina è sana quanto la sua parte
      peggiore. Penalità: soglia `almost_certain` 45, `likely` 30, `possible`
      10, vita residua 20 (entro l'orizzonte) o 8; valori fuori previsione fino
      a 35. Livelli: buona ≥ 80, da tenere d'occhio ≥ 50, critica sotto,
      *non nota* se nessun tag ha ancora una previsione affidabile (che non è
      lo stesso di sana).
- [x] Dove si vedono: pagina Previsioni, scheda **Macchine** (schede con
      salute, problemi, dettaglio, nuova/modifica, *Crea dai gateway*); API
      `/api/forecast/assets` (lettura per tutti, scrittura admin); CLI
      `openedge forecast machines list|show|create|update|delete|from-gateways`;
      MCP `list_machines`, `get_machine`, `save_machine`, `delete_machine`,
      `create_machines_from_gateways`.

*Crea dai gateway* fa una macchina per gateway con i suoi tag storicizzati:
su un data logger il gateway è la macchina; un PLC che comanda più macchine
va diviso dopo, a mano.

### Fase 4 — produzione (fatta)

- [x] **Totali di periodo** per ogni contatore (energia, volumi, pezzi) e
      stato (ore attive) con una previsione affidabile: quanto avrà contato a
      fine **turno** (se ce n'è uno attivo, da `shifts`), fine **giornata** e
      fine **mese**, sull'orario dell'organizzazione. La parte già trascorsa è
      misurata dallo storico: l'aumento del contatore, azzeramenti e tratti
      senza collegamento compresi, e il tempo in cui lo stato è rimasto attivo
      anche senza nuove letture. Il resto è la previsione con la sua fascia.
      Oltre l'orizzonte segue il ritmo previsto (`extrapolated: true`, al
      massimo 31 giorni). Colonna `periods` in `tag_forecasts`.
- [x] **OEE a fine turno** per ogni profilo OEE attivo (fine giornata se non
      c'è un turno): ciò che la linea ha fatto finora, misurato come nella
      [pagina OEE](OEE.md), e per il resto del turno la previsione dei suoi
      tag. Il **tempo pianificato** è quello dell'OEE: il periodo meno le ore
      fuori turno, la manutenzione (anche quella in programma prima della fine)
      e i fermi pianificati (`planned_hours`). Disponibilità = marcia ÷ tempo
      pianificato noto, prestazioni = pezzi ÷ (pezzi all'ora attesi × marcia),
      qualità = buoni ÷ prodotti. Fascia da marcia e pezzi; qualità alla
      mediana. Un fattore senza previsione affidabile resta fuori dal calcolo,
      come sulla pagina OEE, ed è dichiarato in `missing`: senza le ore di
      marcia (`run_time`) i pezzi si confrontano con tutto il tempo
      pianificato; senza pezzi (`produced`) o senza tempo pianificato
      (`planned_time`) non c'è previsione. Le ore di marcia si prevedono da un
      tag acceso o spento: con una velocità o con `run_from`/`run_to` diversi
      da «acceso» mancano.
- [x] Dove si vedono: pagina Previsioni, scheda **Produzione**; scheda
      Previsione del tag (*Totali di periodo*); API `periods` su
      `/api/tags/{id}/forecast` e `/api/forecast/overview`,
      `GET /api/forecast/oee`; CLI `openedge forecast production [--site <nome>]`;
      MCP `get_production_forecast`.

### Fase 5 — settimane e mesi avanti (fatta)

La previsione di un tag guarda le prossime ore. Questa parte risponde a due
domande più lontane, senza scegliere un modello né un parametro:

- **quando arriva a un valore?** Il serbatoio vuoto, il filtro intasato, la
  batteria scarica, 10.000 ore di marcia;
- **quanto farà in un periodo?** Energia, acqua, pezzi, ore di marcia o costo
  a fine settimana, mese, trimestre, anno o tra due date (passate o ancora da
  venire, entro un anno), e se supera un limite.

**Pagina Previsioni → In arrivo.** Si sceglie un tag o un contatore di energia,
si scrive il valore o il periodo, e la risposta compare subito, prima di
salvare: la data probabile, la fascia in cui cade 8 volte su 10, il grafico, e
quanto fidarsi. OpenEdge propone già i valori sensati (le soglie d'allarme del
tag, vuoto e pieno, fine mese). Una domanda salvata si tiene aggiornata da sola
e, se richiesto, avvisa **una volta** sui canali degli allarmi: N giorni prima
della data, o quando il limite sarà superato più probabilmente che no.

**Quello che si vede senza chiedere niente**, dal più vicino al più lontano:

| Cosa | Da quali dati | Serve |
|---|---|---|
| Soglie d'allarme che si avvicinano | le previsioni dei tag (fase 2) | una regola d'allarme sul tag |
| Manutenzioni a ore o a cicli in scadenza | piano del CMMS e contatore della macchina | un piano a ore (`run_hours`) o a cicli (`cycles`), con il tag del contatore sul cespite |
| Ricambi che arrivano alla scorta minima | prelievi degli ordini di lavoro | almeno 5 prelievi nell'ultimo anno |
| Fine degli ordini di produzione in corso, e di quanto in ritardo | contatore pezzi della linea, o il ritmo dell'ordine | un ordine avviato con dei pezzi fatti |
| Energia e costo a fine mese | contatori principali del modulo Energia | almeno 3 giorni di letture |
| Le domande salvate | | |

Ogni riga compare solo se il modulo da cui viene (CMMS, Ordini di produzione,
Energia) è attivo, e solo se c'è una data da dare: un piano il cui contatore ha
smesso di leggere, o si legge da troppo poco, resta nella pagina delle
manutenzioni. Allo stesso modo una domanda salvata compare qui finché qualcosa è
in arrivo; tra le domande c'è sempre. Si ricalcolano ogni 30 minuti; le domande
ogni ora, o ogni 15 minuti quando la data è a meno di due giorni.

Un avviso parte una volta sola: non si ripete se le letture si fermano e
riprendono, e se cade in una finestra di manutenzione aspetta che finisca.

#### Come si arriva alla risposta

La storia (fino a 180 giorni, ora per ora, con ogni valore pesato per quanto è
durato: vale anche per un tag salvato solo quando cambia o letto tre volte al
giorno) è tagliata in giorni. Si
tolgono quelli che non contano: buchi, azzeramenti, e i salti nel verso opposto
all'obiettivo (un rabbocco, una sostituzione), dichiarati nella risposta: «la
data vale se non ce ne sono altri». Dai giorni rimasti si compongono 400 futuri
possibili, pescando ogni giorno della settimana dai suoi simili quando la
settimana conta, e a gruppi di giorni di fila quando vanno insieme (una campagna,
un fermo, un lavoro ogni dieci giorni). La risposta è quello che dicono questi futuri: la data su cui
metà di loro è d'accordo, la fascia in cui ne cadono 8 su 10. A parità di dati
la risposta è sempre la stessa.

Per un totale conta quello che è già misurato, oggi fin dove è stato letto, più
quello che manca alla fine del periodo; di un periodo concluso la risposta è il
totale definitivo. Quello che un contatore ha contato mentre nessuno lo leggeva
si ricava dalle letture prima e dopo; di una potenza o di una portata no, e la
risposta lo dice (`partial`: il totale vero è più alto). Un salto enorme e
isolato di un contatore (al massimo tre nella storia) è una sostituzione, non un
consumo; poche ore molto pesanti alla settimana invece sono consumo.

**Quanto fidarsi è misurato, non dichiarato.** Lo stesso calcolo viene rifatto
in fino a 12 momenti del passato di cui si conosce l'esito: l'errore medio che
ha fatto dà la fiducia, e se la fascia si è rivelata stretta viene allargata.

| Fiducia | Quando |
|---|---|
| `high` (affidabile) | errore medio fino al 15% in almeno 5 prove, data non troppo oltre quelle provate |
| `medium` (discreta) | errore fino al 35%, o meno prove |
| `low` (indicativa) | meno di 3 prove, errore più alto, o data più lontana della storia disponibile |

Le risposte possibili:

| `state` | Significato |
|---|---|
| `expected` | più probabile che no: `p50` è la data, tra `p10` e `p90` 8 volte su 10 |
| `unlikely` | possibile: tra 1 e 5 volte su 10 (`probability`) |
| `not_expected` | non previsto; `reason`: `stable` (oscilla senza tendenza), `away` (va dall'altra parte), `beyond` (non entro `look_ahead_days`) |
| `recurrent` | ci arriva di continuo (`every_days`): una data non vorrebbe dire niente |
| `reached` | c'è già; per un totale: limite già superato |
| `estimated` | un totale senza limite da confrontare, o un periodo concluso a cui mancano letture: non si può dire che sia rimasto sotto il limite |
| `learning` | nessuna previsione; `reason`: `short_history` (servono `needed_days` giorni di storia in tutto, almeno 3, e ce ne sono `history_days`), `stale` (le letture si sono fermate: `at` è l'ultima), `no_data` (storico vuoto, o nessuna lettura in un periodo già concluso: non è zero), `changed` (il tag è cambiato e la domanda non gli si adatta più) |

Con `reason: paused`, accanto a qualsiasi stato, l'ordine è in pausa: la data
vale se riparte adesso.

#### Che cosa non prevede, e perché

- **La probabilità che una macchina si guasti.** Servono decine di guasti
  registrati per macchina, con la loro causa. Fino ad allora un numero sarebbe
  inventato. Restano la salute (fase 3) e le tendenze di usura con la data in
  cui arrivano alla soglia.
- **Scarti e deriva di qualità.** Dipendono dal prodotto e dal lotto: la carta
  di controllo (SPC) li segnala mentre succedono.
- **Festivi e chiusure.** La risposta conosce i giorni della settimana, non il
  calendario: una chiusura estiva sposta le date in avanti rispetto a quelle
  indicate. Per gli ordini senza contatore contano i turni e le manutenzioni
  programmate.
- **Oltre un anno**, o più lontano di quanto la storia permetta: la risposta è
  «non entro N giorni», non una data.

#### API, CLI, MCP

| Cosa | API | CLI | MCP |
|---|---|---|---|
| Cosa è in arrivo | `GET /api/forecast/upcoming` | `openedge forecast upcoming` | `get_upcoming_predictions` |
| Cosa si può chiedere di un tag o di un contatore | `GET /api/forecast/questions/suggestions?tag_id=` (o `meter_id=`) | `openedge forecast ask --tag N` | `get_forecast_suggestions` |
| Chiedere, senza salvare | `GET /api/forecast/questions/preview?kind=reach&tag_id=120&target=10` | `openedge forecast ask --tag N --reach 10` | `preview_forecast_question` |
| Domande salvate | `GET /api/forecast/questions` | `openedge forecast questions list` | `list_forecast_questions` |
| Salvare | `POST /api/forecast/questions` | `openedge forecast ask … --save` | `save_forecast_question` |
| Cambiare | `PUT /api/forecast/questions/:id` | `openedge forecast questions update --id N` | `save_forecast_question` con `question_id` |
| Cancellare | `DELETE /api/forecast/questions/:id` | `openedge forecast questions delete --id N` | `delete_forecast_question` |

```json
{ "kind": "reach", "tag_id": 120, "target": 10, "name": "Ordinare il sale",
  "notify": true, "notify_days": 5 }
{ "kind": "total", "meter_id": 3, "metric": "cost", "period": "month", "target": 2000 }
{ "kind": "total", "tag_id": 88, "period": "custom", "from": "2027-01-01", "to": "2027-03-15" }
```

Chiedere senza salvare è una lettura, con i campi della domanda nell'indirizzo:
può farlo anche un assistente collegato al server MCP in sola lettura.
Chiunque nell'organizzazione può chiedere, salvare e leggere; una domanda
salvata la cambia o la cancella chi l'ha scritta, o un amministratore. Fino a
200 domande per organizzazione. `keep_jumps: true` conta i salti come parte
dell'andamento normale. Un tag in kW o in m³/h si può sommare: il totale è in
kWh o m³. Tabelle `forecast_questions` e `forecast_outlooks`.

### Segnali stabili e centraline a pacchetti

Una centralina che manda un pacchetto ogni 8 ore (con le letture delle 8 ore
dentro) ha spesso segnali senza un andamento da prevedere: una pressione quasi
piatta, un livello che cambia a scalini. Per loro la previsione migliore è
proprio «resta dov'è», cioè quella ingenua, e il confronto finiva a +0,00 o
−0,00 per puro rumore: lo stato saltava tra *affidabile* e *poco affidabile* a
ogni giro. Tre regole lo evitano:

- **Margine.** Affidabile se fa meglio della previsione ingenua di più di 0,05
  (`StableMargin`); poco affidabile se fa peggio di più di 0,05. In mezzo, se
  la fascia ha contenuto almeno il 60% dei valori veri, è **stabile**: stato
  `ok` con `stable: true`. Viene disegnata, con soglie a rischio e valori fuori
  fascia, e l'interfaccia la chiama *Stabile*.
- **Solo con dati nuovi.** Il giro automatico non ricalcola un tag che non ha
  letture più recenti di quelle già usate (`data_until` nei dettagli): la
  previsione fatta all'arrivo del pacchetto resta valida fino al successivo.
  Prima la stessa finestra di dati veniva rigiudicata ogni ora, sempre più
  vuota. *Ricalcola ora*, un cambio di impostazioni o di macchina ricalcolano
  comunque.
- Una previsione **poco affidabile non viene disegnata**: sui dati passati ha
  sbagliato più di «resta com'è», e mostrarla farebbe prendere per previsione
  qualcosa che ne sa meno dell'ultima lettura.

### Configurazione

Pagina Previsioni → Impostazioni: una guida passo per passo (tag con storico,
modello, macchine, tag di marcia, turni, manutenzioni, linee OEE, orizzonte)
con il collegamento per ogni passo; un avviso sulla scheda Tag finché manca
qualcosa. Lo stesso da CLI (`openedge forecast setup`, poi `openedge shifts`,
`maintenance`, `oee-profiles`, `forecast machines`, `forecast settings`) e da
MCP (`get_forecast_setup`, i `save_*`, prompt `forecast-setup`).

Ancora da fare: pacchetti di settore (profili JSON pronti per acquedotti,
energia, manifattura). Oggi il tipo di segnale è riconosciuto dai dati e i
profili si impostano per livello, quindi servono solo come scorciatoia.

## Test

```bash
# Go, con un Postgres usa-e-getta (le tabelle vengono ricreate):
OPENEDGE_TEST_DSN='postgres://user@127.0.0.1:5432/scratch?sslmode=disable' \
  go test -p 1 ./internal/forecast/ ./internal/handlers/ -run 'Forecast|Postgres|Question|Prediction|Suggest'
# Servizio Python, con un modello finto (solo numpy):
cd services/forecaster && python -m unittest -v test_app.py
```

## Installare il modello Timestral

### Serve davvero?

No. Le previsioni funzionano **senza installare niente**: core-api ha il motore
statistico in Go, attivo di default su ogni installazione (on-prem, VPS,
Coolify). Timestral è un secondo motore, opzionale. Quando c'è, per ogni tag
core-api prova entrambi sullo storico già noto e tiene quello che ha fatto
meglio. Se il servizio si ferma, si torna da soli al motore statistico.

### Cosa succede, e quando si scarica cosa

| Momento | Cosa viene scaricato | Da dove | Quanto |
|---|---|---|---|
| Build dell'immagine (`make forecast-up`, o Coolify) | Python, PyTorch per CPU, codice `timestral` | PyPI, download.pytorch.org, GitHub | ~1–1,5 GB di immagine |
| Al posto della build, con GHCR | l'immagine già pronta | ghcr.io/inferis995/openedge/forecaster | idem |
| **Primo avvio** del container | i pesi del modello scelto | Hugging Face (`mistralai/Timestral-*`) | da 21 MB a 837 MB |
| Avvii successivi | niente: i pesi restano nel volume `forecaster-models` | — | — |

Finché i pesi non sono caricati, `/health` del servizio risponde 503 e core-api
usa solo il motore statistico.

### Requisiti

Server x86_64 o ARM64 con Docker, **nessuna GPU**. Valori indicativi per il
container (pesi + PyTorch + margine), da confermare con `docker stats` sul
proprio carico:

| Modello (`TIMESTRAL_MODEL`) | Pesi | RAM per il container | Quando |
|---|---|---|---|
| `mistralai/Timestral-5M` | 21 MB | 1 GB | macchine piccole, edge |
| `mistralai/Timestral-28M` (**default**) | 111 MB | 2 GB | scelta normale |
| `mistralai/Timestral-123M` | 490 MB | 3 GB | più precisione |
| `mistralai/Timestral-209M` | 837 MB | 4 GB | il più preciso |

- CPU: 2 core (`FORECASTER_CPUS`, `FORECASTER_THREADS`). Il calcolo è a lotti
  ogni minuto per i tag in scadenza, non a ogni apertura di pagina.
- Disco: immagine ~1,5 GB + pesi.
- Rete: in uscita verso Hugging Face al primo avvio, oppure installazione
  offline (sotto).
- La durata reale di un lotto si legge nei log: `N series in X s`.

### On-prem (`docker-compose.yml`)

```bash
make forecast-up          # aggiunge FORECASTER_URL al .env, avvia il servizio, riavvia core-api
make forecast-status      # {"status": "ok", "model": "mistralai/Timestral-28M"} quando è pronto
make forecast-logs        # "model … loaded in …s", poi "N series in X s"
make forecast-down        # spegne il modello, resta il motore statistico
```

Modello diverso: `TIMESTRAL_MODEL=mistralai/Timestral-123M` nel `.env`, poi
`make forecast-up` (e alza `FORECASTER_MEM_LIMIT`, vedi la tabella).

### VPS (Traefik)

Come on-prem, con `STACK=vps`:

```bash
make forecast-up STACK=vps
make forecast-status STACK=vps
```

Con le immagini di un rilascio invece della build (consigliato su VPS piccoli;
`OPENEDGE_IMAGE_TAG` nel `.env`, vedi `docker-compose.ghcr.yml`):

```bash
grep -q '^FORECASTER_URL=' .env || echo 'FORECASTER_URL=http://forecaster:8000' >> .env
docker compose -f docker-compose.yml -f docker-compose.vps.yml -f docker-compose.ghcr.yml \
  --profile forecast up -d
```

### Coolify

1. Nella risorsa OpenEdge, attiva il profilo compose **`forecast`** (come per
   `edge`).
2. Variabili d'ambiente: `FORECASTER_URL=http://forecaster:8000` e, se vuoi,
   `TIMESTRAL_MODEL`, `FORECASTER_MEM_LIMIT`, `FORECASTER_CPUS`.
3. Redeploy. Il servizio non ha dominio né porte: parla solo con core-api.
4. Controllo: log del container `forecaster` → `model … loaded`.

### Server senza internet

Su una macchina con internet:

```bash
pip install huggingface_hub
huggingface-cli download mistralai/Timestral-28M --local-dir Timestral-28M
# copia la cartella sul server (config.json + model.safetensors)
```

Sul server:

```bash
make forecast-import-model DIR=./Timestral-28M
# nel .env:
TIMESTRAL_MODEL=/models/Timestral-28M
HF_HUB_OFFLINE=1
make forecast-up
```

L'immagine va costruita o scaricata (GHCR) dove c'è rete e poi caricata con
`docker save` / `docker load`.

### Come verificare che lo usi davvero

- Pagina **Analisi → Previsioni**: in alto *Motori: statistico · Timestral*.
- Dettaglio di un tag: *Motore: timestral · mistralai/Timestral-28M* sui tag
  dove ha fatto meglio del motore statistico (sugli altri resta *statistical*:
  è voluto).
- Prometheus: `openedge_forecast_results_total{engine="timestral"}` cresce;
  `openedge_forecast_engine_errors_total{engine="timestral"}` resta fermo.
- CLI: `openedge forecast list` stampa `Engines: statistical, timestral`.

### Se qualcosa non va

| Sintomo | Causa probabile | Cosa fare |
|---|---|---|
| `forecast-status`: "Not ready" per minuti | download dei pesi in corso o bloccato | `make forecast-logs`; rete verso huggingface.co, oppure installazione offline |
| log: `could not load model … OSError` | pesi non trovati con `HF_HUB_OFFLINE=1` | controlla `TIMESTRAL_MODEL` e il contenuto del volume |
| container riavviato, `OOMKilled` | RAM insufficiente per il modello | alza `FORECASTER_MEM_LIMIT` o scegli un modello più piccolo |
| motori: solo *statistico* | `FORECASTER_URL` assente o core-api non riavviato | `make forecast-up` riavvia core-api |
| errori `engine_errors_total{engine="timestral"}` | servizio giù o lento | i tag continuano con il motore statistico; vedi i log |

### Spegnere

- Solo il modello: `make forecast-down` (resta il motore statistico).
- Tutte le previsioni: `FORECAST_ENABLED=false` su core-api.
- Per una sola organizzazione: Organizzazioni → Impostazioni → Pagine visibili →
  togli *Previsioni*.

### Licenza

Il codice di inferenza (`timestral`) è Apache-2.0. I pesi sono sotto "Modified
MIT" (file `LICENSE` in ogni repository su Hugging Face). Leggerla prima di
installare presso clienti grandi: se i pesi vengono distribuiti con
l'installazione, i termini valgono per loro.
