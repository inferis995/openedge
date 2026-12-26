package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
	"github.com/spf13/cobra"
)

// Commands that build a plant rather than read it: organization, site, area,
// decoders, users (gateways_edit.go and tags_edit.go have the rest). Each create
// prints the created object with --json, so a script can carry its id to the
// next step.

// ── openedge api ────────────────────────────────────────────────────────────

var apiCmd = &cobra.Command{
	Use:   "api <METHOD> <path> [json-body]",
	Short: "Call any API endpoint with the configured credentials",
	Long: `Calls the OpenEdge API with the URL, token and organization of the CLI
configuration and prints the JSON response. For what no command covers yet.

  openedge api GET /api/sites
  openedge api PUT /api/organizations/3/mfa-required '{"mfa_required":true}'`,
	Args: cobra.RangeArgs(2, 3),
	Run:  runAPI,
}

func runAPI(cmd *cobra.Command, args []string) {
	method := strings.ToUpper(args[0])
	path := args[1]
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var body []byte
	if len(args) == 3 {
		if !json.Valid([]byte(args[2])) {
			PrintError("the body is not valid JSON")
		}
		body = []byte(args[2])
	}
	ctype := ""
	if body != nil {
		ctype = "application/json"
	}
	data, err := GetClient().Do(method, path, body, ctype)
	if len(data) > 0 {
		printIndented(data)
	}
	if err != nil {
		PrintError("%v", err)
	}
}

func printIndented(data []byte) {
	var out bytes.Buffer
	if json.Indent(&out, data, "", "  ") == nil {
		fmt.Println(out.String())
		return
	}
	fmt.Println(string(data))
}

// printCreated prints a created object: as JSON with --json, else a line.
func printCreated(what string, obj map[string]interface{}) {
	if flagJSON {
		data, _ := json.MarshalIndent(obj, "", "  ")
		fmt.Println(string(data))
		return
	}
	PrintSuccess("%s %q created (id %v)", what, obj["name"], idOf(obj))
}

func idOf(obj map[string]interface{}) interface{} {
	if f, ok := obj["id"].(float64); ok {
		return int(f)
	}
	return obj["id"]
}

// printList prints id+name rows, or the JSON array with --json.
func printList(items []map[string]interface{}, extra ...string) {
	if flagJSON {
		data, _ := json.MarshalIndent(items, "", "  ")
		fmt.Println(string(data))
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	head := "ID\tNAME"
	for _, e := range extra {
		head += "\t" + strings.ToUpper(e)
	}
	_, _ = fmt.Fprintln(w, ColorBold+head+ColorReset)
	for _, it := range items {
		row := fmt.Sprintf("%v\t%v", idOf(it), it["name"])
		for _, e := range extra {
			row += fmt.Sprintf("\t%v", it[e])
		}
		_, _ = fmt.Fprintln(w, row)
	}
	_ = w.Flush()
}

// ── openedge orgs create ────────────────────────────────────────────────────

var orgsCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create an organization (global admin)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		var org map[string]interface{}
		if err := GetClient().Post("/api/organizations", map[string]interface{}{"name": args[0]}, &org); err != nil {
			PrintError("%v", err)
		}
		printCreated("Organization", org)
	},
}

// ── openedge sites ──────────────────────────────────────────────────────────

var sitesCmd = &cobra.Command{Use: "sites", Short: "Manage sites (the plants of an organization)"}

var sitesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the sites of the organization",
	Run: func(cmd *cobra.Command, args []string) {
		var items []map[string]interface{}
		if err := GetClient().Get("/api/sites", &items); err != nil {
			PrintError("%v", err)
		}
		printList(items, "org_id")
	},
}

var sitesCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a site in the organization given by --org",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		if client.OrgID() == 0 {
			PrintError("say which organization: --org <id> (or openedge config set org <id>)")
		}
		var site map[string]interface{}
		if err := client.Post("/api/sites", map[string]interface{}{"org_id": client.OrgID(), "name": args[0]}, &site); err != nil {
			PrintError("%v", err)
		}
		printCreated("Site", site)
	},
}

// ── openedge areas ──────────────────────────────────────────────────────────

var areasCmd = &cobra.Command{Use: "areas", Short: "Manage areas (the parts of a site)"}

var areasListSite int

var areasListCmd = &cobra.Command{
	Use:   "list",
	Short: "List areas, optionally of one site (--site)",
	Run: func(cmd *cobra.Command, args []string) {
		path := "/api/areas"
		if areasListSite > 0 {
			path += "?site_id=" + strconv.Itoa(areasListSite)
		}
		var items []map[string]interface{}
		if err := GetClient().Get(path, &items); err != nil {
			PrintError("%v", err)
		}
		printList(items, "site_id")
	},
}

var areasCreateCmd = &cobra.Command{
	Use:   "create <site-id> <name>",
	Short: "Create an area in a site",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		siteID, err := strconv.Atoi(args[0])
		if err != nil {
			PrintError("site-id must be a number")
		}
		var area map[string]interface{}
		if err := GetClient().Post("/api/areas", map[string]interface{}{"site_id": siteID, "name": args[1]}, &area); err != nil {
			PrintError("%v", err)
		}
		printCreated("Area", area)
	},
}

// ── openedge decoders ───────────────────────────────────────────────────────

var decodersCmd = &cobra.Command{Use: "decoders", Short: "MQTT payload decoders (presets, dry run)"}

var decodersPresetsCmd = &cobra.Command{
	Use:   "presets",
	Short: "List the shipped decoder presets",
	Run: func(cmd *cobra.Command, args []string) {
		var items []map[string]interface{}
		if err := GetClient().Get("/api/decoders/presets", &items); err != nil {
			PrintError("%v", err)
		}
		if !flagJSON {
			for _, it := range items {
				delete(it, "script")
			}
		}
		printList(items)
	},
}

var (
	decPreset   string
	decScript   string
	decPayload  string
	decEncoding string
	decTopic    string
)

var decodersTestCmd = &cobra.Command{
	Use:   "test",
	Short: "Decode one message with a preset or script; nothing is stored",
	Long: `Runs a decoder on one message and prints every reading it holds, with its
time. Nothing is stored or published.

  mosquitto_sub -h broker -t 'site/123/dataup/up' -C 1 > msg.txt
  openedge decoders test --preset mido --payload-file msg.txt --topic site/123/dataup/up`,
	Run: runDecodersTest,
}

func runDecodersTest(cmd *cobra.Command, args []string) {
	payload, err := os.ReadFile(decPayload)
	if err != nil {
		PrintError("--payload-file: %v", err)
	}
	body := map[string]interface{}{
		"payload":          strings.TrimRight(string(payload), "\r\n"),
		"payload_encoding": decEncoding,
		"topic":            decTopic,
	}
	if decScript != "" {
		script, err := os.ReadFile(decScript)
		if err != nil {
			PrintError("--script-file: %v", err)
		}
		body["script"] = string(script)
	} else {
		body["preset"] = decPreset
	}
	var res map[string]interface{}
	if err := GetClient().Post("/api/decoders/test", body, &res); err != nil {
		PrintError("%v", err)
	}
	data, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(data))
	if e, _ := res["error"].(string); e != "" {
		os.Exit(1)
	}
}

// ── openedge users ──────────────────────────────────────────────────────────

var usersCmd = &cobra.Command{Use: "users", Short: "Manage users"}

var usersListCmd = &cobra.Command{
	Use:   "list",
	Short: "List users",
	Run: func(cmd *cobra.Command, args []string) {
		var items []map[string]interface{}
		if err := GetClient().Get("/api/users", &items); err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			data, _ := json.MarshalIndent(items, "", "  ")
			fmt.Println(string(data))
			return
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, ColorBold+"ID\tUSERNAME\tROLE\tORG\tSEES"+ColorReset)
		for _, u := range items {
			org := "global"
			if u["org_id"] != nil {
				org = fmt.Sprint(idOf(map[string]interface{}{"id": u["org_id"]}))
			}
			_, _ = fmt.Fprintf(w, "%v\t%v\t%v\t%s\t%s\n", idOf(u), u["username"], u["role"], org, limitsOf(u))
		}
		_ = w.Flush()
	},
}

// limitsOf says in words what a user is limited to.
func limitsOf(u map[string]interface{}) string {
	var parts []string
	for _, k := range []struct{ key, name string }{{"site_ids", "sites"}, {"area_ids", "areas"}} {
		if ids, _ := u[k.key].([]interface{}); len(ids) > 0 {
			names := make([]string, len(ids))
			for i, id := range ids {
				names[i] = fmt.Sprint(id)
			}
			parts = append(parts, k.name+" "+strings.Join(names, ","))
		}
	}
	if len(parts) == 0 {
		return "everything"
	}
	return strings.Join(parts, "; ")
}

var (
	userSites    []int
	userAreas    []int
	userAll      bool
	userName     string
	userPassword string
	userRole     string
	userFullName string
)

var usersCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a user in the organization given by --org",
	Long: `Creates a user. role "user" is read-only (dashboards, trends, alarms,
acknowledging alarms); "admin" manages that organization only. The password
must be at least 12 characters; the user changes it from the profile page.

--site and --area limit the account to some sites or areas: it sees and
commands only the tags, values, alarms and synoptics of those. Orders,
maintenance, quality and registers stay the organization's
(docs/getting-started/ROLES_AND_ONBOARDING.md).

  openedge users create --org 2 --username mario.rossi --password '<12+ chars>' --role user
  openedge users create --org 2 --username linea1 --password '<12+ chars>' --site 1 --area 3`,
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		if client.OrgID() == 0 {
			PrintError("say which organization: --org <id>. A user without one is a global admin")
		}
		body := map[string]interface{}{
			"username": userName, "password": userPassword, "role": userRole,
			"full_name": userFullName, "org_id": client.OrgID(),
			"site_ids": append([]int{}, userSites...), "area_ids": append([]int{}, userAreas...),
		}
		var u map[string]interface{}
		if err := client.Post("/api/users", body, &u); err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			data, _ := json.MarshalIndent(u, "", "  ")
			fmt.Println(string(data))
			return
		}
		PrintSuccess("User %s created (role %s, organization %d)", userName, userRole, client.OrgID())
	},
}

// userID is the id of a user given by name or by id.
func userID(client *api.Client, arg string) int {
	if id, err := strconv.Atoi(arg); err == nil {
		return id
	}
	return userOf(client, arg).ID
}

type userRow struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	FullName string `json:"full_name"`
	OrgID    *int   `json:"org_id"`
}

// userOf is the user given by name or by id.
func userOf(client *api.Client, arg string) userRow {
	var items []userRow
	if err := client.Get("/api/users", &items); err != nil {
		PrintError("%v", err)
	}
	for _, u := range items {
		if strings.EqualFold(u.Username, arg) || strconv.Itoa(u.ID) == arg {
			return u
		}
	}
	PrintError("no user %q (see: openedge users list)", arg)
	return userRow{}
}

var usersLimitCmd = &cobra.Command{
	Use: "limit <username|id>", Short: "Limit an account to some sites or areas, or lift its limits", Args: cobra.ExactArgs(1),
	Long: `Says which sites and areas an account sees and commands, in place of what it had.
With both, only the given areas of the given sites. It takes effect at once on
the pages already open. --all lifts the limits: the account sees the whole
organization.

  openedge users limit mario.rossi --site 1 --site 2
  openedge users limit mario.rossi --area 3
  openedge users limit mario.rossi --all`,
	Run: func(cmd *cobra.Command, args []string) {
		if userAll == (len(userSites)+len(userAreas) > 0) {
			PrintError("say either --site/--area or --all")
		}
		client := GetClient()
		u := userOf(client, args[0])
		// The API replaces the name and the organization with what it is given.
		body := map[string]interface{}{
			"full_name": u.FullName, "org_id": u.OrgID,
			"site_ids": append([]int{}, userSites...), "area_ids": append([]int{}, userAreas...),
		}
		var out map[string]interface{}
		if err := client.Put(fmt.Sprintf("/api/users/%d", u.ID), body, &out); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("%s now sees: %s", u.Username, limitsOf(out))
	},
}

var usersUnlockCmd = &cobra.Command{
	Use: "unlock <username|id>", Short: "Unlock an account locked by failed logins", Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		if err := client.Post(fmt.Sprintf("/api/users/%d/unlock", userID(client, args[0])), nil, nil); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("%s can log in again", args[0])
	},
}

var usersResetMFACmd = &cobra.Command{
	Use: "reset-mfa <username|id>", Short: "Turn off two-step verification for who lost the phone and the recovery codes", Args: cobra.ExactArgs(1),
	Long: `Turns two-step verification off and ends the user's sessions. Make sure that it
is really this person asking: until they set it up again, the password is enough.
Where the organization requires it, the next login asks for it.`,
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		if err := client.Request("DELETE", fmt.Sprintf("/api/users/%d/mfa", userID(client, args[0])), nil, nil); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("%s can log in with the password and set two-step verification up again", args[0])
	},
}

func init() {
	orgsCmd.AddCommand(orgsCreateCmd)

	sitesCmd.AddCommand(sitesListCmd, sitesCreateCmd)

	areasListCmd.Flags().IntVar(&areasListSite, "site", 0, "Only the areas of this site")
	areasCmd.AddCommand(areasListCmd, areasCreateCmd)

	decodersTestCmd.Flags().StringVar(&decPreset, "preset", "", "Preset id (see: openedge decoders presets)")
	decodersTestCmd.Flags().StringVar(&decScript, "script-file", "", "A decode(msg) script instead of a preset")
	decodersTestCmd.Flags().StringVar(&decPayload, "payload-file", "", "File holding the message (required)")
	decodersTestCmd.Flags().StringVar(&decEncoding, "encoding", "text", "How the file holds it: text, hex or base64")
	decodersTestCmd.Flags().StringVar(&decTopic, "topic", "", "Topic the message came on (some presets read it)")
	_ = decodersTestCmd.MarkFlagRequired("payload-file")
	decodersCmd.AddCommand(decodersPresetsCmd, decodersTestCmd)

	usersCreateCmd.Flags().StringVar(&userName, "username", "", "Username (required)")
	usersCreateCmd.Flags().StringVar(&userPassword, "password", "", "Initial password, 12+ characters (required)")
	usersCreateCmd.Flags().StringVar(&userRole, "role", "user", "user (read-only) or admin (of the organization)")
	usersCreateCmd.Flags().StringVar(&userFullName, "full-name", "", "Full name")
	for _, f := range []string{"username", "password"} {
		_ = usersCreateCmd.MarkFlagRequired(f)
	}
	for _, c := range []*cobra.Command{usersCreateCmd, usersLimitCmd} {
		c.Flags().IntSliceVar(&userSites, "site", nil, "Only this site (repeatable)")
		c.Flags().IntSliceVar(&userAreas, "area", nil, "Only this area (repeatable)")
	}
	usersLimitCmd.Flags().BoolVar(&userAll, "all", false, "No limits: the whole organization")
	usersCmd.AddCommand(usersListCmd, usersCreateCmd, usersLimitCmd, usersUnlockCmd, usersResetMFACmd)

	rootCmd.AddCommand(apiCmd, sitesCmd, areasCmd, decodersCmd, usersCmd)
}
