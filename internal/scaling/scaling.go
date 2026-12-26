// Package scaling converts between what a device counts in and what people
// read: raw register values on one side, engineering units on the other.
//
// It is the one implementation of the conversion, for both directions. The
// drivers convert every reading once, on the way out (Convert); every write
// path converts a setpoint back before it reaches the driver (ToDevice).
package scaling

import (
	"fmt"
	"math"
	"sort"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Mode is the shape of the conversion.
type Mode string

// The conversions a tag can have.
const (
	// Linear maps RawMin..RawMax onto EuMin..EuMax on a straight line. It is
	// also what an empty mode means.
	Linear Mode = "linear"
	// SquareRoot is for a flow measured as a pressure difference: the value
	// grows with the square root of the raw fraction.
	SquareRoot Mode = "sqrt"
	// Table follows a list of points, straight lines between them: a tank
	// that is not a cylinder, a sensor with its calibration sheet.
	Table Mode = "table"
)

// Modes is every mode, in the order a list shows them.
var Modes = []Mode{Linear, SquareRoot, Table}

// Point is one row of a conversion table.
type Point = models.ScalingPoint

// MaxTablePoints is how long a conversion table can be.
const MaxTablePoints = 100

// Config holds a tag's conversion.
type Config struct {
	Enabled bool
	Mode    Mode
	RawMin  float64
	RawMax  float64
	EuMin   float64
	EuMax   float64
	// Clamp holds a value beyond the engineering range at its end.
	Clamp bool
	// Cutoff, in percent of the engineering span: a value closer than this to
	// EuMin is EuMin. A flow transmitter at rest never reads exactly zero,
	// and a totalizer adds up what it does read.
	Cutoff float64
	// Table is the points of the Table mode, by raw value.
	Table models.ScalingTable

	// FaultLow and FaultHigh are raw values a working sensor cannot give: a
	// reading below the first or above the second is a broken wire or a
	// short circuit, not a measurement (NAMUR NE 43: 3.6 and 21 mA). They
	// apply with the conversion off too.
	FaultLow, FaultHigh *float64

	// Invert flips a BOOL: a normally closed contact reads true when it is
	// open. It is not part of the numeric conversion and does not need
	// Enabled.
	Invert bool

	// WriteMin and WriteMax bound what may be written, in engineering units:
	// narrower than the range that is measured, when the plant asks for it.
	WriteMin, WriteMax *float64
}

// overrange is how far beyond its range, as a fraction of the span, a
// transmitter may read and still be measuring: a 4-20 mA loop is good from
// 3.8 to 20.5 mA. Past it a clamped value is marked uncertain.
const overrange = 0.05

// Result is a reading after the conversion.
type Result struct {
	// Value in engineering units; nil when the reading is not a measurement.
	Value interface{}
	// Quality and Reason, when the conversion has something to say about it:
	// models.QualityGood with no reason otherwise.
	Quality int
	Reason  string
}

// Convert converts one raw reading.
//
// Values that are not numbers pass through (a BOOL inverted, if the tag says
// so). A raw value beyond the fault limits has no engineering value: it is
// bad, not a very low pressure.
//
//nolint:gocyclo // one kind of conversion after the other
func Convert(raw interface{}, cfg *Config) Result {
	if v, ok := raw.(bool); ok {
		return Result{Value: v != cfg.Invert}
	}
	if _, ok := raw.(string); ok || raw == nil {
		return Result{Value: raw}
	}
	r, ok := models.Number(raw)
	if !ok {
		return Result{Value: raw}
	}
	if (cfg.FaultLow != nil && r < *cfg.FaultLow) || (cfg.FaultHigh != nil && r > *cfg.FaultHigh) {
		return Result{Quality: models.QualityBad, Reason: models.ReasonSensor}
	}
	if !cfg.Enabled {
		return Result{Value: raw}
	}
	eu, frac, ok := cfg.forward(r)
	if !ok {
		return Result{Quality: models.QualityBad, Reason: models.ReasonConfig}
	}
	lo, hi := cfg.EuRange()
	start := cfg.EuMin
	if cfg.Mode == Table {
		start = cfg.Table[0].Eu
	}
	if cfg.Cutoff > 0 && math.Abs(eu-start) < cfg.Cutoff/100*(hi-lo) {
		eu = start
	}
	res := Result{Value: eu}
	if cfg.Clamp && (eu < lo || eu > hi) {
		res.Value = math.Max(lo, math.Min(hi, eu))
		if cfg.FaultLow == nil && cfg.FaultHigh == nil && (frac < -overrange || frac > 1+overrange) {
			res.Quality, res.Reason = models.QualityUncertain, models.ReasonRange
		}
	}
	return res
}

// EuRange is the engineering range, low end first.
func (cfg *Config) EuRange() (lo, hi float64) {
	if cfg.Mode == Table && len(cfg.Table) > 0 {
		lo, hi = cfg.Table[0].Eu, cfg.Table[0].Eu
		for _, p := range cfg.Table {
			lo, hi = math.Min(lo, p.Eu), math.Max(hi, p.Eu)
		}
		return lo, hi
	}
	return math.Min(cfg.EuMin, cfg.EuMax), math.Max(cfg.EuMin, cfg.EuMax)
}

// forward converts a raw number; frac is where it stands in the raw range,
// 0 at its start and 1 at its end.
func (cfg *Config) forward(r float64) (eu, frac float64, ok bool) {
	if cfg.Mode == Table {
		t := cfg.Table
		if len(t) < 2 || t[len(t)-1].Raw <= t[0].Raw {
			return 0, 0, false
		}
		i := sort.Search(len(t), func(i int) bool { return t[i].Raw >= r })
		i = min(max(i, 1), len(t)-1)
		a, b := t[i-1], t[i]
		if b.Raw <= a.Raw {
			return 0, 0, false
		}
		return a.Eu + (r-a.Raw)/(b.Raw-a.Raw)*(b.Eu-a.Eu), (r - t[0].Raw) / (t[len(t)-1].Raw - t[0].Raw), true
	}
	span := cfg.RawMax - cfg.RawMin
	if span == 0 {
		return 0, 0, false
	}
	frac = (r - cfg.RawMin) / span
	x := frac
	if cfg.Mode == SquareRoot {
		x = math.Sqrt(math.Max(frac, 0))
	}
	return x*(cfg.EuMax-cfg.EuMin) + cfg.EuMin, frac, true
}

// OutOfRangeError reports a setpoint outside the tag's engineering range or its
// write limits. It is returned rather than clamped on purpose: silently
// converting an operator's 500 into a 100 tells them the command was accepted
// and leaves them believing the plant is at 500. Refusing is the only outcome
// that cannot be misread.
type OutOfRangeError struct {
	Value, Min, Max float64
	// Limits says it was the write limits that refused it.
	Limits bool
}

func (e OutOfRangeError) Error() string {
	what := "the engineering range"
	if e.Limits {
		what = "the write limits"
	}
	return fmt.Sprintf("value %g is outside %s %g..%g", e.Value, what, e.Min, e.Max)
}

// ToDevice converts what a person or a program asked for, in engineering
// units, to the value the device is to get, and checks it against the tag's
// write limits, its range and its data type.
//
// Every write path goes through it: the tag write, recipes, sequences,
// schedules, interlocks, the namespace's _set, i3X, OPC UA and BACnet. The
// checks used to be spread over the callers, and the ones that came later
// each forgot one: a recipe ignored the inversion of a contact, a setpoint
// sent as text skipped the conversion and landed in the register as it was.
func ToDevice(value interface{}, dataType string, cfg *Config) (interface{}, error) {
	dt, ok := models.ParseDataType(dataType)
	if !ok {
		return nil, fmt.Errorf("unknown data type %q", dataType)
	}
	v, err := reverseTyped(value, dt, cfg)
	if err != nil {
		return nil, err
	}
	return models.NormalizeWriteValue(v, dataType)
}

func reverseTyped(value interface{}, dt models.DataType, cfg *Config) (interface{}, error) {
	switch dt.Kind {
	case models.KindString:
		return value, nil
	case models.KindBool:
		b, err := models.NormalizeWriteValue(value, dt.Name)
		if err != nil {
			return nil, err
		}
		return b.(bool) != cfg.Invert, nil
	}
	f, ok := models.Number(value)
	if !ok || value == nil {
		return nil, fmt.Errorf("%v is not a number", value)
	}
	if err := cfg.checkWriteLimits(f); err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return value, nil
	}
	raw, err := cfg.reverse(f)
	if err != nil {
		return nil, err
	}
	// 50 bar on a 0..27648 range is 13824.0 or 13824.3, and the register holds
	// a whole number either way. An unscaled integer is not rounded: a
	// fraction typed for it is the operator's to correct.
	if dt.Integer() {
		raw = math.Round(raw)
	}
	return raw, nil
}

func (cfg *Config) checkWriteLimits(v float64) error {
	lo, hi := math.Inf(-1), math.Inf(1)
	if cfg.WriteMin != nil {
		lo = *cfg.WriteMin
	}
	if cfg.WriteMax != nil {
		hi = *cfg.WriteMax
	}
	if v < lo || v > hi || math.IsNaN(v) {
		return OutOfRangeError{Value: v, Min: lo, Max: hi, Limits: true}
	}
	return nil
}

// reverse is the inverse of forward, refusing what the range cannot express.
// Checked in engineering units, which is what the operator typed and what the
// error message has to quote back to be of any use.
func (cfg *Config) reverse(eu float64) (float64, error) {
	lo, hi := cfg.EuRange()
	if lo == hi {
		return 0, fmt.Errorf("the tag's scaling has no engineering range: a value cannot be converted back to the device's units")
	}
	if eu < lo || eu > hi || math.IsNaN(eu) {
		return 0, OutOfRangeError{Value: eu, Min: lo, Max: hi}
	}
	if cfg.Mode == Table {
		return cfg.reverseTable(eu)
	}
	x := (eu - cfg.EuMin) / (cfg.EuMax - cfg.EuMin)
	if cfg.Mode == SquareRoot {
		x *= x
	}
	return x*(cfg.RawMax-cfg.RawMin) + cfg.RawMin, nil
}

func (cfg *Config) reverseTable(eu float64) (float64, error) {
	t := cfg.Table
	if !monotonic(t) {
		return 0, fmt.Errorf("the tag's conversion table goes up and down: more than one device value gives %g, so it cannot be written", eu)
	}
	for i := 1; i < len(t); i++ {
		a, b := t[i-1], t[i]
		if (eu-a.Eu)*(eu-b.Eu) <= 0 {
			return a.Raw + (eu-a.Eu)/(b.Eu-a.Eu)*(b.Raw-a.Raw), nil
		}
	}
	return 0, fmt.Errorf("the tag's conversion table does not reach %g", eu)
}

func monotonic(t []Point) bool {
	up, down := true, true
	for i := 1; i < len(t); i++ {
		up = up && t[i].Eu > t[i-1].Eu
		down = down && t[i].Eu < t[i-1].Eu
	}
	return len(t) > 1 && (up || down)
}

// Validate says what is wrong with a conversion, for the person entering it.
// A conversion that cannot be computed used to be accepted, and the tag then
// showed raw counts as if they were engineering units.
//
//nolint:gocyclo // one check per setting
func (cfg *Config) Validate(dataType string) error {
	dt, ok := models.ParseDataType(dataType)
	if !ok {
		return fmt.Errorf("unknown data type %q", dataType)
	}
	for _, f := range []float64{cfg.RawMin, cfg.RawMax, cfg.EuMin, cfg.EuMax, cfg.Cutoff} {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("the scaling holds a value that is not a number")
		}
	}
	if (cfg.FaultLow != nil || cfg.FaultHigh != nil || cfg.WriteMin != nil || cfg.WriteMax != nil) && !dt.Numeric() {
		return fmt.Errorf("a %s has no limits", dt.Name)
	}
	if cfg.FaultLow != nil && cfg.FaultHigh != nil && *cfg.FaultLow >= *cfg.FaultHigh {
		return models.BadField("raw_fault_high", models.FieldNotAbove, "the low fault limit must be below the high one")
	}
	if cfg.WriteMin != nil && cfg.WriteMax != nil && *cfg.WriteMin > *cfg.WriteMax {
		return models.BadField("write_max", models.FieldNotAbove, "the lowest value that can be written is above the highest")
	}
	switch cfg.Mode {
	case "", Linear, SquareRoot, Table:
	default:
		return models.BadField("scaling_mode", models.FieldBadChoice, "unknown scaling mode %q: linear, sqrt or table", cfg.Mode)
	}
	if !cfg.Enabled {
		return nil
	}
	if !dt.Numeric() {
		return models.BadField("scaling_enabled", models.FieldInvalid, "a %s cannot be scaled", dt.Name)
	}
	if cfg.Cutoff < 0 || cfg.Cutoff >= 100 {
		return models.OutOfRange("scaling_cutoff", 0, 100, "the cut-off is a percentage of the range, 0 to 100")
	}
	if cfg.Mode == Table {
		return validateTable(cfg.Table)
	}
	if cfg.RawMin == cfg.RawMax {
		return models.BadField("scaling_raw_max", models.FieldEmptyRange, "the raw range is empty: its start and its end are both %g", cfg.RawMin)
	}
	if cfg.EuMin == cfg.EuMax {
		return models.BadField("scaling_eu_max", models.FieldEmptyRange, "the engineering range is empty: its start and its end are both %g", cfg.EuMin)
	}
	return nil
}

func validateTable(t []Point) error {
	if len(t) < 2 {
		return models.BadField("scaling_table", models.FieldInvalid, "a conversion table needs at least two points")
	}
	if len(t) > MaxTablePoints {
		return models.BadField("scaling_table", models.FieldInvalid, "a conversion table has at most %d points, not %d", MaxTablePoints, len(t))
	}
	for i, p := range t {
		if math.IsNaN(p.Raw+p.Eu) || math.IsInf(p.Raw+p.Eu, 0) {
			return models.BadField("scaling_table", models.FieldInvalid, "point %d of the conversion table is not a number", i+1)
		}
		if i > 0 && p.Raw <= t[i-1].Raw {
			return models.BadField("scaling_table", models.FieldInvalid, "the raw values of the conversion table must grow: point %d (%g) does not follow %g", i+1, p.Raw, t[i-1].Raw)
		}
	}
	return nil
}
