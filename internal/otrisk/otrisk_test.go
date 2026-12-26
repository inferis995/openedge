package otrisk

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/otassets"
)

// The computation without a database: the catalog, the scales, inherent
// and residual risk with countermeasures in and out of effect, the SL-T
// a risk calls for, the heat map and the zones' suggestions.

//nolint:gocyclo // one check per threat and field
func TestCatalogAndScales(t *testing.T) {
	if len(Catalog) < 20 {
		t.Fatalf("%d threats", len(Catalog))
	}
	for _, th := range Catalog {
		if th.Name.It == "" || th.Name.En == "" || th.Description.It == "" || th.Description.En == "" || th.Likelihood < 1 || th.Likelihood > 5 ||
			th.AttackerSL < 1 || th.AttackerSL > 4 || len(th.Countermeasures) == 0 {
			t.Errorf("threat %s incomplete", th.Key)
		}
		for _, k := range ImpactKeys {
			if v := th.Impacts[k]; v < 1 || v > 5 {
				t.Errorf("threat %s impact %s = %d", th.Key, k, v)
			}
		}
	}
	sc := DefaultScales()
	if err := sc.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := DefaultScales()
	bad.Bands[len(bad.Bands)-1].Max = 20
	if bad.Validate() == nil {
		t.Error("bands not up to 25 accepted")
	}
	if sc.BandOf(4) != "low" || sc.BandOf(5) != "medium" || sc.BandOf(12) != "high" || sc.BandOf(20) != "critical" {
		t.Error("bands")
	}
	// Custom bands map by position.
	three := DefaultScales()
	three.Bands = []Band{{Key: "verde", Max: 6}, {Key: "giallo", Max: 14}, {Key: "rosso", Max: 25}}
	if three.Level4(3) != "low" || three.Level4(10) != "high" || three.Level4(25) != "critical" {
		t.Errorf("level4: %s %s %s", three.Level4(3), three.Level4(10), three.Level4(25))
	}
}

func TestCompute(t *testing.T) {
	sc := DefaultScales()
	cms := []Countermeasure{
		{Label: "MFA sul VPN", Reduces: "likelihood", Effective: true, Credit: 1},
		{Label: "Backup offline", Reduces: "impact", Effective: true, Credit: 2},
		{Label: "IDS", Reduces: "likelihood", Effective: false, Credit: 0},
	}
	r := Compute(&sc, 4, map[string]int{"safety": 2, "production": 5}, cms, []Factor{{Kind: "vulnerabilities", Delta: 1}}, 3)
	if r.Impact != 5 || r.ImpactCategory != "production" || r.Inherent != 20 || r.InherentBand != "critical" {
		t.Fatalf("inherent: %+v", r)
	}
	if r.ResidualLikelihood != 3 || r.ResidualImpact != 3 || r.Residual != 9 || r.ResidualBand != "medium" || r.Tolerable {
		t.Fatalf("residual: %+v", r)
	}
	if r.SuggestedLikelihood != 4 || len(r.Explanation) != 4 {
		t.Errorf("explained: %+v", r)
	}
	// Never below 1.
	r = Compute(&sc, 1, map[string]int{"safety": 1}, []Countermeasure{{Reduces: "likelihood", Effective: true, Credit: 2}}, nil, 1)
	if r.Residual != 1 || !r.Tolerable {
		t.Errorf("floor: %+v", r)
	}
	for _, c := range []struct {
		band string
		att  int
		want int
	}{{"low", 4, 1}, {"medium", 1, 1}, {"medium", 4, 2}, {"high", 3, 3}, {"critical", 1, 3}, {"critical", 4, 4}} {
		if got := SLFromRisk(c.band, c.att); got != c.want {
			t.Errorf("SL %s/%d = %d, want %d", c.band, c.att, got, c.want)
		}
	}
}

func TestHeatMapAndSuggest(t *testing.T) {
	sc := DefaultScales()
	z1, z2 := int64(1), int64(2)
	mk := func(n string, zone *int64, l int, imp int, att int) Risk {
		r := Risk{Number: n, Title: n, ZoneID: zone, Likelihood: l, Impacts: map[string]int{"production": imp}, AttackerSL: att}
		r.Result = Compute(&sc, l, r.Impacts, nil, nil, 3)
		return r
	}
	rs := []Risk{mk("R-001", &z1, 4, 5, 2), mk("R-002", &z1, 2, 2, 4), mk("R-003", &z2, 1, 3, 3)}
	m := HeatMap(&sc, rs, false)
	if m[1][4].Count != 1 || m[1][4].Likelihood != 4 || m[1][4].Impact != 5 || m[0][0].Likelihood != 5 {
		t.Fatalf("heat map: %+v", m[1][4])
	}
	zones := []otassets.Zone{{ID: 1, Name: "Cella", SLTarget: 2}, {ID: 2, Name: "Ufficio", SLTarget: 2}, {ID: 3, Name: "Vuota", SLTarget: 1}}
	s := Suggest(&sc, zones, rs, "it")
	// Zone 1: R-001 is 20, critical, attacker 2 → 3 (raise). Zone 2: R-003 is 3, low → 1 (above). Zone 3: no risk.
	if s[0].Suggested != 3 || s[0].Status != "raise" || s[0].Driver != "R-001 R-001" || len(s[0].Explanation) != 2 {
		t.Errorf("zone 1: %+v", s[0])
	}
	if got := s[0].Explanation[0]; got != "R-001 R-001: rischio iniziale 4 × 5 = 20 (critico), attaccante SL 2, quindi SL-T 3" {
		t.Errorf("why, in Italian: %q", got)
	}
	if got := Suggest(&sc, zones, rs, "en")[0].Explanation[0]; got != "R-001 R-001: inherent risk 4 × 5 = 20 (critical), attacker SL 2, so SL-T 3" {
		t.Errorf("why, in English: %q", got)
	}
	if s[1].Suggested != 1 || s[1].Status != "above" || s[2].Status != "no_risks" {
		t.Errorf("zones 2-3: %+v %+v", s[1], s[2])
	}
}
