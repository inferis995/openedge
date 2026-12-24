# Politica di sicurezza

OpenEdge gira negli stabilimenti: legge i PLC e può scriverci. Una
vulnerabilità qui può muovere una valvola. Questa pagina dice quali versioni
ricevono le correzioni di sicurezza, come segnalarci una vulnerabilità, cosa
succede dopo e in quanto tempo, e come vengono informati i clienti.

Rilasci, canali e come verificare ciò che si installa: [docs/development/RELEASES.md](docs/development/RELEASES.md).

## Versioni supportate

| Canale | Che cos'è | Correzioni di sicurezza |
|---|---|---|
| `stable` | Il rilascio più recente, pubblicato all'incirca ogni mese | Fino al rilascio `stable` successivo; per riceverle bisogna aggiornare |
| `lts` | Un rilascio marcato come supporto a lungo termine, per le installazioni on-prem che non possono seguire la cadenza mensile | **12 mesi** dal rilascio LTS, come patch release sulla stessa linea `X.Y` (`:X.Y-lts`) |
| tutto il resto | Rilasci `stable` più vecchi, pre-release (`-rc.N`), build di master (`:sha-…`) | Nessuna: aggiornare a `stable` o all'`lts` corrente |

Una correzione arriva prima su `master`, esce nel rilascio `stable` successivo
(o in una patch release, se non può aspettare) e viene riportata su ogni linea
LTS ancora entro i suoi 12 mesi.

L'elenco delle linee LTS e delle loro date di fine è in
[docs/development/RELEASES.md](docs/development/RELEASES.md#linee-lts).

> **Periodo di supporto secondo il Cyber Resilience Act.** Il Regolamento (UE)
> 2024/2847 chiede al fabbricante di dichiarare un periodo di supporto che
> rifletta per quanto tempo si prevede che il prodotto venga usato, in linea di
> principio almeno cinque anni (art. 13, par. 8), e di mantenere disponibile
> ogni aggiornamento di sicurezza per almeno dieci anni dalla sua emissione
> (art. 13, par. 9). La finestra LTS di 12 mesi indicata sopra è l'attuale
> politica tecnica, non quella dichiarazione: il periodo di supporto per
> prodotto e contratto sarà fissato prima che si applichino gli obblighi
> principali del Regolamento (11 dicembre 2027).

## Segnalare una vulnerabilità

**Non aprire una issue, una pull request o una discussione pubblica.**

Segnalarla in privato tramite GitHub:
**[Security → Report a vulnerability](https://github.com/inferis995/openedge/security/advisories/new)**
(segnalazione privata delle vulnerabilità). La vedono solo i maintainer.

Includere, per quanto possibile:

- la versione (`openedge version`, `GET /api/system/version` o il tag
  dell'immagine);
- il componente (core-api, web UI, driver-manager, un driver, l'historian,
  l'installer edge, la CLI/server MCP) e il tipo di installazione (on-prem,
  overlay cloud, edge box);
- cosa serve a un attaccante (posizione in rete, un account, quale ruolo) e
  cosa ottiene;
- i passi o un proof of concept; i log con i segreti rimossi.

Se non è possibile usare GitHub, chiedere un contatto privato tramite un
qualsiasi canale pubblico, senza dettagli, e ve ne forniremo uno.

Non intraprendiamo azioni legali contro la ricerca in buona fede che rispetta
questa politica: testare solo installazioni di proprietà o che si è
autorizzati a testare, mai l'impianto di un cliente; non accedere, modificare
o conservare dati altrui oltre quanto serve a dimostrare il problema; fermarsi
e avvisarci se si raggiungono apparecchiature di produzione.

## Cosa succede dopo, e in quanto tempo

| Passo | Obiettivo |
|---|---|
| Conferma di ricezione della segnalazione | **72 ore** |
| Prima valutazione: confermata o no, gravità (CVSS v3.1/v4.0), versioni interessate | 7 giorni |
| Correzione rilasciata per una vulnerabilità **critica** (CVSS ≥ 9.0, o sfruttata attivamente) | **≤ 14 giorni** dalla conferma |
| Correzione rilasciata per una vulnerabilità alta (7.0–8.9) | ≤ 30 giorni |
| Media e bassa | il successivo rilascio `stable` programmato |

Quando una correzione richiede più tempo, per esempio perché cambia il modo in
cui i driver parlano con i PLC, vi spieghiamo il perché e pubblichiamo prima
una mitigazione nell'advisory.

Vi teniamo informati a ogni passo, vi citiamo nell'advisory salvo richiesta
contraria e concordiamo con voi la data di pubblicazione.

## Divulgazione coordinata

- L'embargo predefinito è di **90 giorni** dalla segnalazione, o fino al
  rilascio della correzione se arriva prima. Possiamo chiedere di estenderlo
  una volta, motivando; pubblichiamo prima se la vulnerabilità viene sfruttata.
- L'advisory e il rilascio corretto vengono pubblicati insieme. L'advisory è
  un GitHub Security Advisory (GHSA) su questo repository, con un CVE
  richiesto tramite GitHub come CNA.
- La sezione `### Security` del CHANGELOG del rilascio corretto rimanda
  all'advisory.

## Avvisi ai clienti

Quando esce una correzione, i clienti vengono informati di cosa è interessato
e di cosa fare:

1. **GitHub Security Advisory** su questo repository: versioni interessate e
   corrette, gravità, contromisure, riconoscimenti.
2. **Note di rilascio** (release GitHub e CHANGELOG): la voce `### Security`,
   nel rilascio che la corregge e in ogni patch release LTS.
3. **Avviso diretto** ai clienti con contratto di assistenza, al loro contatto
   di sicurezza registrato, **prima** della divulgazione pubblica quando
   l'embargo lo consente, così le installazioni on-prem e LTS possono
   pianificare l'aggiornamento; e senza indebito ritardo a tutti gli utenti
   quando la vulnerabilità è sfruttata attivamente (vedi sotto).
4. Le immagini corrette sono firmate e accompagnate da SBOM, così un cliente
   può verificare sia ciò che installa sia se un componente che tiene sotto
   controllo è interessato
   ([docs/development/RELEASES.md](docs/development/RELEASES.md#verificare-un-rilascio)).

## Vulnerabilità sfruttate attivamente e incidenti gravi (Cyber Resilience Act)

Il Regolamento (UE) 2024/2847 (Cyber Resilience Act), articolo 14, impone al
fabbricante di un prodotto con elementi digitali di notificare le
**vulnerabilità sfruttate attivamente** e gli **incidenti gravi che hanno un
impatto sulla sicurezza del prodotto**. Gli obblighi di notifica si applicano
dall'**11 settembre 2026**; il resto del Regolamento dall'11 dicembre 2027.

Le notifiche vanno **contemporaneamente** al CSIRT designato come
coordinatore nello Stato membro dello stabilimento principale del fabbricante
e all'ENISA, tramite la **piattaforma unica di segnalazione** gestita
dall'ENISA (art. 16). Le scadenze del Regolamento, contate dal momento in cui
il fabbricante **ne viene a conoscenza**:

| | Vulnerabilità sfruttata attivamente | Incidente grave |
|---|---|---|
| Preallarme | **24 ore**: in quali Stati membri il prodotto è messo a disposizione | **24 ore**: incluso se si sospetta che sia causato da atti illeciti o dolosi |
| Notifica | **72 ore**: il prodotto, la natura dello sfruttamento e della vulnerabilità, le misure correttive o di mitigazione adottate e quelle che gli utenti possono adottare, quanto sono sensibili le informazioni | **72 ore**: la natura dell'incidente, una valutazione iniziale, le misure correttive o di mitigazione |
| Relazione finale | entro **14 giorni** da quando è disponibile una misura correttiva o di mitigazione | entro **un mese** dalla notifica dell'incidente |

La nostra procedura:

1. **Presa di conoscenza → apertura di un incidente.** Chi viene a sapere che
   una vulnerabilità di OpenEdge è sfruttata (una segnalazione, un cliente, la
   threat intelligence, le scansioni notturne) apre subito un GitHub Security
   Advisory privato e nomina un responsabile. Vi si registra il momento della
   presa di conoscenza: da lì parte il conteggio delle 24 ore.
2. **Entro 24 ore: preallarme** sulla piattaforma unica di segnalazione
   dell'ENISA, al CSIRT coordinatore (Italia: CSIRT Italia, presso l'Agenzia
   per la Cybersicurezza Nazionale), con gli Stati membri in cui sono note
   installazioni interessate.
3. **Entro 72 ore: notifica**, con i dettagli di cui sopra, e
   **informazione agli utenti interessati** sulla vulnerabilità e sulle
   mitigazioni che possono applicare, senza indebito ritardo (art. 14, par. 8):
   avviso diretto ai clienti e un advisory pubblico se esiste una mitigazione.
4. **Correzione** con le scadenze delle vulnerabilità critiche (≤ 14 giorni),
   riportata su ogni linea LTS supportata; rilascio firmato; advisory
   pubblicato.
5. **Entro 14 giorni dalla disponibilità della correzione: relazione finale**:
   descrizione, gravità e impatto, l'autore se noto, l'aggiornamento di
   sicurezza o le altre misure.
6. **Dopo:** una revisione post-incidente nel thread privato dell'advisory;
   cosa è cambiato nel codice, nei test e in questa procedura.

Una vulnerabilità segnalata che **non** risulta sfruttata segue il processo di
divulgazione coordinata descritto sopra; la notifica a 24/72 ore del CRA non
si applica, ma viene corretta e divulgata con le stesse scadenze.

I componenti che non abbiamo scritto noi (moduli Go, pacchetti npm, immagini
di base) sono tracciati tramite gli SBOM pubblicati con ogni rilascio e le
scansioni descritte in
[docs/development/DEPENDENCY-SECURITY.md](docs/development/DEPENDENCY-SECURITY.md).
Una vulnerabilità che troviamo in uno di essi viene segnalata anche ai suoi
maintainer (art. 13, par. 6).

Questa sezione è la nostra lettura del Regolamento, a uso tecnico. Non è una
consulenza legale; prevalgono il testo del Regolamento (UE) 2024/2847 e le
linee guida pubblicate dall'ENISA.

## Integrità dell'audit trail e firme elettroniche

L'audit trail rende evidente ogni manomissione: il database concatena ogni
record di un'organizzazione al precedente con un hash SHA-256 e rifiuta
`UPDATE`, `DELETE` e `TRUNCATE` su di esso; un job di verifica trova il primo
anello rotto, e ogni giorno un ancoraggio firmato della testa di ogni catena
viene scritto fuori dal database. Le firme elettroniche richiedono la password
del firmatario (e il codice MFA) a ogni firma, e non sono mai accettate dal
server MCP, da una API key o da un token OAuth delegato. Un modo per alterare
il registro senza che la verifica se ne accorga, o per apporre una firma senza
che una persona si autentichi di nuovo, è una vulnerabilità: va segnalata come
sopra. Come funziona, da cosa protegge e da cosa no (un superuser del database
può comunque disattivare i trigger, ed è proprio ciò che la verifica e gli
ancoraggi servono a rilevare): [docs/modules/COMPLIANCE.md](docs/modules/COMPLIANCE.md).
