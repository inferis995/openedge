package fdd

import (
	"context"
	"database/sql"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// PriceAt is the price of electricity for a unit at a moment: the Energia
// pack's tariff of the unit's site (or the organization's) in the band of
// that moment when the pack is on and has one, else the FDD settings'
// €/kWh. The pack being off, or without a tariff, degrades to the setting;
// it never fails a fault.
func PriceAt(ctx context.Context, db *sql.DB, org, siteID int, at time.Time, s Settings) Price {
	fallback := Price{EURPerKWh: s.PriceEURKWh, Currency: s.Currency, Source: "configured"}
	if db == nil || !modules.Enabled(ctx, db, org, modules.Energy) {
		return fallback
	}
	p, ok := (&energy.Store{DB: db}).ElectricityPriceAt(ctx, org, siteID, at)
	if !ok {
		return fallback
	}
	return Price{EURPerKWh: p.EURPerKWh, Currency: p.Currency, Source: "energy", Band: p.Band, Tariff: p.Tariff}
}

// MeteredPower is the current power of the unit's energy meter (kW), when
// the Energia pack is on and the meter reads a power: read through current,
// which gives a tag's live value.
func MeteredPower(ctx context.Context, db *sql.DB, org, meterID int, current func(tagID int) (float64, bool)) *float64 {
	if meterID <= 0 || db == nil || current == nil || !modules.Enabled(ctx, db, org, modules.Energy) {
		return nil
	}
	m, err := (&energy.Store{DB: db}).GetMeter(ctx, org, meterID)
	if err != nil || m == nil {
		return nil
	}
	tag, isCounter, ok := m.PeakTag()
	if !ok || isCounter {
		return nil
	}
	v, ok := current(tag)
	if !ok {
		return nil
	}
	if m.PowerTagID == nil {
		v *= m.Multiplier
	}
	return &v
}
