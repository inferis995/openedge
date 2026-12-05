package cmd

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Equipment templates: read a unit's tags as an air handling unit, chiller,
// pump, electrical panel, fire zone or generator, and draw its synoptic.

var (
	equipPrefix   string
	equipTemplate string
	equipName     string
	equipRoles    []string
	equipAuto     bool
)

var equipmentCmd = &cobra.Command{
	Use:   "equipment",
	Short: "Equipment templates: recognize a unit's points and draw its synoptic",
}

var equipmentTemplatesCmd = &cobra.Command{
	Use:   "templates",
	Short: "List the equipment templates and their roles",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/equipment/templates")
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var ts []struct {
			ID, Name string
			Roles    []struct {
				ID, Label string
				Required  bool
			}
		}
		_ = json.Unmarshal(raw, &ts)
		for _, t := range ts {
			var roles []string
			for _, r := range t.Roles {
				s := r.ID
				if r.Required {
					s += "*"
				}
				roles = append(roles, s)
			}
			fmt.Printf("%-10s %s\n           %s\n", t.ID, t.Name, strings.Join(roles, ", "))
		}
	},
}

var equipmentMatchCmd = &cobra.Command{
	Use:   "match <gateway-id>",
	Short: "Propose which tag of a unit plays which role (--prefix: the unit's tags, e.g. 1001/ or AHU01)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		gw, err := strconv.Atoi(args[0])
		if err != nil {
			PrintError("gateway id must be a number")
		}
		raw, err := GetClient().RawPost("/api/equipment/match", map[string]interface{}{"gateway_id": gw, "prefix": equipPrefix, "template": equipTemplate})
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var r struct {
			Matches []struct {
				Template string
				Score    int
				Assigned []struct {
					Role    string
					TagID   int    `json:"tag_id"`
					TagName string `json:"tag_name"`
				}
				Missing []string
			}
		}
		_ = json.Unmarshal(raw, &r)
		if len(r.Matches) == 0 {
			return
		}
		m := r.Matches[0]
		fmt.Printf("Read as %s (score %d)\n", m.Template, m.Score)
		for _, a := range m.Assigned {
			fmt.Printf("  %-16s ← tag %-6d %s\n", a.Role, a.TagID, a.TagName)
		}
		if len(m.Missing) > 0 {
			fmt.Printf("  no tag for: %s\n", strings.Join(m.Missing, ", "))
		}
	},
}

var equipmentSynopticCmd = &cobra.Command{
	Use:   "synoptic <gateway-id>",
	Short: "Draw a unit's synoptic: --role role=tagId (repeatable), or --auto to take the proposal",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		gw, err := strconv.Atoi(args[0])
		if err != nil {
			PrintError("gateway id must be a number")
		}
		client := GetClient()
		roles := map[string]int{}
		template := equipTemplate
		if equipAuto {
			raw, merr := client.RawPost("/api/equipment/match", map[string]interface{}{"gateway_id": gw, "prefix": equipPrefix, "template": equipTemplate})
			if merr != nil {
				PrintError("%v", merr)
			}
			var r struct {
				Matches []struct {
					Template string
					Assigned []struct {
						Role  string
						TagID int `json:"tag_id"`
					}
				}
			}
			_ = json.Unmarshal(raw, &r)
			if len(r.Matches) == 0 {
				PrintError("nothing recognized")
			}
			template = r.Matches[0].Template
			for _, a := range r.Matches[0].Assigned {
				roles[a.Role] = a.TagID
			}
		}
		for _, kv := range equipRoles {
			k, v, ok := strings.Cut(kv, "=")
			id, cerr := strconv.Atoi(strings.TrimSpace(v))
			if !ok || cerr != nil {
				PrintError("bad --role %q, want role=tagId", kv)
			}
			roles[strings.TrimSpace(k)] = id
		}
		if template == "" || equipName == "" {
			PrintError("--template (or --auto) and --name are required")
		}
		raw, err := client.RawPost("/api/equipment/synoptic", map[string]interface{}{"gateway_id": gw, "template": template, "roles": roles, "name": equipName})
		if err != nil {
			PrintError("%v", err)
		}
		var r struct{ ID int }
		_ = json.Unmarshal(raw, &r)
		PrintSuccess("Synoptic %d created (%s, %d roles)", r.ID, template, len(roles))
	},
}

// ---- MCP ---------------------------------------------------------------------

func equipmentTools() []mcpTool {
	return []mcpTool{
		{
			Name: "list_equipment_templates",
			Description: "The equipment templates OpenEdge knows (air handling unit, chiller, pump, electrical panel, " +
				"fire zone read only, generator/UPS) and their roles (supply_temp, supply_fan, filter…).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{}, nil),
		},
		{
			Name: "match_equipment",
			Description: "Read one unit's tags as a piece of equipment: which tag plays which role, recognized from names " +
				"(Desigo abbreviations like TSu/TRa/FanSu/Flt, Italian and English words), units and kinds. prefix picks the " +
				"unit's tags by code or name start: '1001/' for BACnet device 1001, 'AHU01' for a naming prefix. Without " +
				"template every template is tried, best first. Check the proposal before create_equipment_synoptic.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The gateway"),
				"prefix":     propStr("Start of the unit's tag codes or names"),
				"template":   propStr("Force a template: ahu, chiller, pump, panel, fire_zone, genset"),
			}, []string{"gateway_id"}),
		},
		{
			Name: "create_equipment_synoptic",
			Description: "Draw a unit's synoptic from a template and its roles ({role: tag_id}, usually from match_equipment), " +
				"with building symbols (ducts, dampers, coils, fans…) bound to the tags, in the gateway's area.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The gateway"),
				"template":   propStr("ahu, chiller, pump, panel, fire_zone or genset"),
				"roles":      propAny("Object {role: tag_id}, e.g. {\"supply_temp\": 31, \"supply_fan\": 33}"),
				"name":       propStr("The synoptic's name, e.g. 'UTA 01 — Terminal A'"),
			}, []string{"gateway_id", "template", "roles", "name"}),
		},
	}
}

func (s *mcpServer) equipmentTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_equipment_templates":
		out, err := s.toolGet("/api/equipment/templates")
		return out, true, err
	case "match_equipment":
		out, err := s.toolPost("/api/equipment/match", map[string]interface{}{
			"gateway_id": intArg(args, "gateway_id"), "prefix": strArg(args, "prefix"), "template": strArg(args, "template")})
		return out, true, err
	case "create_equipment_synoptic":
		roles := map[string]int{}
		if m, ok := args["roles"].(map[string]interface{}); ok {
			for k, v := range m {
				if f, ok := v.(float64); ok {
					roles[k] = int(f)
				}
			}
		}
		if len(roles) == 0 {
			return "", true, fmt.Errorf("roles is required: {role: tag_id}")
		}
		out, err := s.toolPost("/api/equipment/synoptic", map[string]interface{}{
			"gateway_id": intArg(args, "gateway_id"), "template": strArg(args, "template"), "roles": roles, "name": strArg(args, "name")})
		return out, true, err
	}
	return "", false, nil
}

func init() {
	equipmentMatchCmd.Flags().StringVar(&equipPrefix, "prefix", "", "Start of the unit's tag codes or names (1001/, AHU01)")
	equipmentMatchCmd.Flags().StringVar(&equipTemplate, "template", "", "Force a template")
	equipmentSynopticCmd.Flags().StringVar(&equipPrefix, "prefix", "", "With --auto: the unit's tags")
	equipmentSynopticCmd.Flags().StringVar(&equipTemplate, "template", "", "ahu, chiller, pump, panel, fire_zone, genset")
	equipmentSynopticCmd.Flags().StringVar(&equipName, "name", "", "The synoptic's name")
	equipmentSynopticCmd.Flags().StringArrayVar(&equipRoles, "role", nil, "role=tagId (repeatable)")
	equipmentSynopticCmd.Flags().BoolVar(&equipAuto, "auto", false, "Take the proposal of match")
	equipmentCmd.AddCommand(equipmentTemplatesCmd, equipmentMatchCmd, equipmentSynopticCmd)
	rootCmd.AddCommand(equipmentCmd)
}
