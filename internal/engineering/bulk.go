package engineering

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// Bulk operations on what exists: rename (find and replace on tag names or
// machine names), retag (add or remove Haystack markers) and delete, each
// previewed first and applied in one transaction.

// Selector picks tags of an organization. Every field narrows; an empty
// selector picks nothing (a delete of everything is never one click away).
type Selector struct {
	GatewayID int `json:"gateway_id,omitempty"`
	MachineID int `json:"machine_id,omitempty"`
	// Machine: machines whose name contains this (case-insensitive).
	Machine string `json:"machine,omitempty"`
	// Template: tags made from this template.
	Template string `json:"template,omitempty"`
	Role     string `json:"role,omitempty"`
	// Alias: tags whose name contains this (case-insensitive), or matches it
	// as a regular expression with Regex.
	Alias  string `json:"alias,omitempty"`
	Regex  bool   `json:"regex,omitempty"`
	TagIDs []int  `json:"tag_ids,omitempty"`
}

func (s *Selector) empty() bool {
	return s.GatewayID == 0 && s.MachineID == 0 && s.Machine == "" && s.Template == "" && s.Role == "" &&
		s.Alias == "" && len(s.TagIDs) == 0
}

// SelTag is a selected tag.
type SelTag struct {
	ID        int      `json:"tag_id"`
	Alias     string   `json:"alias"`
	Code      string   `json:"address"`
	GatewayID int      `json:"gateway_id"`
	Gateway   string   `json:"gateway"`
	MachineID int      `json:"machine_id,omitempty"`
	Machine   string   `json:"machine,omitempty"`
	Role      string   `json:"role,omitempty"`
	Haystack  []string `json:"-"`
}

// MaxSelected bounds one bulk operation.
const MaxSelected = 50000

// Select reads the tags a selector picks.
func Select(ctx context.Context, db *sql.DB, org int, sel *Selector) ([]SelTag, error) {
	if sel.empty() {
		return nil, errors.New("select something: a gateway, a machine, a template, a role, a name or tag ids")
	}
	var re *regexp.Regexp
	if sel.Regex && sel.Alias != "" {
		var err error
		if re, err = regexp.Compile(sel.Alias); err != nil {
			return nil, fmt.Errorf("alias: %w", err)
		}
	}
	like := ""
	if !sel.Regex && sel.Alias != "" {
		like = sel.Alias
	}
	rows, err := db.QueryContext(ctx, `
		SELECT t.id, t.alias, t.code, g.id, g.name, COALESCE(eq.id, 0), COALESCE(eq.name, ''), COALESCE(p.role, ''), COALESCE(p.haystack, '{}')
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		LEFT JOIN eng_points p ON p.tag_id = t.id
		LEFT JOIN LATERAL (SELECT x.id, x.name FROM asset_tags at JOIN assets x ON x.id = at.asset_id
			WHERE at.tag_id = t.id AND x.org_id = s.org_id ORDER BY x.id LIMIT 1) eq ON true
		WHERE s.org_id = $1
		  AND ($2 = 0 OR g.id = $2)
		  AND ($3 = 0 OR eq.id = $3)
		  AND ($4 = '' OR eq.name ILIKE '%' || $4 || '%')
		  AND ($5 = '' OR p.template = $5)
		  AND ($6 = '' OR p.role = $6)
		  AND ($7 = '' OR t.alias ILIKE '%' || $7 || '%')
		  AND (cardinality($8::int[]) = 0 OR t.id = ANY($8))
		ORDER BY g.id, t.sort_order, t.id
		LIMIT $9`, org, sel.GatewayID, sel.MachineID, escapeLike(sel.Machine), sel.Template, sel.Role, escapeLike(like),
		pq.Array(nonNil(sel.TagIDs)), MaxSelected+1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SelTag
	for rows.Next() {
		var t SelTag
		if err = rows.Scan(&t.ID, &t.Alias, &t.Code, &t.GatewayID, &t.Gateway, &t.MachineID, &t.Machine, &t.Role, pq.Array(&t.Haystack)); err != nil {
			return nil, err
		}
		if re != nil && !re.MatchString(t.Alias) {
			continue
		}
		out = append(out, t)
	}
	if len(out) > MaxSelected {
		return nil, fmt.Errorf("more than %d tags selected: narrow the selection", MaxSelected)
	}
	return out, rows.Err()
}

func nonNil(a []int) []int {
	if a == nil {
		return []int{}
	}
	return a
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// Rename is a find and replace on tag names (Field "alias", the default) or
// on the names of the selected tags' machines (Field "machine"), plus
// markers to add to or remove from the selected tags.
type Rename struct {
	Selector Selector `json:"selector"`
	Field    string   `json:"field,omitempty"`
	Find     string   `json:"find,omitempty"`
	Replace  string   `json:"replace,omitempty"`
	// Regex: Find is a regular expression and Replace may use $1.
	Regex         bool     `json:"regex,omitempty"`
	AddMarkers    []string `json:"add_markers,omitempty"`
	RemoveMarkers []string `json:"remove_markers,omitempty"`
}

// RenameRow is one name or marker change.
type RenameRow struct {
	Kind      string    `json:"kind"` // tag | machine
	ID        int       `json:"id"`
	Gateway   string    `json:"gateway,omitempty"`
	Address   string    `json:"address,omitempty"`
	Before    string    `json:"before"`
	After     string    `json:"after"`
	Markers   []string  `json:"markers,omitempty"`
	Action    string    `json:"action"`
	Problems  []Problem `json:"problems,omitempty"`
	newMarker []string
	markersCh bool
}

// RenamePlan is a rename's preview.
type RenamePlan struct {
	Rows      []RenameRow `json:"rows"`
	Selected  int         `json:"selected"`
	Update    int         `json:"update"`
	Unchanged int         `json:"unchanged"`
	Invalid   int         `json:"invalid"`
	Applied   bool        `json:"applied"`
	Gateways  []int       `json:"gateways"`
	RunID     int64       `json:"run_id,omitempty"`
}

// PlanRename previews a rename on the selected tags.
func PlanRename(ctx context.Context, db *sql.DB, org int, r *Rename) (*RenamePlan, error) {
	if r.Field == "" {
		r.Field = "alias"
	}
	if r.Field != "alias" && r.Field != "machine" {
		return nil, errors.New("field is alias or machine")
	}
	if !ValidMarkers(r.AddMarkers) || !ValidMarkers(r.RemoveMarkers) {
		return nil, errors.New("markers are Haystack tag names")
	}
	if r.Find == "" && len(r.AddMarkers) == 0 && len(r.RemoveMarkers) == 0 {
		return nil, errors.New("give find (and replace), or markers to add or remove")
	}
	replace, err := replacer(r)
	if err != nil {
		return nil, err
	}
	tags, err := Select(ctx, db, org, &r.Selector)
	if err != nil {
		return nil, err
	}
	p := &RenamePlan{Rows: []RenameRow{}, Selected: len(tags)}
	gws := map[int]bool{}
	if r.Field == "machine" {
		planMachineRename(ctx, db, org, p, tags, replace)
	}
	for i := range tags {
		t := &tags[i]
		row, keep := renameTag(t, r, replace)
		if !keep {
			continue
		}
		switch row.Action {
		case ActUnchanged:
			p.Unchanged++
		case ActInvalid:
			p.Invalid++
		default:
			p.Update++
			if row.After != row.Before {
				gws[t.GatewayID] = true
			}
		}
		p.Rows = append(p.Rows, row)
	}
	for g := range gws {
		p.Gateways = append(p.Gateways, g)
	}
	sort.Ints(p.Gateways)
	err = p.checkNames(ctx, db)
	return p, err
}

// checkNames refuses the names another tag of the gateway has, or would get.
func (p *RenamePlan) checkNames(ctx context.Context, db *sql.DB) error {
	if len(p.Gateways) == 0 {
		return nil
	}
	tags, err := tagstore.List(ctx, db, `WHERE t.gateway_id = ANY($1)`, pq.Array(p.Gateways))
	if err != nil {
		return err
	}
	before := make([]*models.Tag, len(tags))
	byID := map[int]*models.Tag{}
	for i := range tags {
		before[i] = &tags[i]
		byID[tags[i].ID] = before[i]
	}
	after := make([]*models.Tag, len(p.Rows))
	for i := range p.Rows {
		if r := &p.Rows[i]; r.Kind == "tag" && r.Action == ActUpdate && byID[r.ID] != nil {
			t := *byID[r.ID]
			t.Alias = r.After
			after[i] = &t
		}
	}
	for i, other := range tagsheet.SameName(before, after) {
		r := &p.Rows[i]
		r.Problems = append(r.Problems, Problem{Field: "alias", Code: tagsheet.CodeDuplicateName, Value: other})
		r.Action = ActInvalid
		p.Update--
		p.Invalid++
	}
	return nil
}

// maxAlias is the longest name a tag can have (models.Tag.Validate).
const maxAlias = 100

// renameTag is one tag's row of a rename; keep is false for a tag a machine
// rename leaves alone.
func renameTag(t *SelTag, r *Rename, replace func(string) string) (RenameRow, bool) {
	row := RenameRow{Kind: "tag", ID: t.ID, Gateway: t.Gateway, Address: t.Code, Before: t.Alias, After: t.Alias}
	if r.Field == "alias" && r.Find != "" {
		row.After = replace(t.Alias)
	}
	row.newMarker, row.markersCh = retag(t.Haystack, r.AddMarkers, r.RemoveMarkers)
	row.Markers = row.newMarker
	switch {
	case strings.TrimSpace(row.After) == "":
		row.Problems = append(row.Problems, Problem{Field: "alias", Code: "required"})
	case len([]rune(row.After)) > maxAlias:
		row.Problems = append(row.Problems, Problem{Field: "alias", Code: "too_long", Value: fmt.Sprint(maxAlias)})
	}
	switch {
	case row.After == row.Before && !row.markersCh:
		row.Action = ActUnchanged
		return row, r.Field == "alias"
	case len(row.Problems) > 0:
		row.Action = ActInvalid
	default:
		row.Action = ActUpdate
	}
	return row, true
}

func planMachineRename(ctx context.Context, db *sql.DB, org int, p *RenamePlan, tags []SelTag, replace func(string) string) {
	seen := map[int]bool{}
	taken := map[string]int{}
	rows, err := db.QueryContext(ctx, `SELECT id, lower(name) FROM assets WHERE org_id = $1`, org)
	if err == nil {
		for rows.Next() {
			var id int
			var n string
			if rows.Scan(&id, &n) == nil {
				taken[n] = id
			}
		}
		_ = rows.Close()
	}
	for i := range tags {
		t := &tags[i]
		if t.MachineID == 0 || seen[t.MachineID] {
			continue
		}
		seen[t.MachineID] = true
		row := RenameRow{Kind: "machine", ID: t.MachineID, Before: t.Machine, After: replace(t.Machine)}
		switch {
		case row.After == row.Before:
			row.Action = ActUnchanged
			p.Unchanged++
			p.Rows = append(p.Rows, row)
			continue
		case strings.TrimSpace(row.After) == "":
			row.Problems = append(row.Problems, Problem{Field: "machine", Code: "required"})
		case len([]rune(row.After)) > 120:
			row.Problems = append(row.Problems, Problem{Field: "machine", Code: "too_long", Value: "120"})
		}
		if other, dup := taken[strings.ToLower(row.After)]; dup && other != t.MachineID {
			row.Problems = append(row.Problems, Problem{Field: "machine", Code: "duplicate_machine", Value: row.After})
		}
		taken[strings.ToLower(row.After)] = t.MachineID
		if len(row.Problems) > 0 {
			row.Action = ActInvalid
			p.Invalid++
		} else {
			row.Action = ActUpdate
			p.Update++
		}
		p.Rows = append(p.Rows, row)
	}
}

func replacer(r *Rename) (func(string) string, error) {
	if r.Find == "" {
		return func(s string) string { return s }, nil
	}
	if r.Regex {
		re, err := regexp.Compile(r.Find)
		if err != nil {
			return nil, fmt.Errorf("find: %w", err)
		}
		return func(s string) string { return re.ReplaceAllString(s, r.Replace) }, nil
	}
	return func(s string) string { return strings.ReplaceAll(s, r.Find, r.Replace) }, nil
}

// retag applies additions and removals to a point's own markers.
func retag(own, add, remove []string) ([]string, bool) {
	if len(add) == 0 && len(remove) == 0 {
		return own, false
	}
	set := map[string]bool{}
	for _, x := range own {
		set[x] = true
	}
	for _, x := range remove {
		delete(set, x)
		set["-"+x] = true
	}
	for _, x := range add {
		delete(set, "-"+x)
		set[x] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, !sameStrings(out, own)
}

// ApplyRename writes a rename's preview: refused when anything is invalid.
func ApplyRename(ctx context.Context, db *sql.DB, org int, p *RenamePlan, user string) error {
	if p.Invalid > 0 {
		return errors.New("the rename has invalid rows: nothing was applied")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = tagstore.As(ctx, tx, user, "engineering"); err != nil {
		return err
	}
	tags := tagstore.NewBatch(tx)
	for i := range p.Rows {
		row := &p.Rows[i]
		if row.Action != ActUpdate {
			continue
		}
		switch row.Kind {
		case "machine":
			_, err = tx.ExecContext(ctx, `UPDATE assets SET name = $1, updated_at = NOW() WHERE id = $2 AND org_id = $3`, row.After, row.ID, org)
		default:
			if row.After != row.Before {
				var old *models.Tag
				if old, err = tags.Get(ctx, row.ID); err == nil {
					t := *old
					t.Alias = row.After
					err = tags.Update(ctx, old, &t)
				}
			}
			if err == nil && row.markersCh {
				_, err = tx.ExecContext(ctx, `INSERT INTO eng_points (tag_id, org_id, haystack) VALUES ($1, $2, $3)
					ON CONFLICT (tag_id) DO UPDATE SET haystack = EXCLUDED.haystack, updated_at = NOW()`, row.ID, org, pq.Array(orEmpty(row.newMarker)))
			}
		}
		if err != nil {
			return fmt.Errorf("%s %d: %w", row.Kind, row.ID, err)
		}
	}
	if err = tags.Done(ctx); err != nil {
		return err
	}
	if p.RunID, err = recordRun(ctx, tx, org, "rename", map[string]int{"update": p.Update, "selected": p.Selected}, user); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	p.Applied = true
	return nil
}

// Delete removes the selected tags (their history goes with them) and, with
// Machines, the machines left with no tag.
type Delete struct {
	Selector Selector `json:"selector"`
	Machines bool     `json:"machines,omitempty"`
	// Expect must equal the number of tags the preview showed: the apply is
	// refused if the selection has changed since.
	Expect *int `json:"expect,omitempty"`
}

// DeletePlan is a delete's preview.
type DeletePlan struct {
	Tags     []SelTag `json:"tags"`
	Machines []SelTag `json:"machines,omitempty"`
	Count    int      `json:"count"`
	Gateways []int    `json:"gateways"`
	Applied  bool     `json:"applied"`
	RunID    int64    `json:"run_id,omitempty"`
}

// PlanDelete previews a delete.
func PlanDelete(ctx context.Context, db *sql.DB, org int, d *Delete) (*DeletePlan, error) {
	tags, err := Select(ctx, db, org, &d.Selector)
	if err != nil {
		return nil, err
	}
	p := &DeletePlan{Tags: tags, Count: len(tags)}
	if p.Tags == nil {
		p.Tags = []SelTag{}
	}
	gws := map[int]bool{}
	selected := map[int]bool{}
	for i := range tags {
		gws[tags[i].GatewayID] = true
		selected[tags[i].ID] = true
	}
	for g := range gws {
		p.Gateways = append(p.Gateways, g)
	}
	sort.Ints(p.Gateways)
	if d.Machines {
		p.Machines, err = orphanedMachines(ctx, db, org, tags, selected)
	}
	return p, err
}

// orphanedMachines are the machines of the selected tags that would be left
// with no tag.
func orphanedMachines(ctx context.Context, db *sql.DB, org int, tags []SelTag, selected map[int]bool) ([]SelTag, error) {
	seen := map[int]bool{}
	var out []SelTag
	for i := range tags {
		t := &tags[i]
		if t.MachineID == 0 || seen[t.MachineID] {
			continue
		}
		seen[t.MachineID] = true
		rows, err := db.QueryContext(ctx, `SELECT at.tag_id FROM asset_tags at JOIN assets x ON x.id = at.asset_id
			WHERE at.asset_id = $1 AND x.org_id = $2`, t.MachineID, org)
		if err != nil {
			return nil, err
		}
		left := false
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil && !selected[id] {
				left = true
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		_ = rows.Close()
		if !left {
			out = append(out, SelTag{MachineID: t.MachineID, Machine: t.Machine})
		}
	}
	return out, nil
}

// ApplyDelete deletes what a preview showed.
func ApplyDelete(ctx context.Context, db *sql.DB, org int, d *Delete, p *DeletePlan, user string) error {
	if d.Expect == nil || *d.Expect != p.Count {
		return fmt.Errorf("the selection is %d tags, not %v: preview again", p.Count, expectString(d.Expect))
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	ids := make([]int, 0, len(p.Tags))
	for i := range p.Tags {
		ids = append(ids, p.Tags[i].ID)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM tags t USING gateways g, areas a, sites s
		WHERE t.id = ANY($1) AND g.id = t.gateway_id AND a.id = g.area_id AND s.id = a.site_id AND s.org_id = $2`, pq.Array(ids), org); err != nil {
		return err
	}
	machines := make([]int, 0, len(p.Machines))
	for i := range p.Machines {
		machines = append(machines, p.Machines[i].MachineID)
	}
	if len(machines) > 0 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM assets WHERE id = ANY($1) AND org_id = $2`, pq.Array(machines), org); err != nil {
			return err
		}
	}
	if p.RunID, err = recordRun(ctx, tx, org, "delete", map[string]int{"tags": len(ids), "machines": len(machines)}, user); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	p.Applied = true
	return nil
}

func expectString(p *int) string {
	if p == nil {
		return "unconfirmed"
	}
	return fmt.Sprint(*p)
}
