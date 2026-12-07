package orgzone

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"":                  "",
		"  ":                "",
		"Europe/Rome":       "Europe/Rome",
		" America/New_York": "America/New_York",
		"UTC":               "UTC",
	} {
		got, err := Normalize(in)
		if err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"Local", "local", "Europe/Atlantide", "+02:00", "../../etc/passwd", strings.Repeat("a", 65)} {
		if _, err := Normalize(in); err == nil {
			t.Errorf("Normalize(%q) accepted", in)
		}
	}
}

func TestNamesAndLocation(t *testing.T) {
	z := Zones{Org: "Europe/Rome", Sites: map[int]string{2: "America/New_York"}}
	if got := z.Names(2); len(got) != 2 || got[0] != "America/New_York" || got[1] != "Europe/Rome" {
		t.Errorf("site 2: %v", got)
	}
	if got := z.Names(3); len(got) != 1 || got[0] != "Europe/Rome" {
		t.Errorf("site without a zone: %v", got)
	}
	if got := z.Names(0); len(got) != 1 || got[0] != "Europe/Rome" {
		t.Errorf("organization: %v", got)
	}
	if got := (Zones{}).Names(2); len(got) != 0 {
		t.Errorf("nothing set: %v", got)
	}
	if loc := z.Location(2, time.UTC); loc.String() != "America/New_York" {
		t.Errorf("Location(2) = %s", loc)
	}
	// Nothing set: the fallback, unchanged, as before.
	if loc := (Zones{}).Location(1, time.UTC); loc != time.UTC {
		t.Errorf("fallback: %s", loc)
	}
	// A broken name in the database does not break the day: next one.
	if loc := (Zones{Org: "Europe/Rome", Sites: map[int]string{1: "Nope/Nope"}}).Location(1, time.UTC); loc.String() != "Europe/Rome" {
		t.Errorf("broken site zone: %s", loc)
	}
}

// Against a real Postgres (OPENEDGE_TEST_DSN), in a schema of its own.
func TestLoad(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("orgzone_test_%d", time.Now().UnixNano())
	if _, cerr := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); cerr != nil {
		t.Fatal(cerr)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	d, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`INSERT INTO organizations (name) VALUES ('A'), ('B')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'SA1'), (1, 'SA2'), (2, 'SB')`,
	} {
		if _, qerr := d.ExecContext(ctx, q); qerr != nil {
			t.Fatal(qerr)
		}
	}
	// An older schema, without the columns: no zone, no error.
	if z := Load(ctx, d, 1); z.Org != "" || len(z.Sites) != 0 {
		t.Fatalf("without the columns: %+v", z)
	}
	for _, q := range []string{
		`ALTER TABLE organizations ADD COLUMN IF NOT EXISTS timezone TEXT`,
		`ALTER TABLE sites ADD COLUMN IF NOT EXISTS timezone TEXT`,
		// Twice: the migration is idempotent.
		`ALTER TABLE organizations ADD COLUMN IF NOT EXISTS timezone TEXT`,
		`UPDATE organizations SET timezone = 'Europe/Rome' WHERE id = 1`,
		`UPDATE sites SET timezone = 'America/New_York' WHERE id = 2`,
		`UPDATE sites SET timezone = 'Asia/Tokyo' WHERE id = 3`,
	} {
		if _, qerr := d.ExecContext(ctx, q); qerr != nil {
			t.Fatal(qerr)
		}
	}
	z := Load(ctx, d, 1)
	if z.Org != "Europe/Rome" || len(z.Sites) != 1 || z.Sites[2] != "America/New_York" {
		t.Fatalf("org 1: %+v", z)
	}
	// Scoped by organization: org 2's site is not org 1's.
	if _, ok := z.Sites[3]; ok {
		t.Fatal("org 1 read org 2's site")
	}
	if z2 := Load(ctx, d, 2); z2.Org != "" || z2.Location(3, time.UTC).String() != "Asia/Tokyo" || z2.Location(0, time.UTC) != time.UTC {
		t.Fatalf("org 2: %+v", z2)
	}
}
