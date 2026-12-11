package db

import (
	"context"
	"database/sql"
	"log"
	"sort"
)

// MigrateEnergy creates the tables of the Energia pack (internal/energy,
// docs/modules/ENERGY.md). Idempotent; every table carries org_id (energy_factors
// also has the platform's defaults, with no organization) and every query of
// the package is scoped by it.
//
//   - energy_settings: per organization, the default band calendar, the base
//     temperatures of the degree-days, the acceptance thresholds of a
//     baseline model, the peak alarm's settings.
//   - energy_meters: the meter tree, each meter bound to a tag.
//   - energy_factors: conversion and emission factors by carrier and year.
//   - energy_tariffs: prices by band over a validity period.
//   - energy_daily: what each meter measured each day in each band, in every
//     unit, with its cost: written by the energy_daily job.
//   - energy_variables / energy_variable_daily: the variables that explain
//     consumption (degree-days, production, surface…), from a tag or typed in.
//   - energy_enpis / energy_baselines: EnPIs and their baseline models.
//   - energy_peaks / energy_peak_state: the quarter-hour peaks and the
//     current quarter's alarm.
func MigrateEnergy(ctx context.Context, db *sql.DB) {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS energy_settings (
			org_id INTEGER PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
			calendar TEXT NOT NULL DEFAULT 'it-arera-f123',
			hdd_base DOUBLE PRECISION NOT NULL DEFAULT 18,
			cdd_base DOUBLE PRECISION NOT NULL DEFAULT 22,
			r2_min DOUBLE PRECISION NOT NULL DEFAULT 0.75,
			cv_rmse_max DOUBLE PRECISION NOT NULL DEFAULT 0.20,
			peak_enabled BOOLEAN NOT NULL DEFAULT TRUE,
			peak_min_elapsed_s INTEGER NOT NULL DEFAULT 120,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS energy_meters (
			id SERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			area_id INTEGER REFERENCES areas(id) ON DELETE SET NULL,
			parent_id INTEGER REFERENCES energy_meters(id) ON DELETE SET NULL,
			name TEXT NOT NULL,
			code TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'general',
			carrier TEXT NOT NULL DEFAULT 'electricity',
			tag_id INTEGER REFERENCES tags(id) ON DELETE SET NULL,
			mode TEXT NOT NULL DEFAULT 'counter',
			multiplier DOUBLE PRECISION NOT NULL DEFAULT 1,
			power_tag_id INTEGER REFERENCES tags(id) ON DELETE SET NULL,
			cost_center TEXT NOT NULL DEFAULT '',
			contracted_kw DOUBLE PRECISION,
			peak_threshold_kw DOUBLE PRECISION,
			enabled BOOLEAN NOT NULL DEFAULT TRUE,
			notes TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_energy_meters_org ON energy_meters (org_id)`,
		`CREATE TABLE IF NOT EXISTS energy_factors (
			id SERIAL PRIMARY KEY,
			org_id INTEGER REFERENCES organizations(id) ON DELETE CASCADE,
			carrier TEXT NOT NULL,
			year INTEGER NOT NULL,
			kwh_per_unit DOUBLE PRECISION NOT NULL DEFAULT 0,
			primary_factor DOUBLE PRECISION NOT NULL DEFAULT 0,
			tep_per_unit DOUBLE PRECISION NOT NULL DEFAULT 0,
			co2_location_kg DOUBLE PRECISION NOT NULL DEFAULT 0,
			co2_market_kg DOUBLE PRECISION,
			scope INTEGER NOT NULL DEFAULT 0,
			source TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_energy_factors_key ON energy_factors ((COALESCE(org_id, 0)), carrier, year)`,
		`CREATE TABLE IF NOT EXISTS energy_tariffs (
			id SERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id INTEGER REFERENCES sites(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			carrier TEXT NOT NULL DEFAULT 'electricity',
			calendar TEXT NOT NULL DEFAULT 'it-arera-f123',
			valid_from DATE,
			valid_to DATE,
			prices JSONB NOT NULL DEFAULT '{}',
			fixed_per_unit DOUBLE PRECISION NOT NULL DEFAULT 0,
			currency TEXT NOT NULL DEFAULT 'EUR',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS energy_daily (
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			meter_id INTEGER NOT NULL REFERENCES energy_meters(id) ON DELETE CASCADE,
			day DATE NOT NULL,
			band TEXT NOT NULL DEFAULT '',
			carrier TEXT NOT NULL,
			quantity DOUBLE PRECISION NOT NULL DEFAULT 0,
			kwh DOUBLE PRECISION NOT NULL DEFAULT 0,
			primary_kwh DOUBLE PRECISION NOT NULL DEFAULT 0,
			tep DOUBLE PRECISION NOT NULL DEFAULT 0,
			co2_location_kg DOUBLE PRECISION NOT NULL DEFAULT 0,
			co2_market_kg DOUBLE PRECISION NOT NULL DEFAULT 0,
			cost DOUBLE PRECISION NOT NULL DEFAULT 0,
			tariff_id INTEGER,
			buckets INTEGER NOT NULL DEFAULT 0,
			computed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (meter_id, day, band)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_energy_daily_org_day ON energy_daily (org_id, day)`,
		`CREATE TABLE IF NOT EXISTS energy_variables (
			id SERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			unit TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'manual',
			tag_id INTEGER REFERENCES tags(id) ON DELETE SET NULL,
			aggregate TEXT NOT NULL DEFAULT 'delta',
			base_temp DOUBLE PRECISION,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS energy_variable_daily (
			variable_id INTEGER NOT NULL REFERENCES energy_variables(id) ON DELETE CASCADE,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			day DATE NOT NULL,
			value DOUBLE PRECISION NOT NULL,
			manual BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (variable_id, day)
		)`,
		`CREATE TABLE IF NOT EXISTS energy_enpis (
			id SERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			meter_ids INTEGER[] NOT NULL DEFAULT '{}',
			variable_id INTEGER REFERENCES energy_variables(id) ON DELETE SET NULL,
			unit TEXT NOT NULL DEFAULT '',
			baseline_id INTEGER,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS energy_baselines (
			id SERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			meter_ids INTEGER[] NOT NULL DEFAULT '{}',
			variable_ids INTEGER[] NOT NULL DEFAULT '{}',
			train_from DATE NOT NULL,
			train_to DATE NOT NULL,
			report_from DATE NOT NULL,
			model JSONB,
			accepted BOOLEAN NOT NULL DEFAULT FALSE,
			reason TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS energy_peaks (
			meter_id INTEGER NOT NULL REFERENCES energy_meters(id) ON DELETE CASCADE,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			quarter_start TIMESTAMPTZ NOT NULL,
			average_kw DOUBLE PRECISION NOT NULL,
			max_forecast_kw DOUBLE PRECISION NOT NULL DEFAULT 0,
			threshold_kw DOUBLE PRECISION,
			exceeded BOOLEAN NOT NULL DEFAULT FALSE,
			alarm_event_id INTEGER,
			PRIMARY KEY (meter_id, quarter_start)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_energy_peaks_org ON energy_peaks (org_id, quarter_start)`,
		`CREATE TABLE IF NOT EXISTS energy_peak_state (
			meter_id INTEGER PRIMARY KEY REFERENCES energy_meters(id) ON DELETE CASCADE,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			quarter_start TIMESTAMPTZ NOT NULL,
			max_forecast_kw DOUBLE PRECISION NOT NULL DEFAULT 0,
			alarm_event_id INTEGER,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s); err != nil {
			log.Printf("[DB] energy: %v", err)
		}
	}
	for _, f := range EnergyDefaultFactors() {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO energy_factors (org_id, carrier, year, kwh_per_unit, primary_factor, tep_per_unit,
				co2_location_kg, co2_market_kg, scope, source)
			VALUES (NULL, $1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT ((COALESCE(org_id, 0)), carrier, year) DO NOTHING`,
			f.Carrier, f.Year, f.KWhPerUnit, f.PrimaryFactor, f.TEPPerUnit, f.CO2Location, f.CO2Market, f.Scope, f.Source); err != nil {
			log.Printf("[DB] energy factors: %v", err)
			break
		}
	}
}

// EnergyDefaultFactor is one of the platform's default conversion and
// emission factors (per native unit of the carrier; PrimaryFactor per kWh).
type EnergyDefaultFactor struct {
	Carrier       string
	Year          int
	KWhPerUnit    float64
	PrimaryFactor float64
	TEPPerUnit    float64
	CO2Location   float64
	CO2Market     *float64
	Scope         int
	Source        string
}

// Sources of the Italian defaults. They are starting points, to be checked
// against the latest edition of each publication and changed in Energia →
// Impostazioni → Fattori: an organization overrides any of them year by year,
// and the migration never overwrites a row once it is there.
const (
	energySrcTEPElectricity = "TEP: 0,187 tep/MWh, delibera AEEG EEN 3/08"
	energySrcPrimary        = "Fattore di energia primaria fP,tot: DM 26/06/2015 «Requisiti minimi», all. 1"
	energySrcISPRA          = "CO₂ location-based: ISPRA, «Fattori di emissione per la produzione ed il consumo di energia elettrica in Italia» (consumi), valore indicativo da verificare sull'ultima edizione"
	energySrcAIB            = "CO₂ market-based: AIB, European Residual Mixes (Italia), valore indicativo"
	energySrcGas            = "PCI 34,5 MJ/Sm³ e fattore di emissione: tabella dei parametri standard nazionali (MASE/ISPRA); TEP: circolare MiSE 18/12/2014"
	energySrcHeat           = "Teleriscaldamento: valori di default in assenza di quelli dichiarati dal gestore (DM 26/06/2015); TEP 0,086 tep/MWh termico"
	energySrcInternal       = "Vettore prodotto in sito: escluso dai totali per non contare due volte l'energia (ambito 0)"
)

// EnergyDefaultFactors are the Italian defaults seeded as rows without an
// organization. Electricity's emission factor changes with the generation
// mix year by year; the others do not.
func EnergyDefaultFactors() []EnergyDefaultFactor {
	fp := func(v float64) *float64 { return &v }
	elec := map[int][2]float64{ // year → location-based, market-based (kg CO₂/kWh)
		2022: {0.2570, 0.4570},
		2023: {0.2500, 0.4500},
		2024: {0.2400, 0.4400},
		2025: {0.2350, 0.4350},
	}
	years := make([]int, 0, len(elec))
	for y := range elec {
		years = append(years, y)
	}
	sort.Ints(years)
	var out []EnergyDefaultFactor
	for _, y := range years {
		e := elec[y]
		out = append(out,
			EnergyDefaultFactor{Carrier: "electricity", Year: y, KWhPerUnit: 1, PrimaryFactor: 2.42, TEPPerUnit: 0.000187,
				CO2Location: e[0], CO2Market: fp(e[1]), Scope: 2,
				Source: energySrcTEPElectricity + "; " + energySrcPrimary + "; " + energySrcISPRA + "; " + energySrcAIB},
			EnergyDefaultFactor{Carrier: "natural_gas", Year: y, KWhPerUnit: 9.59, PrimaryFactor: 1.05, TEPPerUnit: 0.000836,
				CO2Location: 1.94, Scope: 1, Source: energySrcGas + "; " + energySrcPrimary},
			EnergyDefaultFactor{Carrier: "heat", Year: y, KWhPerUnit: 1, PrimaryFactor: 1.5, TEPPerUnit: 0.000086,
				CO2Location: 0.25, Scope: 2, Source: energySrcHeat},
			EnergyDefaultFactor{Carrier: "water", Year: y, Scope: 0, Source: "Risorsa, non energia: nessuna conversione"},
			EnergyDefaultFactor{Carrier: "compressed_air", Year: y, KWhPerUnit: 0.11, Scope: 0,
				Source: energySrcInternal + "; 0,11 kWh elettrici per Nm³ a 7 bar (valore tipico)"},
			EnergyDefaultFactor{Carrier: "steam", Year: y, KWhPerUnit: 0.64, Scope: 0,
				Source: energySrcInternal + "; 0,64 kWh/kg (vapore saturo ~10 bar meno l'acqua di alimento). Vapore acquistato: ambito 2 con il fattore del fornitore"},
		)
	}
	return out
}
