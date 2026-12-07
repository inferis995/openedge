package energy

import (
	"errors"
	"fmt"
	"math"
)

// Energy baselines and EnPIs (ISO 50006).
//
// A baseline is a model of how much energy a meter (or a set of meters)
// takes on a day, given the relevant variables of that day: degree-days from
// an outdoor temperature, production, occupancy… The model is a linear
// regression fitted on a baseline period; on every later day it says what
// the energy would have been, and the difference with what was measured is
// the deviation. Its running sum is the CUSUM: a line that turns downwards
// is a saving.

// Model is a fitted linear regression y = Intercept + Σ Coef[i]·x[i].
type Model struct {
	Intercept float64   `json:"intercept"`
	Coef      []float64 `json:"coef"`
	// R2 is the coefficient of determination, AdjR2 adjusted for the number
	// of variables.
	R2    float64 `json:"r2"`
	AdjR2 float64 `json:"adj_r2"`
	// RMSE is the root mean square error with n − p degrees of freedom (p
	// parameters, the intercept included), CVRMSE that divided by the mean
	// of y (ASHRAE Guideline 14).
	RMSE   float64 `json:"rmse"`
	CVRMSE float64 `json:"cv_rmse"`
	N      int     `json:"n"`
	MeanY  float64 `json:"mean_y"`
}

// Predict is the model's y for the variables x.
func (m *Model) Predict(x []float64) float64 {
	y := m.Intercept
	for i, c := range m.Coef {
		if i < len(x) {
			y += c * x[i]
		}
	}
	return y
}

// ErrTooFewPoints is returned when there are not enough days to fit.
var ErrTooFewPoints = errors.New("not enough days to fit the model")

// Fit fits y = b0 + Σ bi·xi by ordinary least squares. xs[k] is the k-th
// observation's variables (all the same length, possibly none: then the
// model is the mean). It needs more observations than parameters, and
// variables that are not constant or copies of each other.
func Fit(xs [][]float64, y []float64) (*Model, error) {
	n := len(y)
	if n != len(xs) {
		return nil, fmt.Errorf("%d observations of the variables, %d of the energy", len(xs), n)
	}
	k := 0
	if n > 0 {
		k = len(xs[0])
	}
	p := k + 1
	if n <= p {
		return nil, ErrTooFewPoints
	}
	// Normal equations (XᵀX) b = Xᵀy, on centered variables for accuracy.
	meanX := make([]float64, k)
	var meanY float64
	for i := 0; i < n; i++ {
		if len(xs[i]) != k {
			return nil, fmt.Errorf("observation %d has %d variables, want %d", i, len(xs[i]), k)
		}
		for j := 0; j < k; j++ {
			meanX[j] += xs[i][j]
		}
		meanY += y[i]
	}
	for j := range meanX {
		meanX[j] /= float64(n)
	}
	meanY /= float64(n)
	a := make([][]float64, k)
	for j := range a {
		a[j] = make([]float64, k+1)
	}
	for i := 0; i < n; i++ {
		dy := y[i] - meanY
		for r := 0; r < k; r++ {
			dr := xs[i][r] - meanX[r]
			for c := 0; c < k; c++ {
				a[r][c] += dr * (xs[i][c] - meanX[c])
			}
			a[r][k] += dr * dy
		}
	}
	coef, err := solve(a)
	if err != nil {
		return nil, err
	}
	m := &Model{Coef: coef, N: n, MeanY: meanY}
	m.Intercept = meanY
	for j := 0; j < k; j++ {
		m.Intercept -= coef[j] * meanX[j]
	}
	var ssRes, ssTot float64
	for i := 0; i < n; i++ {
		e := y[i] - m.Predict(xs[i])
		ssRes += e * e
		d := y[i] - meanY
		ssTot += d * d
	}
	if ssTot > 0 {
		m.R2 = 1 - ssRes/ssTot
		if n-p > 0 {
			m.AdjR2 = 1 - (1-m.R2)*float64(n-1)/float64(n-p)
		}
	} else {
		m.R2, m.AdjR2 = 1, 1
	}
	m.RMSE = math.Sqrt(ssRes / float64(n-p))
	if meanY != 0 {
		m.CVRMSE = m.RMSE / math.Abs(meanY)
	}
	return m, nil
}

// solve solves the augmented system a (k × k+1) by Gauss–Jordan elimination
// with partial pivoting.
func solve(a [][]float64) ([]float64, error) {
	k := len(a)
	for col := 0; col < k; col++ {
		piv := col
		for r := col + 1; r < k; r++ {
			if math.Abs(a[r][col]) > math.Abs(a[piv][col]) {
				piv = r
			}
		}
		scale := 0.0
		for c := 0; c < k; c++ {
			scale = math.Max(scale, math.Abs(a[col][c]))
		}
		if math.Abs(a[piv][col]) <= 1e-12*math.Max(scale, 1) {
			return nil, fmt.Errorf("variable %d is constant or a combination of the others over the period: the model cannot tell them apart", col+1)
		}
		a[col], a[piv] = a[piv], a[col]
		for r := 0; r < k; r++ {
			if r == col {
				continue
			}
			f := a[r][col] / a[col][col]
			for c := col; c <= k; c++ {
				a[r][c] -= f * a[col][c]
			}
		}
	}
	out := make([]float64, k)
	for i := 0; i < k; i++ {
		out[i] = a[i][k] / a[i][i]
	}
	return out, nil
}

// Thresholds a baseline model must meet to be accepted.
type Thresholds struct {
	R2Min     float64 `json:"r2_min"`
	CVRMSEMax float64 `json:"cv_rmse_max"`
}

// DefaultThresholds: R² of at least 0.75 and a CV(RMSE) of at most 20 % on
// daily data (ASHRAE Guideline 14 asks 15 % monthly and 30 % hourly).
var DefaultThresholds = Thresholds{R2Min: 0.75, CVRMSEMax: 0.20}

// Accepts reports whether the model meets the thresholds, and why not.
func (t Thresholds) Accepts(m *Model) (bool, string) {
	if m == nil {
		return false, "no model"
	}
	if len(m.Coef) > 0 && m.R2 < t.R2Min {
		return false, fmt.Sprintf("R² %.3f below %.2f", m.R2, t.R2Min)
	}
	if m.CVRMSE > t.CVRMSEMax {
		return false, fmt.Sprintf("CV(RMSE) %.1f %% above %.1f %%", m.CVRMSE*100, t.CVRMSEMax*100)
	}
	return true, ""
}

// HeatingDegreeDays of a day with mean outdoor temperature t over base.
func HeatingDegreeDays(t, base float64) float64 { return math.Max(0, base-t) }

// CoolingDegreeDays of a day with mean outdoor temperature t over base.
func CoolingDegreeDays(t, base float64) float64 { return math.Max(0, t-base) }

// CusumPoint is one day of the reporting period against the baseline.
type CusumPoint struct {
	Day      string  `json:"day"`
	Actual   float64 `json:"actual"`
	Expected float64 `json:"expected"`
	// Deviation is actual − expected (negative: less energy than the
	// baseline predicts), DeviationPct relative to expected.
	Deviation    float64  `json:"deviation"`
	DeviationPct *float64 `json:"deviation_pct"`
	Cusum        float64  `json:"cusum"`
}

// CusumSummary sums the reporting period.
type CusumSummary struct {
	Points   []CusumPoint `json:"points"`
	Actual   float64      `json:"actual"`
	Expected float64      `json:"expected"`
	// Savings is expected − actual (positive: energy saved); SavingsPct
	// relative to expected.
	Savings    float64  `json:"savings"`
	SavingsPct *float64 `json:"savings_pct"`
}

// Cusum works out the deviation of each day and their running sum.
func Cusum(days []string, actual, expected []float64) CusumSummary {
	out := CusumSummary{Points: make([]CusumPoint, 0, len(days))}
	var run float64
	for i, d := range days {
		dev := actual[i] - expected[i]
		run += dev
		p := CusumPoint{Day: d, Actual: actual[i], Expected: expected[i], Deviation: dev, Cusum: run}
		if expected[i] != 0 {
			v := dev / expected[i] * 100
			p.DeviationPct = &v
		}
		out.Points = append(out.Points, p)
		out.Actual += actual[i]
		out.Expected += expected[i]
	}
	out.Savings = out.Expected - out.Actual
	if out.Expected != 0 {
		v := out.Savings / out.Expected * 100
		out.SavingsPct = &v
	}
	return out
}
