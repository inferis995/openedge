package fdd

import "math"

// The estimated hourly energy cost of a fault: the power it wastes (a
// fraction of the unit's nominal power and of its fans', from the rule) at
// the price of energy. The price comes from the Energia pack's tariffs when
// the organization has it on (the electricity tariff of the unit's site, in
// the band of the moment), else from the FDD settings (€/kWh). The power is
// the unit's nominal power, or the power its energy meter reads when one is
// linked and the Energia pack is on.

// Price is a price of energy and where it came from.
type Price struct {
	EURPerKWh float64 `json:"eur_kwh"`
	Currency  string  `json:"currency"`
	// Source: "energy" (a tariff of the Energia pack, Band says which band)
	// or "configured" (the FDD settings).
	Source string `json:"source"`
	Band   string `json:"band,omitempty"`
	Tariff string `json:"tariff,omitempty"`
}

// Power is the unit's power the waste is a fraction of.
type Power struct {
	NominalKW float64 `json:"nominal_kw"`
	FanKW     float64 `json:"fan_kw"`
	// MeasuredKW, when the unit's meter reads one, replaces NominalKW.
	MeasuredKW *float64 `json:"measured_kw,omitempty"`
}

// Cost is a fault's estimated waste.
type Cost struct {
	WasteKW     float64 `json:"waste_kw"`
	CostPerHour float64 `json:"cost_per_hour"`
	Price       Price   `json:"price"`
}

// Estimate works out the hourly cost of a waste.
func Estimate(w Waste, p Power, price Price) Cost {
	nominal := p.NominalKW
	if p.MeasuredKW != nil && *p.MeasuredKW > 0 {
		nominal = *p.MeasuredKW
	}
	kw := w.Nominal*nominal + w.Fan*p.FanKW
	if kw < 0 || math.IsNaN(kw) {
		kw = 0
	}
	cost := kw * price.EURPerKWh
	return Cost{WasteKW: round(kw, 3), CostPerHour: round(cost, 4), Price: price}
}

func round(v float64, dec int) float64 {
	p := math.Pow(10, float64(dec))
	return math.Round(v*p) / p
}
