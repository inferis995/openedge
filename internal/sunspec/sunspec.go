// Package sunspec reads SunSpec Modbus devices (inverters, meters,
// batteries): the model chain at register 40000 ("SunS", then each
// model's ID and length, to the end marker 0xFFFF), the points of the
// models a PV plant needs — common (1), inverters (101-103 with scale
// factors, 111-113 in floating point), nameplate, settings, status,
// controls and storage (120-124), meters (201-204) — and the OpenEdge
// tags that read them through the Modbus driver: six-digit addresses,
// the type of each point, its scale factor as the tag's scaling.
//
// driver-modbus walks the chain on request and stores each model's
// registers (sunspec_models); everything else is decoded here.
package sunspec

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// SunS is the marker at the base register: 0x5375 0x6e53.
const (
	marker0 = 0x5375
	marker1 = 0x6e53
	endID   = 0xFFFF
)

// Bases are the registers a chain may start at, in the order tried.
var Bases = []uint16{40000, 0, 50000}

// PointDef is one point of a model.
type PointDef struct {
	Name   string
	Label  string
	Offset int    // registers from the model's first data register
	Type   string // uint16 int16 uint32 acc32 float32 enum16 bitfield16 bitfield32 string sunssf
	Size   int    // registers (strings)
	SF     string // the scale factor point, for integer models
	Units  string
}

// ModelDef is a model's layout.
type ModelDef struct {
	ID     int
	Name   string
	Length int // the length the standard gives (registers after ID and L)
	Points []PointDef
}

func p(name, label string, off int, typ, sf, units string) PointDef {
	size := 1
	switch typ {
	case "uint32", "acc32", "float32", "bitfield32":
		size = 2
	}
	return PointDef{Name: name, Label: label, Offset: off, Type: typ, Size: size, SF: sf, Units: units}
}

func str(name, label string, off, size int) PointDef {
	return PointDef{Name: name, Label: label, Offset: off, Type: "string", Size: size}
}

func sf(name string, off int) PointDef { return p(name, name, off, "sunssf", "", "") }

var common = ModelDef{ID: 1, Name: "Common", Length: 66, Points: []PointDef{
	str("Mn", "Manufacturer", 0, 16), str("Md", "Model", 16, 16), str("Opt", "Options", 32, 8),
	str("Vr", "Version", 40, 8), str("SN", "Serial number", 48, 16), p("DA", "Device address", 64, "uint16", "", ""),
}}

func intInverter(id int, name string) ModelDef {
	return ModelDef{ID: id, Name: name, Length: 50, Points: []PointDef{
		p("A", "AC current", 0, "uint16", "A_SF", "A"), p("AphA", "Phase A current", 1, "uint16", "A_SF", "A"),
		p("AphB", "Phase B current", 2, "uint16", "A_SF", "A"), p("AphC", "Phase C current", 3, "uint16", "A_SF", "A"),
		sf("A_SF", 4),
		p("PPVphAB", "Voltage AB", 5, "uint16", "V_SF", "V"), p("PPVphBC", "Voltage BC", 6, "uint16", "V_SF", "V"),
		p("PPVphCA", "Voltage CA", 7, "uint16", "V_SF", "V"),
		p("PhVphA", "Voltage AN", 8, "uint16", "V_SF", "V"), p("PhVphB", "Voltage BN", 9, "uint16", "V_SF", "V"),
		p("PhVphC", "Voltage CN", 10, "uint16", "V_SF", "V"), sf("V_SF", 11),
		p("W", "AC power", 12, "int16", "W_SF", "W"), sf("W_SF", 13),
		p("Hz", "Frequency", 14, "uint16", "Hz_SF", "Hz"), sf("Hz_SF", 15),
		p("VA", "Apparent power", 16, "int16", "VA_SF", "VA"), sf("VA_SF", 17),
		p("VAr", "Reactive power", 18, "int16", "VAr_SF", "var"), sf("VAr_SF", 19),
		p("PF", "Power factor", 20, "int16", "PF_SF", "%"), sf("PF_SF", 21),
		p("WH", "AC energy", 22, "acc32", "WH_SF", "Wh"), sf("WH_SF", 24),
		p("DCA", "DC current", 25, "uint16", "DCA_SF", "A"), sf("DCA_SF", 26),
		p("DCV", "DC voltage", 27, "uint16", "DCV_SF", "V"), sf("DCV_SF", 28),
		p("DCW", "DC power", 29, "int16", "DCW_SF", "W"), sf("DCW_SF", 30),
		p("TmpCab", "Cabinet temperature", 31, "int16", "Tmp_SF", "C"), p("TmpSnk", "Heat sink temperature", 32, "int16", "Tmp_SF", "C"),
		p("TmpTrns", "Transformer temperature", 33, "int16", "Tmp_SF", "C"), p("TmpOt", "Other temperature", 34, "int16", "Tmp_SF", "C"),
		sf("Tmp_SF", 35),
		p("St", "Operating state", 36, "enum16", "", ""), p("StVnd", "Vendor state", 37, "enum16", "", ""),
		p("Evt1", "Event flags", 38, "bitfield32", "", ""),
	}}
}

func floatInverter(id int, name string) ModelDef {
	f := func(n, l string, off int, u string) PointDef { return p(n, l, off, "float32", "", u) }
	return ModelDef{ID: id, Name: name, Length: 60, Points: []PointDef{
		f("A", "AC current", 0, "A"), f("AphA", "Phase A current", 2, "A"), f("AphB", "Phase B current", 4, "A"),
		f("AphC", "Phase C current", 6, "A"), f("PPVphAB", "Voltage AB", 8, "V"), f("PPVphBC", "Voltage BC", 10, "V"),
		f("PPVphCA", "Voltage CA", 12, "V"), f("PhVphA", "Voltage AN", 14, "V"), f("PhVphB", "Voltage BN", 16, "V"),
		f("PhVphC", "Voltage CN", 18, "V"), f("W", "AC power", 20, "W"), f("Hz", "Frequency", 22, "Hz"),
		f("VA", "Apparent power", 24, "VA"), f("VAr", "Reactive power", 26, "var"), f("PF", "Power factor", 28, "%"),
		f("WH", "AC energy", 30, "Wh"), f("DCA", "DC current", 32, "A"), f("DCV", "DC voltage", 34, "V"),
		f("DCW", "DC power", 36, "W"), f("TmpCab", "Cabinet temperature", 38, "C"), f("TmpSnk", "Heat sink temperature", 40, "C"),
		f("TmpTrns", "Transformer temperature", 42, "C"), f("TmpOt", "Other temperature", 44, "C"),
		p("St", "Operating state", 46, "enum16", "", ""), p("StVnd", "Vendor state", 47, "enum16", "", ""),
		p("Evt1", "Event flags", 48, "bitfield32", "", ""),
	}}
}

func meter(id int, name string) ModelDef {
	return ModelDef{ID: id, Name: name, Length: 105, Points: []PointDef{
		p("A", "Current", 0, "int16", "A_SF", "A"), p("AphA", "Phase A current", 1, "int16", "A_SF", "A"),
		p("AphB", "Phase B current", 2, "int16", "A_SF", "A"), p("AphC", "Phase C current", 3, "int16", "A_SF", "A"), sf("A_SF", 4),
		p("PhV", "Voltage LN", 5, "int16", "V_SF", "V"), p("PhVphA", "Voltage AN", 6, "int16", "V_SF", "V"),
		p("PhVphB", "Voltage BN", 7, "int16", "V_SF", "V"), p("PhVphC", "Voltage CN", 8, "int16", "V_SF", "V"),
		p("PPV", "Voltage LL", 9, "int16", "V_SF", "V"), sf("V_SF", 13),
		p("Hz", "Frequency", 14, "int16", "Hz_SF", "Hz"), sf("Hz_SF", 15),
		p("W", "Real power", 16, "int16", "W_SF", "W"), p("WphA", "Phase A power", 17, "int16", "W_SF", "W"),
		p("WphB", "Phase B power", 18, "int16", "W_SF", "W"), p("WphC", "Phase C power", 19, "int16", "W_SF", "W"), sf("W_SF", 20),
		p("VA", "Apparent power", 21, "int16", "VA_SF", "VA"), sf("VA_SF", 25),
		p("VAR", "Reactive power", 26, "int16", "VAR_SF", "var"), sf("VAR_SF", 30),
		p("PF", "Power factor", 31, "int16", "PF_SF", "%"), sf("PF_SF", 35),
		p("TotWhExp", "Energy exported", 36, "acc32", "TotWh_SF", "Wh"),
		p("TotWhImp", "Energy imported", 44, "acc32", "TotWh_SF", "Wh"), sf("TotWh_SF", 52),
	}}
}

var layouts = func() map[int]ModelDef {
	m := map[int]ModelDef{1: common}
	for id, n := range map[int]string{101: "Inverter (single phase)", 102: "Inverter (split phase)", 103: "Inverter (three phase)"} {
		m[id] = intInverter(id, n)
	}
	for id, n := range map[int]string{111: "Inverter (single phase, float)", 112: "Inverter (split phase, float)", 113: "Inverter (three phase, float)"} {
		m[id] = floatInverter(id, n)
	}
	for id, n := range map[int]string{201: "Meter (single phase)", 202: "Meter (split phase)", 203: "Meter (three phase wye)", 204: "Meter (three phase delta)"} {
		m[id] = meter(id, n)
	}
	m[120] = ModelDef{ID: 120, Name: "Nameplate", Length: 26, Points: []PointDef{
		p("DERTyp", "DER type", 0, "enum16", "", ""), p("WRtg", "Rated power", 1, "uint16", "WRtg_SF", "W"), sf("WRtg_SF", 2),
		p("VARtg", "Rated apparent power", 3, "uint16", "VARtg_SF", "VA"), sf("VARtg_SF", 4),
		p("ARtg", "Rated current", 10, "uint16", "ARtg_SF", "A"), sf("ARtg_SF", 11),
		p("WHRtg", "Rated energy (storage)", 17, "uint16", "WHRtg_SF", "Wh"), sf("WHRtg_SF", 18),
	}}
	m[121] = ModelDef{ID: 121, Name: "Basic settings", Length: 30, Points: []PointDef{
		p("WMax", "Maximum power", 0, "uint16", "WMax_SF", "W"), p("VRef", "Reference voltage", 1, "uint16", "VRef_SF", "V"),
		sf("WMax_SF", 20), sf("VRef_SF", 21),
	}}
	m[122] = ModelDef{ID: 122, Name: "Measurements and status", Length: 44, Points: []PointDef{
		p("PVConn", "PV connection", 0, "bitfield16", "", ""), p("StorConn", "Storage connection", 1, "bitfield16", "", ""),
		p("ECPConn", "Grid connection", 2, "bitfield16", "", ""),
	}}
	m[123] = ModelDef{ID: 123, Name: "Immediate controls", Length: 24, Points: []PointDef{
		p("Conn", "Connect", 2, "enum16", "", ""), p("WMaxLimPct", "Power limit", 3, "uint16", "WMaxLimPct_SF", "%"),
		p("WMaxLim_Ena", "Power limit enabled", 7, "enum16", "", ""), sf("WMaxLimPct_SF", 21),
	}}
	m[124] = ModelDef{ID: 124, Name: "Storage", Length: 24, Points: []PointDef{
		p("WChaMax", "Maximum charge power", 0, "uint16", "WChaMax_SF", "W"),
		p("ChaState", "State of charge", 6, "uint16", "ChaState_SF", "%"), p("ChaSt", "Charge status", 9, "enum16", "", ""),
		p("OutWRte", "Discharge rate", 10, "int16", "InOutWRte_SF", "%"), p("InWRte", "Charge rate", 11, "int16", "InOutWRte_SF", "%"),
		sf("WChaMax_SF", 16), sf("ChaState_SF", 20), sf("InOutWRte_SF", 23),
	}}
	return m
}()

// Model returns a model's layout.
func Model(id int) (ModelDef, bool) {
	m, ok := layouts[id]
	return m, ok
}

// Found is one model of a device's chain: where its ID register is, its
// length, and its data registers as read.
type Found struct {
	ID        int      `json:"id"`
	Address   int      `json:"address"` // PDU address of the model's ID register
	Length    int      `json:"length"`
	Registers []uint16 `json:"registers"`
}

// Reader reads holding registers (PDU addresses), as many as they are.
type Reader func(addr, count uint16) ([]uint16, error)

// WalkChain finds the "SunS" marker at base and reads every model to the
// end marker (at most 50 models).
func WalkChain(read Reader, base uint16) ([]Found, error) {
	m, err := read(base, 2)
	if err != nil {
		return nil, err
	}
	if len(m) != 2 || m[0] != marker0 || m[1] != marker1 {
		return nil, fmt.Errorf("no SunS marker at %d", base)
	}
	addr := int(base) + 2
	var out []Found
	for i := 0; i < 50; i++ {
		if addr+2 > 65536 {
			return out, fmt.Errorf("the chain runs past register 65535")
		}
		h, err := read(uint16(addr), 2)
		if err == nil && len(h) != 2 {
			err = fmt.Errorf("%d registers instead of 2", len(h))
		}
		if err != nil {
			return out, fmt.Errorf("model header at %d: %w", addr, err)
		}
		if h[0] == endID {
			return out, nil
		}
		id, length := int(h[0]), int(h[1])
		if addr+2+length > 65536 {
			return out, fmt.Errorf("model %d at %d: length %d runs past register 65535", id, addr, length)
		}
		regs, err := read(uint16(addr+2), uint16(length))
		if err == nil && len(regs) != length {
			err = fmt.Errorf("%d registers instead of %d", len(regs), length)
		}
		if err != nil {
			return out, fmt.Errorf("model %d at %d: %w", id, addr, err)
		}
		out = append(out, Found{ID: id, Address: addr, Length: length, Registers: regs})
		addr += 2 + length
	}
	return out, fmt.Errorf("more than 50 models: the end marker was not found")
}

// Value is a point as read.
type Value struct {
	Model   int     `json:"model"`
	Point   string  `json:"point"`
	Label   string  `json:"label"`
	Type    string  `json:"type"`
	Units   string  `json:"units"`
	Address int     `json:"address"` // PDU address of the point's first register
	Raw     float64 `json:"raw"`
	SF      int     `json:"sf"`
	Value   float64 `json:"value"`
	Text    string  `json:"text,omitempty"`
	// Implemented is false when the device sends the "not implemented"
	// value for the point.
	Implemented bool `json:"implemented"`
}

// Decode reads a model's known points; scale factors are applied.
func Decode(f *Found) ([]Value, error) {
	def, ok := layouts[f.ID]
	if !ok {
		return nil, fmt.Errorf("model %d is not one this package reads", f.ID)
	}
	if f.Length < minLength(&def) || len(f.Registers) < minLength(&def) {
		return nil, fmt.Errorf("model %d of length %d: its points need %d", f.ID, f.Length, minLength(&def))
	}
	sfs := map[string]int{}
	sfOK := map[string]bool{}
	for _, pd := range def.Points {
		if pd.Type == "sunssf" {
			raw := f.Registers[pd.Offset]
			sfs[pd.Name] = int(int16(raw))
			sfOK[pd.Name] = raw != 0x8000 && int16(raw) >= -10 && int16(raw) <= 10
		}
	}
	var out []Value
	for _, pd := range def.Points {
		if pd.Type == "sunssf" {
			continue
		}
		r := f.Registers[pd.Offset : pd.Offset+pd.Size]
		v := Value{Model: f.ID, Point: pd.Name, Label: pd.Label, Type: pd.Type, Units: pd.Units,
			Address: f.Address + 2 + pd.Offset, Implemented: true}
		switch pd.Type {
		case "string":
			b := make([]byte, 0, 2*len(r))
			for _, x := range r {
				b = binary.BigEndian.AppendUint16(b, x)
			}
			v.Text = strings.TrimRight(string(b), "\x00 ")
			v.Implemented = v.Text != ""
		case "uint16", "enum16", "bitfield16":
			v.Raw = float64(r[0])
			v.Implemented = r[0] != 0xFFFF
		case "int16":
			v.Raw = float64(int16(r[0]))
			v.Implemented = r[0] != 0x8000
		case "uint32", "bitfield32":
			x := uint32(r[0])<<16 | uint32(r[1])
			v.Raw = float64(x)
			v.Implemented = x != 0xFFFFFFFF
		case "acc32":
			x := uint32(r[0])<<16 | uint32(r[1])
			v.Raw = float64(x)
			v.Implemented = x != 0
		case "float32":
			x := math.Float32frombits(uint32(r[0])<<16 | uint32(r[1]))
			v.Raw = float64(x)
			v.Implemented = !math.IsNaN(float64(x))
		}
		v.Value = v.Raw
		if pd.SF != "" {
			if !sfOK[pd.SF] {
				v.Implemented = false
			} else {
				v.SF = sfs[pd.SF]
				v.Value = v.Raw * math.Pow10(v.SF)
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func minLength(def *ModelDef) int {
	n := 0
	for _, pd := range def.Points {
		if e := pd.Offset + pd.Size; e > n {
			n = e
		}
	}
	return n
}

// types are what the points are as a tag, and the raw value that says that the
// device does not have the point: past it the tag is bad. Strings and bit
// fields make no tag.
var types = map[string]struct {
	tag       string
	low, high float64
}{
	"int16":   {"INT", math.MinInt16 + 1, 0},
	"uint16":  {"UINT", 0, math.MaxUint16 - 1},
	"enum16":  {"UINT", 0, math.MaxUint16 - 1},
	"uint32":  {"UDINT", 0, math.MaxUint32 - 1},
	"acc32":   {"UDINT", 0, 0},
	"float32": {"REAL", 0, 0}, // a NaN, which is bad by itself
}

// settable are the models whose points are settings and commands; the others
// are measurements and nameplates, and a write to them is refused.
var settable = map[int]bool{121: true, 123: true, 124: true}

// TagFor is the Modbus tag that reads a point: its six-digit address, as the
// gateway counts (zero-based or not), its type, its unit and its scale factor,
// which is a conversion of the whole range of the type. The caller gives it a
// gateway and a name.
func TagFor(v *Value, zeroBased bool) (models.Tag, bool) {
	first := 400001
	if zeroBased {
		first = 400000
	}
	typ, ok := types[v.Type]
	if !ok {
		return models.Tag{}, false
	}
	t := models.NewTag(0, strconv.Itoa(first+v.Address), "", typ.tag)
	t.Description, t.EuUnit = v.Label, v.Units
	t.ByteOrder = "ABCD" // of every SunSpec device, whatever the gateway's is
	if typ.low != 0 {
		t.RawFaultLow = &typ.low
	}
	if typ.high != 0 {
		t.RawFaultHigh = &typ.high
	}
	if v.SF != 0 {
		dt, _ := models.ParseDataType(typ.tag)
		factor := math.Pow10(v.SF)
		t.ScalingEnabled, t.ScalingClamp = true, false
		t.ScalingRawMin, t.ScalingRawMax = dt.Min, dt.Max
		t.ScalingEuMin, t.ScalingEuMax = dt.Min*factor, dt.Max*factor
	}
	if v.Type != "float32" {
		t.EuDecimals = max(0, -v.SF)
	}
	if !settable[v.Model] {
		t.WriteAccess = models.WriteAccessNone
	}
	return t, true
}

// Summary describes a device from its chain: the common model's identity
// and the models present.
type Summary struct {
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Serial       string `json:"serial"`
	Version      string `json:"version"`
	Models       []int  `json:"models"`
}

// Summarize reads a chain's identity.
func Summarize(chain []Found) Summary {
	var s Summary
	for i := range chain {
		s.Models = append(s.Models, chain[i].ID)
		if chain[i].ID != 1 {
			continue
		}
		vals, err := Decode(&chain[i])
		if err != nil {
			continue
		}
		for k := range vals {
			v := &vals[k]
			switch v.Point {
			case "Mn":
				s.Manufacturer = v.Text
			case "Md":
				s.Model = v.Text
			case "SN":
				s.Serial = v.Text
			case "Vr":
				s.Version = v.Text
			}
		}
	}
	return s
}

// MonitoringPoints are the points a PV plant's tags are made of when an
// import names a model but no points.
var MonitoringPoints = map[int][]string{
	101: {"W", "WH", "A", "PhVphA", "Hz", "DCW", "DCV", "TmpCab", "St"},
	102: {"W", "WH", "A", "PhVphA", "PhVphB", "Hz", "DCW", "DCV", "TmpCab", "St"},
	103: {"W", "WH", "A", "PhVphA", "PhVphB", "PhVphC", "Hz", "VAr", "PF", "DCW", "DCV", "TmpCab", "St"},
	111: {"W", "WH", "A", "PhVphA", "Hz", "DCW", "DCV", "TmpCab", "St"},
	112: {"W", "WH", "A", "PhVphA", "PhVphB", "Hz", "DCW", "DCV", "TmpCab", "St"},
	113: {"W", "WH", "A", "PhVphA", "PhVphB", "PhVphC", "Hz", "VAr", "PF", "DCW", "DCV", "TmpCab", "St"},
	120: {"WRtg"},
	121: {"WMax"},
	123: {"WMaxLimPct", "WMaxLim_Ena", "Conn"},
	124: {"ChaState", "ChaSt", "WChaMax"},
	201: {"W", "Hz", "PhV", "TotWhExp", "TotWhImp"},
	202: {"W", "Hz", "PhV", "TotWhExp", "TotWhImp"},
	203: {"W", "WphA", "WphB", "WphC", "Hz", "PhV", "PF", "TotWhExp", "TotWhImp"},
	204: {"W", "WphA", "WphB", "WphC", "Hz", "PPV", "PF", "TotWhExp", "TotWhImp"},
}
