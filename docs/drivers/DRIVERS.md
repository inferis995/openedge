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
| Codice tag | `1.3.6.1.2.1.33.1.2.5.0*0.1` | `Program:Main.Recipe.Steps[3].Temp`, `@1/1/7` | `12345678/0` | `1/1001:sp`, `1/1002:dp>5002` | `30/5`, `10/0:pulse`, `1/0>12/0` |
| Rilevamento e import | walk (preimpostazioni, OID) | upload dell'elenco tag | contatori ricevuti | interrogazione generale | integrity poll |
| Scritture | SET, `writes_enabled` | Write Tag, `writes_enabled` | nessuna (contatori) | C_SC, C_DC, C_SE con select-before-operate, `writes_enabled` | CROB, uscita analogica, select-before-operate o diretta, `writes_enabled` |
| Eventi | trap e inform → allarmi | — | — | spontanei, CP56Time2a conservato | unsolicited e interrogati, con il loro orario conservato |
| Libreria | [gosnmp](https://github.com/gosnmp/gosnmp) v1.47 (BSD-2) | [gologix](https://github.com/danomagnum/gologix) v0.44 (MIT) per la sessione, il Forward Open e l'elenco tag; i servizi codificati in `internal/enip` | `internal/wmbus` (framing, livelli link e trasporto, AES), `internal/mbus` (record) | `internal/iec104` | `internal/dnp3` |
| Verificato con | pysnmp (`test/acceptance/snmpsim.py`) | il simulatore Logix di cpppo | `test/acceptance/wmbussim.py` (pycryptodome) su uno pseudo-terminale | c104 (lib60870-C), `iec104sim.py` | dnp3py, `dnp3sim.py` |

I pacchetti dei protocolli hanno test contro quelle implementazioni
indipendenti (`internal/snmp/sim_test.go`, `internal/enip/sim_test.go`,
`internal/wmbus/sim_test.go`, `internal/iec104/sim_test.go`,
`internal/dnp3/sim_test.go`, eseguiti quando `OPENEDGE_BACNET_PYTHON` indica
il venv dei test di accettazione), e `test/acceptance/run.sh` esegue i
driver end to end.

I driver di telecontrollo (IEC 104, DNP3) scrivono anche lo stato del loro
collegamento in `telecontrol_links` ogni 10 s e a ogni cambiamento —
connesso, l'indirizzo in uso, l'ultima trama, l'ultimo evento e il ritardo
del suo orario di origine, e il backlog store-and-forward del loro spool —
che la vista dei siti remoti del pacchetto Utility mostra
([UTILITY.md](../modules/UTILITY.md)).

## SNMP

UPS, PDU, switch, i contatori dei quadri elettrici. **Un gateway è un
agente.**

```json
{"host": "192.168.1.40", "version": "3", "username": "ops",
 "auth_protocol": "SHA256", "auth_passphrase": "…", "priv_protocol": "AES", "priv_passphrase": "…",
 "trap_port": 1162, "writes_enabled": false}
```

| Campo | Predefinito | |
|---|---|---|
| `host`, `port` | —, 161 | l'agente |
| `version` | `2c` | `1`, `2c`, `3` |
| `community`, `write_community` | `public`, quella di lettura | v1/v2c |
| `username`, `security_level` | —, dalle passphrase fornite | USM v3: `noAuthNoPriv`, `authNoPriv`, `authPriv` |
| `auth_protocol`, `auth_passphrase` | `SHA` | `MD5`, `SHA`, `SHA224`, `SHA256`, `SHA384`, `SHA512` (almeno 8 caratteri) |
| `priv_protocol`, `priv_passphrase` | `AES` | `DES`, `AES`, `AES192`, `AES256`, `AES192C`, `AES256C` |
| `context_name` | | v3 |
| `timeout_ms`, `retries` | 2000, 1 | per richiesta |
| `max_oids`, `max_repetitions` | 30, 20 | OID in un GET, ripetizioni di un GETBULK |
| `writes_enabled` | false | SET |
| `trap_port` | 0 (spento) | 1024–65535: riceve trap e inform (il driver gira come utente, non root) |
| `trap_community`, `trap_sources` | la community di lettura, `host` | ciò che una trap deve portare, da dove può provenire (indirizzi, CIDR, `*`) |
| `trap_alarms`, `standard_traps` | —, true | regole, sotto |

**Lettura.** A ogni scansione il driver esegue un GET dell'OID di ogni tag,
`max_oids` per richiesta. Un agente v1 fa fallire un'intera richiesta per un
solo oggetto che non ha (`noSuchName`): quella richiesta viene ripetuta OID
per OID, così un tag sbagliato non fa cadere gli altri. I numeri
(`INTEGER`, `Counter32/64`, `Gauge32`, `TimeTicks`, float opachi, e testo che
è un numero: molte PDU restituiscono `"230.4"`) sono moltiplicati per il
fattore del codice; un tag `BOOL` è vero per 1 (TruthValue, `ifOperStatus`
up) e falso altrimenti; un tag `STRING` prende il testo (il binario come
`00:1B:2C`). Un timeout mette il gateway in errore e i suoi tag in qualità
cattiva; la scansione successiva si riconnette (un engine v3 viene
rilevato di nuovo).

**Codice tag.** L'OID dell'istanza, poi facoltativamente `*factor` (l'unità
della MIB: `upsBatteryVoltage` è in 0,1 V DC, `…*0.1`) e `:type` per il tipo
inviato da un SET (`int`, `uint` = Gauge32, `string`, `bool01`; per
impostazione predefinita INTEGER per i numeri, TruthValue 1/2 per BOOL,
OCTET STRING per il testo). `trap:<rule>[/<instance>]` è lo stato di un
allarme da trap, mantenuto dal driver.

**Walk.** `POST /api/gateways/{id}/snmp/discover {"presets": [...], "roots": [...]}`:
GETBULK (GETNEXT su v1) dei sottoalberi delle preimpostazioni — `system`
(SNMPv2-MIB), `interfaces` (ifTable di IF-MIB), `ups` (UPS-MIB, RFC 1628),
`entity_sensor` (ENTITY-SENSOR-MIB con entPhysicalName) — e di qualsiasi OID
(una MIB proprietaria), al massimo 5000 oggetti. Non vengono caricati file
MIB: gli oggetti di quelle MIB sono noti per nome, unità e fattore; i
contatori di un'interfaccia prendono il nome dal suo `ifDescr`, un sensore
dal suo `entPhysicalName` con il fattore dei propri `entPhySensorScale` ed
`entPhySensorPrecision` e l'unità del suo `entPhySensorType`.
`GET …/snmp/objects` li elenca con il tag che ciascuno crea;
`POST …/snmp/import {"presets": ["ups"], "points": [{"oid", "name", "data_type", "factor", "unit"}]}`
crea i tag (una preimpostazione: i suoi oggetti utili — i valori di
batteria, ingresso e uscita, gli allarmi presenti; lo stato e il traffico di
un'interfaccia; i sensori).

**Trap e inform.** Con `trap_port` il driver ascolta su quella porta UDP e
gira sulla rete dell'host (driver-manager), poiché i dispositivi inviano le
loro trap all'indirizzo del box; puntarle su di esso (o reindirizzare la 162
sulla porta). Trap versione 1 e 2c con la community delle trap, trap e
inform v3 con l'utente del gateway; agli inform viene risposto. Ogni trap
viene conservata in `snmp_traps` (le ultime 1000 per gateway), elencate da
`GET …/snmp/traps`. Le regole ne fanno allarmi:

| Regola | Sollevato da | Rientrato da | Istanza |
|---|---|---|---|
| `linkDown` | linkDown | linkUp | il varbind `ifIndex` |
| `upsAlarm` | upsTrapAlarmEntryAdded | upsTrapAlarmEntryRemoved | l'allarme noto (`upsAlarmLowBattery`…), con la sua gravità |
| `upsOnBattery`, `coldStart`, `warmStart`, `authenticationFailure` | la trap | — (un evento) | |

Un gateway aggiunge le proprie in `trap_alarms`:
`[{"name": "door", "raise": "1.3.6.1.4.1.x.0.1", "clear": "1.3.6.1.4.1.x.0.2", "instance_oid": "…", "instance_from": "value|index", "severity": "critical", "message": "Porta aperta"}]`
(vengono prima di quelle standard; `standard_traps: false` le esclude). Una
trap v1 di una notifica SMIv2 (`enterprise.0.specific`, RFC 3584)
corrisponde all'OID della notifica. L'allarme vive su un tag BOOL
`trap:<rule>/<instance>`, creato la prima volta: un allarme di OpenEdge
(`alarm_events`, tipo `SNMP_TRAP`, notificato, riconosciuto come qualsiasi
altro, pubblicato come `_events/alarm` della macchina nel namespace), e il
valore del tag è vero finché l'allarme è sollevato. Seguono il workflow degli
allarmi ([ALARMS.md](../modules/ALARMS.md)) come qualsiasi altro: una
priorità dalla gravità (critical 1, warning 3, info 4), gli stati ISA-18.2 —
una trap di rientro lascia un allarme non riconosciuto in RTNUN finché un
operatore non lo riconosce —, il registro delle transizioni di
`GET /api/alarms/{id}`, accantonamento, escalation. Un evento viene
sollevato e fatto rientrare subito e non richiede riconoscimento
(`ack_required` false): è nello storico, non in console. Le regole di
allarme sui tag dei driver passano per `alarms.Manager`.

**Scritture.** Spente salvo `writes_enabled`; core-api risponde 409 prima, il
driver verifica di nuovo. SET con la community di scrittura o l'utente v3,
poi un GET lo rilegge; registrato nell'audit dal driver come `snmp.set`.

**Sicurezza.** Le community e le passphrase v3 fanno parte della
`connection_config` del gateway, come le credenziali degli altri driver.

## EtherNet/IP (CIP)

Rockwell ControlLogix e CompactLogix per nome del tag; qualsiasi
dispositivo EtherNet/IP per attributo CIP.

```json
{"host": "192.168.1.50", "path": "1,0", "writes_enabled": false}
```

| Campo | Predefinito | |
|---|---|---|
| `host`, `port` | —, 44818 | |
| `path` | `1,0` | il percorso verso la CPU (backplane, slot); `slot: 3` è `1,3`; `""` per un dispositivo non in un rack (la porta integrata di un 5380, Micro800, un azionamento) |
| `timeout_ms` | 3000 | |
| `writes_enabled` | false | |

**Connessione.** Una connessione CIP (Large Forward Open, Forward Open
standard quando rifiutato), messaggistica esplicita connessa; chiusa
(Forward Close) all'arresto, riaperta dopo un errore.

**Codice tag.** Un percorso simbolico Logix — `Motor_Speed`,
`Program:Main.Counter`, `Recipe.Steps[3].Temperature` (un membro di UDT, un
elemento di array), `Matrix[1,2]`, `Status.5` (il bit 5 di un intero: un
BOOL) — e facoltativamente `:TYPE` quando il tipo di dato del tag non lo
indica (`SINT`, `USINT`, `UINT`, `UDINT`, `LINT`, `ULINT`, `LREAL`,
`DWORD`…, `STRING`, `SHORT_STRING`). `@class/instance/attribute[:TYPE]`
(decimale o esadecimale `0x`) è un attributo generico, letto con
Get_Attribute_Single, scritto con Set_Attribute_Single:
`@1/1/7:SHORT_STRING` è il nome del prodotto di qualsiasi dispositivo.

**Lettura.** A ogni scansione legge tutti i tag: richieste Read Tag
raggruppate in Multiple Service Packet quante la connessione ne porta
(richieste e risposte entrambe entro la sua dimensione); a un dispositivo
senza Multiple Service Packet si chiede un tag alla volta. Ogni tipo atomico
viene decodificato (`BOOL`, `SINT`…`ULINT`, `REAL`, `LREAL`,
`BYTE`…`LWORD`), e il testo: la struttura `STRING` di Logix, `STRING` e
`SHORT_STRING` CIP. Un'intera struttura non viene letta: i suoi membri sono
tag. Un tag che il controllore non ha è di qualità cattiva, gli altri
vengono letti.

**Scritture.** Spente salvo `writes_enabled`. Write Tag con il tipo con cui
ha risposto il controllore (letto prima una volta); un bit tramite
Read-Modify-Write (gli altri bit intatti, qualunque cosa faccia il programma
nel frattempo); un attributo tramite Set_Attribute_Single; il valore
riletto; registrato nell'audit come `enip.write`. I valori fuori campo (300
per un SINT) sono rifiutati dal driver.

**Elenco tag.** `POST /api/gateways/{id}/enip/discover` legge l'oggetto
identity (nome del prodotto, produttore, revisione, numero di serie) e, da un
Logix, l'oggetto Symbol del controllore e di ogni programma, con il template
di ogni struttura (membri, loro tipi, strutture annidate, array).
`GET …/enip/tags` li elenca con le loro *foglie* — i percorsi che leggono un
valore (`Motor.Speed`, `Levels[0]`) — e
`POST …/enip/import {"tags": ["Motor"], "points": [{"code", "name", "data_type"}]}`
crea i tag: un tag del controllore (una struttura: ogni membro atomico; un
array: il suo primo elemento), o qualsiasi codice. Un dispositivo che non è
un Logix non ha un elenco tag: la sua identità viene comunque registrata.

## Wireless M-Bus (EN 13757-4, OMS)

Contatori di acqua, calore, gas ed elettricità e ripartitori di calore che
trasmettono via radio, ricevuti da una chiavetta USB sul box.

```json
{"device": "/dev/ttyUSB0", "mode": "T1"}
```

| Campo | Predefinito | |
|---|---|---|
| `transport` | `serial` | oppure `tcp` (una chiavetta dietro un server seriale-TCP: `host`, `port`) |
| `device` | — | la porta della chiavetta; driver-manager la mappa nel container (con il gruppo dialout), come per M-Bus |
| `stick` | `im871a` | IMST iM871A HCI (iM871A, iM170A, iU891A in modalità wM-Bus) |
| `mode` | `T1` | `T1`, `C1` (formato di trama B), `S1` |
| `baud` | 57600 | |
| `stale_s` | 900 | un contatore silenzioso per questo tempo ha i suoi tag marcati di qualità cattiva |
| `max_meters` | 500 | contatori ricordati (un quartiere è pieno di contatori che nessuno vuole); quelli con una chiave o con tag lo sono sempre |

**Ricezione.** Il driver apre la porta, imposta la modalità radio della
chiavetta con l'RSSI dopo ogni telegramma (DEVMGMT SET_CONFIG, non salvato
nella chiavetta) e accetta ogni WMBUSMSG_IND: il livello link (produttore,
le otto cifre del contatore, versione, tipo di dispositivo), il livello
link esteso (CI 0x8C, e 0x8D con AES-128-CTR, il CRC del payload che
verifica la chiave), il livello di trasporto (intestazione corta 0x7A,
intestazione lunga 0x72 — il contatore di un convertitore radio —, nessuna
0x78) e la sua modalità di sicurezza: 0, o 5 (AES-128-CBC, IV
dall'indirizzo e dall'access number, il controllo `2F 2F`). Il livello
applicativo è decodificato da `internal/mbus`: gli stessi record, unità e
nomi dell'M-Bus cablato. Le trame compatte (CI 0x79) e la modalità di
sicurezza 7 non sono ancora decodificate (il contatore mostra l'errore). Il
framing di un'altra chiavetta è un `wmbus.Stick` (richieste di
configurazione e un decoder) da aggiungere a `internal/wmbus/stick.go`.

**Contatori.** Ogni contatore ricevuto è in `wmbus_meters` — identità,
modalità radio, RSSI, sicurezza, se i suoi telegrammi si decifrano (o perché
no), i record dell'ultimo telegramma, telegrammi ricevuti, primo e ultimo
avvistamento — scritto quando qualcosa cambia e altrimenti al massimo ogni
30 s. `GET /api/gateways/{id}/wmbus/meters`,
`POST …/wmbus/import {"meters": ["12345678"], "points": [{"meter", "record", "name"}]}`
(un contatore: i suoi valori correnti, come per M-Bus).

**Chiavi.** `PUT …/wmbus/meters/{id}/key {"key": "32 hex digits"}`
(separatori ammessi). Salvate in `wmbus_keys` cifrate con `ENCRYPTION_KEY`
(AES-GCM, `internal/crypto`), mai mostrate di nuovo; **409 quando il server
non ha `ENCRYPTION_KEY`**: una chiave non viene mai salvata in chiaro. Il
driver le decifra con la stessa chiave (gliela passa driver-manager) dal suo
ricaricamento successivo. `DELETE` ne dimentica una. Solo amministratori.

**Codice tag.** `12345678/0`: il contatore e l'indice del record. Un
contatore è in sola lettura: una scrittura risponde 409.

## IEC 60870-5-104

Telecontrollo di sottostazioni, RTU, reti idriche e del gas. **Un gateway è
una stazione controllata** (un indirizzo comune), raggiunta a uno o due
indirizzi di un gruppo di ridondanza.

```json
{"host": "10.20.0.5", "backup_host": "10.20.1.5", "common_address": 7,
 "time_zone": "Europe/Rome", "writes_enabled": false}
```

| Campo | Predefinito | |
|---|---|---|
| `host`, `port` | —, 2404 | la stazione |
| `backup_host`, `backup_port` | —, `port` | l'altro indirizzo del gruppo di ridondanza |
| `common_address` | 1 | l'indirizzo ASDU della stazione (1-65534) |
| `originator` | 0 | originator address dei comandi |
| `k`, `w` | 12, 8 | I-frame inviati senza conferma; ricevuti prima di un S-frame (w ≤ k) |
| `t0_s`, `t1_s`, `t2_s`, `t3_s` | 30, 15, 10, 20 | connessione, conferma, nostra conferma (t2 < t1), test in assenza di traffico |
| `gi_interval_s` | 900 | interrogazione generale (anche a ogni connessione e quando la stazione si reinizializza; 0: solo in quei casi) |
| `ci_interval_s` | 900 | interrogazione dei contatori (0 spenta) |
| `time_zone` | `UTC` | fuso del CP56Time2a della stazione (un nome IANA) |
| `clock_sync` | false | C_CS_NA_1 dopo STARTDT |
| `select_before_operate` | true | i comandi selezionano, poi eseguono |
| `command_timeout_s` | 10 | ogni conferma, e la terminazione |
| `writes_enabled` | false | comandi |

**Collegamento.** Il driver si connette a `host` (`backup_host` quando non
risponde o la connessione fallisce: si avvia una connessione alla volta,
come nel gruppo di ridondanza dello standard), invia STARTDT, mantiene le
finestre k/w e i timer t1/t2/t3 (TESTFR su un collegamento inattivo, la
connessione chiusa quando un I-frame o un U-frame non viene confermato entro
t1), e interroga la stazione: un'interrogazione generale (QOI 20) e
un'interrogazione dei contatori (RQT generale) a ogni connessione, così non
si perde nulla attraverso una commutazione o un'interruzione, poi ai loro
intervalli.

**Dati.** M_SP, M_DP, M_ME_NA (normalizzato, letto come -1…1), M_ME_NB
(scalato), M_ME_NC (short float), M_IT (totali integrati) e le loro varianti
con CP56Time2a (M_SP_TB, M_DP_TB, M_ME_TD/TE/TF, M_IT_TB), oggetti singoli e
sequenze (SQ=1). Un oggetto spontaneo (causa 3) o con marca temporale è un
**evento**: sempre pubblicato, con l'orario della stazione, che il
namespace, lo storico e lo spool store-and-forward conservano; un valore
interrogato viene pubblicato quando cambia. Il descrittore di qualità
diventa la qualità del tag: IV cattiva; NT, SB, BL, OV (e CA, CY di un
contatore) incerta; gli stati indeterminati di un doppio punto (0, 3)
cattiva. I tag diventano di qualità cattiva finché nessuna connessione è
avviata.

**Codice tag.** `CA/IOA[:type][>command IOA]`: `1/1001:sp`, `1/1002:dp`,
`1/2001:me_nc`, `1/3001:it`; senza tipo il tag prende qualunque cosa la
stazione invii a quell'indirizzo. Tipi: `sp`, `dp`, `me_na`, `me_nb`,
`me_nc`, `it`, e quelli solo di comando `sc`, `dc`, `se_na`, `se_nb`,
`se_nc`. `1/1002:dp>5002` legge lo stato di un sezionatore a 1002 e lo
comanda a 5002. Un singolo punto BOOL è vero quando è on; un doppio punto
BOOL quando è on (2), uno INT è il suo stato 0-3.

**Comandi.** Spenti salvo `writes_enabled` (core-api risponde 409 prima, il
driver verifica di nuovo). Il comando segue il tipo: `sp`/`sc` → C_SC_NA_1,
`dp`/`dc` → C_DC_NA_1 (true on, false off), `me_na`/`se_na` → C_SE_NA_1,
`me_nb`/`se_nb` → C_SE_NB_1, `me_nc`/`se_nc` → C_SE_NC_1; senza tipo decide
il tipo di dato (BOOL comando singolo, REAL short float, INT/DINT scalato).
Con `select_before_operate` il driver seleziona (S/E 1), attende la conferma
di attivazione positiva, esegue (S/E 0), attende la sua conferma e la
terminazione dell'attivazione: una conferma negativa o nessuna entro il
timeout fa fallire il comando, una stazione che non invia la terminazione
viene segnalata come tale. Il risultato (`cmd/write/result/{gateway}`) e
l'audit (`iec104.command`) indicano fin dove si è arrivati.

**Punti.** `POST /api/gateways/{id}/telecontrol/discover` interroga la
stazione; `GET …/telecontrol/points` elenca ogni oggetto inviato
(indirizzo, tipo, valore, flag di qualità, causa, orario di origine) con lo
stato del collegamento;
`POST …/telecontrol/import {"all": true}` o
`{"points": [{"address": "1/2001", "name": "Portata"}]}` crea tag con il
tipo con cui è arrivato ciascun punto, `{"points": [{"code": "1/5001:sc"}]}`
qualsiasi codice.

## DNP3

Outstation su TCP: RTU, richiusori, stazioni di sollevamento, contatori.
**Un gateway è un'outstation.**

```json
{"host": "10.30.0.9", "master_address": 1, "outstation_address": 10,
 "event_poll_s": 5, "unsolicited": true, "writes_enabled": false}
```

| Campo | Predefinito | |
|---|---|---|
| `host`, `port` | —, 20000 | l'outstation |
| `master_address`, `outstation_address` | 1, 10 | indirizzi di link (0-65519, diversi) |
| `integrity_interval_s` | 3600 | poll di classe 0123 (anche alla connessione e dopo un riavvio; 0: solo in quei casi) |
| `event_poll_s` | 5 | poll di classe 1/2/3 (0: solo risposte unsolicited) |
| `unsolicited` | true | abilita le risposte unsolicited (con `event_poll_s` 0 deve essere attivo) |
| `time_sync` | `lan` | quando l'outstation lo chiede (NEED_TIME): `lan` (record current time, scrittura g50v3), `nonlan` (misura del ritardo, scrittura g50v1), `none` |
| `response_timeout_s` | 5 | |
| `select_before_operate` | true | SELECT poi OPERATE; false: DIRECT OPERATE |
| `pulse_ms` | 1000 | il tempo on di un impulso CROB |
| `writes_enabled` | false | comandi |

**Sessione.** Trame di link (FT3, CRC-16/DNP su ogni blocco), segmenti di
trasporto, frammenti applicativi con i loro numeri di sequenza; risposte di
più frammenti e conferme (CON) come richiesto. Alla connessione il master
disabilita le risposte unsolicited, interroga le classi 1, 2, 3 e 0, azzera
DEVICE_RESTART (scrittura g80v1 indice 7) e interroga di nuovo,
sincronizza l'orologio quando l'outstation lo chiede, poi abilita le
risposte unsolicited. Le risposte unsolicited vengono confermate (UNS); una
che annuncia un riavvio provoca un integrity poll.

**Dati.** Ingressi binari (g1v1 compattati, g1v2) e loro eventi (g2v1, g2v2
con orario, g2v3 con il common time of occurrence g51), ingressi double-bit
(g3, g4), stato delle uscite binarie (g10, g11), contatori (g20 v1/2/5/6,
eventi g22 v1/2/5/6), contatori congelati (g21, g23), ingressi analogici
(g30 v1-6, eventi g32 v1-8), stato delle uscite analogiche (g40, g42). Un
evento viene sempre pubblicato con il proprio orario quando la sua
variazione ne porta uno (altrimenti con l'orario di arrivo); un valore
statico quando cambia. Flag: non ONLINE o COMM_LOST cattiva; RESTART,
REMOTE/LOCAL_FORCED, CHATTER_FILTER, OVER_RANGE, REFERENCE_ERR, ROLLOVER,
DISCONTINUITY incerta; un ingresso double-bit intermedio o indeterminato
cattiva. Le variazioni compattate e senza flag sono buone.

**Codice tag.** `group/index[:option][>output]`: `1/0` (ingresso binario),
`3/2` (double-bit), `10/4` (uscita binaria: scritta da un CROB su 4), `12/7`
(un CROB solo di comando), `20/0`, `21/0` (contatore, contatore congelato),
`30/5` (ingresso analogico), `40/1:float` (uscita analogica: g41v3),
`41/3:int16` (solo di comando), e un ingresso con la sua uscita:
`1/0>12/0`, `1/0:trip_close>0`. Opzioni CROB: `latch` (LATCH_ON/OFF,
predefinita), `pulse` (PULSE_ON/OFF di `pulse_ms`), `trip_close`
(CLOSE/TRIP con PULSE_ON); uscita analogica: `int32` (predefinita per i tag
INT/DINT), `int16`, `float` (predefinita per REAL), `double`.

**Comandi.** Spenti salvo `writes_enabled`; un ingresso senza uscita è
rifiutato (409). SELECT poi OPERATE (ciascuno deve restituire l'oggetto con
stato SUCCESS: uno stato LOCAL, NOT_SUPPORTED… fa fallire il comando, un
OPERATE non segue mai un SELECT rifiutato) o DIRECT OPERATE; poi un
integrity poll rilegge l'uscita. Registrato nell'audit come `dnp3.command`.

**Punti.** Come per IEC 104: `POST …/telecontrol/discover` (un integrity
poll), `GET …/telecontrol/points` (indirizzo `group/index`, la variazione
vista, valore, flag, statico o evento, orario di origine),
`POST …/telecontrol/import`.

**Libreria.** Nessuno dei due protocolli ne usa una: `internal/iec104` e
`internal/dnp3` sono scritti a partire da IEC 60870-5-101/104 e IEEE
1815-2012. Le librerie Go per IEC 104 trovate (go-iecp5, senza release dal
2022, e un wrapper di un suo fork) non hanno select-before-operate né
ridondanza; gli stack DNP3 mantenuti sono in C++ (opendnp3, archiviato) o in
Rust dietro binding C, e il prodotto si compila senza CGO. Entrambi sono
verificati contro implementazioni indipendenti: c104 (lib60870-C) come
stazione IEC 104 (`test/acceptance/iec104sim.py`,
`internal/iec104/sim_test.go`) e dnp3py (Python puro) come outstation
(`test/acceptance/dnp3sim.py`, `internal/dnp3/sim_test.go`). dnp3py invia
eventi analogici e binari senza orario (g32v1, g2v1) ed eventi di contatore
con orario (g22v5): la verifica dell'orario di origine nel test di
accettazione usa un contatore.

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
