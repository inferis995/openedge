package modbus

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modbus/modbussim"
)

func start(t *testing.T, u *modbussim.Unit, set ...func(*modbussim.Line, *Config)) (*modbussim.Line, *Client) {
	t.Helper()
	l := modbussim.New(u)
	l.Complain = t.Errorf
	cfg := Config{Host: "127.0.0.1", Unit: 1, Order: "ABCD", MaxRegisters: 125, MaxGap: 10, Timeout: 150 * time.Millisecond}
	for _, f := range set {
		f(l, &cfg)
	}
	l.Frames = cfg.RTU
	if err := l.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	cfg.Port = l.Port()
	c := NewClient(&cfg)
	t.Cleanup(func() { c.Close(); l.Close() })
	return l, c
}

func overRTU(_ *modbussim.Line, c *Config) { c.RTU = true }

// ints are items of an INT each.
func ints(t *testing.T, addresses ...string) []Item {
	t.Helper()
	items := make([]Item, len(addresses))
	for i, a := range addresses {
		items[i] = *item(t, a, "INT")
	}
	return items
}

func holding(from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("HR%d", i+1))
	}
	return out
}

// values are the results as text: a number, or what is wrong.
func values(t *testing.T, c *Client, p *Plan) []string {
	t.Helper()
	out := make([]string, len(p.items))
	err := c.Read(t.Context(), p, func(i int, r Result) {
		if out[i] != "" {
			t.Errorf("item %d was reported twice", i)
		}
		var e Exception
		switch {
		case errors.As(r.Err, &e):
			out[i] = fmt.Sprintf("exception %d", e.Code)
		case silence(r.Err):
			out[i] = "silent"
		case wrong(r.Err):
			out[i] = "wrong"
		default:
			out[i] = fmt.Sprint(r.Value)
		}
	})
	if err != nil {
		t.Fatalf("the whole reading failed: %v", err)
	}
	return out
}

func readErr(t *testing.T, c *Client, p *Plan) error {
	t.Helper()
	return c.Read(t.Context(), p, func(int, Result) {})
}

func wantAsked(t *testing.T, l *modbussim.Line, what string, want ...string) {
	t.Helper()
	if got := l.Asked(); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: asked %q, want %q", what, got, want)
	}
}

func TestBlocks(t *testing.T) {
	u := modbussim.NewUnit(1000)
	for i := 0; i < 3000; i++ {
		u.Coils[i] = i%2 == 0
	}
	l, c := start(t, u)

	// 160 bits of status words are ten registers: the 16 bits of a register
	// were 16 requests, because their distance was worked out in 16 bits and
	// was 65535 between two bits of the same one.
	var bits []Item
	for w := 0; w < 10; w++ {
		for b := 0; b < 16; b++ {
			bits = append(bits, *item(t, fmt.Sprintf("%d.%d", 40101+w, b), "BOOL"))
		}
	}
	u.Holding[100], u.Holding[109] = 0x0001, 0x8000
	got := values(t, c, c.NewPlan(bits))
	wantAsked(t, l, "the bits of ten words", "1/fc3 100+10")
	for i, v := range got {
		if want := i == 0 || i == 159; v != fmt.Sprint(want) {
			t.Errorf("bit %d of word %d is %s", i%16, i/16, v)
		}
	}

	// Near ones together, whatever the order they come in and their size; far
	// ones, and those beyond what a request can ask, apart.
	values(t, c, c.NewPlan([]Item{*item(t, "40050", "LREAL"), *item(t, "40001", "INT"), *item(t, "40002", "REAL"), *item(t, "40014", "INT"),
		*item(t, "40002.30", "STRING")}))
	wantAsked(t, l, "a gap of ten and one of more", "1/fc3 0+16", "1/fc3 49+4")
	values(t, c, c.NewPlan(ints(t, holding(0, 299)...)))
	wantAsked(t, l, "300 registers", "1/fc3 0+125", "1/fc3 125+125", "1/fc3 250+50")
	var coils []Item
	for i := 1; i <= 2100; i++ {
		coils = append(coils, *item(t, fmt.Sprint(i), "BOOL"))
	}
	for i, v := range values(t, c, c.NewPlan(coils)) {
		if v != fmt.Sprint(i%2 == 0) {
			t.Fatalf("coil %d is %s", i+1, v)
		}
	}
	wantAsked(t, l, "2100 coils", "1/fc1 0+2000", "1/fc1 2000+100")
	// The last registers of the table: their end does not fit in 16 bits.
	u.Holding[65534], u.Holding[65535] = 7, 8
	if got := values(t, c, c.NewPlan(ints(t, "HR65535", "HR65536"))); !reflect.DeepEqual(got, []string{"7", "8"}) {
		t.Errorf("the end of the table: %q", got)
	}
	l.Asked()

	// A device that gives less at a time says it in max_registers.
	u.MaxRegisters = 32
	_, c = start(t, u, func(_ *modbussim.Line, cfg *Config) { cfg.MaxRegisters, cfg.MaxGap = 32, 0 })
	for i, v := range values(t, c, c.NewPlan(ints(t, holding(0, 99)...))) {
		if v != "0" {
			t.Errorf("register %d with 32 at a time: %s", i, v)
		}
	}
}

// One address that the device does not have costs its own tag only, and is
// looked for once.
func TestRefusedAddresses(t *testing.T) {
	u := modbussim.NewUnit(64)
	delete(u.Holding, 40)
	u.Failing[50] = 4
	l, c := start(t, u)
	p := c.NewPlan(ints(t, holding(0, 63)...))
	check := func(what string) {
		t.Helper()
		for i, v := range values(t, c, p) {
			want := map[int]string{40: "exception 2", 50: "exception 4"}[i]
			if want == "" {
				want = "0"
			}
			if v != want {
				t.Errorf("%s: register %d is %s, want %s", what, i, v, want)
			}
		}
	}
	check("the first reading")
	if n := len(l.Asked()); n > 30 {
		t.Errorf("two bad addresses of 64 took %d requests to find", n)
	}
	check("the second reading")
	wantAsked(t, l, "the second reading", "1/fc3 0+40", "1/fc3 41+9", "1/fc3 51+13")

	// The registers appear in the device. The refused ones are asked again
	// after a while, one at a time.
	l.Lock()
	u.Holding[40] = 4
	delete(u.Failing, 50)
	l.Unlock()
	for _, s := range p.units[0].tables[0].spans {
		if s.err != nil {
			if time.Until(s.next) < 5*time.Second {
				t.Errorf("register %d is asked again in %v", s.start, time.Until(s.next))
			}
			s.next = time.Now()
		}
	}
	values(t, c, p)
	values(t, c, p)
	l.Asked()
	if got := values(t, c, p); got[40] != "4" || got[50] != "0" {
		t.Errorf("once they exist: %s and %s", got[40], got[50])
	}
	wantAsked(t, l, "once they exist", "1/fc3 0+64")
}

// A register nobody asked for, between two good ones, may not exist: the good
// ones are read all the same.
func TestRefusedGap(t *testing.T) {
	u := modbussim.NewUnit(20)
	delete(u.Holding, 5)
	l, c := start(t, u)
	p := c.NewPlan(ints(t, "HR1", "HR4", "HR8", "HR10"))
	for i := 0; i < 2; i++ {
		if got := values(t, c, p); !reflect.DeepEqual(got, []string{"0", "0", "0", "0"}) {
			t.Errorf("reading %d: %q", i, got)
		}
	}
	wantAsked(t, l, "with a register that does not exist in the gap", "1/fc3 0+10", "1/fc3 0+4", "1/fc3 7+3", "1/fc3 0+4", "1/fc3 7+3")
}

// A device without the input registers is not asked for them one by one.
func TestTableThatDoesNotExist(t *testing.T) {
	u := modbussim.NewUnit(20)
	u.Lacks[4] = true
	l, c := start(t, u)
	p := c.NewPlan(ints(t, "HR1", "IR1", "IR2", "IR3"))
	for i := 0; i < 2; i++ {
		if got := values(t, c, p); !reflect.DeepEqual(got, []string{"0", "exception 1", "exception 1", "exception 1"}) {
			t.Errorf("reading %d: %q", i, got)
		}
	}
	wantAsked(t, l, "without function 4", "1/fc3 0+1", "1/fc4 0+3", "1/fc3 0+1")
}

// Many addresses are missing at once in a controller that is being programmed.
// When one is back they are asked for together, not one a minute.
func TestRefusedAddressesComeBackTogether(t *testing.T) {
	u := modbussim.NewUnit(0)
	l, c := start(t, u)
	p := c.NewPlan(ints(t, holding(0, 63)...))
	values(t, c, p)
	l.Lock()
	for i := 0; i < 64; i++ {
		u.Holding[i] = 9
	}
	l.Unlock()
	p.units[0].tables[0].spans[30].next = time.Time{}
	values(t, c, p)
	l.Asked()
	for i, v := range values(t, c, p) {
		if v != "9" {
			t.Errorf("register %d is %s", i, v)
		}
	}
	wantAsked(t, l, "once one is back", "1/fc3 0+64")
}

// A device that refuses everything is asked nothing for a while: that it is
// gone is seen all the same.
func TestDeviceThatRefusesEverythingAndGoes(t *testing.T) {
	u := modbussim.NewUnit(0)
	l, c := start(t, u)
	p := c.NewPlan(ints(t, "HR1", "HR2"))
	for i := 0; i < 2; i++ {
		if got := values(t, c, p); !reflect.DeepEqual(got, []string{"exception 2", "exception 2"}) {
			t.Errorf("%q", got)
		}
	}
	l.Lock()
	u.Silent = true
	l.Unlock()
	if err := readErr(t, c, p); !silence(err) {
		t.Errorf("a device that is gone: %v", err)
	}
}

// Some devices answer with fewer registers than they are asked for: the
// connection is good, and so are the other tags.
func TestShortAnswer(t *testing.T) {
	u := modbussim.NewUnit(8)
	u.Short[7] = true
	_, c := start(t, u)
	p := c.NewPlan(ints(t, holding(0, 7)...))
	var got []string
	for i := 0; i < 5; i++ {
		got = values(t, c, p)
	}
	if want := []string{"0", "0", "0", "0", "0", "0", "0", "wrong"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

// An address at which the device says nothing costs its own tag only.
func TestMuteAddress(t *testing.T) {
	for name, set := range map[string]func(*modbussim.Line, *Config){"tcp": func(*modbussim.Line, *Config) {}, "rtu": overRTU} {
		t.Run(name, func(t *testing.T) {
			u := modbussim.NewUnit(16)
			u.Mute[5] = true
			l, c := start(t, u, set)
			p := c.NewPlan(ints(t, holding(0, 15)...))
			var got []string
			readings := 0
			for ; readings < 10; readings++ {
				got = values(t, c, p)
				if n := strings.Count(strings.Join(got, " "), "silent"); n == 1 {
					break
				}
			}
			for i, v := range got {
				if want := map[bool]string{true: "silent", false: "0"}[i == 5]; v != want {
					t.Errorf("register %d is %s, want %s", i, v, want)
				}
			}
			l.Asked()
			start := time.Now()
			values(t, c, p)
			wantAsked(t, l, "once it is known", "1/fc3 0+5", "1/fc3 6+10")
			if took := time.Since(start); took > c.cfg.Timeout {
				t.Errorf("once it is known a reading takes %v", took)
			}
		})
	}
}

// Of the units of a line the one that is switched off costs its own tags only,
// and the time of a question now and then.
func TestSilentUnit(t *testing.T) {
	for name, set := range map[string]func(*modbussim.Line, *Config){"tcp": func(*modbussim.Line, *Config) {}, "rtu": overRTU} {
		t.Run(name, func(t *testing.T) {
			l, c := start(t, modbussim.NewUnit(10), set)
			two, three := modbussim.NewUnit(10), modbussim.NewUnit(10)
			two.Silent, three.Holding[0] = true, 33
			l.Units[2], l.Units[3] = two, three
			p := c.NewPlan(ints(t, "40001", "2/40001", "2/40009", "3/40001"))
			want := []string{"0", "silent", "silent", "33"}
			if got := values(t, c, p); !reflect.DeepEqual(got, want) {
				t.Errorf("%q", got)
			}
			l.Asked()
			start := time.Now()
			for i := 0; i < 5; i++ {
				if got := values(t, c, p); !reflect.DeepEqual(got, want) {
					t.Errorf("%q", got)
				}
			}
			if took := time.Since(start); took > c.cfg.Timeout {
				t.Errorf("five readings with a silent unit take %v", took)
			}
			l.Lock()
			two.Silent = false
			l.Unlock()
			c.probeAt = time.Time{}
			if got := values(t, c, p); got[1] != "0" || got[2] != "0" {
				t.Errorf("once it is back: %q", got)
			}
		})
	}
}

// When nobody answers it is the line that does not work: an error of all of
// it, on which the runtime reconnects and turns to the backup.
func TestSilentLine(t *testing.T) {
	l, c := start(t, modbussim.NewUnit(10))
	l.Units[2] = modbussim.NewUnit(10)
	p := c.NewPlan(ints(t, "40001", "2/40001"))
	values(t, c, p)
	mute := func(on bool) {
		l.Lock()
		l.Units[1].Silent, l.Units[2].Silent = on, on
		l.Unlock()
	}
	mute(true)
	for i := 0; i < 4; i++ {
		if err := readErr(t, c, p); !silence(err) {
			t.Errorf("reading %d with nobody answering: %v", i, err)
		}
	}
	if n := l.Accepted(); n != 4 {
		t.Errorf("%d connections: one that nobody answers on is not kept", n)
	}
	mute(false)
	// Each time one is asked, the one that has waited the longest: the first
	// that is back is found at once.
	if err := readErr(t, c, p); err != nil {
		t.Errorf("once they are back: %v", err)
	}
	// A line of 30 units, all off, does not hold a reading for 30 waits.
	var many []string
	for i := 1; i <= 30; i++ {
		many = append(many, fmt.Sprintf("%d/40001", 100+i))
	}
	c.Forget()
	start := time.Now()
	if err := readErr(t, c, c.NewPlan(ints(t, many...))); !silence(err) {
		t.Errorf("30 silent units: %v", err)
	}
	if took := time.Since(start); took > 10*c.cfg.Timeout {
		t.Errorf("30 silent units take %v", took)
	}
}

// A converter that says that the unit is not there is a unit that does not
// answer.
func TestConverterWithoutTheUnit(t *testing.T) {
	l, c := start(t, modbussim.NewUnit(10))
	l.Units[2] = modbussim.NewUnit(10)
	for i := 0; i < 10; i++ {
		l.Units[2].Failing[i] = 11
	}
	p := c.NewPlan(ints(t, "40001", "2/40001", "2/40002"))
	if got := values(t, c, p); !reflect.DeepEqual(got, []string{"0", "exception 11", "exception 11"}) {
		t.Errorf("%q", got)
	}
	l.Asked()
	values(t, c, p)
	wantAsked(t, l, "the unit is left alone", "1/fc3 0+1")
}

// One answer lost on the line is asked for again; the late answer to a request
// given up on is not taken for another's.
func TestLostAndLateAnswers(t *testing.T) {
	u := modbussim.NewUnit(100)
	u.Holding[0], u.Holding[50] = 1, 2
	l, c := start(t, u, overRTU)
	l.Noise = []byte{0, 0xFF, 1, 3}
	p := c.NewPlan(ints(t, "HR1", "HR51"))
	l.Lose = 1
	if got := values(t, c, p); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Errorf("with an answer lost: %q", got)
	}

	for _, rtu := range []bool{false, true} {
		l, c := start(t, u, func(_ *modbussim.Line, cfg *Config) { cfg.RTU = rtu })
		l.Late = c.cfg.Timeout * 3 / 2
		if v, err := c.ReadItem(t.Context(), item(t, "HR1", "INT")); !silence(err) {
			t.Errorf("rtu %v: an answer after the timeout: %v, %v", rtu, v, err)
		}
		// The second is asked again, and the answer to the first comes meanwhile.
		v, err := c.ReadItem(t.Context(), item(t, "HR51", "INT"))
		for i := 0; silence(err) && i < 3; i++ {
			v, err = c.ReadItem(t.Context(), item(t, "HR51", "INT"))
		}
		if err != nil || v != int16(2) {
			t.Errorf("rtu %v: the request after it reads %v, %v; want 2", rtu, v, err)
		}
	}
}

// A write whose answer is lost was done all the same: it is not repeated, and
// who gave the command is told.
func TestAnswerToAWriteLost(t *testing.T) {
	u := modbussim.NewUnit(10)
	l, c := start(t, u)
	l.Late = c.cfg.Timeout * 3 / 2
	err := c.Write(t.Context(), item(t, "HR1", "INT"), int64(5))
	if !silence(err) || !strings.Contains(err.Error(), "the value may have arrived") {
		t.Errorf("%v", err)
	}
	time.Sleep(c.cfg.Timeout)
	l.Lock()
	defer l.Unlock()
	if u.Holding[0] != 5 || len(l.Log) != 1 {
		t.Errorf("the register is %d after %q", u.Holding[0], l.Log)
	}
}

// Losses that come and go on a noisy line do not cut the blocks that are good.
func TestNoiseDoesNotCutTheBlocks(t *testing.T) {
	l, c := start(t, modbussim.NewUnit(100), overRTU)
	p := c.NewPlan(ints(t, holding(0, 63)...))
	for i := 0; i < 5; i++ {
		values(t, c, p)
		// The block, the question whether it is there, the block again: only
		// the question has an answer.
		l.Lock()
		l.Units[1].Mute[63] = i%2 == 0
		l.Unlock()
		c.units[1].probe = 1
	}
	l.Units[1].Mute = map[int]bool{}
	l.Asked()
	for i, v := range values(t, c, p) {
		if v != "0" {
			t.Errorf("register %d: %s", i, v)
		}
	}
	wantAsked(t, l, "after some losses", "1/fc3 0+64")
}

// Devices close a connection on which nothing is said for a while: it is not
// an error of the reading that finds it so.
func TestConnectionClosedByTheDevice(t *testing.T) {
	l, c := start(t, modbussim.NewUnit(10))
	p := c.NewPlan(ints(t, "40001"))
	for i := 0; i < 3; i++ {
		values(t, c, p)
		l.Drop()
		time.Sleep(20 * time.Millisecond)
	}
	l.Close()
	if err := readErr(t, c, p); err == nil || !lost(err) {
		t.Errorf("a device that is off: %v", err)
	}
}

func TestWrites(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name     string
		function int
		lacks    []byte
		want     []string
	}{
		{"auto", 0, nil, []string{"1/fc6 0+1", "1/fc16 1+2", "1/fc5 3+1", "1/fc22 5+1", "1/fc22 5+1"}},
		{"only one at a time", 6, []byte{15, 16}, []string{"1/fc6 0+1", "1/fc6 1+1", "1/fc6 2+1", "1/fc5 3+1", "1/fc22 5+1", "1/fc22 5+1"}},
		{"only many", 16, []byte{5, 6}, []string{"1/fc16 0+1", "1/fc16 1+2", "1/fc15 3+1", "1/fc22 5+1", "1/fc22 5+1"}},
		{"without the mask", 0, []byte{22}, []string{"1/fc6 0+1", "1/fc16 1+2", "1/fc5 3+1", "1/fc22 5+1", "1/fc3 5+1", "1/fc6 5+1", "1/fc3 5+1", "1/fc6 5+1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := modbussim.NewUnit(10)
			u.Coils[3], u.Holding[5] = false, 0b1010
			for _, f := range c.lacks {
				u.Lacks[f] = true
			}
			l, client := start(t, u, func(_ *modbussim.Line, cfg *Config) { cfg.WriteFunction = c.function })
			for _, w := range []struct {
				address, dataType string
				value             interface{}
			}{{"40001", "INT", -2.0}, {"40002", "DINT", 100000.0}, {"00004", "BOOL", true}, {"40006.0", "BOOL", true}, {"40006.3", "BOOL", false}} {
				if err := client.Write(ctx, item(t, w.address, w.dataType), w.value); err != nil {
					t.Errorf("%s: %v", w.address, err)
				}
			}
			wantAsked(t, l, "the writes", c.want...)
			if u.Holding[0] != 0xFFFE || u.Holding[1] != 1 || u.Holding[2] != 0x86A0 || !u.Coils[3] || u.Holding[5] != 0b0011 {
				t.Errorf("the device holds %v %v", u.Holding, u.Coils)
			}
			for _, a := range []string{"30001", "40011"} { // read-only; not there
				if err := client.Write(ctx, item(t, a, "INT"), 1.0); err == nil {
					t.Errorf("%s was written", a)
				}
			}
		})
	}
}

// A command is not given twice: a pulse that the controller has already taken
// would start the machine again.
func TestAWriteIsNotRepeated(t *testing.T) {
	u := modbussim.NewUnit(10)
	u.Coils[0] = false
	l, c := start(t, u)
	if _, err := c.ReadItem(t.Context(), item(t, "HR1", "INT")); err != nil {
		t.Fatal(err)
	}
	l.Asked()
	l.HangUp = true
	err := c.Write(t.Context(), item(t, "CO1", "BOOL"), true)
	if err == nil || !strings.Contains(err.Error(), "may have arrived") {
		t.Errorf("a write whose connection is lost: %v", err)
	}
	wantAsked(t, l, "a write whose connection is lost", "1/fc5 0+1")

	// The connection has been quiet, and the device has closed it: the write
	// has a new one, and arrives.
	if _, err := c.ReadItem(t.Context(), item(t, "HR1", "INT")); err != nil {
		t.Fatal(err)
	}
	l.Drop()
	c.heard = time.Now().Add(-time.Minute)
	if err := c.Write(t.Context(), item(t, "CO1", "BOOL"), true); err != nil {
		t.Error(err)
	}
}
