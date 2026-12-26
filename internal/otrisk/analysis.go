package otrisk

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/otassets"
)

// Level4 maps a score to the four shipped bands whatever the organization
// named its own (by their position): the SL-T rule speaks of low, medium,
// high and critical.
func (s *Scales) Level4(score int) string {
	n := len(s.Bands)
	for i, b := range s.Bands {
		if score <= b.Max {
			switch b.Key {
			case "low", "medium", "high", "critical":
				return b.Key
			}
			k := 0
			if n > 1 {
				k = (i*3 + (n-1)/2) / (n - 1)
			}
			return []string{"low", "medium", "high", "critical"}[k]
		}
	}
	return "critical"
}

// ---- heat map ------------------------------------------------------------------------

// Cell is one square of the heat map.
type Cell struct {
	Likelihood int      `json:"likelihood"`
	Impact     int      `json:"impact"`
	Score      int      `json:"score"`
	Band       string   `json:"band"`
	Count      int      `json:"count"`
	Risks      []string `json:"risks"`
}

// HeatMap counts the risks on the 5×5 matrix, inherent or residual.
func HeatMap(sc *Scales, rs []Risk, residual bool) [][]Cell {
	m := make([][]Cell, 5)
	for l := 5; l >= 1; l-- {
		row := make([]Cell, 5)
		for i := 1; i <= 5; i++ {
			row[i-1] = Cell{Likelihood: l, Impact: i, Score: l * i, Band: sc.BandOf(l * i), Risks: []string{}}
		}
		m[5-l] = row
	}
	for ri := range rs {
		r := &rs[ri]
		l, i := clamp(r.Likelihood, 1, 5), r.Result.Impact
		if residual {
			l, i = r.Result.ResidualLikelihood, r.Result.ResidualImpact
		}
		c := &m[5-l][i-1]
		c.Count++
		c.Risks = append(c.Risks, r.Number)
	}
	return m
}

// ---- SL-T suggestions ----------------------------------------------------------------

// ZoneSL is the SL-T a zone's risks call for, compared with its own.
type ZoneSL struct {
	ZoneID      int64    `json:"zone_id"`
	ZoneName    string   `json:"zone_name"`
	Current     int      `json:"current"`
	Suggested   int      `json:"suggested"`
	Status      string   `json:"status"` // no_risks | raise | ok | above
	Driver      string   `json:"driver"`
	Risks       int      `json:"risks"`
	Explanation []string `json:"explanation"`
}

// SLSuggestions answers, for each zone of the inventory, the SL-T its
// risks (and those of the conduits that reach it) call for, with the risk
// that drives it and why.
func (s *Store) SLSuggestions(ctx context.Context, org int, lang string) ([]ZoneSL, error) {
	sc, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	zones, err := (&otassets.Store{DB: s.DB}).Zones(ctx, org)
	if err != nil {
		return nil, err
	}
	rs, err := s.List(ctx, org, &Filter{})
	if err != nil {
		return nil, err
	}
	return Suggest(sc, zones, rs, lang), nil
}

// levelIT is a risk level (Level4) in Italian.
var levelIT = map[string]string{"low": "basso", "medium": "medio", "high": "alto", "critical": "critico"}

// Suggest computes the zones' SL-T suggestions.
func Suggest(sc *Scales, zones []otassets.Zone, rs []Risk, lang string) []ZoneSL {
	word := func(it, en string) string {
		if lang == "en" {
			return en
		}
		return it
	}
	out := make([]ZoneSL, 0, len(zones))
	for zi := range zones {
		z := &zones[zi]
		x := ZoneSL{ZoneID: z.ID, ZoneName: z.Name, Current: z.SLTarget, Suggested: 1, Status: "no_risks", Explanation: []string{}}
		for i := range rs {
			r := &rs[i]
			in := false
			for _, id := range r.zones() {
				in = in || id == z.ID
			}
			if !in {
				continue
			}
			x.Risks++
			band := sc.Level4(r.Result.Inherent)
			sl := SLFromRisk(band, r.AttackerSL)
			x.Explanation = append(x.Explanation, fmt.Sprintf(word(
				"%s %s: rischio iniziale %d × %d = %d (%s), attaccante SL %d, quindi SL-T %d",
				"%s %s: inherent risk %d × %d = %d (%s), attacker SL %d, so SL-T %d"),
				r.Number, r.Title, r.Likelihood, r.Result.Impact, r.Result.Inherent, word(levelIT[band], band), r.AttackerSL, sl))
			if x.Driver == "" || sl > x.Suggested {
				x.Suggested, x.Driver = sl, r.Number+" "+r.Title
			}
		}
		switch {
		case x.Risks == 0:
		case x.Suggested > x.Current:
			x.Status = "raise"
		case x.Suggested < x.Current:
			x.Status = "above"
		default:
			x.Status = "ok"
		}
		out = append(out, x)
	}
	return out
}

// ApplySL sets a zone's SL-T to the suggested one (a person's choice).
func (s *Store) ApplySL(ctx context.Context, org int, zone int64, a *Actor) (*otassets.Zone, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	sugg, err := s.SLSuggestions(ctx, org, "it")
	if err != nil {
		return nil, err
	}
	for _, z := range sugg {
		if z.ZoneID == zone {
			if z.Risks == 0 {
				return nil, invalid("the zone has no risk to derive an SL-T from")
			}
			sl := z.Suggested
			return (&otassets.Store{DB: s.DB}).SaveZone(ctx, org, zone, &otassets.ZoneInput{SLTarget: &sl}, a)
		}
	}
	return nil, ErrNotFound
}

// ---- reviews and trend ------------------------------------------------------------------

// ReviewItem is a risk as a review froze it.
type ReviewItem struct {
	Number       string `json:"number"`
	Title        string `json:"title"`
	Zone         string `json:"zone"`
	Likelihood   int    `json:"likelihood"`
	Impact       int    `json:"impact"`
	Inherent     int    `json:"inherent"`
	Residual     int    `json:"residual"`
	ResidualBand string `json:"residual_band"`
	Status       string `json:"status"`
}

// Summary counts a set of risks.
type Summary struct {
	Risks          int            `json:"risks"`
	InherentBands  map[string]int `json:"inherent_bands"`
	ResidualBands  map[string]int `json:"residual_bands"`
	InherentTotal  int            `json:"inherent_total"`
	ResidualTotal  int            `json:"residual_total"`
	AboveTolerable int            `json:"above_tolerable"`
	Accepted       int            `json:"accepted"`
	NeedsDecision  int            `json:"needs_decision"`
}

// Summarize counts the risks.
func Summarize(rs []Risk) Summary {
	s := Summary{InherentBands: map[string]int{}, ResidualBands: map[string]int{}}
	for ri := range rs {
		r := &rs[ri]
		s.Risks++
		s.InherentBands[r.Result.InherentBand]++
		s.ResidualBands[r.Result.ResidualBand]++
		s.InherentTotal += r.Result.Inherent
		s.ResidualTotal += r.Result.Residual
		if !r.Result.Tolerable {
			s.AboveTolerable++
		}
		if r.AcceptanceValid {
			s.Accepted++
		}
		if r.NeedsDecision {
			s.NeedsDecision++
		}
	}
	return s
}

// Review is a reassessment kept for the trend.
type Review struct {
	ID        int64        `json:"id"`
	Title     string       `json:"title"`
	Note      string       `json:"note"`
	Summary   Summary      `json:"summary"`
	Items     []ReviewItem `json:"items,omitempty"`
	CreatedBy string       `json:"created_by"`
	CreatedAt time.Time    `json:"created_at"`
}

// CreateReview freezes the register as it is now.
func (s *Store) CreateReview(ctx context.Context, org int, title, note string, a *Actor) (*Review, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	rs, err := s.List(ctx, org, &Filter{})
	if err != nil {
		return nil, err
	}
	if len(rs) == 0 {
		return nil, invalid("the register is empty")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = s.now().Format("2006-01-02")
	}
	items := make([]ReviewItem, len(rs))
	for i := range rs {
		r := &rs[i]
		z := r.ZoneName
		if z == "" {
			z = r.ConduitName
		}
		items[i] = ReviewItem{Number: r.Number, Title: r.Title, Zone: z, Likelihood: r.Likelihood, Impact: r.Result.Impact, Inherent: r.Result.Inherent,
			Residual: r.Result.Residual, ResidualBand: r.Result.ResidualBand, Status: r.Status}
	}
	sum := Summarize(rs)
	var id int64
	if err := s.DB.QueryRowContext(ctx, `INSERT INTO ot_risk_reviews (org_id, title, note, summary, items, created_by) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		org, title, note, jsonOf(sum), jsonOf(items), a.Username).Scan(&id); err != nil {
		return nil, err
	}
	return &Review{ID: id, Title: title, Note: note, Summary: sum, Items: items, CreatedBy: a.Username, CreatedAt: s.now()}, nil
}

// Reviews lists the reviews, oldest first (the trend), without their items.
func (s *Store) Reviews(ctx context.Context, org int) ([]Review, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, title, note, summary, created_by, created_at FROM ot_risk_reviews WHERE org_id = $1 ORDER BY created_at, id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Review{}
	for rows.Next() {
		var r Review
		var sum []byte
		if err := rows.Scan(&r.ID, &r.Title, &r.Note, &sum, &r.CreatedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(sum, &r.Summary)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Review answers one review with its items.
func (s *Store) Review(ctx context.Context, org int, id int64) (*Review, error) {
	var r Review
	var sum, items []byte
	err := s.DB.QueryRowContext(ctx, `SELECT id, title, note, summary, items, created_by, created_at FROM ot_risk_reviews WHERE org_id = $1 AND id = $2`, org, id).
		Scan(&r.ID, &r.Title, &r.Note, &sum, &items, &r.CreatedBy, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(sum, &r.Summary)
	_ = json.Unmarshal(items, &r.Items)
	sort.Slice(r.Items, func(i, j int) bool { return r.Items[i].Residual > r.Items[j].Residual })
	return &r, nil
}
