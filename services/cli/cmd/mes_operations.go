package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// The routing of an order executed step by step (docs/modules/MES.md "Routing"):
// openedge mes ops list|start|pause|resume|complete|reopen|qty.

var mesOpsCmd = &cobra.Command{Use: "ops", Short: "The operations of an order's routing, executed step by step"}

var mesOpsListCmd = &cobra.Command{
	Use:   "list <order-id>",
	Short: "An order's operations: sequence, machine, state, quantities, OEE",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/production-orders/" + args[0] + "/operations")
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID       int64   `json:"id"`
			Seq      int     `json:"seq"`
			Name     string  `json:"name"`
			WC       string  `json:"work_center"`
			Machine  string  `json:"asset_name"`
			Status   string  `json:"status"`
			Quantity float64 `json:"quantity"`
			Good     float64 `json:"good_qty"`
			Scrap    float64 `json:"scrap_qty"`
			OEE      struct {
				Availability float64  `json:"availability"`
				OEE          *float64 `json:"oee"`
			} `json:"oee"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tSEQ\tOPERATION\tWORK CENTER\tMACHINE\tSTATUS\tGOOD/QTY\tSCRAP\tAVAIL.\tOEE"+ColorReset)
		for _, o := range list {
			oee := "-"
			if o.OEE.OEE != nil {
				oee = fmt.Sprintf("%.0f%%", *o.OEE.OEE)
			}
			_, _ = fmt.Fprintf(w, "%d\t%04d\t%s\t%s\t%s\t%s\t%g/%g\t%g\t%.0f%%\t%s\n", o.ID, o.Seq, o.Name, o.WC, o.Machine, o.Status,
				o.Good, o.Quantity, o.Scrap, o.OEE.Availability, oee)
		}
		return w.Flush()
	},
}

func mesOpActionCmd(action, short string) *cobra.Command {
	c := &cobra.Command{
		Use:   action + " <order-id> <operation-id>",
		Short: short,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var out struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			}
			if err := GetClient().Post("/api/production-orders/"+args[0]+"/operations/"+args[1]+"/actions",
				map[string]interface{}{"action": action, "reason": mesReason}, &out); err != nil {
				return err
			}
			PrintSuccess("operation %s: %s", out.Name, out.Status)
			return nil
		},
	}
	c.Flags().StringVar(&mesReason, "reason", "", "a note on the change")
	return c
}

var mesOpsQtyCmd = &cobra.Command{
	Use:   "qty <order-id> <operation-id>",
	Short: "Record good and scrap pieces of an operation by hand (negative to correct)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var out interface{}
		if err := GetClient().Post("/api/production-orders/"+args[0]+"/operations/"+args[1]+"/quantities",
			quantityBody(), &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

func init() {
	mesOpsQtyCmd.Flags().Float64Var(&mesGood, "good", 0, "good pieces")
	mesOpsQtyCmd.Flags().Float64Var(&mesScrap, "scrap", 0, "scrap pieces")
	mesOpsQtyCmd.Flags().StringVar(&mesReason, "reason", "", "why")
	mesOpsQtyCmd.Flags().StringVar(&mesClientID, "client-id", "", clientIDHelp)
	mesOpsCmd.AddCommand(mesOpsListCmd, mesOpsQtyCmd,
		mesOpActionCmd("start", "Start a ready operation (the first one starts the order)"),
		mesOpActionCmd("pause", "Pause a running operation"),
		mesOpActionCmd("resume", "Resume a paused operation"),
		mesOpActionCmd("complete", "Complete an operation (the next ones become ready; the last completes the order)"))
	mesCmd.AddCommand(mesOpsCmd)
}

// mesOperationTools are the MCP tools of the routing.
func mesOperationTools() []mcpTool {
	return []mcpTool{
		{Name: "list_order_operations", Description: "The operations of a production order's routing, executed step by step: sequence, " +
			"work center and machine, setup and run time standards, state (pending, ready, running, paused, completed), quantity, " +
			"good and scrap pieces, and each one's OEE and stops over the time it ran.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"order_id": propInt("The order")}, []string{"order_id"})},
		{Name: "set_operation_status", Description: "Move an operation of an order's routing: start (a ready one; the first starts the order), " +
			"pause, resume, complete (the next stage becomes ready; the last operation completes the order), reopen (a completed one, production managers). One operation is active per machine.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"order_id": propInt("The order"), "operation_id": propInt("The operation"),
				"action": propStr("start, pause, resume, complete or reopen"), "reason": propStr("A note")}, []string{"order_id", "operation_id", "action"})},
		{Name: "add_operation_quantity", Description: "Record good and scrap pieces of an operation by hand (negative values correct a mistake); " +
			"the order's quantities follow its operations. Give client_id: if no answer comes, call again with the same one and the pieces are recorded once.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"order_id": propInt("The order"), "operation_id": propInt("The operation"),
				"good": propAny("Good pieces"), "scrap": propAny("Scrap pieces"),
				"rework": propAny("Of the good pieces already counted, those worked again"), "defect_id": propInt("Why the scrap was scrapped (list_scrap_reasons)"),
				"reason": propStr("Why"), "client_id": propStr("A unique name for this entry")},
				[]string{"order_id", "operation_id"})},
	}
}

func (s *mcpServer) mesOperationTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_order_operations", "set_operation_status", "add_operation_quantity":
	default:
		return "", false, nil
	}
	id, err := needID(args, "order_id")
	if err != nil {
		return "", true, err
	}
	if name == "list_order_operations" {
		out, gerr := s.toolGet(fmt.Sprintf("/api/production-orders/%d/operations", id))
		return out, true, gerr
	}
	op, err := needID(args, "operation_id")
	if err != nil {
		return "", true, err
	}
	var out string
	if name == "set_operation_status" {
		out, err = s.toolPost(fmt.Sprintf("/api/production-orders/%d/operations/%d/actions", id, op), pick(args, "action", "reason"))
	} else {
		out, err = s.toolPost(fmt.Sprintf("/api/production-orders/%d/operations/%d/quantities", id, op), pick(args, "good", "scrap", "rework", "defect_id", "reason", "client_id"))
	}
	return out, true, err
}
