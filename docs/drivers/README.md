# Driver

Un gateway è un dispositivo (o un bus, o un broker) letto da un driver. Ogni
gateway acceso ha il suo processo, avviato da driver-manager come container:
un driver che si ferma non ferma gli altri.

| Protocollo | Tipo | Pagina |
|---|---|---|
| Siemens S7 (300, 400, 1200, 1500) | `S7` | [S7.md](S7.md) |
| Modbus TCP e RTU, SunSpec | `MODBUS_TCP` | [MODBUS.md](MODBUS.md) |
| OPC UA | `OPC_UA` | [OPCUA.md](OPCUA.md) |
| MQTT, con decoder di payload | `MQTT` | [MQTT.md](MQTT.md) |
| Redis | `REDIS` | [REDIS.md](REDIS.md) |
| LoRaWAN | `LORAWAN` | [LORAWAN.md](LORAWAN.md) |
| BACnet/IP | `BACNET_IP` | [BUILDINGS.md](../modules/BUILDINGS.md) |
| KNXnet/IP | `KNX_IP` | [BUILDINGS.md](../modules/BUILDINGS.md) |
| M-Bus | `MBUS` | [BUILDINGS.md](../modules/BUILDINGS.md) |
| SNMP, EtherNet/IP, wireless M-Bus, IEC 60870-5-104, DNP3 | `SNMP`, `ETHERNET_IP`, `WMBUS`, `IEC_104`, `DNP3` | [DRIVERS.md](DRIVERS.md) |

## Quello che ogni driver fa allo stesso modo

È in `internal/fielddriver`, una volta sola: un driver aggiunge soltanto il
protocollo.

**Quando si legge.** Ogni tag ha il suo tempo di lettura (`scan_rate_ms`, da
50 ms a un giorno; vuoto: quello del gateway). I tag con lo stesso tempo si
leggono insieme, nel minor numero di richieste che il protocollo permette. Il
ritmo è fisso: una lettura ogni secondo parte ogni secondo, non un secondo
dopo la fine della precedente; se una lettura dura più del suo tempo, quelle
saltate si contano e si vedono nella diagnostica.

**Che cosa si pubblica.** Il valore letto passa dal tipo del tag, dallo
scaling ([EU_SCALING.md](../reference/EU_SCALING.md)), dal filtro
(`filter_s`) e dalla banda morta (`publish_deadband`, in unità ingegneristiche,
misurata dall'ultimo valore pubblicato). Un valore che non cambia si ripete al
battito della piattaforma. Il topic è quello dello Unified Namespace
([ADR 0001](../adr/0001-unified-namespace.md)), più Sparkplug B se è attivo
([ADR 0002](../adr/0002-sparkplug-on-every-driver.md)).

**La qualità e il suo motivo.** Ogni valore porta `q` (0 buono, 1 incerto, 2
cattivo) e, se non è buono, `qr`:

| `qr` | Che cosa è successo |
|---|---|
| `comm_failure` | il dispositivo non risponde |
| `device_error` | il dispositivo risponde, e rifiuta questo punto o dichiara non valido il suo valore |
| `sensor_failure` | la lettura non può venire da un sensore sano (filo rotto, NaN, oltre i limiti di guasto dello scaling) |
| `out_of_range` | la lettura è oltre il campo configurato, il valore è fermato al suo estremo |
| `config_error` | l'indirizzo o il tipo del tag non vanno bene per il dispositivo: finché non si corregge non cambierà |
| `stale` | la sorgente tace da più del tempo ammesso (`stale_after_s`) |
| `no_data` | dall'avvio non è arrivato nulla |
| `disabled` | il tag o il gateway è spento apposta |
| `manual` | valore forzato da una persona |
| `simulated` | valore generato, non c'è un dispositivo |
| `input_not_good` | valore calcolato da ingressi non buoni |

Un valore cattivo porta con sé l'ultimo valore buono: sullo schermo si vede
«non buono, ed era 21,3», mai uno zero che nessuno ha misurato.

**Silenzio.** `stale_after_s` sul tag, o nella `connection_config` del gateway
per tutti i suoi tag, dice dopo quanto silenzio un valore non è più buono.
Serve ai protocolli in cui è il dispositivo a parlare (MQTT, LoRaWAN, KNX,
wireless M-Bus, BACnet COV).

**Eventi con il loro orario.** Un cambiamento registrato dal dispositivo
(IEC 104, DNP3) conserva il suo orario. Se arriva in ritardo ed è più vecchio
del valore attuale va nello storico (`"past": true`, non retained) e non
cambia quello che si vede. Un orologio mai regolato (oltre un minuto avanti o
un anno indietro) non viene creduto: vale l'ora di arrivo.

**Scritture.** Una alla volta, nell'ordine in cui arrivano, con il valore
riletto dal dispositivo quando il protocollo lo permette. Una scrittura
vecchia, senza ora, su un tag in sola lettura o fuori dal tipo viene
rifiutata, e l'esito torna a chi l'ha chiesta.

**Un'impostazione scritta male** nella `connection_config` si rifiuta quando si
salva, con i nomi che quel driver ha: non resta un gateway che lavora con il
valore predefinito mentre si crede di averlo cambiato.

**Dispositivi ridondati.** `backup` nella `connection_config` dice che cosa
cambia sul secondo dispositivo:

```json
{"host": "192.168.1.10", "slot": 1, "backup": {"host": "192.168.1.11"}}
```

Se quello in uso non risponde per 10 secondi si passa all'altro, e si resta su
quello che risponde.

**Simulazione.** `"simulation": true` nella `connection_config`: il gateway
non cerca il dispositivo e genera valori plausibili nel campo di ogni tag,
sempre marcati `simulated`. Una scrittura resta fino al riavvio. Serve a
preparare pagine e allarmi, e a formare le persone, prima che ci sia
l'impianto.

**Dieci macchine uguali.** `POST /api/gateways/{id}/copy` (**Duplica** nella
pagina Gateway, `openedge gateways copy`) fa un gateway uguale con tutti i
suoi tag, i loro allarmi e la connessione, password comprese. Si dice solo che
cosa cambia, e o si copia tutto o nulla:

```json
{"name": "Pompa 2", "area_id": 7, "connection_config": {"host": "192.168.1.12"},
 "replace_in_names": {"from": "P01", "to": "P02"},
 "replace_in_addresses": {"from": "DB10.", "to": "DB11."}}
```

Un gateway si può anche spostare in un'altra area (`area_id` nella modifica):
tag, storico e allarmi restano, i topic del namespace cambiano.

**Diagnostica.** Ogni 10 secondi il driver dice come sta: stato e ultimo
errore, da quando, quante cadute, quale dispositivo della coppia, quanti tag
buoni e cattivi, i tempi di lettura per gruppo e le letture saltate, le
scritture riuscite e rifiutate, quanto aspetta su disco, e i tag con problemi,
ciascuno con il suo motivo. È in `GET /api/gateways/{id}/diagnostics`, nella
pagina del gateway, nella CLI (`openedge gateways diagnostics`) e nel server
MCP. Se un driver acceso tace da più di un minuto la risposta lo dice
(`silent`), con l'orologio del server: quello di una macchina sul campo può
essere sbagliato.

**Broker non raggiungibile.** I valori aspettano su disco (`SPOOL_DIR`,
`SPOOL_MAX_BYTES`) e partono quando torna.

## Scrivere un driver

```go
func main() { fielddriver.Main("miodriver", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol { return &protocol{r: r} }
```

`services/driver-s7/main.go` è l'esempio più breve di un protocollo che si
interroga. Un protocollo implementa `fielddriver.Protocol` (`Configure`,
`Close`) e quello che gli serve fra:

- `Scanner`: legge un gruppo di tag e riporta ciascuno, una volta, con
  `Runtime.Report`. Un errore vuol dire che il dispositivo non risponde: tutti
  i tag diventano cattivi e si riprova dopo una pausa. Se non risponde un solo
  punto, o uno di più dispositivi sullo stesso gateway, il suo tag si riporta
  con `CommFault`; un indirizzo che il dispositivo non ha con `ConfigFault`;
  un sensore rotto con `SensorFault`; il resto con l'errore com'è.
- `Writer`: scrive un valore e lo rilegge.
- `Identifier`: dice che dispositivo è, per l'inventario OT.

Un protocollo in cui è il dispositivo a parlare non è uno `Scanner`: chiama
`Report` quando arriva un valore, `SetConnected` quando il collegamento cade o
torna, `Heard` quando la sorgente è viva ma non ha un valore nuovo, `Resume`
quando dopo una caduta si sa che non si è perso nulla. Se il dispositivo tiene
i suoi eventi finché non sa che sono arrivati, prima di dirglielo si chiama
`Flush`: aspetta che quello che si è riportato sia al broker o su disco.

Le regole:

- `Configure` tiene aperta la connessione se `cfg.ConnectionChanged` è falso:
  aggiungere un tag non deve scollegare l'impianto. Un tag scritto male si
  rifiuta con `cfg.Reject` e gli altri si leggono.
- Quello che un protocollo chiama del runtime non prende il blocco che
  `Configure`, `Scan` e `Write` tengono: si può chiamare da ogni goroutine.
- Il protocollo riporta il valore com'è sul dispositivo. Tipo, scaling,
  filtro, banda morta, allarmi e pubblicazione non lo riguardano.
- L'indirizzo ha una funzione di controllo nel pacchetto del protocollo,
  usata da `internal/tagaddr`: chi salva un tag sbagliato lo sa subito.
- La configurazione si legge con una `ParseConfig` che rifiuta quello che non
  ha senso, con parole che dicono come scriverla.

`internal/fielddriver/drivertest` esegue il driver contro un dispositivo
simulato, senza database e senza broker: valori con la loro qualità, cadute,
riconfigurazioni, scritture. Vedi `services/driver-s7/main_test.go`.
