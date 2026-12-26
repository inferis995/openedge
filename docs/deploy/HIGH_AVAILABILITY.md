# Alta affidabilità: una coppia attivo/standby

Due server OpenEdge, uno **attivo** e uno in **standby**. Il server attivo
esegue i driver, serve gli utenti e le edge box e scrive sul database. Lo
standby ha una copia aggiornata del database (replica in streaming di
Postgres) e subentra quando il server attivo si guasta.

Cosa offre, e cosa no:

- **Sopravvive** alla perdita di un server (hardware, sistema operativo,
  alimentazione, rete): lo standby diventa attivo in pochi secondi (una
  ventina quando a guastarsi è solo il database), e i driver partono lì. La replica è **asincrona**: di norma lo standby è indietro
  di meno di un secondo, ma le ultime scritture prima del guasto possono
  mancare, anche se confermate all'utente. Le edge box bufferizzano su
  disco (store-and-forward) finché nessun server risponde, e inviano gli
  arretrati appena uno risponde.
- **Non** sostituisce i backup: una cancellazione sbagliata o un'azione
  malevola si replicano subito anche sullo standby. Servono anche quelli:
  [DISASTER_RECOVERY.md](DISASTER_RECOVERY.md).
- **Non** offre due server attivi. Solo uno comanda l'impianto: due server
  che interrogano gli stessi PLC raddoppierebbero ogni comando.
- **Non** decide da solo quando si interrompe la rete tra i due server ma
  entrambi continuano a funzionare. Keepalived (o il vostro load balancer)
  decide chi detiene l'indirizzo virtuale; il controllo della timeline
  descritto sotto impedisce al server che ha perso di comandare l'impianto
  appena riesce a vedere l'altro.

Verificato da `test/ha/run.sh`: due cluster Postgres con replica in
streaming, core-api su ciascuno, il primario terminato, la replica promossa,
il vecchio server riportato in vita con il suo database ancora primario.

## Come funzionano i ruoli

Ogni server imposta `OPENEDGE_HA_MODE=replica`. Un server è **attivo quando il
suo database è un primario**, e in standby finché il suo database è una
replica in recovery. Non c'è altro da comunicare: promuovere il database
dello standby (`pg_promote()`) rende attivo quel server.

- `driver-manager` lo verifica prima di ogni sincronizzazione. Sullo standby
  non esegue alcun driver, e ferma quelli che trova in esecuzione, compresi
  quelli che Docker riavvia al boot. Quando diventa attivo li avvia.
- `core-api` risponde a `GET /health/ha` con `200 {"role":"active"}` sul
  server attivo e `503 {"role":"standby"}` sullo standby: puntare lì l'health
  check del load balancer, così il traffico raggiunge solo quello attivo.
  `GET /api/system/ha` (amministratore globale) mostra la modalità, il ruolo,
  lo stato della replica e il suo ritardo. `openedge system ha` lo stampa.
- Il core-api dello standby lavora sul suo database in sola lettura: le
  dashboard si possono consultare, non si può modificare nulla.
- I backup automatici ([BACKUP.md](BACKUP.md)) li fa solo il server attivo, sul
  proprio disco: configurare la copia remota, così restano disponibili quando
  si perde quel server. Un ripristino si fa sul server attivo; allo standby
  arriva con la replica, e il suo core-api entro un minuto chiude i
  collegamenti rimasti sul database precedente e si riavvia.
- `engine-historian` valuta i tag calcolati e le regole
  (docs/modules/CALCULATED_TAGS.md) solo sul server attivo. Lo standby tiene
  aggiornati gli ultimi valori in ingresso; quando diventa attivo legge dal
  database a che punto era ogni regola, così una regola attiva fa rientrare
  lì il suo allarme.
- Due core-api che scrivono su un unico database (modalità condivisa durante
  uno scambio, o più istanze dietro un bilanciatore) eseguono entrambi il
  runtime MES: i contatori di un ordine o di un'operazione sono applicati
  sotto un lock di riga (ogni pezzo contato una volta), ogni esecuzione ERP
  pianificata viene rivendicata, e un campione SPC automatico è salvato una
  sola volta per caratteristica e intervallo di campionamento (una chiave
  univoca sull'intervallo, docs/modules/MES.md "SPC").
- I job periodici del MES e dei suoi moduli girano a ogni ciclo su uno dei
  core-api che condividono il database, quello che prende per primo
  l'advisory lock del job (`cluster.Exclusive`): promemoria ed escalation
  delle non conformità, timbrature chiuse a fine turno, ordini di lavoro dei
  piani di manutenzione (due istanze avrebbero creato due volte l'ordine di
  lavoro di un piano), fermi scritti nell'albero delle perdite OEE. Il resto è
  sicuro di per sé: il motore dei batch lavora ogni batch con
  `FOR UPDATE SKIP LOCKED` e rivendica ogni download; un'esecuzione ERP e
  ogni consuntivo sono rivendicati; una NC aperta automaticamente ha una
  chiave univoca per causa; un fermo è aperto una sola volta per macchina (un
  indice univoco); le timbrature si chiudono con aggiornamenti condizionali.
  Verificato da `internal/cluster` (due pool, un job) e dal test del MES con
  due runtime.

**Dopo un failover**, il vecchio server attivo deve tornare come standby
(ricostruito dal nuovo primario, vedi sotto). Se torna con il suo database
ancora primario (nessuno lo ha retrocesso), impostare `OPENEDGE_HA_PEER_DSN`
su entrambi i server puntando al database dell'altro: un server il cui
database è primario ma è stato promosso *prima* di quello dell'altro (una
timeline inferiore) si dichiara standby, così l'impianto non viene mai
comandato due volte.

`OPENEDGE_HA_MODE=shared` serve quando entrambi i server usano un unico
database (un Postgres gestito o in cluster dietro un unico indirizzo): il
server attivo è quello che detiene un advisory lock di Postgres; quando muore
la sua sessione termina e lo standby prende il lock.

## Configurazione (modalità replica, Docker)

I due server devono avere gli **stessi segreti**: copiare il `.env` del primo sul
secondo, e cambiare solo le righe qui sotto. Con un `JWT_SECRET` diverso gli utenti
vengono scollegati al subentro; con una `ENCRYPTION_KEY` diversa il nuovo server
attivo non legge le password salvate nel database; con un `MQTT_ADMIN_PASSWORD`
diverso i dispositivi non si collegano. Gli utenti del broker non sono nel
database: copiare anche `mosquitto/config/dynamic-security.json`, a broker fermo,
quando si crea la coppia e quando si aggiungono dispositivi con credenziali proprie.

Su entrambi i server, oltre al solito `.env`:

```env
OPENEDGE_HA_MODE=replica
OPENEDGE_NODE_NAME=server-a           # server-b sull'altro
HA_PEER_IP=10.0.0.12                  # l'altro server
HA_REPLICATION_PASSWORD=<lunga e casuale>
OPENEDGE_HA_PEER_DSN=postgres://industrial_user:<password>@10.0.0.12:5432/industrial_edge?sslmode=disable
POSTGRES_BIND=0.0.0.0                 # il peer deve raggiungere Postgres: limitarlo al solo peer con il firewall
COMPOSE_FILE=docker-compose.yml:docker-compose.ha.yml   # ogni comando docker compose usa anche l'overlay
```

Avviare su entrambi:

```bash
docker compose up -d
```

`COMPOSE_FILE` serve per ogni comando dato dopo (`make monitoring-up`, un riavvio,
l'avvio al boot): senza l'overlay Postgres ripartirebbe senza le impostazioni della
replica. Il ruolo del server invece non dipende dai file: basta `OPENEDGE_HA_MODE`
nel `.env`.

Sul **primario** (solo la prima volta) creare il login di replica:

```bash
deploy/ha/primary-init.sh
```

Sullo **standby**, trasformare il suo database in una replica del primario
(i dati che contiene vengono sostituiti, ma solo quando la copia è completa: se il
primario non risponde, resta tutto com'era):

```bash
deploy/ha/standby-init.sh
HA_DISCARD_FIRST=1 deploy/ha/standby-init.sh   # quando il disco non contiene due copie
```

Poi installare keepalived su entrambi gli host con
`deploy/ha/keepalived.conf.example` (l'indirizzo virtuale usato da utenti ed
edge box) e `ha-notify.sh`: quando un server prende l'indirizzo
virtuale promuove il proprio database, e questo lo rende il server attivo.

I due script che keepalived esegue come root vanno in una cartella di root:

```bash
sudo install -D -o root -g root -m 755 -t /usr/local/libexec/openedge deploy/ha/ha-check.sh deploy/ha/ha-notify.sh
sudo systemctl restart keepalived
sudo journalctl -u keepalived --since -1min | grep -iE 'script|disabl'
```

keepalived non esegue script di root che un altro utente potrebbe cambiare, e la
cartella di OpenEdge di solito è dell'operatore: lì li disabiliterebbe, con una sola
riga nel log (`disabling`). Il server con il database fermo si terrebbe l'indirizzo, e
lo standby lo prenderebbe senza diventare attivo. Ripetere `install` quando un
aggiornamento li cambia.

keepalived tiene l'indirizzo sul server il cui controllo, `ha-check.sh`,
riesce: core-api risponde, il database risponde e, sul server attivo, **si riesce
anche a scriverci** e c'è spazio sul disco. Fallito tre volte di fila (15 secondi)
il server cede l'indirizzo. Chi ha installato keepalived con una versione
precedente, che guardava solo core-api, deve aggiornare `keepalived.conf` dal nuovo
esempio: un server con il database fermo o il disco pieno si teneva l'impianto.

## Failover e ritorno

1. Il server attivo si guasta. Keepalived sullo standby prende l'indirizzo
   virtuale ed esegue `ha-notify.sh master`, che promuove il database dello
   standby.
2. Entro una sincronizzazione di driver-manager (pochi secondi) i driver
   partono sul nuovo server attivo; le edge box si ricollegano all'indirizzo
   virtuale e inviano ciò che hanno bufferizzato. I loro login MQTT ci sono
   già: core-api tiene allineato al database il broker del proprio server.
3. Quando il server guasto è riparato, ricostruirlo come nuovo standby:
   `deploy/ha/standby-init.sh` su di esso (i suoi vecchi dati vengono scartati
   e ricopiati dal nuovo primario). Keepalived è configurato `nopreempt`: non
   si riprende l'indirizzo.

## Aggiornare la coppia

Prima lo **standby**, poi il server attivo, senza subentri nel mezzo:

1. sullo standby: `make update`. Il controllo sui valori nuovi viene saltato, perché
   lo standby non scrive lo storico;
2. verificare che la replica sia ripresa: `openedge system ha`, o
   `GET /api/system/ha`;
3. sullo standby: `sudo systemctl stop keepalived`. Durante l'aggiornamento il server
   attivo riavvia il database e resta fermo per più di 15 secondi: lo standby
   subentrerebbe, e il server aggiornato andrebbe ricostruito;
4. sul server attivo: `make update`, che chiede se il passo 3 è fatto. Il suo backup
   automatico è quello che conta;
5. sullo standby: `sudo systemctl start keepalived`. Tra il passo 3 e questo, un guasto
   del server attivo non fa subentrare nessuno.

L'ordine è obbligato: quando il server attivo aggiorna TimescaleDB dentro il
database, lo standby riceve la modifica e deve già avere un'immagine che contiene
quella versione. Una coppia non si aggiorna da cron.

Se dopo un subentro si ricostruisce un server, dargli la stessa versione dell'altro
prima di `standby-init.sh`.

## Provare il subentro

Alla consegna e almeno due volte l'anno, in un momento concordato con l'impianto:
staccare il server attivo dalla rete (non solo fermare un container), misurare dopo
quanto i valori riprendono, ricostruirlo come standby. Annotare data, tempi ed esito
nella tabella di [DISASTER_RECOVERY.md](DISASTER_RECOVERY.md#la-prova-mensile).

## Limiti noti

- Le ultime scritture possono andare perse (replica asincrona, vedi sopra). Chi non
  lo può accettare può configurare `synchronous_standby_names` in PostgreSQL, ma
  allora uno standby spento ferma le scritture dell'impianto. Non è una
  configurazione che proviamo.
- Con due soli server nessuno fa da arbitro: se si interrompe solo la rete tra i
  due, possono credersi entrambi attivi finché non si rivedono. Mettere i due
  server sullo stesso switch dell'impianto, o su due collegamenti, e impostare
  `OPENEDGE_HA_PEER_DSN`.
- Redis, i file del broker e i certificati di Caddy non sono replicati.

## Carico

`test/load/run.sh` esegue un intero stack in modo nativo (Postgres, Redis,
Mosquitto, core-api, engine-historian) e pubblica i valori di decine di
migliaia di tag come fanno i driver. Misurato su una macchina da 4 vCPU e
16 GB che esegue l'intero stack *e* il generatore di carico:

| Tag | Valori/s | Salvati | Picco di arretrato | Recuperato dopo | Latenza p50 / p95 |
|---:|---:|---:|---:|---:|---:|
| 50.000 | 1.000 | 60.000 / 60.000 | 284 | 0,2 s | 146 / 258 ms |
| 100.000 | 2.000 | 120.000 / 120.000 | 868 | 0,3 s | 202 / 347 ms |
| 100.000 | 3.000 | 179.998 / 179.998 | 1.676 | 0,3 s | 221 / 410 ms |
| 100.000 | 4.000 | 239.984 / 239.984 | 5.569 | 0,9 s | 524 / 1.271 ms |
| 100.000 | 5.000 | 300.000 / 300.000 | 64.914 | 6,7 s | (in ritardo durante la pubblicazione) |

Nulla perso a nessuna frequenza, con tutto in funzione (quando qualcosa si
ferma: sezione seguente); la capacità sostenuta di quella macchina è
poco più di 4.000 valori al secondo. Un edificio da 100.000 punti che cambiano
una volta al minuto ciascuno fa circa 1.700 valori al secondo. Prima delle
modifiche arrivate con questo documento, la stessa macchina salvava circa 11
valori al secondo con 50.000 tag.

I valori sono pubblicati come li pubblicano i driver: sullo Unified Namespace
(`uns/{org}/…`, docs/adr/0001-unified-namespace.md), **con retain**. Il test a
5.000/s comprendeva anche la sincronizzazione del namespace di core-api che
pubblicava i metadati dei 100.000 tag. Sulla stessa macchina, prima del
namespace (`data/…`, senza retain, con l'historian che risolveva ogni valore
tramite il suo percorso in Postgres), gli stessi test davano: 3.000/s
arretrato 9.784 e p50 1.395 ms; 4.000/s arretrato 56.827, recuperato dopo
7,8 s, p50 3.412 ms; 5.000/s arretrato 111.302, recuperato dopo 19,5 s, con
Postgres al 70–90 % di un core contro il 5–9 % di oggi, ora che i valori sono
risolti in memoria per id del tag.

Con 10.000 tag calcolati che leggono i primi tag
(docs/modules/CALCULATED_TAGS.md, `100000:4000:60:10000`), nulla va perso
nemmeno a 4.000/s; i loro valori (circa 300 al secondo qui) vengono
acquisiti in aggiunta, il che alza arretrato e latenza al limite di questa
macchina (le misure sono lì).

## Quando si ferma un pezzo

Un valore è sempre in almeno un posto che sopravvive a un riavvio:

| Si ferma | Dove aspettano i valori | Limite | Oltre il limite |
|---|---|---|---|
| il broker, o la rete verso il broker | sul disco del driver: un volume per gateway, `openedge-spool-<id gateway>`, eliminato con il gateway | `SPOOL_MAX_BYTES`, 64 MB: circa 600.000 valori per driver | si scartano i più vecchi, con una riga nel log del driver |
| engine-historian (aggiornamento, crash) | nella coda del broker: ogni messaggio è confermato solo quando il suo valore è salvato | `max_queued_messages` in `mosquitto/config/mosquitto.conf`, 50.000 valori: 50 secondi a 1.000 valori/s, 8 minuti a 100 (un aggiornamento la ferma per 4 secondi) | il broker scarta |
| PostgreSQL (riavvio, disco pieno, ripristino) | sul disco dell'historian: volume `historian-spool` | `HISTORIAN_SPOOL_MAX_BYTES`, 2 GB (circa 14 ore a 1.000 valori/s), e `HISTORIAN_SPOOL_MAX_DAYS`, 7 | si scartano i più vecchi: log e `openedge_historian_rows_dropped_total` |

Quando il pezzo torna, i valori arretrati vengono scritti in ordine e con il
loro orario. Un valore consegnato due volte è salvato una volta sola (stesso
tag, stesso istante), e i grafici si aggiornano anche per i valori arrivati
con al massimo 30 giorni di ritardo.

Cosa può ancora andare perso: ciò che supera i limiti qui sopra e, se manca la
corrente al server del broker, ciò che era in coda per l'historian da meno di
cinque minuti (l'historian svuota la coda in continuazione: conta solo se in
quel momento era fermo). Un valore rifiutato dal database, perché il suo tag è
stato eliminato, è contato in `openedge_historian_rows_dropped_total`.

engine-historian risponde sulla porta 9464 della rete interna (mai pubblicata;
`HISTORIAN_METRICS_ADDR`): `/metrics` per Prometheus e `/health`, che dà 200 solo
se è collegato al broker e il database non rifiuta le scritture da più di 60
secondi, altrimenti 503 con i motivi. Docker lo interroga ogni 30 secondi:

```bash
docker inspect -f '{{.State.Health.Status}}' openedge-engine-historian
docker compose exec engine-historian wget -qO- http://127.0.0.1:9464/health
```

### Che cosa resta di un campione che non è buono

Quali letture vengono salvate, e come si calcola con i buchi, è in
[HISTORIAN.md](../modules/HISTORIAN.md); qui ciò che conta quando qualcosa si
rompe.

| Campione | Nello storico (`tag_history`) |
|---|---|
| qualità cattiva, senza valore (null, NaN) | una riga vuota (`quality` = 2) quando comincia, e nessun'altra finché il valore non torna: il grafico si interrompe lì |
| gateway o dispositivo non più collegato | la stessa riga vuota, con `source` = `offline`; quando il collegamento torna, se dopo 15 secondi non è arrivata una lettura nuova, l'ultimo valore ripreso (`source` = `held`, `quality` = 1) |
| broker spento per più di un minuto (tutto il server, o la corrente) | alla ripartenza la stessa riga vuota (`source` = `offline`), da quando il broker è stato visto l'ultima volta, e in `system_events` una riga `OpenEdge was off` per gateway; poi come per un gateway che torna |
| qualità incerta | il valore, con `quality` = 1 |
| orario più avanti di 5 minuti rispetto al server, prima del 2001 o prima di quanto lo storico conserva | il valore, all'ora in cui è arrivato |
| registro di un dispositivo che comincia prima di quanto lo storico conserva | niente per le letture troppo vecchie, contate con `reason="too_old"`; le altre al loro orario |
| orario nel passato | il valore, al suo orario |

Un orario che non può essere vuol dire che l'orologio del dispositivo, o il suo
fuso orario, è sbagliato: il log dell'historian dice quale gateway (al massimo una
volta all'ora) e `openedge_historian_sample_faults_total{reason="wrong_clock"}`
conta i campioni. In `system_events` c'è una riga per ogni cambio di stato di un
gateway, non per ogni heartbeat; restano 90 giorni.

### La prova

`test/load/outage.sh` (circa tre minuti, serve Docker) pubblica 1.000 valori al
secondo e intanto ferma PostgreSQL per 60 secondi, uccide l'historian
(`kill -9`) due volte, riavvia il broker, ferma e riavvia l'historian e infine
congela PostgreSQL per 40 secondi; alla fine confronta ogni valore pubblicato
con lo storico. 5.000 tag, macchina da 4 vCPU condivisa con altri carichi, senza
il congelamento:

| | Pubblicati | Salvati | Persi | Salvati due volte |
|---|---:|---:|---:|---:|
| prima | 114.869 | 43.455 | 71.414 | 1.029 |
| ora | 114.858 | 114.858 | 0 | 0 |

Congelato, PostgreSQL non chiude le connessioni, ne accetta di nuove e non
risponde: è ciò che si vede quando il suo server perde corrente o il disco si
blocca. I servizi se ne accorgono in circa 15 secondi (il tempo concesso a una
scrittura, 10 secondi, più 5 senza risposta alla richiesta di annullarla), poi
i valori vanno su disco. A 2.000 valori al secondo: 319.859 pubblicati, 319.859
salvati, nessuno due volte.

Senza interruzioni (`STEPS=none TAGS=20000 RATE=6000 test/load/outage.sh`) la
stessa macchina salva tutti i 358.623 valori di un minuto a 6.000 al secondo,
2,1 secondi dopo l'ultimo.
