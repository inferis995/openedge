# OPC UA

Un server OPC UA: quello integrato in un controllore (S7-1500, Beckhoff,
B&R, Omron…), quello di uno SCADA, o un convertitore davanti ad altri
dispositivi. Un gateway è un server.

## Prima, sul server

1. Attivare il server OPC UA e annotarne l'indirizzo, per esempio
   `opc.tcp://192.168.1.10:4840`. Su molti controllori è spento e richiede una
   licenza; in TIA Portal è in Proprietà della CPU → OPC UA → Server.
2. Rendere visibili le variabili da leggere, e scrivibili quelle da comandare:
   nei controllori è un attributo della variabile o del blocco dati.
3. Scegliere come si entra: anonimo, oppure un utente con la sua password.
4. Con una connessione firmata o cifrata, far accettare al server il
   certificato del gateway. Si scarica dalla finestra del gateway («Scarica
   certificato»); quasi tutti i server lo mettono anche fra i rifiutati al
   primo tentativo, da dove si sposta fra i fidati.

## Connessione

```json
{"endpoint": "opc.tcp://192.168.1.10:4840", "security_mode": "SignAndEncrypt",
 "auth_mode": "Username", "username": "openedge", "password": "…"}
```

| Campo | Predefinito | |
|---|---|---|
| `endpoint` | — | l'indirizzo del server; senza porta vale 4840 |
| `mode` | `subscribe` | `subscribe`: il server dice quando un valore cambia. `poll`: i valori si leggono al ritmo dei tag |
| `security_mode` | `None` | `None`, `Sign`, `SignAndEncrypt`, `Auto` (la più sicura che il server offre) |
| `security_policy` | `Auto` | `Basic256Sha256`, `Aes128_Sha256_RsaOaep`, `Aes256_Sha256_RsaPss`; `Basic256` e `Basic128Rsa15` per i server vecchi. `Auto`: la più sicura con quel modo |
| `auth_mode` | `Anonymous` | `Anonymous`, `Username`, `Certificate` |
| `username`, `password` | | con `Username` |
| `tls_cert`, `tls_private_key` | il certificato del gateway | un certificato client proprio e la sua chiave RSA, in formato PEM; la chiave si salva cifrata |
| `server_thumbprint` | il primo visto | impronta SHA-1 del certificato del server, 40 cifre esadecimali |
| `timeout_ms` | 5000 | quanto si aspetta una risposta |

Con una connessione firmata o cifrata il gateway si fida del primo certificato
che il server presenta, oppure solo di quello in `server_thumbprint`. Se il
server cambia certificato la connessione si ferma finché non si preme «Azzera
la fiducia».

«Prova connessione» apre una sessione vera, con la stessa sicurezza e lo stesso
utente del driver.

`backup`, `simulation` e `stale_after_s` valgono come per ogni driver
([README.md](README.md)). Di due server ridondati con una connessione firmata o
cifrata va indicata l'impronta di ciascuno, perché hanno certificati diversi:

```json
{"endpoint": "opc.tcp://192.168.1.10:4840", "security_mode": "SignAndEncrypt", "server_thumbprint": "8CFB…",
 "backup": {"endpoint": "opc.tcp://192.168.1.11:4840", "server_thumbprint": "41D0…"}}
```

## Indirizzi

L'indirizzo di un tag è il NodeId, come lo mostrano «Sfoglia server» e gli
altri client OPC UA:

| Indirizzo | |
|---|---|
| `ns=2;s=Linea1.Velocita` | un nodo con un nome, nel namespace numero 2 |
| `ns=4;i=1042` | un nodo con un numero |
| `ns=1;g=09087e75-8e5e-499b-954f-f2a9603db28a`, `ns=1;b=aGVsbG8=` | GUID, identificativo in base64 |
| `nsu=http://fornitore.com/plc;s=Linea1.Velocita` | il namespace con il suo nome |
| `ns=3;s="DB1"."Livelli"[2]` | un elemento di un array, contando da 0 |
| `i=2259` | lo stato del server: 0 quando è in funzione |

Il numero di un namespace può cambiare quando si modifica il server; il nome
no. Con `nsu=` i tag continuano a trovare i loro nodi.

`[2]` è prima il nome di un nodo, se il server ne ha uno scritto così
(l'S7-1500 dà un nodo a ogni elemento), altrimenti l'elemento dell'array.

## Letture

Il driver crea una subscription per ogni tempo di lettura: il server guarda i
nodi a quel ritmo e manda soltanto i cambiamenti. Fra due invii conta l'ultimo
valore. I nodi che il server non accetta di sorvegliare, o tutti se non offre
subscription, si leggono insieme a quel ritmo; dopo un minuto si riprova. Le
richieste sono grandi quanto il server dichiara di accettare, e si
rimpiccioliscono se poi ne accetta meno.

Si leggono Boolean, tutti i tipi numerici, String, LocalizedText (il testo),
DateTime (`2026-01-31T08:30:00Z`), Guid, ByteString (in esadecimale), NodeId e
le enumerazioni (il numero). Una struttura o un array intero non sono un
valore: il tag è `config_error`, e il messaggio dice che cosa scrivere.

Lo stato che il server dà a un valore diventa la sua qualità, e il nome del
codice è nella diagnostica quando il valore è cattivo:

| Codice | Qualità | `qr` |
|---|---|---|
| `Good…` | buona | |
| `Uncertain…` | incerta | per esempio `comm_failure` per `UncertainLastUsableValue`, `out_of_range` per `UncertainEngineeringUnitsExceeded` |
| `BadNoCommunication`, `BadNotConnected` | cattiva | `comm_failure` |
| `BadSensorFailure` | cattiva | `sensor_failure` |
| `BadWaitingForInitialData` | cattiva | `no_data` |
| `BadNodeIdUnknown`, `BadIndexRangeNoData` | cattiva | `config_error` |
| gli altri `Bad…` | cattiva | `device_error` |

Un nodo sbagliato non disturba gli altri; si riprova ogni minuto, quindi un
nodo aggiunto dopo sul server viene trovato da solo. L'ora che il server
attribuisce al valore (`SourceTimestamp`) va in `sts`.

Se la connessione cade tutti i tag diventano `comm_failure`. Al ritorno le
subscription si rifanno e tutti i valori si rileggono subito, anche quelli
lenti. Una connessione muta si scopre entro due volte `timeout_ms`; una
subscription che il server ha dimenticato entro poche volte lo stesso tempo,
e intanto i tag tornano a essere letti.

## Scritture

Il valore si scrive nel tipo che il nodo ha sul server, qualunque sia quello
del tag; se non ci sta (300 in un Byte, 1,5 in un Int32) la scrittura viene
rifiutata prima di partire. Si scrivono i tipi che si leggono, tranne NodeId,
e un solo elemento di un array se il server lo permette.

Dopo ogni scrittura il valore si rilegge, per meno di un secondo se il server
lo passa a un altro dispositivo. Se il nodo tiene un altro valore la scrittura
risulta non riuscita, con il valore che c'è. Un rifiuto del server torna con
il nome del suo codice: `BadNotWritable`, `BadUserAccessDenied`.

## Limiti

- Non si leggono strutture e array a più dimensioni: servono i nodi dei loro
  membri, se il server li espone.
- Un array con più di 65535 elementi non si legge, nemmeno un elemento alla
  volta se il server manda comunque l'array intero.
- Allarmi ed eventi (Alarms & Conditions), storico (HDA) e metodi del server
  non sono usati.
- I server che richiamano il client (Reverse Connect) e la modalità PubSub non
  sono supportati.

## Verificato con

asyncua (Python), implementazione indipendente del protocollo: tutti i tipi,
subscription e lettura ciclica, codici di stato, limiti del server, le tre
policy di sicurezza correnti, rinnovo del canale, server spento e riacceso,
cavo tagliato. In più il server della libreria gopcua, la stessa che usa il
driver. `Basic256`, `Basic128Rsa15` e l'accesso con certificato non sono
coperti dai test, e un controllore vero non è ancora stato provato: prima
dell'uso in impianto conviene leggere e scrivere un nodo di prova.
