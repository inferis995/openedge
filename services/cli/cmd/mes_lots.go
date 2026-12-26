package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The lots of the traceability (docs/modules/MES.md "Tracciabilità"):
// openedge mes lots list|consume|produce|set.

var (
	lotQuery, lotKind, lotItem, lotUOM, lotStatus, lotSeen, lotSupplier string
	lotNotes, lotMade, lotExpiry, lotOverride                           string
	lotOrder, lotLimit                                                  int
	lotQty, lotReceived                                                 float64
	lotCreate, lotByID                                                  bool
)

const lotIDHelp = "the lot is named by its id, not by its code"

// lotNamed is the id of the lot a command names.
func lotNamed(arg string) (string, error) { return idNamed(arg, lotByID, "lot", lotByCode) }

// idNamed is the id of the thing a command names: by its code, which may well
// be a number, or with --id by its id.
func idNamed(arg string, byID bool, what string, byCode func(*api.Client, string) (string, error)) (string, error) {
	if !byID {
		return byCode(GetClient(), arg)
	}
	if n, err := strconv.ParseInt(arg, 10, 64); err != nil || n <= 0 {
		return "", fmt.Errorf("--id: %q is not a %s's id", arg, what)
	}
	return arg, nil
}

// lotByCode is the id of the lot with a code.
func lotByCode(c *api.Client, code string) (string, error) {
	var list []struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	if err := c.Get("/api/traceability/lots?code="+url.QueryEscape(code), &list); err != nil {
		return "", err
	}
	for _, l := range list {
		if l.Code == code {
			return strconv.FormatInt(l.ID, 10), nil
		}
	}
	return "", fmt.Errorf("no lot with code %q", code)
}

var mesLotsCmd = &cobra.Command{Use: "lots", Short: "The lots: list, consume, produce, correct"}

var mesLotsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the lots, newest first",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/traceability/lots?" + lotsQuery(lotQuery, lotKind, lotLimit).Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID       int64   `json:"id"`
			Code     string  `json:"code"`
			Item     string  `json:"item"`
			Kind     string  `json:"kind"`
			Status   string  `json:"status"`
			Quantity float64 `json:"quantity"`
			UOM      string  `json:"uom"`
			Expiry   *string `json:"expiry_date"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tCODE\tITEM\tKIND\tSTATUS\tQUANTITY\tEXPIRES"+ColorReset)
		for _, l := range list {
			qty, expiry := "?", "-" // 0: nobody knows how much there is
			if l.Quantity != 0 {
				qty = strings.TrimSpace(fmt.Sprintf("%g %s", l.Quantity, l.UOM))
			}
			if l.Expiry != nil {
				expiry = *l.Expiry
			}
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", l.ID, l.Code, l.Item, l.Kind, l.Status, qty, expiry)
		}
		return w.Flush()
	},
}

func lotsQuery(text, kind string, limit int) url.Values {
	q := url.Values{}
	if text != "" {
		q.Set("q", text)
	}
	if kind != "" {
		q.Set("kind", kind)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return q
}

// lotMovementFields are those of a movement (POST /api/traceability/links).
var lotMovementFields = []string{"kind", "order_id", "lot_code", "quantity", "uom", "item", "lot_kind", "create_lot", "lot_quantity", "override"}

// lotFields are those a change of a lot may give (PUT /api/traceability/lots/:id).
var lotFields = []string{"status", "item", "kind", "quantity", "uom", "supplier", "notes", "production_date", "expiry_date", "custom"}

func mesLotMoveCmd(use, kind, short string) *cobra.Command {
	c := &cobra.Command{
		Use: use + " <lot-code>", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if lotOrder <= 0 {
				return fmt.Errorf("--order is required")
			}
			body := map[string]interface{}{"kind": kind, "order_id": lotOrder, "lot_code": args[0], "quantity": lotQty, "uom": lotUOM,
				"item": lotItem, "lot_kind": lotKind, "create_lot": lotCreate, "lot_quantity": lotReceived, "override": lotOverride}
			raw, err := GetClient().RawPost("/api/traceability/links", body)
			if err != nil {
				return err
			}
			fmt.Println(prettyJSON(raw))
			return nil
		},
	}
	f := c.Flags()
	f.IntVar(&lotOrder, "order", 0, "the order (id, required)")
	f.Float64Var(&lotQty, "qty", 0, "how much")
	f.StringVar(&lotUOM, "uom", "", "unit of measure")
	f.StringVar(&lotItem, "item", "", "item code of a lot made now")
	f.StringVar(&lotKind, "kind", "", "kind of a lot made now: raw, intermediate or finished")
	return c
}

var mesLotsSetCmd = &cobra.Command{
	Use:   "set <lot-code>",
	Short: "Correct a lot: only the fields given change",
	Long: "Correct a lot: only the fields given change. The quantity is what was received or produced in all: what was consumed\n" +
		"is taken off by itself, and 0 means that nobody knows. Taking a lot out of quarantine is quality's.",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{}
		for flag, f := range map[string]struct {
			field string
			value interface{}
		}{"status": {"status", lotStatus}, "item": {"item", lotItem}, "kind": {"kind", lotKind}, "qty": {"quantity", lotQty}, "uom": {"uom", lotUOM},
			"supplier": {"supplier", lotSupplier}, "notes": {"notes", lotNotes}, "made": {"production_date", lotMade}, "expiry": {"expiry_date", lotExpiry}} {
			if cmd.Flags().Changed(flag) {
				body[f.field] = f.value
			}
		}
		if len(body) == 0 {
			return fmt.Errorf("nothing to change: give at least one field")
		}
		if lotSeen != "" {
			body["seen_status"] = lotSeen
		}
		id, err := lotNamed(args[0])
		if err != nil {
			return err
		}
		var out interface{}
		if err := GetClient().Put("/api/traceability/lots/"+id, body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

func init() {
	f := mesLotsListCmd.Flags()
	f.StringVarP(&lotQuery, "query", "q", "", "a text in the code, the item, the supplier")
	f.StringVar(&lotKind, "kind", "", "raw, intermediate or finished")
	f.IntVar(&lotLimit, "limit", 50, "at most this many lots")

	consume := mesLotMoveCmd("consume", "consumed", "Record that an order consumed a lot")
	consume.Flags().BoolVar(&lotCreate, "create", false, "the lot was never received here: make it")
	consume.Flags().Float64Var(&lotReceived, "received", 0, "with --create, how much was received in all (0: nobody knows)")
	consume.Flags().StringVar(&lotOverride, "override", "", "why quality lets a refused lot be consumed (held, expired, used up)")
	produce := mesLotMoveCmd("produce", "produced", "Record that an order produced a lot (made if it is new)")

	f = mesLotsSetCmd.Flags()
	f.StringVar(&lotStatus, "status", "", "available, quarantine, released, blocked, consumed, scrapped or returned")
	f.StringVar(&lotSeen, "seen-status", "", "the state you saw: refused if somebody moved the lot meanwhile")
	f.StringVar(&lotItem, "item", "", "item code")
	f.StringVar(&lotKind, "kind", "", "raw, intermediate or finished")
	f.Float64Var(&lotQty, "qty", 0, "quantity received or produced in all")
	f.StringVar(&lotUOM, "uom", "", "unit of measure")
	f.StringVar(&lotSupplier, "supplier", "", "supplier")
	f.StringVar(&lotNotes, "notes", "", "notes")
	f.StringVar(&lotMade, "made", "", `production date, YYYY-MM-DD ("" clears it)`)
	f.StringVar(&lotExpiry, "expiry", "", `expiry date, YYYY-MM-DD ("" clears it)`)

	f.BoolVar(&lotByID, "id", false, lotIDHelp)
	mesTraceCmd.Flags().BoolVar(&lotByID, "id", false, lotIDHelp)

	mesLotsCmd.AddCommand(mesLotsListCmd, consume, produce, mesLotsSetCmd)
	mesCmd.AddCommand(mesLotsCmd)
}

// ---- MCP ------------------------------------------------------------------

func mesLotTools() []mcpTool {
	return []mcpTool{
		{Name: "list_lots", Description: "The lots (module traceability), newest first: code, item, kind (raw, intermediate, finished), state " +
			"(available, quarantine, released, blocked, consumed, scrapped, returned), quantity received or produced in all (0: unknown), " +
			"production and expiry dates, custom values.",
			InputSchema: jsonSchema(map[string]interface{}{"q": propStr("A text in the code, the item, the supplier"),
				"kind": propStr("raw, intermediate or finished"), "limit": propInt("At most this many (default 200)")})},
		{Name: "record_lot_movement", Description: "Record that an order consumed or produced a lot. A produced lot with a new code is made. " +
			"A consumed one must be usable, or the call is refused with a code: lot_not_found (check the code with the person before create_lot), " +
			"lot_not_available (held or used up), lot_expired, lot_quantity (less is left). Only quality consumes it all the same, with override.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"kind": propStr("consumed or produced"), "order_id": propInt("The order"),
				"lot_code": propStr("The lot's code"), "quantity": propAny("How much"), "uom": propStr("Unit of measure"),
				"item": propStr("Item code of a lot made now"), "lot_kind": propStr("Kind of a lot made now: raw, intermediate or finished"),
				"create_lot":   propBool("The consumed lot was never received here: make it"),
				"lot_quantity": propAny("With create_lot, how much was received in all, if known"),
				"override":     propStr("Why quality lets a refused lot be consumed: the person's own words")},
				[]string{"kind", "order_id", "lot_code"})},
		{Name: "update_lot", Description: "Correct a lot: only the fields given change. quantity is what was received or produced in all (what was " +
			"consumed is taken off by itself; 0: unknown). Taking a lot out of quarantine, blocked, scrapped or returned, or changing what a held " +
			"lot is, is quality's (403); a lot held by an open non-conformity leaves with its disposition (409).",
			InputSchema: jsonSchema(map[string]interface{}{"lot": propStr("The lot's code"), "lot_id": propInt("Or its id (list_lots)"),
				"status": propStr("available, quarantine, released, blocked, consumed, scrapped or returned"),
				"item":   propStr("Item code"), "kind": propStr("raw, intermediate or finished"), "quantity": propAny("Quantity received or produced in all"),
				"uom": propStr("Unit of measure"), "supplier": propStr("Supplier"), "notes": propStr("Notes"),
				"production_date": propStr("YYYY-MM-DD (\"\" clears it)"), "expiry_date": propStr("YYYY-MM-DD (\"\" clears it)"),
				"custom":      propAny("Custom values to change, key → value"),
				"seen_status": propStr("The state you read: refused (lot_moved) if somebody moved the lot meanwhile")})},
	}
}

func (s *mcpServer) mesLotTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_lots":
		out, err := s.toolGet("/api/traceability/lots?" + lotsQuery(strArg(args, "q"), strArg(args, "kind"), intArg(args, "limit")).Encode())
		return out, true, err
	case "record_lot_movement":
		if _, err := needID(args, "order_id"); err != nil {
			return "", true, err
		}
		out, err := s.toolPost("/api/traceability/links", pick(args, lotMovementFields...))
		return out, true, err
	case "update_lot":
		body := pick(args, lotFields...)
		if len(body) == 0 {
			return "", true, fmt.Errorf("nothing to change: give at least one field")
		}
		if seen := strArg(args, "seen_status"); seen != "" {
			body["seen_status"] = seen
		}
		id, err := s.lotArg(args)
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPut("/api/traceability/lots/"+id, body)
		return out, true, err
	}
	return "", false, nil
}

// lotArg is the id of the lot a tool names: lot (its code) or lot_id.
func (s *mcpServer) lotArg(args map[string]interface{}) (string, error) {
	return s.namedArg(args, "lot", lotByCode)
}

// namedArg is the id of the thing a tool names: key is its code, key_id its
// id.
func (s *mcpServer) namedArg(args map[string]interface{}, key string, byCode func(*api.Client, string) (string, error)) (string, error) {
	if id := intArg(args, key+"_id"); id > 0 {
		return strconv.Itoa(id), nil
	}
	code := codeArg(args, key)
	if code == "" {
		return "", fmt.Errorf("%[1]s (its code) or %[1]s_id is required", key)
	}
	return byCode(s.client, code)
}

// codeArg is a code, which an agent may well give as a number.
func codeArg(args map[string]interface{}, key string) string {
	if n, number := args[key].(float64); number {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return strings.TrimSpace(strArg(args, key))
}
