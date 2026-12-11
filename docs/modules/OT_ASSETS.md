# Inventario degli asset OT, vulnerabilità, zone e condotti (pacchetto Sicurezza OT)

Il secondo blocco del pacchetto **Sicurezza OT e NIS2** (`ot_security` in
[MODULES.md](../reference/MODULES.md)), accanto agli assessment
([ASSESSMENT.md](ASSESSMENT.md)):

| Modulo | Cosa |
|---|---|
| `ot_assets` | l'inventario degli asset OT, il loro rilevamento (OpenEdge, l'identità propria dei dispositivi, CSV/XLSX, log Zeek/ICSNPP), i flussi tra asset, gli advisory CSAF associati agli asset, l'esposizione, le azioni di rientro |
| `ot_zones` (richiede `ot_assets`) | zone e condotti IEC 62443-3-2, il diagramma, il collegamento con le zone degli assessment, la conformità dei flussi osservati |

Codice: [`internal/otassets`](../../internal/otassets) (regole di unione,
rilevamento, CSV/XLSX, Zeek, CSAF, intervalli di versione e corrispondenze,
esposizione, zone e conformità, sezioni di report),
[`internal/otident`](../../internal/otident) (il passo di identificazione
dei driver), [`internal/s7/szl.go`](../../internal/s7/szl.go), tabelle in
[`internal/db/ot_assets.go`](../../internal/db/ot_assets.go), handler in
[`internal/handlers/ot_assets.go`](../../internal/handlers/ot_assets.go) e
[`ot_zones.go`](../../internal/handlers/ot_zones.go), route in
[`services/core-api/ot_assets.go`](../../services/core-api/ot_assets.go), CLI
e MCP in [`services/cli/cmd/ot_assets.go`](../../services/cli/cmd/ot_assets.go),
UI sotto **Sicurezza OT** nel menu (Inventario asset OT, Vulnerabilità OT,
Zone e condotti) e in Impostazioni › Moduli › Inventario OT.

> **Cosa non è.** OpenEdge non scansiona alcuna rete, e questo modulo non
> cattura alcun pacchetto (il sensore passivo facoltativo di
> [OT_IDS.md](OT_IDS.md) si limita ad ascoltare su una porta mirror): il
> rilevamento legge ciò che la piattaforma già possiede, ciò che un driver
> chiede all'unico dispositivo con cui già comunica (solo quando un
> amministratore lo attiva), e i file che una persona carica. Una
> vulnerabilità associata è un suggerimento finché una persona non la
> conferma; il punteggio di esposizione è un aiuto per stabilire le
> priorità, non un'analisi del rischio.

## Chi fa cosa

Come nel modulo Assessment: un **amministratore** dell'organizzazione, un
amministratore globale e un **assessor** assegnato all'organizzazione
(`assessment_assignments`) scrivono — in un'altra organizzazione un
assessor è un assessor e nient'altro, qualunque sia il suo ruolo a casa
propria (`handlers.AssessmentOrgContext`); gli altri utenti
dell'organizzazione **leggono** tutto (inventario, vulnerabilità, zone,
diagramma, report). Gli id di un'altra organizzazione rispondono 404.

## L'asset

Nome, produttore, modello, famiglia di prodotto, codice d'ordine, versioni
firmware e hardware, numero di serie, CPE, indirizzi IP e MAC, hostname,
protocolli e porte, **ruolo** (PLC, HMI, RTU, IED, server SCADA, historian,
stazione di ingegneria, gateway, switch, router, firewall, wireless,
azionamento, robot, controllore di sicurezza, controllore, sensore,
contatore, UPS, server, workstation, stampante, telecamera, altro),
**criticità** 1–5, sito, area, linea, responsabile, **zona**, **ciclo di
vita** (in servizio, ricambio, dismesso), fine del supporto, note, i **campi
personalizzati** dell'organizzazione (entità `ot_asset`,
[CUSTOM_FIELDS.md](CUSTOM_FIELDS.md)), foto e documenti (i tipi accettati
dalle evidenze dell'assessment, ≤ 25 MB).

Un asset è **collegato**, non copiato, a ciò che OpenEdge già possiede: il
**gateway** che comunica con esso (e, per un gateway con più dispositivi, il
dispositivo: `bacnet:1001`), il **cespite di manutenzione** del CMMS
(`cmms_assets`) e la **macchina** (`assets`).

## Rilevamento e regole di unione

Ogni fonte fornisce **osservazioni**; ciascuna è unita in un asset, con la
fonte, il suo primo e ultimo avvistamento e la sua confidenza conservati in
`ot_asset_sources`, e la fonte di ciascun campo in `field_sources`
dell'asset.

| Fonte | Confidenza | Cosa |
|---|---|---|
| `manual` | 100 | il valore di una persona (UI, API, CLI): il campo è **bloccato** |
| `identify` | 90 | ciò che il dispositivo ha detto di sé (il passo di identificazione dei driver) |
| `csv` | 80 | un file CSV/XLSX importato da una persona |
| `openedge` | 70 (85 per ciò che un driver ha letto dal dispositivo) | la configurazione dei gateway; i dispositivi BACnet trovati con un Who-Is; l'identità EtherNet/IP di un upload; il gruppo system SNMP di un walk |
| `zeek_identity` | 60 | un'identità vista sul filo (ICSNPP `cip_identity`, `bacnet_discovery`, identificazione dispositivo Modbus) |
| `passive` | 50 | ciò che il sensore passivo dell'IDS ha visto sul filo: MAC, indirizzo, nome DHCP/LLDP, ruolo da LLDP o dal protocollo servito, protocolli e porte ([OT_IDS.md](OT_IDS.md)) |
| `zeek` | 40 | un indirizzo visto nei log Zeek |

**Associare un'osservazione a un asset**, nell'ordine: il gateway e il
dispositivo; il numero di serie del produttore; l'indirizzo MAC; l'indirizzo
IP (quando un solo asset lo ha e il suo MAC non indica che si tratta di un
altro dispositivo); per un file compilato da una persona, il nome esatto. Un
asset dismesso viene associato solo per gateway o numero di serie: un
indirizzo assegnato a un nuovo dispositivo crea un nuovo asset.

**Unione**:

- un valore vuoto non cambia nulla;
- un campo **bloccato** (impostato da una persona) non viene mai
  sovrascritto: un valore diverso resta **in attesa** nella pagina
  dell'asset, dove una persona lo accetta o lo ignora (o sblocca il campo per
  restituirlo al rilevamento). A un import CSV si può chiedere
  esplicitamente di sovrascrivere (il campo resta di una persona);
- un campo non bloccato accetta un valore da una fonte almeno altrettanto
  affidabile di quella che l'ha impostato, o dalla stessa fonte (una lettura
  più recente): il firmware dichiarato dal dispositivo prevale su quello di
  un foglio di calcolo, quello di un foglio di calcolo su quello di un log
  passivo;
- il nome dato a un asset non viene sostituito dal nome di un'altra fonte
  (solo un indirizzo usato come nome lo è);
- protocolli e porte si sommano, non spariscono mai;
- i campi di una persona — criticità, zona, responsabile, ciclo di vita,
  fine del supporto, note — sono impostati solo da una persona o da un file
  (su un nuovo asset, su un campo che nessuno ha impostato a mano, o con
  l'opzione di sovrascrittura); anche trascinare un asset in una zona sul
  diagramma è una scelta di una persona.

### Ciò che OpenEdge conosce (Sincronizza da OpenEdge)

Ogni gateway è un dispositivo: il suo indirizzo e la sua porta dalla
configurazione (un elenco ammesso di chiavi, mai le sue credenziali), il
protocollo, un ruolo e un produttore quando il driver li implica (S7: un PLC
Siemens; IEC 104 e DNP3: una RTU), il suo sito e la sua area. I gateway
BACnet danno un asset per ogni dispositivo trovato (`bacnet_devices`). I
gateway MQTT, LoRaWAN, wireless M-Bus e calcolati non ne danno (nessun
indirizzo di dispositivo). La sincronizzazione viene eseguita su richiesta
e, per le organizzazioni che hanno un inventario, ogni 30 minuti.

### Il passo di identificazione dei driver

In sola lettura, una o poche richieste al dispositivo con cui il gateway già
comunica, su richiesta: **spento per impostazione predefinita su ogni
gateway** (`ot_identify_settings`); un amministratore lo attiva in
Impostazioni › Moduli › Inventario OT, con un intervallo (ora, 6 ore,
giorno, settimana, mese). core-api lo chiede al driver
(`sys/identify/{gateway}`) quando è dovuto o quando una persona clicca
*Leggi ora*; il driver risponde **al massimo una volta al minuto**, qualunque
cosa gli venga chiesta, e registra ciò che ha letto in `ot_identity_reads`;
la sincronizzazione successiva lo unisce.

| Driver | Cosa viene letto |
|---|---|
| S7 | SZL 0x0011 (codice d'ordine, hardware, firmware V x.y.z) e 0x001C (nomi di stazione e modulo, tipo di modulo, numero di serie, designazione dell'impianto, ubicazione) |
| EtherNet/IP | oggetto identity (classe 1): produttore, nome del prodotto, revisione, numero di serie |
| BACnet | device object di ogni dispositivo trovato: object-name, vendor-name, model-name, firmware-revision, application-software-version, description, location, serial-number (dove presenti) |
| SNMP | gruppo system (sysDescr, sysObjectID, sysName, sysLocation) ed entità 1 dell'ENTITY-MIB (produttore, modello, numero di serie, revisioni hardware, firmware, software) |
| OPC UA | Server › ServerStatus › BuildInfo: produttore, prodotto, versione software, build |
| Modbus TCP | Read Device Identification (funzione 43 / MEI 14), oggetti basic e regular, su una propria connessione breve; molti PLC rispondono "illegal function": viene registrato, non succede altro. Modbus RTU su linea seriale non viene interrogato |

### CSV e XLSX

Un CSV (virgola, punto e virgola o tabulazione, UTF-8 con o senza BOM) o il
primo foglio di un XLSX. La riga di intestazione è la prima con almeno due
celle; ogni colonna è mappata a un campo in base alla sua intestazione, in
italiano o in inglese (*Nome*, *Produttore*, *Indirizzo IP*, *Ruolo*,
*Criticità*, *Zona*, *Porte*…), una mappatura che l'anteprima mostra e una
persona corregge. Poi le righe vengono importate: i ruoli sono letti da
parole comuni (*pannello operatore* → HMI, *EWS* → stazione di ingegneria),
la criticità da 1–5 o da parole (*alta*, *critical*), le porte da
`502, 102/tcp, 161/udp (snmp)`, una zona per nome (creata quando non esiste,
SL-T 2), sito e area per nome. Una riga senza nome, IP, MAC, hostname o
numero di serie viene segnalata ed esclusa. Al massimo 50 000 righe, 20 MB.

### Log Zeek, Malcolm e ICSNPP

File caricati — TSV con l'intestazione `#fields` di Zeek o JSON un oggetto
per riga, compressi con gzip o no, fino a 512 MB per import:

| Log | Cosa fornisce |
|---|---|
| `conn` | host (con i MAC quando `orig_l2_addr`/`resp_l2_addr` sono registrati), le porte su cui rispondono (non quando la connessione è stata rifiutata), il servizio (quello di Zeek, o quello della porta), i **flussi** |
| `known_hosts`, `known_services` | host e loro servizi |
| `known_devices`, `dhcp` | MAC, indirizzi e nomi host |
| `software` | il software annunciato da un host (conservato con la fonte) |
| `cip_identity` (ICSNPP EtherNet/IP) | produttore, prodotto, revisione, numero di serie, tipo di dispositivo → ruolo |
| `bacnet_discovery` (ICSNPP BACnet) | il produttore dell'I-Am (chi invia Who-Is non è un dispositivo) |
| identificazione dispositivo Modbus | produttore, codice prodotto, revisione, modello |
| `modbus*`, `s7comm*`, `cotp`, `enip`, `cip*`, `bacnet*`, `dnp3*`, `iec104`, `profinet*`, `opcua*`, `omron_fins`, `ethercat`, `ge_srtp`, `hart_ip`… | il protocollo parlato da ciascun server, un ruolo dove il protocollo lo implica (S7 → PLC, DNP3/IEC 104 → RTU), flussi |

Gli host sono uniti per MAC, poi per IP. Solo gli indirizzi privati,
condivisi (100.64/10), link-local e unique-local diventano asset
(un'opzione mantiene quelli pubblici); broadcast, multicast e loopback mai.
Un **flusso** è conservato per sorgente, destinazione, porta, trasporto e
servizio, con le sue connessioni, i byte e il primo e ultimo orario; gli
import si sommano.

## Vulnerabilità

### Advisory

Documenti **CSAF 2.0** (OASIS): Siemens ProductCERT, Schneider Electric,
Rockwell Automation, gli advisory ICS di CISA e altri pubblicano i propri
advisory in questo formato. Si caricano come file, o si scaricano da un
**URL**: un documento CSAF, un feed ROLIE (i suoi 50 documenti più recenti),
l'`index.txt` di un provider, o il catalogo KEV di CISA. Un URL è **spento
finché non viene attivato**; attivo, viene letto una volta al giorno e su
richiesta, ogni richiesta attraverso la policy delle connessioni in uscita
(`internal/netguard`: niente loopback, metadati o — quando il server lo
stabilisce — indirizzi privati, verificati anche i redirect).

Da un advisory: tracking id, titolo, editore, date di rilascio; l'albero dei
prodotti appiattito a un prodotto per foglia — produttore, famiglia, nome
del prodotto, una versione esatta o un **intervallo di versioni**
(`product_version_range`, come `vers:` o come testo), gli helper di
identificazione (CPE, numeri di modello/codici d'ordine, SKU);
`full_product_names` con l'intervallo nel nome ("… versions prior to
V4.10"); le relazioni ("firmware X installed on Y") come il componente sulla
sua piattaforma; e per ogni vulnerabilità il CVE, il CWE, CVSS v3 e v4 (il
più alto di ciascuno), i prodotti affetti (noti, primo, ultimo affetto) e
corretti, i rimedi (vendor fix, mitigation, workaround…), e **KEV** quando lo
indica una minaccia di tipo exploit-status o un riferimento. Si può
importare anche il **catalogo KEV** di CISA (JSON): i suoi CVE vengono
marcati KEV ovunque compaiano. Un advisory importato di nuovo (stesso
tracking id) viene aggiornato sul posto: le decisioni sulle sue
corrispondenze restano.

### Corrispondenze

Prudenti, con le motivazioni mostrate:

1. il **produttore** deve essere quello dell'asset (normalizzato:
   maiuscole/minuscole, punteggiatura, suffissi societari, alias come
   Allen-Bradley = Rockwell); un asset senza produttore non viene associato;
2. il **prodotto**: il prodotto del CPE (70 punti), un codice d'ordine tra i
   numeri di modello del prodotto con i loro caratteri jolly (60), il
   modello uguale al nome del prodotto (50), uno che contiene l'altro (35),
   la famiglia (25), le parole significative dei nomi (20); nessuno: nessuna
   corrispondenza;
3. la **versione**: il firmware nell'intervallo affetto (+30) o uguale alla
   versione esatta (+30); fuori dall'intervallo o diverso: **nessuna
   corrispondenza**; il firmware sconosciuto o non confrontabile: nessun
   punto (il suggerimento lo mostra); "all versions": +20; nessuna versione
   nell'advisory: +15;
4. un prodotto elencato come **corretto** che l'asset è, nel suo intervallo
   o nella sua versione: nessuna corrispondenza;
5. produttore +10; un suggerimento richiede **40** punti (su 100).

Le versioni si confrontano segmento per segmento (numeri come numeri, parole
come parole, `V`, `R`, `FW` eliminati, `SP`/`HF`/`Update` come parole, un
segmento mancante inferiore a qualsiasi altro): `V2.9.4 < 2.9.7`,
`4.5 SP2 > 4.5 SP1 > 4.5`, `11.001 < 11.002`. Gli intervalli seguono la
specifica `vers` (uguale e diverso decidono da soli; il resto ordinato, un
primo `<`, un ultimo `>`, e ogni coppia `>`… `<` sono intervalli) e le forme
libere scritte dai produttori (`< V3.2`, `<= 2.9 SP1`, `All versions <
V3.0`, `V2.0 - V2.5`, `before V3.2`, `V1.1 and later`).

Una corrispondenza è **suggerita**; una persona la **conferma** o la
**scarta** (con una nota). Le corrispondenze vengono ricalcolate a ogni
import, sincronizzazione e modifica di un asset: un suggerimento che non
corrisponde più (il firmware è stato aggiornato) sparisce, una
corrispondenza confermata o scartata resta.

### Esposizione

Per una vulnerabilità su un asset, 0–100:

    CVSS × 10 × C × K × Z × R  (at most 100)

| Fattore | Valore |
|---|---|
| CVSS | v4 quando fornito, altrimenti v3; 5 quando l'advisory non ne fornisce |
| C (criticità) | 0,5 + 0,125 × (criticità − 1): 0,5 … 1 |
| K (KEV) | 1,5 per una vulnerabilità nota come sfruttata, altrimenti 1 |
| Z (zona) | 0,85 + 0,1 × lo SL-T della zona: 0,95 … 1,25 (una zona che richiede più protezione pesa di più); 1 senza zona |
| R (raggiungibilità) | 0,7 per una zona senza condotti e senza flussi da un'altra zona; 1 attraverso i condotti (o senza zona); 1,25 quando flussi da un'altra zona la raggiungono al di fuori dei condotti |

L'esposizione di un asset è quella del CVSS più alto tra le sue
vulnerabilità non scartate (KEV se ce n'è almeno una); quella di una zona è
quella del suo asset più esposto.

### Azioni di rientro

Una vulnerabilità **confermata** diventa un'azione di rientro della tabella
del modulo Assessment (`remediation_actions`, `source = vulnerability`, la
corrispondenza in `ot_match_id`): una per corrispondenza (richiederla di
nuovo la ritrova), con titolo il CVE e l'asset, descritta con l'advisory, il
CVSS, KEV, il prodotto e i rimedi; scadenza a 30 giorni per una
vulnerabilità nota come sfruttata o critica, 90 per una alta, 365
altrimenti; rischio = esposizione / 20 (la scala 0–5 delle carenze degli
assessment). Sono elencate con le azioni dell'assessment (Sicurezza OT ›
Azioni di rientro), dove i responsabili le portano avanti.

## Zone e condotti (IEC 62443-3-2)

Una **zona**: nome, descrizione, **SL-T** 1–4, sito e area, i suoi asset, il
suo riquadro sul diagramma. Un **condotto** collega due zone: nome,
**direzione** (A → B, B → A, entrambe: chi può aprire connessioni),
**regole** — servizio, porta, trasporto, ogni parte vuota significa
qualsiasi; nessuna regola: qualsiasi traffico — l'asset che lo **applica**
(un firewall), il suo SL-T, una descrizione.

Il **diagramma** (Zone e condotti): le zone come riquadri che contengono i
loro asset, i condotti come linee con frecce per la loro direzione, i flussi
tra zone senza condotto come linee rosse tratteggiate, bordi rossi per zone
e condotti con flussi non conformi, un punto rosso sugli asset con
vulnerabilità. Chi ha permessi di scrittura trascina un asset in un'altra
zona (o fuori, nell'area degli asset senza zona; da lì in una zona), sposta
e ridimensiona le zone, chiede una **disposizione automatica** (zone
collegate da condotti vicine tra loro, riquadri dimensionati per i loro
asset); la disposizione viene salvata al termine di un trascinamento. Il
diagramma si esporta in **SVG** e **PNG** con i colori del tema a schermo
(chiaro o scuro).

### Conformità

Ogni flusso dei log Zeek tra due asset di **due zone diverse** è verificato
rispetto ai condotti tra quelle zone:

| Rilievo | Quando |
|---|---|
| `no_conduit` | nessun condotto collega le due zone |
| `direction` | dei condotti le collegano, nessuno nella direzione del flusso (dalla zona del client verso quella del server) |
| `protocol_not_allowed` | esiste un condotto in quella direzione, ma nessuna delle sue regole consente il servizio, la porta e il trasporto del flusso |

All'interno di una zona tutto può comunicare; un indirizzo senza asset, o un
asset senza zona, non è ancora collocato e non viene verificato. I rilievi
sono elencati e disegnati sul diagramma; alimentano la raggiungibilità
dell'esposizione.

### Le zone degli assessment

La zona di un assessment può **fare riferimento** a una zona dell'inventario
(`zone_ref`): scelta tra le zone dell'inventario quando l'assessment viene
creato (nome, SL-T e riferimento), o collegata in seguito dal pannello della
zona. L'assessment mantiene il proprio elenco di zone — un'organizzazione
senza inventario (una solo di consulenza) funziona come prima. Lo **SL-T
passa solo con un'azione esplicita**, in entrambe le direzioni: *SL-T →
assessment* copia quello della zona dell'inventario nella zona
dell'assessment (non dopo che l'assessment è stato approvato), *Usa SL-T
dell'assessment* copia quello dell'assessment nella zona dell'inventario.
Una zona cancellata dall'inventario perde i riferimenti dagli assessment in
corso; un assessment approvato mantiene la sua istantanea com'era.

## Report

Tramite il registro dei report ([REPORTS.md](REPORTS.md)), con `params
{"assessment_id": n, "limit": n, "brief": bool}` (con un assessment: le zone
dell'inventario a cui fanno riferimento le sue zone; senza, o quando nessuna
lo fa, l'intero inventario):

| Sezione | Cosa |
|---|---|
| `ot_asset_inventory` | riquadri (asset, senza zona, fuori supporto, valori da verificare), i ruoli, la tabella degli asset |
| `ot_vulnerabilities_by_zone` | per zona: SL-T, asset, confermate e da verificare, critiche, alte, KEV, esposizione massima (tabella e grafico); le vulnerabilità per esposizione con il loro rimedio |
| `ot_zones_conduits` | il **diagramma** (disegnato nel PDF), i condotti, i flussi non conformi |

Il modello **`ot-security-inventory`** riunisce le tre sezioni (orizzontale,
nome e logo dell'organizzazione);
`GET /api/ot-assets/report.pdf?lang=&format=` lo scarica,
`POST /api/ot-assets/report` lo conserva nell'archivio dei report con un
link firmato. Il **report tecnico** dell'assessment
(`assessment-technical`) contiene le tre sezioni prima dei suoi allegati.

## API

`/api/ot-assets` (`RequireModule(ot_assets)`) e `/api/ot-zones`
(`RequireModule(ot_zones)`), entrambe con `RequireAuth` e il contesto di
organizzazione degli assessment. Le scritture richiedono chi ha permessi di
scrittura (sopra); tutti nell'organizzazione leggono.

| Metodo | Percorso | Cosa |
|---|---|---|
| GET | `/ot-assets/me` | permesso di scrittura nell'organizzazione |
| GET | `/ot-assets/options` | siti, aree, gateway, cespiti di manutenzione, macchine, zone, persone, ruoli (per i selettori) |
| GET / POST | `/ot-assets` | elenco (`q`, `role`, `zone_id`, `no_zone`, `lifecycle`, `source`, `site_id`, `min_criticality`, `vulnerable`, `pending`, `limit`, `offset`), creazione |
| GET / PUT / DELETE | `/ot-assets/:id` | l'asset con fonti, file, flussi, vulnerabilità; modifica (i campi indicati vengono bloccati); cancellazione |
| POST | `/ot-assets/:id/resolve` | `{field, source, action: accept|dismiss|unlock}` |
| POST / GET / DELETE | `/ot-assets/:id/files[/:fid]` | foto e documenti |
| GET | `/ot-assets/export.csv` | l'elenco come CSV (`;` in italiano) |
| POST | `/ot-assets/sync` | ciò che OpenEdge conosce, poi le corrispondenze |
| POST | `/ot-assets/import/preview` | multipart `file`, oppure `{filename, content}`: intestazioni, prime righe, mappatura suggerita |
| POST | `/ot-assets/import/:iid/commit` | `{mapping: {"0": "name", …}, overwrite_locked}` |
| POST | `/ot-assets/import/zeek` | multipart `files` (oppure `{files: [{filename, content}]}`), `include_public` |
| GET | `/ot-assets/imports`, `/ot-assets/flows` | import; flussi (`asset_id`, `zone_id`, `service`) |
| GET / PUT / POST | `/ot-assets/identify[/:gateway_id[/run]]` | il passo di identificazione dei gateway: elenco, `{enabled, interval_hours}`, richiesta immediata (429 entro il minuto, 400 finché è spento) |
| GET / POST / GET / DELETE | `/ot-assets/advisories[/:aid]` | advisory; import (multipart `files`, `{filename, content}` o il documento CSAF come corpo) |
| GET / POST / PUT / DELETE / POST | `/ot-assets/feeds[/:fid[/fetch]]` | URL (spenti finché non attivati), lettura immediata |
| GET | `/ot-assets/vulnerabilities` | corrispondenze (`status`, `asset_id`, `zone_id`, `advisory_id`, `min_confidence`, `kev`) |
| POST | `/ot-assets/vulnerabilities/match` | ricalcola le corrispondenze |
| PUT | `/ot-assets/vulnerabilities/:mid` | `{status: confirmed|dismissed|suggested, note}` |
| POST | `/ot-assets/vulnerabilities/:mid/action` | `{owner_id, due_at}` → l'azione di rientro |
| GET / POST | `/ot-assets/report.pdf`, `/ot-assets/report` | il report |
| GET / POST / GET / PUT / DELETE | `/ot-zones[/:id]` | zone |
| POST | `/ot-zones/assets` | `{asset_ids, zone_id}` (0: nessuna zona) |
| GET / POST / PUT / DELETE | `/ot-zones/conduits[/:cid]` | condotti |
| GET / PUT | `/ot-zones/diagram`, `/ot-zones/layout` | il diagramma; `{zones: {id: {x, y, w, h}}}` |
| GET | `/ot-zones/findings` | la conformità |
| GET | `/ot-zones/assessment-zones` | le zone degli assessment e i loro riferimenti |
| POST | `/ot-zones/:id/link`, `/ot-zones/:id/sync-sl` | `{assessment_zone_id, unlink}`; `{assessment_zone_id, direction: to_assessment|from_assessment}` |

## CLI e MCP

```bash
openedge ot sync
openedge ot import inventario.xlsx --map "Tipo=role" [--overwrite] [--dry-run]
openedge ot zeek conn.log modbus.log cip_identity.log [--include-public]
openedge ot assets --role plc --vulnerable | asset 12
openedge ot advisories ssa-123456.json icsa-26-001-01.json   # or no file: the list
openedge ot vulns --status suggested --kev | confirm 41 --note "verificato" | dismiss 42 | action 41 --owner 7
openedge ot identify | identify 3 --on --run
openedge ot zones | zone-create --name "Cella robot" --sl 2 | zone-assets 4 12 13
openedge ot conduits | conduit-create --a 1 --b 4 --direction a_to_b --rule s7comm:102/tcp --rule https
openedge ot findings
openedge ot report --lang en -o inventory.pdf | export -o assets.csv
```

Strumenti MCP: `list_ot_assets`, `sync_ot_assets`, `import_ot_assets` (testo
CSV, anteprima e poi conferma con la mappatura dell'agente),
`import_zeek_logs`, `import_csaf_advisories`, `list_ot_vulnerabilities`,
`decide_ot_vulnerability`, `create_vulnerability_action`, `list_ot_zones`,
`save_ot_zone`, `save_ot_conduit`, `check_ot_conformance`,
`identify_ot_gateway`, `export_ot_inventory_report`.

## Limiti

- Le **corrispondenze** valgono quanto l'inventario: un asset senza
  produttore o senza un'identità di prodotto non viene associato; un
  firmware sconosciuto dà suggerimenti di confidenza più bassa; gli schemi di
  versione dei produttori che non si confrontano né come numeri né come
  parole (date, hash di build) sono "non confrontabili" e lasciati a una
  persona. La corrispondenza CPE confronta produttore e prodotto, non le
  altre parti del CPE. Un `product_version_range` CSAF in forme diverse da
  `vers:` e dalle forme libere sopra è conservato come testo e non usato per
  le corrispondenze.
- **Feed**: un documento, un feed ROLIE (i 50 più recenti), un `index.txt`
  (ultime 50 righe) o il catalogo KEV; i metadati del provider
  (`provider-metadata.json`) e le firme dei documenti CSAF (`.asc`) non
  vengono letti.
- **Identificazione**: un'unità di dati per lista S7 (sufficiente per 0x0011
  e 0x001C); BACnet: al massimo 200 dispositivi per esecuzione; Modbus RTU,
  KNX, M-Bus, IEC 104 e DNP3 non hanno un passo di identificazione; i driver
  scrivono le loro letture nel database (un dispositivo edge che non lo
  raggiunge non registra nulla).
- **Zeek**: i log sono letti così come caricati (nessuna gestione della
  rotazione tra import oltre alla somma dei conteggi); i flussi sono
  conservati solo tra indirizzi d'impianto (salvo che siano inclusi gli
  indirizzi pubblici); il riconoscimento dei servizi si basa sugli
  analizzatori di Zeek e sulle porte note.
- La **conformità** verifica i flussi tra asset assegnati a zone; non
  comprende NAT, VLAN o rotte: un firewall nel mezzo è l'`enforced_by` del
  condotto, non un dispositivo attraverso cui passano i flussi.
- L'**esposizione** è un aiuto per stabilire le priorità con i fattori
  sopra, non un'analisi del rischio (nessuna probabilità, nessun impatto di
  business oltre alla criticità).
- Il diagramma è pensato per decine di zone e centinaia di asset; una zona
  con più asset di quanti ne contenga il suo riquadro mostra "+N".

## Test

- `internal/otassets` (unitari): versioni e intervalli (vers e forme
  libere), parsing CSAF su esempi nello stile di Siemens, Schneider e CISA
  (prodotti per ramo, per nome completo con l'intervallo nel nome,
  relazioni, CPE, KEV per minaccia e per riferimento, CVSS v3/v4),
  corrispondenze (codice d'ordine, alias, CPE, versioni corrette, fuori
  intervallo, firmware sconosciuto, altro produttore, dismesso), parsing
  Zeek (conn.log TSV con MAC, connessioni rifiutate, cip_identity e
  bacnet_discovery JSON, log di protocollo, indirizzi pubblici e broadcast
  esclusi, flussi), regole di unione e associazione degli asset, mappatura
  CSV/XLSX, conformità, esposizione.
- `internal/otassets` (Postgres, `OPENEDGE_TEST_DSN`): la migrazione accanto
  all'origine delle azioni di rientro di un altro blocco, sincronizzazione
  dai gateway, dispositivi BACnet, upload EtherNet/IP e letture di
  identità, la modifica di una persona mantenuta contro rilevamento e CSV con
  valori in attesa, anteprima e conferma CSV con zone, import Zeek con
  flussi, advisory associati, confermati, trasformati in un'azione di
  rientro, reimportati con la decisione mantenuta, un suggerimento sparito
  dopo un aggiornamento del firmware, zone, condotti e rilievi, disposizione,
  il collegamento con la zona di un assessment e lo SL-T in entrambe le
  direzioni (rifiutato quando approvato), il PDF in entrambe le lingue con il
  diagramma, il modello tecnico, un'altra organizzazione e un lettore
  esclusi, le impostazioni di identificazione (spente per impostazione
  predefinita, una volta al minuto, dovute in base all'intervallo).
- `internal/s7`: risposte SZL 0x0011 e 0x001C; `internal/otident`: risposte
  di identificazione dispositivo Modbus, la regola di una volta al minuto.
- `services/cli`: gli strumenti elencati, l'import CSV tramite MCP
  (anteprima, poi conferma con la mappatura dell'agente), regole e mappature
  dei condotti.
- `services/web-ui`: regole, disposizione senza sovrapposizioni, linee da
  bordo a bordo, ordinamento per connessioni (`src/lib/otAssets.test.ts`).
- `test/acceptance/ot_assets.sh` (incluso da `run.sh`): sincronizzazione dai
  gateway della prova, il passo di identificazione dalla CPU S7 di plcsim
  (SZL) e dal device object del simulatore BACnet, un CSV con il valore di
  una persona mantenuto, log Zeek con flussi, un advisory CSAF associato alla
  CPU, confermato e trasformato in un'azione di rientro, una violazione
  zona/condotto trovata, il report, la CLI e MCP, l'assessor assegnato
  all'organizzazione che scrive e l'utente del cliente che legge, un'altra
  organizzazione esclusa, il modulo spento.
