# Driver: SNMP, EtherNet/IP, wireless M-Bus, IEC 60870-5-104, DNP3

Cinque driver del modulo di base `drivers`
([MODULES.md](../reference/MODULES.md)): sempre attivi, mai soggetti ad
attivazione. Ciascuno esegue un gateway come container proprio, avviato da
driver-manager come ogni driver, pubblica tramite il condiviso
`internal/sparkplug.Publisher` (il topic dello Unified Namespace del tag,
retained, e una metrica Sparkplug B dell'edge node del gateway, ADR
[0001](../adr/0001-unified-namespace.md) e
[0002](../adr/0002-sparkplug-on-every-driver.md)), accoda su disco quando il
broker non è raggiungibile, segnala `sys/health/{org}/{gateway}`, esegue le
regole di allarme dei tag, e accetta scritture su `cmd/write/{gateway}` solo
dopo i controlli di core-api.

| | SNMP | EtherNet/IP | wireless M-Bus | IEC 60870-5-104 | DNP3 |
|-|------|-------------|----------------|-----------------|------|
| Tipo di driver | `SNMP` | `ETHERNET_IP` | `WMBUS` | `IEC_104` | `DNP3` |
| Immagine | `driver-snmp` | `driver-enip` | `driver-wmbus` | `driver-iec104` | `driver-dnp3` |
| Codice tag | `1.3.6.1.2.1.33.1.2.5.0*0.1` | `Program:Main.Recipe.Steps[3].Temp`, `@1/1/7` | `12345678/0C13` | `1/1001:sp`, `1/1002:dp>5002` | `30/5`, `10/0:pulse`, `1/0>12/0` |
| Rilevamento e import | walk (preimpostazioni, OID) | upload dell'elenco tag | contatori ricevuti | interrogazione generale | integrity poll |
| Scritture | SET, `writes_enabled` | Write Tag, bit, attributi, `writes_enabled` | nessuna (contatori) | comandi singoli, doppi, di passo, valori di riferimento, con selezione, `writes_enabled` | CROB, uscita analogica, select-before-operate o diretta, `writes_enabled` |
| Eventi | trap e inform → allarmi | — | — | spontanei, con il loro orario | non sollecitati e chiesti, con il loro orario |
| Libreria | [gosnmp](https://github.com/gosnmp/gosnmp) v1.47 (BSD-2) | `internal/enip` | `internal/wmbus` (framing, livelli link e trasporto, AES), `internal/mbus` (record) | `internal/iec104` | `internal/dnp3` |
| Verificato con | pysnmp (`test/acceptance/snmpsim.py`) | il simulatore Logix di cpppo, il server di gologix | `test/acceptance/wmbussim.py` (pycryptodome) su uno pseudo-terminale | c104 (lib60870-C), `iec104sim.py` | dnp3py, `dnp3sim.py` |

I pacchetti dei protocolli hanno test contro quelle implementazioni
indipendenti (`internal/snmp/agent_test.go`, `internal/enip/independent_test.go`,
`services/driver-wmbus/main_test.go`, `services/driver-iec104/main_test.go`,
`services/driver-dnp3/main_test.go`, eseguiti quando `OPENEDGE_BACNET_PYTHON` indica
il venv dei test di accettazione), e `test/acceptance/run.sh` esegue i
driver end to end.

I driver di telecontrollo (IEC 104, DNP3) scrivono anche lo stato del loro
collegamento in `telecontrol_links` ogni 10 s e a ogni cambiamento —
connesso, l'indirizzo in uso, l'ultima trama, l'ultimo evento e il ritardo
del suo orario di origine, e il backlog store-and-forward del loro spool —
che la vista dei siti remoti del pacchetto Utility mostra
([UTILITY.md](../modules/UTILITY.md)).

## SNMP

UPS, PDU, switch, schede di rete di quadri e gruppi di continuità, con SNMP
versione 1, 2c e 3 su UDP. Un gateway è un agente.

### Prima, sul dispositivo

1. Attivare SNMP e scegliere la versione. La 3 con autenticazione e cifratura
   è da preferire dove c'è; altrimenti la 2c. La 1 non ha i contatori a 64
   bit.
2. Creare un utente (o una community) che legge. Se si comanda, uno che può
   anche scrivere. Molte schede accettano solo gli indirizzi in un elenco:
   mettere quello di OpenEdge.
3. Per gli allarmi, indicare OpenEdge come destinazione delle trap, sulla porta
   di `trap_port`. Se il dispositivo sa usare solo la 162, reindirizzarla sulla
   macchina.

### Connessione

```json
{"host": "192.168.1.40", "version": "3", "username": "ops",
 "auth_protocol": "SHA256", "auth_passphrase": "…", "priv_protocol": "AES", "priv_passphrase": "…",
 "trap_port": 1162}
```

| Campo | Predefinito | |
|---|---|---|
| `host`, `port` | —, 161 | l'agente |
| `version` | `2c` | `1`, `2c`, `3` |
| `community`, `write_community` | `public`, quella di lettura | versioni 1 e 2c |
| `username`, `context_name` | — | versione 3 |
| `security_level` | dalle passphrase scritte | `noAuthNoPriv`, `authNoPriv`, `authPriv` |
| `auth_protocol`, `auth_passphrase` | `SHA`, — | `MD5`, `SHA`, `SHA224`, `SHA256`, `SHA384`, `SHA512`; almeno 8 caratteri |
| `priv_protocol`, `priv_passphrase` | `AES`, — | `DES`, `AES`, `AES192`, `AES256`, e `AES192C`, `AES256C` per i dispositivi Cisco; almeno 8 caratteri |
| `timeout_ms`, `retries` | 2000, 1 | quanto si aspetta una risposta, e quante volte si chiede di nuovo |
| `max_oids`, `max_repetitions` | 30, 20 | oggetti in una richiesta, e righe per volta in un walk. Se sono troppi per l'agente il driver scende da solo |
| `writes_enabled` | `false` | permette le scritture |
| `trap_port` | 0 (non si ricevono) | da 1024 in su |
| `trap_community` | quella di lettura | con la versione 3, senza questa si accettano solo le trap dell'utente |
| `trap_sources` | `host` | da dove si accettano le trap: indirizzi, reti (`10.1.0.0/16`), nomi, `*` |
| `trap_alarms`, `standard_traps` | —, `true` | le regole, sotto |

### Indirizzi

| Indirizzo | |
|---|---|
| `1.3.6.1.2.1.33.1.2.3.0` | un oggetto: l'OID con l'istanza, `.0` per quelli che non sono in una tabella |
| `1.3.6.1.2.1.2.2.1.10.3` | la riga 3 di una tabella (traffico in ingresso della porta 3) |
| `1.3.6.1.2.1.33.1.2.5.0*0.1` | il valore moltiplicato: l'UPS dà la tensione in decimi di volt |
| `1.3.6.1.4.1.318.1.1.0:uint` | il tipo con cui si scrive: `int`, `uint` (Gauge32), `string`, `bool01` |
| `trap:linkDown/3` | l'allarme di una trap, un `BOOL`: lo crea il driver |

Senza il tipo si scrive nel tipo che l'oggetto ha. Un `BOOL` è vero per 1 e
falso per gli altri valori, come vogliono TruthValue e lo stato delle porte, e
si scrive 1 e 2; con `:bool01` si scrive 1 e 0.

### Letture

Gli oggetti si leggono insieme, `max_oids` per richiesta. I contatori
conservano tutte le cifre: per `Counter64` il tag è `ULINT`, per `Counter32` e
`Gauge32` è `UDINT`. Un testo che è un numero (`"230.4"`, come fanno molte PDU)
si legge anche con un tag numerico; un testo di byte con una `STRING` diventa
`00:1B:2C`.

- **Un oggetto che l'agente non ha** è `config_error`, uno che non riesce a
  dare `device_error`; gli altri della stessa richiesta si leggono lo stesso.
  Nella versione 1 un oggetto sbagliato fa rifiutare l'intera richiesta: il
  driver lo trova una volta, lo mette da parte e lo richiede ogni minuto.
- **I sensori di ENTITY-SENSOR-MIB** che l'agente dichiara guasti o fuori scala
  sono `sensor_failure`.
- **Un utente o una passphrase sbagliati** si leggono nella diagnostica con il
  loro nome, se la versione 3 lo dice. Nelle versioni 1 e 2c un agente che non
  accetta la community tace, e non si distingue da uno spento.
- **Un agente riavviato o sostituito** si ritrova da solo.

### Scritture

Dopo la scrittura l'oggetto si rilegge. Un valore che l'oggetto non può
contenere (fuori campo, con la virgola in un intero) si rifiuta prima di
mandarlo, e il rifiuto dell'agente torna a chi ha scritto: sola lettura, valore
non ammesso, nessun permesso.

### Walk e importazione

Il pulsante Oggetti del gateway fa percorrere l'agente e mostra quello che ha:
i gruppi `system`, `interfaces` (IF-MIB), `ups` (UPS-MIB, RFC 1628) ed
`entity_sensor` (ENTITY-SENSOR-MIB), o qualsiasi OID, fino a 5000 oggetti. Da
lì si creano i tag. Gli oggetti di quei gruppi hanno già nome, unità, fattore e
i nomi dei loro stati; quelli di una porta prendono il nome della porta, i
sensori il loro nome, la loro scala e la loro unità. Non si caricano file MIB:
di un oggetto del costruttore vanno scritti nome, unità e fattore.

### Trap

Il driver riceve trap e inform delle versioni 1, 2c e 3 e ne conserva le ultime
1000. Un inform si conferma solo se è stato preso in carico. Le regole ne fanno
allarmi:

| Regola | Attivato da | Rientrato con | Uno per ogni |
|---|---|---|---|
| `linkDown` | linkDown | linkUp | porta |
| `upsAlarm` | upsTrapAlarmEntryAdded | upsTrapAlarmEntryRemoved | allarme dell'UPS (`upsAlarmLowBattery`…), con la sua gravità |
| `upsOnBattery`, `coldStart`, `warmStart`, `authenticationFailure` | la trap | subito | — |

Altre si aggiungono in `trap_alarms`, e vengono prima di queste;
`"standard_traps": false` toglie queste.

```json
{"name": "porta", "raise": "1.3.6.1.4.1.99999.0.1", "clear": "1.3.6.1.4.1.99999.0.2",
 "instance_oid": "1.3.6.1.4.1.99999.1.1", "instance_from": "value", "severity": "critical", "message": "Porta del quadro aperta"}
```

`instance_oid` è la variabile della trap che dice quale porta o quale allarme:
con `instance_from` `value` conta il suo valore, con `index` la fine del suo
OID. Senza `clear` la trap è un evento: resta nello storico e non chiede
riconoscimento. La gravità è `info`, `warning` o `critical`.

L'allarme ha un tag suo, `trap:porta/7`, creato la prima volta che si attiva e
vero finché è attivo; per il resto è un allarme come gli altri
([ALARMS.md](../modules/ALARMS.md)). Un rientro di cui non si è mai vista
l'attivazione non crea nulla.

### Limiti

- Le trap sono UDP e senza conferma: una trap persa non torna. Per uno stato
  che conta conviene leggere anche l'oggetto, o usare gli inform.
- Un allarme attivato mentre il driver è fermo non si vede; il suo stato si
  corregge alla trap dopo.
- Un contatore a 32 bit di una porta veloce fa il giro in meno di un minuto:
  usare quelli a 64 (`ifHCInOctets`, nel gruppo `interfaces`).
- Solo UDP su IPv4 e IPv6: non c'è SNMP su TCP né su TLS.

### Verificato con

pysnmp 7.1, implementazione indipendente, nelle tre versioni: letture, walk,
scritture (versioni 2c e 3), trap e inform, riavvii dell'agente, utenti e
passphrase sbagliati. Le scritture in versione 1, `tooBig`, `noSuchName` e i
walk interrotti sono provati con un agente scritto per i test. Nessun
dispositivo vero è ancora stato provato, né DES, AES192 e AES256.

## EtherNet/IP (CIP)

I controllori Rockwell ControlLogix, CompactLogix e Micro800, letti con il nome
dei loro tag, e qualsiasi dispositivo EtherNet/IP per attributo CIP, sulla
porta TCP 44818. Un gateway è un controllore.

### Prima, sul controllore

In Studio 5000 ogni tag ha la proprietà «External Access»: `Read/Write` per
scriverlo, `Read Only` per leggerlo soltanto, `None` lo nasconde. In
Connected Components Workbench (Micro800) si vedono solo le variabili globali.
Non serve altro: né una configurazione dell'I/O né un messaggio nel programma.

### Connessione

```json
{"host": "192.168.1.50", "path": "1,0"}
```

| Campo | Predefinito | |
|---|---|---|
| `host`, `port` | —, 44818 | il controllore, o il modulo Ethernet del suo rack |
| `path` | `1,0` | la strada fino alla CPU, a coppie porta,indirizzo: `1` è il bus del rack, poi lo slot della CPU. Vuoto (`""`) per Micro800, azionamenti e ogni dispositivo che non sta in un rack. `1,2,2,192.168.2.9` prosegue dalla rete di un secondo modulo |
| `slot` | — | `3` è come `path` `1,3` |
| `timeout_ms` | 3000 | quanto si aspetta una risposta |
| `writes_enabled` | `false` | permette le scritture |

### Indirizzi

| Indirizzo | |
|---|---|
| `Velocita` | un tag del controllore |
| `Program:Main.Contatore` | un tag di un programma |
| `Pompa.Marcia`, `Ricetta.Passi[3].Temp` | un membro di una struttura, un elemento di un array |
| `Matrice[1,2]` | fino a tre dimensioni |
| `Stato.5` | il bit 5 di un intero, per un `BOOL` |
| `Allarmi[40]` | un elemento di un array di `BOOL` |
| `Local:1:I.Data` | i dati di un modulo di I/O |
| `@1/1/7:SHORT_STRING` | un attributo CIP di qualsiasi dispositivo: classe, istanza, attributo, decimali o `0x`, e il suo tipo |

Maiuscole e minuscole non contano. Il tipo in fondo (`:DINT`, `:REAL`,
`:STRING`…) serve per gli attributi; di un tag il controllore lo dice da sé, e
se è scritto e non è quello il tag è `config_error`.

### Letture

I tag si leggono con una sola connessione, la più grande che il controllore
accetta (circa 4000 byte, altrimenti 500; se non ne dà nessuna si legge senza),
tanti per messaggio quanti ce ne stanno. I bit della stessa parola si leggono
una volta. Una stringa più lunga di un messaggio si legge a pezzi.

Si leggono `BOOL`, gli interi da 8 a 64 bit con e senza segno, `REAL`, `LREAL`,
le parole di bit e i testi: `STRING` e i tipi definiti allo stesso modo, di
qualunque lunghezza. Il valore passa al tipo del tag; un `DINT` che non sta in un
tag `INT` non viene troncato ma è `config_error`, come una struttura intera e un
nome che non esiste. Gli altri tag si leggono lo stesso.

Quando il programma viene caricato di nuovo o modificato in linea il driver
dimentica quello che sapeva dei tag, si ricollega se serve e continua: non va
riavviato.

### Scritture

Si scrive nel tipo che il tag ha nel controllore, e quello che non ci sta (300
in un `SINT`, 12,7 in un `DINT`, 90 caratteri in una `STRING` da 82) si rifiuta.
Un bit si cambia dentro il controllore, senza toccare gli altri. Dopo la
scrittura il valore si rilegge: se il programma lo riscrive a ogni ciclo la
scrittura risulta non riuscita, con il valore che c'è.

### Elenco dei tag e importazione

Il pulsante Tag del gateway legge dal controllore l'elenco dei tag, suoi e dei
programmi, con i membri delle strutture; da lì si creano i tag, con il tipo che
hanno. Di una struttura si importano tutti i valori, di un array il primo
elemento: gli altri si aggiungono scrivendo l'indirizzo. Un dispositivo che non
è un Logix non ha elenco: se ne legge solo l'identità.

### Limiti

- Solo messaggi espliciti: il driver chiede, il controllore risponde. Non è uno
  scanner di I/O (connessioni implicite, classe 1).
- PLC-5, SLC 500 e MicroLogix hanno un altro protocollo (PCCC) e non si leggono.
- Non c'è CIP Security (TLS).
- Il controllore ha un numero limitato di connessioni: il driver ne usa una.

### Verificato con

cpppo 5.8, implementazione indipendente di un controllore, per letture,
scritture e cadute, e il server di gologix. L'elenco dei tag, gli array di
`BOOL`, le stringhe lunghe e il cambio di programma sono provati con
`internal/enip/enipsim`, un controllore simulato scritto per i test secondo i
manuali Rockwell (1756-PM020). Nessun controllore vero è ancora stato provato:
prima dell'uso in impianto conviene leggere e scrivere un tag di prova.

## Wireless M-Bus (EN 13757-4, OMS)

Contatori di acqua, calore, gas ed elettricità, ripartitori e sensori che
trasmettono via radio a 868 MHz, ricevuti da una chiavetta. Un gateway è una
chiavetta, con tutti i contatori che sente. Il driver ascolta soltanto: ogni
contatore trasmette quando vuole lui, da ogni pochi secondi a qualche volta al
giorno.

### Prima

1. **La chiavetta** è una IMST iM871A-USB (o un'altra IMST che parla lo stesso
   protocollo HCI), nella macchina di OpenEdge o dietro un server seriale in
   rete.
2. **Il modo radio** è quello dei contatori: `T1` nella maggior parte dei casi,
   `C1` per molti contatori recenti, `S1` per i più vecchi. Una chiavetta ne
   sente uno solo; per due modi servono due gateway.
3. **La chiave** di ogni contatore cifrato, 32 cifre esadecimali: la dà il
   costruttore o chi ha venduto il contatore. Senza, si vede il contatore e non
   i suoi valori.
4. **La trasmissione accesa.** Alcuni contatori escono di fabbrica spenti e
   cominciano dopo i primi litri, o con il programma del costruttore.

### Connessione

```json
{"device": "/dev/ttyUSB0", "mode": "T1", "stale_after_s": 900}
```

| Campo | Predefinito | |
|---|---|---|
| `transport` | `serial` | `serial`, o `tcp` per una chiavetta dietro un server seriale |
| `device` | — | la porta: `/dev/ttyUSB0`, meglio `/dev/serial/by-id/…`, che non cambia con l'ordine delle prese |
| `host`, `port` | — | il server seriale, per `tcp` |
| `baud` | 57600 | la velocità della chiavetta |
| `stick` | `im871a` | per ora l'unica |
| `mode` | `T1` | `T1`, `C1`, `S1` |
| `max_meters` | 500 | i contatori che si ricordano (1–10000): la radio sente anche quelli dei vicini. Quelli con dei tag o una chiave si ricordano sempre |
| `time_zone` | `UTC` | il fuso orario degli orologi dei contatori, come `Europe/Rome` |

**`stale_after_s` va messo sempre**: è l'unico modo di accorgersi di un
contatore che ha smesso di trasmettere. Quindici minuti (900) vanno bene per
chi trasmette almeno ogni pochi minuti; per chi lo fa qualche volta al giorno
serve un giorno. Si può mettere anche sul singolo tag. `backup` e `simulation`
valgono come per ogni driver ([README.md](README.md)).

### Indirizzi

`contatore/dato`: le otto cifre del contatore, e un suo dato.

| Indirizzo | |
|---|---|
| `12345678/0C13` | il dato con l'intestazione `0C 13` (il volume, in otto cifre) |
| `12345678/4C13` | lo stesso dato all'ultima scadenza, di solito la fine del mese scorso |
| `12345678/0` | il primo dato di ogni telegramma |

L'intestazione sono i byte DIF, DIFE, VIF e VIFE del dato, come nel manuale e
nell'elenco dei contatori: gli stessi dell'
[M-Bus cablato](../modules/BUILDINGS.md#m-bus), con gli stessi tipi di tag. È
la forma che usa l'importazione, e quella da preferire: molti contatori
alternano telegrammi diversi, e il posto di un dato cambia dall'uno all'altro.

**Contatori.** Quelli sentiti compaiono da soli nell'elenco (pulsante Contatori
del gateway), con costruttore, tipo, segnale, dati, e perché non si leggono. Si
sceglie un contatore intero (i suoi valori attuali) o i singoli dati, e
diventano tag. L'elenco si aggiorna al più ogni 30 secondi per contatore.

**Chiavi.** Si inseriscono nell'elenco, una per contatore, e valgono dal
telegramma dopo. Sono salvate cifrate e non si rileggono più; il server deve
avere `ENCRYPTION_KEY`, altrimenti l'inserimento risponde 409.

### Letture

- **Ogni telegramma conta una volta sola.** Quelli ripetuti da un ripetitore, o
  che arrivano dopo uno più recente, si riconoscono dal numero progressivo.
- **Un dato che manca** da un telegramma mantiene l'ultimo valore, se il
  contatore l'ha già mandato in un altro; finché non arriva la prima volta è
  `no_data`.
- **Chiave mancante o sbagliata**: i tag di quel contatore sono `config_error`,
  e la diagnostica dice quale delle due cose è.
- **Un contatore che tace** oltre `stale_after_s` è `stale`.
- **La chiavetta** che non risponde, che è stata tolta o che ha perso la sua
  impostazione rende `comm_failure` tutti i tag; si riprova e si imposta di
  nuovo da sola.
- Stato del contatore, dati vuoti o non validi e ora del contatore valgono come
  nell'M-Bus cablato.

### Limiti

- Si legge soltanto: niente comandi né comunicazione bidirezionale (T2, C2, S2).
- Si leggono i telegrammi in chiaro, quelli con la modalità di sicurezza 5 (AES
  con vettore iniziale dal numero progressivo) e quelli cifrati nel livello di
  collegamento esteso. La modalità 7 di OMS 4 non si legge: i tag dicono quale
  modalità ha usato il contatore.
- I telegrammi compatti (CI `79`) non si leggono: vale il telegramma intero che
  lo stesso contatore manda ogni tanto.
- I dati propri di un costruttore, fuori dalla norma, si vedono come numeri
  grezzi o non si vedono.

### Verificato con

Una chiavetta simulata su uno pseudo-terminale (`test/acceptance/wmbussim.py`),
con i telegrammi cifrati da pycryptodome, implementazione indipendente di AES;
i telegrammi d'esempio delle specifiche OMS; una seconda chiavetta simulata nei
test (`internal/wmbus/wmbussim`) per ripetitori, telegrammi fuori ordine,
chiavi cambiate, chiavetta scollegata. Una chiavetta e un contatore veri non
sono ancora stati provati: prima dell'uso in impianto conviene confrontare i
valori con quelli sul display.

## IEC 60870-5-104

Sottostazioni, RTU, reti idriche e del gas, su TCP. Un gateway è una stazione
controllata, raggiunta a un indirizzo o ai due di un gruppo di ridondanza.
OpenEdge è la stazione controllante.

### Prima, sulla stazione

1. **Ammettere OpenEdge.** Molte stazioni accettano solo le stazioni
   controllanti di un elenco, e una alla volta: mettere l'indirizzo della
   macchina di OpenEdge, e un gruppo di ridondanza suo se ce n'è già un'altra.
2. **L'elenco dei segnali**: indirizzo comune, indirizzo dell'oggetto (IOA) in
   decimale, tipo, e l'IOA dei comandi, che di solito è diverso. Chi non ce
   l'ha lo ricava con l'interrogazione, sotto.
3. **La trasmissione spontanea** con l'orario (CP56Time2a) per i segnali di cui
   conta la sequenza, e la partecipazione di tutti all'interrogazione generale.
4. **L'orologio**: da un server NTP o dal GPS. Se non ha altra sorgente lo
   regola OpenEdge con `clock_sync`. Va detto in che fuso segna (`time_zone`).

I parametri della norma (`k`, `w`, `t1`…) sono già quelli che si trovano quasi
ovunque; indirizzo comune di due byte, IOA di tre, causa di due, come la norma
104 prescrive.

### Connessione

```json
{"host": "10.20.0.5", "backup_host": "10.20.1.5", "common_address": 7, "time_zone": "Europe/Rome"}
```

| Campo | Predefinito | |
|---|---|---|
| `host`, `port` | —, 2404 | la stazione |
| `backup_host`, `backup_port` | —, `port` | il secondo indirizzo dello stesso gruppo di ridondanza |
| `common_address` | 1 | l'indirizzo comune da interrogare per l'elenco dei punti, e quando nessun tag ne dice uno (1–65534) |
| `originator` | 0 | l'indirizzo di origine che accompagna i comandi |
| `time_zone` | `UTC` | il fuso degli orari della stazione, come `Europe/Rome` |
| `clock_sync` | `false` | il driver regola l'orologio della stazione: alla connessione, ogni ora e dopo un suo riavvio |
| `gi_interval_s` | 900 | ogni quanto si interroga di nuovo tutto. 0: solo alla connessione e dopo un riavvio |
| `ci_interval_s` | 900 | ogni quanto si interrogano i contatori. 0: solo quando lo chiede il pannello Punti |
| `writes_enabled` | `false` | permette i comandi |
| `select_before_operate` | `true` | i comandi selezionano, poi eseguono. `false` per le stazioni che accettano solo l'esecuzione diretta |
| `command_timeout_s` | 10 | quanto si aspetta ogni risposta a un comando |
| `k`, `w` | 12, 8 | trame mandate senza conferma, trame ricevute prima di confermare (`w` non oltre `k`) |
| `t0_s`, `t1_s`, `t2_s`, `t3_s` | 30, 15, 10, 20 | per connettersi, per una conferma, per la nostra conferma (meno di `t1_s`), silenzio prima di una prova |

Con `backup_host` le due connessioni restano aperte e provate insieme, come
vuole la norma; i dati passano su una, e sull'altra appena la prima cade. Se
quella di riserva non risponde lo dice il pannello Punti; se i dati non partono
nemmeno sull'altra i tag diventano cattivi. Per due stazioni distinte, che non
fanno parte dello stesso gruppo, si usa invece `backup` ([README.md](README.md)).

`stale_after_s` di solito non serve: la connessione è provata ogni `t3_s`, e se
cade tutti i tag diventano cattivi. Se lo si mette, deve essere più lungo di
`gi_interval_s`: tra un'interrogazione e l'altra una misura ferma tace.

### Indirizzi

`indirizzo comune/IOA`, e se serve il tipo e l'IOA del comando.

| Indirizzo | |
|---|---|
| `1/1001` | quello che la stazione manda a quell'indirizzo, di qualunque tipo |
| `1/1001:sp` | un punto singolo: `BOOL` |
| `1/1002:dp` | un punto doppio: `BOOL` (vero se chiuso), o `INT` per il codice da 0 a 3 |
| `1/1002:dp>5002` | lo stesso, comandato all'IOA 5002 |
| `1/2001:me_nc` | una misura in virgola mobile: `REAL` |
| `1/2002:me_nb`, `1/2003:me_na` | una misura scalata (−32768…32767: `INT`), una normalizzata (−1…1: `REAL`) |
| `1/2010:st`, `1/2011:bo` | la posizione di un commutatore sotto carico (`INT`), 32 bit insieme (`UDINT`) |
| `1/3001:it` | un contatore: `DINT` |
| `1/5001:sc`, `:dc`, `:rc`, `:bc` | un comando di cui la stazione non rimanda lo stato: singolo, doppio, di passo (su, giù), a 32 bit |
| `1/6001:se_nc`, `:se_nb`, `:se_na` | un valore di riferimento in virgola mobile, scalato, normalizzato |

Il tipo è lo stesso con e senza l'orario: `sp` legge M_SP_NA_1 e M_SP_TB_1. Un
tipo di tag che non può contenere il punto si rifiuta al salvataggio. Se la
stazione manda a quell'IOA un tipo diverso da quello scritto, il tag è
`config_error` e il messaggio dà l'indirizzo giusto. I tag di uno stesso
gateway possono avere indirizzi comuni diversi: si interrogano tutti.

Un tag di solo comando tiene l'ultimo valore comandato, e fino al primo comando
è `no_data`.

### Letture

Alla connessione, ai suoi intervalli e dopo un riavvio della stazione il driver
interroga tutto, e poi i contatori; tra un'interrogazione e l'altra la stazione
manda quello che cambia. Se non dice di aver finito, un'interrogazione si dà per
conclusa dopo 30 secondi senza altri valori suoi, e comunque dopo 10 minuti. Una
trama si conferma solo quando i suoi valori sono al broker, o su disco se il
broker non risponde: se il driver si ferma prima, anche di colpo, la stazione li
rimanda.

- **I cambiamenti sono eventi**, ciascuno con il suo orario al millisecondo,
  anche quando arrivano in molti nella stessa trama o in ritardo
  ([README.md](README.md)). Un orario che la stazione dichiara non valido, o
  troppo lontano dall'ora vera, non si usa: vale quello di arrivo, e l'orologio
  avanti si legge nel pannello Punti.
- **I valori di un'interrogazione** sono quelli di adesso, qualunque orario
  portino.
- **Un punto che la stazione non manda** in un'interrogazione completa è
  `config_error`: non esiste, o non ne fa parte. Un indirizzo comune sbagliato
  si legge come tale. Una stazione che rifiuta l'interrogazione dà valori solo
  quando cambiano: fino ad allora i tag sono `no_data`.
- **Le trame di prova** (bit T) non cambiano nulla.

| Dalla stazione | Il tag |
|---|---|
| IV, non valido | cattivo, `device_error` |
| NT, non aggiornato; BL, bloccato | incerto, `stale` |
| SB, sostituito a mano | incerto, `manual` |
| OV, oltre il campo; CY, giro del contatore | incerto, `out_of_range` |
| CA, contatore ritoccato; commutatore tra due posizioni | incerto, `device_error` |
| punto doppio intermedio (0) o indeterminato (3) | cattivo se `BOOL`; se `INT` il codice, incerto; `device_error` |

### Scritture

Il comando è quello del tipo: `sp` manda un comando singolo, `dp` uno doppio,
`me_nc` un valore di riferimento in virgola mobile. Senza tipo decide il tag:
`BOOL` singolo, `REAL` virgola mobile, `INT` scalato. Un comando doppio o di
passo si scrive vero e falso, o 2 (chiudi, su) e 1 (apri, giù).

Si seleziona, si aspetta la conferma, si esegue, si aspettano la conferma e la
fine dell'esecuzione (un comando a 32 bit non ha selezione). La risposta dice fin dove si è arrivati: un rifiuto della
stazione fa fallire la scrittura con la sua causa, e un comando mandato non si
ripete mai da solo. Se la stazione conferma ma non dice di aver finito, o la
connessione cade prima che lo dica, la scrittura riesce e il messaggio lo
riporta. Il nuovo stato del punto lo manda la stazione, come ogni altro
cambiamento. Ogni comando è nel registro (`iec104.command`).

### Punti e importazione

Il pannello Punti del gateway interroga la stazione e mostra quello che ha
mandato: indirizzo, tipo, valore, qualità, causa, orario. Da lì si creano i tag,
tutti o alcuni, con il tipo con cui sono arrivati; quelli già presenti si
saltano. I comandi non compaiono, perché la stazione non li manda: si aggiungono
con il loro indirizzo (`1/5001:sc`), o completando quello dello stato
(`1/1001:sp>5001`).

### Limiti

- Non si leggono i tipi con l'orario breve (CP24Time2a), gli eventi delle
  protezioni (M_EP), i punti a gruppi con rilevazione dei cambiamenti
  (M_PS_NA_1), né si trasferiscono file. Se arrivano, il driver lo scrive nel
  suo registro. Il comando di lettura di un punto solo (C_RD_NA_1) non si usa:
  un valore arriva quando cambia o con un'interrogazione.
- I comandi vanno senza orario (C_SC_TA_1 e simili non si mandano) e con il
  qualificatore 0: la durata dell'impulso è quella impostata nella stazione.
- Un comando ha 15 secondi in tutto, anche se `command_timeout_s` è più lungo.
- Né TLS (IEC 62351) né la 101 su linea seriale: per quella serve un
  convertitore.

### Verificato con

lib60870-C, implementazione indipendente, attraverso c104
(`test/acceptance/iec104sim.py`): interrogazioni, eventi con il loro orario,
misure non valide, comandi singoli, doppi e valori di riferimento con selezione.
Il resto con la stazione simulata di `internal/iec104/iec104test`, scritta per i
test: gli altri tipi, la ridondanza, i tempi e le finestre, i rifiuti, le
risposte mancanti, gli orari sbagliati. Una stazione vera non è ancora stata
provata: prima dell'uso in impianto conviene confrontare alcuni punti e provare
un comando con il quadro in prova.

## DNP3

RTU, richiusori, stazioni di sollevamento, contatori, su TCP. Un gateway è una
outstation; OpenEdge è il master.

### Prima, sul dispositivo

1. **Gli indirizzi di link**: quello del dispositivo e quello del master che
   aspetta. A un indirizzo sbagliato un'outstation non risponde nulla, e dalla
   rete non si distingue da una spenta: è la prima cosa da controllare.
2. **La mappa dei punti**: per ogni tipo, gli indici da 0. Alcuni manuali li
   contano da 1.
3. **Le classi.** I punti che contano vanno in classe 1, 2 o 3, altrimenti i
   loro cambiamenti si vedono solo all'integrity poll.
4. **La variazione degli eventi** con l'orario: 2 per gli ingressi binari, 3 o 7
   per gli analogici, 5 per i contatori. E per le misure con i decimali una
   variazione in virgola mobile, statica (5) e degli eventi (5 o 7): con quelle
   intere i decimali restano nel dispositivo.
5. **Le risposte non sollecitate**, se il dispositivo le ha: i cambiamenti
   arrivano subito invece che ogni `event_poll_s`.

### Connessione

```json
{"host": "10.30.0.9", "master_address": 1, "outstation_address": 10}
```

| Campo | Predefinito | |
|---|---|---|
| `host`, `port` | —, 20000 | il dispositivo |
| `master_address`, `outstation_address` | 1, 10 | gli indirizzi di link, diversi (0–65519) |
| `event_poll_s` | 5 | ogni quanto si chiedono gli eventi. 0: li manda il dispositivo da solo |
| `integrity_interval_s` | 3600 | ogni quanto si rilegge tutto. 0: solo alla connessione, dopo un riavvio e quando il dispositivo ha perso eventi |
| `unsolicited` | `true` | il dispositivo può mandare i suoi eventi da solo |
| `time_sync` | `lan` | come si regola l'orologio quando il dispositivo lo chiede: `lan`, `nonlan` (misura il ritardo della linea: per radio e modem), `none` |
| `response_timeout_s` | 5 | quanto si aspetta una risposta |
| `writes_enabled` | `false` | permette i comandi |
| `select_before_operate` | `true` | i comandi selezionano, poi operano. `false`: operano direttamente |
| `pulse_ms` | 1000 | quanto dura un impulso |

`backup` e `simulation` valgono come per ogni driver ([README.md](README.md)).
`stale_after_s` di solito non serve: un dispositivo che tace viene chiamato, e
se non risponde tutti i tag diventano cattivi. Se lo si mette, deve essere più
lungo di `integrity_interval_s`.

### Indirizzi

`gruppo/indice`, con il gruppo dei valori statici della norma; gli eventi
arrivano allo stesso tag.

| Indirizzo | |
|---|---|
| `1/0` | ingresso binario 0: `BOOL` |
| `3/2` | ingresso a due bit: `INT` per il codice da 0 a 3, o `BOOL` (vero se chiuso) |
| `10/4` | uscita binaria: si legge il suo stato, e si comanda |
| `20/0`, `21/0` | contatore, contatore congelato: `UDINT` |
| `30/5` | ingresso analogico: `REAL` |
| `40/1` | uscita analogica: si legge e si comanda |
| `110/0` | stringa di byte: `STRING` |
| `12/7`, `41/3` | un comando di cui non si legge lo stato: relè, valore di riferimento |
| `1/0>12/0` | un ingresso con l'uscita che lo comanda (anche `1/0>0`) |
| `1/0:trip_close>0` | lo stesso, per un interruttore con apertura e chiusura separate |

L'opzione dopo i due punti è come si comanda:

- un relè: `latch` (predefinito, LATCH_ON e LATCH_OFF), `pulse` (un impulso di
  `pulse_ms`), `trip_close` (un impulso sul contatto di chiusura o su quello di
  apertura);
- un valore di riferimento: `int32`, `int16`, `float`, `double`. Senza, `float`
  per un tag `REAL`, `double` per `LREAL`, `int32` per gli interi.

Un contatore arriva a 4294967295: `DINT` si rifiuta. Un tag di solo comando
tiene l'ultimo valore comandato, e fino al primo comando è `no_data`.

### Letture

Alla connessione il driver legge tutto (un integrity poll: le classi 1, 2, 3 e
0), regola l'orologio se il dispositivo lo chiede, e gli permette di mandare gli
eventi da solo. Poi li chiede ogni `event_poll_s`, e rilegge tutto ogni
`integrity_interval_s`, dopo un riavvio, quando il dispositivo dice di aver
perso eventi e quando manda qualcosa che il driver non sa leggere. Gli eventi si
confermano solo quando sono al broker, o su disco se il broker non risponde: se
il driver si ferma prima, anche di colpo, il dispositivo li rimanda.

- **I cambiamenti sono eventi**, ciascuno con il suo orario se la variazione lo
  porta, altrimenti con quello di arrivo. Finché l'orologio del dispositivo non
  è regolato i suoi orari non si usano, e il pannello Punti lo dice.
- **Un punto fuori dalla classe 0** si chiede a parte. Uno che il dispositivo
  non ha è `config_error`.
- **Il dispositivo che dichiara un guasto**, la configurazione corrotta, le
  uscite in locale o eventi persi lo si legge nel pannello Punti.

| Dal dispositivo | Il tag |
|---|---|
| COMM_LOST | cattivo, `comm_failure` |
| ONLINE assente | cattivo, `device_error`; dopo un riavvio, `no_data` |
| LOCAL_FORCED, REMOTE_FORCED | incerto, `manual` |
| RESTART | incerto, `stale` |
| OVER_RANGE, ROLLOVER | incerto, `out_of_range` |
| REFERENCE_ERR | incerto, `sensor_failure` |
| CHATTER_FILTER, DISCONTINUITY | incerto, `device_error` |
| ingresso a due bit intermedio (0) o indeterminato (3) | cattivo se `BOOL`; se `INT` il codice, incerto; `device_error` |

### Scritture

SELECT, e se il dispositivo lo accetta OPERATE; nient'altro passa tra i due. La
risposta riporta l'esito in parole: uscita in locale, comando non ammesso,
selezione scaduta. Un comando mandato non si ripete mai da solo. Gli eventi e il
punto si chiedono subito dopo, poi ancora dopo 1, 5 e 15 secondi e alla fine
dell'impulso, così il nuovo stato si vede senza aspettare il prossimo poll anche
se l'uscita ci mette un po'. Un ingresso senza uscita (`1/0`) non si comanda: va
detto quale (`1/0>12/0`). Ogni comando è nel registro (`dnp3.command`).

Un valore di riferimento scritto con i decimali può rileggersi arrotondato: è la
variazione con cui il dispositivo manda le sue uscite analogiche.

### Punti e importazione

Come per IEC 60870-5-104: il pannello Punti fa rileggere tutto, mostra
indirizzo, variazione, valore, qualità, orario, e crea i tag. Le uscite di solo
comando si aggiungono con il loro indirizzo (`12/7`).

### Limiti

- Solo TCP: non UDP, né la linea seriale (per quella serve un convertitore), né
  TLS o l'autenticazione di DNP3 (SAv5).
- Le bande morte e le classi si impostano sul dispositivo. Il driver non congela
  i contatori, non legge gli analogici congelati, non trasferisce file e non
  manda comandi a tutti i dispositivi insieme (broadcast).
- Un comando ha 15 secondi in tutto, anche se `response_timeout_s` è più lungo.

### Verificato con

dnp3py, implementazione indipendente (`test/acceptance/dnp3sim.py`): integrity
poll, eventi non sollecitati, l'orario di quelli dei contatori (gli unici che
manda con l'orario), comandi con selezione. Il resto con l'outstation simulata
di `internal/dnp3/dnp3test`, scritta per i test: gli altri tipi, i flag, gli
eventi chiesti, le risposte in più frammenti, i riavvii, l'orologio, gli eventi
e le conferme persi, i comandi diretti, i rifiuti. Un dispositivo vero non è
ancora stato provato: prima dell'uso in impianto conviene confrontare alcuni
punti e provare un comando con il quadro in prova.

## API, CLI, MCP

| | API | CLI | MCP |
|-|-----|-----|-----|
| SNMP | `POST /api/gateways/:id/snmp/discover`, `GET …/snmp/objects`, `POST …/snmp/import`, `GET …/snmp/traps` | `openedge gateways snmp walk|objects|import|traps` | `scan_snmp_agent`, `list_snmp_objects`, `import_snmp_points`, `list_snmp_traps` |
| EtherNet/IP | `POST /api/gateways/:id/enip/discover`, `GET …/enip/tags`, `POST …/enip/import` | `openedge gateways enip upload|tags|import` | `upload_enip_tags`, `list_enip_tags`, `import_enip_tags` |
| wM-Bus | `GET /api/gateways/:id/wmbus/meters`, `PUT|DELETE …/wmbus/meters/:meter/key`, `POST …/wmbus/import` | `openedge gateways wmbus meters|key|import` | `list_wmbus_meters`, `set_wmbus_key`, `import_wmbus_points` |
| IEC 104, DNP3 | `POST /api/gateways/:id/telecontrol/discover`, `GET …/telecontrol/points`, `POST …/telecontrol/import` | `openedge gateways telecontrol interrogate|points|import` | `interrogate_telecontrol_station`, `list_telecontrol_points`, `import_telecontrol_points` |

Ogni route è limitata all'organizzazione del gateway (il gateway di un'altra
organizzazione risponde 404); rilevamento, import e chiavi sono per gli
amministratori. Il broker concede ai driver di un'organizzazione
`sys/snmp/discover/{gateway}` e `sys/enip/discover/{gateway}`,
`sys/iec104/discover/{gateway}`, `sys/dnp3/discover/{gateway}` (e
`sys/sunspec/discover/{gateway}` per il driver Modbus) solo per i propri
gateway. Nella web UI il modulo del gateway ha una sezione per ciascuno, e
la riga del gateway un pulsante verso il suo pannello (Oggetti e Trap, Tag,
Contatori, Punti).

## Il passo di identificazione (inventario degli asset OT)

I driver S7, EtherNet/IP, BACnet, SNMP, OPC UA e Modbus TCP rispondono a
`sys/identify/{gateway}` con una lettura di identità in sola lettura del
dispositivo con cui comunicano — SZL S7 0x0011/0x001C, l'oggetto identity
CIP, il device object BACnet, il gruppo system SNMP e l'ENTITY-MIB, il
BuildInfo OPC UA, Read Device Identification Modbus (funzione 43) — al
massimo una volta al minuto, e la registrano in `ot_identity_reads` per
l'inventario degli asset OT. core-api la chiede solo per i gateway su cui un
amministratore l'ha attivata (spenta per impostazione predefinita):
[OT_ASSETS.md](../modules/OT_ASSETS.md#il-passo-di-identificazione-dei-driver).
