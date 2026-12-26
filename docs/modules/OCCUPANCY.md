# Occupazione degli spazi

Modulo `occupancy`, pacchetto **Edifici/BMS**. Stato (occupato o libero) e
numero di persone di ogni spazio — una sala riunioni, un open space, un piano,
un'aula — dai sensori che l'impianto ha già e dalle prenotazioni; al cambio di
stato attiva uno scenario o forza un programma orario dell'automazione; ne
ricava l'utilizzo degli spazi e il consumo per occupante.

Questo modulo risponde a **chi c'è adesso**. Preparare uno spazio prima di una
prenotazione, spegnerlo dopo e addebitarne i servizi a un cliente è il modulo
[Risorse e prenotazioni](RESOURCES.md#risorse-o-occupazione-degli-spazi). I due
sono separati e ciascuno ha le sue prenotazioni: non si comanda lo stesso punto
da entrambi.

## Sorgenti

Ogni sorgente è un **tag di qualsiasi protocollo** (Modbus, BACnet, KNX,
OPC UA, MQTT, LoRaWAN…):

| Tipo | Cosa dice | Note |
|---|---|---|
| `people_counter` | quante persone | contapersone alle porte o a soffitto |
| `presence` | qualcuno c'è (0/1) | PIR, presenza radar; `invert` per i contatti attivi a 0 |
| `access_count` | quanti badge dentro | dal controllo accessi |
| `wifi_count` | dispositivi Wi-Fi/BLE | tipicamente un tag MQTT dal controller; `scale` (es. 0,7) trasforma dispositivi in persone |

Il conteggio di uno spazio è il **massimo** delle sorgenti di conteggio
(vedono le stesse persone) oppure la **somma** (`count_mode: sum`: porte o
zone diverse). Lo spazio è occupato se una presenza è attiva o il conteggio è
maggiore di zero. Un valore di qualità non buona è ignorato; se nessuna
sorgente risponde lo stato resta quello di prima ed è segnato "nessun dato".

**Prenotazioni**: un calendario (Exchange, Google, un sistema di prenotazione
sale) le invia con una chiave API dell'organizzazione che ha il permesso
*Calendario* (`occupancy`, [API.md](../reference/API.md#chiavi-api)):

```bash
curl -X POST https://openedge.example.com/api/occupancy/ingest/bookings \
  -H 'X-API-Key: oe_xxxxxxxx_…' -H 'Content-Type: application/json' \
  -d '[{"space_id": 3, "external_id": "AAMk…", "source": "exchange", "title": "Riunione",
        "starts_at": "2026-12-14T09:00:00+01:00", "ends_at": "2026-12-14T10:00:00+01:00", "attendees": 6}]'
```

La stessa coppia `source` + `external_id` aggiorna la prenotazione (`cancelled:
true` la annulla). Anche gli utenti possono prenotare da API
(`POST /api/occupancy/bookings`). Uno spazio **senza sensori** è occupato
quando è prenotato; uno con sensori resta guidato dai sensori, e il tempo
prenotato ma vuoto è contato come **mancata presenza** (no-show).

## Anti-rimbalzo

Il segnale grezzo deve durare `on_delay_s` (default 60 s) prima che lo spazio
diventi occupato e `off_delay_s` (default 900 s) prima che torni libero: un PIR
non vede chi sta seduto fermo, e una porta aperta un attimo non accende una
sala. Il motore gira ogni 15 s (`OPENEDGE_OCCUPANCY_TICK`) sul server attivo,
uno alla volta (`cluster.Exclusive`).

## Automazione al cambio di stato

Niente motore nuovo: i ganci chiamano l'engine dell'automazione
([AUTOMATION.md](AUTOMATION.md)), con le sue scritture sul percorso della
piattaforma (interblocchi, conferma del driver, audit) e il suo registro
(trigger `occupancy`).

| Evento | Cosa fa |
|---|---|
| occupato | attiva `scene_occupied_id`; forza `schedule_id` al valore `override_value` per al massimo `override_max_min` minuti (default 12 h) |
| libero | attiva `scene_vacant_id`, oppure disattiva `scene_occupied_id` (ripristinando i valori trovati se lo scenario lo prevede); termina la forzatura del programma |

Con il modulo `building_automation` spento i ganci non scrivono nulla e il
registro dei cambi lo dice. Ogni cambio di stato è registrato con l'esito dei
ganci (`GET /api/occupancy/events`).

## Utilizzo

Ogni tick somma per ora e per spazio: secondi osservati, occupati, prenotati,
prenotati vuoti, persone × secondi, conteggio massimo. `GET
/api/occupancy/analytics?site_id=&from=&to=` (default ultimi 28 giorni) dà per
spazio:

- occupazione sul tempo osservato e **in orario di lavoro** (lunedì–venerdì
  08–19 sull'orologio del sito);
- persone medie mentre è occupato e di picco, rispetto alla capienza;
- ore-persona, ore prenotate, ore prenotate vuote;
- **mappa di calore** giorno della settimana × ora (percentuale di
  occupazione; vuoto dove non osservato);
- **sottoutilizzato** se l'occupazione in orario di lavoro è sotto
  `underused_pct` (default 30 %): gli spazi sottoutilizzati vengono per primi;
- con `energy_meter_id` (un contatore del pacchetto Energia): kWh del periodo,
  **kWh per occupante** (kWh / persone medie) e kWh per ora-persona, utili per
  normalizzare i consumi.

## API

| Metodo | Percorso | Chi |
|---|---|---|
| GET | `/api/occupancy/spaces`, `/spaces/:id` | ogni membro |
| POST/PUT/DELETE | `/api/occupancy/spaces[/:id]` | amministratori (audit) |
| GET | `/api/occupancy/events`, `/bookings`, `/analytics` | ogni membro |
| POST | `/api/occupancy/bookings` | ogni membro |
| DELETE | `/api/occupancy/bookings/:id` | amministratori |
| POST | `/api/occupancy/ingest/bookings` | chiave API `occupancy` (`X-API-Key`) |

## Interfaccia, CLI, MCP

- **Edifici/BMS → Occupazione spazi**: schede degli spazi con stato e
  persone, editor (sorgenti, ritardi, scenari, programma e valore forzato,
  contatore), cambi di stato. **Utilizzo degli spazi**: tabella e mappe di
  calore.
- CLI: `openedge occupancy spaces|events|bookings|analytics`.
- MCP (sola lettura): `get_occupancy`, `get_occupancy_analytics`.
