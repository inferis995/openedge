package handlers

import (
	"slices"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// sheetTag is a tag of the gateway the sheets below are planned against.
func sheetTag(id int, code, alias, dataType string, change func(*models.Tag)) models.Tag {
	t := models.NewTag(1, code, alias, dataType)
	t.ID = id
	if change != nil {
		change(&t)
	}
	return t
}

func planText(driver, text string, tags ...models.Tag) SheetImportResult {
	return planSheet(tagaddr.Gateway{Driver: driver}, 1, tagsheet.Parse([]byte(text)), tags)
}

func TestASheetPreviewSaysWhatEachRowWouldDo(t *testing.T) {
	res := planText("S7",
		"Nome;Indirizzo;Tipo;Unità\n"+
			"Temp;DB1.DBD0;REAL;°C\n"+ // same as stored (decimals not in the sheet)
			"Pressione;DB1.DBD4;REAL;bar\n"+ // renamed
			"Nuovo;DB1.DBW8;INT;\n"+ // new
			"Motor.Speed;DB9.DBD0;REAL;\n"+ // same as stored
			"Rotto;DB1.DBD12;BYTES;\n"+ // no such type
			"Altrove;MB1;REAL;\n", // a REAL does not fit in a byte
		sheetTag(1, "DB1.DBD0", "Temp", "REAL", func(t *models.Tag) { t.EuUnit, t.EuDecimals = "°C", 1 }),
		sheetTag(2, "DB1.DBD4", "Press", "REAL", func(t *models.Tag) { t.EuUnit = "bar" }),
		sheetTag(3, "DB9.DBD0", "Motor.Speed", "REAL", nil))

	want := []string{"unchanged", "update", "create", "unchanged", "invalid", "invalid"}
	for i, r := range res.Rows {
		if r.Action != want[i] {
			t.Errorf("line %d (%s): %s, want %s — problems %v", r.Line, r.Alias, r.Action, want[i], r.Problems)
		}
	}
	if got := res.Rows[1].Changes; len(got) != 1 || got[0] != "alias" {
		t.Errorf("the rename reports changes %v, want [alias]", got)
	}
	if res.Created != 1 || res.Updated != 1 || res.Unchanged != 2 || res.Invalid != 2 {
		t.Errorf("counts: %+v", res)
	}
}

func TestAMissingColumnLeavesAnExistingValueAlone(t *testing.T) {
	res := planText("MODBUS_TCP", "Name,Address,Type\nP,40001,INT\n", sheetTag(1, "40001", "P", "INT", func(t *models.Tag) {
		t.ScalingEnabled, t.ScalingRawMax, t.ScalingEuMax = true, 27648, 10
	}))
	if res.Rows[0].Action != "unchanged" {
		t.Errorf("a sheet without scaling columns would change %v", res.Rows[0].Changes)
	}
}

// A decoded MQTT frame feeds several tags from one topic, told apart by their
// JSON path. The sheet must carry them all and update each one in place.
func TestTagsSharingATopicAreToldApartByTheirJSONPath(t *testing.T) {
	const topic = "sorical/863266053566249/dataup/up"
	path := func(p string) func(*models.Tag) { return func(t *models.Tag) { t.JsonPath = &p } }
	tags := []models.Tag{sheetTag(1, topic, "P1_AN1", "REAL", path("in7")), sheetTag(2, topic, "P1_BATT", "REAL", path("batteria"))}
	res := planText("MQTT", "Name;Address;Type;JSON path\n"+
		"P1_AN1;"+topic+";REAL;in7\n"+ // unchanged
		"P1_BATTERIA;"+topic+";REAL;batteria\n"+ // renamed
		"P1_AN2;"+topic+";REAL;in8\n", tags...) // new
	want := []string{"unchanged", "update", "create"}
	for i, r := range res.Rows {
		if r.Action != want[i] {
			t.Errorf("line %d (%s): %s, want %s — %v", r.Line, r.Alias, r.Action, want[i], r.Problems)
		}
	}
	if res.Rows[1].tag.ID != 2 {
		t.Errorf("the rename would write to tag %d, want 2", res.Rows[1].tag.ID)
	}

	// The same topic and path twice is a duplicate; without a path a row
	// could be any of the tags on the topic.
	sheet := tagsheet.Parse([]byte("Name;Address;Type;JSON path\n" +
		"A;" + topic + ";REAL;in7\nB;" + topic + ";REAL;in7\n"))
	if sheet.RowProblems(3) == nil {
		t.Error("two rows with the same topic and path were accepted")
	}
	if r := planText("MQTT", "Name;Address;Type\nX;"+topic+";REAL\n", tags...).Rows[0]; r.Action != "invalid" || r.Problems[0].Code != "ambiguous_address" {
		t.Errorf("a row without a path on a shared topic: %s %v", r.Action, r.Problems)
	}
}

// The one tag on an address whose path changes is updated, not doubled.
func TestChangingTheJSONPathOfTheOnlyTagOnATopicUpdatesIt(t *testing.T) {
	path := "temp"
	res := planText("MQTT", "Name;Address;Type;JSON path\nT1;plant/t1;REAL;data.temp\n",
		sheetTag(9, "plant/t1", "T1", "REAL", func(t *models.Tag) { t.JsonPath = &path }))
	if r := res.Rows[0]; r.Action != "update" || r.tag.ID != 9 {
		t.Errorf("%s on tag %d, want update of 9", r.Action, r.tag.ID)
	}
}

// Two tags of a gateway cannot have one name, whoever has it; a name another
// row leaves is free.
func TestASheetGivesEachTagItsOwnName(t *testing.T) {
	tags := []models.Tag{sheetTag(1, "40001", "A", "INT", nil), sheetTag(2, "40002", "B", "INT", nil), sheetTag(3, "40003", "C", "INT", nil)}
	res := planText("MODBUS_TCP", "Name,Address,Type\nB,40001,INT\nA,40002,INT\nD,40004,INT\n", tags...)
	if res.Updated != 2 || res.Created != 1 || res.Invalid != 0 {
		t.Errorf("names swapped: %+v", res)
	}
	res = planText("MODBUS_TCP", "Name,Address,Type\nc,40001,INT\n", tags...)
	if r := res.Rows[0]; r.Action != "invalid" || r.Problems[0].Code != tagsheet.CodeDuplicateName || r.Problems[0].Value != "40003" {
		t.Errorf("the name of a tag that is not in the sheet: %+v", res)
	}
}

// What the row says is checked with what the tag has: a table without points
// is wrong though the sheet has no column for them.
func TestASheetRowIsCheckedAsTheWholeTag(t *testing.T) {
	const text = "Name,Address,Type,Scaling,Conversion\nP,40001,INT,yes,table\n"
	if r := planText("MODBUS_TCP", text).Rows[0]; r.Action != "invalid" || r.Problems[0].Code != tagsheet.CodeInvalid {
		t.Errorf("a table without points: %+v", r)
	}
	r := planText("MODBUS_TCP", text, sheetTag(1, "40001", "P", "INT", func(t *models.Tag) {
		t.ScalingTable = models.ScalingTable{{Raw: 0, Eu: 0}, {Raw: 10, Eu: 5}}
	})).Rows[0]
	if r.Action != "update" || !slices.Equal(r.Changes, []string{"scaling_enabled", "scaling_mode"}) {
		t.Errorf("the points the tag has: %+v", r)
	}
}
