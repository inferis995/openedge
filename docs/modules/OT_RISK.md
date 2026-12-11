# Analisi del rischio OT (IEC 62443-3-2) — pacchetto Sicurezza OT

Il modulo `ot_risk` (richiede `ot_zones`) del pacchetto **Sicurezza OT e
NIS2** ([MODULES.md](../reference/MODULES.md)): l'analisi del rischio
dettagliata delle zone e dei condotti ([OT_ASSETS.md](OT_ASSETS.md)) richiesta
da IEC 62443-3-2 (ZCR 5), in modo semplice e spiegabile, accanto agli
assessment ([ASSESSMENT.md](ASSESSMENT.md)) e all'IDS passivo
([OT_IDS.md](OT_IDS.md)).

> **Cosa non è.** Un metodo per rendere il ragionamento esplicito e
> ripetibile, non un metodo certificato né un'analisi quantitativa: i numeri
> sono livelli ordinali scelti da una persona sulle scale
> dell'organizzazione; lo SL-T è un suggerimento con le sue motivazioni, la
> decisione resta a chi conosce l'impianto. La sicurezza funzionale
> (IEC 61511 / HAZOP) è un input, non qualcosa che questo sostituisce.

Codice: [`internal/otrisk`](../../internal/otrisk) (scale, il catalogo delle
minacce [`catalog/threats.json`](../../internal/otrisk/catalog/threats.json),
il calcolo, contromisure, SL-T, riesami, sezioni di report), handler in
[`internal/handlers/ot_risk.go`](../../internal/handlers/ot_risk.go), route in
[`services/core-api/ot_ids_risk.go`](../../services/core-api/ot_ids_risk.go),
UI in **Sicurezza OT › Analisi del rischio** e **Impostazioni › Moduli ›
Analisi del rischio OT**.

## Chi fa cosa

Come nel resto del pacchetto: un amministratore dell'organizzazione, un
amministratore globale e un assessor assegnato all'organizzazione scrivono;
gli altri utenti dell'organizzazione leggono. **Accettare un rischio** è un
atto personale nella propria sessione: una firma elettronica
(`ot_risk.accept`, richiesta per impostazione predefinita) quando il modulo
`esignature` del pacchetto Compliance è attivo, altrimenti un'approvazione
registrata con nome, ora e nota. Il server MCP e le chiavi API non accettano
mai un rischio (403 `signature_not_interactive`), e non esiste alcuno
strumento MCP per farlo.

## Il metodo

Per ogni **zona** o **condotto**, un rischio per scenario di minaccia:

1. **Minaccia** — dal catalogo (una ventina di minacce OT scritte per questo
   prodotto: ransomware sulla supervisione, accesso remoto dei fornitori,
   logica PLC modificata, flooding, insider, supporti rimovibili, credenziali
   predefinite, vulnerabilità note, supply chain, comandi falsificati su
   protocolli non autenticati, ARP spoofing, wireless, accesso fisico, il
   SIS, furto di progetti, cloud/IIoT, configurazione errata, obsolescenza,
   manomissione dell'orario, lacune di monitoraggio), ciascuna con
   probabilità e impatti predefiniti, il **livello dell'attaccante** che la
   porterebbe a termine (1 occasionale … 4 risorse estese, come IEC 62443-3-3
   definisce gli SL), i requisiti fondamentali (FR1–FR7) che riguarda e le
   contromisure tipiche. L'organizzazione aggiunge le proprie minacce. Uno
   scenario può anche essere scritto liberamente.
2. **Probabilità** 1–5 e **impatto** 1–5 per categoria — sicurezza delle
   persone, ambiente, produzione, finanziario, reputazione — sulle **scale**
   dell'organizzazione (ogni livello con un nome e una descrizione che
   l'organizzazione riscrive con parole proprie). L'impatto di un rischio è
   la sua categoria peggiore.
3. **Rischio intrinseco** = probabilità × impatto (1–25), in **fasce** (basso
   ≤ 4, medio ≤ 9, alto ≤ 16, critico ≤ 25 per impostazione predefinita;
   rinominabili e spostabili dall'organizzazione).
4. Le **contromisure** abbassano la probabilità (prevenzione, rilevazione) o
   l'impatto (contenimento, ripristino) di uno o due livelli, mai sotto 1.
   Ciascuna indica se **conta ora e perché**:

   | Tipo | In vigore quando |
   |---|---|
   | `assessment` | la risposta collegata di un assessment è "sì" (credito pieno); "parziale" (un livello in meno); altrimenti no — le risposte proposte sono quelle degli assessment le cui zone fanno riferimento alla zona, e le risposte a livello di organizzazione dell'assessment più recente |
   | `vulnerability` | l'azione di rientro della vulnerabilità confermata collegata è completata, oppure la corrispondenza è stata scartata |
   | `ids` | il modulo IDS è attivo e un sensore ha visto un asset della zona (o delle zone di un condotto) nelle ultime 24 ore |
   | `manual` | sempre: una persona la dichiara |

5. **Rischio residuo** = la probabilità abbassata × l'impatto abbassato,
   confrontato con il livello **tollerabile** (6 per impostazione
   predefinita).
6. **Fattori aggravanti**: vulnerabilità confermate nella zona non ancora
   risolte, note come sfruttate (KEV) o critiche (CVSS ≥ 9), suggeriscono un
   livello in più di probabilità (mostrato, non applicato).
7. **Trattamento**: ridurre (con **azioni di trattamento** tra le azioni di
   rientro del pacchetto, `source = risk`, scadenza a 30 giorni per un
   residuo critico, 90 alto, 180 medio, 365 altrimenti), accettare,
   trasferire, evitare. Un rischio sopra il livello tollerabile senza azioni
   aperte né un'accettazione valida è **da decidere**.
8. L'**accettazione** vale per il rischio residuo così com'era quando è
   stato accettato, fino a una data (il periodo di riesame, 12 mesi per
   impostazione predefinita): quando il residuo cambia (una contromisura
   smette di contare, compare una vulnerabilità), l'accettazione **decade** e
   lo segnala.

Ogni rischio mostra come è stato calcolato (`inherent = 4 × 5 = 20
(critical)`, `−1 likelihood: …`, `residual = 3 × 3 = 9 (medium)`).

## SL-T dal rischio

Per ogni zona (con i condotti che la raggiungono), lo SL-T richiesto dai suoi
rischi, dal rischio **intrinseco** (le contromisure sono ciò che lo SL-T deve
imporre) e dal livello dell'attaccante della minaccia:

| Fascia intrinseca | SL-T |
|---|---|
| basso | 1 |
| medio | il livello dell'attaccante, fino a 2 |
| alto | il livello dell'attaccante |
| critico | il livello dell'attaccante, almeno 3 |

Il suggerimento della zona è il più alto tra i suoi rischi, con il rischio
che lo determina e il ragionamento di ciascun rischio; confrontato con lo
SL-T della zona è *da alzare*, *coerente* o *sopra quanto richiesto dal
rischio*. Chi ha permessi di scrittura lo applica alla zona con un clic (lo
SL-T della zona passa poi alle zone degli assessment solo su richiesta, come
in [OT_ASSETS.md](OT_ASSETS.md)). Le fasce personalizzate corrispondono alle
quattro in base alla loro posizione.

## Registro, mappa di calore, andamento

- Il **registro**: ogni rischio, a partire dal residuo peggiore, con zona o
  condotto, scenario, probabilità × impatto, intrinseco e residuo,
  trattamento, azioni, accettazione (valida, decaduta) o *da decidere*.
- La **mappa di calore**: 5 × 5 (righe di probabilità, colonne di impatto),
  intrinseco e residuo affiancati, ogni cella con il suo conteggio e i suoi
  rischi.
- I **riesami** congelano il registro (i punteggi di ogni rischio, i
  conteggi per fascia, le somme); l'**andamento** mostra le somme del rischio
  intrinseco e residuo e i rischi sopra il livello tollerabile riesame dopo
  riesame, con il registro attuale come ultimo punto.

## Report

Tramite il registro dei report ([REPORTS.md](REPORTS.md)), con `params
{"assessment_id": n, "limit": n}` (con un assessment: i rischi delle zone di
inventario a cui fanno riferimento le sue zone):

| Sezione | Cosa |
|---|---|
| `ot_risk_heatmap` | le due mappe di calore (disegnate nel PDF, colorate per fascia) e lo SL-T suggerito per zona con il rischio determinante |
| `ot_risk_register` | riquadri (rischi, intrinseco alto o critico, residuo sopra il tollerabile, accettati) e il registro |

Il modello **`ot-risk-assessment`** le riunisce (orizzontale);
`GET /api/ot-risk/report.pdf?lang=&format=` lo scarica,
`POST /api/ot-risk/report` lo conserva in archivio con un link firmato. Il
**report tecnico** dell'assessment (`assessment-technical`) contiene entrambe
le sezioni dopo quelle dell'inventario, prima dei suoi allegati.

## API

`/api/ot-risk` (`RequireModule(ot_risk)`, `RequireAuth`, il contesto di
organizzazione degli assessment).

| Metodo | Percorso | Cosa |
|---|---|---|
| GET | `/ot-risk/me` | permesso di scrittura |
| GET / PUT | `/ot-risk/settings` | le scale: `likelihood` (5 livelli), `impacts` (categorie con 5 livelli), `bands`, `tolerable`, `review_months` |
| GET / POST / PUT / DELETE | `/ot-risk/threats[/:tid]` | il catalogo e le minacce dell'organizzazione (`ORG-01`…) |
| GET / POST | `/ot-risk/risks` | il registro (`zone_id`, `conduit_id`, `band`, `status`, `q`) con il suo riepilogo; creazione (`zone_id` o `conduit_id`, `threat_key`, `title`, `scenario`, `consequences`, `likelihood`, `impacts`, `countermeasures`, `treatment`, `owner_id`; ciò che manca viene dalla minaccia) |
| GET / PUT / DELETE | `/ot-risk/risks/:rid` | un rischio con il suo calcolo e le sue azioni |
| POST | `/ot-risk/risks/:rid/accept` | `{note, until}`: l'accettazione di una persona (firma quando richiesta) |
| POST | `/ot-risk/risks/:rid/revoke` | la ritira |
| POST | `/ot-risk/risks/:rid/actions` | `{title, owner_id, due_at}` → un'azione di rientro |
| GET | `/ot-risk/countermeasure-options` | `zone_id` o `conduit_id`: risposte, vulnerabilità, copertura IDS da collegare |
| GET | `/ot-risk/heatmap` | intrinseco e residuo (`zone_id`) |
| GET / POST | `/ot-risk/sl`, `/ot-risk/sl/:zid/apply` | i suggerimenti; applicarne uno |
| GET / POST / GET | `/ot-risk/reviews[/:vid]` | l'andamento; congelare un riesame; un riesame |
| GET / POST | `/ot-risk/report.pdf`, `/ot-risk/report` | il report |

## CLI e MCP

```bash
openedge ot risks --zone 4 | risk 7 | threats | heatmap | risk-sl
openedge ot risk-create --zone 4 --threat T03 --likelihood 2 --impacts "production=4,safety=4"
openedge ot risk-action 7 --owner 12 | risk-review --title "Riesame 2026" | risk-report --lang en -o rischio.pdf
```

Strumenti MCP: `list_ot_risks`, `list_ot_risk_threats`, `save_ot_risk`,
`get_ot_risk_overview`, `create_ot_risk_action`, `export_ot_risk_report`.
Nessuno accetta un rischio.

## Limiti

- Scale ordinali moltiplicate: un 4 × 2 e un 2 × 4 hanno lo stesso
  punteggio; il significato è dato dalle fasce, non dai numeri. I crediti
  delle contromisure sono il giudizio di una persona (uno o due livelli),
  verificati sui fatti solo per i tipi collegati.
- La regola dello SL-T è una lettura ragionevole di IEC 62443-3-2 ZCR 5,
  scritta in modo da poter essere discussa; non sostituisce il requisito
  dello standard di documentare il ragionamento per ogni zona.
- La risposta di un assessment conta per come è ora, a qualunque assessment
  appartenga (anche uno firmato); la copertura IDS dice che un sensore vede
  la zona, non che ogni percorso verso di essa sia sorvegliato.
- Le scale sono per organizzazione; cambiarle ricalcola ogni rischio (i
  riesami mantengono i punteggi che hanno congelato).

## Test

- `internal/otrisk` (unitari): il catalogo completo in entrambe le lingue, la
  validazione delle scale, fasce e fasce personalizzate, intrinseco e residuo
  con contromisure in vigore e non, mai sotto 1, la regola dello SL-T, la
  mappa di calore, i suggerimenti delle zone.
- `internal/otrisk` (Postgres): un rischio da una minaccia su una zona, un
  lettore e un rischio senza zona rifiutati, le opzioni di contromisura (la
  risposta di un assessment tramite il riferimento della zona, la copertura
  IDS), la risposta che conta e poi no ("parziale"), accettazione poi decaduta
  quando il residuo cambia, revocata, un'azione di trattamento tra le azioni
  di rientro, lo SL-T suggerito (SIS, attaccante 4) e applicato, un riesame e
  l'andamento, la minaccia propria dell'organizzazione, una vulnerabilità KEV
  come fattore aggravante e la sua risoluzione come contromisura, un'altra
  organizzazione esclusa, PDF ed Excel in entrambe le lingue, le sezioni del
  modello tecnico.
- `services/web-ui`: l'anteprima del residuo, fasce personalizzate,
  intervalli orari (`src/lib/otIdsRisk.test.ts`).
