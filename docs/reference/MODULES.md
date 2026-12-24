# Moduli e pacchetti

OpenEdge è un'unica applicazione. Ha un **core**, sempre attivo, e
**pacchetti verticali** di moduli che un amministratore globale attiva o
disattiva per ogni organizzazione. Non ci sono licenze, prezzi, scadenze né
limiti: ogni modulo è gratuito, e per una nuova organizzazione ogni modulo è
attivo.

L'unica fonte di verità è il catalogo in
[`internal/modules/modules.go`](../../internal/modules/modules.go). Tutto il
resto lo legge: il controllo nelle API, i job in background, il menu e la
pagina Moduli della web UI, la CLI, il server MCP e il test delle route.

## Il core (sempre attivo)

| Chiave | Cosa |
|---|---|
| `platform` | organizzazioni, impostazioni di sistema, campi personalizzati ([CUSTOM_FIELDS.md](../modules/CUSTOM_FIELDS.md)), dashboard, diagnostica, sicurezza, audit, salute |
| `edge` | edge box con store-and-forward, installer, aggiornamenti OTA, flotta |
| `plant` | siti, aree, gateway, tag, mappa, inventario |
| `drivers` | Modbus, S7, OPC UA, MQTT, LoRaWAN, BACnet, KNX, M-Bus, SNMP, EtherNet/IP, wireless M-Bus, IEC 60870-5-104, DNP3 ([DRIVERS.md](../drivers/DRIVERS.md)) e i driver futuri |
| `alarms` | allarmi (ISA-18.2: console, conferma con commenti, shelving, fuori servizio, soppressione, escalation, reperibilità, KPI; [ALARMS.md](../modules/ALARMS.md)), notifiche |
| `automation` | tag calcolati e regole (`docs/modules/CALCULATED_TAGS.md`) |
| `historian` | storico dei tag: che cosa si salva e quando, statistiche, note, eventi dei gateway, esportazioni CSV ed Excel, conservazione ([HISTORIAN.md](../modules/HISTORIAN.md)) |
| `trend` | la pagina Trend e le viste salvate ([HISTORIAN.md](../modules/HISTORIAN.md#il-trend)) |
| `synoptics` | pagine sinottiche SCADA |
| `reports` | esportazioni CSV, il rapporto di servizio, report PDF/Excel programmati ([REPORTS.md](../modules/REPORTS.md)) |
| `mqtt` | login MQTT per organizzazione e inoltro verso broker esterni |
| `mobile` | l'app installabile (PWA), notifiche push degli allarmi, preferiti ([MOBILE.md](../modules/MOBILE.md)) |
| `i3x` | le API CESMII i3X (configurazione in Impostazioni › Integrazioni › i3X, l'explorer in Sistema › Strumenti sviluppatore) |
| `integrations` | InfluxDB, app collegate (OAuth/MCP), API key, webhook |
| `protocol_servers` | OpenEdge come dispositivo BACnet/IP e server OPC UA per altri supervisori e BMS, spenti finché un amministratore non li accende per l'organizzazione (Impostazioni › Integrazioni › Server BACnet e OPC UA; [PROTOCOL_SERVERS.md](../modules/PROTOCOL_SERVERS.md)) |
| `users` | utenti, permessi, inviti, SSO, MFA |

I moduli del core non sono mai bloccati. L'alta affidabilità è configurazione
della piattaforma (`docs/deploy/HIGH_AVAILABILITY.md`), non un modulo.

## I pacchetti verticali

| Pacchetto | Modulo | Richiede | API | Pagine |
|---|---|---|---|---|
| Produzione (`production`) | `oee` | `shifts` | `/api/oee` | `/settings/modules/oee-profiles` |
| | `shifts` | | `/api/shifts` | `/shifts` |
| | `recipes` | | `/api/recipes` | `/recipes` |
| | `maintenance` | | `/api/maintenance` | `/maintenance` |
| | `kpis` | | `/api/custom-kpis` | `/kpis` |
| | `production_orders` | | `/api/production-orders`, `/api/erp`, `/api/articles` | `/production-orders`, `/operator-panel`, `/articles`, `/settings/integrations/erp` ([MES.md](../modules/MES.md)) |
| | `downtime` | `oee` | `/api/downtime` | `/downtime` ([MES.md](../modules/MES.md)) |
| | `batch` | `production_orders`, `traceability` | `/api/batches`, `/api/batch-recipes`, `/api/batch-equipment` | `/batches`, `/batch-recipes`, `/batch-equipment`, una scheda del pannello operatore ([BATCH.md](../modules/BATCH.md)) |
| | `scheduling` | `production_orders` | `/api/scheduling` | `/scheduling`, `/settings/modules/scheduling` ([SCHEDULING.md](../modules/SCHEDULING.md)) |
| | `cmms` | `maintenance` | `/api/cmms` | `/cmms`, `/cmms/assets`, `/cmms/parts`, `/m/work-orders` ([CMMS.md](../modules/CMMS.md)) |
| | `labor` | `production_orders` | `/api/labor` | `/labor`, `/m/labor`, `/settings/modules/labor` ([LABOR.md](../modules/LABOR.md)) |
| | `shift_log` | | `/api/shift-log` | `/shift-log` ([SHIFT_LOG.md](../modules/SHIFT_LOG.md)) |
| Edifici/BMS (`buildings`) | `equipment` | | `/api/equipment` | pulsanti nel pannello BACnet |
| | `schedules` | | `/api/gateways/:id/bacnet/devices/:device/schedules` | pulsante nel pannello BACnet |
| | `fdd` | `equipment` | `/api/fdd` | `/fdd`, `/fdd/equipment` ([BUILDINGS.md](../modules/BUILDINGS.md)) |
| | `sequences` | | `/api/interlocks`, `/api/sequences`, `/api/sequence-runs` | `/interlocks`, `/sequences` ([SEQUENCES.md](../modules/SEQUENCES.md)) |
| | `building_automation` | | `/api/automation` | `/automation`, `/automation/scenes`, `/automation/calendars`, `/automation/log` ([AUTOMATION.md](../modules/AUTOMATION.md)) |
| | `engineering` | `equipment` | `/api/engineering`, `/api/haystack` | `/engineering` ([ENGINEERING.md](../modules/ENGINEERING.md)) |
| | `occupancy` | | `/api/occupancy` | `/occupancy`, `/occupancy/analytics` ([OCCUPANCY.md](../modules/OCCUPANCY.md)) |
| | `special_systems` | | `/api/special-systems` | `/special-systems`, `/special-systems/config` ([SPECIAL_SYSTEMS.md](../modules/SPECIAL_SYSTEMS.md)) |
| Analisi avanzata (`analytics`) | `forecast` | | `/api/forecast`, `/api/tags/:id/forecast` | `/forecasts` |
| Utility (`utility`, [UTILITY.md](../modules/UTILITY.md)) | `grid` | | `/api/utility/sites` | `/remote-sites` |
| | `water` | | `/api/utility/water` | `/water` |
| | `renewables` | | `/api/utility/pv`, `/api/gateways/:id/sunspec` | `/pv`, pulsante SunSpec su un gateway Modbus |
| | `soe` | | `/api/soe` | `/soe` ([SOE.md](../modules/SOE.md)) |
| Energia (`energy`) | `energy` | | `/api/energy` | `/energy`, `/energy/meters`, `/settings/modules/energy` ([ENERGY.md](../modules/ENERGY.md)) |
| | `tenant_billing` | `energy` | `/api/tenant-billing` | `/tenant-billing`, `/tenant-billing/setup` ([TENANT_BILLING.md](../modules/TENANT_BILLING.md)) |
| Qualità (`quality`) | `quality` | | `/api/quality` | `/spc` ([MES.md](../modules/MES.md)) |
| | `traceability` | `production_orders` | `/api/traceability` | `/traceability` ([MES.md](../modules/MES.md)) |
| | `quality_nc` | | `/api/nc`, `/api/capa` | `/quality/nc`, `/quality/capa`, `/quality/dashboard`, `/settings/modules/quality` ([QUALITY_NC.md](../modules/QUALITY_NC.md)) |
| Aeroporti (`airport`) | `airport` | | `/api/airport` | `/airport`, `/airport/gates`, `/airport/chargeback` ([AIRPORT.md](../modules/AIRPORT.md)) |
| Compliance (`compliance`, [COMPLIANCE.md](../modules/COMPLIANCE.md)) | `data_integrity` | | `/api/compliance/audit`, `/api/compliance/retention`, `/api/compliance/integrity`, `/api/compliance/validation-pack` | `/compliance/audit`, `/settings/modules/retention`, `/compliance/validation` |
| | `esignature` | `data_integrity` | `/api/compliance/signatures`, `/api/compliance/signature-actions`, `/api/compliance/account-policy`, `/api/compliance/access-reviews` | `/compliance/signatures`, la finestra di firma di ogni azione firmata |
| | `haccp` | | `/api/haccp` | `/haccp`, `/haccp/reading` |
| Sicurezza OT e NIS2 (`ot_security`, [ASSESSMENT.md](../modules/ASSESSMENT.md), [OT_ASSETS.md](../modules/OT_ASSETS.md), [OT_IDS.md](../modules/OT_IDS.md), [OT_RISK.md](../modules/OT_RISK.md)) | `assessment` | | `/api/assessments` | `/assessments`, `/assessments/actions`, `/settings/modules/assessment` |
| | `ot_assets` | | `/api/ot-assets` | `/ot/assets`, `/ot/vulnerabilities`, `/settings/modules/ot-assets` |
| | `ot_zones` | `ot_assets` | `/api/ot-zones` | `/ot/zones` |
| | `nis2_incidents` | | `/api/incidents` | `/incidents`, `/settings/modules/nis2`, il pulsante *Crea incidente* di un allarme ([NIS2_INCIDENTS.md](../modules/NIS2_INCIDENTS.md)) |
| | `nis2_registers` | | `/api/nis2-registers` | `/nis2` ([NIS2_REGISTERS.md](../modules/NIS2_REGISTERS.md)) |
| | `siem_export` | | `/api/siem` | `/settings/modules/siem` ([SIEM.md](../modules/SIEM.md)) |
| | `ot_ids` | `ot_assets` | `/api/ot-ids` | `/ot/ids`, `/settings/modules/ot-ids` ([OT_IDS.md](../modules/OT_IDS.md)) |
| | `ot_risk` | `ot_zones` | `/api/ot-risk` | `/ot/risk`, `/settings/modules/ot-risk` ([OT_RISK.md](../modules/OT_RISK.md)) |

`oee` richiede `shifts`: le righe orarie di OEE sono marcate con il turno, e
la vista per turno e `respect_shifts` le leggono. `downtime` richiede `oee`: i
suoi fermi alimentano l'albero delle perdite OEE e i fermi pianificati escono
dal tempo pianificato. `traceability` richiede `production_orders`: i lotti
sono consumati e prodotti dagli ordini. `labor` richiede `production_orders`:
il suo tempo è timbrato sugli ordini e sulle loro operazioni. `quality_nc` non
richiede nulla: i lotti e l'SPC da cui apre le NC sono collegamenti
facoltativi. `batch` richiede entrambi: un batch genera un ordine di
produzione e i suoi materiali sono lotti. `scheduling` richiede
`production_orders`: pianifica gli ordini. `fdd` richiede `equipment`: le sue
unità sono ruoli dei modelli di equipment. `cmms` richiede `maintenance`:
estende le finestre di manutenzione in ordini di lavoro, cespiti e piani.
`esignature` richiede `data_integrity`: una firma è un record dell'audit
trail. `haccp` non richiede nessuno dei due: le sue azioni correttive sono
firmate quando `esignature` è attivo. `assessment` non richiede nulla: la sua
chiusura è una firma elettronica quando `esignature` è attivo, altrimenti una
semplice approvazione. `nis2_incidents` non richiede nulla: un incidente si
collega a un assessment e le sue azioni condividono la tabella
`remediation_actions` dell'assessment, entrambe facoltative. `nis2_registers`
non richiede nulla: contatti, canali e livelli di servizio li legge dalle
impostazioni degli incidenti, gli asset da `ot_assets` e la firma da
`esignature`, quando ci sono. `siem_export`
non richiede nulla: legge l'audit trail e gli allarmi del core. `ot_zones`
richiede `ot_assets`: una zona contiene gli asset dell'inventario e la sua
conformità legge i loro flussi; le zone degli assessment fanno riferimento
alle zone dell'inventario solo quando entrambi i moduli sono attivi. `ot_ids`
richiede `ot_assets`: i suoi host e flussi entrano nell'inventario e i suoi
rilevamenti nominano gli asset e le zone dell'inventario. `ot_risk` richiede
`ot_zones`: un rischio appartiene a una zona o a un condotto; la copertura
dell'IDS e le risposte degli assessment sono contromisure facoltative. Gli
altri collegamenti sono facoltativi e non sono dipendenze (l'OEE esclude le
finestre di manutenzione solo quando il profilo lo chiede; le previsioni
usano turni e manutenzione come calendario quando ci sono).

## Dove stanno le pagine di un modulo

Una sola collocazione per pagina, in base a cosa serve:

- **Dati operativi**, cioè ciò che le persone compilano o guardano mentre
  l'impianto gira, restano nel gruppo del modulo nel menu principale:
  ricette, calendario dei turni, ordini di produzione, fermi, gli apparecchi
  FDD. Turni e ricette sono modificati dai capi durante la settimana (i
  permessi `can_manage_shifts` e `can_manage_recipes`), non configurati una
  volta sola, quindi stanno in Produzione e non nelle impostazioni.
- **Configurazione**, cioè ciò che un amministratore o un integratore imposta
  una volta e poi lascia stare, sta in Impostazioni › Moduli: tariffe e
  fattori energetici (`/settings/modules/energy`), conservazione dei dati
  (`/settings/modules/retention`), i profili OEE
  (`/settings/modules/oee-profiles`: come si calcola l'OEE di ogni macchina)
  e i campi personalizzati dei record di ogni modulo
  (`/settings/modules/custom-fields`, core: i campi dei record di un modulo
  disattivato vengono conservati e non proposti). Non sono ripetuti nel menu
  principale.
- **Strumenti per sviluppatori**, cioè l'explorer i3X, che esplora e scrive
  tramite le API a mano, stanno in Impostazioni › Sistema › Strumenti
  sviluppatore (`/settings/system/developer`, solo amministratori). La
  configurazione di i3X (stato, indirizzo, credenziali, documentazione) resta
  in Integrazioni.

I vecchi indirizzi vengono reindirizzati (`/oee-profiles`, `/i3x`,
`/i3x/explorer`, …: l'elenco è in `services/web-ui/src/pages/settings/redirects.ts`),
così segnalibri e link nelle e-mail continuano a funzionare.

## Cosa significa "disattivato"

- **API**: ogni route del modulo risponde `403` con
  `{"error": "...", "code": "module_disabled", "module": "<key>"}`
  (`middleware.RequireModule`). Gli amministratori globali non sono mai
  bloccati: l'impostazione descrive cosa possono usare gli utenti
  dell'organizzazione.
- **Job in background**: i job di un modulo verticale saltano le
  organizzazioni che lo hanno disattivato (`modules.OrgsWithout`): le
  previsioni non vengono calcolate, istantanee OEE, perdite e regole di avviso
  non vengono valutate, i giorni energetici, l'allarme dei picchi di potenza e
  i riepiloghi `…/_energy` non vengono calcolati, gli ordini non contano
  pezzi, i fermi non vengono rilevati né scritti nell'albero delle perdite, i
  campioni SPC automatici non vengono prelevati, i connettori ERP non girano,
  le finestre di manutenzione non silenziano alcuna notifica, `shifts` o
  `maintenance` disattivati non influenzano previsioni o tempo pianificato, un
  distretto di un'organizzazione senza `water` non ha la portata notturna
  calcolata e non genera allarmi di perdita, la transizione di una regola FDD
  non apre alcun guasto e il rilevatore che impara e i riepiloghi `…/_faults`
  saltano l'organizzazione, i gate dell'aeroporto non vengono comandati, i
  suoi connettori AODB non vengono interrogati e i suoi stati AGL/BHS non
  generano allarmi, i piani CMMS non creano ordini di lavoro, nessuna non
  conformità si apre da sola e nessun promemoria di NC o CAPA viene inviato
  senza `quality_nc`, nessuna timbratura viene chiusa a fine turno e nessun
  consuntivo ERP porta manodopera senza `labor`, la catena di audit di
  un'organizzazione senza `data_integrity` non viene verificata né ancorata e
  le sue politiche di conservazione e prove di integrità non girano, nessuna
  revisione degli accessi viene aperta senza `esignature`, nessun punto di
  controllo viene monitorato senza `haccp`, un sensore silenzioso di
  un'organizzazione senza `ot_ids` non genera nulla e i batch dei suoi sensori
  vengono rifiutati (403 `module_disabled`); i moduli di assessment e di
  rischio non hanno job (le loro route e le sezioni del rapporto rispondono
  che sono disattivati); nessun avviso di scadenza NIS2 viene inviato senza
  `nis2_incidents`, né delle scadenze dei registri senza `nis2_registers`; le
  destinazioni SIEM di un'organizzazione non accodano
  nulla senza `siem_export` (le destinazioni di piattaforma
  dell'amministratore globale continuano a riceverne gli eventi). I job del
  core girano sempre. L'audit trail stesso è concatenato dal database
  qualunque siano i moduli: disattivare `data_integrity` nasconde la
  verifica, non la catena.
- **Dashboard**: i blocchi OEE, turno, manutenzione e KPI personalizzati sono
  omessi per un'organizzazione senza quei moduli.
- **Web UI**: le pagine del modulo escono dal menu, dall'area impostazioni,
  dalla ricerca rapida e dal percorso di navigazione, un URL digitato riporta
  alla dashboard, e i suoi pulsanti (sinottico dell'equipment, schedule
  BACnet) non vengono proposti.
- **Report**: una sezione energia, o il registro HACCP, di un modello di
  report dice che il modulo è disattivato invece di mostrare i dati.
- **Firme**: con `esignature` disattivato nessuna azione chiede una firma.
- **CLI e MCP**: un comando o un tool di un modulo disattivato fallisce con
  *module "x" is switched off for this organization*, mai con dati vuoti.
- **I dati vengono conservati.** Disattivare un modulo non cancella nulla;
  riattivarlo mostra di nuovo tutto.

## Memorizzazione

`organization_modules (org_id, module_key, enabled)`: l'assenza di riga
significa attivo. Si scrivono solo i moduli verticali. Le righe che versioni
precedenti salvavano per chiavi oggi del core (`trend`, `synoptics`,
`reports`, `i3x`, `map`, …) vengono ignorate ovunque.

## API

| Metodo | Percorso | Chi | Cosa |
|---|---|---|---|
| GET | `/api/modules/catalog` | qualsiasi utente autenticato | pacchetti e moduli: nomi (it/en), pacchetto, core, dipendenze, pagine, prefissi API |
| GET | `/api/organizations/:id/modules` | gli utenti dell'organizzazione, l'amministratore globale | ogni modulo con `enabled` |
| PUT | `/api/organizations/:id/modules` | amministratore globale | modifica i moduli verticali |

Il body della PUT accetta una o entrambe le forme:

```json
{"disabled": ["recipes", "equipment"]}
{"enable": ["oee"], "disable": ["schedules"]}
```

`disabled` sostituisce l'intero insieme; `enable`/`disable` modificano
quello corrente. Attivare un modulo attiva ciò che richiede; disattivare un
modulo disattiva ciò che lo richiede. Una chiave del core risponde `400`. La
risposta è lo stato risultante, come lo restituisce la GET.

## CLI e MCP

```bash
openedge modules catalog
openedge orgs modules 3                              # stato
openedge orgs modules 3 --disable buildings --apply  # una chiave di pacchetto o chiavi di modulo
openedge orgs modules 3 --enable oee --apply         # shifts viene attivato insieme
```

Tool MCP: `list_module_catalog`, `get_org_modules`, `set_org_modules`
(`enable`/`disable` accettano chiavi di modulo o di pacchetto).

## Aggiungere un modulo o un pacchetto

1. Aggiungere il pacchetto a `Packs` e il modulo a `Catalog` in
   `internal/modules/modules.go`: chiave, nomi e descrizioni in italiano e
   inglese, pacchetto, `Requires`, `NavPaths`, `APIPrefixes`. Una costante per
   la chiave se il codice la controlla.
2. Montare `middleware.RequireModule(database, modules.YourKey)` sulle sue
   route in `services/core-api/main.go`, sul gruppo o sulle singole route
   dentro un gruppo del core.
3. Far saltare ai suoi job in background `modules.OrgsWithout(ctx, db, key)`.
4. Nascondere i suoi pulsanti con `useOrgModules(orgId)?.has(key)` dove si
   trovano in una pagina del core; le pagine elencate in `NavPaths` sono già
   filtrate dal menu.

`TestEveryRouteBelongsToAModule` (services/core-api) fallisce quando una route
non appartiene a nessun modulo, quando una route di un modulo verticale non è
bloccata da esso, quando una route del core è bloccata, o quando un prefisso
del catalogo non corrisponde ad alcuna route.
