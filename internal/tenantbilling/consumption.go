package tenantbilling

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// What a meter measured over a period: its registers at the two ends and what
// it counted between them, from the historian and from the readings typed in.
//
// A reading typed in near an end of the period is worth more than the
// historian's. Between two samples a counter is taken to have gone on evenly,
// whatever the time between them. A counter that goes back was replaced, reset
// or came to its end: what it counted before and after is added up, and the
// line it ends on says so.

// ReadingWindow is how far from a boundary a reading may be and still be
// the boundary's reading.
const ReadingWindow = 24 * time.Hour

// EstimateDays is the stretch before the period whose daily average
// estimates a consumption with a reading missing; enoughDays how many of them
// have to be known.
const (
	EstimateDays = 30
	enoughDays   = 7
)

// meterResult is one meter's consumption over the period and its split by
// band.
func (sv *Service) meterResult(ctx context.Context, c *calc, m *BillingMeter) (*MeterResult, error) {
	u, _ := UtilityByKey(m.Utility)
	res := &MeterResult{MeterID: m.MeterID, Name: m.Name, Code: m.Code, Utility: m.Utility, Unit: u.Unit, Multiplier: m.Multiplier}
	st := history.NewAt(sv.Store.DB, sv.now)
	var tag *history.Tag
	if m.TagID != nil {
		tags, _, err := st.Tags(ctx, history.Caller{Org: c.org}, []int{*m.TagID})
		if err != nil {
			return nil, err
		}
		if len(tags) == 1 && !tags[0].Text() {
			copied := *tags[0]
			tag = &copied
		}
	}
	var (
		bands map[string]float64
		notes []string
		err   error
	)
	if m.Mode == energy.ModePower {
		bands, notes, err = sv.powerResult(ctx, st, c, tag, res)
	} else {
		bands, notes, err = sv.counterResult(ctx, st, c, m, tag, res)
	}
	if err != nil {
		return nil, err
	}
	res.Quantity = round3(res.Quantity * m.Multiplier)
	if res.Method == ConsMissing {
		notes = append(notes, word(c.req.Lang, "mancano i dati e non c'è nulla da cui stimare: aggiungere una lettura manuale",
			"the data is missing and there is nothing to estimate from: add a manual reading"))
	}
	if res.incomplete() {
		notes = append(notes, reports.PartialText(*res.Coverage, c.req.Lang)+word(c.req.Lang, ", il resto non è contato", ", the rest is not counted"))
	}
	res.Note, res.flag = strings.Join(notes, "; "), res.flags(c.req.Lang)
	c.split(m, bands, res)
	return res, nil
}

// incomplete reports a consumption with a part of the period missing.
func (m *MeterResult) incomplete() bool { return m.Coverage != nil && reports.Partial(*m.Coverage) }

// flags is what an invoice line made of the meter has to say of it.
func (m *MeterResult) flags(lang string) string {
	var out []string
	if len(m.Replacements) > 0 || m.Resets > 0 {
		out = append(out, word(lang, "contatore sostituito o azzerato nel periodo", "the meter was replaced or reset in the period"))
	}
	if m.Rollovers > 0 {
		out = append(out, word(lang, "contatore arrivato a fondo scala e ripartito", "the meter came to its end and began again"))
	}
	if m.Method == ConsMissing {
		out = append(out, word(lang, "dati mancanti", "data missing"))
	} else if m.incomplete() {
		out = append(out, reports.PartialText(*m.Coverage, lang))
	}
	return strings.Join(out, ", ")
}

func (c *calc) covered(ms int64) *float64 {
	v := reports.Coverage(time.Duration(ms)*time.Millisecond, c.upTo.Sub(c.start))
	return &v
}

// bandWindows are the parts of the period in each band of a utility's tariff.
func (c *calc) bandWindows(utility string) []history.Window {
	iv := c.intervals[utility]
	out := make([]history.Window, len(iv))
	for i, x := range iv {
		out[i] = history.Window{From: x.From, To: x.To}
	}
	return out
}

// powerResult integrates a power over the period. The answer is its split by
// band, nil when it is not known.
func (sv *Service) powerResult(ctx context.Context, st *history.Store, c *calc, tag *history.Tag, res *MeterResult) (map[string]float64, []string, error) {
	res.Method, res.Estimated = ConsMissing, true
	if tag == nil {
		return nil, nil, nil
	}
	windows := append([]history.Window{{From: c.start, To: c.end}}, c.bandWindows(res.Utility)...)
	got, err := st.Windows(ctx, []*history.Tag{tag}, windows, nil)
	if err != nil {
		return nil, nil, err
	}
	whole := &got[0][0]
	if whole.GoodMs == 0 {
		return nil, nil, nil
	}
	res.Method, res.Estimated, res.Quantity, res.Coverage = ConsIntegral, false, whole.Integral(), c.covered(whole.GoodMs)
	return c.byBand(res.Utility, func(i int) float64 { return history.Integral.Of(&got[0][1+i]) }), nil, nil
}

// byBand adds up a quantity of each interval of a utility's tariff.
func (c *calc) byBand(utility string, quantity func(i int) float64) map[string]float64 {
	out := map[string]float64{}
	for i, x := range c.intervals[utility] {
		if q := quantity(i); !math.IsNaN(q) {
			out[x.Band] += q
		}
	}
	return out
}

// counted is what the historian and the readings typed in say of a counter
// around a period.
type counted struct {
	manual     []ManualReading
	start, end *Reading // typed in
	from, to   time.Time
	// The historian's, nil without a tag: the period between the two readings
	// typed in, or the period; the days before it; whether it was read within
	// ReadingWindow of the two ends; the bands.
	whole, before      *history.Meter
	nearStart, nearEnd bool
	bands              []history.Meter
	// readTo is the last reading of a counter that was not read near the end;
	// zero when it was, or when it was not read in the period at all.
	readTo time.Time
}

func (sv *Service) counted(ctx context.Context, st *history.Store, c *calc, m *BillingMeter, tag *history.Tag) (*counted, error) {
	ref := c.start.AddDate(0, 0, -EstimateDays)
	manual, err := sv.Store.ListReadings(ctx, c.org, m.MeterID, ref.Add(-ReadingWindow), c.end.Add(ReadingWindow))
	if err != nil {
		return nil, err
	}
	d := &counted{manual: manual, from: c.start, to: c.end}
	d.start, d.end = typedNear(manual, c.start), typedNear(manual, c.end)
	if d.start != nil && d.end != nil && !d.end.At.After(d.start.At) { // one reading cannot be both
		if distance(d.start.At, c.start) <= distance(d.end.At, c.end) {
			d.end = nil
		} else {
			d.start = nil
		}
	}
	if d.start != nil {
		d.from = d.start.At
	}
	if d.end != nil {
		d.to = d.end.At
	}
	if tag == nil {
		return d, nil
	}
	tag.Line = history.Linear
	largest := map[int]float64{}
	if m.RolloverAt != nil {
		largest[tag.ID] = *m.RolloverAt - 1
	}
	around := func(t time.Time) history.Window {
		return history.Window{From: t.Add(-ReadingWindow), To: t.Add(ReadingWindow)}
	}
	windows := append([]history.Window{{From: d.from, To: d.to}, {From: ref, To: c.start}, around(c.start), around(c.upTo)}, c.bandWindows(m.Utility)...)
	got, err := st.Meters(ctx, []*history.Tag{tag}, windows, largest)
	if err != nil {
		return nil, err
	}
	g := got[0]
	d.whole, d.before, d.nearStart, d.nearEnd, d.bands = &g[0], &g[1], g[2].Count > 0, g[3].Count > 0, g[4:]
	return d, nil
}

func distance(a, b time.Time) time.Duration { return a.Sub(b).Abs() }

// Replacements pairs the replacement readings of [from, to): each old
// meter's last reading with the new meter's first at the same time (or the
// next one).
func Replacements(manual []ManualReading, from, to time.Time) []Replacement {
	var out []Replacement
	var pending *ManualReading
	for i := range manual {
		r := &manual[i]
		if r.At.Before(from) || !r.At.Before(to) {
			continue
		}
		switch r.Kind {
		case ReadingReplaceOld:
			pending = r
		case ReadingReplaceNew:
			if pending != nil {
				out = append(out, Replacement{At: pending.At, OldFinal: pending.Value, NewInitial: r.Value})
				pending = nil
			}
		}
	}
	return out
}

// typedNear is the reading typed in nearest to t, within the window.
func typedNear(manual []ManualReading, t time.Time) *Reading {
	var best *Reading
	for i := range manual {
		r := &manual[i]
		if r.Kind == ReadingManual && distance(r.At, t) <= ReadingWindow && (best == nil || distance(r.At, t) < distance(best.At, t)) {
			best = &Reading{At: r.At, Value: r.Value, Source: SourceManual}
		}
	}
	return best
}

func shown(r *history.Register) *Reading {
	return &Reading{At: r.At, Value: r.Value, Source: SourceHistory}
}

// counterResult works out what a counter counted over the period, estimating
// it when it was not read at the end. The answer is its split by band, nil
// when it is not known.
func (sv *Service) counterResult(ctx context.Context, st *history.Store, c *calc, m *BillingMeter, tag *history.Tag, res *MeterResult) (map[string]float64, []string, error) {
	d, err := sv.counted(ctx, st, c, m, tag)
	if err != nil {
		return nil, nil, err
	}
	lang := c.req.Lang
	notes := d.ends(c, res)
	replaced := Replacements(d.manual, d.from, d.to)
	metered := d.whole != nil && d.start == nil && d.end == nil && len(replaced) == 0
	if res.Start == nil || res.End == nil || metered && math.IsNaN(d.whole.Increase) {
		return nil, append(notes, d.estimate(c, m, res)...), nil
	}
	res.Method, res.Replacements = ConsReadings, replaced
	unexplained := d.drops(replaced)
	if metered {
		res.Quantity, res.Rollovers, res.Resets = d.whole.Increase, d.whole.Rollovers(), d.whole.Resets()
		res.Coverage = c.covered(d.whole.CoveredMs())
	} else {
		var roll float64
		if m.RolloverAt != nil {
			roll = *m.RolloverAt
		}
		all, seen := append([]Replacement{}, replaced...), 0
		for i := range unexplained {
			all = append(all, asReplacement(&unexplained[i], roll))
			if !unexplained[i].Rollover {
				seen++
			}
		}
		res.Quantity, res.Rollovers, res.Resets = ReadingConsumption(res.Start.Value, res.End.Value, all, roll)
		if res.Resets > seen {
			res.Estimated = true
			notes = append(notes, word(lang, "il contatore è sceso senza una sostituzione registrata: si conta da zero, quello che ha segnato prima non è noto",
				"the counter went down without a recorded replacement: counted from zero, what it counted before is not known"))
		}
	}
	res.Drops = unexplained
	if n := reports.DropNotes("", unexplained, 3, c.loc, lang); n != "" {
		notes = append(notes, strings.TrimSuffix(strings.TrimPrefix(n, ": "), "."))
	}
	if d.whole == nil {
		return nil, notes, nil
	}
	bands := c.byBand(m.Utility, func(i int) float64 { return d.bands[i].Increase })
	if !d.readTo.IsZero() {
		notes = append(notes, d.rest(c, m.Utility, bands, res))
	}
	return bands, notes, nil
}

// ends puts in res the registers at the two ends of the period, those that
// are known, and says what is uncertain of them.
func (d *counted) ends(c *calc, res *MeterResult) []string {
	res.Start, res.End = d.start, d.end
	if d.whole == nil {
		return nil
	}
	var notes []string
	between := func(r *history.Register, end time.Time, near bool) bool { return !near && r.At.Equal(end) }
	if r := d.whole.Start; res.Start == nil && r != nil && !r.At.After(c.end) {
		switch {
		case between(r, c.start, d.nearStart):
			res.Estimated = true
			notes = append(notes, word(c.req.Lang, "nessuna lettura entro un giorno dall'inizio: il valore è calcolato tra la precedente e la successiva",
				"no reading within a day of the start: the value is worked out between the ones before and after"))
		case r.At.After(c.start.Add(ReadingWindow)):
			res.Estimated = true
			notes = append(notes, fmt.Sprintf(word(c.req.Lang, "nessuna lettura prima del %s: si conta da lì", "no reading before %s: counted from there"),
				r.At.In(c.loc).Format("02/01/2006 15:04")))
		}
		res.Start = shown(r)
	}
	if r := d.whole.End; res.End == nil && r != nil {
		switch {
		case between(r, c.end, d.nearEnd):
			res.Estimated = true
			notes = append(notes, word(c.req.Lang, "nessuna lettura entro un giorno dalla fine: il valore è calcolato tra la precedente e la successiva",
				"no reading within a day of the end: the value is worked out between the ones before and after"))
			res.End = shown(r)
		case !r.At.Before(c.upTo.Add(-ReadingWindow)):
			res.End = shown(r)
		case r.At.After(d.from):
			res.End, d.readTo = shown(r), r.At
		}
	}
	return notes
}

// rest adds to what a counter counted up to its last reading an estimate of the
// days from there to the end of the period, at the daily average of the ones
// before, and to the bands their share of it by the hours each has left.
func (d *counted) rest(c *calc, utility string, bands map[string]float64, res *MeterResult) string {
	const day = 24 * time.Hour
	res.Estimated = true
	missing, last := c.upTo.Sub(d.readTo), d.readTo.In(c.loc).Format("02/01/2006 15:04")
	known := time.Duration(d.whole.CoveredMs())*time.Millisecond - missing
	quantity, days := res.Quantity, known
	if before := d.before; before != nil && !math.IsNaN(before.Increase) {
		quantity, days = quantity+before.Increase, days+time.Duration(before.CoveredMs())*time.Millisecond
	}
	if days < enoughDays*day {
		res.Coverage = c.covered(max(0, known.Milliseconds()))
		return fmt.Sprintf(word(c.req.Lang, "nessuna lettura dopo il %s: si conta fino a lì", "no reading after %s: counted up to there"), last)
	}
	more := EstimateFromAverage(quantity, days.Hours()/24, missing.Hours()/24)
	var left []reports.Interval
	for _, x := range c.intervals[utility] {
		if x.From, x.To = later(x.From, d.readTo), earlier(x.To, c.upTo); x.To.After(x.From) {
			left = append(left, x)
		}
	}
	for band, share := range TimeShares(left) {
		bands[band] += more * share
	}
	res.Method, res.Quantity, res.Coverage = ConsEstimate, res.Quantity+more, nil
	return fmt.Sprintf(word(c.req.Lang, "letto fino al %s: i giorni che mancano sono stimati con la media giornaliera dei %.0f giorni prima",
		"read up to %s: the days missing are estimated at the daily average of the %.0f days before"), last, days.Hours()/24)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// estimate is the daily average of the days before the period, times the days
// of it gone by.
func (d *counted) estimate(c *calc, m *BillingMeter, res *MeterResult) []string {
	res.Method, res.Estimated = ConsMissing, true
	quantity, days := math.NaN(), 0.0
	ref := c.start.AddDate(0, 0, -EstimateDays)
	switch a, b := typedNear(d.manual, ref), typedNear(d.manual, c.start); {
	case a != nil && b != nil && b.At.After(a.At):
		var roll float64
		if m.RolloverAt != nil {
			roll = *m.RolloverAt
		}
		quantity, _, _ = ReadingConsumption(a.Value, b.Value, Replacements(d.manual, a.At, b.At), roll)
		days = b.At.Sub(a.At).Hours() / 24
	case d.before != nil:
		quantity, days = d.before.Increase, (time.Duration(d.before.CoveredMs())*time.Millisecond).Hours()/24
	}
	if math.IsNaN(quantity) || days < enoughDays {
		return nil
	}
	res.Method, res.Quantity = ConsEstimate, EstimateFromAverage(quantity, days, max(0, c.upTo.Sub(c.start)).Hours()/24)
	return []string{fmt.Sprintf(word(c.req.Lang, "manca una lettura: stimato con la media giornaliera dei %.0f giorni prima",
		"a reading is missing: estimated at the daily average of the %.0f days before"), days)}
}

// drops are the times the history shows the counter going back that no
// replacement written down explains: what is typed in may be a day off.
func (d *counted) drops(repl []Replacement) []history.Drop {
	if d.whole == nil {
		return nil
	}
	used := make([]bool, len(repl))
	var out []history.Drop
next:
	for _, x := range d.whole.Drops {
		for i := range repl {
			if at := repl[i].At; !used[i] && !at.Before(x.Since.Add(-ReadingWindow)) && !at.After(x.At.Add(ReadingWindow)) {
				used[i] = true
				continue next
			}
		}
		out = append(out, x)
	}
	return out
}

// asReplacement is a drop as if the meter had been replaced by one that
// begins at zero: at its largest value when it came to its end, else at the
// last value seen.
func asReplacement(x *history.Drop, roll float64) Replacement {
	r := Replacement{At: x.At, OldFinal: x.From, drop: x}
	if x.Rollover {
		r.OldFinal = x.From + history.Advance(x.From, x.To, max(0, roll-1)) - x.To
	}
	return r
}

// split divides the meter's quantity among its tariff's bands: as the
// history shows it, else by each band's hours.
func (c *calc) split(m *BillingMeter, bands map[string]float64, res *MeterResult) {
	iv, timed := c.intervals[m.Utility]
	if !timed || iv == nil {
		res.ByBand, res.BandSource = map[string]float64{FlatBand: res.Quantity}, BandsNone
		return
	}
	if shares, ok := Shares(bands); ok {
		res.ByBand, res.BandSource = SplitQuantity(res.Quantity, shares), BandsInterval
		return
	}
	res.ByBand, res.BandSource = SplitQuantity(res.Quantity, TimeShares(iv)), BandsHours
}
