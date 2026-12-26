// Package tagstore reads and writes the tags table: the one place where a tag
// is checked, created and changed, whoever asks for it (the form, the
// spreadsheet, bulk engineering, a device scan, the CLI, the MCP tools).
//
// The columns are listed once, in internal/models. Every change leaves a row
// in tag_revisions, written by a trigger (internal/db/tag_columns.go); As says
// whose it is.
package tagstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

// DB is a *sql.DB, a *sql.Tx or a *sql.Conn.
type DB interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// InvalidError is a tag that cannot be saved, for a reason the person who
// wrote it can correct.
type InvalidError struct{ Err error }

func (e InvalidError) Error() string { return e.Err.Error() }
func (e InvalidError) Unwrap() error { return e.Err }

func invalid(format string, args ...interface{}) error {
	return InvalidError{fmt.Errorf(format, args...)}
}

// ErrChanged is a change made on a revision that is no longer the tag's.
var ErrChanged = errors.New("somebody else changed the tag in the meantime: read it again and repeat the change")

// ErrNotFound is a tag that does not exist.
var ErrNotFound = errors.New("tag not found")

// As signs what the transaction does to the tags: who, and through what.
func As(ctx context.Context, tx *sql.Tx, user, source string) error {
	_, err := tx.ExecContext(ctx, `SELECT set_config('openedge.user', $1, true), set_config('openedge.source', $2, true)`, user, source)
	return err
}

// Get reads one tag.
func Get(ctx context.Context, db DB, id int) (*models.Tag, error) {
	return one(db.QueryRowContext(ctx, `SELECT `+models.TagColumns("")+` FROM tags WHERE id = $1`, id))
}

// GetForUpdate reads one tag and holds it until the transaction ends.
func GetForUpdate(ctx context.Context, tx *sql.Tx, id int) (*models.Tag, error) {
	return one(tx.QueryRowContext(ctx, `SELECT `+models.TagColumns("")+` FROM tags WHERE id = $1 FOR UPDATE`, id))
}

func one(row *sql.Row) (*models.Tag, error) {
	var t models.Tag
	if err := models.ScanTag(row, &t); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &t, nil
}

// List reads the tags of a query. rest is what follows "FROM tags t".
func List(ctx context.Context, db DB, rest string, args ...interface{}) ([]models.Tag, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+models.TagColumns("t")+` FROM tags t `+rest, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []models.Tag{}
	for rows.Next() {
		var t models.Tag
		if err := models.ScanTag(rows, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Check says what is wrong with a tag, and puts it in canonical form.
func Check(t *models.Tag) error {
	if err := t.Validate(); err != nil {
		return InvalidError{err}
	}
	cfg := scaling.FromTag(t)
	if err := cfg.Validate(t.DataType); err != nil {
		return InvalidError{err}
	}
	return nil
}

// notWritten are the columns a caller does not set with the others: the
// database's, and the forced value, which has its own command.
var (
	serverColumns = []string{"id", "rev", "created_at"}
	forceColumns  = []string{"forced_value", "forced_until", "forced_by", "forced_reason", "forced_at"}
)

// insertColumns are the columns an INSERT gives: the database makes the rest.
var insertColumns = models.TagColumnNames(append(slices.Clone(serverColumns), "sort_order")...)

// Insert checks a tag and creates it, at the end of its gateway's list, and
// fills in what the database decided (id, order, revision).
func Insert(ctx context.Context, db DB, t *models.Tag) error {
	if err := Check(t); err != nil {
		return err
	}
	if err := freeAlias(ctx, db, t); err != nil {
		return err
	}
	return insert(ctx, db, t)
}

func insert(ctx context.Context, db DB, t *models.Tag) error {
	args, err := models.TagValues(t, insertColumns)
	if err != nil {
		return err
	}
	return models.ScanTag(db.QueryRowContext(ctx, `INSERT INTO tags (`+strings.Join(insertColumns, ", ")+`, sort_order)
		VALUES (`+placeholders(len(args))+`, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM tags WHERE gateway_id = $1))
		RETURNING `+models.TagColumns(""), args...), t)
}

func placeholders(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if i > 1 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "$%d", i)
	}
	return b.String()
}

// oneAtATime holds the gateways until the transaction ends: two people who
// create tags on one gateway at the same time are answered one after the
// other, and the second one sees the names the first one took.
func oneAtATime(ctx context.Context, db DB, gateways ...int64) error {
	// Not a lock on the gateway's row: that takes the right to change it, which
	// the drivers that create tags of their own do not have.
	_, err := db.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('tags of gateway ' || g, 0))
		FROM (SELECT g FROM unnest($1::bigint[]) g ORDER BY g) x`, pq.Array(gateways))
	return err
}

// freeAlias refuses a name another tag of the same gateway has. Two tags with
// one name share one topic of the Unified Namespace, and whoever reads it
// gets one or the other.
func freeAlias(ctx context.Context, db DB, t *models.Tag) error {
	if err := oneAtATime(ctx, db, int64(t.GatewayID)); err != nil {
		return err
	}
	var id int
	var code string
	err := db.QueryRowContext(ctx, `SELECT id, code FROM tags WHERE gateway_id = $1 AND lower(alias) = lower($2) AND id <> $3 LIMIT 1`,
		t.GatewayID, t.Alias, t.ID).Scan(&id, &code)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return InvalidError{&models.FieldError{Field: "alias", Code: models.FieldTaken,
		Message: fmt.Sprintf("the gateway already has a tag named %q (tag %d, address %s)", t.Alias, id, code)}}
}
