package calc

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// fakeOrg is an organization's tags: alias → id.
type fakeOrg map[string]int

func (o fakeOrg) ByAlias(a string) (int, error) {
	if id, ok := o[a]; ok {
		return id, nil
	}
	for k, id := range o {
		if strings.EqualFold(k, a) {
			return id, nil
		}
	}
	return 0, ErrUnknownTag
}

func (o fakeOrg) Has(id int) bool {
	for _, v := range o {
		if v == id {
			return true
		}
	}
	return false
}

// memSource is tags' values and histories in memory.
type memSource struct {
	cur  map[int]Sample
	hist map[int]*Series
}

func newMem() *memSource { return &memSource{cur: map[int]Sample{}, hist: map[int]*Series{}} }

func (m *memSource) set(id int, s Sample) {
	m.cur[id] = s
	if m.hist[id] == nil {
		m.hist[id] = NewSeries(int64(MaxWindow / 1e6))
	}
	m.hist[id].Add(s)
}

func (m *memSource) Current(id int) (Sample, bool) { s, ok := m.cur[id]; return s, ok }
func (m *memSource) Window(id int, from, to int64) []Sample {
	if m.hist[id] == nil {
		return nil
	}
	return m.hist[id].Window(from, to)
}

var org = fakeOrg{"power": 1, "flow": 2, "Pump Power": 3, "counter": 4, "running": 5, "t9": 9}

func mustCompile(t *testing.T, src string) *Program {
	t.Helper()
	p, err := Compile(src, org, nil)
	if err != nil {
		t.Fatalf("compile %q: %v", src, err)
	}
	return p
}

func TestCompileResolvesNames(t *testing.T) {
	p := mustCompile(t, `power * 2 + t2 + tag("Pump Power") + tag(4) + abs(-3) + max(1, 2, 3)`)
	if got := p.Inputs; len(got) != 4 || got[0] != 1 || got[3] != 4 {
		t.Fatalf("inputs %v", got)
	}
	m := newMem()
	for id := 1; id <= 4; id++ {
		m.set(id, Sample{Ts: 1000, V: float64(id)})
	}
	r := p.Eval(m, 1000)
	if r.Err != nil || r.V != 1*2+2+3+4+3+3 || r.Q != Good {
		t.Fatalf("got %+v", r)
	}
	if p.Bindings["power"] != 1 || p.Bindings[`tag("Pump Power")`] != 3 {
		t.Fatalf("bindings %v", p.Bindings)
	}
}

func TestBindingsSurviveARename(t *testing.T) {
	p := mustCompile(t, `power + 1`)
	// The tag is renamed: the organization no longer has "power".
	renamed := fakeOrg{"active_power": 1}
	q, err := Compile(`power + 1`, renamed, p.Bindings)
	if err != nil || q.Inputs[0] != 1 {
		t.Fatalf("a stored definition must keep its tags: %v %v", err, q)
	}
}

func TestCompileRefuses(t *testing.T) {
	for src, want := range map[string]string{
		``:                               "empty",
		`1 + 2`:                          "names no tag",
		`nosuchtag * 2`:                  "unknown name",
		`t77 + 1`:                        "not a tag of this organization",
		`tag(77)`:                        "not a tag of this organization",
		`__v(1)`:                         "not a function",
		`$env`:                           "not a name",
		`power.x`:                        "not available",
		`filter([1,2], # > 1)`:           "unknown name",
		`avg(power)`:                     "takes 2 arguments",
		`avg(power, "1y")`:               "unreadable window",
		`avg(power, "2d")`:               "out of range",
		`avg(1, "5m")`:                   "takes a tag",
		`upper("x") + power`:             "unknown function",
		`counter_delta(power, "1h", -1)`: "must be positive",
		`power +`:                        "invalid expression",
	} {
		_, err := Compile(src, org, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want an error with %q, got %v", src, want, err)
		}
		if err != nil && !errors.Is(err, ErrSyntax) {
			t.Errorf("%q: not ErrSyntax: %v", src, err)
		}
	}
}

func TestLocalVariables(t *testing.T) {
	p := mustCompile(t, `let k = power / 1000; k * flow`)
	m := newMem()
	m.set(1, Sample{Ts: 1, V: 2000})
	m.set(2, Sample{Ts: 1, V: 3})
	if r := p.Eval(m, 1); r.V != 6 || r.Err != nil {
		t.Fatalf("got %+v", r)
	}
}

func TestQualityPropagates(t *testing.T) {
	p := mustCompile(t, `power + flow`)
	m := newMem()
	m.set(1, Sample{Ts: 1, V: 1})
	r := p.Eval(m, 1)
	if r.Q != Bad || r.Err == nil || !strings.Contains(r.Err.Error(), "tag 2 has no value") {
		t.Fatalf("a missing input is bad: %+v", r)
	}
	m.set(2, Sample{Ts: 1, V: 1, Q: Bad})
	if r := p.Eval(m, 1); r.Q != Bad {
		t.Fatalf("a bad input makes a bad output: %+v", r)
	}
	m.set(2, Sample{Ts: 1, V: 1, Q: Uncertain})
	if r := p.Eval(m, 1); r.Q != Uncertain || r.V != 2 {
		t.Fatalf("an uncertain input makes an uncertain output: %+v", r)
	}
	// Only the inputs actually read count: the branch not taken does not.
	g := mustCompile(t, `good(flow) ? flow : power * 10`)
	m.set(2, Sample{Ts: 1, V: 7, Q: Bad})
	if r := g.Eval(m, 1); r.Q != Good || r.V != 10 {
		t.Fatalf("a guarded bad input is not read: %+v", r)
	}
	if r := mustCompile(t, `quality(flow)`).Eval(m, 1); r.V != Bad || r.Q != Good {
		t.Fatalf("quality(): %+v", r)
	}
}

func TestNotFiniteIsBad(t *testing.T) {
	p := mustCompile(t, `power / flow`)
	m := newMem()
	m.set(1, Sample{Ts: 1, V: 1})
	m.set(2, Sample{Ts: 1, V: 0})
	if r := p.Eval(m, 1); r.Q != Bad || r.Err == nil {
		t.Fatalf("division by zero: %+v", r)
	}
}

func TestBooleanResult(t *testing.T) {
	p := mustCompile(t, `power > 10 && running == 1`)
	m := newMem()
	m.set(1, Sample{Ts: 1, V: 11})
	m.set(5, Sample{Ts: 1, V: 1})
	if r := p.Eval(m, 1); !r.IsBool || r.V != 1 {
		t.Fatalf("got %+v", r)
	}
}

func TestMathFunctions(t *testing.T) {
	m := newMem()
	m.set(1, Sample{Ts: 1, V: 2.5})
	for src, want := range map[string]float64{
		`round(power)`:             3,
		`round(power * 1.2345, 2)`: 3.09,
		`floor(power)`:             2,
		`ceil(power)`:              3,
		`sqrt(power * 10)`:         5,
		`pow(power, 2)`:            6.25,
		`clamp(power, 0, 1)`:       1,
		`min(power, 1)`:            1,
		`max(power, 1)`:            2.5,
		`sign(-power)`:             -1,
		`power ** 2`:               6.25,
		`power > 2 ? 100 : 0`:      100,
		`log10(power * 40)`:        2,
	} {
		r := mustCompile(t, src).Eval(m, 1)
		if r.Err != nil || math.Abs(r.V-want) > 1e-9 {
			t.Errorf("%s = %v (%v), want %v", src, r.V, r.Err, want)
		}
	}
}

func TestWindowFunctionsThroughExpressions(t *testing.T) {
	m := newMem()
	// 10 kW for 30 minutes, then 20 kW for 30 minutes.
	m.set(1, Sample{Ts: 0, V: 10})
	m.set(1, Sample{Ts: 30 * 60_000, V: 20})
	now := int64(60 * 60_000)
	m.cur[1] = Sample{Ts: 30 * 60_000, V: 20}
	for src, want := range map[string]float64{
		`integral(power, "1h")`: 15,
		`avg(power, "1h")`:      15,
		`min(power, "1h")`:      10,
		`max(power, "1h")`:      20,
		`delta(power, "1h")`:    10,
		`avg(power, "15m")`:     20,
		`age(power)`:            1800,
	} {
		r := mustCompile(t, src).Eval(m, now)
		if r.Err != nil || math.Abs(r.V-want) > 1e-9 {
			t.Errorf("%s = %v (%v), want %v", src, r.V, r.Err, want)
		}
	}
	p := mustCompile(t, `integral(power, "15m") + avg(power, "1h") + delta(flow, "5m")`)
	if p.Windows[1].Minutes() != 60 || p.Windows[2].Minutes() != 5 {
		t.Fatalf("windows %v", p.Windows)
	}
	if r := p.Eval(m, now); r.Q != Bad {
		t.Fatalf("a window with nothing in it is bad: %+v", r)
	}
}
