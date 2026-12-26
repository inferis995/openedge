package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

var tagsCmd = &cobra.Command{
	Use:   "tags",
	Short: "Manage tags and their values",
}

var tagsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List tags, a page at a time",
	Long: `Lists the tags the filters select, a page at a time, and says how many there
are.

  openedge tags list --gateway 3
  openedge tags list -q pressure --area 2
  openedge tags list --forced
  openedge tags list --in-alarm
  openedge tags set $(openedge tags list --gateway 3 --ids) --scan-rate-ms 500`,
	Args: cobra.NoArgs,
	Run:  runTagsList,
}

var tagsGetCmd = &cobra.Command{
	Use:   "get <tag>",
	Short: "Show a tag: its value now and all its settings",
	Long:  "Shows a tag: its value now and all its settings.\n\n" + tagsHelp,
	Args:  cobra.ExactArgs(1),
	Run:   runTagsGet,
}

var tagsValuesCmd = &cobra.Command{
	Use:   "values [tag...]",
	Short: "Show current values, with their quality and the reason",
	Long: `Shows the current value of the tags named, or of those the filters select. A
value that is not good comes with the reason; a bad one is the last good one, not
the present one.

  openedge tags values 12 temperature
  openedge tags values --gateway 3
  openedge tags values --not-good`,
	Run: runTagsValues,
}

var tagsWriteCmd = &cobra.Command{
	Use:   "write <tag> <value>",
	Short: "Write a value to a tag, in engineering units, and wait for the device",
	Long: `Writes a value to the device and waits until it confirms, twenty seconds at most.
The value is in engineering units, as the tag shows it. A negative value goes
after "--".

  openedge tags write 12 21.5
  openedge tags write 12 -- -5

Exit codes: 0 the device confirmed; 3 sent, but not confirmed in time: the
value may have arrived, read it back; 4 not written: refused by a rule, by the
tag's settings or by the device; 1 any other failure; 2 a wrong command line.`,
	Args: cobra.ExactArgs(2),
	Run:  runTagsWrite,
}

var (
	tagsFilter   tagFilter
	tagsDisabled bool
	tagsForced   bool
	tagsStored   bool
	tagsAlarms   bool
	tagsInAlarm  bool
	tagsOnlyIDs  bool
	tagsNotGood  bool
)

func init() {
	for _, c := range []*cobra.Command{tagsListCmd, tagsValuesCmd} {
		f := c.Flags()
		f.IntVar(&tagsFilter.gateway, "gateway", 0, "Only the tags of this gateway")
		f.IntVar(&tagsFilter.area, "area", 0, "Only the tags of this area")
		f.StringVarP(&tagsFilter.search, "search", "q", "", "Text in the name, the address or the description")
		f.StringVar(&tagsFilter.dataType, "type", "", "Only this data type: "+strings.Join(models.DataTypeNames(), ", "))
		f.StringVar(&tagsFilter.driver, "driver", "", "Only the tags of gateways with this driver: "+strings.Join(models.DriverTypes(), ", "))
		f.BoolVar(&tagsDisabled, "disabled", false, "Only the tags switched off")
		f.BoolVar(&tagsForced, "forced", false, "Only the tags with a forced value")
		f.BoolVar(&tagsStored, "historized", false, "Only the tags with a history")
		f.BoolVar(&tagsAlarms, "with-alarms", false, "Only the tags with alarms configured")
		f.BoolVar(&tagsInAlarm, "in-alarm", false, "Only the tags in alarm now")
		f.IntVar(&tagsFilter.limit, "limit", 100, "Tags per page, at most 1000")
		f.IntVar(&tagsFilter.offset, "offset", 0, "Tags to skip")
	}
	tagsListCmd.Flags().BoolVar(&tagsOnlyIDs, "ids", false, "Print only the ids, to pass them to another command")
	tagsValuesCmd.Flags().BoolVar(&tagsNotGood, "not-good", false, "Only the values that are not good")

	tagsHistoryCmd := newHistoryQueryCmd("history <tag>...")
	tagsHistoryCmd.Short += " (the same as: openedge history query)"
	tagsCmd.AddCommand(tagsListCmd, tagsGetCmd, tagsValuesCmd, tagsWriteCmd, tagsHistoryCmd)
}

// filterFlags is the filter the flags ask for.
func filterFlags() *tagFilter {
	f := tagsFilter
	f.is = map[string]bool{}
	if tagsDisabled {
		f.is["enabled"] = false
	}
	for name, asked := range map[string]bool{"forced": tagsForced, "historize": tagsStored, "alarms": tagsAlarms, "in_alarm": tagsInAlarm} {
		if asked {
			f.is[name] = true
		}
	}
	return &f
}

// tagID is the tag named on the command line (tagref.go).
func tagID(arg string) int { return tagIDs([]string{arg})[0] }

func tagIDs(args []string) []int {
	ids, err := resolveTags(context.Background(), GetClient(), args)
	if err != nil {
		PrintError("%v", err)
	}
	return ids
}

// printTable prints rows in columns; the cells of a row are separated by tabs.
func printTable(head string, rows []string) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, ColorBold+head+ColorReset)
	for _, r := range rows {
		_, _ = fmt.Fprintln(w, r)
	}
	_ = w.Flush()
}

// printPage says which part of a list was shown and how to see the next, away
// from the output a program reads.
func printPage(shown, offset, total int) {
	if total < 0 {
		return
	}
	text := fmt.Sprintf("%d of %d", shown, total)
	if next := offset + shown; shown > 0 && next < total {
		text += fmt.Sprintf(". The next page: --offset %d", next)
	}
	_, _ = fmt.Fprintln(os.Stderr, text)
}

func runTagsList(cmd *cobra.Command, args []string) {
	f := filterFlags()
	tags, total, err := listTags(GetClient(), f)
	if err != nil {
		PrintError("%v", err)
	}
	defer printPage(len(tags), f.offset, total)
	if tagsOnlyIDs {
		for i := range tags {
			fmt.Println(tags[i].ID)
		}
		return
	}
	if flagJSON {
		_ = printJSON(tags)
		return
	}
	rows := make([]string, len(tags))
	for i := range tags {
		t := &tags[i]
		rows[i] = fmt.Sprintf("%d\t%d\t%s\t%s\t%s\t%s\t%s", t.ID, t.GatewayID, t.Alias, t.Code, t.DataType, t.EuUnit, tagState(t))
	}
	printTable("ID\tGATEWAY\tALIAS\tADDRESS\tTYPE\tUNIT\tSTATE", rows)
}

func tagState(t *models.Tag) string {
	_, forced := t.Forced(time.Now())
	switch {
	case !t.Enabled:
		return "off"
	case forced:
		return "forced"
	}
	return "on"
}

// tagWithValue is a tag as "tags get" and the MCP tool get_tag give it.
type tagWithValue struct {
	models.Tag
	Current *tagNow `json:"current"`
}

func readTag(c *api.Client, id int) (*tagWithValue, error) {
	t, err := getTag(c, id)
	if err != nil {
		return nil, err
	}
	values, err := currentValues(c, []models.Tag{t})
	if err != nil {
		return nil, err
	}
	out := &tagWithValue{Tag: t}
	if len(values) == 1 {
		out.Current = &values[0]
	}
	return out, nil
}

func runTagsGet(cmd *cobra.Command, args []string) {
	t, err := readTag(GetClient(), tagID(args[0]))
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		_ = printJSON(t)
		return
	}
	writeTag(os.Stdout, t)
}

// writeTag shows a tag: its value, then every setting under the name of its
// flag.
func writeTag(out io.Writer, t *tagWithValue) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	line := func(name string, v interface{}) { _, _ = fmt.Fprintf(w, "%s\t%v\n", name, v) }
	line("Tag", fmt.Sprintf("%s (id %d, gateway %d, revision %d)", t.Alias, t.ID, t.GatewayID, t.Rev))
	if v := t.Current; v != nil {
		line("Value", v.text())
		line("Quality", whyText(v.Quality, v.Reason))
		if v.Time != nil {
			line("Time", v.Time.Local().Format("2006-01-02 15:04:05"))
		}
	}
	if value, forced := t.Forced(time.Now()); forced {
		until := "until somebody lifts it"
		if t.ForcedUntil != nil {
			until = "until " + t.ForcedUntil.Local().Format("2006-01-02 15:04")
		}
		line("Forced", fmt.Sprintf("%s by %s, %s: %s", value, t.ForcedBy, until, t.ForcedReason))
	}
	raw, _ := json.Marshal(t.Tag)
	var fields map[string]interface{}
	_ = json.Unmarshal(raw, &fields)
	for i := range tagFields {
		f := &tagFields[i]
		line("  "+f.flag(), f.text(fields[f.name]))
	}
	_ = w.Flush()
}

func runTagsValues(cmd *cobra.Command, args []string) {
	client, f := GetClient(), filterFlags()
	var values []tagNow
	var err error
	total := -1
	if len(args) > 0 {
		values, err = namedValues(client, tagIDs(args))
	} else {
		values, total, err = filteredValues(client, f, tagsNotGood)
	}
	if err != nil {
		PrintError("%v", err)
	}
	defer printPage(len(values), f.offset, total)
	if flagJSON {
		_ = printJSON(values)
		return
	}
	rows := make([]string, len(values))
	for i := range values {
		v := &values[i]
		at := "-"
		if v.Time != nil {
			at = v.Time.Local().Format("2006-01-02 15:04:05")
		}
		color := ColorRed
		switch v.Quality {
		case "good":
			color = ColorGreen
		case "uncertain":
			color = ColorYellow
		}
		rows[i] = fmt.Sprintf("%d\t%s\t%s\t%s\t%s%s%s", v.TagID, v.Alias, v.text(), at, color, whyText(v.Quality, v.Reason), ColorReset)
	}
	printTable("ID\tALIAS\tVALUE\tTIME\tQUALITY", rows)
}

// typedValue reads a value typed on the command line: a number, true or false,
// or else text. A number goes as it was typed, whatever its length.
func typedValue(s string) interface{} {
	if s != "" && (s[0] == '-' || s[0] >= '0' && s[0] <= '9') && json.Valid([]byte(s)) {
		return json.Number(s)
	}
	switch strings.ToLower(s) {
	case "true":
		return true
	case "false":
		return false
	}
	return s
}

func runTagsWrite(cmd *cobra.Command, args []string) {
	orderAndExit(fmt.Sprintf("/api/tags/%d/write", tagID(args[0])), map[string]interface{}{"value": typedValue(args[1])})
}

// orderAndExit sends a write or a release, says what became of it and leaves
// with the code that says it to a script.
func orderAndExit(path string, body interface{}) {
	answer, text, exit := writeOutcome(GetClient().RawPost(path, body))
	switch {
	case flagJSON && answer != nil:
		printIndented(answer)
	case exit == 0:
		PrintSuccess("%s", text)
	case exit == exitNotConfirmed:
		PrintWarning("%s", text)
	default:
		_, _ = fmt.Fprintf(os.Stderr, "%sError: %s%s\n", ColorRed, text, ColorReset)
	}
	if exit != 0 {
		os.Exit(exit)
	}
}
