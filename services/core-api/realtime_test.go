package main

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

// A value is taken only on its own tag's topic: another organization's tag
// id published on one's own topic is refused.
func TestTagOwners(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("owners_test_%d", time.Now().UnixNano())
	if _, cerr := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); cerr != nil {
		t.Fatal(cerr)
	}
	defer func() { _, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`) }()
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT)`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'GW 1'), (2, 'GW 1')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'Supply Temp'), (2, 'Supply Temp')`,
	} {
		if _, qerr := db.ExecContext(ctx, q); qerr != nil {
			t.Fatalf("%s: %v", q, qerr)
		}
	}
	o := newTagOwners(db)
	if org, ok := o.check(1, "data/acme/plant/line/gw-1/supply-temp"); !ok || org != 1 {
		t.Errorf("own tag: %d %v", org, ok)
	}
	if _, ok := o.check(2, "data/acme/plant/line/gw-1/supply-temp"); ok {
		t.Error("Rival's tag accepted on Acme's topic")
	}
	if _, ok := o.check(99, "data/acme/plant/line/gw-1/supply-temp"); ok {
		t.Error("a tag that does not exist accepted")
	}
	// Renamed: its new topic is taken once the cache is re-read.
	if _, rerr := db.ExecContext(ctx, `UPDATE tags SET alias = 'Mandata' WHERE id = 1`); rerr != nil {
		t.Fatal(rerr)
	}
	o.mu.Lock()
	e := o.m[1]
	e.loaded = time.Now().Add(-time.Minute)
	o.m[1] = e
	o.mu.Unlock()
	if org, ok := o.check(1, "data/acme/plant/line/gw-1/mandata"); !ok || org != 1 {
		t.Errorf("renamed tag: %d %v", org, ok)
	}
}
