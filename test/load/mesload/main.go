// mesload loads the MES of an OpenEdge stack as a large plant would and
// measures it.
//
//	mesload -dsn postgres://… -api http://127.0.0.1:18082 seed
//	mesload -dsn postgres://… -api http://127.0.0.1:18082 -mqtt 127.0.0.1:1884 bench
//	mesload -dsn postgres://… explain
//
// seed makes the organization "Carico" and fills it, in bulk, with what a
// plant of 5 sites and 200 machines accumulates over a year (sizes scaled
// by -scale): 50,000 production orders with a routing of five operations
// and custom fields, their events, 500,000 lots and a million genealogy
// links, 200,000 stops, 2 million SPC subgroups, 100,000 non-conformities
// with their CAPA, 500,000 labor entries, 2,000 batches with a valid
// electronic batch record, ERP imports and confirmations. The structure
// (organization, reason tree, defect catalog, custom fields, detectors) is
// made through the API, the volume with INSERT … SELECT generate_series in
// the database, then ANALYZE.
//
// bench runs -users concurrent users for -duration over the MES endpoints
// the pages call (lists, details, dashboards, Pareto, reports, the operator
// panel, CSV export) while 200 machine counters feed the running orders
// through the Unified Namespace, and prints p50/p95/p99 per endpoint; it
// also times the scheduler on the released orders. explain prints the
// slowest statements Postgres saw (pg_stat_statements, when loaded).
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	_ "github.com/lib/pq"
)

type config struct {
	dsn, api, user, pass string
	mqtt                 string
	scale                float64
	users                int
	duration             time.Duration
	jsonOut              string
	only, skip           string
}

func main() {
	var c config
	flag.StringVar(&c.dsn, "dsn", "", "Postgres DSN of the stack's database")
	flag.StringVar(&c.api, "api", "http://127.0.0.1:18082", "core-api base URL")
	flag.StringVar(&c.user, "user", "admin", "global administrator")
	flag.StringVar(&c.pass, "pass", os.Getenv("OPENEDGE_LOAD_PASSWORD"), "its password")
	flag.StringVar(&c.mqtt, "mqtt", "127.0.0.1:1884", "MQTT broker host:port (bench: the machine counters)")
	flag.Float64Var(&c.scale, "scale", 1, "seed: size factor (1 = the full plant)")
	flag.IntVar(&c.users, "users", 50, "bench: concurrent users")
	flag.DurationVar(&c.duration, "duration", 2*time.Minute, "bench: how long")
	flag.StringVar(&c.jsonOut, "json", "", "bench: also write the results as JSON to this file")
	flag.StringVar(&c.only, "only", "", "bench: only the endpoints whose name contains this")
	flag.StringVar(&c.skip, "skip", "", "bench: leave out the endpoints whose name contains this")
	flag.Parse()
	if c.dsn == "" || flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: mesload -dsn … [-api …] seed|bench|explain")
		os.Exit(2)
	}
	db, err := sql.Open("postgres", c.dsn)
	if err != nil {
		log.Fatal(err)
	}
	db.SetMaxOpenConns(8)
	defer func() { _ = db.Close() }()
	switch flag.Arg(0) {
	case "seed":
		err = seed(db, &c)
	case "batches":
		err = reseedBatches(db, &c)
	case "bench":
		err = bench(db, &c)
	case "explain":
		err = explain(db)
	default:
		err = fmt.Errorf("unknown command %q", flag.Arg(0))
	}
	if err != nil {
		_ = db.Close()
		log.Fatal(err) //nolint:gocritic // closed just above
	}
}
