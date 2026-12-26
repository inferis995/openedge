package cmd

import (
	"math"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // plants' zones, on a machine that has no zone files

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// How the history is written for a person: instants in the plant's time,
// quality in words, states by name, figures without the digits that mean
// nothing.

// qualityWord is the one scale of the platform. The driver's own "stale"
// mark (64) on a last value is an uncertain one.
func qualityWord(q int) string {
	switch q {
	case 0:
		return "good"
	case 2:
		return "bad"
	default:
		return "uncertain"
	}
}

func qualityColor(q int) string {
	switch qualityWord(q) {
	case "good":
		return ColorGreen
	case "bad":
		return ColorRed
	default:
		return ColorYellow
	}
}

func paint(color, s string) string { return color + s + ColorReset }

// zoneOf is the zone an answer was made in.
func zoneOf(name string) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.UTC
}

const stampLayout = "2006-01-02 15:04:05"

// stamper writes instants alike: with milliseconds when one of them has any,
// with the offset when the clocks change among them, so that no two different
// instants are written the same. What it writes can be given back to --start.
func stamper(loc *time.Location, ms ...int64) func(int64) string {
	layout, offset, first := stampLayout, 0, true
	fraction, changes := false, false
	for _, t := range ms {
		fraction = fraction || t%1000 != 0
		_, o := time.UnixMilli(t).In(loc).Zone()
		changes = changes || (!first && o != offset)
		offset, first = o, false
	}
	if fraction {
		layout += ".000"
	}
	if changes {
		layout = strings.Replace(layout, " ", "T", 1) + "Z07:00"
	}
	return func(t int64) string { return time.UnixMilli(t).In(loc).Format(layout) }
}

// toSecond drops the milliseconds of the ends of a period: "now" has them,
// and they say nothing.
func toSecond(ms int64) int64 { return ms - ms%1000 }

// iso is an instant with its offset, to the millisecond when it has any.
func iso(ms int64, loc *time.Location) string {
	return time.UnixMilli(ms).In(loc).Format("2006-01-02T15:04:05.999Z07:00")
}

// tidy drops what binary fractions leave in the last digits: 63.63, not
// 63.629999999999995.
func tidy(v float64) float64 {
	if r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 15, 64), 64); err == nil {
		return r
	}
	return v
}

// plain writes a value as it is, without an exponent where a person would
// write none.
func plain(v float64) string {
	v = tidy(v)
	if a := math.Abs(v); a != 0 && (a < 1e-6 || a >= 1e15) {
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// figure writes a calculated value with two digits more than the tag's own:
// an average is finer than a reading, and the rest of its digits are noise.
func figure(v history.Number, decimals int) string {
	f := float64(v)
	if !v.Known() {
		return "-"
	}
	s := strconv.FormatFloat(f, 'f', decimals+2, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if f != 0 && (s == "0" || s == "-0") {
		return strconv.FormatFloat(f, 'g', 3, 64)
	}
	return s
}

// stateName is the label of a value, when the tag has one for it.
func stateName(labels models.ValueLabels, v float64) string {
	if len(labels) == 0 {
		return ""
	}
	if name, ok := labels[strconv.FormatFloat(v, 'f', -1, 64)]; ok {
		return name
	}
	return ""
}

// valueText is a reading of a tag as a person reads it.
func valueText(t *history.Tag, texts []string, v float64) string {
	if math.IsNaN(v) {
		return "-"
	}
	if t.Text() {
		if i := int(v); i >= 0 && i < len(texts) {
			return texts[i]
		}
		return "-"
	}
	if name := stateName(t.ValueLabels, v); name != "" {
		return name + " (" + plain(v) + ")"
	}
	return plain(v)
}

func withUnit(s, unit string) string {
	if unit == "" || s == "-" {
		return s
	}
	return s + " " + unit
}

// lasting writes a length of time with its two largest units.
func lasting(d time.Duration) string {
	if d < 0 {
		return "-" + lasting(-d)
	}
	if d > 0 && d < time.Second {
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	if d < time.Minute {
		return strings.TrimSuffix(strconv.FormatFloat(d.Seconds(), 'f', 1, 64), ".0") + " s"
	}
	units := []struct {
		name string
		of   time.Duration
	}{{"d", 24 * time.Hour}, {"h", time.Hour}, {"min", time.Minute}, {"s", time.Second}}
	d = d.Round(time.Second)
	for i, u := range units {
		if d < u.of {
			continue
		}
		s := strconv.FormatInt(int64(d/u.of), 10) + " " + u.name
		if i+1 < len(units) {
			if rest := (d % u.of) / units[i+1].of; rest > 0 {
				s += " " + strconv.FormatInt(int64(rest), 10) + " " + units[i+1].name
			}
		}
		return s
	}
	return "0 s"
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// sourceWords says what an answer was read from.
func sourceWords(source string) string {
	switch source {
	case "raw":
		return "the readings as they were stored"
	case "1m":
		return "one-minute summaries"
	case "1h":
		return "one-hour summaries"
	case "1d":
		return "one-day summaries"
	}
	return source
}

// shortNames are the names of some tags; those that share one, as the same
// measure of two machines, have their path too.
func shortNames(tags []*history.Tag) map[int]string {
	same, names := map[string]int{}, make(map[int]string, len(tags))
	for _, t := range tags {
		same[t.Name]++
	}
	for _, t := range tags {
		if names[t.ID] = t.Name; same[t.Name] > 1 {
			names[t.ID] = t.Path + " / " + t.Name
		}
	}
	return names
}

func reportNames(rep *history.Report) map[int]string {
	tags := make([]*history.Tag, len(rep.Tags))
	for i, a := range rep.Tags {
		tags[i] = a.Tag
	}
	return shortNames(tags)
}

// tagTitle names a tag: name, id, unit, where it is.
func tagTitle(t *history.Tag) string {
	s := ColorBold + t.Name + ColorReset + "  (tag " + strconv.Itoa(t.ID)
	if t.Unit != "" {
		s += ", " + t.Unit
	}
	return s + ")  " + t.Path
}
