package erp

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestParseCSVWithMapping(t *testing.T) {
	m := &Mapping{Orders: map[string]string{FieldCode: "OdP", FieldItem: "Articolo", FieldQuantity: "Qta", FieldMachine: "Macchina",
		FieldPlannedStart: "Inizio"}}
	in := "\xef\xbb\xbfOdP;Articolo;Qta;Macchina;Inizio;Ignorata\nOP-1;ART-A;1.200,5;Pressa 1;07/12/2026 08:00;x\n\n;;;;;\nOP-2;ART-B;30;;2026-12-08;\n"
	recs, err := ParseCSV(strings.NewReader(in), ';', m)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || recs[0][FieldCode] != "OP-1" || recs[0][FieldMachine] != "Pressa 1" || recs[1][FieldItem] != "ART-B" {
		t.Fatalf("%v", recs)
	}
	o, err := recs[0].ToOrder("", time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if *o.Quantity != 1200.5 || o.PlannedStart.Format("2006-01-02 15:04") != "2026-12-07 08:00" || o.ExternalRef != "OP-1" {
		t.Fatalf("%+v", o)
	}
	if recs[0].Hash() == recs[1].Hash() || recs[0].Hash() != (Record{FieldCode: "OP-1", FieldItem: "ART-A", FieldQuantity: "1.200,5",
		FieldMachine: "Pressa 1", FieldPlannedStart: "07/12/2026 08:00"}).Hash() {
		t.Error("hash")
	}
	if _, err := ParseCSV(strings.NewReader("Code;Qty\nA;1\n"), ';', m); err == nil {
		t.Error("a header without the code column accepted")
	}
	if _, err := (Record{FieldCode: "X", FieldQuantity: "abc"}).ToOrder("", time.UTC); err == nil {
		t.Error("bad quantity accepted")
	}
}

// Between tabs an empty cell is empty: it does not take the next one's value.
func TestParseTabSeparated(t *testing.T) {
	m := &Mapping{Orders: map[string]string{FieldCode: "OdP", FieldItem: "Articolo", FieldMachine: "Macchina"}}
	recs, err := ParseCSV(strings.NewReader("OdP\tArticolo\tMacchina\nOP-1\t\tPressa 1\n"), '\t', m)
	if err != nil || len(recs) != 1 || recs[0][FieldItem] != "" || recs[0][FieldMachine] != "Pressa 1" {
		t.Fatalf("%v %v", recs, err)
	}
}

func TestParseTimeWithoutAValue(t *testing.T) {
	for _, s := range []string{"", "/Date(", "/Date()/", "/Date(x)/"} {
		if at, err := ParseTime(s, "", time.UTC); err == nil {
			t.Errorf("%q read as %v", s, at)
		}
	}
}

func TestParseJSONOData(t *testing.T) {
	doc := `{"d":{"results":[{"OrderNumber":"4711","Material":"M-1","Qty":"25","Start":"/Date(1796630400000)/","Work":{"Center":"WC1"}},
		{"OrderNumber":"4712","Material":"M-2","Qty":10}]}}`
	m := &Mapping{Orders: map[string]string{FieldCode: "OrderNumber", FieldItem: "Material", FieldQuantity: "Qty",
		FieldPlannedStart: "Start", FieldMachine: "Work.Center"}}
	recs, err := ParseJSON([]byte(doc), "d.results", m)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || recs[0][FieldMachine] != "WC1" || recs[1][FieldQuantity] != "10" {
		t.Fatalf("%v", recs)
	}
	o, err := recs[0].ToOrder("", time.UTC)
	if err != nil || o.PlannedStart.UnixMilli() != 1796630400000 {
		t.Fatalf("%+v %v", o, err)
	}
	if _, err := ParseJSON([]byte(`{"x":1}`), "d.results", m); err == nil {
		t.Error("missing items accepted")
	}
}

func TestWriteConfirmations(t *testing.T) {
	m := &Mapping{Confirmations: map[string]string{ConfCode: "OdP", ConfGood: "Buoni", ConfScrap: "Scarti"}}
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	list := []Confirmation{{Code: "OP-1", ExternalRef: "OP-1", Item: "=HYPERLINK()", Status: "closed", Good: 95, Scrap: 5, ClosedAt: &at}}
	var b bytes.Buffer
	if err := WriteCSV(&b, ';', m, "", list); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if !strings.HasPrefix(lines[0], "OdP;external_ref;item;status;Buoni;Scarti") ||
		!strings.Contains(lines[1], "OP-1;OP-1;'=HYPERLINK();closed;95;5;") || !strings.HasSuffix(lines[1], "2026-12-07T10:00:00Z") {
		t.Fatalf("%q", b.String())
	}
	j := list[0].JSON(&Mapping{Confirmations: map[string]string{ConfGood: "Yield.Good"}}, "")
	if y, ok := j["Yield"].(map[string]interface{}); !ok || y["Good"] != 95.0 {
		t.Fatalf("%v", j)
	}
	if err := (&Mapping{Orders: map[string]string{"nope": "x"}}).Validate(); err == nil {
		t.Error("unknown field accepted")
	}
}

func TestNumbersAndDates(t *testing.T) {
	for s, want := range map[string]float64{"1234.5": 1234.5, "1234,5": 1234.5, "1.234,5": 1234.5, "\t7\t": 7} {
		if v, err := ParseNumber(s); err != nil || v != want {
			t.Errorf("%q = %v %v", s, v, err)
		}
	}
	if _, err := ParseTime("31/31/2026", "", time.UTC); err == nil {
		t.Error("bad date accepted")
	}
	if d, err := Delimiter(""); err != nil || d != ';' {
		t.Error("default delimiter")
	}
}
