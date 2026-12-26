# Documentazione di OpenEdge

Si parte da **Primi passi**; ogni modulo ha la sua guida.

## Primi passi

| | |
|---|---|
| [Avvio rapido](getting-started/QUICKSTART.md) | Avviare lo stack con Docker, accedere, configurare |
| [Architettura](getting-started/ARCHITECTURE.md) | Servizi, flusso dei dati, multi-tenancy, Unified Namespace, struttura del repository |
| [Ruoli e onboarding](getting-started/ROLES_AND_ONBOARDING.md) | Amministratore globale, amministratore di organizzazione, utente, valutatore; invitare un cliente |
| [Single sign-on (OIDC)](modules/SSO.md) | Accesso con l'account aziendale: Keycloak, Microsoft Entra ID, Google Workspace, Okta e ogni provider OpenID Connect |
| [Risoluzione dei problemi](getting-started/TROUBLESHOOTING.md) | I problemi più comuni e come risolverli |

## Installazione ed esercizio

| | |
|---|---|
| [Installazione](deploy/DEPLOYMENT.md) | On-prem (Linux, Windows), TLS, VPS con Traefik, Coolify |
| [Monitoraggio e avvisi](deploy/MONITORING.md) | Chi viene avvisato quando qualcosa si rompe, e cosa fare per ogni avviso |
| [Alta affidabilità](deploy/HIGH_AVAILABILITY.md) | Una coppia attivo/standby con replica in streaming; dove aspettano i valori quando il broker o il database si fermano |
| [Disaster recovery](deploy/DISASTER_RECOVERY.md) | Ricostruire un server perso, tornare indietro da un aggiornamento, la prova mensile di ripristino (evidenza NIS2) |
| [Backup e ripristino](deploy/BACKUP.md) | Backup automatici, cifratura, copia remota S3, ripristino, prova di ripristino |
| [Checklist di go-live](deploy/GO-LIVE.md) | Cosa verificare prima che un impianto vada in produzione |
| [Guida per l'operatore](deploy/ONPREM_OPERATOR_GUIDE.md) | Il riferimento da 10 minuti per il reparto |

## Moduli

| Pacchetto | Guide |
|---|---|
| Core | [Tag](modules/TAGS.md) · [Storico, trend ed esportazioni](modules/HISTORIAN.md) · [Allarmi (ISA-18.2)](modules/ALARMS.md) · [Tag calcolati e regole](modules/CALCULATED_TAGS.md) · [Report](modules/REPORTS.md) · [Widget HTML](modules/HTML_WIDGETS.md) · [App mobile (PWA)](modules/MOBILE.md) · [Campi personalizzati](modules/CUSTOM_FIELDS.md) · [Server BACnet e OPC UA](modules/PROTOCOL_SERVERS.md) |
| Produzione / MES | [MES-lite](modules/MES.md) · [OEE e KPI](modules/OEE.md) · [Schedulazione](modules/SCHEDULING.md) · [Batch (ISA-88)](modules/BATCH.md) · [Tempi di lavoro](modules/LABOR.md) · [Giornale di turno](modules/SHIFT_LOG.md) · [CMMS](modules/CMMS.md) · [GS1](modules/GS1.md) |
| Qualità | [Non conformità e CAPA](modules/QUALITY_NC.md) · SPC e tracciabilità nel [MES](modules/MES.md) |
| Edifici / BMS | [Diagnostica guasti HVAC](modules/BUILDINGS.md) · [Interblocchi e sequenze](modules/SEQUENCES.md) · [Programmi orari e scenari](modules/AUTOMATION.md) · [Ingegneria massiva (modelli, EDE, Haystack)](modules/ENGINEERING.md) · [Occupazione degli spazi](modules/OCCUPANCY.md) · [Risorse e prenotazioni](modules/RESOURCES.md) · [Sistemi speciali](modules/SPECIAL_SYSTEMS.md) |
| Energia | [Energia (ISO 50001)](modules/ENERGY.md) · [Ripartizione consumi e addebito inquilini](modules/TENANT_BILLING.md) |
| Utility | [Telecontrollo, acqua, rinnovabili](modules/UTILITY.md) · [Sequenza eventi (SOE)](modules/SOE.md) |
| Analisi avanzata | [Previsioni](modules/FORECASTING.md) |
| Compliance | [Audit trail, firme elettroniche, conservazione, HACCP](modules/COMPLIANCE.md) |
| Sicurezza OT e NIS2 | [Assessment](modules/ASSESSMENT.md) · [Asset OT e zone](modules/OT_ASSETS.md) · [IDS passivo](modules/OT_IDS.md) · [Valutazione del rischio](modules/OT_RISK.md) · [Incidenti NIS2](modules/NIS2_INCIDENTS.md) · [Registri NIS2](modules/NIS2_REGISTERS.md) · [Esportazione SIEM](modules/SIEM.md) |

## Driver

[Driver](drivers/README.md): Modbus TCP/RTU, Siemens S7, OPC UA, MQTT, Redis,
LoRaWAN, BACnet/IP, KNX/IP, M-Bus, wireless M-Bus, SNMP, EtherNet/IP,
IEC 60870-5-104, DNP3.

## Riferimento

| | |
|---|---|
| [Funzionalità](reference/FEATURES.md) | Tutto quello che fa OpenEdge, per area |
| [Catalogo dei moduli](reference/MODULES.md) | Core, pacchetti verticali, cosa attiva ciascuno |
| [API REST](reference/API.md) | Autenticazione, organizzazioni, webhook, i3X, endpoint; specifica Swagger in [reference/api/](reference/api/) |
| [CLI e skill per agenti](reference/CLI.md) | La riga di comando `openedge` e le skill per Claude Code / OpenCode |
| [Server MCP](reference/MCP.md) | code mode (search ed execute) o un tool per operazione, su stdio o Streamable HTTP, OAuth 2.1 |
| [Unità ingegneristiche](reference/EU_SCALING.md) | Dal valore del dispositivo al valore in unità, e ritorno |

## Decisioni di architettura

- [ADR 0001: lo Unified Namespace](adr/0001-unified-namespace.md)
- [ADR 0002: Sparkplug B su ogni driver](adr/0002-sparkplug-on-every-driver.md)

## Sviluppo

| | |
|---|---|
| [Contribuire](../CONTRIBUTING.md) | Ambiente, controlli, pull request |
| [Grafica dell'interfaccia](development/UI.md) | Colori, caratteri, componenti e regole di ogni schermata |
| [Rilasci](development/RELEASES.md) | Canali, preparare un rilascio, verificare le firme |
| [Collaudo del rilascio](development/RELEASE-ACCEPTANCE.md) | Il giro di collaudo on-prem |
| [Sicurezza delle dipendenze](development/DEPENDENCY-SECURITY.md) | Tenere aggiornate le dipendenze |
| [Prestazioni del MES](development/MES_PERFORMANCE.md) | Misure alla scala di un grande stabilimento |
| [Nessun valore perso](deploy/HIGH_AVAILABILITY.md#la-prova) | `test/load/outage.sh`: carico con guasti veri, ogni valore contato |
| [Impianto dimostrativo](../scripts/demo/README.md) | Popolare un impianto realistico per demo e screenshot |
