package cmd

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// The telecontrol drivers' commands (IEC 104, DNP3) and the Utility pack:
// remote sites, water districts, PV plants, SunSpec devices.

var gatewaysTelecontrolCmd = &cobra.Command{
	Use:     "telecontrol",
	Aliases: []string{"iec104", "dnp3"},
	Short:   "IEC 104 and DNP3 gateways: interrogate the station, its points, import tags",
}

var (
	tcWait     bool
	tcQuery    string
	tcAll      bool
	tcPoints   []string
	tcCodes    []string
	tcNoHist   bool
	utilFrom   string
	utilTo     string
	utilByDay  bool
	utilTZ     string
	utilDays   int
	utilNight  string
	utilBody   string
	ssBase     int
	ssModels   []int
	ssPoints   []string
	ssPrefix   string
	pumpPower  int
	pumpFlow   int
	pumpAlias  string
	pumpMinQ   float64
	pumpAreaID int
)

var gatewaysTelecontrolDiscoverCmd = &cobra.Command{
	Use:   "interrogate <gateway-id>",
	Short: "Ask the driver for the station's image: a general interrogation (IEC 104) or an integrity poll (DNP3)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		if _, err := GetClient().RawPost("/api/gateways/"+args[0]+"/telecontrol/discover", map[string]interface{}{}); err != nil {
			PrintError("%v", err)
		}
		if !tcWait {
			PrintSuccess("Interrogation requested: openedge gateways telecontrol points %s", args[0])
			return
		}
		waitTelecontrol(args[0])
	},
}

// waitTelecontrol waits for the discovery status in the link to be done.
func waitTelecontrol(gw string) {
	for i := 0; i < 120; i++ {
		raw, err := GetClient().RawGet("/api/gateways/" + gw + "/telecontrol/points")
		if err == nil && (strings.Contains(string(raw), `"discovery_status":"done"`) || strings.Contains(string(raw), `"discovery_status":"error"`)) {
			fmt.Println(prettyJSON(raw))
			return
		}
		sleepSeconds(2)
	}
	PrintError("the interrogation did not finish")
}

var gatewaysTelecontrolPointsCmd = &cobra.Command{
	Use:   "points <gateway-id>",
	Short: "The link to the station and the points it reported: address, type, value, quality flags, cause, source time",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		path := "/api/gateways/" + args[0] + "/telecontrol/points"
		if tcQuery != "" {
			path += "?q=" + url.QueryEscape(tcQuery)
		}
		raw, err := GetClient().RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var gatewaysTelecontrolImportCmd = &cobra.Command{
	Use:   "import <gateway-id>",
	Short: "Make tags: --all, --point 1/1001[=name] (as reported) or --code 1/5001:sc[=name]",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := telecontrolImportBody(tcAll, tcPoints, tcCodes, !tcNoHist)
		if err != nil {
			PrintError("%v", err)
		}
		raw, err := GetClient().RawPost("/api/gateways/"+args[0]+"/telecontrol/import", body)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

func telecontrolImportBody(all bool, points, codes []string, historize bool) (map[string]interface{}, error) {
	if !all && len(points) == 0 && len(codes) == 0 {
		return nil, fmt.Errorf("give --all, --point or --code")
	}
	body := map[string]interface{}{"historize": historize, "all": all}
	var list []map[string]interface{}
	for _, p := range points {
		addr, name, _ := strings.Cut(p, "=")
		list = append(list, map[string]interface{}{"address": strings.TrimSpace(addr), "name": name})
	}
	for _, c := range codes {
		code, name, _ := strings.Cut(c, "=")
		list = append(list, map[string]interface{}{"code": strings.TrimSpace(code), "name": name})
	}
	if len(list) > 0 {
		body["points"] = list
	}
	return body, nil
}

// ---- openedge utility ----------------------------------------------------------

var utilityCmd = &cobra.Command{
	Use:   "utility",
	Short: "Utility pack: remote sites, water districts (balance, night flow), PV plants, SunSpec devices",
}

func getJSON(path string) {
	raw, err := GetClient().RawGet(path)
	if err != nil {
		PrintError("%v", err)
	}
	fmt.Println(prettyJSON(raw))
}

func postJSON(path string, body interface{}) {
	raw, err := GetClient().RawPost(path, body)
	if err != nil {
		PrintError("%v", err)
	}
	fmt.Println(prettyJSON(raw))
}

func periodQuery() string {
	q := url.Values{}
	if utilFrom != "" {
		q.Set("from", utilFrom)
	}
	if utilTo != "" {
		q.Set("to", utilTo)
	}
	if utilByDay {
		q.Set("by", "day")
	}
	if utilTZ != "" {
		q.Set("tz", utilTZ)
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

func jsonBody(s string) map[string]interface{} {
	var m map[string]interface{}
	if err := decodeJSONString(s, &m); err != nil {
		PrintError("--json: %v", err)
	}
	return m
}

var utilitySitesCmd = &cobra.Command{
	Use:   "sites",
	Short: "Remote sites: communication status, last contact, data quality, delay of source times, store-and-forward backlog",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/utility/sites") },
}

var utilityWaterCmd = &cobra.Command{Use: "water", Short: "Water districts: balance, minimum night flow, pump efficiency"}

var utilityDistrictsCmd = &cobra.Command{
	Use:   "districts",
	Short: "List the water districts",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/utility/water/districts") },
}

var utilityDistrictCreateCmd = &cobra.Command{
	Use:   "district-create",
	Short: `Create a district: --json '{"name":"Nord","inputs":[12],"outputs":[13],"mnf_threshold_m3h":5}'`,
	Run: func(cmd *cobra.Command, args []string) {
		postJSON("/api/utility/water/districts", jsonBody(utilBody))
	},
}

var utilityBalanceCmd = &cobra.Command{
	Use:   "balance <district-id>",
	Short: "A district's water balance (inputs − outputs) over --from/--to (the last 24 h by default)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		getJSON("/api/utility/water/districts/" + args[0] + "/balance" + periodQuery())
	},
}

var utilityMNFCmd = &cobra.Command{
	Use:   "mnf <district-id>",
	Short: "A district's minimum night flow, night by night",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		getJSON("/api/utility/water/districts/" + args[0] + "/mnf?days=" + strconv.Itoa(utilDays))
	},
}

var utilityEvaluateCmd = &cobra.Command{
	Use:   "evaluate <district-id>",
	Short: "Compute a night now (--night 2026-06-01, today by default) and raise or clear the leak alarm",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		postJSON("/api/utility/water/districts/"+args[0]+"/mnf/evaluate", map[string]interface{}{"night": utilNight})
	},
}

var utilityPumpCmd = &cobra.Command{
	Use:   "pump-efficiency",
	Short: "A calculated tag of a pump's specific energy, kWh/m³: --power <tag> --flow <tag> --alias name",
	Run: func(cmd *cobra.Command, args []string) {
		postJSON("/api/utility/water/pump-efficiency", map[string]interface{}{"power_tag_id": pumpPower,
			"flow_tag_id": pumpFlow, "alias": pumpAlias, "min_flow_m3h": pumpMinQ, "area_id": pumpAreaID})
	},
}

var utilityPVCmd = &cobra.Command{Use: "pv", Short: "Photovoltaic plants: performance ratio, yields, availability"}

var utilityPlantsCmd = &cobra.Command{
	Use:   "plants",
	Short: "List the PV plants",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/utility/pv/plants") },
}

var utilityPlantCreateCmd = &cobra.Command{
	Use:   "plant-create",
	Short: `Create a plant: --json '{"name":"Tetto","peak_power_kwp":99.4,"energy_tag_id":21,"energy_unit":"Wh","irradiance_tag_id":30}'`,
	Run: func(cmd *cobra.Command, args []string) {
		postJSON("/api/utility/pv/plants", jsonBody(utilBody))
	},
}

var utilityPerformanceCmd = &cobra.Command{
	Use:   "performance <plant-id>",
	Short: "A plant's performance (IEC 61724): PR, specific yield, availability over --from/--to (--by-day)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		getJSON("/api/utility/pv/plants/" + args[0] + "/performance" + periodQuery())
	},
}

var utilitySunSpecCmd = &cobra.Command{Use: "sunspec", Short: "SunSpec devices on a Modbus gateway: discover the models, import tags"}

var utilitySunSpecDiscoverCmd = &cobra.Command{
	Use:   "discover <gateway-id>",
	Short: "Walk the SunSpec model chain (at 40000, 0 or 50000; --base to choose)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body := map[string]interface{}{}
		if ssBase >= 0 {
			body["base"] = ssBase
		}
		postJSON("/api/gateways/"+args[0]+"/sunspec/discover", body)
	},
}

var utilitySunSpecModelsCmd = &cobra.Command{
	Use:   "models <gateway-id>",
	Short: "The models found, with their points decoded and scaled",
	Args:  cobra.ExactArgs(1),
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/gateways/" + args[0] + "/sunspec") },
}

var utilitySunSpecImportCmd = &cobra.Command{
	Use:   "import <gateway-id>",
	Short: "Make Modbus tags: --model 103 (its monitoring points) or --point 103/W[=name]",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := sunspecImportBody(ssModels, ssPoints, ssPrefix)
		if err != nil {
			PrintError("%v", err)
		}
		postJSON("/api/gateways/"+args[0]+"/sunspec/import", body)
	},
}

func sunspecImportBody(models []int, points []string, prefix string) (map[string]interface{}, error) {
	if len(models) == 0 && len(points) == 0 {
		return nil, fmt.Errorf("give --model or --point")
	}
	body := map[string]interface{}{"prefix": prefix}
	if len(models) > 0 {
		body["models"] = models
	}
	var list []map[string]interface{}
	for _, p := range points {
		mp, name, _ := strings.Cut(p, "=")
		m, pt, ok := strings.Cut(mp, "/")
		id, err := strconv.Atoi(strings.TrimSpace(m))
		if !ok || err != nil || strings.TrimSpace(pt) == "" {
			return nil, fmt.Errorf("point %q: model/point, e.g. 103/W", p)
		}
		list = append(list, map[string]interface{}{"model": id, "point": strings.TrimSpace(pt), "name": name})
	}
	if len(list) > 0 {
		body["points"] = list
	}
	return body, nil
}

func init() {
	gatewaysTelecontrolDiscoverCmd.Flags().BoolVar(&tcWait, "wait", false, "Wait for the interrogation to finish")
	gatewaysTelecontrolPointsCmd.Flags().StringVar(&tcQuery, "q", "", "Only points whose address or type contains this")
	gatewaysTelecontrolImportCmd.Flags().BoolVar(&tcAll, "all", false, "Every point the station reported")
	gatewaysTelecontrolImportCmd.Flags().StringSliceVar(&tcPoints, "point", nil, "A reported address[=name] (repeatable)")
	gatewaysTelecontrolImportCmd.Flags().StringSliceVar(&tcCodes, "code", nil, "Any code[=name], e.g. 1/5001:sc or 10/0:pulse (repeatable)")
	gatewaysTelecontrolImportCmd.Flags().BoolVar(&tcNoHist, "no-historize", false, "Do not record the values")
	gatewaysTelecontrolCmd.AddCommand(gatewaysTelecontrolDiscoverCmd, gatewaysTelecontrolPointsCmd, gatewaysTelecontrolImportCmd)
	gatewaysCmd.AddCommand(gatewaysTelecontrolCmd)

	for _, c := range []*cobra.Command{utilityBalanceCmd, utilityPerformanceCmd} {
		c.Flags().StringVar(&utilFrom, "from", "", "Start, RFC 3339")
		c.Flags().StringVar(&utilTo, "to", "", "End, RFC 3339")
	}
	utilityPerformanceCmd.Flags().BoolVar(&utilByDay, "by-day", false, "Also day by day")
	utilityPerformanceCmd.Flags().StringVar(&utilTZ, "tz", "", "Zone of the days (UTC by default)")
	utilityMNFCmd.Flags().IntVar(&utilDays, "days", 30, "Nights listed")
	utilityEvaluateCmd.Flags().StringVar(&utilNight, "night", "", "The night's date (today by default)")
	utilityDistrictCreateCmd.Flags().StringVar(&utilBody, "json", "", "The district (JSON)")
	utilityPlantCreateCmd.Flags().StringVar(&utilBody, "json", "", "The plant (JSON)")
	utilityPumpCmd.Flags().IntVar(&pumpPower, "power", 0, "The pump's power tag (kW)")
	utilityPumpCmd.Flags().IntVar(&pumpFlow, "flow", 0, "The pump's flow tag (m³/h)")
	utilityPumpCmd.Flags().StringVar(&pumpAlias, "alias", "", "The new tag's name")
	utilityPumpCmd.Flags().Float64Var(&pumpMinQ, "min-flow", 0.1, "Below this flow the pump is idle (0)")
	utilityPumpCmd.Flags().IntVar(&pumpAreaID, "area", 0, "Area of the new tag (the flow tag's by default)")
	utilitySunSpecDiscoverCmd.Flags().IntVar(&ssBase, "base", -1, "The chain's base register")
	utilitySunSpecImportCmd.Flags().IntSliceVar(&ssModels, "model", nil, "A model id (repeatable)")
	utilitySunSpecImportCmd.Flags().StringSliceVar(&ssPoints, "point", nil, "model/point[=name] (repeatable)")
	utilitySunSpecImportCmd.Flags().StringVar(&ssPrefix, "prefix", "", "Tag name prefix (sunspec)")

	utilityWaterCmd.AddCommand(utilityDistrictsCmd, utilityDistrictCreateCmd, utilityBalanceCmd, utilityMNFCmd,
		utilityEvaluateCmd, utilityPumpCmd)
	utilityPVCmd.AddCommand(utilityPlantsCmd, utilityPlantCreateCmd, utilityPerformanceCmd)
	utilitySunSpecCmd.AddCommand(utilitySunSpecDiscoverCmd, utilitySunSpecModelsCmd, utilitySunSpecImportCmd)
	utilityCmd.AddCommand(utilitySitesCmd, utilityWaterCmd, utilityPVCmd, utilitySunSpecCmd)
	rootCmd.AddCommand(utilityCmd)
}
