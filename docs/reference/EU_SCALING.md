# Conversione in unità ingegneristiche

Il dispositivo tiene un numero suo (6912 conteggi); le persone leggono 25,0
bar. La conversione avviene **nel driver, una volta sola**: da lì in poi
Unified Namespace, storico, allarmi, trend, report, calcoli, Sparkplug B e
inoltri parlano tutti in unità ingegneristiche.

```
dispositivo ─ grezzo ─> driver ─ conversione ─> valore, qualità ─> tutto il resto
dispositivo <─ grezzo ─ driver <─ core-api <─ conversione inversa ─ setpoint
```

La scrittura fa il percorso inverso: chi scrive dà sempre il valore in unità
ingegneristiche, qualunque strada usi (pagina, API, ricetta, regola, i3X, MCP,
namespace…).

## Le tre conversioni

`scaling_enabled` la accende, `scaling_mode` sceglie la forma:

| `scaling_mode` | Quando | Campi |
|---|---|---|
| `linear` | quasi sempre: una retta fra due punti | `scaling_raw_min`, `scaling_raw_max`, `scaling_eu_min`, `scaling_eu_max` |
| `sqrt` | portata misurata come differenza di pressione | gli stessi quattro |
| `table` | un serbatoio che non è un cilindro, un sensore con il suo foglio di taratura | `scaling_table`: da 2 a 100 punti `[[0, 0], [4000, 12.5], …]` (grezzo, valore), linee rette fra un punto e l'altro |

I due estremi possono essere al contrario (grezzo che sale, valore che
scende). Intervalli grezzi comuni:

| Segnale | Grezzo | Limiti di guasto |
|---|---|---|
| Ingresso analogico S7, 0-10 V o 0-20 mA | 0 … 27648 | |
| Ingresso analogico S7, 4-20 mA | 0 … 27648 | −4864 … 32511 |
| Ingresso letto in mA | 4 … 20 | 3,6 … 21 |
| Convertitore a 12 bit | 0 … 4095 | |
| Decimi in un registro intero (215 = 21,5) | 0 … 10 → 0 … 1, senza «limita» | |

## Che cosa succede ai bordi

- **Guasto del sensore.** `raw_fault_low` e `raw_fault_high` sono valori grezzi
  che un sensore sano non può dare (filo rotto, corto circuito: NAMUR NE 43).
  Oltre quei limiti il valore è cattivo, motivo `sensor_failure`: non una
  pressione molto bassa. Valgono anche senza conversione.
- **Fuori campo.** Con `scaling_clamp` il valore si ferma all'estremo. Se il
  grezzo supera il campo di oltre il 5 % e non ci sono limiti di guasto, il
  valore è incerto, motivo `out_of_range`.
- **Taglio a zero.** `scaling_cutoff`, in percento del campo: sotto quella
  soglia il valore è l'inizio del campo. Una portata ferma non legge mai
  esattamente zero, e un totalizzatore sommerebbe quello che legge.
- **Filtro.** `filter_s` è la costante di tempo, in secondi, che smussa una
  lettura rumorosa; 0 la lascia com'è.
- **Contatti.** `invert` ribalta un BOOL: un contatto normalmente chiuso è
  vero quando è aperto. Non richiede `scaling_enabled`, e vale anche in
  scrittura.

Una conversione che non si può calcolare (grezzo minimo uguale al massimo,
tabella con un punto solo o due volte lo stesso grezzo) viene rifiutata quando
si salva il tag.

## In scrittura

Un setpoint fuori dal campo ingegneristico, o fuori da `write_min` e
`write_max`, viene **rifiutato**, mai portato all'estremo: chi chiede 500 e
riceve 100 crede che l'impianto sia a 500. Il valore convertito deve stare nel
tipo del tag: 40000 non entra in un INT. Una tabella che sale e scende non si
può invertire, e il suo tag non si scrive.

Per i valori interi con conversione il grezzo si arrotonda (50 bar su
0 … 27648 è 13824). Senza conversione una frazione su un intero è un errore
di chi scrive, e viene rifiutata.

## Nel codice

`internal/scaling` è l'unica realizzazione: `Convert` in lettura, chiamata da
`internal/fielddriver`; `ToDevice` in scrittura, chiamata dallo `Writer` di
`internal/handlers/writer.go`, da cui passano tutte le scritture. La stessa
regola è in `services/web-ui/src/lib/tagScaling.ts` per l'anteprima della
pagina del tag; i casi di prova sono gli stessi per tutte e due
(`tagScaling.cases.json`).
