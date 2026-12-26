# Pacchetto Compliance: audit trail, firme elettroniche, conservazione, HACCP

Il pacchetto Compliance (`compliance` in
[MODULES.md](../reference/MODULES.md)) fornisce a uno stabilimento regolato —
farmaceutico, cosmetico, alimentare — ciò che 21 CFR Part 11, EU GMP Annex
11 e un piano HACCP chiedono al sistema che conserva i suoi record. I suoi
tre moduli sono attivi per ogni organizzazione; un amministratore globale li
spegne per organizzazione (Organizzazioni → Moduli).

| Modulo | Cosa |
|---|---|
| `data_integrity` | l'audit trail concatenato tramite hash per organizzazione e la sua verifica, ancore firmate conservate fuori dal database, politiche di conservazione con blocco legale e archivi firmati, prove di integrità dello storico salvato, il pacchetto di convalida IQ/OQ |
| `esignature` (richiede `data_integrity`) | firme elettroniche sulle azioni scelte da un'organizzazione, la politica degli account (password, sessioni, account condivisi), la revisione periodica degli accessi |
| `haccp` | punti critici di controllo su tag o letti a mano, registrazioni di monitoraggio, deviazioni come allarmi ISA-18.2 con un'azione correttiva obbligatoria, verifiche, il registro HACCP |

> **Cosa non è.** OpenEdge fornisce controlli tecnici che aiutano un cliente
> a soddisfare queste normative. Non rende un sistema conforme o convalidato:
> questo spetta alla convalida, alle procedure, alla formazione e ai record
> del cliente (vedi
> [Cosa resta a carico del cliente](#cosa-resta-a-carico-del-cliente)). Il
> pacchetto di convalida è un modello, non una certificazione.

Codice: [`internal/compliance`](../../internal/compliance) (`chain`,
`esign`, `retention`, `haccp`, `validation`, `signer`), tabelle e trigger in
[`internal/db/compliance.go`](../../internal/db/compliance.go), handler in
`internal/handlers/compliance.go` e `haccp.go`, route e job in
`services/core-api/compliance.go`, UI sotto **Compliance** nel menu.

## L'audit trail

`audit_logs` è l'unico audit trail della piattaforma. Registra:

- accessi, accessi falliti (con il motivo), uscite, passaggi MFA,
  riautenticazioni per una firma;
- **ogni modifica eseguita tramite l'API da un utente autenticato** —
  utenti e permessi, tag, allarmi, ricette, moduli, impostazioni, tutto ciò
  che è un POST, PUT, PATCH o DELETE — identificata dalla sua route
  (`users.permissions.update`, `tags.update`), con i parametri della route,
  mai il corpo (un corpo può contenere una password); gli handler che sanno
  di più scrivono invece un proprio record (`tag.write`, `recipe.load`,
  `alarm.ack`, `alarm.shelve`, `alarm.close`…);
- **ogni export e download** (un GET di una route che esporta: storico,
  report, CSV, archivi, il pacchetto di convalida);
- scritture e comandi da ogni percorso (API, i3X, MQTT, regole, il
  namespace, Sparkplug, i comandi propri dei driver), compresi quelli
  rifiutati;
- firme elettroniche (`esign.sign`), generazione di report
  (`report.generate`, con lo SHA-256 di ogni file), esecuzioni della
  conservazione, verifiche della catena, letture HACCP, azioni correttive e
  verifiche.

Ogni record porta l'organizzazione a cui appartiene (`org_id`: quella della
richiesta, o per un record scritto senza di essa l'`org_id` dei dettagli,
l'organizzazione dell'utente, una fonte nominata `…:org-N`, il gateway di un
driver). I record senza organizzazione (l'accesso di un amministratore
globale) formano la catena della piattaforma, organizzazione 0.

### La catena di hash

Ogni organizzazione ha la propria catena. Quando una riga viene scritta, un
trigger `BEFORE INSERT` — il database stesso, chiunque scriva: l'API, un
`INSERT` proprio di un driver, un server di una versione precedente durante
un aggiornamento — prende la testa della catena sotto un lock di riga, e
marca la riga con:

- `chain_seq`: il numero di sequenza successivo dell'organizzazione (1, 2,
  3…);
- `prev_hash`: l'hash del record precedente (64 zeri per il primo);
- `hash`: `sha256(prev_hash || canonical record)`.

Il record canonico è un elenco di righe `name=length:value` (`name=-` per un
NULL), con la lunghezza in byte, così nessun valore può essere costruito per
sembrare un confine di campo:

```
openedge-audit-v1
org=1:2
seq=2:17
id=3:942
time=26:2026-12-07T10:00:00.123456
user_id=1:4
username=5:alice
action=9:tag.write
ip=8:10.0.0.1
user_agent=11:Mozilla/5.0
success=4:true
pre_existing=5:false
details=26:{"value": 42, "tag_id": 7}
```

`time` è il timestamp salvato, `details` il JSON così come PostgreSQL stampa
un `jsonb`. La forma è scritta una volta in SQL (`audit_canonical()`) e una
volta in Go (`chain.Canonical`); un test verifica che producano gli stessi
byte per ogni record salvato.

### Protezioni

- `UPDATE`, `DELETE` e `TRUNCATE` su `audit_logs` sono rifiutati da trigger
  (`audit_logs is append-only`, SQLSTATE 42501). Lo stesso vale per le
  modifiche a `esign_signatures`, `haccp_records`,
  `haccp_corrective_actions`, `haccp_verifications` e `audit_anchors`.
- La chiave esterna che riscriveva `user_id` a NULL quando un utente veniva
  cancellato non c'è più: un record mantiene l'id di chi ha agito.
- Quando il ruolo di database del server non è un superuser, all'avvio
  rinuncia anche a `UPDATE` e `TRUNCATE` su `audit_logs`. Il deployment
  raccomandato va oltre — l'applicazione non dovrebbe essere proprietaria
  delle sue tabelle: [Il server con un ruolo suo](#il-server-con-un-ruolo-suo).
- Un superuser o il proprietario della tabella può comunque disattivare un
  trigger. È a questo che servono la verifica e le ancore: a quel livello
  una modifica non viene impedita, viene **rilevata**.

### Il server con un ruolo suo

Il server lavora come `openedge_app`, che legge e scrive ma non può cambiare
una tabella né disattivarne i trigger; le migrazioni girano come il ruolo
proprietario delle tabelle.

1. Creare il ruolo, una volta, come proprietario. Non servono altri permessi:

   ```bash
   docker compose exec postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
   ```

   ```sql
   CREATE ROLE openedge_app LOGIN PASSWORD '…';
   ```

2. Scrivere la sua password nel `.env` (`OPENEDGE_APP_PASSWORD=…`) e dare i
   due ruoli ai servizi in `docker-compose.override.yml`, che gli
   aggiornamenti non toccano (dove i file di compose si passano con `-f`, va
   aggiunto anche questo):

   ```yaml
   services:
     core-api:
       environment: &ruoli
         DB_USER: openedge_app
         DB_PASSWORD: ${OPENEDGE_APP_PASSWORD}
         DB_MIGRATION_USER: ${POSTGRES_USER:-industrial_user}
         DB_MIGRATION_PASSWORD: ${POSTGRES_PASSWORD}
     driver-manager:
       environment: *ruoli
     engine-historian:
       environment: &server
         DB_USER: openedge_app
         DB_PASSWORD: ${OPENEDGE_APP_PASSWORD}
     # solo con il profilo "servers"
     # protocol-server:
     #   environment: *server
   ```

3. `docker compose up -d`, e controllare che `GET /ready` risponda 200.

`DB_MIGRATION_USER` si usa per le migrazioni e per la durata dello storico,
che PostgreSQL lascia cambiare solo al proprietario, e per i backup: il
salvataggio, il ripristino e la sua prova; per nient'altro. A ogni
avvio dà a `openedge_app` i permessi sulle tabelle su cui non ne ha ancora:
tutte la prima volta, quelle nuove dopo un aggiornamento. Sulle tabelle in sola
aggiunta (`audit_logs`, firme, registrazioni HACCP, ancore) non dà `UPDATE`. I
driver hanno un ruolo loro, con meno permessi ancora
([DEPLOYMENT.md](../deploy/DEPLOYMENT.md#che-cosa-può-fare-un-driver)).

Se manca, o se non riesce a entrare, il server prova con il proprio ruolo. Il
proprietario può avere già eseguito le migrazioni di questa versione da un
altro servizio: allora si parte. Altrimenti lo schema risulta *incompleto*
([DEPLOYMENT.md](../deploy/DEPLOYMENT.md#schema-del-database-e-migrazioni)) e
`/ready` dice che cosa manca:

| `/ready` | che cosa fare |
|---|---|
| `the role that owns the tables has not completed the migrations of …` | dare `DB_MIGRATION_USER` e `DB_MIGRATION_PASSWORD` al servizio, o correggerli: il log dice se la password è rifiutata |
| `the database role of this service has no access to part of the tables of …` | lo stesso, oppure ripetere i `GRANT` qui sotto |

La password del proprietario resta così nell'ambiente di core-api: la
separazione ferma una query, non chi è entrato nel server. Per non dargliela si
lascia `driver-manager` con il ruolo proprietario (nessuna riga
nell'override), che esegue le stesse migrazioni, si tolgono a core-api le due
righe `DB_MIGRATION_…` e i permessi si danno a mano, una volta, come
proprietario:

```sql
GRANT USAGE ON SCHEMA public TO openedge_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO openedge_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO openedge_app;
-- the tables a future version will create
ALTER DEFAULT PRIVILEGES IN SCHEMA public
       GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO openedge_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
       GRANT USAGE, SELECT ON SEQUENCES TO openedge_app;
REVOKE UPDATE, TRUNCATE ON audit_logs, esign_signatures, haccp_records,
       haccp_corrective_actions, haccp_verifications, audit_anchors FROM openedge_app;
```

In questo caso i driver usano il ruolo di `driver-manager`, e la durata dello
storico scelta nelle impostazioni non si applica: resta quella impostata prima.
`openedge_app` non può creare un database: il backup funziona, ma il ripristino
si fa con `scripts/restore.sh`, che lavora come proprietario, e la prova di
ripristino mensile va disattivata ([BACKUP.md](../deploy/BACKUP.md)); dopo il
ripristino i permessi si ridanno come sopra.

### Verifica

`POST /api/compliance/audit/verify` (UI: *Verifica la catena*, CLI
`openedge compliance verify`, MCP `verify_audit_chain`) percorre la catena
dell'organizzazione dal primo record alla testa e ricalcola ogni hash. La
risposta indica il **primo anello rotto**:

| `kind` | significa |
|---|---|
| `hash_mismatch` | il contenuto del record non dà più il suo hash: è stato modificato |
| `link_mismatch` | il suo `prev_hash` non è l'hash del record precedente: un record precedente è stato modificato e ri-hashato, o sostituito |
| `sequence_gap` | un numero di sequenza manca o è ripetuto: un record è stato rimosso |
| `head_mismatch` | la catena termina prima della testa registrata dal database: sono stati rimossi record in coda |
| `anchor_mismatch` | un'ancora firmata indica un hash che la catena non ha più |

Un job sul server attivo verifica ogni catena ogni
`OPENEDGE_AUDIT_VERIFY_HOURS` (6) ore. Una catena rotta viene registrata nel
log e scritta in `security_events` (`audit_chain_broken`, critical). Ogni
verifica viene conservata (`audit_verifications`); la UI mostra l'ultima ed
evidenzia il record rotto. `openedge compliance verify` termina con codice 3
quando la catena è rotta, per uno script di monitoraggio.

### Ancore: una copia della testa fuori dal database

Chi può riscrivere la tabella può riscrivere l'intera catena dopo il record
che ha modificato. Contro questo, la testa di ogni catena viene **firmata e
conservata fuori dal database**:

- una volta al giorno (`OPENEDGE_AUDIT_ANCHOR_HOURS`, 24) e su richiesta
  (`POST /api/compliance/audit/anchors`, *Ancora ora*, `openedge compliance
  anchor -o file.json`), il server firma il digest `{format, org_id, seq,
  hash, records, anchored_at, public_key, key_fingerprint}` con la sua
  chiave Ed25519;
- l'ancora viene salvata in `audit_anchors` **e**, quando
  `OPENEDGE_AUDIT_ANCHOR_DIR` è impostata, scritta come file JSON in quella
  directory (`org-N/<time>-seq<N>.json`). Puntarla a uno storage che
  l'amministratore del database non può riscrivere: un volume separato
  sincronizzato fuori sede, una condivisione NFS con conservazione WORM, un
  object store con object lock.

**La procedura.** Conservare le ancore fuori dal sistema (la directory, o il
file scaricato dalla UI, archiviato con i batch record). Per verificare il
trail rispetto a un'ancora:

1. `openedge compliance verify --anchor anchor.json` (o inviare l'ancora a
   `/api/compliance/audit/verify` come `{"anchor": …}`): il server verifica la
   firma e che la catena abbia ancora l'hash ancorato al numero di sequenza
   ancorato.
2. Offline, con nient'altro che l'ancora e la chiave pubblica registrata al
   momento della convalida (`openedge compliance signing-key`):

   ```python
   import base64, json
   from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
   a = json.load(open("anchor.json")); d = a["digest"]
   assert d["public_key"] == "<the key recorded at validation>"
   Ed25519PublicKey.from_public_bytes(base64.b64decode(d["public_key"])).verify(
       base64.b64decode(a["signature"]), json.dumps(d, separators=(",", ":"), ensure_ascii=False).encode())
   ```

   poi confrontare `d["hash"]` con l'`hash` del record `d["seq"]` in un
   export (`openedge compliance export --format jsonl`).

La chiave di firma è il seed di 32 byte in
`OPENEDGE_COMPLIANCE_SIGNING_KEY_FILE` (grezzo o base64), oppure, senza di
esso, una chiave derivata da `JWT_SECRET` (entrambi i server di una coppia
attivo/standby firmano allora con la stessa chiave). Registrarne l'impronta
nel fascicolo di convalida (IQ-07). Ruotare `JWT_SECRET` senza un file di
chiave cambia la chiave: le vecchie ancore si verificano ancora con la
chiave pubblica che portano, e il cambiamento è visibile
(`current_key: false`).

### Storico precedente alla catena

Il primo avvio di una versione con il pacchetto sigilla le righe già
presenti in `audit_logs`: per ogni organizzazione un **record di genesi**
(`audit.genesis`, dettagli `{"note": "pre-existing", "pre_existing_rows": N}`)
alla sequenza 1, poi le vecchie righe in ordine di id, marcate `pre_existing`.
Nulla viene perso; da quel momento le vecchie righe sono protette quanto le
nuove. La catena prova che non sono cambiate **dall'aggiornamento**, non prima.

Un log corto è sigillato prima che il server sia pronto. Uno lungo (oltre
20.000 record) prosegue in background a lotti di 2.000, ciascuno in una
transazione breve: il server intanto lavora e registra, un riavvio riprende da
dove era arrivato (un milione di record: circa un minuto). I record nuovi si
accodano sempre dopo i vecchi della loro organizzazione. Finché non è finita,
la verifica copre ciò che è già sigillato, la pagina lo dice e l'export
risponde 503 invece di dare un file incompleto.

**Aggiornamenti interrotti.** Con alcune pre-release (4.0.0-rc.1) un log molto
lungo faceva fallire questa parte, e da allora i record venivano rifiutati dal
database. L'avvio di questa versione ripara la catena e lascia in ogni
organizzazione un record **`audit.gap`**: dice che fino a lì può mancare
qualcosa. Le righe perse sono nel log del server, con il prefisso `[AUDIT]`.
Se invece è questa versione a non riuscire subito (per esempio perché un
backup tiene bloccata la tabella), i record sono salvati lo stesso, la catena
li sigilla al tentativo riuscito e non c'è nessun `audit.gap`.

### Quando un record non si può scrivere

La scrittura viene ritentata per circa un minuto, con l'ora dell'azione e non
quella del tentativo. Se non riesce, il record intero finisce nel log del
server (`AUDIT RECORD NOT STORED`, in JSON), la metrica
`openedge_audit_write_failures_total` aumenta e nella pagina Sicurezza compare
un evento critico `audit_write_failed` (al massimo uno all'ora), inoltrato
anche al SIEM se è configurato.

### Visualizzazione ed export

**Compliance → Audit trail** (`can_view_audit` o amministratore): lo stato
della catena, la testa e l'ultima ancora, i record con filtri (prefisso
dell'azione, utente, periodo, esito, testo nei dettagli), gli hash di ogni
record, export CSV e JSON con gli hash (`GET /api/compliance/audit/export`).

## Firme elettroniche

### Azioni che richiedono una firma

Un'organizzazione decide quali azioni richiedono una firma (**Compliance →
Firme elettroniche → Azioni con firma**,
`PUT /api/compliance/signature-actions/:action`):

| Azione | Record firmato | Predefinito |
|---|---|---|
| `recipe.release` | il contenuto della ricetta (valori) | regola dei quattro occhi attiva |
| `recipe.load` | il contenuto della ricetta così come caricato; facoltativamente solo ricette *rilasciate* (`require_release`) | spenta |
| `tag.write` | tag e valore, o il rilascio di un comando BACnet; facoltativamente solo i tag GxP elencati (`tag_ids`) | spenta |
| `alarm.close` | allarme e nota | spenta |
| `order.complete` | le quantità dell'ordine, l'azione (completamento/chiusura) | spenta |
| `workorder.close` | il lavoro di manutenzione svolto (CMMS, [CMMS.md](CMMS.md)); regola dei quattro occhi: non chi lo ha completato | spenta |
| `nc.disposition` | la disposizione di una non conformità: articolo, lotto, quantità, difetti, righe ([QUALITY_NC.md](QUALITY_NC.md)); regola dei quattro occhi: non chi l'ha proposta | **richiesta** |
| `capa.close` | la causa radice, le azioni e la verifica di efficacia di una CAPA ([QUALITY_NC.md](QUALITY_NC.md)) | **richiesta** |
| `batch_recipe.approve` | il contenuto di una versione di ricetta master ([BATCH.md](BATCH.md)); regola dei quattro occhi: non il suo autore | **richiesta**, regola dei quattro occhi attiva |
| `batch.command` | un comando di batch (start, hold, restart, stop, abort…) e il suo motivo | spenta |
| `batch.confirm` | la conferma di una fase di batch da parte di un operatore e i valori registrati | spenta |
| `batch.release` | il batch record elettronico fino al rilascio (lunghezza e hash di testa); regola dei quattro occhi: non chi ha avviato il batch | **richiesta**, regola dei quattro occhi attiva |
| `haccp.corrective_action` | la deviazione e l'azione intrapresa | **richiesta** |
| `assessment.approve` | l'approvazione di un assessment di sicurezza OT: framework, zone, lo SHA-256 delle sue risposte, conformità e carenze ([ASSESSMENT.md](ASSESSMENT.md)); regola dei quattro occhi disponibile (non il lead assessor) | **richiesta** |
| `record.approve` | un report, il registro HACCP di un giorno, il pacchetto di convalida, una revisione degli accessi, un documento dei registri NIS2 ([NIS2_REGISTERS.md](NIS2_REGISTERS.md))… | **richiesta**, regola dei quattro occhi attiva |
| `access_review.sign` | l'istantanea della revisione | **richiesta** |

Ogni impostazione elenca i **significati** consentiti (approvato,
revisionato, eseguito, verificato, rilasciato, responsabile) e, dove il
record ha un autore, la **regola dei quattro occhi**: l'autore (per una
ricetta, chi l'ha modificata per ultimo) non può firmarlo.

### La firma

Un'azione che richiede una firma e non ne ha una risponde **428**
`signature_required` con ciò di cui la finestra ha bisogno (azione, record e
relativo hash, significati, se l'utente ha l'MFA). La web UI apre allora la
**finestra di firma** — un unico componente per ogni pagina, pilotato dal
client API — e reinvia la stessa richiesta con:

```json
{"signature": {"password": "…", "totp": "123456", "meaning": "approved", "reason": "lotto 2026-118"}}
```

nel corpo. Il server esegue il flusso di firma:

1. **chi chiede**: la sessione propria di una persona; mai il server MCP
   (richieste marcate `X-OpenEdge-Client: mcp`), una chiave API o un token
   delegato OAuth → `signature_not_interactive`;
2. **l'account**: un account marcato come condiviso non può firmare finché
   la politica lo vieta → `signature_shared_account`;
3. **il significato** è uno di quelli consentiti dall'azione →
   `signature_meaning`;
4. **regola dei quattro occhi** → `signature_two_person`;
5. **riautenticazione** all'interno dell'azione: la password e, quando
   l'account ha l'MFA, un codice TOTP (usabile una sola volta; un codice di
   recupero non è accettato) → `signature_mfa_required`,
   `signature_reauth_failed`, `signature_account_locked`. I fallimenti
   contano per il blocco dell'account (5 → 30 minuti), e la password viene
   chiesta solo dopo che ogni altro controllo è stato superato.

La firma viene quindi scritta con il suo record di audit (`esign.sign`) in
un'unica transazione, e l'azione prosegue. Contiene il **nome per esteso**
del firmatario, lo username, la **data e l'ora in UTC e nel fuso orario
dell'organizzazione**, il **significato**, il motivo, l'azione, il record e
lo **SHA-256 del suo contenuto**, se l'MFA è stata verificata, e l'hash
della riga di manifesto della firma. Le firme sono solo in aggiunta.
`GET /api/compliance/signatures/:id` indica anche se il record ha ancora il
contenuto che è stato firmato (`current`).

Le firme sono mostrate nella UI (Compliance → Firme elettroniche, le
deviazioni HACCP, le revisioni degli accessi, il pacchetto di convalida),
nel registro HACCP, ed esportate
(`/api/compliance/signatures/export.csv`).

Una ricetta viene **rilasciata** dalla pagina delle ricette (icona della
penna: `record.approve` sulla ricetta, cioè `recipe.release`); con
`require_release` può essere caricata solo una ricetta il cui contenuto
attuale porta una firma di rilascio (altrimenti `409 recipe_not_released`).

Le scritture che arrivano dove nessuno può firmare — MQTT `sys/write`,
regole, `_set` del namespace, DCMD Sparkplug, i3X — sono **rifiutate** per un
tag le cui scritture richiedono una firma, e il rifiuto è registrato
nell'audit.

### Controlli sugli account

**Compliance → Firme elettroniche → Politica account**
(`/api/compliance/account-policy`, amministratori), per gli utenti
dell'organizzazione finché `esignature` è attivo:

- **politica delle password**: lunghezza minima (almeno 12, il minimo del
  prodotto), classi di caratteri richieste, età massima (una password
  scaduta limita la sessione successiva al suo cambio);
- **timeout di sessione**: una sessione inattiva termina dopo N minuti (per
  server, in memoria); una sessione più vecchia dell'intervallo di
  riautenticazione termina qualunque sia la sua attività (l'orario di
  emissione del token);
- **account condivisi**: marcare un account come condiviso; un account
  condiviso non può firmare finché la politica lo vieta (il predefinito);
- **utenti unici**: gli username sono unici sull'intera piattaforma; gli
  account vengono disattivati o cancellati, mai rinominati per un'altra
  persona (una procedura — l'audit trail conserva il vecchio id utente).

### Revisione periodica degli accessi

Ogni `access_review_days` giorni (90 per impostazione predefinita) un job
apre una revisione per ciascuna organizzazione: un'istantanea dei suoi
utenti con ruolo, permessi, MFA, stato di condivisione e di blocco, ultimo
accesso. Un amministratore la rivede (Compliance → Firme elettroniche →
Revisione accessi) e la **approva con firma** (`access_review.sign`); una
revisione può anche essere aperta in qualsiasi momento.

## Conservazione e integrità

### Politiche e blocchi legali

Senza una politica nulla viene cancellato. Una **politica di
conservazione** (Compliance → Conservazione dati, amministratori) conserva
una classe di dati per N giorni:

| Classe | Cosa viene cancellato | Archivio |
|---|---|---|
| `history` | righe di `tag_history` di un gruppo di tag (o di ogni tag) | un file JSON Lines per tag, le righe esattamente come cancellate |
| `audit` | i record più vecchi della catena dell'organizzazione, come prefisso | i record con i loro hash (verificabili da soli); la catena mantiene il collegamento (`purged_through_seq`/`hash`) e registra `audit.purge` |
| `reports` | report generati (archivio e file) | le voci dell'archivio e i file PDF/Excel |

Un **blocco legale** (un nome, una classe o tutte, facoltativamente dei tag,
un intervallo di tempo) impedisce a qualsiasi politica di cancellare ciò che
copre finché non viene rilasciato. Vale anche per le persone: un tag con dello
storico sotto blocco non si elimina, né da solo né con il suo gateway, la sua
area, il suo sito o la sua organizzazione (`409`, codice `legal_hold`).

Ogni esecuzione (una volta al giorno per politica, o *Applica ora*) crea
l'archivio **prima** di cancellare — per storico e report le righe vengono
cancellate e archiviate nella stessa transazione — come zip con
`records/…`, `manifest.json` (organizzazione, politica, data limite,
blocchi rispettati, SHA-256 e numero di righe di ogni file, la chiave
pubblica) e `manifest.sig` (Ed25519 sul manifesto). L'archivio è conservato
nel database, o come file sotto `OPENEDGE_COMPLIANCE_ARCHIVE_DIR` quando è
impostata (raccomandato: uno storage fuori dal server del database). Può
essere scaricato e verificato sul server
(`GET …/archives/:id/verify`), tramite upload
(`POST …/archives/verify`), oppure offline:

```python
import base64, hashlib, json, zipfile
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
z = zipfile.ZipFile("archive.zip"); m = z.read("manifest.json"); man = json.loads(m)
Ed25519PublicKey.from_public_bytes(base64.b64decode(man["public_key"])).verify(base64.b64decode(z.read("manifest.sig").strip()), m)
assert all(hashlib.sha256(z.read("records/" + f["name"])).hexdigest() == f["sha256"] for f in man["files"])
```

**La conservazione dello storico propria della piattaforma**
(`historian_retention_days`, `drop_chunks` di TimescaleDB) cancella lo
storico senza archiviarlo e non conosce i blocchi legali. Quando si usa la
conservazione della compliance, impostarla a 0 o oltre la politica più
lunga; la pagina della conservazione avvisa quando è impostata.

### Prove di integrità dello storico

Una volta che un giorno si è assestato
(`OPENEDGE_HISTORY_PROOF_SETTLE_HOURS`, 6, dopo la mezzanotte UTC), ogni
gruppo di tag di un'organizzazione (o "tutti" i suoi tag storicizzati quando
non ha gruppi) riceve una **prova**: per tag il numero di righe, minimo,
massimo, primo e ultimo orario e lo SHA-256 delle sue righe in ordine di
tempo, combinati in un unico digest e firmati. Un giorno viene provato una
sola volta. `POST /api/compliance/integrity/proofs/:id/verify` ricalcola il
giorno ed elenca i tag il cui storico è cambiato (righe modificate, rimosse
o aggiunte). Dati arrivati in ritardo per un giorno già provato (un
dispositivo edge rimasto offline più a lungo del periodo di assestamento)
compaiono come una modifica: impostare il periodo di assestamento oltre
l'interruzione più lunga prevista.

## HACCP

Un **punto critico di controllo** (CCP) ha un tipo (cella frigorifera,
congelatore, abbattitore, cottura, mantenimento a caldo, altro), il
pericolo, un'ubicazione, limiti critici (inferiore, superiore o entrambi: un
valore pari al limite è dentro), una frequenza di monitoraggio, un ritardo
di deviazione (per quanto tempo fuori dai limiti prima che sia una
deviazione: una porta aperta per un attimo non lo è) e l'azione correttiva
prevista. Legge un tag, o viene letto a mano.

- **Monitoraggio**: un job sul server attivo
  (`OPENEDGE_HACCP_TICK_SECONDS`, 15) legge il tag di ciascun punto e scrive
  una registrazione di monitoraggio (valore, limiti del momento, dentro o
  fuori) alla frequenza del punto e ogni volta che il valore attraversa un
  limite in un senso o nell'altro. Le registrazioni sono solo in aggiunta.
- **Deviazione**: fuori dai limiti per il ritardo previsto, si apre una
  deviazione e viene sollevato un **allarme ISA-18.2 critico**
  (`haccp_ccp`) sul tag, attraverso il percorso seguito da ogni allarme
  (console, notifiche, escalation, il namespace). Rientrato nei limiti,
  l'allarme rientra e la deviazione termina.
- **Azione correttiva** (obbligatoria): cosa è stato fatto, da chi e la
  destinazione del prodotto (rilasciato, rilavorato, scartato, trattenuto,
  non applicabile), firmata quando `esignature` è attivo
  (`haccp.corrective_action`, richiesta per impostazione predefinita). Una
  deviazione viene chiusa quando è terminata **e** ha un'azione; fino ad
  allora la pagina HACCP e `GET /api/haccp/status` la elencano come "azione
  correttiva richiesta".
- **Verifica**: revisioni delle registrazioni, tarature dei termometri,
  osservazioni, con il loro esito. Si registrano in **HACCP → Registrazioni**
  («Registra una verifica») o con `openedge compliance haccp check`; una non
  superata chiede nella pagina che cosa non andava.
- **Letture manuali** per i punti senza sensore: **HACCP → Lettura
  manuale** (`/haccp/reading`), un modulo pensato per il telefono (l'app
  installata): prima i punti da leggere, un solo campo grande, il limite a
  fianco; una lettura fuori dai limiti apre subito una deviazione (anche un
  allarme quando il punto ha un tag).
- **Lacune di monitoraggio**: gli intervalli più lunghi della frequenza (più
  un decimo) senza registrazioni vengono segnalati
  (`GET /api/haccp/gaps`, il registro).

**Il registro HACCP** per le ispezioni è una sezione di report,
`haccp_log`, del motore di report ([REPORTS.md](REPORTS.md)): registrazioni
di monitoraggio con il loro esito, deviazioni con le loro azioni correttive
scritte per intero con destinazione del prodotto, esecutore e firma
elettronica, verifiche, e le lacune di monitoraggio del periodo. Il modello
fornito `haccp-daily-log` (Report → Modelli) lo trasforma in un
PDF giornaliero, pianificato e inviato via email come qualsiasi report. Il
registro di un giorno può essere approvato con una firma
(`record.approve` su `haccp_log`, id del record `YYYY-MM-DD`).

## Pacchetto di convalida (IQ/OQ)

**Compliance → Pacchetto di convalida**
(`GET /api/compliance/validation-pack?format=pdf|md`, `openedge compliance
validation-pack`): un documento per il team di convalida del cliente,
generato dal sistema in esecuzione:

1. descrizione del sistema (versione, commit, database, TimescaleDB,
   impronta della chiave di firma, testa della catena e ultima verifica);
2. istantanea della configurazione (moduli, azioni con firma, politica degli
   account, riepilogo degli utenti, politiche di conservazione e blocchi,
   CCP, dimensioni dell'impianto);
3. una checklist IQ con i risultati vuoti;
4. script di test OQ, ciascuno con il riferimento ai test automatici che lo
   eseguono (`test/acceptance/compliance.sh`,
   `go test ./internal/compliance/...`);
5. la matrice di tracciabilità sotto (requisito → funzione → test → parte
   del cliente);
6. una pagina di approvazione.

Si apre con questa dichiarazione, e lo è: **un modello, non una
certificazione**. Può essere approvato con una firma elettronica
(`record.approve` su `validation_pack`).

## Corrispondenza Part 11 / Annex 11

| Requisito | OpenEdge | Test | Il cliente |
|---|---|---|---|
| 11.10(a), Annex 11 §4 — convalida | test di accettazione e unitari automatici; modello IQ/OQ | OQ-01…14 | URS, valutazione del rischio, esecuzione e approvazione IQ/OQ/PQ |
| 11.10(b), Annex 11 §8 — copie accurate e complete | export dell'audit con hash (CSV/JSON), report PDF/Excel, archivi firmati | OQ-07, OQ-11 | |
| 11.10(c), Annex 11 §17 — protezione e reperibilità durante la conservazione | conservazione per classe, blocchi legali, archivi firmati prima della cancellazione, prove dello storico | OQ-11, OQ-12 | periodi di conservazione; storage di archivi e ancore fuori dal database; backup e test di ripristino |
| 11.10(d), Annex 11 §12.1 — accesso limitato alle persone autorizzate | utenti, ruoli, permessi granulari, MFA, blocco, timeout di sessione, intervallo di riautenticazione | OQ-03, OQ-13 | concedere secondo necessità, MFA dove richiesta, eseguire la revisione degli accessi |
| 11.10(e), Annex 11 §9 — audit trail sicuro, con marca temporale, le modifiche non oscurano le voci | catena di hash scritta dal database, trigger solo in aggiunta, ogni modifica ed export registrati, job di verifica, ancore firmate | OQ-06, OQ-07, OQ-08, OQ-14 | rivedere il trail con i record; conservare le ancore |
| 11.10(f) — controlli di sequenza | azioni con firma obbligatoria, caricamento solo di ricette rilasciate, azione correttiva richiesta dopo una deviazione | OQ-01, OQ-09 | |
| 11.10(g) — controlli di autorità | controlli di ruolo, permesso e modulo su ogni route | OQ-13 | |
| 11.10(h) — controlli sui dispositivi | login MQTT e ACL per organizzazione, chiavi API edge, appartenenza dei tag nelle scritture | OQ-13 | |
| 11.10(i), Annex 11 §2 — formazione | — | | formare gli utenti, conservare i record |
| 11.10(j) — politica di responsabilità per le firme | — | | adottare la politica, i firmatari ne prendono atto |
| 11.10(k), Annex 11 §10 — documentazione e controllo delle modifiche | istantanea della configurazione; modifiche di configurazione nel trail | OQ-07 | controllo delle modifiche di versioni e configurazione |
| 11.50, Annex 11 §14 — manifestazione della firma | nome per esteso, ora UTC e locale, significato, motivo, a schermo e negli export | OQ-02 | |
| 11.70, Annex 11 §14 — collegamento firma/record | hash del contenuto del record; firme solo in aggiunta; `esign.sign` nella catena | OQ-02, OQ-07 | |
| 11.100(a) — univoca per una persona | username unici, account condivisi rifiutati per la firma | OQ-04 | nessun account condiviso o riassegnato |
| 11.100(b)–(c) — verifica dell'identità; certificazione alla FDA | — | | verificare le identità; inviare la lettera di certificazione |
| 11.200(a) — due componenti, entrambi a ogni firma | password (e TOTP con MFA) inserite a ogni firma | OQ-02, OQ-03 | |
| 11.200(a)(2), 11.300 — solo i legittimi titolari; controlli su codici/password | riautenticazione per firma, blocco, nessuna firma dal server MCP, da chiavi API o token delegati; politica delle password, età massima, MFA, revisione degli accessi | OQ-03, OQ-05 | gestire token persi e codici di recupero; rivedere gli eventi di sicurezza |
| Annex 11 §7.1 — sicurezza dei dati e controlli di accuratezza | prove di integrità dello storico, verifica della catena, checksum degli archivi | OQ-07, OQ-12 | sicurezza fisica |
| Annex 11 §7.2 — backup | [backup automatici](../deploy/BACKUP.md) verificati, prova di ripristino periodica registrata; verificare la catena dopo un ripristino | | pianificare i backup, controllare gli esiti delle prove |
| Annex 11 §11 — valutazione periodica | revisioni degli accessi, storico delle verifiche | | valutare periodicamente il sistema |
| Annex 11 §12.4 — identità e orario delle modifiche dei dati | audit trail con utente, organizzazione, orario e route | OQ-07 | |
| Annex 11 §16 — continuità operativa | attivo/standby ([HIGH_AVAILABILITY.md](../deploy/HIGH_AVAILABILITY.md)) | | definire e testare la continuità |
| Reg. (CE) 852/2004 art. 5 — HACCP | CCP, monitoraggio, deviazioni come allarmi, azioni correttive, verifiche, registrazioni, registro HACCP | OQ-09, OQ-10 | analisi dei pericoli, limiti, formazione |

## Cosa resta a carico del cliente

- La **convalida** del sistema per l'uso previsto (URS, valutazione del
  rischio, IQ/OQ/PQ, approvazione) e il **controllo delle modifiche** in
  seguito. Il pacchetto di convalida è un punto di partenza.
- **Procedure e politiche**: la politica di responsabilità per le firme
  (11.10(j)), la verifica dell'identità prima di creare gli account, la
  lettera di certificazione alla FDA (11.100(c)), i record di formazione, la
  revisione dei record, il piano HACCP e l'analisi dei pericoli.
- **Infrastruttura**: un ruolo di database che non sia proprietario delle
  sue tabelle; ancore e archivi su uno storage che l'amministratore del
  database non può riscrivere; NTP su server e dispositivi edge; TLS; backup
  e ripristini testati; sicurezza fisica.
- **Igiene degli account**: un account per persona, rimozione tempestiva di
  chi lascia l'azienda, MFA per chi firma, la revisione periodica degli
  accessi approvata.
- **SSO**: gli account che accedono solo tramite SSO non hanno una password
  locale da reinserire; dare ai firmatari una password locale (e l'MFA) o
  riservare la firma agli account locali.

## API

Tutto sotto `RequireAuth` e il contesto di organizzazione; gli id di
un'altra organizzazione rispondono 404.

| Metodo | Percorso | Chi | Cosa |
|---|---|---|---|
| GET | `/api/compliance/audit/records` | `can_view_audit` | il trail: `action` (prefisso), `username`, `from`, `to`, `success`, `q`, `before_seq`, `limit` |
| GET | `/api/compliance/audit/export` | `can_view_audit` | `format=csv\|jsonl`, stessi filtri |
| GET | `/api/compliance/audit/status` | `can_view_audit` | testa, ultima verifica, ultima ancora, chiave di firma |
| POST | `/api/compliance/audit/verify` | `can_view_audit` | `{anchor?}` → esito, primo anello rotto |
| GET / POST | `/api/compliance/audit/anchors` | `can_view_audit` / admin | elenco / firma subito la testa |
| GET | `/api/compliance/audit/signing-key` | tutti | chiave pubblica Ed25519 e impronta |
| GET / POST / PUT / DELETE | `/api/compliance/retention/policies[/:id]` | admin | politiche; `POST …/:id/run` ne applica una subito |
| GET / POST | `/api/compliance/retention/holds` | admin | `?all=true` con quelli rilasciati; `POST …/:id/release` |
| GET / POST / PUT / DELETE | `/api/compliance/retention/tag-groups[/:id]` | admin | |
| GET | `/api/compliance/retention/archives[/:id/download\|/:id/verify]` | admin | `POST …/archives/verify` con uno zip come corpo |
| GET / POST | `/api/compliance/integrity/proofs` | `can_view_audit` / admin | elenco / prova un giorno `{day}`; `POST …/:id/verify` |
| GET | `/api/compliance/validation-pack` | admin | `format=pdf\|md\|json` |
| GET / POST | `/api/compliance/signatures` | tutti | elenco (`record_type`, `record_id`, `action`, `username`) / approva un record `{record_type, record_id, signature}` |
| GET | `/api/compliance/signatures/export.csv`, `/:id` | tutti | |
| GET / PUT | `/api/compliance/signature-actions[/:action]` | tutti / admin | catalogo, impostazioni, significati |
| GET / PUT | `/api/compliance/account-policy` | admin | `PUT …/shared-accounts/:user_id {shared}` |
| GET / POST | `/api/compliance/access-reviews` | admin | `GET …/:id`, `POST …/:id/sign {notes, signature}` |
| GET | `/api/haccp/status`, `/records`, `/gaps`, `/deviations[/:id]`, `/verifications` | tutti | |
| GET / POST / PUT / DELETE | `/api/haccp/ccps[/:id]` | tutti / admin | |
| POST | `/api/haccp/ccps/:id/readings` | tutti | `{value, note}` |
| POST | `/api/haccp/deviations/:id/corrective-action` | tutti | `{action_taken, product_disposition, disposition_note, signature?}` |
| POST | `/api/haccp/verifications` | tutti | `{ccp_id, kind, result, note}` |

## CLI e MCP

```bash
openedge compliance status
openedge compliance verify [--anchor anchor.json]      # exit 3 when broken
openedge compliance audit --action esign. --from 2026-12-01
openedge compliance export --format jsonl -o trail.jsonl
openedge compliance anchor -o anchor-$(date +%F).json   # keep it outside
openedge compliance signing-key
openedge compliance signatures --record-type recipe --record-id 3
openedge compliance signature-actions
openedge compliance signature-action-set tag.write --required --tags 12,13
openedge compliance retention policies
openedge compliance retention policy-save -f p.json
openedge compliance retention run 2
openedge compliance retention holds
openedge compliance retention hold-create -f h.json
openedge compliance retention hold-release 1
openedge compliance retention archives
openedge compliance retention archive-download 4 -o a.zip
openedge compliance retention archive-verify 4
openedge compliance proofs
openedge compliance proof-verify 9
openedge compliance access-reviews
openedge compliance validation-pack --format pdf -o iq-oq.pdf
openedge compliance haccp status
openedge compliance haccp ccps
openedge compliance haccp ccp-save -f ccp.json
openedge compliance haccp deviations --status open
openedge compliance haccp records --ccp 2
openedge compliance haccp reading 2 3.5 --note "sonda"
openedge compliance haccp checks
openedge compliance haccp check 2 --kind calibration --result ok
```

Nulla nella CLI firma. Strumenti MCP, tutti in sola lettura:
`verify_audit_chain`, `list_audit_trail`, `list_signatures`,
`list_signature_actions`, `get_haccp_status`, `list_haccp_deviations`,
`list_retention_policies`, `verify_history_integrity`,
`list_access_reviews`. **Il server MCP non firma mai**: nessuno strumento
accetta una firma o una password, una `signature` negli argomenti della
chiamata a uno strumento viene scartata, e ogni richiesta che esegue porta
`X-OpenEdge-Client: mcp`, per cui la core API rifiuta qualsiasi firma
(testato: `TestMCPNeverSigns`, il test di accettazione).

## Configurazione

| Variabile | Predefinito | |
|---|---|---|
| `OPENEDGE_AUDIT_ANCHOR_DIR` | — | dove vengono scritte le ancore giornaliere (fuori dal database) |
| `OPENEDGE_AUDIT_ANCHOR_HOURS` | 24 | intervallo delle ancore |
| `OPENEDGE_AUDIT_VERIFY_HOURS` | 6 | intervallo di verifica della catena |
| `OPENEDGE_COMPLIANCE_SIGNING_KEY_FILE` | — | seed Ed25519 (32 byte, grezzo o base64); senza di esso una chiave derivata da `JWT_SECRET` |
| `OPENEDGE_COMPLIANCE_ARCHIVE_DIR` | — | dove vengono scritti gli archivi della conservazione; senza di essa, nel database |
| `OPENEDGE_HISTORY_PROOF_SETTLE_HOURS` | 6 | ore dopo la mezzanotte UTC prima che un giorno venga provato |
| `OPENEDGE_COMPLIANCE_TICK_SECONDS` | 300 | ogni quanto i job della compliance cercano lavoro |
| `OPENEDGE_HACCP_TICK_SECONDS` | 15 | intervallo di monitoraggio HACCP |

## Test

- `internal/compliance/chain`: la forma canonica (lunghezze in byte, NULL
  rispetto a vuoto, nessuna ambiguità), il percorso che individua un record
  modificato, uno ri-hashato, uno rimosso, record scambiati, record rimossi
  in coda, un prefisso eliminato; su Postgres (`OPENEDGE_TEST_DSN`): la
  forma canonica Go coincide con quella del database per ogni record,
  UPDATE/DELETE/TRUNCATE rifiutati (e la cancellazione di un utente lascia
  intatti i record), una riga modificata o cancellata aggirando i trigger
  trovata al suo numero di sequenza, righe preesistenti concatenate dopo una
  genesi, ancore ed eliminazione di un prefisso.
- `internal/compliance/esign`: il flusso di firma passo per passo (non
  interattivo, account condiviso, significato, regola dei quattro occhi,
  fallimenti di riautenticazione, la password chiesta per ultima), politica
  delle password, verdetti sulle sessioni; su Postgres attraverso il
  controllo HTTP: 428, password errata conteggiata per il blocco, header MCP
  e token delegati rifiutati, una firma salvata e concatenata, MFA richiesta
  e un codice usato una sola volta, revisioni degli accessi.
- `internal/compliance/retention`: intervalli di eliminazione con blocchi
  (rilasciati, a tempo indeterminato, altri tag, tutte le classi), il
  prefisso dell'audit, archivi che si verificano e che non si verificano più
  una volta modificati, digest; su Postgres: storico archiviato e cancellato
  fuori da un blocco, un prefisso dell'audit eliminato con la catena che si
  verifica ancora, una prova che indica il tag modificato.
- `internal/compliance/haccp`: limiti (un valore pari al limite è dentro),
  lacune di monitoraggio, registrazioni dovute e ritardo di deviazione; su
  Postgres: l'escursione di una cella frigorifera, deviazione, allarme,
  azione correttiva, chiusura, una lettura manuale, il registro HACCP
  generato in PDF, il modulo spento.
- `services/cli`: `TestMCPNeverSigns`.
- `test/acceptance/compliance.sh` (incluso da `test/acceptance/run.sh`): gli
  script OQ del pacchetto di convalida, end to end sui binari reali.
