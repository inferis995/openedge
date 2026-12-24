package energy

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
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

// QuarterForecast is the state of the current quarter hour.
type QuarterForecast struct {
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	ElapsedS   float64   `json:"elapsed_s"`
	KnownS     float64   `json:"known_s"`     // of the time gone by, how much the meter's readings tell of
	EnergyKWh  float64   `json:"energy_kwh"`  // taken so far
	AverageKW  float64   `json:"average_kw"`  // energy so far over a whole quarter: where the average stands now
	CurrentKW  float64   `json:"current_kw"`  // the power now
	ForecastKW float64   `json:"forecast_kw"` // the quarter's average if the power stays as now
	HasData    bool      `json:"has_data"`    // false when less than half of the time gone by is known
}

// lastRate is over how long before its last reading a counter's power is
// worked out, when it is read more often than that.
const lastRate = time.Minute

// forecastQuarter forecasts the quarter holding now. so is what the meter
// gave since the quarter began, power what it takes now (kW). A counter has
// told of the time up to its last reading; from there on the power is taken
// to stay as it was. Of a part of the quarter in which the meter could not be
// read, the rest of it is the best guess.
func forecastQuarter(now time.Time, so *measured, power float64) QuarterForecast {
	q0 := QuarterStart(now)
	gone := now.Sub(q0)
	f := QuarterForecast{Start: q0, End: q0.Add(Quarter), ElapsedS: gone.Seconds(), KnownS: so.read.Seconds()}
	if math.IsNaN(so.quantity) || math.IsNaN(power) || so.read <= 0 || 2*so.read < gone {
		return f
	}
	told := gone
	if !so.last.IsZero() {
		told = so.last.Sub(q0)
	}
	f.HasData = true
	f.EnergyKWh = so.quantity * float64(max(told, so.read)) / float64(so.read)
	f.CurrentKW = power
	f.AverageKW = f.EnergyKWh / Quarter.Hours()
	f.ForecastKW = (f.EnergyKWh + power*(Quarter-told).Hours()) / Quarter.Hours()
	return f
}

// forecast reads a watched meter's quarter so far and forecasts its average.
func (s *Service) forecast(ctx context.Context, org int, pm *peakMeter, now time.Time) (QuarterForecast, error) {
	q0 := QuarterStart(now)
	f := QuarterForecast{Start: q0, End: q0.Add(Quarter), ElapsedS: now.Sub(q0).Seconds()}
	if !now.After(q0) {
		return f, nil
	}
	g := gauge{pm.tag, pm.counter}
	got, err := measure(ctx, s.Aggregator.hist, org, []gauge{g}, []history.Window{{From: q0, To: now}})
	if err != nil || got[g] == nil {
		return f, err
	}
	so := &got[g][0]
	power := so.value
	if pm.counter {
		if power, err = s.lastPower(ctx, org, g, so); err != nil {
			return f, err
		}
	}
	scaled := *so
	scaled.quantity *= pm.Multiplier
	return forecastQuarter(now, &scaled, power*pm.Multiplier), nil
}

// lastPower is what a counter went up per hour before its last reading. A
// meter read less often than every quarter hour has none: what it shows is an
// average over more than the quarter, and says nothing of the load now.
func (s *Service) lastPower(ctx context.Context, org int, g gauge, so *measured) (float64, error) {
	if so.read <= 0 || so.last.IsZero() {
		return math.NaN(), nil
	}
	got, err := measure(ctx, s.Aggregator.hist, org, []gauge{g},
		[]history.Window{{From: so.last.Add(-lastRate), To: so.last}, {From: so.last.Add(-Quarter), To: so.last}})
	if err != nil || got[g] == nil {
		return math.NaN(), err
	}
	minute, quarter := &got[g][0], &got[g][1]
	if quarter.count == 0 || minute.known <= 0 {
		return math.NaN(), nil
	}
	return minute.quantity / minute.known.Hours(), nil
}

// recordFor is how far back the quarters are worked out again when one ends:
// a reading that arrives late changes those before it, and a meter read every
// hour says what four of them were at once. recordAtMost is how far a server
// that has been off goes back.
const (
	recordFor    = 24 * time.Hour
	recordAtMost = 7 * 24 * time.Hour
)

// recordQuarters stores the average power of the quarters in [from, to) that
// are over and at least half known. st, when given, is the quarter the job
// was watching, with its highest forecast and its alarm. The answer is the
// average of each.
func (s *Service) recordQuarters(ctx context.Context, org int, pm *peakMeter, from, to time.Time, st *peakState) (map[time.Time]float64, error) {
	if q := QuarterStart(s.now()); to.After(q) {
		to = q
	}
	windows := quarters(QuarterStart(from), to)
	g := gauge{pm.tag, pm.counter}
	got, err := measure(ctx, s.Aggregator.hist, org, []gauge{g}, windows)
	if err != nil {
		return nil, err
	}
	out := map[time.Time]float64{}
	var (
		starts      []time.Time
		kws, highs  []float64
		alarms      []sql.NullInt64
		quartersOut = got[g]
	)
	for i := range quartersOut {
		q := &quartersOut[i]
		if math.IsNaN(q.quantity) || 2*q.read < Quarter {
			continue
		}
		kw := round3(q.quantity * pm.Multiplier / q.read.Hours())
		high, alarm := kw, sql.NullInt64{}
		if st != nil && st.quarter.Equal(windows[i].From) {
			high = max(high, round3(st.maxF))
			if st.alarm != nil {
				alarm = sql.NullInt64{Int64: int64(*st.alarm), Valid: true}
			}
		}
		out[windows[i].From] = kw
		starts, kws, highs, alarms = append(starts, windows[i].From), append(kws, kw), append(highs, high), append(alarms, alarm)
	}
	if len(starts) == 0 {
		return out, nil
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO energy_peaks (meter_id, org_id, quarter_start, average_kw, max_forecast_kw, threshold_kw, exceeded, alarm_event_id)
		SELECT $1, $2, x.q, x.kw, x.high, $3::float8, x.kw >= $3::float8, x.alarm
		FROM unnest($4::timestamptz[], $5::float8[], $6::float8[], $7::int[]) AS x(q, kw, high, alarm)
		ON CONFLICT (meter_id, quarter_start) DO UPDATE SET average_kw = EXCLUDED.average_kw,
			max_forecast_kw = GREATEST(energy_peaks.max_forecast_kw, EXCLUDED.max_forecast_kw),
			exceeded = EXCLUDED.average_kw >= COALESCE(energy_peaks.threshold_kw, EXCLUDED.threshold_kw),
			alarm_event_id = COALESCE(EXCLUDED.alarm_event_id, energy_peaks.alarm_event_id)`,
		pm.ID, org, pm.threshold, pq.Array(starts), pq.Array(kws), pq.Array(highs), pq.Array(alarms))
	return out, err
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
// not chatter at the threshold). When the readings stop an open alarm stays:
// that is no sign the load came down. The end of the quarter clears it too:
// the job does that.
func DecidePeak(open bool, f *QuarterForecast, threshold float64, minElapsed time.Duration) PeakDecision {
	if threshold <= 0 {
		if open {
			return PeakClear
		}
		return PeakKeep
	}
	if !f.HasData {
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
