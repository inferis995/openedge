# Risorse e prenotazioni

Modulo `resources`, pacchetto **Edifici/BMS**. Una **risorsa** è qualunque cosa
si prenoti: una sala riunioni, una banchina di carico, una camera, un
laboratorio, un ormeggio, un gate. Il modulo la prepara prima di ogni
prenotazione e la spegne dopo, addebita al cliente i servizi usati nel
frattempo e ne ricava i dati di utilizzo.

| Risorsa | Cosa si comanda | Servizi addebitati |
|---|---|---|
| sala riunioni | clima, luci | di solito nessuno |
| banchina di carico | preraffreddamento, riscaldamento della ribalta | corrente per i gruppi frigo dei mezzi, celle |
| camera | ventilconvettore in comfort | energia |
| laboratorio | ricambi d'aria | gas tecnici, vuoto, ore di uno strumento |
| ormeggio, gate | colonnina, climatizzazione | corrente da terra, acqua, aria |

Sono esempi: che cos'è una risorsa, come si chiamano i suoi servizi e da dove
arrivano le prenotazioni sono configurazione.

Il modulo non ha un motore di scrittura suo. I comandi passano dal percorso di
scrittura della piattaforma, il report mensile è un modello di report, il
prezzo dell'energia può venire dal pacchetto Energia.

- Codice: [`internal/resources`](../../internal/resources), handler in
  [`internal/handlers/resources.go`](../../internal/handlers/resources.go),
  route e job in
  [`services/core-api/resources.go`](../../services/core-api/resources.go),
  tabelle in [`internal/db/buildings.go`](../../internal/db/buildings.go).
- Pagine: `/resources` (le risorse), `/resources/bookings` (le prenotazioni),
  `/resources/charges` (addebiti e risparmio).

## Risorse o occupazione degli spazi

| | [Occupazione](OCCUPANCY.md) (`occupancy`) | Risorse (`resources`) |
|---|---|---|
| Domanda | chi c'è **adesso** | che cosa è **prenotato** |
| Fonte | sensori: contapersone, presenza, badge, Wi-Fi | prenotazioni: a mano, da file, da un altro sistema |
| Azione | scenario o forzatura quando lo stato cambia | acceso prima della prenotazione, spento dopo |
| Dati | persone, ore occupate, mancate presenze | addebiti per cliente, risparmio, utilizzo |

I due moduli sono separati e non si scambiano le prenotazioni. Una sala che va
climatizzata mezz'ora prima della riunione è una risorsa. Una sala che si
spegne quando esce l'ultima persona è uno spazio. Se serve l'una e l'altra
cosa, non si comanda lo stesso punto dai due moduli: vincerebbe l'ultimo che
scrive.

## Primi passi

1. **Impostazioni**: fuso orario, anticipo, ritardo, prezzo dell'energia. Senza
   salvarle valgono i valori predefiniti della tabella sotto.
2. **Servizi** (facoltativi): codice, nome, tariffa oraria, prezzo del kWh.
3. **Risorse**: codice, nome, tag di comando, servizi con i loro tag.
4. **Prenotazioni**: una a mano per provare, poi un connettore o l'invio con
   una chiave API.
5. Aprire il piano della risorsa: mostra prenotazioni, finestre e comandi.

> **Una risorsa con un tag di comando è comandata appena salvata.** Se non è
> prenotata riceve subito il comando di spento. Per configurarla senza
> comandare nulla, salvarla con `enabled: false` e attivarla quando le
> prenotazioni ci sono.

### Le impostazioni

| Campo | Predefinito | |
|---|---|---|
| `timezone` | `Europe/Rome` | il fuso in cui si leggono gli orari senza fuso e l'orario fisso |
| `lead_min` | 30 | anticipo: minuti di accensione prima della prenotazione |
| `lag_min` | 10 | ritardo: minuti prima dello spegnimento dopo la fine |
| `default_min` | 60 | durata di una prenotazione che porta solo l'inizio o solo la fine |
| `merge_gap_min` | 20 | due finestre distanti al massimo così sono una sola |
| `price_kwh` | 0,20 | prezzo dell'energia quando il pacchetto Energia non ne dà uno |
| `currency` | `EUR` | |
| `energy_tag_id` | nessuno | un contatore di energia, per i kWh per persona |

Anticipo, ritardo e intervallo vanno da 0 a 10080 minuti (7 giorni); la durata
predefinita da più di 0 a 10080. Cambiare la durata predefinita sposta le
prenotazioni non ancora finite che portano un solo orario, non quelle passate.

## La risorsa

| Campo | |
|---|---|
| `code` | unico nell'organizzazione, salvato in maiuscolo: `sala 3` è `SALA 3`. È ciò che la prenotazione nomina |
| `name`, `kind`, `site_id` | nome, tipo (parola libera: sala, banchina, ormeggio…), sito |
| `command_tag_id` | il punto da comandare, di qualsiasi protocollo. Senza, la risorsa ha solo prenotazioni e addebiti |
| `on_value`, `off_value` | i valori di acceso (1) e spento (0), in unità ingegneristiche; per un tag BOOL conta se sono diversi da zero |
| `off_mode` | `write` scrive il valore di spento; `release` rilascia il comando, e un punto BACnet torna al suo programma orario o al valore di riposo |
| `lead_min`, `lag_min` | anticipo e ritardo propri; vuoti, quelli delle impostazioni |
| `power_kw` | quanto assorbe da accesa: serve al risparmio |
| `fixed_start`, `fixed_end` | l'orario che terrebbe senza prenotazioni (`05:00`–`23:00`): la base del risparmio e dell'utilizzo. Una fine prima dell'inizio passa la mezzanotte |
| `avail_tag_id` | un tag a 1 finché la risorsa è utilizzabile |
| `services` | i servizi offerti, ognuno con il tag di marcia, il tag di potenza (kW) o entrambi |
| `enabled` | spenta, la risorsa non riceve comandi e non conta nell'utilizzo |

`release` è solo per i punti BACnet. Con un altro protocollo si lascia
`write`: il driver non esegue un rilascio, e il comando risulterebbe inviato.

Cambiare il codice di una risorsa porta con sé le sue prenotazioni. Il sistema
esterno va aggiornato insieme: la lettura successiva rimetterebbe il codice
vecchio. Cancellare una risorsa lascia le sue prenotazioni e cancella il
registro dei suoi comandi. Nel CMMS un cespite può indicare la risorsa a cui
appartiene (`resource_id`, [CMMS.md](CMMS.md)).

## La finestra

La **finestra** è l'intervallo in cui la risorsa deve essere accesa. Si ricava
in due passaggi.

**1. Quando la prenotazione occupa la risorsa.** Ogni prenotazione può portare
orari previsti (`start`, `end`), stimati (`estimated_*`) ed effettivi
(`actual_*`). Vale il migliore: l'effettivo, altrimenti lo stimato, altrimenti
il previsto.

| La prenotazione ha | Occupa la risorsa |
|---|---|
| inizio e fine | dall'uno all'altra |
| un inizio più tardi del previsto e la sola fine prevista | la fine slitta dello stesso ritardo |
| un inizio più presto del previsto | la fine resta quella prevista |
| solo l'inizio | dall'inizio per `default_min` |
| solo la fine | da `default_min` prima, fino alla fine |

**2. La finestra.** Comincia `lead_min` prima e finisce `lag_min` dopo. Le
finestre che si sovrappongono, o distano al massimo `merge_gap_min`, sono unite:
spegnere per pochi minuti costa più di quanto fa risparmiare. Le prenotazioni
annullate non chiedono nulla.

Con i valori predefiniti (30, 10, 20 minuti):

| Prenotazioni | Finestre |
|---|---|
| 09:00–10:00, 11:00–12:00, 14:00–15:00 | 08:30–12:10 (due prenotazioni: 20 minuti tra l'una e l'altra), 13:30–15:10 |
| 14:00–16:00, inizio stimato 14:45 | 14:15–16:55 |

Una prenotazione che si prolunga senza che nessuno lo dica finisce all'ora
prevista, e la risorsa si spegne dopo il ritardo. Per tenerla accesa si aggiorna
`estimated_end`, oppure si forza la risorsa a mano.

Internamente ogni orario è un istante. Una prenotazione a cavallo di un cambio
dell'ora dura quanto dura.

## I comandi

Ogni 30 secondi (`OPENEDGE_RESOURCES_TICK`), sul server attivo, il modulo
confronta lo stato in cui ogni risorsa deve essere con l'ultimo comando riuscito.
Se sono diversi manda il comando. Il controllo parte subito dopo una
prenotazione salvata o importata, una forzatura, una modifica di risorsa o
impostazioni.

Il comando segue il percorso di scrittura della piattaforma:

- il gateway deve accettare scritture; su BACnet vale la sua priorità di
  scrittura;
- il valore è riportato alla scala del dispositivo;
- gli **interblocchi** possono rifiutarlo ([SEQUENCES.md](SEQUENCES.md)). Un
  rilascio non porta un valore e non passa da loro;
- l'audit lo registra come `resources:org-{id}`, azione `tag.write` o
  `tag.release`.

Il registro dei comandi (`GET /api/resources/actions`) dice azione, motivo
(`booking` con la prenotazione, oppure `manual:<utente>`), esito e dettaglio.

### Forzatura a mano

`PUT /api/resources/{id}/mode` tiene la risorsa accesa o spenta, qualunque cosa
sia prenotata:

```json
{"mode": "on", "until": "2026-12-14T20:00:00+01:00"}
```

Senza `until` dura finché qualcuno non rimette `auto`. Alla scadenza la risorsa
torna alle prenotazioni da sola. La può usare ogni membro dell'organizzazione e
resta nell'audit (`resources.mode`).

### Quando un comando fallisce

Un comando rifiutato o non inviato si ritenta a ogni giro. Finché fallisce allo
stesso modo resta **una riga sola** nel registro: `attempts` conta i tentativi e
`at` è l'ultimo. Le cause tipiche sono il gateway che non accetta scritture, un
interblocco, un valore fuori scala, il broker non raggiungibile. Non si apre un
allarme: il motivo è nel registro della risorsa.

**Scritture firmate (pacchetto Compliance).** I comandi partono senza nessuno
che firmi. Una risorsa il cui tag di comando richiede la firma elettronica per
le scritture ([COMPLIANCE.md](COMPLIANCE.md)) è rifiutata al salvataggio (400).
Se la firma viene richiesta dopo, ogni comando e ogni rilascio verso quel tag è
rifiutato, compresi quelli di una forzatura a mano; l'audit lo registra come
fallito e il dispositivo non viene toccato. Si sceglie un altro tag, o si toglie
il tag da quelli con firma.

## Le prenotazioni a mano

Ogni membro dell'organizzazione può inserire e cambiare una prenotazione;
cancellarla dall'elenco spetta agli amministratori.

```bash
curl -X POST "$OPENEDGE_URL/api/resources/bookings" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: 1" -H 'Content-Type: application/json' \
  -d '{"resource": "SALA 3", "title": "Consiglio", "customer": "Studio Verdi", "people": 12,
       "start": "2026-12-14T09:00:00+01:00", "end": "2026-12-14T10:30:00+01:00"}'
```

- Serve almeno un orario. Una fine che non viene dopo l'inizio è rifiutata (400).
- Senza `external_id` il sistema ne assegna uno. Con un `external_id` già
  presente la prenotazione viene **aggiornata**, solo nei campi inviati; `null`
  svuota un campo.
- La risposta è 201 per una nuova e 200 per una cambiata, con `new` e
  `overlaps`.
- **Le sovrapposizioni si segnalano, non si rifiutano.** `overlaps` elenca le
  altre prenotazioni della stessa risorsa nello stesso tempo (al massimo 20).
  Una risorsa può essere condivisa, e decide chi prenota.
- Per annullare: `PUT /api/resources/bookings/{id}` con `{"cancelled": true}`.
  La prenotazione resta nell'elenco e nel conteggio delle annullate.
- Una prenotazione può nominare una risorsa che non esiste ancora: vale quando
  la risorsa viene creata con quel codice.

## I connettori

Un connettore legge le prenotazioni di un altro sistema: un gestionale delle
sale, il software dell'albergo, le finestre di scarico del trasportatore.

| Tipo | Come arrivano |
|---|---|
| `csv` | un file caricato con `POST /connectors/{id}/import` (corpo della richiesta o campo multipart `file`), oppure inviato con una chiave API |
| `rest` | JSON letto da `url` ogni `interval_min` minuti (1–1440), oppure caricato o inviato con una chiave API |

`POST /connectors/{id}/run` legge subito l'URL. Senza `interval_min` la lettura
non parte da sola. Un connettore disattivato non legge da solo e non accetta
invii; `run` e `import` restano possibili. `last_run_at` e `last_status` dicono
com'è andata l'ultima lettura.

**CSV**: UTF-8 con la riga di intestazione, separatore `;` (predefinito), `,`,
tabulazione o `|`. Maiuscole e minuscole nei nomi delle colonne non contano.
**JSON**: l'elenco sta in `items_path`, un percorso con i punti (`data.items`);
vuoto se il documento è già un elenco.

**Segreto**: si invia come `Authorization: Bearer …`, o nell'intestazione
`auth_header` con il prefisso `auth_prefix`. È salvato cifrato e non viene mai
restituito (`has_secret` dice se c'è). L'URL segue la policy delle connessioni in
uscita ([MES.md](MES.md#connessioni-in-uscita)): mai questo server né i servizi
di metadati del cloud, e le reti private solo se l'installazione le ammette.

### La mappatura

`mapping` dice, per ogni campo, la colonna del CSV o la chiave del JSON (anche
annidata: `room.code`). Un campo non mappato si legge dalla colonna con il suo
stesso nome. Fanno eccezione i quattro degli eventi, letti solo se `event` è
mappato. I nomi sono in `GET /api/resources/fields`:

| Campi | |
|---|---|
| `external_id` | il nome della prenotazione nell'altro sistema. Obbligatorio |
| `title`, `resource`, `customer`, `people`, `status`, `cancelled` | |
| `date` | il giorno, per le colonne che portano solo l'ora |
| `start`, `end`, `estimated_start`, `estimated_end`, `actual_start`, `actual_end` | |
| `event`, `time`, `estimated`, `actual` | per le liste con una riga per evento |

**Identificativi composti.** Se nessuna colonna da sola identifica la
prenotazione se ne uniscono più d'una con `+`: `"external_id": "sala+data"`. Se
una delle colonne è vuota il record è un errore.

**Una riga per evento.** Molte liste hanno una riga per l'arrivo e una per la
partenza. Si mappa `event` alla colonna che lo dice; `time`, `estimated` e
`actual` sono gli orari di quel lato. Le due righe con lo stesso identificativo
compongono una sola prenotazione:

```
targa;data;tipo;ora;ora_stimata;banchina;vettore
AB123CD;14/12/2026;IN;14:00;14:45;B3;Rossi Trasporti
AB123CD;14/12/2026;OUT;16:00;;B3;Rossi Trasporti
```

```json
{"name": "Scarichi", "kind": "csv", "config": {"delimiter": ";", "format": {}},
 "mapping": {"external_id": "targa+data", "resource": "banchina", "customer": "vettore",
             "event": "tipo", "date": "data", "time": "ora", "estimated": "ora_stimata"}}
```

Il risultato è la prenotazione `AB123CD|14/12/2026` su `B3`, prevista
14:00–16:00 e stimata dalle 14:45.

Ogni riga si legge da sola: l'ora vale nel giorno della sua colonna `date`. Se
le soste passano la mezzanotte, la riga di partenza deve portare il giorno della
partenza, e l'identificativo non può contenere quella data (`targa+data` darebbe
due prenotazioni): serve un numero di viaggio o di prenotazione.

### I formati

`config.format` serve solo se i valori non sono quelli usuali. Le parole date
sostituiscono quelle predefinite; maiuscole e minuscole non contano.

| Campo | |
|---|---|
| `time_layout`, `date_layout` | un formato in notazione Go (`02.01.2006 15:04`), provato prima di quelli usuali |
| `start_values`, `end_values` | le parole di `event`. Predefinite: `IN`, `START`, `ARRIVAL`, `CHECKIN`, `INGRESSO`, `ARRIVO`, `INIZIO`… e `OUT`, `END`, `DEPARTURE`, `CHECKOUT`, `USCITA`, `PARTENZA`, `FINE`… |
| `cancel_values` | gli stati che annullano. Predefiniti: `CANCELLED`, `CNL`, `DELETED`, `ANNULLATA`, `CANCELLATA`, `DISDETTA`… |

Orari letti senza configurare nulla: RFC 3339 (`2026-12-14T09:00:00+01:00`),
`2026-12-14T09:00:00`, `2026-12-14 09:00`, `14/12/2026 09:00`, l'ora Unix in
secondi o millisecondi (se `time_layout` è vuoto), e la sola ora (`09:00`,
`0900`) insieme a `date`. Un orario senza fuso è nel fuso delle impostazioni.

La sola ora trova da sé il giorno giusto. Una fine alle 02:00 di una
prenotazione che inizia alle 22:00 è del giorno dopo. Una stima alle 00:20 per
le 23:50 anche.

### Aggiornamenti, annullamenti, assenze

- Importare due volte la stessa lista non cambia nulla: il risultato conta
  record letti, prenotazioni nuove, cambiate, invariate ed errori.
- Un record cambia **solo i campi che porta**. Una cella vuota non cancella il
  valore già presente.
- **Una prenotazione che sparisce dalla lista resta valida.** L'assenza non dice
  nulla: una lista può coprire solo la giornata, o arrivare a metà. Per annullare
  il sistema la invia con `cancelled` vero, o con uno `status` tra quelli che
  annullano. Uno stato diverso, dopo, la riattiva.
- Una modifica a mano su una prenotazione letta da un connettore dura fino alla
  lettura successiva, che rimette i campi che la lista porta. Si corregge
  nell'altro sistema.
- Un record sbagliato non ferma gli altri: è contato negli errori, con il motivo
  nelle note (le prime 50).

## Inviare le prenotazioni con una chiave API

Il sistema che tiene le prenotazioni può inviarle da sé, con una chiave API
dell'organizzazione (Impostazioni › Sicurezza › Chiavi API). Se conosce i nomi
dei campi di OpenEdge non serve un connettore:

```bash
curl -X POST https://openedge.example.com/api/resources/ingest/bookings \
  -H 'X-API-Key: oe_xxxxxxxx_…' -H 'Content-Type: application/json' \
  -d '[{"external_id": "PRN-1041", "resource": "LAB 2", "title": "Prove di trazione",
        "customer": "Bianchi Srl", "people": 3,
        "start": "2026-12-14T14:00:00+01:00", "end": "2026-12-14T18:00:00+01:00"},
       {"external_id": "PRN-1038", "cancelled": true}]'
```

```json
{"records": 2, "created": 1, "updated": 1, "unchanged": 0, "errors": 0}
```

Una prenotazione o un elenco di al massimo 1000. `external_id` è obbligatorio.
Un campo sconosciuto fa rifiutare l'intero invio (400); una prenotazione
sbagliata è contata negli errori e le altre entrano.

Se il sistema invia un documento nel **suo** formato, lo manda a
`POST /api/resources/ingest/connectors/{id}`: vale la mappatura del connettore.
Un connettore disattivato risponde 409.

## Servizi e addebiti

Un **servizio** è ciò che si misura e si addebita: corrente, aria compressa,
acqua refrigerata, le ore di una macchina. Ha una tariffa oraria
(`rate_per_hour`) e un prezzo del kWh (`price_kwh`; vuoto, quello
dell'organizzazione). Ogni risorsa che lo offre indica dove si misura.

Una **sessione** è un intervallo in cui il servizio ha funzionato:

- con il tag di marcia, finché è sopra 0,5;
- con il solo tag di potenza, finché è sopra 0,5 kW;
- l'energia è l'integrale della potenza. Senza tag di potenza ci sono solo le
  ore.

Ogni sessione va **tutta** alla prenotazione della stessa risorsa con cui si
sovrappone di più, con un margine pari all'anticipo prima e dopo. Le annullate
non contano. Il costo è energia × prezzo + ore × tariffa.

Esempio: la banchina `B3` è di Rossi Trasporti dalle 14:00 alle 16:00.

| Servizio | Sessione | Ore | kWh | Energia | Tempo | Totale |
|---|---|---|---|---|---|---|
| Corrente (prezzo dell'organizzazione 0,20, nessuna tariffa) | 13:50–16:05 a 8 kW | 2,25 | 18 | 3,60 € | 0 € | 3,60 € |
| Preraffreddamento (0,25 al kWh, 4 € l'ora) | 14:10–15:40 a 12 kW | 1,5 | 18 | 4,50 € | 6,00 € | 10,50 € |
| | | | | 8,10 € | 6,00 € | **14,10 €** |

`GET /api/resources/charges?from=&to=` dà il totale per cliente, per
prenotazione e l'elenco delle sessioni. Il cliente vuoto, mostrato come **Non
attribuito**, raccoglie le sessioni che nessuna prenotazione copre e quelle di
prenotazioni senza cliente.

- Il cliente è un testo: `Rossi` e `Rossi Srl` sono due clienti.
- Una sessione aperta all'inizio o alla fine del periodo è tagliata lì.
- Gli addebiti si calcolano al momento, con le tariffe e le risorse di oggi.
  Cambiare una tariffa cambia anche i mesi passati, e togliere un servizio da una
  risorsa, o cancellare la risorsa, ne toglie gli addebiti: per fissarli si
  archivia il report mensile. Un servizio ancora offerto da una risorsa non si
  può cancellare (400).

### Il prezzo dell'energia

| `price_source` | |
|---|---|
| `energy` | il modulo Energia è attivo e una tariffa elettrica dell'organizzazione è valida ([ENERGY.md](ENERGY.md)): il prezzo a metà del periodo richiesto |
| `configured` | altrimenti, `price_kwh` delle impostazioni |

È **un prezzo solo per tutto il periodo**. Con una tariffa a fasce è quello della
fascia di quel momento, non la media: per addebiti esatti si dà al servizio il
suo prezzo.

## Il risparmio

`GET /api/resources/savings?from=&to=` confronta, per ogni risorsa con un tag di
comando, le ore di marcia con quelle dell'orario fisso.

- **Ore risparmiate** = ore fisse − ore di marcia. Negative se la risorsa ha
  lavorato di più.
- **kWh** = ore risparmiate × `power_kw`. **Costo** = kWh × prezzo dell'energia.
- **%** = ore risparmiate / ore fisse.

Una sala accesa 08:30–12:10 e 13:30–15:10 (5,33 ore) che terrebbe l'orario
07:00–20:00 (13 ore) risparmia 7,67 ore, il 59%. A 6 kW e 0,20 al kWh sono
46 kWh e 9,20 €.

`basis` dice da dove vengono le ore:

| `basis` | |
|---|---|
| `commands` | i comandi riusciti, forzature comprese. Il confronto va dal primo comando conosciuto fino a oggi: prima non si sa se la risorsa andava |
| `plan` | nessun comando ancora: le finestre che le prenotazioni chiedono |

È una stima dalla potenza dichiarata, non una misura.

## I KPI

`GET /api/resources/kpis?from=&to=`:

| KPI | Definizione |
|---|---|
| `bookings`, `cancelled` | prenotazioni che iniziano nel periodo: valide, annullate |
| `people` | somma delle persone delle prenotazioni valide |
| `energy_kwh` | l'energia elettrica dell'**organizzazione** nel periodo. `energy_source` è `energy` (i contatori elettrici generali del pacchetto Energia, a giorni interi) o `counter` (il tag `energy_tag_id`). Se mancano entrambi è vuota |
| `kwh_per_person` | `energy_kwh` / `people` |
| `utilization` | per risorsa attiva: ore prenotate dentro l'orario fisso / ore dell'orario fisso, in %. Senza anticipo e ritardo; due prenotazioni sovrapposte contano una volta |
| `availability` | per risorsa con `avail_tag_id`: media nel tempo del tag, in %. Il tempo senza un valore valido non conta |
| `utilization_mean`, `availability_mean` | media semplice tra le risorse |

## Report

Tre sezioni ([REPORTS.md](REPORTS.md)): `resource_kpis`, `resource_charges`,
`resource_savings`. Il modello fornito `resources-monthly` le mette insieme: si
programma ogni mese e si invia per e-mail.

## API

Tutto sotto `/api/resources`, limitato all'organizzazione. «Membro» è ogni
utente dell'organizzazione.

| Metodo | Percorso | Chi | |
|---|---|---|---|
| GET | `/api/resources` | membro | le risorse con lo stato dovuto (`desired`), la finestra in corso e la prossima entro un giorno |
| POST; PUT, DELETE | `/api/resources`; `/{id}` | admin | |
| PUT | `/{id}/mode` | membro | la forzatura a mano |
| GET | `/{id}/plan?from=&to=` | membro | prenotazioni, finestre, comandi (predefinito −6 h … +24 h) |
| GET | `/actions?resource_id=&from=&to=` | membro | il registro dei comandi (predefinito le ultime 24 ore) |
| GET, PUT | `/settings` | membro, admin | |
| GET; POST, PUT, DELETE | `/services`, `/services/{id}` | membro; admin | |
| GET | `/bookings?from=&to=&resource=&customer=` | membro | predefinito −3 h … +24 h |
| POST, PUT | `/bookings`, `/bookings/{id}` | membro | crea o cambia una prenotazione |
| DELETE | `/bookings/{id}` | admin | |
| GET | `/fields` | membro | i campi di una mappatura |
| GET; POST, PUT, DELETE | `/connectors`, `/connectors/{id}` | membro; admin | |
| POST | `/connectors/{id}/run`, `/connectors/{id}/import` | admin | legge l'URL, importa un file |
| GET | `/charges`, `/savings`, `/kpis` `?from=&to=` | membro | predefinito gli ultimi 30 giorni |
| POST | `/ingest/bookings`, `/ingest/connectors/{id}` | chiave API | |

`from` e `to` sono RFC 3339 o `AAAA-MM-GG`, al massimo 400 giorni. Una data sola
è la mezzanotte UTC: per il mese dell'impianto si scrive l'orario con il fuso.

**Permessi.** Ogni membro dell'organizzazione vede tutto, prenota, cambia e
annulla le prenotazioni e forza una risorsa. Risorse, servizi, impostazioni,
connettori e la cancellazione di una prenotazione sono degli amministratori. Una
chiave API può solo inviare prenotazioni. Ogni modifica fatta da una persona
resta nell'audit (`resources.*`).

CLI: `openedge resources …`. MCP: `list_bookings`, `save_booking`,
`list_resources`, `set_resource_mode`, `get_resource_charges`,
`get_resource_savings`, `get_resource_kpis`.

**Modulo spento**: le route rispondono 403 `module_disabled`, i comandi non
partono (le risorse restano come sono), i connettori non leggono, le sezioni di
report dicono che il modulo è spento. Nulla viene cancellato.

## Limiti

| | |
|---|---|
| servizi per risorsa | 32 |
| codici di risorse e servizi; nome; tipo | 64; 120; 64 caratteri |
| `external_id`; titolo | 200; 200 caratteri |
| cliente; stato | 120; 64 caratteri |
| un'importazione | 20.000 record, 20 MB |
| un invio a `/ingest/bookings` | 1000 prenotazioni |
| un elenco di prenotazioni | 5000 (si restringe il periodo) |
| il registro dei comandi | 10.000, i più recenti |

Cosa il modulo **non** fa:

- **Nessuna pagina pubblica di prenotazione.** Prenota chi ha un accesso a
  OpenEdge, o un altro sistema per suo conto.
- **Nessuno standard di calendario letto direttamente** (iCalendar, CalDAV,
  Exchange, Google Calendar). Serve un'esportazione CSV o JSON, o un piccolo
  passaggio che chiami l'API.
- **Nessuna fattura.** Gli addebiti sono un prospetto dei consumi, senza IVA né
  numerazione.
- **«Riuscito» vuol dire inviato al driver**, non confermato dal dispositivo. Se
  qualcuno cambia il punto sul posto, il modulo non lo riscrive fino al prossimo
  cambio di stato.
- Una sessione che copre due prenotazioni non si divide: va a quella con cui si
  sovrappone di più.
- Le finestre non vedono i sensori: se nessuno si presenta, la risorsa resta
  accesa fino alla fine prevista.
- Sessioni, addebiti e disponibilità vengono dallo storico: i tag di marcia, di
  potenza e di disponibilità devono essere storicizzati.
