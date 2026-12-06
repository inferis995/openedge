package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

// The Unified Namespace, browsed: uns/{org}/{site}/{area}/{line}/{machine}/
// {measure}, one level at a time (GET /api/uns/tree), or searched.
//
//	openedge uns tree                          the sites
//	openedge uns tree plant/assembly           its lines
//	openedge uns tree plant/assembly/linea-a/pressa-1   its measures, with values
//	openedge uns tree --search pressure        measures matching
//	openedge uns node plant/assembly/linea-a/pressa-1   a machine's details

var unsSearch string

var unsCmd = &cobra.Command{
	Use:   "uns",
	Short: "Browse the Unified Namespace (uns/{org}/site/area/line/machine/measure)",
}

type unsTreeAnswer struct {
	Root     string `json:"root"`
	Path     string `json:"path"`
	Children []struct {
		Name     string      `json:"name"`
		Label    string      `json:"label"`
		Path     string      `json:"path"`
		Topic    string      `json:"topic"`
		Kind     string      `json:"kind"`
		Count    int         `json:"count"`
		Type     string      `json:"type"`
		TagID    int         `json:"tag_id"`
		Unit     string      `json:"unit"`
		Value    interface{} `json:"value"`
		Quality  *int        `json:"quality"`
		DataType string      `json:"data_type"`
	} `json:"children"`
	Truncated bool `json:"truncated"`
}

// unsTreePath is the API path of one level, or of a search.
func unsTreePath(path, search string) string {
	q := url.Values{}
	if search != "" {
		q.Set("q", search)
	} else {
		q.Set("path", strings.Trim(path, "/"))
	}
	return "/api/uns/tree?" + q.Encode()
}

var unsTreeCmd = &cobra.Command{
	Use:   "tree [site/area/line/machine]",
	Short: "List one level of the namespace: sites, or the children of a path (measures with their value)",
	Args:  cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		path := ""
		if len(args) == 1 {
			path = args[0]
		}
		raw, err := GetClient().RawGet(unsTreePath(path, unsSearch))
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var t unsTreeAnswer
		if err := json.Unmarshal(raw, &t); err != nil {
			PrintError("unreadable answer: %v", err)
		}
		fmt.Println(t.Root + t.Path)
		for _, c := range t.Children {
			switch c.Kind {
			case "measure":
				v := "—"
				if c.Value != nil {
					v = fmt.Sprint(c.Value)
					if c.Unit != "" {
						v += " " + c.Unit
					}
				}
				q := ""
				if c.Quality != nil && *c.Quality != 0 {
					q = " (quality " + fmt.Sprint(*c.Quality) + ")"
				}
				name := c.Name
				if unsSearch != "" {
					name = c.Path
				}
				fmt.Printf("  %-40s %-16s tag %-6d %s%s\n", name, c.Label, c.TagID, v, q)
			case "machine":
				fmt.Printf("  %-40s %-16s %s, %d measures\n", c.Name+"/", c.Label, c.Type, c.Count)
			default:
				fmt.Printf("  %-40s %s, %d measures\n", c.Name+"/", c.Kind, c.Count)
			}
		}
		if t.Truncated {
			fmt.Println("  … more than shown: narrow it with --search")
		}
	},
}

var unsNodeCmd = &cobra.Command{
	Use:   "node <site/area/line/machine[/measure]>",
	Short: "A machine's or a measure's details: metadata, state, topics, alarms",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/uns/node?" + url.Values{"path": {strings.Trim(args[0], "/")}}.Encode())
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

// ---- MCP ---------------------------------------------------------------------

func unsTools() []mcpTool {
	return []mcpTool{{
		Name: "browse_uns",
		Description: "Browse the organization's Unified Namespace, the MQTT tree uns/{org}/{site}/{area}/{line}/{machine}/{measure} " +
			"every value is published on (retained, with _meta beside it). Without path: the sites; with a path " +
			"(site, site/area, site/area/line, site/area/line/machine): its children, measures with their current value, " +
			"unit and tag id. With search: the measures whose path, name or machine matches. With details=true and a " +
			"machine or measure path: its metadata, state, alarms and every topic (_meta, _set, _state, _oee, _events).",
		InputSchema: jsonSchemaRequired(map[string]interface{}{
			"path":    propStr("site/area/line/machine, or a measure's path with details=true"),
			"search":  propStr("Find measures by path, name or machine instead of browsing"),
			"details": propBool("A machine's or a measure's details instead of its children"),
		}, nil),
	}}
}

func (s *mcpServer) unsTool(name string, args map[string]interface{}) (string, bool, error) {
	if name != "browse_uns" {
		return "", false, nil
	}
	path := strings.Trim(strArg(args, "path"), "/")
	if b, _ := args["details"].(bool); b {
		if path == "" {
			return "", true, fmt.Errorf("details needs the path of a machine or a measure")
		}
		out, err := s.toolGet("/api/uns/node?" + url.Values{"path": {path}}.Encode())
		return out, true, err
	}
	out, err := s.toolGet(unsTreePath(path, strings.TrimSpace(strArg(args, "search"))))
	return out, true, err
}

func init() {
	unsTreeCmd.Flags().StringVar(&unsSearch, "search", "", "Find measures by path, name or machine")
	unsCmd.AddCommand(unsTreeCmd, unsNodeCmd)
	rootCmd.AddCommand(unsCmd)
}
