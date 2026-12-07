package energy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// RoleSource says whether this server is the active one of a pair
// (cluster.Node). A standby computes and publishes nothing.
type RoleSource interface {
	Observe(ctx context.Context) (string, error)
}

// Publisher publishes on the broker (the core-api's namespace client).
type Publisher interface {
	PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error
}

// AlarmHooks open and clear the peak alarm through the platform's alarm
// path: an alarm_events row (alarms.OpenEvent/ClearEvent) and the fan-out
// every alarm gets (notifications, webhooks, the screens, the namespace).
type AlarmHooks struct {
	Open  func(ctx context.Context, org, tagID int, severity, message string, value float64, at time.Time) (int, error)
	Clear func(ctx context.Context, org, tagID, eventID int, severity, message string, value float64, at time.Time) error
}

// Service runs the pack's background jobs: the energy_daily aggregation,
// the peak demand forecast with its alarm, and the namespace summaries.
// They run on the active server only, and skip the organizations that
// switched the module off.
type Service struct {
	DB         *sql.DB
	Store      *Store
	Aggregator *Aggregator
	Node       RoleSource
	Pub        Publisher
	Alarms     AlarmHooks
	Now        func() time.Time
	// DailyEvery is how often today and yesterday are computed again (15
	// minutes); PeakEvery how often the quarter-hour forecast runs (10 s).
	DailyEvery time.Duration
	PeakEvery  time.Duration

	mu        sync.Mutex
	published map[string]string // topic → digest of the last summary
	sentAt    map[string]time.Time
	forecasts map[int]QuarterForecast // meter → the latest forecast
}

// NewService builds the service on a database.
func NewService(db *sql.DB) *Service {
	agg := NewAggregator(db)
	return &Service{DB: db, Store: agg.Store, Aggregator: agg, DailyEvery: 15 * time.Minute, PeakEvery: 10 * time.Second}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) active(ctx context.Context) bool {
	if s.Node == nil {
		return true
	}
	role, err := s.Node.Observe(ctx)
	return err == nil && role != "standby"
}

// orgs are the organizations with meters and the module on.
func (s *Service) orgs(ctx context.Context) ([]int, error) {
	off := modules.OrgsWithout(ctx, s.DB, modules.Energy)
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT org_id FROM energy_meters WHERE enabled ORDER BY org_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil && !off[id] {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// Start runs the jobs until ctx ends.
func (s *Service) Start(ctx context.Context) {
	if s.DailyEvery <= 0 {
		s.DailyEvery = 15 * time.Minute
	}
	if s.PeakEvery <= 0 {
		s.PeakEvery = 10 * time.Second
	}
	log.Printf("[ENERGY] jobs started (daily every %s, peak every %s)", s.DailyEvery, s.PeakEvery)
	peak := time.NewTicker(s.PeakEvery)
	defer peak.Stop()
	var lastDaily time.Time
	for {
		if s.active(ctx) {
			if s.now().Sub(lastDaily) >= s.DailyEvery {
				s.RunDaily(ctx)
				lastDaily = s.now()
			}
			s.RunPeak(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-peak.C:
		}
	}
}

// RunDaily computes yesterday and today (so far) of every organization:
// yesterday again because its last readings may have come late.
func (s *Service) RunDaily(ctx context.Context) {
	orgs, err := s.orgs(ctx)
	if err != nil {
		log.Printf("[ENERGY] daily: %v", err)
		return
	}
	for _, org := range orgs {
		oc, err := s.Aggregator.load(ctx, org)
		if err != nil {
			log.Printf("[ENERGY] daily org %d: %v", org, err)
			continue
		}
		today := s.now().In(oc.zone(0))
		from := today.AddDate(0, 0, -1).Format("2006-01-02")
		if _, err := s.Aggregator.Compute(ctx, org, from, today.Format("2006-01-02")); err != nil {
			log.Printf("[ENERGY] daily org %d: %v", org, err)
		}
	}
	s.publishSummaries(ctx, orgs)
}

// ---- peak demand ------------------------------------------------------------

// peakMeter is a meter the forecast watches.
type peakMeter struct {
	Meter
	tag       int
	counter   bool
	threshold float64
}

func (s *Service) peakMeters(ctx context.Context, org int) ([]peakMeter, error) {
	ms, err := s.Store.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	var out []peakMeter
	for i := range ms {
		m := &ms[i]
		if !m.Enabled || m.Carrier != Electricity {
			continue
		}
		th := 0.0
		switch {
		case m.PeakThresholdKW != nil:
			th = *m.PeakThresholdKW
		case m.ContractedKW != nil:
			th = *m.ContractedKW
		default:
			continue
		}
		tag, counter, ok := m.PeakTag()
		if !ok {
			continue
		}
		out = append(out, peakMeter{Meter: *m, tag: tag, counter: counter, threshold: th})
	}
	return out, nil
}

// samples reads a tag's readings from since to until, and the last one
// before since.
func (s *Service) samples(ctx context.Context, tag int, since, until time.Time) (*Sample, []Sample, error) {
	var before *Sample
	var bt time.Time
	var bv float64
	if qerr := s.DB.QueryRowContext(ctx, `SELECT time, value FROM tag_history WHERE tag_id = $1 AND time < $2
		AND time >= $2 - INTERVAL '1 hour' AND value IS NOT NULL ORDER BY time DESC LIMIT 1`, tag, since).Scan(&bt, &bv); qerr == nil {
		before = &Sample{T: bt, V: bv}
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT time, value FROM tag_history WHERE tag_id = $1 AND time >= $2 AND time <= $3
		AND value IS NOT NULL ORDER BY time`, tag, since, until)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Sample
	for rows.Next() {
		var x Sample
		if rows.Scan(&x.T, &x.V) == nil {
			out = append(out, x)
		}
	}
	return before, out, rows.Err()
}

func (s *Service) forecast(ctx context.Context, pm *peakMeter, at time.Time) (QuarterForecast, error) {
	q0 := QuarterStart(at)
	before, smp, err := s.samples(ctx, pm.tag, q0, at)
	if err != nil {
		return QuarterForecast{}, err
	}
	var f QuarterForecast
	if pm.counter {
		f = ForecastFromCounter(at, before, smp)
		f.EnergyKWh *= pm.Multiplier
		f.CurrentKW *= pm.Multiplier
		f.AverageKW *= pm.Multiplier
		f.ForecastKW *= pm.Multiplier
	} else {
		f = ForecastFromPower(at, before, smp)
		f.EnergyKWh *= pm.Multiplier
		f.CurrentKW *= pm.Multiplier
		f.AverageKW *= pm.Multiplier
		f.ForecastKW *= pm.Multiplier
	}
	return f, nil
}

type peakState struct {
	quarter time.Time
	maxF    float64
	alarm   *int
}

func (s *Service) loadPeakState(ctx context.Context, meter int) (*peakState, error) {
	var st peakState
	var alarm sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT quarter_start, max_forecast_kw, alarm_event_id FROM energy_peak_state WHERE meter_id = $1`, meter).
		Scan(&st.quarter, &st.maxF, &alarm)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st.alarm = intPtr(alarm)
	return &st, nil
}

func (s *Service) savePeakState(ctx context.Context, org, meter int, st *peakState) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO energy_peak_state (meter_id, org_id, quarter_start, max_forecast_kw, alarm_event_id, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (meter_id) DO UPDATE SET quarter_start = EXCLUDED.quarter_start, max_forecast_kw = EXCLUDED.max_forecast_kw,
			alarm_event_id = EXCLUDED.alarm_event_id, updated_at = now()`, meter, org, st.quarter, st.maxF, st.alarm)
	return err
}

func peakMessage(m *peakMeter, f *QuarterForecast) string {
	return fmt.Sprintf("Potenza media prevista nel quarto d'ora %s–%s: %.0f kW, soglia %.0f kW (contatore %s)",
		f.Start.Format("15:04"), f.End.Format("15:04"), f.ForecastKW, m.threshold, m.Name)
}

// RunPeak runs one pass of the peak forecast over every organization.
func (s *Service) RunPeak(ctx context.Context) {
	orgs, err := s.orgs(ctx)
	if err != nil {
		return
	}
	now := s.now()
	for _, org := range orgs {
		settings, err := s.Store.GetSettings(ctx, org)
		if err != nil || !settings.PeakEnabled {
			continue
		}
		pms, err := s.peakMeters(ctx, org)
		if err != nil {
			continue
		}
		for i := range pms {
			if err := s.peakMeter(ctx, org, &pms[i], settings, now); err != nil {
				log.Printf("[ENERGY] peak meter %d: %v", pms[i].ID, err)
			}
		}
	}
	s.publishSummaries(ctx, orgs)
}

func (s *Service) peakMeter(ctx context.Context, org int, pm *peakMeter, settings Settings, now time.Time) error {
	q0 := QuarterStart(now)
	st, err := s.loadPeakState(ctx, pm.ID)
	if err != nil {
		return err
	}
	if st != nil && !st.quarter.Equal(q0) {
		// A quarter ended: record it, and its alarm ends with it.
		if cerr := s.closeQuarter(ctx, org, pm, st); cerr != nil {
			return cerr
		}
		st = nil
	}
	if st == nil {
		st = &peakState{quarter: q0}
	}
	f, err := s.forecast(ctx, pm, now)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.forecasts == nil {
		s.forecasts = map[int]QuarterForecast{}
	}
	s.forecasts[pm.ID] = f
	s.mu.Unlock()
	if f.ForecastKW > st.maxF {
		st.maxF = f.ForecastKW
	}
	switch DecidePeak(st.alarm != nil, &f, pm.threshold, time.Duration(settings.PeakMinElapsedS)*time.Second) {
	case PeakRaise:
		if s.Alarms.Open != nil {
			sev := "warning"
			if pm.ContractedKW != nil && f.ForecastKW >= *pm.ContractedKW {
				sev = "critical"
			}
			id, err := s.Alarms.Open(ctx, org, pm.tag, sev, peakMessage(pm, &f), f.ForecastKW, now)
			if err != nil {
				return err
			}
			st.alarm = &id
		}
	case PeakClear:
		if st.alarm != nil && s.Alarms.Clear != nil {
			if err := s.Alarms.Clear(ctx, org, pm.tag, *st.alarm, "warning", peakMessage(pm, &f), f.ForecastKW, now); err != nil {
				return err
			}
		}
		st.alarm = nil
	}
	return s.savePeakState(ctx, org, pm.ID, st)
}

// closeQuarter records a finished quarter's average power and clears its
// alarm.
func (s *Service) closeQuarter(ctx context.Context, org int, pm *peakMeter, st *peakState) error {
	end := st.quarter.Add(Quarter)
	f, err := s.forecast(ctx, pm, end.Add(-time.Millisecond))
	if err != nil {
		return err
	}
	avg := f.ForecastKW // at the very end the forecast is the average
	if f.HasData {
		th := pm.threshold
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO energy_peaks (meter_id, org_id, quarter_start, average_kw, max_forecast_kw,
			threshold_kw, exceeded, alarm_event_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (meter_id, quarter_start) DO UPDATE SET average_kw = EXCLUDED.average_kw,
				max_forecast_kw = EXCLUDED.max_forecast_kw, exceeded = EXCLUDED.exceeded, alarm_event_id = EXCLUDED.alarm_event_id`,
			pm.ID, org, st.quarter, round3(avg), round3(math.Max(st.maxF, avg)), th, avg >= th, st.alarm); err != nil {
			return err
		}
	}
	if st.alarm != nil && s.Alarms.Clear != nil {
		return s.Alarms.Clear(ctx, org, pm.tag, *st.alarm, "warning", peakMessage(pm, &f), avg, end)
	}
	return nil
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// CurrentForecasts is the latest forecast of each watched meter of an
// organization, worked out now (the API's, not the job's: it answers on a
// standby too).
func (s *Service) CurrentForecasts(ctx context.Context, org int) ([]map[string]interface{}, error) {
	pms, err := s.peakMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := []map[string]interface{}{}
	for i := range pms {
		pm := &pms[i]
		f, err := s.forecast(ctx, pm, now)
		if err != nil {
			return nil, err
		}
		item := map[string]interface{}{"meter_id": pm.ID, "meter": pm.Name, "site_id": pm.SiteID, "tag_id": pm.tag,
			"threshold_kw": pm.threshold, "contracted_kw": pm.ContractedKW, "forecast": f,
			"over_threshold": f.HasData && f.ForecastKW >= pm.threshold}
		if st, err := s.loadPeakState(ctx, pm.ID); err == nil && st != nil && st.quarter.Equal(f.Start) {
			item["alarm_event_id"] = st.alarm
		}
		out = append(out, item)
	}
	return out, nil
}

// ---- the namespace ------------------------------------------------------------

// Summary is what …/{site}/_energy and …/{site}/{area}/_energy carry,
// retained: today's energy by carrier with its cost, and the power and
// quarter-hour forecast of the meters the peak forecast watches.
type Summary struct {
	OrgID   int                       `json:"org_id"`
	SiteID  int                       `json:"site_id"`
	Site    string                    `json:"site"`
	AreaID  int                       `json:"area_id,omitempty"`
	Area    string                    `json:"area,omitempty"`
	Day     string                    `json:"day"`
	Today   map[string]SummaryCarrier `json:"today"`
	KWh     float64                   `json:"kwh"`
	Cost    float64                   `json:"cost"`
	CO2Kg   float64                   `json:"co2_kg"`
	PowerKW *float64                  `json:"power_kw,omitempty"`
	// ForecastKW is the current quarter hour's forecast average power, the
	// sum over the watched meters; ThresholdKW their thresholds' sum.
	ForecastKW  *float64 `json:"quarter_forecast_kw,omitempty"`
	ThresholdKW *float64 `json:"quarter_threshold_kw,omitempty"`
	Ts          int64    `json:"ts"`
}

// SummaryCarrier is a carrier's day so far.
type SummaryCarrier struct {
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
	KWh      float64 `json:"kwh"`
	Cost     float64 `json:"cost"`
}

// SiteEnergyTopic is a site's energy summary topic.
func SiteEnergyTopic(org int, site string) string {
	return topics.OrgPrefix(org) + topics.Segment(site) + "/" + topics.LeafEnergy
}

// AreaEnergyTopic is an area's energy summary topic.
func AreaEnergyTopic(org int, site, area string) string {
	return topics.OrgPrefix(org) + topics.Segment(site) + "/" + topics.Segment(area) + "/" + topics.LeafEnergy
}

// Summaries works out the namespace summaries of an organization: one per
// site with meters, one per area that meters are placed in. Only the root
// meters of the tree count for a site (a sub-meter is inside its parent),
// and for an area the meters placed in it that no ancestor in the same area
// already counts.
func (s *Service) Summaries(ctx context.Context, org int, now time.Time) (map[string]Summary, error) {
	ms, err := s.Store.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	oc, err := s.Aggregator.load(ctx, org)
	if err != nil {
		return nil, err
	}
	names, err := s.placeNames(ctx, org)
	if err != nil {
		return nil, err
	}
	today, err := s.recentDays(ctx, org, ms, now)
	if err != nil {
		return nil, err
	}
	b := &summaryBuilder{out: map[string]Summary{}, today: today, oc: oc, now: now, forecasts: map[int]QuarterForecast{}}
	s.mu.Lock()
	for k, v := range s.forecasts {
		b.forecasts[k] = v
	}
	s.mu.Unlock()
	byID := map[int]*Meter{}
	for i := range ms {
		byID[ms[i].ID] = &ms[i]
	}
	for i := range ms {
		m := &ms[i]
		if !m.Enabled {
			continue
		}
		site := names[fmt.Sprintf("s%d", m.SiteID)]
		if m.ParentID == nil {
			b.add(SiteEnergyTopic(org, site), &Summary{OrgID: org, SiteID: m.SiteID, Site: site}, m)
		}
		if m.AreaID != nil && !areaCounted(byID, m) {
			area := names[fmt.Sprintf("a%d", *m.AreaID)]
			b.add(AreaEnergyTopic(org, site, area), &Summary{OrgID: org, SiteID: m.SiteID, Site: site, AreaID: *m.AreaID, Area: area}, m)
		}
	}
	return b.out, nil
}

// areaCounted reports whether an ancestor of m in the same area already
// counts m's energy in that area's summary.
func areaCounted(byID map[int]*Meter, m *Meter) bool {
	for p := m.ParentID; p != nil; {
		pm, ok := byID[*p]
		if !ok {
			return false
		}
		if pm.AreaID != nil && *pm.AreaID == *m.AreaID {
			return true
		}
		p = pm.ParentID
	}
	return false
}

// placeNames are the organization's site ("s{id}") and area ("a{id}") names.
func (s *Service) placeNames(ctx context.Context, org int) (map[string]string, error) {
	names := map[string]string{}
	rows, err := s.DB.QueryContext(ctx, `SELECT 's' || s.id, s.name FROM sites s WHERE s.org_id = $1
		UNION ALL SELECT 'a' || a.id, a.name FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, n string
		if rows.Scan(&k, &n) == nil {
			names[k] = n
		}
	}
	return names, rows.Err()
}

// dayKey is a meter's day.
type dayKey struct {
	meter int
	day   string
}

// dayAmt is a meter's day in energy_daily.
type dayAmt struct {
	q, kwh, cost, co2 float64
}

// recentDays reads the meters' energy_daily of yesterday and today (UTC
// dates around now: the site's today is among them in every zone).
func (s *Service) recentDays(ctx context.Context, org int, ms []Meter, now time.Time) (map[dayKey]dayAmt, error) {
	ids := make([]int, 0, len(ms))
	for i := range ms {
		ids = append(ids, ms[i].ID)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT d.meter_id, to_char(d.day, 'YYYY-MM-DD'), SUM(d.quantity), SUM(d.kwh), SUM(d.cost), SUM(d.co2_location_kg)
		FROM energy_daily d WHERE d.org_id = $1 AND d.meter_id = ANY($2) AND d.day >= $3::date - 1 GROUP BY d.meter_id, d.day`,
		org, pq.Array(ids), now.UTC().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[dayKey]dayAmt{}
	for rows.Next() {
		var k dayKey
		var a dayAmt
		if rows.Scan(&k.meter, &k.day, &a.q, &a.kwh, &a.cost, &a.co2) == nil {
			out[k] = a
		}
	}
	return out, rows.Err()
}

// summaryBuilder adds meters to the summaries of their topics.
type summaryBuilder struct {
	out       map[string]Summary
	today     map[dayKey]dayAmt
	forecasts map[int]QuarterForecast
	oc        *orgContext
	now       time.Time
}

func (b *summaryBuilder) add(topic string, base *Summary, m *Meter) {
	sm, ok := b.out[topic]
	if !ok {
		sm = *base
		sm.Today = map[string]SummaryCarrier{}
	}
	sm.Day = b.now.In(b.oc.zone(m.SiteID)).Format("2006-01-02")
	a := b.today[dayKey{m.ID, sm.Day}]
	c := sm.Today[m.Carrier]
	if cr, ok := CarrierByKey(m.Carrier); ok {
		c.Unit = cr.Unit
	}
	c.Quantity += a.q
	c.KWh += a.kwh
	c.Cost += a.cost
	sm.Today[m.Carrier] = c
	if f, _ := b.oc.factors.For(m.Carrier, b.now.Year()); f.Scope > 0 {
		sm.KWh += a.kwh
		sm.CO2Kg += a.co2
	}
	sm.Cost += a.cost
	if q, ok := b.forecasts[m.ID]; ok && q.HasData && q.Start.Equal(QuarterStart(b.now)) {
		sm.PowerKW = addPtr(sm.PowerKW, q.CurrentKW)
		sm.ForecastKW = addPtr(sm.ForecastKW, q.ForecastKW)
		th := 0.0
		if m.PeakThresholdKW != nil {
			th = *m.PeakThresholdKW
		} else if m.ContractedKW != nil {
			th = *m.ContractedKW
		}
		sm.ThresholdKW = addPtr(sm.ThresholdKW, th)
	}
	sm.Ts = b.now.UnixMilli()
	// Rounded: a forecast that differs in the fifteenth digit is no news.
	for _, p := range []*float64{sm.PowerKW, sm.ForecastKW, sm.ThresholdKW} {
		if p != nil {
			*p = round3(*p)
		}
	}
	b.out[topic] = sm
}

func addPtr(p *float64, v float64) *float64 {
	if p != nil {
		v += *p
	}
	return &v
}

// publishSummaries publishes what changed, and everything every five
// minutes.
func (s *Service) publishSummaries(ctx context.Context, orgs []int) {
	if s.Pub == nil {
		return
	}
	now := s.now()
	for _, org := range orgs {
		sums, err := s.Summaries(ctx, org, now)
		if err != nil {
			continue
		}
		for topic := range sums {
			sm := sums[topic]
			ts := sm.Ts
			sm.Ts = 0
			b, _ := json.Marshal(&sm)
			digest := fmt.Sprintf("%x", sha256.Sum256(b))
			sm.Ts = ts
			s.mu.Lock()
			if s.published == nil {
				s.published, s.sentAt = map[string]string{}, map[string]time.Time{}
			}
			same := s.published[topic] == digest && now.Sub(s.sentAt[topic]) < 5*time.Minute
			s.mu.Unlock()
			if same {
				continue
			}
			doc, _ := json.Marshal(&sm)
			if err := s.Pub.PublishWithQoS(topic, string(doc), 1, true); err != nil {
				continue
			}
			s.mu.Lock()
			s.published[topic], s.sentAt[topic] = digest, now
			s.mu.Unlock()
		}
	}
}
