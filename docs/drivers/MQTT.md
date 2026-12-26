# MQTT

Legge i topic su cui pubblicano i dispositivi e pubblica i comandi, con MQTT
3.1.1. Un gateway è un broker: quello dell'impianto, o quello della
piattaforma se i dispositivi pubblicano lì.

## Prima, sul broker

- Un utente per il gateway, che possa leggere i topic dei tag e pubblicare
  quelli dei comandi.
- I dispositivi devono pubblicare con QoS 1. Un messaggio con QoS 0 mandato
  mentre il collegamento è caduto è perso, qualunque cosa faccia il driver.
- Il broker tiene i messaggi per il driver quando non è collegato, fino a un
  limite: su Mosquitto `max_queued_messages`, 1000 se non è configurato. Con
  molti dispositivi va alzato.

## Connessione

```json
{"host": "192.168.0.20", "username": "openedge", "password": "…"}
```

| Campo | Predefinito | |
|---|---|---|
| `host` | il broker della piattaforma | indirizzo del broker |
| `port` | 1883, 8883 con `tls` | |
| `username`, `password` | — | |
| `client_id` | `openedge-mqtt-src-<gateway>` | il nome con cui il broker riconosce il driver e gli tiene i messaggi: non deve averlo nessun altro client |
| `tls` | `false` | connessione cifrata |
| `tls_ca` | autorità pubbliche | certificato, in formato PEM, di chi ha firmato quello del broker |
| `tls_cert`, `tls_private_key` | — | certificato e chiave del driver, in formato PEM, se il broker li chiede |
| `tls_insecure` | `false` | non controlla il certificato del broker |
| `time_path` | — | dove un messaggio JSON porta l'ora dei suoi valori |
| `quality_path` | — | dove un messaggio JSON dice se i suoi valori sono buoni |
| `quality_good` | `good` | quello che vuol dire «buono», per esempio `192` |
| `write_topic_suffix` | `/set` | che cosa si aggiunge al topic del tag per avere quello dei comandi; `""`: lo stesso topic |
| `write_retained` | `false` | il broker conserva l'ultimo comando per chi si collega dopo |
| `decoder_preset`, `decoder_script` | — | il decoder dei messaggi che non sono né un valore né JSON |

`backup`, `simulation` e `stale_after_s` valgono come per ogni driver ([README.md](README.md)).

## Indirizzi

L'indirizzo di un tag è un topic intero, senza `+` né `#`. Più tag possono
leggere lo stesso topic: si sottoscrive una volta sola. Se il messaggio è
JSON, il campo si sceglie con `json_path`:

| `json_path` | |
|---|---|
| (vuoto) | il messaggio è il valore, o un oggetto che lo ha in `value`, `v` o `val` |
| `temp` | il campo `temp` |
| `data.temp`, `$.data.temp` | un campo dentro un altro |
| `sensori[0].temp`, `sensori.0.temp` | il primo elemento di un array |
| `data\.temp` | un campo che si chiama `data.temp`: `\` toglie il significato a `.`, `[` e `\` |

Un numero può arrivare anche come testo (`"21.5"`). Un `BOOL` si legge da
`true`/`false`, `on`/`off`, `yes`/`no` e dai numeri; un'altra parola non è
«spento», è un errore. I contatori a 64 bit non perdono cifre.

## Letture

Ogni messaggio aggiorna tutti i tag del suo topic, ciascuno per conto suo. Un
campo che manca, un testo in un tag numerico, un numero che non sta nel tipo
rendono `config_error` solo il loro tag, e il messaggio dice quali campi ci
sono; `null` e un messaggio vuoto sono `device_error`. Un tag di cui non è
mai arrivato nulla resta in attesa: non diventa zero.

**Un dispositivo che tace** resta buono finché non si dice quanto silenzio è
troppo, con `stale_after_s` sul tag o sul gateway: un logger che trasmette
ogni 8 ore non è guasto dopo un minuto.

**Il messaggio che il broker conserva** (retained) arriva a ogni avvio del
driver, e può essere di ieri o dell'anno scorso. Si mostra come ultimo valore
noto, incerto (`stale`), e diventa buono con il primo messaggio nuovo; non è
una misura, e non ne aggiunge una allo storico a ogni riavvio. Se `time_path`
dice quando il valore è stato preso, vale quell'ora e il valore è buono.

**L'ora del dispositivo.** Con `time_path` ogni valore ha l'ora che c'è nel
messaggio: ISO 8601 (senza fuso è UTC), o i secondi, millisecondi,
microsecondi o nanosecondi dal 1970. Un valore più vecchio di quello attuale
va solo nello storico. Senza `time_path`, o se il campo manca, vale l'ora di
arrivo.

**La qualità del dispositivo.** Con `quality_path`, un valore che il
dispositivo non dichiara buono è `device_error` e sullo schermo resta l'ultimo
che lo era.

**Quando il collegamento cade** tutti i tag diventano `comm_failure`. Il
driver si ricollega da solo; se il broker gli ha tenuto la sessione, riceve i
messaggi mancati e gli altri valori tornano buoni, perché non si è perso
nulla. Se il broker l'ha dimenticata, ogni tag torna buono con il suo prossimo
messaggio. Anche dopo un riavvio del driver arrivano i messaggi mandati nel
frattempo. Se i messaggi arrivano
più in fretta di quanto si leggano, un topic perde i suoi più vecchi e mai
l'ultimo; il driver scrive nel log quanti.

## Decoder

I dispositivi che mandano dati binari, base64 o un formato loro si leggono con
una funzione JavaScript, scelta fra quelle pronte (`decoder_preset`) o scritta
nel gateway (`decoder_script`):

```js
function decode(msg) {
  // msg.text, msg.bytes, msg.topic
  return [{ts: 1774861200000, values: {livello: 4.2, batteria: 3.66}}];
}
```

Ogni elemento è un insieme di valori presi insieme, con la loro ora in `ts`;
senza `ts` vale l'ora di arrivo. Un logger che manda un giorno di letture in
un messaggio le ha tutte nello storico, ciascuna alla sua ora. Un tag prende
il valore che ha il nome nel suo `json_path`, o il suo alias se è vuoto. Un
messaggio senza il valore di un tag non dice nulla di quel tag: un dispositivo
può mandare messaggi di tipi diversi. Se non lo ha mai avuto nessuno il tag è
`no_data`, con i nomi che ci sono.

Una funzione che fallisce o dura più di mezzo secondo rende `device_error` i
tag del topic. La pagina del gateway permette di provarla su un messaggio: la
prova, e il controllo al salvataggio, girano in un processo a parte con al più
512 MB di memoria. Nel driver la memoria è quella del suo container.
`time_path` e `quality_path` non si usano insieme a un decoder.

## Scritture

Il valore si pubblica con QoS 1 su `<topic del tag><write_topic_suffix>`: da
solo (`21.5`, `true`), o in un oggetto JSON con il solo campo di `json_path`
(`{"data":{"temp":21.5}}`). L'elemento di un array non si può scrivere.

MQTT non ha una risposta del dispositivo: la scrittura risulta riuscita quando
il broker l'ha ricevuta, e se il dispositivo ha obbedito lo dice il suo
prossimo messaggio. Senza collegamento la scrittura è rifiutata, non messa in
coda.

## Limiti

- Un messaggio può avere 1 MiB.
- MQTT 5 e WebSocket non ci sono: i broker che li offrono accettano anche MQTT
  3.1.1 su TCP.
- Alcuni broker (Mosquitto con `acl_file`) accettano la richiesta di un topic
  che l'utente non può leggere e non mandano nulla: il tag resta in attesa,
  senza errore. Quelli che la rifiutano rendono il tag `device_error`.
- Togliendo un gateway, o cambiando `client_id`, sul vecchio broker resta la
  sessione con i suoi messaggi finché il broker non la fa scadere
  (`persistent_client_expiration` su Mosquitto).

## Verificato con

Mosquitto 2.0, vero e non simulato, nei test: valori di ogni tipo, messaggi
conservati, riavvii, cadute con e senza sessione, un broker bloccato, TLS con
certificato del client, permessi, 5000 topic con 10 000 tag. Il preset MiDo
con una trama ricevuta da un apparecchio in campo. Altri broker (EMQX, HiveMQ,
i servizi cloud) non sono stati provati.
