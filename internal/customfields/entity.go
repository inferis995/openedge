// Package customfields is the custom fields engine (docs/modules/CUSTOM_FIELDS.md):
// fields an organization adds to its own records — a production order's
// "Commessa", a lot's expiry date, a machine's mold — without a line of
// code or a database change.
//
// A field is a definition (custom_field_definitions: per organization and
// entity type, a stable key, a label, a type, its rules) and the values live
// on the record itself, in its `custom` JSONB column. Every writer of those
// records — the API, the CLI and the MCP server through it, the ERP import,
// the CSV import, the operator panel — goes through Apply, here, so a value
// is checked the same way wherever it comes from.
//
// Renaming a field changes its label, never its key: the data stays where it
// is. Deleting a field soft-deletes the definition; its values stay on the
// records, hidden, and come back when the field is restored.
package customfields

import (
	"sort"
)

// Name is a label in the two languages the product ships.
type Name struct {
	It string `json:"it"`
	En string `json:"en"`
}

// Entity is a kind of record that can carry custom fields.
type Entity struct {
	Key  string `json:"key"`
	Name Name   `json:"name"`
	// Description says where the fields show.
	Description Name `json:"description"`
	// Table holds the records; every one has id, org_id and custom.
	Table string `json:"-"`
	// Module is the module the records belong to ("" for the core): with
	// it off the entity's fields are not offered and its values not
	// written.
	Module string `json:"module"`
	// StateColumn is the record's state, for fields locked after a state
	// ("" when the record has none).
	StateColumn string `json:"-"`
	// States are the states a field can be locked in, in their order.
	States []State `json:"states"`
	// LabelColumn names a record in a link, a CSV and a report: its code.
	LabelColumn string `json:"-"`
	// TimeColumn dates a record in a report's period.
	TimeColumn string `json:"-"`
	// Linkable: another record's field may point at this one.
	Linkable bool `json:"linkable"`
	// MemberWrites: any member of the organization writes these records
	// (an operator's lot, stop, sample, operation, a technician's work
	// order), so a field that names no editing role is theirs too; the
	// others are the administrators' (docs/modules/CUSTOM_FIELDS.md, "Roles").
	MemberWrites bool `json:"member_writes"`
	// Path is the web page that lists the records.
	Path string `json:"path"`
}

// State is a state of an entity's records.
type State struct {
	Key  string `json:"key"`
	Name Name   `json:"name"`
}

// Entity keys.
const (
	ProductionOrder = "production_order"
	OrderOperation  = "order_operation"
	Lot             = "lot"
	Machine         = "machine"
	Article         = "article"
	CMMSAsset       = "cmms_asset"
	WorkOrder       = "work_order"
	DowntimeEvent   = "downtime_event"
	QualitySample   = "quality_sample"
)

var orderStates = []State{
	{"planned", Name{"Pianificato", "Planned"}}, {"released", Name{"Rilasciato", "Released"}},
	{"running", Name{"In corso", "Running"}}, {"paused", Name{"In pausa", "Paused"}},
	{"completed", Name{"Completato", "Completed"}}, {"closed", Name{"Chiuso", "Closed"}},
}

// entities is the registry, in the order the settings page lists them.
var entities = []Entity{
	{Key: ProductionOrder, Table: "production_orders", Module: "production_orders", StateColumn: "status", States: orderStates,
		LabelColumn: "code", TimeColumn: "created_at", Linkable: true, Path: "/production-orders",
		Name:        Name{"Ordini di produzione", "Production orders"},
		Description: Name{"Dettaglio e nuovo ordine, elenco, pannello operatore, import ERP, namespace (…/_order), report.", "Order detail and creation, the list, the operator panel, the ERP import, the namespace (…/_order), reports."}},
	{Key: OrderOperation, Table: "production_order_operations", Module: "production_orders", StateColumn: "status", LabelColumn: "name", MemberWrites: true,
		TimeColumn: "created_at", Path: "/production-orders",
		States: []State{{"pending", Name{"In attesa", "Pending"}}, {"ready", Name{"Pronta", "Ready"}}, {"running", Name{"In corso", "Running"}},
			{"paused", Name{"In pausa", "Paused"}}, {"completed", Name{"Completata", "Completed"}}},
		Name:        Name{"Fasi del ciclo", "Order operations"},
		Description: Name{"Le fasi del ciclo di un ordine: dettaglio dell'ordine, pannello operatore, import ERP del ciclo.", "The operations of an order's routing: the order detail, the operator panel, the ERP routing import."}},
	{Key: Lot, Table: "lots", Module: "traceability", StateColumn: "status", LabelColumn: "code", TimeColumn: "created_at", Linkable: true, MemberWrites: true,
		Path: "/traceability",
		States: []State{{"available", Name{"Disponibile", "Available"}}, {"quarantine", Name{"In quarantena", "Quarantine"}},
			{"released", Name{"Rilasciato", "Released"}}, {"blocked", Name{"Bloccato", "Blocked"}}, {"consumed", Name{"Consumato", "Consumed"}},
			{"scrapped", Name{"Scartato", "Scrapped"}}, {"returned", Name{"Reso al fornitore", "Returned to supplier"}}},
		Name:        Name{"Lotti", "Lots"},
		Description: Name{"Lotti di materia prima, semilavorato e prodotto finito: tracciabilità, report.", "Raw, intermediate and finished lots: traceability, reports."}},
	{Key: Machine, Table: "assets", LabelColumn: "name", TimeColumn: "created_at", Linkable: true, Path: "/forecasts",
		Name:        Name{"Macchine", "Machines"},
		Description: Name{"Le macchine dell'impianto (Analisi › Previsioni › Macchine): scheda e modifica della macchina, collegamenti da ordini e cespiti, report.", "The plant's machines (Analysis › Forecasts › Machines): the machine's card and edit dialog, links from orders and assets, reports."}},
	{Key: Article, Table: "articles", Module: "production_orders", LabelColumn: "code", TimeColumn: "created_at", Linkable: true, Path: "/articles",
		Name:        Name{"Articoli", "Articles"},
		Description: Name{"L'anagrafica articoli: codice, descrizione, unità e i vostri campi (cliente, disegno, materiale…).", "The item master: code, description, unit and your own fields (customer, drawing, material…)."}},
	{Key: CMMSAsset, Table: "cmms_assets", Module: "cmms", LabelColumn: "code", TimeColumn: "created_at", Path: "/cmms/assets",
		Name:        Name{"Cespiti (manutenzione)", "Assets (maintenance)"},
		Description: Name{"I cespiti della manutenzione: scheda, elenco, report.", "The maintenance assets: card, list, reports."}},
	{Key: WorkOrder, Table: "cmms_work_orders", Module: "cmms", StateColumn: "status", LabelColumn: "number", TimeColumn: "created_at", Path: "/cmms", MemberWrites: true,
		States: []State{{"open", Name{"Aperto", "Open"}}, {"assigned", Name{"Assegnato", "Assigned"}}, {"in_progress", Name{"In corso", "In progress"}},
			{"on_hold", Name{"Sospeso", "On hold"}}, {"completed", Name{"Completato", "Completed"}}, {"closed", Name{"Chiuso", "Closed"}},
			{"cancelled", Name{"Annullato", "Cancelled"}}},
		Name:        Name{"Ordini di lavoro (manutenzione)", "Work orders (maintenance)"},
		Description: Name{"Gli ordini di lavoro: dettaglio, nuovo ordine, interventi da telefono, report.", "Work orders: detail, creation, the technician's phone, reports."}},
	{Key: DowntimeEvent, Table: "downtime_events", Module: "downtime", LabelColumn: "id", TimeColumn: "start_at", Path: "/downtime", MemberWrites: true,
		Name:        Name{"Fermi macchina", "Downtime events"},
		Description: Name{"I fermi: giustificazione (anche dal pannello operatore), elenco, report.", "Stops: justification (also from the operator panel), the list, reports."}},
	{Key: QualitySample, Table: "quality_samples", Module: "quality", LabelColumn: "id", TimeColumn: "taken_at", Path: "/spc", MemberWrites: true,
		Name:        Name{"Campioni di qualità", "Quality samples"},
		Description: Name{"I sottogruppi SPC registrati a mano: modulo di campionamento, elenco campioni, report.", "SPC subgroups entered by hand: the sampling form, the sample list, reports."}},
}

var byKey = func() map[string]*Entity {
	m := map[string]*Entity{}
	for i := range entities {
		m[entities[i].Key] = &entities[i]
	}
	return m
}()

// Entities lists the entity types, in display order.
func Entities() []Entity {
	out := make([]Entity, len(entities))
	copy(out, entities)
	return out
}

// Lookup reads an entity type; nil for an unknown key.
func Lookup(key string) *Entity {
	return byKey[key]
}

// LinkTargets are the entity types a link field may point at.
func LinkTargets() []string {
	var out []string
	for i := range entities {
		if entities[i].Linkable {
			out = append(out, entities[i].Key)
		}
	}
	sort.Strings(out)
	return out
}

// HasState says whether a state is one of the entity's.
func (e *Entity) HasState(s string) bool {
	for _, st := range e.States {
		if st.Key == s {
			return true
		}
	}
	return false
}
