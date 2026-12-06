package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
	"github.com/spf13/cobra"
)

// Modules: the core (always on) and the vertical packs a global administrator
// switches on or off per organization. The catalog comes from the server
// (GET /api/modules/catalog), so a new pack needs no new CLI.

type catalogName struct {
	It string `json:"it"`
	En string `json:"en"`
}

type catalogPack struct {
	Key  string      `json:"key"`
	Name catalogName `json:"name"`
	Core bool        `json:"core"`
}

type catalogModule struct {
	Key      string      `json:"key"`
	Name     catalogName `json:"name"`
	Pack     string      `json:"pack"`
	Core     bool        `json:"core"`
	Requires []string    `json:"requires"`
}

type moduleCatalog struct {
	Packs   []catalogPack   `json:"packs"`
	Modules []catalogModule `json:"modules"`
}

type orgModuleState struct {
	Key     string `json:"key"`
	Pack    string `json:"pack"`
	Core    bool   `json:"core"`
	Enabled bool   `json:"enabled"`
}

func fetchCatalog(c *api.Client) (*moduleCatalog, error) {
	var cat moduleCatalog
	if err := c.Get("/api/modules/catalog", &cat); err != nil {
		return nil, err
	}
	return &cat, nil
}

// expandModuleKeys turns module and pack keys into module keys, refusing
// anything else. A pack stands for all its modules; the core cannot be
// switched.
func (cat *moduleCatalog) expandModuleKeys(keys []string) ([]string, error) {
	var out []string
	for _, k := range keys {
		found := false
		for _, m := range cat.Modules {
			if m.Key == k {
				if m.Core {
					return nil, fmt.Errorf("%s is part of the core and is always on", k)
				}
				out = append(out, k)
				found = true
			}
		}
		if found {
			continue
		}
		for _, p := range cat.Packs {
			if p.Key != k {
				continue
			}
			if p.Core {
				return nil, fmt.Errorf("the core is always on")
			}
			for _, m := range cat.Modules {
				if m.Pack == k {
					out = append(out, m.Key)
				}
			}
			found = true
		}
		if !found {
			return nil, fmt.Errorf("unknown module or pack %q", k)
		}
	}
	return out, nil
}

// resolve previews what the server will store: enabling brings what a module
// requires, disabling takes what requires it (internal/modules.Resolve).
func (cat *moduleCatalog) resolve(disabled, enable, disable []string) []string {
	off := map[string]bool{}
	for _, k := range disabled {
		off[k] = true
	}
	requires := map[string][]string{}
	for _, m := range cat.Modules {
		requires[m.Key] = m.Requires
	}
	var deps func(string, map[string]bool)
	deps = func(k string, seen map[string]bool) {
		for _, r := range requires[k] {
			if !seen[r] {
				seen[r] = true
				deps(r, seen)
			}
		}
	}
	for _, k := range enable {
		delete(off, k)
		seen := map[string]bool{}
		deps(k, seen)
		for d := range seen {
			delete(off, d)
		}
	}
	for _, k := range disable {
		off[k] = true
	}
	for changed := true; changed; {
		changed = false
		for _, m := range cat.Modules {
			if off[m.Key] {
				continue
			}
			for _, r := range m.Requires {
				if off[r] {
					off[m.Key], changed = true, true
				}
			}
		}
	}
	out := []string{}
	for _, m := range cat.Modules {
		if off[m.Key] && !m.Core {
			out = append(out, m.Key)
		}
	}
	return out
}

func (cat *moduleCatalog) packName(key string) string {
	for _, p := range cat.Packs {
		if p.Key == key {
			return p.Name.En
		}
	}
	return key
}

var modulesCmd = &cobra.Command{
	Use:   "modules",
	Short: "The module catalog: the core (always on) and the vertical packs",
}

var modulesCatalogCmd = &cobra.Command{
	Use:   "catalog",
	Short: "List the packs and their modules, with what each requires",
	Run: func(cmd *cobra.Command, args []string) {
		cat, err := fetchCatalog(GetClient())
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			data, _ := json.MarshalIndent(cat, "", "  ")
			fmt.Println(string(data))
			return
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"PACK\tMODULE\tNAME\tREQUIRES"+ColorReset)
		for _, p := range cat.Packs {
			for _, m := range cat.Modules {
				if m.Pack != p.Key {
					continue
				}
				req := strings.Join(m.Requires, ",")
				if p.Core {
					req = "(always on)"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.Key, m.Key, m.Name.En, req)
			}
		}
		_ = w.Flush()
	},
}

func init() {
	modulesCmd.AddCommand(modulesCatalogCmd)
	rootCmd.AddCommand(modulesCmd)
}

func runOrgsModules(cmd *cobra.Command, args []string) {
	client := GetClient()
	path := "/api/organizations/" + args[0] + "/modules"

	cat, err := fetchCatalog(client)
	if err != nil {
		PrintError("%v", err)
	}
	var current struct {
		Modules  []orgModuleState `json:"modules"`
		Disabled []string         `json:"disabled"`
	}
	if gerr := client.Get(path, &current); gerr != nil {
		PrintError("%v", gerr)
	}

	enable, err := cat.expandModuleKeys(splitKeys(orgModulesEnable))
	if err != nil {
		PrintError("%v", err)
	}
	disable, err := cat.expandModuleKeys(splitKeys(orgModulesDisable))
	if err != nil {
		PrintError("%v", err)
	}

	if orgModulesDisable == "" && orgModulesEnable == "" {
		if flagJSON {
			data, _ := json.MarshalIndent(current, "", "  ")
			fmt.Println(string(data))
			return
		}
		printOrgModules(cat, current.Modules)
		return
	}

	after := cat.resolve(current.Disabled, enable, disable)
	if flagJSON && !orgModulesApply {
		data, _ := json.MarshalIndent(map[string]interface{}{"disabled": after}, "", "  ")
		fmt.Println(string(data))
		return
	}
	on, off := moduleDiff(current.Disabled, after)
	fmt.Printf("switch on:  %s\n", orNone(on))
	fmt.Printf("switch off: %s\n", orNone(off))
	if !orgModulesApply {
		fmt.Println("Preview only — run again with --apply to write. Switching off keeps the module's data.")
		return
	}
	var res struct {
		Disabled []string `json:"disabled"`
	}
	if err := client.Put(path, map[string]interface{}{"enable": enable, "disable": disable}, &res); err != nil {
		PrintError("%v", err)
	}
	PrintSuccess("organization %s modules updated (off: %s)", args[0], orNone(res.Disabled))
}

func printOrgModules(cat *moduleCatalog, mods []orgModuleState) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, ColorBold+"PACK\tMODULE\tSTATE"+ColorReset)
	for _, m := range mods {
		s := "on"
		switch {
		case m.Core:
			s = "on (core)"
		case !m.Enabled:
			s = ColorYellow + "off" + ColorReset
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", cat.packName(m.Pack), m.Key, s)
	}
	_ = w.Flush()
}

// moduleDiff says which modules a change switches on and which off, given
// the disabled sets before and after.
func moduleDiff(before, after []string) (on, off []string) {
	was := map[string]bool{}
	for _, k := range before {
		was[k] = true
	}
	now := map[string]bool{}
	for _, k := range after {
		now[k] = true
	}
	for k := range was {
		if !now[k] {
			on = append(on, k)
		}
	}
	for k := range now {
		if !was[k] {
			off = append(off, k)
		}
	}
	sort.Strings(on)
	sort.Strings(off)
	return on, off
}

func orNone(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}

// ---- MCP ---------------------------------------------------------------------

func moduleTools() []mcpTool {
	return []mcpTool{
		{
			Name: "list_module_catalog",
			Description: "The modules OpenEdge is made of: the core (always on: edge, drivers, plant, alarms, history, trend, " +
				"synoptics, reports, MQTT, i3X, integrations, users) and the vertical packs (production: oee, shifts, recipes, " +
				"maintenance, kpis; buildings: equipment, schedules; analytics: forecast), with what each requires. A tool of a " +
				"switched-off module answers that the module is off.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "get_org_modules",
			Description: "Which modules an organization uses: every module with enabled true/false (the core is always on).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"org_id": propInt("The organization"),
			}, []string{"org_id"}),
		},
		{
			Name: "set_org_modules",
			Description: "Switch modules on or off for an organization (global administrator only). enable and disable take " +
				"module keys or pack keys (production, buildings, analytics). Enabling a module enables what it requires " +
				"(oee brings shifts); disabling one disables what requires it. Switching off keeps the data: switching " +
				"back on shows it again. The core cannot be switched off.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"org_id":  propInt("The organization"),
				"enable":  propAny("Module or pack keys to switch on: an array or a comma-separated string"),
				"disable": propAny("Module or pack keys to switch off: an array or a comma-separated string"),
			}, []string{"org_id"}),
		},
	}
}

func (s *mcpServer) moduleTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_module_catalog":
		out, err := s.toolGet("/api/modules/catalog")
		return out, true, err
	case "get_org_modules":
		org := intArg(args, "org_id")
		if org <= 0 {
			return "", true, fmt.Errorf("org_id is required")
		}
		out, err := s.toolGet(fmt.Sprintf("/api/organizations/%d/modules", org))
		return out, true, err
	case "set_org_modules":
		org := intArg(args, "org_id")
		if org <= 0 {
			return "", true, fmt.Errorf("org_id is required")
		}
		cat, err := fetchCatalog(s.client)
		if err != nil {
			return "", true, err
		}
		enable, err := cat.expandModuleKeys(stringList(args["enable"]))
		if err != nil {
			return "", true, err
		}
		disable, err := cat.expandModuleKeys(stringList(args["disable"]))
		if err != nil {
			return "", true, err
		}
		if len(enable) == 0 && len(disable) == 0 {
			return "", true, fmt.Errorf("nothing to change: give enable and/or disable")
		}
		out, err := s.toolPut(fmt.Sprintf("/api/organizations/%d/modules", org),
			map[string]interface{}{"enable": nonNilList(enable), "disable": nonNilList(disable)})
		return out, true, err
	}
	return "", false, nil
}

func nonNilList(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
