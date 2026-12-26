# Monitoraggio e avvisi

Quando qualcosa si rompe, qualcuno deve saperlo. OpenEdge ha due livelli:

| | Autocontrollo di core-api | Profilo `monitoring` |
|---|---|---|
| Si attiva | sempre, da solo | `make monitoring-up` |
| Avvisa su | i canali degli allarmi (Impostazioni → Notifiche) | i canali di `ALERTMANAGER_*` in `.env` |
| Vede | database, broker, Redis, storico, dischi, backup, orologio | le stesse cose e molte altre, con grafici e log |
| Non vede | sé stesso: se core-api o il server sono spenti, tace | il server spento, salvo il [segnale di vita](#il-server-spento-segnale-di-vita) |
| Costa | niente | circa 1–2 GB di RAM e 5–10 GB di disco |

Un impianto piccolo può fermarsi al primo. Per un impianto in produzione
conviene il secondo, con il segnale di vita.

## Autocontrollo di core-api

Ogni 30 secondi core-api guarda da cosa dipende. Un problema è **un** avviso
quando inizia e uno quando finisce (se in Impostazioni → Notifiche è attiva la
notifica dei rientri), anche se dura giorni o se il server viene riavviato nel
frattempo. Lo stato è in **Impostazioni → Diagnostica**, per l'amministratore
globale.

| Controllo | Nome | Avvisa quando |
|---|---|---|
| Database | `database` | non risponde da un minuto e mezzo |
| Broker MQTT | `broker` | core-api non è collegato da 2 minuti |
| Redis | `redis` | non risponde da 2 minuti |
| Storico | `historian` | engine-historian non risponde o segnala un guasto da 3 minuti |
| Valori persi | `historian_loss` | lo storico ha dovuto scartare dei valori |
| Dischi | `disk` | meno del 15 % libero (attenzione) o del 5 % (critico) su quello del server o dei backup |
| Backup | `backup` | sono disattivati, o l'ultimo è più vecchio di una volta e mezza l'intervallo pianificato |
| Orologio | `clock` | nessuno lo sincronizza da mezz'ora |

Per escluderne qualcuno, in `.env`: `OPENEDGE_SELFCHECK_SKIP=clock,backup`.
`HISTORIAN_URL` dice dov'è lo storico (di serie `http://engine-historian:9464`;
vuoto: non viene controllato).

## Attivare il monitoraggio

```bash
make monitoring-up           # on-prem; sul VPS: make vps-up-monitoring
make monitoring-test-alert   # manda un avviso di prova e dice se è arrivato
make monitoring-logs         # segue i log
make monitoring-down         # ferma il monitoraggio, non l'impianto
```

| Servizio | Indirizzo (dal server) | |
|---|---|---|
| Grafana | http://localhost:3001 | admin / `GRAFANA_ADMIN_PASSWORD` |
| Prometheus | http://localhost:9090 | misure e stato delle regole (*Alerts*) |
| Alertmanager | http://localhost:9093 | avvisi in corso, silenziamenti |

Alla fine `make monitoring-up` dice su quali canali arrivano gli avvisi. Se non
ce n'è nessuno il monitoraggio funziona, ma nessuno viene avvisato.

## Dove arrivano gli avvisi

In `.env`; un canale è attivo quando le sue variabili ci sono. Dopo una
modifica: `make monitoring-up` e `make monitoring-test-alert`.

| Canale | Variabili |
|---|---|
| Email | `ALERTMANAGER_EMAIL_TO` (più indirizzi con la virgola), `ALERTMANAGER_SMTP_HOST` (`host:porta`), `ALERTMANAGER_SMTP_USER`, `ALERTMANAGER_SMTP_PASS`, `ALERTMANAGER_EMAIL_FROM` |
| Slack | `ALERTMANAGER_SLACK_WEBHOOK` |
| Microsoft Teams | `ALERTMANAGER_TEAMS_WEBHOOK` (webhook creato con *Workflows*) |
| Telegram | `ALERTMANAGER_TELEGRAM_BOT_TOKEN` e `ALERTMANAGER_TELEGRAM_CHAT_ID` (numerico) |
| Webhook | `ALERTMANAGER_WEBHOOK_URL`: riceve il JSON di Alertmanager |
| PagerDuty | `ALERTMANAGER_PAGERDUTY_KEY` (Events API v2) |

- `ALERTMANAGER_SITE_NAME` è il nome dell'impianto, scritto in ogni avviso.
- Un avviso critico si ripete ogni 4 ore finché dura, uno di attenzione ogni 24.
- La posta usa STARTTLS (587) o TLS (465). Per un relay interno senza TLS:
  `ALERTMANAGER_SMTP_REQUIRE_TLS=false`; con un certificato interno:
  `ALERTMANAGER_SMTP_TLS_SKIP_VERIFY=true`.
- Una password con `$` in `.env` va tra apici singoli.
- Le password stanno in file leggibili solo da Alertmanager, in memoria: mai
  sulla riga di comando né sul disco.

Per regole che le variabili non esprimono (turni, destinatari diversi per
gravità) scrivere una propria configurazione di Alertmanager in
`monitoring/alertmanager/custom.yml`: viene usata così com'è, e le variabili
non contano più. `make monitoring-up` riavvia ciò che ha la configurazione cambiata.

### Il server spento: segnale di vita

Un server spento non può avvisare. Con `ALERTMANAGER_HEARTBEAT_URL`
Alertmanager chiama ogni pochi minuti un indirizzo **fuori** dall'impianto
(healthchecks.io, Uptime Kuma in modalità *push*, un proprio servizio): è quel
servizio a dare l'allarme quando le chiamate smettono. Copre anche la rete
interrotta e il monitoraggio fermo. Di serie è spento: OpenEdge non chiama
nessuno se non lo si configura. Attesa consigliata: 15 minuti.

## Quanto si conserva

| | Di serie | Variabile |
|---|---|---|
| Misure (Prometheus) | 30 giorni, al massimo 5 GB | `PROMETHEUS_RETENTION`, `PROMETHEUS_RETENTION_SIZE` |
| Log (Loki) | 30 giorni | `LOKI_RETENTION`, in ore multiple di 24: `720h` |
| Log dei container (Docker) | 3 file da 10 MB per container | nei file compose |

Con il monitoraggio attivo, i log si leggono in Grafana → *OpenEdge
Operations*, in fondo, scegliendo il container.

Chi legge `/metrics` di core-api con un proprio Prometheus e ha impostato
`METRICS_TOKEN` deve inviarlo (`Authorization: Bearer …`). Quello del profilo
lo fa da solo.

## In coppia attivo/standby

Il profilo va attivato su entrambi i server (`make monitoring-up`; `COMPOSE_FILE`
nel `.env` come in [HIGH_AVAILABILITY.md](HIGH_AVAILABILITY.md)), ognuno con il proprio
`ALERTMANAGER_SITE_NAME`: ciascuno controlla i propri servizi e la propria
metà della replica (`ReplicationBroken`, `ReplicationLag`).

## Cambiare le regole

Sono in `monitoring/alert.rules.yml`. `make monitoring-check` controlla la
sintassi di tutta la configurazione ed esegue i test delle regole
(`monitoring/tests/`); non serve che lo stack sia avviato. Poi `make monitoring-up`,
che riavvia ciò che ha la configurazione cambiata.

Un aggiornamento si ferma se trova file di OpenEdge modificati a mano, e dice quali:
metterli da parte con `git stash` prima e `git stash pop` dopo.

## Cosa fare quando arriva un avviso

Per tutti: `docker compose ps` dice quali servizi sono fermi,
`docker logs --tail 100 <container>` perché.

### Server

#### DiskSpaceLow

Meno del 15 % libero. Cercare cosa occupa: `docker system df`,
`du -xh --max-depth=2 / | sort -h | tail`. Di solito: immagini vecchie
(`docker image prune`), backup o storico (la loro conservazione si riduce in
Impostazioni → Backup e in Impostazioni → Database e conservazione). Non
cancellare a mano file sotto `/var/lib/docker/volumes`.

#### DiskSpaceCritical

Meno del 5 %: PostgreSQL sta per fermarsi. Liberare spazio **subito**, come
sopra, a partire da `docker image prune` e dai backup già copiati altrove. Se
il database si è già fermato, liberare spazio e poi `docker compose up -d`.

#### DiskWillFillSoon

Al ritmo delle ultime 6 ore il disco si riempie entro 4 giorni. Se è in corso
qualcosa di eccezionale (un import, un restore) passerà. Altrimenti guardare
*Database size* nella dashboard Infrastructure, e se è attivo anche
[TimescaleJobFailing](#timescalejobfailing).

#### DiskInodesLow

Troppi file piccoli, non troppi dati. Cercare dove:
`du -x --inodes --max-depth=3 / | sort -n | tail`.

#### HighMemoryUsage

`docker stats --no-stream` dice chi usa la memoria. Se non è un solo container
fuori misura, il server è piccolo per quello che gli si chiede.

#### ClockNotSynchronised

Attivare la sincronizzazione: `timedatectl set-ntp true`, poi `timedatectl`
deve dire *System clock synchronized: yes*. In una rete senza internet indicare
il server NTP di stabilimento in `/etc/systemd/timesyncd.conf`. Su una macchina
virtuale può farlo l'hypervisor: in quel caso silenziare l'avviso.

### Database e Redis

#### PostgresDown

`docker logs --tail 100 openedge-postgres`. Le cause più comuni: disco pieno
(vedi [DiskSpaceCritical](#diskspacecritical)) e memoria esaurita
(`docker inspect openedge-postgres --format '{{.State.OOMKilled}}'`: alzare
`POSTGRES_MEM_LIMIT`). Poi `docker compose up -d postgres`. Non cancellare il
volume: contiene tutto. Se i dati sono danneggiati, ripristinare un backup.

#### DBConnectionsHigh

Oltre l'80 % delle connessioni. Chi le tiene:

```bash
docker exec openedge-postgres sh -c 'psql -U $POSTGRES_USER $POSTGRES_DB -c "SELECT application_name, client_addr, state, count(*) FROM pg_stat_activity GROUP BY 1,2,3 ORDER BY 4 DESC"'
```

Spesso è un programma esterno (BI, script) che non le chiude. Il limite è
`POSTGRES_MAX_CONNECTIONS` in `.env`.

#### LongTransaction

Una transazione dimenticata aperta, quasi sempre da un client collegato a mano
o da un programma esterno: chiuderlo. Per interromperla dal server, con il pid
trovato in `pg_stat_activity`: `SELECT pg_terminate_backend(<pid>)`.

#### TimescaleJobFailing

Un lavoro interno (compressione, conservazione, trend orari) fallisce. Il
motivo:

```bash
docker exec openedge-postgres sh -c 'psql -U $POSTGRES_USER $POSTGRES_DB -c "SELECT job_id, finish_time, err_message FROM timescaledb_information.job_errors ORDER BY finish_time DESC LIMIT 5"'
```

Per riprovare subito: `CALL run_job(<job_id>)`. Spesso è spazio su disco o
memoria.

#### TimescaleJobNotRunning

Il lavoro non dà errori ma non parte. Riavviare il database in un momento
tranquillo (`docker compose restart postgres`); se non basta, controllare in
`timescaledb_information.jobs` che `scheduled` sia vero.

#### ReplicationBroken

Lo standby non segue più il primario. Controllare che l'altro server sia
acceso e raggiungibile sulla 5432, e il log di `openedge-postgres` su entrambi.
Se lo standby chiede WAL che non c'è più va ricreato:
[Alta affidabilità](HIGH_AVAILABILITY.md). Fino ad allora un guasto del server
attivo perde i dati.

#### ReplicationLag

Lo standby è indietro: rete lenta fra i due o disco lento sullo standby. Oltre
2 GB di ritardo va ricreato.

#### RedisDown

`docker logs --tail 50 openedge-redis`, poi `docker compose up -d redis`. Lo
storico non è a rischio: Redis tiene solo i valori correnti.

#### RedisEvictingKeys

Redis ha finito i 256 MB che gli sono concessi. Con molte migliaia di tag può
essere normale: alzare `REDIS_MAXMEMORY` in `.env` (di partenza `256mb`), restando
sotto `REDIS_MEM_LIMIT`, poi `docker compose up -d redis`.

### Broker MQTT

#### MQTTBrokerDown

`docker logs --tail 50 openedge-mosquitto`, poi
`docker compose up -d mosquitto`. I driver con lo spool su disco tengono i
valori e li inviano quando torna.

#### MQTTMessagesDropped

Un client non tiene il passo, o è scollegato e la sua coda è piena. Se anche
[HistorianStuck](#historianstuck) o
[HistorianDisconnectedFromBroker](#historiandisconnectedfrombroker) sono
attivi è lo storico: partire da lì. Altrimenti è un client esterno lento: gli
accessi sono in Impostazioni → Sicurezza.

#### MQTTBrokerMemoryHigh

Il broker tiene in memoria l'ultimo valore di ogni topic (1 KB a tag) e, per
ogni client scollegato che ha una sessione persistente, i messaggi che lo
aspettano: fino a 50.000, circa 30 MB. Se la memoria arriva a
`MOSQUITTO_MEM_LIMIT` il kernel ferma il broker, e con lui valori, allarmi e
comandi di tutte le organizzazioni. Quante sono le sessioni in attesa lo dice
`broker_clients_disconnected` in Prometheus. Di solito è un sistema esterno
(SCADA, MES, data logger) spento, o che si collega ogni volta con un client id
nuovo e lascia dietro di sé una sessione: farlo ripartire, oppure impostarlo
con `clean session`. Le sessioni di chi non torna spariscono dopo un giorno. Se
servono tutte, alzare `MOSQUITTO_MEM_LIMIT` in `.env`.

#### CoreAPIDisconnectedFromBroker

Se il broker è attivo, sta rifiutando core-api: il log di
`openedge-mosquitto` dice perché. Di solito `MQTT_ADMIN_PASSWORD` è cambiata solo in
`.env`: quella vera sta dentro il broker, che non la legge da lì. Rimettere in `.env`
quella di prima e dare `docker compose up -d`; per cambiarla davvero, i comandi sono in
[Password di esempio](ONPREM_OPERATOR_GUIDE.md#password-di-esempio-ancora-in-uso).
Non riavviare core-api finché il broker è *unhealthy*: non ripartirebbe.

### API

#### CoreAPIDown

`docker logs --tail 100 openedge-core-api`, poi `docker compose up -d core-api`.
Se ha impostato `METRICS_TOKEN` e l'interfaccia web funziona, è Prometheus che
non è stato riavviato dopo il cambio: `make monitoring-up`.

#### APIErrors

`docker logs openedge-core-api 2>&1 | grep '| 5'` dice quali indirizzi
falliscono. Se è attivo anche un avviso sul database, partire da quello.

#### APIHighLatency

Di solito il database è lento: guardare la dashboard Operations, il disco e la
memoria del server, e se è attivo [LongTransaction](#longtransaction).

#### ServiceRestarting

Un servizio si ferma e Docker lo riavvia, di continuo. L'etichetta `job` dice
quale; il suo log, appena prima dell'ultimo avvio, dice perché. Con
`OOMKilled` vero (`docker inspect <container> --format '{{.State.OOMKilled}}'`)
manca memoria: alzare il suo `*_MEM_LIMIT` in `.env`.

#### SchemaIncomplete

L'aggiornamento del database non è finito: i dati si leggono e si raccolgono,
le modifiche sono rifiutate. core-api ritenta da solo. Impostazioni →
Diagnostica, riquadro *Schema del database*, dice quali istruzioni sono fallite
e perché: di solito un programma che tiene bloccata una tabella
([LongTransaction](#longtransaction)) o il disco pieno. Se il server usa un
ruolo di database che non possiede le tabelle, manca quello del proprietario o
la sua password non va più bene
([COMPLIANCE.md](../modules/COMPLIANCE.md#il-server-con-un-ruolo-suo)). Vedere
[DEPLOYMENT.md](DEPLOYMENT.md), "Schema del database e migrazioni".

#### AuditRecordsNotStored

Il database non ha accettato delle registrazioni di audit nemmeno dopo un
minuto di tentativi. Sono intere nel log di core-api, e il log ruota: salvarle
subito con `docker logs openedge-core-api 2>&1 | grep 'AUDIT RECORD NOT STORED' > audit-mancanti.log`.
Poi guardare perché: database fermo o disco pieno.

#### NotificationsNotDelivered

Notifiche di allarme di OpenEdge (email, Telegram, Teams…) abbandonate: dopo
quattro ore di tentativi, o perché erano troppe in un minuto. L'etichetta
`channel` dice il canale; Impostazioni → Sistema → Notifiche dice l'ultimo
errore. Corretto il canale, provarlo con «Invia una prova» e controllare nella
pagina degli allarmi quelli ancora aperti: chi doveva saperlo non lo sa.

#### NotificationsWaiting

Un canale non risponde da un quarto d'ora. Le notifiche restano in coda nel
database e vengono ritentate per quattro ore: Impostazioni → Sistema →
Notifiche dice l'errore. Di solito è il server di posta, una password scaduta
o il server che non esce su Internet.

#### LiveValuesDropped

Arrivano più valori di quanti core-api ne riesca a mostrare: le pagine in tempo
reale ne saltano alcuni, lo storico li ha tutti. Aumentare la CPU del server o
gli intervalli di lettura dei gateway più veloci.

#### InternalErrorRecovered

Un errore di programmazione che prima avrebbe fermato core-api: il lavoro
interrotto è ripartito da solo. È da segnalare con il suo dettaglio:
`docker logs openedge-core-api 2>&1 | grep 'recovered from a panic' > errore.txt`.

### Storico

#### HistorianDown

I valori dell'impianto non vengono salvati.
`docker logs --tail 100 openedge-engine-historian`, poi
`docker compose up -d engine-historian`. Se dopo un aggiornamento il servizio
funziona ma l'avviso resta, l'immagine è quella vecchia: ricostruirla o
scaricarla.

#### HistorianDatabaseDown

Lo storico non riesce a scrivere: se PostgreSQL è attivo, il suo log dice
perché (disco pieno, password cambiata). I valori aspettano finché c'è posto.

#### HistorianStuck

Ci sono valori in attesa e nessuna scrittura da due minuti. Guardare
[LongTransaction](#longtransaction) (un blocco su una tabella) e il disco. Se
non c'è una causa: `docker compose restart engine-historian`.

#### HistorianDroppingRows

**Dati persi adesso.** Il posto per i valori in attesa è finito, o quelli in
attesa sono troppo vecchi: riportare in funzione il database. Il buco nei
trend, fra l'inizio e la fine dell'avviso, resta.

#### HistorianRejectedRows

Il database rifiuta alcuni valori, di continuo: di solito un gateway che
pubblica tag cancellati. Il log dello storico dice quali.

#### HistorianQueueFilling

Il posto per i valori in attesa è oltre la metà. Database fermo o lento, o
troppi tag a scansione troppo rapida: rallentarli o alzare la banda morta.

#### HistorianDisconnectedFromBroker

Come [CoreAPIDisconnectedFromBroker](#coreapidisconnectedfrombroker), per
`openedge-engine-historian`.

#### HistorianSilent

Tutto sembra funzionare ma da un'ora non si salva niente, a un'ora in cui la
settimana scorsa si salvava. Se l'impianto è fermo è normale. Altrimenti
controllare nella pagina Tag che i valori cambino e che i tag abbiano lo
storico attivo.

### Impianto

#### AllGatewaysOffline

Nessun gateway manda dati. Non sono i singoli PLC: controllare il broker, la
rete di stabilimento (switch, VLAN, cavo del server) e i container dei driver
(`docker ps --filter name=driver`).

#### GatewaysOffline

La pagina Gateway dice quali. Controllare che il PLC risponda (`ping`) e il log
del suo driver. Conta il `stale_after_minutes` di ciascuno: un logger che
trasmette ogni 8 ore non fa scattare niente fra un invio e l'altro.
Conta ciò che arriva, non ciò che viene storicizzato: un valore fermo, che lo
storico riscrive solo ogni tanto, tiene online il suo gateway. Dopo un riavvio
del server un gateway muto diventa offline quando è passato tutto il suo
timeout; uno che lo era già resta offline finché non arriva qualcosa.

#### ActiveAlarmsPileUp

Più di 100 allarmi attivi da mezz'ora. Se non è un guasto vero, le soglie sono
da rivedere: un elenco sempre pieno non lo legge nessuno.

### Backup

#### BackupDisabled

Attivarli in Impostazioni → Backup. Se i backup si fanno in altro modo,
silenziare l'avviso in Alertmanager.

#### BackupFailed

Impostazioni → Backup dice perché: di solito disco pieno o cartella non
scrivibile. Correggere e avviarne uno a mano.

#### BackupStale

L'ultimo backup riuscito è troppo vecchio. Come
[BackupFailed](#backupfailed); se non risulta alcun errore, guardare la
pianificazione.

#### NoBackups

Non è mai stato fatto un backup. Avviarne uno da Impostazioni → Backup e
leggere l'esito. Gli script dal server (`make backup-now`) non contano: questo
avviso guarda i backup automatici.

#### BackupNotCopied

I backup ci sono, la copia sullo spazio S3 no. Impostazioni → Backup, *Prova
la connessione*, dice perché: chiavi scadute, spazio finito, rete. La copia
viene ritentata per 7 giorni.

#### RestoreTestOverdue

La prova di ripristino automatica non riesce o viene saltata da troppo tempo.
Impostazioni → Backup ne mostra l'esito; se manca spazio per una seconda copia
del database, la si può fare altrove con `make restore-test`.

### Certificato (VPS)

#### CertificateExpiringSoon

Traefik rinnova 30 giorni prima: a 14 giorni il rinnovo sta fallendo.
`docker logs openedge-traefik 2>&1 | grep -i acme`. Di solito il DNS non punta
più al server o la porta 80 è chiusa. `CertificateAlmostExpired` è lo stesso
problema a 3 giorni dalla scadenza: urgente, perché dopo i browser rifiutano il
sito e gli edge non inviano dati.

### Il monitoraggio stesso

#### MonitoringTargetDown

Prometheus non legge più uno degli exporter: gli avvisi che dipendono da lui
non possono scattare. `docker compose --profile monitoring up -d`.

#### AlertsNotDelivered

Un canale rifiuta gli avvisi. `docker logs --tail 50 openedge-alertmanager`
dice perché (password SMTP scaduta, webhook revocato). Corretto `.env`:
`make monitoring-up` e `make monitoring-test-alert`.

#### Watchdog

Scatta sempre, apposta: è il [segnale di vita](#il-server-spento-segnale-di-vita)
e non arriva a nessun altro.
