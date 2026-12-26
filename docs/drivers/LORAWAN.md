# LoRaWAN

I sensori LoRaWAN parlano con un network server, e il driver legge quello che
il network server pubblica sul suo broker MQTT: The Things Stack v3 (The
Things Network) e ChirpStack 4 o 3. Un gateway è un'applicazione del network
server, con tutti i suoi dispositivi.

## Prima, sul network server

- **Il codec.** È il network server a tradurre i byte del sensore in valori:
  «Payload formatter» su The Things Stack, scheda «Codec» del device profile
  su ChirpStack. Senza, arrivano solo i dati della radio.
- **The Things Stack.** Nell'applicazione, Integrations → MQTT → Generate new
  API key: la chiave è la password, il nome utente è quello scritto lì
  accanto (`mia-app@ttn`). Deve poter leggere il traffico
  dell'applicazione e, per comandare i dispositivi, scrivere i downlink.
- **ChirpStack.** L'ID dell'applicazione, che si copia dalla sua pagina (non il
  nome), e l'accesso al broker MQTT di ChirpStack: un utente, o il certificato
  che ChirpStack genera per l'applicazione (Integrations → MQTT). I messaggi
  devono essere in JSON, che è l'impostazione predefinita.
- **Batteria e margine**, su ChirpStack, arrivano solo se il device profile
  chiede lo stato al dispositivo almeno una volta al giorno.

## Connessione

```json
{"server_type": "ttn_v3", "host": "eu1.cloud.thethings.network", "tls": true,
 "application_id": "mia-app", "username": "mia-app@ttn", "password": "NNSXS.…"}
```

```json
{"server_type": "chirpstack", "host": "192.168.0.40",
 "application_id": "17c82e96-be03-4f38-aef3-f83d48582d97", "username": "openedge", "password": "…"}
```

| Campo | Predefinito | |
|---|---|---|
| `server_type` | `ttn_v3` | `ttn_v3` (The Things Stack) o `chirpstack` |
| `host` | — | il broker MQTT del network server |
| `port` | 1883, 8883 con `tls` | |
| `application_id` | — | l'ID dell'applicazione: un UUID su ChirpStack 4, un numero su ChirpStack 3 |
| `username`, `password` | — | |
| `tls` | `false` | connessione cifrata |
| `tls_ca` | autorità pubbliche | certificato, in formato PEM, di chi ha firmato quello del server |
| `tls_cert`, `tls_private_key` | — | certificato e chiave dell'applicazione, in formato PEM, se il server li chiede |
| `tls_insecure` | `false` | non controlla il certificato del server |

`backup`, `simulation` e `stale_after_s` valgono
come per ogni driver ([README.md](README.md)).

## Indirizzi

L'indirizzo è `dispositivo/campo`. Il dispositivo è il suo DevEUI o il suo
nome (l'ID su The Things Stack), senza distinguere le maiuscole. Il DevEUI non
cambia se qualcuno rinomina il dispositivo; il nome si legge meglio.

| Indirizzo | |
|---|---|
| `cella-1/temperature` | un campo del messaggio decodificato |
| `24e124136b502217/temperature` | lo stesso, per DevEUI |
| `cella-1/probe.t` | un campo dentro un altro |
| `cella-1/history[0].t` | il primo elemento di un array |
| `cella-1/temp\.1` | un campo che si chiama `temp.1`: `\` toglie il significato a `.`, `[` e `\` |
| `*/temperature` | di qualunque dispositivo: vale l'ultimo che ha parlato |

Con `@` davanti il campo è uno di quelli che ogni dispositivo ha, qualunque
cosa misuri:

| Campo | Tipo consigliato | |
|---|---|---|
| `@rssi`, `@snr` | `REAL` | il segnale (dBm, dB), del gateway radio che ha ricevuto meglio |
| `@gateways` | `INT` | quanti gateway radio hanno ricevuto il messaggio |
| `@f_cnt` | `UDINT` | il contatore dei messaggi del dispositivo |
| `@f_port` | `INT` | la porta del messaggio |
| `@battery` | `REAL` | la batteria, in percento |
| `@margin` | `INT` | il margine del segnale in dB, solo ChirpStack |
| `@payload` | `STRING` | i byte del messaggio, in esadecimale |

Un indirizzo che non è in questa forma, o un `@` con un tipo che non lo
contiene, viene rifiutato al salvataggio. Se il nome di un campo del codec è
sbagliato lo si sa al primo messaggio: il tag è `no_data`, con i campi che ci
sono.

## Dispositivi e tag

Un dispositivo compare nell'elenco del gateway al suo primo messaggio, con i
campi che ha mandato finora e il loro ultimo valore. Da lì si scelgono i campi
e se ne creano i tag tutti insieme (`GET /api/gateways/{id}/lorawan/devices`,
`POST …/lorawan/devices/import`, `import_lorawan_tags` nel server MCP). Quelli
che un tag ce l'hanno già si saltano.

## Letture

**L'ora** di un valore è quella in cui il network server ha ricevuto il
messaggio, non quella in cui il driver l'ha letto. Un messaggio arrivato in
ritardo, più vecchio del valore attuale, va solo nello storico.

**Un messaggio ricevuto da più gateway radio** conta una volta. Lo stesso
messaggio consegnato di nuovo (stesso dispositivo, stesso contatore, entro due
minuti) si riconosce e si ignora.

**Un campo che manca** in un messaggio lascia il tag com'è: molti dispositivi
mandano campi diversi su porte diverse. `null` è `device_error`; un testo in
un tag numerico e un indirizzo che indica un gruppo di campi sono
`config_error`. Se il network server non riesce a decodificare un messaggio, i
tag che si leggono da quella porta sono `device_error`: il dispositivo ha
misurato qualcosa, e non si sa che cosa. I contatori a 64 bit non perdono
cifre.

**Un messaggio di prova**, mandato dalla console di The Things Stack, dà
valori incerti (`simulated`).

**Un dispositivo che tace** resta buono finché non si dice quanto silenzio è
troppo. Conviene mettere `stale_after_s` sul gateway, o sul tag se i
dispositivi hanno ritmi diversi, a tre volte l'intervallo di trasmissione: un
messaggio perso ogni tanto è normale, tre di fila no. Un sensore che trasmette
ogni 10 minuti: 1800. Anche un join, uno stato o la conferma di un downlink
sono segni di vita.

**Quando cade il collegamento con il network server** tutti i tag diventano
`comm_failure` e il driver si ricollega da solo. Poi dipende dal server:

- il broker di ChirpStack tiene la sessione: arrivano i messaggi mancati,
  ciascuno con la sua ora, e gli altri valori tornano buoni dopo due secondi.
  Vale anche dopo un riavvio del driver;
- The Things Stack non la tiene, e i messaggi mandati nel frattempo sono
  persi. Dopo una caduta di meno di un minuto i valori tornano buoni subito;
  dopo una più lunga ogni tag torna buono con il prossimo messaggio del suo
  dispositivo.

## Downlink

I tag sono in sola lettura: i comandi di un dispositivo LoRaWAN sono byte, e
quali siano lo dice il suo manuale. Si mandano dalla pagina del gateway, con
`send_lorawan_downlink` nel server MCP, o con
`POST /api/gateways/{id}/lorawan/downlink`:

```json
{"device_id": "valvola-1", "f_port": 10, "payload_hex": "01FF", "confirmed": true}
```

`f_port` va da 1 a 223, il messaggio da 1 a 242 byte. `dev_eui` serve solo se
il dispositivo non è ancora nell'elenco. Il messaggio va in coda sul network
server, e la maggior parte dei dispositivi (classe A) lo riceve soltanto dopo
aver trasmesso: su un sensore che parla ogni ora può volerci un'ora. La
risposta dice che la richiesta è partita, non che il dispositivo l'ha
ricevuta. Se il network server non è collegato il downlink non si mette da
parte; questo, un rifiuto o una conferma mancata si leggono nel log del driver.

## Limiti

- Un'applicazione sbagliata, o un utente che non può leggerla, spesso non è un
  errore: il server accetta la richiesta e non manda nulla. Se il gateway è
  `online` e l'elenco dei dispositivi resta vuoto, è da guardare lì.
- Su ChirpStack due dispositivi della stessa applicazione possono avere lo
  stesso nome: nell'elenco diventano uno solo, e un tag che usa quel nome li
  legge entrambi. Con il DevEUI si distinguono.
- Mosquitto tiene 1000 messaggi per un client che non è collegato, se non gli
  si dice altrimenti (`max_queued_messages`).
- Cambiando nome o applicazione al gateway, o togliendolo, la vecchia sessione
  resta sul broker con i suoi messaggi finché il broker non la fa scadere
  (`persistent_client_expiration` su Mosquitto).
- Non si leggono altri network server, né The Things Stack v2.

## Verificato con

Mosquitto 2.0 vero, con utente, TLS e certificato del client, usato come lo usa
ChirpStack: valori, cadute con e senza sessione, messaggi in ritardo e
ripetuti, downlink. I messaggi dei test sono stati scritti dal codice stesso
di ChirpStack 4.20 e 3.12 e di The Things Stack 3.37. Il servizio MQTT di The
Things Stack 3.37, eseguito dal suo codice sorgente con dispositivi simulati:
accesso, valori, downlink, cadute. Un'installazione completa di un network
server e un sensore radio vero non sono ancora stati provati.
