package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateForecastOutlook creates the tables of the forecasts weeks ahead
// (internal/forecast, docs/modules/FORECASTING.md). Idempotent; both carry
// org_id. After the CMMS, MES and energy tables, which a question may refer to.
//
//   - forecast_questions: what people ask — when a tag reaches a value, how
//     much a counter or an energy meter totals by a date — with the latest
//     answer. next_run_at is when it is answered again; alerted is the
//     occurrence a notification was sent for, so it is sent once.
//   - forecast_outlooks: the answers nobody had to ask for (maintenance due by
//     run hours, spare parts running out, production orders, energy at the end
//     of the month), one row per plan, part, order or meter.
func MigrateForecastOutlook(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS forecast_questions (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name        TEXT NOT NULL DEFAULT '' CHECK (length(name) <= 160),
			kind        TEXT NOT NULL CHECK (kind IN ('reach','total')),
			tag_id      INT REFERENCES tags(id) ON DELETE CASCADE,
			meter_id    INT REFERENCES energy_meters(id) ON DELETE CASCADE,
			metric      TEXT NOT NULL DEFAULT '',
			target      DOUBLE PRECISION,
			direction   TEXT NOT NULL DEFAULT '',
			keep_jumps  BOOLEAN NOT NULL DEFAULT FALSE,
			period      TEXT NOT NULL DEFAULT '',
			from_day    DATE,
			to_day      DATE,
			notify      BOOLEAN NOT NULL DEFAULT FALSE,
			notify_days INT NOT NULL DEFAULT 7 CHECK (notify_days BETWEEN 0 AND 90),
			created_by  INT REFERENCES users(id) ON DELETE SET NULL,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			answer      JSONB,
			answered_at TIMESTAMPTZ,
			next_run_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			alerted     TEXT NOT NULL DEFAULT '',
			CHECK ((tag_id IS NULL) <> (meter_id IS NULL))
		)`,
		`CREATE INDEX IF NOT EXISTS idx_forecast_questions_org ON forecast_questions (org_id)`,
		`CREATE INDEX IF NOT EXISTS idx_forecast_questions_next_run ON forecast_questions (next_run_at)`,
		`CREATE TABLE IF NOT EXISTS forecast_outlooks (
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			source      TEXT NOT NULL CHECK (source IN ('maintenance','part','order','energy')),
			ref_id      BIGINT NOT NULL,
			title       TEXT NOT NULL DEFAULT '',
			subject     TEXT NOT NULL DEFAULT '',
			unit        TEXT NOT NULL DEFAULT '',
			facts       JSONB NOT NULL DEFAULT '{}',
			answer      JSONB NOT NULL,
			computed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (org_id, source, ref_id)
		)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: forecast outlook tables: %v", err)
		}
	}
}
