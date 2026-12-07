package sunspec

import (
	"fmt"
	"math"
	"testing"
)

// image builds a device's holding registers: SunS at 40000, the common
// model, a three-phase inverter with scale factors, a float inverter, a
// meter, the end marker.
func image() map[uint16]uint16 {
	regs := map[uint16]uint16{}
	addr := uint16(40000)
	put := func(v ...uint16) {
		for _, x := range v {
			regs[addr] = x
			addr++
		}
	}
	putStr := func(s string, n int) {
		b := make([]byte, 2*n)
		copy(b, s)
		for i := 0; i < n; i++ {
			put(uint16(b[2*i])<<8 | uint16(b[2*i+1]))
		}
	}
	put(0x5375, 0x6e53)
	put(1, 66)
	putStr("Fronius", 16)
	putStr("Symo 10.0-3-M", 16)
	putStr("", 8)
	putStr("1.2.3", 8)
	putStr("SN123456", 16)
	put(1, 0)
	// 103: A=1234 (SF -2: 12.34 A), V=2301 (SF -1), W=8500 (SF 0), Hz=5001 (SF -2), WH=123456789 (SF 0)
	inv := make([]uint16, 50)
	inv[0], inv[4] = 1234, uint16(0xFFFE)                               // A_SF = -2
	inv[8], inv[9], inv[10], inv[11] = 2301, 2302, 2303, uint16(0xFFFF) // V_SF = -1
	inv[12], inv[13] = 8500, 0
	inv[14], inv[15] = 5001, uint16(0xFFFE)
	inv[16], inv[17] = 0x8000, 0                // VA not implemented
	inv[20], inv[21] = neg(950), uint16(0xFFFE) // PF -9.5 %? -950 * 10^-2
	inv[22], inv[23], inv[24] = uint16(123456789>>16), uint16(123456789&0xFFFF), 0
	inv[36] = 4 // MPPT
	put(103, 50)
	put(inv...)
	// 113: W = 3200.5 as float
	fl := make([]uint16, 60)
	bits := math.Float32bits(3200.5)
	fl[20], fl[21] = uint16(bits>>16), uint16(bits)
	fl[22], fl[23] = 0x7FC0, 0 // Hz NaN: not implemented
	put(113, 60)
	put(fl...)
	// 203: W = -1500 (SF 0), TotWhExp = 5000 (SF 3: 5 MWh)
	m := make([]uint16, 105)
	m[16], m[20] = neg(1500), 0
	m[36], m[37], m[52] = 0, 5000, 3
	put(203, 105)
	put(m...)
	put(0xFFFF, 0)
	return regs
}

func reader(regs map[uint16]uint16) (Reader, *int) {
	calls := 0
	return func(addr, n uint16) ([]uint16, error) {
		calls++
		if n > 125 {
			return nil, fmt.Errorf("asked %d registers", n)
		}
		out := make([]uint16, n)
		for i := range out {
			v, ok := regs[addr+uint16(i)]
			if !ok {
				return nil, fmt.Errorf("illegal data address %d", addr+uint16(i))
			}
			out[i] = v
		}
		return out, nil
	}, &calls
}

//nolint:gocyclo // every model and point checked in one walk
func TestWalkAndDecode(t *testing.T) {
	read, _ := reader(image())
	if _, err := WalkChain(read, 0); err == nil {
		t.Fatal("found a chain at 0")
	}
	chain, err := WalkChain(read, 40000)
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 4 || chain[0].ID != 1 || chain[1].ID != 103 || chain[1].Address != 40070 || chain[3].ID != 203 {
		t.Fatalf("chain %+v", chain)
	}
	s := Summarize(chain)
	if s.Manufacturer != "Fronius" || s.Model != "Symo 10.0-3-M" || s.Serial != "SN123456" || s.Version != "1.2.3" {
		t.Fatalf("summary %+v", s)
	}
	vals, err := Decode(&chain[1])
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Value{}
	for _, v := range vals {
		got[v.Point] = v
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	for name, want := range map[string]float64{"A": 12.34, "PhVphA": 230.1, "W": 8500, "Hz": 50.01, "WH": 123456789, "PF": -9.5, "St": 4} {
		if v := got[name]; !v.Implemented || !near(v.Value, want) {
			t.Errorf("%s = %+v, want %v", name, v, want)
		}
	}
	if got["VA"].Implemented {
		t.Error("VA 0x8000 read as implemented")
	}
	if got["W"].Address != 40072+12 {
		t.Errorf("W at %d", got["W"].Address)
	}
	code, dt, f, ok := TagFor(&[]Value{got["A"]}[0], true)
	if !ok || code != fmt.Sprint(400000+40072) || dt != "INT" || !near(f, 0.01) {
		t.Errorf("A tag %s %s %v", code, dt, f)
	}
	code, dt, _, _ = TagFor(&[]Value{got["WH"]}[0], false)
	if code != fmt.Sprint(400001+40072+22) || dt != "DINT" {
		t.Errorf("WH tag %s %s", code, dt)
	}
	fv, _ := Decode(&chain[2])
	for _, v := range fv {
		if v.Point == "W" && (v.Value != 3200.5 || v.Type != "float32") {
			t.Errorf("float W %+v", v)
		}
		if v.Point == "Hz" && v.Implemented {
			t.Error("NaN Hz implemented")
		}
	}
	mv, _ := Decode(&chain[3])
	for _, v := range mv {
		if v.Point == "W" && v.Value != -1500 {
			t.Errorf("meter W %+v", v)
		}
		if v.Point == "TotWhExp" && v.Value != 5e6 {
			t.Errorf("meter export %+v", v)
		}
	}
	for id, pts := range MonitoringPoints {
		def, ok := Model(id)
		if !ok {
			t.Fatalf("model %d", id)
		}
		names := map[string]bool{}
		for _, pd := range def.Points {
			names[pd.Name] = true
			if pd.SF != "" {
				found := false
				for _, q := range def.Points {
					found = found || (q.Name == pd.SF && q.Type == "sunssf")
				}
				if !found {
					t.Errorf("model %d point %s: no scale factor %s", id, pd.Name, pd.SF)
				}
			}
		}
		for _, n := range pts {
			if !names[n] {
				t.Errorf("model %d has no %s", id, n)
			}
		}
		if minLength(&def) > def.Length {
			t.Errorf("model %d points run past its length", id)
		}
	}
}

func TestBrokenChains(t *testing.T) {
	regs := image()
	delete(regs, 40000+2+2+66+2+10) // a hole in the inverter
	read, _ := reader(regs)
	chain, err := WalkChain(read, 40000)
	if err == nil || len(chain) != 1 {
		t.Fatalf("a broken model went through: %d %v", len(chain), err)
	}
	short := Found{ID: 103, Length: 10, Registers: make([]uint16, 10)}
	if _, err := Decode(&short); err == nil {
		t.Fatal("a short model decoded")
	}
	if _, err := Decode(&Found{ID: 999}); err == nil {
		t.Fatal("an unknown model decoded")
	}
}

func neg(v uint16) uint16 { return ^v + 1 }
