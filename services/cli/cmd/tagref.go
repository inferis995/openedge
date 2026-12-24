package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// A tag is named by its id, by its name or its address on the gateway, by the
// path OpenEdge shows ("Reparto / plc1 / temperatura") or by its place in the
// Unified Namespace (site/area/line/machine/measure).

// tagRow is a tag as GET /api/history/storage lists it.
type tagRow struct {
	ID          int     `json:"id"`
	Name        string  `json:"name"`
	Code        string  `json:"code"`
	Path        string  `json:"path"`
	DataType    string  `json:"data_type"`
	Unit        string  `json:"unit"`
	Historize   bool    `json:"historize"`
	Mode        string  `json:"mode"`
	Deadband    float64 `json:"deadband"`
	MinInterval int     `json:"min_interval_ms"`
	MaxInterval *int    `json:"max_interval_s"`
	TrendLine   string  `json:"trend_line"`
	Line        string  `json:"line"`
	Readings24h int64   `json:"readings_24h"`
	LastAt      *int64  `json:"last_at"`
}

type tagRows struct {
	Tags               []*tagRow `json:"tags"`
	Total              int       `json:"total"`
	DefaultMaxInterval int       `json:"default_max_interval_s"`
	RetentionDays      int       `json:"retention_days"`
	Readings24h        int64     `json:"readings_24h"`
	Historized         int       `json:"historized"`
}

const storagePage = 1000 // the most one answer lists

// listTagRows reads every tag that matches, a page at a time.
func listTagRows(ctx context.Context, client *api.Client, q url.Values) (*tagRows, error) {
	var all tagRows
	q.Set("limit", strconv.Itoa(storagePage))
	for {
		q.Set("offset", strconv.Itoa(len(all.Tags)))
		data, _, err := client.Fetch(ctx, http.MethodGet, "/api/history/storage?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		var page tagRows
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, fmt.Errorf("unreadable answer: %w", err)
		}
		page.Tags = append(all.Tags, page.Tags...)
		done := len(page.Tags) >= page.Total || len(page.Tags) == len(all.Tags)
		if all = page; done {
			return &all, nil
		}
	}
}

// resolveTags turns what was written into tag ids, in the same order and each
// once.
func resolveTags(ctx context.Context, client *api.Client, refs []string) ([]int, error) {
	ids := make([]int, 0, len(refs))
	seen := map[int]bool{}
	for _, ref := range refs {
		id, err := resolveTag(ctx, client, strings.TrimSpace(ref))
		if err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func resolveTag(ctx context.Context, client *api.Client, ref string) (int, error) {
	if ref == "" {
		return 0, badUsage("a tag is missing: give its id, its name or its path")
	}
	if id, err := strconv.Atoi(ref); err == nil {
		return id, nil
	}
	rows, err := listTagRows(ctx, client, url.Values{"q": {ref}})
	if err != nil {
		return 0, err
	}
	near := rows.Tags
	found := called(rows.Tags, ref)
	if len(found) == 0 && strings.Contains(ref, "/") {
		dir, name := splitPath(ref)
		if rows, err = listTagRows(ctx, client, url.Values{"q": {name}}); err != nil {
			return 0, err
		}
		near = append(near, called(rows.Tags, name)...)
		found = under(called(rows.Tags, name), dir)
		if len(found) == 0 {
			id, err := unsTag(ctx, client, ref)
			if err != nil || id > 0 {
				return id, err
			}
		}
	}
	switch {
	case len(found) == 1:
		return found[0].ID, nil
	case len(found) > 1:
		return 0, fmt.Errorf("%d tags are called %q: use the path or the id\n%s", len(found), ref, listed(found))
	case len(near) > 0:
		return 0, fmt.Errorf("no tag is called %q. Did you mean one of these?\n%s", ref, listed(near))
	}
	return 0, fmt.Errorf("no tag is called %q (openedge tags list shows them)", ref)
}

// called are the tags with exactly this name or address.
func called(rows []*tagRow, name string) (out []*tagRow) {
	for _, t := range rows {
		if strings.EqualFold(t.Name, name) || strings.EqualFold(t.Code, name) {
			out = append(out, t)
		}
	}
	return out
}

func segments(path string) []string {
	parts := strings.Split(strings.Trim(path, "/ "), "/")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// splitPath separates the last segment of a path from those before it.
func splitPath(ref string) (dir []string, name string) {
	parts := segments(ref)
	return parts[:len(parts)-1], parts[len(parts)-1]
}

// under are the tags whose path (site / area / gateway) ends with dir.
func under(rows []*tagRow, dir []string) (out []*tagRow) {
	for _, t := range rows {
		path := segments(t.Path)
		if len(dir) > len(path) {
			continue
		}
		same := true
		for i, d := range path[len(path)-len(dir):] {
			same = same && strings.EqualFold(d, dir[i])
		}
		if same {
			out = append(out, t)
		}
	}
	return out
}

func listed(rows []*tagRow) string {
	const most = 10
	var b strings.Builder
	for i, t := range rows {
		if i == most {
			fmt.Fprintf(&b, "  … and %d more\n", len(rows)-most)
			break
		}
		fmt.Fprintf(&b, "  %d  %s / %s\n", t.ID, t.Path, t.Name)
	}
	return strings.TrimRight(b.String(), "\n")
}

// unsTag is the tag of a measure of the Unified Namespace, 0 when the path
// is not one.
func unsTag(ctx context.Context, client *api.Client, ref string) (int, error) {
	parts := segments(ref)
	if len(parts) == 7 && strings.EqualFold(parts[0], "uns") { // the whole topic, uns/{org}/…
		parts = parts[2:]
	}
	if len(parts) != 5 {
		return 0, nil
	}
	data, _, err := client.Fetch(ctx, http.MethodGet, "/api/uns/node?"+url.Values{"path": {strings.Join(parts, "/")}}.Encode(), nil)
	var refused *api.StatusError
	if errors.As(err, &refused) && refused.Code < http.StatusInternalServerError {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var node struct {
		Meta struct {
			TagID int `json:"tag_id"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(data, &node); err != nil {
		return 0, fmt.Errorf("unreadable answer: %w", err)
	}
	return node.Meta.TagID, nil
}
