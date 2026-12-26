# Server BACnet e OPC UA

OpenEdge di solito **legge**: i driver interrogano PLC, controllori BACnet,
server OPC UA. Con il modulo `protocol_servers` (core, sempre disponibile,
[MODULES.md](../reference/MODULES.md)) fa anche l'opposto: **altri
supervisori e BMS leggono i punti di OpenEdge** come da un dispositivo
BACnet/IP o da un server OPC UA, e dove un amministratore lo permette li
**comandano**.

Casi tipici: il BMS dell'edificio (Desigo CC, Niagara, EcoStruxure) che deve
vedere i contatori e gli stati raccolti da OpenEdge su Modbus o M-Bus; uno
SCADA di stabilimento che legge l'OEE e i setpoint come variabili OPC UA; un
supervisore di livello superiore che comanda un setpoint passando per
OpenEdge e per i suoi interblocchi.

Codice: [`internal/bacnet/server.go`](../../internal/bacnet/server.go) (il
dispositivo BACnet, sullo stesso codificatore del client),
[`internal/opcuaserver`](../../internal/opcuaserver) (l'endpoint OPC UA),
[`internal/protocolserver`](../../internal/protocolserver) (configurazione,
punti generati, utenti), il servizio
[`services/protocol-server`](../../services/protocol-server), le API in
[`internal/handlers/protocol_servers.go`](../../internal/handlers/protocol_servers.go)
e [`services/core-api/protocol_servers.go`](../../services/core-api/protocol_servers.go),
le tabelle in [`internal/db/protocol_servers.go`](../../internal/db/protocol_servers.go).
UI: **Impostazioni › Integrazioni › Server BACnet e OPC UA**
(`/settings/integrations/protocol-servers`).

## Spento per impostazione predefinita

- Il servizio `protocol-server` è nel profilo compose `servers`: senza quel
  profilo non gira nulla e nessuna porta è aperta.
- Per ogni organizzazione entrambi i server sono **spenti** finché un suo
  amministratore non li accende (`PUT /api/protocol-servers/settings`,
  registrato nell'audit).
- Le **scritture sono spente** anche a server acceso: vanno permesse a parte
  per BACnet e per OPC UA, e solo i punti esposti come **scrivibili** si
  possono comandare.
- Senza `PROTOCOL_SERVER_TOKEN` (vedi sotto) ogni scrittura viene rifiutata,
  qualunque cosa dica la configurazione.

```bash
# .env
PROTOCOL_SERVER_TOKEN=$(openssl rand -hex 32)   # lo stesso per core-api e protocol-server
PROTOCOL_SERVER_HOSTNAME=bms-gw.stabilimento.local

docker compose --profile servers up -d protocol-server
```

## Dove gira, e perché

Un **servizio a parte**, `services/protocol-server`, non core-api:

- le porte (UDP 47808, TCP 4840 e quelle delle altre organizzazioni) si aprono
  solo dove serve, con il profilo `servers`, e la superficie d'attacco dei
  protocolli di campo resta fuori dal processo che serve le API e l'interfaccia;
- legge la configurazione dal database e i **valori vivi da Redis**
  (`realtime:{tag}`, gli stessi delle schermate), una volta al secondo per i
  punti esposti, in lotti `MGET`;
- **non scrive mai da solo**: ogni scrittura di un client la consegna a
  core-api (`POST /api/protocol-servers/internal/write`, con il token
  condiviso), che la esegue sul **percorso di scrittura della piattaforma**
  (`sendWrite`): il gateway deve accettare scritture, il valore viene
  convertito dalle unità ingegneristiche (scalatura), un tag che richiede la
  firma elettronica viene rifiutato, **gli interblocchi vengono controllati**
  ([SEQUENCES.md](SEQUENCES.md)) e la scrittura finisce nell'**audit** come
  `bacnet-server:org-N` o `opcua-server:org-N`, con il client (indirizzo
  BACnet, utente e indirizzo OPC UA). core-api non si fida del servizio:
  ricontrolla nel database che l'organizzazione abbia quel server acceso con
  le scritture permesse e che il tag sia esposto come scrivibile su quel
  protocollo;
- pubblica il proprio stato in Redis (`protocol_server:status:{org}`, ogni
  5 secondi, scade dopo 30): la pagina mostra se gira, i client, le sessioni e
  le ultime richieste.

## Multi-tenancy

Ogni organizzazione ha **i propri server**, mai condivisi:

| | BACnet/IP | OPC UA |
|---|---|---|
| Cosa | un dispositivo BACnet | un endpoint OPC UA |
| Identità | la sua istanza di dispositivo (unica tra i server accesi) | il suo certificato applicativo (`opcua_server_identities`) |
| Rete | la sua porta UDP (unica tra i server accesi) | la sua porta TCP (unica tra i server accesi) |
| Accesso | (BACnet non ha autenticazione: vedi Sicurezza) | i suoi utenti (`protocol_server_users`) e la sua lista di certificati attendibili |
| Punti | solo i suoi, da `protocol_server_points` unito ai tag dell'organizzazione | idem |

Un client che parla al dispositivo o all'endpoint di un'organizzazione non
può vedere i punti di un'altra: sono processi di rete distinti, con spazi di
indirizzamento costruiti solo dai punti di quell'organizzazione (la query
unisce i punti ai tag **e** verifica che il tag appartenga all'organizzazione).
Gli indici unici parziali su porta e istanza (`WHERE bacnet_enabled` /
`WHERE opcua_enabled`) impediscono che due organizzazioni accese usino la
stessa porta o la stessa istanza: il salvataggio risponde 409.

**On-prem, una sola organizzazione**: le impostazioni predefinite bastano
(BACnet su 47808, OPC UA su 4840). **Più organizzazioni sulla stessa
macchina**: dare a ciascuna una porta UDP e una TCP diverse e un'istanza di
dispositivo diversa (la predefinita è 260000 + id dell'organizzazione), e
pubblicare quelle porte nel compose. In SaaS l'overlay
`docker-compose.vps.yml` **non pubblica** queste porte: un BMS le raggiunge
attraverso una VPN.

## Punti esposti

Un punto è un tag dell'organizzazione con:

| Campo | Cosa |
|---|---|
| `bacnet_type`, `bacnet_instance` | l'oggetto BACnet: `AI`, `AO`, `AV`, `BI`, `BO`, `BV`, `MSI`, `MSO`, `MSV` e la sua istanza |
| `bacnet_name` | l'`object-name` (unico nel dispositivo) |
| `opcua_path` | il percorso delle cartelle e il nome della variabile, `sito/area/linea/macchina/misura` |
| `bacnet_enabled`, `opcua_enabled` | su quale dei due server compare |
| `writable` | se i client possono comandarlo (solo tipi `AO`, `AV`, `BO`, `BV`, `MSO`, `MSV`, e solo se il gateway del tag accetta scritture) |
| `units`, `cov_increment`, `description` | unità (convertite nelle unità ingegneristiche BACnet: °C → 62, kWh → 19, …), soglia di variazione per le notifiche COV degli analogici, descrizione |

**Generazione** (`POST /api/protocol-servers/points/generate`, dal pulsante
*Genera*, per tutti i tag non ancora esposti o per quelli di una macchina):

- il tipo dal tipo di dato: `BOOL` binario, valori nominati `1..n`
  (`value_labels`) multistato, altrimenti analogico; **valore** (`AV`, `BV`,
  `MSV`) se il punto è scrivibile, **ingresso** (`AI`, `BI`, `MSI`) se solo
  letto. Un tag `STRING` va solo su OPC UA;
- scrivibile solo se l'ingegneria lo dice (`eng_points.writable`,
  [ENGINEERING.md](ENGINEERING.md)) **e** il gateway accetta scritture per quel
  tag; altrimenti il punto parte in sola lettura;
- istanze numerate per tipo dopo quelle già usate; nome e percorso dal
  [namespace](../adr/0001-unified-namespace.md) (`sito/area/linea/macchina/misura`);
- i testi degli stati dai `value_labels` (`state-text`, `inactive-text` /
  `active-text`); l'incremento COV da `eu_decimals` (2 decimali → 0,01).

La proposta non viene salvata finché non si preme *Salva*
(`PUT /api/protocol-servers/points`, tutto o niente, ogni punto validato e
ricontrollato contro i tag dell'organizzazione). Rigenerare non tocca i punti
già esposti.

## BACnet/IP: il dispositivo

Servizi:

| Servizio | Supporto |
|---|---|
| Who-Is / I-Am | sì; risposta **unicast** a chi chiede (ammessa dallo standard, ed è ciò che arriva a un client dietro NAT o in un'altra sottorete) |
| ReadProperty | sì, con indice di array (`object-list`, `priority-array`, `state-text`, `property-list`) e l'istanza jolly 4194303 per il dispositivo |
| ReadPropertyMultiple | sì, anche `all`, `required`, `optional`; un oggetto sconosciuto dà errore sulla singola proprietà |
| WriteProperty | `present-value` degli oggetti scrivibili, con priorità 1–16 (predefinita 16) e rilascio (NULL) |
| SubscribeCOV | sì, notifiche **confermate e non confermate**, durata (massimo 24 h), cancellazione; la notifica iniziale subito dopo la conferma |
| Segmentazione | no: un client legge l'`object-list` elemento per elemento (il client di OpenEdge lo fa da sé) |

Oggetto **Device** con le proprietà richieste (`system-status`,
`vendor-name`, `protocol-revision` 14, `protocol-services-supported`,
`protocol-object-types-supported`, `object-list`,
`max-apdu-length-accepted` 1476, `segmentation-supported` none,
`apdu-timeout`, `database-revision`, `property-list`, …). Ogni punto ha
`present-value`, `status-flags` (fault quando il valore della piattaforma non
è buono, overridden quando un comando BACnet lo tiene), `reliability`,
`event-state`, `out-of-service`, `units` e `cov-increment` per gli analogici,
`polarity` e testi per i binari, `number-of-states` e `state-text` per i
multistato, `priority-array` e `relinquish-default` per gli scrivibili.

**Array delle priorità, semplificato.** Il dispositivo tiene in memoria le 16
priorità di ogni punto scrivibile. Il `present-value` è il comando a priorità
più alta presente; senza comandi è il valore della piattaforma. Una scrittura
che cambia il valore in vigore viene eseguita sulla piattaforma (e se la
piattaforma la rifiuta — un interblocco, per esempio — il client riceve
`write-access-denied` e lo slot non viene tenuto; se il dispositivo
dell'impianto non conferma in tempo riceve `communication / timeout`, perché
il valore può essere stato scritto lo stesso); una scrittura a priorità
più bassa di quella in vigore viene solo memorizzata. Rilasciando l'ultimo
comando **non si scrive nulla**: il punto resta dove la piattaforma l'ha
lasciato e il `present-value` torna a seguirla. Le priorità **non
sopravvivono** a un riavvio del servizio né a una modifica della
configurazione dell'organizzazione (che riavvia il dispositivo).

**Limiti.** Nessuna BBMD né registrazione come foreign device: la scoperta per
broadcast funziona sulla stessa sottorete. Il broadcast **non attraversa** il
bridge di Docker: per la scoperta per broadcast si esegue il servizio con
`network_mode: host`; altrimenti il BMS indirizza il dispositivo direttamente
(Who-Is diretto, binding statico all'indirizzo e porta pubblicati). Nessun
allarme intrinseco né `EventNotification` (gli allarmi restano in OpenEdge,
[ALARMS.md](ALARMS.md)), nessun trend log, nessun oggetto calendario o
schedule, nessun `WritePropertyMultiple`, nessun BACnet/SC.

## OPC UA: l'endpoint

- **Sicurezza**: l'endpoint offre **Basic256Sha256 Sign & Encrypt**. Sono
  accettati anche canali Aes128_Sha256_RsaOaep e Aes256_Sha256_RsaPss; sono
  rifiutati Sign senza cifratura, Basic128Rsa15 e Basic256 (SHA-1). Un
  endpoint **None** si aggiunge solo con l'opzione *solo laboratorio*.
- **Utenti**: nome e password **dell'endpoint**, separati dagli utenti di
  OpenEdge (non aprono l'interfaccia web; nessun conflitto con l'MFA), password
  di almeno 12 caratteri in bcrypt, ciascuno *sola lettura* o *può scrivere*.
  La password arriva cifrata con la chiave del server e il nonce della
  sessione. Cinque tentativi falliti per utente (o venti da un indirizzo) in
  15 minuti bloccano l'accesso per il resto della finestra. Accesso anonimo
  in sola lettura solo se abilitato.
- **Certificati**: il certificato del server viene creato al primo avvio
  (RSA 2048, dieci anni, con i nomi host configurati o
  `PROTOCOL_SERVER_HOSTNAME`), conservato come quelli dei client OPC UA dei
  gateway (chiave cifrata con `ENCRYPTION_KEY`), scaricabile in PEM e
  rigenerabile. Il certificato di un client sconosciuto viene **rifiutato** e
  compare nella lista in attesa: un amministratore lo dichiara attendibile o
  rifiutato (`opcua_server_client_certs`).
- **Spazio degli indirizzi**: `Objects › OpenEdge › sito › area › linea ›
  macchina › misura`, NodeId stringa stabili (`ns=1;s=OpenEdge/…`), variabili
  del tipo del tag (`Boolean`, `Int16`, `UInt16`, `Int32`, `UInt32`, `Int64`,
  `UInt64`, `Double`, `String`; `Double` se il tag ha una conversione; i
  contatori a 64 bit con tutte le cifre) con **valore, qualità**
  (`Good`, `Uncertain_LastUsableValue`, `Bad_NoCommunication`,
  `Bad_WaitingForInitialData`) e **timestamp di origine** (quello della
  misura), `AccessLevel` CurrentRead, più CurrentWrite se il punto è
  scrivibile e le scritture sono permesse.
- **Sottoscrizioni** e monitored item: sì; il servizio notifica i cambiamenti
  letti da Redis una volta al secondo. Se Redis non risponde per più di 10
  secondi i valori diventano `Bad_NoCommunication` (in BACnet, `fault`): un
  valore che la piattaforma non può più confermare non resta buono.
- **Write**: solo l'attributo `Value`, solo per utenti che possono scrivere,
  solo su variabili scrivibili; il valore va alla piattaforma (vedi sopra) e
  nulla viene memorizzato nel nodo: quello che si rilegge è il valore della
  piattaforma. Una scrittura rifiutata dà `Bad_UserAccessDenied`, una che il
  dispositivo non conferma in tempo `Bad_Timeout`.
- **Non supportati**: HistoryRead (lo storico resta nell'API e in i3X), Call,
  AddNodes/DeleteNodes, Query, TransferSubscriptions, RegisterServer, utenti
  con certificato X.509.

### La libreria, e cosa le abbiamo aggiunto

Il protocollo è il server di **gopcua** (`github.com/gopcua/opcua/server`,
v0.9.4, già in `go.mod` per il driver): niente dipendenze nuove, CGO o
binding C. Quella versione però lascia aperte scelte che un server esposto a
una rete d'impianto deve fare: non controlla utente e password, accetta un
canale con qualsiasi sicurezza il client chieda (None compreso) anche se non
pubblicizzata, non lega una sessione al canale che l'ha creata (e il token di
autenticazione viene da `math/rand`), scrive nel nodo qualunque valore e
permette AddNodes/DeleteNodes. Per questo
[`internal/opcuaserver/guard.go`](../../internal/opcuaserver/guard.go)
registra un gestore davanti a **ogni** servizio: rifiuta le richieste che non
arrivano sul canale che ha creato la sessione, prima di un ActivateSession
accettato, su un canale con sicurezza non ammessa, da un client con
certificato non attendibile; verifica che il certificato della sessione sia
quello del canale (così la firma di ActivateSession prova il possesso della
chiave); decifra e verifica la password; limita sessioni (20) e richieste per
sessione (100/s); lega le sottoscrizioni alla sessione che le ha create;
implementa Write sulla piattaforma. I servizi di sessione, attributi e
navigazione della libreria vengono chiamati dietro questi controlli: tengono
il server in un campo non esportato, che il guard imposta con `reflect`/`unsafe`
— l'unico punto fragile, coperto da un test che fallisce (e da un controllo
all'avvio che rifiuta di servire) se un aggiornamento di gopcua lo cambia.

Alternative valutate: open62541 (C, CGO, un binario in più da mantenere e
mettere in sicurezza), un server OPC UA scritto da zero sullo stack
`uasc`/`uacp` di gopcua (molto più codice per lo stesso risultato), un fork
della libreria (5800 righe da mantenere). La scelta fatta è la meno rischiosa:
la crittografia, la codifica e le sottoscrizioni restano quelle collaudate
dal driver, e il codice nostro è solo la politica.

## Alta affidabilità

Con una coppia attivo/riserva ([HIGH_AVAILABILITY.md](../deploy/HIGH_AVAILABILITY.md))
**solo il server attivo serve** (`internal/cluster`, ruolo osservato ogni 15
secondi): due dispositivi con la stessa istanza sulla stessa rete BACnet, o
due endpoint che rispondono per lo stesso impianto, confonderebbero ogni
client. Il servizio sulla riserva ferma i suoi server e non pubblica stato;
al passaggio li avvia con la stessa configurazione (le priorità BACnet in
memoria ripartono vuote, i client OPC UA si riconnettono).

## Sicurezza: la superficie d'attacco

- **BACnet/IP non ha autenticazione né cifratura.** Chiunque raggiunga la
  porta UDP legge tutti i punti esposti e, se le scritture sono permesse,
  comanda quelli scrivibili. Esporlo **solo su una rete OT segregata**
  (VLAN BMS, zona e condotto IEC 62443 dedicati,
  [OT_ASSETS.md](OT_ASSETS.md)), mai su internet né sulla rete d'ufficio;
  dove serve un trasporto sicuro, BACnet/SC tramite un router BACnet/SC
  esterno (OpenEdge non lo implementa). Il monitoraggio passivo
  ([OT_IDS.md](OT_IDS.md)) vede le scritture BACnet inattese.
- **Protezioni del dispositivo**: limite di richieste per indirizzo IP (50/s,
  raffiche fino a 100; oltre, `Abort out-of-resources`), al massimo 1000
  sottoscrizioni COV, scritture solo su `present-value` di punti scrivibili,
  e su quelli passano comunque interblocchi, scalatura e audit. Su UDP
  l'indirizzo del mittente si può falsificare: una sottoscrizione COV fatta a
  nome di un altro indirizzo gli manda le notifiche. È un limite del
  protocollo, contenuto dal tetto alle sottoscrizioni e dalla segregazione
  della rete.
- **L'endpoint interno** `/api/protocol-servers/internal/write` sta sotto
  `/api` come le altre API, quindi dietro il proxy è raggiungibile: lo
  protegge solo il token (confronto a tempo costante, limite di richieste),
  e anche con il token core-api esegue soltanto scritture che la
  configurazione dell'organizzazione permette.
- **OPC UA**: cifratura obbligatoria, utenti propri, lista dei certificati
  attendibili, blocco dei tentativi, limiti di sessioni e richieste (vedi
  sopra). Non abilitare None o l'accesso anonimo fuori dal laboratorio.
- **Il token** `PROTOCOL_SERVER_TOKEN` (almeno 32 caratteri) è l'unica
  credenziale del servizio verso core-api; l'endpoint interno lo confronta in
  tempo costante e risponde 503 se non è configurato. Il servizio non ha
  l'accesso degli utenti: può solo chiedere scritture che core-api ricontrolla.
- **Audit**: accensione, scritture permesse, punti, utenti e certificati
  (`protocol_servers.*`), e ogni scrittura riuscita o rifiutata (`tag.write`,
  sorgente `bacnet-server:org-N` / `opcua-server:org-N`).

## API

| Metodo | Percorso | Chi |
|---|---|---|
| GET | `/api/protocol-servers/settings` | utenti dell'organizzazione |
| PUT | `/api/protocol-servers/settings` | amministratore |
| GET | `/api/protocol-servers/status` | utenti dell'organizzazione |
| GET | `/api/protocol-servers/points` | utenti dell'organizzazione |
| POST | `/api/protocol-servers/points/generate` | utenti dell'organizzazione (solo proposta) |
| PUT | `/api/protocol-servers/points` | amministratore |
| POST | `/api/protocol-servers/points/delete` | amministratore |
| GET/POST | `/api/protocol-servers/users` | amministratore |
| DELETE | `/api/protocol-servers/users/:userId` | amministratore |
| GET | `/api/protocol-servers/certificates` | amministratore |
| PUT/DELETE | `/api/protocol-servers/certificates/:thumbprint` | amministratore |
| DELETE | `/api/protocol-servers/server-certificate` | amministratore |
| POST | `/api/protocol-servers/internal/write` | il servizio `protocol-server` (token) |

## CLI e MCP

```bash
openedge protocol-servers status     # se girano, client, sessioni, ultime richieste
openedge protocol-servers settings
openedge protocol-servers points
```

MCP, in sola lettura: `get_protocol_servers_status` (stato e impostazioni) e
`list_protocol_server_points`. Accendere i server, permettere le scritture,
utenti e certificati restano a un amministratore, dall'interfaccia.

## Prove

- `go test ./internal/bacnet -run TestServer`: andata e ritorno con il client
  BACnet di OpenEdge — Who-Is, object list, ReadProperty, RPM (anche `all`),
  scritture con priorità e rilascio, rifiuto della piattaforma, COV non
  confermate e confermate, limite di richieste.
- `go test ./internal/opcuaserver`: connessione Basic256Sha256 Sign & Encrypt
  con il client OPC UA di OpenEdge, navigazione, lettura con qualità e
  timestamp, scrittura, utente in sola lettura, password errata, certificato
  non attendibile, canale None rifiutato, blocco dei tentativi,
  sottoscrizione con notifica del cambiamento.
