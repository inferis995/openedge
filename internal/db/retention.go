package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"
)

// How long process history is kept.
//
// One setting decides: historian_retention_days. There used to be two for the
// same TimescaleDB policy — db_retention_days (seeded at 90, applied by the
// System page on every save) and historian_retention_days (seeded at 365,
// applied at start-up) — so changing any field of that page cut a year of
// history to 90 days within seconds, and a restart installed the 90-day policy
// for the moment it took to reach the 365-day one, which was enough for
// TimescaleDB's scheduler to run it.
//
// The rules that follow from it:
//   - a policy is written only here, from the one setting;
//   - it is written once, with the final value: never a shorter window first;
//   - when the setting cannot be read, nothing is written. A guess that is too
//     short deletes data nobody can bring back; no change deletes nothing.

// DefaultHistorianRetentionDays is the window of an installation that never
// chose one.
const DefaultHistorianRetentionDays = 365

// MaxHistorianRetentionDays bounds the setting (0 means "for ever").
const MaxHistorianRetentionDays = 3650

const (
	historianRetentionKey = "historian_retention_days"
	// The name older releases read. It is kept, always equal to the current
	// one, because a rollback to such a release applies it: a missing or
	// stale value there would delete history.
	legacyRetentionKey = "db_retention_days"
)

// The rollups outlive the raw samples, so a chart over a long period stays
// complete: the 1-minute one as long as the raw data (it is the largest), the
// 1-hour one three times as long, the 1-day one for ever.
var rollupRetention = []struct {
	view   string
	factor int
}{
	{"tag_history_1m", 1},
	{"tag_history_1h", 3},
}

// ShorterRetention reports whether going from current to next days deletes
// data (0 = for ever).
func ShorterRetention(current, next int) bool {
	if next <= 0 {
		return false
	}
	return current <= 0 || next < current
}

// HistorianRetentionDays reads the configured window. An error means the
// window is unknown: callers must not apply one.
func HistorianRetentionDays(ctx context.Context, db *sql.DB) (int, error) {
	days, found, err := readDays(ctx, db, historianRetentionKey)
	if err != nil {
		return 0, err
	}
	if !found {
		return DefaultHistorianRetentionDays, nil
	}
	return days, nil
}

func readDays(ctx context.Context, db *sql.DB, key string) (days int, found bool, err error) {
	var raw string
	err = db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = $1`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("reading %s: %w", key, err)
	}
	days, err = strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || days < 0 {
		return 0, false, fmt.Errorf("%s is %q, not a number of days", key, raw)
	}
	return days, true, nil
}

// SetHistorianRetention stores the window and applies it, exactly as chosen.
// The caller has had a shorter one confirmed (ShorterRetention).
func SetHistorianRetention(ctx context.Context, db *sql.DB, days int) error {
	if days < 0 || days > MaxHistorianRetentionDays {
		return fmt.Errorf("retention must be between 0 and %d days", MaxHistorianRetentionDays)
	}
	if err := storeRetention(ctx, db, days); err != nil {
		return err
	}
	applyRetention(db, days, false)
	return nil
}

func storeRetention(ctx context.Context, db *sql.DB, days int) error {
	v := strconv.Itoa(days)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO global_settings (key, value, description) VALUES
			($1, $3, 'Number of days to retain historian data. 0 disables automatic cleanup.'),
			($2, $3, 'Same as historian_retention_days; read by releases before 4.0.')
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		historianRetentionKey, legacyRetentionKey, v); err != nil {
		return fmt.Errorf("storing the retention window: %w", err)
	}
	return nil
}

// ApplyHistorianRetention installs the configured window at start-up and
// returns it.
//
// An installation of an older release may hold two different values. The
// longer one wins: whoever asked to keep more keeps it, and nothing is deleted
// by an upgrade.
func ApplyHistorianRetention(ctx context.Context, db *sql.DB) (int, error) {
	days, err := HistorianRetentionDays(ctx, db)
	if err != nil {
		return 0, err
	}
	legacy, found, err := readDays(ctx, db, legacyRetentionKey)
	if err != nil {
		return 0, err
	}
	if found && legacy != days && ShorterRetention(legacy, days) {
		//nolint:gosec // G706: two constants and two integers, no text from outside
		log.Printf("[RETENTION] %s (%d) and %s (%d) disagree: keeping the longer window",
			historianRetentionKey, days, legacyRetentionKey, legacy)
		days = legacy
	}
	if err := storeRetention(ctx, db, days); err != nil {
		return 0, err
	}
	applyRetention(db, days, true)
	return days, nil
}

// applyRetention makes TimescaleDB's policies match. atStartup leaves a
// rollup's longer policy alone: an upgrade is not a request to delete.
func applyRetention(db *sql.DB, days int, atStartup bool) {
	EnsureRetentionPolicies(db, days)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, r := range rollupRetention {
		if !isContinuousAggregate(ctx, db, r.view) {
			continue
		}
		want := days * r.factor
		if atStartup && days > 0 {
			if have, ok, err := policyDays(ctx, db, r.view); err != nil {
				log.Printf("[RETENTION] could not read the policy of %s, left as it is: %v", r.view, err)
				continue
			} else if ok && have > want {
				continue
			}
		}
		setRetentionPolicy(ctx, db, r.view, want)
	}
}

// setRetentionPolicy gives a hypertable or rollup a window of days (0 = none).
// A policy that already says so is left alone: replacing it makes TimescaleDB
// run it again at once, for nothing.
func setRetentionPolicy(ctx context.Context, db *sql.DB, relation string, days int) {
	have, ok, err := policyDays(ctx, db, relation)
	if err != nil {
		log.Printf("[RETENTION] could not read the policy of %s, left as it is: %v", relation, err)
		return
	}
	if (days <= 0 && !ok) || (days > 0 && ok && have == days) {
		return
	}
	// One transaction: the scheduler never sees the relation without the
	// policy, or with a half-made one.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("[RETENTION] could not set retention on %s: %v", relation, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`SELECT remove_retention_policy($1::regclass, if_exists => TRUE)`, relation); err != nil {
		log.Printf("[RETENTION] could not replace the policy of %s: %v", relation, err)
		return
	}
	if days > 0 {
		if _, err := tx.ExecContext(ctx,
			`SELECT add_retention_policy($1::regclass, make_interval(days => $2::int))`, relation, days); err != nil {
			log.Printf("[RETENTION] could not set retention on %s: %v", relation, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("[RETENTION] could not set retention on %s: %v", relation, err)
		return
	}
	if days <= 0 {
		log.Printf("[RETENTION] %s: retention disabled, data kept indefinitely", relation)
		return
	}
	//nolint:gosec // G706: a relation named in this file and an integer
	log.Printf("[RETENTION] %s: chunks older than %d days dropped automatically", relation, days)
}

// policyDays is the window of the policy installed on a hypertable or rollup.
// A rollup's job is listed under the view's name or its materialization
// hypertable's, depending on the TimescaleDB version.
func policyDays(ctx context.Context, db *sql.DB, relation string) (days int, ok bool, err error) {
	var d float64
	err = db.QueryRowContext(ctx, `
		SELECT EXTRACT(EPOCH FROM (j.config->>'drop_after')::interval) / 86400
		FROM timescaledb_information.jobs j
		WHERE j.proc_name = 'policy_retention'
		  AND (j.hypertable_name = $1 OR j.hypertable_name =
			(SELECT ca.materialization_hypertable_name
			 FROM timescaledb_information.continuous_aggregates ca WHERE ca.view_name = $1))
		LIMIT 1`, relation).Scan(&d)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return int(math.Round(d)), true, nil
}

func isContinuousAggregate(ctx context.Context, db *sql.DB, view string) bool {
	var exists bool
	if err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM timescaledb_information.continuous_aggregates WHERE view_name = $1)`,
		view).Scan(&exists); err != nil {
		return false
	}
	return exists
}
