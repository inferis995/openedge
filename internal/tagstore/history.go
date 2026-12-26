package tagstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Change is one column a revision changed.
type Change struct {
	Field string          `json:"field"`
	Old   json.RawMessage `json:"old" swaggertype:"object"`
	New   json.RawMessage `json:"new" swaggertype:"object"`
}

// Revision is one state of a tag's configuration: what it became, when, by
// whom.
type Revision struct {
	Rev      int       `json:"rev"`
	Action   string    `json:"action"` // created, updated, deleted
	At       time.Time `json:"at"`
	Username string    `json:"username"`
	Source   string    `json:"source"`
	Changes  []Change  `json:"changes"`
	// Tag is the whole configuration after the change.
	Tag json.RawMessage `json:"tag" swaggertype:"object"`
}

// Revisions is the history of a tag's configuration, the newest first.
func Revisions(ctx context.Context, db DB, tagID, limit int) ([]Revision, error) {
	// One more than asked: the row before the last tells what it changed.
	rows, err := db.QueryContext(ctx, `SELECT rev, action, at, username, source, changed, data
		FROM tag_revisions WHERE tag_id = $1 ORDER BY id DESC LIMIT $2`, tagID, limit+1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Revision{}
	var changed [][]string
	for rows.Next() {
		var r Revision
		var cols []string
		if err := rows.Scan(&r.Rev, &r.Action, &r.At, &r.Username, &r.Source, pq.Array(&cols), &r.Tag); err != nil {
			return nil, err
		}
		r.Changes = []Change{}
		out, changed = append(out, r), append(changed, cols)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := 0; i+1 < len(out); i++ {
		var before, after map[string]json.RawMessage
		if json.Unmarshal(out[i+1].Tag, &before) != nil || json.Unmarshal(out[i].Tag, &after) != nil {
			continue
		}
		for _, col := range changed[i] {
			out[i].Changes = append(out[i].Changes, Change{Field: col, Old: before[col], New: after[col]})
		}
	}
	return out[:min(len(out), limit)], nil
}

// At is a tag as a revision left it.
func At(ctx context.Context, db DB, tagID, rev int) (*models.Tag, error) {
	var data []byte
	err := db.QueryRowContext(ctx, `SELECT data FROM tag_revisions
		WHERE tag_id = $1 AND rev = $2 AND action <> 'deleted' ORDER BY id DESC LIMIT 1`, tagID, rev).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var t models.Tag
	return &t, json.Unmarshal(data, &t)
}

// Restore gives a tag the configuration a revision left it with: everything
// but its gateway's place for it and the value forced on it today. fit, if
// given, says whether that is still right: the gateway may be another kind of
// device by now.
func Restore(ctx context.Context, tx *sql.Tx, tagID, rev int, fit func(now, then *models.Tag) error) (*models.Tag, error) {
	now, err := GetForUpdate(ctx, tx, tagID)
	if err != nil {
		return nil, err
	}
	then, err := At(ctx, tx, tagID, rev)
	if err != nil {
		return nil, err
	}
	t := *now
	keep := append(slices.Clone(forceColumns), "gateway_id", "sort_order")
	names := models.TagColumnNames(append(slices.Clone(serverColumns), keep...)...)
	if err := models.CopyTagColumns(&t, then, names); err != nil {
		return nil, err
	}
	if fit != nil {
		if err := fit(now, &t); err != nil {
			return nil, err
		}
	}
	return &t, Update(ctx, tx, now, &t)
}
