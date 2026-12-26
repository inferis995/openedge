package enip

import (
	"bytes"
	"context"
	"math"
	"net"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/enip/enipsim"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

var (
	step = &enipsim.Struct{ID: 0x111, Handle: 0x8A11, Name: "Step", Size: 8, Members: []enipsim.Member{
		{Name: "ZZZZZZZZZZStep0", Type: 0xC2}, {Name: "Active", Type: 0xC1, Bit: 0}, {Name: "Done", Type: 0xC1, Bit: 3}, {Name: "Temp", Type: 0xCA, Offset: 4}}}
	short  = enipsim.String(0x222, 0x9B22, "STRING_10", 10)
	long   = enipsim.String(0x223, 0x9B23, "STRING_9000", 9000)
	str    = enipsim.String(0xFCE, 0x0FCE, "STRING", 82)
	recipe = &enipsim.Struct{ID: 0x333, Handle: 0x8A33, Name: "Recipe", Size: 36, Members: []enipsim.Member{
		{Name: "Steps", Struct: step, Array: 2}, {Name: "Note", Struct: short, Offset: 16}, {Name: "Alarms", Type: 0xD3, Array: 1, Offset: 32}}}
)

func startPLC(t *testing.T, set func(p *enipsim.PLC)) (*enipsim.PLC, GatewayConfig) {
	t.Helper()
	p, err := enipsim.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	p.Complain = t.Errorf
	p.Tags = map[string]*enipsim.Tag{
		"speed":            {Type: 0xCA, Data: enipsim.REAL(12.3)},
		"small":            {Type: 0xC2, Data: []byte{0xFB}},
		"byte":             {Type: 0xC6, Data: []byte{0xFB}},
		"count":            {Type: 0xC4, Data: enipsim.DINT(-70000)},
		"total":            {Type: 0xC5, Data: []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x7F}},
		"energy":           {Type: 0xC9, Data: bytes.Repeat([]byte{0xFF}, 8)},
		"precise":          {Type: 0xCB, Data: []byte{0x18, 0x2D, 0x44, 0x54, 0xFB, 0x21, 0x09, 0x40}},
		"run":              {Type: 0xC1, Data: []byte{0}},
		"levels":           {Type: 0xC4, Dims: []int{2, 3}, Data: enipsim.DINT(0, 1, 2, 10, 11, 12)},
		"flags":            {Type: 0xD3, Dims: []int{3}, Data: enipsim.DINT(1, 0, 1<<5)},
		"bools":            {Type: 0xC1, Dims: []int{40}, Data: append(make([]byte, 39), 1)},
		"program:main.pos": {Type: 0xC3, Data: []byte{7, 0}},
		"recipe":           {Struct: recipe, Data: make([]byte, 36)},
		"name":             {Struct: str, Data: enipsim.Text(str, "Linea 1")},
		"code":             {Struct: short, Data: enipsim.Text(short, "abc")},
		"report":           {Struct: long, Data: enipsim.Text(long, strings.Repeat("0123456789", 900))},
	}
	p.Attributes = map[[3]uint32][]byte{
		{1, 1, 1}: {1, 0}, {1, 1, 2}: {14, 0}, {1, 1, 3}: {150, 0}, {1, 1, 4}: {33, 11}, {1, 1, 5}: {0x60, 0x31},
		{1, 1, 6}: {0xEF, 0xBE, 0xAD, 0xDE}, {1, 1, 7}: []byte("\x0B1756-L83E/B"), {0x0F, 1, 1}: {0x10, 0x27},
	}
	if set != nil {
		set(p)
	}
	host, port, _ := net.SplitHostPort(p.Addr())
	n, _ := strconv.Atoi(port)
	cfg, err := ParseGatewayConfig(map[string]interface{}{"host": host, "port": n, "timeout_ms": 500, "writes_enabled": true})
	if err != nil {
		t.Fatal(err)
	}
	return p, cfg
}

func newClient(t *testing.T, cfg *GatewayConfig) *Client {
	c := NewClient(cfg)
	t.Cleanup(c.Close)
	return c
}

func itemOf(t *testing.T, address, dataType string) Item {
	t.Helper()
	dt, ok := models.ParseDataType(dataType)
	r, err := ParsePointRef(address)
	if err == nil {
		err = r.Check(dt)
	}
	if err != nil || !ok {
		t.Fatalf("%s %s: %v", address, dataType, err)
	}
	return Item{Ref: r, Type: dt}
}

type want struct {
	address, dataType string
	value             interface{} // nil: Permanent error
}

func checkRead(t *testing.T, c *Client, wants []want) {
	t.Helper()
	items := make([]Item, len(wants))
	for i, w := range wants {
		items[i] = itemOf(t, w.address, w.dataType)
	}
	got, err := c.Read(context.Background(), items)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range wants {
		if w.value == nil {
			if !Permanent(got[i].Err) {
				t.Errorf("%s: %v %v, want an error of its address", w.address, got[i].Value, got[i].Err)
			}
			continue
		}
		if got[i].Err != nil || !reflect.DeepEqual(got[i].Value, w.value) {
			t.Errorf("%s: %v (%T) %v, want %v (%T)", w.address, got[i].Value, got[i].Value, got[i].Err, w.value, w.value)
		}
	}
}

// Every type as the controller has it, with the wrong addresses among them.
var everything = []want{
	{"Speed", "REAL", float32(12.3)}, {"Small", "INT", int64(-5)}, {"Byte", "INT", uint64(251)}, {"Count", "DINT", int64(-70000)},
	{"Total", "LINT", int64(math.MaxInt64)}, {"Energy", "ULINT", uint64(math.MaxUint64)}, {"Precise", "LREAL", math.Pi},
	{"Run", "BOOL", false}, {"Nothing", "REAL", nil}, {"Levels[1,2]", "DINT", int64(12)}, {"Levels[1,3]", "DINT", nil},
	{"Flags[0]", "BOOL", true}, {"Flags[1]", "BOOL", false}, {"Flags[69]", "BOOL", true}, {"Flags[96]", "BOOL", nil},
	{"Bools[39]", "BOOL", true}, {"Bools[1]", "BOOL", false},
	{"Program:Main.Pos", "INT", int64(7)}, {"Program:Main.Pos.1", "BOOL", true}, {"Program:Other.Pos", "INT", nil},
	{"Count.4", "BOOL", true}, {"Count.31", "BOOL", true}, {"Count.0", "BOOL", false}, {"Count.32", "BOOL", nil}, {"Speed.3", "BOOL", nil},
	{"Recipe.Steps[1].Temp", "REAL", float32(0)}, {"Recipe.Steps[1].Done", "BOOL", false}, {"Recipe", "REAL", nil}, {"Recipe", "STRING", nil},
	{"Recipe.Nothing", "REAL", nil}, {"Name", "STRING", "Linea 1"}, {"Code", "STRING", "abc"}, {"Recipe.Note", "STRING", ""},
	{"Report", "STRING", strings.Repeat("0123456789", 900)},
	// The type after the address is one more check.
	{"Speed:REAL", "REAL", float32(12.3)}, {"Speed:DINT", "DINT", nil}, {"Count:REAL", "REAL", nil}, {"Name:STRING", "STRING", "Linea 1"},
	{"Code:SHORT_STRING", "STRING", "abc"}, {"Count:STRING", "STRING", nil}, {"Count.4:BOOL", "BOOL", true}, {"Run:BOOL", "BOOL", false}, {"Run:DINT", "DINT", nil},
	{"@1/1/7", "STRING", "1756-L83E/B"}, {"@1/1/6:UDINT", "UDINT", uint64(0xDEADBEEF)}, {"@15/1/1", "UINT", uint64(10000)},
	{"@15/1/1", "REAL", nil}, {"@15/1/9", "UINT", nil},
}

func TestRead(t *testing.T) {
	for name, set := range map[string]func(p *enipsim.PLC){
		"large connection":    nil,
		"standard connection": func(p *enipsim.PLC) { p.Largest = 511 },
		"no connection":       func(p *enipsim.PLC) { p.Largest = 0 },
		"no packets":          func(p *enipsim.PLC) { p.NoPackets = true },
	} {
		t.Run(name, func(t *testing.T) {
			p, cfg := startPLC(t, set)
			c := newClient(t, &cfg)
			checkRead(t, c, everything)
			checkRead(t, c, everything)
			c.Close()
			if p.Lock(); p.Open != 0 {
				t.Error("the connection was not given back")
			}
			p.Unlock()
		})
	}
	for _, largest := range []int{0, 4000} {
		_, cfg := startPLC(t, func(p *enipsim.PLC) { p.Route, p.Largest = nil, largest })
		cfg.route = nil // not in a chassis
		checkRead(t, newClient(t, &cfg), everything)
	}
}

func TestReadsInFewMessages(t *testing.T) {
	p, cfg := startPLC(t, func(p *enipsim.PLC) {
		p.Largest = 511
		for i := range 300 {
			p.Tags["tag"+strconv.Itoa(i)] = &enipsim.Tag{Type: 0xC4, Data: enipsim.DINT(int32(i))}
		}
	})
	c := newClient(t, &cfg)
	var wants []want
	for i := range 300 {
		wants = append(wants, want{"Tag" + strconv.Itoa(i), "DINT", int64(i)})
	}
	for i := range 16 { // the bits of one word are read once
		wants = append(wants, want{"Tag5." + strconv.Itoa(i), "BOOL", 5>>i&1 == 1})
	}
	checkRead(t, c, wants)
	p.Lock()
	before := p.Requests
	p.Unlock()
	checkRead(t, c, wants)
	p.Lock()
	defer p.Unlock()
	if n := p.Requests - before; n > 14 {
		t.Errorf("%d messages of 500 bytes for 300 tags", n)
	}
}

func TestWrite(t *testing.T) {
	for name, set := range map[string]func(p *enipsim.PLC){
		"large connection": nil, "standard connection": func(p *enipsim.PLC) { p.Largest = 511 }, "no connection": func(p *enipsim.PLC) { p.Largest = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			_, cfg := startPLC(t, set)
			c := newClient(t, &cfg)
			ctx := context.Background()
			longText := strings.Repeat("abcdefgh", 1125)
			for _, w := range []want{
				{"Speed", "REAL", 21.7}, {"Small", "INT", int64(-128)}, {"Count", "DINT", int64(123456)}, {"Count.31", "BOOL", true},
				{"Total", "LINT", int64(math.MinInt64)}, {"Energy", "ULINT", uint64(math.MaxUint64 - 1)}, {"Precise", "LREAL", 0.1},
				{"Run", "BOOL", true}, {"Flags[37]", "BOOL", true}, {"Flags[0]", "BOOL", false}, {"Bools[3]", "BOOL", true}, {"Levels[0,1]", "DINT", int64(5)},
				{"Program:Main.Pos", "INT", int64(-7)}, {"Recipe.Steps[1].Done", "BOOL", true}, {"Recipe.Steps[0].Temp", "REAL", 80.5},
				{"Name", "STRING", "Città"}, {"Code", "STRING", "0123456789"}, {"Recipe.Note", "STRING", "ok"}, {"Report", "STRING", longText},
				{"@15/1/1:UINT", "UINT", int64(5000)},
			} {
				it := itemOf(t, w.address, w.dataType)
				if err := c.Write(ctx, &it, w.value); err != nil {
					t.Errorf("%s: %v", w.address, err)
					continue
				}
				r, err := c.Read(ctx, []Item{it})
				if err != nil || r[0].Err != nil || !models.SameValue(w.value, r[0].Value, w.dataType) {
					t.Errorf("%s: %v read back %+v (%v)", w.address, w.value, r, err)
				}
			}
			// The bits beside those written are as they were.
			checkRead(t, c, []want{{"Flags[69]", "BOOL", true}, {"Recipe.Steps[1].Active", "BOOL", false}, {"Bools[39]", "BOOL", true}})
			for _, w := range []struct {
				address, dataType string
				value             interface{}
				why               string
			}{
				{"Small", "INT", int64(300), "does not fit a SINT"}, {"Small", "INT", int64(-129), "SINT"}, {"Count", "REAL", 12.7, "does not fit a DINT"},
				{"Count", "LINT", int64(1) << 40, "DINT"}, {"Speed", "DINT", int64(16777217), "REAL"}, {"Run", "INT", int64(5), "BOOL"},
				{"Code", "STRING", "01234567890", "holds 10"}, {"Name", "STRING", strings.Repeat("x", 83), "holds 82"}, {"Name", "STRING", "日", "does not exist"},
				{"Nothing", "REAL", 1.0, "no such tag"}, {"Recipe", "REAL", 1.0, "structure"}, {"@1/1/1:UINT", "UINT", int64(1), "can only be read"},
				{"@15/1/1:UDINT", "UDINT", int64(1), "longer"}, {"Speed:DINT", "DINT", int64(5), "is a REAL, not a DINT"},
			} {
				it := itemOf(t, w.address, w.dataType)
				if err := c.Write(ctx, &it, w.value); err == nil || !strings.Contains(err.Error(), w.why) {
					t.Errorf("%s = %v: %v, want %q", w.address, w.value, err, w.why)
				}
			}
		})
	}
}

// A program is downloaded while the driver runs: tags change type, an array of
// words becomes one of BOOLs. With the connection kept, and closed.
func TestProgramChanged(t *testing.T) {
	p, cfg := startPLC(t, nil)
	c := newClient(t, &cfg)
	checkRead(t, c, []want{{"Count", "LREAL", int64(-70000)}, {"Flags[69]", "BOOL", true}, {"Speed", "REAL", float32(12.3)}})
	p.Lock()
	p.Tags["count"] = &enipsim.Tag{Type: 0xCA, Data: enipsim.REAL(1.5)}
	p.Tags["flags"] = &enipsim.Tag{Type: 0xC1, Dims: []int{96}, Data: append(make([]byte, 69), append([]byte{1}, make([]byte, 26)...)...)}
	delete(p.Tags, "speed")
	p.Unlock()
	count := itemOf(t, "Count", "LREAL")
	if err := c.Write(context.Background(), &count, 2.5); err != nil {
		t.Errorf("writing a tag whose type was changed: %v", err)
	}
	checkRead(t, c, []want{{"Count", "LREAL", float32(2.5)}, {"Flags[69]", "BOOL", true}, {"Flags[68]", "BOOL", false}, {"Speed", "REAL", nil}})
	p.Lock()
	p.Tags["speed"] = &enipsim.Tag{Type: 0xCA, Data: enipsim.REAL(3)}
	p.Unlock()
	checkRead(t, c, []want{{"Speed", "REAL", float32(3)}})
	p.Hang()
	if _, err := c.Read(context.Background(), []Item{itemOf(t, "Speed", "REAL")}); !Lost(err) {
		t.Errorf("the connection was closed: %v", err)
	}
	checkRead(t, c, []want{{"Speed", "REAL", float32(3)}})
}

func TestStates(t *testing.T) {
	p, cfg := startPLC(t, func(p *enipsim.PLC) { p.State = 0x10 })
	r, err := newClient(t, &cfg).Read(context.Background(), []Item{itemOf(t, "Speed", "REAL"), itemOf(t, "Count", "DINT")})
	if err != nil || r[0].Err == nil || Permanent(r[0].Err) || r[1].Err == nil {
		t.Errorf("a controller in a state that does not allow it: %+v %v", r, err)
	}
	set := func(f func()) { p.Lock(); f(); p.Unlock() }
	for name, fault := range map[string]func(){
		"check the slot":  func() { p.Empty = true },
		"timeout":         func() { p.Mute = true },
		"another request": func() { p.Stale = true },
	} {
		set(func() { p.State, p.Empty, p.Mute, p.Stale = 0, false, false, false; fault() })
		start := time.Now()
		_, err := newClient(t, &cfg).Read(context.Background(), []Item{itemOf(t, "Speed", "REAL")})
		if !Lost(err) || !strings.Contains(err.Error(), name) || time.Since(start) > 2*time.Second {
			t.Errorf("%s: %v after %s", name, err, time.Since(start))
		}
	}
	// Whoever stops the driver does not wait for the controller.
	set(func() { p.Mute, p.Stale = true, false })
	cfg.Timeout = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := newClient(t, &cfg).Read(ctx, []Item{itemOf(t, "Speed", "REAL")}); err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("cancelled: %v after %s", err, time.Since(start))
	}
}

// A structure found first deep inside another, where the list stops, is whole
// where it is not deep.
func TestDeepStructures(t *testing.T) {
	_, cfg := startPLC(t, func(p *enipsim.PLC) {
		inner := &enipsim.Struct{ID: 0x500, Handle: 0x500, Name: "L7", Size: 4, Members: []enipsim.Member{{Name: "V", Type: 0xC4}}}
		p.Tags = map[string]*enipsim.Tag{}
		for i := 6; i >= 0; i-- {
			inner = &enipsim.Struct{ID: 0x500 + uint16(7-i), Handle: 0x500 + uint16(7-i), Name: "L" + strconv.Itoa(i), Size: 4,
				Members: []enipsim.Member{{Name: "Sub", Struct: inner}}}
			if i == 4 {
				p.Tags["z"] = &enipsim.Tag{Struct: inner, Data: make([]byte, 4)}
			}
		}
		p.Tags["a"] = &enipsim.Tag{Struct: inner, Data: make([]byte, 4)}
	})
	tags, err := newClient(t, &cfg).ListTags(context.Background())
	if err != nil || len(tags) != 2 {
		t.Fatalf("%+v: %v", tags, err)
	}
	for i := range tags {
		leaves := tags[i].Leaves()
		if strings.EqualFold(tags[i].Name, "z") && (len(leaves) != 1 || !strings.EqualFold(leaves[0].Path, "z.Sub.Sub.Sub.V")) {
			t.Errorf("the tag has %+v", leaves)
		}
	}
}

func TestIdentityAndTags(t *testing.T) {
	p, cfg := startPLC(t, func(p *enipsim.PLC) { p.Largest = 511 })
	c := newClient(t, &cfg)
	id, err := c.ReadIdentity(context.Background())
	if err != nil || id != (Identity{1, "Rockwell Automation/Allen-Bradley", "1756-L83E/B", "33.011", "DEADBEEF"}) {
		t.Errorf("%+v %v", id, err)
	}
	tags, err := c.ListTags(context.Background())
	if err != nil || len(tags) != len(p.Tags) {
		t.Fatalf("%d tags of %d: %v", len(tags), len(p.Tags), err)
	}
	leaves := map[string]Type{}
	for i := range tags {
		for _, l := range tags[i].Leaves() {
			leaves[strings.ToLower(l.Path)] = l.Type
		}
	}
	for path, typ := range map[string]Type{"speed": TypeREAL, "energy": TypeULINT, "levels[0,0]": TypeDINT, "flags[0]": TypeBOOL, "name": TypeSTRING,
		"code": TypeSTRING, "program:main.pos": TypeINT, "recipe.steps[0].temp": TypeREAL, "recipe.steps[0].done": TypeBOOL,
		"recipe.note": TypeSTRING, "recipe.alarms[0]": TypeBOOL} {
		if leaves[path] != typ {
			t.Errorf("%s is a %s, want %s", path, leaves[path], typ)
		}
	}
	// Whatever is offered can be read.
	var wants []Item
	for path, typ := range leaves {
		wants = append(wants, itemOf(t, path, DataTypeFor(typ)))
	}
	got, err := c.Read(context.Background(), wants)
	for i := range got {
		if got[i].Err != nil {
			t.Errorf("%s: %v", wants[i].Ref.Code(), got[i].Err)
		}
	}
	if err != nil || len(leaves) < 17 {
		t.Errorf("%d values: %v", len(leaves), err)
	}
}
