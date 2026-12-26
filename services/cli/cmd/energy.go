package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// The Energia pack (docs/modules/ENERGY.md): meter tree and balance, EnPIs and
// baselines, the quarter-hour peak forecast, CO₂, tariffs. Every command
// answers "module switched off" for an organization without the module.

var energyCmd = &cobra.Command{
	Use:   "energy",
	Short: "Energy (ISO 50001): meters, balance, EnPI and baselines, peak forecast, CO₂, tariffs",
}

var (
	enFrom, enTo, enFile, enExport, enOut string
	enSite, enYear, enID, enMeter, enLim  int
)

func energyQuery(extra map[string]string) string {
	v := url.Values{}
	if enFrom != "" {
		v.Set("from", enFrom)
	}
	if enTo != "" {
		v.Set("to", enTo)
	}
	if enSite > 0 {
		v.Set("site_id", strconv.Itoa(enSite))
	}
	for k, x := range extra {
		if x != "" {
			v.Set(k, x)
		}
	}
	if len(v) == 0 {
		return ""
	}
	return "?" + v.Encode()
}

func energyGetJSON(path string) []byte {
	raw, err := GetClient().RawGet(path)
	if err != nil {
		PrintError("%v", err)
	}
	return raw
}

func printJSONOr(raw []byte, human func()) {
	if flagJSON || human == nil {
		fmt.Println(prettyJSON(raw))
		return
	}
	human()
}

func energySave(path string, id int, raw json.RawMessage) []byte {
	client := GetClient()
	if id > 0 {
		var out json.RawMessage
		if err := client.Put(fmt.Sprintf("%s/%d", path, id), raw, &out); err != nil {
			PrintError("%v", err)
		}
		return out
	}
	out, err := client.RawPost(path, raw)
	if err != nil {
		PrintError("%v", err)
	}
	return out
}

var energyMetersCmd = &cobra.Command{
	Use:   "meters",
	Short: "List the meter tree's meters",
	Run: func(cmd *cobra.Command, args []string) {
		raw := energyGetJSON("/api/energy/meters")
		printJSONOr(raw, func() {
			var ms []struct {
				ID         int
				Name       string
				Kind       string
				Carrier    string
				Mode       string
				ParentID   *int   `json:"parent_id"`
				TagID      *int   `json:"tag_id"`
				CostCenter string `json:"cost_center"`
			}
			_ = json.Unmarshal(raw, &ms)
			for _, m := range ms {
				parent, tag := "-", "-"
				if m.ParentID != nil {
					parent = strconv.Itoa(*m.ParentID)
				}
				if m.TagID != nil {
					tag = strconv.Itoa(*m.TagID)
				}
				fmt.Printf("%-5d %-30s %-8s %-15s %-8s parent %-5s tag %-6s %s\n", m.ID, m.Name, m.Kind, m.Carrier, m.Mode, parent, tag, m.CostCenter)
			}
		})
	},
}

var energyMeterSaveCmd = &cobra.Command{
	Use:   "meter-save",
	Short: "Create a meter from a JSON file (-f; --id N replaces meter N)",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := readJSONFile(enFile)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(energySave("/api/energy/meters", enID, raw)))
	},
}

// knownFor says beside a total how much of its period is known, when that is
// less than what the reports take as whole (EnoughCoverage).
func knownFor(coverage *float64) string {
	if coverage == nil || *coverage >= 0.95 {
		return ""
	}
	return fmt.Sprintf("  (data for %.1f %% of the period)", *coverage*100)
}

type balanceNode struct {
	Meter struct {
		Name    string
		Carrier string
	}
	Amount struct {
		Quantity float64
		Cost     float64
		ByBand   map[string]float64 `json:"by_band"`
		Coverage *float64
	}
	Children  []balanceNode
	Unmetered *struct {
		Quantity float64
		Coverage *float64
	}
	UnmeteredPct *float64 `json:"unmetered_pct"`
}

var energyBalanceCmd = &cobra.Command{
	Use:   "balance",
	Short: "The meter tree's balance over a period (--from/--to days, to excluded; this month by default)",
	Run: func(cmd *cobra.Command, args []string) {
		raw := energyGetJSON("/api/energy/balance" + energyQuery(nil))
		printJSONOr(raw, func() {
			var b struct {
				Period struct{ From, To string }
				Bands  []string
				Roots  []balanceNode
			}
			_ = json.Unmarshal(raw, &b)
			fmt.Printf("Balance %s → %s\n", b.Period.From, b.Period.To)
			var walk func(n balanceNode, depth int)
			walk = func(n balanceNode, depth int) {
				var bands []string
				for _, k := range b.Bands {
					bands = append(bands, fmt.Sprintf("%s %.2f", k, n.Amount.ByBand[k]))
				}
				fmt.Printf("%s%-*s %12.2f  € %10.2f  %s%s\n", strings.Repeat("  ", depth), 34-2*depth, n.Meter.Name,
					n.Amount.Quantity, n.Amount.Cost, strings.Join(bands, "  "), knownFor(n.Amount.Coverage))
				for _, c := range n.Children {
					walk(c, depth+1)
				}
				if n.Unmetered != nil {
					pct := ""
					if n.UnmeteredPct != nil {
						pct = fmt.Sprintf("(%.1f %%)", *n.UnmeteredPct)
					}
					fmt.Printf("%s%-*s %12.2f  %s%s\n", strings.Repeat("  ", depth+1), 32-2*depth, "non misurato", n.Unmetered.Quantity, pct,
						knownFor(n.Unmetered.Coverage))
				}
			}
			for _, r := range b.Roots {
				walk(r, 0)
			}
		})
	},
}

var energyEnPICmd = &cobra.Command{
	Use:   "enpi [id]",
	Short: "List the EnPIs, or one EnPI over a period with its baseline",
	Args:  cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		if len(args) == 0 {
			fmt.Println(prettyJSON(energyGetJSON("/api/energy/enpis")))
			return
		}
		raw := energyGetJSON("/api/energy/enpis/" + args[0] + "/series" + energyQuery(nil))
		printJSONOr(raw, func() {
			var r struct {
				EnPI struct {
					Name, Unit string
				}
				EnergyUnit     string `json:"energy_unit"`
				Energy         float64
				Value          *float64
				BaselineValue  *float64 `json:"baseline_value"`
				ImprovementPct *float64 `json:"improvement_pct"`
				Coverage       *float64
			}
			_ = json.Unmarshal(raw, &r)
			fmt.Printf("%s: energy %.2f %s", r.EnPI.Name, r.Energy, r.EnergyUnit)
			if r.Value != nil {
				fmt.Printf(", EnPI %.4f %s", *r.Value, r.EnPI.Unit)
			}
			if r.BaselineValue != nil {
				fmt.Printf(", baseline %.4f", *r.BaselineValue)
			}
			if r.ImprovementPct != nil {
				fmt.Printf(", improvement %.1f %%", *r.ImprovementPct)
			}
			fmt.Println(knownFor(r.Coverage))
		})
	},
}

var energyBaselinesCmd = &cobra.Command{
	Use:   "baselines",
	Short: "List the baselines with their model (R², CV(RMSE)) and whether it is accepted",
	Run: func(cmd *cobra.Command, args []string) {
		raw := energyGetJSON("/api/energy/baselines")
		printJSONOr(raw, func() {
			var bs []struct {
				ID       int
				Name     string
				Accepted bool
				Reason   string
				Model    *struct {
					R2     float64 `json:"r2"`
					CVRMSE float64 `json:"cv_rmse"`
					N      int     `json:"n"`
				}
			}
			_ = json.Unmarshal(raw, &bs)
			for _, b := range bs {
				m := "no model"
				if b.Model != nil {
					m = fmt.Sprintf("R² %.3f, CV(RMSE) %.1f %%, %d days", b.Model.R2, b.Model.CVRMSE*100, b.Model.N)
				}
				fmt.Printf("%-4d %-30s %-40s accepted %v %s\n", b.ID, b.Name, m, b.Accepted, b.Reason)
			}
		})
	},
}

var energyCusumCmd = &cobra.Command{
	Use:   "cusum <baseline-id>",
	Short: "A baseline's reporting period: expected, measured, savings and the CUSUM",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw := energyGetJSON("/api/energy/baselines/" + args[0] + "/cusum" + energyQuery(nil))
		printJSONOr(raw, func() {
			var c struct {
				Unit       string
				Actual     float64
				Expected   float64
				Savings    float64
				SavingsPct *float64 `json:"savings_pct"`
				Points     []struct{ Day string }
			}
			_ = json.Unmarshal(raw, &c)
			pct := "—"
			if c.SavingsPct != nil {
				pct = fmt.Sprintf("%.2f %%", *c.SavingsPct)
			}
			fmt.Printf("Days %d  expected %.2f %s  measured %.2f  savings %.2f (%s)\n", len(c.Points), c.Expected, c.Unit, c.Actual, c.Savings, pct)
		})
	},
}

var energyForecastCmd = &cobra.Command{
	Use:   "forecast",
	Short: "The current quarter hour of the meters the peak alarm watches: power, forecast, threshold",
	Run: func(cmd *cobra.Command, args []string) {
		raw := energyGetJSON("/api/energy/peaks/forecast")
		printJSONOr(raw, func() {
			var fs []struct {
				Meter       string
				ThresholdKW float64 `json:"threshold_kw"`
				Over        bool    `json:"over_threshold"`
				Forecast    struct {
					Start      string
					CurrentKW  float64 `json:"current_kw"`
					AverageKW  float64 `json:"average_kw"`
					ForecastKW float64 `json:"forecast_kw"`
				}
			}
			_ = json.Unmarshal(raw, &fs)
			for _, f := range fs {
				flag := ""
				if f.Over {
					flag = "  OVER THRESHOLD"
				}
				fmt.Printf("%-28s now %8.1f kW  average so far %8.1f  forecast %8.1f  threshold %8.1f%s\n",
					f.Meter, f.Forecast.CurrentKW, f.Forecast.AverageKW, f.Forecast.ForecastKW, f.ThresholdKW, flag)
			}
		})
	},
}

var energyPeaksCmd = &cobra.Command{
	Use:   "peaks",
	Short: "The highest recorded quarter hours of a period (--meter, --limit)",
	Run: func(cmd *cobra.Command, args []string) {
		extra := map[string]string{}
		if enMeter > 0 {
			extra["meter_id"] = strconv.Itoa(enMeter)
		}
		if enLim > 0 {
			extra["limit"] = strconv.Itoa(enLim)
		}
		fmt.Println(prettyJSON(energyGetJSON("/api/energy/peaks" + energyQuery(extra))))
	},
}

var energyCO2Cmd = &cobra.Command{
	Use:   "co2",
	Short: "Scope 1 and 2 of a year (--year) or period; --export csv|xlsx -o file for the sustainability report",
	Run: func(cmd *cobra.Command, args []string) {
		extra := map[string]string{}
		if enYear > 0 {
			extra["year"] = strconv.Itoa(enYear)
		}
		if enExport != "" {
			extra["format"] = enExport
			raw := energyGetJSON("/api/energy/co2/export" + energyQuery(extra))
			if enOut == "" {
				_, _ = os.Stdout.Write(raw)
				return
			}
			if err := os.WriteFile(enOut, raw, 0o600); err != nil {
				PrintError("%v", err)
			}
			fmt.Printf("written %s (%d bytes)\n", enOut, len(raw))
			return
		}
		raw := energyGetJSON("/api/energy/co2" + energyQuery(extra))
		printJSONOr(raw, func() {
			var inv struct {
				Scope1         float64 `json:"scope1_t"`
				Scope2Location float64 `json:"scope2_location_t"`
				Scope2Market   float64 `json:"scope2_market_t"`
				TEP            float64 `json:"tep"`
				Rows           []struct {
					Site, Carrier, Unit string
					Scope               int
					Quantity            float64
					Coverage            *float64
				}
				Coverage *float64
			}
			_ = json.Unmarshal(raw, &inv)
			for _, r := range inv.Rows {
				fmt.Printf("%-20s %-15s scope %d  %12.2f %s%s\n", r.Site, r.Carrier, r.Scope, r.Quantity, r.Unit, knownFor(r.Coverage))
			}
			fmt.Printf("Scope 1 %.3f t CO2  Scope 2 %.3f t (location) %.3f t (market)  TEP %.3f%s\n",
				inv.Scope1, inv.Scope2Location, inv.Scope2Market, inv.TEP, knownFor(inv.Coverage))
		})
	},
}

var energyTariffsCmd = &cobra.Command{
	Use:   "tariffs",
	Short: "List the tariffs (prices by band, validity)",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println(prettyJSON(energyGetJSON("/api/energy/tariffs")))
	},
}

var energyTariffSaveCmd = &cobra.Command{
	Use:   "tariff-save",
	Short: "Create a tariff from a JSON file (-f; --id N replaces tariff N)",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := readJSONFile(enFile)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(energySave("/api/energy/tariffs", enID, raw)))
	},
}

var energyFactorsCmd = &cobra.Command{
	Use:   "factors",
	Short: "List the conversion and emission factors (the platform's and the organization's own)",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println(prettyJSON(energyGetJSON("/api/energy/factors")))
	},
}

var energyBackfillCmd = &cobra.Command{
	Use:   "backfill",
	Short: "Compute the energy days again (--from, --to, both included)",
	Run: func(cmd *cobra.Command, args []string) {
		if enFrom == "" {
			PrintError("--from is required (YYYY-MM-DD)")
		}
		raw, err := GetClient().RawPost("/api/energy/backfill", map[string]string{"from": enFrom, "to": enTo})
		if err != nil {
			PrintError("%v", err)
		}
		printJSONOr(raw, func() {
			var r struct {
				Days, Rows, Meters int
				Seconds            float64
			}
			_ = json.Unmarshal(raw, &r)
			fmt.Printf("Computed %d days of %d meters: %d rows in %.1f s\n", r.Days, r.Meters, r.Rows, r.Seconds)
		})
	},
}

func init() {
	for _, c := range []*cobra.Command{energyBalanceCmd, energyEnPICmd, energyCusumCmd, energyPeaksCmd, energyCO2Cmd, energyBackfillCmd} {
		c.Flags().StringVar(&enFrom, "from", "", "first day (YYYY-MM-DD)")
		c.Flags().StringVar(&enTo, "to", "", "day after the last (YYYY-MM-DD; for backfill: the last day)")
	}
	energyBalanceCmd.Flags().IntVar(&enSite, "site", 0, "one site only")
	for _, c := range []*cobra.Command{energyMeterSaveCmd, energyTariffSaveCmd} {
		c.Flags().StringVarP(&enFile, "file", "f", "", "JSON file (- for standard input)")
		c.Flags().IntVar(&enID, "id", 0, "replace this one")
	}
	energyPeaksCmd.Flags().IntVar(&enMeter, "meter", 0, "one meter only")
	energyPeaksCmd.Flags().IntVar(&enLim, "limit", 50, "how many")
	energyCO2Cmd.Flags().IntVar(&enYear, "year", 0, "a calendar year")
	energyCO2Cmd.Flags().StringVar(&enExport, "export", "", "csv or xlsx")
	energyCO2Cmd.Flags().StringVarP(&enOut, "output", "o", "", "file to write")
	energyCmd.AddCommand(energyMetersCmd, energyMeterSaveCmd, energyBalanceCmd, energyEnPICmd, energyBaselinesCmd, energyCusumCmd,
		energyForecastCmd, energyPeaksCmd, energyCO2Cmd, energyTariffsCmd, energyTariffSaveCmd, energyFactorsCmd, energyBackfillCmd)
	rootCmd.AddCommand(energyCmd)
}

// ---- MCP -------------------------------------------------------------------------

func energyTools() []mcpTool {
	period := func() map[string]interface{} {
		return map[string]interface{}{
			"from": propStr("First day, YYYY-MM-DD (default: the first of this month)"),
			"to":   propStr("Day after the last, YYYY-MM-DD (excluded)"),
		}
	}
	with := func(m map[string]interface{}, more map[string]interface{}) map[string]interface{} {
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	return []mcpTool{
		{
			Name: "list_meters",
			Description: "The energy meter tree (module energy): each meter's kind (general, sub, virtual = a calculated tag), carrier " +
				"(electricity, natural_gas, water, heat, compressed_air, steam), the tag it reads (counter: its growth; power: its integral), " +
				"parent, cost center, contracted power and peak threshold.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "save_meter",
			Description: "Create (no meter_id) or replace an energy meter: {name, site_id, area_id, parent_id, kind general|sub|virtual, " +
				"carrier, tag_id, mode counter|power, multiplier (tag unit → carrier unit, e.g. 0.001 for Wh), power_tag_id, cost_center, " +
				"contracted_kw, peak_threshold_kw, enabled}. A sub-meter has the parent's carrier and site; a virtual meter reads a calculated tag.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"meter_id": propInt("Meter to replace (omit to create)"),
				"meter":    propAny("The meter (see the description)"),
			}, []string{"meter"}),
		},
		{
			Name: "get_energy_balance",
			Description: "The meter tree over a period: each meter's quantity, energy, cost and split by tariff band (F1/F2/F3), the " +
				"unmetered share (parent minus children) of each meter with sub-meters, totals by carrier and by cost center " +
				"(each share once), primary energy, TEP and CO₂ of the carriers that count. coverage (0-1) is the share of the period " +
				"that is known: below 0.95 say so beside the total, the rest was not measured.",
			InputSchema: jsonSchema(with(period(), map[string]interface{}{"site_id": propInt("One site only")})),
		},
		{
			Name:        "list_enpis",
			Description: "The energy performance indicators (EnPI): meters, normalizing variable (pieces, m², degree-days…), unit, baseline.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "get_enpi",
			Description: "An EnPI day by day over a period (energy, variable, value) with the period's value and, with a baseline, the " +
				"expected energy, the baseline EnPI and the improvement in %.",
			InputSchema: jsonSchemaRequired(with(period(), map[string]interface{}{"enpi_id": propInt("EnPI ID")}), []string{"enpi_id"}),
		},
		{
			Name: "list_energy_baselines",
			Description: "Energy baselines (ISO 50006): meters, variables, baseline period, the regression model (intercept, " +
				"coefficients, R², CV(RMSE)) and whether it meets the organization's acceptance thresholds.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "save_energy_baseline",
			Description: "Create (no baseline_id) or replace a baseline and fit its model: {name, meter_ids, variable_ids (degree-days, " +
				"production…: energy variables), train_from, train_to (excluded), report_from}. The answer has the model and the verdict.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"baseline_id": propInt("Baseline to replace (omit to create)"),
				"baseline":    propAny("The baseline (see the description)"),
			}, []string{"baseline"}),
		},
		{
			Name: "get_baseline_cusum",
			Description: "A baseline's reporting period day by day: measured, expected by the model, deviation, CUSUM, and the " +
				"savings (expected − measured) in units and %. A CUSUM going down is a saving.",
			InputSchema: jsonSchemaRequired(with(period(), map[string]interface{}{"baseline_id": propInt("Baseline ID")}), []string{"baseline_id"}),
		},
		{
			Name: "get_peak_forecast",
			Description: "The current quarter hour of each meter the peak demand alarm watches: power now, average so far, the " +
				"quarter's forecast average if the load stays as now, the threshold, and the open alarm if any.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "list_energy_peaks",
			Description: "Recorded quarter-hour average powers of a period, highest first, with threshold and whether it was exceeded.",
			InputSchema: jsonSchema(with(period(), map[string]interface{}{"meter_id": propInt("One meter only"), "limit": propInt("How many (default 100)")})),
		},
		{
			Name: "get_co2_inventory",
			Description: "Scope 1 and 2 CO₂ (location- and market-based), energy, primary energy and TEP of a year or period, by " +
				"site and carrier, with the source of each factor. For CSRD/ESRS E1 the API also exports it as CSV or XLSX.",
			InputSchema: jsonSchema(with(period(), map[string]interface{}{"year": propInt("A calendar year (instead of from/to)")})),
		},
		{
			Name:        "list_energy_tariffs",
			Description: "Energy tariffs: carrier, band calendar (it-arera-f123 or calendar:<id>), prices per band, fixed part per unit, validity.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "save_energy_tariff",
			Description: "Create (no tariff_id) or replace a tariff: {name, carrier, site_id (optional), calendar, valid_from, valid_to " +
				"(YYYY-MM-DD, included), prices {F1: 0.21, F2: 0.18, F3: 0.15} per native unit, fixed_per_unit}. Costs change when the days " +
				"are computed again (backfill_energy).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"tariff_id": propInt("Tariff to replace (omit to create)"),
				"tariff":    propAny("The tariff (see the description)"),
			}, []string{"tariff"}),
		},
		{
			Name: "backfill_energy",
			Description: "Compute the energy days again from the history (meters, bands, costs, CO₂, variables) from `from` to `to`, " +
				"both included: after adding meters or tariffs, or importing history.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"from": propStr("First day, YYYY-MM-DD"),
				"to":   propStr("Last day, YYYY-MM-DD (default: from)"),
			}, []string{"from"}),
		},
	}
}

func energyToolQuery(args map[string]interface{}, keys ...string) string {
	v := url.Values{}
	for _, k := range keys {
		if s := strArg(args, k); s != "" && s != "0" {
			v.Set(k, s)
		}
	}
	if len(v) == 0 {
		return ""
	}
	return "?" + v.Encode()
}

func (s *mcpServer) energyTool(name string, args map[string]interface{}) (string, bool, error) {
	save := func(path, idKey, objKey string) (string, bool, error) {
		obj := args[objKey]
		if obj == nil {
			return "", true, fmt.Errorf("%s is required", objKey)
		}
		if id := intArg(args, idKey); id > 0 {
			out, err := s.toolPut(fmt.Sprintf("%s/%d", path, id), obj)
			return out, true, err
		}
		out, err := s.toolPost(path, obj)
		return out, true, err
	}
	switch name {
	case "list_meters":
		out, err := s.toolGet("/api/energy/meters")
		return out, true, err
	case "save_meter":
		return save("/api/energy/meters", "meter_id", "meter")
	case "get_energy_balance":
		out, err := s.toolGet("/api/energy/balance" + energyToolQuery(args, "from", "to", "site_id"))
		return out, true, err
	case "list_enpis":
		out, err := s.toolGet("/api/energy/enpis")
		return out, true, err
	case "get_enpi":
		id := intArg(args, "enpi_id")
		if id <= 0 {
			return "", true, fmt.Errorf("enpi_id is required")
		}
		out, err := s.toolGet(fmt.Sprintf("/api/energy/enpis/%d/series", id) + energyToolQuery(args, "from", "to"))
		return out, true, err
	case "list_energy_baselines":
		out, err := s.toolGet("/api/energy/baselines")
		return out, true, err
	case "save_energy_baseline":
		return save("/api/energy/baselines", "baseline_id", "baseline")
	case "get_baseline_cusum":
		id := intArg(args, "baseline_id")
		if id <= 0 {
			return "", true, fmt.Errorf("baseline_id is required")
		}
		out, err := s.toolGet(fmt.Sprintf("/api/energy/baselines/%d/cusum", id) + energyToolQuery(args, "from", "to"))
		return out, true, err
	case "get_peak_forecast":
		out, err := s.toolGet("/api/energy/peaks/forecast")
		return out, true, err
	case "list_energy_peaks":
		out, err := s.toolGet("/api/energy/peaks" + energyToolQuery(args, "from", "to", "meter_id", "limit"))
		return out, true, err
	case "get_co2_inventory":
		out, err := s.toolGet("/api/energy/co2" + energyToolQuery(args, "from", "to", "year"))
		return out, true, err
	case "list_energy_tariffs":
		out, err := s.toolGet("/api/energy/tariffs")
		return out, true, err
	case "save_energy_tariff":
		return save("/api/energy/tariffs", "tariff_id", "tariff")
	case "backfill_energy":
		from := strArg(args, "from")
		if from == "" {
			return "", true, fmt.Errorf("from is required")
		}
		out, err := s.toolPost("/api/energy/backfill", map[string]string{"from": from, "to": strArg(args, "to")})
		return out, true, err
	}
	return "", false, nil
}
