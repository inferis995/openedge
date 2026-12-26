package energy

import (
	"context"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// UnitPrice is what one kWh of electricity costs at a moment, by the
// organization's tariffs: what other packs (HVAC fault costs, the booked resources'
// savings) price their estimates with when this pack is on.
type UnitPrice struct {
	EURPerKWh float64 `json:"eur_kwh"`
	Currency  string  `json:"currency"`
	Band      string  `json:"band,omitempty"`
	Tariff    string  `json:"tariff"`
}

// ElectricityPriceAt is the price of a kWh of electricity at a site at a
// moment: the site's (or the organization's) tariff valid that day, in the
// band of that moment. ok is false when no tariff applies. A band the
// tariff does not price takes its cheapest priced band, so an estimate
// errs low rather than not at all.
func (st *Store) ElectricityPriceAt(ctx context.Context, org, siteID int, at time.Time) (UnitPrice, bool) {
	tariffs, err := st.ListTariffs(ctx, org)
	if err != nil || len(tariffs) == 0 {
		return UnitPrice{}, false
	}
	loc := st.SiteZone(ctx, org, siteID)
	t := PickTariff(tariffs, Electricity, siteID, at.In(loc).Format("2006-01-02"))
	if t == nil {
		return UnitPrice{}, false
	}
	band := ""
	if cal, err := (&reports.Store{DB: st.DB}).ResolveCalendar(ctx, org, t.Calendar); err == nil && cal != nil {
		if iv := cal.Split(at, at.Add(time.Minute), loc); len(iv) > 0 {
			band = iv[0].Band
		}
	}
	p, ok := t.Prices[band]
	if !ok {
		min := -1.0
		for _, v := range t.Prices {
			if min < 0 || v < min {
				min = v
			}
		}
		p = min
	}
	return UnitPrice{EURPerKWh: p + t.FixedPerUnit, Currency: t.Currency, Band: band, Tariff: t.Name}, true
}
