# Storico dei tag, trend ed esportazioni

Che cosa viene salvato di ogni tag e quando, come si leggono medie, totali e
tempi, la pagina del trend, i file CSV ed Excel, la conservazione. Lo storico
fa parte del core (moduli `historian` e `trend`): è sempre attivo, per ogni
organizzazione.

- Codice: `services/engine-historian` (riceve le letture dall'Unified
  Namespace e le salva; le regole sono in `storepolicy.go`),
  `internal/history` (tutte le letture e tutti i calcoli: un solo motore per
  trend, statistiche, esportazioni, report, OEE, energia),
  `internal/handlers/history*.go` e `trend_views.go` (API),
  `internal/db/history.go` e `retention.go` (tabelle, sintesi, conservazione).
- UI: **Trend** (`/trend`), **Storicizzazione** (`/history-storage`), la
  scheda *Storico* del singolo tag, **Impostazioni → Sistema** per la durata.
- CLI: `openedge history`, `openedge trends`, `openedge settings
  history-retention` e `history-max-interval`. Strumenti MCP
  [più sotto](#cli-e-mcp).
- Dove aspettano i valori quando il database o il broker si fermano:
  [HIGH_AVAILABILITY.md](../deploy/HIGH_AVAILABILITY.md).

## L'idea di fondo

Uno storico non deve contenere ogni lettura: deve sapere **quanto valeva il
tag in ogni istante**. Da qui vengono tutte le regole di questa pagina:

1. un valore vale **fino al successivo** (o va verso il successivo in linea
   retta, se è una misura);
2. smette di valere quando si sa che non è più noto: una lettura cattiva, un
   gateway scollegato. Da lì comincia un **buco**, e un buco non viene mai
   coperto con una linea né contato in una media;
3. ogni calcolo **pesa il tempo**: un valore rimasto otto ore conta otto ore,
   anche se è una sola riga, e un segnale che manda mille letture in un
   minuto conta un minuto.

## Che cosa viene salvato

Per ogni tag si sceglie se salvarlo e come. Le impostazioni valgono **subito**,
senza riavviare niente, dalla prossima lettura.

| Impostazione | API e CLI | Significato |
|---|---|---|
| Storicizza | `historize` | se spento, del tag esiste solo il valore corrente |
| Modo | `mode` | `change`, `all` o `interval` (sotto) |
| Banda morta | `deadband` | nell'**unità del tag** (0,5 = mezzo grado). Un cambiamento conta quando è grande almeno così; 0 = ogni cambiamento |
| Non più spesso di | `min_interval_ms` | tempo minimo tra due letture salvate, fino a un giorno; 0 = nessun limite |
| Almeno ogni | `max_interval_s` | se il valore non cambia, una lettura viene salvata lo stesso dopo questo tempo. `null` = il valore dell'installazione, **600 secondi** se nessuno l'ha cambiato ([sotto](#conservazione-e-spazio)); 0 = mai, solo i cambiamenti |
| Linea | `trend_line` | come si va da una lettura all'altra: `auto`, `linear`, `step` (sotto) |

I tre modi:

| Modo | Che cosa salva | Per |
|---|---|---|
| `change` (predefinito) | una lettura che è cambiata di almeno la banda morta, o che arriva quando è passato il tempo massimo | quasi tutto: misure, stati, contatori |
| `all` | ogni lettura che arriva, non più spesso del minimo | dati rari, analisi, pesate: ogni messaggio è un fatto |
| `interval` | la prima lettura di ogni intervallo dell'orologio lungo `min_interval_ms` (obbligatorio): con 60 000, una al minuto | segnali veloci di cui basta un campione a passo fisso |

Una lettura che non aggiunge niente non viene salvata: il valore è ancora
quello. Tre volte, però, una riga in più ci vuole, perché senza di essa lo
storico direbbe il falso:

- **appena prima di un salto** (sotto);
- **l'ultima di una raffica.** Un valore scartato solo perché arrivato troppo
  presto viene salvato appena il minimo è passato, se nel frattempo non ne è
  arrivato uno più nuovo;
- **il cambio di qualità**, sempre.

### La riga appena prima di un salto

Un livello resta a 40 per nove minuti e poi passa a 80:

| Arriva | Salvata | Perché |
|---|---|---|
| 10:00:00 → 40 | sì | è la prima |
| 10:01:00 → 40 | no | è uguale |
| 10:09:00 → 40 | sì, **quando arriva la successiva** | è il valore tenuto fino a quel momento |
| 10:09:01 → 80 | sì | è cambiato |

Con le sole righe delle 10:00:00 e delle 10:09:01 la retta tra le due
mostrerebbe una salita lunga nove minuti che non c'è mai stata, e la media
sarebbe 60 invece di 40. Per questo, quando un tag a linea retta cambia, lo
storico salva anche l'ultima lettura prima del cambiamento, che fino a lì era
di troppo. Per i tag a gradini non serve.

Un driver che manda **solo i cambiamenti** quella lettura non l'ha mai
mandata. Se tace da più di dieci secondi e poi il valore salta, lo storico
scrive da sé il valore tenuto fino a una scansione prima: stessa qualità,
`source` = `held`. Non è un doppione: è il valore che c'era.

### Un messaggio ogni otto ore

Un'analisi di laboratorio, un sensore a batteria, un contatore letto a ogni
turno: non serve nessuna impostazione. Il tempo massimo si controlla **quando
arriva una lettura**, quindi ogni messaggio a otto ore dal precedente viene
salvato, anche se il valore è lo stesso, e lo storico non inventa niente in
mezzo. Sul trend il punto precedente al periodo mostrato tiene il valore al
bordo sinistro, la media di un turno esiste anche se in quel turno non è
arrivato niente, e `history storage list` mostra 3 letture al giorno e l'ora
dell'ultima, così si vede se il sensore ha smesso di trasmettere. Per
conservare anche due messaggi uguali arrivati a pochi minuti di distanza, il
modo è `all`.

### Quale impostazione scegliere

| Segnale | Modo | Altro |
|---|---|---|
| Misura analogica (temperatura, pressione, livello) | `change` | banda morta pari alla precisione dello strumento: 0,1–0,5 % del campo |
| Stato, booleano, allarme | `change` | nessuna banda morta |
| Contatore, totalizzatore | `change` | nessuna banda morta; se conta di continuo, un minimo di 10–60 s |
| Dato raro (analisi, pesata, lettura a turno) | `all` | |
| Segnale veloce (vibrazione, corrente, 100 ms) | `interval`, o `change` con un minimo | la forma dell'onda non serve? un campione al secondo |
| Testo (ricetta, codice lotto) | `change` | |

Meglio non spegnere il tempo massimo (0) su una misura: una lettura ogni
dieci minuti costa pochissimo e dice che lo strumento era vivo.

Le impostazioni si cambiano dalla pagina *Storicizzazione* (anche per molti
tag insieme), dal modulo del tag, dal foglio Excel/CSV dei tag, dalla CLI o
dalle API. Servono i permessi di amministratore; chiunque veda il tag può
leggerle.

```bash
openedge history storage list --gateway 1
openedge history storage set temperatura livello --mode change --deadband 0.2
openedge history storage set analisi_8h --mode all
openedge history storage set vibrazione --mode interval --min-interval 1s
```

### Tipi di dato

- **Numeri**: come arrivano, già in unità ingegneristiche
  ([EU_SCALING.md](../reference/EU_SCALING.md)). Un testo al posto di un
  numero, NaN, o un valore oltre 10¹⁰⁰ sono letture cattive.
- **BOOL**: 1 e 0. `true`, `on`, `yes` e i loro contrari sono riconosciuti.
- **STRING**: il testo, fino a 1000 caratteri.
- **Valori con un nome** (0 = Ferma, 1 = In marcia): si salva il numero; i
  nomi compaiono in trend, tabelle ed esportazioni.

### Linea retta o gradini

Con `auto`:

| Tag | Linea |
|---|---|
| REAL, LREAL | retta: una misura passa per i valori intermedi |
| BOOL, STRING, tag con i nomi degli stati | gradini, sempre |
| altri interi | gradini |

`linear` e `step` cambiano la scelta: `step` per un setpoint REAL, `linear`
per una temperatura che arriva come INT. La linea non è solo il disegno:
decide anche medie, totali e valori ai bordi di un intervallo.

## Qualità e buchi

Una scala sola, dappertutto:

| Codice | Parola | Significato |
|---|---|---|
| 0 | buona | |
| 1 | incerta | il valore c'è e si usa, ma chi lo ha mandato non lo garantisce, o è un valore ripreso dopo un'interruzione |
| 2 | cattiva | nessun valore: comincia un buco |

Quello che lo storico scrive da sé si riconosce dall'origine della riga:

| Quando | Riga |
|---|---|
| letture cattive | una sola riga senza valore quando il periodo cattivo comincia, per quanto duri |
| il gateway o il dispositivo non è più collegato | una riga senza valore da quel momento, `source` = `offline` |
| il collegamento torna ma il dispositivo non manda subito una lettura nuova | dopo 15 secondi il valore di prima viene ripreso dal momento del ritorno, **incerto**, `source` = `held`; vale fino alla prima lettura vera |
| tutto il server è rimasto spento più di un minuto (manca la corrente) | alla ripartenza, una riga senza valore da quando il broker è stato visto l'ultima volta, `source` = `offline`; poi come per un gateway che torna |
| una persona forza il valore di un tag | il valore forzato, `source` = `manual`; per gli allarmi di mancata comunicazione non è un segno di vita del dispositivo |
| la storicizzazione viene spenta | una riga senza valore, `source` = `off`; riaccendendola si salva il valore corrente |

Una media di un'ora con mezz'ora di buco è la media della mezz'ora nota, e
`percent_good` dice 50. Se di un intervallo non si sa nulla il risultato è
vuoto (`null`, un trattino, una cella vuota), **mai zero**.

### Un gateway che si scollega e torna

Il gateway cade alle 10:00 e torna alle 10:20. Dei suoi tag resta:

- fino alle 10:00 l'ultimo valore, chiuso dalla riga `offline`;
- dalle 10:00 alle 10:20 niente: un buco, fuori da medie e tempi;
- dalle 10:20 la prima lettura nuova. Un tag che non la manda entro 15
  secondi, perché arriva ogni otto ore o solo quando cambia, riprende il
  valore di prima, segnato incerto. Senza questa riga, venti minuti di
  collegamento perso costerebbero otto ore di dati.

Se il gateway ha continuato a leggere e **conserva** ciò che non ha potuto
mandare, le sue letture vanno al loro posto quando arrivano, il buco si
riempie, e il valore ripreso diventa l'ultimo di quelli: un contatore passato
da 100 a 130 nel frattempo riparte da 130.

### Il server che si spegne

Finché è via solo l'historian (un aggiornamento, un riavvio) non manca niente:
il broker conserva i valori e li consegna alla ripartenza. Se si spegne anche
il broker, nessuno può ricevere niente. Alla ripartenza l'historian lo capisce
da solo, confrontando l'ultima volta che ha visto il broker (la scrive su disco
ogni dieci secondi) con il momento in cui il broker è ripartito: i valori di
tutti i tag finiscono lì e l'interruzione compare tra i collegamenti, con il
testo `OpenEdge was off`. Sotto il minuto non segna nulla: è il riavvio dei
programmi.

Le letture che un gateway ha conservato nel frattempo vanno al loro posto e
riempiono il buco.

Serve il disco dell'historian (`HISTORIAN_SPOOL_DIR`, già montato dai file
Compose) e un broker che dica da quanto è acceso (`$SYS/broker/uptime`:
Mosquitto lo fa).

## Orari, ritardi e correzioni

L'ora di una lettura è quella che porta con sé; se non ne ha, quella di
arrivo. Gli orari sono salvati in UTC al millisecondo e mostrati nell'ora
dell'impianto (il fuso del sito, altrimenti quello dell'organizzazione).
Giorni, settimane e mesi sono quelli del calendario dell'impianto: il giorno
del cambio dell'ora dura 23 o 25 ore.

| Che cosa arriva | Che cosa succede |
|---|---|
| una lettura **in ritardo** (un edge rimasto isolato una notte, un logger che scarica la memoria) | va al suo posto, anche se è uguale a quella prima. Il valore corrente resta il più recente |
| una lettura con **lo stesso istante** di una già salvata | la sostituisce: è il modo di **correggere** un valore. Lo stesso valore con una qualità peggiore non corregge niente |
| un'ora che **non può essere vera** (oltre 5 minuti nel futuro, prima del 2001 perché è da lì che ripartono gli orologi senza batteria, prima di quanto lo storico conserva) | l'orologio del dispositivo è sbagliato: la lettura viene salvata **all'ora di arrivo** e contata |
| un **registro più vecchio della conservazione** (un logger che svuota due anni di memoria dove se ne conserva uno) | le letture troppo vecchie sono **lasciate fuori** e contate, le altre salvate. Quelle verrebbero cancellate il giorno stesso, e messe all'ora di arrivo sarebbero valori di adesso, falsi |

**Orologio sbagliato o registro vecchio?** Si distinguono dal passo: un
orologio sbagliato va avanti alla velocità del nostro, un registro attraversa
giorni in pochi secondi. La prima lettura da sola non lo dice: se è più
recente dell'ultima che si conosce del tag vale come registro, altrimenti come
orologio sbagliato, e quella sola resta all'ora di arrivo.

Un orologio tornato indietro, ma di un tempo che può essere vero, non si
riconosce nello storico: le sue letture vanno dove dicono. Il valore corrente
non resta fermo per questo: se vanno avanti alla velocità del nostro orologio,
le segue all'ora di arrivo.

Il log dell'historian dice quale gateway ha l'ora sbagliata (una volta
all'ora) e di quale tag sono le letture troppo vecchie. Le conta la metrica
`openedge_historian_sample_faults_total`, con `reason="wrong_clock"` e
`reason="too_old"`.

**Quanto in ritardo.** Trend, statistiche, report ed energia contano una
lettura in ritardo dalla lettura successiva; le sintesi si aggiornano da sole
per ritardi **fino a 30 giorni**. Lo storico dell'OEE si ricalcola da solo per
le ultime 48 ore: per giorni più vecchi `openedge oee recompute --from
2026-12-01 --to 2026-12-15` ([OEE.md](OEE.md#lo-storico)).

### Un limite da sapere

**Una lettura lasciata fuori non torna.** Un tag vale 40 alle 10:00, alle
10:01 e alle 10:02, e la seconda e la terza non sono state salvate perché
uguali. Alle 11:00 arriva in ritardo un 41 delle 10:00:30: viene salvato, ma
i 40 delle 10:01 e delle 10:02 non ci sono più, e per lo storico il valore è
41, o una retta che ne parte, fino alla riga dopo: al massimo il tempo di
*Almeno ogni* (10 minuti). Dove i ritardi sono normali e conta ogni lettura, il
modo è `all`.

## Come si calcola

Tutti i calcoli passano da `internal/history`: il trend, le statistiche, un
file Excel, un report mensile e l'OEE danno lo stesso numero per lo stesso
periodo.

Un esempio da rifare a mano. Tre letture: 10 alle 06:00, 20 alle 14:00, 40
alle 22:00. Media dalle 08:00 alle 16:00:

| Linea | Conto | Media |
|---|---|---|
| a gradini | 10 per 6 ore, 20 per 2 ore: (60 + 40) / 8 | **12,5** |
| retta | da 12,5 a 20 in 6 ore, da 20 a 25 in 2 ore: (97,5 + 45) / 8 | **17,8125** |
| media delle letture | dentro c'è una sola lettura | 20 |

La terza riga è quello che fa un foglio di calcolo con le letture esportate,
e con dati salvati al cambiamento è sbagliata: la chiede solo chi la vuole
(`sample_average`).

### Funzioni

| Funzione | Che cosa dà |
|---|---|
| `average` | media pesata nel tempo |
| `min`, `max` | estremi raggiunti, compreso il valore in vigore all'inizio |
| `range` | massimo meno minimo |
| `stddev` | deviazione standard, pesata nel tempo |
| `first`, `last` | valore all'inizio e alla fine dell'intervallo |
| `delta` | `last` meno `first` |
| `increase` | quanto è salito un **contatore** (sotto) |
| `integral` | valore × ore: da kW a kWh, da m³/h a m³ |
| `count` | letture valide salvate |
| `percent_good` | percentuale del tempo con un valore utilizzabile |
| `sample_average` | media delle letture, senza contare il tempo |

Per i tag STRING: `first`, `last`, `count`, `percent_good`.

### Contatori

`increase` somma le salite, a partire dal valore in vigore all'inizio del
periodo, e riconosce:

- **l'azzeramento** (sostituzione, riavvio): il contatore scende e si conta
  ciò che mostra dopo;
- **il giro del registro**: se scende da oltre il 90 % di 65 535 o di
  4 294 967 295 (anche letti con il segno) si conta anche il tratto fino alla
  fine;
- **il tremolio**: una discesa sotto l'1 % non è un azzeramento e non conta.

Tra due letture lontane un contatore a linea retta ha contato in modo
uniforme: di una lettura ogni otto ore, ogni ora ne ha un ottavo. Quello che
ha contato **durante un'interruzione** non è in `increase`, che parla solo del
tempo noto; energia, addebiti, utility e report lo recuperano come differenza
tra i registri prima e dopo, e dicono quanta parte del periodo è nota.

Su una misura che oscilla (una temperatura) `increase` è la somma di tutte le
salite: un numero esatto e inutile. È una funzione per contatori.

### Letture e sintesi

Accanto alle letture, TimescaleDB tiene tre sintesi (`tag_history_1m`, `_1h`,
`_1d`) con prima e ultima lettura, estremi, conteggi e somme di ogni minuto,
ora e giorno. Per ogni tag il motore sceglie il livello più fine che basta:

| Il tag, nel periodo chiesto | Che cosa viene letto |
|---|---|
| fino a 20.000 letture per un grafico, 600.000 per un calcolo | le letture stesse |
| di più, ma il periodo sta in un anno | i **minuti** |
| periodi più lunghi | le **ore**, poi i giorni |
| prima di quanto si conservano letture e minuti | le ore, poi i giorni |

Una lettura ogni minuto o più rada, quindi, in un calcolo su un anno è sempre
letta per intero. I bordi del periodo e le ore con letture cattive vengono
comunque dalle letture, e un intervallo più corto della sintesi non la usa
mai. Il campo `source` della risposta dice che cosa è stato letto (`raw`,
`1m`, `1h`, `1d`). Un picco non si perde: le sintesi ne conservano minimo e
massimo.

Senza TimescaleDB lo storico funziona su tabelle ordinarie: stessi risultati,
senza sintesi e senza compressione, quindi più lento sui periodi lunghi.

### Chi usa questi numeri

| Dove | Che cosa usa |
|---|---|
| Trend, tabella delle penne, statistiche | media, estremi e valori ai cursori; mai ricalcolati nel browser |
| Esportazioni | le letture come sono state salvate, o le funzioni su intervalli |
| [Report](REPORTS.md) | media nel tempo, incremento dei contatori, integrale; fasce e turni come intervalli; una colonna *Dati %* quando una parte non è nota |
| [Energia](ENERGY.md), [inquilini](TENANT_BILLING.md), [utility](UTILITY.md) | registri ai due estremi, azzeramenti e giri; integrale delle potenze; la parte del periodo realmente nota |
| OEE | tempo con la macchina in marcia dentro il tempo pianificato; pezzi come incremento del contatore; ciò che non è noto resta fuori |
| [Previsioni](FORECASTING.md), anomalie, [tag calcolati](CALCULATED_TAGS.md) | valori a passo fisso dallo stesso storico |

## Il trend

La pagina **Trend** mostra fino a 30 tag, di qualsiasi sito.

- **Penne**: si cercano per nome, indirizzo, luogo o unità. La tabella sotto
  il grafico dà per ogni penna valore al cursore, minimo, media, massimo,
  scala e unità; colore, spessore, linea e scala si cambiano da lì.
- **Disposizione**: una corsia per unità, una per penna, o tutte sovrapposte
  con la propria scala. Stati e testi sono bande di colore con il nome
  dentro.
- **Periodo**: preimpostazioni (ultimi 5 minuti … ultimo anno, oggi, ieri,
  settimana, mese), date e ore scritte a mano, frecce per il periodo prima e
  dopo. Gli orari sono quelli dell'impianto, non del dispositivo.
- **In diretta** o **fermo**. In diretta le letture arrivano mentre la pagina
  è aperta; dopo una pausa o una rete persa il tratto mancante viene chiesto
  di nuovo.
- **Che cosa si vede**: le letture una per una quando ci stanno; altrimenti
  la media con la fascia tra minimo e massimo, così un picco resta visibile.
  Un buco è vuoto, un valore incerto è tratteggiato, l'ultimo valore arriva
  fino a adesso e non oltre.
- **Due cursori, A e B**: valori, differenza, tempo, pendenza e media nel
  tempo tra i due.
- **Confronto** con il periodo precedente, un giorno, una settimana, un mese
  o un anno prima, o una data.
- **Sul grafico**: soglie degli allarmi, allarmi, gateway non connessi, note,
  la [previsione](FORECASTING.md).
- **Schede** sotto il grafico: *Penne*, *Analisi* (statistiche,
  distribuzione, tempo in ogni stato, tempo oltre le soglie, confronto tra
  due tag con il ritardo a cui si somigliano di più), *Letture* (con il tempo
  dalla precedente), *Note ed eventi*.
- **Viste salvate**: penne, periodo e disposizione con un nome, per tutta
  l'organizzazione. Le cambia, anche nel nome, chi le ha create o un
  amministratore; salvare con un nome già usato chiede prima di sostituire.
- **Note**: che cosa è successo, a un istante o per un periodo, su un tag o
  su tutto l'impianto (fino a 2000 caratteri). Le cambia l'autore o un
  amministratore.
- L'indirizzo della pagina contiene la vista: copiarlo la condivide.

## Esportare

**Esporta** nel trend, `openedge history export`, o `GET
/api/history/export`. Serve il permesso *Esportare dati*
(`can_export_data`), che gli amministratori hanno sempre.

| | CSV | Excel (`xlsx`) |
|---|---|---|
| Contenuto | letture come salvate, o valori a intervalli | lo stesso, con numeri e date veri |
| Righe al massimo | 5 000 000 | 1 000 000 |
| In più | | un foglio con periodo, fuso, autore e tag; il riepilogo statistico; le interruzioni; un grafico quando i valori sono a intervalli con una colonna per tag |

- **Righe e colonne**: una riga per lettura (`long`, predefinito per le
  letture) o una colonna per tag (`wide`, predefinito per gli intervalli).
- **Formato italiano** (`lang=it`): punto e virgola, virgola decimale,
  intestazioni in italiano, UTF-8 con BOM: Excel in italiano lo apre con un
  doppio clic. L'altro formato è internazionale: virgola, punto, date ISO
  8601 con il fuso. `separator`, `decimal` e `times` cambiano il singolo
  dettaglio.
- **La prima riga di un tag** può essere precedente al periodo: è il valore
  in vigore quando il periodo comincia, con la sua ora vera.
- Il file viene preparato **per intero** prima di essere inviato: un errore a
  metà è un errore, non un file che finisce prima e sembra completo. Per i
  file grandi passano minuti senza un byte: un proxy proprio davanti a
  OpenEdge deve aspettarli
  ([DEPLOYMENT.md](../deploy/DEPLOYMENT.md#esportazioni-lunghe-dietro-un-proxy)).
- Un periodo che comincia dove le letture non si conservano più non dà un file
  che comincia dopo: la risposta (`422`, `not_kept`) dice da quando ci sono e
  con quale intervallo si può chiedere il resto.
- Troppo grande: la risposta dice quante righe sarebbero e il massimo, prima
  di cominciare. Due file alla volta per installazione: il terzo aspetta 30
  secondi e poi riceve `503` con `Retry-After`.
- I testi che un foglio di calcolo prenderebbe per una formula vengono
  neutralizzati.

```bash
openedge history export temperatura livello --start yesterday --end today --lang it -o ieri.csv
openedge history export temperatura --start 2026-12-01 --interval 15m --functions average,min,max --format xlsx
```

## Conservazione e spazio

Due impostazioni valgono per tutta l'installazione e le cambia solo un
amministratore globale, in **Impostazioni → Sistema**, con `openedge settings`
o con `PUT /api/system/settings`:

| Impostazione | API | CLI |
|---|---|---|
| Durata dello storico: 365 giorni, da 1 a 3650, 0 per sempre. Accorciarla cancella i dati più vecchi e chiede conferma | `historian_retention_days` | `history-retention` |
| Ogni quanto salvare un valore che non cambia, per i tag che non hanno un tempo proprio: 600 secondi, 0 mai, fino a un anno. Vale subito | `historian_max_interval_s` | `history-max-interval` |

| Che cosa | Quanto resta |
|---|---|
| letture e sintesi al minuto | la durata scelta |
| sintesi orarie | tre volte tanto |
| sintesi giornaliere | per sempre |

Un trend di tre anni fa esiste quindi ancora, con i valori orari o
giornalieri. Il pacchetto Compliance può imporre durate, archivi e blocchi
propri ([COMPLIANCE.md](COMPLIANCE.md)).

Quanto spazio serve, misurato con TimescaleDB:

| | Per riga |
|---|---|
| lettura, primi 7 giorni | circa 180 byte, indici compresi |
| lettura, dopo 7 giorni (compressa) | circa 10 byte per una misura che varia; meno se cambia poco |
| sintesi al minuto, primi 7 giorni | circa 200 byte per ogni minuto con almeno una lettura |
| sintesi al minuto, dopo 7 giorni (compressa) | circa 50 byte per una misura che varia; meno se cambia poco |

Per un anno, un tag:

| Letture salvate | Righe | Spazio |
|---|---|---|
| 1 al secondo | 31,5 milioni | circa 450 MB |
| 1 al minuto | 525 000 | circa 40 MB (quasi tutto sintesi) |
| 1 ogni 10 minuti (valore fermo) | 52 000 | circa 5 MB |
| 3 al giorno | 1 100 | meno di 1 MB |

Il numero che conta è quindi **letture al giorno per tag**: `openedge history
storage list` lo mostra, e la prima cosa da fare quando il disco cresce è
dare una banda morta alle poche misure che scrivono a ogni scansione.

## API

Gli stessi nomi valgono nell'indirizzo di una `GET` e nel corpo JSON di una
`POST`. In `query`, `analysis`, `export`, `range` e `notes` un nome
sconosciuto è un errore `400`, non viene ignorato. Parametri, risposte e
codici di errore: [API.md](../reference/API.md#storico).

| Metodo | Percorso | |
|---|---|---|
| GET, POST | `/api/history/query` | letture o valori a intervalli, fino a 50 tag |
| GET, POST | `/api/history/analysis` | statistiche, stati, soglie, correlazioni |
| GET, POST | `/api/history/export` | file CSV o Excel, fino a 200 tag |
| GET | `/api/history/range` | prima e ultima lettura di ogni tag |
| GET | `/api/history/events` | connessioni e disconnessioni dei gateway |
| GET, POST | `/api/history/notes` | note; `PUT` e `DELETE` su `/api/history/notes/{id}` |
| GET, PUT | `/api/history/storage` | come viene salvato ogni tag; `PUT` per amministratori |
| GET, POST | `/api/trend-views` | viste salvate; con `id` una `POST` cambia il nome; `DELETE /api/trend-views/{id}` |

```bash
# media, minimo e massimo per turno di 8 ore, nell'ora dell'impianto
curl -s "$URL/api/history/query?tag_ids=1,2&start=yesterday&end=today&interval=8h&functions=average,min,max,percent_good" \
  -H "Authorization: Bearer $TOKEN" -H "X-Organization-ID: 2"
```

## CLI e MCP

I tag si indicano per numero, per nome o per percorso
(`"Sede / Reparto / plc1 / temperatura"`).

```bash
openedge history query analisi_8h --start now-3d                       # le letture come salvate
openedge history query temperatura --interval 1h --start today         # un valore all'ora
openedge history stats temperatura --start yesterday --end today --above 70
openedge history range analisi_8h                                      # prima e ultima lettura
openedge history events --start now-7d                                 # gateway collegati e no
openedge history notes add "Cambiato il filtro" --tag temperatura --at "2026-12-24 08:30"
openedge trends list
openedge trends data "Forno 1"                                         # i valori di una vista salvata
openedge trends rename "Forno 1" "Forno A"
openedge settings history-retention 730                                # due anni
openedge settings history-max-interval 5m                              # un valore fermo salvato ogni 5 minuti
```

Il server MCP offre le stesse cose: `query_history`, `analyze_history`,
`export_history`, `get_history_range`, `list_history_events`,
`get_storage_settings`, `set_storage_settings`, `set_history_max_interval`,
`list_trend_notes`, `save_trend_note`, `delete_trend_note`, `list_trend_views`,
`get_trend_view`, `save_trend_view`, `delete_trend_view`, `get_trend_data`.
Le risposte hanno la qualità in parole, gli orari ISO con il fuso e una
dimensione limitata; quando qualcosa è stato accorciato lo dicono e dicono
come avere il resto ([MCP.md](../reference/MCP.md)).

## Limiti

| | |
|---|---|
| Tag per richiesta | 50 (query, analisi, range), 200 (esportazione), 1000 (impostazioni) |
| Letture per tag in una pagina | 10 000 predefinite, 100 000 al massimo; `next` porta alla pagina dopo |
| Intervalli per tag | 100 000 |
| Soglie proprie in un'analisi | 20 per tag |
| Eventi, note | 5000, 1000 |
| Penne di un trend | 30 |

## Per chi viene da un altro storico

| OpenEdge | AVEVA Historian | PI System | Ignition |
|---|---|---|---|
| modo `change` | Delta storage | exception reporting | sample mode *On Change* |
| modo `interval` | Cyclic storage | scansione senza exception | *Periodic* |
| modo `all` | Forced storage | exception a zero | deadband 0 |
| banda morta, nell'unità del tag | value deadband, in % del campo | ExcDev | historical deadband |
| non più spesso di | time deadband | ExcMin | Min Time Between Samples |
| almeno ogni | — | ExcMax | Max Time Between Samples |
| la lettura prima di un salto | — | previous value dell'exception report | — |
| linea `step` / `linear` | stair-step / linear interpolation | attributo Step | deadband style discrete / analog |
| valore corrente | live / current value | snapshot | valore del tag |
| media pesata nel tempo | TimeWeightedAverage | time-weighted average | Time-weighted Average |
| `percent_good` | PercentGood | Percent Good | percentGood |
| qualità 0 / 1 / 2 | Quality e QualityDetail (192 = buona) | Good / Questionable / Bad, digital state | quality code (192 = buona) |
| riga `offline`, buco | valore NULL con QualityDetail | I/O Timeout, Bad Input | qualità cattiva, sqlth_sce |
| sintesi 1m / 1h / 1d | auto-summary orario | — (calcoli dall'archivio) | pre-processed partitions |

Una differenza da sapere: la compressione a porta girevole di PI
(CompDev) non c'è. OpenEdge salva letture vere, mai punti ricostruiti; lo
spazio lo risparmia la compressione delle colonne di TimescaleDB, che non
perde nulla.

## Test

- `internal/history`: medie, integrali, contatori, buchi, valori ai bordi,
  giorni di 23 e 25 ore, fusi di mezz'ora, sintesi contro letture, file CSV e
  cartelle Excel riaperte e ricontate.
- `services/engine-historian`: ogni regola di salvataggio, letture in ritardo
  e doppie, gateway che cade e torna, database fermo.
- `internal/handlers`: parametri, permessi, codici di errore.
- `test/load/outage.sh`: carico con guasti veri, ogni valore contato.
