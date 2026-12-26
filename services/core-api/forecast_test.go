package main

import (
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/forecast"
)

func TestOutlookText(t *testing.T) {
	rome, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Skip(err)
	}
	at := func(d int) *time.Time { x := time.Date(2026, 1, d, 23, 30, 0, 0, time.UTC); return &x }
	num := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		q    forecast.Question
		want string
	}{
		{forecast.Question{Kind: forecast.AskReach, Subject: "Silo 2", Unit: "%", Target: num(20), Name: "Ordinare il sale",
			Answer: &forecast.Outlook{State: forecast.OutlookExpected, P10: at(8), P50: at(10), P90: at(13), Trust: forecast.TrustHigh}},
			"Previsione: Silo 2 arriverà a 20 % intorno al 11/01/2026 (tra il 09/01/2026 e il 14/01/2026). Ordinare il sale"},
		{forecast.Question{Kind: forecast.AskReach, Subject: "Filtro", Unit: "Pa", Target: num(250.5),
			Answer: &forecast.Outlook{State: forecast.OutlookReached}},
			"Previsione: Filtro ha raggiunto 250,5 Pa."},
		{forecast.Question{Kind: forecast.AskTotal, Subject: "Generale", Unit: "kWh", Target: num(12000),
			Answer: &forecast.Outlook{State: forecast.OutlookExpected, P50: at(27), PeriodEnd: at(31), Q50: num(12800), Trust: forecast.TrustLow}},
			"Previsione: Generale supererà probabilmente 12000 kWh intorno al 28/01/2026; totale previsto al 01/02/2026: 12800 kWh." +
				" Affidabilità bassa: da prendere come indicazione."},
		{forecast.Question{Kind: forecast.AskTotal, Subject: "Acqua", Unit: "m³", Target: num(7.25),
			Answer: &forecast.Outlook{State: forecast.OutlookReached, Current: num(7.5)}},
			"Previsione: Acqua ha già superato 7,25 m³ (ora 7,5 m³)."},
	} {
		if got := outlookText(&c.q, rome); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}
