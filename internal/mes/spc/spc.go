// Package spc is the statistics of statistical process control: control
// limits of the X̄-R, X̄-S, I-MR, p, np and c charts, process capability
// (Cp, Cpk, Pp, Ppk) and the Nelson and Western Electric run rules.
//
// It is pure: subgroups in, numbers out. The database, the sampling and the
// alarms are internal/mes's. The constants come from the d2 and d3 table of
// ASTM E2587 / Montgomery (Introduction to Statistical Quality Control,
// Appendix VI) for subgroups of 2 to 25; A2, D3, D4 are derived from them,
// c4 (and A3, B3, B4) from the gamma function, so every factor is exact to the
// table's three decimals and the tests check them against independently
// computed references (testdata/vectors.json).
package spc

import (
	"errors"
	"math"
)

// Chart kinds.
const (
	XbarR = "xbar_r" // means and ranges of subgroups of 2 to 10 (up to 25)
	XbarS = "xbar_s" // means and standard deviations, better from 10 up
	IMR   = "imr"    // individuals and moving ranges: one value per subgroup
	P     = "p"      // proportion defective, subgroup sizes may vary
	NP    = "np"     // number defective, constant subgroup size
	C     = "c"      // defects per unit of constant size
)

// Charts lists the chart kinds.
var Charts = []string{XbarR, XbarS, IMR, P, NP, C}

// ValidChart reports whether kind is a chart of the package.
func ValidChart(kind string) bool {
	for _, c := range Charts {
		if c == kind {
			return true
		}
	}
	return false
}

// Variables reports whether a chart plots measured values (as opposed to
// counts of defectives or defects).
func Variables(kind string) bool { return kind == XbarR || kind == XbarS || kind == IMR }

// MaxSubgroup is the largest subgroup the constants cover.
const MaxSubgroup = 25

var d2Table = [...]float64{0, 0, 1.128, 1.693, 2.059, 2.326, 2.534, 2.704, 2.847, 2.970, 3.078,
	3.173, 3.258, 3.336, 3.407, 3.472, 3.532, 3.588, 3.640, 3.689, 3.735, 3.778, 3.819, 3.858, 3.895, 3.931}

var d3Table = [...]float64{0, 0, 0.853, 0.888, 0.880, 0.864, 0.848, 0.833, 0.820, 0.808, 0.797,
	0.787, 0.778, 0.770, 0.763, 0.756, 0.750, 0.744, 0.739, 0.734, 0.729, 0.724, 0.720, 0.716, 0.712, 0.708}

// D2 is the mean of the relative range for subgroups of n (2 to 25).
func D2(n int) float64 {
	if n < 2 || n > MaxSubgroup {
		return math.NaN()
	}
	return d2Table[n]
}

// D3c is the standard deviation of the relative range (the table's d3).
func D3c(n int) float64 {
	if n < 2 || n > MaxSubgroup {
		return math.NaN()
	}
	return d3Table[n]
}

// C4 is the bias of the sample standard deviation for subgroups of n:
// sqrt(2/(n-1)) Γ(n/2) / Γ((n-1)/2).
func C4(n int) float64 {
	if n < 2 {
		return math.NaN()
	}
	lg1, _ := math.Lgamma(float64(n) / 2)
	lg2, _ := math.Lgamma(float64(n-1) / 2)
	return math.Sqrt(2/float64(n-1)) * math.Exp(lg1-lg2)
}

// Factors are the chart factors for one subgroup size.
type Factors struct {
	N                  int
	A2, D3, D4         float64
	A3, B3, B4, C4, D2 float64
}

// FactorsFor computes the factors for subgroups of n (2 to 25).
func FactorsFor(n int) Factors {
	d2, d3, c4 := D2(n), D3c(n), C4(n)
	f := Factors{N: n, D2: d2, C4: c4}
	f.A2 = 3 / (d2 * math.Sqrt(float64(n)))
	f.D3 = math.Max(0, 1-3*d3/d2)
	f.D4 = 1 + 3*d3/d2
	f.A3 = 3 / (c4 * math.Sqrt(float64(n)))
	k := 3 * math.Sqrt(1-c4*c4) / c4
	f.B3 = math.Max(0, 1-k)
	f.B4 = 1 + k
	return f
}

// Subgroup is one sample: measured values for the variables charts, or a
// count (defectives for p and np, defects for c) in a sample of Size units.
type Subgroup struct {
	Values []float64
	Size   float64
	Count  float64
}

// Limits are a chart's control limits: the primary chart (means,
// individuals, proportion, count) and, for the variables charts, the
// dispersion chart (ranges, standard deviations, moving ranges).
type Limits struct {
	Chart string  `json:"chart"`
	N     int     `json:"n"`
	CL    float64 `json:"cl"`
	UCL   float64 `json:"ucl"`
	LCL   float64 `json:"lcl"`
	// Sigma of one plotted point (UCL-CL)/3 for constant limits; for a p
	// chart with varying sizes it is that of the mean size, and SigmaAt
	// gives each point's.
	Sigma float64 `json:"sigma"`
	// Dispersion chart: R̄, s̄ or MR̄ with its limits. Zero for attributes.
	DispCL  float64 `json:"disp_cl,omitempty"`
	DispUCL float64 `json:"disp_ucl,omitempty"`
	DispLCL float64 `json:"disp_lcl,omitempty"`
	// SigmaWithin is the process's short-term standard deviation estimated
	// from the dispersion (R̄/d2, s̄/c4, MR̄/1.128): what Cp and Cpk use.
	SigmaWithin float64 `json:"sigma_within,omitempty"`
	Subgroups   int     `json:"subgroups"`
}

// ErrTooFew is returned when the baseline has too few subgroups.
var ErrTooFew = errors.New("spc: at least two subgroups are needed")

// Compute works out the control limits of a chart from its baseline
// subgroups. For the variables charts every subgroup must have n values
// (1 for I-MR); for np and c the sizes are taken as constant (their mean).
func Compute(chart string, n int, base []Subgroup) (Limits, error) {
	l := Limits{Chart: chart, N: n, Subgroups: len(base)}
	if len(base) < 2 {
		return l, ErrTooFew
	}
	var err error
	switch chart {
	case XbarR, XbarS:
		err = meanLimits(&l, n, base)
	case IMR:
		err = individualLimits(&l, base)
	case P, NP:
		err = proportionLimits(&l, base)
		return l, err
	case C:
		err = countLimits(&l, base)
		return l, err
	default:
		return l, errors.New("spc: unknown chart " + chart)
	}
	l.Sigma = (l.UCL - l.CL) / 3
	return l, err
}

// meanLimits: X̄-R and X̄-S.
func meanLimits(l *Limits, n int, base []Subgroup) error {
	if n < 2 || n > MaxSubgroup {
		return errors.New("spc: subgroups of 2 to 25 values")
	}
	f := FactorsFor(n)
	var sumMean, sumDisp float64
	for _, s := range base {
		if len(s.Values) != n {
			return errors.New("spc: every subgroup must have n values")
		}
		sumMean += Mean(s.Values)
		if l.Chart == XbarR {
			sumDisp += Range(s.Values)
		} else {
			sumDisp += StdDev(s.Values)
		}
	}
	k := float64(len(base))
	l.CL = sumMean / k
	l.DispCL = sumDisp / k
	if l.Chart == XbarR {
		l.UCL, l.LCL = l.CL+f.A2*l.DispCL, l.CL-f.A2*l.DispCL
		l.DispUCL, l.DispLCL = f.D4*l.DispCL, f.D3*l.DispCL
		l.SigmaWithin = l.DispCL / f.D2
		return nil
	}
	l.UCL, l.LCL = l.CL+f.A3*l.DispCL, l.CL-f.A3*l.DispCL
	l.DispUCL, l.DispLCL = f.B4*l.DispCL, f.B3*l.DispCL
	l.SigmaWithin = l.DispCL / f.C4
	return nil
}

// individualLimits: I-MR.
func individualLimits(l *Limits, base []Subgroup) error {
	l.N = 1
	xs := make([]float64, 0, len(base))
	for _, s := range base {
		if len(s.Values) < 1 {
			return errors.New("spc: an individual needs a value")
		}
		xs = append(xs, s.Values[0])
	}
	f := FactorsFor(2)
	l.CL = Mean(xs)
	l.DispCL = Mean(MovingRanges(xs))
	l.SigmaWithin = l.DispCL / f.D2
	l.UCL, l.LCL = l.CL+3*l.SigmaWithin, l.CL-3*l.SigmaWithin
	l.DispUCL, l.DispLCL = f.D4*l.DispCL, 0
	return nil
}

// proportionLimits: p (the limits of the mean size; Points gives each
// subgroup's) and np (the sizes taken as constant, their mean).
func proportionLimits(l *Limits, base []Subgroup) error {
	var d, size float64
	for _, s := range base {
		if s.Size <= 0 || s.Count < 0 || s.Count > s.Size {
			return errors.New("spc: a " + l.Chart + " subgroup needs 0 <= defectives <= size, size > 0")
		}
		d += s.Count
		size += s.Size
	}
	nbar := size / float64(len(base))
	pbar := d / size
	if l.Chart == P {
		l.CL = pbar
		l.Sigma = math.Sqrt(pbar * (1 - pbar) / nbar)
		l.UCL, l.LCL = math.Min(1, l.CL+3*l.Sigma), math.Max(0, l.CL-3*l.Sigma)
		return nil
	}
	l.N = int(math.Round(nbar))
	l.CL = nbar * pbar
	l.Sigma = math.Sqrt(nbar * pbar * (1 - pbar))
	l.UCL, l.LCL = l.CL+3*l.Sigma, math.Max(0, l.CL-3*l.Sigma)
	return nil
}

// countLimits: c.
func countLimits(l *Limits, base []Subgroup) error {
	var c float64
	for _, s := range base {
		if s.Count < 0 {
			return errors.New("spc: defects cannot be negative")
		}
		c += s.Count
	}
	l.CL = c / float64(len(base))
	l.Sigma = math.Sqrt(l.CL)
	l.UCL, l.LCL = l.CL+3*l.Sigma, math.Max(0, l.CL-3*l.Sigma)
	return nil
}

// Point is a subgroup's plotted statistic with the limits at that point.
type Point struct {
	Value float64 `json:"value"`
	UCL   float64 `json:"ucl"`
	LCL   float64 `json:"lcl"`
	// Disp is the dispersion statistic (range, s, moving range); absent for
	// attributes and for the first individual.
	Disp *float64 `json:"disp,omitempty"`
	// Z is (value-CL)/sigma: where the point is in sigmas, what the run
	// rules read.
	Z float64 `json:"z"`
}

// Points plots the subgroups against the limits.
func Points(l *Limits, subs []Subgroup) []Point {
	out := make([]Point, 0, len(subs))
	prev := math.NaN()
	for _, s := range subs {
		p := Point{UCL: l.UCL, LCL: l.LCL}
		sigma := l.Sigma
		switch l.Chart {
		case XbarR, XbarS:
			p.Value = Mean(s.Values)
			d := Range(s.Values)
			if l.Chart == XbarS {
				d = StdDev(s.Values)
			}
			p.Disp = &d
		case IMR:
			if len(s.Values) > 0 {
				p.Value = s.Values[0]
			}
			if !math.IsNaN(prev) {
				d := math.Abs(p.Value - prev)
				p.Disp = &d
			}
			prev = p.Value
		case P:
			if s.Size > 0 {
				p.Value = s.Count / s.Size
				sigma = math.Sqrt(l.CL * (1 - l.CL) / s.Size)
				p.UCL, p.LCL = math.Min(1, l.CL+3*sigma), math.Max(0, l.CL-3*sigma)
			}
		case NP, C:
			p.Value = s.Count
		}
		if sigma > 0 {
			p.Z = (p.Value - l.CL) / sigma
		}
		out = append(out, p)
	}
	return out
}

// Capability is how the process fits its specification. A nil index cannot
// be computed (no specification on that side, no spread).
type Capability struct {
	Mean         float64  `json:"mean"`
	SigmaWithin  float64  `json:"sigma_within"`
	SigmaOverall float64  `json:"sigma_overall"`
	Cp           *float64 `json:"cp,omitempty"`
	Cpk          *float64 `json:"cpk,omitempty"`
	Pp           *float64 `json:"pp,omitempty"`
	Ppk          *float64 `json:"ppk,omitempty"`
	N            int      `json:"n"`
}

// CapabilityOf computes Cp/Cpk from the within-subgroup sigma (the chart's
// estimate) and Pp/Ppk from the overall sample standard deviation of every
// value. lsl or usl nil: a one-sided specification (Cp and Pp need both).
func CapabilityOf(values []float64, sigmaWithin float64, lsl, usl *float64) Capability {
	c := Capability{N: len(values), SigmaWithin: sigmaWithin}
	if len(values) == 0 {
		return c
	}
	c.Mean = Mean(values)
	c.SigmaOverall = StdDev(values)
	idx := func(sigma float64) (*float64, *float64) {
		if sigma <= 0 || math.IsNaN(sigma) {
			return nil, nil
		}
		var p, pk *float64
		if lsl != nil && usl != nil {
			v := (*usl - *lsl) / (6 * sigma)
			p = &v
		}
		k := math.Inf(1)
		if usl != nil {
			k = math.Min(k, (*usl-c.Mean)/(3*sigma))
		}
		if lsl != nil {
			k = math.Min(k, (c.Mean-*lsl)/(3*sigma))
		}
		if !math.IsInf(k, 1) {
			pk = &k
		}
		return p, pk
	}
	c.Cp, c.Cpk = idx(sigmaWithin)
	c.Pp, c.Ppk = idx(c.SigmaOverall)
	return c
}

// Mean is the arithmetic mean (NaN of nothing).
func Mean(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	var s float64
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

// Range is max - min.
func Range(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	lo, hi := xs[0], xs[0]
	for _, x := range xs[1:] {
		lo, hi = math.Min(lo, x), math.Max(hi, x)
	}
	return hi - lo
}

// StdDev is the sample standard deviation (n-1); 0 for fewer than two.
func StdDev(xs []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	m := Mean(xs)
	var ss float64
	for _, x := range xs {
		ss += (x - m) * (x - m)
	}
	return math.Sqrt(ss / float64(len(xs)-1))
}

// MovingRanges are |x[i]-x[i-1]|.
func MovingRanges(xs []float64) []float64 {
	if len(xs) < 2 {
		return nil
	}
	out := make([]float64, 0, len(xs)-1)
	for i := 1; i < len(xs); i++ {
		out = append(out, math.Abs(xs[i]-xs[i-1]))
	}
	return out
}
