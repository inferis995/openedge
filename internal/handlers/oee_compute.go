package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/intervals"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// The arithmetic of the OEE (ISO 22400), the same for the live figures, the
// history, the trends and the exports, and the one of a production order
// (internal/mes, ComputeOEEIdeal).
//
// Everything is counted inside the planned production time: the window less
// what the line was not meant to produce (no shift, planned maintenance),
// taken out as stretches of time, so that a stop or a piece outside of it
// counts for nothing.
//
//	availability = time running / planned time it is known for
//	performance  = time the pieces take at the target rate / time running
//	quality      = good pieces / pieces
//
// A stop is a loss of availability and of nothing else: the performance is
// about the time the line ran. What is not known (the gateway was away, there
// is no counter) is left out and said, never taken for good or for bad.

// Where a factor comes from.
const (
	sourceTag    = "tag"     // the profile's tags
	sourceValues = "values"  // the time the area's tags are in their usual band
	sourceAlarms = "alarms"  // the time without an open critical alarm
	sourceRollup = "rollup"  // several lines together
	sourceNone   = "none"    // nothing is set to measure it with
	sourceNoData = "no-data" // something is, and it is not known
)

// What a reader of the figures has to be told.
const (
	// More good pieces than pieces: one of the two counters is wrong.
	noteGoodExceeds = "good_exceeds_produced"
	// More pieces than the target rate allows in the time running: the target
	// is too low, or the line runs while its tag says it does not.
	noteAboveTarget = "above_target"
	// Nothing says when the line runs: the performance is about all of the
	// planned time, stops included.
	noteRunAssumed = "run_time_not_measured"
)

// oeeMeasure is what a line did, in amounts that add up: hours make a day,
// lines make a plant, and the percentages are worked out at the end. Times are
// in minutes of planned production time.
type oeeMeasure struct {
	Planned float64
	Known   float64 // it is known whether the line ran
	Run     float64 // it ran

	// Timed is the running time the pieces are compared with, Ideal what they
	// take at the target rate.
	Timed, Ideal float64

	Produced, Good *float64 // nil: not known

	// Judged are the pieces it is known how many were good of, Passed those
	// that were.
	Judged, Passed float64

	Assumed bool // Timed is the planned time (noteRunAssumed)

	Availability, Performance, Quality string // where they come from
}

func addPieces(sum **float64, v *float64) {
	if v == nil {
		return
	}
	t := *v
	if *sum != nil {
		t += **sum
	}
	*sum = &t
}

// lines is several lines taken together. What one made above its target, or
// counted as good beyond its pieces, does not make up for the losses of
// another.
func lines(of []oeeMeasure) oeeMeasure {
	parts := make([]oeeMeasure, len(of))
	for i := range of {
		parts[i] = of[i]
		parts[i].Ideal = min(of[i].Ideal, of[i].Timed)
		parts[i].Passed = min(of[i].Passed, of[i].Judged)
	}
	return pool(parts)
}

// pool is the parts of a period taken together.
func pool(parts []oeeMeasure) oeeMeasure {
	out := oeeMeasure{Availability: sourceNone, Performance: sourceNone, Quality: sourceNone}
	source := func(have *string, s string) {
		switch {
		case s == "" || s == sourceNone:
		case s != sourceNoData:
			*have = sourceRollup
		case *have == sourceNone:
			*have = sourceNoData
		}
	}
	for i := range parts {
		p := &parts[i]
		if p.Planned <= 0 {
			continue
		}
		out.Planned, out.Known, out.Run = out.Planned+p.Planned, out.Known+p.Known, out.Run+p.Run
		out.Timed, out.Ideal = out.Timed+p.Timed, out.Ideal+p.Ideal
		out.Judged, out.Passed = out.Judged+p.Judged, out.Passed+p.Passed
		out.Assumed = out.Assumed || p.Assumed && p.Timed > 0
		addPieces(&out.Produced, p.Produced)
		addPieces(&out.Good, p.Good)
		source(&out.Availability, p.Availability)
		source(&out.Performance, p.Performance)
		source(&out.Quality, p.Quality)
	}
	return out
}

// percent is 100 × part / whole, nil without a whole.
func percent(part, whole float64) *float64 {
	if whole <= 0 {
		return nil
	}
	v := 100 * part / whole
	return &v
}

// capped keeps a percentage within 100 and says whether it was above, by more
// than the rounding of a counter that is a piece ahead.
func capped(v *float64) bool {
	if v == nil || *v <= 100 {
		return false
	}
	over := *v > 100.5
	*v = 100
	return over
}

// snapshot is the measure in percentages.
func (m *oeeMeasure) snapshot() OEESnapshot {
	s := OEESnapshot{
		AvailabilitySource: m.Availability, PerformanceSource: m.Performance, QualitySource: m.Quality,
		PlannedMinutes: m.Planned, Unplanned: m.Planned <= 0, Notes: []string{}, Missing: []string{},
	}
	if s.Unplanned {
		return s
	}
	s.KnownMinutes, s.RunMinutes, s.DowntimeMinutes = m.Known, m.Run, m.Known-m.Run
	s.PiecesProduced, s.PiecesGood = m.Produced, m.Good
	s.Availability, s.Performance, s.Quality = percent(m.Run, m.Known), percent(m.Ideal, m.Timed), percent(m.Passed, m.Judged)
	if m.Availability != sourceNone {
		s.Coverage = percent(m.Known, m.Planned)
	}
	if s.Quality != nil {
		judged := m.Judged
		s.PiecesChecked = &judged
	}
	if capped(s.Performance) {
		s.Notes = append(s.Notes, noteAboveTarget)
	}
	if capped(s.Quality) {
		s.Notes = append(s.Notes, noteGoodExceeds)
	}
	if m.Assumed && s.Performance != nil {
		s.Notes = append(s.Notes, noteRunAssumed)
	}
	for _, f := range []struct{ name, source string }{{"availability", m.Availability}, {"performance", m.Performance}, {"quality", m.Quality}} {
		if f.source == sourceNone || f.source == sourceNoData {
			s.Missing = append(s.Missing, f.name)
		}
	}
	s.OEE = s.product(m.Availability)
	return s
}

// product is the OEE of the factors that are known. How much time was lost
// has to be among them: the quality alone is no OEE.
func (s *OEESnapshot) product(availability string) *float64 {
	if availability == sourceNoData || s.Availability == nil && s.Performance == nil {
		return nil
	}
	v := 100.0
	for _, f := range []*float64{s.Availability, s.Performance, s.Quality} {
		if f != nil {
			v *= *f / 100
		}
	}
	return &v
}

// oeeAt is the OEE of a line over its window, ending at end.
func (h *OEEHandler) oeeAt(ctx context.Context, cfg *oeeConfig, end time.Time) (oeeMeasure, error) {
	m, err := h.measure(ctx, cfg, []history.Window{{From: end.Add(-time.Duration(cfg.WindowMin) * time.Minute), To: end}})
	if err != nil {
		return oeeMeasure{}, err
	}
	return m[0], nil
}

// live is the snapshot of a measure over the profile's own window.
func (cfg *oeeConfig) live(m *oeeMeasure) OEESnapshot {
	s := m.snapshot()
	s.WindowMinutes, s.TargetPiecesPerHour = cfg.WindowMin, cfg.TargetPPH
	if cfg.Target > 0 {
		t := cfg.Target
		s.Target = &t
	}
	return s
}

// stretch is a part of a window that was planned production time.
type stretch struct {
	history.Window
	of             int     // the window
	known, run     float64 // minutes it is known whether the line ran, and it did
	produced, good pieceCount
}

// pieceCount is what a counter of pieces did in a stretch. While its gateway
// is away it goes on counting: how many pieces it was is known when it is
// back, how fast they were made is not.
type pieceCount struct {
	total, covered float64 // all of the pieces, and the minutes they are of
	read, known    float64 // those counted while it was read
}

func (s *stretch) minutes() float64 { return s.To.Sub(s.From).Minutes() }

// measure works out what a line did in each of the windows, which may overlap.
// What is still to come of them is left out.
func (h *OEEHandler) measure(ctx context.Context, cfg *oeeConfig, windows []history.Window) ([]oeeMeasure, error) {
	out := make([]oeeMeasure, len(windows))
	parts, err := h.planned(ctx, cfg, windows)
	if err != nil {
		return nil, err
	}
	kind := sourceNone
	if len(parts) > 0 {
		if kind, err = h.runTime(ctx, cfg, parts); err != nil {
			return nil, err
		}
		if err = h.pieces(ctx, cfg, parts); err != nil {
			return nil, err
		}
	}
	for i := range parts {
		out[parts[i].of].count(&parts[i], kind, cfg)
	}
	for i := range out {
		out[i].name(kind, cfg)
	}
	return out, nil
}

// count adds a stretch of planned time to the window it is of.
func (m *oeeMeasure) count(p *stretch, kind string, cfg *oeeConfig) {
	m.Planned += p.minutes()
	m.Known += p.known
	m.Run += p.run
	made, good := &p.produced, &p.good
	if made.covered > 0 {
		addPieces(&m.Produced, &made.total)
	}
	if good.covered > 0 {
		addPieces(&m.Good, &good.total)
	}
	// Pieces and good pieces have to be about the same time: of the counter
	// known for longer only the share of the other one's time counts.
	if made.covered > 0 && good.covered > 0 {
		m.Judged += made.total * min(1, good.covered/made.covered)
		m.Passed += good.total * min(1, made.covered/good.covered)
	}
	if made.known <= 0 || cfg.TargetPPH <= 0 {
		return
	}
	// And so do the pieces and the running time.
	known, run := p.known, p.run
	if kind == sourceNone {
		known, run, m.Assumed = p.minutes(), p.minutes(), true
	}
	if known <= 0 {
		return
	}
	m.Timed += run * min(1, made.known/known)
	m.Ideal += 60 * made.read / cfg.TargetPPH * min(1, known/made.known)
}

// name says where the factors come from.
func (m *oeeMeasure) name(kind string, cfg *oeeConfig) {
	m.Availability, m.Performance, m.Quality = kind, sourceNone, sourceNone
	if kind != sourceNone && m.Planned > 0 && m.Known == 0 {
		m.Availability = sourceNoData
	}
	if cfg.ProducedTagID > 0 && cfg.TargetPPH > 0 {
		m.Performance = sourceTag
		if m.Planned > 0 && (m.Produced == nil || m.Availability == sourceNoData) {
			m.Performance = sourceNoData
		}
	}
	if cfg.ProducedTagID > 0 && cfg.GoodTagID > 0 {
		m.Quality = sourceTag
		if m.Planned > 0 && (m.Produced == nil || m.Good == nil) {
			m.Quality = sourceNoData
		}
	}
}

// planned are the stretches of the windows that were planned production time,
// up to now.
func (h *OEEHandler) planned(ctx context.Context, cfg *oeeConfig, windows []history.Window) ([]stretch, error) {
	now := time.Now()
	var lo, hi time.Time
	for _, w := range windows {
		if lo.IsZero() || w.From.Before(lo) {
			lo = w.From
		}
		if w.To.After(hi) {
			hi = w.To
		}
	}
	if hi.After(now) {
		hi = now
	}
	if !hi.After(lo) {
		return nil, nil
	}
	off, err := h.offTime(ctx, cfg, lo, hi)
	if err != nil {
		return nil, err
	}
	var out []stretch
	for i, w := range windows {
		if w.To.After(now) {
			w.To = now
		}
		for _, s := range intervals.Complement(off, w.From, w.To) {
			if s.To.UnixMilli() > s.From.UnixMilli() {
				out = append(out, stretch{Window: history.Window{From: s.From, To: s.To}, of: i})
			}
		}
	}
	return out, nil
}

func stretches(parts []stretch) []history.Window {
	out := make([]history.Window, len(parts))
	for i := range parts {
		out[i] = parts[i].Window
	}
	return out
}

const msPerMinute = 60_000

// running is the band of a run tag's values that mean the line runs: more
// than zero (a BOOL that is on, a speed), unless the profile says which ones.
func (cfg *oeeConfig) running() history.Band {
	b := history.Band{Low: math.SmallestNonzeroFloat64, High: math.Inf(1)}
	if cfg.RunFrom != nil {
		b.Low = *cfg.RunFrom
	}
	if cfg.RunTo != nil {
		b.High = *cfg.RunTo
	}
	return b
}

// runTime fills in for how long the line ran, and answers what says so.
func (h *OEEHandler) runTime(ctx context.Context, cfg *oeeConfig, parts []stretch) (string, error) {
	switch {
	case cfg.RunTimeTagID > 0:
		return sourceTag, h.runTimeOfTag(ctx, cfg, parts)
	case cfg.AvailabilityMode == sourceAlarms:
		return sourceAlarms, h.runTimeOfAlarms(ctx, cfg, parts)
	}
	return h.runTimeOfValues(ctx, cfg, parts)
}

func (h *OEEHandler) runTimeOfTag(ctx context.Context, cfg *oeeConfig, parts []stretch) error {
	tag, err := h.tag(ctx, cfg.OrgID, cfg.RunTimeTagID)
	if err != nil || tag == nil {
		return err
	}
	tag.Line = history.Step // a state lasts until the next one, whatever its type
	b, err := h.store.Windows(ctx, []*history.Tag{tag}, stretches(parts), map[int]history.Band{tag.ID: cfg.running()})
	if err != nil {
		return err
	}
	for i := range parts {
		parts[i].known, parts[i].run = float64(b[0][i].GoodMs)/msPerMinute, float64(b[0][i].InMs)/msPerMinute
	}
	return nil
}

// tag is one of a profile's tags, nil when there is no such tag any more.
func (h *OEEHandler) tag(ctx context.Context, org, id int) (*history.Tag, error) {
	tags, _, err := h.store.Tags(ctx, history.Caller{Org: org}, []int{id})
	if err != nil || len(tags) == 0 {
		return nil, err
	}
	return tags[0], nil
}

// runTimeOfAlarms takes the line to have run while none of its critical alarms
// was open. Two open at once are one stop.
func (h *OEEHandler) runTimeOfAlarms(ctx context.Context, cfg *oeeConfig, parts []stretch) error {
	lo, hi := parts[0].From, parts[0].To
	for i := range parts {
		if parts[i].From.Before(lo) {
			lo = parts[i].From
		}
		if parts[i].To.After(hi) {
			hi = parts[i].To
		}
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT ae.trigger_time, COALESCE(ae.clear_time, NOW())
		FROM alarm_events ae
		JOIN tags t ON t.id = ae.tag_id
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE LOWER(ae.severity) = 'critical'
		  AND ae.trigger_time < $2 AND COALESCE(ae.clear_time, NOW()) > $1
		  AND ($3 = 0 OR s.org_id = $3)
		  AND ($4 = 0 OR a.id = $4)
		  AND ($5 = 0 OR g.id = $5)`,
		lo, hi, cfg.OrgID, cfg.AreaID, cfg.GatewayID)
	if err != nil {
		return fmt.Errorf("reading the critical alarms: %w", err)
	}
	down, err := scanSpans(rows)
	if err != nil {
		return fmt.Errorf("reading the critical alarms: %w", err)
	}
	down = intervals.Union(down)
	for i := range parts {
		p := &parts[i]
		p.known = p.minutes()
		p.run = p.known - intervals.Overlap(intervals.Span{From: p.From, To: p.To}, down).Minutes()
	}
	return nil
}

func scanSpans(rows *sql.Rows) ([]intervals.Span, error) {
	defer func() { _ = rows.Close() }()
	var out []intervals.Span
	for rows.Next() {
		var s intervals.Span
		if err := rows.Scan(&s.From, &s.To); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// bandRows is how many readings are gone through for all the tags of a line
// together to find how long they were in their band.
const bandRows = 2_000_000

// bandTags is how many tags tell when a line runs: of a whole plant of
// thousands, that many picked at random say the same (always the same ones,
// or the figure would tremble).
const bandTags = 200

// runTimeOfValues takes the line to have run as long as the values of its area
// were in the band each of them usually is in (tag_bands): the average over
// the tags, all worth the same however often they are read. With no band
// learned there is nothing to tell by.
func (h *OEEHandler) runTimeOfValues(ctx context.Context, cfg *oeeConfig, parts []stretch) (string, error) {
	ids, bands, err := h.bands(ctx, cfg)
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return sourceNone, nil
	}
	tags, _, err := h.store.Tags(ctx, history.Caller{Org: cfg.OrgID}, ids)
	if err != nil {
		return "", err
	}
	b, err := h.store.TimeInBand(ctx, tags, stretches(parts), bands, max(bandRows/int64(len(tags)), 5000))
	if err != nil {
		return "", err
	}
	each := msPerMinute * float64(len(tags))
	for t := range b {
		for i := range parts {
			parts[i].known += float64(b[t][i].GoodMs) / each
			parts[i].run += float64(b[t][i].InMs) / each
		}
	}
	return sourceValues, nil
}

// bands are the learned bands of the tags of the profile's area and gateway,
// or of the organization when it names none.
func (h *OEEHandler) bands(ctx context.Context, cfg *oeeConfig) ([]int, map[int]history.Band, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT t.id, b.band_low, b.band_high
		FROM tag_bands b
		JOIN tags t ON t.id = b.tag_id
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE ($1 = 0 OR s.org_id = $1)
		  AND ($2 = 0 OR a.id = $2)
		  AND ($3 = 0 OR g.id = $3)
		ORDER BY md5(t.id::text) LIMIT $4`, cfg.OrgID, cfg.AreaID, cfg.GatewayID, bandTags)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the tags' bands: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int
	bands := map[int]history.Band{}
	for rows.Next() {
		var id int
		var b history.Band
		if err := rows.Scan(&id, &b.Low, &b.High); err != nil {
			return nil, nil, fmt.Errorf("reading the tags' bands: %w", err)
		}
		ids, bands[id] = append(ids, id), b
	}
	return ids, bands, rows.Err()
}

// pieces fills in what the counters of the pieces went up.
func (h *OEEHandler) pieces(ctx context.Context, cfg *oeeConfig, parts []stretch) error {
	for _, c := range []struct {
		tag int
		of  func(*stretch) *pieceCount
	}{
		{cfg.ProducedTagID, func(p *stretch) *pieceCount { return &p.produced }},
		{cfg.GoodTagID, func(p *stretch) *pieceCount { return &p.good }},
	} {
		if c.tag <= 0 {
			continue
		}
		counts, err := h.counter(ctx, cfg.OrgID, c.tag, parts)
		if err != nil {
			return err
		}
		for i := range counts {
			*c.of(&parts[i]) = counts[i]
		}
	}
	return nil
}

// counter reads a counter over the stretches. A held value goes up at the
// instant of the reading; of a counter read less than once an hour what it
// counted belongs to all the time since the one before.
func (h *OEEHandler) counter(ctx context.Context, org, id int, parts []stretch) ([]pieceCount, error) {
	tag, err := h.tag(ctx, org, id)
	if err != nil || tag == nil {
		return nil, err
	}
	windows := stretches(parts)
	b, err := h.store.Windows(ctx, []*history.Tag{tag}, windows, nil)
	if err != nil {
		return nil, err
	}
	var readings, away int64
	var hours float64
	for i := range b[0] {
		readings += b[0][i].Count
		away += b[0][i].BadMs
		hours += parts[i].minutes() / 60
	}
	if tag.Line == history.Step && float64(readings) < hours {
		tag.Line = history.Linear
		if b, err = h.store.Windows(ctx, []*history.Tag{tag}, windows, nil); err != nil {
			return nil, err
		}
	}
	out := make([]pieceCount, len(parts))
	for i := range b[0] {
		up, known := b[0][i].Counter, float64(b[0][i].GoodMs)/msPerMinute
		out[i] = pieceCount{total: up, covered: known, read: up, known: known}
	}
	if away == 0 {
		return out, nil
	}
	m, err := h.store.Meters(ctx, []*history.Tag{tag}, windows, nil)
	if err != nil {
		return nil, err
	}
	for i := range m[0] {
		if covered := m[0][i].CoveredMs(); covered > 0 {
			out[i].total, out[i].covered = m[0][i].Increase, float64(covered)/msPerMinute
		}
	}
	return out, nil
}

// ── Planned production time ─────────────────────────────────────────────────

// zone is the clock an organization's shifts and days are read on: its own,
// else the server's, as the MES reads them.
func (h *OEEHandler) zone(ctx context.Context, org int) *time.Location {
	if org <= 0 {
		return serverZone()
	}
	return orgzone.Load(ctx, h.db, org).Location(0, serverZone())
}

// serverZone is the server's clock, by the name a browser knows it by when
// it has one ("Local" is none).
func serverZone() *time.Location {
	if tz := os.Getenv("TZ"); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	if at, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(at, "zoneinfo/"); ok {
			if loc, err := time.LoadLocation(name); err == nil {
				return loc
			}
		}
	}
	if name, _ := time.Now().Zone(); name == "UTC" {
		return time.UTC
	}
	return time.Local
}

// offTime are the stretches of [start, end) the line is not meant to produce
// in: outside every shift (RespectShifts), the maintenance windows and the
// stops justified as planned (RespectMaintenance). They may overlap.
func (h *OEEHandler) offTime(ctx context.Context, cfg *oeeConfig, start, end time.Time) ([]intervals.Span, error) {
	var off []intervals.Span
	if cfg.RespectShifts {
		list, err := shifts.Load(ctx, h.db, shifts.Scope{OrgID: cfg.OrgID, All: cfg.OrgID == 0})
		if err != nil {
			return nil, fmt.Errorf("reading the shifts: %w", err)
		}
		// Without shifts somebody chose (none, or the factory default) every
		// hour is planned: otherwise an installation without shifts would have
		// no planned time at all.
		if len(list) > 0 && !shifts.FactoryDefault(list) {
			off = append(off, outsideShifts(list, start, end, h.zone(ctx, cfg.OrgID))...)
		}
	}
	if cfg.RespectMaintenance {
		m, err := h.maintenanceSpans(ctx, start, end, cfg.OrgID)
		if err != nil {
			return nil, fmt.Errorf("reading the maintenance windows: %w", err)
		}
		s, err := h.plannedStopSpans(ctx, start, end, cfg)
		if err != nil {
			return nil, fmt.Errorf("reading the planned stops: %w", err)
		}
		off = append(append(off, m...), s...)
	}
	return off, nil
}

// outsideShifts are the stretches of [start, end) no shift covers, the
// shifts read on the clock of loc.
func outsideShifts(list []shifts.Shift, start, end time.Time, loc *time.Location) []intervals.Span {
	var in []intervals.Span
	for _, s := range shifts.SpansIn(list, start, end, loc) {
		in = append(in, intervals.Span{From: s.From, To: s.To})
	}
	return intervals.Complement(in, start, end)
}

// setupWords in its title make a maintenance window a changeover.
var setupWords = []string{"setup", "cambio", "changeover"}

// isSetupWindow says whether a maintenance window is a changeover: the loss
// tree records it as a setup (PopulateLossEvents), so it stays planned
// production time.
func isSetupWindow(title string) bool {
	title = strings.ToLower(title)
	return slices.ContainsFunc(setupWords, func(w string) bool { return strings.Contains(title, w) })
}

// maintenanceSpans are the maintenance windows (the organization's and the
// platform's) that intersect [start, end], changeovers excepted. An
// organization with the maintenance module off has no windows to leave out.
func (h *OEEHandler) maintenanceSpans(ctx context.Context, start, end time.Time, orgID int) ([]intervals.Span, error) {
	if orgID > 0 && !modules.Enabled(ctx, h.db, orgID, modules.Maintenance) {
		return nil, nil
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT start_at, end_at, COALESCE(title, '') FROM maintenance_windows
		WHERE start_at < $2 AND end_at > $1
		  AND ($3 = 0 OR org_id = $3 OR org_id IS NULL)`,
		start, end, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []intervals.Span
	for rows.Next() {
		var s intervals.Span
		var title string
		if err := rows.Scan(&s.From, &s.To, &title); err != nil {
			return nil, err
		}
		if !isSetupWindow(title) {
			out = append(out, s)
		}
	}
	return out, rows.Err()
}
