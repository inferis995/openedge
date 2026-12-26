package s7

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/s7/s7sim"
)

func newPLC(t *testing.T) (*s7sim.PLC, *Client) {
	t.Helper()
	p, err := s7sim.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.Complain = t.Errorf
	c := NewClient(Config{Host: "127.0.0.1", Port: p.Port(), Slot: 1, Timeout: time.Second})
	t.Cleanup(func() { c.Close(); p.Close() })
	return p, c
}

func item(t *testing.T, addr, typ string) Item {
	t.Helper()
	a, err := ParseAddress(addr)
	if err != nil {
		t.Fatal(err)
	}
	dt, ok := models.ParseDataType(typ)
	if !ok {
		t.Fatalf("%s is not a type", typ)
	}
	if err := a.Check(dt); err != nil {
		t.Fatalf("%s as %s: %v", addr, typ, err)
	}
	return Item{a, dt}
}

func connect(t *testing.T, c *Client) {
	t.Helper()
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestReadsEveryType(t *testing.T) {
	p, c := newPLC(t)
	db := p.Memory(areaDB, 1, 100)
	binary.BigEndian.PutUint32(db, math.Float32bits(21.5))
	copy(db[4:], "\xFB\x2E\xC3\x50\xFF\xFE\xEE\x90\xEE\x6B\x28\x00")
	binary.BigEndian.PutUint64(db[16:], math.Float64bits(math.Pi))
	copy(db[24:], "\xFF\xDF\xFF\xFF\xFF\xFF\xFF\xFF\xFF\xFF\xFF\xFF\xFF\xFF\xFF\xFF")
	copy(db[40:], []byte{0b1000, 200})
	copy(db[50:], "\x14\x05Citt\xE0?")
	copy(p.Memory(areaMerkers, 0, 20)[10:], "\x00\x4D")
	p.Memory(areaInputs, 0, 2)[0] = 1
	copy(p.Memory(areaTimers, 0, 10)[2:], "\x21\x23")
	copy(p.Memory(areaCounters, 0, 10)[4:], "\x01\x50")
	connect(t, c)
	want := []struct {
		addr, typ string
		value     interface{}
	}{
		{"DB1.DBD0", "REAL", float32(21.5)}, {"DB1.DBW4", "INT", int16(-1234)}, {"DB1.DBW6", "UINT", uint16(50000)},
		{"DB1.DBD8", "DINT", int32(-70000)}, {"DB1.DBD12", "UDINT", uint32(4000000000)}, {"DB1.DBL16", "LREAL", math.Pi},
		{"DB1.DBL24", "LINT", int64(-9007199254740993)}, {"DB1.DBL32", "ULINT", uint64(math.MaxUint64)},
		{"DB1.DBX40.3", "BOOL", true}, {"DB1.DBX40.2", "BOOL", false}, {"DB1.DBB41", "INT", int64(200)},
		{"DB1.STRING50", "STRING", "Città"}, {"DB1.STRING50.20", "STRING", "Città"}, {"MW10", "INT", int16(77)},
		{"I0.0", "BOOL", true}, {"E0.1", "BOOL", false}, {"T1", "REAL", 123.0}, {"Z2", "INT", 150.0},
	}
	items := make([]Item, len(want))
	for i, w := range want {
		items[i] = item(t, w.addr, w.typ)
	}
	plan := NewPlan(items)
	for range 2 {
		got, err := c.Read(plan)
		if err != nil {
			t.Fatal(err)
		}
		for i, w := range want {
			if got[i].Err != nil || got[i].Value != w.value {
				t.Errorf("%s as %s = %v (%v), want %v", w.addr, w.typ, got[i].Value, got[i].Err, w.value)
			}
		}
	}
}

// 700 reals one after the other are 2800 bytes: 13 messages of a controller
// that takes 240 bytes, not 700.
func TestReadsInBlocks(t *testing.T) {
	p, c := newPLC(t)
	db := p.Memory(areaDB, 2, 2800)
	items := make([]Item, 700)
	for i := range items {
		binary.BigEndian.PutUint32(db[i*4:], math.Float32bits(float32(i)*1.5))
		items[i] = Item{Address{Area: areaDB, DB: 2, Byte: i * 4, Width: widthDouble}, item(t, "MD0", "REAL").Type}
	}
	connect(t, c)
	got, err := c.Read(NewPlan(items))
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if got[i].Value != float32(i)*1.5 {
			t.Fatalf("value %d = %v (%v)", i, got[i].Value, got[i].Err)
		}
	}
	if p.Requests > 13 {
		t.Errorf("%d requests for 2800 bytes", p.Requests)
	}
}

// An address past the end of its data block is refused by itself: the others
// of the block keep their values, and the next scans do not try again what
// has already failed together.
func TestOneWrongAddress(t *testing.T) {
	p, c := newPLC(t)
	copy(p.Memory(areaDB, 1, 10), "\x00\x07")
	connect(t, c)
	plan := NewPlan([]Item{item(t, "DB1.DBW0", "INT"), item(t, "DB1.DBW8", "INT"), item(t, "DB1.DBW10", "INT"), item(t, "DB7.DBW0", "INT")})
	for round := range 2 {
		p.Requests = 0
		got, err := c.Read(plan)
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Value != int16(7) || got[1].Value != int16(0) || got[0].Err != nil || got[1].Err != nil {
			t.Errorf("the good addresses came back as %+v", got[:2])
		}
		if got[2].Err != (ItemError{5}) || got[3].Err != (ItemError{10}) {
			t.Errorf("the wrong addresses came back as %+v", got[2:])
		}
		if want := 2 - round; p.Requests != want {
			t.Errorf("round %d took %d requests, want %d", round, p.Requests, want)
		}
	}
}

// A run that is refused is read item by item only as long as that says
// something: a data block that is there again, or that was only being loaded,
// does not leave the gateway asking for one tag at a time.
func TestARunRecovers(t *testing.T) {
	p, c := newPLC(t)
	p.Memory(areaDB, 1, 200)
	var items []Item
	for i := range 1600 {
		items = append(items, item(t, fmt.Sprintf("DB1.DBX%d.%d", i/8, i%8), "BOOL"))
	}
	connect(t, c)
	plan := NewPlan(items)
	now := time.Now()
	plan.now = func() time.Time { return now }
	scan := func(good int) (requests int) {
		t.Helper()
		p.Lock()
		p.Requests = 0
		p.Unlock()
		got, err := c.Read(plan)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for i := range got {
			if got[i].Err == nil && got[i].Value == false {
				n++
			}
		}
		if n != good {
			t.Errorf("%d good values, want %d", n, good)
		}
		p.Lock()
		defer p.Unlock()
		return p.Requests
	}
	resize := func(size int) {
		p.Lock()
		defer p.Unlock()
		p.Resize(areaDB, 1, size)
	}
	if n := scan(1600); n != 1 {
		t.Errorf("%d requests for 200 bytes", n)
	}
	resize(150) // being loaded
	scan(1200)
	if n := scan(1200); n != 1 {
		t.Errorf("%d requests while a quarter of the tags is not there", n)
	}
	resize(200)
	if n := scan(1600); n != 1 {
		t.Errorf("%d requests once the block is whole again", n)
	}
	resize(0) // deleted
	scan(0)
	for range 10 {
		if n := scan(0); n != 1 {
			t.Fatalf("%d requests for a block that is not there", n)
		}
	}
	resize(200)
	if n := scan(1600); n != 1 {
		t.Errorf("%d requests when it is there again", n)
	}
	resize(100) // for the first request only: nobody's fault
	now = now.Add(lookAgain)
	p.Lock()
	p.After = func() {
		p.Resize(areaDB, 1, 200)
		p.After = nil
	}
	p.Unlock()
	if n := scan(1600); n < 80 {
		t.Errorf("%d requests for 1600 tags one by one", n)
	}
	scan(1600)
	now = now.Add(firstRest)
	scan(1600)
	if n := scan(1600); n != 1 {
		t.Errorf("%d requests after a while", n)
	}
	resize(8) // another one, shorter: some of the tags are found in time
	scan(64)
	resize(0)
	scan(0)
	resize(8)
	now = now.Add(lookAgain)
	if _, err := c.Read(plan); err != nil {
		t.Fatal(err)
	}
	scan(64)
	if n := scan(64); n != 1 {
		t.Errorf("%d requests for eight bytes", n)
	}
}

// A STRING as a controller declares it when nobody says how long it is is
// longer than a message of a small one.
func TestLongStrings(t *testing.T) {
	p, c := newPLC(t)
	db := p.Memory(areaDB, 1, 600)
	text := strings.Repeat("0123456789", 25) + "abcd"
	copy(db[10:], "\xFE\xFE"+text)
	copy(db[300:], "\x04\x04uno!")
	copy(db[590:], "\x02\x02OK")
	connect(t, c)
	plan := NewPlan([]Item{item(t, "DB1.STRING10", "STRING"), item(t, "DB1.STRING10.254", "STRING"), item(t, "DB1.STRING300", "STRING"),
		item(t, "DB1.STRING590", "STRING"), item(t, "DB1.DBW599", "INT"), item(t, "DB1.DBW588", "INT")})
	read := func(want ...interface{}) {
		t.Helper()
		got, err := c.Read(plan)
		if err != nil {
			t.Fatal(err)
		}
		for i, w := range want {
			if got[i].Value != w && (w != nil || got[i].Err == nil) {
				t.Errorf("item %d is %v (%v), want %v", i, got[i].Value, got[i].Err, w)
			}
		}
	}
	read(text, text, "uno!", "OK", nil, int16(0)) // at the first scan, next to an address that is not there
	read(text, text, "uno!", "OK", nil, int16(0))
	p.Lock()
	copy(db[300:], "\x14\x08in tutto")
	p.Unlock()
	if _, err := c.Read(plan); err != nil {
		t.Fatal(err)
	}
	read(text, text, "in tutto", "OK", nil, int16(0)) // made longer in the program
}

func TestWritesEveryType(t *testing.T) {
	p, c := newPLC(t)
	db := p.Memory(areaDB, 1, 100)
	db[41], db[50] = 0b10100000, 20
	connect(t, c)
	for _, w := range []struct {
		addr, typ   string
		value, want interface{}
	}{
		{"DB1.DBD0", "REAL", 99.25, float32(99.25)}, {"DB1.DBW4", "INT", -5.0, int16(-5)}, {"DB1.DBW6", "UINT", 65535.0, uint16(65535)},
		{"DB1.DBD8", "DINT", -2147483648.0, int32(math.MinInt32)}, {"DB1.DBD12", "UDINT", 4294967295.0, uint32(math.MaxUint32)},
		{"DB1.DBL16", "LREAL", 2.5, 2.5}, {"DB1.DBL24", "LINT", int64(9007199254740993), int64(9007199254740993)},
		{"DB1.DBL32", "ULINT", "18446744073709551615", uint64(math.MaxUint64)}, {"DB1.DBX41.2", "BOOL", true, true},
		{"DB1.DBX41.7", "BOOL", 0.0, false}, {"DB1.DBB42", "INT", 255.0, int64(255)}, {"DB1.STRING50", "STRING", "Città", "Città"},
	} {
		it := item(t, w.addr, w.typ)
		if err := c.Write(it, w.value); err != nil {
			t.Errorf("%s = %v: %v", w.addr, w.value, err)
			continue
		}
		if got, err := c.Read(NewPlan([]Item{it})); err != nil || got[0].Value != w.want {
			t.Errorf("%s reads back %+v (%v), want %v", w.addr, got, err, w.want)
		}
	}
	if db[41] != 0b00100100 {
		t.Errorf("the other bits of the byte changed: %08b", db[41])
	}
	if db[50] != 20 {
		t.Errorf("the STRING can now be %d long", db[50])
	}
}

func TestRefusesToWrite(t *testing.T) {
	p, c := newPLC(t)
	p.Memory(areaDB, 1, 60)[50] = 4
	p.Memory(areaInputs, 0, 2)
	connect(t, c)
	for _, w := range []struct {
		addr, typ string
		value     interface{}
	}{
		{"I0.0", "BOOL", true}, {"T1", "INT", 1.0}, {"C1", "INT", 1.0}, {"DB1.DBW0", "INT", 40000.0}, {"DB1.DBW0", "INT", 1.5},
		{"DB1.DBB0", "INT", 256.0}, {"DB1.DBB0", "INT", -1.0}, {"DB1.STRING50", "STRING", "troppo lungo"}, {"DB1.STRING50", "STRING", "€"},
		{"DB1.DBW60", "INT", 1.0}, {"DB2.DBW0", "INT", 1.0}, {"DB1.DBW0", "INT", nil},
	} {
		if err := c.Write(item(t, w.addr, w.typ), w.value); err == nil {
			t.Errorf("%s = %v was written", w.addr, w.value)
		}
	}
	if !c.Connected() {
		t.Error("a refused write closed the connection")
	}
}

func TestAccessRefusedByTheController(t *testing.T) {
	p, c := newPLC(t)
	p.Refuse = [2]byte{0x81, 0x04}
	connect(t, c)
	got, err := c.Read(NewPlan([]Item{item(t, "DB1.DBW0", "INT")}))
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Err != (PLCError{0x81, 0x04}) || !c.Connected() {
		t.Errorf("got %v, connected %v", got[0].Err, c.Connected())
	}
}

// What follows an answer that does not match its request cannot be trusted:
// the connection starts again.
func TestLosesTheConnection(t *testing.T) {
	for name, set := range map[string]func(*s7sim.PLC){
		"the answer to another request": func(p *s7sim.PLC) { p.Stale = true },
		"no answer":                     func(p *s7sim.PLC) { p.Mute = true },
	} {
		t.Run(name, func(t *testing.T) {
			p, c := newPLC(t)
			p.Memory(areaDB, 1, 10)
			connect(t, c)
			c.cfg.Timeout = 50 * time.Millisecond
			p.Lock()
			set(p)
			p.Unlock()
			plan := NewPlan([]Item{item(t, "DB1.DBW0", "INT")})
			if _, err := c.Read(plan); err == nil || c.Connected() {
				t.Fatalf("err %v, connected %v", err, c.Connected())
			}
			if _, err := c.Read(plan); err != ErrNotConnected {
				t.Errorf("reading without a connection: %v", err)
			}
			p.Lock()
			p.Stale, p.Mute = false, false
			p.Unlock()
			connect(t, c)
			if got, err := c.Read(plan); err != nil || got[0].Err != nil {
				t.Errorf("after connecting again: %+v, %v", got, err)
			}
		})
	}
}

func TestConnectionConfig(t *testing.T) {
	p, c := newPLC(t)
	for _, tc := range []struct {
		config map[string]interface{}
		tsap   uint16
	}{
		{map[string]interface{}{"host": "x", "rack": 0.0, "slot": 1.0}, 0x0101},
		{map[string]interface{}{"host": "x", "rack": "1", "slot": "2", "connection_type": "op"}, 0x0222},
		{map[string]interface{}{"host": "x", "local_tsap": "10.00", "remote_tsap": "03.00"}, 0x0300},
	} {
		cfg, err := ParseConfig(tc.config)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Host, cfg.Port = c.cfg.Host, c.cfg.Port
		client := NewClient(cfg)
		connect(t, client)
		client.Close()
		if p.TSAP != tc.tsap {
			t.Errorf("%v asks for TSAP %04X, want %04X", tc.config, p.TSAP, tc.tsap)
		}
	}
	for _, bad := range []map[string]interface{}{
		{}, {"host": "x", "slot": 99.0}, {"host": "x", "rack": "a"}, {"host": "x", "port": 0.0},
		{"host": "x", "remote_tsap": "zz"}, {"host": "x", "connection_type": "boh"},
	} {
		if _, err := ParseConfig(bad); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]Address{
		"DB10.DBX4.7":      {Area: areaDB, DB: 10, Byte: 4, Bit: 7, Width: widthBit},
		"db10,dbw4":        {Area: areaDB, DB: 10, Byte: 4, Width: widthWord},
		"%DB10.DBD 4":      {Area: areaDB, DB: 10, Byte: 4, Width: widthDouble},
		"DB1.S20.30":       {Area: areaDB, DB: 1, Byte: 20, Width: widthString, StrLen: 30},
		"M5.3":             {Area: areaMerkers, Byte: 5, Bit: 3, Width: widthBit},
		"AW2":              {Area: areaOutputs, Byte: 2, Width: widthWord},
		"EB1":              {Area: areaInputs, Byte: 1, Width: widthByte},
		"VD100":            {Area: areaDB, DB: 1, Byte: 100, Width: widthDouble},
		"T12":              {Area: areaTimers, Byte: 12, Width: widthTimer},
		"C3":               {Area: areaCounters, Byte: 3, Width: widthTimer},
		"DB65535.DBL65535": {Area: areaDB, DB: 65535, Byte: 65535, Width: widthLong},
	} {
		if got, err := ParseAddress(in); err != nil || got != want {
			t.Errorf("ParseAddress(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "DB1", "DB0.DBW0", "DB1.DBX0", "DB1.DBX0.8", "DB1.DBW0.1", "DB1.DBW10O", "DB1.DBW", "M10", "MW10.1",
		"xDB1.DBW0", "DB70000.DBW0", "DB1.DBW99999999999999999999", "DB1.STRING0.255", "Q1.9", "40001"} {
		if got, err := ParseAddress(in); err == nil {
			t.Errorf("ParseAddress(%q) = %+v", in, got)
		}
	}
	for _, tc := range [][2]string{{"DB1.DBW0", "REAL"}, {"DB1.DBD0", "INT"}, {"DB1.DBD0", "LREAL"}, {"DB1.DBX0.0", "INT"}, {"MW0", "BOOL"},
		{"MB0", "REAL"}, {"MB0", "STRING"}, {"DB1.STRING0", "INT"}, {"T1", "BOOL"}} {
		dt, _ := models.ParseDataType(tc[1])
		if err := CheckAddress(tc[0], dt); err == nil {
			t.Errorf("%s was accepted as %s", tc[0], tc[1])
		}
	}
}
