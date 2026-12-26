// Package otrisk is the risk assessment of the Sicurezza OT pack (module
// ot_risk, docs/modules/OT_RISK.md), per IEC 62443-3-2 (ZCR 5) in a simple and
// explainable way: threat scenarios for each zone and conduit from a
// catalog of OT threats, likelihood and impact on configurable 1–5 scales,
// the inherent risk, the countermeasures (the assessments' answers, the
// vulnerabilities fixed, the IDS's coverage, a person's own) and the
// residual risk, an SL-T suggested from the risk with its reasons, the
// acceptance of a risk (an electronic signature when the Compliance pack's
// esignature module is on, an approval otherwise), treatment actions, the
// heat map, the register and the trend over reviews.
package otrisk

import (
	"embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
)

// Text is a string in Italian and English.
type Text = assessment.Text

// Level is a step of a scale.
type Level struct {
	Level       int  `json:"level"`
	Name        Text `json:"name"`
	Description Text `json:"description"`
}

// ImpactCategory is a kind of consequence with its own 1–5 scale.
type ImpactCategory struct {
	Key    string  `json:"key"`
	Name   Text    `json:"name"`
	Levels []Level `json:"levels"`
}

// Band is a range of the risk score (likelihood × impact, 1–25).
type Band struct {
	Key  string `json:"key"` // low | medium | high | critical
	Max  int    `json:"max"`
	Name Text   `json:"name"`
}

// Scales are an organization's likelihood and impact scales and bands.
type Scales struct {
	Likelihood   []Level          `json:"likelihood"`
	Impacts      []ImpactCategory `json:"impacts"`
	Bands        []Band           `json:"bands"`
	Tolerable    int              `json:"tolerable"`
	ReviewMonths int              `json:"review_months"`
}

// ImpactKeys are the shipped impact categories.
var ImpactKeys = []string{"safety", "environment", "production", "financial", "reputation"}

func lv(n int, it, en, dit, den string) Level {
	return Level{Level: n, Name: Text{It: it, En: en}, Description: Text{It: dit, En: den}}
}

// DefaultScales are the shipped scales, a starting point an organization
// rewrites in its own words.
func DefaultScales() Scales {
	return Scales{
		Likelihood: []Level{
			lv(1, "Rara", "Rare", "Richiede mezzi e conoscenze fuori dal comune; non è mai accaduto nel settore.", "Needs uncommon means and knowledge; never seen in the sector."),
			lv(2, "Improbabile", "Unlikely", "Possibile con preparazione; accaduto altrove nel settore.", "Possible with preparation; has happened elsewhere in the sector."),
			lv(3, "Possibile", "Possible", "Con strumenti pubblici e accesso alla rete; qualche segnale nel settore ogni anno.", "With public tools and network access; some signs in the sector every year."),
			lv(4, "Probabile", "Likely", "Facile per chi ha accesso; atteso entro qualche anno.", "Easy for anyone with access; expected within a few years."),
			lv(5, "Quasi certa", "Almost certain", "Già tentato o accaduto qui, o banale da eseguire.", "Already attempted or happened here, or trivial to carry out."),
		},
		Impacts: []ImpactCategory{
			{Key: "safety", Name: Text{It: "Sicurezza delle persone", En: "Health and safety"}, Levels: []Level{
				lv(1, "Nessuno", "None", "Nessuna conseguenza per le persone.", "No consequence for people."),
				lv(2, "Lieve", "Minor", "Medicazione, nessuna assenza dal lavoro.", "First aid, no lost time."),
				lv(3, "Moderato", "Moderate", "Infortunio con assenza dal lavoro.", "Lost-time injury."),
				lv(4, "Grave", "Major", "Infortunio grave o invalidità permanente.", "Serious injury or permanent disability."),
				lv(5, "Catastrofico", "Catastrophic", "Uno o più decessi.", "One or more fatalities.")}},
			{Key: "environment", Name: Text{It: "Ambiente", En: "Environment"}, Levels: []Level{
				lv(1, "Nessuno", "None", "Nessun rilascio.", "No release."),
				lv(2, "Lieve", "Minor", "Rilascio contenuto nel sito.", "Release contained on site."),
				lv(3, "Moderato", "Moderate", "Rilascio fuori dal sito, da segnalare.", "Off-site release to be reported."),
				lv(4, "Grave", "Major", "Danno ambientale con bonifica.", "Environmental damage needing remediation."),
				lv(5, "Catastrofico", "Catastrophic", "Danno esteso e duraturo.", "Widespread, lasting damage.")}},
			{Key: "production", Name: Text{It: "Produzione e servizio", En: "Production and service"}, Levels: []Level{
				lv(1, "Nessuno", "None", "Nessuna fermata.", "No stop."),
				lv(2, "Lieve", "Minor", "Fermata di una macchina per meno di un turno.", "One machine stopped for less than a shift."),
				lv(3, "Moderato", "Moderate", "Fermata di una linea fino a un giorno.", "One line stopped up to a day."),
				lv(4, "Grave", "Major", "Fermata dello stabilimento per giorni o servizio essenziale interrotto.", "Plant stopped for days or essential service interrupted."),
				lv(5, "Catastrofico", "Catastrophic", "Fermata per settimane o servizio essenziale interrotto su larga scala.", "Stopped for weeks or essential service interrupted at scale.")}},
			{Key: "financial", Name: Text{It: "Economico", En: "Financial"}, Levels: []Level{
				lv(1, "Trascurabile", "Negligible", "Sotto 10 000 €.", "Below €10,000."),
				lv(2, "Lieve", "Minor", "10 000 – 100 000 €.", "€10,000 – 100,000."),
				lv(3, "Moderato", "Moderate", "100 000 € – 1 M€.", "€100,000 – 1M."),
				lv(4, "Grave", "Major", "1 – 10 M€.", "€1 – 10M."),
				lv(5, "Catastrofico", "Catastrophic", "Oltre 10 M€.", "Above €10M.")}},
			{Key: "reputation", Name: Text{It: "Reputazione e conformità", En: "Reputation and compliance"}, Levels: []Level{
				lv(1, "Nessuno", "None", "Nessuna eco esterna.", "No external echo."),
				lv(2, "Lieve", "Minor", "Clienti informati, nessuna conseguenza.", "Customers informed, no consequence."),
				lv(3, "Moderato", "Moderate", "Notifica all'autorità (NIS2), stampa locale.", "Authority notification (NIS2), local press."),
				lv(4, "Grave", "Major", "Sanzioni, perdita di clienti, stampa nazionale.", "Fines, lost customers, national press."),
				lv(5, "Catastrofico", "Catastrophic", "Perdita dell'autorizzazione a operare.", "Loss of the license to operate.")}},
		},
		Bands: []Band{
			{Key: "low", Max: 4, Name: Text{It: "Basso", En: "Low"}},
			{Key: "medium", Max: 9, Name: Text{It: "Medio", En: "Medium"}},
			{Key: "high", Max: 16, Name: Text{It: "Alto", En: "High"}},
			{Key: "critical", Max: 25, Name: Text{It: "Critico", En: "Critical"}},
		},
		Tolerable:    6,
		ReviewMonths: 12,
	}
}

// Validate checks scales a person wrote.
//
//nolint:gocyclo // one check per rule of the scales
func (s *Scales) Validate() error {
	if len(s.Likelihood) != 5 {
		return invalid("likelihood: five levels")
	}
	for i, l := range s.Likelihood {
		if l.Level != i+1 || strings.TrimSpace(l.Name.It+l.Name.En) == "" {
			return invalid("likelihood: levels 1 to 5 in order, each with a name")
		}
	}
	if len(s.Impacts) == 0 || len(s.Impacts) > 10 {
		return invalid("impacts: 1 to 10 categories")
	}
	seen := map[string]bool{}
	for _, c := range s.Impacts {
		if c.Key == "" || seen[c.Key] || len(c.Levels) != 5 {
			return invalid("impacts: each category with its own key and five levels")
		}
		seen[c.Key] = true
	}
	if len(s.Bands) < 2 || len(s.Bands) > 6 || s.Bands[len(s.Bands)-1].Max != 25 {
		return invalid("bands: 2 to 6, the last up to 25")
	}
	prev := 0
	for _, b := range s.Bands {
		if b.Max <= prev || b.Key == "" {
			return invalid("bands: increasing, each with a key")
		}
		prev = b.Max
	}
	if s.Tolerable < 1 || s.Tolerable > 25 {
		return invalid("tolerable: 1 to 25")
	}
	if s.ReviewMonths < 1 || s.ReviewMonths > 60 {
		return invalid("review_months: 1 to 60")
	}
	return nil
}

// BandOf names the band of a score.
func (s *Scales) BandOf(score int) string {
	for _, b := range s.Bands {
		if score <= b.Max {
			return b.Key
		}
	}
	return s.Bands[len(s.Bands)-1].Key
}

// ---- threats -------------------------------------------------------------------

// Threat is a threat of the catalog (shipped, or the organization's own).
type Threat struct {
	ID              int64          `json:"id,omitempty"`
	Key             string         `json:"key"`
	Name            Text           `json:"name"`
	Description     Text           `json:"description"`
	Category        string         `json:"category"`
	Likelihood      int            `json:"likelihood"`
	Impacts         map[string]int `json:"impacts"`
	AttackerSL      int            `json:"attacker_sl"`
	FRs             []string       `json:"frs"`
	Countermeasures []Text         `json:"countermeasures"`
	Detectable      bool           `json:"detectable"`
	Custom          bool           `json:"custom"`
}

//go:embed catalog/threats.json
var threatsFS embed.FS

// Catalog is the shipped threats, by key.
var Catalog = mustThreats()

func mustThreats() []Threat {
	raw, err := threatsFS.ReadFile("catalog/threats.json")
	if err != nil {
		panic(err)
	}
	var out []Threat
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(fmt.Sprintf("otrisk: threats.json: %v", err))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// ShippedThreat answers a shipped threat.
func ShippedThreat(key string) (*Threat, bool) {
	for i := range Catalog {
		if Catalog[i].Key == key {
			t := Catalog[i]
			return &t, true
		}
	}
	return nil, false
}

// ---- countermeasures and the computation ----------------------------------------

// Countermeasure kinds.
const (
	CMManual        = "manual"
	CMAssessment    = "assessment"
	CMVulnerability = "vulnerability"
	CMIDS           = "ids"
)

// Countermeasure is what lowers a risk: its likelihood (prevention,
// detection) or its impact (containment, recovery), by one or two levels.
type Countermeasure struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Ref     int64  `json:"ref,omitempty"`
	Label   string `json:"label"`
	Reduces string `json:"reduces"` // likelihood | impact
	Levels  int    `json:"levels"`  // 1 or 2
	Note    string `json:"note,omitempty"`
	// Effective and Reason are computed: whether it counts now, and why.
	Effective bool   `json:"effective"`
	Credit    int    `json:"credit"`
	Reason    string `json:"reason"`
	// ReasonCode and ReasonArgs say the same for a program that writes it in
	// the reader's language: declared; answer_missing; answer (assessment,
	// question, value); vulnerability_missing; vulnerability (cve, status);
	// ids_off; ids_seen (zone, seen, assets); ids_blind.
	ReasonCode string            `json:"reason_code,omitempty"`
	ReasonArgs map[string]string `json:"reason_args,omitempty"`
}

// because sets why a countermeasure counts or not, in words and as a code.
func (c *Countermeasure) because(words, code string, args ...string) {
	c.Reason, c.ReasonCode, c.ReasonArgs = words, code, nil
	for i := 0; i+1 < len(args); i += 2 {
		if c.ReasonArgs == nil {
			c.ReasonArgs = map[string]string{}
		}
		c.ReasonArgs[args[i]] = args[i+1]
	}
}

// Factor is an aggravating fact about a zone (vulnerabilities still open).
type Factor struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	Delta  int    `json:"delta"`
	// The figures of Reason: confirmed and not remediated, of which exploited
	// (KEV) and critical.
	Open     int `json:"open"`
	KEV      int `json:"kev"`
	Critical int `json:"critical"`
}

// Result is a risk's computation, explained.
type Result struct {
	Impact              int      `json:"impact"`
	ImpactCategory      string   `json:"impact_category"`
	Inherent            int      `json:"inherent"`
	InherentBand        string   `json:"inherent_band"`
	ResidualLikelihood  int      `json:"residual_likelihood"`
	ResidualImpact      int      `json:"residual_impact"`
	Residual            int      `json:"residual"`
	ResidualBand        string   `json:"residual_band"`
	Tolerable           bool     `json:"tolerable"`
	SuggestedLikelihood int      `json:"suggested_likelihood"`
	Factors             []Factor `json:"factors"`
	Explanation         []string `json:"explanation"`
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Compute works out a risk: the impact is the worst of its categories, the
// inherent risk likelihood × impact; each countermeasure in effect lowers
// the likelihood or the impact by its credit (never below 1); the residual
// is the lowered likelihood × the lowered impact. The countermeasures'
// Effective and Credit must be set (Store.evaluate does it).
func Compute(sc *Scales, likelihood int, impacts map[string]int, cms []Countermeasure, factors []Factor, base int) Result {
	r := Result{Factors: factors}
	for _, c := range sc.Impacts {
		if v := impacts[c.Key]; v > r.Impact {
			r.Impact, r.ImpactCategory = v, c.Key
		}
	}
	r.Impact = clamp(r.Impact, 1, 5)
	likelihood = clamp(likelihood, 1, 5)
	r.Inherent = likelihood * r.Impact
	r.InherentBand = sc.BandOf(r.Inherent)
	r.Explanation = append(r.Explanation, fmt.Sprintf("inherent = %d × %d = %d (%s)", likelihood, r.Impact, r.Inherent, r.InherentBand))
	dl, di := 0, 0
	for ci := range cms {
		c := &cms[ci]
		if !c.Effective || c.Credit <= 0 {
			continue
		}
		if c.Reduces == "impact" {
			di += c.Credit
		} else {
			dl += c.Credit
		}
		r.Explanation = append(r.Explanation, fmt.Sprintf("−%d %s: %s", c.Credit, c.Reduces, c.Label))
	}
	r.ResidualLikelihood = clamp(likelihood-dl, 1, 5)
	r.ResidualImpact = clamp(r.Impact-di, 1, 5)
	r.Residual = r.ResidualLikelihood * r.ResidualImpact
	r.ResidualBand = sc.BandOf(r.Residual)
	r.Tolerable = r.Residual <= sc.Tolerable
	r.Explanation = append(r.Explanation, fmt.Sprintf("residual = %d × %d = %d (%s)", r.ResidualLikelihood, r.ResidualImpact, r.Residual, r.ResidualBand))
	r.SuggestedLikelihood = base
	for _, f := range factors {
		r.SuggestedLikelihood += f.Delta
	}
	r.SuggestedLikelihood = clamp(r.SuggestedLikelihood, 1, 5)
	return r
}

// SLFromRisk is the SL-T a risk calls for: a low inherent risk none above
// 1; a medium one the attacker's level up to 2; a high one the attacker's
// level; a critical one at least 3 (IEC 62443-3-3's SL definitions are by
// the attacker's means: casual, simple, sophisticated, extended).
func SLFromRisk(band string, attackerSL int) int {
	attackerSL = clamp(attackerSL, 1, 4)
	switch band {
	case "low":
		return 1
	case "medium":
		if attackerSL > 2 {
			return 2
		}
		return attackerSL
	case "high":
		return attackerSL
	case "critical":
		if attackerSL < 3 {
			return 3
		}
		return attackerSL
	}
	// Custom bands: by position, as the shipped four.
	return clamp(attackerSL, 1, 4)
}

// ValidationError is a request that cannot be done as asked.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...interface{}) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }
