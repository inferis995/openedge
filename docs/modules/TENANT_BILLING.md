# Ripartizione consumi e addebito agli inquilini

Modulo `tenant_billing`, pacchetto **Energia** (richiede il modulo `energy`).
Ripartisce i consumi dei contatori di un edificio tra i suoi inquilini e li
prezza in **rendiconti di addebito** per periodo: centri commerciali, uffici
multi-tenant, condomini con contabilizzazione, poli logistici.

> **Non è fatturazione elettronica.** Un rendiconto è un documento di
> ripartizione e addebito dei consumi: non è una fattura, non viene inviato
> allo SdI e non produce FatturaPA. La fattura (se serve) la emette il
> gestionale contabile, che può importare il CSV dei rendiconti.

## Cosa riusa

| Blocco | Da dove viene |
|---|---|
| Contatori, tag, modo (contatore o potenza), moltiplicatore, sito | il pacchetto Energia (`energy_meters`, [ENERGY.md](ENERGY.md)) |
| Fasce F1/F2/F3 e altri calendari | i calendari dei report (`it-arera-f123` o `calendar:<id>`, [REPORTS.md](REPORTS.md)) |
| Festività aggiuntive (patrono, chiusure) | un calendario dell'automazione ([AUTOMATION.md](AUTOMATION.md)) |
| Dati a intervalli e letture | lo storico ([HISTORIAN.md](HISTORIAN.md)) |
| PDF | il motore dei report |

Il modulo aggiunge solo ciò che serve alla ripartizione: inquilini, unità,
opzioni di fatturazione dei contatori, letture manuali e sostituzioni, regole,
tariffe per inquilini, rendiconti e note.

## Modello

- **Inquilino**: ragione sociale, partita IVA, codice fiscale, referente,
  indirizzo, periodo del contratto, ciclo di fatturazione (mensile,
  bimestrale, trimestrale, personalizzato), attivo o no. Un inquilino già
  addebitato non si elimina: si disattiva.
- **Unità** (spazio locato): nome, piano, superficie in m², inquilino (vuota =
  sfitta). La superficie di un inquilino è la somma delle sue unità.
- **Opzioni del contatore**: il servizio addebitato (energia elettrica,
  termica, frigorifera, acqua, gas; per default quello del vettore del
  contatore: un contatore di calore di un circuito di acqua refrigerata si
  imposta su "frigorifera") e il **valore di giro** del registro (es.
  `1000000` per sei cifre).
- **Letture manuali**: una lettura sul posto, oppure la coppia di una
  **sostituzione** (`replace_old`: ultima lettura del vecchio contatore;
  `replace_new`: prima lettura del nuovo, allo stesso istante).
- **Regola di ripartizione**: una formula di contatori (somma di `plus` meno
  somma di `minus`) e un metodo:
  - `shares`: quote percentuali fisse per inquilino (al massimo 100 %; il
    resto resta alla proprietà);
  - `area`: in proporzione ai m² delle unità degli inquilini (con
    `include_vacant` le unità sfitte entrano nel denominatore e la loro parte
    resta alla proprietà);
  - `consumption`: in proporzione ai consumi propri degli inquilini dello
    stesso servizio (quanto hanno ricevuto dalle regole `shares` del
    periodo).
  Il **contatore virtuale** "generale meno sottocontatori" è una regola con il
  generale in `plus` e i sottocontatori in `minus`: tipicamente le parti
  comuni, ripartite per superficie.
- **Tariffa**: servizio, sito (o tutti), prezzi per fascia di un calendario
  (o monoraria, chiave `flat`), calendario delle festività aggiuntive, quota
  fissa mensile, IVA, validità. Vale la tariffa del sito prima di quella
  generale, poi quella iniziata più di recente, valida al primo giorno del
  periodo.

## Calcolo di un periodo

Il periodo è di giorni interi `[dal, al]` nel fuso del sito (impostazioni dei
report, poi sito, poi organizzazione): da mezzanotte del primo giorno a
mezzanotte dopo l'ultimo, quindi un giorno di cambio dell'ora ha 23 o 25 ore.

Per ogni contatore nominato dalle regole:

1. **Registri agli estremi**: una lettura manuale entro ±24 h dall'estremo,
   altrimenti il registro dello storico in quell'istante (tra due letture un
   contatore ha contato in modo uniforme).
2. **Consumo dalle letture** (contatori in modo `counter`): ciò che il
   contatore ha contato tra i due registri, attraverso sostituzioni,
   azzeramenti e giri. Una discesa è un **giro del registro** se il contatore
   ha il valore di giro, altrimenti un azzeramento o una sostituzione che
   nessuno ha scritto: si conta ciò che mostra dopo, e la riga del rendiconto
   lo dice ("contatore sostituito o azzerato nel periodo"). Ciò che è stato
   contato durante un'interruzione è compreso. Il risultato è moltiplicato
   per il moltiplicatore del contatore. Un contatore in modo `power` usa
   l'integrale della potenza sul tempo in cui è nota, e se sotto il 95 % la
   riga dice quanta parte del periodo è.
3. **Dati mancanti**: un contatore letto l'ultima volta più di un giorno prima
   della fine conta ciò che ha segnato fino a quella lettura, e i giorni che
   restano sono **stimati** con la media giornaliera dei giorni noti, quelli
   letti del periodo e i 30 prima. Senza nessuna lettura nel periodo tutto il
   consumo è stimato con la media dei 30 giorni precedenti. La stima è
   segnalata nel rendiconto, nelle righe e nel PDF. Con meno di 7 giorni noti
   non c'è nulla da cui stimare: si conta ciò che è stato letto, o zero con
   "dati mancanti"; si aggiunge una lettura manuale e si ricalcola la bozza.
4. **Ripartizione per fasce**: con una tariffa a fasce, le quote di ogni
   fascia vengono dallo storico (quanto il contatore ha contato in ogni
   fascia, tagliata esattamente al suo bordo, sul calendario del sito con le
   sue festività); senza dati a intervalli, e per i giorni
   stimati, in proporzione alle ore di ogni fascia. Le quote si
   applicano al consumo dalle letture, che resta la grandezza di riferimento.

Poi le regole (prima quelle per quote, poi superficie e consumi) danno a ogni
inquilino una quantità per fascia; una fascia della formula che risulta
negativa (sottocontatori che misurano più del generale) vale zero con un
avviso. I prezzi della tariffa danno gli importi; la quota fissa è
**proporzionata ai mesi di calendario** del periodo (un mese intero vale 1,
metà marzo 16/31); l'IVA è calcolata per aliquota sugli imponibili.

## Rendiconti

| Stato | Cosa si può fare |
|---|---|
| anteprima | calcolata e non salvata (`POST /preview`, ogni membro, anche via MCP) |
| bozza | salvata per inquilino e periodo; ricalcolabile, eliminabile |
| emesso | numerato (`R-2026-0001`), **bloccato**: letture, quantità, importi e dati dell'inquilino restano quelli dell'emissione |

Un rendiconto emesso non si modifica né si elimina (409 `statement_locked`).
Una rettifica è una **nota**: `POST /statements/:id/correct` ricalcola il
periodo con le letture di oggi e mette nella nota la differenza riga per riga
rispetto al rendiconto e alle note già emesse; se il totale scende è una
**nota di credito** (`NC-2026-0001`), se sale una **nota di debito**
(`ND-2026-0001`). Si possono aggiungere rettifiche a mano (testo, importo,
IVA) o fare una nota di sole rettifiche (`no_recompute`). Rigenerare un
periodo lascia stare i rendiconti emessi e lo dice.

Il PDF (italiano per default, `?lang=en`) riporta intestatario con P. IVA e
codice fiscale, periodo, per ogni contatore letture iniziali e finali con la
fonte (manuale o storico), consumo e metodo (letture, stima, sostituzioni,
giro), le righe per regola e fascia con il metodo di ripartizione e la
quota, i totali per aliquota IVA, gli avvisi e la dicitura che non si tratta
di una fattura. Il CSV per la contabilità (`;` come separatore) ha una riga
per rendiconto e aliquota: numero, tipo, data di emissione, inquilino, P. IVA,
codice fiscale, periodo, imponibile, IVA, totale, riferimento della nota.

## API

Tutte sotto `/api/tenant-billing`, dietro il modulo. Leggere e fare
l'anteprima: ogni membro; configurare, generare, emettere, rettificare: gli
amministratori. Ogni modifica è registrata nell'audit.

| Metodo | Percorso | |
|---|---|---|
| GET | `/meta` | servizi, metodi, cicli, calendari |
| GET/POST/PUT/DELETE | `/tenants[/:id]` | inquilini |
| GET/POST/PUT/DELETE | `/units[/:id]` | unità |
| GET, PUT | `/meters`, `/meters/:id` | contatori dell'Energia con opzioni |
| GET/POST/DELETE | `/readings[/:id]` | letture manuali e sostituzioni |
| GET/POST/PUT/DELETE | `/rules[/:id]`, `/tariffs[/:id]` | regole, tariffe |
| POST | `/preview` | anteprima `{site_id, from, to, tenant_ids?}` |
| POST | `/statements/generate` | bozze del periodo |
| GET | `/statements`, `/statements/:id`, `/statements/:id/pdf`, `/statements/export.csv` | elenco, dettaglio con le note, PDF, CSV |
| POST | `/statements/:id/recompute`, `/issue`, `/correct` | ricalcolo bozza, emissione, nota |
| DELETE | `/statements/:id` | solo bozze |

## Interfaccia, CLI, MCP

- **Energia → Addebiti inquilini**: periodo (sito, ciclo, date), anteprima,
  generazione, elenco con emissione, ricalcolo, rettifica, PDF e CSV.
  **Energia → Inquilini e regole**: inquilini, unità, contatori con letture,
  regole, tariffe.
- CLI: `openedge tenants list|preview|generate|statements|issue|correct|pdf|export`.
- MCP (solo lettura e anteprima): `list_tenants`, `list_tenant_statements`,
  `preview_tenant_statements`. L'agente **non emette** rendiconti e non fa
  rettifiche: lo fa una persona.

## Limiti

- Non è un sistema di fatturazione elettronica né un gestionale contabile.
- Le quote di un inquilino il cui contratto copre solo parte del periodo non
  sono riproporzionate: il rendiconto lo segnala.
- I prezzi sono quelli della tariffa valida al primo giorno del periodo; un
  cambio di tariffa a metà periodo si gestisce con due periodi.
