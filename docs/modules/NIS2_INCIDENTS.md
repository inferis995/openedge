# Incidenti NIS2 (pacchetto Sicurezza OT)

Modulo `nis2_incidents` del pacchetto **Sicurezza OT e NIS2**
(`ot_security`, [MODULES.md](../reference/MODULES.md)): il registro degli
incidenti di un'organizzazione con la tempistica di notifica dell'art. 23
della Direttiva (UE) 2022/2555 (NIS2) e dell'art. 25 del D.Lgs. 138/2024, le
bozze di ciascuna notifica, il registro di ciò che è stato inviato, le azioni
di risposta e le lezioni apprese. Segue anche i due obblighi che
accompagnano un incidente e non riguardano il CSIRT: la notifica al Garante
quando sono coinvolti **dati personali** (GDPR art. 33) e l'**avviso ai
destinatari dei servizi**.

> **Cosa non è.** OpenEdge calcola le scadenze dal record e prepara le
> bozze; **non** decide se un incidente è significativo (lo decide una
> persona, con un aiuto), **non** invia nulla all'autorità (la piattaforma
> ACN non ha un'API pubblica: l'utente invia sul portale e registra qui
> quando e con quale numero di protocollo), e **non è una consulenza
> legale**. Tutto ciò che è marcato *da verificare* più sotto va verificato
> sui testi in vigore.

Codice: [`internal/nis2`](../../internal/nis2) (scadenze, aiuto alla
significatività, tassonomia, bozze, store, avvisi, sezioni di report),
tabelle in [`internal/db/nis2.go`](../../internal/db/nis2.go), handler in
[`internal/handlers/nis2_incidents.go`](../../internal/handlers/nis2_incidents.go),
route e il job degli avvisi in
[`services/core-api/nis2.go`](../../services/core-api/nis2.go), CLI e MCP in
[`services/cli/cmd/nis2.go`](../../services/cli/cmd/nis2.go), UI in
**Sicurezza OT › Incidenti NIS2** e **Impostazioni › Moduli › Incidenti
NIS2**. L'esportazione SIEM, l'altro modulo del pacchetto di questo blocco, è
descritta in [SIEM.md](SIEM.md); i registri da mostrare ad ACN (adempimenti,
documenti, fornitori, formazione, servizi) in
[NIS2_REGISTERS.md](NIS2_REGISTERS.md).

## Chi fa cosa

| Chi | Cosa |
|---|---|
| Amministratore globale | tutto, in qualsiasi organizzazione |
| Gli amministratori dell'organizzazione | gestiscono gli incidenti, le impostazioni e il team incidenti |
| **Responsabili della sicurezza** (membri del team incidenti dell'organizzazione con *officer*) | gestiscono gli incidenti: registrano, classificano, decidono la significatività, registrano gli invii, le azioni |
| **Referenti** del team | ricevono gli avvisi di scadenza |
| Gli altri utenti dell'organizzazione | leggono gli incidenti, ne **segnalano** di nuovi (anche da un allarme), aggiungono voci alla cronologia e alle evidenze; il responsabile di un'azione ne aggiorna lo stato |
| Un utente assegnato all'organizzazione come **assessor** (un consulente, [ASSESSMENT.md](ASSESSMENT.md)) | nulla, salvo che l'organizzazione lo aggiunga al suo team incidenti: allora ciò che il team gli concede |

**Decisione: una capacità, non un nuovo ruolo.** "Responsabile della
sicurezza" è l'appartenenza al team incidenti dell'organizzazione
(`nis2_team`, *Impostazioni › Moduli › Incidenti NIS2 › Team incidenti*),
non un valore di `users.role`. Un'organizzazione sceglie i propri
responsabili tra i suoi utenti senza cambiarne il ruolo (un capo
stabilimento resta un utente altrove), la stessa persona può essere
responsabile in una sola organizzazione, e il controllo dei ruoli che gli
altri moduli del pacchetto estendono resta invariato. Il ruolo assessor è
riusato solo per ciò che già significa: un consulente assegnato
all'organizzazione. Le route degli incidenti usano il contesto di
organizzazione dell'assessment (`handlers.AssessmentOrgContext`), così un
assessor che lavora nell'organizzazione di un cliente è un assessor lì
qualunque sia il suo ruolo a casa propria — un amministratore della società
di consulenza non è un amministratore del cliente — e gli incidenti gli
restano chiusi salvo che il cliente lo inserisca nel team: un assessment non
apre gli incidenti.

Ogni query è limitata per organizzazione; gli id di un'altra organizzazione
rispondono 404.

## Il record

Un incidente ha: numero (`INC-YYYY-NNNN`), titolo, descrizione, stato
(aperto, in analisi, contenuto, ripristinato, chiuso, *archiviato* — "non è
un incidente", con un motivo), gravità (low … critical), categoria e tipo
della tassonomia, causa radice, **orario di rilevamento**, **orario di presa
di conoscenza** (*venuto a conoscenza*: il conteggio parte da qui), inizio
stimato, fine della gestione, segnalante e referente, gestore, servizi
coinvolti e descrizione, **asset** (tipo servizio/sito/asset/sistema,
etichetta, sito facoltativo, e `asset_id` — un riferimento facoltativo a un
asset dell'inventario degli asset OT (`ot_assets`,
[OT_ASSETS.md](OT_ASSETS.md)), verificato come appartenente
all'organizzazione; l'etichetta resta se l'asset viene rimosso),
**impatto** (servizi interrotti, utenti coinvolti, durata, estensione
geografica, perdita economica stimata, impatto transfrontaliero con gli
Stati membri, sicurezza delle persone, se si sospetta un atto illecito o
malevolo, la classe nella tassonomia dell'ACN, i **dati personali** coinvolti,
i **destinatari dei servizi** da informare), **IoC** (ip, dominio, url, hash, file, email, account, processo,
altro), la valutazione di significatività, la cronologia, i file di
evidenza (fino a 50 MB: foto, PDF, Office, zip, testo, CSV, log, JSON,
pcap/pcapng, evtx — HTML, SVG ed eseguibili rifiutati; i file forensi sono
serviti solo come download), le azioni di risposta, le notifiche inviate, le
lezioni apprese con il collegamento a un assessment.

**Esercitazioni.** Un incidente marcato *esercitazione* si svolge come uno
reale — scadenze, avvisi (marcati *[ESERCITAZIONE]*), bozze, invii simulati
— ed è escluso da ogni KPI. Il fatto che un incidente sia un'esercitazione
non può cambiare una volta registrata una notifica.

**Da un allarme.** Su un allarme della console ISA-18.2 (*Allarmi › un
allarme › Crea incidente*), `POST /api/incidents/from-alarm` apre
l'incidente con il contesto dell'allarme: titolo e descrizione dal tag e dal
messaggio, rilevato quando l'allarme è scattato, gravità da quella
dell'allarme, il sito e il tag come asset coinvolti, i dettagli dell'allarme
in `source_ref`, una voce nella cronologia. Un allarme apre un solo
incidente: chiederlo di nuovo restituisce lo stesso (200). Qualsiasi membro
può farlo — un operatore davanti alla console. Un evento generico (un SIEM,
una rilevazione OT) ne apre uno tramite `POST /api/incidents` con `source` e
`source_ref`.

**Da un rilevamento IDS.** L'IDS passivo ([OT_IDS.md](OT_IDS.md)) apre un
incidente di origine `ot_finding` per un rilevamento — da sé a partire dalla
gravità indicata nelle sue impostazioni, o con *Apri incidente NIS2* sul
rilevamento — con l'id del rilevamento in `source_ref`, il suo allarme
collegato, e gli asset OT di sorgente e destinazione come asset coinvolti.

## Classificazione: la tassonomia

La tassonomia fornita segue la **Reference Security Incident Taxonomy
(RSIT)** del Reference Security Incident Taxonomy Working Group ospitato da
ENISA (derivata dalla tassonomia eCSIRT.net; ENISA, *Reference Incident
Classification Taxonomy — Task Force status and way forward*, 2018;
<https://github.com/enisaeu/Reference-Security-Incident-Taxonomy-Task-Force>).
Categorie e tipi mantengono le chiavi proprie di RSIT (`abusive-content`,
`malicious-code`, `information-gathering`, `intrusion-attempts`,
`intrusions`, `availability`, `information-content-security`, `fraud`,
`vulnerable`, `other`, `test`; tipi come `infected-system`,
`system-compromise`, `unauthorised-information-modification`, `outage`), con
etichette ed esempi OT nostri. **La revisione di RSIT riprodotta è *da
verificare*.** Le cause radice sono le cinque categorie dei report annuali
sugli incidenti di ENISA: guasti di sistema, fenomeni naturali, errori umani,
azioni malevole, guasti di terze parti.

Un'organizzazione può sostituire la tassonomia (JSON nelle impostazioni:
categorie con chiave, nomi in italiano e in inglese e tipi; cause radice);
viene validata (chiavi, entrambe le lingue, nessun duplicato). Gli incidenti
mantengono le loro chiavi; una chiave che non esiste più viene mostrata come
tale.

L'ACN ha una **tassonomia propria** (TC-ACN), usata sul suo portale. Il
campo *Classe secondo l'ACN* dell'incidente (`impact.acn_class`, testo
libero) la riporta nelle bozze accanto alla categoria, così non la si traduce
a mano mentre il tempo scorre.

## Significatività

Art. 23(3) della Direttiva: un incidente è significativo se **(a)** ha
causato o è in grado di causare una grave perturbazione operativa dei servizi
o perdite finanziarie per il soggetto interessato, oppure **(b)** si è
ripercosso o è in grado di ripercuotersi su altre persone fisiche o
giuridiche causando danni materiali o immateriali considerevoli. L'aiuto
(scheda *Significatività*, `PUT /api/incidents/{id}/significance`) chiede
sì / no / non so su:

| Gruppo | Criteri | Fonte | Certezza |
|---|---|---|---|
| Direttiva | grave perturbazione operativa; perdita finanziaria; danno considerevole ad altri | Dir. (UE) 2022/2555 art. 23(3)(a)–(b) | verificati sul testo |
| ACN | evidenza di: **IS-1** perdita di riservatezza, verso l'esterno, di dati digitali di proprietà o sotto il controllo, anche parziale, del soggetto; **IS-2** perdita di integrità degli stessi, con impatto verso l'esterno; **IS-3** violazione dei livelli di servizio attesi (definiti dal soggetto, misura DE.CM-01); **IS-4** (solo soggetti essenziali) accesso non autorizzato, o con abuso dei privilegi concessi, a quei dati, anche sulla base dei parametri definiti dal soggetto (DE.CM-01) | determinazione ACN n. 379907/2025, allegati 3 (importanti) e 4 (essenziali), applicabile dal 15.01.2026 al posto della n. 164179/2025 | verificati sulla *Guida alla lettura* dell'ACN |
| Guida | perdita finanziaria diretta superiore a € 500 000 o al 5 % del fatturato; uscita di segreti commerciali; decesso o danno considerevole alla salute; accesso non autorizzato riuscito, sospettato malevolo, in grado di causare una grave perturbazione | Regolamento di esecuzione (UE) 2024/2690 art. 3(1)(a)–(e) | vincolante solo per i tipi di soggetto del suo art. 1 (DNS, cloud, data center, MSP/MSSP…) |

**Quando parte il tempo.** Dall'*evidenza*: elementi oggettivi da cui risulta
che un incidente è avvenuto. Non serve conoscerne la causa. L'orario di presa
di conoscenza è quello.

**Livelli di servizio e parametri di accesso.** IS-3 e IS-4 si giudicano su
soglie che l'organizzazione stabilisce *prima* dell'incidente. Si scrivono in
*Impostazioni › Moduli › Incidenti NIS2 › Livelli di servizio attesi*
(`service_levels`: servizio o accesso, che cosa si misura, soglia — per
esempio «Linea 2, fermo, oltre 30 minuti» o «amministratori, accesso, fuori
dall'orario di lavoro») e l'aiuto le mostra accanto alle due domande.

Il suggerimento: un *sì* a un criterio vincolante → *probabilmente
significativo*; un criterio vincolante ancora senza risposta, o un *sì* solo
alla guida → *da approfondire*; altrimenti *probabilmente non
significativo*. La **decisione** spetta a una persona (*È significativo* /
*Non è significativo*), registrata con nome, orario e motivazione nel record
e nella cronologia. Finché non si decide il tempo scorre: le scadenze
decorrono dalla presa di conoscenza, non dalla decisione. Registrare un
invio su un incidente non ancora valutato lo rende significativo (notificarlo
equivale a trattarlo come tale). Un incidente giudicato non significativo non
ha scadenze verso il CSIRT; non può essere giudicato tale dopo che è stata
registrata una notifica al CSIRT. La notifica al Garante e l'avviso ai
destinatari non dicono nulla sulla significatività.

## La tempistica di notifica

Art. 23(4) della Direttiva e art. 25 c. 5 del D.Lgs. 138/2024, a partire da
quando il soggetto **è venuto a conoscenza** dell'incidente significativo:

| Fase | Scadenza | Fonte |
|---|---|---|
| **Pre-notifica** (*early warning*) | senza indebito ritardo e comunque entro **24 ore** dalla presa di conoscenza; indica se si sospetta un atto illecito o malevolo e se è possibile un impatto transfrontaliero | art. 23(4)(a) |
| **Notifica dell'incidente** (*notifica*) | entro **72 ore** dalla presa di conoscenza; aggiorna la pre-notifica, valutazione iniziale (gravità, impatto), IoC ove disponibili | art. 23(4)(b) |
| **Relazione intermedia** | **su richiesta** del CSIRT (o dell'autorità competente): aggiornamenti pertinenti sullo stato — dovuta entro la data richiesta (registrata con *Registra la richiesta*) | art. 23(4)(c) |
| **Relazione finale** | entro **un mese dall'invio della notifica dell'incidente**: descrizione dettagliata (gravità, impatto), tipo di minaccia o causa radice, misure di attenuazione applicate e in corso, impatto transfrontaliero | art. 23(4)(d) |
| **Relazione mensile sui progressi** | se l'incidente è **ancora in corso** quando è dovuta la relazione finale: una relazione in quel momento e poi **una ogni mese** finché la gestione non finisce, e la relazione finale **entro un mese dalla fine della gestione** | art. 23(4)(e) (una sola relazione); art. 25 c. 5 lett. e) (mensile) |

Accanto a queste, due comunicazioni che non vanno al CSIRT:

| Comunicazione | Scadenza | Quando |
|---|---|---|
| **Notifica al Garante** (`gdpr`) | entro **72 ore** da quando si è venuti a conoscenza della violazione dei dati personali (GDPR art. 33(1)); oltre le 72 ore vanno indicati i motivi del ritardo | *Dati personali coinvolti* = sì. Vale **anche se l'incidente non è significativo** per la NIS2 (un portatile rubato con i cedolini). Se è improbabile un rischio per le persone (*sì, ma senza rischio*) non si notifica, ma il perché va documentato: il campo è obbligatorio. Se il rischio è elevato vanno informati anche gli interessati (art. 34) |
| **Avviso ai destinatari dei servizi** (`recipients`) | **senza ingiustificato ritardo**, senza una data fissa | *Destinatari da informare* = sì, per un incidente significativo che può ripercuotersi sui servizi: se opportuno e possibile e **sentito prima il CSIRT Italia**, o quando lo ordina l'ACN |

Finché alle due domande non si risponde, le due voci compaiono come *da
valutare*: è il promemoria che la domanda va fatta. La violazione dei dati può
emergere più tardi dell'incidente: *Violazione dei dati conosciuta il*
(`impact.personal_data_aware_at`) le dà il suo conteggio, che non si può più
spostare dopo aver registrato la notifica al Garante.

Come vengono calcolate le date (`internal/nis2/deadlines.go`):

- **Le ore sono tempo trascorso** dall'istante della presa di conoscenza: 24
  h dopo le 10:00 CEST del sabato prima del cambio d'ottobre sono le 09:00 CET
  della domenica. Un cambio dell'ora legale sposta l'ora locale di una
  scadenza, mai il suo istante.
- **Un mese è un mese di calendario** sul calendario dell'organizzazione
  (`organizations.timezone`, `internal/orgzone`; il fuso del server se non è
  impostato), stessa ora locale, **limitato all'ultimo giorno del mese** (31
  gennaio → 28/29 febbraio) invece di sconfinare in marzo come farebbe
  `time.AddDate`. Il risultato non è mai successivo a una lettura che faccia
  durare il periodo fino alla fine di quel giorno (Regolamento (CEE,
  Euratom) n. 1182/71 che stabilisce le norme applicabili ai periodi di
  tempo, alle date e ai termini — *se e come si applichi a queste scadenze
  nazionali è da verificare*): la scadenza mostrata è quella prudenziale.
- La **relazione finale** decorre dalla notifica **effettivamente inviata**;
  finché non lo è, dalla scadenza della notifica, marcata *stima*. Mentre
  l'incidente è in corso è mostrata dovuta a quella data *se la gestione
  termina entro allora*; la relazione sui progressi è mostrata *se ancora in
  corso* e diventa dovuta (e scaduta) se l'incidente è ancora in gestione a
  quella data; la relazione finale attende allora la fine della gestione
  (*Fine della gestione*, registrata quando lo stato passa a ripristinato o
  chiuso). Se dopo il ripristino l'incidente torna in gestione, quella data si
  toglie e la serie delle relazioni riprende.
- **Chiudere un incidente non annulla ciò che resta da inviare**: se è
  significativo, o ha violato dati personali, le scadenze ancora aperte restano
  in elenco e i promemoria continuano. Si fermano archiviandolo (*non è un
  incidente*).
- Le **relazioni sui progressi** sono una al mese, contate tutte dalla
  notifica (il 31 gennaio dà 28 febbraio, 31 marzo, 30 aprile): sono elencate
  quelle già dovute e la prossima. Una relazione risponde al mese in cui è
  inviata; inviata dopo mesi saltati, risponde a tutti, in ritardo, perché dice
  a che punto si è ora. Una seconda relazione nello stesso mese non vale per
  il mese dopo. La serie finisce con la fine della gestione o con la relazione
  finale.
- Stati: *pending*, *overdue*, *met* (inviata in tempo: conta il primo invio
  di una fase), *late*, *waiting* (la sua data dipende da qualcosa non ancora
  avvenuto), *condition* (dovuta solo se: la relazione sui progressi prima
  della sua data, il Garante e i destinatari finché non si è risposto),
  *to_send* (da inviare senza ritardo, senza una data fissa).
  La **prossima scadenza** è quella scaduta o in attesa che scade per prima.

La presa di conoscenza non può cambiare una volta registrata una notifica
(le notifiche sono state calcolate a partire da essa).

### Avvisi

Un job (`OPENEDGE_NIS2_TICK`, ogni minuto; sul server attivo, un server per
ciclo) avvisa i **referenti** del team incidenti (e il gestore
dell'incidente; in loro assenza, gli amministratori dell'organizzazione) alle
soglie dell'organizzazione prima di ogni scadenza richiesta (predefinite
**6 h e 1 h**, *Impostazioni › Moduli › Incidenti NIS2 › Avvisi*) e quando
una scadenza passa. Ogni avviso parte una sola volta per scadenza e soglia,
qualunque server lo invii (`incident_deadline_alerts`); quando più soglie
sono raggiunte insieme (un incidente registrato 23 ore dopo la presa di
conoscenza) viene inviato solo il più urgente. Anche i mesi di relazioni sui
progressi saltati insieme danno un solo avviso. Canali: e-mail tramite il
relay SMTP della piattaforma agli indirizzi dei referenti, Web Push sui loro
telefoni, e Telegram, Slack, Teams, PagerDuty come configurati in
*Impostazioni › Notifiche* (un canale non configurato non è un errore).
L'avviso viene scritto nella cronologia con il suo esito. Anche le
esercitazioni vengono avvisate, marcate come tali. Una finestra di
manutenzione dell'organizzazione silenzia i canali di chat (come per gli
allarmi), non l'e-mail.

## Cosa inviare ora

La pagina dell'incidente si apre sulla fase da preparare ora, con la sua
scadenza e il conto alla rovescia, a cosa serve la fase, e la **bozza**:
l'identità del soggetto (ragione sociale, tipo di soggetto NIS2, settore e
sottosettore, **codice identificativo ACN**, partita IVA, punto di contatto,
**referente CSIRT** e sostituti — la persona che l'ACN chiede di designare per
i rapporti con il CSIRT, determinazione n. 333017/2025 — *Impostazioni ›
Moduli › Incidenti NIS2*) e i campi richiesti dalla fase,
compilati dal record. I campi obbligatori lasciati vuoti sono marcati
**MANCANTE** e contati; la pagina avvisa quando l'identità
dell'organizzazione è incompleta. Ogni fase può essere scelta dalla striscia
delle scadenze.

| Fase | Campi (obbligatori in grassetto) |
|---|---|
| Pre-notifica | **riferimento, titolo, presa di conoscenza, rilevamento, breve descrizione, sospetto di atto illecito o malevolo, possibile impatto transfrontaliero**; categoria preliminare, servizi e sistemi coinvolti |
| Notifica | **descrizione e aggiornamento, atto malevolo, impatto transfrontaliero, gravità, impatto, categoria e tipo, servizi e sistemi coinvolti**; causa radice se nota, IoC ove disponibili, misure adottate |
| Intermedia / sui progressi | **stato, aggiornamenti pertinenti dall'ultima notifica** (la cronologia), **impatto aggiornato, misure applicate e in corso**; fine prevista (sui progressi) |
| Garante | **violazione conosciuta il, natura della violazione, categorie e numero di interessati e di dati, probabili conseguenze, misure, DPO o altro contatto**; motivi del ritardo (**obbligatori** oltre le 72 ore) — GDPR art. 33(3) |
| Destinatari | **che cosa è successo, servizi coinvolti, destinatari, che cosa possono fare**; misure |
| Finale | **descrizione dettagliata, gravità, impatto, tipo di minaccia, causa radice, misure di attenuazione applicate, impatto transfrontaliero**; misure in corso, fine della gestione, IoC, lezioni apprese |

La bozza è disponibile in **PDF** (registro dei report, modello
`nis2-incident-report`, sezione `nis2_incident_report`; nome e logo
dell'organizzazione; in italiano o in inglese), **JSON** (formato
`openedge-nis2-report-v1`) e **testo semplice** da incollare nel modulo del
portale. L'elenco dei campi dei moduli del portale ACN non è pubblico in una
forma che abbiamo potuto verificare: le bozze riportano ciò che chiede
l'art. 23(4); **la corrispondenza con il modulo attuale del portale è *da
verificare***.

### Registrare un invio

Dopo l'invio sul portale ACN (o su quello del Garante, o via PEC, e-mail,
telefono), un gestore lo registra: fase, lingua, **orario di invio**, **numero di protocollo**,
canale, nota (`POST /api/incidents/{id}/reports`). In un'unica transazione:

- la bozza **così com'è ora** e l'invio sono congelati come JSON canonico
  (`incident_reports.content`) con il suo SHA-256
  (`SHA-256("openedge-nis2-report-v1\n" ‖ content)`);
- viene scritto un record di audit `incident.report.submit` che riporta
  l'hash, così l'hash entra nella **catena dell'audit trail**
  ([COMPLIANCE.md](COMPLIANCE.md)); la notifica conserva il numero di
  sequenza e l'hash del record;
- la cronologia lo registra.

Le notifiche sono solo in aggiunta (un trigger rifiuta gli aggiornamenti); un
incidente con notifiche non viene mai cancellato (viene chiuso o
archiviato); un file indicato da una notifica non viene cancellato.
`GET /api/incidents/{id}/reports/{rid}` restituisce ciò che è stato inviato e
se il suo contenuto dà ancora il suo hash e l'audit trail lo nomina
(*Verifica* nella UI); `…/report.pdf` è il PDF di ciò che è stato inviato.
**Solo una persona nella propria sessione registra un invio**: il server
MCP, le chiavi API e i token delegati sono rifiutati (403,
`not_interactive`).

## Risposta, chiusura, lezioni apprese

Le **azioni** (contenimento, eradicazione, ripristino, miglioramento) sono
righe della tabella generica `remediation_actions` del pacchetto con
`source = 'incident'`, `incident_id` e `phase`: responsabile, scadenza,
stato; il responsabile aggiorna lo stato. Alimentano le bozze (*misure
adottate / applicate / in corso*). Non sono elencate tra le azioni
dell'assessment (*Azioni di rientro*): appartengono al team incidenti.

Le **lezioni apprese** (sul modello CAPA): sintesi, analisi delle cause
radice, cosa ha funzionato, cosa migliorare, e le **carenze** rivelate
dall'incidente come domande di un assessment ([ASSESSMENT.md](ASSESSMENT.md),
ad es. `NIS2-B-01`), con l'assessment collegato. Entrano nella relazione
finale.

## KPI

`GET /api/incidents/kpis?from&to` (predefinito l'ultimo anno, per orario di
rilevamento; **esercitazioni escluse**, contate a parte; quelli archiviati
solo per stato): totale, aperti, significativi; per categoria, gravità,
stato, causa radice; **tempo di rilevamento** (rilevamento − inizio
stimato), **tempo di presa di conoscenza** (presa di conoscenza −
rilevamento), **tempo di notifica** per fase (invio − presa di conoscenza)
come conteggio, media, mediana, massimo in minuti; **scadenze rispettate**
per fase (rispettate, in ritardo, scadute, tasso). La sezione di report
`nis2_incident_kpis` li inserisce in un report programmato
([REPORTS.md](REPORTS.md)).

## API

Tutto sotto `/api/incidents`, `RequireAuth`, il contesto di organizzazione
dell'assessment e `RequireModule(nis2_incidents)`.

| Metodo | Percorso | Chi | Cosa |
|---|---|---|---|
| GET | `/me`, `/meta` | membri | ruolo; tassonomia, criteri, fasi, stati |
| GET / PUT | `/settings` | membri / gestori | identità, referente CSIRT (`csirt_*`), `dpo_contact`, `service_levels`, avvisi, tassonomia (`reset_taxonomy`) |
| GET / PUT / DELETE | `/team[/:user_id]` | membri / gestori | `{officer, contact}` |
| GET | `/people`, `/kpis` | membri | |
| POST | `/significance/suggest` | membri | la lettura delle risposte da parte dell'aiuto |
| GET / POST | `` | membri | elenco (`status=open\|…`, `severity`, `drill`, `q`), creazione |
| POST | `/from-alarm` | membri | `{alarm_event_id, …}`: 201 nuovo, 200 quello esistente |
| GET / PUT / DELETE | `/:id` | membri / gestori / gestori | cancellazione solo senza notifiche |
| PUT | `/:id/significance` | gestori | `{answers, significant?, rationale}` |
| POST | `/:id/intermediate-request` | gestori | `{requested_at, due_at, note}` |
| GET / POST | `/:id/timeline` | membri | `{kind, text, at}` |
| GET / POST / GET / DELETE | `/:id/evidence[/:eid]` | membri / membri / membri / gestori | multipart `file`, `note`, `client_id` |
| GET / POST / PUT / DELETE | `/:id/actions[/:aid]` | membri / gestori / gestori e responsabile / gestori | |
| GET | `/:id/drafts/:stage` | membri | `lang=it\|en` |
| GET | `/:id/drafts/:stage/report.pdf` | membri | |
| POST | `/:id/drafts/:stage/archive` | membri | il PDF nell'archivio dei report con un link firmato |
| GET / POST | `/:id/reports` | membri / gestori di persona | elenco; registra un invio |
| GET | `/:id/reports/:rid[/report.pdf]` | membri | ciò che è stato inviato, verificato |
| GET | `/:id/export.json` | membri | l'intero incidente (`openedge-nis2-incident-export-v1`) |

Le modifiche sono registrate nell'audit come `incident.*` (con numero,
gravità, stato ed esercitazione dell'incidente), che l'esportazione SIEM
classifica nella categoria *incident*.

## CLI e MCP

```bash
openedge incidents list --status open
openedge incidents create --title "PLC linea 2 riprogrammato" --severity high --category intrusions --aware "2026-12-08 09:40"
openedge incidents from-alarm 4711
openedge incidents deadlines 12
openedge incidents significance 12 --answer op_disruption=yes --answer financial_loss=unknown --decide yes --rationale "linea ferma"
openedge incidents draft 12 --stage early_warning --lang it --format pdf -o prenotifica.pdf
openedge incidents submitted 12 --stage early_warning --protocol CSIRT-2026-0042 --at "2026-12-08 18:05"
openedge incidents update 12 --personal-data yes --personal-data-note "42 dipendenti: cedolini"   # parte il conteggio verso il Garante
openedge incidents submitted 12 --stage gdpr --protocol GPDP-0042
openedge incidents update 12 --personal-data-consequences "Furto d'identità"
openedge incidents update 12 --recipients yes --recipients-who "Clienti del portale ordini" --recipients-advice "Cambiare la password"
openedge incidents update 12 --resolved "2026-12-20 18:00"        # finiscono le relazioni mensili
openedge incidents settings --set csirt_name="Mario Rossi" --set csirt_email=csirt@azienda.example --service-levels livelli.json
openedge incidents action-add 12 "Isolare la stazione di ingegneria" --phase containment --owner 7
openedge incidents kpis
```

`openedge incidents submitted` registra, con il login dell'utente stesso, un
invio che l'utente ha effettuato sul portale (un atto personale); la CLI non
invia nulla.

Strumenti MCP: `list_incidents`, `create_incident` (con `alarm_event_id`: da
un allarme), `update_incident`, `add_incident_timeline_entry`,
`assess_incident_significance` (solo risposte), `get_incident_draft` (json,
o pdf nell'archivio con un link), `save_incident_action`,
`get_incident_kpis`, e quelli del SIEM `list_siem_destinations`,
`test_siem_destination`. **Il server MCP non registra mai un invio, non
decide mai la significatività e non firma mai**: nessuno strumento lo fa,
un `significant` o una `signature` negli argomenti di uno strumento vengono
scartati, e la route degli invii rifiuta le richieste marcate
`X-OpenEdge-Client: mcp`.

## Limiti

- Non è una consulenza legale; l'utente decide la significatività ed effettua
  l'invio.
- Nessuna integrazione con il portale ACN (nessuna API pubblica): bozze da
  copiare o allegare, invii registrati a mano.
- La revisione di RSIT, i valori della tassonomia TC-ACN (campo libero) e i
  campi del modulo del portale ACN sono ***da verificare*** (vedi sopra).
- I regimi settoriali che si applicano al posto della NIS2 o in aggiunta a
  essa (DORA per i soggetti finanziari, il Perimetro di sicurezza nazionale
  cibernetica) non sono modellati.
- Il registro delle violazioni di dati personali (GDPR art. 33(5)) comprende
  anche violazioni che non sono incidenti informatici: qui ci sono quelle
  registrate come incidenti.
- La UI inserisce gli asset coinvolti come testo; per ora il riferimento a
  un asset dell'inventario (`asset_id`) si imposta tramite API, CLI e MCP.
- Le evidenze sono conservate nel database: dimensionarle nei backup.

## Test

- `internal/nis2`: la tempistica (24/72 h a cavallo di entrambi i cambi
  dell'ora legale, mesi limitati a fine mese e su due calendari, ogni stato,
  relazioni finali e mensili sui progressi per un incidente in corso o
  risolto, intermedia su richiesta), il Garante e i destinatari (anche per un
  incidente non significativo, con il loro conteggio), soglie degli avvisi, l'aiuto alla significatività
  (vincolante, guida, solo essenziali), la tassonomia, le bozze (campi
  mancanti, entrambe le lingue, IoC) e i KPI (esercitazioni escluse); su
  Postgres (`OPENEDGE_TEST_DSN`): chi gestisce e chi segnala, un assessor
  escluso finché non è nel team, impostazioni, scadenze e gli avvisi alle
  soglie (una volta, il più urgente, il modulo spento, scaduta), la decisione
  di significatività, un invio congelato nella catena di audit (rifiutato a
  un utente, immutabile, una modifica alle spalle del database trovata),
  presa di conoscenza e cancellazione bloccate da una notifica, azioni (il
  responsabile aggiorna solo lo stato), evidenze (tipi, upload idempotenti,
  pcap), un incidente da un allarme (una volta; l'allarme di un'altra
  organizzazione non trovato), esercitazioni escluse dai KPI, i PDF in
  entrambe le lingue, un'altra organizzazione esclusa.
- `services/cli`: gli strumenti elencati, nessuno registra, decide o firma.
- `services/web-ui`: conti alla rovescia, toni, la fase da inviare ora,
  l'aiuto, i moduli (`src/lib/incidents.test.ts`); la pagina dell'incidente
  — cosa inviare ora con i campi mancanti, registrazione di un invio, un
  segnalante in sola lettura
  (`src/pages/incidents/IncidentDetailPage.test.tsx`).
- `test/acceptance/nis2.sh` (incluso da `run.sh`): vedi
  [test/acceptance/README.md](../../test/acceptance/README.md).
