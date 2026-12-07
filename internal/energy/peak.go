package energy

import (
	"sort"
	"time"
)

// Peak demand: the Italian distributor bills (and a contract caps) the
// average power over each quarter hour. The forecast says, during the
// quarter, what that average will be if the load stays as it is now: the
// energy already taken plus the present power for the minutes left, over a
// quarter hour. When it goes above the threshold an alarm is raised while
// there is still time to shed load — before the average itself gets there.

// Quarter is the length of a demand interval.
const Quarter = 15 * time.Minute

// QuarterStart is the start of the quarter hour holding t (quarters are
// aligned on the hour in UTC, which is the hour in every zone whose offset
// is a whole number of quarter hours: all of them in use).
func QuarterStart(t time.Time) time.Time { return t.Truncate(Quarter) }

// Sample is a reading at a time.
type Sample struct {
	T time.Time
	V float64
}

// QuarterForecast is the state of the current quarter hour.
type QuarterForecast struct {
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	ElapsedS   float64   `json:"elapsed_s"`
	EnergyKWh  float64   `json:"energy_kwh"`  // taken so far
	AverageKW  float64   `json:"average_kw"`  // energy so far over a whole quarter: where the average stands now
	CurrentKW  float64   `json:"current_kw"`  // the power now
	ForecastKW float64   `json:"forecast_kw"` // the quarter's average if the power stays as now
	HasData    bool      `json:"has_data"`
}

// ForecastFromPower forecasts the quarter holding now from power samples
// (kW), held from each sample to the next. before is the last sample before
// the quarter (nil: the power is unknown, counted zero, until the first
// sample of the quarter).
func ForecastFromPower(now time.Time, before *Sample, samples []Sample) QuarterForecast {
	q0 := QuarterStart(now)
	f := QuarterForecast{Start: q0, End: q0.Add(Quarter), ElapsedS: now.Sub(q0).Seconds()}
	sort.Slice(samples, func(i, j int) bool { return samples[i].T.Before(samples[j].T) })
	cur, have := 0.0, false
	if before != nil {
		cur, have = before.V, true
	}
	t := q0
	var e float64
	for _, s := range samples {
		if s.T.Before(q0) {
			cur, have = s.V, true
			continue
		}
		if !s.T.Before(now) {
			break
		}
		e += cur * s.T.Sub(t).Hours()
		t, cur, have = s.T, s.V, true
	}
	e += cur * now.Sub(t).Hours()
	f.HasData = have
	f.EnergyKWh = e
	f.CurrentKW = cur
	f.AverageKW = e / Quarter.Hours()
	f.ForecastKW = (e + cur*f.End.Sub(now).Hours()) / Quarter.Hours()
	return f
}

// ForecastFromCounter forecasts from an energy counter (kWh): the energy so
// far is its growth since the quarter began, the power its rate over the
// last readings (at least a minute of them, when there is).
func ForecastFromCounter(now time.Time, before *Sample, samples []Sample) QuarterForecast {
	q0 := QuarterStart(now)
	f := QuarterForecast{Start: q0, End: q0.Add(Quarter), ElapsedS: now.Sub(q0).Seconds()}
	sort.Slice(samples, func(i, j int) bool { return samples[i].T.Before(samples[j].T) })
	var in []Sample
	base := before
	for i := range samples {
		s := samples[i]
		if s.T.After(now) {
			break
		}
		if s.T.Before(q0) {
			base = &samples[i]
			continue
		}
		in = append(in, s)
	}
	if len(in) == 0 {
		f.HasData = base != nil
		f.ForecastKW = 0
		return f
	}
	f.HasData = true
	start := in[0].V
	if base != nil {
		start = base.V
	}
	last := in[len(in)-1]
	e := last.V - start
	if e < 0 {
		e = last.V // reset during the quarter
	}
	// The rate: back from the last reading to one at least a minute older.
	ref := base
	for i := len(in) - 2; i >= 0; i-- {
		if last.T.Sub(in[i].T) >= time.Minute {
			ref = &in[i]
			break
		}
		if i == 0 {
			ref = &in[0]
		}
	}
	if ref != nil && last.T.After(ref.T) && last.V >= ref.V {
		f.CurrentKW = (last.V - ref.V) / last.T.Sub(ref.T).Hours()
	}
	f.EnergyKWh = e
	f.AverageKW = e / Quarter.Hours()
	f.ForecastKW = (e + f.CurrentKW*f.End.Sub(now).Hours()) / Quarter.Hours()
	return f
}

// PeakDecision is what the forecast means for the alarm of one meter.
type PeakDecision int

// Decisions.
const (
	PeakKeep  PeakDecision = iota // nothing changes
	PeakRaise                     // open the alarm
	PeakClear                     // clear it
)

// DecidePeak decides on the alarm of a quarter: raise once the forecast
// reaches the threshold, after minElapsed of the quarter (the first seconds
// forecast from too little); clear when it drops 5 % below (the alarm does
// not chatter at the threshold). The end of the quarter clears it too: the
// job does that.
func DecidePeak(open bool, f *QuarterForecast, threshold float64, minElapsed time.Duration) PeakDecision {
	if threshold <= 0 || !f.HasData {
		if open {
			return PeakClear
		}
		return PeakKeep
	}
	if !open {
		if f.ForecastKW >= threshold && f.ElapsedS >= minElapsed.Seconds() {
			return PeakRaise
		}
		return PeakKeep
	}
	if f.ForecastKW < threshold*0.95 {
		return PeakClear
	}
	return PeakKeep
}
