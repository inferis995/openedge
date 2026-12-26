package tagstore

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Many tags are deleted in one go: the ones something uses stay with the list
// of what uses them, a calculated tag that goes too does not hold back its
// inputs, and a legal hold is stronger than force.
//
//nolint:gocyclo // one scenario, step by step
func TestDeleteManyTags(t *testing.T) {
	db := dbtest.Open(t)
	gw := plant(t, db)
	ids := map[string]int{}
	for i, alias := range []string{"free", "alarmed", "input", "sum", "kept input", "kept sum", "held"} {
		tag := models.NewTag(gw, fmt.Sprintf("DB1.DBD%d", 4*i), alias, "REAL")
		if err := Insert(t.Context(), db, &tag); err != nil {
			t.Fatal(err)
		}
		ids[alias] = tag.ID
	}
	exec := func(q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const alarm = `INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, severity) VALUES ($1, 'HIGH', 10, 'warning')`
	exec(alarm, ids["alarmed"])
	exec(alarm, ids["kept sum"])
	for of, from := range map[string]string{"sum": "input", "kept sum": "kept input"} {
		exec(`INSERT INTO calculated_tags (tag_id, org_id, expression, inputs, bindings, trigger, period_ms)
			SELECT $1, min(id), 'x', ARRAY[$2::int], jsonb_build_object('x', $2::int), 'on_change', 0 FROM organizations`, ids[of], ids[from])
	}
	exec(`INSERT INTO tag_history (time, tag_id, value) VALUES (now(), $1, 1)`, ids["held"])
	exec(`INSERT INTO legal_holds (org_id, name, data_class, tag_ids) SELECT min(id), 'Causa', 'history', ARRAY[$1::int] FROM organizations`, ids["held"])

	remove := func(force bool, aliases ...string) *Removal {
		t.Helper()
		var list []int
		for _, a := range aliases {
			list = append(list, ids[a])
		}
		var out *Removal
		if err := do(t, db, "anna", func(ctx context.Context, tx *sql.Tx) (err error) {
			out, err = Delete(ctx, tx, list, force)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	left := func(want ...string) {
		t.Helper()
		var got []string
		for a, id := range ids {
			if _, err := Get(t.Context(), db, id); err == nil {
				got = append(got, a)
			}
		}
		slices.Sort(got)
		if slices.Sort(want); !slices.Equal(got, want) {
			t.Errorf("left %q, want %q", got, want)
		}
	}

	if out := remove(false, "input"); len(out.Deleted) != 0 || len(out.InUse) != 1 || out.InUse[0].Uses[0].Kind != "calculated_tag" {
		t.Errorf("the input of a calculated tag that stays: %+v", out)
	}
	out := remove(false, "free", "alarmed", "input", "sum", "kept input", "kept sum", "held")
	if want := []int{ids["free"], ids["input"], ids["sum"]}; !slices.Equal(out.Deleted, want) || !slices.Equal(out.Gateways, []int{gw}) {
		t.Errorf("deleted %v of gateways %v, want %v", out.Deleted, out.Gateways, want)
	}
	var used []string
	for _, u := range out.InUse {
		used = append(used, u.Alias+":"+u.Uses[0].Kind)
	}
	if !slices.Equal(used, []string{"alarmed:alarm", "kept input:calculated_tag", "kept sum:alarm"}) {
		t.Errorf("in use %q", used)
	}
	if len(out.Held) != 1 || out.Held[0] != (HeldTag{ids["held"], "held", "Causa"}) {
		t.Errorf("held %+v", out.Held)
	}
	left("alarmed", "kept input", "kept sum", "held")

	out = remove(true, "free", "alarmed", "kept input", "kept sum", "held")
	if len(out.Deleted) != 3 || len(out.InUse) != 0 || len(out.Held) != 1 {
		t.Errorf("with force: %+v", out)
	}
	left("held")

	exec(`UPDATE legal_holds SET released_at = now()`)
	if out = remove(false, "held"); len(out.Deleted) != 1 {
		t.Errorf("once released: %+v", out)
	}
	left()
	var revisions int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM tag_revisions WHERE action = 'deleted' AND username = 'anna'`).Scan(&revisions); err != nil || revisions != len(ids) {
		t.Errorf("%d deletions signed: %v", revisions, err)
	}
}
