package energy

import (
	"bytes"
	"fmt"
	"strconv"

	"github.com/xuri/excelize/v2"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
)

// The CO₂ inventory as a file for the sustainability report (CSRD, ESRS E1):
// one row per site and carrier, with its scope, quantity, energy, primary
// energy, TEP, location- and market-based emissions and where the factors
// come from, then the Scope 1 and Scope 2 totals.

var co2Header = []string{"period_from", "period_to", "site", "carrier", "scope", "quantity", "unit", "kwh", "primary_kwh",
	"tep", "t_co2_location", "t_co2_market", "factor_source"}

func co2Records(inv *CO2Inventory) [][]string {
	f := func(v float64, dec int) string { return strconv.FormatFloat(v, 'f', dec, 64) }
	out := [][]string{co2Header}
	for i := range inv.Rows {
		r := &inv.Rows[i]
		out = append(out, []string{inv.Period.From, inv.Period.To, r.Site, r.Carrier, strconv.Itoa(r.Scope), f(r.Quantity, 3), r.Unit,
			f(r.KWh, 3), f(r.PrimaryKWh, 3), f(r.TEP, 4), f(r.CO2Location/1000, 4), f(r.CO2Market/1000, 4), r.Source})
	}
	out = append(out,
		[]string{inv.Period.From, inv.Period.To, "TOTAL", "scope1", "1", "", "", "", "", "", f(inv.Scope1, 4), f(inv.Scope1, 4), ""},
		[]string{inv.Period.From, inv.Period.To, "TOTAL", "scope2", "2", "", "", "", "", "", f(inv.Scope2Location, 4), f(inv.Scope2Market, 4), ""},
		[]string{inv.Period.From, inv.Period.To, "TOTAL", "energy", "", "", "", f(inv.KWh, 3), f(inv.PrimaryKWh, 3), f(inv.TEP, 4), "", "", ""},
	)
	return out
}

// CO2CSV writes the inventory as CSV (comma separated, dot decimals: for
// tools, not for reading in a spreadsheet set to Italian).
func CO2CSV(inv *CO2Inventory) ([]byte, error) {
	var b bytes.Buffer
	w := csvsafe.NewWriter(&b)
	if err := w.WriteAll(co2Records(inv)); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// CO2XLSX writes the inventory as an Excel workbook with real numbers.
func CO2XLSX(inv *CO2Inventory) ([]byte, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	sheet := "CO2"
	if err := f.SetSheetName("Sheet1", sheet); err != nil {
		return nil, err
	}
	numeric := map[int]bool{4: true, 5: true, 7: true, 8: true, 9: true, 10: true, 11: true}
	for i, rec := range co2Records(inv) {
		for j, v := range rec {
			cell, _ := excelize.CoordinatesToCellName(j+1, i+1)
			if i > 0 && numeric[j] && v != "" {
				if x, err := strconv.ParseFloat(v, 64); err == nil {
					_ = f.SetCellValue(sheet, cell, x)
					continue
				}
			}
			_ = f.SetCellValue(sheet, cell, v)
		}
	}
	_ = f.SetColWidth(sheet, "A", "L", 14)
	_ = f.SetColWidth(sheet, "M", "M", 80)
	bold, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	_ = f.SetRowStyle(sheet, 1, 1, bold)
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("writing the workbook: %w", err)
	}
	return buf.Bytes(), nil
}
