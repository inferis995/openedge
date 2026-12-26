package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// The exchange with the ERP (docs/modules/MES.md "Scambio con l'ERP"): what
// was sent and refused, what could not be taken, the connection test.

var (
	mesConnector               int
	mesERPStatus, mesERPNumber string
)

func erpQuery() url.Values {
	q := url.Values{}
	if mesConnector > 0 {
		q.Set("connector_id", strconv.Itoa(mesConnector))
	}
	return q
}

var mesERPMessagesCmd = &cobra.Command{
	Use:   "messages",
	Short: "The messages to the ERP: by default those refused or without an answer",
	Args:  cobra.NoArgs,
	Example: `  openedge mes erp messages
  openedge mes erp messages --status all --order 12`,
	RunE: func(cmd *cobra.Command, args []string) error {
		q := erpQuery()
		if mesERPStatus != "" {
			q.Set("status", mesERPStatus)
		}
		if mesOrder > 0 {
			q.Set("order_id", strconv.Itoa(mesOrder))
		}
		raw, err := GetClient().RawGet("/api/erp/messages?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID         int64   `json:"id"`
			Connector  string  `json:"connector"`
			Order      string  `json:"order_code"`
			Operation  string  `json:"operation"`
			Kind       string  `json:"kind"`
			Status     string  `json:"status"`
			Good       float64 `json:"good"`
			Scrap      float64 `json:"scrap"`
			Attempts   int     `json:"attempts"`
			ExternalID string  `json:"external_id"`
			Error      string  `json:"error"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "ID\tCONNECTOR\tORDER\tOPERATION\tKIND\tGOOD\tSCRAP\tSTATUS\tTRIES\tERP ID\tERROR")
		for _, m := range list {
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%g\t%g\t%s\t%d\t%s\t%s\n", m.ID, m.Connector, m.Order, m.Operation, m.Kind, m.Good, m.Scrap,
				m.Status, m.Attempts, m.ExternalID, m.Error)
		}
		return w.Flush()
	},
}

func mesERPPostCmd(use, short, format string, body func() map[string]interface{}) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		b := map[string]interface{}{}
		if body != nil {
			b = body()
		}
		raw, err := GetClient().RawPost(fmt.Sprintf(format, url.PathEscape(args[0])), b)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	}}
}

func init() {
	mesERPMessagesCmd.Flags().StringVar(&mesERPStatus, "status", "", "open (default), all, refused, unknown, queued, sending, sent or handled")
	mesERPMessagesCmd.Flags().IntVar(&mesOrder, "order", 0, "only this order (id)")
	refused := mesGetCmd("import-errors", "The ERP's orders that could not be taken, and why", "/api/erp/import-errors", erpQuery)
	for _, c := range []*cobra.Command{mesERPMessagesCmd, refused} {
		c.Flags().IntVar(&mesConnector, "connector", 0, "only this connector (id)")
	}
	settle := mesERPPostCmd("settle <message-id>", "A message was settled in the ERP by hand: it counts as told and is not sent again", "/api/erp/messages/%s/settle",
		func() map[string]interface{} {
			return map[string]interface{}{"external_id": mesERPNumber, "note": mesNotes}
		})
	settle.Flags().StringVar(&mesERPNumber, "erp-id", "", "the ERP's number of the confirmation: a later correction can then take it back")
	settle.Flags().StringVar(&mesNotes, "note", "", "what was done")
	mesERPCmd.AddCommand(mesERPMessagesCmd, refused, settle,
		mesERPPostCmd("test <connector-id>", "Try a connector: login and first orders, nothing imported, nothing booked", "/api/erp/connectors/%s/test", nil),
		mesERPPostCmd("resend <message-id>", "Send one message again, now (one without an answer: check first that the ERP does not have it)", "/api/erp/messages/%s/resend", nil),
		mesDeleteCmd("dismiss <import-error-id>", "Forget an order that could not be taken; it comes back if the ERP sends it again", "/api/erp/import-errors/", "dismissed"))
}

// ---- MCP ------------------------------------------------------------------

func mesERPTools() []mcpTool {
	connector := propInt("Only this connector (list_erp_connectors)")
	return []mcpTool{
		{Name: "list_erp_connectors", Description: "The ERP connectors: kind, schedule, last run and its error, problems (messages refused or without an answer, orders not taken).",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "test_erp_connector", Description: "Try an ERP connector: the login, the first orders as the mapping reads them. Nothing is imported or booked.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"connector_id": propInt("The connector")}, []string{"connector_id"})},
		{Name: "run_erp_connector", Description: "Run an ERP connector now: import the orders, send the confirmations due (administrators).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"connector_id": propInt("The connector")}, []string{"connector_id"})},
		{Name: "list_erp_messages", Description: "The messages to the ERP (partial and final confirmations, corrections, reversals) with quantities, status, the ERP's " +
			"error and its id. Default: open ones. refused is sent again by itself at the next run; unknown never is, someone must check the ERP.",
			InputSchema: jsonSchema(map[string]interface{}{"connector_id": connector, "order_id": propInt("Only this order"),
				"status": propStr("open, all, refused, unknown, queued, sending, sent or handled"), "limit": propInt("At most (default 50)"),
				"before": propInt("Ids below this one: the next page")})},
		{Name: "send_erp_message", Description: "Send one refused or unknown message to the ERP again, now (administrators). For an unknown one ask the person first: " +
			"it may be in the ERP already, and would be booked twice.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"message_id": propInt("The message (list_erp_messages)")}, []string{"message_id"})},
		{Name: "settle_erp_message", Description: "Record that a message was settled in the ERP by hand (administrators): it counts as told and is never sent. Only when the person says so.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"message_id": propInt("The message"), "external_id": propStr("The ERP's number of it"),
				"note": propStr("What was done")}, []string{"message_id"})},
		{Name: "list_erp_import_errors", Description: "The orders the ERP sent that could not be taken, with the reason and how many times. They go when the ERP sends them right.",
			InputSchema: jsonSchema(map[string]interface{}{"connector_id": connector})},
	}
}

func (s *mcpServer) mesERPTool(name string, args map[string]interface{}) (string, bool, error) {
	do := func(out string, err error) (string, bool, error) { return out, true, err }
	switch name {
	case "list_erp_connectors":
		return do(s.toolGet("/api/erp/connectors"))
	case "test_erp_connector", "run_erp_connector":
		id, err := needID(args, "connector_id")
		if err != nil {
			return do("", err)
		}
		verb := map[string]string{"test_erp_connector": "test", "run_erp_connector": "run"}[name]
		return do(s.toolPost(fmt.Sprintf("/api/erp/connectors/%d/%s", id, verb), map[string]interface{}{}))
	case "list_erp_messages", "list_erp_import_errors":
		q := url.Values{}
		for _, k := range []string{"connector_id", "order_id", "before", "limit"} {
			if id := intArg(args, k); id > 0 {
				q.Set(k, strconv.Itoa(id))
			}
		}
		if name == "list_erp_import_errors" {
			return do(s.toolGet("/api/erp/import-errors?" + q.Encode()))
		}
		if q.Get("limit") == "" {
			q.Set("limit", "50")
		}
		if v := strArg(args, "status"); v != "" {
			q.Set("status", v)
		}
		return do(s.toolGet("/api/erp/messages?" + q.Encode()))
	case "send_erp_message", "settle_erp_message":
		id, err := needID(args, "message_id")
		if err != nil {
			return do("", err)
		}
		if name == "send_erp_message" {
			return do(s.toolPost(fmt.Sprintf("/api/erp/messages/%d/resend", id), map[string]interface{}{}))
		}
		return do(s.toolPost(fmt.Sprintf("/api/erp/messages/%d/settle", id), pick(args, "external_id", "note")))
	}
	return "", false, nil
}
