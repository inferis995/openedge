// Package utility computes the indicators of the Utility pack from tag
// history: water balance and minimum night flow of a district, and the
// performance of a photovoltaic plant (IEC 61724-1 basic: performance
// ratio, reference and final yields, availability).
//
// History is a series of samples kept by exception: a value holds until
// the next one. Every integral and average here is time-weighted on that
// step function, so a flow that did not change for an hour counts for an
// hour, not for one sample.
package utility

import (
	"math"
	"sort"
	"time"
)

// Sample is one stored value.
type Sample struct {
	T time.Time
	V float64
}

// Series is a tag's samples in a window and the last one before it.
type Series struct {
	Prev    *Sample
	Samples []Sample
}

// steps walks the step function over [from, to): fn gets each interval
// and the value held through it. Time before the first known value is
// not covered.
func (s *Series) steps(from, to time.Time, fn func(a, b time.Time, v float64)) {
	pts := s.Samples
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].T.Before(pts[j].T) })
	have := false
	var cur float64
	if s.Prev != nil && !s.Prev.T.After(from) {
		have, cur = true, s.Prev.V
	}
	at := from
	for _, p := range pts {
		if p.T.Before(from) {
			have, cur = true, p.V
			continue
		}
		if !p.T.Before(to) {
			break
		}
		if have && p.T.After(at) {
			fn(at, p.T, cur)
		}
		at = p.T
		have, cur = true, p.V
	}
	if have && to.After(at) {
		fn(at, to, cur)
	}
}

// Integral is ∫ value dt in value·hours (a flow in m³/h gives m³, a power
// in kW gives kWh) and the time it covers.
func (s *Series) Integral(from, to time.Time) (float64, time.Duration) {
	var sum float64
	var covered time.Duration
	s.steps(from, to, func(a, b time.Time, v float64) {
		d := b.Sub(a)
		sum += v * d.Hours()
		covered += d
	})
	return sum, covered
}

// Increase is how much a totalizer (a volume or energy counter) grew in
// the window: the sum of its rises; a fall is a reset, and the new value
// counts from zero.
func (s *Series) Increase(from, to time.Time) float64 {
	pts := append([]Sample(nil), s.Samples...)
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].T.Before(pts[j].T) })
	var last *float64
	if s.Prev != nil && !s.Prev.T.After(from) {
		v := s.Prev.V
		last = &v
	}
	var sum float64
	for _, p := range pts {
		if p.T.Before(from) {
			v := p.V
			last = &v
			continue
		}
		if !p.T.Before(to) {
			break
		}
		if last != nil {
			if p.V >= *last {
				sum += p.V - *last
			} else {
				sum += p.V
			}
		}
		v := p.V
		last = &v
	}
	return sum
}

// Bucket is the time-weighted average of a series over one interval.
type Bucket struct {
	Start   time.Time     `json:"start"`
	Avg     float64       `json:"avg"`
	Covered time.Duration `json:"-"`
}

// Buckets averages the series over consecutive intervals of size width.
func (s *Series) Buckets(from, to time.Time, width time.Duration) []Bucket {
	var out []Bucket
	for a := from; a.Before(to); a = a.Add(width) {
		b := a.Add(width)
		if b.After(to) {
			b = to
		}
		sum, cov := s.Integral(a, b)
		bk := Bucket{Start: a, Covered: cov}
		if cov > 0 {
			bk.Avg = sum / cov.Hours()
		}
		out = append(out, bk)
	}
	return out
}

// Balance is a district's water balance over a window.
type Balance struct {
	InputM3  float64 `json:"input_m3"`
	OutputM3 float64 `json:"output_m3"`
	LossM3   float64 `json:"loss_m3"`
	LossPct  float64 `json:"loss_pct"`
	// Coverage is the share of the window every meter had a value for.
	Coverage float64 `json:"coverage"`
}

// WaterBalance is inputs minus outputs. measure "flow" integrates rates in
// m³/h; "volume" takes the growth of totalizers in m³.
func WaterBalance(inputs, outputs []Series, measure string, from, to time.Time) Balance {
	var b Balance
	window := to.Sub(from)
	coverage := 1.0
	sum := func(list []Series) float64 {
		var t float64
		for i := range list {
			if measure == "volume" {
				t += list[i].Increase(from, to)
				continue
			}
			v, cov := list[i].Integral(from, to)
			t += v
			if window > 0 {
				coverage = math.Min(coverage, cov.Seconds()/window.Seconds())
			}
		}
		return t
	}
	b.InputM3, b.OutputM3 = sum(inputs), sum(outputs)
	b.LossM3 = b.InputM3 - b.OutputM3
	if b.InputM3 > 0 {
		b.LossPct = 100 * b.LossM3 / b.InputM3
	}
	b.Coverage = coverage
	return b
}

// NightFlow is a district's minimum night flow for one night.
type NightFlow struct {
	MNF     float64   `json:"mnf_m3h"`
	At      time.Time `json:"at"`
	Avg     float64   `json:"avg_m3h"`
	Buckets int       `json:"buckets"`
}

// MinimumNightFlow is the lowest average net inflow (inputs − outputs, in
// m³/h) over buckets of width within [from, to): what flows in while
// nobody draws water is mostly leakage. Buckets where a meter has no value
// are left out; ok is false when none is complete.
func MinimumNightFlow(inputs, outputs []Series, from, to time.Time, width time.Duration) (NightFlow, bool) {
	var nf NightFlow
	n := int(math.Ceil(to.Sub(from).Seconds() / width.Seconds()))
	if n <= 0 {
		return nf, false
	}
	net := make([]float64, n)
	complete := make([]bool, n)
	starts := make([]time.Time, n)
	for i := range complete {
		complete[i] = true
	}
	add := func(list []Series, sign float64) {
		for k := range list {
			for i, b := range list[k].Buckets(from, to, width) {
				if i >= n {
					break
				}
				starts[i] = b.Start
				full := b.Covered >= width-time.Second || (i == n-1 && b.Covered > 0)
				if !full {
					complete[i] = false
				}
				net[i] += sign * b.Avg
			}
		}
	}
	add(inputs, 1)
	add(outputs, -1)
	first := true
	var sum float64
	for i := 0; i < n; i++ {
		if !complete[i] {
			continue
		}
		nf.Buckets++
		sum += net[i]
		if first || net[i] < nf.MNF {
			nf.MNF, nf.At, first = net[i], starts[i], false
		}
	}
	if nf.Buckets == 0 {
		return nf, false
	}
	nf.Avg = sum / float64(nf.Buckets)
	return nf, true
}

// PVPerformance is a plant's performance over a window (IEC 61724-1).
type PVPerformance struct {
	EnergyKWh         float64 `json:"energy_kwh"`
	ExportKWh         float64 `json:"export_kwh"`
	IrradiationKWhM2  float64 `json:"irradiation_kwh_m2"`
	ReferenceYieldH   float64 `json:"reference_yield_h"`      // Yr = H / G_STC
	FinalYieldKWhKWp  float64 `json:"specific_yield_kwh_kwp"` // Yf = E / P0
	PerformanceRatio  float64 `json:"performance_ratio"`      // PR = Yf / Yr
	AvailabilityPct   float64 `json:"availability_pct"`
	SunHours          float64 `json:"sun_hours"`
	ProducingSunHours float64 `json:"producing_sun_hours"`
}

// GSTC is the irradiance of the standard test conditions, kW/m².
const GSTC = 1.0

// Ratios fills the yields and the performance ratio from the energy, the
// irradiation and the peak power (kWp, at STC).
func (p *PVPerformance) Ratios(peakKWp float64) {
	p.ReferenceYieldH = p.IrradiationKWhM2 / GSTC
	if peakKWp > 0 {
		p.FinalYieldKWhKWp = p.EnergyKWh / peakKWp
	}
	if p.ReferenceYieldH > 0 {
		p.PerformanceRatio = p.FinalYieldKWhKWp / p.ReferenceYieldH
	}
}

// Availability is the share of the time with sun (irradiance at or above
// threshold W/m²) during which the plant produced (power above minKW).
func Availability(irradiance, power *Series, from, to time.Time, thresholdWm2, minKW float64) (pct, sunH, producingH float64) {
	var cuts []time.Time
	cuts = append(cuts, from, to)
	collect := func(s *Series) {
		s.steps(from, to, func(a, b time.Time, _ float64) { cuts = append(cuts, a, b) })
	}
	collect(irradiance)
	collect(power)
	sort.Slice(cuts, func(i, j int) bool { return cuts[i].Before(cuts[j]) })
	valueAt := func(s *Series, a, b time.Time) (float64, bool) {
		var v float64
		ok := false
		s.steps(a, b, func(_, _ time.Time, x float64) { v, ok = x, true })
		return v, ok
	}
	for i := 0; i+1 < len(cuts); i++ {
		a, b := cuts[i], cuts[i+1]
		if !b.After(a) {
			continue
		}
		g, ok := valueAt(irradiance, a, b)
		if !ok || g < thresholdWm2 {
			continue
		}
		d := b.Sub(a).Hours()
		sunH += d
		if w, ok := valueAt(power, a, b); ok && w > minKW {
			producingH += d
		}
	}
	if sunH > 0 {
		pct = 100 * producingH / sunH
	}
	return pct, sunH, producingH
}
