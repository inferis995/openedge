# Redis

Legge e scrive i valori che un programma dell'impianto (un sistema di visione,
un gateway di terzi, uno script) tiene in un server Redis, o in uno che ne
parla il protocollo. Un gateway è un server.

## Prima, sul server

- Un utente con i permessi di lettura sulle chiavi dei tag, e di `SET` e
  `HSET` su quelle da comandare:
  `ACL SETUSER openedge on >password ~linea1:* +@read +@connection +set +hset`.
  Con Redis 5 o precedente c'è solo la password.
- **Redis non sa quando un valore è stato scritto.** Se il programma si ferma,
  la chiave resta lì e il suo ultimo valore sembra attuale. Conviene che il
  programma scriva chiavi che scadono (`SET linea1:temp 21.5 EX 30`): quando
  smette, la chiave sparisce e il tag non è più buono.

## Connessione

```json
{"host": "192.168.0.30", "username": "openedge", "password": "…", "db": 0}
```

| Campo | Predefinito | |
|---|---|---|
| `host` | — | indirizzo del server |
| `port` | 6379 | |
| `db` | 0 | il numero del database |
| `username` | l'utente `default` | utente dell'ACL, da Redis 6 |
| `password` | — | |
| `tls` | `false` | connessione cifrata |
| `tls_ca` | autorità pubbliche | certificato, in formato PEM, di chi ha firmato quello del server |
| `tls_cert`, `tls_private_key` | — | certificato e chiave del driver, in formato PEM, se il server li chiede |
| `tls_insecure` | `false` | non controlla il certificato del server |

`backup`, `simulation` e `stale_after_s` valgono come per ogni driver
([README.md](README.md)).

## Indirizzi

| Indirizzo | |
|---|---|
| `linea1:forno:temp` | la chiave, che contiene una stringa |
| `linea1:forno#temp` | il campo `temp` dell'hash `linea1:forno` |
| `lotto\#7` | la chiave `lotto#7`: `\` toglie il significato a `#` e a `\` |

Redis tiene tutto come testo: il tipo del tag dice come leggerlo. Un `BOOL` si
legge da `1`/`0`, `true`/`false`, `on`/`off`, `yes`/`no`; un testo che non è un
numero in un tag numerico è `config_error`, non zero.

## Letture

I tag con lo stesso tempo di lettura si leggono insieme (`MGET` per le chiavi,
`HMGET` per gli hash), in un solo scambio con il server. Una chiave o un campo
che non c'è è `no_data`, con l'ultimo valore che aveva; una chiave che l'utente
non può leggere è `device_error`. Gli altri tag si leggono lo stesso.

Una chiave che contiene un hash o una lista, indicata senza `#campo`, risulta
come una chiave che non c'è.

## Scritture

Si scrivono stringhe e campi di hash, e il valore si rilegge. I `BOOL` si
scrivono `1` e `0`. Una chiave che non c'è viene creata; una che scade
conserva la sua scadenza; una che contiene altro (una lista) non si tocca e la
scrittura è rifiutata. Le stringhe si scrivono da Redis 6.2, i campi con ogni
versione.

## Limiti

- Redis Cluster non è supportato: il gateway segnala l'errore del server
  (`MOVED`, `CROSSSLOT`). Con Sentinel si indica l'indirizzo del server, e quello di riserva
  in `backup`.
- Liste, insiemi, stream e canali pub/sub non si leggono.
- L'ora di un valore è quella in cui è stato letto.

## Verificato con

Redis 7.0, vero e non simulato, nei test: valori di ogni tipo, chiavi assenti
e di altro tipo, cadute, un server bloccato, TLS con certificato del client,
utenti con permessi parziali, 5000 chiavi. Valkey, KeyDB, Dragonfly e le
versioni precedenti di Redis non sono stati provati.
