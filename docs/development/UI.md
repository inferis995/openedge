# La grafica di OpenEdge

Le regole con cui è disegnata l'interfaccia, web e telefono, e i pezzi con cui
si costruisce una pagina. Valgono per ogni schermata: chi ne aggiunge una non
deve scegliere colori, caratteri o tasti, ma prendere quelli che ci sono.

`npm run lint` controlla la parte che si può controllare a macchina
(`services/web-ui/scripts/design-check.mjs`). Una riga che ha un buon motivo
per fare diversamente lo scrive: `design-ok: perché`, in un commento sulla riga
o su quella prima.

## L'idea: un quadro elettrico

OpenEdge si guarda in sala controllo, davanti a una macchina, su un telefono
con i guanti. Prende la forma da ciò che chi lavora in impianto legge già ogni
giorno: pannelli grigi, scritte scure, e **un colore acceso solo dove serve una
persona**. È il principio della ISA-101: un impianto che va bene è uno schermo
quieto, e l'unica cosa rossa è quella da guardare.

Ne discende quasi tutto il resto:

- Ciò che è normale è grigio o nero. Un valore a posto non è verde: è nero.
- I colori di segnalazione sono quelli della IEC 60073 e significano sempre la
  stessa cosa. Nient'altro li usa: non un titolo, non un'icona, non una serie
  di un grafico.
- Niente di decorativo: né sfumature, né ombre sui riquadri, né icone che
  ripetono la parola accanto, né riquadri colorati per dare tono.
- Il testo non si legge mai solo dal colore: c'è sempre anche una forma, una
  parola o una cifra.

## Colori

Si usano per nome, mai per valore. I nomi cambiano da soli tra tema chiaro e
tema scuro, quindi `dark:` non serve. I valori sono in `src/index.css`.

| Nome | Per cosa |
|---|---|
| `background`, `card`, `popover` | pagina, pannelli, ciò che si apre sopra |
| `foreground`, `muted-foreground` | testo, testo di servizio |
| `border`, `input` | linee tra le cose, bordo di ciò in cui si scrive |
| `muted`, `accent`, `secondary` | fondi quieti: intestazioni, passaggio del mouse, selezione |
| `primary` | l'azione principale, i collegamenti, ciò che è selezionato. Lo sceglie l'organizzazione |
| `destructive` | il tasto che cancella |
| `status-good`, `-warning`, `-critical`, `-info`, `-neutral` | uno stato **scritto**: testo, e fondo tenue (`bg-status-warning/10`) |
| `signal-good`, `-warning`, `-critical`, `-info`, `-neutral` | uno stato **acceso**: spie, barre, simboli di priorità. Mai per il testo |
| `chart-1` … `chart-6` | le serie di un grafico, nell'ordine in cui si aggiungono |

I segnali:

| Segnale | Significa | Esempi |
|---|---|---|
| rosso, `critical` | pericolo o guasto: intervenire ora | allarme critico, macchina in guasto, dato scaduto da legge |
| ambra, `warning` | fuori dal voluto: guardare presto | sotto obiettivo, valore vecchio, scadenza vicina |
| verde, `good` | funziona | connesso, in marcia, concluso (solo la spia) |
| blu, `info` | si sta facendo, o tocca a qualcuno | in corso, da firmare, in attesa |
| grigio, `neutral` | spento, non applicabile | disattivato, bozza, mai visto |

In un grafico i colori vengono da `useChartTheme()` (`series`, `grid`, `text`,
`tooltip`), con `chartBase()` e `themedAxis()`: una serie non è mai rossa o
verde, perché quei colori vogliono dire altro. Le sei serie sono state scelte e
misurate per chi non distingue rosso e verde, in chiaro e in scuro; oltre la
sesta si raggruppa o si divide in più grafici.

## Caratteri

- **Sofia Sans** per tutto. Le misure: `text-xs` (13px, il minimo), `text-sm`
  (15px, il corpo di tabelle e moduli), `text-base` (17px), `text-lg`,
  `text-xl`, `text-2xl` (il titolo della pagina), `text-3xl` (una cifra che si
  legge da lontano).
- **Iosevka** (`font-mono`) solo per ciò che si copia carattere per carattere:
  indirizzi di tag, topic, codice, chiavi, impronte. Mai per le cifre: quelle
  di Sofia Sans sono già incolonnate (`tabular-nums` è attivo ovunque).
- Due pesi oltre al normale: `font-medium` per ciò che si preme e i nomi nelle
  righe, `font-semibold` per titoli e cifre.
- Maiuscola solo all'inizio della frase, anche in titoli, tasti ed etichette.
  Niente MAIUSCOLO, niente lettere distanziate.

## Forme e spazi

- Angoli: 4px i comandi, 6px i pannelli (`rounded-md`, `rounded-lg`). Tondo
  (`rounded-full`) solo ciò che è tondo: una spia, un avatar, un interruttore.
- I riquadri stanno piatti sulla pagina. Ha un'ombra solo ciò che si apre sopra
  (menu, finestre), e ce l'ha già il componente.
- Un pannello non sta dentro un altro pannello. Dentro, si divide con una linea
  o con uno spazio.
- Cose dello stesso genere sono **un** pannello diviso da linee (`KpiGrid`,
  `divide-y`, una tabella), non una griglia di riquadri sciolti.
- Spazi: 24px tra le sezioni della pagina, 16px dentro i pannelli, 8px tra i
  comandi.
- Su telefono: niente scorre in orizzontale tranne una tabella dentro il suo
  riquadro o una striscia di schede; ciò che si preme è alto almeno 44px dove
  si lavora in piedi; le finestre salgono dal basso.

## Icone

Tutte da `@/components/icons`, un solo disegno per tutta l'interfaccia (la
serie Carbon, sotto i nomi già in uso). 16px accanto al testo, 20px da sole in
un tasto, 24px sulla barra del telefono, 32px in una pagina vuota.

Un'icona sta dove aiuta a trovare: nel menu, in un tasto di soli segni, davanti
a un messaggio di errore. **Non** davanti al titolo di una pagina, di un
riquadro o di una finestra, né accanto a ogni riga di un elenco, né in un tasto
che dice già a parole cosa fa (salvo aggiungere, scaricare, aggiornare). Un
tasto di sola icona è `IconButton` e ha sempre un nome (`label`).

## I pezzi

| Serve | Si usa |
|---|---|
| La testa della pagina | `PageHeader`: l'unico `h1`, una riga di spiegazione, le azioni a destra |
| Un tasto | `Button`. Uno solo `default` per vista; gli altri `outline`; `ghost` nelle righe; `destructive` solo per la conferma di una cancellazione |
| La misura di un tasto | Quella normale (36px) nella testa della pagina, nelle barre e nelle finestre; `size="sm"` (32px) solo dentro una riga o un riquadro. Altezza, spazi e carattere non si riscrivono |
| Un tasto di sola icona | `IconButton` |
| Più azioni su una riga | `RowActions` (menu dei tre punti) |
| Più di tre azioni in testa | Le due più usate come tasti, le altre in `MoreActions` |
| Cercare e filtrare | `Toolbar`, `SearchInput`, `FilterChip`, `Segmented` (`ui/filters`), oppure `DataTableToolbar` |
| Un elenco | `Table`, `DataTablePagination`. Su telefono ogni riga diventa da sé una scheda: la prima colonna è il titolo, «Stato» e il menu gli stanno accanto, i valori mancanti (`–`) non si scrivono. Quindi: nella prima colonna ciò di cui parla la riga; l'intestazione delle azioni in `sr-only` |
| I dati di una cosa sola | `DetailList` e `DetailItem`: nome e valore, incolonnati |
| Un campo | `Field` (nome, comando, aiuto o errore), `Input`, `Textarea`, `NativeSelect`, `Select`, `Switch`, `PasswordInput`, `FormError` |
| Schede di una pagina | `Tabs`, `TabsList`, `TabsTrigger`: sottolineate, senza icone |
| Uno stato | `StatusBadge` con il suo `tone`. Normale: spia e parola. Da guardare: anche il riquadro |
| La priorità di un allarme | `PriorityMark`, `PriorityLabel`, `SeverityBadge`: quadrato, rombo, triangolo, cerchio |
| Una categoria, un'etichetta | `Badge variant="outline"` o `"muted"`. Mai un colore di segnalazione |
| Le cifre di una pagina | `KpiGrid` con dentro `KpiTile` |
| Una cifra sulla sua scala | `RangeBar` (grigia finché va bene, con la tacca dell'obiettivo), `MiniColumns` |
| Un avviso nella pagina | `Alert` (`info`, `success`, `warning`, `destructive`), l'icona per prima |
| Mentre carica | `PageSkeleton`: la forma della pagina, non una rotella |
| Non ha caricato | `ErrorState`: cosa, perché, riprova |
| Non c'è niente | `EmptyState`: a cosa serve l'elenco e il tasto per cominciare |
| Chiedere conferma | `ConfirmDialog`, `confirmAction()` (`lib/confirm`). Mai `window.confirm` |
| Spiegare un termine | `InfoTip` |

## Parole

- Un tasto dice cosa succede ("Salva modifiche", "Elimina gateway"), non
  "Invia" o "OK", e il messaggio dopo usa lo stesso verbo ("Modifiche salvate").
- I fatti non si incatenano con " · ", con "—" o con le frecce: si separano con
  una virgola, con due righe o con due colonne. "3 gateway, 2 connessi" e non
  "3 gateway · 2 connessi".
- Un valore che manca è un trattino "–", grigio.
- I nomi sono quelli di chi usa, non del codice: "BACnet/IP", non `BACNET_IP`;
  "In marcia", non `RUNNING`.
- Date e numeri nel formato della lingua (`i18n.language`), con l'unità di
  misura sempre accanto e più chiara della cifra.
- Ogni testo sta nei file delle lingue, italiano e inglese insieme.

## Stampa

Una pagina stampata è la pagina senza menu e testata, nel tema chiaro anche per
chi lavora al buio (`MainLayout`, `useThemeStore`, `@media print` in
`index.css`). Un elenco che va stampato intero e con le sue intestazioni usa
`PrintSheet` (`components/compliance`).

## Prima di dire finito

1. `npx tsc -b --noEmit`, `npm run lint`, `npx vitest run`.
2. La pagina guardata davvero: chiaro e scuro, a 1440 e a 390 pixel, con dati,
   vuota, con un errore.
3. Un solo `h1`; niente che esca dal bordo; tutto raggiungibile con il
   tabulatore e con il fuoco visibile.
