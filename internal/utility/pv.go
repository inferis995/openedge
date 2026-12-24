package utility

import (
	"context"
	"math"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// PVPerformance is a plant's performance over a window (IEC 61724-1). nil is
// what is not known, or what the plant has no tag for.
type PVPerformance struct {
	EnergyKWh        *float64 `json:"energy_kwh"`
	ExportKWh        *float64 `json:"export_kwh"`
	IrradiationKWhM2 *float64 `json:"irradiation_kwh_m2"`
	ReferenceYieldH  *float64 `json:"reference_yield_h"`      // Yr = H / G_STC
	FinalYieldKWhKWp *float64 `json:"specific_yield_kwh_kwp"` // Yf = E / P0
	// PerformanceRatio is Yf / Yr over the time in which both the energy and
	// the irradiance are known.
	PerformanceRatio *float64 `json:"performance_ratio"`
	// AvailabilityPct is the share of the time with sun (irradiance at or
	// above the threshold) in which the plant gave power, where both are known.
	AvailabilityPct   *float64 `json:"availability_pct"`
	SunHours          *float64 `json:"sun_hours"`
	ProducingSunHours *float64 `json:"producing_sun_hours"`

	// The part, 0 to 1, of the window gone by that each quantity is known for;
	// Coverage is that of the performance ratio. nil without its tag.
	Coverage            *float64 `json:"coverage"`
	EnergyCoverage      *float64 `json:"energy_coverage"`
	ExportCoverage      *float64 `json:"export_coverage"`
	IrradiationCoverage *float64 `json:"irradiation_coverage"`
}

// GSTC is the irradiance of the standard test conditions, kW/m².
const GSTC = 1.0

// PlantDay is one day of a plant.
type PlantDay struct {
	Day string `json:"day"`
	PVPerformance
}

// pvSums is what a plant did in a stretch of time.
type pvSums struct {
	energy, export, irradiation part // kWh, kWh, kWh/m²
	gone                        int64
	// The time in which the energy and the irradiance are both known, and
	// what each was in it.
	both                 int64
	energyIn, irradiance float64
	// The time in which the irradiance and the power are both known; the time
	// with sun: all of it, where the power is known too, and with some of it.
	watched, sun, sunKnown, producing int64
}

func (p *part) add(o part) { p.quantity, p.known = p.quantity+o.quantity, p.known+o.known }

func (s *pvSums) add(o *pvSums) {
	s.energy.add(o.energy)
	s.export.add(o.export)
	s.irradiation.add(o.irradiation)
	s.gone, s.both, s.energyIn, s.irradiance = s.gone+o.gone, s.both+o.both, s.energyIn+o.energyIn, s.irradiance+o.irradiance
	s.watched, s.sun, s.sunKnown, s.producing = s.watched+o.watched, s.sun+o.sun, s.sunKnown+o.sunKnown, s.producing+o.producing
}

// kilo is the factor to kWh or kW.
func kilo(unit string) float64 {
	switch unit {
	case "W", "Wh":
		return 0.001
	case "MW", "MWh":
		return 1000
	}
	return 1
}

// plantParts are a plant's tags over some windows; nil without the tag.
type plantParts struct{ energy, export, irradiance, power []part }

func (p *Plant) read(ctx context.Context, h *history.Store, windows []history.Window) (*plantParts, error) {
	var totals, rates []int
	for _, id := range []*int{p.EnergyTagID, p.ExportTagID} {
		if id != nil {
			totals = append(totals, *id)
		}
	}
	bands := map[int]history.Band{}
	if p.PowerTagID != nil {
		rates, bands[*p.PowerTagID] = append(rates, *p.PowerTagID), history.Band{Low: math.SmallestNonzeroFloat64, High: math.Inf(1)}
	}
	if p.IrradianceTagID != nil {
		rates, bands[*p.IrradianceTagID] = append(rates, *p.IrradianceTagID), history.Band{Low: p.ThresholdWm2, High: math.Inf(1)}
	}
	counted, err := meters(ctx, h, p.OrgID, totals, true, windows, nil)
	if err != nil {
		return nil, err
	}
	measured, err := meters(ctx, h, p.OrgID, rates, false, windows, bands)
	if err != nil {
		return nil, err
	}
	of := func(id *int, from map[int][]part, factor float64) []part {
		if id == nil {
			return nil
		}
		out := make([]part, len(windows))
		for k, v := range from[*id] {
			v.quantity *= factor
			out[k] = v
		}
		return out
	}
	r := &plantParts{export: of(p.ExportTagID, counted, kilo(p.ExportUnit)), irradiance: of(p.IrradianceTagID, measured, 0.001),
		power: of(p.PowerTagID, measured, kilo(p.PowerUnit))}
	if r.energy = r.power; p.EnergyTagID != nil {
		r.energy = of(p.EnergyTagID, counted, kilo(p.EnergyUnit))
	}
	return r, nil
}

// sums is the k-th window.
func (r *plantParts) sums(k int, gone int64) pvSums {
	s := pvSums{gone: gone}
	at := func(ps []part) part {
		if ps == nil {
			return part{}
		}
		return ps[k]
	}
	energy, irr, power := at(r.energy), at(r.irradiance), at(r.power)
	s.energy, s.export, s.irradiation = energy, at(r.export), irr
	if s.both = min(energy.known, irr.known, gone); s.both > 0 {
		s.energyIn, s.irradiance = energy.within(s.both), irr.within(s.both)
	}
	s.watched, s.sun = min(irr.known, power.known), irr.in
	// A window is short: the plant that wakes with the sun does it in the same
	// part of it.
	s.sunKnown = min(irr.in, power.known)
	s.producing = min(irr.in, power.in)
	return s
}

// performance turns the sums into the figures.
func (p *Plant) performance(s *pvSums) PVPerformance {
	hours := func(ms int64, some bool) *float64 { return figure(float64(ms)/3_600_000, some) }
	some := func(x *part) bool { return x.known > 0 }
	r := PVPerformance{
		EnergyKWh: figure(s.energy.quantity, some(&s.energy)), ExportKWh: figure(s.export.quantity, some(&s.export)),
		IrradiationKWhM2: figure(s.irradiation.quantity, some(&s.irradiation)), ReferenceYieldH: figure(s.irradiation.quantity/GSTC, some(&s.irradiation)),
		SunHours: hours(s.sun, some(&s.irradiation)), ProducingSunHours: hours(s.producing, s.watched > 0),
		AvailabilityPct: figure(100*float64(s.producing)/float64(s.sunKnown), s.sunKnown > 0),
	}
	if p.PeakKWp > 0 {
		r.FinalYieldKWhKWp = figure(s.energy.quantity/p.PeakKWp, some(&s.energy))
		r.PerformanceRatio = figure(s.energyIn/p.PeakKWp/(s.irradiance/GSTC), s.irradiance > 0)
	}
	if s.gone <= 0 {
		return r
	}
	part := func(ms int64, there bool) *float64 {
		if !there {
			return nil
		}
		c := coverage(ms, s.gone)
		return &c
	}
	r.EnergyCoverage = part(s.energy.known, p.EnergyTagID != nil || p.PowerTagID != nil)
	r.ExportCoverage = part(s.export.known, p.ExportTagID != nil)
	r.IrradiationCoverage = part(s.irradiation.known, p.IrradianceTagID != nil)
	r.Coverage = part(s.both, p.IrradianceTagID != nil)
	return r
}

// sums reads the plant's tags once and adds them up over each of the periods,
// which follow one another.
func (p *Plant) sums(ctx context.Context, h *history.Store, periods []history.Window) ([]pvSums, error) {
	if len(periods) == 0 {
		return nil, nil
	}
	width := time.Hour
	if periods[len(periods)-1].To.Sub(periods[0].From) <= 62*24*time.Hour {
		width = 5 * time.Minute
	}
	var windows []history.Window
	first := make([]int, len(periods)+1)
	for i, x := range periods {
		windows = append(windows, cut(x.From, x.To, width)...)
		first[i+1] = len(windows)
	}
	r, err := p.read(ctx, h, windows)
	if err != nil {
		return nil, err
	}
	out := make([]pvSums, len(periods))
	now := h.Now()
	for i := range out {
		for k := first[i]; k < first[i+1]; k++ {
			s := r.sums(k, goneMs(windows[k], now))
			out[i].add(&s)
		}
	}
	return out, nil
}

// Performance is the plant's performance over [from, to).
func (p *Plant) Performance(ctx context.Context, h *history.Store, from, to time.Time) (PVPerformance, error) {
	s, err := p.sums(ctx, h, []history.Window{{From: from, To: to}})
	if err != nil {
		return PVPerformance{}, err
	}
	return p.performance(&s[0]), nil
}

// ByDay is the plant's performance over [from, to), and that of each of its
// days in loc up to now.
func (p *Plant) ByDay(ctx context.Context, h *history.Store, from, to time.Time, loc *time.Location) (PVPerformance, []PlantDay, error) {
	bounds, err := history.Every(24*time.Hour).Bounds(from, to, loc)
	if err != nil {
		return PVPerformance{}, nil, err
	}
	periods := make([]history.Window, len(bounds)-1)
	for i := range periods {
		periods[i] = history.Window{From: time.UnixMilli(bounds[i]), To: time.UnixMilli(bounds[i+1])}
	}
	sums, err := p.sums(ctx, h, periods)
	if err != nil {
		return PVPerformance{}, nil, err
	}
	var total pvSums
	days := []PlantDay{}
	for i := range sums {
		total.add(&sums[i])
		if sums[i].gone > 0 {
			days = append(days, PlantDay{Day: periods[i].From.In(loc).Format(dayFormat), PVPerformance: p.performance(&sums[i])})
		}
	}
	return p.performance(&total), days, nil
}
