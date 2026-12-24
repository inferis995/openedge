# ADR 0002: Sparkplug B su ogni driver

- Stato: accettata (Unified Namespace, parte 2)
- Data: 2026-12
- Si basa su: [0001: lo Unified Namespace](0001-unified-namespace.md)

## Contesto

Sparkplug B è ciò che gli host SCADA e MES (Ignition, gli host di Eclipse
Tahu, gli strumenti di HiveMQ e Cirrus Link) si aspettano da un edge: birth
che dichiarano ogni metrica, dati per eccezione, death di cui un host si può
fidare, e comandi. Prima di questa modifica lo parlavano solo alcuni driver,
ciascuno con la propria copia del client (il `DualPublisher` di S7, cinque
`initSparkplugClient`), era disattivato per default per i driver industriali,
e ciò che pubblicavano non era ciò che un host accetta:

- il group era `{org slug}-{site slug}`, concesso sito per sito, e due
  organizzazioni potevano produrre lo stesso (`acme` + sito `a-b`, `acme-a` +
  sito `b`);
- le birth avevano il retain, l'NBIRTH non era mai abbinato a un will (l'unica
  connessione MQTT del driver porta il suo will `sys/health`), e un driver
  terminato moriva in silenzio per ogni host;
- le metriche non avevano alias, unità né intervallo; INT e DINT erano
  dichiarati con tipi in cui i loro valori non sempre stavano;
- il DCMD era preso dai driver stessi, interpretato come JSON, abbinato per
  alias su tutto il gateway, senza il controllo dell'impostazione di scrittura
  del gateway, dell'intervallo del valore, della conversione in unità
  ingegneristiche né l'audit che ha ogni altro percorso di scrittura.

## Decisione

### Un unico edge node, in `internal/sparkplug`, per ogni driver

`sparkplug.Publisher` è ciò con cui ogni driver pubblica un valore (Modbus,
S7, OPC UA, MQTT, Redis, BACnet, KNX, M-Bus, LoRaWAN): il topic del namespace
del tag (con retain, come in 0001) e la metrica del tag sul
`sparkplug.EdgeNode` del gateway. I driver leggono; il publisher e l'edge node
contengono tutto il protocollo. I client specifici dei driver e i gestori di
DCMD dei driver non esistono più.

Attivo per default; `SPARKPLUG_ENABLED=false` lo disattiva per un driver (e
driver-manager inoltra la variabile). La **modalità di pubblicazione** della
piattaforma (Impostazioni → MQTT, `publish_mode`) decide comunque valore per
valore:

| modalità         | namespace (`uns/…`) | Sparkplug (`spBv1.0/…`) |
|------------------|---------------------|-------------------------|
| `dual` (default) | sì                  | sì                      |
| `legacy_only`    | sì                  | solo birth e death      |
| `sparkplug_only` | no                  | sì                      |

### La corrispondenza con il namespace

```
uns/{org}/{site}/{area}/{line}/{machine}/{measure}
spBv1.0/org-{org}/DDATA/{gateway}_{gateway id}/{machine}     metric {measure}, alias {tag id}
```

| Sparkplug  | è                                    | perché |
|------------|--------------------------------------|-----|
| group      | `org-{org id}`                       | l'organizzazione, per id come `uns/{org}`: una sola concessione esatta per tenant, sopravvive a una ridenominazione, mai riutilizzato |
| edge node  | `{gateway}_{gateway id}`             | il driver di un gateway, cioè una sessione MQTT con il proprio will. L'id dopo `_` (un livello del namespace non ne contiene mai uno) tiene separati due gateway con lo stesso nome e permette alla piattaforma di ricavare il gateway dal topic |
| device     | `{machine}`                          | il livello macchina dello UNS: una macchina letta dal gateway (un asset), oppure la macchina segnaposto del gateway per i tag senza macchina. Due macchine dello stesso livello su un gateway: la seconda riceve `_{asset id}` |
| metric     | `{measure}`, alias = id del tag      | il livello misura dello UNS; il DDATA porta solo l'alias |

Le birth portano ciò che dice `_meta`, nelle chiavi convenzionali: `engUnit`,
`engLow`/`engHigh` (l'intervallo di un tag scalato), più `tagId`,
`description` (il nome del tag) e `unsTopic`. Il DBIRTH di un device ha anche
`Device Info/Name`, `/Type`, `/Description` e `/Namespace` (il suo topic UNS);
l'NBIRTH ha `bdSeq`, `Node Control/Rebirth` e `Node Info/Gateway`,
`/Gateway Id`, `/Protocol`, `/Namespace`. I loro alias sono sopra 2^40, fuori
dall'intervallo degli id dei tag.

Tipi: BOOL → Boolean, INT e DINT → Int32, REAL → Double (lo stesso numero che
porta il namespace: un Float arrotonderebbe la lettura di un contatore),
STRING → String; un tag scalato è un Double qualunque sia il suo tipo grezzo.

### La sessione

- L'edge node ha **una propria connessione MQTT**, con il login del driver e
  client id `+"-spb"`. MQTT concede a una connessione un solo will; quello
  del driver è il suo "offline" su `sys/health`, su cui si basa lo stato del
  gateway nella piattaforma, e quello dell'edge node deve essere il suo
  NDEATH.
- Il will è l'NDEATH del `bdSeq` della sessione, QoS 1, senza retain. Ogni
  connessione è una nuova sessione: l'edge node non lascia che paho si
  ricolleghi con il vecchio will (`mqtt.Config.Manual`), si ricollega con il
  `bdSeq` successivo e rinasce. Un arresto ordinato pubblica l'NDEATH da sé
  prima di disconnettersi.
- L'NBIRTH ha `seq` 0, ogni messaggio successivo incrementa modulo 256
  sull'unico flusso del nodo (DBIRTH, DDATA, DDEATH). Le birth **non hanno
  retain** (Sparkplug 3.0); un host che si collega dopo le chiede con
  `NCMD Node Control/Rebirth`, a cui l'edge node risponde con l'NBIRTH e ogni
  DBIRTH.
- **Report by exception**: un DDATA solo quando il valore o la qualità di una
  misura è cambiata dall'ultimo inviato. Ciò che cambia mentre il nodo è
  disconnesso o i suoi device sono morti esce con la birth successiva.
- **DDEATH / DBIRTH seguono il gateway**: l'edge node ascolta il
  `sys/health/{org}/{gateway}` del proprio gateway (messaggi senza retain: uno
  con retain appartiene a un'esecuzione precedente). `online` riporta in vita
  i device con i loro valori, `offline` o `error` li fa morire. I driver che lo
  sanno prima lo comunicano direttamente al publisher
  (`Publisher.SetOnline`).
- Una configurazione cambiata (tag aggiunti, spostati, rinominati, un'unità
  cambiata) fa rinascere il nodo: un host impara il nuovo insieme e gli alias.
  Un gateway rinominato è un nuovo edge node, il vecchio muore.

### Scritture: DCMD sul percorso di `_set`

core-api si sottoscrive a `spBv1.0/+/DCMD/+/+` ed esegue un DCMD come esegue
un `_set` del namespace: la metrica deve essere una misura di quel device di
quell'edge node di quell'organizzazione (per alias = id del tag, o per nome),
il gateway deve accettare scritture, il valore deve essere compatibile con il
tag e con il suo intervallo ingegneristico; viene registrato nell'audit come
`sparkplug:org-{id}` e passato al driver su `cmd/write/{gateway}`. Un DCMD con
il flag retain viene rifiutato, registrato e rimosso. I driver non prendono
mai un DCMD da soli.

### Concessioni del broker

Ogni concessione Sparkplug indica il group dell'organizzazione, `org-{id}`:

- il **login edge** di un'organizzazione (i suoi driver su una edge box):
  invia NBIRTH/NDEATH/NDATA/DBIRTH/DDEATH/DDATA su `spBv1.0/org-{id}/…` (anche
  nella forma scambiata dell'inoltro cloud dell'historian), riceve lì
  NCMD/DCMD, non ne invia mai;
- i **login in sola lettura** (la web UI, sistemi esterni): ricevono solo i
  tipi originati dall'edge di `spBv1.0/org-{id}/…`;
- la **concessione di scrittura** di un login esterno (lo stesso interruttore
  di `_set`): invia DCMD e NCMD solo su `spBv1.0/org-{id}/…`.

Il collaudo lo dimostra: l'host di un'altra organizzazione con la concessione
di scrittura non riceve nessuna delle birth di questa organizzazione e il suo
DCMD non raggiunge nulla; né lo fa quello di un login in sola lettura, né
quello dell'edge.

### L'historian

L'historian salva un valore una sola volta. In modalità `dual` le metriche
dei driver sono gli stessi valori che porta il namespace, quindi le legge
solo in `sparkplug_only`, per alias = id del tag, limitatamente al gateway
dell'edge node e all'organizzazione del group. Gli edge node che non sono di
OpenEdge (un'altra forma di group) vengono letti per nome della metrica come
prima.

Un dispositivo di terzi di solito dice i nomi solo nella birth, e poi manda
numeri (gli alias). L'historian impara i nomi dalla DBIRTH, di cui salva anche i
valori con il loro orario. Se la birth è passata mentre era fermo, la chiede
(NCMD `Node Control/Rebirth`), solo ai nodi che corrispondono a un gateway della
piattaforma: dopo un minuto se non arriva, poi sempre più di rado, fino a una
volta all'ora. Quello che il dispositivo manda per numero prima della nuova birth
non è salvato, ed è contato in
`openedge_historian_sample_faults_total{reason="unknown_alias"}`.

### Tag calcolati

Un gateway di tag calcolati (tipo di driver `CALCULATED`,
docs/modules/CALCULATED_TAGS.md) non ha driver: engine-historian, che ne
calcola i valori, esegue il suo edge node con lo stesso
`sparkplug.Publisher`, solo sul server attivo.

## Conseguenze

- Un host Sparkplug vede ogni impianto di un'organizzazione senza alcuna
  configurazione: le macchine come device, le misure con unità e intervalli,
  dal vivo per eccezione, e una death di cui fidarsi entro il keepalive del
  broker.
- Una connessione MQTT in più per driver.
- Un host che vuole le birth di un nodo già attivo le chiede (NCMD); il broker
  non ripropone più le birth.
- Il `bdSeq` riparte da 0 quando un driver si riavvia: l'NDEATH che ha chiuso
  la sua esecuzione precedente ha già chiuso quella sessione.
- Lo `STATE` di Sparkplug (l'host primario) non è usato dagli edge node e non
  è concesso ai login esterni.
- L'interoperabilità è verificata contro un'implementazione che non è
  nostra: `test/acceptance/sparkplug_host.py` decodifica con lo schema di
  Eclipse Tahu e codifica con pysparkplug (birth, dati, death, will, rebirth e
  DCMD per Modbus e BACnet).
