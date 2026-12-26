package db

import (
	"database/sql"
	"errors"
	"testing"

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
		var out sql.NullString
		if err := owner.QueryRowContext(t.Context(), query, 1).Scan(&out); err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s: %v", table, err)
		}
	}
	if _, err := plantscope.Load(t.Context(), owner, 1); err != nil {
		t.Errorf("the limits: %v", err)
	}
}
