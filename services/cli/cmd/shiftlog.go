package cmd

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// The shift logbook (module shift_log, docs/modules/SHIFT_LOG.md) and the
// sequence of events (module soe, docs/modules/SOE.md).
//
// MCP reads the logbook and writes a note or a correction (marked as written
// by the agent, via=mcp); it never writes a handover nor acknowledges one:
// taking over a shift is the incoming operator's act, and the server refuses
// an acknowledgement that does not come from a person's own session. The
// sequence of events is read-only for MCP.

var (
	slFrom, slTo, slCategory, slQuery, slText, slOut, slFormat, slComment, slKind string
	slSite, slLimit                                                               int
	slPending                                                                     bool
	slLinks, slItems                                                              []string
	soeFrom, soeTo, soeTags                                                       string
	soeSite, soeWindow                                                            int
	soeNoAlarms, soeFlagged, soeOff                                               bool
)

func slListQuery() string {
	return qlQuery("from", slFrom, "to", slTo, "site_id", strconv.Itoa(slSite), "category", slCategory, "q", slQuery,
		"pending", strconv.FormatBool(slPending), "limit", strconv.Itoa(slLimit), "kind", slKind)
}

// parseLinks reads "type:id" links (tag:12, alarm:345, equipment:3, work_order:9, nc:4).
func parseLinks(in []string) ([]map[string]interface{}, error) {
	out := []map[string]interface{}{}
	for _, l := range in {
		typ, id, ok := strings.Cut(l, ":")
		n, err := strconv.ParseInt(id, 10, 64)
		if !ok || err != nil || n <= 0 {
			return nil, fmt.Errorf("link %q: type:id (tag, alarm, equipment, work_order, nc)", l)
		}
		out = append(out, map[string]interface{}{"type": typ, "id": n})
	}
	return out, nil
}

func slEntryBody(kind string) (map[string]interface{}, error) {
	links, err := parseLinks(slLinks)
	if err != nil {
		return nil, err
	}
	body := map[string]interface{}{"kind": kind, "text": slText, "links": links}
	if slCategory != "" {
		body["category"] = slCategory
	}
	if slSite > 0 {
		body["site_id"] = slSite
	}
	return body, nil
}

var shiftLogCmd = &cobra.Command{
	Use:   "shift-log",
	Short: "Shift logbook: entries, corrections, shift handover (append-only, hash chain)",
}

var shiftLogListCmd = &cobra.Command{
	Use:   "list",
	Short: "Entries, newest first (last 24 hours unless --from); --pending: handovers not acknowledged",
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/shift-log/entries" + slListQuery()) },
}

var shiftLogShowCmd = &cobra.Command{
	Use:   "show <entry-id>",
	Short: "An entry with its corrections and, for a handover, its acknowledgement",
	Args:  cobra.ExactArgs(1),
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/shift-log/entries/" + args[0]) },
}

var shiftLogAddCmd = &cobra.Command{
	Use:     "add",
	Short:   "Write an entry (categories: manutenzione, allarme, evento, consegna, sicurezza, nota)",
	Example: `  openedge shift-log add --category manutenzione --site 1 --text "Sostituito filtro P2" --link tag:12 --link work_order:4`,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := slEntryBody("note")
		if err != nil {
			return err
		}
		return seqPost("/api/shift-log/entries", body)
	},
}

var shiftLogCorrectCmd = &cobra.Command{
	Use:   "correct <entry-id>",
	Short: "Correct an entry: a new entry linked to it (entries are never changed)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ref, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return err
		}
		body, err := slEntryBody("correction")
		if err != nil {
			return err
		}
		body["ref_id"] = ref
		return seqPost("/api/shift-log/entries", body)
	},
}

var shiftLogHandoverCmd = &cobra.Command{
	Use:     "handover",
	Short:   "Write the shift handover note, with the open items carried over (--item, repeatable)",
	Example: `  openedge shift-log handover --site 1 --text "Turno regolare" --item "Verificare pressione P3" --item "Ordine 42 in attesa materiale"`,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := slEntryBody("handover")
		if err != nil {
			return err
		}
		body["open_items"] = slItems
		return seqPost("/api/shift-log/entries", body)
	},
}

var shiftLogAckCmd = &cobra.Command{
	Use:   "ack <handover-entry-id>",
	Short: "Acknowledge a handover as the incoming operator (not its author; never from an agent)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return seqPost("/api/shift-log/entries/"+args[0]+"/ack", map[string]interface{}{"comment": slComment})
	},
}

var shiftLogCurrentCmd = &cobra.Command{
	Use:   "current",
	Short: "The shift running now, the handovers waiting for acknowledgement, the last handover",
	RunE: func(cmd *cobra.Command, args []string) error {
		return seqGet("/api/shift-log/current" + qlQuery("site_id", strconv.Itoa(slSite)))
	},
}

var shiftLogVerifyCmd = &cobra.Command{
	Use:   "verify",
	Short: "Recompute every entry's hash and link (administrators)",
	RunE:  func(cmd *cobra.Command, args []string) error { return seqGet("/api/shift-log/verify") },
}

var shiftLogExportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export the filtered entries, oldest first: --format csv|pdf -o file",
	RunE: func(cmd *cobra.Command, args []string) error {
		if slFormat != "csv" && slFormat != "pdf" {
			return fmt.Errorf("--format is csv or pdf")
		}
		path := "/api/shift-log/export.csv"
		if slFormat == "pdf" {
			path = "/api/shift-log/export.pdf"
		}
		writeOrPrint(rawGet(path+slListQuery()), slOut)
		return nil
	},
}

func soeQuery() string {
	return qlQuery("from", soeFrom, "to", soeTo, "site_id", strconv.Itoa(soeSite), "tag_ids", soeTags,
		"window_ms", strconv.Itoa(soeWindow), "alarms", map[bool]string{true: "false", false: ""}[soeNoAlarms])
}

var soeCmd = &cobra.Command{
	Use:   "soe",
	Short: "Sequence of events: state changes of the soe tags and alarms, ordered on the device's time",
}

var soeEventsCmd = &cobra.Command{
	Use:     "events",
	Short:   "The sequence in a window (last hour unless --from/--to, RFC 3339), first-out of each burst",
	Example: `  openedge soe events --from 2026-12-12T09:00:00Z --to 2026-12-12T09:05:00Z --window-ms 500`,
	RunE:    func(cmd *cobra.Command, args []string) error { return seqGet("/api/soe/events" + soeQuery()) },
}

var soeExportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export the sequence: --format csv|pdf -o file",
	RunE: func(cmd *cobra.Command, args []string) error {
		if slFormat != "csv" && slFormat != "pdf" {
			return fmt.Errorf("--format is csv or pdf")
		}
		path := "/api/soe/export.csv"
		if slFormat == "pdf" {
			path = "/api/soe/export.pdf"
		}
		writeOrPrint(rawGet(path+soeQuery()), slOut)
		return nil
	},
}

var soeTagsCmd = &cobra.Command{
	Use:   "tags",
	Short: "Tags with their soe flag and whether their protocol forwards the device's time (--flagged: only soe)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return seqGet("/api/soe/tags" + qlQuery("flagged", strconv.FormatBool(soeFlagged)))
	},
}

var soeFlagCmd = &cobra.Command{
	Use:   "flag <tag-id>",
	Short: "Flag a tag as SOE-relevant (--off to unflag; administrators)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var out map[string]interface{}
		if err := GetClient().Put("/api/soe/tags/"+args[0], map[string]interface{}{"soe": !soeOff}, &out); err != nil {
			return err
		}
		fmt.Printf("tag %s: soe=%v\n", args[0], out["soe"])
		return nil
	},
}

func init() {
	lf := shiftLogListCmd.Flags()
	for _, c := range []*cobra.Command{shiftLogListCmd, shiftLogExportCmd} {
		f := c.Flags()
		f.StringVar(&slFrom, "from", "", "from (RFC 3339 or YYYY-MM-DD)")
		f.StringVar(&slTo, "to", "", "to (RFC 3339 or YYYY-MM-DD, the whole day)")
		f.IntVar(&slSite, "site", 0, "only this site")
		f.StringVar(&slCategory, "category", "", "only this category")
		f.StringVar(&slKind, "kind", "", "note, auto, handover, correction or ack")
		f.StringVar(&slQuery, "q", "", "search the text and the open items")
		f.IntVar(&slLimit, "limit", 0, "at most this many")
	}
	lf.BoolVar(&slPending, "pending", false, "only the handovers not acknowledged yet")
	for _, c := range []*cobra.Command{shiftLogAddCmd, shiftLogCorrectCmd, shiftLogHandoverCmd} {
		f := c.Flags()
		f.StringVar(&slText, "text", "", "the entry's text")
		f.StringVar(&slCategory, "category", "", "category")
		f.IntVar(&slSite, "site", 0, "the site")
		f.StringArrayVar(&slLinks, "link", nil, "type:id (tag, alarm, equipment, work_order, nc); repeatable")
	}
	shiftLogHandoverCmd.Flags().StringArrayVar(&slItems, "item", nil, "an open item carried over; repeatable")
	shiftLogAckCmd.Flags().StringVar(&slComment, "comment", "", "a comment")
	shiftLogCurrentCmd.Flags().IntVar(&slSite, "site", 0, "the site")
	for _, c := range []*cobra.Command{shiftLogExportCmd, soeExportCmd} {
		c.Flags().StringVar(&slFormat, "format", "csv", "csv or pdf")
		c.Flags().StringVarP(&slOut, "out", "o", "", "file to write (stdout if empty)")
	}
	shiftLogCmd.AddCommand(shiftLogListCmd, shiftLogShowCmd, shiftLogAddCmd, shiftLogCorrectCmd, shiftLogHandoverCmd, shiftLogAckCmd,
		shiftLogCurrentCmd, shiftLogVerifyCmd, shiftLogExportCmd)

	for _, c := range []*cobra.Command{soeEventsCmd, soeExportCmd} {
		f := c.Flags()
		f.StringVar(&soeFrom, "from", "", "from (RFC 3339)")
		f.StringVar(&soeTo, "to", "", "to (RFC 3339)")
		f.IntVar(&soeSite, "site", 0, "only this site")
		f.StringVar(&soeTags, "tags", "", "only these tag ids, comma separated")
		f.IntVar(&soeWindow, "window-ms", 0, "first-out window in ms (default 1000)")
		f.BoolVar(&soeNoAlarms, "no-alarms", false, "leave the alarms out")
	}
	soeTagsCmd.Flags().BoolVar(&soeFlagged, "flagged", false, "only the soe tags")
	soeFlagCmd.Flags().BoolVar(&soeOff, "off", false, "unflag")
	soeCmd.AddCommand(soeEventsCmd, soeExportCmd, soeTagsCmd, soeFlagCmd)
	rootCmd.AddCommand(shiftLogCmd, soeCmd)
}

// shiftLogTools are the MCP tools of the logbook and the sequence of events.
// No handover, no acknowledgement: those are the operators'.
func shiftLogTools() []mcpTool {
	return []mcpTool{
		{Name: "list_shift_log", Description: "Shift logbook entries (module shift_log), newest first: operator notes, automatic " +
			"entries (alarms, interlocks, sequences, overrides, manual writes), handovers with open items and who acknowledged them, " +
			"corrections linked to the entry they correct. Append-only. Default: the last 24 hours. pending=true: handovers not acknowledged.",
			InputSchema: jsonSchema(map[string]interface{}{"from": propStr("From (RFC 3339 or YYYY-MM-DD)"), "to": propStr("To (RFC 3339 or YYYY-MM-DD)"),
				"site_id": propInt("Only this site"), "category": propStr("manutenzione, allarme, evento, consegna, sicurezza or nota"),
				"q": propStr("Search the text and the open items"), "pending": propBool("Only handovers not acknowledged yet"),
				"limit": propInt("At most this many (default 500)")})},
		{Name: "get_shift_log_entry", Description: "A logbook entry with its corrections and, for a handover, its acknowledgement.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"entry_id": propInt("The entry")}, []string{"entry_id"})},
		{Name: "add_shift_log_entry", Description: "Write a note in the shift logbook, or correct an entry (ref_id: a new entry linked " +
			"to it; entries are never changed). Marked as written through MCP. The agent never writes a handover nor acknowledges " +
			"one: that is the operators' own act. links: [{type: tag|alarm|equipment|work_order|nc, id}].",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"text": propStr("The text"),
				"category": propStr("manutenzione, allarme, evento, consegna, sicurezza or nota (default nota)"),
				"site_id":  propInt("The site"), "ref_id": propInt("The entry this corrects (a correction)"),
				"links": map[string]interface{}{"type": "array", "description": "What the entry is about",
					"items": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
						"type": propStr("tag, alarm, equipment, work_order or nc"), "id": propInt("Its id")}}}},
				[]string{"text"})},
		{Name: "list_soe_events", Description: "Sequence of events (module soe, read-only): state changes of the tags flagged soe and " +
			"alarm transitions, ordered on the device's own time stamp when the protocol gives one (ts_source true: IEC 104, DNP3, " +
			"OPC UA), else on arrival (ts_source false), µs resolution, with burst numbers and the first event of each burst " +
			"(first_out). Default: the last hour, a 1 s first-out window.",
			InputSchema: jsonSchema(map[string]interface{}{"from": propStr("From (RFC 3339)"), "to": propStr("To (RFC 3339)"),
				"site_id": propInt("Only this site"), "tag_ids": propStr("Only these tag ids, comma separated"),
				"window_ms": propInt("First-out window in ms (default 1000)"), "alarms": propBool("Include the alarms (default true)")})},
	}
}

// mcpQuery copies the string and the positive integer arguments named to a query.
func mcpQuery(args map[string]interface{}, strs, ints []string) url.Values {
	q := url.Values{}
	for _, k := range strs {
		if v := strArg(args, k); v != "" {
			q.Set(k, v)
		}
	}
	for _, k := range ints {
		if v := intArg(args, k); v > 0 {
			q.Set(k, strconv.Itoa(v))
		}
	}
	return q
}

func (s *mcpServer) shiftLogTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_shift_log":
		q := mcpQuery(args, []string{"from", "to", "category", "q"}, []string{"site_id", "limit"})
		if boolArg(args, "pending") {
			q.Set("pending", "true")
		}
		out, err := s.toolGet("/api/shift-log/entries?" + q.Encode())
		return out, true, err
	case "get_shift_log_entry":
		id, err := needID(args, "entry_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolGet(fmt.Sprintf("/api/shift-log/entries/%d", id))
		return out, true, err
	case "add_shift_log_entry":
		body := map[string]interface{}{"kind": "note", "text": strArg(args, "text")}
		if c := strArg(args, "category"); c != "" {
			body["category"] = c
		}
		if v := intArg(args, "site_id"); v > 0 {
			body["site_id"] = v
		}
		if v := intArg(args, "ref_id"); v > 0 {
			body["kind"], body["ref_id"] = "correction", v
		}
		if l, ok := args["links"]; ok {
			body["links"] = l
		}
		out, err := s.toolPost("/api/shift-log/entries", body)
		return out, true, err
	case "list_soe_events":
		q := mcpQuery(args, []string{"from", "to", "tag_ids"}, []string{"site_id", "window_ms"})
		if v, ok := args["alarms"].(bool); ok && !v {
			q.Set("alarms", "false")
		}
		out, err := s.toolGet("/api/soe/events?" + q.Encode())
		return out, true, err
	}
	return "", false, nil
}
