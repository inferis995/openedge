package tagsheet

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

func codes(s *Sheet) []string {
	var out []string
	for _, p := range s.Problems {
		out = append(out, p.Code+":"+string(p.Field))
	}
	return out
}

func TestAnItalianExcelCSVImports(t *testing.T) {
	// What Excel in an Italian locale saves: BOM, semicolons, decimal commas,
	// accented header, "sì".
	csv := "\xef\xbb\xbfNome;Indirizzo;Tipo;Storicizza;Banda morta;Unità\n" +
		"Temperatura;DB1.DBD0;real;sì;0,5;°C\n" +
		"\n" +
		"Motore;M10.0;BOOL;no;;\n"
	s := Parse([]byte(csv))
	if s.Blocking() {
		t.Fatalf("problems: %v", codes(s))
	}
	if len(s.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(s.Rows))
	}
	r := s.Rows[0]
	if g := r.Tag; g.Alias != "Temperatura" || g.Code != "DB1.DBD0" || g.DataType != "REAL" || !g.Historize || g.HistorizeDeadband != 0.5 || g.EuUnit != "°C" {
		t.Errorf("row 1 = %+v", g)
	}
	if s.Rows[1].Line != 4 {
		t.Errorf("the second tag is on spreadsheet line %d, want 4 (blank line counted)", s.Rows[1].Line)
	}
	// An empty number is "not given", not zero; an empty unit is no unit.
	if set := s.Rows[1].Set; set["historize_deadband"] || !set["eu_unit"] {
		t.Errorf("the empty cells of row 2: %v", set)
	}
}

func TestAnEnglishCommaCSVWithATitleRowImports(t *testing.T) {
	csv := "Signal list line 1,,\n,,\ntag,Address,Data Type,Scaling,Raw min,Raw max,EU min,EU max\n" +
		"Pressure,40001,INT,yes,0,27648,0,10\n"
	s := Parse([]byte(csv))
	if s.Blocking() {
		t.Fatalf("problems: %v", codes(s))
	}
	r := s.Rows[0]
	if r.Line != 4 || !r.Tag.ScalingEnabled || r.Tag.ScalingRawMax != 27648 || r.Tag.ScalingEuMax != 10 {
		t.Errorf("row = %+v", r)
	}
	if s.Present["historize"] {
		t.Error("a column that is not in the sheet is reported as present")
	}
}

func TestEveryProblemIsReportedOnItsRow(t *testing.T) {
	csv := "Name;Address;Type;Deadband;Decimals;Historize;Table;States;What to store;Byte order\n" +
		";DB1.DBD0;REAL;;;;;;;cdab\n" + // line 2: no name
		"A;;BYTES;;;;;;;\n" + // line 3: no address, bad type
		"B;DB1.DBD4;REAL;-1;1.5;maybe;;;;AACC\n" + // line 4: decimals, bad bool
		"C;DB1.DBD4;REAL;abc;;;0=0 5;1;sometimes;\n" // line 5: duplicate address, bad number, pairs, choice
	s := Parse([]byte(csv))
	want := map[int][]string{
		2: {"required:alias"},
		3: {"required:code", "bad_choice:data_type"},
		4: {"bad_number:eu_decimals", "bad_bool:historize", "bad_choice:byte_order"},
		5: {"bad_number:historize_deadband", "duplicate_address:code", "bad_pairs:scaling_table", "bad_pairs:value_labels", "bad_choice:historize_mode"},
	}
	for line, w := range want {
		var got []string
		for _, p := range s.RowProblems(line) {
			got = append(got, p.Code+":"+string(p.Field))
		}
		if !sameSet(got, w) {
			t.Errorf("line %d: problems %v, want %v", line, got, w)
		}
	}
	if !s.Blocking() {
		t.Error("a sheet with errors is not blocking")
	}
}

func TestAMissingRequiredColumnIsNamed(t *testing.T) {
	s := Parse([]byte("Name,Type,Colore\nA,REAL,rosso\n"))
	got := codes(s)
	if !sameSet(got, []string{"unknown_column:", "missing_column:code"}) {
		t.Errorf("problems = %v", got)
	}
}

func TestAnUnknownColumnAloneDoesNotBlock(t *testing.T) {
	s := Parse([]byte("Name,Address,Type,Colore\nA,40001,INT,x\n"))
	if s.Blocking() {
		t.Errorf("an extra column blocked the import: %v", codes(s))
	}
}

func TestAWrittenSheetReadsBackTheSame(t *testing.T) {
	number := func(n float64) *float64 { return &n }
	whole := func(n int) *int { return &n }
	path := "a.b"
	all := models.NewTag(0, "DB2.DBD1", "Nome; con, separatori \"e virgolette\"", "LREAL")
	all.Description, all.Enabled, all.EuUnit, all.EuDecimals = "=non una formula", false, "m³/h", 3
	all.ScanRateMs, all.StaleAfterS, all.PublishDeadband = whole(250), whole(90), 1.234
	all.Historize, all.HistorizeDeadband, all.HistorizeMode, all.HistorizeMinIntervalMs = true, 0.005, "interval", 500
	all.HistorizeMaxIntervalS, all.TrendLine = whole(0), "step"
	all.ScalingEnabled, all.ScalingMode, all.ScalingRawMin, all.ScalingRawMax = true, "table", -1.234, 27.648
	all.ScalingEuMin, all.ScalingEuMax, all.ScalingClamp, all.ScalingCutoff = -5.5, 12.125, false, 1.5
	all.ScalingTable = models.ScalingTable{{Raw: 0, Eu: -1.5}, {Raw: 1.234, Eu: 10}}
	all.RawFaultLow, all.RawFaultHigh, all.FilterS, all.Invert = number(3.6), number(21), 2.5, true
	all.ValueLabels = models.ValueLabels{"0": "Fermo", "1": "In marcia", "10": "Guasto"}
	all.WriteAccess, all.WriteMin, all.WriteMax = "admin", number(-1.234), number(1234)
	all.ByteOrder, all.JsonPath = "CDAB", &path
	tags := append(Examples("it", "S7"), all, models.NewTag(0, "MD0", "a", "REAL"))
	for _, lang := range []string{"it", "en"} {
		for name, write := range map[string]func(string, []models.Tag) ([]byte, error){"csv": WriteCSV, "xlsx": WriteXLSX} {
			data, err := write(lang, tags)
			if err != nil {
				t.Fatalf("%s/%s: %v", lang, name, err)
			}
			s := Parse(data)
			if s.Blocking() || len(s.Rows) != len(tags) {
				t.Fatalf("%s/%s: %d rows, problems %+v", lang, name, len(s.Rows), s.Problems)
			}
			for i := range s.Rows {
				got := models.Tag{}
				if err := s.Rows[i].Apply(&got); err != nil {
					t.Fatal(err)
				}
				if c := tagstore.Changed(&tags[i], &got); len(c) > 0 {
					t.Errorf("%s/%s row %d: %v differ:\n got %+v\nwant %+v", lang, name, i, c, got, tags[i])
				}
			}
		}
	}
}

// Every field a person can set on a tag has its column, with its words.
func TestEveryFieldOfATagHasItsColumn(t *testing.T) {
	want := models.TagColumnNames("id", "gateway_id", "sort_order", "rev", "created_at",
		"forced_value", "forced_until", "forced_by", "forced_reason", "forced_at")
	var got []string
	titles := map[string]Field{}
	for i := range columns {
		c := &columns[i]
		got = append(got, string(c.field))
		if c.it.name == "" || c.it.help == "" || c.en.name == "" || c.en.help == "" {
			t.Errorf("%s has no title or no help", c.field)
		}
		names := map[string]bool{key(c.it.name): true, key(c.en.name): true, key(string(c.field)): true}
		for _, n := range c.names {
			names[key(n)] = true
		}
		for n := range names {
			if other, twice := titles[n]; twice {
				t.Errorf("%q names both %s and %s", n, other, c.field)
			}
			titles[n] = c.field
		}
	}
	if !sameSet(got, want) {
		t.Errorf("columns %v\nfields %v", got, want)
	}
}

func TestTemplatesUseTheirDriversAddressFormat(t *testing.T) {
	for driver, want := range map[string]string{"S7": "DB1.", "MODBUS_TCP": "4000", "OPC_UA": "ns=2;", "MQTT": "plant/"} {
		if a := Examples("en", driver)[0].Code; !strings.HasPrefix(a, want) {
			t.Errorf("%s template address %q", driver, a)
		}
	}
}

func TestNumbersInEitherNotation(t *testing.T) {
	const ambiguous = 1e99
	for _, c := range []struct {
		in     string
		it, en float64
	}{
		{"0,5", 0.5, 0.5}, {"0.5", 0.5, 0.5}, {"-3", -3, -3}, {" 27648 ", 27648, 27648}, {"1e3", 1000, 1000},
		{"1.234,5", 1234.5, 1234.5}, {"1,234.5", 1234.5, 1234.5}, {"1.234.567", 1234567, 1234567}, {"1 234,5", 1234.5, 1234.5},
		{"0.125", 0.125, 0.125}, {"12.5", 12.5, 12.5}, {"1234.567", 1234.567, 1234.567},
		// Twenty-seven thousand to one, twenty-seven to the other.
		{"27.648", ambiguous, 27.648}, {"27,648", 27.648, ambiguous},
	} {
		for lang, want := range map[string]float64{"it": c.it, "en": c.en} {
			got, code := parseNumber(c.in, lang)
			if want == ambiguous {
				if code != CodeAmbiguousNumber {
					t.Errorf("%q in %s: %v, %q", c.in, lang, got, code)
				}
			} else if code != "" || got != want {
				t.Errorf("%q in %s = %v, %q; want %v", c.in, lang, got, code, want)
			}
		}
	}
	for _, bad := range []string{"1,2,3", "1.23.456", "1234.567,8", "abc", "nan", "", "-", ",", "1.234,", "+.5,5", "0 5", "1 23", "12 3456"} {
		if got, code := parseNumber(bad, "it"); code != CodeBadNumber && bad != "1.234," {
			t.Errorf("%q read as %v, %q", bad, got, code)
		}
	}
}

// A number typed in Excel is what it is, whatever the workbook shows.
func TestNumbersOfAWorkbook(t *testing.T) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	style, _ := f.NewStyle(&excelize.Style{NumFmt: 3}) // #,##0
	_ = f.SetSheetRow("Sheet1", "A1", &[]interface{}{"Nome", "Indirizzo", "Tipo", "Grezzo max", "Max EU", "Limita"})
	_ = f.SetSheetRow("Sheet1", "A2", &[]interface{}{"a", 40001, "INT", 27648, 1.234, true})
	_ = f.SetSheetRow("Sheet1", "A3", &[]interface{}{"b", 40002, "INT", "27.648", "1,234", "no"})
	_ = f.SetCellStyle("Sheet1", "D2", "D2", style)
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	s := Parse(buf.Bytes())
	if a := s.Rows[0].Tag; a.Code != "40001" || a.ScalingRawMax != 27648 || a.ScalingEuMax != 1.234 || !a.ScalingClamp {
		t.Errorf("numbers: %+v", a)
	}
	if p := s.RowProblems(3); len(p) != 1 || p[0].Code != CodeAmbiguousNumber || s.Rows[1].Tag.ScalingEuMax != 1.234 {
		t.Errorf("a number written as text: %+v %+v", p, s.Rows[1].Tag)
	}
}

// An address typed in the template is text, whatever it looks like.
func TestTheTemplateTakesAnAddressAsText(t *testing.T) {
	data, err := WriteXLSX("it", Examples("it", "MODBUS_TCP"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for i := range columns {
		col, _ := excelize.ColumnNumberToName(i + 1)
		id, _ := f.GetCellStyle(sheetTags, col+"9") // an empty row
		style, _ := f.GetStyle(id)
		if is := style != nil && style.NumFmt == 49; is != (columns[i].kind == text || columns[i].kind == optText || columns[i].kind == labels || columns[i].kind == points) {
			t.Errorf("%s: text %v", columns[i].field, is)
		}
	}
}

func TestTheWordsOfAChoiceInEitherLanguage(t *testing.T) {
	s := Parse([]byte("Name;Address;Type;What to store;Longest interval (s);Trend line;Who may write\n" +
		"A;MD0;float;tutte;default;a gradini;nobody\n" +
		"E;MD16;REAL;;;;\n"))
	if s.Blocking() {
		t.Fatal(s.Problems)
	}
	if a := s.Rows[0]; a.Tag.DataType != "REAL" || a.Tag.HistorizeMode != "all" || a.Tag.TrendLine != "step" || a.Tag.WriteAccess != "none" || !a.Set["historize_max_interval_s"] {
		t.Errorf("%+v", a)
	}
	if e := s.Rows[1].Set; e["historize_mode"] || e["trend_line"] || e["write_access"] || !e["historize_max_interval_s"] {
		t.Errorf("empty cells: %v", e)
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, x := range a {
		m[x]++
	}
	for _, x := range b {
		m[x]--
	}
	for _, v := range m {
		if v != 0 {
			return false
		}
	}
	return true
}
