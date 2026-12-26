# Assessment: NIS2 e IEC 62443 (pacchetto Sicurezza OT)

Il pacchetto **Sicurezza OT e NIS2** (`ot_security` in
[MODULES.md](../reference/MODULES.md)) parte da un modulo, `assessment`:
assessment di sicurezza OT di un'organizzazione, condotti dentro OpenEdge da
un integratore o un consulente, per un cliente che usa OpenEdge sui propri
impianti o per un'organizzazione creata solo per contenere il suo
assessment.

> **Cosa non è.** Un assessment eseguito con questo modulo è una valutazione
> tecnica e organizzativa basata su interviste ed evidenze campionarie. **Non
> è una consulenza legale**, né una certificazione di conformità alla
> Direttiva NIS2 o al D.Lgs. 138/2024, né una certificazione IEC 62443 (che
> richiede una valutazione da parte di un organismo di certificazione). I
> cataloghi indicano dove i loro riferimenti non hanno potuto essere
> verificati (vedi [Cataloghi e fonti](#cataloghi-e-fonti)).

Codice: [`internal/assessment`](../../internal/assessment) (cataloghi,
punteggio, istantanea, store, sezioni di report, export), tabelle in
[`internal/db/assessment.go`](../../internal/db/assessment.go), handler in
[`internal/handlers/assessment.go`](../../internal/handlers/assessment.go),
route in [`services/core-api/assessment.go`](../../services/core-api/assessment.go),
CLI e MCP in [`services/cli/cmd/assessment.go`](../../services/cli/cmd/assessment.go),
UI sotto **Sicurezza OT** nel menu.

Il secondo blocco del pacchetto aggiunge l'inventario degli asset OT con le
loro vulnerabilità e le zone e i condotti IEC 62443-3-2
([OT_ASSETS.md](OT_ASSETS.md)): la zona di un assessment può fare
riferimento a una zona dell'inventario (`zone_ref`, scelta alla creazione
dell'assessment o collegata dalla zona), con lo SL-T che passa tra le due
solo su richiesta; il report tecnico contiene l'inventario, le vulnerabilità
per zona e il diagramma delle zone; le vulnerabilità confermate diventano
azioni di rientro (`source = vulnerability`). Il terzo blocco aggiunge la
procedura NIS2 per gli incidenti a 24/72 ore e l'esportazione SIEM (moduli
`nis2_incidents`, [NIS2_INCIDENTS.md](NIS2_INCIDENTS.md), e `siem_export`,
[SIEM.md](SIEM.md)): le azioni di risposta di un incidente sono azioni di
rientro con `source = 'incident'`, escluse dall'elenco delle azioni
dell'assessment, e le sue lezioni apprese indicano l'assessment e le domande
di cui ha rivelato le carenze. L'ultimo blocco aggiunge il monitoraggio
passivo della rete ([OT_IDS.md](OT_IDS.md)) e l'analisi del rischio di zone e
condotti ([OT_RISK.md](OT_RISK.md)): la risposta di un assessment può essere
la contromisura di un rischio (conta finché è "sì"), il report tecnico
contiene la mappa di calore con lo SL-T suggerito e il registro dei rischi,
le azioni di trattamento sono azioni di rientro (`source = risk`). Una
risposta porta dei `links` (asset, zone, evidenze della piattaforma).

## Chi fa cosa

| Chi | Cosa |
|---|---|
| Amministratore globale | tutto, in qualsiasi organizzazione; assegna gli assessor alle organizzazioni |
| L'amministratore di un'organizzazione | conduce gli assessment della sua organizzazione; assegna i propri utenti come assessor |
| **Assessor** (`role = assessor`) | conduce gli assessment delle organizzazioni a cui è **assegnato**, e della propria organizzazione se ne ha una; altrove è un utente normale |
| Un utente assegnato come assessor | lo stesso, nell'organizzazione a cui è assegnato |
| Gli altri utenti dell'organizzazione | leggono gli assessment e i loro risultati, scaricano i report, commentano; il responsabile di un'azione di rientro ne aggiorna lo stato |

Il ruolo **assessor** è un ruolo utente come `admin` e `user` (Impostazioni ›
Utenti). Un assessor appartiene di solito all'organizzazione della società di
consulenza, o a nessuna; un amministratore globale lo assegna alle
organizzazioni dei clienti (**Impostazioni › Moduli › Assessment ›
Valutatori**, `POST /api/assessments/assignments`). L'assegnazione apre le
**route degli assessment** di quell'organizzazione (`X-Organization-ID`) e
nient'altro: tag, allarmi e dashboard del cliente gli restano chiusi.

Ogni query è limitata per organizzazione; gli id di un'altra organizzazione
rispondono 404.

## Ciclo di vita

1. **Creazione**: titolo, framework, zone con il loro livello di sicurezza
   obiettivo (SL-T 1–4, per IEC 62443), perimetro (siti, aree, linee, una
   descrizione), lingua dei report (it/en), lead assessor e assessor. Ogni
   framework è **copiato** nell'assessment così com'è ora, con le domande
   proprie dell'organizzazione. Per il catalogo delle misure di base ACN si
   sceglie anche il **tipo di soggetto** (importante o essenziale): è
   proposto quello del profilo NIS2 dell'organizzazione
   ([NIS2_INCIDENTS.md](NIS2_INCIDENTS.md)), importante se il profilo non lo
   indica, e nell'assessment entrano solo i requisiti di quel tipo.
2. **Intervista** (`/assessments/{id}/interview`): una domanda alla volta —
   vedi [L'intervista](#lintervista).
3. **Revisione**: *Invia in revisione* blocca le risposte; *Riapri* lo
   rimanda indietro.
4. **Approvazione e congelamento**: con il modulo `esignature` del pacchetto
   Compliance attivo, una **firma elettronica** (`assessment.approve`,
   richiesta per impostazione predefinita, significati
   approvato/revisionato/responsabile; si può impostare la regola dei quattro
   occhi in modo che il lead assessor non possa approvarlo); altrimenti una
   semplice approvazione da parte di chi lo congela, con una nota. Solo una
   persona nella propria sessione approva: il server MCP, le chiavi API e i
   token delegati sono rifiutati.
5. **Congelato**: un'istantanea immutabile (sotto); nulla dell'assessment
   cambia più (il database lo rifiuta); non viene mai cancellato.
6. **Nuovo assessment**: un nuovo assessment con lo stesso perimetro, le
   stesse zone e gli stessi framework (alla versione fornita ora, con le
   domande attuali dell'organizzazione), le risposte precedenti **riportate**
   come punto di partenza (marcate *riportata* finché non ricevono una nuova
   risposta, così l'intervista è rapida), e un **delta** rispetto al
   precedente.

### L'istantanea

Il congelamento scrive, in un'unica transazione:

- il JSON canonico dell'assessment (`openedge-assessment-v1`): numero,
  titolo, perimetro, metodo, assessor, i framework con lo SHA-256 della copia
  del catalogo usata, zone, ogni risposta, l'elenco delle evidenze con lo
  SHA-256 di ogni file, i punteggi, l'approvazione, l'orario;
- il suo hash: `SHA-256("openedge-assessment-v1\n" ‖ prev_hash ‖ "\n" ‖ JSON)`,
  dove `prev_hash` è l'hash dell'istantanea precedente dell'organizzazione
  (64 zeri per la prima): gli assessment dell'organizzazione formano una
  catena;
- un record di audit `assessment.freeze` i cui dettagli riportano quell'hash,
  così l'hash entra nella **catena propria dell'audit trail**
  ([COMPLIANCE.md](COMPLIANCE.md)); l'istantanea conserva il numero di
  sequenza e l'hash del record di audit.

`GET /api/assessments/snapshots/verify` percorre le istantanee
dell'organizzazione: il contenuto di ciascuna deve dare il suo hash,
collegarsi alla precedente ed essere nell'audit trail. Un'istantanea
modificata alle spalle del database viene indicata (`hash_mismatch`,
`link_mismatch`, `content_mismatch`). Le istantanee sono solo in aggiunta (un
trigger rifiuta gli aggiornamenti); risposte, commenti, evidenze, zone e
framework di un assessment congelato non possono essere scritti.

## L'intervista

Pensata per un tablet in un impianto e per una tastiera in una sala
riunioni:

- una domanda alla volta: riferimenti (quelli incerti marcati *da
  verificare*), la domanda, i pulsanti di risposta, *come valutare*, le
  evidenze attese e il suggerimento di rientro, note, foto e file, commenti;
  l'elenco delle domande per framework, zona e dominio con il loro stato;
  l'avanzamento; un filtro (tutte, da valutare, segnalate);
- **tastiera**: `Y`/`S` sì, `P` parziale, `N` no, `X`/`A` non applicabile,
  `0`–`5` maturità, `→` `J` `Invio` successiva, `←` `K` precedente, `U`
  prossima da valutare, `F` segnala, `-` salta, `E` note, `Esc` esce da un
  campo, `Ctrl+Invio` successiva da un campo, `?` aiuto; dopo una risposta
  passa da sé alla successiva (disattivabile);
- **salvataggio automatico e offline**: le risposte vanno in una coda in
  uscita sul dispositivo (`localStorage`) e sono inviate in background, unite
  per domanda, con nuovi tentativi (1 s … 1 min); foto e file sono conservati
  in IndexedDB quando manca la rete e caricati con un id client (un nuovo
  tentativo salva il file una sola volta). L'intervista stessa è conservata
  sul dispositivo, così si apre senza rete. L'intestazione indica *Salvato*,
  *Salvataggio…* o *Offline · N in attesa*;
- **più assessor** contemporaneamente: ogni risposta porta l'orario in cui è
  stata data sul dispositivo; una risposta più vecchia di quella già sul
  server non viene applicata e torna come conflitto (vince l'ultima risposta
  data);
- la fotocamera (`capture`) per le foto di quadri, etichette, schermate;
- per un requisito ACN, il codice e il titolo della misura sopra il testo
  dell'allegato e **Evidenze in OpenEdge**: le pagine della piattaforma in cui
  l'evidenza potrebbe trovarsi (inventario degli asset, incidenti, analisi
  del rischio, backup…), solo dei moduli attivi per l'organizzazione. Sono un
  promemoria: non rispondono alla domanda. Un assessor esterno, che in quelle
  pagine non può entrare, ne vede il nome senza collegamento.

## Punteggio

Per una risposta: **s** = 1 per *sì*, 0,5 per *parziale*, 0 per *no*; una
domanda di maturità: livello / 5. *Non applicabile*, le domande saltate e
quelle senza risposta non contano. Ogni domanda ha un **peso** 1–5.

| Indicatore | Formula |
|---|---|
| Conformità % (dominio, framework, zona, complessiva) | Σ (peso × s) / Σ peso × 100, sulle domande con risposta |
| Maturità 0–5 | Σ (peso × m) / Σ peso, m = la maturità registrata, oppure 5 × s |
| Copertura % | (con risposta + non applicabili) / applicabili × 100 |
| Carenza di una domanda | 1 − s (quando s < 1) |
| **Rischio** di una carenza | peso × carenza (0–5): alto ≥ 3, medio ≥ 1,5, basso sotto |
| **SL-A** di un FR in una zona (IEC 62443-3-3) | il livello più alto L ≤ SL-T tale che ogni requisito (SR/RE) dell'FR con livello ≤ L sia soddisfatto — *sì*, *non applicabile* o maturità ≥ 4 |
| Orizzonte di una carenza | impegno basso → interventi rapidi (≤ 1 mese), medio → entro 3 mesi, alto → entro 12 mesi |
| Stima dell'impegno | 2, 8, 25 giorni-persona per una carenza piena di impegno basso, medio, alto; × la carenza |

Le carenze sono elencate per rischio, poi peso, poi a partire dall'impegno
più basso. Una risposta può portare una maturità anche su una domanda
sì/parziale/no (mostrata, usata nell'indicatore di maturità). Le domande
applicabili di una zona IEC 62443-3-3 sono quelle fino al suo SL-T: a una
zona SL 2 non vengono chiesti i miglioramenti di SL 3 e SL 4.

Per il catalogo ACN il dato da guardare non è la percentuale, che è una media
pesata nostra, ma il conteggio dei **requisiti soddisfatti** (*sì*, o maturità
≥ 4) sul totale del tipo di soggetto (87 o 116), con quelli parziali, non
soddisfatti, non applicabili e ancora da valutare contati a parte
(`requirements` nel punteggio del framework).

Le stime di impegno sono stime di pianificazione da confermare con il
cliente, non preventivi.

## Cataloghi e fonti

I cataloghi sono file YAML incorporati nel binario
([`internal/assessment/catalogs`](../../internal/assessment/catalogs)),
caricati e validati all'avvio (un catalogo che non supera la validazione
ferma il server: chiavi, versioni, id unici, entrambe le lingue di ogni
testo, pesi, tipi di risposta, classi di impegno/costo, riferimenti a fonti
dichiarate, livelli). Ogni domanda ha: id, riferimenti al framework, dominio,
peso, tipo di risposta (`ynp`: sì/parziale/no/n.a. con una maturità
facoltativa, oppure `maturity` 0–5), domanda, guida, evidenze attese,
suggerimento di rientro (italiano e inglese), classe di impegno e di costo
e, per IEC 62443, il livello da cui si applica. Una nuova versione di un
catalogo non richiede migrazioni: un assessment mantiene la copia con cui è
stato creato; un nuovo assessment prende quella nuova, riportando le risposte
per id (e per gli id che una domanda `replaces`).

Un'organizzazione aggiunge le proprie domande a un framework (Impostazioni ›
Moduli › Assessment; gli id iniziano con `C-`): vengono aggiunte agli
assessment creati in seguito, in un dominio del framework o in *Domande
dell'organizzazione*.

### NIS2 (`nis2`, 39 domande)

Domini: governance (art. 20), le dieci misure dell'art. 21(2)(a)–(j), la
notifica degli incidenti significativi (art. 23), ambito e obblighi
nazionali.

| Fonte | Uso | Certezza |
|---|---|---|
| Direttiva (UE) 2022/2555, GU L 333 del 27.12.2022 | art. 2, 3, 12, 20(1)–(2), 21(1)–(4), 23(1), 23(3), 23(4)(a)–(d) | verificati sul testo |
| D.Lgs. 4 settembre 2024, n. 138 | art. 23 (organi di amministrazione), 24 (misure di gestione del rischio), 25 (notifica degli incidenti) | articoli verificati; art. 7 (c. 1, 4 e 7) e art. 30 (c. 1), il calendario annuale degli adempimenti chiesto da `NIS2-S-02`, verificati sul testo vigente; **numerazione dei commi degli altri articoli da verificare**; art. 3 e allegati **marcati come incerti** |
| Determinazioni ACN sulle specifiche di base (n. 164179/2025; n. 379907/2025, applicabile dal 15 gennaio 2026) | misure di base per i soggetti importanti (allegato 1) ed essenziali (allegato 2), incidenti significativi di base (allegati 3–4) | i requisiti degli allegati 1 e 2 sono nel catalogo `acn_base` (sotto), non in questo; il riferimento agli allegati 3–4 è marcato come incerto |
| Framework Nazionale per la Cybersecurity e la Data Protection (2025) / NIST CSF 2.0 | categorie (GV.OC, GV.RM, GV.RR, GV.PO, GV.OV, GV.SC, ID.AM, ID.RA, ID.IM, PR.AA, PR.AT, PR.DS, PR.PS, PR.IR, DE.CM, DE.AE, RS.MA, RS.AN, RS.CO, RC.RP, RC.CO) | solo a livello di categoria |
| Regolamento di esecuzione (UE) 2024/2690 | sezioni dell'allegato come guida di buona pratica | vincolante solo per i tipi di soggetto del suo art. 1; **numeri di sezione da verificare** |

Tre domande portano un riferimento incerto; le note del catalogo e i
report lo segnalano. Il punteggio di questo catalogo **non misura** il
rispetto delle misure di base ACN, e i report e le pagine lo dicono accanto
alla percentuale. Formulazione, guida e rientro sono nostri, scritti per
un'organizzazione industriale (PLC, SCADA, accesso remoto dei costruttori,
backup dei programmi).

### Misure di sicurezza di base ACN (`acn_base`, 116 requisiti)

Le misure degli allegati 1 e 2 alla determinazione ACN n. 379907/2025, **una
domanda per requisito**: 87 requisiti in 37 misure per i soggetti importanti,
116 in 43 misure per gli essenziali. L'allegato 2 contiene tutti i requisiti
dell'allegato 1 con lo stesso numero e lo stesso testo: ogni domanda indica a
chi si applica (`applies_to`) e l'assessment prende solo quelle del suo tipo
di soggetto. L'id è la misura con il numero del punto: `ACN-GV.PO-01-1` è il
punto 1 della misura GV.PO-01.

| Che cosa | Da dove viene |
|---|---|
| Testo italiano dei requisiti, titoli delle misure, tipo di soggetto | gli allegati pubblicati da ACN ([allegato 1 v2](https://www.acn.gov.it/portale/documents/d/guest/allegato-1-v2), [allegato 2 v2](https://www.acn.gov.it/portale/documents/d/guest/allegato-2-v2), PDF del 19 dicembre 2025), riportati alla lettera, refusi compresi; letti da una copia pubblica che ne registra indirizzo ACN e SHA-256 |
| Conteggi, misure dei soli essenziali, documenti da approvare | controllati anche sulla guida alla lettura di ACN (v2.0) |
| Testo inglese | traduzione nostra, non ufficiale: fa fede solo l'italiano |
| Indicazioni, evidenze attese, interventi, pesi, impegno e costo | nostri, pensati per un'azienda con impianti industriali |
| Articolato della determinazione | **da verificare** (letti gli allegati e la guida, non gli articoli) |

**Come controllare un requisito.** Scaricare l'allegato da ACN e confrontarne
lo SHA-256 con quello scritto in testa a
[`acn_base.yaml`](../../internal/assessment/catalogs/acn_base.yaml): se è lo
stesso file, il punto *n* della misura *X* deve coincidere parola per parola
con la domanda `ACN-X-n`
(`openedge assessment frameworks acn_base` le elenca). Se è diverso, ACN ha
pubblicato una nuova versione: va riletta e il catalogo aggiornato insieme
alla sua `version`. Un test tiene l'impronta di tutti i testi citati: nessuno
può cambiarne uno per sbaglio.

I termini per attuare le misure sono nelle note del catalogo. Compilare
questo catalogo è un'autovalutazione: non è una certificazione né
un'attestazione di conformità.

### IEC 62443-3-3 (`iec62443_3_3`, 100 domande, per zona)

Ogni system requirement SR 1.1–7.8 e i suoi requirement enhancement, per
foundational requirement FR1–FR7, ciascuno al livello di sicurezza da cui si
applica (SL 1–4). **Sono citati solo gli identificativi SR/RE e i titoli
brevi; la formulazione è nostra**: il testo dello standard è protetto da
copyright e va letto in una copia con licenza. L'assegnazione di ogni SR/RE
a un livello segue la nostra lettura della tabella di allocazione dello
standard; le otto voci meno certe (SR 2.6, 2.11, 3.3 RE 2, 3.4, 3.7, 3.8,
3.9, 4.2) sono marcate *da verificare*. Zone e SL-T seguono IEC 62443-3-2.

### Verifica rapida (`quickcheck`, 30 domande)

Per un primo incontro: governance, asset, rete, accessi, protezione, backup,
rilevamento e incidenti, fornitori; ogni domanda fa riferimento alla misura
NIS2 o al requisito IEC 62443-3-3 che anticipa. Le risposte sono
dichiarazioni dell'intervistato, da verificare in un assessment completo.

## Report ed export

Tramite il registro dei report ([REPORTS.md](REPORTS.md)): undici tipi di
sezione (`assessment_overview`, `assessment_summary`, `assessment_domains`,
`assessment_requirements`, `assessment_sl`, `assessment_gaps`, `assessment_roadmap`,
`assessment_delta`, `assessment_method`, `assessment_answers`,
`assessment_evidence`, con `params {"assessment_id": n, "limit": n,
"brief": bool}`) e due modelli forniti:

- **`assessment-executive`** — la sintesi direzionale: perimetro e metodo, la
  sintesi in parole e riquadri, conformità per dominio (radar), SL-A contro
  SL-T per FR e zona (radar e tabelle), le 10 carenze principali, il piano di
  rientro, il confronto con l'assessment precedente, i limiti;
- **`assessment-technical`** — il report tecnico: tutto, con le fonti, ogni
  carenza, e gli allegati di tutte le risposte (riferimenti, risposta, note,
  numero di evidenze) e delle evidenze (file, domanda, dimensione, SHA-256).

Con il catalogo delle misure di base ACN entrambi hanno la sezione
`assessment_requirements`: quanti requisiti sono soddisfatti sul totale del
tipo di soggetto e, nel report tecnico, la tabella misura › requisito › stato
› evidenza; in quello direzionale il conteggio per categoria. Senza quel
catalogo la sezione non compare.

Entrambi hanno il nome e il logo dell'organizzazione in copertina
(impostazioni dell'organizzazione), una riga di stato (bozza o approvato, da
chi, e l'hash dell'istantanea), in italiano o in inglese.
`GET /api/assessments/{id}/report.pdf?kind=executive|technical&lang=it|en&format=pdf|xlsx`
ne scarica uno; `POST /api/assessments/{id}/report` lo mette nell'archivio
dei report con un link firmato (ciò che la CLI e il server MCP consegnano a
una persona). Ogni generazione è registrata nell'audit (`report.generate`,
con lo SHA-256 dei file).

Export: `export.csv?what=answers|gaps` (UTF-8 con BOM, `;` in italiano),
`export.xlsx` (sintesi, domini, SL, carenze, risposte, evidenze, azioni —
numeri veri, filtri, intestazione bloccata) ed `export.json` (formato
`openedge-assessment-export-v1`: organizzazione, assessment, framework con
fonti, zone, sintesi direzionale, punteggi, ogni domanda con la sua
risposta, evidenze, azioni, delta, istantanea) per i modelli di documento
propri dell'organizzazione.

## Azioni di rientro

Ogni carenza può diventare un'**azione di rientro** (responsabile, scadenza,
stato aperta/in corso/completata/annullata, orizzonte, rischio, impegno,
note): una per carenza (chiederla di nuovo la ritrova), con scadenza secondo
l'orizzonte della carenza (30, 90, 365 giorni). Il responsabile deve essere
un utente dell'organizzazione o uno dei suoi assessor; il responsabile
aggiorna lo stato, assessor e amministratori modificano il resto. Le azioni
si creano anche a mano.

Perché non azioni CAPA od ordini di lavoro CMMS: un'azione CAPA richiede una
CAPA e il suo 8D (modulo `quality_nc`), un ordine di lavoro un cespite e il
modulo di manutenzione. Nessuno dei due si adatta a una carenza di
governance di un'organizzazione che potrebbe non usare nessun altro modulo —
un'organizzazione solo di consulenza. `remediation_actions` è generica (il
suo `source` indica da dove proviene un'azione) e conterrà anche le azioni
delle vulnerabilità e degli incidenti dei blocchi successivi.

## Dashboard

**Sicurezza OT › Assessment NIS2 / IEC 62443**: per l'organizzazione,
conformità, maturità, carenze (rischio alto), azioni aperte e scadute
dell'ultimo assessment, l'andamento degli assessment approvati; per un
amministratore globale o un assessor con più clienti, una tabella **per
cliente** e l'andamento di ciascuno
(`GET /api/assessments/dashboard?scope=all`).

## API

Tutto sotto `/api/assessments`, `RequireAuth`, il contesto di organizzazione
(con l'assegnazione dell'assessor) e `RequireModule(assessment)`.

| Metodo | Percorso | Chi | Cosa |
|---|---|---|---|
| GET | `/me` | tutti | ruolo, permesso di scrittura nell'organizzazione, le organizzazioni in cui il chiamante può lavorare, `entity_type` del profilo NIS2 |
| GET | `/frameworks`, `/frameworks/:key` | tutti | cataloghi (con le domande dell'organizzazione) |
| GET | `/dashboard?scope=all` | tutti | per cliente |
| GET | `/snapshots/verify` | tutti | la catena delle istantanee |
| GET / POST / DELETE | `/assignments[/:user_id]` | tutti / admin / admin | assessor |
| GET / POST / PUT / DELETE | `/custom-questions[/:cid]` | tutti / chi scrive | le domande dell'organizzazione |
| GET | `/people` | tutti | a chi si può assegnare un'azione |
| GET / POST / PUT / DELETE | `/actions[/:aid]` | tutti / chi scrive / chi scrive e responsabile / chi scrive | azioni di rientro |
| GET / POST | `` | tutti / chi scrive | elenco, creazione (`entity_type`: `important` o `essential`, per `acn_base`; altrimenti quello del profilo NIS2) |
| GET / PUT / DELETE | `/:id` | tutti / chi scrive / admin | cancellazione solo se non congelato |
| GET | `/:id/interview` | tutti | assessment, framework, zone, risposte, punteggio e `evidence_modules` (i moduli attivi le cui pagine possono contenere evidenze) in una chiamata |
| PUT | `/:id/answers` | chi scrive | `{answers: [{framework, question_id, zone_id, value, maturity, notes, flagged, skipped, client_at}]}`, al massimo 500 |
| GET | `/:id/score`, `/:id/gaps`, `/:id/delta`, `/:id/snapshot` | tutti | |
| POST | `/:id/actions` | chi scrive | azioni dalle carenze `{keys, owner_id, min_risk}` |
| GET / POST | `/:id/comments` | tutti | |
| GET / POST / GET / DELETE | `/:id/evidence[/:eid]` | tutti / chi scrive / tutti / chi scrive | multipart `file`, `framework`, `question_id`, `zone_id`, `note`, `client_id`; ≤ 25 MB; foto, PDF, testo, CSV, Office, zip (SVG, HTML ed eseguibili rifiutati) |
| POST | `/:id/submit`, `/:id/reopen`, `/:id/reassess` | chi scrive | |
| POST | `/:id/freeze` | chi scrive, di persona | `{note, signature?}` |
| GET | `/:id/report.pdf` | tutti | `kind`, `lang`, `format` |
| POST | `/:id/report` | chi scrive | nell'archivio dei report |
| GET | `/:id/export.csv`, `.xlsx`, `.json` | tutti | |

## CLI e MCP

```bash
openedge assessment frameworks [nis2|acn_base|iec62443_3_3|quickcheck]
openedge assessment create --title "NIS2 Nola" --frameworks nis2,iec62443_3_3 --zone "Cella robot:2" --zone "Rete di controllo:3"
openedge assessment create --title "Misure di base ACN" --frameworks acn_base --entity essential   # senza --entity: il profilo NIS2
openedge assessment answer 12 -f answers.csv          # framework;question_id;zone;value;maturity;notes (or JSON)
openedge assessment answer 12 --question NIS2-GOV-01 --value no --notes "nessuna delibera"
openedge assessment score 12 | gaps 12 | delta 13
openedge assessment submit 12 | reopen 12 | reassess 12
openedge assessment report 12 --kind executive --lang en -o sintesi.pdf
openedge assessment export 12 --format xlsx -o assessment.xlsx
openedge assessment actions --assessment 12 | actions-from-gaps 12 --owner 7 --min-risk 1.5
openedge assessment assessors | assign 9 | verify
```

Nulla nella CLI approva: l'approvazione si fa nella web UI.

Strumenti MCP: `list_assessment_frameworks`, `list_assessments`,
`create_assessment` (con `entity_type`), `answer_assessment_questions` (zone
per nome), `get_assessment_score` (con `delta`), `list_assessment_gaps`,
`export_assessment_report` (pdf/xlsx nell'archivio con un link; json; csv),
`create_remediation_actions`, `list_remediation_actions`. **Il server MCP
non approva né congela mai**: nessuno strumento lo fa, una `signature` negli
argomenti di uno strumento viene scartata, e il congelamento rifiuta le
richieste marcate `X-OpenEdge-Client: mcp`.

## Limiti

- Gli indicatori valgono quanto le risposte: interviste ed evidenze
  campionarie, non un audit tecnico di ogni dispositivo.
- Lo SL-A è una stima dalle risposte, non una certificazione IEC 62443.
- Il catalogo NIS2 mappa il recepimento italiano al livello indicato sopra. I
  requisiti di base ACN, uno per uno, sono nel catalogo `acn_base`, che
  riporta gli allegati nella versione indicata in testa al file: se ACN li
  aggiorna, il catalogo va aggiornato.
- Le classi di impegno e costo sono ordini di grandezza per la
  pianificazione.
- I file delle evidenze sono conservati nel database (come gli allegati di
  NC e CAPA): dimensionarli nei backup.

## Test

- `internal/assessment`: caricamento e validazione dei cataloghi (e uno
  danneggiato che non la supera), domande personalizzate; il catalogo ACN
  (37/87 e 43/116, numerazione senza buchi, l'impronta dei testi citati, i
  collegamenti alle evidenze verso pagine esistenti); formule di
  punteggio, senza risposta e saltate, SL-A per FR e zona, delta; la forma
  canonica dell'istantanea e la catena di hash (un'istantanea modificata,
  rimossa o con hash ricalcolato viene trovata); su Postgres
  (`OPENEDGE_TEST_DSN`): chi scrive (admin, assessor assegnato, non l'utente
  del cliente), perimetro e zone verificati, risposte verificate e il
  conflitto offline, tipi di evidenza e upload idempotenti, invio in
  revisione e congelamento (l'istantanea nella catena di audit, nulla scritto
  dopo, un'istantanea modificata trovata), nuovo assessment e delta, azioni
  dalle carenze (una per carenza, il responsabile aggiorna lo stato),
  dashboard, report in entrambe le lingue ed export, isolamento delle
  organizzazioni, l'organizzazione cancellata con i suoi assessment
  congelati.
- `services/cli`: gli strumenti elencati, nessuno firma, zone per nome,
  risposte CSV/JSON.
- `services/web-ui`: gli elementi dell'intervista, avanzamento, tastiera,
  patch e coda in uscita (`src/lib/assessment.test.ts`); la pagina
  dell'intervista — risposte da tastiera con salvataggio automatico, coda in
  uscita offline inviata quando torna la rete, apertura dal dispositivo,
  sola lettura quando congelato, misura ed evidenze in OpenEdge dei soli
  moduli attivi (`src/pages/assessment/InterviewPage.test.tsx`); il tipo di
  soggetto alla creazione (`src/pages/assessment/AssessmentsPage.test.tsx`).
- `test/acceptance/assessment.sh` (incluso da `run.sh`): l'assessor
  consulente assegnato a un'organizzazione ed escluso da tutto il resto,
  creazione, risposte CSV tramite la CLI, risposte per zona tramite MCP,
  evidenze, il cliente in sola lettura, indicatori, revisione,
  l'approvazione firmata (428, mai da MCP), l'istantanea nella catena di
  audit, le sezioni dei PDF in entrambe le lingue, export, nuovo assessment e
  delta, un'istantanea manomessa trovata, azioni, un'altra organizzazione
  esclusa, il modulo spento.
