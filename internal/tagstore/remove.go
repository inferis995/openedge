package tagstore

import (
	"context"
	"database/sql"
	"slices"

	"github.com/lib/pq"
)

// Removal is what a deletion of many tags did.
type Removal struct {
	// Deleted are the tags that are gone, with their history.
	Deleted []int `json:"deleted"`
	// InUse are the tags left because something uses them.
	InUse []UsedTag `json:"in_use"`
	// Held are the tags left because a legal hold covers their history.
	Held []HeldTag `json:"held"`
	// Gateways are the gateways the deleted tags were read by.
	Gateways []int `json:"-"`
}

// UsedTag is a tag that was not deleted, and what uses it.
type UsedTag struct {
	ID    int    `json:"id"`
	Alias string `json:"alias"`
	Uses  []Use  `json:"uses"`
}

// HeldTag is a tag that cannot be deleted, and the hold that keeps it.
type HeldTag struct {
	ID    int    `json:"id"`
	Alias string `json:"alias"`
	Hold  string `json:"hold"`
}

// Delete deletes tags with their history: the ones that nothing uses, and with
// force the others too. A tag whose history is under a legal hold stays
// whoever asks (internal/db/compliance.go). A tag that is no longer there is
// none of the three.
func Delete(ctx context.Context, tx *sql.Tx, ids []int, force bool) (*Removal, error) {
	out := &Removal{Deleted: []int{}, InUse: []UsedTag{}, Held: []HeldTag{}}
	rows, err := tx.QueryContext(ctx, `SELECT id, alias, gateway_id, COALESCE(tag_legal_hold(id, gateway_id), '')
		FROM tags WHERE id = ANY($1) ORDER BY id FOR UPDATE`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	names, gateways, going := map[int]string{}, map[int]int{}, map[int]bool{}
	for rows.Next() {
		var t HeldTag
		var gateway int
		if err = rows.Scan(&t.ID, &t.Alias, &gateway, &t.Hold); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if t.Hold != "" {
			out.Held = append(out.Held, t)
			continue
		}
		names[t.ID], gateways[t.ID], going[t.ID] = t.Alias, gateway, true
		out.Deleted = append(out.Deleted, t.ID)
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if !force {
		var uses map[int][]Use
		uses, err = UsageOf(ctx, tx, out.Deleted)
		if err != nil {
			return nil, err
		}
		stay(uses, going)
		out.Deleted = slices.DeleteFunc(out.Deleted, func(id int) bool {
			if !going[id] {
				out.InUse = append(out.InUse, UsedTag{ID: id, Alias: names[id], Uses: uses[id]})
			}
			return !going[id]
		})
	}
	for _, id := range out.Deleted {
		if !slices.Contains(out.Gateways, gateways[id]) {
			out.Gateways = append(out.Gateways, gateways[id])
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM tags WHERE id = ANY($1)", pq.Array(out.Deleted))
	return out, err
}

// stay takes out of the tags that are going the ones something uses. A
// calculated tag that is going with the tags it is computed from does not keep
// them; one that stays does, and so on up the chain.
func stay(uses map[int][]Use, going map[int]bool) {
	for again := true; again; {
		again = false
		for id := range going {
			if slices.ContainsFunc(uses[id], func(u Use) bool { return u.Kind != "calculated_tag" || !going[int(u.ID)] }) {
				delete(going, id)
				again = true
			}
		}
	}
}
