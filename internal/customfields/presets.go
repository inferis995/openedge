package customfields

import (
	"context"
	"encoding/json"
	"errors"
)

// Preset is a starting set of fields for a kind of plant. An administrator
// adds one with a click (nothing is installed by itself); every field it
// makes is an ordinary field, to rename, change or delete.
type Preset struct {
	Key         string       `json:"key"`
	Name        Name         `json:"name"`
	Description Name         `json:"description"`
	Fields      []Definition `json:"fields"`
}

func f64(v float64) *float64 { return &v }
func intp(v int) *int        { return &v }

var allergens = []Option{
	{Value: "glutine", Label: "Glutine", LabelEn: "Gluten"}, {Value: "crostacei", Label: "Crostacei", LabelEn: "Crustaceans"},
	{Value: "uova", Label: "Uova", LabelEn: "Eggs"}, {Value: "pesce", Label: "Pesce", LabelEn: "Fish"},
	{Value: "arachidi", Label: "Arachidi", LabelEn: "Peanuts"}, {Value: "soia", Label: "Soia", LabelEn: "Soy"},
	{Value: "latte", Label: "Latte", LabelEn: "Milk"}, {Value: "frutta_a_guscio", Label: "Frutta a guscio", LabelEn: "Tree nuts"},
	{Value: "sedano", Label: "Sedano", LabelEn: "Celery"}, {Value: "senape", Label: "Senape", LabelEn: "Mustard"},
	{Value: "sesamo", Label: "Sesamo", LabelEn: "Sesame"}, {Value: "solfiti", Label: "Anidride solforosa e solfiti", LabelEn: "Sulphites"},
	{Value: "lupini", Label: "Lupini", LabelEn: "Lupin"}, {Value: "molluschi", Label: "Molluschi", LabelEn: "Molluscs"},
}

var closedOrder = []string{"completed", "closed"}

// Presets are the starting sets, in the order they are offered.
var Presets = []Preset{
	{Key: "general", Name: Name{"Generale", "General"},
		Description: Name{"Commessa, cliente e priorità sugli ordini; cliente sull'articolo.", "Job, customer and priority on orders; customer on the article."},
		Fields: []Definition{
			{Entity: ProductionOrder, Key: "commessa", Label: "Commessa", LabelEn: "Job number", Type: TypeText, Section: "Cliente",
				Help: "Il numero di commessa del cliente o interno.", HelpEn: "The customer's or the internal job number.", Max: f64(40)},
			{Entity: ProductionOrder, Key: "cliente", Label: "Cliente", LabelEn: "Customer", Type: TypeText, Section: "Cliente"},
			{Entity: ProductionOrder, Key: "priorita", Label: "Priorità", LabelEn: "Priority", Type: TypeChoice, Section: "Pianificazione",
				Default: json.RawMessage(`"media"`), Options: []Option{
					{Value: "alta", Label: "Alta", LabelEn: "High", Color: "#dc2626"},
					{Value: "media", Label: "Media", LabelEn: "Medium", Color: "#f59e0b"},
					{Value: "bassa", Label: "Bassa", LabelEn: "Low", Color: "#16a34a"}}},
			{Entity: Article, Key: "cliente", Label: "Cliente", LabelEn: "Customer", Type: TypeText},
		}},
	{Key: "food", Name: Name{"Alimentare", "Food and beverage"},
		Description: Name{"Scadenza, allergeni (i 14 del Reg. UE 1169/2011) e conservazione sui lotti; shelf life sull'articolo.",
			"Expiry, allergens (the 14 of EU Reg. 1169/2011) and storage on lots; shelf life on the article."},
		Fields: []Definition{
			{Entity: Lot, Key: "data_scadenza", Label: "Data di scadenza", LabelEn: "Expiry date", Type: TypeDate, Required: true, Section: "Sicurezza alimentare",
				Help: "Da consumarsi entro / preferibilmente entro.", HelpEn: "Use by / best before."},
			{Entity: Lot, Key: "allergeni", Label: "Allergeni", LabelEn: "Allergens", Type: TypeMultiChoice, Section: "Sicurezza alimentare", Options: allergens},
			{Entity: Lot, Key: "temperatura_conservazione", Label: "Temperatura di conservazione", LabelEn: "Storage temperature", Type: TypeNumber,
				Unit: "°C", Decimals: intp(1), Min: f64(-40), Max: f64(60), Section: "Sicurezza alimentare"},
			{Entity: Article, Key: "shelf_life_giorni", Label: "Shelf life", LabelEn: "Shelf life", Type: TypeInteger, Min: f64(0),
				Help: "Giorni dalla produzione alla scadenza.", HelpEn: "Days from production to expiry."},
		}},
	{Key: "automotive", Name: Name{"Automotive", "Automotive"},
		Description: Name{"Codice articolo del cliente, livello PPAP e revisione del disegno.", "Customer part number, PPAP level and drawing revision."},
		Fields: []Definition{
			{Entity: Article, Key: "codice_cliente", Label: "Codice articolo cliente", LabelEn: "Customer part number", Type: TypeText, Max: f64(40)},
			{Entity: Article, Key: "revisione_disegno", Label: "Revisione disegno", LabelEn: "Drawing revision", Type: TypeText, Max: f64(10)},
			{Entity: ProductionOrder, Key: "codice_cliente", Label: "Codice articolo cliente", LabelEn: "Customer part number", Type: TypeText, Section: "Cliente",
				LockedStates: closedOrder},
			{Entity: ProductionOrder, Key: "livello_ppap", Label: "Livello PPAP", LabelEn: "PPAP level", Type: TypeChoice, Section: "Qualità",
				Help:    "Production Part Approval Process (AIAG): livello di sottomissione richiesto dal cliente.",
				HelpEn:  "Production Part Approval Process (AIAG): the submission level the customer asks for.",
				Default: json.RawMessage(`"3"`), Options: []Option{
					{Value: "1", Label: "Livello 1", LabelEn: "Level 1"}, {Value: "2", Label: "Livello 2", LabelEn: "Level 2"},
					{Value: "3", Label: "Livello 3", LabelEn: "Level 3"}, {Value: "4", Label: "Livello 4", LabelEn: "Level 4"},
					{Value: "5", Label: "Livello 5", LabelEn: "Level 5"}}},
		}},
	{Key: "plastics", Name: Name{"Stampaggio plastica", "Plastics molding"},
		Description: Name{"Stampo, cavità, materiale e colore sugli ordini; forza di chiusura della pressa.", "Mold, cavities, material and color on orders; the press's clamping force."},
		Fields: []Definition{
			{Entity: ProductionOrder, Key: "stampo", Label: "Stampo", LabelEn: "Mold", Type: TypeText, Required: true, Section: "Attrezzaggio",
				LockedStates: []string{"running", "paused", "completed", "closed"}},
			{Entity: ProductionOrder, Key: "cavita", Label: "Cavità", LabelEn: "Cavities", Type: TypeInteger, Min: f64(1), Max: f64(256), Section: "Attrezzaggio",
				Default: json.RawMessage(`1`)},
			{Entity: ProductionOrder, Key: "materiale", Label: "Materiale", LabelEn: "Material", Type: TypeText, Section: "Attrezzaggio",
				Help: "Es. PP, ABS, PA6 GF30.", HelpEn: "E.g. PP, ABS, PA6 GF30."},
			{Entity: ProductionOrder, Key: "colore", Label: "Colore", LabelEn: "Color", Type: TypeChoice, Section: "Attrezzaggio", Options: []Option{
				{Value: "naturale", Label: "Naturale", LabelEn: "Natural", Color: "#e7e5e4"},
				{Value: "nero", Label: "Nero", LabelEn: "Black", Color: "#1c1917"},
				{Value: "bianco", Label: "Bianco", LabelEn: "White", Color: "#f8fafc"},
				{Value: "rosso", Label: "Rosso", LabelEn: "Red", Color: "#dc2626"},
				{Value: "blu", Label: "Blu", LabelEn: "Blue", Color: "#2563eb"}}},
			{Entity: Machine, Key: "forza_chiusura", Label: "Forza di chiusura", LabelEn: "Clamping force", Type: TypeNumber, Unit: "t", Decimals: intp(0), Min: f64(0)},
		}},
	{Key: "pharma", Name: Name{"Farmaceutico", "Pharmaceutical"},
		Description: Name{"Riferimento al batch record (bloccato a ordine completato), scadenza e data di riesame dei lotti.",
			"Batch record reference (locked once the order is completed), expiry and retest date of lots."},
		Fields: []Definition{
			{Entity: ProductionOrder, Key: "batch_record", Label: "Riferimento batch record", LabelEn: "Batch record reference", Type: TypeText,
				Required: true, Section: "GMP", LockedStates: closedOrder,
				Help: "Il codice del batch record (EU GMP cap. 4) di questo ordine.", HelpEn: "The code of this order's batch record (EU GMP chapter 4)."},
			{Entity: Lot, Key: "data_scadenza", Label: "Data di scadenza", LabelEn: "Expiry date", Type: TypeDate, Required: true, Section: "GMP"},
			{Entity: Lot, Key: "data_riesame", Label: "Data di riesame", LabelEn: "Retest date", Type: TypeDate, Section: "GMP"},
		}},
}

// PresetByKey finds a preset.
func PresetByKey(key string) *Preset {
	for i := range Presets {
		if Presets[i].Key == key {
			return &Presets[i]
		}
	}
	return nil
}

// PresetResult says what adding a preset did.
type PresetResult struct {
	Created []Definition `json:"created"`
	// Skipped are the keys an entity has already (a field, or a deleted
	// one to restore): never overwritten.
	Skipped []string `json:"skipped"`
}

// ApplyPreset adds a preset's fields that the organization does not have.
// Fields of entities whose module is off are added too: they show when the
// module is switched on.
func (s *Service) ApplyPreset(ctx context.Context, org int, key, by string) (*PresetResult, error) {
	p := PresetByKey(key)
	if p == nil {
		return nil, ErrNotFound
	}
	res := &PresetResult{Created: []Definition{}, Skipped: []string{}}
	for i := range p.Fields {
		f := &p.Fields[i]
		d := *f
		d.Options = append([]Option(nil), f.Options...)
		d.LockedStates = append([]string(nil), f.LockedStates...)
		out, err := s.Create(ctx, org, &d, by)
		var conflict *ConflictError
		if errors.As(err, &conflict) {
			res.Skipped = append(res.Skipped, d.Entity+"."+d.Key)
			continue
		}
		if err != nil {
			return res, err
		}
		res.Created = append(res.Created, *out)
	}
	return res, nil
}
