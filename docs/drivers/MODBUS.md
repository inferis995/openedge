# Modbus

Modbus TCP, Modbus RTU su linea seriale e RTU dentro TCP (un convertitore
seriale in modo trasparente), e i dispositivi SunSpec. Un gateway è una
connessione: un dispositivo, o tutti quelli di una linea.

## Prima, sul dispositivo

- **TCP.** Modbus TCP deve essere acceso, spesso è un'opzione da abilitare.
  Molti dispositivi accettano poche connessioni insieme (a volte una): il
  driver ne tiene aperta una sola.
- **Linea seriale.** Ogni dispositivo ha un numero di unità diverso (da 1 a
  247) e tutti la stessa velocità, parità e bit di stop. Sulla linea c'è un
  solo master: nessun altro programma può usare la stessa porta. La linea va
  terminata ai due capi.
- **Convertitore.** Se traduce in Modbus TCP il trasporto è `tcp`; se passa i
  byte così come sono (TCP server, raw, trasparente) è `rtuovertcp`. Con il
  trasporto sbagliato la connessione si apre e non risponde nessuno.
- **Mappa dei registri.** Serve il manuale: per ogni valore la tabella, il
  numero, il tipo, l'ordine dei registri e il fattore di scala.

## Connessione

```json
{"host": "192.168.0.20", "slave_id": 1}
```

```json
{"transport": "rtu", "device": "/dev/ttyUSB0", "baud_rate": 9600, "parity": "E", "stop_bits": 1}
```

| Campo | Predefinito | |
|---|---|---|
| `transport` | `tcp` | `tcp`, `rtu` (porta seriale), `rtuovertcp` (convertitore trasparente) |
| `host`, `port` | —, 502 | per `tcp` e `rtuovertcp` |
| `slave_id` | 1 | l'unità dei tag che non ne dicono una nell'indirizzo |
| `device` | — | la porta, per `rtu`: `/dev/ttyUSB0`, meglio `/dev/serial/by-id/…`, che non cambia con l'ordine delle prese |
| `baud_rate` | 19200 | |
| `parity` | `N` | `N`, `E`, `O` |
| `stop_bits` | 2 senza parità, 1 con | i dispositivi impostati 8N1 vogliono 1 |
| `data_bits` | 8 | Modbus RTU non ne ammette altri |
| `byte_order` | `ABCD` | l'ordine dei byte dei tag che non ne hanno uno proprio |
| `max_registers` | 125 | i registri che il dispositivo dà in una risposta (bobine e ingressi digitali: sedici per ogni registro, 2000 con il massimo) |
| `max_gap` | 10 | i registri non richiesti che si leggono pur di fare una richiesta sola invece di due (bobine: sedici volte tanti); 0: nessuno |
| `write_function` | `auto` | `6` o `16` per i dispositivi che ne hanno una sola |
| `timeout_ms` | 3000, `rtu` 1000 | quanto si aspetta una risposta |

L'opzione del gateway «indirizzi da zero» (`zero_based`) dice come si contano
gli indirizzi, qui sotto. `backup`, `simulation` e `stale_after_s` valgono
come per ogni driver ([README.md](README.md)).

## Indirizzi

| Indirizzo | |
|---|---|
| `40001`, `400001`, `HR1` | il primo holding register |
| `30001`, `300001`, `IR1` | il primo input register, in sola lettura |
| `10001`, `100001`, `DI1` | il primo ingresso digitale, in sola lettura |
| `00001`, `000001`, `1`, `CO1` | la prima bobina |
| `40010.3` | il bit 3 di un registro, per un `BOOL` (0 è il meno significativo, 15 il più) |
| `40100.20` | un testo di 20 caratteri (dieci registri), per una `STRING`, fino a 246 |
| `3/40001` | lo stesso registro nell'unità 3 |

**Da zero o da uno.** Sul filo il primo posto di ogni tabella è lo 0. Di norma
qui è l'1, come nei manuali: `40001`, `400001` e `HR1` sono il registro 0 sul
filo. Con `zero_based` il primo è lo 0: quel registro si scrive `40000`,
`400000` o `HR0`, e `40001` è il secondo. La regola è la stessa per tutte le
forme, prefissi compresi, e un indirizzo fuori dalla tabella viene rifiutato.
Se i valori sembrano quelli del registro accanto, è questa opzione.

**Cinque o sei cifre.** Cinque arrivano al posto 9999 di ogni tabella, sei e i
prefissi a tutti i 65536: l'holding register 40070 è `440070` o `HR40070`. Un
numero corto senza prefisso è una bobina: l'holding register 100 si scrive
`40100` o `HR100`, non `100`.

**Tipi.** `INT` e `UINT` prendono un registro, `DINT`, `UDINT` e `REAL` due,
`LINT`, `ULINT` e `LREAL` quattro, da quello indicato in poi. Un `BOOL` è una
bobina, un ingresso digitale o il bit di un registro. Le combinazioni senza
senso (`REAL` su una bobina, `BOOL` su un registro senza il bit) vengono
rifiutate al salvataggio, con la spiegazione.

**Ordine dei byte.** Modbus non lo fissa per i valori di più registri. Le
lettere sono i byte, dal più significativo, nell'ordine in cui arrivano:

| | 21,5 (`41AC0000`) arriva come |
|---|---|
| `ABCD` | `41AC` `0000` |
| `CDAB` (registri scambiati, il più comune fra gli altri) | `0000` `41AC` |
| `BADC` | `AC41` `0000` |
| `DCBA` | `0000` `AC41` |

Si imposta sul gateway o sul singolo tag. Con quattro registri vale lo stesso
criterio. In una `STRING` conta solo lo scambio dentro al registro (`BADC`,
`DCBA`); il testo finisce al primo zero, gli spazi in fondo si tolgono.

## Letture

I posti vicini si leggono insieme, per unità e per tabella: 160 bit in dieci
registri sono una richiesta.

- **Un indirizzo che il dispositivo non ha** (eccezioni 1, 2 e 3) è
  `config_error` e gli altri del blocco si leggono lo stesso: il blocco si
  divide finché si trova quello sbagliato, e le letture dopo lo evitano. Si
  riprova una volta al minuto. Con l'eccezione 4 è `device_error`, e si
  riprova ogni dieci secondi.
- **Un'unità che non risponde** ha i suoi tag `comm_failure`; le altre
  continuano. Ai silenziosi va al massimo un decimo del tempo della linea: con
  un'unità spenta, una domanda ogni dieci attese.
- **Nessuno risponde**, o la connessione cade: è in errore tutto il gateway, si
  riapre la connessione e, se c'è, si passa al `backup`.
- **Una risposta persa** si chiede di nuovo prima di dichiarare qualcosa. Una
  risposta in ritardo non viene scambiata per quella a un'altra domanda.
- `NaN` e infinito, che molti strumenti usano per dire «sensore guasto», sono
  `sensor_failure`. Gli altri valori convenzionali (32767, 65535) si dichiarano
  nei limiti di guasto dello scaling
  ([EU_SCALING.md](../reference/EU_SCALING.md)).

## Scritture

Una bobina si scrive con la funzione 5, un registro con la 6, i valori di più
registri con la 16, in una volta sola. Con `write_function` `16` si usano
sempre la 15 e la 16; con `6` sempre la 5 e la 6, e un valore di più registri
arriva un registro alla volta: per un istante il dispositivo ne vede metà.

Il bit di un registro si scrive con la funzione 22, che lascia stare gli
altri. Se il dispositivo non l'ha, il registro si legge e si riscrive: se nel
mezzo il dispositivo ne ha cambiato un altro bit, quel cambiamento si perde.
Per i comandi conviene una bobina o un registro intero.

Dopo la scrittura il valore si rilegge: se il dispositivo ne tiene un altro la
scrittura risulta non riuscita, con il valore che c'è. Una scrittura di cui
non si è vista la conferma non viene ripetuta, perché può essere arrivata:
l'esito lo dice.

## SunSpec

Per inverter, contatori e batterie SunSpec non serve la mappa: la scoperta
legge la catena dei modelli e l'importazione crea i tag con indirizzo, tipo,
unità e fattore di scala ([UTILITY.md](../modules/UTILITY.md)). Misure e dati
di targa sono in sola lettura; impostazioni, comandi e accumulo (modelli 121,
123 e 124) si possono scrivere. Un punto che il dispositivo dichiara di non
avere è `sensor_failure`.

Il fattore di scala è quello letto alla scoperta. Alcuni inverter lo cambiano
mentre lavorano: con questi il valore risulta sbagliato di dieci volte, e
serve un dispositivo che offra i modelli in virgola mobile (111, 112, 113).

## Limiti

- Non si leggono i file (funzioni 20 e 21), le code e la diagnostica della
  linea; non c'è Modbus ASCII né Modbus Security (TLS).
- L'identità del dispositivo per l'inventario OT (funzione 43) si chiede solo
  in Modbus TCP, all'unità del gateway.
- Un gateway legge un'unità dopo l'altra. A 9600 baud una richiesta di 100
  registri dura circa un quarto di secondo: su una linea lunga conviene dare ai
  valori lenti un `scan_rate_ms` più alto.

## Verificato con

Il server e il client di `simonvetter/modbus`, implementazione indipendente,
per ogni tipo e ordine dei byte; l'inverter simulato di
`test/acceptance/sunspecsim.py`; `internal/modbus/modbussim`, un simulatore
severo che controlla ogni richiesta, per eccezioni, unità mute, risposte perse
e in ritardo, blocchi piccoli, sia con la connessione TCP sia con i telegrammi
della linea seriale. La porta seriale è stata provata su un terminale virtuale
di Linux: velocità, parità e tempi di una linea vera no. Nessun dispositivo
vero è ancora stato provato.
