# Registri NIS2 (pacchetto Sicurezza OT)

Modulo `nis2_registers` del pacchetto **Sicurezza OT e NIS2**
(`ot_security`, [MODULES.md](../reference/MODULES.md)): i registri che
l'Autorità nazionale (ACN) può chiedere a un soggetto NIS2 di mostrare.
Cinque registri, uno per scheda della pagina **Sicurezza OT › Registri
NIS2** (`/nis2`):

| Scheda | Che cosa tiene |
|---|---|
| **Adempimenti** | il calendario verso ACN e gli adempimenti propri: finestra, fonte, responsabile, stato, data e autore, ricevuta |
| **Documenti** | i documenti che gli organi di amministrazione e direttivi approvano: versioni, file con impronta, approvazione, riesame |
| **Fornitori** | chi fornisce cosa, quali sono rilevanti e perché, accessi remoti, clausole, valutazioni del rischio |
| **Formazione** | chi ha seguito quale corso, quando e fino a quando vale |
| **Servizi e attività** | l'elenco con macro-area e categoria di rilevanza, RTO/RPO, livello di servizio atteso |

> **Cosa non è.** Un registro in ordine **non rende un'organizzazione
> conforme** e questa pagina **non è una consulenza legale**. OpenEdge non
> invia nulla ad ACN (il portale non ha un'API pubblica): una persona invia
> sul portale e registra qui quando, con quale protocollo e la ricevuta. Le
> voci marcate *da verificare* vanno controllate sui testi in vigore.

Codice: [`internal/nis2reg`](../../internal/nis2reg) (calendario ed elenchi in
`registers.yaml`, store, CSV, avvisi, sezioni di report), tabelle in
[`internal/db/nis2_registers.go`](../../internal/db/nis2_registers.go),
handler in
[`internal/handlers/nis2_registers.go`](../../internal/handlers/nis2_registers.go),
route e job in
[`services/core-api/nis2_registers.go`](../../services/core-api/nis2_registers.go),
CLI e MCP in
[`services/cli/cmd/nis2_registers.go`](../../services/cli/cmd/nis2_registers.go),
UI in [`services/web-ui/src/pages/nis2`](../../services/web-ui/src/pages/nis2).

## Chi fa cosa

Come per gli incidenti ([NIS2_INCIDENTS.md](NIS2_INCIDENTS.md)): leggono i
membri dell'organizzazione e del suo team incidenti; **scrivono** gli
amministratori dell'organizzazione e i **responsabili della sicurezza**
(`nis2_team.officer`). Un consulente assegnato come assessor non vede i
registri finché l'organizzazione non lo aggiunge al team. Ogni query è
limitata all'organizzazione: l'id di un'altra risponde 404.

Tre atti li fa **solo una persona nella propria sessione**, mai un agente,
una chiave API o un'app collegata (403 `signature_not_interactive`): chiudere
un adempimento (*fatto* o *non applicabile*), allegare o togliere una
ricevuta, approvare un documento.

## Prima cosa: le impostazioni

*Registri NIS2 › Impostazioni*:

- **Data della comunicazione di inserimento nell'elenco NIS**: la prima
  comunicazione ricevuta da ACN. Senza, i termini che partono da lì restano
  «Data mancante».
- **Modello di categorizzazione** (allegato 1 o 2 della determinazione
  155238/2026): decide la categoria assegnata a ogni macro-area.
- **Avvisi**: accesi o spenti, giorni prima della scadenza (30, 7, 1), avviso
  a scadenza passata.

Identità, referente CSIRT, contatti, canali e livelli di servizio restano
nelle impostazioni degli incidenti (*Impostazioni › Moduli › Incidenti
NIS2*): i registri li leggono da lì.

## Adempimenti

Il calendario è un file di dati con versione, `registers.yaml`: una nuova
determinazione cambia il file, non il codice.

| Adempimento | Finestra | Fonte |
|---|---|---|
| Registrazione sul portale | 1 gennaio – 28 febbraio, ogni anno | D.Lgs. 138/2024 art. 7, c. 1; det. ACN 314287/2026 art. 11 |
| Aggiornamento annuale | 15 aprile – 31 maggio, ogni anno | D.Lgs. 138/2024 art. 7, c. 4; det. 314287/2026 artt. 16–18 |
| Elenco e categorizzazione di attività e servizi | 1 maggio – 30 giugno, ogni anno | D.Lgs. 138/2024 art. 30, c. 1; det. 314287/2026 artt. 20–21; det. 155238/2026 |
| Variazione dei dati comunicati | entro 14 giorni da quando avviene | D.Lgs. 138/2024 art. 7, c. 7; det. 314287/2026 art. 1 e art. 19 |
| Designazione del referente CSIRT | entro il 31 dicembre dell'anno di inserimento | det. 314287/2026 art. 7 |
| Avvio della notifica degli incidenti | 9 mesi dalla comunicazione; per gli inseriti nel 2026 dal 1º gennaio 2027 | det. 379907/2025 art. 3; det. 127434/2026 art. 1 |
| Misure di sicurezza di base | 18 mesi dalla comunicazione; per gli inseriti nel 2026 entro il 31 luglio 2027 | det. 379907/2025 art. 3; det. 127434/2026 art. 1 |

Per chi è inserito dal 2027 in poi si applica la regola generale (9 e 18
mesi) e la voce è marcata *da verificare*: una determinazione può fissare
altre date, com'è successo per il 2026.

- **Registra variazione** (14 giorni): i dati cambiati, con il giorno in
  cui è avvenuta; il termine parte da lì.
- **Nuovo adempimento** (segnato *interno*): una tantum o ogni anno (il riesame interno, la
  prova del piano di continuità). Con registrazioni non si elimina: si segna
  *non più dovuto*.
- *Non applicabile* chiede il motivo; *fatto* chiede data e autore. Un
  adempimento fatto dopo la scadenza lo dice. Le ricevute si tolgono solo
  finché l'adempimento è aperto.
- Il calendario ACN non compare se nelle impostazioni degli incidenti il tipo
  di soggetto è «fuori ambito»; quello che era già stato registrato resta.

### Avvisi

Un job (`OPENEDGE_NIS2_REGISTERS_TICK`, ogni 10 minuti; solo sul server
attivo) raccoglie le scadenze di **tutti** i registri: adempimenti, riesami
di documenti e fornitori, fine dei contratti, formazione in scadenza.

- **Un messaggio al giorno** per destinatario, dopo le 8 nel fuso
  dell'organizzazione, con tutte le voci che hanno raggiunto una soglia; ogni
  voce una sola volta per soglia.
- Ai contatti del team NIS2 sui canali scelti per gli incidenti; al
  responsabile di una voce che non è un contatto, solo le sue, per e-mail e
  push.
- **Nessuna raffica dopo un aggiornamento**: ciò che era già scaduto o già
  oltre una soglia quando il modulo è arrivato si vede nella pagina, non si
  spedisce.
- Accesi da soli solo per i soggetti essenziali e importanti; gli altri li
  accendono dalle impostazioni.

## Documenti

I tipi vengono dall'appendice C della guida di lettura ACN (organizzazione,
politiche, valutazione e trattamento del rischio, vulnerabilità, adeguamento,
continuità, ripristino, crisi, formazione, incidenti); se ne possono
aggiungere di propri. La scheda elenca i tipi che mancano. Un solo documento
può coprirne più d'uno: si registra per ogni tipo, indicando dove si trova.

- Una **versione** nasce come *bozza*: numero, che cosa cambia, il file o il
  posto in cui è conservato l'originale. Ogni file ha la sua impronta
  SHA-256.
- L'**approvazione** registra chi (persona o organo), con quale ruolo, quando
  e una nota (la delibera, il verbale). Imposta il prossimo riesame:
  l'intervallo del tipo, o la data indicata.
- Una versione approvata **non si modifica più**, neanche il suo file: lo
  impedisce anche il database. Per cambiare si aggiunge una versione; quella
  prima diventa *superata* e resta nella cronologia.
- Un documento con versioni approvate non si elimina: si *ritira*.

**Firma elettronica.** Con il modulo `esignature` attivo l'approvazione usa
l'azione `record.approve` ([COMPLIANCE.md](COMPLIANCE.md)), come gli altri
record: chi registra l'approvazione firma con le proprie credenziali. Di
default la firma è richiesta e vale la **regola dei quattro occhi**: chi ha
preparato la bozza non può firmarla. Un'organizzazione con una sola persona
che lavora sui registri fa registrare la bozza a qualcun altro, oppure toglie
la regola nelle impostazioni delle firme (*Compliance › Firme elettroniche*). Senza `esignature`, resta il nome di chi
ha registrato l'approvazione.

## Fornitori

Ragione sociale, codice fiscale, partita IVA, paese della sede legale, codici
CPV, prodotti e servizi, **rilevanza** (*fornitura ICT*, *fornitura non
fungibile*, *non rilevante*) con il **perché**, accesso remoto e come avviene,
asset OT collegati (con `ot_assets` attivo), contatto per la sicurezza,
contratto con le clausole di sicurezza (avviso degli incidenti,
vulnerabilità, diritto di verifica, subfornitori, fine supporto, revoca degli
accessi) e la sua fine, valutazioni del rischio con esito e prossima data. Le
definizioni di rilevanza sono quelle della det. 314287/2026, art. 1, c. 1,
lett. nn).

- **Esporta CSV** nei campi dell'aggiornamento annuale (solo i rilevanti:
  denominazione, codice fiscale, paese, CPV, criterio) o con tutte le
  colonne. Non risulta un modello CSV ufficiale del portale: è un elenco da
  cui copiare, non un file da caricare là. Una cella che inizia con `=`, `+`,
  `-`, `@`, tabulazione o a capo riceve un apostrofo davanti, così un foglio
  di calcolo non la esegue come formula.
- **Importa** da CSV o XLSX (fino a 5000 righe), con le intestazioni
  dell'esportazione: prima dice che cosa farebbe, poi scrive. Riconosce un
  fornitore da codice fiscale, poi partita IVA, poi nome; le colonne che
  mancano lasciano i dati com'erano; con una riga sbagliata non scrive niente.
- Un fornitore con valutazioni non si elimina: si segna *non più fornitore*.

## Formazione

Persona (utente o nome libero), gruppo (*organi di amministrazione e
direttivi*, *personale*, *ruoli specialistici*), corso, chi lo ha erogato,
data, scadenza, ore, verifica dell'apprendimento, attestati. In alto la
copertura: per gruppo quante persone hanno una formazione valida, a chi è
scaduta, quali utenti non ne hanno.

Sono **dati personali**: si registra solo quello che serve. Chi lascia
l'organizzazione si segna *non lavora più qui*: resta nel registro ed esce
dai conteggi; per quanto tenerlo lo decide l'organizzazione, che può
eliminare la riga. L'audit trail delle modifiche non contiene i nomi, perché
non si può accorciare.

## Servizi e attività

Lo schema della categorizzazione ACN (det. 155238/2026): macro-area,
attività o servizio, **categoria di rilevanza**. Il modello scelto assegna
una categoria a ogni macro-area; cambiarla chiede la **motivazione**. In più:
siti, RTO e RPO, livello di servizio atteso.

I **livelli di servizio attesi** sono un elenco solo, quello delle
impostazioni degli incidenti (`service_levels`): lì servono a capire se un
incidente supera la soglia (IS-3). Da qui si sceglie un livello o se ne
aggiunge uno.

## Prove per le misure ACN

`GET /api/nis2-registers/evidence` risponde, per codice di misura, che cosa
contengono i registri: quanti elementi, quanti a posto, il riesame più
vecchio, quanti scaduti. I codici dei documenti sono quelli scritti su ogni
documento; gli altri: `GV.SC-04` (inventario dei fornitori), `GV.SC-05`
(clausole), `GV.SC-07` (valutazioni), `PR.AT-01` e `PR.AT-02` (formazione),
`DE.CM-01` (livelli di servizio). Sono fatti contati, non un giudizio: la
risposta all'assessment ([ASSESSMENT.md](ASSESSMENT.md)) la dà una persona.

## Report

Il modello fornito `nis2-registers` ([REPORTS.md](REPORTS.md)) ha una sezione
per registro: `nis2_registers_duties`, `nis2_registers_documents`,
`nis2_registers_suppliers`, `nis2_registers_training`,
`nis2_registers_services`. Dalla pagina: PDF o Excel, in italiano o in
inglese; si può anche pianificare.

## API

Tutto sotto `/api/nis2-registers`, `RequireAuth`, il contesto di
organizzazione dell'assessment e `RequireModule(nis2_registers)`. I `PUT`
sono parziali: cambiano solo i campi inviati.

| Metodo | Percorso | Chi | Cosa |
|---|---|---|---|
| GET | `/me`, `/meta`, `/summary` | membri | ruolo; catalogo, persone, siti, asset; conteggi |
| GET | `/deadlines?days=` | membri | le scadenze di tutti i registri |
| GET | `/evidence` | membri | codice di misura → fatti |
| GET / PUT | `/settings` | membri / gestori | `listed_on`, `acn_model`, `reminders`, `alert_days`, `alert_overdue` |
| GET | `/duties?state=&year=` | membri | `upcoming`, `open`, `overdue`, `done`, `not_applicable`, `no_date` |
| PUT | `/duties/:key/:occurrence` | gestori | `status` (chiudere: di persona), `reason`, `owner_id` (0 toglie), `done_on`, `done_by`, `note`, `reference` |
| POST / GET / DELETE | `/duties/:key/:occurrence/receipts[/:id]` | gestori di persona / membri / gestori di persona | multipart `file` |
| POST / DELETE | `/changes[/:key/:occurrence]` | gestori | `{duty: "change_14d", happened_on, note, owner_id}` |
| GET / POST / PUT / DELETE | `/custom-duties[/:id]` | membri / gestori | adempimenti propri |
| GET / POST / PUT / DELETE | `/documents[/:id]` | membri / gestori | |
| POST / PUT / DELETE | `/documents/:id/versions[/:vid]` | gestori | solo bozze |
| POST / GET | `/documents/:id/versions/:vid/file` | gestori / membri | multipart `file` |
| POST | `/documents/:id/versions/:vid/approve` | gestori di persona | `{approver_name, approver_role, approved_on, note, next_review_on, signature}` |
| GET / POST / PUT / DELETE | `/suppliers[/:id]` | membri / gestori | `relevance=ict\|non_fungible\|none\|unset\|relevant`, `q` |
| POST | `/suppliers/:id/reviews` | gestori | `{reviewed_on, outcome, note, reviewed_by, next_review_on}` |
| GET / POST | `/suppliers/export`, `/suppliers/import?dry_run=true` | membri / gestori | `columns=acn\|full`, `lang` |
| GET / POST / PUT / DELETE | `/training[/:id]`, `/training/coverage`, `/training/:id/files[/:fid]` | membri / gestori | `group`, `valid` |
| GET / POST / PUT / DELETE | `/services[/:id]`, `/services/export` | membri / gestori | |
| GET / POST | `/report.pdf?format=pdf\|xlsx`, `/report` | membri | scarica; nell'archivio con un link firmato |

I file seguono le regole delle evidenze degli incidenti: stessi tipi, 50 MB,
sempre in scaricamento. Le modifiche sono registrate nell'audit come `nis2.*`
(categoria SIEM *config*, le esportazioni *export*). **Niente cancella questi
registri da solo**: nessuna politica di conservazione li tocca.

## CLI e MCP

```bash
openedge nis2 settings --set listed_on=2026-04-14 --set acn_model=1
openedge nis2 deadlines --days 60
openedge nis2 duties --state overdue
openedge nis2 duty-set annual_update 2027 --set status=done --set done_on=2027-05-20 --set done_by="Mario Rossi" --set reference=PROT-77
openedge nis2 receipt annual_update 2027 ricevuta.pdf
openedge nis2 change-add --set happened_on=2027-03-01 --set note="Nuova sede legale"
openedge nis2 document-save --set doc_type=policies --set title="Politica di sicurezza" --set measure_codes=GV.PO-01
openedge nis2 version-add 5 --set version=1.0 --file politica.pdf
openedge nis2 supplier-save --set name="ACME Srl" --set country=IT --set relevance=ict --set relevance_reason="gestisce lo SCADA"
openedge nis2 supplier-review 3 --set outcome=actions --set note="attivare MFA" --set next_review_on=2027-06-30
openedge nis2 suppliers-import fornitori.csv            # solo controllo; --apply scrive
openedge nis2 suppliers-export --columns acn -o fornitori.csv
openedge nis2 training-save --set person_name="Anna Bianchi" --set role_group=management --set course="NIS2 per il CdA" --set held_on=2027-02-10
openedge nis2 service-save --set name="Imbottigliamento" --set macro_area=production --set rto_hours=4
openedge nis2 evidence
openedge nis2 report --format pdf --lang it -o registri.pdf
```

Con l'id, i comandi `…-save` modificano solo i campi indicati. L'approvazione
di un documento si registra **solo dalla pagina web**.

Strumenti MCP: `get_nis2_registers` (conteggi e scadenze, con `evidence` i
fatti per misura), `list_nis2_duties`, `update_nis2_duty` (responsabile,
nota, riferimento), `save_nis2_duty` (una variazione o un adempimento
proprio), `list_nis2_documents`, `save_nis2_document` (anche una nuova
bozza), `list_nis2_suppliers`, `save_nis2_supplier`, `list_nis2_training`,
`save_nis2_training`, `list_nis2_services`, `save_nis2_service`,
`get_nis2_registers_report`. **Il server MCP non chiude mai un adempimento,
non allega ricevute, non approva documenti e non registra l'esito di una
valutazione**: gli strumenti non lo offrono, e per i primi tre il server
rifiuta comunque la richiesta.

## Fonti e cose da verificare

Letti sul testo: D.Lgs. 138/2024 art. 7 (Gazzetta Ufficiale). Letti su copie
pubblicate da terzi, perché il sito di ACN non si è potuto aprire:
determinazioni ACN 314287/2026 (in vigore dal 25/10/2026, sostituisce la
127437/2026), 379907/2025, 127434/2026, 155238/2026 (articolato) e la guida di
lettura delle specifiche di base v. 2.0. I collegamenti sono in
`registers.yaml` e nella pagina.

***Da verificare*** sui testi ufficiali:

- D.Lgs. 138/2024 art. 23 (quale comma per la formazione degli organi) e
  art. 30, c. 1 (testo esatto): letti solo in riassunti di terzi;
- gli intervalli di riesame dei documenti e i contenuti dei registri
  (GV.PO-02, GV.RR-02, ID.RA-05, ID.IM-04, RS.MA-01, GV.SC-04, GV.SC-05,
  GV.SC-07, PR.AT-01, DE.CM-01): letti sull'allegato 1 della det. 164179/2025,
  poi sostituita dalla 379907/2025;
- le macro-aree e le categorie assegnate dai due modelli della det.
  155238/2026: gli allegati non sono stati aperti, i valori vengono da guide
  concordanti; i nomi delle macro-aree non sono codici ufficiali;
- i termini di chi è inserito nell'elenco dal 2027 in poi;
- se il portale accetta un file per l'elenco dei fornitori e delle attività, e
  con quale formato.

## Limiti

- Nessuna integrazione con il portale ACN: si copia e si registra a mano.
- Il calendario è quello italiano; gli altri Paesi non sono modellati.
- I regimi settoriali (DORA, Perimetro di sicurezza nazionale cibernetica) non
  sono modellati.
- I file sono nel database: contarli nel dimensionamento dei backup.

## Test

- `internal/nis2reg`: il file del calendario (chiavi, finestre, riferimenti a
  fonti dichiarate), le date dei soggetti inseriti nel 2025, nel 2026 e dopo,
  gli stati, il CSV con le formule neutralizzate e l'importazione; su Postgres
  (`OPENEDGE_TEST_DSN`): isolamento tra organizzazioni, versioni approvate
  immutabili anche in SQL, avvisi una volta per soglia e nessuno per il
  passato.
- `internal/handlers` (`TestNIS2Registers…`): permessi, 404 per un'altra
  organizzazione, MCP e chiavi API rifiutati sugli atti personali, firma con
  la regola dei quattro occhi, `PUT` parziali, CSV, PDF e XLSX.
- `services/cli/cmd`: strumenti e campi scartati; `--set`; importazione.
- `services/web-ui`: `pages/nis2/Nis2RegistersPage.test.tsx`.
