package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

var tagsCmd = &cobra.Command{
	Use:   "tags",
	Short: "Tags: list, last values, write, history",
}

var tagsGateway int

func init() {
	list := &cobra.Command{
		Use:   "list",
		Short: "Tags with their last value",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return runTags(cmd, false) },
	}
	shadows := &cobra.Command{
		Use:   "shadows",
		Short: "Last value of the tags, and where it comes from: live, or the history",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return runTags(cmd, true) },
	}
	for _, c := range []*cobra.Command{list, shadows} {
		c.Flags().IntVar(&tagsGateway, "gateway", 0, "Only the tags of this gateway")
	}
	get := &cobra.Command{
		Use:     "get <tag>",
		Short:   "Last value of a tag",
		Long:    "Last value of a tag: quality, age, and whether it is live or read from the history.\n\n" + tagsHelp,
		Example: "  openedge tags get temperatura",
		Args:    cobra.ExactArgs(1),
		RunE:    runTagsGet,
	}
	write := &cobra.Command{
		Use:   "write <tag> <value>",
		Short: "Write a value to a tag",
		Long: "Write a value to a tag: a number, true or false, or a text. A negative number goes\nafter two dashes: openedge tags write 43 -- -5\n\n" +
			tagsHelp,
		Args: cobra.ExactArgs(2),
		RunE: runTagsWrite,
	}
	history := newHistoryQueryCmd("history <tag>...")
	history.Short += " (the same as: openedge history query)"
	tagsCmd.AddCommand(list, get, write, history, shadows)
}

// tagInfo is a tag as /api/tags lists it.
type tagInfo struct {
	ID          int                `json:"id"`
	GatewayID   int                `json:"gateway_id"`
	Code        string             `json:"code"`
	Alias       string             `json:"alias"`
	DataType    string             `json:"data_type"`
	Unit        string             `json:"eu_unit"`
	Historize   bool               `json:"historize"`
	ValueLabels models.ValueLabels `json:"value_labels"`
}

func (t *tagInfo) name() string {
	if t.Alias != "" {
		return t.Alias
	}
	return t.Code
}

// tagShadow is the last value of a tag. Quality 64 marks one that is no
// longer live: qualityWord calls it uncertain.
type tagShadow struct {
	TagID   int         `json:"tag_id"`
	Value   interface{} `json:"value"`
	Quality int         `json:"quality"`
	TS      int64       `json:"ts"` // epoch ms, 0: none
	Source  string      `json:"source"`
}

// text is the value as a person reads it.
func (s *tagShadow) text(labels models.ValueLabels, unit string) string {
	switch v := s.Value.(type) {
	case nil:
		return "-"
	case float64:
		if name := stateName(labels, v); name != "" {
			return name + " (" + plain(v) + ")"
		}
		return withUnit(plain(v), unit)
	case bool:
		n := 0.0
		if v {
			n = 1
		}
		if name := stateName(labels, n); name != "" {
			return name + " (" + strconv.FormatBool(v) + ")"
		}
	}
	return withUnit(fmt.Sprint(s.Value), unit)
}

func (s *tagShadow) age() string {
	if s.TS <= 0 {
		return "never"
	}
	return ago(s.TS) + " ago"
}

func (s *tagShadow) quality() string {
	if s.Value == nil || s.TS <= 0 {
		return "none"
	}
	return paint(qualityColor(s.Quality), qualityWord(s.Quality))
}

func runTags(cmd *cobra.Command, lastValues bool) error {
	ctx, client := cmd.Context(), GetClient()
	filter := ""
	if tagsGateway > 0 {
		filter = "?gateway_id=" + strconv.Itoa(tagsGateway)
	}
	var tags []tagInfo
	var shadows []tagShadow
	tagsData, err := fetchInto(ctx, client, "/api/tags"+filter, &tags)
	if err != nil {
		return err
	}
	if flagJSON && !lastValues {
		return rawJSON(cmd.OutOrStdout(), tagsData)
	}
	shadowsData, err := fetchInto(ctx, client, "/api/tags/shadows"+filter, &shadows)
	if err != nil {
		return err
	}
	if flagJSON {
		return rawJSON(cmd.OutOrStdout(), shadowsData)
	}
	printTags(cmd.OutOrStdout(), tags, shadows)
	return nil
}

func printTags(w io.Writer, tags []tagInfo, shadows []tagShadow) {
	last := map[int]*tagShadow{}
	for i := range shadows {
		last[shadows[i].TagID] = &shadows[i]
	}
	t := newTable(">ID", ">GATEWAY", "NAME", "CODE", "TYPE", ">VALUE", "QUALITY", ">READ", "SOURCE")
	for i := range tags {
		tag := &tags[i]
		s := last[tag.ID]
		if s == nil {
			s = &tagShadow{}
		}
		t.row(strconv.Itoa(tag.ID), strconv.Itoa(tag.GatewayID), tag.name(), tag.Code, tag.DataType, s.text(tag.ValueLabels, tag.Unit), s.quality(), s.age(), s.Source)
	}
	t.write(w, "")
}

func fetchShadow(ctx context.Context, client *api.Client, id int) ([]byte, *tagShadow, error) {
	var s tagShadow
	data, err := fetchInto(ctx, client, "/api/tags/"+strconv.Itoa(id)+"/shadow", &s)
	return data, &s, err
}

func runTagsGet(cmd *cobra.Command, args []string) error {
	ctx, client := cmd.Context(), GetClient()
	id, err := resolveTag(ctx, client, args[0])
	if err != nil {
		return err
	}
	data, s, err := fetchShadow(ctx, client, id)
	if err != nil {
		return err
	}
	if flagJSON {
		return rawJSON(cmd.OutOrStdout(), data)
	}
	tags, loc, err := describeTags(ctx, client, []int{id})
	if err != nil {
		return err
	}
	tag := tags[id]
	at := "never"
	if s.TS > 0 {
		at = time.UnixMilli(s.TS).In(loc).Format(stampLayout) + " (" + loc.String() + "), " + s.age()
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\nValue:    %s\nQuality:  %s\nRead:     %s\nSource:   %s\n",
		tagTitle(tag), s.text(tag.ValueLabels, tag.Unit), s.quality(), at, s.Source)
	return err
}

// typedValue is a number, true or false, or the text itself: a recipe may be
// called T or Inf.
func typedValue(s string) interface{} {
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
		return f
	}
	switch strings.ToLower(s) {
	case "true":
		return true
	case "false":
		return false
	}
	return s
}

func runTagsWrite(cmd *cobra.Command, args []string) error {
	ctx, client := cmd.Context(), GetClient()
	id, err := resolveTag(ctx, client, args[0])
	if err != nil {
		return err
	}
	value := typedValue(args[1])
	// The plant write endpoint: gated on the write-tags permission, audited,
	// and the same for a login and an OAuth token. (The i3X endpoint asks for a
	// different flag, which OAuth tokens never carry.)
	data, _, err := client.Fetch(ctx, http.MethodPost, "/api/tags/"+strconv.Itoa(id)+"/write", map[string]interface{}{"value": value})
	if err != nil {
		return err
	}
	if flagJSON {
		return rawJSON(cmd.OutOrStdout(), data)
	}
	PrintSuccess("Tag %s written: %s", args[0], args[1])
	var result struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &result) == nil && result.Message != "" {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "  "+result.Message)
	}
	return nil
}
