package tagsheet

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func lang(l string) string {
	if l == "it" {
		return l
	}
	return "en"
}

// WriteCSV writes tags as CSV. The separator is ";" and there is a BOM: that
// is what Excel needs to open the file in columns, with accents, in an Italian
// locale. The importer reads either separator. The numbers have the decimal
// separator of the language, or Excel would read 1.234 as a thousand.
func WriteCSV(l string, tags []models.Tag) ([]byte, error) {
	l = lang(l)
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	w := csvsafe.NewWriter(&buf)
	w.Comma = ';'
	rec := make([]string, len(columns))
	for i := range columns {
		rec[i] = columns[i].in(l).name
	}
	if err := w.Write(rec); err != nil {
		return nil, err
	}
	for i := range tags {
		for j := range columns {
			switch v := columns[j].write(l, &tags[i]).(type) {
			case float64:
				rec[j] = writeNumber(v, l)
			case string:
				rec[j] = v
			}
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

const sheetTags = "Tag"

// WriteXLSX writes tags as an Excel workbook: the tags on the first sheet, and
// on a second one what every column means and accepts, so the file explains
// itself to whoever fills it in.
//
//nolint:gocyclo // the workbook, sheet by sheet
func WriteXLSX(l string, tags []models.Tag) ([]byte, error) {
	l = lang(l)
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	if err := f.SetSheetName("Sheet1", sheetTags); err != nil {
		return nil, err
	}
	row := make([]interface{}, len(columns))
	for i := range columns {
		row[i] = columns[i].in(l).name
	}
	if err := f.SetSheetRow(sheetTags, "A1", &row); err != nil {
		return nil, err
	}
	for i := range tags {
		for j := range columns {
			row[j] = columns[j].write(l, &tags[i])
		}
		cell, _ := excelize.CoordinatesToCellName(1, i+2)
		if err := f.SetSheetRow(sheetTags, cell, &row); err != nil {
			return nil, err
		}
	}

	bold, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"E7E6E6"}},
	})
	if err != nil {
		return nil, err
	}
	// The cells of a text stay as they are typed: as a number the address
	// 40001.10 becomes 40001.1, another bit of the register.
	asText, err := f.NewStyle(&excelize.Style{NumFmt: 49})
	if err != nil {
		return nil, err
	}
	for i := range columns {
		switch columns[i].kind {
		case text, optText, labels, points:
			col, _ := excelize.ColumnNumberToName(i + 1)
			_ = f.SetColStyle(sheetTags, col, asText)
		}
	}
	last, _ := excelize.CoordinatesToCellName(len(columns), 1)
	_ = f.SetCellStyle(sheetTags, "A1", last, bold)
	_ = f.SetPanes(sheetTags, &excelize.Panes{Freeze: true, XSplit: 1, YSplit: 1, TopLeftCell: "B2", ActivePane: "bottomRight"})
	for i := range columns {
		col, _ := excelize.ColumnNumberToName(i + 1)
		width := 14.0
		if i < 2 {
			width = 28
		}
		_ = f.SetColWidth(sheetTags, col, col, width)
	}

	// The columns with a few values offer them as a drop-down, so the most
	// common mistake cannot be typed in the first place.
	for i := range columns {
		c := &columns[i]
		var list []string
		switch c.kind {
		case dataType:
			list = models.DataTypeNames()
		case boolean:
			list = []string{yesNo(l, true), yesNo(l, false)}
		case choice:
			for _, w := range c.words {
				list = append(list, c.say(l, w.value))
			}
		default:
			continue
		}
		col, _ := excelize.ColumnNumberToName(i + 1)
		dv := excelize.NewDataValidation(true)
		dv.Sqref = fmt.Sprintf("%s2:%s%d", col, col, MaxRows+1)
		if dvErr := dv.SetDropList(list); dvErr == nil {
			_ = f.AddDataValidation(sheetTags, dv)
		}
	}

	name, help := helpSheet(l)
	if _, sheetErr := f.NewSheet(name); sheetErr != nil {
		return nil, sheetErr
	}
	for i, r := range help {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		vals := []interface{}{r[0], r[1]}
		if rowErr := f.SetSheetRow(name, cell, &vals); rowErr != nil {
			return nil, rowErr
		}
	}
	_ = f.SetCellStyle(name, "A1", "B1", bold)
	_ = f.SetColWidth(name, "A", "A", 18)
	_ = f.SetColWidth(name, "B", "B", 110)

	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Example addresses, one for a measurement, a state, a counter and an analog
// input still to convert, as each driver writes them.
var exampleAddresses = map[string][4]string{
	"S7":          {"DB1.DBD0", "M10.0", "DB1.DBD8", "DB1.DBW4"},
	"MODBUS_TCP":  {"40001", "00001", "40003", "40005"},
	"OPC_UA":      {"ns=2;s=Line1.Temperature", "ns=2;s=Line1.MotorRunning", "ns=2;s=Line1.Counter", "ns=2;s=Line1.Pressure"},
	"MQTT":        {"plant/line1/temperature", "plant/line1/motor", "plant/line1/counter", "plant/line1/pressure"},
	"REDIS":       {"line1:temperature", "line1:motor", "line1:counter", "line1:pressure"},
	"BACNET_IP":   {"1001/AI:1", "1001/BI:1", "1001/AV:7", "1001/AI:2"},
	"KNX_IP":      {"1/2/1:9.001", "1/1/1:1.001", "1/3/1:12.001", "1/2/2:7.001"},
	"SNMP":        {"1.3.6.1.2.1.33.1.2.7.0", "1.3.6.1.2.1.2.2.1.8.1", "1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.33.1.2.5.0*0.1"},
	"ETHERNET_IP": {"Oven_Temperature", "Motor_Running", "Program:Main.Counter", "Program:Main.Pressure_Raw"},
	"MBUS":        {"12345678/0", "12345678/9", "12345678/1", "12345678/2"},
	"WMBUS":       {"12345678/0", "12345678/9", "12345678/1", "12345678/2"},
	"IEC_104":     {"1/2001", "1/1001:sp", "1/3001", "1/2002"},
	"DNP3":        {"30/0", "1/0", "20/0", "30/1"},
	"LORAWAN":     {"a84041000181c061/temperature", "a84041000181c061/door", "a84041000181c061/counter", "a84041000181c061/adc"},
}

// Examples returns template rows whose addresses are in the format the
// gateway's driver reads: a template with S7 addresses is no help on a Modbus
// gateway, and a wrong format is only discovered when the driver fails to read.
func Examples(l, driverType string) []models.Tag {
	addr, ok := exampleAddresses[strings.ToUpper(driverType)]
	if !ok {
		addr = exampleAddresses["S7"]
	}
	say := func(it, en string) string {
		if lang(l) == "it" {
			return it
		}
		return en
	}
	tag := func(i int, name, dt, description, unit string, decimals int) models.Tag {
		t := models.NewTag(0, addr[i], name, dt)
		t.Description, t.EuUnit, t.EuDecimals, t.Historize = description, unit, decimals, true
		return t
	}
	oven := tag(0, say("Temperatura_Forno", "Oven_Temperature"), "REAL", say("Temperatura del forno 1", "Temperature of oven 1"), "°C", 1)
	oven.HistorizeDeadband = 0.5
	motor := tag(1, say("Motore_In_Marcia", "Motor_Running"), "BOOL", say("Motore del nastro", "Motor of the conveyor"), "", 0)
	motor.ValueLabels = models.ValueLabels{"0": say("Fermo", "Stopped"), "1": say("In marcia", "Running")}
	pieces := tag(2, say("Pezzi_Prodotti", "Parts_Produced"), "DINT", say("Pezzi da inizio turno", "Parts since the start of the shift"), say("pz", "pcs"), 0)
	pressure := tag(3, say("Pressione_Linea", "Line_Pressure"), "INT", say("Ingresso analogico 0-27648, 0-10 bar", "Analog input 0-27648, 0-10 bar"), "bar", 2)
	pressure.ScalingEnabled, pressure.ScalingRawMax, pressure.ScalingEuMax, pressure.HistorizeDeadband = true, 27648, 10, 0.1
	return []models.Tag{oven, motor, pieces, pressure}
}

// helpSheet is the second sheet: what each column holds.
func helpSheet(l string) (name string, rows [][2]string) {
	if l == "it" {
		name, rows = "Istruzioni", [][2]string{{"Colonna", "Cosa contiene"}}
	} else {
		name, rows = "Instructions", [][2]string{{"Column", "What it holds"}}
	}
	for i := range columns {
		t := columns[i].in(l)
		rows = append(rows, [2]string{t.name, t.help})
	}
	if l == "it" {
		return name, append(rows, [2]string{},
			[2]string{"Colonne che mancano", "Non cambiano i tag esistenti: basta tenere le colonne che servono."},
			[2]string{"Celle vuote", "Una cella vuota svuota ciò che può essere vuoto (unità, descrizione, limiti) e lascia com'è il resto (sì/no, numeri, scelte)."},
			[2]string{"Import", "Prima di salvare vedi un'anteprima: cosa viene creato, cosa aggiornato e gli errori riga per riga. Se c'è anche un solo errore non viene salvato niente."})
	}
	return name, append(rows, [2]string{},
		[2]string{"Missing columns", "They leave existing tags unchanged: keep only the columns you need."},
		[2]string{"Empty cells", "An empty cell empties what can be empty (unit, description, limits) and leaves the rest as it is (yes/no, numbers, choices)."},
		[2]string{"Import", "Before saving you see a preview: what is created, what is updated, and the errors row by row. If there is a single error nothing is saved."})
}

// readXLSX reads the sheet that holds the tags: the one called "Tag"/"Tags" if
// there is one, else the first.
func readXLSX(data []byte) (*table, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("excel: %w", err)
	}
	defer func() { _ = f.Close() }()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("excel: no sheets")
	}
	name := sheets[0]
	for _, s := range sheets {
		if k := strings.ToLower(s); k == "tag" || k == "tags" {
			name = s
			break
		}
	}
	t := &table{}
	if t.rows, err = f.GetRows(name); err != nil {
		return nil, fmt.Errorf("excel: %w", err)
	}
	if t.raw, err = f.GetRows(name, excelize.Options{RawCellValue: true}); err != nil {
		return nil, fmt.Errorf("excel: %w", err)
	}
	// Which cells hold numbers, asked now: the file is closed on return.
	numbers := map[[2]int]bool{}
	for i, r := range t.raw {
		for j, v := range r {
			if _, perr := strconv.ParseFloat(v, 64); perr != nil {
				continue
			}
			cell, _ := excelize.CoordinatesToCellName(j+1, i+1)
			typ, terr := f.GetCellType(name, cell)
			numbers[[2]int{i, j}] = terr == nil && (typ == excelize.CellTypeUnset || typ == excelize.CellTypeNumber || typ == excelize.CellTypeFormula)
		}
	}
	t.isNumber = func(line, col int) bool { return numbers[[2]int{line, col}] }
	return t, nil
}
