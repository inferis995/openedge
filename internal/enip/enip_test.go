package enip

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestParseGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.7"})
	if err != nil || c.Port != 44818 || c.Path != "1,0" || c.WritesEnabled {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = ParseGatewayConfig(map[string]interface{}{"ip": "10.0.0.7", "slot": float64(3), "writes_enabled": true})
	if err != nil || c.Path != "1,3" || !c.WritesEnabled {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.7", "path": ""})
	if err != nil || c.Path != "" {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []map[string]interface{}{{}, {"host": "a", "path": "x"}, {"host": "a", "slot": float64(40)}, {"host": "a", "port": float64(0)}} {
		if _, err := ParseGatewayConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestParsePointRef(t *testing.T) {
	for code, want := range map[string]string{
		"Motor_Speed":                   "Motor_Speed",
		"Program:Main.Counter":          "Program:Main.Counter",
		"Recipe.Steps[3].Temperature":   "Recipe.Steps[3].Temperature",
		"Matrix[1, 2]":                  "Matrix[1,2]",
		"Status.5":                      "Status.5",
		"Line_Name:STRING":              "Line_Name:STRING",
		"Level:lreal":                   "Level:LREAL",
		"@1/1/7:SHORT_STRING":           "@1/1/7:SHORT_STRING",
		"@0x04/0x64/3":                  "@4/100/3",
		"Program:Main.Valves[2].Open.0": "Program:Main.Valves[2].Open.0",
	} {
		r, err := ParsePointRef(code)
		if err != nil {
			t.Errorf("%q: %v", code, err)
			continue
		}
		if got := r.Code(); got != want {
			t.Errorf("%q: code %q, want %q", code, got, want)
		}
	}
	r, _ := ParsePointRef("Status.5")
	if r.Bit != 5 || r.Symbol != "Status" || r.Type != TypeBOOL {
		t.Errorf("%+v", r)
	}
	for _, bad := range []string{"", "1abc", "Tag[", "Tag]", "A..B", "Tag.99", "@1/1", "@0/1/1", "Main.Program:X", "a b"} {
		if _, err := ParsePointRef(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPaths(t *testing.T) {
	for code, want := range map[string]string{
		"Tag":                  "910354616700",
		"Arr[3]":               "91034172720028 03",
		"Arr[300]":             "910341727200 29002c01",
		"Arr[70000]":           "910341727200 2a00701101 00",
		"Program:Main.Counter": "910c50726f6772616d3a4d61696e 9107436f756e74657200",
		"Status.5":             "9106537461747573",
		"@1/1/7":               "20012401 3007",
		"@0x300/0x1234/0x101":  "21000003 25003412 31000101",
	} {
		r, err := ParsePointRef(code)
		if err != nil {
			t.Fatal(err)
		}
		w, _ := hex.DecodeString(stripSpaces(want))
		if got := r.Path(); !bytes.Equal(got, w) {
			t.Errorf("%s: % x, want % x", code, got, w)
		}
	}
}

func stripSpaces(s string) string {
	return string(bytes.ReplaceAll([]byte(s), []byte(" "), nil))
}

func TestMultipleService(t *testing.T) {
	a, _ := ParsePointRef("A")
	b, _ := ParsePointRef("Bb")
	data := MultipleServiceData([]Request{ReadTagRequest(a.Path()), ReadTagRequest(b.Path())})
	// count, two offsets, then the requests.
	if data[0] != 2 || data[2] != 6 || data[4] != 6+8 || data[6] != SvcReadTag || data[14] != SvcReadTag {
		t.Errorf("% x", data)
	}
	// A reply: two answers, a DINT 42 and a "no such tag".
	reply, _ := hex.DecodeString(stripSpaces("0200 0600 1000 cc000000c4002a000000 cc0005010000"))
	rs, err := ParseMultipleService(reply, 2)
	if err != nil {
		t.Fatal(err)
	}
	v, ty, err := DecodeReadTag(rs[0].Data)
	if err != nil || v != float64(42) || ty != TypeDINT {
		t.Errorf("%v %v %v", v, ty, err)
	}
	if err := rs[1].Err(); !IsStatus(err, 0x05) || len(rs[1].Ext) != 1 {
		t.Errorf("%+v %v", rs[1], err)
	}
	if _, err := ParseMultipleService(reply, 3); err == nil {
		t.Error("a count mismatch accepted")
	}
}

func TestDecode(t *testing.T) {
	logixString := append([]byte{0xa0, 0x02, 0xce, 0x0f, 5, 0, 0, 0}, []byte("Linea")...)
	logixString = append(logixString, make([]byte, 77)...)
	for hexs, want := range map[string]interface{}{
		"c100ff":               true,
		"c200fe":               float64(-2),
		"c3000080":             float64(-32768),
		"c700ffff":             float64(65535),
		"ca000000c841":         float64(25),
		"ca00cdcc4441":         12.3,
		"cb00000000000000f03f": float64(1),
		"d00003004c3031":       "L01",
		"da00034142 43":        "ABC",
	} {
		b, _ := hex.DecodeString(stripSpaces(hexs))
		v, _, err := DecodeReadTag(b)
		if err != nil || v != want {
			t.Errorf("%s: %v (%T) %v, want %v", hexs, v, v, err, want)
		}
	}
	v, ty, err := DecodeReadTag(logixString)
	if err != nil || v != "Linea" || ty != TypeSTRING {
		t.Errorf("Logix STRING: %v %v %v", v, ty, err)
	}
	if _, _, err := DecodeReadTag([]byte{0xa0, 0x02, 0x34, 0x12, 1, 2}); err == nil {
		t.Error("a UDT read whole accepted")
	}
}

func TestEncode(t *testing.T) {
	r, _ := ParsePointRef("Speed")
	q, err := WriteTagRequest(r.Path(), TypeREAL, 12.5)
	if err != nil || hex.EncodeToString(q.Data) != "ca00010000004841" {
		t.Errorf("% x %v", q.Data, err)
	}
	q, _ = WriteTagRequest(r.Path(), TypeSTRING, "AB")
	if len(q.Data) != 2+2+2+4+82 || q.Data[0] != 0xa0 || q.Data[2] != 0xce || q.Data[6] != 2 || q.Data[10] != 'A' {
		t.Errorf("STRING % x", q.Data[:12])
	}
	if _, err = EncodeValue(TypeINT, 40000); err == nil {
		t.Error("40000 as INT accepted")
	}
	if _, err = EncodeValue(TypeDINT, 1.5); err == nil {
		t.Error("1.5 as DINT accepted")
	}
	b, _ := EncodeValue(TypeDINT, float64(-2))
	if hex.EncodeToString(b) != "feffffff" {
		t.Errorf("% x", b)
	}
	q, err = BitWriteRequest(r.Path(), 4, 9, false)
	if err != nil || hex.EncodeToString(q.Data) != "0400"+"00000000"+"fffdffff" || q.Service != SvcReadModifyWrite {
		t.Errorf("% x %v", q.Data, err)
	}
	q, _ = BitWriteRequest(r.Path(), 2, 0, true)
	if hex.EncodeToString(q.Data) != "0200"+"0100"+"ffff" {
		t.Errorf("% x", q.Data)
	}
	if on, _ := Bit(float64(-1), 31); !on {
		t.Error("bit 31 of -1")
	}
	if on, _ := Bit(float64(32), 5); !on {
		t.Error("bit 5 of 32")
	}
}

func TestLeaves(t *testing.T) {
	tag := TagInfo{Name: "Motor", Type: "MOTOR_T", Members: []Member{
		{Name: "Speed", Type: "REAL"}, {Name: "Running", Type: "BOOL"},
		{Name: "Hist", Type: "DINT", Array: 10},
		{Name: "Info", Type: "INFO_T", Sub: []Member{{Name: "Name", Type: "STRING"}}},
	}}
	got := tag.Leaves()
	want := []string{"Motor.Speed", "Motor.Running", "Motor.Hist[0]", "Motor.Info.Name"}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i].Path != want[i] {
			t.Errorf("%d: %s", i, got[i].Path)
		}
	}
	arr := TagInfo{Name: "Levels", Type: "REAL", Dims: []int{10}}
	if l := arr.Leaves(); len(l) != 1 || l[0].Path != "Levels[0]" {
		t.Errorf("%+v", l)
	}
}
