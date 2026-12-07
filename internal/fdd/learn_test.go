package fdd

import (
	"math"
	"math/rand"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// The learning detector on a simulated AHU: two weeks of five-minute
// buckets of a supply temperature driven by its valves and the outdoor air,
// with noise and, in the training history, a few hours of a fault it must
// not learn as normal. Then a normal day (nothing flagged) and a sensor
// that drifts by 2.5 °C (flagged, with a confidence and the expected value
// explained by its contributions).

func simulatedAHU(rng *rand.Rand, n int, offset func(i int) float64) []Row {
	rows := make([]Row, 0, n)
	for i := 0; i < n; i++ {
		hour := float64(i%288) / 12
		ta := 4 + 6*math.Sin(2*math.Pi*(hour-9)/24) + 0.5*rng.NormFloat64()
		hv := math.Max(0, math.Min(100, 40-3*ta+5*rng.NormFloat64()))
		cv := 0.0
		if ta > 9 {
			cv = 10 * (ta - 9)
		}
		sp := 18.0
		y := 9 + 0.12*hv - 0.08*cv + 0.2*ta + 0.3*rng.NormFloat64() + offset(i)
		rows = append(rows, Row{At: int64(i) * 300_000, Y: y, X: []float64{hv, cv, ta, sp}})
	}
	return rows
}

func TestLearningDetector(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	inputs := []string{"heating_valve", "cooling_valve", "outdoor_temp", "supply_temp_sp"}
	// Two weeks, with six hours of a coil fault (supply 4 °C low) on day 5.
	train := simulatedAHU(rng, 14*288, func(i int) float64 {
		if i >= 5*288+100 && i < 5*288+172 {
			return -4
		}
		return 0
	})
	m, err := Fit("supply_temp", inputs, train)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Usable() || m.R2 < 0.7 {
		t.Fatalf("model R² %.3f, n %d", m.R2, m.N)
	}
	// The fault in the history weighs little: the coefficients are the plant's.
	for j, want := range []float64{0.12, -0.08, 0.2} {
		if math.Abs(m.Coef[j+1]-want) > 0.02 {
			t.Errorf("%s coefficient %.3f, want %.2f", inputs[j], m.Coef[j+1], want)
		}
	}
	if m.Scale < 0.2 || m.Scale > 0.45 {
		t.Errorf("robust scale %.3f, want about the noise (0.3)", m.Scale)
	}
	checkNormalDay(t, m, rng)
	checkDrift(t, m, rng)
}

// checkNormalDay: no run of three buckets beyond 4 sigma anywhere.
func checkNormalDay(t *testing.T, m *Model, rng *rand.Rand) {
	normal := simulatedAHU(rng, 288, func(int) float64 { return 0 })
	for i := MinRun; i <= len(normal); i++ {
		if f := m.Detect(normal[:i], ZLimit, MinRun); f.Deviation {
			t.Fatalf("normal day flagged at bucket %d: %+v", i, f)
		}
	}
}

// checkDrift: the sensor drifts by 2.5 °C from bucket 150 on.
func checkDrift(t *testing.T, m *Model, rng *rand.Rand) {
	drift := simulatedAHU(rng, 288, func(i int) float64 {
		if i >= 150 {
			return 2.5
		}
		return 0
	})
	f := m.Detect(drift[:149], ZLimit, MinRun)
	if f.Deviation {
		t.Fatalf("flagged before the drift: %+v", f)
	}
	flagged := -1
	for i := 150; i <= len(drift); i++ {
		if f = m.Detect(drift[:i], ZLimit, MinRun); f.Deviation {
			flagged = i
			break
		}
	}
	if flagged < 0 || flagged > 150+MinRun+2 {
		t.Fatalf("drift flagged at %d", flagged)
	}
	if f.Z < ZLimit || f.Confidence < 0.6 || f.Confidence > 1 {
		t.Errorf("finding %+v", f)
	}
	sum := 0.0
	for _, v := range f.Contributions {
		sum += v
	}
	if math.Abs(sum-f.Expected) > 0.01 {
		t.Errorf("the contributions %v add up to %.3f, not the expected %.3f", f.Contributions, sum, f.Expected)
	}
}

func TestLearningNeedsHistoryAndAFit(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	if _, err := Fit("supply_temp", []string{"x"}, simulatedAHU(rng, 50, func(int) float64 { return 0 })); err != ErrNotEnoughData {
		t.Errorf("short history: %v", err)
	}
	// A target nothing explains: the model fits, but is not usable.
	rows := make([]Row, 400)
	for i := range rows {
		rows[i] = Row{At: int64(i), Y: rng.NormFloat64(), X: []float64{rng.NormFloat64(), 0}}
	}
	m, err := Fit("t", []string{"a", "constant"}, rows)
	if err != nil {
		t.Fatal(err)
	}
	if m.Usable() {
		t.Errorf("noise explained by noise: R² %.3f", m.R2)
	}
}

func TestBuckets(t *testing.T) {
	// A fan that runs for the second half hour; a target that holds 20 then
	// 22; an input sampled once.
	target := []calc.Sample{{Ts: 0, V: 20}, {Ts: 2_700_000, V: 22}}
	input := []calc.Sample{{Ts: 0, V: 50}}
	gate := []calc.Sample{{Ts: 0, V: 0}, {Ts: 1_800_000, V: 1}}
	rows := Buckets(target, [][]calc.Sample{input}, gate, 0, 3_600_000, 900)
	if len(rows) != 2 || rows[0].Y != 20 || rows[1].Y != 22 || rows[1].X[0] != 50 {
		t.Errorf("rows %+v", rows)
	}
}
