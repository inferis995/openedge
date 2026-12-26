package energy

import (
	"context"
	"sort"
	"time"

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
	Coverage
}

// DailyByCarrier is the roots' energy day by day and carrier by carrier
// (siteID 0: every site). A day of which nothing is known is there, covered
// for nothing, when a meter should have measured it.
func (st *Store) DailyByCarrier(ctx context.Context, org, siteID int, p Period) ([]DayCarrier, error) {
	meters, err := st.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	var roots []Meter
	for i := range meters {
		if meters[i].ParentID == nil && (siteID == 0 || meters[i].SiteID == siteID) {
			roots = append(roots, meters[i])
		}
	}
	days, err := st.meterDays(ctx, org, roots, p)
	if err != nil {
		return nil, err
	}
	out := []DayCarrier{}
	at := map[[2]string]int{}
	for i := range days {
		d := &days[i]
		k := [2]string{d.day, d.carrier}
		n, ok := at[k]
		if !ok {
			n = len(out)
			at[k] = n
			out = append(out, DayCarrier{Day: d.day, Carrier: d.carrier})
		}
		c := &out[n]
		c.Quantity, c.KWh, c.Cost, c.CO2Location = c.Quantity+d.Quantity, c.KWh+d.KWh, c.Cost+d.cost, c.CO2Location+d.CO2Location
		c.Coverage = c.with(&d.Coverage)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Day != out[j].Day {
			return out[i].Day < out[j].Day
		}
		return out[i].Carrier < out[j].Carrier
	})
	return out, nil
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
	z, err := st.zones(ctx, org)
	if err != nil {
		return reports.ServerZone()
	}
	return z.of(siteID)
}
