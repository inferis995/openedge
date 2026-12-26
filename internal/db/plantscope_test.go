package db

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// The queries that tell which sites and areas a stored object is about, and
// the one that reads a user's limits, run on the schema as it is now: a column
// renamed there would otherwise answer an error to every limited account.
func TestPlantScopeReadsTheSchema(t *testing.T) {
	owner, dsn := testDatabase(t)
	baseSchemaIn(t, owner)
	if err := MigrateOther(configOf(t, dsn)); err != nil {
		t.Fatal(err)
	}
	for table, query := range plantscope.Documents {
		var id int
		var out sql.NullString
		if err := owner.QueryRowContext(t.Context(), query, pq.Array([]int64{1, 2})).Scan(&id, &out); err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s: %v", table, err)
		}
	}
	if _, err := plantscope.Load(t.Context(), owner, 1); err != nil {
		t.Errorf("the limits: %v", err)
	}
	if _, err := plantscope.FreedWithoutSite(t.Context(), owner, 1); err != nil {
		t.Errorf("who is limited to a site: %v", err)
	}
}
