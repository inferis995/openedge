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
)

// Custom fields (docs/modules/CUSTOM_FIELDS.md): an organization's own fields on its
// orders, operations, lots, machines, articles, maintenance assets and work
// orders, stops and quality samples; and the item master (articles).

var (
	cfDeleted, cfRequired, cfYes                                                  bool
	cfKey, cfLabel, cfLabelEn, cfType, cfHelp, cfUnit, cfRegex, cfSection, cfLink string
	cfOptions, cfLocked, cfVisible, cfEditable, cfDefault, cfLang, cfSort, cfQ    string
	cfDecimals                                                                    int
	cfMin, cfMax                                                                  string
	cfFilters, cfValues                                                           []string
	artCode, artName, artUOM, artDesc                                             string
)

var customFieldsCmd = &cobra.Command{
	Use:     "custom-fields",
	Aliases: []string{"cf"},
	Short:   "Custom fields: your own fields on orders, lots, machines, articles, work orders…",
	Long: `Custom fields an organization adds to its records, with no code and no database change.

Entity types: production_order, order_operation, lot, machine, article, cmms_asset,
work_order, downtime_event, quality_sample.
Field types: text, long_text, number, integer, boolean, date, datetime, choice,
multi_choice, link, url, email.`,
}

var cfEntitiesCmd = &cobra.Command{
	Use:   "entities",
	Short: "The entity types, their states and how many fields each has",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/custom-fields/entities")
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var out struct {
			Entities []struct {
				Key     string `json:"key"`
				Name    struct{ It, En string }
				Module  string `json:"module"`
				Enabled bool   `json:"enabled"`
				Fields  int    `json:"fields"`
			} `json:"entities"`
		}
		_ = json.Unmarshal(raw, &out)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ENTITY\tNAME\tMODULE\tON\tFIELDS"+ColorReset)
		for _, e := range out.Entities {
			mod := e.Module
			if mod == "" {
				mod = "core"
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%v\t%d\n", e.Key, e.Name.It, mod, e.Enabled, e.Fields)
		}
		return w.Flush()
	},
}

var cfListCmd = &cobra.Command{
	Use:   "list <entity>",
	Short: "An entity's fields in their order (--deleted: the deleted ones too)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{"entity": {args[0]}}
		if cfDeleted {
			q.Set("deleted", "1")
		}
		raw, err := GetClient().RawGet("/api/custom-fields/definitions?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var out struct {
			Fields []struct {
				ID        int64   `json:"id"`
				Key       string  `json:"key"`
				Label     string  `json:"label"`
				Type      string  `json:"type"`
				Required  bool    `json:"required"`
				Section   string  `json:"section"`
				Version   int     `json:"version"`
				DeletedAt *string `json:"deleted_at"`
			} `json:"fields"`
			Usage map[string]int `json:"usage"`
		}
		_ = json.Unmarshal(raw, &out)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tKEY\tLABEL\tTYPE\tREQUIRED\tSECTION\tRECORDS\tVERSION"+ColorReset)
		for _, f := range out.Fields {
			label := f.Label
			if f.DeletedAt != nil {
				label += " (deleted)"
			}
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%v\t%s\t%d\t%d\n", f.ID, f.Key, label, f.Type, f.Required, f.Section, out.Usage[f.Key], f.Version)
		}
		return w.Flush()
	},
}

// parseOptions reads "rosso:Rosso:#dc2626,blu:Blu" (value:label:color).
func parseOptions(s string) []map[string]string {
	var out []map[string]string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		bits := strings.SplitN(part, ":", 3)
		o := map[string]string{"value": strings.TrimSpace(bits[0])}
		if len(bits) > 1 {
			o["label"] = strings.TrimSpace(bits[1])
		}
		if len(bits) > 2 {
			o["color"] = strings.TrimSpace(bits[2])
		}
		out = append(out, o)
	}
	return out
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// definitionBody is a definition from the flags given.
func definitionBody(cmd *cobra.Command, entity string) (map[string]interface{}, error) {
	b := map[string]interface{}{}
	if entity != "" {
		b["entity"] = entity
	}
	set := func(flag, key string, v interface{}) {
		if cmd.Flags().Changed(flag) {
			b[key] = v
		}
	}
	set("key", "key", cfKey)
	set("label", "label", cfLabel)
	set("label-en", "label_en", cfLabelEn)
	set("type", "type", cfType)
	set("help", "help", cfHelp)
	set("unit", "unit", cfUnit)
	set("regex", "regex", cfRegex)
	set("section", "section", cfSection)
	set("link", "link_entity", cfLink)
	set("required", "required", cfRequired)
	set("decimals", "decimals", cfDecimals)
	for _, f := range []struct{ flag, key, v string }{{"min", "min", cfMin}, {"max", "max", cfMax}} {
		if cmd.Flags().Changed(f.flag) {
			n, err := strconv.ParseFloat(strings.ReplaceAll(f.v, ",", "."), 64)
			if err != nil {
				return nil, fmt.Errorf("--%s: a number", f.flag)
			}
			b[f.key] = n
		}
	}
	if cmd.Flags().Changed("options") {
		b["options"] = parseOptions(cfOptions)
	}
	set("locked", "locked_states", splitList(cfLocked))
	set("visible", "visible_roles", splitList(cfVisible))
	set("editable", "editable_roles", splitList(cfEditable))
	if cmd.Flags().Changed("default") {
		var v interface{}
		if err := json.Unmarshal([]byte(cfDefault), &v); err != nil {
			v = cfDefault // a plain text
		}
		b["default"] = v
	}
	return b, nil
}

var cfCreateCmd = &cobra.Command{
	Use:   "create <entity>",
	Short: "Add a field to an entity type",
	Example: `  openedge custom-fields create production_order --key commessa --label Commessa --type text --required
  openedge custom-fields create production_order --key colore --label Colore --type choice --options "rosso:Rosso:#dc2626,blu:Blu:#2563eb"
  openedge custom-fields create lot --key scadenza --label "Data di scadenza" --type date --required
  openedge custom-fields create production_order --key stampo --label Stampo --type text --locked completed,closed --editable admin,user`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := definitionBody(cmd, args[0])
		if err != nil {
			return err
		}
		var out interface{}
		if err := GetClient().Post("/api/custom-fields/definitions", body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var cfUpdateCmd = &cobra.Command{
	Use:   "update <field-id>",
	Short: "Change a field: its label (the key never changes), rules, options, roles",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var cur map[string]interface{}
		if err := GetClient().Get("/api/custom-fields/definitions/"+args[0], &cur); err != nil {
			return err
		}
		body, err := definitionBody(cmd, "")
		if err != nil {
			return err
		}
		for k, v := range body {
			cur[k] = v
		}
		cur["expect_version"] = cur["version"]
		var out interface{}
		if err := GetClient().Put("/api/custom-fields/definitions/"+args[0], cur, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var cfDeleteCmd = &cobra.Command{
	Use:   "delete <field-id>",
	Short: "Delete a field: its values stay on the records, hidden, until it is restored",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var u struct {
			Records int `json:"records"`
		}
		if err := GetClient().Get("/api/custom-fields/definitions/"+args[0]+"/usage", &u); err != nil {
			return err
		}
		if u.Records > 0 && !cfYes {
			return fmt.Errorf("%d records have a value for this field (kept, hidden): add --yes to delete it", u.Records)
		}
		raw, err := GetClient().RawDelete("/api/custom-fields/definitions/" + args[0])
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var cfRestoreCmd = &cobra.Command{
	Use:   "restore <field-id>",
	Short: "Bring a deleted field back, with its values",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawPost("/api/custom-fields/definitions/"+args[0]+"/restore", map[string]interface{}{})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var cfPresetsCmd = &cobra.Command{
	Use:   "presets [apply <preset>]",
	Short: "Starting sets (general, food, automotive, plastics, pharma): list, or add one",
	Args:  cobra.RangeArgs(0, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 2 && args[0] == "apply" {
			raw, err := GetClient().RawPost("/api/custom-fields/presets/"+url.PathEscape(args[1]), map[string]interface{}{})
			if err != nil {
				return err
			}
			fmt.Println(prettyJSON(raw))
			return nil
		}
		if len(args) > 0 {
			return fmt.Errorf("usage: openedge custom-fields presets [apply <preset>]")
		}
		raw, err := GetClient().RawGet("/api/custom-fields/presets")
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			Key         string
			Name        struct{ It string }
			Description struct{ It string }
			Fields      []struct{ Entity, Key string }
		}
		_ = json.Unmarshal(raw, &list)
		for _, p := range list {
			var keys []string
			for _, f := range p.Fields {
				keys = append(keys, f.Entity+"."+f.Key)
			}
			fmt.Printf("%s%s%s — %s\n  %s\n  %s\n", ColorBold, p.Key, ColorReset, p.Name.It, p.Description.It, strings.Join(keys, ", "))
		}
		return nil
	},
}

var cfGetCmd = &cobra.Command{
	Use:   "get <entity> <record-id>",
	Short: "A record's custom values",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet(fmt.Sprintf("/api/custom-fields/values/%s/%s", url.PathEscape(args[0]), url.PathEscape(args[1])))
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

// customValues reads key=value pairs: a value that is JSON is taken as JSON
// (12, true, ["a","b"]), anything else as text; key= clears the field.
func customValues(pairs []string) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("%q: key=value", p)
		}
		if v == "" {
			out[k] = nil
			continue
		}
		var j interface{}
		if err := json.Unmarshal([]byte(v), &j); err == nil {
			out[k] = j
		} else {
			out[k] = v
		}
	}
	return out, nil
}

var cfSetCmd = &cobra.Command{
	Use:     "set <entity> <record-id> key=value…",
	Short:   "Change a record's custom values (key= clears one)",
	Example: `  openedge custom-fields set production_order 42 commessa=C-2026-118 colore=rosso cavita=4 note=`,
	Args:    cobra.MinimumNArgs(3),
	RunE: func(cmd *cobra.Command, args []string) error {
		vals, err := customValues(args[2:])
		if err != nil {
			return err
		}
		var out interface{}
		if err := GetClient().Put(fmt.Sprintf("/api/custom-fields/values/%s/%s", url.PathEscape(args[0]), url.PathEscape(args[1])),
			map[string]interface{}{"custom": vals}, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

var cfExportCmd = &cobra.Command{
	Use:   "export <entity>",
	Short: "The records with their custom values as CSV (;) — --filter key=value narrows them",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{"lang": {cfLang}}
		for _, f := range cfFilters {
			k, v, _ := strings.Cut(f, "=")
			q.Add("cf."+strings.TrimSpace(k), v)
		}
		raw, err := GetClient().RawGet("/api/custom-fields/export/" + url.PathEscape(args[0]) + "?" + q.Encode())
		if err != nil {
			return err
		}
		fmt.Print(string(raw))
		return nil
	},
}

var cfImportCmd = &cobra.Command{
	Use:   "import <entity> <file.csv>",
	Short: "Set the records' custom values from a CSV: an id or code column, then a column per field (key or label)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		b, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		raw, err := GetClient().Do("POST", "/api/custom-fields/import/"+url.PathEscape(args[0]), b, "text/csv")
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var articlesCmd = &cobra.Command{Use: "articles", Short: "The item master: code, name, unit and your custom fields"}

var articlesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the articles (--q text, --filter key=value, --sort key or -key)",
	RunE: func(cmd *cobra.Command, args []string) error {
		q := url.Values{}
		if cfQ != "" {
			q.Set("q", cfQ)
		}
		for _, f := range cfFilters {
			k, v, _ := strings.Cut(f, "=")
			q.Add("cf."+strings.TrimSpace(k), v)
		}
		if cfSort != "" {
			if strings.HasPrefix(cfSort, "-") {
				q.Set("sort", "-cf."+strings.TrimPrefix(cfSort, "-"))
			} else {
				q.Set("sort", "cf."+cfSort)
			}
		}
		raw, err := GetClient().RawGet("/api/articles?" + q.Encode())
		if err != nil {
			return err
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		var list []struct {
			ID     int64                  `json:"id"`
			Code   string                 `json:"code"`
			Name   string                 `json:"name"`
			UOM    string                 `json:"uom"`
			Active bool                   `json:"active"`
			Custom map[string]interface{} `json:"custom"`
		}
		_ = json.Unmarshal(raw, &list)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tCODE\tNAME\tUOM\tACTIVE\tCUSTOM"+ColorReset)
		for _, a := range list {
			c, _ := json.Marshal(a.Custom)
			_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%v\t%s\n", a.ID, a.Code, a.Name, a.UOM, a.Active, c)
		}
		return w.Flush()
	},
}

var articlesCreateCmd = &cobra.Command{
	Use:     "create",
	Short:   "Create an article (--set key=value for its custom fields)",
	Example: `  openedge articles create --code ART-42 --name "Staffa zincata" --uom pz --set cliente=Brembo --set codice_cliente=BR-778`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if artCode == "" {
			return fmt.Errorf("--code is required")
		}
		vals, err := customValues(cfValues)
		if err != nil {
			return err
		}
		body := map[string]interface{}{"code": artCode, "name": artName, "description": artDesc, "custom": vals}
		if artUOM != "" {
			body["uom"] = artUOM
		}
		var out interface{}
		if err := GetClient().Post("/api/articles", body, &out); err != nil {
			return err
		}
		return printJSON(out)
	},
}

func init() {
	cfListCmd.Flags().BoolVar(&cfDeleted, "deleted", false, "the deleted fields too (administrators)")
	for _, c := range []*cobra.Command{cfCreateCmd, cfUpdateCmd} {
		f := c.Flags()
		f.StringVar(&cfKey, "key", "", "the key the values are stored under: lower case, digits, _ (never changes)")
		f.StringVar(&cfLabel, "label", "", "the label (Italian)")
		f.StringVar(&cfLabelEn, "label-en", "", "the label in English")
		f.StringVar(&cfType, "type", "", "text, long_text, number, integer, boolean, date, datetime, choice, multi_choice, link, url, email")
		f.StringVar(&cfHelp, "help", "", "a line of help under the field")
		f.StringVar(&cfUnit, "unit", "", "a number's unit")
		f.IntVar(&cfDecimals, "decimals", 0, "a number's decimals (0-6)")
		f.StringVar(&cfMin, "min", "", "the least number, length or choices")
		f.StringVar(&cfMax, "max", "", "the most number, length or choices")
		f.StringVar(&cfRegex, "regex", "", "a text's format (RE2, the whole value)")
		f.StringVar(&cfOptions, "options", "", "choices: value:label:#color, comma-separated")
		f.StringVar(&cfLink, "link", "", "a link's target: production_order, lot, machine, article")
		f.StringVar(&cfLocked, "locked", "", "states that lock the value, comma-separated (completed,closed)")
		f.StringVar(&cfVisible, "visible", "", "who sees it: admin, or admin,user (everybody)")
		f.StringVar(&cfEditable, "editable", "", "who changes it: admin, or admin,user")
		f.StringVar(&cfSection, "section", "", "the section of the form")
		f.StringVar(&cfDefault, "default", "", "the value of a new record (JSON or text)")
		f.BoolVar(&cfRequired, "required", false, "a value is required")
	}
	cfDeleteCmd.Flags().BoolVar(&cfYes, "yes", false, "delete even when records have a value")
	cfExportCmd.Flags().StringVar(&cfLang, "lang", "it", "it or en: labels, numbers and dates")
	cfExportCmd.Flags().StringArrayVar(&cfFilters, "filter", nil, "key=value (key.min=, key.max=), repeatable")
	customFieldsCmd.AddCommand(cfEntitiesCmd, cfListCmd, cfCreateCmd, cfUpdateCmd, cfDeleteCmd, cfRestoreCmd, cfPresetsCmd,
		cfGetCmd, cfSetCmd, cfExportCmd, cfImportCmd)
	rootCmd.AddCommand(customFieldsCmd)

	articlesListCmd.Flags().StringVar(&cfQ, "q", "", "a text in the code, the name, the text fields")
	articlesListCmd.Flags().StringArrayVar(&cfFilters, "filter", nil, "key=value (key.min=, key.max=), repeatable")
	articlesListCmd.Flags().StringVar(&cfSort, "sort", "", "a field key (-key descending)")
	f := articlesCreateCmd.Flags()
	f.StringVar(&artCode, "code", "", "the article's code (required)")
	f.StringVar(&artName, "name", "", "its name")
	f.StringVar(&artUOM, "uom", "", "its unit (pz by default)")
	f.StringVar(&artDesc, "description", "", "its description")
	f.StringArrayVar(&cfValues, "set", nil, "a custom value, key=value, repeatable")
	articlesCmd.AddCommand(articlesListCmd, articlesCreateCmd)
	rootCmd.AddCommand(articlesCmd)
}

// ---- MCP ------------------------------------------------------------------

func customFieldTools() []mcpTool {
	entity := propStr("Entity type: production_order, order_operation, lot, machine, article, cmms_asset, work_order, downtime_event, quality_sample")
	return []mcpTool{
		{Name: "list_custom_fields", Description: "The organization's custom fields of an entity type (production orders, lots, machines, articles, " +
			"work orders…), in their order: key (what the values are stored under), label, type, rules (required, min/max, regex, options), " +
			"who sees and changes it, the states that lock it. Values are read and written with get/set_custom_values or the records' own tools.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"entity": entity}, []string{"entity"})},
		{Name: "create_custom_field", Description: "Add a custom field to an entity type (administrators). Types: text, long_text, number, integer, " +
			"boolean, date, datetime, choice, multi_choice (options [{value,label,color}]), link (link_entity: production_order, lot, machine, " +
			"article), url, email. The key never changes; the label can.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"entity": entity, "key": propStr("Key: lower case, digits, _ (e.g. commessa)"),
				"label": propStr("Label (Italian)"), "label_en": propStr("Label in English"), "type": propStr("Field type"),
				"required": propBool("A value is required"), "default": propAny("Value of a new record"), "help": propStr("Help under the field"),
				"unit": propStr("Unit of a number"), "decimals": propInt("Decimals of a number"), "min": propNum("Least number, length or choices"),
				"max": propNum("Most number, length or choices"), "regex": propStr("Format of a text (RE2)"),
				"options":     propAny("Choices: [{\"value\":\"rosso\",\"label\":\"Rosso\",\"color\":\"#dc2626\"}]"),
				"link_entity": propStr("What a link points at"), "visible_roles": propAny("[\"admin\"] for administrators only; empty: everybody"),
				"editable_roles": propAny("[\"admin\",\"user\"] lets operators change it"),
				"locked_states":  propAny("States that lock the value, e.g. [\"completed\",\"closed\"]"), "section": propStr("Section of the form")},
				[]string{"entity", "key", "label", "type"})},
		{Name: "delete_custom_field", Description: "Delete a custom field (administrators): it leaves forms, lists and payloads; its values stay " +
			"on the records, hidden, and come back with restore. Answers how many records had a value.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"field_id": propInt("The field")}, []string{"field_id"})},
		{Name: "list_custom_field_presets", Description: "Starting sets of custom fields (general, food, automotive, plastics, pharma) an " +
			"administrator can add with one call: what each adds.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "apply_custom_field_preset", Description: "Add a preset's fields the organization has not got (never overwrites one).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"preset": propStr("general, food, automotive, plastics or pharma")}, []string{"preset"})},
		{Name: "get_custom_values", Description: "A record's custom values (those the caller sees) and its state.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"entity": entity, "record_id": propInt("The record")}, []string{"entity", "record_id"})},
		{Name: "set_custom_values", Description: "Change some custom values of a record: {\"commessa\": \"C-118\", \"note\": null} (null clears). " +
			"Checked like a form: types, required, min/max, regex, options, who may change each field, states that lock it.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"entity": entity, "record_id": propInt("The record"),
				"values": propAny("Object of key → value")}, []string{"entity", "record_id", "values"})},
		{Name: "list_articles", Description: "The item master (module production_orders): code, name, unit, active, custom values. " +
			"filters narrow by custom fields ({\"cliente\": \"Brembo\", \"peso.min\": \"10\"}).",
			InputSchema: jsonSchema(map[string]interface{}{"q": propStr("A text in the code, the name, the text fields"),
				"filters": propAny("Custom-field filters, key → value")})},
		{Name: "create_article", Description: "Create an article (administrators): code, name, unit and its custom values.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"code": propStr("Code, unique"), "name": propStr("Name"),
				"description": propStr("Description"), "uom": propStr("Unit (pz)"), "custom": propAny("Custom values, key → value")}, []string{"code"})},
	}
}

func (s *mcpServer) customFieldTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_custom_fields":
		out, err := s.toolGet("/api/custom-fields/definitions?" + url.Values{"entity": {strArg(args, "entity")}}.Encode())
		return out, true, err
	case "create_custom_field":
		out, err := s.toolPost("/api/custom-fields/definitions", pick(args, "entity", "key", "label", "label_en", "type", "required",
			"default", "help", "unit", "decimals", "min", "max", "regex", "options", "link_entity", "visible_roles", "editable_roles",
			"locked_states", "section"))
		return out, true, err
	case "delete_custom_field":
		id, err := needID(args, "field_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolDelete(fmt.Sprintf("/api/custom-fields/definitions/%d", id))
		return out, true, err
	case "list_custom_field_presets":
		out, err := s.toolGet("/api/custom-fields/presets")
		return out, true, err
	case "apply_custom_field_preset":
		out, err := s.toolPost("/api/custom-fields/presets/"+url.PathEscape(strArg(args, "preset")), map[string]interface{}{})
		return out, true, err
	case "get_custom_values", "set_custom_values":
		id, err := needID(args, "record_id")
		if err != nil {
			return "", true, err
		}
		path := fmt.Sprintf("/api/custom-fields/values/%s/%d", url.PathEscape(strArg(args, "entity")), id)
		if name == "get_custom_values" {
			out, gerr := s.toolGet(path)
			return out, true, gerr
		}
		vals, ok := args["values"].(map[string]interface{})
		if !ok {
			return "", true, fmt.Errorf("values: an object of key → value")
		}
		out, err := s.toolPut(path, map[string]interface{}{"custom": vals})
		return out, true, err
	case "list_articles":
		q := url.Values{}
		if v := strArg(args, "q"); v != "" {
			q.Set("q", v)
		}
		addCustomFilters(args, q)
		out, err := s.toolGet("/api/articles?" + q.Encode())
		return out, true, err
	case "create_article":
		out, err := s.toolPost("/api/articles", pick(args, "code", "name", "description", "uom", "custom"))
		return out, true, err
	}
	return "", false, nil
}

// addCustomFilters copies a tool's "filters" ({"key": "value"}) and "sort"
// into a list's query string (cf.<key>=value, sort=cf.<key>).
func addCustomFilters(args map[string]interface{}, q url.Values) {
	if f, ok := args["filters"].(map[string]interface{}); ok {
		for k, v := range f {
			q.Set("cf."+k, fmt.Sprint(v))
		}
	}
	if s := strArg(args, "sort"); s != "" {
		if strings.HasPrefix(s, "-") {
			q.Set("sort", "-cf."+strings.TrimPrefix(s, "-"))
		} else {
			q.Set("sort", "cf."+s)
		}
	}
}
