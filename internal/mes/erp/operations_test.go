package erp

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// An OData v2 production order with its operations expanded: the routing
// comes with the order, by the mapping.
func TestParseOrderWithOperations(t *testing.T) {
	doc := `{"d":{"results":[{"ManufacturingOrder":"1000123","Material":"M-1","TotalQuantity":"30",
		"to_ProductionOrderOperation":{"results":[
			{"ManufacturingOrderOperation":"0010","MfgOrderOperationText":"Taglio","WorkCenter":"WC-TAGLIO","OpPlannedTotalQuantity":"30"},
			{"ManufacturingOrderOperation":"0020","MfgOrderOperationText":"Piega","WorkCenter":"WC-PIEGA"},
			{"ManufacturingOrderOperation":"0030","MfgOrderOperationText":"Collaudo","WorkCenter":"WC-QC","Setup":"1,5"}]}}]}}`
	m := &Mapping{Orders: map[string]string{FieldCode: "ManufacturingOrder", FieldItem: "Material", FieldQuantity: "TotalQuantity",
		FieldOperations: "to_ProductionOrderOperation.results"},
		Operations: map[string]string{OpNumber: "ManufacturingOrderOperation", OpName: "MfgOrderOperationText", OpWorkCenter: "WorkCenter",
			OpQuantity: "OpPlannedTotalQuantity", OpSetup: "Setup"}}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	recs, err := ParseJSON([]byte(doc), "d.results", m)
	if err != nil || len(recs) != 1 {
		t.Fatalf("%v %v", recs, err)
	}
	o, err := recs[0].ToOrder("", time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Operations) != 3 || o.Operations[0].Step() != 10 || o.Operations[1].Name != "Piega" || o.Operations[2].WorkCenter != "WC-QC" ||
		*o.Operations[0].Quantity != 30 || *o.Operations[2].SetupS != 1.5 {
		t.Fatalf("operations %+v", o.Operations)
	}
	// A changed routing is a changed record.
	doc2 := strings.Replace(doc, "Collaudo", "Controllo", 1)
	recs2, _ := ParseJSON([]byte(doc2), "d.results", m)
	if recs2[0].Hash() == recs[0].Hash() {
		t.Error("the routing is not part of the hash")
	}
	if err := (&Mapping{Operations: map[string]string{"nope": "x"}}).Validate(); err == nil {
		t.Error("an unknown operation field accepted")
	}
	if err := (&Mapping{OperationConfirmations: map[string]string{"good": ""}}).Validate(); err == nil {
		t.Error("an empty confirmation column accepted")
	}
}

// A CSV with the routing as a JSON array in a column.
func TestParseCSVWithOperationsColumn(t *testing.T) {
	m := &Mapping{Orders: map[string]string{FieldCode: "OdP", FieldOperations: "Ciclo"}, Operations: map[string]string{OpNumber: "fase", OpName: "descr"}}
	in := "OdP;Ciclo\nOP-1;\"[{\"\"fase\"\":\"\"10\"\",\"\"descr\"\":\"\"Taglio\"\"},{\"\"fase\"\":\"\"20\"\",\"\"descr\"\":\"\"Piega\"\"}]\"\nOP-2;\n"
	recs, err := ParseCSV(strings.NewReader(in), ';', m)
	if err != nil {
		t.Fatal(err)
	}
	o, err := recs[0].ToOrder("", time.UTC)
	if err != nil || len(o.Operations) != 2 || o.Operations[1].Name != "Piega" || o.Operations[1].Step() != 20 {
		t.Fatalf("%+v %v", o, err)
	}
	if o2, _ := recs[1].ToOrder("", time.UTC); len(o2.Operations) != 0 {
		t.Fatalf("no routing: %+v", o2.Operations)
	}
	if _, err := ParseCSV(strings.NewReader("OdP;Ciclo\nOP-1;[nope\n"), ';', m); err == nil {
		t.Error("a broken routing column accepted")
	}
}

func TestOperationConfirmationJSON(t *testing.T) {
	start := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	c := OperationConfirmation{Code: "1000123", Operation: "0020", OperationName: "Piega", Good: 28, Scrap: 2, UOM: "PC", StartedAt: &start, Final: false}
	sap := &Mapping{OperationConfirmations: map[string]string{OpConfCode: "OrderID", OpConfOperation: "OrderOperation",
		OpConfGood: "ConfirmationYieldQuantity", OpConfScrap: "ConfirmationScrapQuantity", OpConfUOM: "ConfirmationUnit",
		OpConfFinal: "FinalConfirmationType", OpConfStartedAt: "ConfirmedExecutionStartDate"}}
	v2 := c.JSON(sap, &JSONStyle{ODataV2Dates: true, DecimalsAsStrings: true, FinalTrue: "1"})
	if v2["OrderID"] != "1000123" || v2["ConfirmationYieldQuantity"] != "28" || v2["FinalConfirmationType"] != "" ||
		v2["ConfirmedExecutionStartDate"] != "/Date(1796630400000)/" || v2["OperationText"] != nil || len(v2) != 7 {
		t.Fatalf("v2 %v", v2)
	}
	c.Final = true
	v4 := c.JSON(sap, &JSONStyle{FinalTrue: "1"})
	if v4["ConfirmationScrapQuantity"] != 2.0 || v4["FinalConfirmationType"] != "1" || v4["ConfirmedExecutionStartDate"] != "2026-12-07T08:00:00Z" {
		t.Fatalf("v4 %v", v4)
	}
	// Without a mapping: every field by its own name; final a boolean.
	plain := c.JSON(&Mapping{}, &JSONStyle{})
	if plain["final"] != true || plain["operation_name"] != "Piega" || plain["good"] != 28.0 {
		t.Fatalf("plain %v", plain)
	}
	var b bytes.Buffer
	if err := WriteOperationsCSV(&b, ';', &Mapping{OperationConfirmations: map[string]string{OpConfCode: "OdP"}}, "", []OperationConfirmation{c}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "OdP;external_ref;operation;") || !strings.HasPrefix(lines[1], "1000123;;0020;Piega;") {
		t.Fatalf("csv %q", b.String())
	}
}

func TestIDFromAnswer(t *testing.T) {
	body := []byte(`{"d":{"ConfirmationGroup":"1000045","ConfirmationCount":"3","n":7}}`)
	if got := IDFromAnswer(body, "d.ConfirmationGroup, d.ConfirmationCount"); got != "1000045/3" {
		t.Fatalf("%q", got)
	}
	if got := IDFromAnswer(body, "d.n"); got != "7" {
		t.Fatalf("%q", got)
	}
	if IDFromAnswer(body, "") != "" || IDFromAnswer([]byte("nope"), "d") != "" || IDFromAnswer(body, "x.y") != "" {
		t.Fatal("absent")
	}
}
