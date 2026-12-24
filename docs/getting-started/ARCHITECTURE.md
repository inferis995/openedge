# Architettura

OpenEdge è un insieme di piccoli servizi attorno a un broker MQTT e a un
database PostgreSQL. I driver leggono i dispositivi di campo e pubblicano ogni
valore sullo **Unified Namespace**; il resto della piattaforma consuma il
namespace.

```mermaid
flowchart LR
    subgraph field["Campo"]
        DEV["PLC, RTU, contatori,<br/>controllori BMS, UPS"]
        SPAN["Porta SPAN / mirror"]
    end

    subgraph edge["Edge (PC di stabilimento o il server stesso)"]
        DM["driver-manager<br/>avvia i driver, OTA, heartbeat"]
        DRV["driver<br/>Modbus · S7 · OPC UA · MQTT · BACnet · KNX<br/>M-Bus · wM-Bus · SNMP · EtherNet/IP<br/>IEC 104 · DNP3 · LoRaWAN · Redis"]
        OTS["ot-sensor<br/>monitoraggio OT passivo (facoltativo)"]
        DM --> DRV
    end

    subgraph core["Server OpenEdge"]
        MQ[("Mosquitto<br/>DynSec, un login per organizzazione")]
        API["core-api<br/>REST · WebSocket · i3X · OAuth<br/>allarmi, MES, moduli"]
        HIS["engine-historian<br/>storico · tag calcolati · regole"]
        PG[("PostgreSQL + TimescaleDB")]
        RD[("Redis<br/>valori live, cache")]
        FC["forecaster<br/>(facoltativo)"]
        UI["web-ui<br/>PWA React"]
    end

    CLI["CLI openedge<br/>server MCP (code mode)"]
    EXT["ERP · SAP · SIEM · webhook<br/>InfluxDB · Slack/Teams · e-mail"]

    DEV <--> DRV
    SPAN --> OTS
    DRV -- "uns/{org}/{site}/{area}/{line}/{machine}/{measure}<br/>+ Sparkplug B" --> MQ
    MQ -- "cmd/write (setpoint con audit)" --> DRV
    MQ --> API
    MQ --> HIS
    HIS --> PG
    API --> PG
    API --> RD
    API --> FC
    OTS -- "HTTPS, token proprio" --> API
    UI --> API
    CLI --> API
    API --> EXT
```

## Flusso dei dati

1. Un **driver** interroga il suo dispositivo (o ne riceve gli eventi),
   applica la scalatura in unità ingegneristiche e pubblica ogni valore, con
   retain, sul suo topic dello Unified Namespace:
   `uns/{org}/{site}/{area}/{line}/{machine}/{measure}`
   ([ADR 0001](../adr/0001-unified-namespace.md)). Gli stessi valori escono
   anche in Sparkplug B, un edge node per gateway
   ([ADR 0002](../adr/0002-sparkplug-on-every-driver.md)).
2. **engine-historian** scrive lo storico (hypertable e continuous aggregate di
   TimescaleDB), valuta i tag calcolati e le regole
   ([CALCULATED_TAGS.md](../modules/CALCULATED_TAGS.md)). Conferma un valore al
   broker solo quando è salvato; senza database lo tiene sul proprio disco
   ([Quando si ferma un pezzo](../deploy/HIGH_AVAILABILITY.md#quando-si-ferma-un-pezzo)).
3. **core-api** tiene i valori live in Redis, li invia ai browser via
   WebSocket, gestisce il flusso degli allarmi, OEE, MES, energia e gli altri
   moduli, ed espone le API REST, i3X e il server OAuth per i client MCP.
4. Una scrittura (dalla UI, dalle API, da i3X, da MQTT `…/_set`, dalla CLI o da
   una regola) viene controllata, scalata, registrata nell'audit e passata al
   driver del tag su `cmd/write/{gateway}`.

## Multi-tenancy

Ogni query è filtrata per organizzazione (`org_id`), presa dal JWT e mai da un
header controllato dal client. Ogni organizzazione ha il suo login MQTT,
confinato dalle ACL del broker al proprio albero `uns/{org_id}/#`. Un
amministratore globale (ruolo `admin`, senza organizzazione) gestisce le
organizzazioni; gli amministratori di ciascuna organizzazione ne gestiscono
utenti e impianto. Vedere [ROLES_AND_ONBOARDING.md](ROLES_AND_ONBOARDING.md).

## Unified Namespace

Ogni valore vive su un unico albero MQTT, con retain, così un client che si
collega legge subito lo stato attuale dell'intero impianto. Accanto ai valori:
`…/_meta` (unità, limiti, tipo), `…/{machine}/_meta`,
`…/{machine}/_events/alarm` e `…/{measure}/_set` per i login autorizzati a
scrivere. Una macchina pubblica anche il suo stato (`…/_state`), il suo OEE
(`…/_oee`), l'ordine di produzione in corso (`…/_order`,
[MES.md](../modules/MES.md)), il batch in esecuzione (`…/_batch`,
[BATCH.md](../modules/BATCH.md)), i guasti HVAC (`…/_faults`,
[BUILDINGS.md](../modules/BUILDINGS.md)) e i suoi ordini di lavoro; un'area il
suo turno. La pagina **Unified Namespace** della web UI esplora l'albero con i
valori live (`openedge uns tree`, MCP `browse_uns`).

## Struttura del repository

```
services/      core-api, engine-historian, driver-manager, driver-* (14 protocolli),
               cli (CLI + server MCP), forecaster, ot-sensor, web-ui
internal/      pacchetti Go condivisi: handlers, db (tutte le migrazioni), topics, uns,
               alarms, calc, mes, energy, otassets, compliance, …
migrations/    schema di base per un database NUOVO (vedere migrations/README.md)
docs/          questa documentazione
deploy/        cloud-init per VPS, configurazione Traefik per Coolify, script HA
monitoring/    Prometheus, Alertmanager, Grafana, Loki, Promtail (profilo "monitoring")
mosquitto/ postgres/ caddy/   configurazione dei servizi
scripts/       backup/ripristino, aggiornamento, preflight, controlli dipendenze, seed demo
windows/       servizio Windows, chiosco e menu di gestione
systemd/       unit del servizio Linux
test/          collaudo (driver reali + simulatori), e2e, config, carico, HA, aggiornamento
site/          la landing page pubblica
.claude/skills/, plugins/, .claude-plugin/   skill per agenti AI e il plugin di Claude Code
docker-compose*.yml   stack di base e gli overlay VPS, Coolify, GHCR, HA e seriale
```
