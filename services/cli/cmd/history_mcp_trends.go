package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The storage settings, the notes and the saved views, for an agent.

// ---- storage ------------------------------------------------------------------

func toolStorageSettings(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	q := url.Values{}
	if a.namesTags() {
		ids, err := a.tags(ctx, client)
		if err != nil {
			return nil, err
		}
		q.Set("tag_ids", joinIDs(ids))
	}
	limit := intArg(a, "limit")
	if limit == 0 {
		limit = 100
	}
	offset := intArg(a, "offset")
	setAll(q, "q", a.str("search"))
	setNumber(q, "gateway_id", intArg(a, "gateway_id"))
	setNumber(q, "limit", limit)
	setNumber(q, "offset", offset)
	return storageAnswer(ctx, client, q, offset)
}

func storageAnswer(ctx context.Context, client *api.Client, q url.Values, offset int) (interface{}, error) {
	loc, err := plantZone(ctx, client, "")
	if err != nil {
		return nil, err
	}
	var ans tagRows
	if _, err := fetchInto(ctx, client, "/api/history/storage?"+q.Encode(), &ans); err != nil {
		return nil, err
	}
	tags := make([]map[string]interface{}, len(ans.Tags))
	for i, t := range ans.Tags {
		row := map[string]interface{}{"tag_id": t.ID, "name": t.Name, "path": t.Path, "data_type": t.DataType, "unit": t.Unit,
			"historize": t.Historize, "mode": t.Mode, "deadband": t.Deadband, "min_interval_ms": t.MinInterval, "max_interval_s": t.MaxInterval,
			"trend_line": t.TrendLine, "line": t.Line, "readings_24h": t.Readings24h, "last_reading": nil}
		if t.MaxInterval == nil {
			row["max_interval_s"] = "default"
		}
		if t.LastAt != nil {
			row["last_reading"], row["age_seconds"] = iso(*t.LastAt, loc), ageSeconds(*t.LastAt)
		}
		tags[i] = row
	}
	out := map[string]interface{}{"tags": tags, "total": ans.Total, "historized": ans.Historized, "readings_24h": ans.Readings24h,
		"installation": map[string]interface{}{"default_max_interval_s": ans.DefaultMaxInterval, "retention_days": ans.RetentionDays,
			"note": "retention_days 0: for ever; only a person changes it, because fewer days delete readings. " +
				"set_history_max_interval changes the other."}}
	if next := offset + len(tags); next < ans.Total && !q.Has("tag_ids") {
		out["next_offset"] = next
	}
	return out, nil
}

func toolSetStorage(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	change := map[string]interface{}{}
	for _, name := range []string{"historize", "mode", "deadband", "min_interval_ms", "trend_line"} {
		if v := a[name]; v != nil {
			change[name] = v
		}
	}
	if v, given := a["max_interval_s"]; given {
		if s, isText := v.(string); isText { // "default", or a number written as text
			n, err := longest(s)
			if seconds, convErr := strconv.Atoi(s); convErr == nil {
				n, err = seconds, nil
			}
			if err != nil {
				return nil, fmt.Errorf("max_interval_s: a number of seconds, 0 or \"default\", not %q", s)
			}
			v = n
		}
		change["max_interval_s"] = v
	}
	if len(change) == 0 {
		return nil, errors.New("nothing to change")
	}
	gateway := intArg(a, "gateway_id")
	if a.namesTags() == (gateway > 0) {
		return nil, errors.New("give tags, or a gateway_id")
	}
	var ids []int
	var err error
	if gateway > 0 {
		ids, err = (&storageFlags{gateway: gateway}).which(ctx, client, nil)
	} else {
		ids, err = a.tags(ctx, client)
	}
	if err != nil {
		return nil, err
	}
	if _, err = putStorage(ctx, client, ids, change); err != nil {
		return nil, err
	}
	shown := ids[:min(len(ids), 100)]
	after, err := storageAnswer(ctx, client, url.Values{"tag_ids": {joinIDs(shown)}}, 0)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"changed": len(ids), "result": after}, nil
}

func toolSetMaxInterval(_ context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	seconds, err := strconv.Atoi(a.str("seconds"))
	if err != nil {
		return nil, errors.New("seconds is required: a whole number, 0 to store only the changes")
	}
	if err := setHistoryMaxInterval(client, seconds); err != nil {
		return nil, err
	}
	return map[string]interface{}{"default_max_interval_s": seconds}, nil
}

// ---- notes --------------------------------------------------------------------

func toolListNotes(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	p := a.period()
	loc, err := plantZone(ctx, client, p.tz)
	if err != nil {
		return nil, err
	}
	if p.tz = loc.String(); p.start == "" {
		p.start = "now-30d"
	}
	q := url.Values{}
	p.into(q)
	if a.namesTags() {
		var ids []int
		if ids, err = a.tags(ctx, client); err != nil {
			return nil, err
		}
		q.Set("tag_ids", joinIDs(ids))
	}
	var notes []trendNote
	if _, err = fetchInto(ctx, client, "/api/history/notes?"+q.Encode(), &notes); err != nil {
		return nil, err
	}
	names, err := noteTags(ctx, client, notes)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, len(notes))
	for i, n := range notes {
		row := map[string]interface{}{"id": n.ID, "start": iso(n.Start, loc), "end": nil, "text": n.Body, "by": n.CreatedBy, "tag": nil}
		if n.End != nil {
			row["end"] = iso(*n.End, loc)
		}
		if n.TagID != nil {
			row["tag"] = map[string]interface{}{"tag_id": *n.TagID, "name": names[*n.TagID]}
		}
		rows[i] = row
	}
	out := map[string]interface{}{"tz": loc.String(), "notes": rows}
	if len(notes) >= notesPage {
		out["truncated"] = "Only the first 1000: ask for a shorter period."
	}
	return out, nil
}

func toolSaveNote(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	given := noteFlags{tag: a.str("tag"), at: a.str("start"), until: a.str("end"), tz: a.str("tz"), text: a.str("text")}
	note, method, path := noteBody{Start: time.Now().UnixMilli()}, http.MethodPost, "/api/history/notes"
	if id := intArg(a, "note_id"); id > 0 {
		old, err := findNote(ctx, client, id)
		if err != nil {
			return nil, err
		}
		note = noteBody{TagID: old.TagID, Start: old.Start, End: old.End, Body: old.Body}
		method, path = http.MethodPut, "/api/history/notes/"+strconv.Itoa(id)
	} else if given.text == "" {
		return nil, errors.New("text is required")
	}
	note, err := given.fill(ctx, client, note)
	if err != nil {
		return nil, err
	}
	data, _, err := client.Fetch(ctx, method, path, note)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

func toolDeleteNote(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	id := intArg(a, "note_id")
	if id <= 0 {
		return nil, errors.New("note_id is required")
	}
	if _, _, err := client.Fetch(ctx, http.MethodDelete, "/api/history/notes/"+strconv.Itoa(id), nil); err != nil {
		return nil, err
	}
	return map[string]interface{}{"deleted": id}, nil
}

// ---- views --------------------------------------------------------------------

func toolView(ctx context.Context, client *api.Client, a askedArgs) (*trendViewRow, *trendView, error) {
	ref := a.str("view")
	if ref == "" {
		return nil, nil, errors.New("view is required: its name or its id")
	}
	row, err := findView(ctx, client, ref)
	if err != nil {
		return nil, nil, err
	}
	view, err := readView(row.Query)
	return row, view, err
}

func toolListViews(ctx context.Context, client *api.Client, _ askedArgs) (interface{}, error) {
	_, views, err := listViews(ctx, client)
	if err != nil {
		return nil, err
	}
	loc, err := plantZone(ctx, client, "")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]interface{}, len(views))
	for i, v := range views {
		row := map[string]interface{}{"id": v.ID, "name": v.Name, "by": v.Author, "changed": v.UpdatedAt.Format(time.RFC3339)}
		if view, err := readView(v.Query); err == nil {
			row["tag_ids"], row["period"] = view.ids(), view.periodText(loc)
		}
		out[i] = row
	}
	return map[string]interface{}{"views": out}, nil
}

func toolGetView(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	row, view, err := toolView(ctx, client, a)
	if err != nil {
		return nil, err
	}
	rows, err := listTagRows(ctx, client, url.Values{"tag_ids": {joinIDs(view.ids())}})
	if err != nil {
		return nil, err
	}
	loc, err := plantZone(ctx, client, "")
	if err != nil {
		return nil, err
	}
	byID := map[int]*tagRow{}
	for _, t := range rows.Tags {
		byID[t.ID] = t
	}
	tags := make([]map[string]interface{}, len(view.pens))
	for i, p := range view.pens {
		t := map[string]interface{}{"tag_id": p.TagID, "switched_off": p.Hidden}
		if tag, ok := byID[p.TagID]; ok {
			t["name"], t["path"], t["unit"] = tag.Name, tag.Path, tag.Unit
		} else {
			t["note"] = "no longer there, or not visible to this user"
		}
		tags[i] = t
	}
	out := map[string]interface{}{"id": row.ID, "name": row.Name, "by": row.Author, "period": view.periodText(loc), "tags": tags,
		"address": "/trend?" + row.Query}
	if cmp := view.values.Get("cmp"); cmp != "" {
		out["compared_with"] = cmp
	}
	return out, nil
}

func toolSaveView(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	name, query := a.str("name"), viewQuery(a.str("query"))
	if name == "" {
		return nil, errors.New("name is required")
	}
	if a.str("view") != "" {
		return toolRenameView(ctx, client, a, name)
	}
	if query != "" && (a.namesTags() || a.str("range") != "" || a.period() != (period{}) || boolArg(a, "live")) {
		return nil, errors.New("query says the tags and the period too: leave out the others")
	}
	if query == "" {
		ids, err := a.tags(ctx, client)
		if err != nil {
			return nil, err
		}
		if query, err = composeView(ctx, client, ids, a.str("range"), a.period(), boolArg(a, "live")); err != nil {
			return nil, err
		}
	}
	data, err := saveView(ctx, client, name, query, boolArg(a, "replace"))
	if api.ErrorCode(err) == "name_taken" {
		return nil, fmt.Errorf("there is a view named %q already: another name, or replace=true after asking the user", name)
	}
	if err != nil {
		return nil, err
	}
	var done struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(data, &done); err != nil {
		return nil, fmt.Errorf("unreadable answer: %w", err)
	}
	return map[string]interface{}{"id": done.ID, "name": name, "address": "/trend?" + query}, nil
}

func toolRenameView(ctx context.Context, client *api.Client, a askedArgs, name string) (interface{}, error) {
	for given := range a {
		if given != "view" && given != "name" && given != "org_id" {
			return nil, fmt.Errorf("view gives a saved view another name and changes nothing else: leave out %s, or save under its name with replace", given)
		}
	}
	row, _, err := toolView(ctx, client, a)
	if err != nil {
		return nil, err
	}
	if err := renameView(ctx, client, row, name); err != nil {
		return nil, err
	}
	return map[string]interface{}{"id": row.ID, "name": name, "was": row.Name}, nil
}

func toolDeleteView(ctx context.Context, client *api.Client, a askedArgs) (interface{}, error) {
	row, _, err := toolView(ctx, client, a)
	if err != nil {
		return nil, err
	}
	if _, _, err := client.Fetch(ctx, http.MethodDelete, "/api/trend-views/"+strconv.Itoa(row.ID), nil); err != nil {
		return nil, err
	}
	return map[string]interface{}{"deleted": row.ID, "name": row.Name}, nil
}
