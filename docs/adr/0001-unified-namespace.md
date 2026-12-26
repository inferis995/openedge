# ADR 0001: lo Unified Namespace

- Stato: accettata (parte 1; la parte 2 è più sotto e in [0002](0002-sparkplug-on-every-driver.md))
- Data: 2026-12
- Sostituisce: i topic `data/{org}/{site}/{area}/{gateway}/{alias}`

## Contesto

Ogni driver pubblicava i suoi valori su `data/{orgName}/{site}/{area}/{gateway}/{alias}`,
QoS 1, senza retain, con il topic composto da `fmt.Sprintf` in una dozzina di
punti. L'albero descriveva dove un valore veniva *letto* (quale gateway), non
che cosa *è* (quale macchina), quindi spostare un PLC su un altro gateway
cambiava ogni topic della sua macchina. Un client che si collegava dopo non
vedeva nulla finché ogni valore non cambiava. Niente diceva cosa significasse
un valore (unità, limiti, tipo) senza interrogare le API REST, e non c'era
modo di scrivere tramite MQTT con una concessione del broker limitabile per
login.

Nessun sistema esterno era ancora collegato a `data/…`, quindi l'albero viene
sostituito, non duplicato: nulla pubblica o si sottoscrive più a `data/`.

## Decisione

### Un unico albero, costruito e letto in un unico punto

```
uns/{org}/{site}/{area}/{line}/{machine}/{measure}            valore (retain)
uns/{org}/{site}/{area}/{line}/{machine}/{measure}/_meta      metadati della misura (retain)
uns/{org}/{site}/{area}/{line}/{machine}/{measure}/_set       richiesta di scrittura
uns/{org}/{site}/{area}/{line}/{machine}/_meta                metadati della macchina (retain)
uns/{org}/{site}/{area}/{line}/{machine}/_events/{kind}       eventi della macchina (alarm, …)
uns/{org}/{site}/{area}/{line}/{machine}/_state               stato della macchina (retain)
uns/{org}/{site}/{area}/{line}/{machine}/_oee                 OEE della macchina (retain, modulo oee)
uns/{org}/{site}/{area}/{line}/{machine}/_order               ordine di produzione in corso (retain, modulo production_orders, docs/modules/MES.md)
uns/{org}/{site}/{area}/{line}/{machine}/_faults              guasti HVAC attivi e loro costo orario (retain, modulo fdd, docs/modules/BUILDINGS.md)
uns/{org}/{site}/{area}/_events/{kind}                        eventi dell'area (shift, …)
uns/{org}/{site}/{area}/_state                                stato dell'area: il turno (retain)
```

`internal/topics` (`uns.go`) è l'unico codice che costruisce o interpreta
questi topic (`Node.Measure`, `Node.Meta`, `Node.Event`, `ParseUNS`, …).
`internal/uns` decide, dal database, quale topic riceve ogni tag. Tutti i
servizi li usano: i driver, core-api, engine-historian, gli inoltri, la
sincronizzazione edge, il generatore di carico.

### `{org}` è l'id numerico dell'organizzazione

Non il nome né lo slug:

- **Rinominare un'organizzazione non sposta nulla e non rompe nulla.** Le
  concessioni del broker (`uns/{id}/#`) e ogni topic restano come sono.
- **Nulla passa a un successore.** Gli id non vengono mai riutilizzati
  (`SERIAL`), quindi una nuova organizzazione che prende il nome di una
  cancellata non può ereditarne i messaggi con retain né le concessioni. Con
  uno slug sarebbe successo: il broker conserva un messaggio con retain
  finché qualcuno non lo cancella.
- **La concessione è esatta ed economica.** `uns/{id}/#` copre esattamente un
  tenant; nessuna variante del nome, nessun controllo di unicità tra slug.

È la stessa scelta già fatta da `sys/health/{org_id}/…` e
`sys/alarms/{org_id}/…`. Ogni altro livello è un nome: l'albero è fatto per
essere letto dalle persone e dai sistemi che collegano.

### I nomi diventano livelli con `topics.Segment`

`naming.Slug` (spazi iniziali e finali tolti, minuscole, spazi, `_` e `/`
trasformati in `-`), poi reso sicuro per MQTT: `+` e `#` diventano `-`, i
caratteri di controllo (NUL compreso) vengono eliminati, un `$` iniziale
diventa `-`, un nome vuoto diventa `unnamed`.

**Un livello che inizia con `_` appartiene alla piattaforma.** `Segment` non
produce mai un `_` in nessuna posizione (lo slug lo trasforma in `-`), quindi
i livelli riservati (`_meta`, `_set`, `_events`, `_state`, `_oee`,
`_energy`, `_order`, `_faults`, `_unassigned`, `_default`) non possono mai
collidere con un sito, un'area, una linea, una macchina o una misura, comunque
le persone li chiamino, e `ParseUNS` li distingue solo da questo.

### `{line}` e `{machine}`

- **Un tag legato a una macchina** (un asset, `assets`/`asset_tags`, la
  pagina "Macchine") vive sotto la macchina:
  `{machine's site}/{machine's area}/{machine's line}/{machine}/{measure}`.
  Il gateway non c'entra, quindi **spostare un PLC o un tag su un altro
  gateway non cambia il topic dei tag di una macchina** (dimostrato dal
  collaudo).
  - `assets` riceve tre colonne facoltative: `area_id`, `line`,
    `equipment_type`. La linea è una proprietà della macchina (non
    dell'area): minimale, e una linea in pratica è l'insieme delle macchine
    che vi stanno.
  - Una macchina senza linea va sotto `_default`.
  - Una macchina ancora senza area viene **collocata una volta**: la
    sincronizzazione del namespace fissa `assets.area_id` all'area del suo
    primo tag la prima volta che la vede. Da quel momento resta lì,
    qualunque cosa succeda ai gateway.
  - Un tag in più macchine appartiene, per il namespace, a quella con l'id
    più basso (una deve vincere, e sempre la stessa).
- **Un tag senza macchina** vive sotto il suo gateway, come macchina
  segnaposto su una linea segnaposto:
  `{site}/{area}/_unassigned/{gateway}/{measure}`. Il suo topic segue il
  gateway; legarlo a una macchina lo sposta (i vecchi topic vengono
  cancellati, vedi sotto).
- **Due tag di una macchina i cui nomi si riducono allo stesso livello**
  condividerebbero un topic e si sovrascriverebbero il valore con retain. Il
  primo per id tiene il nome, gli altri ricevono `_{tag id}` dopo di esso
  (`pressure_42`): `_` non può comparire in un nome, quindi neanche questo
  può collidere.

Rinominare un sito, un'area, una linea, una macchina o un tag cambia i topic:
sono nomi, per scelta. La sincronizzazione cancella quelli vecchi.

### Stato con retain

Ogni valore è pubblicato **con retain**, QoS 1 (`uns.PublishValue`): un
client che si collega legge subito il valore corrente di ogni misura. Il
payload è il `models.TagPayload` della piattaforma (`tag_id`, `org_id`, `v`,
`ts`, `q` e, quando la qualità non è buona, il motivo `qr`), lo stesso che
leggono l'historian e core-api; l'unità e il resto stanno in `_meta`. Il campo
facoltativo `sts` porta l'ora del dispositivo in microsecondi quando il
protocollo la fornisce (IEC 104, DNP3, OPC UA): chi non lo conosce lo ignora,
un payload senza `sts` vale come prima ([SOE.md](../modules/SOE.md)).

Un messaggio con retain resta sul broker finché non viene cancellato, quindi
i topic che non nominano più nulla vanno cancellati (un payload vuoto con
retain):

- la **sincronizzazione del namespace** di core-api (`uns.Syncer`) registra
  ogni topic con retain che conosce in `uns_retained` (nessuna chiave
  esterna: la riga deve sopravvivere al suo tag);
- un passaggio calcola ciò che la configurazione richiede, cancella ciò che è
  registrato ma non più richiesto, e pubblica i metadati cambiati (digest,
  così un passaggio che non cambia nulla non pubblica nulla);
- un tag che si è spostato riceve subito il suo ultimo valore (da Redis)
  ripubblicato sul nuovo topic, al suo gateway viene chiesto di ricaricare, e
  il vecchio topic viene cancellato **due volte** (di nuovo 10 s dopo, nel
  caso il driver abbia pubblicato ancora una volta prima di ricaricare);
- un valore che arriva sul vecchio nome di un tag appena rinominato vale come
  gli altri (è della stessa organizzazione, e nessun altro tag vive lì); il
  topic su cui non vive più nessuno, anche se non è mai stato registrato
  perché due modifiche si sono seguite, viene cancellato dopo gli stessi 10 s;
- un passaggio gira all'avvio, ogni 5 minuti, e mezzo secondo dopo ogni
  modifica riuscita tramite le API a tag, gateway, macchine, siti, aree,
  organizzazioni o regole di allarme (un middleware gin; le scritture verso
  le macchine sono escluse). Le organizzazioni che non esistono più vengono
  cancellate per intero;
- i passaggi su una stessa organizzazione sono serializzati tra i server da
  un advisory lock di Postgres, e saltati su uno standby (database in sola
  lettura) o senza broker.

### Metadati

Pubblicati con retain da core-api (la sincronizzazione), mai da un edge:

- `…/{measure}/_meta`: `tag_id`, nome, unità, tipo di dato, decimali,
  `min`/`max` (l'intervallo ingegneristico quando il tag è scalato),
  `limits` (le sue regole di allarme), `protocol` (il tipo di driver del
  gateway), `address`, `historized`, `machine`, `topic`;
- `…/{machine}/_meta`: nome, descrizione, `type` (il tipo di equipment, o
  `gateway` per la macchina segnaposto), id dell'asset o del gateway, e i suoi
  `points` (misura, id del tag, nome, unità, tipo di dato).

### Eventi

`uns.PublishEvent` pubblica gli eventi **senza retain** (un evento è una
notizia; lo stato è nei valori, la storia nella piattaforma). Le transizioni
di allarme sono ora pubblicate sotto la macchina dell'allarme,
`…/{machine}/_events/alarm`:
`{event_id, tag_id, measure, status, previous, alarm_type, severity, message,
value, threshold, by, ts}`: `ACTIVE` (da `NORMAL`), `CLEARED`,
`ACKNOWLEDGED` (da chi). La parte 2 aggiunge lo stato della macchina, il suo
OEE, il turno e le ricette (sotto). Il flusso degli allarmi
(docs/modules/ALARMS.md) aggiunge, mantenendo tutti i campi sopra, lo `state`
e il `previous_state` ISA-18.2, la `transition` (raise, clear, ack, close,
shelve, unshelve, suppress, unsuppress, out_of_service, return_to_service,
escalate), `priority`, `comment`, `until` ed `escalation_level`.

### Scritture: `…/{measure}/_set`

core-api si sottoscrive all'albero ed esegue una richiesta di scrittura dopo
gli stessi controlli di ogni altro percorso di scrittura (il tag su quel
topic, il suo gateway accetta scritture, il valore è compatibile con il tag e
con il suo intervallo ingegneristico), la registra nell'audit come
`uns:org-{id}` e la passa al driver su `cmd/write/{gateway}`. Il payload è
`{"value": x, "ts": ms}` (anche `v`, `timestamp`) oppure il valore nudo.

Chi può pubblicarne una lo decide **il broker**:

- un login esterno riceve la concessione di scrittura solo quando un
  amministratore lo stabilisce (`can_write` su `mqtt_external_clients`,
  `POST /api/organizations/{id}/mqtt-clients/{clientId}/write`, il pulsante
  con la penna in Organizzazioni → Infrastruttura → MQTT): un ruolo dynsec
  separato, `org-{id}-writer-role`, che invia solo
  `uns/{id}/+/+/+/+/+/_set`;
- una richiesta di scrittura **non resta mai con retain**: core-api cancella
  il topic `_set` appena riceve una richiesta. Una pubblicata con il flag
  retain arriva come messaggio live (MQTT toglie il flag nella consegna a un
  sottoscrittore esistente), viene eseguita una volta e rimossa; una
  riproposta dal broker alla (ri)sottoscrizione (flag retain impostato) viene
  rifiutata, registrata nell'audit e rimossa. Un setpoint non viene mai
  rinviato a un riavvio.

### Concessioni del broker

- **Login in sola lettura** (la web UI, sistemi esterni): si sottoscrivono e
  ricevono solo `uns/{org}/#` (la sottoscrizione all'albero di un'altra
  organizzazione, o a `uns/#`, viene rifiutata del tutto), tranne le
  richieste di scrittura, che un lettore non ha motivo di vedere.
- **Concessione di scrittura**: come sopra.
- **Il login edge/driver** di un'organizzazione: pubblica solo valori, cioè
  topic alla profondità di un valore (`uns/{org}/+/+/+/+/+`), tranne ciò che
  una macchina dice di sé (`_meta`, `_state`, `_oee`, `_order`, `_faults`);
  mai metadati, eventi o richieste di scrittura.
- **I servizi della piattaforma** mantengono il proprio account (invariato).
- core-api e l'historian accettano un valore solo sul **topic del suo tag**
  (`uns.Directory.Check`): il login di un'organizzazione che pubblica l'id di
  un tag di un'altra organizzazione sotto il proprio albero non raggiunge
  nulla.

### Edge box (sincronizzazione edge)

Una edge box non replica le macchine, quindi non può calcolare i topic. La
configurazione che scarica porta il topic di ogni tag (`uns_topics`), salvato
in `uns_topic_pins` e usato così com'è dai driver della edge box. Quando un
pin cambia, la edge box cancella il vecchio topic sul proprio broker
(altrimenti il bridge restituirebbe alla piattaforma il vecchio valore con
retain a ogni riconnessione) e chiede al driver del gateway di ricaricare. Il
bridge porta `uns/# out`.

### Inoltri

Un inoltro verso un broker esterno porta l'albero del namespace sotto il
proprio prefisso: `{prefix}{site}/{area}/{line}/{machine}/{measure}`
(`topics.Relative`), con il filtro per sito/area/gateway come prima.

### Invariato

I topic `sys/…` e i comandi di scrittura `cmd/…` sono come prima. Sparkplug
B segue il namespace dalla parte 2: [0002](0002-sparkplug-on-every-driver.md).

## Conseguenze

- Una funzione per forma; un topic non può divergere tra chi pubblica e chi
  consuma.
- Un client appena collegato riceve subito lo stato dell'impianto; uno SCADA
  si può configurare dal solo `_meta`.
- Il broker conserva un messaggio con retain per misura e due per tag con
  metadati: circa 200 byte ciascuno, 40 MB per 100.000 tag. Il test di carico
  è stato eseguito con i valori con retain attivi
  (docs/deploy/HIGH_AVAILABILITY.md).
- La cancellazione dei messaggi con retain dipende dalla sincronizzazione di
  core-api; un topic pubblicato da qualcosa che la sincronizzazione non ha
  mai registrato non viene cancellato.
- Rinominare un sito, un'area o una macchina cambia i topic; i consumatori
  che si sottoscrivono per nome vedono il nuovo albero, quelli che si
  sottoscrivono a `uns/{org}/#` vedono comunque tutto.

## Parte 2

### Sparkplug B su ogni driver

[ADR 0002](0002-sparkplug-on-every-driver.md): group `org-{org}`, edge node
`{gateway}_{id}`, device = il livello macchina, metric = il livello misura con
l'id del tag come alias.

### Macchine e aree

Pubblicati da core-api (`services/core-api/uns_events.go`), registrati dalla
sincronizzazione come i metadati, così che una macchina o un'area rinominata o
eliminata li veda cancellati:

- `…/{machine}/_state`, con retain: `{asset_id, machine, state, since,
  source, tag_id, value, reason, by, shift, ts}`. Dal **tag di stato** della
  macchina (`assets.state_tag_id`: `running` quando è true, `stopped` quando
  è false, `unknown` con qualità cattiva) oppure, per una macchina che non ne
  ha uno, dalle **API**: `PUT /api/uns/machines/{id}/state {"state":
  "setup", "reason": "…"}` (amministratori; una parola di 2–32 lettere,
  conservata in `uns_machine_states`, registrata nell'audit come
  `machine.state`). Una macchina con un tag di stato risponde 409: decide il
  suo tag. Ogni cambio è anche un evento, `…/{machine}/_events/state`.
- `…/{machine}/_oee`, con retain, ogni minuto: l'OEE di ogni profilo
  attivo, sotto la macchina del suo primo tag (prodotto, tempo di marcia,
  buoni), sulla finestra del profilo: `oee`, `availability`, `performance`,
  `quality` (`null` quando non sono noti; `missing` elenca i fattori che non
  entrano nell'OEE), i minuti pianificati e in marcia, la parte nota del tempo
  pianificato (`coverage`), i pezzi, l'obiettivo; una macchina con più
  profili porta gli altri in `others`. **Solo per le organizzazioni con il
  modulo `oee` attivo**: è un modulo verticale ([OEE.md](../modules/OEE.md)).
- `…/{site}/{area}/_state`, con retain: il turno in cui si trova l'area
  (`{shift: {id, name, start, end} | null, ts}`, dai turni
  dell'organizzazione), e `…/{site}/{area}/_events/shift` quando cambia. Lo
  `_state` delle macchine porta anche il turno.
- `…/{site}/_energy` e `…/{site}/{area}/_energy`, con retain: il riepilogo
  energetico di un sito e di un'area (l'energia di oggi per vettore con costo
  e CO₂, la potenza e la previsione al quarto d'ora dei contatori
  sorvegliati), pubblicato dai job energetici di core-api. **Solo per le
  organizzazioni con il modulo `energy` attivo**
  ([ENERGY.md](../modules/ENERGY.md)).
- `…/{machine}/_events/recipe`: una ricetta caricata sui tag della macchina
  (`recipe_id`, `recipe`, `run_id`, `status`, `by`, `tag_ids`): il contesto
  di produzione di cui dispone la piattaforma. Non esiste una tabella di
  ordini di lavoro da cui pubblicare.

### L'explorer

`GET /api/uns/tree?path=site/area/line/machine` elenca un livello
dell'albero (le misure con il valore corrente da Redis), `?q=` cerca tra le
misure, `GET /api/uns/node?path=…` dà i dettagli di una macchina o di una
misura (metadati, stato, topic, allarmi). La pagina *Unified Namespace* della
web UI (core, menu Impianto) lo esplora a richiesta con i valori live dal
WebSocket in tempo reale; `openedge uns tree|node` e il tool MCP
`browse_uns` leggono le stesse API. Area, linea e tipo di equipment delle
macchine si scelgono nel modulo della macchina (Previsioni → Macchine).

### Una prima sincronizzazione più veloce

Il primo passaggio pubblica lo `_meta` di ogni misura e di ogni macchina:
100.000 documenti per 100.000 tag. Uscivano uno alla volta, ciascuno in
attesa del suo PUBACK. Ora escono a blocchi (`mqtt.Client.PublishBatch`, fino
a 1.000 in volo); lo stesso per le cancellazioni. Misurato con
`test/load/loadgen -tags 100000 -sync` (Postgres e Mosquitto locali, un
passaggio di core-api, `uns_retained` vuota), due esecuzioni ciascuno:

| | passaggio intero | pubblicazione | al secondo |
|-|-----------:|-----------:|-----------:|
| uno alla volta | 18,7 s, 18,8 s | 15,8 s, 10,5 s | 5.300 |
| a blocchi      |  9,7 s,  9,8 s |  5,9 s,  5,8 s | 10.200 |

Il resto del passaggio è il database: leggere e collocare i tag (1,7 s) e
registrare i 200.000 topic che conosce (1,8 s). Un secondo passaggio senza
nulla da fare richiede 1,9 s.

### Guasti e ordini di lavoro

Gli edifici avanzati (docs/modules/BUILDINGS.md, docs/modules/CMMS.md)
pubblicano sotto la macchina a cui è collegata un'unità HVAC o un cespite in
manutenzione:

- `…/{machine}/_faults`, con retain: i guasti attivi della macchina con il
  loro costo orario totale (`count`, `cost_per_hour`, `currency`,
  `faults[]`: id, unità, regola, nome, gravità, da quando, costo), dal modulo
  FDD; registrato dalla sincronizzazione del namespace con le altre foglie
  della macchina, così che una macchina rinominata o eliminata lo veda
  cancellato; il login edge non può pubblicarlo.
- `…/{machine}/_events/fault`: un guasto aperto o rientrato (`fault_id`,
  `equipment`, `rule`, `name`, `source` regola o appreso, `event`, `status`,
  `severity`, `cost_per_hour`, `confidence`, `since`, `ts`).
- `…/{machine}/_events/workorder`: un ordine di lavoro creato o spostato
  (`work_order_id`, `number`, `title`, `event`, `status`, `previous`,
  `priority`, `source`, `source_ref`, `assignee`, `asset`, `ts`), dal CMMS.

`_faults` è un livello riservato come gli altri: `Segment` non lo produce
mai, `ParseUNS` lo legge come `KindFaults`.
