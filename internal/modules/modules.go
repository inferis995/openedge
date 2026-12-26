// Package modules is the one catalog of what OpenEdge is made of.
//
// OpenEdge is one application. Its CORE is always active and cannot be
// switched off: the edge with store-and-forward, every driver, the plant
// model (sites, areas, gateways, tags), alarms, history, trend, synoptics,
// reports, MQTT forwarding and per-tenant MQTT logins, i3X, InfluxDB, users
// with SSO and MFA, and the platform's own administration.
//
// On top of it sit vertical PACKS: groups of modules a global administrator
// enables per organization. There are no licenses, prices, expiries or
// limits — every module is free and on by default; an organization only
// switches off what it does not use. No row in organization_modules means
// enabled, and switching a module off keeps its data: switching it back on
// shows it again.
//
// Everything else reads this catalog: the RequireModule middleware, the
// background jobs of vertical modules, GET /api/modules/catalog (from which
// the web UI builds its menu filter and the Modules page), the CLI and the
// MCP server, and the route test in services/core-api that fails when an API
// route belongs to no module. A new pack (Energia, Compliance…) is a
// set of entries below, nothing more.
package modules

import (
	"sort"
	"strings"
)

// Name is a label in the two languages the product ships.
type Name struct {
	It string `json:"it"`
	En string `json:"en"`
}

// Pack groups modules on the Modules page. Core is the pack of the core.
type Pack struct {
	Key         string `json:"key"`
	Name        Name   `json:"name"`
	Description Name   `json:"description"`
	Core        bool   `json:"core"`
}

// Module is one entry of the catalog.
type Module struct {
	Key         string `json:"key"`
	Name        Name   `json:"name"`
	Description Name   `json:"description"`
	Pack        string `json:"pack"`
	// Core modules are always on: never gated, never stored as off.
	Core bool `json:"core"`
	// Requires lists the modules this one cannot work without. Enabling it
	// enables them; disabling one of them disables this one too.
	Requires []string `json:"requires"`
	// NavPaths are the web UI pages the module owns (menu entries and their
	// detail pages). A module may have none: its UI lives inside a core page.
	NavPaths []string `json:"nav_paths"`
	// APIPrefixes are the API routes the module owns, as registered on the
	// router ("/api/oee", "/api/gateways/:id/bacnet/devices/:device/schedules").
	// A route belongs to the module with the longest matching prefix.
	APIPrefixes []string `json:"api_prefixes"`
}

// Pack keys.
const (
	PackCore       = "core"
	PackProduction = "production"
	PackBuildings  = "buildings"
	PackAnalytics  = "analytics"
	PackUtility    = "utility"
	PackEnergy     = "energy"
	PackQuality    = "quality"
	PackCompliance = "compliance"
	// PackOTSecurity is "Sicurezza OT e NIS2" (docs/modules/ASSESSMENT.md).
	PackOTSecurity = "ot_security"
)

// Vertical module keys, used where code gates on them.
const (
	OEE         = "oee"
	Shifts      = "shifts"
	Recipes     = "recipes"
	Maintenance = "maintenance"
	KPIs        = "kpis"
	Equipment   = "equipment"
	Schedules   = "schedules"
	Forecast    = "forecast"
	Grid        = "grid"
	Water       = "water"
	Renewables  = "renewables"
	Energy      = "energy"
	// The MES-lite of the Produzione pack and the Qualità pack (docs/modules/MES.md).
	ProductionOrders = "production_orders"
	Downtime         = "downtime"
	Quality          = "quality"
	Traceability     = "traceability"
	// Non-conformities and CAPA (Qualità, docs/modules/QUALITY_NC.md) and operator
	// labor time (Produzione, docs/modules/LABOR.md).
	QualityNC = "quality_nc"
	Labor     = "labor"
	// ISA-88 batch control (docs/modules/BATCH.md).
	Batch = "batch"
	// Advanced buildings (docs/modules/BUILDINGS.md, docs/modules/CMMS.md).
	FDD  = "fdd"
	CMMS = "cmms"
	// The Compliance pack (docs/modules/COMPLIANCE.md).
	DataIntegrity = "data_integrity"
	ESignature    = "esignature"
	HACCP         = "haccp"
)

// Assessment is the NIS2 / IEC 62443 assessment of the Sicurezza OT pack
// (docs/modules/ASSESSMENT.md).
const Assessment = "assessment"

// NIS2Incidents is the NIS2 incident management with its 24 h / 72 h /
// one-month reporting timeline (docs/modules/NIS2_INCIDENTS.md); NIS2Registers the
// records shown to the authority (docs/modules/NIS2_REGISTERS.md); SIEMExport streams
// the security events to a SIEM (docs/modules/SIEM.md). All of the Sicurezza OT
// pack.
const (
	NIS2Incidents = "nis2_incidents"
	NIS2Registers = "nis2_registers"
	SIEMExport    = "siem_export"
)

// The OT asset inventory with its vulnerabilities, and the IEC 62443-3-2
// zones and conduits, of the Sicurezza OT pack (docs/modules/OT_ASSETS.md).
const (
	OTAssets = "ot_assets"
	OTZones  = "ot_zones"
)

// The passive IDS (docs/modules/OT_IDS.md) and the risk assessment per IEC
// 62443-3-2 (docs/modules/OT_RISK.md), the last block of the Sicurezza OT pack.
const (
	OTIDS  = "ot_ids"
	OTRisk = "ot_risk"
)

// Scheduling is finite-capacity scheduling with the Gantt
// (docs/modules/SCHEDULING.md).
const Scheduling = "scheduling"

// Sequences is the supervisory interlocks (permissives and trips) and the
// start/stop sequences of the Edifici/BMS pack (docs/modules/SEQUENCES.md).
const Sequences = "sequences"

// BuildingAutomation is the protocol-independent automation of the
// Edifici/BMS pack: time programs, holiday calendars, scenes and overrides
// on points of any protocol (docs/modules/AUTOMATION.md).
const BuildingAutomation = "building_automation"

// Engineering is bulk engineering of the Edifici/BMS pack: equipment made
// from point templates in bulk, BACnet EDE import, Project Haystack tagging,
// export and import (docs/modules/ENGINEERING.md).
const Engineering = "engineering"

// Resources is what a site books (rooms, bays, berths, gates…), made ready
// before each booking, with the services used charged to the customer, of the
// Edifici/BMS pack (docs/modules/RESOURCES.md).
const Resources = "resources"

// Occupancy is the occupancy of spaces (people counters, presence, access
// counts, bookings) with its automation hooks and utilization analytics, and
// SpecialSystems the supervision of fire, intrusion, access, CCTV, elevators,
// emergency lighting and other systems, both of the Edifici/BMS pack
// (docs/modules/OCCUPANCY.md, docs/modules/SPECIAL_SYSTEMS.md); TenantBilling
// the allocation of the meters' consumption to tenants with statements, of
// the Energia pack (docs/modules/TENANT_BILLING.md).
const (
	Occupancy      = "occupancy"
	SpecialSystems = "special_systems"
	TenantBilling  = "tenant_billing"
)

// ShiftLog is the shift logbook with the shift handover of the Produzione
// pack (docs/modules/SHIFT_LOG.md); SOE the high-resolution sequence of
// events of the Utility pack (docs/modules/SOE.md).
const (
	ShiftLog = "shift_log"
	SOE      = "soe"
)

// Packs in display order: the core first.
var Packs = []Pack{
	{Key: PackCore, Core: true,
		Name:        Name{It: "Core", En: "Core"},
		Description: Name{It: "Sempre attivo: edge, driver, impianto, allarmi, storico, trend, sinottici, report, integrazioni, utenti.", En: "Always on: edge, drivers, plant, alarms, history, trend, synoptics, reports, integrations, users."}},
	{Key: PackProduction,
		Name:        Name{It: "Produzione", En: "Production"},
		Description: Name{It: "OEE, turni, ricette, manutenzione programmata, KPI di produzione, ordini di produzione, pianificazione, fermi e batch ISA-88.", En: "OEE, shifts, recipes, planned maintenance, production KPIs, production orders, scheduling, downtime and ISA-88 batches."}},
	{Key: PackBuildings,
		Name:        Name{It: "Edifici/BMS", En: "Buildings/BMS"},
		Description: Name{It: "Modelli di apparecchiatura, programmi orari BACnet e diagnostica dei guasti HVAC (FDD) per gli impianti degli edifici, occupazione degli spazi, risorse prenotate e sistemi speciali.", En: "Equipment templates, BACnet schedules and HVAC fault detection and diagnostics (FDD) for building services, space occupancy, booked resources and special systems."}},
	{Key: PackAnalytics,
		Name:        Name{It: "Analisi avanzata", En: "Advanced analytics"},
		Description: Name{It: "Previsioni dei tag e salute delle macchine.", En: "Tag forecasts and machine health."}},
	{Key: PackUtility,
		Name:        Name{It: "Utility", En: "Utility"},
		Description: Name{It: "Telecontrollo di siti remoti, reti idriche (bilancio, perdite notturne) e impianti rinnovabili (SunSpec, PR).", En: "Remote site telecontrol, water networks (balance, night leakage) and renewable plants (SunSpec, PR)."}},
	{Key: PackEnergy,
		Name: Name{It: "Energia", En: "Energy"},
		Description: Name{It: "Gestione dell'energia ISO 50001: contatori, bilanci, fasce e costi, EnPI e baseline, CO₂, potenza di picco; ripartizione dei consumi e addebito agli inquilini.",
			En: "ISO 50001 energy management: meters, balances, bands and costs, EnPIs and baselines, CO₂, peak demand; tenant consumption allocation and billing."}},
	{Key: PackQuality,
		Name:        Name{It: "Qualità", En: "Quality"},
		Description: Name{It: "Controllo statistico di processo (SPC) e tracciabilità dei lotti.", En: "Statistical process control (SPC) and lot traceability."}},
	{Key: PackCompliance,
		Name: Name{It: "Compliance", En: "Compliance"},
		Description: Name{It: "Audit trail a prova di manomissione, firme elettroniche (21 CFR Part 11, EU GMP Annex 11), conservazione dei dati e HACCP.",
			En: "Tamper-evident audit trail, electronic signatures (21 CFR Part 11, EU GMP Annex 11), data retention and HACCP."}},
	{Key: PackOTSecurity,
		Name: Name{It: "Sicurezza OT e NIS2", En: "OT security and NIS2"},
		Description: Name{It: "Assessment NIS2 e IEC 62443 con punteggi, livelli di sicurezza per zona, piano di rientro e rapporti; inventario degli asset OT con vulnerabilità, zone e condotti IEC 62443-3-2; incidenti NIS2 con le scadenze di notifica 24/72 h; esportazione degli eventi di sicurezza verso un SIEM; monitoraggio passivo della rete OT; analisi del rischio per zona.",
			En: "NIS2 and IEC 62443 assessments with scores, security levels per zone, remediation roadmap and reports; OT asset inventory with vulnerabilities, IEC 62443-3-2 zones and conduits; NIS2 incidents with the 24/72 h reporting deadlines; export of the security events to a SIEM; passive OT network monitoring; risk assessment per zone."}},
}

// Catalog lists every module: the core first, then the packs, in menu order.
var Catalog = []Module{
	// ---- Core: always on --------------------------------------------------
	{Key: "platform", Pack: PackCore, Core: true,
		Name:        Name{It: "Piattaforma", En: "Platform"},
		Description: Name{It: "Organizzazioni, impostazioni di sistema, campi personalizzati, diagnostica, sicurezza, audit, salute.", En: "Organizations, system settings, custom fields, diagnostics, security, audit, health."},
		// "/settings" owns the settings area; the entries of other modules
		// under it (/settings/users, …) are claimed by them, longest first.
		NavPaths: []string{"/", "/setup", "/settings"},
		APIPrefixes: []string{"/api/organizations", "/api/system", "/api/config", "/api/security",
			"/api/infrastructure", "/api/audit", "/api/aiops", "/api/dashboard", "/api/health", "/api/db",
			"/api/modules", "/api/custom-fields", "/health", "/ready", "/metrics", "/swagger"}},
	{Key: "edge", Pack: PackCore, Core: true,
		Name:        Name{It: "Edge e store-and-forward", En: "Edge and store-and-forward"},
		Description: Name{It: "Scatole edge, installer, aggiornamenti OTA, flotta, bufferizzazione senza rete.", En: "Edge boxes, installer, OTA updates, fleet, buffering while offline."},
		NavPaths:    []string{"/settings/system/fleet", "/settings/system/releases", "/settings/organization/edge"},
		APIPrefixes: []string{"/api/edge", "/api/fleet", "/api/releases",
			"/api/organizations/:id/edge-installer", "/api/organizations/:id/edge-agents",
			"/api/organizations/:id/edge-status", "/api/organizations/:id/edge-restart",
			"/api/organizations/:id/edge-update", "/api/organizations/:id/update",
			"/api/organizations/:id/approve-update"}},
	{Key: "plant", Pack: PackCore, Core: true,
		Name:        Name{It: "Impianto", En: "Plant"},
		Description: Name{It: "Siti, aree, gateway, tag, mappa e inventario.", En: "Sites, areas, gateways, tags, map and inventory."},
		NavPaths:    []string{"/sites", "/areas", "/gateways", "/map", "/tags", "/inventory"},
		APIPrefixes: []string{"/api/sites", "/api/areas", "/api/gateways", "/api/tags", "/api/inventory",
			"/api/ws", "/api/mqtt"}},
	{Key: "drivers", Pack: PackCore, Core: true,
		Name: Name{It: "Driver", En: "Drivers"},
		Description: Name{It: "Modbus, S7, OPC UA, MQTT, LoRaWAN, BACnet, KNX, M-Bus, SNMP, EtherNet/IP, wM-Bus, IEC 60870-5-104, DNP3 e i prossimi.",
			En: "Modbus, S7, OPC UA, MQTT, LoRaWAN, BACnet, KNX, M-Bus, SNMP, EtherNet/IP, wM-Bus, IEC 60870-5-104, DNP3 and those to come."},
		APIPrefixes: []string{"/api/decoders", "/api/gateways/:id/test", "/api/gateways/:id/browse",
			"/api/gateways/:id/opcua-certificate", "/api/gateways/:id/opcua-server-trust",
			"/api/gateways/:id/lorawan", "/api/gateways/:id/bacnet", "/api/gateways/:id/knx",
			"/api/gateways/:id/mbus", "/api/gateways/:id/snmp", "/api/gateways/:id/enip", "/api/gateways/:id/wmbus",
			"/api/gateways/:id/telecontrol"}},
	{Key: "alarms", Pack: PackCore, Core: true,
		Name: Name{It: "Allarmi", En: "Alarms"},
		Description: Name{It: "Allarmi ISA-18.2: console, conferme con commento, accantonamento, escalation, reperibilità, KPI e notifiche (email, Telegram, Slack, Teams, PagerDuty).",
			En: "ISA-18.2 alarms: console, acknowledgements with comments, shelving, escalation, on-call, KPIs and notifications (email, Telegram, Slack, Teams, PagerDuty)."},
		NavPaths:    []string{"/alarms", "/alarm-kpis", "/settings/notifications/escalation"},
		APIPrefixes: []string{"/api/alarms", "/api/tags/:id/alarms", "/api/gateways/:id/alarms"}},
	{Key: "automation", Pack: PackCore, Core: true,
		Name: Name{It: "Tag calcolati e regole", En: "Calculated tags and rules"},
		Description: Name{It: "Tag calcolati da espressioni sugli altri tag (finestre, integrali, contatori) e regole con condizione, durata e azioni.",
			En: "Tags computed by expressions over other tags (windows, integrals, counters) and rules with a condition, a duration and actions."},
		NavPaths:    []string{"/calculated-tags", "/rules"},
		APIPrefixes: []string{"/api/calculated-tags", "/api/rules"}},
	{Key: "historian", Pack: PackCore, Core: true,
		Name:        Name{It: "Storico", En: "History"},
		Description: Name{It: "Storico dei tag, eventi, esportazioni.", En: "Tag history, events, exports."},
		NavPaths:    []string{"/history"},
		APIPrefixes: []string{"/api/history"}},
	{Key: "trend", Pack: PackCore, Core: true,
		Name:        Name{It: "Trend", En: "Trend"},
		Description: Name{It: "Grafici dei tag e viste salvate.", En: "Tag charts and saved views."},
		NavPaths:    []string{"/trend"},
		APIPrefixes: []string{"/api/trend-views"}},
	{Key: "synoptics", Pack: PackCore, Core: true,
		Name:        Name{It: "Sinottici", En: "Synoptics"},
		Description: Name{It: "Pagine SCADA disegnate sull'impianto.", En: "SCADA mimic pages drawn on the plant."},
		NavPaths:    []string{"/synoptics"},
		APIPrefixes: []string{"/api/synoptics"}},
	{Key: "reports", Pack: PackCore, Core: true,
		Name:        Name{It: "Report", En: "Reports"},
		Description: Name{It: "Esportazioni CSV, report di servizio mensile, report PDF/Excel programmati e inviati per email.", En: "CSV exports, the monthly service report, scheduled PDF/Excel reports sent by email."},
		NavPaths:    []string{"/reports"},
		APIPrefixes: []string{"/api/reports"}},
	{Key: "mqtt", Pack: PackCore, Core: true,
		Name:        Name{It: "MQTT per organizzazione", En: "Per-organization MQTT"},
		Description: Name{It: "Login MQTT per i sistemi esterni e inoltro verso broker esterni.", En: "MQTT logins for external systems and forwarding to external brokers."},
		NavPaths:    []string{"/settings/security/mqtt", "/settings/integrations/mqtt-forwards"},
		APIPrefixes: []string{"/api/organizations/:id/mqtt-clients", "/api/organizations/:id/mqtt-forwards"}},
	{Key: "uns", Pack: PackCore, Core: true,
		Name:        Name{It: "Unified Namespace", En: "Unified Namespace"},
		Description: Name{It: "L'albero uns/{org}/sito/area/linea/macchina/misura: esploratore, stato e OEE delle macchine, Sparkplug B.", En: "The uns/{org}/site/area/line/machine/measure tree: explorer, machine state and OEE, Sparkplug B."},
		NavPaths:    []string{"/uns"},
		APIPrefixes: []string{"/api/uns"}},
	{Key: "mobile", Pack: PackCore, Core: true,
		Name: Name{It: "App mobile", En: "Mobile app"},
		Description: Name{It: "L'interfaccia installabile su telefono (PWA): home con i preferiti, notifiche push degli allarmi per utente e dispositivo.",
			En: "The interface installed on a phone (PWA): home with favorites, per-user and per-device push notifications of alarms."},
		NavPaths:    []string{"/m", "/favorites"},
		APIPrefixes: []string{"/api/push", "/api/favorites"}},
	{Key: "i3x", Pack: PackCore, Core: true,
		Name:        Name{It: "i3X", En: "i3X"},
		Description: Name{It: "API CESMII i3X per leggere e scrivere i dati industriali.", En: "CESMII i3X API to read and write industrial data."},
		NavPaths:    []string{"/settings/integrations/i3x", "/settings/system/developer"},
		APIPrefixes: []string{"/api/i3x"}},
	{Key: "integrations", Pack: PackCore, Core: true,
		Name:        Name{It: "Integrazioni", En: "Integrations"},
		Description: Name{It: "InfluxDB, app collegate (OAuth/MCP), chiavi API, webhook.", En: "InfluxDB, connected apps (OAuth/MCP), API keys, webhooks."},
		NavPaths:    []string{"/settings/integrations/apps", "/settings/integrations/webhooks", "/settings/integrations/influxdb", "/settings/security/api-keys"},
		APIPrefixes: []string{"/oauth", "/.well-known", "/api/oauth",
			"/api/organizations/:id/api-keys", "/api/organizations/:id/webhooks"}},
	{Key: "protocol_servers", Pack: PackCore, Core: true,
		Name: Name{It: "Server BACnet e OPC UA", En: "BACnet and OPC UA servers"},
		Description: Name{It: "OpenEdge come dispositivo BACnet/IP e server OPC UA per altri supervisori e BMS: punti esposti per organizzazione, scritture solo dove permesse.",
			En: "OpenEdge as a BACnet/IP device and an OPC UA server for other supervisors and BMS: points exposed per organization, writes only where allowed."},
		NavPaths:    []string{"/settings/integrations/protocol-servers"},
		APIPrefixes: []string{"/api/protocol-servers"}},
	{Key: "users", Pack: PackCore, Core: true,
		Name:        Name{It: "Utenti e accessi", En: "Users and access"},
		Description: Name{It: "Utenti, permessi, inviti, SSO e MFA.", En: "Users, permissions, invites, SSO and MFA."},
		NavPaths:    []string{"/settings/users"},
		APIPrefixes: []string{"/api/auth", "/api/users", "/api/organizations/:id/invites",
			"/api/organizations/:id/sso"}},

	// ---- Produzione --------------------------------------------------------
	{Key: OEE, Pack: PackProduction, Requires: []string{Shifts},
		Name:        Name{It: "OEE", En: "OEE"},
		Description: Name{It: "Profili OEE, storico per turno, perdite, MTBF/MTTR, regole di allerta.", En: "OEE profiles, history by shift, losses, MTBF/MTTR, alert rules."},
		NavPaths:    []string{"/settings/modules/oee-profiles"},
		APIPrefixes: []string{"/api/oee"}},
	{Key: Shifts, Pack: PackProduction,
		Name:        Name{It: "Turni", En: "Shifts"},
		Description: Name{It: "Turni di lavoro e assegnazione degli operatori.", En: "Work shifts and operator assignments."},
		NavPaths:    []string{"/shifts"},
		APIPrefixes: []string{"/api/shifts"}},
	{Key: Recipes, Pack: PackProduction,
		Name:        Name{It: "Ricette", En: "Recipes"},
		Description: Name{It: "Insiemi di setpoint caricati sui PLC in un colpo.", En: "Sets of setpoints loaded to the PLCs in one go."},
		NavPaths:    []string{"/recipes"},
		APIPrefixes: []string{"/api/recipes"}},
	{Key: Maintenance, Pack: PackProduction,
		Name:        Name{It: "Manutenzione programmata", En: "Planned maintenance"},
		Description: Name{It: "Finestre di manutenzione: le notifiche tacciono, l'OEE le esclude.", En: "Maintenance windows: notifications stay quiet, OEE leaves them out."},
		NavPaths:    []string{"/maintenance"},
		APIPrefixes: []string{"/api/maintenance"}},
	{Key: KPIs, Pack: PackProduction,
		Name:        Name{It: "KPI di produzione", En: "Production KPIs"},
		Description: Name{It: "Metriche di produzione definite dall'operatore.", En: "Production metrics defined by the operator."},
		NavPaths:    []string{"/kpis"},
		APIPrefixes: []string{"/api/custom-kpis"}},
	{Key: ProductionOrders, Pack: PackProduction,
		Name: Name{It: "Ordini di produzione", En: "Production orders"},
		Description: Name{It: "Ordini ISA-95 con stati, quantità buone e scarti dai contatori, pannello operatore, anagrafica articoli con GTIN ed etichette GS1, connettori ERP (REST, CSV, SAP).",
			En: "ISA-95 orders with states, good and scrap quantities from the counters, operator panel, item master with GTIN and GS1 labels, ERP connectors (REST, CSV, SAP)."},
		NavPaths:    []string{"/production-orders", "/production-report", "/operator-panel", "/articles", "/settings/integrations/erp", "/settings/modules/production"},
		APIPrefixes: []string{"/api/production-orders", "/api/erp", "/api/articles", "/api/gs1"}},
	{Key: Downtime, Pack: PackProduction, Requires: []string{OEE},
		Name: Name{It: "Fermi macchina", En: "Downtime"},
		Description: Name{It: "Rilevamento automatico dei fermi, albero delle causali, giustificazione dell'operatore, Pareto, MTBF/MTTR.",
			En: "Automatic stop detection, reason tree, operator justification, Pareto, MTBF/MTTR."},
		NavPaths:    []string{"/downtime"},
		APIPrefixes: []string{"/api/downtime"}},
	{Key: Batch, Pack: PackProduction, Requires: []string{ProductionOrders, Traceability},
		Name: Name{It: "Batch (ISA-88)", En: "Batch (ISA-88)"},
		Description: Name{It: "Ricette master con procedura, formula e classi di apparecchiature, versioni con approvazione e firma, batch eseguiti fase per fase sulle unità, comandi ISA-88, record di batch elettronico con catena di hash, deviazioni e lotti.",
			En: "Master recipes with procedure, formula and equipment classes, versions with approval and signature, batches executed phase by phase on the units, ISA-88 commands, electronic batch record with a hash chain, deviations and lots."},
		NavPaths:    []string{"/batches", "/batch-recipes", "/batch-equipment"},
		APIPrefixes: []string{"/api/batches", "/api/batch-recipes", "/api/batch-equipment"}},
	{Key: Scheduling, Pack: PackProduction, Requires: []string{ProductionOrders},
		Name: Name{It: "Pianificazione della produzione", En: "Production scheduling"},
		Description: Name{It: "Schedulazione a capacità finita con Gantt: calendari delle macchine dai turni, fermi di manutenzione, macchine alternative, attrezzaggi per famiglia, regole EDD/priorità/attrezzaggio, scenari a confronto, pubblicazione e ripianificazione dal vivo.",
			En: "Finite-capacity scheduling with a Gantt: machine calendars from the shifts, maintenance downtime, alternative machines, family setups, EDD/priority/setup rules, scenarios compared, publishing and live re-planning."},
		NavPaths:    []string{"/scheduling", "/settings/modules/scheduling"},
		APIPrefixes: []string{"/api/scheduling"}},
	{Key: CMMS, Pack: PackProduction, Requires: []string{Maintenance},
		Name: Name{It: "Manutenzione (CMMS)", En: "Maintenance (CMMS)"},
		Description: Name{It: "Anagrafica cespiti legata alle apparecchiature, ordini di lavoro da allarmi, guasti FDD, piani e a mano, checklist, ricambi e magazzino, ore e costi, manutenzione su condizione, app del tecnico, MTBF/MTTR.",
			En: "Asset registry linked to equipment, work orders from alarms, FDD faults, plans and by hand, checklists, spare parts and stock, hours and costs, condition-based maintenance, technician app, MTBF/MTTR."},
		NavPaths:    []string{"/cmms", "/cmms/assets", "/cmms/parts", "/m/work-orders"},
		APIPrefixes: []string{"/api/cmms"}},
	{Key: Labor, Pack: PackProduction, Requires: []string{ProductionOrders},
		Name: Name{It: "Ore operatore", En: "Operator labor time"},
		Description: Name{It: "Timbrature su ordini, fasi e attività indirette (attrezzaggio, pulizia, formazione, attese, manutenzione) da pannello, telefono e badge o QR; più operatori per fase e più macchine per operatore, stop a fine turno, correzioni motivate, efficienza standard/effettivo, costi per ruolo, export CSV ed ERP.",
			En: "Clocking on orders, operations and indirect activities (setup, cleaning, training, waiting, maintenance) from the panel, the phone and a badge or QR; several operators per operation and several machines per operator, stop at shift end, corrections with a reason, standard vs actual efficiency, cost per role, CSV and ERP export."},
		NavPaths:    []string{"/labor", "/m/labor", "/settings/modules/labor"},
		APIPrefixes: []string{"/api/labor"}},
	{Key: ShiftLog, Pack: PackProduction,
		Name: Name{It: "Giornale di turno", En: "Shift logbook"},
		Description: Name{It: "Registro elettronico di turno per sito: annotazioni degli operatori per categoria con collegamenti ad allarmi, tag, apparecchiature, ordini di lavoro e NC, voci automatiche (allarmi, interblocchi, sequenze, forzature, scritture manuali), consegna turno con presa visione di chi subentra; voci solo in aggiunta, rettifiche collegate, catena di hash verificabile, PDF e CSV.",
			En: "Electronic shift log per site: operator entries by category with links to alarms, tags, equipment, work orders and NCs, automatic entries (alarms, interlocks, sequences, overrides, manual writes), shift handover acknowledged by the incoming operator; append-only entries, linked corrections, verifiable hash chain, PDF and CSV."},
		NavPaths:    []string{"/shift-log"},
		APIPrefixes: []string{"/api/shift-log"}},

	// ---- Edifici/BMS -------------------------------------------------------
	{Key: Equipment, Pack: PackBuildings,
		Name:        Name{It: "Modelli di apparecchiatura", En: "Equipment templates"},
		Description: Name{It: "Riconosce UTA, caldaie e altre unità dai punti BACnet e ne disegna il sinottico.", En: "Recognizes air handling units, boilers and other units from BACnet points and draws their synoptic."},
		APIPrefixes: []string{"/api/equipment"}},
	{Key: Schedules, Pack: PackBuildings,
		Name:        Name{It: "Programmi orari BACnet", En: "BACnet schedules"},
		Description: Name{It: "Programmi orari e calendari dei controllori, letti e modificati.", En: "Controllers' schedules and calendars, read and changed."},
		APIPrefixes: []string{"/api/gateways/:id/bacnet/devices/:device/schedules"}},
	{Key: FDD, Pack: PackBuildings, Requires: []string{Equipment},
		Name: Name{It: "Diagnostica guasti HVAC (FDD)", En: "HVAC fault detection (FDD)"},
		Description: Name{It: "Libreria di regole per UTA, ventilconvettori, VAV, gruppi frigo, caldaie e zone sul motore delle regole, rilevatore che impara il comportamento normale, guasti con costo energetico orario, evidenze e azione consigliata, allarmi ISA-18.2.",
			En: "Rule library for AHUs, fan coils, VAVs, chillers, boilers and zones on the rules engine, a detector that learns normal behavior, faults with an hourly energy cost, evidence and recommended action, ISA-18.2 alarms."},
		NavPaths:    []string{"/fdd", "/fdd/equipment"},
		APIPrefixes: []string{"/api/fdd"}},
	{Key: Sequences, Pack: PackBuildings,
		Name: Name{It: "Interblocchi e sequenze", En: "Interlocks and sequences"},
		Description: Name{It: "Interblocchi di supervisione (permissivi e scatti con valore sicuro, ritenuta, reset e bypass a tempo con allarme) applicati a ogni scrittura della piattaforma, e sequenze di avvio e arresto a passi con attese, timeout e conferme dell'operatore. Non è un sistema di sicurezza.",
			En: "Supervisory interlocks (permissives and trips with a safe value, latching, reset and timed bypass with an alarm) enforced on every platform write, and stepwise start/stop sequences with waits, timeouts and operator confirmations. Not a safety system."},
		NavPaths:    []string{"/interlocks", "/sequences"},
		APIPrefixes: []string{"/api/interlocks", "/api/sequences", "/api/sequence-runs"}},
	{Key: BuildingAutomation, Pack: PackBuildings,
		Name: Name{It: "Programmi orari e scenari", En: "Schedules and scenes"},
		Description: Name{It: "Programmi orari settimanali con calendari delle festività ed eccezioni, scenari e forzature dell'operatore su punti di qualsiasi protocollo (Modbus, KNX, OPC UA, MQTT, BACnet…), eseguiti dal server con registro delle scritture.",
			En: "Weekly time programs with holiday calendars and exceptions, scenes and operator overrides on points of any protocol (Modbus, KNX, OPC UA, MQTT, BACnet…), run by the server with a log of the writes."},
		NavPaths:    []string{"/automation", "/automation/scenes", "/automation/calendars", "/automation/log"},
		APIPrefixes: []string{"/api/automation"}},
	{Key: Engineering, Pack: PackBuildings, Requires: []string{Equipment},
		Name: Name{It: "Ingegneria massiva", En: "Bulk engineering"},
		Description: Name{It: "Apparecchiature create in blocco da modelli di punti (foglio di istanze o intervallo numerico) con anteprima, applicazione in una transazione e riapplicazione idempotente; rinomina, ritaggatura ed eliminazione in blocco; import EDE BACnet; tag Project Haystack dai ruoli, export e import Zinc/JSON e API Haystack in lettura.",
			En: "Equipment made in bulk from point templates (instance sheet or numeric range) with a preview, applied in one transaction and idempotent on re-apply; bulk rename, retag and delete; BACnet EDE import; Project Haystack tags from the roles, Zinc/JSON export and import and a read-only Haystack API."},
		NavPaths:    []string{"/engineering"},
		APIPrefixes: []string{"/api/engineering", "/api/haystack"}},
	{Key: Occupancy, Pack: PackBuildings,
		Name: Name{It: "Occupazione degli spazi", En: "Space occupancy"},
		Description: Name{It: "Stato e conteggio delle persone per spazio da contapersone, presenza/PIR, controllo accessi, Wi-Fi/BLE e prenotazioni, con ritardi anti-rimbalzo; scenari e forzature dei programmi orari al cambio di stato; utilizzo, picchi, mappa giorno × ora, spazi sottoutilizzati e kWh per occupante.",
			En: "State and people count per space from people counters, presence/PIR, access control, Wi-Fi/BLE and bookings, debounced; scenes and time program overrides on a change of state; utilization, peaks, weekday × hour heatmap, under-used spaces and kWh per occupant."},
		NavPaths:    []string{"/occupancy", "/occupancy/analytics"},
		APIPrefixes: []string{"/api/occupancy"}},
	{Key: Resources, Pack: PackBuildings,
		Name: Name{It: "Risorse e prenotazioni", En: "Resources and bookings"},
		Description: Name{It: "Tutto ciò che si prenota (sale, banchine di carico, camere, laboratori, ormeggi, gate), con le prenotazioni inserite a mano o lette da un altro sistema (CSV, REST, chiave API): ogni risorsa è preparata prima dell'uso e spenta dopo su punti di qualsiasi protocollo, i servizi usati (energia, aria, qualsiasi tag) sono addebitati al cliente della prenotazione; risparmio rispetto all'orario fisso, utilizzo, disponibilità e kWh per persona.",
			En: "Anything that is booked (rooms, loading bays, hotel rooms, labs, berths, gates), with the bookings entered by hand or read from another system (CSV, REST, API key): each resource is made ready before use and shut down after on points of any protocol, the services used (power, air, any tag) are charged to the booking's customer; saving against the fixed schedule, utilization, availability and kWh per person."},
		NavPaths:    []string{"/resources", "/resources/bookings", "/resources/charges"},
		APIPrefixes: []string{"/api/resources"}},
	{Key: SpecialSystems, Pack: PackBuildings,
		Name: Name{It: "Sistemi speciali", En: "Special systems"},
		Description: Name{It: "Supervisione di rivelazione incendi, antintrusione, controllo accessi, TVCC, ascensori, illuminazione di emergenza e altri impianti: zone e dispositivi da tag di qualsiasi protocollo o da eventi (webhook con mappatura JSON), stati normalizzati, allarmi ISA-18.2 per priorità (incendio prima di intrusione prima di guasto), cruscotto per sito, telecamera collegata all'evento. Sola lettura salvo comandi abilitati e registrati; non sostituisce la centrale certificata EN 54.",
			En: "Supervision of fire detection, intrusion, access control, CCTV, elevators, emergency lighting and other systems: zones and devices from tags of any protocol or from events (webhook with a JSON mapping), normalized states, ISA-18.2 alarms by priority (fire before intrusion before fault), dashboard per site, the related camera on each event. Read-only unless commands are enabled and audited; it does not replace the EN 54 certified panel."},
		NavPaths:    []string{"/special-systems", "/special-systems/config"},
		APIPrefixes: []string{"/api/special-systems"}},

	// ---- Analisi avanzata --------------------------------------------------
	{Key: Forecast, Pack: PackAnalytics,
		Name:        Name{It: "Previsioni", En: "Forecasts"},
		Description: Name{It: "Previsioni dei tag, allarmi previsti, salute delle macchine e cosa è in arrivo nelle prossime settimane.", En: "Tag forecasts, predicted alarms, machine health and what is coming in the next weeks."},
		NavPaths:    []string{"/forecasts"},
		APIPrefixes: []string{"/api/forecast", "/api/tags/:id/forecast"}},

	// ---- Utility -----------------------------------------------------------
	{Key: Grid, Pack: PackUtility,
		Name:        Name{It: "Siti remoti e telecontrollo", En: "Remote sites and telecontrol"},
		Description: Name{It: "Stato di comunicazione dei siti remoti: ultimo contatto, qualità dei dati, ritardo tra tempo di origine e arrivo, coda di store-and-forward.", En: "Communication status of remote sites: last contact, data quality, delay between source time and arrival, store-and-forward backlog."},
		NavPaths:    []string{"/remote-sites"},
		APIPrefixes: []string{"/api/utility/sites"}},
	{Key: Water, Pack: PackUtility,
		Name:        Name{It: "Reti idriche", En: "Water networks"},
		Description: Name{It: "Modelli per pozzi, serbatoi, stazioni di pompaggio e potabilizzatori; bilancio idrico dei distretti, portata minima notturna con allarme, efficienza delle pompe.", En: "Templates for wells, tanks, pumping stations and treatment plants; district water balance, minimum night flow with an alarm, pump efficiency."},
		NavPaths:    []string{"/water"},
		APIPrefixes: []string{"/api/utility/water"}},
	{Key: Renewables, Pack: PackUtility,
		Name:        Name{It: "Rinnovabili", En: "Renewables"},
		Description: Name{It: "Inverter e contatori SunSpec scoperti sul Modbus, stazione meteo, Performance Ratio (IEC 61724), disponibilità e produzione specifica, report.", En: "SunSpec inverters and meters discovered over Modbus, weather station, Performance Ratio (IEC 61724), availability and specific yield, report."},
		NavPaths:    []string{"/pv"},
		APIPrefixes: []string{"/api/utility/pv", "/api/gateways/:id/sunspec"}},
	{Key: SOE, Pack: PackUtility,
		Name: Name{It: "Sequenza eventi (SOE)", En: "Sequence of events (SOE)"},
		Description: Name{It: "Cambi di stato dei punti digitali marcati SOE e allarmi in ordine al millisecondo, con il tempo di origine del dispositivo (IEC 104, DNP3, OPC UA) o il tempo di arrivo segnalato, evidenza del primo evento di ogni raffica (first-out), CSV e PDF.",
			En: "State changes of the digital points flagged SOE and alarms in millisecond order, with the device's source time (IEC 104, DNP3, OPC UA) or the arrival time flagged, the first event of each burst highlighted (first-out), CSV and PDF."},
		NavPaths:    []string{"/soe"},
		APIPrefixes: []string{"/api/soe"}},
	// ---- Energia -----------------------------------------------------------
	{Key: Energy, Pack: PackEnergy,
		Name: Name{It: "Energia (ISO 50001)", En: "Energy (ISO 50001)"},
		Description: Name{It: "Albero dei contatori con bilancio e quota non misurata, vettori e fattori di conversione, tariffe per fascia, centri di costo, EnPI e baseline (ISO 50006) con CUSUM, CO₂ Scope 1 e 2, previsione del quarto d'ora e allarme di potenza.",
			En: "Meter tree with balance and unmetered share, carriers and conversion factors, tariffs by band, cost centers, EnPIs and baselines (ISO 50006) with CUSUM, Scope 1 and 2 CO₂, quarter-hour forecast and peak demand alarm."},
		NavPaths:    []string{"/energy", "/energy/meters", "/settings/modules/energy"},
		APIPrefixes: []string{"/api/energy"}},
	{Key: TenantBilling, Pack: PackEnergy, Requires: []string{Energy},
		Name: Name{It: "Ripartizione consumi e addebito inquilini", En: "Tenant energy billing"},
		Description: Name{It: "Inquilini e unità con superficie, contatori dell'Energia assegnati per quota o come contatore virtuale (generale meno sottocontatori), parti comuni per m² o in proporzione ai consumi, tariffe monorarie o F1/F2/F3 con festività, quote fisse e IVA, rendiconti PDF e CSV bloccati all'emissione con note di credito e debito, sostituzioni e giri del contatore, dati mancanti stimati e segnalati. Non è fatturazione elettronica.",
			En: "Tenants and units with their area, Energy meters assigned by share or as a virtual meter (main minus sub-meters), common areas by m² or by consumption ratio, flat or F1/F2/F3 tariffs with holidays, fixed fees and VAT, PDF and CSV statements locked when issued with credit and debit notes, meter replacements and rollovers, missing data estimated and flagged. Not e-invoicing."},
		NavPaths:    []string{"/tenant-billing", "/tenant-billing/setup"},
		APIPrefixes: []string{"/api/tenant-billing"}},
	// ---- Qualità -----------------------------------------------------------
	{Key: Quality, Pack: PackQuality,
		Name: Name{It: "SPC", En: "SPC"},
		Description: Name{It: "Caratteristiche con limiti di specifica, campioni manuali o dai tag, carte X̄-R, X̄-S, I-MR, p, np, c, Cp/Cpk, regole di Nelson come allarmi.",
			En: "Characteristics with spec limits, manual or tag samples, X̄-R, X̄-S, I-MR, p, np, c charts, Cp/Cpk, Nelson rules as alarms."},
		NavPaths:    []string{"/spc"},
		APIPrefixes: []string{"/api/quality"}},
	{Key: Traceability, Pack: PackQuality, Requires: []string{ProductionOrders},
		Name: Name{It: "Tracciabilità dei lotti", En: "Lot traceability"},
		Description: Name{It: "Lotti di materia prima e prodotti, consumi per ordine, genealogia avanti e indietro con i valori di processo.",
			En: "Raw material and produced lots, consumption per order, forward and backward genealogy with the process values."},
		NavPaths:    []string{"/traceability"},
		APIPrefixes: []string{"/api/traceability"}},
	{Key: QualityNC, Pack: PackQuality,
		Name: Name{It: "Non conformità e CAPA", En: "Non-conformities and CAPA"},
		Description: Name{It: "Non conformità da SPC, campioni, lotti in quarantena, operatori, clienti, fornitori e audit; codici difetto, disposizione (uso così com'è, rilavorazione, riparazione, scarto, reso) che muove il lotto, firma elettronica; CAPA con 5 perché, Ishikawa, azioni e verifica di efficacia, rapporto 8D; Pareto e costo della non qualità.",
			En: "Non-conformities from SPC, samples, quarantined lots, operators, customers, suppliers and audits; defect codes, disposition (use as is, rework, repair, scrap, return) that moves the lot, electronic signature; CAPA with 5 Whys, Ishikawa, actions and effectiveness check, 8D report; Pareto and cost of poor quality."},
		NavPaths:    []string{"/quality/nc", "/quality/capa", "/quality/dashboard", "/settings/modules/quality"},
		APIPrefixes: []string{"/api/nc", "/api/capa"}},
	// ---- Compliance --------------------------------------------------------
	{Key: DataIntegrity, Pack: PackCompliance,
		Name: Name{It: "Integrità dei dati", En: "Data integrity"},
		Description: Name{It: "Audit trail con catena di hash per organizzazione e verifica, ancoraggio esterno firmato, politiche di conservazione con blocco legale e archiviazione firmata, prove di integrità dello storico, pacchetto IQ/OQ.",
			En: "Audit trail hash-chained per organization with verification, signed external anchoring, retention policies with legal hold and signed archives, history integrity proofs, IQ/OQ pack."},
		NavPaths:    []string{"/compliance/audit", "/settings/modules/retention", "/compliance/validation"},
		APIPrefixes: []string{"/api/compliance/audit", "/api/compliance/retention", "/api/compliance/integrity", "/api/compliance/validation-pack"}},
	{Key: ESignature, Pack: PackCompliance, Requires: []string{DataIntegrity},
		Name: Name{It: "Firme elettroniche", En: "Electronic signatures"},
		Description: Name{It: "Azioni che richiedono la firma (ricette, setpoint GxP, chiusura allarmi, ordini, azioni correttive HACCP, approvazioni) con nuova autenticazione e MFA, significato, regola dei due operatori; politica degli account e revisione periodica degli accessi.",
			En: "Actions that require a signature (recipes, GxP setpoints, alarm closing, orders, HACCP corrective actions, approvals) with re-authentication and MFA, meaning, two-person rule; account policy and periodic access review."},
		NavPaths:    []string{"/compliance/signatures"},
		APIPrefixes: []string{"/api/compliance/signatures", "/api/compliance/signature-actions", "/api/compliance/account-policy", "/api/compliance/access-reviews"}},
	{Key: HACCP, Pack: PackCompliance,
		Name: Name{It: "HACCP", En: "HACCP"},
		Description: Name{It: "Punti critici di controllo sui tag (celle frigo, abbattitori, cotture) con limiti e frequenza, registrazioni automatiche e manuali, deviazioni come allarmi con azione correttiva obbligatoria, verifiche, registro per le ispezioni.",
			En: "Critical control points on tags (cold rooms, blast chillers, cooking) with limits and frequency, automatic and manual records, deviations as alarms with a mandatory corrective action, verifications, log for inspections."},
		NavPaths:    []string{"/haccp", "/haccp/reading"},
		APIPrefixes: []string{"/api/haccp"}},
	// ---- Sicurezza OT e NIS2 -------------------------------------------------
	{Key: Assessment, Pack: PackOTSecurity,
		Name: Name{It: "Assessment NIS2 / IEC 62443", En: "NIS2 / IEC 62443 assessment"},
		Description: Name{It: "Assessment di sicurezza OT da cataloghi versionati (NIS2 art. 21/23 e D.Lgs. 138/2024, misure di sicurezza di base ACN requisito per requisito, IEC 62443-3-3 per zona e SL-T, quick check): intervista domanda per domanda anche offline su tablet, evidenze, più valutatori, firma e istantanea a catena di hash, conformità e maturità per dominio, SL raggiunto per FR, carenze per rischio, piano di rientro con azioni, rapporti PDF/Excel, rivalutazione con confronto.",
			En: "OT security assessments from versioned catalogs (NIS2 Art. 21/23 and It. D.Lgs. 138/2024, ACN baseline security measures requirement by requirement, IEC 62443-3-3 per zone and SL-T, quick check): question-by-question interview, offline on a tablet too, evidence, several assessors, sign-off and hash-chained snapshot, compliance and maturity per domain, achieved SL per FR, gaps by risk, remediation roadmap with actions, PDF/Excel reports, re-assessment with comparison."},
		NavPaths:    []string{"/assessments", "/assessments/actions", "/settings/modules/assessment"},
		APIPrefixes: []string{"/api/assessments"}},
	{Key: NIS2Incidents, Pack: PackOTSecurity,
		Name: Name{It: "Incidenti NIS2", En: "NIS2 incidents"},
		Description: Name{It: "Gestione degli incidenti con le scadenze di notifica dell'art. 23 NIS2 e dell'art. 25 D.Lgs. 138/2024 (pre-notifica 24 h, notifica 72 h, relazione intermedia, finale entro un mese): conto alla rovescia e avvisi ai referenti, aiuto alla valutazione di significatività, bozze in italiano e inglese (PDF e JSON) con i dati dell'organizzazione, invio registrato con protocollo e istantanea, incidente da allarme, azioni di risposta, lezioni apprese, esercitazioni, indicatori.",
			En: "Incident management with the reporting deadlines of NIS2 Art. 23 and It. D.Lgs. 138/2024 Art. 25 (24 h early warning, 72 h notification, intermediate report, final report within a month): countdowns and warnings to the contacts, significance helper, drafts in Italian and English (PDF and JSON) with the organization's identity, submission recorded with protocol and snapshot, incident from an alarm, response actions, lessons learned, drills, KPIs."},
		NavPaths:    []string{"/incidents", "/settings/modules/nis2"},
		APIPrefixes: []string{"/api/incidents"}},
	{Key: NIS2Registers, Pack: PackOTSecurity,
		Name: Name{It: "Registri NIS2", En: "NIS2 registers"},
		Description: Name{It: "I registri che il soggetto NIS mostra ad ACN: adempimenti dell'anno con finestre, ricevute e promemoria (registrazione, aggiornamento annuale, categorizzazione, variazioni entro 14 giorni, referente CSIRT, termini dalla comunicazione di inserimento nell'elenco), documenti approvati dagli organi di amministrazione con versioni e revisione, fornitori rilevanti con clausole, accessi remoti e riesame del rischio, formazione con copertura, attività e servizi categorizzati con RTO, RPO e livelli attesi; esportazioni CSV, rapporto PDF/Excel, prove per l'assessment.",
			En: "The registers a NIS entity shows to the Italian authority (ACN): the year's duties with windows, receipts and reminders (registration, annual update, categorisation, changes within 14 days, CSIRT referent, terms from the listing notice), documents approved by the management bodies with versions and review, relevant suppliers with clauses, remote access and risk review, training with coverage, activities and services with category, RTO, RPO and expected levels; CSV exports, PDF/Excel report, evidence for the assessment."},
		NavPaths:    []string{"/nis2"},
		APIPrefixes: []string{"/api/nis2-registers"}},
	{Key: SIEMExport, Pack: PackOTSecurity,
		Name: Name{It: "Esportazione SIEM", En: "SIEM export"},
		Description: Name{It: "Gli eventi di sicurezza (accessi e tentativi falliti, blocchi, permessi, configurazione, scritture sui PLC, firme, allarmi, incidenti) inviati a un SIEM: syslog RFC 5424 su UDP, TCP e TLS, CEF, LEEF, JSON su HTTPS (Splunk HEC, Elastic/OpenSearch), coda persistente con nuovi tentativi, stato per destinazione.",
			En: "Security events (sign-ins and failures, lockouts, permissions, configuration, writes to PLCs, signatures, alarms, incidents) sent to a SIEM: syslog RFC 5424 over UDP, TCP and TLS, CEF, LEEF, JSON over HTTPS (Splunk HEC, Elastic/OpenSearch), persistent queue with retries, status per destination."},
		NavPaths:    []string{"/settings/modules/siem"},
		APIPrefixes: []string{"/api/siem"}},
	{Key: OTAssets, Pack: PackOTSecurity,
		Name: Name{It: "Inventario asset OT e vulnerabilità", En: "OT asset inventory and vulnerabilities"},
		Description: Name{It: "Inventario degli asset OT (PLC, HMI, RTU, switch, firewall, workstation…) da ciò che OpenEdge già conosce, identità lette dai dispositivi su richiesta, import CSV/XLSX e log Zeek/ICSNPP, con fonte, ultimo avvistamento e affidabilità senza sovrascrivere ciò che l'utente ha corretto; flussi tra asset; advisory CSAF 2.0 abbinati a prodotti e versioni con conferma, CVSS, KEV, punteggio di esposizione e azioni di rientro.",
			En: "Inventory of OT assets (PLCs, HMIs, RTUs, switches, firewalls, workstations…) from what OpenEdge already knows, identities read from the devices on request, CSV/XLSX and Zeek/ICSNPP log imports, with source, last seen and confidence and without overwriting what a user corrected; flows between assets; CSAF 2.0 advisories matched to products and versions with confirmation, CVSS, KEV, exposure score and remediation actions."},
		NavPaths:    []string{"/ot/assets", "/ot/vulnerabilities", "/settings/modules/ot-assets"},
		APIPrefixes: []string{"/api/ot-assets"}},
	{Key: OTZones, Pack: PackOTSecurity, Requires: []string{OTAssets},
		Name: Name{It: "Zone e condotti IEC 62443", En: "IEC 62443 zones and conduits"},
		Description: Name{It: "Zone (SL-T, perimetro, asset) e condotti (protocolli e porte ammessi, direzione, dispositivo che li applica) secondo IEC 62443-3-2, diagramma con trascinamento ed esportazione PNG/SVG, collegamento alle zone degli assessment, verifica di conformità dei flussi osservati.",
			En: "Zones (SL-T, scope, assets) and conduits (allowed protocols and ports, direction, enforcing device) per IEC 62443-3-2, drag-and-drop diagram with PNG/SVG export, link to the assessments' zones, conformance check of the observed flows."},
		NavPaths:    []string{"/ot/zones"},
		APIPrefixes: []string{"/api/ot-zones"}},
	{Key: OTIDS, Pack: PackOTSecurity, Requires: []string{OTAssets},
		Name: Name{It: "Monitoraggio passivo OT (IDS)", En: "Passive OT monitoring (IDS)"},
		Description: Name{It: "Sensore passivo opzionale su porta mirror (non invia pacchetti) che riconosce Modbus, S7, EtherNet/IP, BACnet, DNP3, IEC 104 e OPC UA; comportamento atteso appreso per organizzazione e zona; rilevamenti di nuovi dispositivi, nuove comunicazioni e protocolli, comandi di scrittura, programmazione, arresto e firmware da sorgenti inattese, flussi tra zone senza condotto, scansioni; allarmi ISA-18.2, conferma e «aggiungi al comportamento atteso»; scoperta passiva nell'inventario.",
			En: "Optional passive sensor on a mirror port (sends no packet) that reads Modbus, S7, EtherNet/IP, BACnet, DNP3, IEC 104 and OPC UA; expected behavior learned per organization and zone; detections of new devices, new talkers and protocols, write, program, stop and firmware commands from unexpected sources, cross-zone flows without a conduit, scans; ISA-18.2 alarms, acknowledge and \"add to expected behavior\"; passive discovery into the inventory."},
		NavPaths:    []string{"/ot/ids", "/settings/modules/ot-ids"},
		APIPrefixes: []string{"/api/ot-ids"}},
	{Key: OTRisk, Pack: PackOTSecurity, Requires: []string{OTZones},
		Name: Name{It: "Analisi del rischio OT (IEC 62443-3-2)", En: "OT risk assessment (IEC 62443-3-2)"},
		Description: Name{It: "Scenari di minaccia per zona e condotto da un catalogo di minacce OT, scale di probabilità e impatto configurabili (sicurezza, ambiente, produzione, economico, reputazione), rischio iniziale e residuo con le contromisure (assessment, vulnerabilità, copertura IDS), SL-T suggerito con spiegazione, accettazione del rischio con firma elettronica o approvazione, azioni di trattamento, mappa di calore, registro e andamento.",
			En: "Threat scenarios per zone and conduit from an OT threat catalog, configurable likelihood and impact scales (safety, environment, production, financial, reputation), inherent and residual risk with countermeasures (assessment, vulnerabilities, IDS coverage), explained SL-T suggestion, risk acceptance with electronic signature or approval, treatment actions, heat map, register and trend."},
		NavPaths:    []string{"/ot/risk", "/settings/modules/ot-risk"},
		APIPrefixes: []string{"/api/ot-risk"}},
}

// legacyCore are keys the organizations UI offered before the catalog, one
// per menu page, that are now part of the core. Rows stored with them are
// ignored and writing them is refused as "core", not as unknown.
var legacyCore = map[string]bool{
	"dashboard": true, "setup": true, "sites": true, "areas": true, "gateways": true,
	"map": true, "tags": true, "inventory": true, "connected-apps": true,
}

var byKey = func() map[string]*Module {
	m := make(map[string]*Module, len(Catalog))
	for i := range Catalog {
		m[Catalog[i].Key] = &Catalog[i]
	}
	return m
}()

// Get returns the module with this key.
func Get(key string) (Module, bool) {
	m, ok := byKey[key]
	if !ok {
		return Module{}, false
	}
	return *m, true
}

// Valid reports whether key is a module of the catalog.
func Valid(key string) bool {
	_, ok := byKey[key]
	return ok
}

// IsCore reports whether key is always on: a core module, or a page key of
// the pre-catalog list that the core now covers.
func IsCore(key string) bool {
	if m, ok := byKey[key]; ok {
		return m.Core
	}
	return legacyCore[key]
}

// Gateable reports whether an organization may switch key off.
func Gateable(key string) bool {
	m, ok := byKey[key]
	return ok && !m.Core
}

// Vertical lists the keys of the modules that can be switched off, in
// catalog order.
func Vertical() []string {
	var out []string
	for i := range Catalog {
		if !Catalog[i].Core {
			out = append(out, Catalog[i].Key)
		}
	}
	return out
}

// PackModules lists the keys of a pack's modules, in catalog order.
func PackModules(pack string) []string {
	var out []string
	for i := range Catalog {
		if Catalog[i].Pack == pack {
			out = append(out, Catalog[i].Key)
		}
	}
	return out
}

// Dependencies returns every module key needs, directly or through others.
func Dependencies(key string) []string {
	seen := map[string]bool{}
	var walk func(string)
	walk = func(k string) {
		m, ok := byKey[k]
		if !ok {
			return
		}
		for _, r := range m.Requires {
			if !seen[r] {
				seen[r] = true
				walk(r)
			}
		}
	}
	walk(key)
	return sortedKeys(seen)
}

// Dependents returns every module that needs key, directly or through others.
func Dependents(key string) []string {
	seen := map[string]bool{}
	var walk func(string)
	walk = func(k string) {
		for i := range Catalog {
			m := &Catalog[i]
			for _, r := range m.Requires {
				if r == k && !seen[m.Key] {
					seen[m.Key] = true
					walk(m.Key)
				}
			}
		}
	}
	walk(key)
	return sortedKeys(seen)
}

// Resolve applies a change to a set of disabled modules and returns the
// resulting set, consistent with the dependencies, in catalog order.
//
// Enabling a module enables what it requires; disabling a module disables
// what requires it. A module left on whose requirement is off is switched
// off too, so whatever the input the result never has a module running
// without what it needs. Core modules are never in the result.
func Resolve(disabled, enable, disable []string) []string {
	off := map[string]bool{}
	for _, k := range disabled {
		if Gateable(k) {
			off[k] = true
		}
	}
	for _, k := range enable {
		if !Gateable(k) {
			continue
		}
		delete(off, k)
		for _, d := range Dependencies(k) {
			delete(off, d)
		}
	}
	for _, k := range disable {
		if !Gateable(k) {
			continue
		}
		off[k] = true
	}
	// Close downwards: whoever needs a module that is off goes off.
	for k := range off {
		for _, d := range Dependents(k) {
			off[d] = true
		}
	}
	out := []string{}
	for i := range Catalog {
		if off[Catalog[i].Key] {
			out = append(out, Catalog[i].Key)
		}
	}
	return out
}

// OwnerOfRoute returns the module owning an API route path as registered on
// the router (with its :params), or "" when no module claims it. The longest
// matching prefix wins, so /api/gateways/:id/bacnet/devices/:device/schedules
// belongs to schedules while the rest of /api/gateways/:id/bacnet belongs to
// the drivers.
func OwnerOfRoute(path string) string {
	best, bestLen := "", -1
	for i := range Catalog {
		m := &Catalog[i]
		for _, p := range m.APIPrefixes {
			if n, ok := matchPrefix(p, path); ok && n > bestLen {
				best, bestLen = m.Key, n
			}
		}
	}
	return best
}

// matchPrefix reports whether prefix covers path segment by segment, a
// :param or *wildcard in either matching any segment, and how many
// segments it covered.
func matchPrefix(prefix, path string) (int, bool) {
	ps := splitPath(prefix)
	xs := splitPath(path)
	if len(ps) > len(xs) {
		return 0, false
	}
	for i, p := range ps {
		x := xs[i]
		if isParam(p) || isParam(x) {
			continue
		}
		if p != x {
			return 0, false
		}
	}
	return len(ps), true
}

func isParam(s string) bool { return strings.HasPrefix(s, ":") || strings.HasPrefix(s, "*") }

func splitPath(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
