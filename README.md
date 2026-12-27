<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/logo-dark.png">
  <img src="docs/img/logo.png" alt="OpenEdge" width="320"/>
</picture>

**La piattaforma industriale aperta per impianti ed edifici: SCADA, historian, MES, energia, BMS e sicurezza OT su un unico Unified Namespace.**

[![CI](https://github.com/inferis995/openedge/actions/workflows/ci.yml/badge.svg)](https://github.com/inferis995/openedge/actions/workflows/ci.yml)
[![Security](https://github.com/inferis995/openedge/actions/workflows/security.yml/badge.svg)](https://github.com/inferis995/openedge/actions/workflows/security.yml)
[![Release](https://img.shields.io/github/v/release/inferis995/openedge?sort=semver)](https://github.com/inferis995/openedge/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

[Sito web](https://openedge-landing.vercel.app) · [Documentazione](docs/README.md) · [Avvio rapido](docs/getting-started/QUICKSTART.md) · [Changelog](CHANGELOG.md)

<img src="docs/img/screenshots/01-dashboard.webp" alt="Dashboard di OpenEdge: OEE dell'impianto, macchine, allarmi e turno in corso" width="900"/>

</div>

## Che cos'è

OpenEdge si collega alle macchine di uno stabilimento o di un edificio, ne
conserva lo storico e lo trasforma nelle schermate, negli allarmi, nei report
e nei flussi di lavoro che servono a chi lo gestisce. È multi-tenant fin dalle
fondamenta: un system integrator può far girare un solo server per molti
clienti, oppure installarlo su un singolo PC in reparto.

- **IIoT e SCADA**: 14 driver di protocollo, un Unified Namespace su MQTT con
  Sparkplug B, sinottici con widget HTML, trend, una console allarmi ISA-18.2,
  un'app mobile con notifiche push.
- **MES**: ordini di produzione, cicli di lavoro, pannello operatore, fermi,
  OEE, SPC, genealogia dei lotti, batch ISA-88, schedulazione a capacità
  finita, connettori ERP (REST, CSV, SAP, Dynamics 365, Odoo e preset per
  Oracle, NetSuite, Infor, Epicor, Sage).
- **Edifici ed energia**: BACnet e KNX, diagnostica guasti HVAC, risorse
  prenotate con i servizi addebitati al cliente, gestione dell'energia
  ISO 50001, utility.
- **Sicurezza OT e compliance**: assessment NIS2 / IEC 62443, inventario degli
  asset OT con zone e condotti, un IDS passivo, gestione degli incidenti NIS2,
  esportazione verso SIEM, audit trail e firme elettroniche 21 CFR Part 11.
- **Pronto per l'AI**: una CLI che è anche un server MCP in code mode. L'agente
  vede due soli strumenti, `search` ed `execute`: cerca le operazioni che gli
  servono tra le quasi 380 disponibili e le chiama da un breve script, che
  filtra i dati sul server. Circa 650 token di definizioni invece di 68.000,
  in sola lettura per default, con le stesse API e gli stessi permessi di una
  persona ([docs/reference/MCP.md](docs/reference/MCP.md)).

## Architettura

```mermaid
flowchart LR
    DEV["PLC · contatori · BMS · RTU"] <--> DRV["driver<br/>(driver-manager)"]
    DRV -- "UNS + Sparkplug B" --> MQ[("broker MQTT<br/>un login per tenant")]
    MQ --> API["core-api"]
    MQ --> HIS["engine-historian<br/>storico · calcoli · regole"]
    HIS --> PG[("PostgreSQL<br/>TimescaleDB")]
    API --> PG
    API --> RD[("Redis")]
    UI["web-ui (PWA)"] --> API
    CLI["CLI / server MCP"] --> API
    OTS["ot-sensor (passivo)"] --> API
```

I valori viaggiano su un unico albero, `uns/{org}/{site}/{area}/{line}/{machine}/{measure}`,
con retain, così ogni consumatore vede subito lo stato dell'intero impianto.
Dettagli: [docs/getting-started/ARCHITECTURE.md](docs/getting-started/ARCHITECTURE.md).

## Pacchetti di moduli

Il core (modello dell'impianto, driver, allarmi, historian, trend, sinottici,
report, utenti, integrazioni) è sempre attivo; i pacchetti verticali si
attivano per organizzazione ([catalogo dei moduli](docs/reference/MODULES.md)).

| Pacchetto | Cosa aggiunge |
|---|---|
| **Produzione / MES** | [Ordini, fermi, SPC, tracciabilità](docs/modules/MES.md) · [schedulazione](docs/modules/SCHEDULING.md) · [batch ISA-88](docs/modules/BATCH.md) · [tempi di lavoro](docs/modules/LABOR.md) · [CMMS](docs/modules/CMMS.md) · [GS1](docs/modules/GS1.md) |
| **Qualità** | [Non conformità e CAPA](docs/modules/QUALITY_NC.md), SPC, genealogia dei lotti |
| **Edifici / BMS** | [Diagnostica guasti HVAC](docs/modules/BUILDINGS.md) · [occupazione degli spazi](docs/modules/OCCUPANCY.md) · [risorse e prenotazioni](docs/modules/RESOURCES.md) · [sistemi speciali](docs/modules/SPECIAL_SYSTEMS.md), calendari e apparecchi BACnet |
| **Energia** | [ISO 50001: contatori, tariffe, EnPI, CO₂, picchi](docs/modules/ENERGY.md) |
| **Utility** | [Telecontrollo, reti idriche, rinnovabili](docs/modules/UTILITY.md) |
| **Analisi avanzata** | [Previsioni dei tag, salute delle macchine, cosa è in arrivo nelle prossime settimane](docs/modules/FORECASTING.md) |
| **Compliance** | [Audit trail, firme elettroniche, conservazione, HACCP](docs/modules/COMPLIANCE.md) |
| **Sicurezza OT e NIS2** | [Assessment](docs/modules/ASSESSMENT.md) · [asset e zone](docs/modules/OT_ASSETS.md) · [IDS](docs/modules/OT_IDS.md) · [rischio](docs/modules/OT_RISK.md) · [incidenti](docs/modules/NIS2_INCIDENTS.md) · [registri NIS2](docs/modules/NIS2_REGISTERS.md) · [SIEM](docs/modules/SIEM.md) |

Driver: Modbus TCP/RTU, Siemens S7, OPC UA, MQTT, Redis, LoRaWAN, BACnet/IP,
KNX/IP, M-Bus, wireless M-Bus, SNMP, EtherNet/IP, IEC 60870-5-104, DNP3
([docs/drivers](docs/drivers/DRIVERS.md)). L'elenco completo delle
funzionalità è in [docs/reference/FEATURES.md](docs/reference/FEATURES.md).

## Screenshot

<table>
  <tr>
    <td><img src="docs/img/screenshots/02-synoptic.webp" alt="Sinottico con widget nativi e HTML"/><br/><sub>Sinottico con un widget HTML</sub></td>
    <td><img src="docs/img/screenshots/03-alarms.webp" alt="Console allarmi ISA-18.2"/><br/><sub>Console allarmi (ISA-18.2)</sub></td>
  </tr>
  <tr>
    <td><img src="docs/img/screenshots/06-scheduling.webp" alt="Gantt della schedulazione di produzione"/><br/><sub>Schedulazione a capacità finita</sub></td>
    <td><img src="docs/img/screenshots/07-operator-panel.webp" alt="Pannello operatore su tablet"/><br/><sub>Pannello operatore (tablet)</sub></td>
  </tr>
  <tr>
    <td><img src="docs/img/screenshots/10-energy.webp" alt="Cruscotto energia"/><br/><sub>Energia (ISO 50001)</sub></td>
    <td><img src="docs/img/screenshots/12-ot-assessment.webp" alt="Assessment NIS2 con punteggi per dominio"/><br/><sub>Assessment NIS2 / IEC 62443</sub></td>
  </tr>
  <tr>
    <td><img src="docs/img/screenshots/11-hvac-fdd.webp" alt="Guasti HVAC ordinati per costo energetico"/><br/><sub>Diagnostica guasti HVAC</sub></td>
    <td><img src="docs/img/screenshots/15-dashboard-dark.webp" alt="Dashboard con tema scuro"/><br/><sub>Tema scuro</sub></td>
  </tr>
</table>

Altri in [docs/img/screenshots](docs/img/screenshots/). Mostrano l'impianto
dimostrativo creato da [`scripts/demo`](scripts/demo/README.md).

## Avvio rapido

**On-prem** (un PC Linux con Docker; Windows: [`windows/`](windows/README.md)):

```bash
git clone https://github.com/inferis995/openedge.git && cd openedge
make start                 # compila e avvia lo stack
make onprem-tls            # facoltativo: HTTPS con la CA interna di Caddy
sudo make install-service  # facoltativo: avvio al boot (systemd)
```

Aprire http://localhost:3000.

> [!WARNING]
> Il primo amministratore è `admin` / `admin123`, a meno di impostare
> `OPENEDGE_INITIAL_ADMIN_PASSWORD` in `.env` prima del primo avvio.
> Cambiare la password al primo accesso.

**VPS o Coolify** (HTTPS con Let's Encrypt, MQTT su TLS sulla 8883):

```bash
make vps-up                # docker-compose.yml + docker-compose.vps.yml, Traefik
```

Su Coolify: New Resource → Docker Compose → `docker-compose.coolify.yml`.
Tutto il resto (porte, ambiente, monitoraggio, alta affidabilità, backup) è in
[docs/deploy/DEPLOYMENT.md](docs/deploy/DEPLOYMENT.md).

## Sicurezza

OpenEdge può scrivere sui PLC, quindi è costruito per essere rigoroso:
isolamento dei tenant su ogni query e sul broker, MFA e SSO, blocco degli
account, permessi per utente, un percorso di scrittura sottoposto ad audit, una
politica sulle connessioni in uscita contro gli SSRF, immagini di rilascio
firmate con SBOM e provenance, controlli sulle dipendenze in CI.
Le vulnerabilità vanno segnalate in privato come descritto in
[SECURITY.md](SECURITY.md).

## Contribuire

I contributi sono benvenuti: vedere [CONTRIBUTING.md](CONTRIBUTING.md) e il
[Codice di condotta](CODE_OF_CONDUCT.md).

## Licenza

[MIT](LICENSE). Le licenze di ciò che OpenEdge contiene e non ha scritto escono
con ogni rilascio, in `THIRD_PARTY_NOTICES.txt`.
