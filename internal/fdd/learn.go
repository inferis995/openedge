package fdd

import (
	"errors"
	"math"
	"sort"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// The learning detector: a model of each unit's normal behaviour fitted on
// its own history, with no per-site tuning.
//
// For an AHU it is a linear regression of the supply temperature on what
// drives it (the heating and cooling valves, the outdoor or mixed air, the
// setpoint), fitted by iteratively reweighted least squares with Huber
// weights so that the faults already in the history weigh little. The
// residuals of the training set give a robust centre and scale (median and
// 1.4826 × MAD). Live, each bucket's residual becomes a robust z-score; a
// run of buckets all beyond the limit on the same side is a deviation.
//
// Explainable — the expected value is a sum of named contributions, the
// deviation is in units of the unit's own normal scatter — and cheap: the
// training is a 6×6 linear system per iteration over a few thousand rows,
// once a day per unit.

// Row is one bucket: the target's average and its inputs' averages.
type Row struct {
	At int64     `json:"at"`
	Y  float64   `json:"y"`
	X  []float64 `json:"x"`
}

// Model is a unit's learned normal behaviour.
type Model struct {
	Target string   `json:"target"`
	Inputs []string `json:"inputs"`
	// Coef is the intercept, then one coefficient per input (in the inputs'
	// own units).
	Coef []float64 `json:"coef"`
	// Center and Scale are the residuals' median and robust spread.
	Center float64 `json:"center"`
	Scale  float64 `json:"scale"`
	R2     float64 `json:"r2"`
	N      int     `json:"n"`
	From   int64   `json:"from"`
	To     int64   `json:"to"`
	// BucketS is the bucket the rows were averaged over (seconds).
	BucketS int `json:"bucket_s"`
}

// Learning defaults.
const (
	MinTrainRows  = 200
	DefaultBucket = 300
	ZLimit        = 4.0
	MinRun        = 3
	minScale      = 0.05
)

// ErrNotEnoughData is returned when the history is too short to learn from.
var ErrNotEnoughData = errors.New("not enough history to learn from")

// Fit learns a model from rows.
func Fit(target string, inputs []string, rows []Row) (*Model, error) {
	if len(rows) < MinTrainRows {
		return nil, ErrNotEnoughData
	}
	k := len(inputs)
	// Standardize the inputs; a constant input carries no information.
	mean, std := make([]float64, k), make([]float64, k)
	for j := 0; j < k; j++ {
		for _, r := range rows {
			mean[j] += r.X[j]
		}
		mean[j] /= float64(len(rows))
		for _, r := range rows {
			d := r.X[j] - mean[j]
			std[j] += d * d
		}
		std[j] = math.Sqrt(std[j] / float64(len(rows)))
	}
	z := func(r Row) []float64 {
		v := make([]float64, k+1)
		v[0] = 1
		for j := 0; j < k; j++ {
			if std[j] > 1e-9 {
				v[j+1] = (r.X[j] - mean[j]) / std[j]
			}
		}
		return v
	}
	w := make([]float64, len(rows))
	for i := range w {
		w[i] = 1
	}
	var beta []float64
	for iter := 0; iter < 8; iter++ {
		b, err := weightedLS(rows, z, w, k+1)
		if err != nil {
			return nil, err
		}
		beta = b
		res := residuals(rows, z, beta)
		_, s := robustScale(res)
		c := 1.345 * math.Max(s, minScale)
		for i, r := range res {
			if a := math.Abs(r); a > c {
				w[i] = c / a
			} else {
				w[i] = 1
			}
		}
	}
	// Back to the inputs' own units.
	coef := make([]float64, k+1)
	coef[0] = beta[0]
	for j := 0; j < k; j++ {
		if std[j] > 1e-9 {
			coef[j+1] = beta[j+1] / std[j]
			coef[0] -= beta[j+1] * mean[j] / std[j]
		}
	}
	m := &Model{Target: target, Inputs: append([]string(nil), inputs...), Coef: coef, N: len(rows),
		From: rows[0].At, To: rows[len(rows)-1].At}
	res := make([]float64, len(rows))
	var ym, sst, sse float64
	for i, r := range rows {
		res[i] = r.Y - m.Predict(r.X)
		ym += r.Y
	}
	ym /= float64(len(rows))
	m.Center, m.Scale = robustScale(res)
	m.Scale = math.Max(m.Scale, minScale)
	for i, r := range rows {
		sst += (r.Y - ym) * (r.Y - ym)
		sse += res[i] * res[i]
	}
	if sst > 0 {
		m.R2 = round(math.Max(0, 1-sse/sst), 4)
	}
	return m, nil
}

// Predict is the expected target for the inputs.
func (m *Model) Predict(x []float64) float64 {
	v := m.Coef[0]
	for j := range m.Inputs {
		if j < len(x) {
			v += m.Coef[j+1] * x[j]
		}
	}
	return v
}

// Z is a row's robust z-score.
func (m *Model) Z(r Row) float64 {
	return (r.Y - m.Predict(r.X) - m.Center) / m.Scale
}

// Finding is what the detector says about the latest buckets.
type Finding struct {
	Deviation  bool    `json:"deviation"`
	Z          float64 `json:"z"`
	Expected   float64 `json:"expected"`
	Actual     float64 `json:"actual"`
	Confidence float64 `json:"confidence"`
	// Contributions are what each input adds to the expected value at the
	// latest bucket (the intercept as "baseline").
	Contributions map[string]float64 `json:"contributions"`
	At            int64              `json:"at"`
}

// Detect looks at the latest rows (oldest first): a deviation is the last
// minRun rows all beyond limit on the same side.
func (m *Model) Detect(recent []Row, limit float64, minRun int) Finding {
	var f Finding
	if len(recent) == 0 {
		return f
	}
	last := recent[len(recent)-1]
	f.At, f.Actual, f.Expected = last.At, round(last.Y, 3), round(m.Predict(last.X)+m.Center, 3)
	f.Contributions = map[string]float64{"baseline": round(m.Coef[0]+m.Center, 3)}
	for j, in := range m.Inputs {
		f.Contributions[in] = round(m.Coef[j+1]*last.X[j], 3)
	}
	if len(recent) < minRun {
		f.Z = round(m.Z(last), 2)
		return f
	}
	zs := make([]float64, 0, minRun)
	sign := 0.0
	all := true
	for _, r := range recent[len(recent)-minRun:] {
		z := m.Z(r)
		zs = append(zs, z)
		if math.Abs(z) <= limit {
			all = false
		}
		s := math.Copysign(1, z)
		if sign == 0 {
			sign = s
		} else if s != sign {
			all = false
		}
	}
	sort.Float64s(zs)
	med := zs[len(zs)/2]
	f.Z = round(med, 2)
	f.Deviation = all
	if all {
		f.Confidence = m.confidence(math.Abs(med), limit)
	}
	return f
}

// confidence in a deviation: how well the model explains the unit (R²), how
// much it learned from (N rows) and how far beyond the limit the deviation
// is. 0..1.
func (m *Model) confidence(absZ, limit float64) float64 {
	fit := clamp((m.R2-0.3)/0.6, 0, 1)
	size := 1 - math.Exp(-float64(m.N)/300)
	excess := clamp(0.5+(absZ-limit)/(2*limit), 0, 1)
	return round(fit*size*excess, 2)
}

// Usable says whether the model explains the unit well enough to judge it.
func (m *Model) Usable() bool { return m != nil && m.N >= MinTrainRows && m.R2 >= 0.5 }

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func residuals(rows []Row, z func(Row) []float64, beta []float64) []float64 {
	out := make([]float64, len(rows))
	for i, r := range rows {
		v := z(r)
		p := 0.0
		for j := range beta {
			p += beta[j] * v[j]
		}
		out[i] = r.Y - p
	}
	return out
}

// weightedLS solves the weighted normal equations (with a whisker of ridge
// so a column of zeros cannot make them singular).
func weightedLS(rows []Row, z func(Row) []float64, w []float64, n int) ([]float64, error) {
	a := make([][]float64, n)
	for i := range a {
		a[i] = make([]float64, n+1)
	}
	for i, r := range rows {
		v := z(r)
		for p := 0; p < n; p++ {
			for q := 0; q < n; q++ {
				a[p][q] += w[i] * v[p] * v[q]
			}
			a[p][n] += w[i] * v[p] * r.Y
		}
	}
	for p := 1; p < n; p++ {
		a[p][p] += 1e-6 * float64(len(rows))
	}
	return gauss(a)
}

// gauss solves an augmented system with partial pivoting.
func gauss(a [][]float64) ([]float64, error) {
	n := len(a)
	for c := 0; c < n; c++ {
		p := c
		for r := c + 1; r < n; r++ {
			if math.Abs(a[r][c]) > math.Abs(a[p][c]) {
				p = r
			}
		}
		if math.Abs(a[p][c]) < 1e-12 {
			return nil, errors.New("singular system")
		}
		a[c], a[p] = a[p], a[c]
		for r := c + 1; r < n; r++ {
			f := a[r][c] / a[c][c]
			for k := c; k <= n; k++ {
				a[r][k] -= f * a[c][k]
			}
		}
	}
	x := make([]float64, n)
	for r := n - 1; r >= 0; r-- {
		s := a[r][n]
		for k := r + 1; k < n; k++ {
			s -= a[r][k] * x[k]
		}
		x[r] = s / a[r][r]
	}
	return x, nil
}

// robustScale is the median and 1.4826 × the median absolute deviation.
func robustScale(v []float64) (float64, float64) {
	if len(v) == 0 {
		return 0, 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	med := median(s)
	for i := range s {
		s[i] = math.Abs(s[i] - med)
	}
	sort.Float64s(s)
	return med, 1.4826 * median(s)
}

func median(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// Buckets averages a unit's series into rows of bucketS seconds over
// [from, to): the target, then each input, time-weighted (sample and hold),
// keeping only buckets where every series has a value and, when gate is
// given, the gate (the fan) was on for more than half the bucket.
func Buckets(target []calc.Sample, inputs [][]calc.Sample, gate []calc.Sample, from, to int64, bucketS int) []Row {
	if bucketS <= 0 {
		bucketS = DefaultBucket
	}
	step := int64(bucketS) * 1000
	var out []Row
	for t := from; t+step <= to; t += step {
		if gate != nil {
			g, _, ok := calc.WindowAvg(window(gate, t, t+step), t, t+step)
			if !ok || g < 0.5 {
				continue
			}
		}
		y, _, ok := calc.WindowAvg(window(target, t, t+step), t, t+step)
		if !ok {
			continue
		}
		row := Row{At: t + step, Y: y, X: make([]float64, len(inputs))}
		good := true
		for j, s := range inputs {
			v, _, vok := calc.WindowAvg(window(s, t, t+step), t, t+step)
			if !vok {
				good = false
				break
			}
			row.X[j] = v
		}
		if good {
			out = append(out, row)
		}
	}
	return out
}

// window is the part of a sorted series a window function over (from, to]
// reads: the sample held at from, then those up to to.
func window(s []calc.Sample, from, to int64) []calc.Sample {
	i := sort.Search(len(s), func(i int) bool { return s[i].Ts > from })
	if i > 0 {
		i--
	}
	j := sort.Search(len(s), func(j int) bool { return s[j].Ts > to })
	return s[i:j]
}
