package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The machines as the planning sees them, and their counters: what an
// operation the plan moves to a machine counts with
// (docs/modules/SCHEDULING.md).

type schedMachineCounters struct {
	GoodTagID  *int    `json:"good_tag_id"`
	TotalTagID *int    `json:"total_tag_id"`
	ScrapTagID *int    `json:"scrap_tag_id"`
	CounterMax float64 `json:"counter_max"`
}

// schedMachineSettings are a machine's, all of them: the API replaces them together.
type schedMachineSettings struct {
	Calendar      string               `json:"calendar"`
	ShiftIDs      []int                `json:"shift_ids"`
	EfficiencyPct float64              `json:"efficiency_pct"`
	WorkCenter    string               `json:"work_center"`
	Active        bool                 `json:"active"`
	Counters      schedMachineCounters `json:"counters"`
}

type schedMachineRow struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	schedMachineSettings
}

func schedMachines(c *api.Client) ([]schedMachineRow, error) {
	raw, err := c.RawGet("/api/scheduling/resources")
	if err != nil {
		return nil, err
	}
	var list []schedMachineRow
	err = json.Unmarshal(raw, &list)
	return list, err
}

// setMachineCounters changes the counters given of a machine (a tag 0: none)
// and leaves the rest as it is.
func setMachineCounters(c *api.Client, asset int, tags map[string]int, counterMax *float64) (*schedMachineCounters, error) {
	list, err := schedMachines(c)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID != asset {
			continue
		}
		m := list[i].schedMachineSettings
		for field, tag := range tags {
			var id *int
			if tag > 0 {
				id = &tag
			}
			switch field {
			case "good_tag_id":
				m.Counters.GoodTagID = id
			case "total_tag_id":
				m.Counters.TotalTagID = id
			case "scrap_tag_id":
				m.Counters.ScrapTagID = id
			}
		}
		if counterMax != nil {
			m.Counters.CounterMax = *counterMax
		}
		var out interface{}
		return &m.Counters, c.Put(fmt.Sprintf("/api/scheduling/resources/%d", asset), m, &out)
	}
	return nil, fmt.Errorf("no machine %d", asset)
}

var schedMachinesCmd = &cobra.Command{
	Use:   "machines",
	Short: "The machines: calendar, work center, counters",
	RunE: func(cmd *cobra.Command, args []string) error {
		if flagJSON {
			raw, err := GetClient().RawGet("/api/scheduling/resources")
			if err != nil {
				return err
			}
			fmt.Println(prettyJSON(raw))
			return nil
		}
		list, err := schedMachines(GetClient())
		if err != nil {
			return err
		}
		tag := func(id *int) string {
			if id == nil {
				return "-"
			}
			return strconv.Itoa(*id)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tMACHINE\tCALENDAR\tWORK CENTER\tGOOD TAG\tTOTAL TAG\tSCRAP TAG"+ColorReset)
		for i := range list {
			m := &list[i]
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", m.ID, m.Name, m.Calendar, m.WorkCenter,
				tag(m.Counters.GoodTagID), tag(m.Counters.TotalTagID), tag(m.Counters.ScrapTagID))
		}
		return w.Flush()
	},
}

var (
	schedGoodTag, schedTotalTag, schedScrapTag int
	schedCounterMax                            float64
)

var schedCountersCmd = &cobra.Command{
	Use:   "counters <machine-id>",
	Short: "Give a machine its counters: an operation the plan moves there counts with them",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		asset, err := strconv.Atoi(args[0])
		if err != nil {
			return fmt.Errorf("machine id: %q is not a number", args[0])
		}
		tags := map[string]int{}
		for flag, f := range map[string]struct {
			field string
			tag   int
		}{"good-tag": {"good_tag_id", schedGoodTag}, "total-tag": {"total_tag_id", schedTotalTag}, "scrap-tag": {"scrap_tag_id", schedScrapTag}} {
			if cmd.Flags().Changed(flag) {
				tags[f.field] = f.tag
			}
		}
		var counterMax *float64
		if cmd.Flags().Changed("counter-max") {
			counterMax = &schedCounterMax
		}
		if len(tags) == 0 && counterMax == nil {
			return fmt.Errorf("nothing to change: give at least one counter")
		}
		out, err := setMachineCounters(GetClient(), asset, tags, counterMax)
		if err != nil {
			return err
		}
		return printJSON(out)
	},
}

func init() {
	f := schedCountersCmd.Flags()
	f.IntVar(&schedGoodTag, "good-tag", 0, "good pieces counter tag (0: none)")
	f.IntVar(&schedTotalTag, "total-tag", 0, "piece counter tag (0: none)")
	f.IntVar(&schedScrapTag, "scrap-tag", 0, "scrap counter tag (0: none)")
	f.Float64Var(&schedCounterMax, "counter-max", 0, "where the counters roll over (65535 for a 16-bit register; 0: they do not)")
	schedCmd.AddCommand(schedMachinesCmd, schedCountersCmd)
}

// ---- MCP ------------------------------------------------------------------

func schedulingMachineTools() []mcpTool {
	return []mcpTool{
		{Name: "list_schedule_machines", Description: "The machines as the planning sees them: calendar, shifts, efficiency, work center, active, " +
			"and their counters (the tags an operation moved there counts with).",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "set_machine_counters", Description: "Give a machine its counters: an operation the plan moves there, or one without counters of its " +
			"own, counts with them (without any, its pieces are entered by hand). Only what is given changes; the operations still waiting follow at once.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"asset_id": propInt("The machine"),
				"good_tag_id": propInt("Good pieces counter tag (0: none)"), "total_tag_id": propInt("Piece counter tag (0: none)"),
				"scrap_tag_id": propInt("Scrap counter tag (0: none)"),
				"counter_max":  propAny("Where the counters roll over (65535 for a 16-bit register; 0: they do not)")}, []string{"asset_id"})},
	}
}

func (s *mcpServer) schedulingMachineTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_schedule_machines":
		out, err := s.toolGet("/api/scheduling/resources")
		return out, true, err
	case "set_machine_counters":
		asset, err := needID(args, "asset_id")
		if err != nil {
			return "", true, err
		}
		tags := map[string]int{}
		for field := range pick(args, "good_tag_id", "total_tag_id", "scrap_tag_id") {
			tags[field] = intArg(args, field)
		}
		var counterMax *float64
		if v, ok := args["counter_max"].(float64); ok {
			counterMax = &v
		}
		if len(tags) == 0 && counterMax == nil {
			return "", true, fmt.Errorf("nothing to change: give at least one counter")
		}
		counters, err := setMachineCounters(s.client, asset, tags, counterMax)
		if err != nil {
			return "", true, err
		}
		b, _ := json.MarshalIndent(counters, "", "  ")
		return string(b), true, nil
	}
	return "", false, nil
}
