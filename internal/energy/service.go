package energy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"strconv"
	"sync"
	"time"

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
	// LateDays is how far back a reading that arrives late still changes the
	// stored days (35, OPENEDGE_ENERGY_LATE_DAYS), while the readings are
	// kept; LateEvery how often such readings are looked for (an hour).
	LateDays  int
	LateEvery time.Duration

	seen map[int]*seenHistory // by organization

	mu        sync.Mutex
	published map[string]string // topic → digest of the last summary
	sentAt    map[string]time.Time
	forecasts map[int]QuarterForecast // meter → the latest forecast
}

// NewService builds the service on a database.
func NewService(db *sql.DB) *Service {
	agg := NewAggregator(db)
	s := &Service{DB: db, Store: agg.Store, Aggregator: agg, DailyEvery: 15 * time.Minute, PeakEvery: 10 * time.Second,
		LateDays: 35, LateEvery: time.Hour, seen: map[int]*seenHistory{}}
	if n, err := strconv.Atoi(os.Getenv("OPENEDGE_ENERGY_LATE_DAYS")); err == nil && n >= 0 {
		s.LateDays = min(n, MaxBackfillDays)
	}
	agg.Store.Now = s.now
	return s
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

// RunDaily computes yesterday and today (so far) of every organization, and
// the days before that late readings have changed.
func (s *Service) RunDaily(ctx context.Context) {
	orgs, err := s.orgs(ctx)
	if err != nil {
		log.Printf("[ENERGY] daily: %v", err)
		return
	}
	for _, org := range orgs {
		if err := s.daily(ctx, org); err != nil {
			log.Printf("[ENERGY] daily org %d: %v", org, err)
		}
	}
	s.publishSummaries(ctx, orgs)
}

func (s *Service) daily(ctx context.Context, org int) error {
	oc, err := s.Aggregator.load(ctx, org)
	if err != nil {
		return err
	}
	today := s.now().In(oc.zones.of(0))
	yesterday := today.AddDate(0, 0, -1).Format("2006-01-02")
	if _, err := s.Aggregator.Compute(ctx, org, yesterday, today.Format("2006-01-02")); err != nil {
		return err
	}
	return s.late(ctx, org, oc, yesterday)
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

// peakMessage names the quarter hour in the meter's own time.
func (s *Service) peakMessage(ctx context.Context, org int, m *peakMeter, q0 time.Time, kw float64) string {
	from := q0.In(s.Store.SiteZone(ctx, org, m.SiteID))
	return fmt.Sprintf("Potenza media prevista nel quarto d'ora %s–%s: %.0f kW, soglia %.0f kW (contatore %s)",
		from.Format("15:04"), from.Add(Quarter).Format("15:04"), kw, m.threshold, m.Name)
}

// RunPeak runs one pass of the peak forecast over every organization.
func (s *Service) RunPeak(ctx context.Context) {
	orgs, err := s.orgs(ctx)
	if err != nil {
		return
	}
	now := s.now()
	watched, unread := map[int]bool{}, map[int]bool{} // by meter, by organization
	for _, org := range orgs {
		settings, err := s.Store.GetSettings(ctx, org)
		if err != nil {
			unread[org] = true
			continue
		}
		if !settings.PeakEnabled {
			continue
		}
		pms, err := s.peakMeters(ctx, org)
		if err != nil {
			unread[org] = true
			continue
		}
		for i := range pms {
			watched[pms[i].ID] = true
			if err := s.peakMeter(ctx, org, &pms[i], settings, now); err != nil {
				log.Printf("[ENERGY] peak meter %d: %v", pms[i].ID, err)
			}
		}
	}
	if err := s.releasePeaks(ctx, watched, unread, now); err != nil {
		log.Printf("[ENERGY] peak alarms of meters no longer watched: %v", err)
	}
	s.publishSummaries(ctx, orgs)
}

// releasePeaks clears the alarms of the meters nobody watches any more: the
// meter was disabled or has no threshold now, the forecast or the whole module
// was switched off. Nothing else would ever clear them.
func (s *Service) releasePeaks(ctx context.Context, watched, unread map[int]bool, now time.Time) error {
	if s.Alarms.Clear == nil {
		return nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT s.meter_id, s.org_id, s.alarm_event_id, e.tag_id, e.severity, e.message, COALESCE(e.value_at_trigger, 0)
		FROM energy_peak_state s JOIN alarm_events e ON e.id = s.alarm_event_id`)
	if err != nil {
		return err
	}
	type held struct {
		meter, org, event, tag int
		severity, message      string
		value                  float64
	}
	var hs []held
	for rows.Next() {
		var h held
		if err = rows.Scan(&h.meter, &h.org, &h.event, &h.tag, &h.severity, &h.message, &h.value); err != nil {
			break
		}
		if !watched[h.meter] && !unread[h.org] {
			hs = append(hs, h)
		}
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, h := range hs {
		if err := s.Alarms.Clear(ctx, h.org, h.tag, h.event, h.severity, h.message, h.value, now); err != nil {
			return err
		}
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM energy_peak_state WHERE meter_id = $1`, h.meter); err != nil {
			return err
		}
	}
	return nil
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
	f, err := s.forecast(ctx, org, pm, now)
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
			id, err := s.Alarms.Open(ctx, org, pm.tag, sev, s.peakMessage(ctx, org, pm, q0, f.ForecastKW), f.ForecastKW, now)
			if err != nil {
				return err
			}
			st.alarm = &id
		}
	case PeakClear:
		if st.alarm != nil && s.Alarms.Clear != nil {
			if err := s.Alarms.Clear(ctx, org, pm.tag, *st.alarm, "warning", s.peakMessage(ctx, org, pm, q0, f.ForecastKW), f.ForecastKW, now); err != nil {
				return err
			}
		}
		st.alarm = nil
	}
	return s.savePeakState(ctx, org, pm.ID, st)
}

// closeQuarter records a finished quarter's average power, with those before
// it as they are known by now, and clears its alarm.
func (s *Service) closeQuarter(ctx context.Context, org int, pm *peakMeter, st *peakState) error {
	now := s.now()
	from := now.Add(-recordFor)
	if st.quarter.Before(from) {
		from = later(st.quarter, now.Add(-recordAtMost))
	}
	averages, err := s.recordQuarters(ctx, org, pm, from, now, st)
	if err != nil || st.alarm == nil || s.Alarms.Clear == nil {
		return err
	}
	avg, ok := averages[st.quarter]
	if !ok {
		avg = st.maxF
	}
	return s.Alarms.Clear(ctx, org, pm.tag, *st.alarm, "warning", s.peakMessage(ctx, org, pm, st.quarter, avg), avg, st.quarter.Add(Quarter))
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
		f, err := s.forecast(ctx, org, pm, now)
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
	// Coverage is the part, 0 to 1, of the day so far that the meters know.
	Coverage *float64 `json:"coverage"`

	known Coverage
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
	today, err := s.lastDays(ctx, org, ms, now)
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

// lastDays reads the meters' energy_daily of yesterday and today (UTC
// dates around now: the site's today is among them in every zone).
func (s *Service) lastDays(ctx context.Context, org int, ms []Meter, now time.Time) (map[dayKey]*dayOf, error) {
	today := now.UTC()
	days, err := s.Store.meterDays(ctx, org, ms, Period{From: today.AddDate(0, 0, -1).Format("2006-01-02"), To: today.AddDate(0, 0, 2).Format("2006-01-02")})
	if err != nil {
		return nil, err
	}
	out := map[dayKey]*dayOf{}
	for i := range days {
		out[dayKey{days[i].meter, days[i].day}] = &days[i]
	}
	return out, nil
}

// summaryBuilder adds meters to the summaries of their topics.
type summaryBuilder struct {
	out       map[string]Summary
	today     map[dayKey]*dayOf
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
	sm.Day = b.now.In(b.oc.zones.of(m.SiteID)).Format("2006-01-02")
	a := b.today[dayKey{m.ID, sm.Day}]
	if a == nil {
		a = &dayOf{}
	}
	c := sm.Today[m.Carrier]
	if cr, ok := CarrierByKey(m.Carrier); ok {
		c.Unit = cr.Unit
	}
	c.Quantity += a.Quantity
	c.KWh += a.KWh
	c.Cost += a.cost
	c.known = c.known.with(&a.Coverage)
	if c.Coverage = c.known.Part; c.Coverage != nil {
		part := math.Round(*c.Coverage*100) / 100
		c.Coverage = &part
	}
	sm.Today[m.Carrier] = c
	if f, _ := b.oc.factors.For(m.Carrier, b.now.Year()); f.Scope > 0 {
		sm.KWh += a.KWh
		sm.CO2Kg += a.CO2Location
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
