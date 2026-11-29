package main

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/lib/pq"
)

// Without organization mode, or without a database, a driver keeps the
// manager's login: an edge box's broker knows no organization's.
func TestDriverMQTTLoginDefaultsToTheManagers(t *testing.T) {
	for _, mode := range []string{"", "platform", "PLATFORM"} {
		u, p, org := driverMQTTLogin(context.Background(), nil, mode, 1, "edge", "pw", 7)
		if u != "edge" || p != "pw" || org != 7 {
			t.Errorf("mode %q: %s %s %d", mode, u, p, org)
		}
	}
}

// Against a real Postgres (OPENEDGE_TEST_DSN, wiped): organization mode gives
// a gateway's driver its organization's login and id; a gateway whose
// organization has none keeps the manager's.
func TestDriverMQTTLoginPerOrganization(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS org_mqtt_credentials, gateways, areas, sites, organizations CASCADE`,
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id))`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT REFERENCES sites(id))`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT REFERENCES areas(id))`,
		`CREATE TABLE org_mqtt_credentials (org_id INT PRIMARY KEY, username TEXT, password TEXT)`,
		`INSERT INTO organizations DEFAULT VALUES`, `INSERT INTO organizations DEFAULT VALUES`,
		`INSERT INTO sites (org_id) VALUES (1), (2)`,
		`INSERT INTO areas (site_id) VALUES (1), (2)`,
		`INSERT INTO gateways (area_id) VALUES (1), (2)`,
		`INSERT INTO org_mqtt_credentials VALUES (1, 'org-1', 'secret-1')`,
	} {
		if _, qerr := db.ExecContext(ctx, q); qerr != nil {
			t.Fatalf("%s: %v", q, qerr)
		}
	}
	u, p, org := driverMQTTLogin(ctx, db, "organization", 1, "core-api", "admin", 0)
	if u != "org-1" || p != "secret-1" || org != 1 {
		t.Errorf("gateway 1: %s %s %d", u, p, org)
	}
	u, _, org = driverMQTTLogin(ctx, db, "organization", 2, "core-api", "admin", 0)
	if u != "core-api" || org != 0 {
		t.Errorf("organization without a login: %s %d", u, org)
	}
}
