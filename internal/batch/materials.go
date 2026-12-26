package batch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

// MaterialLine is a material of the recipe for this batch: the quantity
// planned (the recipe's, scaled to the batch's size), what was recorded,
// and each record with its lot.
type MaterialLine struct {
	Key          string           `json:"key"`
	Name         string           `json:"name"`
	Article      string           `json:"article"`
	Direction    string           `json:"direction"`
	Phase        string           `json:"phase,omitempty"`
	UOM          string           `json:"uom"`
	Planned      float64          `json:"planned"`
	Actual       float64          `json:"actual"`
	TolerancePct float64          `json:"tolerance_pct"`
	Records      []MaterialRecord `json:"records"`
}

// MaterialRecord is a quantity of a lot consumed or produced.
type MaterialRecord struct {
	ID       int64     `json:"id"`
	LotID    *int64    `json:"lot_id,omitempty"`
	LotCode  string    `json:"lot_code"`
	Quantity float64   `json:"quantity"`
	UOM      string    `json:"uom"`
	PhaseKey string    `json:"phase_key,omitempty"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
}

func scale(m *Material, b *Batch, recipeSize float64) float64 {
	if recipeSize <= 0 {
		return m.Quantity
	}
	return math.Round(m.Quantity*b.Size/recipeSize*1e6) / 1e6
}

func (s *Store) materialLines(ctx context.Context, b *Batch, cr *ControlRecipe) ([]MaterialLine, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, material_key, lot_id, lot_code, quantity, uom, phase_key, by_user, at
		FROM batch_materials WHERE batch_id = $1 ORDER BY at, id`, b.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	recs := map[string][]MaterialRecord{}
	for rows.Next() {
		var r MaterialRecord
		var key string
		var lot sql.NullInt64
		if err := rows.Scan(&r.ID, &key, &lot, &r.LotCode, &r.Quantity, &r.UOM, &r.PhaseKey, &r.By, &r.At); err != nil {
			return nil, err
		}
		if lot.Valid {
			x := lot.Int64
			r.LotID = &x
		}
		recs[key] = append(recs[key], r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []MaterialLine{}
	for i := range cr.Procedure.Materials {
		m := &cr.Procedure.Materials[i]
		l := MaterialLine{Key: m.Key, Name: m.Name, Article: m.Article, Direction: m.Direction, Phase: m.Phase, UOM: m.UOM,
			Planned: scale(m, b, cr.BatchSize), TolerancePct: m.TolerancePct, Records: recs[m.Key]}
		if l.Records == nil {
			l.Records = []MaterialRecord{}
		}
		for _, r := range l.Records {
			l.Actual += r.Quantity
		}
		l.Actual = math.Round(l.Actual*1e6) / 1e6
		out = append(out, l)
	}
	return out, nil
}

// MaterialInput records a quantity of a lot against a material of the
// batch: a lot consumed (input) or produced (output).
type MaterialInput struct {
	Material string  `json:"material"`
	LotID    int64   `json:"lot_id"`
	LotCode  string  `json:"lot_code"`
	Quantity float64 `json:"quantity"`
	Phase    string  `json:"phase"`
}

// RecordMaterial records a lot consumed or produced by the batch. The lot
// of an input must exist, be of the material's article and be there to use
// (not held, not expired, enough of it: mes.AddLink checks it);
// an output's lot is made when its code is new. The link goes through the
// batch's production order, so the genealogy (docs/modules/MES.md) walks it.
func (s *Store) RecordMaterial(ctx context.Context, org int, id int64, in *MaterialInput, by Actor) (*Batch, error) { //nolint:gocyclo // the lot found or made, each rule of a material, then the record
	if s.MES == nil {
		return nil, errors.New("batch: no MES store")
	}
	if in.Quantity <= 0 || math.IsNaN(in.Quantity) || math.IsInf(in.Quantity, 0) {
		return nil, invalid("quantity: more than zero")
	}
	b, err := s.batchRow(ctx, s.DB, org, id)
	if err != nil {
		return nil, err
	}
	if b.Status == StateIdle {
		return nil, conflict("batch_state", "the batch has not started")
	}
	if !b.isUnreleased() {
		return nil, conflict("batch_released", "the batch record is released")
	}
	if b.OrderID == nil {
		return nil, conflict("no_order", "the batch has no production order: its lots cannot be linked")
	}
	cr, err := s.controlRecipe(ctx, s.DB, id)
	if err != nil {
		return nil, err
	}
	m, ok := cr.Procedure.MaterialByKey(in.Material)
	if !ok {
		return nil, invalid("%q is not a material of the recipe", in.Material)
	}
	phase := strings.TrimSpace(in.Phase)
	if phase == "" {
		phase = m.Phase
	}
	link := &mes.LinkInput{OrderID: *b.OrderID, Quantity: in.Quantity, UOM: m.UOM, Item: m.Article}
	var lot *mes.Lot
	switch {
	case in.LotID > 0:
		lot, err = s.MES.GetLot(ctx, org, in.LotID)
	case strings.TrimSpace(in.LotCode) != "":
		lot, err = s.MES.LotByCode(ctx, org, strings.TrimSpace(in.LotCode))
	case m.Direction == "output":
		// An output without a lot named: the batch's own lot.
		code := b.Code
		if len(cr.Procedure.Materials) > 1 {
			code = b.Code + "-" + m.Key
		}
		lot, err = s.MES.LotByCode(ctx, org, code)
		in.LotCode = code
	default:
		return nil, invalid("the lot consumed (lot_id or lot_code)")
	}
	if err != nil && !errors.Is(err, mes.ErrNotFound) {
		return nil, err
	}
	if m.Direction == "input" {
		link.Kind = mes.LinkConsumed
		if lot == nil {
			return nil, invalidCode("lot_not_found", "lot %s is not in the warehouse: receive it first (Tracciabilità)", lotName(in))
		}
	} else {
		link.Kind = mes.LinkProduced
		link.LotKind = m.LotKind
		if link.LotKind == "" {
			link.LotKind = "finished"
		}
	}
	if lot != nil {
		if lot.Item != "" && !strings.EqualFold(lot.Item, m.Article) {
			return nil, conflict("wrong_material", "lot %s is article %s, the recipe wants %s for %s", lot.Code, lot.Item, m.Article, m.Name)
		}
		link.LotID = lot.ID
	} else {
		link.LotCode = strings.TrimSpace(in.LotCode)
	}
	lv, err := s.MES.AddLink(ctx, org, link, by.Name)
	if err != nil {
		var refused *mes.ConflictError
		if errors.As(err, &refused) {
			return nil, conflict(refused.Code, "%s", refused.Msg)
		}
		if mes.IsValidation(err) {
			return nil, invalid("%v", err)
		}
		return nil, err
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if b, err = s.lock(ctx, tx, org, id); err != nil {
		return nil, err
	}
	var before float64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(quantity), 0) FROM batch_materials WHERE batch_id = $1 AND material_key = $2`,
		id, m.Key).Scan(&before); err != nil {
		return nil, err
	}
	now := s.now()
	if _, err = tx.ExecContext(ctx, `INSERT INTO batch_materials (org_id, batch_id, material_key, direction, lot_id, lot_code, article, quantity,
		uom, phase_key, link_id, by_user, at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, org, id, m.Key, m.Direction, lv.LotID,
		lv.LotCode, m.Article, in.Quantity, m.UOM, phase, lv.ID, by.Name, now); err != nil {
		return nil, err
	}
	planned := scale(m, b, cr.BatchSize)
	if _, err = record(ctx, tx, org, id, EvMaterial, phase, by, now, map[string]interface{}{"material": m.Key, "name": m.Name,
		"article": m.Article, "direction": m.Direction, "lot_id": lv.LotID, "lot": lv.LotCode, "quantity": in.Quantity, "uom": m.UOM,
		"planned": planned, "link_id": lv.ID, "order_id": *b.OrderID}); err != nil {
		return nil, err
	}
	if m.TolerancePct > 0 {
		limit := planned * (1 + m.TolerancePct/100)
		if after := before + in.Quantity; before <= limit && after > limit {
			if err = s.deviate(ctx, tx, org, id, phase, "material_tolerance", "minor", fmt.Sprintf("%s: %s %s recorded, planned %s %s ±%s%%",
				m.Name, fmtNum(after), m.UOM, fmtNum(planned), m.UOM, fmtNum(m.TolerancePct)), by, now); err != nil {
				return nil, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	nb, err := s.GetBatch(ctx, org, id)
	if err == nil {
		s.changed(org, nb, EvMaterial, nil, "")
	}
	return nb, err
}

func lotName(in *MaterialInput) string {
	if in.LotCode != "" {
		return in.LotCode
	}
	return fmt.Sprintf("%d", in.LotID)
}

// BatchesOfLot lists the batches a lot went into or came out of: the
// genealogy seen from the batch record.
func (s *Store) BatchesOfLot(ctx context.Context, org int, lot int64) ([]map[string]interface{}, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT b.id, b.code, m.direction FROM batch_materials m JOIN batches b ON b.id = m.batch_id
		WHERE m.org_id = $1 AND m.lot_id = $2 ORDER BY b.id`, org, lot)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []map[string]interface{}{}
	for rows.Next() {
		var id int64
		var code, dir string
		if err := rows.Scan(&id, &code, &dir); err != nil {
			return nil, err
		}
		out = append(out, map[string]interface{}{"batch_id": id, "code": code, "direction": dir})
	}
	return out, rows.Err()
}
