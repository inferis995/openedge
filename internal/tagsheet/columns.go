package tagsheet

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

// Field is a column of the sheet: the name its value has in the API and in the
// tags table.
type Field string

// The columns a sheet cannot do without, and the one that tells apart the tags
// that share an address.
const (
	FAlias    Field = "alias"
	FAddress  Field = "code"
	FDataType Field = "data_type"
	FJSONPath Field = "json_path"
)

// column is one column of the sheet.
type column struct {
	field Field
	it    title
	en    title
	names []string // other titles people give it
	kind  kind
	// at is the field of a tag, a pointer to what kind says.
	at func(*models.Tag) interface{}
	// words are the values of a choice, and the name of the empty value.
	words []word
	// empty: a choice can also be none, and an empty cell says so.
	empty bool
	// factor from the sheet's number to the field's (1 when 0).
	factor float64
}

// title is a column's name and what it holds, in one language.
type title struct{ name, help string }

// word is a value of a column that takes one of a few, as the sheet says it.
type word struct{ value, it, en string }

// kind is how a cell is read and written.
type kind int

const (
	text     kind = iota // *string: an empty cell empties it
	optText              // **string
	boolean              // *bool
	number               // *float64: an empty cell leaves it
	integer              // *int
	optFloat             // **float64: an empty cell empties it
	optInt               // **int
	choice               // *string, one of words
	labels               // *models.ValueLabels
	points               // *models.ScalingTable
	dataType             // *string, a models.DataType
)

// numeric says whether a column's cells are numbers.
func (k kind) numeric() bool {
	return k == number || k == integer || k == optFloat || k == optInt
}

// columns is every column, in the order a sheet is written in. The name, the
// address and the type are the only ones a sheet must have.
var columns = []column{
	{field: FAlias, names: []string{"tag", "tagname", "nome tag", "variabile", "symbol", "simbolo"},
		at: func(t *models.Tag) interface{} { return &t.Alias },
		it: title{"Nome", "Obbligatorio. Nome del tag come lo vedranno operatori e sinottici (max 100 caratteri), diverso da quello degli altri tag del gateway."},
		en: title{"Name", "Required. The tag's name as operators and synoptics will see it (max 100 characters), different from the gateway's other tags."}},
	{field: FAddress, names: []string{"codice", "indirizzo plc", "plc address", "register", "registro", "nodeid", "node id", "topic"},
		at: func(t *models.Tag) interface{} { return &t.Code },
		it: title{"Indirizzo", "Obbligatorio. Indirizzo nel dispositivo, nel formato del driver: S7 «DB1.DBD0», «M10.0»; Modbus «40001» (holding), «30001» (input), «00001» (coil), «40001.3» (bit di un registro); OPC UA «ns=2;s=…»; MQTT il topic; il modello scaricato dal gateway ha esempi per il suo driver. Un tag con lo stesso indirizzo sul gateway viene aggiornato, non duplicato."},
		en: title{"Address", "Required. Address in the device, as its driver writes it: S7 “DB1.DBD0”, “M10.0”; Modbus “40001” (holding), “30001” (input), “00001” (coil), “40001.3” (a bit of a register); OPC UA “ns=2;s=…”; MQTT the topic; the template downloaded from the gateway has examples for its driver. A tag with the same address on the gateway is updated, not duplicated."}},
	{field: FDataType, names: []string{"datatype", "tipo dato", "tipo di dato"}, kind: dataType,
		at: func(t *models.Tag) interface{} { return &t.DataType },
		it: title{"Tipo", "Obbligatorio. Come il dispositivo tiene il valore: BOOL, INT, UINT, DINT, UDINT, LINT, ULINT, REAL, LREAL, STRING (o un altro nome dello stesso tipo: WORD, FLOAT, INT32…)."},
		en: title{"Type", "Required. How the device holds the value: BOOL, INT, UINT, DINT, UDINT, LINT, ULINT, REAL, LREAL, STRING (or another name of the same type: WORD, FLOAT, INT32…)."}},
	{field: "description", names: []string{"commento", "comment", "note"},
		at: func(t *models.Tag) interface{} { return &t.Description },
		it: title{"Descrizione", "Che cosa misura il punto, per le persone: «Temperatura di ritorno, caldaia 2»."},
		en: title{"Description", "What the point is, for people: “Return temperature, boiler 2”."}},
	{field: "enabled", names: []string{"abilitato"}, kind: boolean,
		at: func(t *models.Tag) interface{} { return &t.Enabled },
		it: title{"Attivo", "sì / no. Un tag non attivo non viene letto, e tiene configurazione e storico."},
		en: title{"Enabled", "yes / no. A tag that is off is not read, and keeps its configuration and its history."}},
	{field: "eu_unit", names: []string{"unita di misura", "um", "u.m.", "eu unit"},
		at: func(t *models.Tag) interface{} { return &t.EuUnit },
		it: title{"Unità", "Unità di misura mostrata accanto al valore (°C, bar, pz/h…)."},
		en: title{"Unit", "Unit shown next to the value (°C, bar, parts/h…)."}},
	{field: "eu_decimals", names: []string{"eu decimals"}, kind: integer,
		at: func(t *models.Tag) interface{} { return &t.EuDecimals },
		it: title{"Decimali", "Cifre decimali mostrate (0–10)."},
		en: title{"Decimals", "Decimal places shown (0–10)."}},

	{field: "scan_rate_ms", names: []string{"scan rate", "scansione"}, kind: optInt,
		at: func(t *models.Tag) interface{} { return &t.ScanRateMs },
		it: title{"Lettura ogni (ms)", "Ogni quanto leggere il tag, in millisecondi. Vuoto = come il gateway."},
		en: title{"Read every (ms)", "How often the tag is read, in milliseconds. Empty = as its gateway."}},
	{field: "stale_after_s", names: []string{"stale after"}, kind: optInt,
		at: func(t *models.Tag) interface{} { return &t.StaleAfterS },
		it: title{"Fermo dopo (s)", "Per quanti secondi la fonte può tacere prima che il valore non sia più buono. Vuoto = come il gateway."},
		en: title{"Stale after (s)", "How many seconds the source may be silent before the value stops being good. Empty = as its gateway."}},
	{field: "publish_deadband", names: []string{"banda morta lettura"}, kind: number,
		at: func(t *models.Tag) interface{} { return &t.PublishDeadband },
		it: title{"Banda morta valore", "Variazione minima per aggiornare il valore attuale (0 = ogni variazione)."},
		en: title{"Value deadband", "Smallest change that updates the current value (0 = every change)."}},

	{field: "historize", names: []string{"storico", "history", "storicizzazione"}, kind: boolean,
		at: func(t *models.Tag) interface{} { return &t.Historize },
		it: title{"Storicizza", "sì / no. Salva i valori nello storico."},
		en: title{"Historize", "yes / no. Store the values in the history."}},
	{field: "historize_deadband", names: []string{"deadband", "banda"}, kind: number,
		at: func(t *models.Tag) interface{} { return &t.HistorizeDeadband },
		it: title{"Banda morta", "Variazione minima per salvare un nuovo valore (0 = ogni variazione)."},
		en: title{"Deadband", "Smallest change before a new value is stored (0 = every change)."}},
	{field: "historize_mode", names: []string{"mode", "modo", "storage mode"}, kind: choice,
		at:    func(t *models.Tag) interface{} { return &t.HistorizeMode },
		words: []word{{models.HistorizeOnChange, "variazione", "change"}, {models.HistorizeAll, "tutte", "all"}, {models.HistorizeInterval, "intervallo", "interval"}},
		it:    title{"Cosa salvare", "variazione (ogni variazione, oltre la banda morta), tutte (ogni lettura che arriva, anche uguale), intervallo (una lettura per ogni intervallo minimo)."},
		en:    title{"What to store", "change (every change, beyond the deadband), all (every reading that arrives, equal ones included), interval (one reading for every shortest interval)."}},
	{field: "historize_min_interval_ms", names: []string{"intervallo minimo", "shortest interval"}, kind: integer, factor: 1000,
		at: func(t *models.Tag) interface{} { return &t.HistorizeMinIntervalMs },
		it: title{"Intervallo minimo (s)", "Tempo minimo fra due valori salvati, in secondi (0 = nessun limite). Con «intervallo» è ogni quanto si salva."},
		en: title{"Shortest interval (s)", "Shortest time between two stored values, in seconds (0 = no limit). With “interval” it is how often one is stored."}},
	{field: "historize_max_interval_s", names: []string{"intervallo massimo", "longest interval"}, kind: optInt,
		at:    func(t *models.Tag) interface{} { return &t.HistorizeMaxIntervalS },
		words: []word{{"", "predefinito", "default"}},
		it:    title{"Intervallo massimo (s)", "Dopo questo tempo la lettura successiva si salva anche se non è cambiata: conferma che il dato arriva ancora. 0 = mai; «predefinito» o vuoto = quello delle impostazioni."},
		en:    title{"Longest interval (s)", "After this time the next reading is stored even when it did not change: it confirms that data still arrives. 0 = never; “default” or empty = the one in the settings."}},
	{field: "trend_line", names: []string{"linea", "line"}, kind: choice,
		at:    func(t *models.Tag) interface{} { return &t.TrendLine },
		words: []word{{models.TrendLineAuto, "automatica", "auto"}, {models.TrendLineLinear, "lineare", "linear"}, {models.TrendLineStep, "a gradini", "step"}},
		it:    title{"Linea nel trend", "automatica, lineare (il valore scorre fra due letture, come una temperatura) o a gradini (resta fermo fino alla lettura dopo, come un setpoint)."},
		en:    title{"Trend line", "auto, linear (the value moves between two readings, like a temperature) or step (it stays until the next reading, like a setpoint)."}},

	{field: "scaling_enabled", names: []string{"scala"}, kind: boolean,
		at: func(t *models.Tag) interface{} { return &t.ScalingEnabled },
		it: title{"Scalatura", "sì / no. Converte il valore grezzo del dispositivo in unità ingegneristiche."},
		en: title{"Scaling", "yes / no. Converts the device's raw value to engineering units."}},
	{field: "scaling_mode", names: []string{"tipo scalatura", "curva"}, kind: choice,
		at:    func(t *models.Tag) interface{} { return &t.ScalingMode },
		words: []word{{string(scaling.Linear), "lineare", "linear"}, {string(scaling.SquareRoot), "radice", "square root"}, {string(scaling.Table), "tabella", "table"}},
		it:    title{"Conversione", "lineare (retta fra i quattro limiti), radice (portata misurata come differenza di pressione) o tabella (i punti della colonna «Tabella»)."},
		en:    title{"Conversion", "linear (a straight line between the four limits), square root (a flow measured as a pressure difference) or table (the points in the “Table” column)."}},
	{field: "scaling_raw_min", names: []string{"raw_min"}, kind: number,
		at: func(t *models.Tag) interface{} { return &t.ScalingRawMin },
		it: title{"Grezzo min", "Inizio dell'intervallo del valore grezzo (es. 0)."},
		en: title{"Raw min", "Start of the raw value's range (e.g. 0)."}},
	{field: "scaling_raw_max", names: []string{"raw_max"}, kind: number,
		at: func(t *models.Tag) interface{} { return &t.ScalingRawMax },
		it: title{"Grezzo max", "Fine dell'intervallo del valore grezzo (es. 27648 per un ingresso analogico S7). Diverso dal minimo."},
		en: title{"Raw max", "End of the raw value's range (e.g. 27648 for an S7 analog input). Different from the minimum."}},
	{field: "scaling_eu_min", names: []string{"eu_min"}, kind: number,
		at: func(t *models.Tag) interface{} { return &t.ScalingEuMin },
		it: title{"Min EU", "Il valore in unità ingegneristiche che corrisponde al grezzo minimo (es. 0 bar)."},
		en: title{"EU min", "The value in engineering units at the raw minimum (e.g. 0 bar)."}},
	{field: "scaling_eu_max", names: []string{"eu_max"}, kind: number,
		at: func(t *models.Tag) interface{} { return &t.ScalingEuMax },
		it: title{"Max EU", "Il valore in unità ingegneristiche che corrisponde al grezzo massimo (es. 10 bar)."},
		en: title{"EU max", "The value in engineering units at the raw maximum (e.g. 10 bar)."}},
	{field: "scaling_clamp", names: []string{"clamp", "limita al range"}, kind: boolean,
		at: func(t *models.Tag) interface{} { return &t.ScalingClamp },
		it: title{"Limita", "sì / no. Tiene il valore convertito dentro l'intervallo."},
		en: title{"Clamp", "yes / no. Keeps the converted value inside the range."}},
	{field: "scaling_cutoff", names: []string{"cutoff"}, kind: number,
		at: func(t *models.Tag) interface{} { return &t.ScalingCutoff },
		it: title{"Taglio (%)", "Sotto questa percentuale dell'intervallo il valore è l'inizio dell'intervallo: una portata ferma che oscilla vicino a zero."},
		en: title{"Cut-off (%)", "Below this percentage of the range the value is the start of the range: a flow at rest that flickers near zero."}},
	{field: "scaling_table", names: []string{"punti", "points"}, kind: points,
		at: func(t *models.Tag) interface{} { return &t.ScalingTable },
		it: title{"Tabella", "I punti della conversione «tabella», grezzo=valore separati da punto e virgola: «0=0; 50=120; 100=300»."},
		en: title{"Table", "The points of the “table” conversion, raw=value separated by semicolons: “0=0; 50=120; 100=300”."}},
	{field: "raw_fault_low", kind: optFloat,
		at: func(t *models.Tag) interface{} { return &t.RawFaultLow },
		it: title{"Guasto sotto (grezzo)", "Sotto questo valore grezzo il sensore è guasto e il valore è cattivo (es. 3,6 mA)."},
		en: title{"Fault below (raw)", "Below this raw value the sensor has failed and the value is bad (e.g. 3.6 mA)."}},
	{field: "raw_fault_high", kind: optFloat,
		at: func(t *models.Tag) interface{} { return &t.RawFaultHigh },
		it: title{"Guasto sopra (grezzo)", "Sopra questo valore grezzo il sensore è guasto e il valore è cattivo (es. 21 mA)."},
		en: title{"Fault above (raw)", "Above this raw value the sensor has failed and the value is bad (e.g. 21 mA)."}},
	{field: "filter_s", names: []string{"filter", "filtro"}, kind: number,
		at: func(t *models.Tag) interface{} { return &t.FilterS },
		it: title{"Filtro (s)", "Costante di tempo con cui si smussa una lettura rumorosa (0 = nessun filtro)."},
		en: title{"Filter (s)", "Time constant that smooths a noisy reading (0 = no filter)."}},
	{field: "invert", names: []string{"inverti bool", "invert bool"}, kind: boolean,
		at: func(t *models.Tag) interface{} { return &t.Invert },
		it: title{"Inverti", "sì / no. Solo per BOOL: legge 1 come 0 e viceversa."},
		en: title{"Invert", "yes / no. BOOL only: reads 1 as 0 and the other way round."}},
	{field: "value_labels", names: []string{"labels", "etichette", "states"}, kind: labels,
		at: func(t *models.Tag) interface{} { return &t.ValueLabels },
		it: title{"Stati", "Un testo per ogni valore: «0=Fermo; 1=In marcia»."},
		en: title{"States", "A text for each value: “0=Stopped; 1=Running”."}},

	{field: "write_access", names: []string{"write access", "scrivibile"}, kind: choice,
		at:    func(t *models.Tag) interface{} { return &t.WriteAccess },
		words: []word{{models.WriteAccessNone, "nessuno", "nobody"}, {models.WriteAccessOperate, "operatori", "operators"}, {models.WriteAccessAdmin, "amministratori", "administrators"}},
		it:    title{"Chi può scrivere", "nessuno (sola lettura), operatori (chi può scrivere i tag) o amministratori."},
		en:    title{"Who may write", "nobody (read only), operators (whoever may write tags) or administrators."}},
	{field: "write_min", kind: optFloat,
		at: func(t *models.Tag) interface{} { return &t.WriteMin },
		it: title{"Scrittura min", "Il valore più basso che si può scrivere, in unità ingegneristiche. Vuoto = nessun limite."},
		en: title{"Write min", "The lowest value that may be written, in engineering units. Empty = no limit."}},
	{field: "write_max", kind: optFloat,
		at: func(t *models.Tag) interface{} { return &t.WriteMax },
		it: title{"Scrittura max", "Il valore più alto che si può scrivere, in unità ingegneristiche. Vuoto = nessun limite."},
		en: title{"Write max", "The highest value that may be written, in engineering units. Empty = no limit."}},

	{field: "byte_order", names: []string{"word order", "ordine parole"}, kind: choice, empty: true,
		at:    func(t *models.Tag) interface{} { return &t.ByteOrder },
		words: []word{{"ABCD", "ABCD", "ABCD"}, {"CDAB", "CDAB", "CDAB"}, {"BADC", "BADC", "BADC"}, {"DCBA", "DCBA", "DCBA"}},
		it:    title{"Ordine dei byte", "Solo Modbus, per i valori di più registri: ABCD, CDAB, BADC o DCBA. Vuoto = come il gateway."},
		en:    title{"Byte order", "Modbus only, for values of more than one register: ABCD, CDAB, BADC or DCBA. Empty = as its gateway."}},
	{field: FJSONPath, names: []string{"json"}, kind: optText,
		at: func(t *models.Tag) interface{} { return &t.JsonPath },
		it: title{"Percorso JSON", "Solo MQTT: campo da leggere se il messaggio è JSON (es. data.temp)."},
		en: title{"JSON path", "MQTT only: field to read when the message is JSON (e.g. data.temp)."}},
}

// Columns is every column, in the order a sheet is written in.
func Columns() []Field {
	out := make([]Field, len(columns))
	for i := range columns {
		out[i] = columns[i].field
	}
	return out
}

func (c *column) in(lang string) title {
	if lang == "it" {
		return c.it
	}
	return c.en
}

// say is how the sheet writes one of a column's words.
func (c *column) say(lang, value string) string {
	for _, w := range c.words {
		if w.value != value {
			continue
		}
		if lang == "it" {
			return w.it
		}
		return w.en
	}
	return value
}

// read puts a cell in a tag. code says what is wrong with it; set is false for
// an empty cell that says nothing.
//
//nolint:gocyclo // one kind of column after the other
func (c *column) read(cell, lang string, t *models.Tag) (set bool, code string) {
	at := c.at(t)
	if c.kind == text || c.kind == optText {
		switch p := at.(type) {
		case *string:
			*p = cell
		case **string:
			*p = nil
			if cell != "" {
				*p = &cell
			}
		}
		return true, ""
	}
	for _, w := range c.words {
		if k := key(cell); k != "" && (k == key(w.value) || k == key(w.it) || k == key(w.en)) {
			if c.kind == choice {
				*at.(*string) = w.value
				return true, ""
			}
			cell = "" // the name of the empty value
		}
	}
	if cell == "" {
		switch p := at.(type) {
		case **float64:
			*p = nil
		case **int:
			*p = nil
		case *models.ValueLabels:
			*p = nil
		case *models.ScalingTable:
			*p = nil
		case *string:
			if !c.empty {
				return false, ""
			}
			*p = ""
		default:
			return false, ""
		}
		return true, ""
	}
	switch p := at.(type) {
	case *bool:
		b, ok := ParseBool(cell)
		if !ok {
			return false, CodeBadBool
		}
		*p = b
	case *models.ValueLabels:
		l, ok := readLabels(cell)
		if !ok {
			return false, CodeBadPairs
		}
		*p = l
	case *models.ScalingTable:
		l, ok := readPoints(cell, lang)
		if !ok {
			return false, CodeBadPairs
		}
		*p = l
	case *string:
		dt, ok := models.ParseDataType(cell)
		if c.kind != dataType || !ok {
			return false, CodeBadChoice
		}
		*p = dt.Name
	default:
		if code := c.readNumber(cell, lang, at); code != "" {
			return false, code
		}
	}
	return true, ""
}

// readNumber puts a number in a tag, one of the four numeric kinds.
func (c *column) readNumber(cell, lang string, at interface{}) (code string) {
	n, code := parseNumber(cell, lang)
	if code != "" {
		return code
	}
	if c.factor != 0 {
		n *= c.factor
	}
	whole := math.Round(n)
	if (c.kind == integer || c.kind == optInt) && (math.Abs(whole) > math.MaxInt32 || (c.factor == 0 && whole != n)) {
		return CodeBadNumber
	}
	i := int(whole)
	switch p := at.(type) {
	case *float64:
		*p = n
	case **float64:
		*p = &n
	case *int:
		*p = i
	case **int:
		*p = &i
	}
	return ""
}

// write is a tag's cell: a float64 for a number, a string for the rest.
func (c *column) write(lang string, t *models.Tag) interface{} {
	scaled := func(n float64) interface{} {
		if c.factor != 0 {
			n /= c.factor
		}
		return n
	}
	switch p := c.at(t).(type) {
	case *string:
		if c.kind == choice {
			return c.say(lang, *p)
		}
		return *p
	case **string:
		if *p != nil {
			return **p
		}
	case *bool:
		return yesNo(lang, *p)
	case *float64:
		return scaled(*p)
	case *int:
		return scaled(float64(*p))
	case **float64:
		if *p != nil {
			return scaled(**p)
		}
		return c.say(lang, "")
	case **int:
		if *p != nil {
			return scaled(float64(**p))
		}
		return c.say(lang, "")
	case *models.ValueLabels:
		return writeLabels(*p)
	case *models.ScalingTable:
		return writePoints(*p, lang)
	}
	return ""
}

// pairs splits "a=b; c=d".
func pairs(cell string) ([][2]string, bool) {
	var out [][2]string
	for _, part := range strings.FieldsFunc(cell, func(r rune) bool { return r == ';' || r == '\n' }) {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, false
		}
		out = append(out, [2]string{strings.TrimSpace(k), strings.TrimSpace(v)})
	}
	return out, len(out) > 0
}

func readLabels(cell string) (models.ValueLabels, bool) {
	list, ok := pairs(cell)
	out := models.ValueLabels{}
	for _, p := range list {
		if _, twice := out[p[0]]; twice || p[1] == "" {
			return nil, false
		}
		out[p[0]] = p[1]
	}
	return out, ok && out.Validate() == nil
}

func writeLabels(l models.ValueLabels) string {
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		x, _ := strconv.ParseFloat(a, 64)
		y, _ := strconv.ParseFloat(b, 64)
		if x != y {
			return int(math.Copysign(1, x-y))
		}
		return strings.Compare(a, b)
	})
	for i, k := range keys {
		keys[i] = k + "=" + strings.NewReplacer(";", ",", "\n", " ").Replace(l[k])
	}
	return strings.Join(keys, "; ")
}

func readPoints(cell, lang string) (models.ScalingTable, bool) {
	list, ok := pairs(cell)
	var out models.ScalingTable
	for _, p := range list {
		raw, c1 := parseNumber(p[0], lang)
		eu, c2 := parseNumber(p[1], lang)
		if c1 != "" || c2 != "" {
			return nil, false
		}
		out = append(out, models.ScalingPoint{Raw: raw, Eu: eu})
	}
	return out, ok
}

func writePoints(table models.ScalingTable, lang string) string {
	out := make([]string, len(table))
	for i, p := range table {
		out[i] = writeNumber(p.Raw, lang) + "=" + writeNumber(p.Eu, lang)
	}
	return strings.Join(out, "; ")
}

func yesNo(lang string, b bool) string {
	switch {
	case lang == "it" && b:
		return "sì"
	case b:
		return "yes"
	default:
		return "no"
	}
}

// ParseBool reads a yes/no cell as people fill them in.
func ParseBool(v string) (value, ok bool) {
	switch key(v) {
	case "1", "true", "yes", "y", "si", "s", "x", "on", "vero":
		return true, true
	case "0", "false", "no", "n", "off", "falso":
		return false, true
	}
	return false, false
}
