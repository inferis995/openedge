package scaling_test

import (
	"math"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

func near(t *testing.T, what string, got interface{}, want float64) {
	t.Helper()
	f, ok := got.(float64)
	if !ok || math.Abs(f-want) > 1e-6 {
		t.Errorf("%s: got %v, want %g", what, got, want)
	}
}

// A differential pressure cell on an orifice plate: a quarter of the pressure
// is half of the flow.
func TestSquareRoot(t *testing.T) {
	flow := scaling.Config{Enabled: true, Mode: scaling.SquareRoot, RawMin: 4, RawMax: 20, EuMin: 0, EuMax: 200, Cutoff: 2}
	near(t, "a quarter", scaling.Convert(8.0, &flow).Value, 100)
	near(t, "full", scaling.Convert(20.0, &flow).Value, 200)
	near(t, "below zero pressure", scaling.Convert(3.9, &flow).Value, 0)
	// sqrt makes the noise near zero large: 0.03 % of the pressure is 1.7 % of
	// the flow. The cut-off stops a totalizer from adding it up.
	near(t, "at rest", scaling.Convert(4.005, &flow).Value, 0)
	near(t, "just above the cut-off", scaling.Convert(4.01, &flow).Value, 5)

	raw, err := scaling.ToDevice(100.0, "REAL", &flow)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "back to the device", raw, 8)
}

func TestTable(t *testing.T) {
	tank := scaling.Config{Enabled: true, Mode: scaling.Table,
		Table: models.ScalingTable{{Raw: 0, Eu: 0}, {Raw: 100, Eu: 50}, {Raw: 200, Eu: 400}}}
	near(t, "first segment", scaling.Convert(50.0, &tank).Value, 25)
	near(t, "a point", scaling.Convert(100.0, &tank).Value, 50)
	near(t, "second segment", scaling.Convert(150.0, &tank).Value, 225)
	near(t, "beyond the end, along the last segment", scaling.Convert(210.0, &tank).Value, 435)
	tank.Clamp = true
	near(t, "beyond the end, held", scaling.Convert(210.0, &tank).Value, 400)
	for _, eu := range []float64{0, 25, 50, 225, 400} {
		raw, err := scaling.ToDevice(eu, "REAL", &tank)
		if err != nil {
			t.Fatalf("%g: %v", eu, err)
		}
		near(t, "round trip", scaling.Convert(raw, &tank).Value, eu)
	}
	// What is almost nothing is nothing where the table begins, whatever the
	// range of the linear conversion says.
	draught := scaling.Config{Enabled: true, Mode: scaling.Table, EuMin: 0, EuMax: 100, Cutoff: 5,
		Table: models.ScalingTable{{Raw: 0, Eu: 20}, {Raw: 100, Eu: 120}}}
	near(t, "below the cut-off", scaling.Convert(3.0, &draught).Value, 20)
	near(t, "above it", scaling.Convert(6.0, &draught).Value, 26)
	upDown := scaling.Config{Enabled: true, Mode: scaling.Table,
		Table: models.ScalingTable{{Raw: 0, Eu: 0}, {Raw: 100, Eu: 50}, {Raw: 200, Eu: 10}}}
	if raw, err := scaling.ToDevice(20.0, "REAL", &upDown); err == nil {
		t.Errorf("20 is reached twice and was written as %v", raw)
	}
}

// A broken wire on a 4-20 mA loop reads 0 mA. Clamped it became the start of
// the range, 0 bar, with good quality: an empty tank that is full.
func TestABrokenWireIsNotAMeasurement(t *testing.T) {
	cfg := scaling.Config{Enabled: true, RawMin: 4, RawMax: 20, EuMin: 0, EuMax: 10, Clamp: true,
		FaultLow: f64(3.6), FaultHigh: f64(21)}
	for _, raw := range []float64{0, 3.5, 21.5} {
		r := scaling.Convert(raw, &cfg)
		if r.Value != nil || r.Quality != models.QualityBad || r.Reason != models.ReasonSensor {
			t.Errorf("%g mA: %+v", raw, r)
		}
	}
	// Between the end of the range and the fault limit it is a good value.
	for _, raw := range []float64{3.8, 20.5} {
		if r := scaling.Convert(raw, &cfg); r.Quality != models.QualityGood {
			t.Errorf("%g mA: %+v", raw, r)
		}
	}
	// The limits hold on a tag that converts nothing.
	if r := scaling.Convert(int16(32767), &scaling.Config{FaultHigh: f64(32511)}); r.Quality != models.QualityBad {
		t.Errorf("an S7 analog input in overflow: %+v", r)
	}
}

// Without fault limits a clamped value says so when it is held well beyond
// what a transmitter gives, and only then.
func TestAClampedValueIsMarked(t *testing.T) {
	cfg := scaling.Config{Enabled: true, RawMin: 4, RawMax: 20, EuMin: 0, EuMax: 10, Clamp: true}
	if r := scaling.Convert(3.9, &cfg); r.Quality != models.QualityGood || r.Value != 0.0 {
		t.Errorf("3.9 mA, an empty tank: %+v", r)
	}
	r := scaling.Convert(0.0, &cfg)
	if r.Quality != models.QualityUncertain || r.Reason != models.ReasonRange || r.Value != 0.0 {
		t.Errorf("0 mA held at 0 bar: %+v", r)
	}
}

func TestAnEmptyRangeIsAConfigurationError(t *testing.T) {
	r := scaling.Convert(5.0, &scaling.Config{Enabled: true, RawMin: 3, RawMax: 3, EuMax: 100})
	if r.Quality != models.QualityBad || r.Reason != models.ReasonConfig {
		t.Errorf("raw counts shown as engineering units: %+v", r)
	}
}

func TestValidate(t *testing.T) {
	ok := scaling.Config{Enabled: true, RawMax: 100, EuMax: 10}
	if err := ok.Validate("INT"); err != nil {
		t.Errorf("a plain range: %v", err)
	}
	if err := (&scaling.Config{RawMin: 5, RawMax: 5}).Validate("INT"); err != nil {
		t.Errorf("a range nobody uses must not stop the tag from being saved: %v", err)
	}
	for want, c := range map[string]struct {
		cfg scaling.Config
		dt  string
	}{
		"raw range is empty":         {scaling.Config{Enabled: true, RawMin: 5, RawMax: 5, EuMax: 1}, "INT"},
		"engineering range is empty": {scaling.Config{Enabled: true, RawMax: 5}, "INT"},
		"cannot be scaled":           {ok, "BOOL"},
		"at least two points":        {scaling.Config{Enabled: true, Mode: scaling.Table}, "INT"},
		"must grow":                  {scaling.Config{Enabled: true, Mode: scaling.Table, Table: models.ScalingTable{{Raw: 2}, {Raw: 1}}}, "INT"},
		"unknown scaling mode":       {scaling.Config{Enabled: true, Mode: "cubic", RawMax: 1, EuMax: 1}, "INT"},
		"fault limit":                {scaling.Config{FaultLow: f64(5), FaultHigh: f64(4)}, "INT"},
		"can be written is above":    {scaling.Config{WriteMin: f64(5), WriteMax: f64(4)}, "INT"},
		"has no limits":              {scaling.Config{WriteMin: f64(5)}, "STRING"},
		"percentage":                 {scaling.Config{Enabled: true, RawMax: 1, EuMax: 1, Cutoff: 100}, "INT"},
	} {
		if err := c.cfg.Validate(c.dt); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error with %q, got %v", want, err)
		}
	}
}
