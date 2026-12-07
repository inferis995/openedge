package energy

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Tariff prices a carrier by band over a validity period. The bands are a
// report calendar's (internal/reports): the ARERA F1/F2/F3 preset, or a
// calendar the organization made ("calendar:<id>").
type Tariff struct {
	ID       int    `json:"id"`
	OrgID    int    `json:"org_id"`
	SiteID   *int   `json:"site_id"` // nil: every site of the organization
	Name     string `json:"name"`
	Carrier  string `json:"carrier"`
	Calendar string `json:"calendar"`
	// ValidFrom and ValidTo are dates (YYYY-MM-DD), ValidTo included; empty
	// means open.
	ValidFrom string `json:"valid_from"`
	ValidTo   string `json:"valid_to"`
	// Prices per native unit (€/kWh, €/Sm³) by band key.
	Prices map[string]float64 `json:"prices"`
	// FixedPerUnit is added to every band: network charges, system charges,
	// excise, when they are paid per unit.
	FixedPerUnit float64 `json:"fixed_per_unit"`
	Currency     string  `json:"currency"`
}

// Normalize fills the defaults.
func (t *Tariff) Normalize() {
	t.Name = strings.TrimSpace(t.Name)
	if t.Carrier == "" {
		t.Carrier = Electricity
	}
	if t.Calendar == "" {
		t.Calendar = "it-arera-f123"
	}
	if t.Currency == "" {
		t.Currency = "EUR"
	}
	if t.Prices == nil {
		t.Prices = map[string]float64{}
	}
}

// Validate checks the tariff alone; that a calendar:<id> belongs to the
// organization is the store's check.
func (t *Tariff) Validate() error {
	if t.Name == "" || len(t.Name) > 120 {
		return fmt.Errorf("a tariff needs a name of 1 to 120 characters")
	}
	if _, ok := CarrierByKey(t.Carrier); !ok {
		return fmt.Errorf("unknown carrier %q", t.Carrier)
	}
	if !strings.HasPrefix(t.Calendar, "calendar:") {
		if _, ok := reports.Presets[t.Calendar]; !ok {
			return fmt.Errorf("unknown calendar %q", t.Calendar)
		}
	}
	if err := t.validateDates(); err != nil {
		return err
	}
	return t.validatePrices()
}

// validateDates checks the validity.
func (t *Tariff) validateDates() error {
	var from, to time.Time
	var err error
	if t.ValidFrom != "" {
		if from, err = time.Parse("2006-01-02", t.ValidFrom); err != nil {
			return fmt.Errorf("valid_from is YYYY-MM-DD")
		}
	}
	if t.ValidTo != "" {
		if to, err = time.Parse("2006-01-02", t.ValidTo); err != nil {
			return fmt.Errorf("valid_to is YYYY-MM-DD")
		}
	}
	if !from.IsZero() && !to.IsZero() && to.Before(from) {
		return fmt.Errorf("valid_to is before valid_from")
	}
	return nil
}

// validatePrices checks the prices and the fixed part.
func (t *Tariff) validatePrices() error {
	if len(t.Prices) == 0 {
		return fmt.Errorf("give a price for at least one band")
	}
	if len(t.Prices) > 12 {
		return fmt.Errorf("at most 12 bands")
	}
	for k, v := range t.Prices {
		if k == "" || len(k) > 32 {
			return fmt.Errorf("band keys are 1 to 32 characters")
		}
		if v < 0 || v > 1e4 || math.IsNaN(v) {
			return fmt.Errorf("price of band %s out of range", k)
		}
	}
	if t.FixedPerUnit < 0 || t.FixedPerUnit > 1e4 || math.IsNaN(t.FixedPerUnit) {
		return fmt.Errorf("fixed_per_unit out of range")
	}
	if len(t.Currency) > 8 {
		return fmt.Errorf("currency is at most 8 characters")
	}
	return nil
}

// ValidOn reports whether the tariff applies on a day (YYYY-MM-DD).
func (t *Tariff) ValidOn(day string) bool {
	if t.ValidFrom != "" && day < t.ValidFrom {
		return false
	}
	if t.ValidTo != "" && day > t.ValidTo {
		return false
	}
	return true
}

// Price is the price of one native unit consumed in band.
func (t *Tariff) Price(band string) float64 {
	return t.Prices[band] + t.FixedPerUnit
}

// PickTariff chooses the tariff of a meter on a day: same carrier, valid on
// the day, the site's own before the organization-wide one, then the one
// that started last. nil when none applies.
func PickTariff(tariffs []Tariff, carrier string, siteID int, day string) *Tariff {
	var cands []*Tariff
	for i := range tariffs {
		t := &tariffs[i]
		if t.Carrier != carrier || !t.ValidOn(day) {
			continue
		}
		if t.SiteID != nil && *t.SiteID != siteID {
			continue
		}
		cands = append(cands, t)
	}
	if len(cands) == 0 {
		return nil
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if (a.SiteID != nil) != (b.SiteID != nil) {
			return a.SiteID != nil
		}
		if a.ValidFrom != b.ValidFrom {
			return a.ValidFrom > b.ValidFrom
		}
		return a.ID > b.ID
	})
	return cands[0]
}

// RoundCents rounds money to the cent, half away from zero.
func RoundCents(v float64) float64 {
	return math.Round(v*100) / 100
}
