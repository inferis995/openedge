package cmd

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// The keys an organization's machines call OpenEdge with: a calendar, a fire
// panel, an edge box. An agent sees them and can stop one; making one is left
// to a person, because its text is shown once and would stay in the
// conversation.

var apiKeysCmd = &cobra.Command{
	Use:   "api-keys",
	Short: "The keys an organization's machines call OpenEdge with (calendars, panels, edge boxes)",
}

type apiKey struct {
	ID          int        `json:"id"`
	Name        string     `json:"name"`
	Prefix      string     `json:"key_prefix"`
	Scopes      []string   `json:"scopes"`
	ExpiresAt   *time.Time `json:"expires_at"`
	Expired     bool       `json:"expired"`
	ExpiresSoon bool       `json:"expires_soon"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	AgentName   string     `json:"edge_agent_name"`
}

func (k *apiKey) expiry() string {
	switch {
	case k.ExpiresAt == nil:
		return "never"
	case k.Expired:
		return k.ExpiresAt.Local().Format(time.DateOnly) + " (expired)"
	case k.ExpiresSoon:
		return k.ExpiresAt.Local().Format(time.DateOnly) + " (soon)"
	}
	return k.ExpiresAt.Local().Format(time.DateOnly)
}

func apiKeysPath(org int) string {
	return fmt.Sprintf("/api/organizations/%d/api-keys", org)
}

func apiKeyPath(org, id int) string {
	return fmt.Sprintf("/api/organizations/%d/api-keys/%d", org, id)
}

// keyExpiry reads --expires: days ("365d"), a date ("2027-06-30", its last
// moment here) or "never".
func keyExpiry(s string, now time.Time) (*time.Time, error) {
	if s == "never" {
		return nil, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n > 0 {
			t := now.AddDate(0, 0, n)
			return &t, nil
		}
	}
	if day, err := time.ParseInLocation(time.DateOnly, s, now.Location()); err == nil {
		t := day.AddDate(0, 0, 1).Add(-time.Second)
		return &t, nil
	}
	return nil, fmt.Errorf("--expires: a number of days (90d), a date (2027-06-30) or never, not %q", s)
}

func init() {
	list := &cobra.Command{Use: "list", Short: "The keys: what each opens, when it ends, when it was last used", Args: cobra.NoArgs,
		Run: func(*cobra.Command, []string) {
			client := GetClient()
			var keys []apiKey
			if err := client.Get(apiKeysPath(orgOrExit(client)), &keys); err != nil {
				PrintError("%v", err)
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "ID\tNAME\tOPENS\tPREFIX\tEXPIRES\tLAST USED")
			for i := range keys {
				k := &keys[i]
				used := "never"
				if k.LastUsedAt != nil {
					used = k.LastUsedAt.Local().Format("2006-01-02 15:04")
				}
				if k.AgentName != "" {
					k.Name += " (" + k.AgentName + ")"
				}
				_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", k.ID, k.Name, strings.Join(k.Scopes, ","), k.Prefix, k.expiry(), used)
			}
			_ = w.Flush()
		}}

	var scopes []string
	var expires string
	create := &cobra.Command{Use: "create <name>", Short: "Make a key and print it, once: --scope occupancy|resources|special-systems|edge, --expires 365d|2027-06-30|never",
		Args: cobra.ExactArgs(1),
		Run: func(_ *cobra.Command, args []string) {
			client := GetClient()
			end, err := keyExpiry(expires, time.Now())
			if err != nil {
				PrintError("%v", err)
			}
			var made struct {
				apiKey
				Key string `json:"key"`
			}
			if err := client.Post(apiKeysPath(orgOrExit(client)), map[string]interface{}{"name": args[0], "scopes": scopes, "expires_at": end}, &made); err != nil {
				PrintError("%v", err)
			}
			// The key alone on the standard output, so that a script can take it.
			_, _ = fmt.Fprintf(os.Stderr, "Key %d, %s, expires: %s. It is shown only now:\n", made.ID, strings.Join(made.Scopes, ", "), made.expiry())
			fmt.Println(made.Key)
		}}
	create.Flags().StringSliceVar(&scopes, "scope", nil, "What it opens (repeatable): occupancy (a calendar's bookings), resources (the bookings of docks, laboratories…), special-systems (a panel's events), edge (an edge box)")
	create.Flags().StringVar(&expires, "expires", "365d", "When it stops working: a number of days, a date or never")
	_ = create.MarkFlagRequired("scope")

	revoke := &cobra.Command{Use: "revoke <key-id>", Short: "Stop a key at once, for good", Args: cobra.ExactArgs(1),
		Run: func(_ *cobra.Command, args []string) {
			id, err := strconv.Atoi(args[0])
			if err != nil {
				PrintError("key id: a number")
			}
			client := GetClient()
			if _, err := client.RawDelete(apiKeyPath(orgOrExit(client), id)); err != nil {
				PrintError("%v", err)
			}
			PrintSuccess("Key %d revoked", id)
		}}
	apiKeysCmd.AddCommand(list, create, revoke)
	rootCmd.AddCommand(apiKeysCmd)
}

func apiKeyTools() []mcpTool {
	return []mcpTool{
		{Name: "list_api_keys", Description: "The API keys of the organization's machines (calendars, fire and access panels, edge boxes): what each opens, " +
			"when it expires (expired, expires_soon), when it was last used. Never the key itself. Making one is left to a person: Settings › Security › API keys, " +
			"or `openedge api-keys create`.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "delete_api_key", Description: "Revoke an API key at once and for good: whatever uses it stops sending data. Check last_used_at in list_api_keys first.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"key_id": propInt("From list_api_keys")}, []string{"key_id"})},
	}
}

func (s *mcpServer) apiKeyTool(name string, args map[string]interface{}) (string, bool, error) {
	if name != "list_api_keys" && name != "delete_api_key" {
		return "", false, nil
	}
	org := s.client.OrgID()
	if org <= 0 {
		return "", true, fmt.Errorf("org_id is required")
	}
	if name == "list_api_keys" {
		out, err := s.toolGet(apiKeysPath(org))
		return out, true, err
	}
	id := intArg(args, "key_id")
	if id <= 0 {
		return "", true, fmt.Errorf("key_id is required")
	}
	if _, err := s.client.RawDelete(apiKeyPath(org, id)); err != nil {
		return "", true, err
	}
	return fmt.Sprintf("Key %d revoked.", id), true, nil
}
