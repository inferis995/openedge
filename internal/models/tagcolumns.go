package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
)

// tagColumn is one column of the tags table and the field it is read into.
type tagColumn struct {
	name string
	// zero is the SQL literal a NULL is read as; "" when the field takes NULL.
	zero string
	dest func(*Tag) interface{}
}

// tagColumns is every column of a tag, once.
//
// The list used to be written by hand in each query that reads or writes a
// tag, some fifteen of them, and a column added to the table had to be added
// to all: the engineering-unit columns reached the API and not the drivers,
// value_labels reached the API and not the boxes. A column added here
// reaches the API, the drivers, the edge synchronization, the copy between
// installations and the export together.
var tagColumns = []tagColumn{
	{"id", "", func(t *Tag) interface{} { return &t.ID }},
	{"gateway_id", "", func(t *Tag) interface{} { return &t.GatewayID }},
	{"code", "", func(t *Tag) interface{} { return &t.Code }},
	{"alias", "", func(t *Tag) interface{} { return &t.Alias }},
	{"description", "''", func(t *Tag) interface{} { return &t.Description }},
	{"data_type", "", func(t *Tag) interface{} { return &t.DataType }},
	{"byte_order", "''", func(t *Tag) interface{} { return &t.ByteOrder }},
	{"json_path", "", func(t *Tag) interface{} { return &t.JsonPath }},
	{"sort_order", "0", func(t *Tag) interface{} { return &t.SortOrder }},

	{"enabled", "true", func(t *Tag) interface{} { return &t.Enabled }},
	{"scan_rate_ms", "", func(t *Tag) interface{} { return &t.ScanRateMs }},
	{"stale_after_s", "", func(t *Tag) interface{} { return &t.StaleAfterS }},
	{"publish_deadband", "0", func(t *Tag) interface{} { return &t.PublishDeadband }},

	{"historize", "false", func(t *Tag) interface{} { return &t.Historize }},
	{"historize_deadband", "0", func(t *Tag) interface{} { return &t.HistorizeDeadband }},
	{"historize_mode", "'change'", func(t *Tag) interface{} { return &t.HistorizeMode }},
	{"historize_min_interval_ms", "0", func(t *Tag) interface{} { return &t.HistorizeMinIntervalMs }},
	{"historize_max_interval_s", "", func(t *Tag) interface{} { return &t.HistorizeMaxIntervalS }},
	{"trend_line", "'auto'", func(t *Tag) interface{} { return &t.TrendLine }},

	{"scaling_enabled", "false", func(t *Tag) interface{} { return &t.ScalingEnabled }},
	{"scaling_mode", "'linear'", func(t *Tag) interface{} { return &t.ScalingMode }},
	{"scaling_raw_min", "0", func(t *Tag) interface{} { return &t.ScalingRawMin }},
	{"scaling_raw_max", "0", func(t *Tag) interface{} { return &t.ScalingRawMax }},
	{"scaling_eu_min", "0", func(t *Tag) interface{} { return &t.ScalingEuMin }},
	{"scaling_eu_max", "0", func(t *Tag) interface{} { return &t.ScalingEuMax }},
	{"scaling_clamp", "false", func(t *Tag) interface{} { return &t.ScalingClamp }},
	{"scaling_cutoff", "0", func(t *Tag) interface{} { return &t.ScalingCutoff }},
	{"scaling_table", "", func(t *Tag) interface{} { return &t.ScalingTable }},
	{"raw_fault_low", "", func(t *Tag) interface{} { return &t.RawFaultLow }},
	{"raw_fault_high", "", func(t *Tag) interface{} { return &t.RawFaultHigh }},
	{"filter_s", "0", func(t *Tag) interface{} { return &t.FilterS }},
	{"invert", "false", func(t *Tag) interface{} { return &t.Invert }},
	{"eu_unit", "''", func(t *Tag) interface{} { return &t.EuUnit }},
	{"eu_decimals", "0", func(t *Tag) interface{} { return &t.EuDecimals }},
	{"value_labels", "", func(t *Tag) interface{} { return &t.ValueLabels }},

	{"write_access", "'operate'", func(t *Tag) interface{} { return &t.WriteAccess }},
	{"write_min", "", func(t *Tag) interface{} { return &t.WriteMin }},
	{"write_max", "", func(t *Tag) interface{} { return &t.WriteMax }},

	{"forced_value", "", func(t *Tag) interface{} { return &t.ForcedValue }},
	{"forced_until", "", func(t *Tag) interface{} { return &t.ForcedUntil }},
	{"forced_by", "''", func(t *Tag) interface{} { return &t.ForcedBy }},
	{"forced_reason", "''", func(t *Tag) interface{} { return &t.ForcedReason }},
	{"forced_at", "", func(t *Tag) interface{} { return &t.ForcedAt }},

	{"rev", "1", func(t *Tag) interface{} { return &t.Rev }},
	{"created_at", "now()", func(t *Tag) interface{} { return &t.CreatedAt }},
}

// TagColumns is the SELECT list of a whole tag, for ScanTag. prefix is the
// table's alias in the query ("t"), "" for none.
//
// COALESCE is defensive: the columns are NOT NULL today, but a tag row
// restored from an older dump through a path that skips the migrations would
// otherwise fail the scan and take the whole gateway's tag list with it.
func TagColumns(prefix string) string {
	if prefix != "" {
		prefix += "."
	}
	var b strings.Builder
	for i, c := range tagColumns {
		if i > 0 {
			b.WriteString(", ")
		}
		if c.zero == "" {
			b.WriteString(prefix + c.name)
		} else {
			fmt.Fprintf(&b, "COALESCE(%s%s, %s)", prefix, c.name, c.zero)
		}
	}
	return b.String()
}

// RowScanner is a *sql.Rows or a *sql.Row.
type RowScanner interface {
	Scan(dest ...interface{}) error
}

// ScanTag reads one row selected with TagColumns, and then whatever columns
// the query appended to the list, in the order it appended them.
func ScanTag(row RowScanner, t *Tag, extra ...interface{}) error {
	dest := make([]interface{}, 0, len(tagColumns)+len(extra))
	for _, c := range tagColumns {
		dest = append(dest, c.dest(t))
	}
	return row.Scan(append(dest, extra...)...)
}

// TagColumnNames is every column of a tag except the ones named.
func TagColumnNames(except ...string) []string {
	out := make([]string, 0, len(tagColumns))
next:
	for _, c := range tagColumns {
		for _, e := range except {
			if e == c.name {
				continue next
			}
		}
		out = append(out, c.name)
	}
	return out
}

// TagValues is the value of each named column, for an INSERT or an UPDATE.
func TagValues(t *Tag, names []string) ([]interface{}, error) {
	byName := make(map[string]func(*Tag) interface{}, len(tagColumns))
	for _, c := range tagColumns {
		byName[c.name] = c.dest
	}
	out := make([]interface{}, len(names))
	for i, n := range names {
		dest, ok := byName[n]
		if !ok {
			return nil, fmt.Errorf("the tags table has no column %q", n)
		}
		out[i] = dest(t)
	}
	return out, nil
}

// ScalingPoint is one row of a conversion table: a raw value and the
// engineering value it means. In JSON it is [raw, value].
type ScalingPoint struct{ Raw, Eu float64 }

// MarshalJSON writes a point as [raw, value].
func (p ScalingPoint) MarshalJSON() ([]byte, error) { return json.Marshal([2]float64{p.Raw, p.Eu}) }

// UnmarshalJSON reads a point from [raw, value].
func (p *ScalingPoint) UnmarshalJSON(b []byte) error {
	var a []float64
	if err := json.Unmarshal(b, &a); err != nil || len(a) != 2 || math.IsNaN(a[0]+a[1]) {
		return fmt.Errorf("a point of the conversion table is [raw, value], not %s", b)
	}
	p.Raw, p.Eu = a[0], a[1]
	return nil
}

// ScalingTable is the points of a conversion table, by raw value.
type ScalingTable []ScalingPoint

// Value stores the table as JSONB; none is NULL.
func (s ScalingTable) Value() (driver.Value, error) {
	if len(s) == 0 {
		return nil, nil
	}
	return json.Marshal([]ScalingPoint(s))
}

// Scan reads a JSONB column, NULL as no table.
func (s *ScalingTable) Scan(src interface{}) error {
	*s = nil
	switch v := src.(type) {
	case nil:
		return nil
	case []byte:
		return json.Unmarshal(v, (*[]ScalingPoint)(s))
	case string:
		return json.Unmarshal([]byte(v), (*[]ScalingPoint)(s))
	}
	return fmt.Errorf("scaling_table: cannot scan %T", src)
}

// CopyTagColumns copies the named columns of one tag to another.
func CopyTagColumns(dst, src *Tag, names []string) error {
	to, err := TagValues(dst, names)
	if err != nil {
		return err
	}
	from, _ := TagValues(src, names)
	for i := range to {
		reflect.ValueOf(to[i]).Elem().Set(reflect.ValueOf(from[i]).Elem())
	}
	return nil
}
