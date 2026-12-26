package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// Commands that change a tag: its settings (tag_fields.go), its value forced by
// hand, its earlier configurations.

var (
	tagCreateGateway int
	tagCreateSet     map[string]interface{}
	tagSet           map[string]interface{}
	tagSetRev        int
	tagDeleteForce   bool
	tagRevLimit      int
	tagForceReason   string
	tagForceMinutes  int
	tagAlarmsSet     string
)

var tagsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a tag on a gateway",
	Long: `Creates a tag. --gateway, --alias, --code and --data-type are required; the
other settings have their usual values unless given.

  openedge tags create --gateway 3 --alias Pressure --code 40001 --data-type INT \
    --scaling-enabled --scaling-raw-max 27648 --scaling-eu-max 10 --eu-unit bar --historize
  openedge tags create --gateway 3 --alias State --code DB10.DBW4 --data-type INT \
    --value-labels '0=Stopped;1=Running;2=Fault' --write-access none

For many tags at once use a sheet: openedge tags export, openedge tags import.`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		tagCreateSet["gateway_id"] = tagCreateGateway
		raw, err := GetClient().RawPost("/api/tags", tagCreateSet)
		printTag("created", raw, err)
	},
}

var tagsSetCmd = &cobra.Command{
	Use:   "set <tag>...",
	Short: "Change the settings of one or more tags; what is not given stays as it is",
	Long: `Changes the settings given and leaves the others. With several tags all of them
change, or none; their name and address are changed one at a time.

  openedge tags set 12 --scan-rate-ms 500 --stale-after-s 60
  openedge tags set 12 --scan-rate-ms none
  openedge tags set 12 13 14 --historize --historize-deadband 0.5
  openedge tags set $(openedge tags list --gateway 3 --ids) --write-access admin

"none" takes a setting away where it can be empty. With --rev the change is
refused when somebody else changed the tag after that revision (shown by
"tags get").`,
	Args: cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		if len(tagSet) == 0 {
			PrintError("nothing to change: give at least one setting (openedge tags set --help)")
		}
		changeTags(tagIDs(args), tagSet, tagSetRev)
	},
}

func switchTags(use, short string, on bool) *cobra.Command {
	return &cobra.Command{Use: use + " <tag>...", Short: short, Args: cobra.MinimumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			changeTags(tagIDs(args), map[string]interface{}{"enabled": on}, 0)
		}}
}

// updateTags gives the same settings to tags: to one by its own endpoint, which
// also takes its name and the revision the change was made on, to more all
// together or none.
func updateTags(c *api.Client, ids []int, set map[string]interface{}, rev int) ([]byte, error) {
	if len(ids) == 1 {
		if rev > 0 {
			set = maps.Clone(set)
			set["rev"] = rev
		}
		return c.RawPut(fmt.Sprintf("/api/tags/%d", ids[0]), set)
	}
	if rev > 0 {
		return nil, errors.New("a revision belongs to one tag: change them one at a time")
	}
	return c.RawPut("/api/tags/bulk", map[string]interface{}{"ids": ids, "set": set})
}

func changeTags(ids []int, set map[string]interface{}, rev int) {
	raw, err := updateTags(GetClient(), ids, set, rev)
	if len(ids) == 1 || err != nil || flagJSON {
		printTag("changed", raw, err)
		return
	}
	PrintSuccess("%d tags changed", len(ids))
}

// printTag reports a request that answers with the tag: "Tag X" and what was
// done to it.
func printTag(done string, raw []byte, err error) {
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		printIndented(raw)
		return
	}
	var t models.Tag
	_ = json.Unmarshal(raw, &t)
	PrintSuccess("Tag %q (id %d) %s: revision %d", t.Alias, t.ID, done, t.Rev)
}

// tagUse is a place that uses a tag.
type tagUse struct {
	Kind string `json:"kind"`
	ID   int    `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

func (u tagUse) String() string {
	s := strings.ReplaceAll(u.Kind, "_", " ") + " " + u.Name
	if u.ID > 0 {
		s += fmt.Sprintf(" (id %d)", u.ID)
	}
	return s
}

// tagRemoval is what a deletion did: the tags gone, the ones left because
// something uses them, the ones a legal hold keeps.
type tagRemoval struct {
	Deleted []int `json:"deleted"`
	InUse   []struct {
		ID    int      `json:"id"`
		Alias string   `json:"alias"`
		Uses  []tagUse `json:"uses"`
	} `json:"in_use"`
	Held []struct {
		ID    int    `json:"id"`
		Alias string `json:"alias"`
		Hold  string `json:"hold"`
	} `json:"held"`
}

func deleteTags(c *api.Client, ids []int, force bool) ([]byte, error) {
	return c.RawPost("/api/tags/bulk-delete", map[string]interface{}{"ids": ids, "force": force})
}

var tagsDeleteCmd = &cobra.Command{
	Use:   "delete <tag>...",
	Short: "Delete tags with their history",
	Long: `Deletes tags and everything stored in their history. A tag used by something
(a synoptic, an alarm, a recipe) is not deleted: the command says where it is
used, and --force deletes it all the same. A tag whose history is under a legal
hold is never deleted. To stop reading a tag and keep its history use
"tags disable".`,
	Args: cobra.MinimumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		ids := tagIDs(args)
		slices.Sort(ids)
		ids = slices.Compact(ids)
		raw, err := deleteTags(GetClient(), ids, tagDeleteForce)
		var out tagRemoval
		if err == nil {
			err = json.Unmarshal(raw, &out)
		}
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(string(raw))
		} else {
			out.print()
		}
		switch missing := len(ids) - len(out.Deleted) - len(out.InUse) - len(out.Held); {
		case missing > 0:
			PrintError("%d of the tags named are not there", missing)
		case len(out.InUse) > 0:
			PrintError("%d tags are in use: add --force to delete them all the same", len(out.InUse))
		case len(out.Held) > 0:
			PrintError("%d tags are under a legal hold", len(out.Held))
		}
	},
}

func (r *tagRemoval) print() {
	if len(r.Deleted) > 0 {
		PrintSuccess("%d tags deleted: %s", len(r.Deleted), joinIDs(r.Deleted))
	}
	for _, t := range r.InUse {
		PrintWarning("Tag %q (id %d) not deleted: it is used by", t.Alias, t.ID)
		for _, u := range t.Uses {
			fmt.Println("  " + u.String())
		}
	}
	for _, t := range r.Held {
		PrintWarning("Tag %q (id %d) not deleted: its history is under the legal hold %q", t.Alias, t.ID, t.Hold)
	}
}

var tagsUsageCmd = &cobra.Command{
	Use:   "usage <tag>",
	Short: "Show what uses a tag: synoptics, alarms, rules, recipes",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		var uses []tagUse
		if err := GetClient().Get(fmt.Sprintf("/api/tags/%d/usage", tagID(args[0])), &uses); err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			_ = printJSON(uses)
			return
		}
		if len(uses) == 0 {
			fmt.Println("Nothing uses this tag.")
		}
		for _, u := range uses {
			fmt.Println(u.String())
		}
	},
}

// tagRevision is one change of a tag's configuration.
type tagRevision struct {
	Rev      int             `json:"rev"`
	Action   string          `json:"action"`
	At       time.Time       `json:"at"`
	Username string          `json:"username"`
	Source   string          `json:"source"`
	Changes  []tagChange     `json:"changes"`
	Tag      json.RawMessage `json:"tag,omitempty"`
}

type tagChange struct {
	Field string          `json:"field"`
	Old   json.RawMessage `json:"old"`
	New   json.RawMessage `json:"new"`
}

func (r *tagRevision) text() string {
	if len(r.Changes) == 0 {
		return r.Action
	}
	var out []string
	for _, c := range r.Changes {
		// Who forced a value and when is who made the revision and when.
		if c.Field != "forced_by" && c.Field != "forced_at" {
			out = append(out, fmt.Sprintf("%s: %s → %s", c.Field, changeText(c.Old), changeText(c.New)))
		}
	}
	return strings.Join(out, ", ")
}

func changeText(v json.RawMessage) string {
	var t time.Time
	switch {
	case string(v) == "null":
		return "none"
	case len(v) > 20 && json.Unmarshal(v, &t) == nil:
		return t.Local().Format(time.DateTime)
	}
	return string(v)
}

var tagsRevisionsCmd = &cobra.Command{
	Use:   "revisions <tag>",
	Short: "Show who changed a tag's settings, when and how",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		var revs []tagRevision
		if err := GetClient().Get(fmt.Sprintf("/api/tags/%d/revisions?limit=%d", tagID(args[0]), tagRevLimit), &revs); err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			_ = printJSON(revs)
			return
		}
		rows := make([]string, len(revs))
		for i := range revs {
			r := &revs[i]
			rows[i] = fmt.Sprintf("%d\t%s\t%s\t%s\t%s", r.Rev, r.At.Local().Format("2006-01-02 15:04:05"), r.Username, r.Source, r.text())
		}
		printTable("REVISION\tTIME\tUSER\tTHROUGH\tCHANGES", rows)
	},
}

var tagsRestoreCmd = &cobra.Command{
	Use:   "restore <tag> <revision>",
	Short: "Go back to an earlier revision of a tag's settings",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		rev, err := strconv.Atoi(args[1])
		if err != nil {
			PrintError("%q is not a revision: see openedge tags revisions %s", args[1], args[0])
		}
		raw, err := GetClient().RawPost(fmt.Sprintf("/api/tags/%d/revisions/%d/restore", tagID(args[0]), rev), nil)
		printTag(fmt.Sprintf("set as in revision %d", rev), raw, err)
	},
}

var tagsForceCmd = &cobra.Command{
	Use:   "force <tag> <value>",
	Short: "Put a value in place of the device's, for a sensor out of order",
	Long: `Everybody sees the value given in place of the device's, as good, with the reason
"a person forced this value": alarms, rules and calculations use it. The device is
not written. --reason is required; with --minutes the device's value comes back by
itself, without it stays until "tags unforce".

  openedge tags force 12 21.5 --reason "probe being replaced" --minutes 120`,
	Args: cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawPut(fmt.Sprintf("/api/tags/%d/force", tagID(args[0])),
			map[string]interface{}{"value": typedValue(args[1]), "reason": tagForceReason, "minutes": tagForceMinutes})
		done := "forced until somebody lifts it"
		if tagForceMinutes > 0 {
			done = fmt.Sprintf("forced for %d minutes", tagForceMinutes)
		}
		printTag(done, raw, err)
	},
}

var tagsUnforceCmd = &cobra.Command{
	Use:   "unforce <tag>",
	Short: "Go back to the device's value",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawDelete(fmt.Sprintf("/api/tags/%d/force", tagID(args[0])))
		printTag("shows the device's value again", raw, err)
	},
}

var tagsAlarmsCmd = &cobra.Command{
	Use:   "alarms <tag>",
	Short: "Show or replace a tag's alarms",
	Long: `Shows the alarms of a tag. --set replaces all of them: give the whole list, with
the id of those to keep.

alarm_type is high, high_high, low, low_low, bool_true, bool_false, comm_loss (no
good reading for delay_seconds) or frozen (no change for delay_seconds); severity
is info, warning or critical.

  openedge tags alarms 12
  openedge tags alarms 12 --set '[{"alarm_type":"high","threshold":90,"severity":"critical","message":"Too hot","deadband":2}]'`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		client, path := GetClient(), fmt.Sprintf("/api/tags/%d/alarms", tagID(args[0]))
		if tagAlarmsSet != "" {
			if !json.Valid([]byte(tagAlarmsSet)) {
				PrintError("--set is not a JSON array")
			}
			if _, err := client.RawPut(path, json.RawMessage(tagAlarmsSet)); err != nil {
				PrintError("%v", err)
			}
		}
		raw, err := client.RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		printIndented(raw)
	},
}

func init() {
	tagsCreateCmd.Flags().SortFlags = false
	tagsCreateCmd.Flags().IntVar(&tagCreateGateway, "gateway", 0, "The gateway that reads it")
	tagCreateSet = fieldFlags(tagsCreateCmd.Flags(), tagFields)
	for _, f := range []string{"gateway", "alias", "code", "data-type"} {
		_ = tagsCreateCmd.MarkFlagRequired(f)
	}

	tagsSetCmd.Flags().SortFlags = false
	tagSet = fieldFlags(tagsSetCmd.Flags(), tagFields)
	tagsSetCmd.Flags().IntVar(&tagSetRev, "rev", 0, "The revision the change was made on")

	tagsDeleteCmd.Flags().BoolVar(&tagDeleteForce, "force", false, "Delete the tag even if it is used")
	tagsRevisionsCmd.Flags().IntVar(&tagRevLimit, "limit", 20, "How many, at most 500")
	tagsForceCmd.Flags().StringVar(&tagForceReason, "reason", "", "Why, for whoever sees the forced value (required)")
	tagsForceCmd.Flags().IntVar(&tagForceMinutes, "minutes", 0, "Minutes until the device's value comes back; 0: until somebody lifts it")
	_ = tagsForceCmd.MarkFlagRequired("reason")
	tagsAlarmsCmd.Flags().StringVar(&tagAlarmsSet, "set", "", "The new alarms, as a JSON array")

	tagsCmd.AddCommand(tagsCreateCmd, tagsSetCmd,
		switchTags("enable", "Read tags again", true),
		switchTags("disable", "Stop reading tags and keep them with their history", false),
		tagsDeleteCmd, tagsUsageCmd, tagsRevisionsCmd, tagsRestoreCmd, tagsForceCmd, tagsUnforceCmd, tagsAlarmsCmd)
}
