package spc

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"testing"
)

// The reference values come from testdata/gen_vectors.py: Python's
// statistics and math modules and a separate, plainly written rule checker.
type vectors struct {
	Factors   []map[string]float64 `json:"factors"`
	Published []map[string]float64 `json:"published"`
	XbarR     struct {
		N         int                `json:"n"`
		Subgroups [][]float64        `json:"subgroups"`
		Limits    map[string]float64 `json:"limits"`
	} `json:"xbar_r"`
	XbarS struct {
		N         int                `json:"n"`
		Subgroups [][]float64        `json:"subgroups"`
		Limits    map[string]float64 `json:"limits"`
	} `json:"xbar_s"`
	IMR struct {
		Values []float64          `json:"values"`
		Limits map[string]float64 `json:"limits"`
	} `json:"imr"`
	P struct {
		Sizes      []float64 `json:"sizes"`
		Defectives []float64 `json:"defectives"`
		Limits     struct {
			CL     float64     `json:"cl"`
			UCL    float64     `json:"ucl"`
			LCL    float64     `json:"lcl"`
			Points [][]float64 `json:"points"`
		} `json:"limits"`
	} `json:"p"`
	NP struct {
		N          float64            `json:"n"`
		Defectives []float64          `json:"defectives"`
		Limits     map[string]float64 `json:"limits"`
	} `json:"np"`
	C struct {
		Counts []float64          `json:"counts"`
		Limits map[string]float64 `json:"limits"`
	} `json:"c"`
	Capability struct {
		LSL, USL    float64
		Values      []float64          `json:"values"`
		SigmaWithin float64            `json:"sigma_within"`
		Result      map[string]float64 `json:"result"`
	} `json:"capability"`
	Rules struct {
		Z       []float64        `json:"z"`
		Nelson  map[string][]int `json:"nelson"`
		WERule2 []int            `json:"we_rule2"`
	} `json:"rules"`
}

func load(t *testing.T) *vectors {
	t.Helper()
	b, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func near(t *testing.T, what string, want, got, tol float64) {
	t.Helper()
	if math.Abs(want-got) > tol {
		t.Errorf("%s = %.9g, want %.9g", what, got, want)
	}
}

func TestFactors(t *testing.T) {
	v := load(t)
	for _, f := range v.Factors {
		n := int(f["n"])
		g := FactorsFor(n)
		for k, got := range map[string]float64{"A2": g.A2, "D3": g.D3, "D4": g.D4, "A3": g.A3, "B3": g.B3, "B4": g.B4, "c4": g.C4, "d2": g.D2} {
			near(t, k+"("+itoa(n)+")", f[k], got, 1e-9)
		}
	}
	// And the printed tables, to their three or four decimals (the table's factors come from d2 and d3 with more digits).
	for _, f := range v.Published {
		n := int(f["n"])
		g := FactorsFor(n)
		all := map[string]float64{"A2": g.A2, "D3": g.D3, "D4": g.D4, "A3": g.A3, "B3": g.B3, "B4": g.B4, "c4": g.C4}
		for k, want := range f {
			if k == "n" {
				continue
			}
			near(t, "published "+k+"("+itoa(n)+")", want, all[k], 2e-3)
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func subgroups(vals [][]float64) []Subgroup {
	out := make([]Subgroup, len(vals))
	for i, v := range vals {
		out[i] = Subgroup{Values: v}
	}
	return out
}

func checkLimits(t *testing.T, name string, want map[string]float64, l *Limits) {
	t.Helper()
	got := map[string]float64{"cl": l.CL, "ucl": l.UCL, "lcl": l.LCL, "disp_cl": l.DispCL,
		"disp_ucl": l.DispUCL, "disp_lcl": l.DispLCL, "sigma_within": l.SigmaWithin}
	for k, w := range want {
		near(t, name+" "+k, w, got[k], 1e-9)
	}
}

func TestVariablesCharts(t *testing.T) {
	v := load(t)
	l, err := Compute(XbarR, v.XbarR.N, subgroups(v.XbarR.Subgroups))
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, "xbar_r", v.XbarR.Limits, &l)
	l, err = Compute(XbarS, v.XbarS.N, subgroups(v.XbarS.Subgroups))
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, "xbar_s", v.XbarS.Limits, &l)
	var ind []Subgroup
	for _, x := range v.IMR.Values {
		ind = append(ind, Subgroup{Values: []float64{x}})
	}
	l, err = Compute(IMR, 1, ind)
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, "imr", v.IMR.Limits, &l)
	pts := Points(&l, ind)
	if pts[0].Disp != nil || pts[1].Disp == nil {
		t.Error("the first individual has no moving range, the second has")
	}
}

func TestAttributeCharts(t *testing.T) {
	v := load(t)
	var ps []Subgroup
	for i := range v.P.Sizes {
		ps = append(ps, Subgroup{Size: v.P.Sizes[i], Count: v.P.Defectives[i]})
	}
	l, err := Compute(P, 0, ps)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "p cl", v.P.Limits.CL, l.CL, 1e-12)
	near(t, "p ucl", v.P.Limits.UCL, l.UCL, 1e-12)
	near(t, "p lcl", v.P.Limits.LCL, l.LCL, 1e-12)
	for i, p := range Points(&l, ps) {
		near(t, "p point ucl", v.P.Limits.Points[i][0], p.UCL, 1e-12)
		near(t, "p point lcl", v.P.Limits.Points[i][1], p.LCL, 1e-12)
	}
	var nps []Subgroup
	for _, d := range v.NP.Defectives {
		nps = append(nps, Subgroup{Size: v.NP.N, Count: d})
	}
	l, err = Compute(NP, 0, nps)
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, "np", v.NP.Limits, &l)
	var cs []Subgroup
	for _, c := range v.C.Counts {
		cs = append(cs, Subgroup{Count: c})
	}
	l, err = Compute(C, 0, cs)
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, "c", v.C.Limits, &l)
}

func TestCapability(t *testing.T) {
	v := load(t)
	lsl, usl := 9.4, 10.8
	c := CapabilityOf(v.Capability.Values, v.Capability.SigmaWithin, &lsl, &usl)
	r := v.Capability.Result
	near(t, "mean", r["mean"], c.Mean, 1e-9)
	near(t, "sigma overall", r["sigma_overall"], c.SigmaOverall, 1e-9)
	near(t, "Cp", r["cp"], *c.Cp, 1e-9)
	near(t, "Cpk", r["cpk"], *c.Cpk, 1e-9)
	near(t, "Pp", r["pp"], *c.Pp, 1e-9)
	near(t, "Ppk", r["ppk"], *c.Ppk, 1e-9)
	// One-sided: no Cp, Cpk from the side there is.
	one := CapabilityOf(v.Capability.Values, v.Capability.SigmaWithin, nil, &usl)
	if one.Cp != nil || one.Cpk == nil {
		t.Fatalf("one-sided: Cp %v Cpk %v", one.Cp, one.Cpk)
	}
	near(t, "upper Cpk", (usl-r["mean"])/(3*v.Capability.SigmaWithin), *one.Cpk, 1e-9)
}

func TestNelsonRules(t *testing.T) {
	v := load(t)
	z := v.Rules.Z
	for r := 1; r <= 8; r++ {
		var got []int
		for i, rs := range Check(z, []int{r}, RuleSetNelson) {
			for _, x := range rs {
				if x == r {
					got = append(got, i)
				}
			}
		}
		want := v.Rules.Nelson[itoa(r)]
		if len(want) == 0 {
			want = nil
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("rule %d at %v, want %v", r, got, want)
		}
	}
	var we []int
	for i, rs := range Check(z, AllRules, RuleSetWesternElectric) {
		for _, x := range rs {
			if x == 2 {
				we = append(we, i)
			}
			if x == 3 || x == 4 || x == 7 || x == 8 {
				t.Errorf("Western Electric applied Nelson rule %d", x)
			}
		}
	}
	if !reflect.DeepEqual(we, v.Rules.WERule2) {
		t.Errorf("Western Electric run of 8 at %v, want %v", we, v.Rules.WERule2)
	}
}

func TestComputeRefusals(t *testing.T) {
	if _, err := Compute(XbarR, 5, []Subgroup{{Values: []float64{1, 2, 3, 4, 5}}}); err != ErrTooFew {
		t.Errorf("one subgroup: %v", err)
	}
	if _, err := Compute(XbarR, 5, []Subgroup{{Values: []float64{1, 2}}, {Values: []float64{1, 2}}}); err == nil {
		t.Error("short subgroups accepted")
	}
	if _, err := Compute(P, 0, []Subgroup{{Size: 10, Count: 11}, {Size: 10, Count: 1}}); err == nil {
		t.Error("more defectives than units accepted")
	}
	if _, err := Compute("x", 5, nil); err == nil {
		t.Error("unknown chart accepted")
	}
}
