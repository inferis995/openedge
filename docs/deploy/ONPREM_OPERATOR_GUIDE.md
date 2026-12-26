# OpenEdge: guida per l'operatore (on-prem)

Il riferimento da 10 minuti per chi ha appena acceso il PC di OpenEdge in
reparto. Per la guida di installazione e amministrazione di sistema vedere
[DEPLOYMENT.md](DEPLOYMENT.md).

---

## 1. Accesso quotidiano

La UI si raggiunge a uno di questi indirizzi:

| Come è stata installata la macchina | Da aprire nel browser |
|---|---|
| Installazione standard (porta 3000) | `http://<openedge-pc>:3000` |
| TLS con Caddy (`make onprem-tls`) | `https://<openedge-host>` |
| Modalità chiosco | già aperta a schermo intero all'avvio |

Credenziali predefinite: **`admin / admin123`**: cambiarle al primo accesso
(oppure impostare `OPENEDGE_INITIAL_ADMIN_PASSWORD` in `.env` prima del primo
avvio, così vengono sostituite automaticamente).

In fondo alla barra laterale c'è la scelta della lingua: si può passare da
italiano a inglese in qualsiasi momento; la scelta resta salvata nel browser.

---

## 2. Le pagine che un operatore usa ogni giorno

### Trend
Scegliere uno o più tag (fino a 30) e vederli nel tempo, in diretta o in un
periodo passato. Utile per "la linea 1 oggi è stabile?" e "era così anche
ieri?" (*Confronta con*). Un tratto vuoto vuol dire che in quel momento il
valore non era noto, di solito perché il collegamento era caduto. Si possono
scrivere **note** sul grafico, salvare una **vista** con un nome ed
**esportare** in Excel o CSV. Tutto in [HISTORIAN.md](../modules/HISTORIAN.md).

### Allarmi
Allarmi attivi e recenti di tutto l'impianto. Da qui gli operatori possono
confermare un allarme (con audit).

### Ricette macchina
La funzione SCADA per eccellenza. Una *ricetta* è un insieme con nome di
coppie (tag, valore). L'operatore apre una ricetta, fa clic su **Carica questa
ricetta** e il sistema scrive in un colpo solo ogni valore sul PLC. Ogni
caricamento viene registrato con il nome dell'operatore nello storico delle
esecuzioni: perfetto per indagini del tipo "chi ha caricato la ricetta Verde
Blu alle 03:00?".

> Suggerimento: creare una ricetta per prodotto, per turno, per ciclo di
> lavaggio. Gli errori capitano comunque, ma capitano *una volta* e l'audit
> lo mostra.

### Report
Esportazioni CSV di:
- **Storico dei tag**: le letture salvate, o un valore ogni quarto d'ora, ora
  o giorno, dei tag scelti; in Excel o in CSV, con gli orari dell'impianto.
- **Eventi di allarme**: tutte le attivazioni e i rientri con gravità e
  valore.
- **Log di audit** *(solo amministratori)*: ogni azione degli operatori su
  tutto il sistema.

Aprire il file in Excel o LibreOffice. Lo storico dei tag ha gli orari
dell'impianto e, nel formato italiano, si apre con un doppio clic; allarmi e
audit hanno gli orari in UTC.

### Diagnostica *(solo amministratori)*
Salute in tempo reale: uso del disco, carico della CPU, memoria, stato dei
collegamenti di rete e ping dei singoli servizi. Si aggiorna ogni 5 s.
**Consultarla PRIMA di chiamare l'assistenza**: la maggior parte dei problemi
compare prima qui (un disco vicino al 100%, una porta di rete instabile,
Postgres lento a rispondere).

---

## 3. Cose da NON fare senza un backup

Queste azioni sono distruttive: fare prima un'istantanea
(`make backup-now`):

- Caricare una ricetta scritta da altri
- Modificare le soglie di allarme durante l'orario di produzione
- Eliminare tag, gateway o siti
- Eseguire `make update` (fa un backup automatico, ma una seconda copia su
  una chiavetta USB è lo standard industriale)

---

## 4. Comandi quotidiani dell'amministratore di sistema

```bash
make backup-now                                     # backup al volo
make backup-full                                    # tutto il necessario per rifare il server, cifrato
make backup-to-usb USB=/media/usbkey                # copia gli ultimi backup su USB
make restore-list                                   # i backup presenti
make restore-test BACKUP=<file>                     # il backup si ripristina? (non cambia nulla)
make restore BACKUP=<file>                          # ripristino; make restore-undo per annullarlo
make update-check                                   # mostra cosa cambierebbe un aggiornamento
make update                                         # aggiorna; se la nuova versione non va, torna indietro
make update-rollback                                # torna alla versione di prima
sudo systemctl status openedge                      # lo stack è in esecuzione?
sudo journalctl -u openedge -f                      # segue i log (Linux/systemd)
sudo systemctl restart openedge                     # riavvia tutto
```

Per l'equivalente su Windows vedere `windows/README.md`. Backup automatici e
ripristino dall'interfaccia: [BACKUP.md](BACKUP.md).

### Dietro un reverse proxy aziendale, o dentro un portale

Due impostazioni nel file `.env`, da applicare con `docker compose up -d web-ui core-api`
(con l'HTTPS di OpenEdge attivo anche `docker compose --profile tls up -d caddy`):

- `TRUSTED_PROXIES`: serve se davanti a OpenEdge c'è un proxy o un bilanciatore
  **su un'altra macchina**. Va scritto il suo indirizzo insieme alla rete docker,
  per esempio `192.0.2.10,172.18.0.0/16` (la rete si legge con
  `docker network inspect openedge-net`). Senza, tutti gli utenti che
  passano dal proxy risultano un solo client: nel registro di audit compare
  l'indirizzo del proxy, e i limiti sugli accessi e sulle richieste valgono per
  tutti insieme (con molti utenti le pagine rispondono `429`). Con il solo
  HTTPS di OpenEdge (`make onprem-tls`) non serve nulla.
- `FRAME_ANCESTORS`: serve se un altro sito (intranet, pagina di un chiosco)
  mostra OpenEdge dentro una propria pagina, per esempio
  `https://intranet.example.com`. Senza, quel riquadro resta vuoto.

---

### Password di esempio ancora in uso

Se `make update` avvisa che `POSTGRES_PASSWORD` o `MQTT_ADMIN_PASSWORD` è quella di
esempio, chiunque la conosce: sta nel codice pubblico. Non basta cambiarla in `.env`,
perché quella vera è dentro il database e dentro il broker:

```bash
NUOVA=$(openssl rand -hex 16); echo "$NUOVA"
docker compose exec postgres psql -U industrial_user -d industrial_edge -c "ALTER ROLE industrial_user PASSWORD '$NUOVA'"
docker compose exec mosquitto sh -c 'mosquitto_ctrl -h localhost -u "$MQTT_ADMIN_USER" -P "$MQTT_ADMIN_PASSWORD" dynsec setClientPassword "$MQTT_ADMIN_USER" "$1"' sh "$NUOVA"
nano .env                # POSTGRES_PASSWORD e MQTT_ADMIN_PASSWORD: la stessa NUOVA
docker compose up -d     # riavvia ciò che le usa
docker rm -f $(docker ps -q --filter 'name=^driver-')   # i driver ripartono da soli con la nuova
```

---

## 5. Configurare le notifiche (e-mail o Telegram)

Gli allarmi servono solo se raggiungono l'operatore alle 03:00. Aprire
**Impostazioni → Notifiche** e compilare uno dei due canali o entrambi:

### E-mail (qualsiasi relay SMTP)
- `notif_email_enabled` = true
- `notif_email_smtp_host` / `_port` / `_username` / `_password`
- `notif_email_from` (mittente)
- `notif_email_to` (separati da virgola)
- `notif_email_use_tls` = true per la porta 465, false per la 587 (STARTTLS).

Gmail: creare una **password per le app**
(https://myaccount.google.com/apppasswords): la password normale non
funziona.

### Telegram (consigliato: più semplice, gratuito, notifiche push sul telefono)
1. Scrivere a [@BotFather](https://t.me/BotFather), `/newbot`, ottenere il token.
2. Aggiungere il bot a un gruppo (o scrivergli in privato) e inviare un messaggio qualsiasi.
3. Aprire `https://api.telegram.org/bot<TOKEN>/getUpdates` e copiare il
   `chat.id` (negativo per i gruppi, positivo per le chat private).
4. Impostare `notif_telegram_enabled` = true e incollare token e chat id.

### Filtri (valgono per entrambi i canali)
- `notif_min_severity`: scarta gli eventi sotto questo livello (low / medium /
  high / critical).
- `notif_on_cleared`: notifica anche quando un allarme rientra (disattivato
  per default).
- `notif_rate_limit_per_min`: limite (default 60) per sopravvivere ai sensori
  instabili.

Poi fare clic su **Invia una prova** per inviare un finto allarme a ogni canale
attivo. Il risultato riporta l'esito o l'errore per canale, così si
correggono subito gli errori di battitura.

---

## 6. Modalità chiosco / HMI

Per un PC touchscreen fisso su cui l'operatore non deve mai vedere il desktop.

### Linux
```bash
./scripts/install-kiosk-linux.sh https://openedge.local
# Riavviare il PC. Il browser parte a schermo intero sulla UI di OpenEdge.
# Per annullare:
./scripts/install-kiosk-linux.sh https://openedge.local --uninstall
```

### Windows
```powershell
# Come amministratore:
.\windows\install-kiosk.ps1 -Url https://openedge.local
# Poi attivare l'accesso automatico per l'utente operatore (netplwiz) e
# disattivare lo screensaver. Riavviare per vedere partire il chiosco.
```

---

## 7. Risoluzione dei problemi in una riga

| Sintomo | Prima cosa da provare |
|---|---|
| La UI mostra "Services starting up..." per più di 2 minuti | `sudo journalctl -u openedge -f` (Linux) o i log dei container (Windows). Di solito Postgres si sta inizializzando. |
| I tag risultano "stale" (non aggiornati) | Pagina Diagnostica → verificare che il container driver-manager sia attivo. Poi controllare il topic di salute MQTT del gateway in Monitor MQTT. |
| I valori live si muovono ma i grafici storici sono fermi | `docker compose exec engine-historian wget -qO- http://127.0.0.1:9464/health` dice che cosa manca (broker o database). I valori intanto sono sul disco e vengono scritti quando il database torna. |
| Il caricamento di una ricetta risulta "fallito" | La pubblicazione MQTT verso il gateway non è riuscita. Verificare che il broker sia attivo (Diagnostica) e che il container del driver del gateway sia in esecuzione. |
| Gli allarmi non arrivano per e-mail | Impostazioni → Notifiche → "Invia una prova". L'errore per canale dice esattamente cosa non va (autenticazione, host, destinatario). |
| L'ultimo backup non è riuscito | Impostazioni → Sistema → Backup: la pagina dice perché (di solito lo spazio sul disco). Risolto il problema, **Fai un backup ora**. Vedere [BACKUP.md](BACKUP.md). |
| Il disco si riempie in fretta | Impostazioni → Sistema → Diagnostica, riquadro Disco. Di solito la conservazione dell'historian non elimina abbastanza in fretta: controllare **Durata dello storico** (`historian_retention_days`) in Impostazioni → Sistema, e in **Storicizzazione** quali tag salvano più letture al giorno: a una misura che scrive a ogni scansione si dà una banda morta ([HISTORIAN.md](../modules/HISTORIAN.md#conservazione-e-spazio)). |
| Dopo un aggiornamento qualcosa non va | `make update-rollback`: torna alla versione di prima, senza perdere dati. Se l'aggiornamento non è partito, l'ha già fatto da solo. |
| Server perso, o database rovinato | [DISASTER_RECOVERY.md](DISASTER_RECOVERY.md), un passo alla volta. |
| Dopo un aggiornamento le modifiche sono rifiutate ("the upgrade of the database … is incomplete") | Impostazioni → Sistema → Diagnostica, riquadro Schema del database: dice quali istruzioni sono fallite e perché. L'aggiornamento viene ritentato da solo; di solito basta che finisca ciò che blocca il database (un backup in corso). Vedere [DEPLOYMENT.md](DEPLOYMENT.md), "Schema del database e migrazioni". |
| L'operatore ha dimenticato la password | Impostazioni → Utenti → reset. In modalità on-prem non c'è il reset via e-mail (di proposito: SMTP non è garantito). |

---

## 8. Glossario

- **Tag**: una variabile del PLC con un nome (es. `temperature_oven_1`).
- **Gateway**: un PLC (o un'istanza di driver). Ha molti tag.
- **Sito / Area**: raggruppamento fisico (stabilimento / linea di produzione).
- **Driver**: un container che parla con un gateway nel suo protocollo
  nativo (Modbus, S7, OPC-UA, MQTT).
- **Driver-manager**: supervisiona i container dei driver; sta vicino ai PLC.
- **Historian**: hypertable TimescaleDB che conserva i campioni dei tag.
- **Allarme**: una regola più gli eventi generati quando la regola scatta.
- **Ricetta**: un insieme con nome di coppie (tag, valore) che un operatore
  carica in un colpo solo.
- **Log di audit**: registro in sola aggiunta di ogni azione rilevante degli
  operatori.
