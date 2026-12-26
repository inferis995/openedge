package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// trendNote is a note as /api/history/notes answers it.
type trendNote struct {
	ID        int       `json:"id"`
	TagID     *int      `json:"tag_id"`
	Start     int64     `json:"start"` // epoch ms
	End       *int64    `json:"end"`
	Body      string    `json:"body"`
	CreatedBy string    `json:"created_by"`
	UpdatedAt time.Time `json:"updated_at"`
	Editable  bool      `json:"editable"`
}

// noteBody is what is sent to write one: null end, an instant; null tag, all
// the trends.
type noteBody struct {
	TagID *int   `json:"tag_id"`
	Start int64  `json:"start"`
	End   *int64 `json:"end"`
	Body  string `json:"body"`
}

const notesPage = 1000 // the most one answer lists

func newHistoryNotesCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "notes",
		Short: "Notes on the trends: what happened, and when",
		Long: `Notes on the trends: what an operator wants to remember of an instant or of a
stretch of time, for one tag or for all. The trend page shows them on the
chart. Everybody in the organization reads them; a note is changed or deleted
by who wrote it, or by an administrator.`,
	}
	c.AddCommand(newNotesListCmd(), newNotesAddCmd(), newNotesEditCmd(), newNotesDeleteCmd())
	return c
}

func newNotesListCmd() *cobra.Command {
	var p period
	c := &cobra.Command{
		Use:     "list [tag]...",
		Short:   "Notes of a period: of some tags, or of all",
		Long:    "Notes of a period: those of the tags given and those of no tag, or all of them.\n\n" + timesHelp + "\n" + tagsHelp,
		Example: "  openedge history notes list\n  openedge history notes list temperatura --start now-1y",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, client := cmd.Context(), historyClient()
			loc, err := plantZone(ctx, client, p.tz)
			if err != nil {
				return err
			}
			p.tz = loc.String()
			q := url.Values{}
			p.into(q)
			if len(args) > 0 {
				var ids []int
				if ids, err = resolveTags(ctx, client, args); err != nil {
					return err
				}
				q.Set("tag_ids", joinIDs(ids))
			}
			var notes []trendNote
			data, err := fetchInto(ctx, client, "/api/history/notes?"+q.Encode(), &notes)
			if err != nil {
				return err
			}
			if flagJSON {
				return rawJSON(cmd.OutOrStdout(), data)
			}
			names, err := noteTags(ctx, client, notes)
			if err != nil {
				return err
			}
			printNotes(cmd.OutOrStdout(), notes, names, loc)
			return nil
		},
	}
	p.flags(c.Flags(), "30 days before now")
	p.start = "now-30d"
	return c
}

// noteTags are the names of the tags some notes are about.
func noteTags(ctx context.Context, client *api.Client, notes []trendNote) (map[int]string, error) {
	seen := map[int]bool{}
	var ids []int
	for _, n := range notes {
		if n.TagID != nil && !seen[*n.TagID] {
			seen[*n.TagID] = true
			ids = append(ids, *n.TagID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := listTagRows(ctx, client, url.Values{"tag_ids": {joinIDs(ids)}})
	if err != nil {
		return nil, err
	}
	tags := make([]*history.Tag, len(rows.Tags))
	for i, t := range rows.Tags {
		tags[i] = &history.Tag{ID: t.ID, Name: t.Name, Path: t.Path}
	}
	return shortNames(tags), nil
}

func printNotes(w io.Writer, notes []trendNote, names map[int]string, loc *time.Location) {
	if len(notes) == 0 {
		_, _ = fmt.Fprintln(w, "No notes in this period.")
		return
	}
	var times []int64
	for _, n := range notes {
		if times = append(times, n.Start); n.End != nil {
			times = append(times, *n.End)
		}
	}
	t, at := newTable(">ID", "FROM", "TO", "TAG", "NOTE", "BY"), stamper(loc, times...)
	for _, n := range notes {
		to, tag := "", "all"
		if n.End != nil {
			to = at(*n.End)
		}
		if n.TagID != nil {
			tag = names[*n.TagID]
		}
		t.row(strconv.Itoa(n.ID), at(n.Start), to, tag, strings.Join(strings.Fields(n.Body), " "), n.CreatedBy)
	}
	t.write(w, "")
	_, _ = fmt.Fprintf(w, "Times in %s\n", loc)
	if len(notes) >= notesPage {
		_, _ = fmt.Fprintln(w, "Only the first 1000: ask for a shorter period.")
	}
}

// noteFlags are what a note is made of, as written on the command line.
type noteFlags struct{ tag, at, until, tz, text string }

func newNotesAddCmd() *cobra.Command {
	var o noteFlags
	c := &cobra.Command{
		Use:   "add <text>",
		Short: "Write a note on an instant or a stretch of time",
		Long:  "Write a note of up to 2000 characters.\n\n" + timesHelp,
		Example: `  openedge history notes add "Filter changed" --tag plc1/pressione
  openedge history notes add "Line stopped for cleaning" --at "2026-12-24 06:00" --until "2026-12-24 07:30"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.text = strings.TrimSpace(args[0]); o.text == "" {
				return badUsage("a note needs a text")
			}
			ctx, client := cmd.Context(), historyClient()
			note, err := o.fill(ctx, client, noteBody{Start: time.Now().UnixMilli()})
			if err != nil {
				return err
			}
			data, _, err := client.Fetch(ctx, http.MethodPost, "/api/history/notes", note)
			return noteDone(cmd.OutOrStdout(), data, err, "written")
		},
	}
	f := c.Flags()
	f.StringVar(&o.tag, "tag", "", "The tag it is about (default: all the trends)")
	f.StringVar(&o.at, "at", "", "The instant, or the beginning (default: now)")
	f.StringVar(&o.until, "until", "", "The end, when it lasted")
	f.StringVar(&o.tz, "tz", "", "IANA time zone of local times (default: the organization's)")
	return c
}

func newNotesEditCmd() *cobra.Command {
	var o noteFlags
	c := &cobra.Command{
		Use:     "edit <id>",
		Short:   "Change a note: what is not given stays",
		Long:    "Change a note: what is not given stays as it is. --tag none and --until none empty them.\n\n" + timesHelp,
		Example: `  openedge history notes edit 12 --text "Filter changed, spare part ordered"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := noteID(args[0])
			if err != nil {
				return err
			}
			if o == (noteFlags{tz: o.tz}) {
				return badUsage("nothing to change: give --text, --at, --until or --tag")
			}
			ctx, client := cmd.Context(), historyClient()
			old, err := findNote(ctx, client, id)
			if err != nil {
				return err
			}
			note, err := o.fill(ctx, client, noteBody{TagID: old.TagID, Start: old.Start, End: old.End, Body: old.Body})
			if err != nil {
				return err
			}
			data, _, err := client.Fetch(ctx, http.MethodPut, "/api/history/notes/"+strconv.Itoa(id), note)
			return noteDone(cmd.OutOrStdout(), data, err, "changed")
		},
	}
	f := c.Flags()
	f.StringVar(&o.text, "text", "", "The text")
	f.StringVar(&o.tag, "tag", "", "The tag it is about, or none")
	f.StringVar(&o.at, "at", "", "The instant, or the beginning")
	f.StringVar(&o.until, "until", "", "The end, or none")
	f.StringVar(&o.tz, "tz", "", "IANA time zone of local times (default: the organization's)")
	return c
}

func newNotesDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a note",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := noteID(args[0])
			if err != nil {
				return err
			}
			if _, _, err := historyClient().Fetch(cmd.Context(), http.MethodDelete, "/api/history/notes/"+strconv.Itoa(id), nil); err != nil {
				return err
			}
			return noteDone(cmd.OutOrStdout(), []byte(fmt.Sprintf(`{"id":%d}`, id)), nil, "deleted")
		},
	}
}

func noteID(s string) (int, error) {
	id, err := strconv.Atoi(s)
	if err != nil || id <= 0 {
		return 0, badUsage("%q is not the id of a note (openedge history notes list shows them)", s)
	}
	return id, nil
}

func noteDone(w io.Writer, data []byte, err error, what string) error {
	if err != nil {
		return err
	}
	if flagJSON {
		return rawJSON(w, data)
	}
	var done struct {
		ID int `json:"id"`
	}
	if err = json.Unmarshal(data, &done); err != nil {
		return fmt.Errorf("unreadable answer: %w", err)
	}
	_, err = fmt.Fprintf(w, "Note %d %s\n", done.ID, what)
	return err
}

// fill puts what was given over a note: "none" empties a tag or an end.
func (o *noteFlags) fill(ctx context.Context, client *api.Client, n noteBody) (noteBody, error) {
	if o.text != "" {
		n.Body = o.text
	}
	switch {
	case o.tag == "none":
		n.TagID = nil
	case o.tag != "":
		id, err := resolveTag(ctx, client, o.tag)
		if err != nil {
			return n, err
		}
		n.TagID = &id
	}
	if o.at == "" && (o.until == "" || o.until == "none") {
		if o.until == "none" {
			n.End = nil
		}
		return n, nil
	}
	loc, err := plantZone(ctx, client, o.tz)
	if err != nil {
		return n, err
	}
	err = o.when(&n, time.Now(), loc)
	return n, err
}

// when sets the beginning and the end. A note moved to another instant keeps
// its length.
func (o *noteFlags) when(n *noteBody, now time.Time, loc *time.Location) error {
	if o.at != "" {
		t, err := history.ParseTime(o.at, now, loc)
		if err != nil {
			return usageError{fmt.Errorf("--at: %w", err)}
		}
		if n.End != nil {
			end := *n.End + t.UnixMilli() - n.Start
			n.End = &end
		}
		n.Start = t.UnixMilli()
	}
	switch {
	case o.until == "none":
		n.End = nil
	case o.until != "":
		t, err := history.ParseTime(o.until, now, loc)
		if err != nil {
			return usageError{fmt.Errorf("--until: %w", err)}
		}
		end := t.UnixMilli()
		n.End = &end
	}
	return nil
}

// findNote looks a note up by its id: the API lists them by period, a page at
// a time from the oldest.
func findNote(ctx context.Context, client *api.Client, id int) (*trendNote, error) {
	from := time.Date(1970, 1, 2, 0, 0, 0, 0, time.UTC).UnixMilli()
	until := time.Date(2060, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	for {
		var page []trendNote
		q := url.Values{"start": {iso(from, time.UTC)}, "end": {iso(until, time.UTC)}}
		if _, err := fetchInto(ctx, client, "/api/history/notes?"+q.Encode(), &page); err != nil {
			return nil, err
		}
		for i := range page {
			if page[i].ID == id {
				return &page[i], nil
			}
		}
		if len(page) < notesPage || page[len(page)-1].Start <= from {
			return nil, fmt.Errorf("there is no note %d", id)
		}
		from = page[len(page)-1].Start
	}
}
