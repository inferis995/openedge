package cmd

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Bulk engineering (module engineering, docs/modules/ENGINEERING.md): point
// templates instantiated in bulk from a sheet or a range, BACnet EDE import,
// Project Haystack export and import. Every command previews unless --apply
// is given, and applying is for an administrator.
//
// MCP offers the reads and the previews only: applying a plan that may
// create, change or delete thousands of tags is a person's decision, taken
// after reading the preview, from the web UI or this CLI.

var (
	engTemplate    string
	engSheet       string
	engRange       string
	engName        string
	engVars        []string
	engGateway     string
	engArea        int
	engApply       bool
	engOnlyChanges bool
	engStates      string
	engUnits       string
	engMachines    bool
	engRecognize   bool
	engAlarms      bool
	engNameFrom    string
	engFormat      string
	engFilter      string
	engOut         string
	engSite        int
	engGatewayID   int
	engEquipment   string
	engProtocol    string
)

var engineeringCmd = &cobra.Command{
	Use:   "engineering",
	Short: "Bulk engineering: templates in bulk, BACnet EDE import, Project Haystack (preview, then --apply)",
}

var engTemplatesCmd = &cobra.Command{
	Use:   "templates",
	Short: "List the point templates (with --equipment ahu [--protocol BACNET_IP]: draft one from an equipment model)",
	RunE: func(cmd *cobra.Command, args []string) error {
		if engEquipment != "" {
			return engPrint(GetClient().RawGet("/api/engineering/templates/draft?equipment=" + url.QueryEscape(engEquipment) +
				"&protocol=" + url.QueryEscape(engProtocol)))
		}
		return engPrint(GetClient().RawGet("/api/engineering/templates"))
	},
}

var engTemplateSaveCmd = &cobra.Command{
	Use:   "template-save <file.json>",
	Short: "Create or replace a point template from a JSON file (admin)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := os.ReadFile(args[0]) // #nosec G304 -- the user's own file
		if err != nil {
			return err
		}
		var body interface{}
		if err = json.Unmarshal(raw, &body); err != nil {
			return fmt.Errorf("%s: %w", args[0], err)
		}
		return engPrint(GetClient().RawPost("/api/engineering/templates", body))
	},
}

func engPrint(raw []byte, err error) error {
	if err != nil {
		return err
	}
	fmt.Println(prettyJSON(raw))
	return nil
}

// engInstantiate builds the body of preview and apply.
func engInstantiate() (map[string]interface{}, error) {
	if engTemplate == "" {
		return nil, fmt.Errorf("--template required")
	}
	body := map[string]interface{}{"template": engTemplate, "only_changes": engOnlyChanges}
	defaults := map[string]interface{}{}
	if engArea > 0 {
		defaults["area_id"] = engArea
	}
	switch {
	case engSheet != "":
		raw, err := os.ReadFile(engSheet) // #nosec G304 -- the user's own file
		if err != nil {
			return nil, err
		}
		body["sheet_base64"] = base64.StdEncoding.EncodeToString(raw)
		if id, err := strconv.Atoi(engGateway); err == nil {
			defaults["gateway_id"] = id
		}
	case engRange != "":
		from, to, ok := strings.Cut(engRange, ":")
		f, ferr := strconv.Atoi(strings.TrimSpace(from))
		tt, terr := strconv.Atoi(strings.TrimSpace(to))
		if !ok || ferr != nil || terr != nil {
			return nil, fmt.Errorf("--range is from:to, e.g. 1:200")
		}
		vars := map[string]string{}
		for _, kv := range engVars {
			k, v, found := strings.Cut(kv, "=")
			if !found {
				return nil, fmt.Errorf("bad --var %q, want name=pattern", kv)
			}
			vars[strings.TrimSpace(k)] = v
		}
		if engName == "" {
			return nil, fmt.Errorf("--name (a pattern of n, e.g. AHU{n:03}) required with --range")
		}
		body["range"] = map[string]interface{}{"from": f, "to": tt, "name": engName, "vars": vars, "gateway": engGateway}
	default:
		return nil, fmt.Errorf("--sheet or --range required")
	}
	body["defaults"] = defaults
	return body, nil
}

func engPlanCmd(use, short string, apply bool) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := engInstantiate()
			if err != nil {
				return err
			}
			path := "/api/engineering/preview"
			if apply {
				path = "/api/engineering/apply"
			}
			return engReport(GetClient().RawPost(path, body))
		},
	}
}

// engReport prints a plan: its summary and the rows that change or are
// wrong (all of it with --json).
func engReport(raw []byte, err error) error {
	if err != nil {
		return err
	}
	if flagJSON {
		fmt.Println(prettyJSON(raw))
		return nil
	}
	var p struct {
		Summary  map[string]interface{} `json:"summary"`
		Applied  bool                   `json:"applied"`
		Problems []map[string]interface{}
		Points   []struct {
			Line     int
			Machine  string
			Alias    string
			Address  string
			Action   string
			Changes  []string
			Problems []map[string]interface{}
		}
		MissingVariables []string `json:"missing_variables"`
		Skipped          int
	}
	if decoded := json.Unmarshal(raw, &p) == nil; !decoded {
		fmt.Println(prettyJSON(raw))
		return nil
	}
	s, _ := json.Marshal(p.Summary)
	fmt.Printf("Summary: %s\n", s)
	if p.Skipped > 0 {
		fmt.Printf("Objects without a value, skipped: %d\n", p.Skipped)
	}
	if len(p.MissingVariables) > 0 {
		fmt.Printf("Variables no instance gives: %s\n", strings.Join(p.MissingVariables, ", "))
	}
	for _, pr := range p.Problems {
		fmt.Printf("  ! %v\n", pr)
	}
	for _, pt := range p.Points {
		if pt.Action == "unchanged" {
			continue
		}
		extra := strings.Join(pt.Changes, ",")
		if len(pt.Problems) > 0 {
			b, _ := json.Marshal(pt.Problems)
			extra = string(b)
		}
		fmt.Printf("  %-9s line %-5d %-20s %-30s %s %s\n", pt.Action, pt.Line, pt.Machine, pt.Alias, pt.Address, extra)
	}
	if p.Applied {
		fmt.Println("Applied.")
	} else {
		fmt.Println("Preview only: nothing was written (--apply to write).")
	}
	return nil
}

func readOptional(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- the user's own file
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

var engEDECmd = &cobra.Command{
	Use:   "ede",
	Short: "BACnet EDE (Engineering Data Exchange) import",
}

var engEDEImportCmd = &cobra.Command{
	Use:   "import <ede.csv>",
	Short: "Import an EDE export on a BACnet gateway (--gateway-id; --states, --units; preview unless --apply)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if engGatewayID <= 0 {
			return fmt.Errorf("--gateway-id required")
		}
		main, err := readOptional(args[0])
		if err != nil {
			return err
		}
		states, err := readOptional(engStates)
		if err != nil {
			return err
		}
		units, err := readOptional(engUnits)
		if err != nil {
			return err
		}
		body := map[string]interface{}{"main_base64": main, "state_texts_base64": states, "units_base64": units,
			"only_changes": engOnlyChanges,
			"options": map[string]interface{}{"gateway_id": engGatewayID, "machines": engMachines, "recognize": engRecognize,
				"alarms": engAlarms, "name_from": engNameFrom, "area_id": engArea}}
		path := "/api/engineering/ede/preview"
		if engApply {
			path = "/api/engineering/ede/apply"
		}
		return engReport(GetClient().RawPost(path, body))
	},
}

var engHaystackCmd = &cobra.Command{
	Use:   "haystack",
	Short: "Project Haystack: export the points as Zinc or JSON, import a grid",
}

var engHaystackExportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export sites, equipment and points as a Haystack grid (--format zinc|json, --filter, --site, --gateway-id, -o)",
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{}
		q.Set("format", engFormat)
		if engFilter != "" {
			q.Set("filter", engFilter)
		}
		if engSite > 0 {
			q.Set("site_id", strconv.Itoa(engSite))
		}
		if engGatewayID > 0 {
			q.Set("gateway_id", strconv.Itoa(engGatewayID))
		}
		raw, err := GetClient().RawGet("/api/engineering/haystack/export?" + q.Encode())
		if err != nil {
			return err
		}
		if engOut != "" {
			return os.WriteFile(engOut, raw, 0o600)
		}
		fmt.Println(string(raw))
		return nil
	},
}

var engHaystackImportCmd = &cobra.Command{
	Use:   "import <grid.zinc|grid.json>",
	Short: "Import a Haystack grid's equipment and points on a gateway (--gateway-id; preview unless --apply)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if engGatewayID <= 0 {
			return fmt.Errorf("--gateway-id required")
		}
		raw, err := os.ReadFile(args[0]) // #nosec G304 -- the user's own file
		if err != nil {
			return err
		}
		body := map[string]interface{}{"content": string(raw), "only_changes": engOnlyChanges,
			"options": map[string]interface{}{"gateway_id": engGatewayID, "area_id": engArea}}
		path := "/api/engineering/haystack/preview"
		if engApply {
			path = "/api/engineering/haystack/apply"
		}
		return engReport(GetClient().RawPost(path, body))
	},
}

var engRunsCmd = &cobra.Command{
	Use:   "runs",
	Short: "The last bulk operations applied (who, when, what)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return engPrint(GetClient().RawGet("/api/engineering/runs"))
	},
}

func init() {
	engTemplatesCmd.Flags().StringVar(&engEquipment, "equipment", "", "draft a template from this equipment model (ahu, fcu, chiller…)")
	engTemplatesCmd.Flags().StringVar(&engProtocol, "protocol", "BACNET_IP", "the draft's protocol")
	preview := engPlanCmd("preview", "Preview a template instantiated on a sheet (--sheet) or a range (--range 1:200 --name AHU{n:03} --var device={n+1000})", false)
	apply := engPlanCmd("apply", "Instantiate a template on a sheet or a range, in one transaction (admin)", true)
	for _, c := range []*cobra.Command{preview, apply} {
		c.Flags().StringVar(&engTemplate, "template", "", "the template's key")
		c.Flags().StringVar(&engSheet, "sheet", "", "instance sheet, CSV or XLSX: name, gateway, area, line, description, then one column per variable")
		c.Flags().StringVar(&engRange, "range", "", "from:to, a counter n instead of a sheet")
		c.Flags().StringVar(&engName, "name", "", "with --range: the instance name pattern, e.g. AHU{n:03}")
		c.Flags().StringArrayVar(&engVars, "var", nil, "with --range: variable=pattern of n (repeatable)")
		c.Flags().StringVar(&engGateway, "gateway", "", "gateway (id or name) for instances that do not name one")
		c.Flags().IntVar(&engArea, "area-id", 0, "area for machines that do not name one")
		c.Flags().BoolVar(&engOnlyChanges, "only-changes", false, "list only what would change")
	}
	engEDEImportCmd.Flags().IntVar(&engGatewayID, "gateway-id", 0, "the BACnet gateway")
	engEDEImportCmd.Flags().StringVar(&engStates, "states", "", "the state texts file")
	engEDEImportCmd.Flags().StringVar(&engUnits, "units", "", "the units file")
	engEDEImportCmd.Flags().BoolVar(&engMachines, "machines", false, "one machine per device")
	engEDEImportCmd.Flags().BoolVar(&engRecognize, "recognize", false, "with --machines: propose each machine's model and the points' roles")
	engEDEImportCmd.Flags().BoolVar(&engAlarms, "alarms", false, "high/low alarms from hi-limit and low-limit")
	engEDEImportCmd.Flags().StringVar(&engNameFrom, "name-from", "object-name", "tag names from object-name or keyname")
	engEDEImportCmd.Flags().IntVar(&engArea, "area-id", 0, "area of the machines")
	engEDEImportCmd.Flags().BoolVar(&engApply, "apply", false, "write (admin); without it, only the preview")
	engEDEImportCmd.Flags().BoolVar(&engOnlyChanges, "only-changes", false, "list only what would change")
	engHaystackExportCmd.Flags().StringVar(&engFormat, "format", "zinc", "zinc or json (Hayson)")
	engHaystackExportCmd.Flags().StringVar(&engFilter, "filter", "", `Haystack filter, e.g. "point and siteRef==@s.1"`)
	engHaystackExportCmd.Flags().IntVar(&engSite, "site", 0, "only this site")
	engHaystackExportCmd.Flags().IntVar(&engGatewayID, "gateway-id", 0, "only this gateway")
	engHaystackExportCmd.Flags().StringVarP(&engOut, "output", "o", "", "write to this file")
	engHaystackImportCmd.Flags().IntVar(&engGatewayID, "gateway-id", 0, "the gateway the points go on")
	engHaystackImportCmd.Flags().IntVar(&engArea, "area-id", 0, "area of the machines")
	engHaystackImportCmd.Flags().BoolVar(&engApply, "apply", false, "write (admin); without it, only the preview")
	engHaystackImportCmd.Flags().BoolVar(&engOnlyChanges, "only-changes", false, "list only what would change")
	engEDECmd.AddCommand(engEDEImportCmd)
	engHaystackCmd.AddCommand(engHaystackExportCmd, engHaystackImportCmd)
	engineeringCmd.AddCommand(engTemplatesCmd, engTemplateSaveCmd, preview, apply, engEDECmd, engHaystackCmd, engRunsCmd)
	rootCmd.AddCommand(engineeringCmd)
}

// ---- MCP -------------------------------------------------------------------------

// engineeringTools are reads and previews: nothing is written through MCP.
func engineeringTools() []mcpTool {
	return []mcpTool{
		{Name: "list_engineering_templates", Description: "Bulk engineering (module engineering): the organization's point templates " +
			"(equipment model, protocol, points with role, name and address patterns such as {name}_TSu and {device}/AI:{offset+1}, " +
			"type, unit, alarms, writable). With equipment (ahu, fcu, chiller…): a draft template from that equipment model instead.",
			InputSchema: jsonSchema(map[string]interface{}{"equipment": propStr("Draft from this equipment model"),
				"protocol": propStr("The draft's protocol (default BACNET_IP)")})},
		{Name: "preview_engineering_instances", Description: "Preview (never writes) instantiating a template N times: instances as " +
			"a list [{name, gateway, area, vars:{device:'1001'}}], a CSV sheet (name, gateway, area, then one column per variable) or " +
			"a range {from, to, name:'AHU{n:03}', vars:{device:'{n+1000}'}, gateway}. Answers what would be created, updated, " +
			"unchanged or invalid (with the reason per row) and the summary; applying is a person's, from the web UI or the CLI.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"template": propStr("Template key"), "instances": propAny("Array of instances"),
				"sheet": propStr("Instance sheet as CSV text"), "range": propAny("Range object"),
				"defaults":     propAny("{gateway_id, area_id} for instances that do not say"),
				"only_changes": propBool("Leave the unchanged rows out")}, []string{"template"})},
		{Name: "preview_ede_import", Description: "Preview (never writes) a BACnet EDE import on a BACnet gateway: the EDE main file " +
			"as CSV text (; or ,), optionally the state texts and units files. Object types map to data types, unit codes to units, " +
			"state texts to value labels, settable to writable; machines: one machine per device; recognize: propose its model and " +
			"the points' roles; alarms: high/low from hi-limit/low-limit.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": propInt("BACnet gateway"), "main": propStr("EDE main file"),
				"state_texts": propStr("State texts file"), "units": propStr("Units file"), "machines": propBool("One machine per device"),
				"recognize": propBool("Propose models and roles"), "alarms": propBool("High/low alarms from the limits")},
				[]string{"gateway_id", "main"})},
		{Name: "get_haystack_grid", Description: "Project Haystack 4 view of the organization: sites, equipment and points with markers " +
			"from the equipment roles (e.g. ahu, discharge air temp sensor point), ids @s.<site> @e.<machine> @p.<tag>, siteRef, " +
			"equipRef, kind, unit, his, writable. filter: simple Haystack filters ('equip and ahu', 'point and siteRef==@s.1', " +
			"and/or/not, ==, !=, <, >). format zinc or json (Hayson, default).",
			InputSchema: jsonSchema(map[string]interface{}{"filter": propStr("Haystack filter"), "format": propStr("zinc or json"),
				"site_id": propInt("Only this site"), "gateway_id": propInt("Only this gateway"), "machine_id": propInt("Only this machine")})},
		{Name: "preview_haystack_import", Description: "Preview (never writes) importing a Haystack grid (Zinc or Hayson text): its " +
			"equip rows become machines, its point rows tags on the gateway (address from oeCode, bacnetCur/bacnetDevice or " +
			"address_tag), roles from oeRole or from the markers. Unsupported values (dates, lists, nested grids…) are refused by name.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": propInt("Gateway the points go on"),
				"content": propStr("The grid"), "address_tag": propStr("Tag holding the address")}, []string{"gateway_id", "content"})},
		{Name: "preview_bulk_rename", Description: "Preview (never writes) a bulk find and replace on tag names (field alias) or " +
			"machine names (field machine), and Haystack markers to add or remove, on the tags a selector picks " +
			"({gateway_id, machine_id, machine, template, role, alias, regex, tag_ids}): before and after per row, collisions and errors.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"selector": propAny("Which tags"), "field": propStr("alias or machine"),
				"find": propStr("Text or regex"), "replace": propStr("Replacement"), "regex": propBool("find is a regular expression"),
				"add_markers": propAny("Markers to add"), "remove_markers": propAny("Markers to remove")}, []string{"selector"})},
	}
}

func (s *mcpServer) engineeringTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_engineering_templates":
		if eq := strArg(args, "equipment"); eq != "" {
			proto := strArg(args, "protocol")
			if proto == "" {
				proto = "BACNET_IP"
			}
			out, err := s.toolGet("/api/engineering/templates/draft?equipment=" + url.QueryEscape(eq) + "&protocol=" + url.QueryEscape(proto))
			return out, true, err
		}
		out, err := s.toolGet("/api/engineering/templates")
		return out, true, err
	case "preview_engineering_instances":
		body := pick(args, "template", "instances", "sheet", "range", "defaults", "only_changes")
		body["limit"] = 300
		out, err := s.toolPost("/api/engineering/preview", body)
		return out, true, err
	case "preview_ede_import":
		body := map[string]interface{}{"main": strArg(args, "main"), "state_texts": strArg(args, "state_texts"), "units": strArg(args, "units"),
			"limit": 300, "options": map[string]interface{}{"gateway_id": intArg(args, "gateway_id"), "machines": boolArg(args, "machines"),
				"recognize": boolArg(args, "recognize"), "alarms": boolArg(args, "alarms")}}
		out, err := s.toolPost("/api/engineering/ede/preview", body)
		return out, true, err
	case "get_haystack_grid":
		q := url.Values{}
		for _, k := range []string{"filter", "format"} {
			if v := strArg(args, k); v != "" {
				q.Set(k, v)
			}
		}
		for _, k := range []string{"site_id", "gateway_id", "machine_id"} {
			if v := intArg(args, k); v > 0 {
				q.Set(k, strconv.Itoa(v))
			}
		}
		raw, err := s.client.RawGet("/api/haystack/read?" + q.Encode())
		if err != nil {
			return "", true, err
		}
		return prettyJSON(raw), true, nil
	case "preview_haystack_import":
		body := map[string]interface{}{"content": strArg(args, "content"), "limit": 300,
			"options": map[string]interface{}{"gateway_id": intArg(args, "gateway_id"), "address_tag": strArg(args, "address_tag")}}
		out, err := s.toolPost("/api/engineering/haystack/preview", body)
		return out, true, err
	case "preview_bulk_rename":
		out, err := s.toolPost("/api/engineering/rename/preview", pick(args, "selector", "field", "find", "replace", "regex", "add_markers", "remove_markers"))
		return out, true, err
	}
	return "", false, nil
}
