# Backup, ripristino e disaster recovery

Il manuale da seguire il giorno in cui un database si rovina o un server muore,
e cosa preparare prima perché quel giorno basti seguirlo. Qui si lavora dal server,
con gli script: funzionano anche quando l'interfaccia non c'è più. I backup automatici
e il ripristino dalla pagina web sono in [BACKUP.md](BACKUP.md), la coppia
attivo/standby in [HIGH_AVAILABILITY.md](HIGH_AVAILABILITY.md).

- [Che cosa è successo?](#che-cosa-è-successo)
- [Quanto si perde e quanto ci vuole](#quanto-si-perde-e-quanto-ci-vuole)
- [I backup](#i-backup)
- [Ripristinare il database](#ripristinare-il-database)
- [Ricostruire il server su una macchina nuova](#ricostruire-il-server-su-una-macchina-nuova)
- [Aggiornare e tornare indietro](#aggiornare-e-tornare-indietro)
- [La prova mensile](#la-prova-mensile)
- [Limiti](#limiti)

## Che cosa è successo?

| Situazione | Cosa fare |
|---|---|
| Un aggiornamento non funziona | `make update-rollback` ([sotto](#aggiornare-e-tornare-indietro)) |
| Dati cancellati o modificati per errore, database rovinato | [Ripristinare il database](#ripristinare-il-database) |
| Un ripristino ha riportato il backup sbagliato | `make restore-undo` |
| Server perso: disco, incendio, ransomware | [Ricostruire il server](#ricostruire-il-server-su-una-macchina-nuova) |
| Server guasto, ma c'è uno standby | lo standby è già attivo: [HIGH_AVAILABILITY.md](HIGH_AVAILABILITY.md) |

Dopo un attacco: ricostruire su una macchina pulita, da un archivio **precedente**
all'intrusione, e cambiare tutte le password. L'archivio completo contiene quelle
che l'attaccante può avere letto. Le scadenze di notifica NIS2 (24 ore, 72 ore, un
mese) sono in [Incidenti NIS2](../modules/NIS2_INCIDENTS.md).

## Quanto si perde e quanto ci vuole

**RPO**, quanti dati si possono perdere:

| Protezione | Si perde al massimo |
|---|---|
| Solo i backup | tutto quello scritto dopo l'ultimo: con un backup al giorno, **24 ore** |
| Coppia attivo/standby | di norma meno di un secondo, ma senza garanzia: la replica è **asincrona**, e quello che lo standby non aveva ancora ricevuto è perso |
| Edge box | niente mentre il server è fermo: bufferizzano su disco e inviano dopo. Quello che il vecchio server aveva **già ricevuto** dopo l'ultimo backup non viene rimandato |

Per perdere meno, fare i backup più spesso (l'orario nella pagina web, o cron) o
mettere uno standby. Uno standby non sostituisce i backup: una cancellazione sbagliata
arriva anche lì, in meno di un secondo.

**RTO**, quanto ci vuole. Misurato con gli script di questa pagina su una macchina
da 4 vCPU e 16 GB, usata anche da altri carichi:

| Operazione | Database | Tempo | Raccolta dati ferma |
|---|---|---|---|
| Backup (`make backup-now`) | 3,8 milioni di valori, 312 MB | 8 s, file da 51 MB | no |
| Prova di un backup (`make restore-test`) | lo stesso | 13 s di caricamento | no |
| Ripristino (`make restore`) | lo stesso | 25 s | 4–10 s, alla fine |
| Archivio completo (`make backup-full`) | 26 MB | 3 s | no |
| Server ricostruito da zero (`make restore-full`) | 26 MB, immagini già presenti | 48 s | — |
| Aggiornamento e ritorno indietro | 26 MB, immagini già scaricate | 45–60 s e 25–30 s | 4 s |

Da aggiungere, per una macchina nuova: installare il sistema e Docker, scaricare o
compilare le immagini (dipende dalla linea; contare da 10 a 30 minuti) e trovare
l'archivio e la chiave. Il tempo di caricamento cresce con il database: **non
abbiamo misurato database da decine di GB**. Il tempo del proprio impianto è quello
che stampa `make restore-test` sul proprio backup: è il numero da scrivere nella
[tabella delle prove](#la-prova-mensile).

## I backup

Sono due, e servono entrambi:

| | Database | Archivio completo |
|---|---|---|
| Comando | `make backup-now` | `make backup-full` |
| File in `backups/` | `openedge_<db>_<data>_<ora>.sql.gz` (`.age` se cifrato) | `openedge-full_<data>_<ora>.tar.age` o `.tar.enc` |
| Contiene | configurazione, tag, storico, allarmi, utenti, audit | il database **e** `.env`, utenti del broker, certificati, Grafana, override di compose, modifiche fatte a mano ai file |
| Serve per | dati persi, sullo stesso server | un server nuovo |
| Cifrato | se `BACKUP_AGE_RECIPIENT` è impostato | sempre |

Senza `ENCRYPTION_KEY`, che sta in `.env`, le password salvate nel database non si
leggono più ([sotto](#se-la-encryption_key-è-persa)). Per questo il solo database non
basta a ricostruire un server.

**Non sono nell'archivio completo**: Redis (si ricostruisce da solo), metriche e log
del monitoraggio, valori ancora in coda sul disco dei driver, i backup fatti dalla
pagina web (sono copie dello stesso database), ciò che sta fuori dalla cartella
(cron, systemd, firewall, keepalived) e le edge box, che hanno la loro
configurazione e si ricollegano da sole.

Ogni file ha accanto il suo `.sha256`. Un file che ha il nome di un backup è
completo e riletto: finché viene scritto ha un nome nascosto. Gli script usano solo
il container di PostgreSQL, quindi funzionano anche con core-api fermo o guasto. I
backup automatici della pagina web hanno lo stesso formato, stanno nel volume Docker
`backups` e si ripristinano con gli stessi comandi: `make restore-list` elenca gli uni
e gli altri.

### Preparare la cifratura

`age` cifra con una chiave pubblica: il server scrive backup che lui stesso non sa
leggere. È già nell'immagine di core-api; non serve installarlo sul server.

1. Su un **altro** computer: `age-keygen -o age-key.txt`
2. In `.env` sul server, la riga `# public key`: `BACKUP_AGE_RECIPIENT=age1...`
3. Custodire `age-key.txt` in due posti che non siano il server: il password
   manager dell'azienda e una copia stampata o su chiavetta in cassaforte.

**Senza quella chiave i backup cifrati non li apre nessuno, noi compresi.**

Senza age, `make backup-full` chiede una passphrase (AES-256 con openssl). Per farlo
girare da cron la passphrase va in un file leggibile solo da root, indicato da
`BACKUP_PASSPHRASE_FILE`: chi entra nel server la legge, quindi age è meglio.

### Programmarli e portarli fuori

```cron
# /etc/cron.d/openedge
30 2 * * * root cd /opt/openedge && ./scripts/backup.sh       >> /var/log/openedge-backup.log 2>&1
0  4 * * 0 root cd /opt/openedge && ./scripts/backup-full.sh  >> /var/log/openedge-backup.log 2>&1
0  5 * * * root cd /opt/openedge && ./scripts/backup-to-usb.sh /mnt/nas >> /var/log/openedge-backup.log 2>&1
```

Un backup sullo stesso disco del database muore con lui. Almeno una copia va su un
altro apparecchio, e una fuori dallo stabilimento o staccata dalla rete: un
ransomware cifra anche il NAS che trova montato.

- `make backup-to-usb USB=/media/disco` copia i più recenti dei due tipi su
  qualsiasi cartella montata, li rilegge e ne controlla la somma. Se la cartella è sul
  disco del server (di solito vuol dire che il NAS non è montato) si ferma con un
  errore invece di riempire il server.
- `make backup-full OUTPUT=/mnt/nas` scrive direttamente lì.
- I backup automatici si copiano da soli su uno storage S3: [BACKUP.md](BACKUP.md).

Si cancellano dopo `BACKUP_RETENTION_DAYS` giorni (30), e solo quando ne esiste uno
nuovo riuscito. Vale anche per le copie fatte da `backup-to-usb.sh`; quelle che
`make backup-full OUTPUT=...` scrive altrove, anche.

## Ripristinare il database

Con lo stack acceso:

```bash
make restore-list                                                    # i backup presenti
make restore-test BACKUP=openedge_industrial_edge_20261224_030000.sql.gz   # si ripristina? non cambia nulla
make restore      BACKUP=openedge_industrial_edge_20261224_030000.sql.gz
```

Per un file cifrato aggiungere `IDENTITY=/media/chiavetta/age-key.txt`.

Il backup viene caricato in un database **nuovo**, mentre l'impianto continua a
lavorare su quello attuale. Solo quando la copia è completa e controllata i due
vengono scambiati: core-api, historian e driver-manager si fermano per pochi secondi
e ripartono. Se qualcosa va storto prima dello scambio (file danneggiato, chiave
sbagliata, spazio insufficiente) il database attuale non è stato toccato.

Dopo:

1. guardare la tabella stampata: tag, gateway e periodo dello storico sono quelli
   attesi?
2. accedere e controllare valori, trend e allarmi;
3. se il backup era quello sbagliato: `make restore-undo`;
4. quando è tutto a posto: `make restore-drop-previous` libera lo spazio del
   database di prima, che fino ad allora resta sul server. Restano anche quelli di
   ripristini precedenti: `./scripts/restore.sh --undo <database>` ne rimette uno
   preciso.

Serve spazio per una seconda copia del database: lo script lo controlla prima.

Si ripristinano anche i backup delle versioni precedenti: `openedge_<data>.sql.gz`,
i `.zip` scaricati dalla pagina web e i file di un TimescaleDB più vecchio, che viene
portato alla versione attuale. Alcune vecchie versioni producevano `.zip` **senza
storico**: `make restore-test` lo mostra (`history 0 values, empty`) prima che si
tocchi qualcosa.

Con una coppia attivo/standby il ripristino si fa sul server attivo: allo standby
arriva con la replica.

## Ricostruire il server su una macchina nuova

Servono: l'archivio `openedge-full_*`, il suo `.sha256` e la chiave age (o la
passphrase).

1. **Spegnere il vecchio server**, se è ancora acceso, e impedirgli di ripartire: due
   server interrogherebbero gli stessi PLC.
2. Installare Linux, Docker con il plugin compose e git.
3. Prendere OpenEdge alla **stessa versione**:
   ```bash
   git clone https://github.com/inferis995/openedge.git /opt/openedge
   cd /opt/openedge
   git checkout v4.0.0        # la versione che girava
   ```
   Se non la si conosce, avviare comunque il passo 5: se la cartella non va bene, lo
   script si ferma e stampa il `git checkout` da eseguire.
4. Copiare l'archivio e il `.sha256` nella macchina. **Non** creare `.env` e **non**
   lanciare `make start`: arriva tutto dall'archivio.
5. Ripristinare:
   ```bash
   ./scripts/restore-full.sh /media/disco/openedge-backups/openedge-full_20261224_040000.tar.age \
     --identity /media/chiavetta/age-key.txt
   ```
   Lo script controlla l'archivio, mostra che cosa contiene e chiede conferma; rimette
   `.env`, utenti del broker, certificati e Grafana, scarica o compila le immagini,
   carica il database e avvia tutto.
6. Dare alla macchina l'indirizzo di quella vecchia (IP, o il nome DNS di
   `PUBLIC_HOST`): browser, edge box e client MQTT la cercano lì. La CA di Caddy è
   quella di prima, quindi i certificati installati sui PC restano validi.
7. Rifare ciò che stava fuori dalla cartella: `sudo make install-service`, cron dei
   backup, firewall, keepalived.
8. Controllare: accesso, ultimi valori, tutti i gateway collegati, un allarme di
   prova che arriva. Poi fare subito un `make backup-full` nuovo.

Su un VPS e su una coppia i passi sono gli stessi: l'archivio ricorda con quali file
girava l'installazione (`docker-compose.vps.yml`, `docker-compose.ha.yml`), e
`make install-service` li usa anche per l'avvio al boot. Su Coolify gli script non girano: i volumi e le variabili
sono suoi. Lì servono i backup automatici con copia su S3, e una copia delle variabili
d'ambiente tenuta altrove (`ENCRYPTION_KEY` per prima).

Senza internet: portare con l'archivio anche il
[pacchetto](DEPLOYMENT.md#su-un-server-senza-internet) della versione installata, dal
quale vengono le immagini (`gzip -dc images.tar.gz | docker load`) e i file, e usare
`--no-build`.

### Se la `ENCRYPTION_KEY` è persa

Nel database le password e le chiavi sono cifrate con la `ENCRYPTION_KEY` del
`.env`: chi ruba un backup non le legge, e nemmeno chi l'ha persa. Storico,
allarmi, documenti e utenti restano intatti. Con una chiave nuova:

| Che cosa | Che cosa succede | Che cosa fare |
|---|---|---|
| Password degli utenti | niente: sono hash, non dipendono dalla chiave | niente |
| Verifica in due passaggi | il codice del telefono non è più accettato; i codici di recupero sì | l'amministratore la azzera: Utenti → scudo, o `openedge users reset-mfa <utente>`. Ogni utente la configura di nuovo |
| Accesso MQTT dell'interfaccia web | se ne crea uno nuovo da solo entro un minuto | niente |
| Accesso MQTT delle organizzazioni | le edge box già installate continuano a lavorare; il pacchetto per una nuova risponde `409` | per averne uno nuovo: `DELETE FROM org_mqtt_credentials WHERE org_id = …` nel database, poi installare di nuovo le edge box di quell'organizzazione |
| Webhook | non partono, e la pagina dice perché | crearli di nuovo: il segreto cambia |
| SMTP, SSO, ERP, SIEM, inoltri MQTT, copia remota dei backup, chiavi dei contatori wireless M-Bus | non funzionano | scrivere di nuovo la password nella loro pagina |
| Notifiche push | non arrivano | [MOBILE.md](../modules/MOBILE.md) |

Se la chiave vecchia si ritrova, rimetterla in `.env` e ripetere `make up`: tutto
torna leggibile, tranne quello che è stato riscritto nel frattempo.

Le password degli apparecchi (PLC, server OPC UA, broker esterni) nella
configurazione dei gateway non sono cifrate nel database: l'API e l'interfaccia non
le mostrano, ma un backup le contiene. È un motivo in più per cifrare i backup.

### Se la `ENCRYPTION_KEY` è persa

Nel database le password e le chiavi sono cifrate con la `ENCRYPTION_KEY` del
`.env`: chi ruba un backup non le legge, e nemmeno chi l'ha persa. Storico,
allarmi, documenti e utenti restano intatti. Con una chiave nuova:

| Che cosa | Che cosa succede | Che cosa fare |
|---|---|---|
| Password degli utenti | niente: sono hash, non dipendono dalla chiave | niente |
| Verifica in due passaggi | il codice del telefono non è più accettato; i codici di recupero sì | l'amministratore la azzera: Utenti → scudo, o `openedge users reset-mfa <utente>`. Ogni utente la configura di nuovo |
| Accesso MQTT dell'interfaccia web | se ne crea uno nuovo da solo entro un minuto | niente |
| Accesso MQTT delle organizzazioni | le edge box già installate continuano a lavorare; il pacchetto per una nuova risponde `409` | per averne uno nuovo: `DELETE FROM org_mqtt_credentials WHERE org_id = …` nel database, poi installare di nuovo le edge box di quell'organizzazione |
| Webhook | non partono, e la pagina dice perché | crearli di nuovo: il segreto cambia |
| SMTP, SSO, ERP, SIEM, inoltri MQTT, copia remota dei backup, chiavi dei contatori wireless M-Bus | non funzionano | scrivere di nuovo la password nella loro pagina |
| Password degli apparecchi nei gateway (server OPC UA, SNMP, broker MQTT, Redis, LoRaWAN) | il gateway va in errore e dice quale password manca; non prova ad accedere, per non far bloccare l'account sull'apparecchio. Gli altri gateway lavorano | scrivere di nuovo la password nelle impostazioni del gateway |
| Certificato client di un gateway OPC UA | il gateway va in errore e dice che la chiave non si legge | `DELETE FROM opcua_client_identities WHERE gateway_id = …` nel database: ne crea uno nuovo, da far accettare al server OPC UA |
| Notifiche push | non arrivano | [MOBILE.md](../modules/MOBILE.md) |

Se la chiave vecchia si ritrova, rimetterla in `.env` e ripetere `make up`: tutto
torna leggibile, tranne quello che è stato riscritto nel frattempo.

Un'edge box non ha una chiave propria: le password dei suoi apparecchi, che
riceve dal server, stanno in chiaro nel suo database locale. Chi può aprire la box
le può leggere, come leggerebbe la chiave se ci fosse.

## Aggiornare e tornare indietro

```bash
make update-check      # che cosa cambierebbe
make update            # chiede conferma; YES=1 per cron, TO=v4.0.1 per una versione precisa
make update-rollback   # torna alla versione di prima dell'ultimo aggiornamento
```

`make update` fa un backup e si ferma se non riesce; scarica e compila la nuova
versione mentre quella attuale lavora; riavvia; aspetta che core-api sia pronto, che
ogni servizio sia su e che nuovi valori arrivino nello storico. Se uno di questi
controlli fallisce **torna da solo** alla versione di prima.

Il database non torna indietro da solo: dentro ci sono i dati dell'impianto arrivati
dopo l'aggiornamento, e di norma la versione precedente ci lavora senza problemi.
Quando è necessario, lo script stampa il comando per ripristinare quello di prima
(`--rollback-db` lo fa subito, perdendo ciò che è stato scritto dopo).

Se i file dell'installazione sono stati modificati a mano, l'aggiornamento si rifiuta
invece di cancellare le modifiche: vanno in `.env` o in
`docker-compose.override.yml`, che non tocca mai.

Un server senza internet si aggiorna con un pacchetto portato su un disco, con gli
stessi controlli: [Su un server senza internet](DEPLOYMENT.md#su-un-server-senza-internet).

## La prova mensile

OpenEdge prova da solo, una volta al mese, l'ultimo backup automatico
([BACKUP.md](BACKUP.md)). Quello che un server non può provare è se la copia **esterna**
e la **chiave** ci sono davvero. Una volta al mese, dieci minuti:

1. `make restore-list`: l'ultimo backup è di ieri?
2. `make restore-test BACKUP=<l'ultimo>`, **dalla copia esterna** (chiavetta o NAS) e,
   se cifrato, **con la chiave presa dalla cassaforte**: è lei che si sta provando.
   Non tocca il database in uso.
3. Annotare righe, periodo dello storico e tempo, che lo script stampa.
4. Due volte l'anno, e dopo ogni cambio di server: `restore-full` su una macchina di
   prova **staccata dalla rete dei PLC**.

La direttiva NIS2 (art. 21, par. 2, lett. c) chiede continuità operativa, gestione
dei backup e ripristino in caso di disastro. Questa tabella, compilata e firmata, è
la prova che si fa davvero:

| Data | Backup provato (nome del file) | Origine (server, NAS, chiavetta) | Tipo (`restore-test` / `restore-full`) | Valori e periodo ritrovati | Tempo | Esito e problemi | Eseguito da | Verificato da (firma) |
|---|---|---|---|---|---|---|---|---|
| | | | | | | | | |
| | | | | | | | | |
| | | | | | | | | |

E gli obiettivi concordati con l'impianto, da rivedere ogni anno:

| | Obiettivo | Ultima misura |
|---|---|---|
| RPO (dati che si accetta di perdere) | | |
| RTO (tempo per tornare operativi) | | |
| Dove sono le copie esterne | | |
| Dove sono le due copie della chiave, e chi vi accede | | |

## Limiti

- **Non si può tornare a un istante preciso** (point-in-time recovery). Non
  archiviamo i WAL di PostgreSQL: si torna all'ora di un backup, non a "un minuto
  prima dell'errore". Per un impianto che ne ha bisogno: backup più frequenti, o
  uno strumento dedicato (pgBackRest, WAL-G) accanto a OpenEdge, che non forniamo e
  non abbiamo provato.
- Il backup è una copia logica dell'intero database: su storici da decine di GB
  backup e ripristino diventano lunghi. Misurare con `make restore-test`, e
  regolare la durata dello storico (Impostazioni → Sistema).
- La replica della coppia attivo/standby è asincrona: vedi
  [HIGH_AVAILABILITY.md](HIGH_AVAILABILITY.md).
- Che `make backup-now` e `make restore` funzionino è verificato a ogni modifica del
  codice dal job di CI "Backup and Restore" (`test/backup/run.sh`): anche con
  core-api fermo, file danneggiati, file cifrati, un TimescaleDB più vecchio, il
  database cancellato e il server ricostruito da zero. Su Windows gli stessi
  script non sono provati in automatico: [windows/README.md](../../windows/README.md).
