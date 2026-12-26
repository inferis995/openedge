# Tag

Un tag è un punto di un dispositivo: dove si trova, come si legge, che cosa
vuol dire, chi lo può scrivere, come si conserva. Tutto quello che sta sopra
(allarmi, sinottici, trend, ricette, calcoli, OEE) usa i tag per nome.

Le stesse regole valgono da ogni strada: pagina **Tag**, foglio Excel o CSV,
API, CLI (`openedge tags`), server MCP. Una configurazione sbagliata viene
rifiutata quando si salva, con parole che dicono come correggerla.

## I campi

| Gruppo | Campi | Note |
|---|---|---|
| Identità | `alias`, `description`, `enabled` | L'alias è unico nel gateway. Un tag spento non si legge e conserva configurazione e storico |
| Indirizzo | `gateway_id`, `code`, `data_type`, `byte_order`, `json_path` | Il formato di `code` è quello del protocollo: vedi [Driver](../drivers/README.md) |
| Lettura | `scan_rate_ms`, `stale_after_s`, `publish_deadband`, `filter_s` | Vuoto: come il gateway |
| Conversione | `scaling_*`, `raw_fault_low`, `raw_fault_high`, `invert`, `eu_unit`, `eu_decimals` | [Conversione in unità ingegneristiche](../reference/EU_SCALING.md) |
| Significato | `value_labels` | I testi degli stati: `{"0": "Fermo", "1": "In marcia"}` |
| Scrittura | `write_access`, `write_min`, `write_max` | Chi può scrivere, ed entro quali limiti |
| Storico | `historize`, `historize_mode`, `historize_deadband`, `historize_min_interval_ms`, `historize_max_interval_s`, `trend_line` | Una variazione, ogni lettura o un valore per intervallo |

**Tipi**: `BOOL`, `INT`, `UINT`, `DINT`, `UDINT`, `LINT`, `ULINT`, `REAL`,
`LREAL`, `STRING`. Si accettano anche i nomi di altri prodotti (`WORD`,
`FLOAT`, `INT32`, `DOUBLE`…), che diventano questi. `data_type` è il tipo **sul
dispositivo**: un INT con conversione ha decimali.

## La qualità

Ogni valore è buono, incerto o cattivo, e quando non è buono dice perché:
filo rotto, dispositivo che non risponde, sorgente che tace, valore forzato,
gateway in simulazione. I motivi sono in
[Driver](../drivers/README.md#quello-che-ogni-driver-fa-allo-stesso-modo). Un
allarme non scatta su un valore cattivo, una regola non agisce, un calcolo
dichiara l'ingresso non buono, il trend mostra un vuoto.

## Trovare un tag

`GET /api/tags` cerca nel nome, nell'indirizzo e nella descrizione (`q`) e
filtra per gateway, area, tipo di dato e driver (`gateway_id`, `area_id`,
`data_type`, `driver_type`), per quelli spenti (`enabled=false`), forzati
(`forced`), con lo storico (`historize`), con allarmi configurati (`alarms`) o
in allarme adesso (`in_alarm`). Con `limit` e `offset` risponde a pagine, e
l'intestazione `X-Total-Count` dice quanti sono; `sort` ordina per nome o
indirizzo. La pagina **Tag**, la CLI (`openedge tags list`) e gli strumenti
MCP usano questi filtri.

## Tanti tag insieme

- **Foglio Excel o CSV.** `Esporta` dà un foglio con una riga per tag e un
  secondo foglio che spiega ogni colonna; `Modello` ne dà uno vuoto con
  esempi per il driver del gateway. All'importazione si vede prima che cosa
  farà ogni riga (nuovo, modificato, uguale, sbagliato e perché) e poi si
  applica: tutto o niente. Le colonne si riconoscono in italiano, in inglese
  e con i nomi dell'API. Una colonna che manca non cambia nulla.
- **Modifica di più tag.** Si scelgono i tag e i campi da cambiare
  (`PUT /api/tags/bulk`, fino a 5000 per volta): tutti o nessuno.
- **Cancellazione di più tag.** `POST /api/tags/bulk-delete` cancella quelli
  che nessuno usa e lascia gli altri, con l'elenco di chi li usa
  (`in_use`); con `force` cancella anche quelli. Un tag calcolato cancellato
  insieme ai suoi ingressi non li trattiene. Quelli con lo storico sotto un
  blocco legale restano sempre (`held`).
- **Dal dispositivo.** Dove il protocollo lo permette i punti si cercano e si
  importano: OPC UA, BACnet, KNX (file di ETS), M-Bus, wireless M-Bus, SNMP,
  EtherNet/IP, SunSpec, LoRaWAN, IEC 104, DNP3.

## Cambiare un tag

- **Chi lo usa.** `GET /api/tags/{id}/usage` elenca sinottici, allarmi,
  ricette, sequenze, regole, calcoli, OEE ed energia che nominano il tag.
  Cancellarne uno in uso viene rifiutato con l'elenco (`409`,
  `tag_in_use`), a meno di confermare con `force=true`. Se lo storico del
  tag è sotto un [blocco legale](COMPLIANCE.md) non si cancella nemmeno così
  (`legal_hold`).
- **Revisioni.** Ogni modifica lascia una revisione: chi, quando, da dove
  (pagina, foglio, CLI, MCP…), che cosa è cambiato. Si può tornare a una
  revisione precedente. Chi salva mandando la `rev` che aveva letto viene
  avvisato (`409`, `tag_changed`) se nel frattempo qualcun altro ha cambiato
  il tag.
- **Il driver lo sa subito.** Una modifica arriva al driver senza riavvii e
  senza chiudere la connessione al dispositivo.

## Forzare un valore

Un sensore in manutenzione può avere un valore messo a mano da un
amministratore, con un motivo e una scadenza (`PUT /api/tags/{id}/force`). Il
valore gira ovunque come buono, con il motivo `manual` che dice da dove viene; il
dispositivo non viene scritto. Alla scadenza, o quando si toglie, torna la lettura vera.

```json
{"value": 21.5, "minutes": 120, "reason": "sonda in taratura"}
```

## Scrivere un valore

`POST /api/tags/{id}/write` con `{"value": 50}`, in unità ingegneristiche.
Tutte le strade (pagine, API, i3X, CLI, MCP, namespace `_set`, Sparkplug,
ricette, regole, sequenze, orari, server OPC UA e BACnet) passano dagli stessi
controlli, in quest'ordine:

1. il punto si può scrivere: un ingresso analogico, un contatore o un tag
   calcolato no;
2. chi scrive può farlo: `write_access` è `operate` (chi ha il permesso di
   scrittura), `admin` (solo amministratori) o `none`;
3. il valore sta nei limiti di scrittura, nel campo ingegneristico e nel tipo;
4. la firma elettronica, se il tag la richiede
   ([Compliance](COMPLIANCE.md));
5. gli [interblocchi](SEQUENCES.md).

Poi si aspetta il dispositivo, fino a 20 secondi:

| Risposta | Che cosa vuol dire |
|---|---|
| `200`, `confirmed: true`, `read_back` | il dispositivo ha il valore, riletto |
| `202`, `not_confirmed` | mandato, nessuna conferma in tempo: può essere stato scritto |
| `400`, `invalid_value` | fuori dai limiti o dal tipo |
| `403`, `write_admin_only`, `signature_required` | non a questa persona, o non da qui |
| `409`, `not_writable`, `read_only`, `write_failed` o l'interblocco | non si può, e perché |
| `503`, `broker_unavailable`, `config_unavailable` | non è partito nulla |

Ogni scrittura, riuscita o no, è nell'audit trail con il valore riletto.

## Leggere un valore

| Strada | Quando |
|---|---|
| `GET /api/tags/{id}/current` | un valore: `v`, `ts`, `q`, `qr` |
| `GET /api/tags/{id}/shadow`, `GET /api/tags/shadows?ids=1,2,3` | anche l'ultimo dallo storico, con la sua fonte |
| `/api/ws/realtime` | ogni cambiamento, per una pagina ([API](../reference/API.md)) |
| `uns/{org}/{site}/{area}/{line}/{machine}/{measure}` | ogni cambiamento, per un programma ([ADR 0001](../adr/0001-unified-namespace.md)) |
| i3X, Sparkplug B, server OPC UA e BACnet | un altro sistema ([Server di protocollo](PROTOCOL_SERVERS.md)) |

## Quanti ne regge

`test/load/run.sh tag:valori al secondo:secondi` misura la catena intera
(driver, broker, storico, valori in tempo reale) sulla macchina su cui gira.
