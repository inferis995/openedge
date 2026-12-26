package models

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Tag represents a data point to read from a gateway. Its columns are listed
// once, in tagcolumns.go.
type Tag struct {
	ID        int    `json:"id" db:"id"`
	GatewayID int    `json:"gateway_id" db:"gateway_id"`
	Code      string `json:"code" db:"code"`
	Alias     string `json:"alias" db:"alias"`
	// Description says what the point is, for people: "Return temperature,
	// boiler 2". The alias is the name programs use.
	Description string `json:"description" db:"description"`
	// DataType is what the device holds (ParseDataType).
	DataType string `json:"data_type" db:"data_type"`
	// ByteOrder is the order in which the device sends the bytes of a value
	// wider than one register, on the protocols that do not fix it (Modbus):
	// ABCD, CDAB, BADC, DCBA. Empty: the gateway's.
	ByteOrder string  `json:"byte_order" db:"byte_order"`
	SortOrder float64 `json:"sort_order" db:"sort_order"`
	// JsonPath: for MQTT tags whose payload is JSON, extract this dotted path.
	// Empty/NULL = whole payload is the value.
	JsonPath *string `json:"json_path,omitempty" db:"json_path"`

	// Enabled is off for a tag that is not read: kept with its history and
	// its configuration, and shown as switched off.
	Enabled bool `json:"enabled" db:"enabled"`
	// ScanRateMs is how often the tag is read; nil: as its gateway.
	ScanRateMs *int `json:"scan_rate_ms" db:"scan_rate_ms"`
	// StaleAfterS is how long the source may be silent before the value stops
	// being good; nil: the gateway's rule.
	StaleAfterS *int `json:"stale_after_s" db:"stale_after_s"`
	// PublishDeadband is the smallest change that is published, in
	// engineering units; 0: every change.
	PublishDeadband float64 `json:"publish_deadband" db:"publish_deadband"`

	Historize         bool    `json:"historize" db:"historize"`
	HistorizeDeadband float64 `json:"historize_deadband" db:"historize_deadband"`
	// How its readings are stored (historize.go). HistorizeMaxIntervalS is
	// nil for the installation's setting.
	HistorizeMode          string `json:"historize_mode" db:"historize_mode"`
	HistorizeMinIntervalMs int    `json:"historize_min_interval_ms" db:"historize_min_interval_ms"`
	HistorizeMaxIntervalS  *int   `json:"historize_max_interval_s" db:"historize_max_interval_s"`
	// TrendLine is how its value is drawn between two readings: auto, linear
	// or step.
	TrendLine string `json:"trend_line" db:"trend_line"`

	// The conversion from the device's units to engineering units, applied
	// once, by the driver (internal/scaling). Invert is for BOOL tags and does
	// not need ScalingEnabled.
	ScalingEnabled bool    `json:"scaling_enabled" db:"scaling_enabled"`
	ScalingMode    string  `json:"scaling_mode" db:"scaling_mode"`
	ScalingRawMin  float64 `json:"scaling_raw_min" db:"scaling_raw_min"`
	ScalingRawMax  float64 `json:"scaling_raw_max" db:"scaling_raw_max"`
	ScalingEuMin   float64 `json:"scaling_eu_min" db:"scaling_eu_min"`
	ScalingEuMax   float64 `json:"scaling_eu_max" db:"scaling_eu_max"`
	ScalingClamp   bool    `json:"scaling_clamp" db:"scaling_clamp"`
	// ScalingCutoff, in percent of the engineering range: below it the value
	// is the start of the range.
	ScalingCutoff float64 `json:"scaling_cutoff" db:"scaling_cutoff"`
	// ScalingTable is the points of the "table" mode.
	ScalingTable ScalingTable `json:"scaling_table,omitempty" db:"scaling_table"`
	// RawFaultLow and RawFaultHigh are raw values a working sensor cannot
	// give; beyond them the value is bad.
	RawFaultLow  *float64 `json:"raw_fault_low" db:"raw_fault_low"`
	RawFaultHigh *float64 `json:"raw_fault_high" db:"raw_fault_high"`
	// FilterS is the time constant, in seconds, of the smoothing of a noisy
	// reading; 0: none.
	FilterS    float64 `json:"filter_s" db:"filter_s"`
	EuUnit     string  `json:"eu_unit" db:"eu_unit"`
	EuDecimals int     `json:"eu_decimals" db:"eu_decimals"`
	Invert     bool    `json:"invert" db:"invert"`

	// ValueLabels name the tag's values (state texts); see ValueLabels.
	ValueLabels ValueLabels `json:"value_labels,omitempty" db:"value_labels"`

	// WriteAccess is who may write the tag (WriteAccess… constants).
	WriteAccess string `json:"write_access" db:"write_access"`
	// WriteMin and WriteMax bound what may be written, in engineering units.
	WriteMin *float64 `json:"write_min" db:"write_min"`
	WriteMax *float64 `json:"write_max" db:"write_max"`

	// ForcedValue replaces what the device says, in engineering units, until
	// ForcedUntil or until someone lifts it: a sensor under maintenance.
	ForcedValue  *string    `json:"forced_value" db:"forced_value"`
	ForcedUntil  *time.Time `json:"forced_until" db:"forced_until"`
	ForcedBy     string     `json:"forced_by" db:"forced_by"`
	ForcedReason string     `json:"forced_reason" db:"forced_reason"`
	ForcedAt     *time.Time `json:"forced_at" db:"forced_at"`

	// Rev grows by one with every change of the configuration
	// (tag_revisions). A caller that sends back the revision it read is told
	// when somebody else changed the tag in between.
	Rev       int       `json:"rev" db:"rev"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

// Who may write a tag.
const (
	// WriteAccessNone: nobody; the tag is read-only.
	WriteAccessNone = "none"
	// WriteAccessOperate: whoever may write tags.
	WriteAccessOperate = "operate"
	// WriteAccessAdmin: administrators only (a tuning parameter).
	WriteAccessAdmin = "admin"
)

// NewTag is a tag with the defaults of the tags table.
func NewTag(gatewayID int, code, alias, dataType string) Tag {
	return Tag{GatewayID: gatewayID, Code: code, Alias: alias, DataType: dataType, Enabled: true,
		ScalingMode: "linear", ScalingRawMax: 100, ScalingEuMax: 100, ScalingClamp: true, EuDecimals: 2,
		HistorizeMode: HistorizeOnChange, TrendLine: TrendLineAuto, WriteAccess: WriteAccessOperate}
}

// Forced is the value a person put in place of the device's, still valid at
// now.
func (t *Tag) Forced(now time.Time) (string, bool) {
	if t.ForcedValue == nil || (t.ForcedUntil != nil && !now.Before(*t.ForcedUntil)) {
		return "", false
	}
	return *t.ForcedValue, true
}

// Scan rates and silences a tag can ask for.
const (
	MinScanRateMs = 50
	MaxScanRateMs = 24 * 60 * 60 * 1000
	maxStaleS     = 366 * 24 * 60 * 60
	maxFilterS    = 3600
)

// ByteOrders are the orders a value of more than one register can come in,
// by the letters of its bytes from the most significant.
var ByteOrders = []string{"ABCD", "CDAB", "BADC", "DCBA"}

// Validate checks everything about a tag that does not need the database or
// the protocol, and puts its fields in canonical form. It is the one check:
// the form, the spreadsheet, the CLI, the MCP tools and the templates all go
// through it. The conversion is internal/scaling's to check.
//
//nolint:gocyclo // one check per field
func (t *Tag) Validate() error {
	t.Alias, t.Code = strings.TrimSpace(t.Alias), strings.TrimSpace(t.Code)
	t.Description = strings.TrimSpace(t.Description)
	switch {
	case t.Alias == "":
		return BadField("alias", FieldRequired, "the tag has no name (alias)")
	case len([]rune(t.Alias)) > 100:
		return tooLong("alias", 100, "the tag's name")
	case t.Code == "":
		return BadField("code", FieldRequired, "the tag has no address (code)")
	case len([]rune(t.Code)) > 500:
		return tooLong("code", 500, "the tag's address")
	case len([]rune(t.Description)) > 500:
		return tooLong("description", 500, "the tag's description")
	}
	for _, r := range t.Alias {
		if r < ' ' || r == 0x7f {
			return BadField("alias", FieldControlCharacter, "the tag's name holds a control character")
		}
	}
	dt, ok := ParseDataType(t.DataType)
	if !ok {
		return BadField("data_type", FieldBadChoice, "data_type must be one of %s, not %q", strings.Join(DataTypeNames(), ", "), t.DataType)
	}
	t.DataType = dt.Name
	t.ByteOrder = strings.ToUpper(strings.TrimSpace(t.ByteOrder))
	if t.ByteOrder != "" && !contains(ByteOrders, t.ByteOrder) {
		return BadField("byte_order", FieldBadChoice, "byte_order must be one of %s, or empty for the gateway's", strings.Join(ByteOrders, ", "))
	}
	if t.ScanRateMs != nil && (*t.ScanRateMs < MinScanRateMs || *t.ScanRateMs > MaxScanRateMs) {
		return OutOfRange("scan_rate_ms", MinScanRateMs, MaxScanRateMs, "scan_rate_ms must be between %d ms and one day", MinScanRateMs)
	}
	if t.StaleAfterS != nil && (*t.StaleAfterS < 1 || *t.StaleAfterS > maxStaleS) {
		return OutOfRange("stale_after_s", 1, maxStaleS, "stale_after_s must be between one second and one year")
	}
	for name, v := range map[string]float64{"publish_deadband": t.PublishDeadband,
		"historize_deadband": t.HistorizeDeadband, "filter_s": t.FilterS} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return BadField(name, FieldNegative, "%s must be zero or more", name)
		}
	}
	if t.HistorizeMode == "" {
		t.HistorizeMode = HistorizeOnChange
	}
	if t.TrendLine == "" {
		t.TrendLine = TrendLineAuto
	}
	if err := CheckHistorizing(&t.HistorizeMode, &t.HistorizeDeadband, &t.HistorizeMinIntervalMs, t.HistorizeMaxIntervalS, &t.TrendLine); err != nil {
		return err
	}
	if t.HistorizeMode == HistorizeInterval && t.HistorizeMinIntervalMs == 0 {
		return ErrIntervalWithoutLength
	}
	if t.FilterS > maxFilterS {
		return OutOfRange("filter_s", 0, maxFilterS, "filter_s must be at most one hour (%d seconds)", maxFilterS)
	}
	if t.EuDecimals < 0 || t.EuDecimals > 10 {
		return OutOfRange("eu_decimals", 0, 10, "eu_decimals must be between 0 and 10")
	}
	if len([]rune(t.EuUnit)) > 32 {
		return tooLong("eu_unit", 32, "the unit")
	}
	if t.ScalingMode == "" {
		t.ScalingMode = "linear"
	}
	switch t.WriteAccess {
	case "":
		t.WriteAccess = WriteAccessOperate
	case WriteAccessNone, WriteAccessOperate, WriteAccessAdmin:
	default:
		return BadField("write_access", FieldBadChoice, "write_access must be %s, %s or %s", WriteAccessNone, WriteAccessOperate, WriteAccessAdmin)
	}
	return t.ValueLabels.Validate()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ForcedText is a value to force on a tag, in the form it is stored in
// (Tag.ForcedValue), checked against the kind of value the tag holds. A
// number is in engineering units, so an integer that is scaled may have
// decimals.
func ForcedText(value interface{}, t *Tag) (string, error) {
	dt, ok := ParseDataType(t.DataType)
	if !ok {
		return "", fmt.Errorf("unknown data type %q", t.DataType)
	}
	if dt.Integer() && t.ScalingEnabled {
		dt, _ = ParseDataType("LREAL")
	}
	v, err := NormalizeWriteValue(value, dt.Name)
	if err != nil {
		return "", err
	}
	return fmt.Sprint(v), nil
}

// ForcedNow is the value forced on the tag at now, in engineering units and in
// the tag's own type.
func (t *Tag) ForcedNow(now time.Time) (interface{}, bool) {
	text, ok := t.Forced(now)
	if !ok {
		return nil, false
	}
	dt, ok := ParseDataType(t.DataType)
	if !ok {
		return nil, false
	}
	if dt.Integer() && t.ScalingEnabled {
		dt, _ = ParseDataType("LREAL")
	}
	v, err := Coerce(text, dt)
	return v, err == nil
}
