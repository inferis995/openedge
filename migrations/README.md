# Due percorsi di migrazione, e quale serve

> **In una riga:** i file `.sql` qui sono lo **schema di base di un database
> nuovo**. Ogni modifica allo schema, per database nuovi e vecchi, va in
> `runAutoMigrations()` in `internal/db/db.go`. Non aggiungere file qui e non
> cancellarli.

| | `migrations/*.sql` (questa cartella) | `runAutoMigrations()` in `internal/db/db.go` |
|---|---|---|
| Che cos'è | Il seed: le dieci tabelle radice e i primi indici | Il sistema di migrazione |
| Quando viene eseguito | Una volta, quando Postgres inizializza una cartella dati **vuota** | A ogni avvio di core-api (e degli altri servizi che si collegano) |
| Arriva alle installazioni esistenti | **Mai** | Sempre |
| Chi altro lo legge | L'installer edge incorpora questi file (`embed.go`); i test di collaudo li caricano tramite `test/acceptance/plain_schema.py` | |
| Da usare per una modifica | No | Sì, in modo idempotente (`IF NOT EXISTS`) |

Questa cartella **non** è il sistema di migrazione. È montata su
`/docker-entrypoint-initdb.d`, il che significa che Postgres esegue questi file
**esattamente una volta, quando inizializza una cartella dati vuota**, e mai
più. Un file aggiunto qui oggi verrà eseguito sulle installazioni create domani
e su nessuna di quelle esistenti, mai.

Il sistema di migrazione è `runAutoMigrations()` in `internal/db/db.go`. Viene
eseguito a ogni avvio di ogni servizio, ed è ciò che raggiunge le installazioni
già esistenti.

## Quale usare

**Per aggiungere o modificare qualsiasi cosa: `runAutoMigrations()`.** Non ci
sono eccezioni che valgano il rischio. Aggiungere invece un file `.sql` qui
produce una modifica che funziona perfettamente sul proprio portatile, dove il
volume viene ricreato di continuo, e non compare mai su nessuna macchina di un
cliente.

Questa cartella resta perché le dieci tabelle alla radice dello schema
(`organizations`, `sites`, `areas`, `gateways`, `tags`, `users`,
`global_settings`, `access_logs`, `user_sites`, `user_areas`) sono dichiarate
solo in `20250308_schema.sql`. Togliere il mount lascerebbe un'installazione
nuova senza alcuno schema. Questi file vanno trattati come il seed di un
database nuovo, non come un changelog.

## La trappola che ci è già costata cara

`20250308_schema.sql` un tempo terminava con:

```sql
SELECT add_retention_policy('tag_history', INTERVAL '90 days', if_not_exists => TRUE);
```

L'applicazione imposta `historian_retention_days = 365`, lo mostra nella UI e
ci fa girare un worker. Ma initdb avviene prima che core-api sia mai partito,
quindi la politica a 90 giorni veniva installata per prima, e `if_not_exists`
rendeva nullo ogni tentativo successivo di correggerla.

Il database eliminava i chunk a 90 giorni mentre ogni schermata rivolta
all'operatore diceva un anno. Ciò che lo rendeva invisibile, e non soltanto
sbagliato: il `DELETE` del worker a 365 giorni non trovava poi nulla da
cancellare, ed è esattamente il risultato vuoto che restituisce anche una
tabella con l'età giusta.

La lezione vale per qualsiasi cosa configurabile. Se un valore può essere
cambiato da un operatore, non può essere congelato in un file che viene
eseguito una sola volta alla creazione del database. Va messo dove il codice
che legge l'impostazione può riapplicarlo: per la conservazione è
`db.EnsureRetentionPolicies`, chiamato a ogni avvio di core-api.

## Scrivere una migrazione

`runAutoMigrations()` riceve un `Execer` (`internal/db/migrator.go`), non il
pool: tutte le istruzioni passano da una connessione dedicata, con un lock
consultivo (una sola istanza migra alla volta), senza `statement_timeout` e con
un `lock_timeout` breve seguito da nuovi tentativi. Conseguenze pratiche:

- **Un'istruzione fallita è registrata da sola**, in `schema_migrations` e in
  `/ready`: loggare l'errore va bene, fermarsi con un `return` no, perché
  toglie di mezzo tutto ciò che viene dopo.
- Se l'applicazione funziona anche senza quell'istruzione, passarla con
  `optional(db, "perché")`: diventa un avviso e non blocca la versione.
- Ciò che deve riuscire tutto insieme (una colonna e il suo riempimento, una
  tabella e i suoi dati iniziali) va in un'unica istruzione, o in `inTx`. Il
  riempimento che si ripete a ogni avvio non è una migrazione.
- `CREATE INDEX` su una tabella grande viene spostato da solo in background e
  costruito senza bloccare chi scrive: scriverlo normalmente, con
  `IF NOT EXISTS`.
- Un lavoro lungo sui dati (minuti) non va nelle migrazioni: `inBackground`,
  a lotti e riprendibile, come la sigillatura del log di audit
  (`internal/db/audit_seal.go`).
- `CREATE TABLE/INDEX IF NOT EXISTS` e `ADD COLUMN IF NOT EXISTS` di oggetti già
  presenti non vengono nemmeno inviati: chiederebbero comunque il blocco della
  tabella.

`test/upgrade/run.sh` (job CI `upgrade`) aggiorna il database della versione
precedente mentre un'altra sessione tiene i blocchi di un `pg_dump`, e fallisce
se anche una sola istruzione non riesce.

## Prima di aggiungere un file qui

Chiedersi cosa succede su una macchina già in funzione. Se la risposta è
"niente", la modifica va in `runAutoMigrations()`.
