package energy

import (
	"context"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// DayCarrier is a day's energy of one carrier, from the roots of the tree.
type DayCarrier struct {
	Day         string  `json:"day"`
	Carrier     string  `json:"carrier"`
	Quantity    float64 `json:"quantity"`
	KWh         float64 `json:"kwh"`
	Cost        float64 `json:"cost"`
	CO2Location float64 `json:"co2_location_kg"`
}

// DailyByCarrier is the roots' energy day by day and carrier by carrier
// (siteID 0: every site).
func (st *Store) DailyByCarrier(ctx context.Context, org, siteID int, p Period) ([]DayCarrier, error) {
	rows, err := st.DB.QueryContext(ctx, `
		SELECT to_char(d.day, 'YYYY-MM-DD'), d.carrier, SUM(d.quantity), SUM(d.kwh), SUM(d.cost), SUM(d.co2_location_kg)
		FROM energy_daily d JOIN energy_meters m ON m.id = d.meter_id
		WHERE d.org_id = $1 AND m.org_id = $1 AND m.parent_id IS NULL AND ($2 = 0 OR m.site_id = $2)
		  AND d.day >= $3 AND d.day < $4
		GROUP BY d.day, d.carrier ORDER BY d.day, d.carrier`, org, siteID, p.From, p.To)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DayCarrier{}
	for rows.Next() {
		var d DayCarrier
		if err := rows.Scan(&d.Day, &d.Carrier, &d.Quantity, &d.KWh, &d.Cost, &d.CO2Location); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Summary for the dashboard: the balance and the days.
type DashboardData struct {
	Balance *Balance     `json:"balance"`
	Days    []DayCarrier `json:"days"`
}

// Dashboard is what the energy dashboard shows over a period.
func (st *Store) Dashboard(ctx context.Context, org, siteID int, p Period) (*DashboardData, error) {
	b, err := st.Balance(ctx, org, siteID, p)
	if err != nil {
		return nil, err
	}
	days, err := st.DailyByCarrier(ctx, org, siteID, p)
	if err != nil {
		return nil, err
	}
	return &DashboardData{Balance: b, Days: days}, nil
}

// SiteZone is the time zone of a site's energy days: the report settings',
// else the site's or the organization's own, else the server's.
func (st *Store) SiteZone(ctx context.Context, org, siteID int) *time.Location {
	rs, err := (&reports.Store{DB: st.DB}).GetSettings(ctx, org)
	if err != nil {
		return reports.ServerZone()
	}
	loc, err := rs.ZoneOr("", siteID, orgzone.Load(ctx, st.DB, org).Names(siteID)...)
	if err != nil || loc == nil {
		return reports.ServerZone()
	}
	return loc
}
