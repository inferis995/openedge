# Monitoraggio OT passivo (IDS) — pacchetto Sicurezza OT

Il modulo `ot_ids` (richiede `ot_assets`) del pacchetto **Sicurezza OT e
NIS2** ([MODULES.md](../reference/MODULES.md)), accanto agli assessment
([ASSESSMENT.md](ASSESSMENT.md)), all'inventario, alle zone e ai condotti
([OT_ASSETS.md](OT_ASSETS.md)) e all'analisi del rischio
([OT_RISK.md](OT_RISK.md)).

Un **sensore** facoltativo ascolta su una porta SPAN/mirror, riassume ciò che
vede ogni minuto e lo invia a core-api; core-api apprende il **comportamento
atteso** dell'impianto e solleva **rilevamenti** di ciò che se ne discosta,
come allarmi del percorso ISA-18.2 e, quando è presente un modulo per gli
incidenti NIS2, come incidenti.

> **Cosa non è.** Non è un IDS certificato, né un IPS: non blocca mai, non
> risponde mai, non invia mai un pacchetto sulla rete d'impianto. Legge sette
> protocolli industriali fino alla profondità necessaria a nominare una
> funzione e la sua categoria, non a validarli; non riassembla i flussi TCP,
> non decifra nulla, non ha firme di attacchi noti né threat intelligence. È
> un aiuto per vedere cosa parla con cosa, con quali comandi, rispetto a ciò
> che era normale — e vale quanto è valso il periodo di apprendimento.

Codice: il sensore [`services/ot-sensor`](../../services/ot-sensor) con
[`internal/otsensor`](../../internal/otsensor) (acquisizione, aggregazione,
coda, invio, un costruttore di trame per i test) e
[`internal/otwire`](../../internal/otwire) (il formato dei lotti e i decoder
dei protocolli, solo libreria standard); il lato core-api in
[`internal/otids`](../../internal/otids) (sensori, acquisizione, baseline,
rilevamenti, allarmi, copertura), tabelle in
[`internal/db/ot_ids_risk.go`](../../internal/db/ot_ids_risk.go), handler in
[`internal/handlers/ot_ids.go`](../../internal/handlers/ot_ids.go), route in
[`services/core-api/ot_ids_risk.go`](../../services/core-api/ot_ids_risk.go),
CLI e MCP in [`services/cli/cmd/ot_ids_risk.go`](../../services/cli/cmd/ot_ids_risk.go),
UI in **Sicurezza OT › Rilevamenti di rete** e **Impostazioni › Moduli ›
Sensori IDS**.

## Il sensore

Un piccolo servizio Go, Go puro (`layers` e `pcapgo` di gopacket, BSD-3;
niente libpcap, niente cgo), con la sua immagine e il profilo compose
`ot-sensor`, **spento per impostazione predefinita**:

```bash
OT_SENSOR_URL=https://openedge.example.com OT_SENSOR_TOKEN=oes_… OT_SENSOR_INTERFACE=eth1 \
  docker compose --profile ot-sensor up -d ot-sensor
# or, on a box of its own:  ot-sensor -i eth1      ot-sensor --pcap-dir /var/captures
# a capture file, once:     ot-sensor --pcap plant.pcap --once
```

| Sorgente | Come |
|---|---|
| una porta mirror (`OT_SENSOR_INTERFACE`) | un socket `AF_PACKET` che riceve soltanto, in modalità promiscua (`CAP_NET_RAW`, `CAP_NET_ADMIN`; il servizio compose rinuncia a ogni altra capability e gira in sola lettura con la rete dell'host). Solo Linux. Le trame scartate dal kernel vengono segnalate |
| acquisizioni a rotazione (`OT_SENSOR_PCAP_DIR`) | i file scritti da un `tcpdump -G/-C` o da un ring buffer di dumpcap (pcap o pcapng, Ethernet), ciascuno letto quando non cambia da 30 s, in ordine di nome; ciò che è stato letto viene ricordato |
| file (`--pcap a.pcap,b.pcapng`) | letti una volta; con `--once` il sensore invia tutto e termina |

Decodifica Ethernet (con tag VLAN), IPv4/IPv6, TCP, UDP, ICMP echo, ARP,
DHCP e LLDP, e i protocolli industriali per porta o, su una porta insolita,
dai loro primi byte:

| Protocollo | Cosa viene nominato |
|---|---|
| Modbus/TCP | codice funzione e unit id (più ADU per segmento); sotto-funzioni Diagnostics che riavviano o silenziano un dispositivo; Read Device Identification; start/stop e download/upload del programma di Schneider UMAS (funzione 90); eccezioni dal server |
| S7comm (ISO-on-TCP) | funzioni job ROSCTR (read/write var, request download, download block, upload, PI service — insert/delete block vs start —, PLC stop, setup communication), gruppi user data (comandi del programmatore, force, read SZL, security/password, set clock); COTP connect; S7comm-plus riconosciuto, non decodificato |
| EtherNet/IP e CIP | comandi di incapsulamento (List Identity, Register Session…), il servizio CIP di SendRRData/SendUnitData, dentro Unconnected Send e Multiple Service Packet: read/write tag, set attribute, reset/start/stop, forward open/close; scritture sull'oggetto di memoria non volatile come firmware |
| BACnet/IP | BVLC, NPDU (instradato o no), i servizi confermati e non confermati: writeProperty, reinitializeDevice, deviceCommunicationControl, atomicWriteFile, who-Is/i-Am, sincronizzazione dell'orario… |
| DNP3 (TCP/UDP) | la funzione applicativa di ogni primo frammento di una trama primaria e l'indirizzo dell'outstation: read, write, select/operate, direct operate, cold/warm restart, stop/start application, trasferimento file, activate configuration… |
| IEC 60870-5-104 | U-frame (STARTDT, STOPDT, TESTFR) e il type id degli I-frame con l'indirizzo comune: comandi (single, double, regulating step, set point) in attivazione, interrogazione, sincronizzazione dell'orologio, reset process, trasferimento file |
| OPC UA (binario) | tipi di messaggio; con la security policy None il servizio di ogni richiesta (Read, Write, Call, Browse, AddNodes, CreateSession…). I canali firmati o cifrati mostrano solo i tipi di messaggio |

Ogni funzione ha una **categoria**: read, write, program, control, firmware,
diagnostic, discovery, session, monitor, other. Write, program, control e
firmware **modificano un dispositivo**: l'IDS sorveglia chi le invia.

A ogni finestra (`OT_SENSOR_WINDOW`, 60 s) il sensore produce un **lotto**:

- **flussi**: client, server, porta, trasporto, protocollo, pacchetti e byte
  in ciascuna direzione, tentativi di connessione, reset dal server, primo e
  ultimo orario, le funzioni richieste con i loro conteggi (al massimo 64 per
  flusso); il client è il lato che ha inviato il SYN, o quello ricordato per
  la conversazione, o quello non su una porta nota;
- **dispositivi**: MAC e indirizzo da ARP, traffico, DHCP (nome host,
  vendor class, l'indirizzo confermato o richiesto), LLDP (nome e
  descrizione del sistema, capability, indirizzo di gestione, porta). Un MAC
  visto con più di quattro indirizzi è quello di un router: quegli indirizzi
  non mantengono il MAC;
- **eventi**: un indirizzo rivendicato da due MAC nella finestra;
- **statistiche**: pacchetti, byte, trame scartate dal kernel, trame
  malformate, trame decodificate per protocollo, la dimensione della coda e i
  lotti persi.

Anche un minuto silenzioso invia un lotto: è il battito del sensore.

### Invio

I lotti vanno a `POST /api/ot-ids/ingest` in **HTTPS** (l'HTTP in chiaro è
rifiutato salvo `OT_SENSOR_ALLOW_HTTP=1` su un banco di prova), gzip, con il
token del sensore (`Authorization: Bearer oes_…`, `OT_SENSOR_TOKEN` o
`OT_SENSOR_TOKEN_FILE`). Una CA privata: `OT_SENSOR_CA_FILE`. **TLS
reciproco**: `OT_SENSOR_CERT_FILE` e `OT_SENSOR_KEY_FILE`; fissando lo
SHA-256 del certificato sul sensore in OpenEdge, una richiesta senza di esso
è rifiutata. Quando core-api sta dietro un proxy che verifica i certificati
client, il proxy inoltra il certificato in un header indicato da
`OT_IDS_CLIENT_CERT_HEADER` su core-api (Traefik:
`X-Forwarded-Tls-Client-Cert`; PEM o DER base64, con o senza URL-escape);
senza di esso conta solo un certificato visto direttamente da core-api.

La **coda** è una directory (`OT_SENSOR_QUEUE_DIR`, un volume in compose):
un file per lotto, inviati dal più vecchio, rimossi quando core-api li ha
ricevuti. Finché core-api non è raggiungibile il sensore ritenta da 2 s a 5
minuti; oltre `OT_SENSOR_QUEUE_MAX_MB` (512) i lotti più vecchi vengono
scartati e contati. Un lotto che core-api rifiuta definitivamente
(malformato, troppo grande) viene messo da parte in `rejected/` (gli ultimi
20). Un lotto inviato due volte viene applicato una sola volta.

## I sensori in OpenEdge

Impostazioni › Moduli › Sensori IDS (un amministratore o un assessor
assegnato all'organizzazione; gli altri leggono): nome, l'**area** sotto cui
sono registrati i suoi allarmi (per impostazione predefinita la prima
dell'organizzazione), la zona che sorveglia, il token — **mostrato una sola
volta**, conservato come hash, rinnovabile con un clic —, il certificato
fissato, attivo/spento. Per sensore: stato di salute (in linea, in ritardo,
silenzioso, mai connesso, spento), ultimo rapporto, indirizzo e versione,
lotti, trame scartate, lotti in attesa nella sua coda.

Un sensore silenzioso da più di `offline_minutes` (10) minuti è un
rilevamento (`sensor_offline`, con il suo allarme), chiuso automaticamente
quando il sensore torna a segnalare.

## Il comportamento atteso

Il primo sensore di un'organizzazione avvia un **periodo di apprendimento**
(`learning_days`, 7): ciò che viene visto viene appreso, nulla viene rilevato
(tranne i flussi tra zone che i condotti non consentono, che sono una policy
e non un'anomalia). Una persona lo termina, ne avvia un altro per
l'organizzazione o per una **zona** (una nuova cella, una modifica della
linea), eventualmente dimenticando ciò che era stato appreso prima (ciò che
una persona ha accettato resta).

La baseline (`ot_ids_baseline`) contiene, per organizzazione con la zona
degli asset coinvolti:

| Tipo | Chiave |
|---|---|
| `pair` | sorgente → destinazione (una destinazione broadcast o multicast è `*`), con le ore locali in cui ha comunicato |
| `protocol` | il protocollo della coppia su una porta e un trasporto |
| `op` | la funzione della coppia che modifica un dispositivo (write, program, control, firmware), con il suo nome e la sua categoria |
| `device` | un MAC e un indirizzo |
| `scanner`, `ip_conflict`, `cross_zone` | solo quando una persona accetta un rilevamento di quel tipo |

Ogni voce è `learned` o `accepted` (da chi, con una nota); rivista, incrementa
il conteggio e aggiorna l'ultimo avvistamento. Cancellare una voce la rende
un rilevamento la volta successiva (fuori da un periodo di apprendimento).

## Rilevamenti

| Tipo | Quando | Gravità |
|---|---|---|
| `new_device` | un MAC o un indirizzo mai visto (solo indirizzi d'impianto) | warning |
| `new_pair` | una sorgente parla con una destinazione per la prima volta (un flusso a cui nessuno ha risposto non è una conversazione) | warning; high quando un estremo è fuori dagli indirizzi d'impianto |
| `new_protocol` | una coppia nota usa un protocollo o una porta mai visti tra loro | warning; high per un protocollo industriale |
| `dangerous_op` | una funzione write, program, control o firmware mai vista da questa sorgente verso questa destinazione | high per una write, critical altrimenti |
| `off_hours` | (quando attivato) una coppia comunica in un'ora locale in cui non l'aveva mai fatto, dopo almeno 10 osservazioni | warning |
| `cross_zone` | un flusso tra asset di due zone che nessun condotto consente (nessun condotto, contro la sua direzione, un servizio/porta non consentito dalle sue regole), la verifica di conformità di [OT_ASSETS.md](OT_ASSETS.md) su ogni flusso | high; warning per un protocollo non consentito |
| `scan` | in una finestra una sorgente ha lasciato senza risposta `scan_targets` (20) destinazioni, o ha raggiunto `scan_hosts` (10) host mai contattati su una porta | high |
| `ip_conflict` | un indirizzo rivendicato da due MAC (ARP) | high |
| `sensor_offline` | vedi sopra | warning |

Un rilevamento conserva le sue **evidenze** (pacchetti e byte del flusso, se
ha ricevuto risposta, le funzioni con i loro conteggi, l'ora e le ore
abituali, il condotto, i bersagli di una scansione, i MAC), gli asset e le
zone di entrambi gli estremi. Resta aperto un rilevamento per causa: una
ripetizione incrementa il conteggio e aggiorna l'ultimo avvistamento.

Chi ha permessi di scrittura può:

- **riconoscerlo** (anche il suo allarme viene riconosciuto);
- **aggiungerlo al comportamento atteso** ("aggiungi al comportamento
  atteso"): ciò che ha visto entra nella baseline come accettato — la coppia
  e il protocollo, la funzione, il dispositivo, l'ora, lo scanner, il
  conflitto, il flusso tra zone — il suo allarme rientra e lo stesso traffico
  resta silenzioso in seguito. Per un flusso tra zone la correzione migliore
  è di solito un condotto (la finestra lo segnala);
- **chiuderlo** (allarme rientrato; la stessa causa ne apre uno nuovo), o
  riaprirlo;
- fare tutto ciò su più rilevamenti insieme.

### Allarmi

Un nuovo rilevamento pari o superiore a `alarm_min_severity` (warning) è un
allarme di tipo `ot_ids` con la gravità del rilevamento, tramite
`alarm_events` e il percorso seguito da ogni allarme (notifiche, escalation,
reperibilità, la console degli allarmi, webhook). L'allarme è registrato
sotto un tag dell'area del sensore: il gateway dei tag calcolati dell'area
(creato la prima volta, come lo creano i tag calcolati) riceve un tag per
sensore, `ot-ids/sensor-<id>`, che nessun driver interroga e nessuna formula
calcola. Un'organizzazione senza aree registra i rilevamenti senza allarmi.

### Incidenti (NIS2)

L'IDS non dipende da un modulo per gli incidenti: il modulo si registra con
`otids.SetIncidentOpener`. Il modulo degli incidenti NIS2
([NIS2_INCIDENTS.md](NIS2_INCIDENTS.md), `nis2.IDSIncidentOpener`) lo fa,
per le organizzazioni che hanno `nis2_incidents` attivo: i rilevamenti pari
o superiori a `incident_min_severity` (nessuno per impostazione predefinita)
aprono un incidente, e la finestra del rilevamento offre *Apri incidente
NIS2*. L'incidente ha origine `ot_finding`, la gravità mappata (warning →
medium), id, tipo e sensore del rilevamento nel suo riferimento di origine e
il suo allarme collegato, gli asset OT di sorgente e destinazione come asset
coinvolti (con il loro ruolo e la loro zona), un indirizzo sorgente pubblico
come indicatore; il rilevamento conserva l'id dell'incidente. Senza il
modulo l'impostazione è disabilitata e l'endpoint risponde 409
`no_incident_module`.

## L'inventario

Gli host visti (`ot_ids_hosts`) entrano nell'inventario OT come fonte di
rilevamento `passive` (confidenza 50: sopra i semplici indirizzi di Zeek,
sotto l'identità di un dispositivo letta sul filo), con le regole di unione
di [OT_ASSETS.md](OT_ASSETS.md): MAC, indirizzo, il nome host da DHCP o
LLDP, il ruolo dalle capability LLDP (switch, router, wireless) o dal
protocollo che un host serve (S7 → PLC, DNP3 e IEC 104 → RTU), i protocolli
e le porte su cui risponde. Un host viene unito quando è nuovo o cambiato e
altrimenti al massimo ogni sei ore. I flussi tra indirizzi d'impianto entrano
nei flussi dell'inventario (senza un import), così il diagramma delle zone,
la conformità e l'esposizione li vedono.

Una zona è **coperta** quando un sensore ha visto almeno uno dei suoi asset
nelle ultime 24 ore; l'analisi del rischio lo usa come contromisura.

## Impostazioni

`learning_days` (0–90), `off_hours`, `scan_targets`, `scan_hosts`,
`alarm_min_severity` e `incident_min_severity` (info, warning, high,
critical, none), `offline_minutes`, `retention_days` (i rilevamenti chiusi e
accettati più vecchi di così vengono cancellati; il registro dei lotti dopo
una settimana).

## API

`/api/ot-ids` (`RequireModule(ot_ids)`): `RequireAuth` e il contesto di
organizzazione degli assessment, tranne l'acquisizione (il token del sensore
identifica il sensore e la sua organizzazione, poi lo stesso controllo del
modulo).

| Metodo | Percorso | Cosa |
|---|---|---|
| POST | `/ot-ids/ingest` | il lotto di un sensore (JSON gzip); 401 token sconosciuto, 403 `sensor_disabled`, `client_certificate_required`, `module_disabled` |
| GET | `/ot-ids/me`, `/ot-ids/summary` | permesso di scrittura; sensori, apprendimento, rilevamenti aperti per gravità e tipo, baseline per tipo, host, copertura |
| GET / PUT | `/ot-ids/settings` | le impostazioni |
| POST | `/ot-ids/learn` | `{zone_id, days, forget}` (days 0 lo termina) |
| GET / POST / PUT / DELETE / POST | `/ot-ids/sensors[/:sid[/token]]` | sensori; il token è solo nella risposta di POST e di `/token` |
| GET | `/ot-ids/detections` | `status` (active = open,acknowledged), `kind`, `severity` (almeno), `sensor_id`, `zone_id`, `asset_id`, `q`, `since`, `limit`, `offset` |
| GET / POST | `/ot-ids/detections/:did[/action]` | `{action: acknowledge|whitelist|close|reopen, note}` |
| POST | `/ot-ids/detections/bulk` | `{ids, action, note}` |
| POST | `/ot-ids/detections/:did/incident` | apre l'incidente (409 senza un modulo per gli incidenti) |
| GET / DELETE | `/ot-ids/baseline[/:bid]` | `kind`, `zone_id`, `origin`, `q` |

## CLI e MCP

```bash
openedge ot ids                                   # sensors, learning, open detections, coverage
openedge ot detections --severity high --kind dangerous_op
openedge ot ack 41 42 --note "verifico" | accept-expected 41 | close 43
openedge ot sensors | sensor-create --name "Switch cella 1" --area 3 | sensor-token 2
openedge ot baseline --kind op | learn --zone 4 --days 7 --forget
```

Strumenti MCP: `get_ot_ids_summary`, `list_ot_ids_detections`,
`decide_ot_ids_detection`, `list_ot_ids_baseline`. Il server MCP non crea
sensori né token.

## Limiti

- La **decodifica** è per pacchetto, senza riassemblaggio TCP: una
  richiesta divisa su più segmenti è nominata dal primo; una troncata può
  sfuggire; un'acquisizione fuori ordine viene letta così come arriva. I
  servizi OPC UA sono letti solo sui canali con security policy None;
  S7comm-plus (S7-1200/1500) è riconosciuto, non decodificato; PROFINET,
  EtherCAT, FINS, MELSEC sono nominati solo per porta, senza funzioni.
- Le **porte mirror** perdono trame sotto carico (contate quando lo fa il
  kernel; le perdite dello switch sono invisibili); uno SPAN di una VLAN
  vede una sola VLAN.
- L'**apprendimento** apprende tutto ciò che accade nel periodo, attacchi
  compresi: eseguirlo in un periodo normale e rivedere la baseline (le
  funzioni che modificano un dispositivo sono elencate con la loro
  categoria). Il rilevamento fuori orario usa il fuso orario dei report
  dell'organizzazione.
- Le **scansioni** sono rilevate per finestra e per sorgente: una scansione
  lenta distribuita su ore, o da molte sorgenti, non lo è.
- I conflitti **ARP** sono visti solo per l'ARP trasportato dal mirror.
- Host e flussi sono conservati per gli indirizzi d'impianto (privati,
  link-local, condivisi); un indirizzo pubblico compare come altro estremo di
  un rilevamento, non come asset.
- Il binario del sensore include gopacket (BSD-3) e golang.org/x/net e
  x/sys (BSD-3); il file di modulo di gopacket nomina anche netlink
  (Apache-2.0) per i propri test, che non viene compilato nel sensore.

## Test

- `internal/otwire`: ogni decoder su messaggi costruiti a mano — Modbus (due
  ADU in un segmento, eccezioni, stop UMAS, diagnostica, byte estranei), S7
  (stop, write, download, insert block, read SZL, risposte ignorate, COTP
  connect, S7comm-plus), EtherNet/IP (write tag, reset, una read dentro
  Unconnected Send, List Identity, firmware), BACnet (writeProperty, who-Is,
  reinitializeDevice instradato, un ack ignorato), DNP3 (direct operate, cold
  restart, trame secondarie ignorate), IEC 104 (STARTDT, single command,
  interrogazione, una conferma ignorata), OPC UA (policy None poi Write;
  cifrato).
- `internal/otsensor`: trame costruite con gopacket — flussi orientati dal
  SYN, Modbus su una porta insolita riconosciuto dai byte, DNP3, una porta
  rifiutata, un ping, un indirizzo rivendicato da due MAC, dispositivi DHCP e
  LLDP, il MAC di un router; un file pcap scritto con gopacket letto una
  volta e inviato in HTTPS tramite la coda (un primo rifiuto conservato e
  ritentato), HTTP in chiaro rifiutato, il limite della coda.
- `internal/otids` (unitari): apprendimento poi silenzio, nuovo protocollo,
  comandi pericolosi (write high, stop critical), nuove coppie (estremo
  pubblico high), tra zone (protocollo non consentito, direzione), nuovi
  dispositivi, conflitto di indirizzi, voci accettate silenziose, scansioni e
  uno scanner accettato, fuori orario, chiavi broadcast.
- `internal/otids` (Postgres, `OPENEDGE_TEST_DSN`, end to end): un sensore e
  il suo token, file pcap scritti con gopacket letti dal sensore reale e
  inviati in HTTPS al vero handler di acquisizione con il suo middleware del
  token e il controllo del modulo; apprendimento, gli host nell'inventario
  come fonte passiva (switch LLDP, nome host DHCP, il nome inserito da una
  persona mantenuto), i flussi passivi, la copertura; dopo l'apprendimento
  uno stop del PLC dalla EWS, un nuovo dispositivo, una scansione e un flusso
  tra zone rilevati, l'allarme in `alarm_events` sotto il tag del sensore,
  ripetizioni contate, un lotto inviato due volte applicato una volta,
  un'altra organizzazione e un lettore esclusi, riconoscimento e accettazione
  con l'allarme che segue e lo stop silenzioso in seguito; un token errato,
  un sensore spento, un certificato fissato, il modulo spento, un token
  rinnovato rifiutato; un sensore silenzioso rilevato e chiuso; l'hook degli
  incidenti.
- `internal/nis2` (Postgres): un rilevamento che apre un incidente di origine
  `ot_finding` con i suoi asset OT e il suo allarme; il modulo spento che
  risponde `no_incident_module`; le azioni di rientro che prendono l'origine
  di ogni blocco.
- `services/cli`: gli strumenti elencati e annotati, decisioni in blocco,
  nessuno strumento accetta un rischio.
- `test/acceptance/ot_ids_risk.sh`: il binario reale del sensore su un pcap
  scritto da `test/acceptance/pcapgen`, contro il core-api in esecuzione.
