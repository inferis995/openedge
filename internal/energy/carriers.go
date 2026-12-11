// Package energy is the Energia vertical pack (module "energy",
// docs/modules/ENERGY.md): ISO 50001 energy management built on the platform's own
// blocks.
//
//   - A meter is bound to an ordinary tag: an energy counter (its growth,
//     the reports' delta aggregate, resets and rollovers handled) or a power
//     (its time integral). A virtual meter is bound to a calculated tag
//     (internal/calc): the arithmetic between meters is an expression there,
//     not a second engine here.
//   - Bands come from the report calendars (internal/reports: F1/F2/F3 ARERA
//     and any calendar an organization makes), and so do the days, built in
//     the site's time zone across DST.
//   - The peak demand alarm is an alarm_events row: acknowledged, shelved,
//     escalated and counted like every alarm (docs/modules/ALARMS.md).
//   - The monthly, diagnosis and year-over-year reports are report templates
//     with section types this package registers (energy_balance, energy_cost,
//     enpi, energy_co2, energy_yoy).
//
// What is new here is what ISO 50001 adds on top: the meter tree and its
// balance, carriers and their conversion factors, tariffs, EnPIs and their
// baselines (ISO 50006), CO₂ by scope, the quarter-hour forecast.
package energy

import (
	"fmt"
	"sort"
)

// Carrier keys.
const (
	Electricity   = "electricity"
	NaturalGas    = "natural_gas"
	Water         = "water"
	Heat          = "heat"
	CompressedAir = "compressed_air"
	Steam         = "steam"
)

// Carrier is an energy carrier (vettore energetico).
type Carrier struct {
	Key  string `json:"key"`
	It   string `json:"it"`
	En   string `json:"en"`
	Unit string `json:"unit"` // the native unit a meter of it counts in
}

// Carriers in display order.
var Carriers = []Carrier{
	{Key: Electricity, It: "Energia elettrica", En: "Electricity", Unit: "kWh"},
	{Key: NaturalGas, It: "Gas naturale", En: "Natural gas", Unit: "Sm³"},
	{Key: Water, It: "Acqua", En: "Water", Unit: "m³"},
	{Key: Heat, It: "Calore", En: "Heat", Unit: "kWh"},
	{Key: CompressedAir, It: "Aria compressa", En: "Compressed air", Unit: "Nm³"},
	{Key: Steam, It: "Vapore", En: "Steam", Unit: "kg"},
}

// CarrierByKey finds a carrier.
func CarrierByKey(k string) (Carrier, bool) {
	for _, c := range Carriers {
		if c.Key == k {
			return c, true
		}
	}
	return Carrier{}, false
}

// Factor converts one carrier's native unit for one year. Every factor is
// per native unit, except PrimaryFactor, which is per kWh of final energy.
//
// Scope is the GHG Protocol scope its emissions count in: 1 (fuels burnt on
// site), 2 (energy bought: electricity, heat, steam), or 0 for what is made
// on site from other carriers (compressed air, own steam) or is not energy
// (water): those are shown, but left out of the totals of energy, primary
// energy, TEP and CO₂, which would otherwise count the same energy twice.
type Factor struct {
	ID            int      `json:"id,omitempty"`
	OrgID         *int     `json:"org_id"` // nil: the platform's default
	Carrier       string   `json:"carrier"`
	Year          int      `json:"year"`
	KWhPerUnit    float64  `json:"kwh_per_unit"`
	PrimaryFactor float64  `json:"primary_factor"`
	TEPPerUnit    float64  `json:"tep_per_unit"`
	CO2Location   float64  `json:"co2_location_kg"`         // kg CO₂ per unit, location-based
	CO2Market     *float64 `json:"co2_market_kg,omitempty"` // kg CO₂ per unit, market-based (optional)
	Scope         int      `json:"scope"`                   // 0, 1 or 2
	Source        string   `json:"source"`                  // where the numbers come from
}

// Validate checks a factor row.
func (f *Factor) Validate() error {
	if _, ok := CarrierByKey(f.Carrier); !ok {
		return fmt.Errorf("unknown carrier %q", f.Carrier)
	}
	if f.Year < 1990 || f.Year > 2100 {
		return fmt.Errorf("year %d out of range", f.Year)
	}
	for name, v := range map[string]float64{"kwh_per_unit": f.KWhPerUnit, "primary_factor": f.PrimaryFactor,
		"tep_per_unit": f.TEPPerUnit, "co2_location_kg": f.CO2Location} {
		if v < 0 || v > 1e6 {
			return fmt.Errorf("%s must be 0 or more", name)
		}
	}
	if f.CO2Market != nil && (*f.CO2Market < 0 || *f.CO2Market > 1e6) {
		return fmt.Errorf("co2_market_kg must be 0 or more")
	}
	if f.Scope < 0 || f.Scope > 2 {
		return fmt.Errorf("scope is 0, 1 or 2")
	}
	if len(f.Source) > 1000 {
		return fmt.Errorf("source is at most 1000 characters")
	}
	return nil
}

// FactorSet picks the factor of a carrier for a year: the organization's own
// row for that year, else the platform's; a year with neither takes the
// nearest year before it, or the earliest after it.
type FactorSet struct {
	byCarrier map[string][]Factor // sorted by year; org rows replace platform rows of the same year
}

// NewFactorSet builds a set from rows of the platform (OrgID nil) and of one
// organization.
func NewFactorSet(rows []Factor) *FactorSet {
	type key struct {
		c string
		y int
	}
	best := map[key]Factor{}
	for _, f := range rows {
		k := key{f.Carrier, f.Year}
		if cur, ok := best[k]; ok && cur.OrgID != nil && f.OrgID == nil {
			continue // the organization's row wins
		}
		best[k] = f
	}
	fs := &FactorSet{byCarrier: map[string][]Factor{}}
	for k, f := range best {
		fs.byCarrier[k.c] = append(fs.byCarrier[k.c], f)
	}
	for c := range fs.byCarrier {
		list := fs.byCarrier[c]
		sort.Slice(list, func(i, j int) bool { return list[i].Year < list[j].Year })
	}
	return fs
}

// For returns the factor of carrier in year; ok is false when the carrier
// has none at all.
func (fs *FactorSet) For(carrier string, year int) (Factor, bool) {
	list := fs.byCarrier[carrier]
	if len(list) == 0 {
		return Factor{}, false
	}
	pick := list[0]
	for _, f := range list {
		if f.Year <= year {
			pick = f
		}
	}
	return pick, true
}

// Conversion is a quantity of a carrier in every unit the reports need.
type Conversion struct {
	Quantity    float64 `json:"quantity"`     // native unit
	KWh         float64 `json:"kwh"`          // final energy
	PrimaryKWh  float64 `json:"primary_kwh"`  // primary energy
	TEP         float64 `json:"tep"`          // tonnes of oil equivalent
	CO2Location float64 `json:"co2_location"` // kg
	CO2Market   float64 `json:"co2_market"`   // kg (location-based when no market factor)
}

// Convert turns a quantity in the carrier's native unit into final and
// primary energy, TEP and CO₂.
func Convert(q float64, f *Factor) Conversion {
	kwh := q * f.KWhPerUnit
	c := Conversion{Quantity: q, KWh: kwh, PrimaryKWh: kwh * f.PrimaryFactor, TEP: q * f.TEPPerUnit,
		CO2Location: q * f.CO2Location}
	c.CO2Market = c.CO2Location
	if f.CO2Market != nil {
		c.CO2Market = q * *f.CO2Market
	}
	return c
}

// Add sums two conversions.
func (c Conversion) Add(o Conversion) Conversion {
	return Conversion{Quantity: c.Quantity + o.Quantity, KWh: c.KWh + o.KWh, PrimaryKWh: c.PrimaryKWh + o.PrimaryKWh,
		TEP: c.TEP + o.TEP, CO2Location: c.CO2Location + o.CO2Location, CO2Market: c.CO2Market + o.CO2Market}
}

// Sub subtracts o from c.
func (c Conversion) Sub(o Conversion) Conversion {
	return Conversion{Quantity: c.Quantity - o.Quantity, KWh: c.KWh - o.KWh, PrimaryKWh: c.PrimaryKWh - o.PrimaryKWh,
		TEP: c.TEP - o.TEP, CO2Location: c.CO2Location - o.CO2Location, CO2Market: c.CO2Market - o.CO2Market}
}
