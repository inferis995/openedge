package mes

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
)

// Lot is a quantity of material with one identity: raw material received,
// an intermediate, a finished product.
type Lot struct {
	ID        int64     `json:"id"`
	Code      string    `json:"code"`
	Item      string    `json:"item"`
	Kind      string    `json:"kind"` // raw | intermediate | finished
	Quantity  float64   `json:"quantity"`
	UOM       string    `json:"uom"`
	Supplier  string    `json:"supplier"`
	Status    string    `json:"status"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	// Custom are the lot's custom fields (docs/CUSTOM_FIELDS.md): on a
	// write the fields to change, on a read every value stored (a handler
	// keeps those the caller sees).
	Custom map[string]interface{} `json:"custom"`
	// Actor is who writes the custom values (an internal writer when empty).
	Actor customfields.Actor `json:"-"`
	// onTheWay: a lot a link names by a code nobody has: it gets the
	// defaults, its required fields are asked when it is edited.
	onTheWay bool
}

const lotCols = `id, code, item, kind, quantity, uom, supplier, status, notes, created_at, custom`

func scanLot(sc interface{ Scan(...interface{}) error }) (*Lot, error) {
	var l Lot
	var custom []byte
	if err := sc.Scan(&l.ID, &l.Code, &l.Item, &l.Kind, &l.Quantity, &l.UOM, &l.Supplier, &l.Status, &l.Notes, &l.CreatedAt, &custom); err != nil {
		return nil, err
	}
	l.Custom = customfields.Decode(custom)
	return &l, nil
}

// LotFilter narrows a list of lots.
type LotFilter struct {
	Query, Kind string
	Limit       int
	// Custom filters and sorts by custom fields; Role is whose fields.
	Custom customfields.Query
	Role   string
}

// ListLots lists lots, newest first, optionally matching a text.
func (s *Store) ListLots(ctx context.Context, org int, q, kind string, limit int) ([]Lot, error) {
	return s.FindLots(ctx, org, &LotFilter{Query: q, Kind: kind, Limit: limit})
}

// FindLots lists lots, newest first (or by a custom field), matching a
// text in their codes or their text fields.
func (s *Store) FindLots(ctx context.Context, org int, f *LotFilter) ([]Lot, error) {
	limit := f.Limit
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	q := strings.TrimSpace(f.Query)
	cq := f.Custom
	cq.Search = q
	var cl customfields.Clause
	if !cq.Empty() {
		defs, err := s.cf().Definitions(ctx, org, customfields.Lot, false)
		if err != nil {
			return nil, err
		}
		role := f.Role
		if role == "" {
			role = customfields.RoleAdmin
		}
		if cl, err = customfields.Build(defs, role, customfields.Lot, "l", "$1", 5, cq); err != nil {
			return nil, err
		}
	}
	search := `$2 = '' OR l.code ILIKE '%' || $2 || '%' OR l.item ILIKE '%' || $2 || '%' OR l.supplier ILIKE '%' || $2 || '%'`
	if cl.Search != "" {
		search += ` OR ` + cl.Search
	}
	order := `l.created_at DESC, l.id DESC`
	if cl.Order != "" {
		order = cl.Order + `, l.id DESC`
	}
	args := append([]interface{}{org, q, f.Kind, limit}, cl.Args...)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+lotCols+` FROM lots l WHERE l.org_id = $1
		AND (`+search+`) AND ($3 = '' OR l.kind = $3)`+cl.Where+` ORDER BY `+order+` LIMIT $4`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Lot{}
	for rows.Next() {
		l, err := scanLot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// GetLot reads one lot.
func (s *Store) GetLot(ctx context.Context, org int, id int64) (*Lot, error) {
	l, err := scanLot(s.DB.QueryRowContext(ctx, `SELECT `+lotCols+` FROM lots WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return l, err
}

// LotByCode reads one lot by its code.
func (s *Store) LotByCode(ctx context.Context, org int, code string) (*Lot, error) {
	l, err := scanLot(s.DB.QueryRowContext(ctx, `SELECT `+lotCols+` FROM lots WHERE code = $1 AND org_id = $2`, code, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return l, err
}

func checkLot(l *Lot) error {
	l.Code = strings.TrimSpace(l.Code)
	if l.Code == "" || len(l.Code) > 80 {
		return invalid("code: 1 to 80 characters")
	}
	if l.Kind == "" {
		l.Kind = "raw"
	}
	if l.Kind != "raw" && l.Kind != "intermediate" && l.Kind != "finished" {
		return invalid("kind: raw, intermediate or finished")
	}
	if l.Status == "" {
		l.Status = "available"
	}
	switch l.Status {
	case "available", "consumed", "quarantine", "released", "blocked", "scrapped", "returned":
	default:
		return invalid("status: available, consumed, quarantine, released, blocked, scrapped or returned")
	}
	if l.Quantity < 0 {
		return invalid("quantity: zero or more")
	}
	if len(l.Item) > 120 || len(l.Supplier) > 120 || len(l.UOM) > 20 || len(l.Notes) > 2000 {
		return invalid("item and supplier: at most 120 characters, uom 20, notes 2000")
	}
	return nil
}

// SaveLot creates (id 0) or changes a lot.
func (s *Store) SaveLot(ctx context.Context, org int, id int64, l *Lot) (*Lot, error) {
	if err := checkLot(l); err != nil {
		return nil, err
	}
	var err error
	previous := ""
	if id == 0 {
		custom, cerr := s.cf().Check(ctx, org, customfields.Lot, customfields.Write{Actor: actorOr(l.Actor), Creating: true,
			Automatic: l.onTheWay, State: l.Status, Input: l.Custom})
		if cerr != nil {
			return nil, cerr
		}
		err = s.DB.QueryRowContext(ctx, `INSERT INTO lots (org_id, code, item, kind, quantity, uom, supplier, status, notes, custom)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, org, l.Code, l.Item, l.Kind, l.Quantity, l.UOM, l.Supplier,
			l.Status, l.Notes, customfields.Encode(custom)).Scan(&id)
	} else {
		cur, gerr := s.GetLot(ctx, org, id)
		if gerr != nil {
			return nil, gerr
		}
		previous = cur.Status
		custom := cur.Custom
		if l.Custom != nil {
			// The state before the change locks a field.
			if custom, err = s.cf().Check(ctx, org, customfields.Lot, customfields.Write{Actor: actorOr(l.Actor),
				State: cur.Status, Current: cur.Custom, Input: l.Custom}); err != nil {
				return nil, err
			}
		}
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE lots SET code=$3, item=$4, kind=$5, quantity=$6, uom=$7, supplier=$8, status=$9, notes=$10,
			custom = CASE WHEN $11 THEN $12::jsonb ELSE custom END
			WHERE id = $1 AND org_id = $2`, id, org, l.Code, l.Item, l.Kind, l.Quantity, l.UOM, l.Supplier, l.Status, l.Notes,
			l.Custom != nil, customfields.Encode(custom))
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pqUnique(err) {
			return nil, invalid("a lot with code %q exists already", l.Code)
		}
		return nil, err
	}
	saved, err := s.GetLot(ctx, org, id)
	if err == nil && s.Hooks.LotStatusChanged != nil && saved.Status != previous {
		s.Hooks.LotStatusChanged(ctx, org, saved, previous)
	}
	return saved, err
}

// DeleteLot deletes a lot and its links.
func (s *Store) DeleteLot(ctx context.Context, org int, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM lots WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// LinkInput records a lot consumed or produced by an order. A lot that does
// not exist yet may be created on the way (LotCode + Item, Kind).
type LinkInput struct {
	Kind     string  `json:"kind"`
	OrderID  int64   `json:"order_id"`
	LotID    int64   `json:"lot_id"`
	LotCode  string  `json:"lot_code"`
	Item     string  `json:"item"`
	LotKind  string  `json:"lot_kind"`
	Quantity float64 `json:"quantity"`
	UOM      string  `json:"uom"`
}

// LotLinkView is a link with its lot and order.
type LotLinkView struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	LotID     int64     `json:"lot_id"`
	LotCode   string    `json:"lot_code"`
	Item      string    `json:"item"`
	OrderID   int64     `json:"order_id"`
	OrderCode string    `json:"order_code"`
	Quantity  float64   `json:"quantity"`
	UOM       string    `json:"uom"`
	By        string    `json:"by,omitempty"`
	At        time.Time `json:"at"`
}

// AddLink records a consumption or a production.
func (s *Store) AddLink(ctx context.Context, org int, in *LinkInput, by string) (*LotLinkView, error) {
	if in.Kind != LinkConsumed && in.Kind != LinkProduced {
		return nil, invalid("kind: consumed or produced")
	}
	if in.Quantity < 0 {
		return nil, invalid("quantity: zero or more")
	}
	if _, err := s.GetOrder(ctx, org, in.OrderID); err != nil {
		return nil, invalid("order %d is not an order of this organization", in.OrderID)
	}
	var lot *Lot
	var err error
	switch {
	case in.LotID > 0:
		lot, err = s.GetLot(ctx, org, in.LotID)
	case strings.TrimSpace(in.LotCode) != "":
		lot, err = s.LotByCode(ctx, org, strings.TrimSpace(in.LotCode))
		if errors.Is(err, ErrNotFound) {
			kind := in.LotKind
			if kind == "" {
				kind = "raw"
				if in.Kind == LinkProduced {
					kind = "finished"
				}
			}
			lot, err = s.SaveLot(ctx, org, 0, &Lot{Code: in.LotCode, Item: in.Item, Kind: kind, Quantity: in.Quantity, UOM: in.UOM, onTheWay: true})
		}
	default:
		return nil, invalid("lot_id or lot_code")
	}
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, invalid("lot %d is not a lot of this organization", in.LotID)
		}
		return nil, err
	}
	var id int64
	if err = s.DB.QueryRowContext(ctx, `INSERT INTO lot_links (org_id, kind, lot_id, order_id, quantity, uom, by_user)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, in.Kind, lot.ID, in.OrderID, in.Quantity, in.UOM, by).Scan(&id); err != nil {
		return nil, err
	}
	links, err := s.orderLots(ctx, org, in.OrderID)
	if err != nil {
		return nil, err
	}
	for i := range links {
		if links[i].ID == id {
			return &links[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteLink removes a link.
func (s *Store) DeleteLink(ctx context.Context, org int, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM lot_links WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const linkView = `SELECT k.id, k.kind, k.lot_id, l.code, l.item, k.order_id, o.code, k.quantity, k.uom, k.by_user, k.at
	FROM lot_links k JOIN lots l ON l.id = k.lot_id JOIN production_orders o ON o.id = k.order_id WHERE k.org_id = $1 `

func scanLinks(rows *sql.Rows) ([]LotLinkView, error) {
	defer func() { _ = rows.Close() }()
	out := []LotLinkView{}
	for rows.Next() {
		var v LotLinkView
		if err := rows.Scan(&v.ID, &v.Kind, &v.LotID, &v.LotCode, &v.Item, &v.OrderID, &v.OrderCode, &v.Quantity, &v.UOM, &v.By, &v.At); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// orderLots are an order's consumptions and productions.
func (s *Store) orderLots(ctx context.Context, org int, order int64) ([]LotLinkView, error) {
	rows, err := s.DB.QueryContext(ctx, linkView+` AND k.order_id = $2 ORDER BY k.kind, k.at, k.id`, org, order)
	if err != nil {
		return nil, err
	}
	return scanLinks(rows)
}

// LotLinks are a lot's links.
func (s *Store) LotLinks(ctx context.Context, org int, lot int64) ([]LotLinkView, error) {
	rows, err := s.DB.QueryContext(ctx, linkView+` AND k.lot_id = $2 ORDER BY k.at, k.id`, org, lot)
	if err != nil {
		return nil, err
	}
	return scanLinks(rows)
}

// TraceNode is a lot or an order reached by a trace.
type TraceNode struct {
	Type  string `json:"type"` // lot | order
	ID    int64  `json:"id"`
	Depth int    `json:"depth"`
	Lot   *Lot   `json:"lot,omitempty"`
	Order *Order `json:"order,omitempty"`
	// ProcessValues of an order: its machine's tags over the time it ran.
	ProcessValues []ProcessValue `json:"process_values,omitempty"`
}

// TraceResponse is a trace from one lot.
type TraceResponse struct {
	Start     *Lot          `json:"start"`
	Direction string        `json:"direction"`
	Nodes     []TraceNode   `json:"nodes"`
	Links     []LotLinkView `json:"links"`
}

// TraceLot walks the genealogy of a lot (Trace) over the organization's
// links and fills in the lots and orders reached, each order with its
// process values.
func (s *Store) TraceLot(ctx context.Context, org int, lotID int64, dir string, depth int, withValues bool) (*TraceResponse, error) {
	if dir == "" {
		dir = Forward
	}
	if dir != Forward && dir != Backward {
		return nil, invalid("direction: forward or backward")
	}
	start, err := s.GetLot(ctx, org, lotID)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, linkView+` ORDER BY k.id`, org)
	if err != nil {
		return nil, err
	}
	all, err := scanLinks(rows)
	if err != nil {
		return nil, err
	}
	links := make([]Link, len(all))
	byEdge := map[Link][]LotLinkView{}
	for i := range all {
		links[i] = Link{Kind: all[i].Kind, LotID: all[i].LotID, OrderID: all[i].OrderID, Quantity: all[i].Quantity}
		byEdge[links[i]] = append(byEdge[links[i]], all[i])
	}
	res := Trace(links, lotID, dir, depth)
	out := &TraceResponse{Start: start, Direction: dir, Nodes: []TraceNode{}, Links: []LotLinkView{}}
	for _, l := range res.Links {
		out.Links = append(out.Links, byEdge[l]...)
	}
	for _, id := range SortedIDs(res.Lots) {
		l, err := s.GetLot(ctx, org, id)
		if err != nil {
			continue
		}
		out.Nodes = append(out.Nodes, TraceNode{Type: "lot", ID: id, Depth: res.Lots[id], Lot: l})
	}
	for _, id := range SortedIDs(res.Orders) {
		o, err := s.GetOrder(ctx, org, id)
		if err != nil {
			continue
		}
		n := TraceNode{Type: "order", ID: id, Depth: res.Orders[id], Order: o}
		if withValues && o.AssetID != nil && o.StartedAt != nil {
			end := s.now()
			if o.CompletedAt != nil {
				end = *o.CompletedAt
			}
			n.ProcessValues, _ = s.processValues(ctx, org, *o.AssetID, *o.StartedAt, end)
		}
		out.Nodes = append(out.Nodes, n)
	}
	return out, nil
}
