package db

import (
	"context"
	"log"
)

// MigrateOEE gives the OEE's history the amounts its percentages come from,
// so that days, shifts and lines are added up and not averaged; a figure that
// is not known is NULL. It also makes the table of the bands (tag_bands.go).
// Idempotent; run after oee_profiles, oee_history and tags exist.
func MigrateOEE(ctx context.Context, db Execer) {
	for _, m := range []struct{ what, stmt string }{
		// The values of the run tag that mean the line runs; NULL: above zero.
		{"run range", `ALTER TABLE oee_profiles
			ADD COLUMN IF NOT EXISTS run_from DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS run_to DOUBLE PRECISION`},
		{"unknown figures", `ALTER TABLE oee_history
			ALTER COLUMN oee DROP NOT NULL, ALTER COLUMN availability DROP NOT NULL,
			ALTER COLUMN performance DROP NOT NULL, ALTER COLUMN quality DROP NOT NULL,
			ALTER COLUMN pieces_produced DROP DEFAULT, ALTER COLUMN pieces_good DROP DEFAULT`},
		// Minutes of planned production time, and pieces.
		{"amounts", `ALTER TABLE oee_history
			ADD COLUMN IF NOT EXISTS bucket_end TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS known_min DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS run_min DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS timed_min DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS ideal_min DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS pieces_judged DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS pieces_passed DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS availability_source TEXT,
			ADD COLUMN IF NOT EXISTS performance_source TEXT,
			ADD COLUMN IF NOT EXISTS quality_source TEXT,
			ADD COLUMN IF NOT EXISTS notes TEXT[] NOT NULL DEFAULT '{}'`},
		// Two shifts may begin together: a row of a shift is unique by it.
		{"unique rows", `ALTER TABLE oee_history DROP CONSTRAINT IF EXISTS oee_history_profile_id_bucket_start_bucket_size_key`},
		{"unique periods", `CREATE UNIQUE INDEX IF NOT EXISTS uq_oee_history_period
			ON oee_history (profile_id, bucket_size, bucket_start) WHERE bucket_size <> 'shift'`},
		{"unique shifts", `CREATE UNIQUE INDEX IF NOT EXISTS uq_oee_history_shift
			ON oee_history (profile_id, shift_id, bucket_start) WHERE bucket_size = 'shift'`},
		{"tag_bands", tagBandsTable},
	} {
		if _, err := db.ExecContext(ctx, m.stmt); err != nil {
			log.Printf("Warning: OEE %s: %v", m.what, err)
		}
	}
}
