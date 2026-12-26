package reports

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// Stretch is the time a figure is worked out over: the whole period, the
// hours of a band in it, one point of a chart. In time order.
type Stretch []Interval

// Figures are what a tag did in a stretch of time, one per aggregate; NaN is
// what is not known. They come from the historian's engine (internal/history),
// which counts time and not readings.
type Figures struct {
	Avg, Min, Max, Last, Sum, Count, Delta, Integral float64

	// Known is for how long there was a usable value, out of the Elapsed part
	// of the stretch: what is still to come is not missing. Counted is the
	// same for the consumption, which is known across an outage too, as the
	// difference between the registers around it.
	Known, Counted, Elapsed time.Duration
	// Drops are the times a counter was reset or rolled over.
	Drops []history.Drop
}

func unknown() Figures {
	n := math.NaN()
	return Figures{Avg: n, Min: n, Max: n, Last: n, Sum: n, Count: n, Delta: n, Integral: n}
}

// Of is one aggregate; ok is false when it is not known: the report shows a
// dash, not a zero.
func (f *Figures) Of(agg string) (v float64, ok bool) {
	switch agg {
	case AggAvg:
		v = f.Avg
	case AggMin:
		v = f.Min
	case AggMax:
		v = f.Max
	case AggLast:
		v = f.Last
	case AggSum:
		v = f.Sum
	case AggCount:
		v = f.Count
	case AggDelta:
		v = f.Delta
	case AggIntegral:
		v = f.Integral
	default:
		v = math.NaN()
	}
	return v, !math.IsNaN(v)
}

// Coverage is the part, 0 to 1, of the time gone by that an aggregate is
// made of.
func (f *Figures) Coverage(agg string) float64 {
	if agg == AggDelta {
		return Coverage(f.Counted, f.Elapsed)
	}
	return Coverage(f.Known, f.Elapsed)
}

// Coverage is known as a part, 0 to 1, of elapsed. Nothing is missing of a
// time that is still to come.
func Coverage(known, elapsed time.Duration) float64 {
	if elapsed <= 0 {
		return 1
	}
	return max(0, min(1, known.Seconds()/elapsed.Seconds()))
}

// EnoughCoverage is the part of a period that has to be known for its total
// to go without a note.
const EnoughCoverage = 0.95

// Partial reports a coverage a reader has to be told of.
func Partial(coverage float64) bool { return coverage < EnoughCoverage }

// FormatCoverage writes a coverage as a percentage, never rounded up to 100.
func FormatCoverage(c float64, lang string) string {
	return FormatNumber(math.Floor(c*1000+1e-6)/10, 1, lang) + " %"
}

// Elapsed is how much of the intervals has gone by at now.
func Elapsed(iv []Interval, now time.Time) time.Duration {
	var d time.Duration
	for _, x := range iv {
		to := x.To
		if to.After(now) {
			to = now
		}
		if to.After(x.From) {
			d += to.Sub(x.From)
		}
	}
	return d
}

// FiguresOf puts together what the engine says of a tag in the windows of one
// stretch. meters is nil when nobody asks for a consumption.
func FiguresOf(tag *history.Tag, parts []history.Bucket, meters []history.Meter) Figures {
	b := history.Together(parts)
	f := unknown()
	f.Known = time.Duration(b.GoodMs) * time.Millisecond
	if b.GoodMs > 0 || b.Count+b.Bad > 0 {
		f.Count = float64(b.Count)
	}
	if meters != nil {
		m := history.AddMeters(meters)
		f.Delta, f.Counted = m.Increase, time.Duration(m.CoveredMs())*time.Millisecond
		if !tag.Discrete() { // a pump that stops is no counter that was reset
			f.Drops = m.Drops
		}
	}
	if tag.Text() {
		return f
	}
	f.Avg, f.Min, f.Max = history.Average.Of(&b), history.Min.Of(&b), history.Max.Of(&b)
	f.Last, f.Integral = history.Last.Of(&b), history.Integral.Of(&b)
	if b.Count > 0 {
		f.Sum = history.SampleAverage.Of(&b) * float64(b.Count)
	}
	return f
}

// Figures implements DataSource: one pass over each tag's history for all the
// stretches, whatever instants they are cut at.
func (d *DBSource) Figures(ctx context.Context, ids []int, stretches []Stretch, counters map[int]bool) (map[int][]Figures, error) {
	out := map[int][]Figures{}
	if d.OrgID <= 0 || len(ids) == 0 || len(stretches) == 0 {
		return out, nil
	}
	st := history.NewAt(d.DB, d.now)
	tags, _, err := st.Tags(ctx, history.Caller{Org: d.OrgID}, ids)
	if err != nil {
		return nil, err
	}
	var windows []history.Window
	first := make([]int, len(stretches)+1)
	for i, s := range stretches {
		for _, iv := range s {
			windows = append(windows, history.Window{From: iv.From, To: iv.To})
		}
		first[i+1] = len(windows)
	}
	buckets, err := st.Windows(ctx, tags, windows, nil)
	if err != nil {
		return nil, err
	}
	var metered []*history.Tag
	for _, t := range tags {
		if counters[t.ID] && !t.Text() {
			metered = append(metered, t)
		}
	}
	ms, err := st.Meters(ctx, metered, windows, nil)
	if err != nil {
		return nil, err
	}
	meters := map[int][]history.Meter{}
	for i, t := range metered {
		meters[t.ID] = ms[i]
	}
	now := st.Now()
	for i, t := range tags {
		if len(windows) == 0 {
			break
		}
		fs := make([]Figures, len(stretches))
		for j, s := range stretches {
			var m []history.Meter
			if all := meters[t.ID]; all != nil {
				m = all[first[j]:first[j+1]]
			}
			fs[j] = FiguresOf(t, buckets[i][first[j]:first[j+1]], m)
			fs[j].Elapsed = Elapsed(s, now)
		}
		out[t.ID] = fs
	}
	return out, nil
}

func (d *DBSource) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// fewDrops is how many times a counter goes back before it is not a counter
// any more, and before a list of them is no help.
const fewDrops = 4

// DropNotes says when a counter was reset or rolled over: the consumption
// counts what came before and after, and a reader who compares two registers
// has to know why it is not their difference.
func DropNotes(name string, drops []history.Drop, dec int, loc *time.Location, lang string) string {
	if len(drops) == 0 {
		return ""
	}
	word := func(it, en string) string {
		if lang == "en" {
			return en
		}
		return it
	}
	if len(drops) > fewDrops {
		least := ""
		if len(drops) >= history.MaxDrops { // no more than that are told
			least = word("almeno ", "at least ")
		}
		return name + ": " + word("il valore torna indietro ", "the value goes back ") + least + FormatNumber(float64(len(drops)), 0, lang) +
			word(" volte nel periodo; il consumo somma quanto è salito ogni volta.", " times in the period; the consumption adds up what it rose each time.")
	}
	list := make([]string, len(drops))
	for i := range drops {
		d := &drops[i]
		what := word("sostituito o azzerato", "replaced or reset")
		if d.Rollover {
			what = word("arrivato a fondo scala e ripartito", "rolled over")
		}
		list[i] = what + word(" il ", " on ") + d.At.In(loc).Format("02/01/2006 15:04") + word(" (da ", " (from ") + FormatNumber(d.From, dec, lang) +
			word(" a ", " to ") + FormatNumber(d.To, dec, lang) + ")"
	}
	return name + ": " + word("contatore ", "counter ") + strings.Join(list, "; ") + "."
}

// CoverageNote says that a total is made of less than the whole period.
func CoverageNote(name string, coverage float64, lang string) string {
	if lang == "en" {
		return name + ": data for " + FormatCoverage(coverage, lang) + " of the period; the rest is not counted."
	}
	return name + ": dati noti per " + FormatCoverage(coverage, lang) + " del periodo; il resto non è contato."
}

// PartialText is the remark on a figure made of less than the whole period.
func PartialText(coverage float64, lang string) string {
	if lang == "en" {
		return "data for " + FormatCoverage(coverage, lang) + " of the time"
	}
	return "dati noti: " + FormatCoverage(coverage, lang) + " del tempo"
}
