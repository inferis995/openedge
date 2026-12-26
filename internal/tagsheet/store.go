package tagsheet

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The writes of a sheet row to the tags table, shared by the gateway's sheet
// import (internal/handlers) and bulk engineering (internal/engineering), so
// that a tag made either way has the same defaults.

// Diff lists the fields a row would change on an existing tag. Absent cells
// change nothing.
func Diff(old *Tag, row *Row) []string {
	var out []string
	add := func(f Field, differs bool) {
		if differs {
			out = append(out, string(f))
		}
	}
	add(FAlias, row.Alias != old.Alias)
	add(FDataType, row.DataType != old.DataType)
	add(FHistorize, row.Historize != nil && *row.Historize != old.Historize)
	add(FDeadband, row.Deadband != nil && *row.Deadband != old.Deadband)
	add(FMode, row.Mode != nil && *row.Mode != old.Mode)
	add(FLeast, row.MinIntervalMs != nil && *row.MinIntervalMs != old.MinIntervalMs)
	add(FMost, row.MaxIntervalS.Set && !reflect.DeepEqual(row.MaxIntervalS.Value, old.MaxIntervalS))
	add(FLine, row.TrendLine != nil && *row.TrendLine != old.TrendLine)
	add(FUnit, row.Unit != nil && *row.Unit != old.Unit)
	add(FDecimals, row.Decimals != nil && *row.Decimals != old.Decimals)
	add(FScaling, row.Scaling != nil && *row.Scaling != old.Scaling)
	add(FRawMin, row.RawMin != nil && *row.RawMin != old.RawMin)
	add(FRawMax, row.RawMax != nil && *row.RawMax != old.RawMax)
	add(FEuMin, row.EuMin != nil && *row.EuMin != old.EuMin)
	add(FEuMax, row.EuMax != nil && *row.EuMax != old.EuMax)
	add(FClamp, row.Clamp != nil && *row.Clamp != old.Clamp)
	add(FInvert, row.Invert != nil && *row.Invert != old.Invert)
	add(FJSONPath, row.JSONPath != nil && *row.JSONPath != old.JSONPath)
	return out
}

// LacksInterval reports a row that would leave its tag stored at an interval
// with no interval to store it at. old is the tag as it is, nil for a new
// one. A row that says nothing of either is not to blame for what is there.
func (r *Row) LacksInterval(old *Tag) bool {
	if r.Mode == nil && r.MinIntervalMs == nil {
		return false
	}
	mode, least := "", 0
	if old != nil {
		mode, least = old.Mode, old.MinIntervalMs
	}
	if r.Mode != nil {
		mode = *r.Mode
	}
	if r.MinIntervalMs != nil {
		least = *r.MinIntervalMs
	}
	return mode == models.HistorizeInterval && least == 0
}

func orBool(p *bool, d bool) bool {
	if p != nil {
		return *p
	}
	return d
}

func orFloat(p *float64, d float64) float64 {
	if p != nil {
		return *p
	}
	return d
}

// InsertRow creates a tag from a row on a gateway, at the end of its order,
// and returns its id.
func InsertRow(ctx context.Context, tx *sql.Tx, gatewayID int, r *Row) (int, error) {
	if r.LacksInterval(nil) {
		return 0, models.ErrIntervalWithoutLength
	}
	unit := ""
	if r.Unit != nil {
		unit = *r.Unit
	}
	decimals := 2
	if r.Decimals != nil {
		decimals = *r.Decimals
	}
	var jsonPath interface{}
	if r.JSONPath != nil && *r.JSONPath != "" {
		jsonPath = *r.JSONPath
	}
	var id int
	err := tx.QueryRowContext(ctx, `
		INSERT INTO tags (gateway_id, code, alias, data_type, historize, historize_deadband,
		                  eu_unit, eu_decimals, scaling_enabled, scaling_raw_min, scaling_raw_max,
		                  scaling_eu_min, scaling_eu_max, scaling_clamp, invert, json_path,
		                  historize_mode, historize_min_interval_ms, historize_max_interval_s, trend_line,
		                  sort_order)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16,
		        COALESCE($17, 'change'), COALESCE($18, 0), $19, COALESCE($20, 'auto'),
		        COALESCE((SELECT MAX(sort_order) FROM tags WHERE gateway_id = $1), 0) + 1)
		RETURNING id`,
		gatewayID, r.Address, r.Alias, r.DataType, orBool(r.Historize, false), orFloat(r.Deadband, 0),
		unit, decimals, orBool(r.Scaling, false), orFloat(r.RawMin, 0), orFloat(r.RawMax, 100),
		orFloat(r.EuMin, 0), orFloat(r.EuMax, 100), orBool(r.Clamp, true), orBool(r.Invert, false), jsonPath,
		r.Mode, r.MinIntervalMs, r.MaxIntervalS.Value, r.TrendLine).Scan(&id)
	return id, err
}

// UpdateRow writes the columns a row has, and only those; present says
// whether the sheet has a JSON path column at all.
func UpdateRow(ctx context.Context, tx *sql.Tx, id int, r *Row, present map[Field]bool) error {
	sets := []string{"alias = $1", "data_type = $2"}
	args := []interface{}{r.Alias, r.DataType}
	set := func(col string, v interface{}) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if r.Historize != nil {
		set("historize", *r.Historize)
	}
	if r.Deadband != nil {
		set("historize_deadband", *r.Deadband)
	}
	if r.Mode != nil {
		set("historize_mode", *r.Mode)
	}
	if r.MinIntervalMs != nil {
		set("historize_min_interval_ms", *r.MinIntervalMs)
	}
	if r.MaxIntervalS.Set {
		set("historize_max_interval_s", r.MaxIntervalS.Value)
	}
	if r.TrendLine != nil {
		set("trend_line", *r.TrendLine)
	}
	if r.Unit != nil {
		set("eu_unit", *r.Unit)
	}
	if r.Decimals != nil {
		set("eu_decimals", *r.Decimals)
	}
	if r.Scaling != nil {
		set("scaling_enabled", *r.Scaling)
	}
	for _, p := range []struct {
		col string
		v   *float64
	}{{"scaling_raw_min", r.RawMin}, {"scaling_raw_max", r.RawMax}, {"scaling_eu_min", r.EuMin}, {"scaling_eu_max", r.EuMax}} {
		if p.v != nil {
			set(p.col, *p.v)
		}
	}
	if r.Clamp != nil {
		set("scaling_clamp", *r.Clamp)
	}
	if r.Invert != nil {
		set("invert", *r.Invert)
	}
	if present[FJSONPath] && r.JSONPath != nil {
		var v interface{}
		if *r.JSONPath != "" {
			v = *r.JSONPath
		}
		set("json_path", v)
	}
	args = append(args, id)
	var now Tag
	// #nosec G201 -- the SET list is built from fixed column names above.
	err := tx.QueryRowContext(ctx, fmt.Sprintf("UPDATE tags SET %s WHERE id = $%d RETURNING historize_mode, historize_min_interval_ms",
		strings.Join(sets, ", "), len(args)), args...).Scan(&now.Mode, &now.MinIntervalMs)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return errors.New("the tag does not exist any more")
	case err != nil:
		return err
	case r.LacksInterval(&now): // changed by somebody else since the preview
		return models.ErrIntervalWithoutLength
	}
	return nil
}
