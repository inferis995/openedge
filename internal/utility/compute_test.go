package utility

import (
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestIntegralHoldsValues(t *testing.T) {
	// 10 m³/h from before the window, 20 from 00:30, 40 from 01:30.
	s := Series{Prev: &Sample{at(-10), 10}, Samples: []Sample{{at(30), 20}, {at(90), 40}}}
	v, cov := s.Integral(at(0), at(120))
	// 0.5 h × 10 + 1 h × 20 + 0.5 h × 40 = 45 m³
	if !near(v, 45) || cov != 2*time.Hour {
		t.Fatalf("integral %v over %v", v, cov)
	}
	// Without a value before the window, it starts at the first sample.
	s.Prev = nil
	v, cov = s.Integral(at(0), at(120))
	if !near(v, 40) || cov != 90*time.Minute {
		t.Fatalf("integral %v over %v", v, cov)
	}
	b := (&Series{Prev: &Sample{at(-1), 6}, Samples: []Sample{{at(15), 12}}}).Buckets(at(0), at(30), 10*time.Minute)
	if len(b) != 3 || !near(b[0].Avg, 6) || !near(b[1].Avg, 9) || !near(b[2].Avg, 12) {
		t.Fatalf("buckets %+v", b)
	}
}

func TestIncreaseOfATotalizerWithAReset(t *testing.T) {
	s := Series{Prev: &Sample{at(-5), 1000}, Samples: []Sample{{at(10), 1010}, {at(20), 1030}, {at(30), 5}, {at(40), 25}}}
	if got := s.Increase(at(0), at(60)); !near(got, 30+5+20) {
		t.Fatalf("increase %v", got)
	}
}

func TestWaterBalance(t *testing.T) {
	in := []Series{{Prev: &Sample{at(-1), 100}}, {Prev: &Sample{at(-1), 20}}}
	out := []Series{{Prev: &Sample{at(-1), 90}}}
	b := WaterBalance(in, out, "flow", at(0), at(60))
	if !near(b.InputM3, 120) || !near(b.OutputM3, 90) || !near(b.LossM3, 30) || !near(b.LossPct, 25) || b.Coverage != 1 {
		t.Fatalf("%+v", b)
	}
	vin := []Series{{Prev: &Sample{at(-1), 500}, Samples: []Sample{{at(60), 620}}}}
	vout := []Series{{Prev: &Sample{at(-1), 80}, Samples: []Sample{{at(60), 170}}}}
	b = WaterBalance(vin, vout, "volume", at(0), at(120))
	if !near(b.LossM3, 30) {
		t.Fatalf("volume %+v", b)
	}
}

func TestMinimumNightFlow(t *testing.T) {
	// Inflow 30 m³/h, drops to 12 between 03:00 and 03:15; outflow 4 all night.
	in := []Series{{Prev: &Sample{at(0), 30}, Samples: []Sample{{at(180), 12}, {at(195), 30}}}}
	out := []Series{{Prev: &Sample{at(0), 4}}}
	nf, ok := MinimumNightFlow(in, out, at(120), at(240), 15*time.Minute)
	if !ok || !near(nf.MNF, 8) || !nf.At.Equal(at(180)) || nf.Buckets != 8 {
		t.Fatalf("%+v %v", nf, ok)
	}
	// avg: 7 buckets at 26, one at 8
	if !near(nf.Avg, (7*26+8)/8.0) {
		t.Fatalf("avg %v", nf.Avg)
	}
	// A meter silent for part of the night: its buckets do not count.
	in2 := []Series{{Samples: []Sample{{at(200), 10}}}}
	nf, ok = MinimumNightFlow(in2, out, at(120), at(240), 15*time.Minute)
	if !ok || nf.Buckets != 2 || !near(nf.MNF, 6) {
		t.Fatalf("partial %+v %v", nf, ok)
	}
	if _, ok = MinimumNightFlow([]Series{{}}, nil, at(120), at(240), 15*time.Minute); ok {
		t.Fatal("no data gave a night flow")
	}
}

func TestPerformanceRatio(t *testing.T) {
	// 100 kWp, 6 kWh/m² of irradiation, 480 kWh: Yr 6 h, Yf 4.8 h, PR 0.8.
	p := PVPerformance{EnergyKWh: 480, IrradiationKWhM2: 6}
	p.Ratios(100)
	if !near(p.ReferenceYieldH, 6) || !near(p.FinalYieldKWhKWp, 4.8) || !near(p.PerformanceRatio, 0.8) {
		t.Fatalf("%+v", p)
	}
	z := PVPerformance{EnergyKWh: 10}
	z.Ratios(0)
	if z.PerformanceRatio != 0 || z.FinalYieldKWhKWp != 0 {
		t.Fatalf("no peak power: %+v", z)
	}
}

func TestAvailability(t *testing.T) {
	// Sun (600 W/m²) from 06:00 to 18:00, dark otherwise; the inverter
	// trips from 10:00 to 13:00.
	irr := Series{Prev: &Sample{at(-1), 0}, Samples: []Sample{{at(360), 600}, {at(1080), 0}}}
	pow := Series{Prev: &Sample{at(-1), 0}, Samples: []Sample{{at(360), 50}, {at(600), 0}, {at(780), 60}, {at(1080), 0}}}
	pct, sun, prod := Availability(&irr, &pow, at(0), at(1440), 50, 0)
	if !near(sun, 12) || !near(prod, 9) || !near(pct, 75) {
		t.Fatalf("availability %v%% sun %v producing %v", pct, sun, prod)
	}
	// Irradiation from the same series: 12 h × 0.6 kW/m².
	h, _ := irr.Integral(at(0), at(1440))
	if !near(h/1000, 7.2) {
		t.Fatalf("irradiation %v", h)
	}
}
