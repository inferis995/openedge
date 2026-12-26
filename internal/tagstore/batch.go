package tagstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Batch writes many tags in one transaction. The names are checked once, by
// Done, on what all the changes leave: two tags can swap theirs, and a sheet
// of ten thousand rows does not ask ten thousand times.
type Batch struct {
	tx       *sql.Tx
	gateways map[int64]bool
}

// NewBatch starts a batch in a transaction.
func NewBatch(tx *sql.Tx) *Batch { return &Batch{tx: tx, gateways: map[int64]bool{}} }

// Get reads a tag to change, and holds it until the transaction ends.
func (b *Batch) Get(ctx context.Context, id int) (*models.Tag, error) {
	return GetForUpdate(ctx, b.tx, id)
}

// Insert checks a tag and creates it, as Insert does.
func (b *Batch) Insert(ctx context.Context, t *models.Tag) error {
	if err := Check(t); err != nil {
		return err
	}
	b.gateways[int64(t.GatewayID)] = true
	return insert(ctx, b.tx, t)
}

// Update checks a tag and writes what differs from old, as Update does.
func (b *Batch) Update(ctx context.Context, old, t *models.Tag) error {
	if err := Check(t); err != nil {
		return err
	}
	if t.Alias != old.Alias || t.GatewayID != old.GatewayID {
		b.gateways[int64(t.GatewayID)] = true
	}
	return update(ctx, b.tx, old, t)
}

// Done checks that every tag of the gateways has a name of its own. Call it
// before the commit.
func (b *Batch) Done(ctx context.Context) error {
	ids := make([]int64, 0, len(b.gateways))
	for g := range b.gateways {
		ids = append(ids, g)
	}
	if err := oneAtATime(ctx, b.tx, ids...); err != nil {
		return err
	}
	var alias, one, two string
	err := b.tx.QueryRowContext(ctx, `
		SELECT min(alias), min(code), max(code) FROM tags WHERE gateway_id = ANY($1)
		GROUP BY gateway_id, lower(alias) HAVING count(*) > 1 LIMIT 1`, pq.Array(ids)).Scan(&alias, &one, &two)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return invalid("two tags of the gateway would have the name %q (addresses %s and %s)", alias, one, two)
}

// Mirror writes the tags of a gateway tree as another platform has them, with
// its ids: an edge box's copy of its organization's. They were checked where
// they were written, and only what changed is written here, so that the box's
// revisions are the changes too.
func Mirror(ctx context.Context, tx *sql.Tx, orgID int, tags []models.Tag) error {
	have, err := List(ctx, tx, `JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1`, orgID)
	if err != nil {
		return err
	}
	old := make(map[int]*models.Tag, len(have))
	for i := range have {
		old[have[i].ID] = &have[i]
	}
	cols := models.TagColumnNames("rev", "created_at")
	add := `INSERT INTO tags (` + strings.Join(cols, ", ") + `) VALUES (` + placeholders(len(cols)) + `)` //nolint:gosec // the names of our own columns
	for i := range tags {
		t := tags[i]
		if was := old[t.ID]; was != nil {
			if err := update(ctx, tx, was, &t); err != nil {
				return fmt.Errorf("tag %d: %w", t.ID, err)
			}
			continue
		}
		args, err := models.TagValues(&t, cols)
		if err != nil {
			return fmt.Errorf("tag %d: %w", t.ID, err)
		}
		if _, err := tx.ExecContext(ctx, add, args...); err != nil {
			return fmt.Errorf("tag %d: %w", t.ID, err)
		}
	}
	return nil
}
