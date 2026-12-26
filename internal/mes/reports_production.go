package mes

import (
	"context"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// productionBlock: the pieces of each shift, and why the scrap was scrapped
// (the first s.Top reasons, 10 unless said).
func productionBlock(ctx context.Context, st *Store, org int, s *reports.Section, p *sectionParams, doc *rdoc, b *reports.Block) error {
	lang := doc.Language
	q := ProductionQuery{GroupBy: "shift", From: doc.From, To: doc.To, AssetIDs: p.Machines}
	shifts, err := st.Production(ctx, org, &q)
	if err != nil {
		return err
	}
	if len(shifts.Rows) == 0 {
		b.Text = doc.Word("Nessun pezzo nel periodo.", "No pieces in the period.")
		return nil
	}
	q.GroupBy = "reason"
	reasons, err := st.Production(ctx, org, &q)
	if err != nil {
		return err
	}
	good, scrap, rework := doc.Word("Buoni", "Good"), doc.Word("Scarti", "Scrap"), doc.Word("Rilavorati", "Reworked")
	quality, first := doc.Word("Qualità %", "Quality %"), doc.Word("Buoni al primo colpo %", "First-pass yield %")
	b.Tiles = []reports.TileValue{tile(good, shifts.Total.Good, 0, "", lang), tile(scrap, shifts.Total.Scrap, 0, "", lang),
		tile(rework, shifts.Total.Rework, 0, "", lang)}
	for _, r := range []struct {
		label string
		v     *float64
	}{{quality, shifts.Total.Quality}, {first, shifts.Total.FirstPass}} {
		if r.v != nil {
			b.Tiles = append(b.Tiles, tile(r.label, *r.v, 1, "", lang))
		}
	}
	byShift := reports.Table{Columns: []string{doc.Word("Giorno", "Day"), doc.Word("Turno", "Shift"), good, scrap, rework, quality, first}}
	for i := range shifts.Rows {
		r := &shifts.Rows[i]
		name := r.Label
		if name == "" {
			name = doc.Word("Fuori turno", "Outside the shifts")
		}
		byShift.Rows = append(byShift.Rows, []reports.Cell{text(r.Day), text(name), num(r.Good, 0, lang), num(r.Scrap, 0, lang),
			num(r.Rework, 0, lang), pct(r.Quality, lang), pct(r.FirstPass, lang)})
	}
	b.Tables = []reports.Table{byShift}
	top := s.Top
	if top <= 0 {
		top = 10
	}
	why := reports.Table{Columns: []string{doc.Word("Causale di scarto", "Scrap reason"), scrap, doc.Word("Quota %", "Share %")}}
	for i := range reasons.Rows {
		r := &reasons.Rows[i]
		if i >= top {
			break
		}
		name := r.Label
		if r.Key == "" {
			name = doc.Word("Senza causale", "Without a reason")
		}
		share := 0.0
		if reasons.Total.Scrap > 0 {
			share = 100 * r.Scrap / reasons.Total.Scrap
		}
		why.Rows = append(why.Rows, []reports.Cell{text(name), num(r.Scrap, 0, lang), num(share, 1, lang)})
	}
	if len(why.Rows) > 0 {
		b.Tables = append(b.Tables, why)
	}
	return nil
}
