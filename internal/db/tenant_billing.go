package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateTenantBilling creates what tenant energy billing needs (module
// tenant_billing, docs/modules/TENANT_BILLING.md): tenants and their units
// (leased spaces with their area), the billing options of the Energia pack's
// meters (utility, rollover), manual readings and meter replacements,
// allocation rules, tenant tariffs, and the statements with their notes.
// An issued statement is frozen: its lines, readings and amounts are JSON
// written once; the store refuses to change it (corrections are notes).
// Every table carries org_id. Idempotent.
func MigrateTenantBilling(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS tenant_tenants (
			id            SERIAL PRIMARY KEY,
			org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id       INT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			name          TEXT NOT NULL,
			vat_number    TEXT NOT NULL DEFAULT '',
			fiscal_code   TEXT NOT NULL DEFAULT '',
			contact_name  TEXT NOT NULL DEFAULT '',
			email         TEXT NOT NULL DEFAULT '',
			phone         TEXT NOT NULL DEFAULT '',
			address       TEXT NOT NULL DEFAULT '',
			contract_from DATE,
			contract_to   DATE,
			billing_cycle TEXT NOT NULL DEFAULT 'monthly',
			notes         TEXT NOT NULL DEFAULT '',
			active        BOOLEAN NOT NULL DEFAULT true,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (org_id, site_id, name))`,
		`CREATE TABLE IF NOT EXISTS tenant_units (
			id        SERIAL PRIMARY KEY,
			org_id    INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id   INT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			tenant_id INT REFERENCES tenant_tenants(id) ON DELETE SET NULL,
			name      TEXT NOT NULL,
			floor     TEXT NOT NULL DEFAULT '',
			area_m2   DOUBLE PRECISION NOT NULL DEFAULT 0,
			notes     TEXT NOT NULL DEFAULT '',
			UNIQUE (org_id, site_id, name))`,
		`CREATE TABLE IF NOT EXISTS tenant_meters (
			meter_id    INT PRIMARY KEY REFERENCES energy_meters(id) ON DELETE CASCADE,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			utility     TEXT NOT NULL,
			rollover_at DOUBLE PRECISION)`,
		`CREATE TABLE IF NOT EXISTS tenant_readings (
			id       SERIAL PRIMARY KEY,
			org_id   INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			meter_id INT NOT NULL REFERENCES energy_meters(id) ON DELETE CASCADE,
			at       TIMESTAMPTZ NOT NULL,
			value    DOUBLE PRECISION NOT NULL,
			kind     TEXT NOT NULL CHECK (kind IN ('reading', 'replace_old', 'replace_new')),
			note     TEXT NOT NULL DEFAULT '',
			created_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (meter_id, at, kind))`,
		`CREATE INDEX IF NOT EXISTS tenant_readings_meter ON tenant_readings (org_id, meter_id, at)`,
		`CREATE TABLE IF NOT EXISTS tenant_rules (
			id             SERIAL PRIMARY KEY,
			org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id        INT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			name           TEXT NOT NULL,
			utility        TEXT NOT NULL,
			plus           INT[] NOT NULL DEFAULT '{}',
			minus          INT[] NOT NULL DEFAULT '{}',
			method         TEXT NOT NULL,
			shares         JSONB NOT NULL DEFAULT '[]',
			tenant_ids     INT[] NOT NULL DEFAULT '{}',
			include_vacant BOOLEAN NOT NULL DEFAULT false,
			enabled        BOOLEAN NOT NULL DEFAULT true,
			notes          TEXT NOT NULL DEFAULT '',
			UNIQUE (org_id, name))`,
		`CREATE TABLE IF NOT EXISTS tenant_tariffs (
			id                  SERIAL PRIMARY KEY,
			org_id              INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id             INT REFERENCES sites(id) ON DELETE CASCADE,
			name                TEXT NOT NULL,
			utility             TEXT NOT NULL,
			calendar            TEXT NOT NULL DEFAULT '',
			holiday_calendar_id INT,
			prices              JSONB NOT NULL DEFAULT '{}',
			fixed_monthly       DOUBLE PRECISION NOT NULL DEFAULT 0,
			vat_pct             DOUBLE PRECISION NOT NULL DEFAULT 0,
			valid_from          DATE,
			valid_to            DATE,
			currency            TEXT NOT NULL DEFAULT 'EUR',
			UNIQUE (org_id, name))`,
		`CREATE TABLE IF NOT EXISTS tenant_statements (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id     INT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			tenant_id   INT NOT NULL REFERENCES tenant_tenants(id) ON DELETE RESTRICT,
			kind        TEXT NOT NULL CHECK (kind IN ('statement', 'credit_note', 'debit_note')),
			ref_id      INT REFERENCES tenant_statements(id) ON DELETE RESTRICT,
			number      TEXT,
			status      TEXT NOT NULL CHECK (status IN ('draft', 'issued')),
			period_from DATE NOT NULL,
			period_to   DATE NOT NULL,
			currency    TEXT NOT NULL DEFAULT 'EUR',
			tenant      JSONB NOT NULL DEFAULT '{}',
			lines       JSONB NOT NULL DEFAULT '[]',
			meters      JSONB NOT NULL DEFAULT '[]',
			totals      JSONB NOT NULL DEFAULT '{}',
			estimated   BOOLEAN NOT NULL DEFAULT false,
			warnings    JSONB NOT NULL DEFAULT '[]',
			notes       TEXT NOT NULL DEFAULT '',
			zone        TEXT NOT NULL DEFAULT '',
			created_by  TEXT NOT NULL DEFAULT '',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
			issued_by   TEXT NOT NULL DEFAULT '',
			issued_at   TIMESTAMPTZ,
			UNIQUE (org_id, number))`,
		`CREATE INDEX IF NOT EXISTS tenant_statements_tenant ON tenant_statements (org_id, tenant_id, period_from)`,
		// One statement per tenant and period: a second draft replaces the
		// first, an issued one is corrected with notes.
		`CREATE UNIQUE INDEX IF NOT EXISTS tenant_statements_one ON tenant_statements (org_id, tenant_id, period_from, period_to)
			WHERE kind = 'statement'`,
		`CREATE TABLE IF NOT EXISTS tenant_counters (
			org_id INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			kind   TEXT NOT NULL,
			year   INT NOT NULL,
			last   INT NOT NULL DEFAULT 0,
			PRIMARY KEY (org_id, kind, year))`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: tenant billing migration: %v", err)
		}
	}
}
