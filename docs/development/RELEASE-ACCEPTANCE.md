# Collaudo di un rilascio on-prem

Cosa verificare prima di consegnare un'installazione di OpenEdge a un cliente.

Questa **non** è una checklist generica. Ogni voce qui sotto corrisponde a un
difetto che era presente in questo codice ed è stato corretto: sono le cose
che più probabilmente tornano a rompersi dopo una modifica, e diverse sono
invisibili dalla UI se non le si cerca di proposito.

Copertura automatica: `make test-go` (unitari, circa 420 test) e
`make test-e2e` (collaudo, su uno stack in esecuzione). **Nessuno dei due gira
su hardware reale**: a questo serve la sezione 3.

---

## 0. Prima di iniziare

```bash
git log --oneline -1          # annotare il commit che si rilascia
make start                    # primo avvio: genera tutti i segreti in .env
```

`make start` stampa la password dell'amministratore generata. Registrarla nel
password manager del cliente e **non** riutilizzarla tra installazioni.

| Controllo | Atteso |
|---|---|
| `grep ENCRYPTION_KEY .env` | presente, 32 caratteri |
| `grep OPENEDGE_INITIAL_ADMIN_PASSWORD .env` | presente, non `CHANGE_ME` |
| `make logs \| grep -i "SECURITY WARNING"` | **nessun output** |

L'ultimo conta: core-api avvisa in modo vistoso se un amministratore globale
usa ancora la password predefinita o se `ENCRYPTION_KEY` non è utilizzabile.
Un avvio pulito non stampa né l'uno né l'altro.

---

## 1. Suite automatiche

```bash
make test-go                        # unitari + race detector
make test-e2e                       # collaudo, richiede lo stack in esecuzione
cd services/web-ui && npm run test:run && npx tsc --noEmit
```

Devono passare tutte e tre. `make test-e2e` è quella che dimostra che il
sistema assemblato funziona: pilota le API reali e il broker reale e verifica
il risultato dall'altra parte.

---

## 2. Multi-tenancy (solo se il cliente ospiterà più di un'organizzazione)

Coperta da `make test-e2e`, ma vale la pena confermarla a mano
sull'installazione reale, perché è il guasto con le conseguenze peggiori:

1. Creare due organizzazioni, e un utente **admin** in ciascuna.
2. Con l'accesso dell'amministratore dell'organizzazione A, confermare che
   **non** si può:
   - vedere gli utenti dell'organizzazione B in Utenti
   - aprire tag, gateway o trend dell'organizzazione B
   - scaricare l'installer edge dell'organizzazione B
   - raggiungere `/api/organizations/<B>/api-keys`
3. Confermare che il backup completo del database e il CSV di audit sono
   rifiutati a entrambi, e disponibili solo all'amministratore globale.

Qualsiasi successo qui blocca la consegna.

---

## 3. Messa in servizio in campo: richiede il PLC reale

**Nulla nella CI copre questa parte.** Questi sono i difetti a livello di
driver che sono stati corretti; ciascuno produceva valori plausibili ma
sbagliati, che è proprio ciò che un operatore non riesce a notare.

### 3.1 Booleani indirizzati per bit (S7)

Configurare un tag su un **bit diverso da zero**, es. `M0.3` o `DB1.DBX0.5`.

- Forzare il bit a true sul PLC → il tag deve leggere **true**.
- Forzarlo a false → **false**.

> In passato leggeva sempre `false` con qualità GOOD qualunque fosse il PLC,
> perché la richiesta di lettura ignorava l'offset del bit. Provare solo il
> bit 0 lo nasconde.

### 3.2 Scalatura in unità ingegneristiche su un setpoint

Configurare un tag con scalatura (es. grezzo 0–27648 ↔ EU 0–100) e un widget
setpoint.

- Scrivere **50** dalla UI.
- Leggere il registro grezzo sul PLC: deve essere ≈ **13824**, non 50.

> Una scalatura inversa sbagliata mandava il numero EU direttamente nel
> registro; la rilettura è scalata in EU, quindi la UI sembrava coerente
> mentre la macchina lavorava allo 0,2% invece che al 50%.

### 3.3 Riconnessione

Con il driver che interroga normalmente:

- Scollegare il cavo di rete del PLC per circa 1 minuto, poi ricollegarlo.
- I valori devono riprendere **senza riavviare alcun container**.
- Durante l'interruzione la UI deve mostrare i tag come cattivi/non
  aggiornati, non con l'ultimo valore buono in verde.
- Ripetere per il broker MQTT (`docker restart openedge-mosquitto`).

### 3.4 Dall'allarme alla notifica, da un capo all'altro

Configurare un canale di notifica (e-mail, Telegram, Slack, Teams o
PagerDuty) e impostare `notif_min_severity` in modo appropriato.

1. Configurare un allarme di alta su un tag reale.
2. Portare il processo oltre la soglia.
3. Confermare **tutto** quanto segue:
   - l'allarme compare nella UI
   - compare una riga in `alarm_events`
   - **la notifica arriva davvero**
4. Riportare il valore sotto la soglia meno la banda morta → l'allarme
   rientra, e PagerDuty (se usato) risolve automaticamente l'incidente.

> Tutto questo percorso era morto in silenzio: gli allarmi venivano salvati,
> il dispatcher era implementato, e nessuno pubblicava sul topic che li
> collegava. Verificare che il messaggio arrivi, non dedurlo dalla UI.

### 3.5 Un picco transitorio non deve generare un allarme

Con un ritardo configurato (es. 30 s) su una soglia di 100 con banda morta 5:

- Portare il valore a 101 per una scansione, poi lasciarlo assestare a 97.
- **Nessun allarme** deve scattare.

### 3.6 Sparkplug (solo se il cliente usa un host Sparkplug)

Puntare Ignition, HiveMQ o l'host del cliente verso il broker.

- L'edge node deve comparire dopo l'NBIRTH, con i suoi device.
- I valori devono arrivare senza che l'host ripeta in ciclo richieste di
  rebirth.
- Fermare un driver → l'host deve vedere morire il nodo.

---

## 4. Integrità dei dati

1. Lasciare girare il sistema per circa 15 minuti con valori reali.
2. Aprire un trend e confermare che lo storico è continuo e che i valori
   coincidono con il PLC.
3. Usare un tag il cui alias contiene un **trattino o uno spazio**: in
   passato non venivano mai storicizzati, in silenzio.
4. Fermare un driver per 2 minuti → il trend deve mostrare un **buco**, non
   una linea retta attraverso l'interruzione.
5. Cambiare la storicizzazione di un tag (`openedge history storage set <tag>
   --deadband 1`) → vale dalla lettura successiva, senza riavvii.
6. La media di ieri dello stesso tag è la stessa ovunque: `openedge history
   stats <tag> --start yesterday --end today`, la scheda Analisi del trend,
   il riepilogo del file Excel, un report giornaliero.
7. Esportare un mese in Excel e in CSV: il numero di righe è quello che la
   CLI o la pagina dicono, il file si apre, gli orari sono dell'impianto.

---

## 5. Backup e ripristino

Un backup che nessuno ha ripristinato non è un backup.

```bash
make backup-now
ls -lh backups/                 # dimensione non banale, data recente
make restore-test BACKUP=<file> # si ripristina davvero, in un database di prova
make backup-full                # database, .env, certificati, broker: cifrato
```

Poi, **su una macchina o VM usa e getta** (mai il sistema in produzione del
cliente), ricostruire il server dall'archivio completo
([DISASTER_RECOVERY.md](../deploy/DISASTER_RECOVERY.md)) e confermare che tag,
utenti e storico tornano.

Confermare anche i backup dell'applicazione (Impostazioni → Sistema → Backup,
[BACKUP.md](../deploy/BACKUP.md)): **Fai un backup ora** e **Prova un ripristino
ora** devono riuscire, e il giorno dopo l'installazione la pagina deve mostrare
il backup della notte.

---

## 6. Postura di sicurezza

| Controllo | Atteso |
|---|---|
| `docker compose ps` | Postgres, Redis e core-api in ascolto su `127.0.0.1`, non `0.0.0.0` |
| `curl http://<host>:8081/metrics` da un'altra macchina | rifiutato, oppure richiede `METRICS_TOKEN` |
| Pagina di accesso dalla rete | HTTPS (`make onprem-tls`); altrimenti il JWT attraversa in chiaro la LAN dello stabilimento |
| `git status` nella cartella di installazione | `mosquitto/config/dynamic-security.json` **non** tracciato |
| Password dell'amministratore predefinito | cambiata, oppure quella generata registrata e diversa per ogni sito |

Attivare l'MFA per ogni amministratore prima della consegna.

---

## 6b. Permessi, quando si aggiorna un'installazione esistente

Saltare su un'installazione nuova; conta solo dove esistono già degli account.

Sette permessi per utente venivano salvati, mostrati come caselle nella
pagina Utenti, e non applicati a nulla: il middleware che li controlla non
era montato su alcuna route. Togliere la spunta salvava, si ripresentava
senza spunta, e non cambiava nulla di ciò che un account poteva fare. Ora
sono applicati, il che sposta i paletti in due direzioni insieme.

**Account che perdono qualcosa.** Un non amministratore senza riga in
`role_permissions` viene negato per default, quindi al primo avvio dopo questo
aggiornamento un utente semplice non può:

- scrivere un tag o caricare una ricetta: ogni pulsante di sinottico,
  setpoint e ricetta
- esportare tag o report OEE
- leggere il log di audit

Gli amministratori non sono toccati: `RequirePermission` li ammette prima di
consultare la tabella.

**Account che guadagnano qualcosa.** Confermare allarmi, modificare ricette,
gestire turni e scaricare l'installer edge richiedevano un amministratore.
Ora seguono il proprio permesso, quindi questi compiti si possono delegare
senza dare un account di amministratore: è così che una sala controllo smette
di condividere un unico login a cui nessuno può attribuire nulla.

Prima che inizi il turno, non durante:

- [ ] Elencare gli account non amministratori e concordare con il cliente cosa
      fa ciascuno
- [ ] Concedere i permessi da Utenti → Permessi, un account alla volta
- [ ] Far scrivere a un operatore un setpoint e confermare un allarme, e
      vederlo funzionare: scoprirlo per la prima volta durante un incidente è
      il momento peggiore possibile

## 6c. Aggiornamento alla 3.2.0: cambi di comportamento

Saltare su un'installazione nuova. Su un'installazione già in funzione,
ciascuno di questi cambia ciò che vede l'impianto **senza un errore che lo
annunci**. Farli prima dell'aggiornamento, con il cliente, non dopo. Il primo
può muovere le macchine.

### Scritture esterne (`sys/write`): per prime, prima di tutto il resto

Le scritture pubblicate su `sys/write/{org}/...` da altri sistemi arrivavano
solo ai gateway OPC UA; per i gateway S7, Modbus e MQTT venivano registrate
nel log e perse. Dopo l'aggiornamento vengono eseguite.

- [ ] Prima di aggiornare, scoprire se qualcosa pubblica lì:

      docker logs openedge-core-api 2>&1 | grep "\[WRITE CMD\] Received" | tail -20

      Qualsiasi riga significa che qualcosa pubblica scritture. I log
      ruotano, quindi un risultato vuoto copre solo la finestra conservata:
      chiedere anche al cliente.

- [ ] Se qualcosa pubblica, concordare con il cliente di cosa si tratta e se
      quelle scritture debbano essere eseguite. Se no, revocare le
      credenziali del broker di quel sistema **prima** di aggiornare.

### Orologi

I comandi di scrittura ora scadono (30 s per default) e un comando datato nel
futuro viene rifiutato come problema di orologio.

- [ ] `timedatectl` sul server e su ogni macchina: "System clock
      synchronized: yes". Senza NTP, le scritture verso una macchina il cui
      orologio deriva vengono rifiutate.
- [ ] Dopo l'aggiornamento, scrivere un setpoint dalla UI e vederlo arrivare.

### Edge box

Il server ora salta i gateway assegnati a una edge box, e una nuova edge box
non interroga nulla finché non le viene assegnato qualcosa.

- [ ] Organizzazione → Scatole edge: la riga del server mostra quanti gateway
      interroga, e non compare alcun avviso "non interrogato da nessuno".
- [ ] Per ogni edge box, i suoi gateway e il suo ambito sono quelli che il
      cliente si aspetta.


### Scalatura in unità ingegneristiche

Conta solo se qualche tag ha `scaling_enabled`. Gli allarmi ora sono
confrontati con le unità ingegneristiche invece che con i conteggi grezzi,
`historize_deadband` filtra in unità ingegneristiche, e il trend mostra un
gradino nel momento dell'aggiornamento.

- [ ] Prima di aggiornare, eseguire la revisione in sola lettura e
      conservarne l'output:

      psql "$DATABASE_URL" -f scripts/eu-scaling-alarm-review.sql

- [ ] Esaminare con il cliente la sezione 1 dell'output. Le righe marcate
      "era SEMPRE attivo" o "interveniva quasi sempre" rientreranno; le righe
      marcate "non scattava MAI" o "comincia a scattare" cominceranno a
      scattare. **Guardare anche "la soglia effettiva si sposta"**: una
      soglia che diventa dieci volte più sensibile è quella che nessuno si
      aspetta.
- [ ] La sezione 2 elenca gli allarmi booleani sui tag con `invert`: il loro
      stato si inverte.
- [ ] Concordare se convertire lo storico salvato (irreversibile: l'SQL e le
      sue avvertenze sono in `docs/reference/EU_SCALING.md`) o convivere con
      il gradino.
- [ ] Dopo l'aggiornamento, confermare che un tag scalato mostri lo stesso
      numero su un indicatore e sul suo trend.

### Booleani di driver-mqtt

Un tag BOOL che riceveva una parola diversa da `true/1/on/yes/t/y`,
`false/0/off/no/f/n` o da un numero leggeva **false**; ora non produce alcun
valore.

- [ ] Dopo l'aggiornamento: `docker logs <driver-mqtt container> | grep -E "not a recognizable|as BOOL"`.
      Ogni riga è un tag che prima leggeva un "off" inventato. Correggerlo
      con un `json_path` o cambiando ciò che pubblica il dispositivo.

### Nomi che contengono `/`

- [ ] `SELECT name FROM organizations WHERE name LIKE '%/%' UNION ALL
      SELECT name FROM sites WHERE name LIKE '%/%' UNION ALL
      SELECT name FROM areas WHERE name LIKE '%/%' UNION ALL
      SELECT name FROM gateways WHERE name LIKE '%/%' UNION ALL
      SELECT alias FROM tags WHERE alias LIKE '%/%';`
- [ ] Se torna qualcosa: quei tag cominciano a essere storicizzati, e il loro
      topic MQTT cambia (`/` diventa `-`). Ripuntare ogni sottoscrittore
      esterno (Ignition, un host di terze parti) sul nuovo topic.

## 7. Consegna

- [ ] Credenziali nel password manager del cliente, non in un'e-mail
- [ ] Destinazione e pianificazione dei backup concordate, e un ripristino
      provato
- [ ] Qualcuno dal lato del cliente sa eseguire `make logs` e `make restart`
- [ ] Hash del commit e tag delle immagini registrati per questa
      installazione
- [ ] Contatti e percorso di escalation per gli allarmi concordati

---

<a id="known-limits-at-this-release"></a>

## Limiti noti di questo rilascio

Dichiararli al cliente invece di lasciarglieli scoprire:

- **Il percorso di aggiornamento OTA via MQTT non verifica alcuna firma.**
  Convalida l'immagine rispetto a un prefisso consentito
  (`OTA_IMAGE_PREFIX`); il poller di aggiornamento HTTP, che verifica uno
  SHA-256, è il meccanismo da preferire.
- **Un OTA fallito non fa rollback.** Segnala `failed` e lascia in
  esecuzione la versione precedente; il ripristino è manuale. La box non
  riprova da sola: la release va approvata di nuovo.
- **Nulla nella CI installa una edge box.** Le immagini che scarica sono
  verificate rispetto a ciò che il rilascio pubblica, ma `install.sh` /
  `install.ps1` non vengono mai eseguiti: installare una edge box su una
  macchina reale prima di consegnare un rilascio che si basa sulle edge box.
- **Due famiglie di topic sono ancora leggibili tra tenant.** La salute dei
  gateway ha ora una forma per organizzazione (`sys/health/{org}/{gateway}`),
  ma la vecchia forma (`sys/health/{gateway}`) è ancora concessa a ogni
  tenant perché i driver non ancora aggiornati continuino a funzionare:
  qualsiasi tenant può leggerla o pubblicarvi. I comandi (`sys/command/#`)
  sono in sola ricezione, quindi nessun tenant può inviarne uno al gateway di
  un altro, ma qualsiasi tenant può osservarli. Le installazioni on-prem con
  un solo tenant non sono interessate.
- **Il traffico sulla LAN dello stabilimento è in chiaro per default.** La
  web UI è in HTTP semplice sulla porta 3000 finché non si esegue
  `make onprem-tls`, e il listener del broker sulla 18830 non ha TLS: le
  credenziali di gateway ed edge box attraversano la rete in chiaro.
  Accettabile su una rete OT segregata se dichiarato; non per un cliente che
  prepara le evidenze NIS2.
- **La web UI è la parte meno testata.** Un file di test per un centinaio di
  componenti; la sezione 3 e un giro su ogni pagina sono il vero controllo.
- **driver-manager ha accesso al socket Docker.** Gira come utente non root,
  ma l'accesso alle API Docker equivale al root dell'host; isolare la
  macchina di conseguenza.
