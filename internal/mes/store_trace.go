package mes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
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
	// ProductionDate and ExpiryDate (YYYY-MM-DD) go on the lot's GS1 label
	// as AI (11) and (17) (docs/modules/GS1.md). On a change nil keeps the date
	// stored and "" clears it.
	ProductionDate *string `json:"production_date"`
	ExpiryDate     *string `json:"expiry_date"`
	// Custom are the lot's custom fields (docs/modules/CUSTOM_FIELDS.md): on a
	// write the fields to change, on a read every value stored (a handler
	// keeps those the caller sees).
	Custom map[string]interface{} `json:"custom"`
	// Actor is who writes the custom values (an internal writer when empty).
	Actor customfields.Actor `json:"-"`
	// SeenStatus, on a change, is the state the writer saw: a lot that has
	// another one since is not changed (somebody held it meanwhile).
	SeenStatus string `json:"seen_status,omitempty"`
	// given names the fields a change gives (ParseLotChange); nil: all.
	given map[string]bool
	// onTheWay: a lot a link names by a code nobody has: it gets the
	// defaults, its required fields are asked when it is edited.
	onTheWay bool
}

// ParseLotChange reads the body of a change of a lot: the fields it leaves
// out (or null) stay as they are.
func ParseLotChange(body []byte) (*Lot, error) {
	var l Lot
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &l); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	l.given = map[string]bool{}
	for name, v := range fields {
		l.given[name] = string(v) != "null"
	}
	return &l, nil
}

func (l *Lot) gives(field string) bool { return l.given == nil || l.given[field] }

// over fills in what a change of cur does not give.
func (l *Lot) over(cur *Lot) {
	for _, f := range []struct {
		name string
		to   *string
		was  string
	}{{"code", &l.Code, cur.Code}, {"item", &l.Item, cur.Item}, {"uom", &l.UOM, cur.UOM}, {"supplier", &l.Supplier, cur.Supplier},
		{"notes", &l.Notes, cur.Notes}} {
		if !l.gives(f.name) {
			*f.to = f.was
		}
	}
	if !l.gives("quantity") {
		l.Quantity = cur.Quantity
	}
	if l.Status == "" {
		l.Status = cur.Status
	}
	if l.Kind == "" {
		l.Kind = cur.Kind
	}
	if l.ProductionDate == nil {
		l.ProductionDate = cur.ProductionDate
	}
	if l.ExpiryDate == nil {
		l.ExpiryDate = cur.ExpiryDate
	}
}

const lotCols = `id, code, item, kind, quantity, uom, supplier, status, notes, created_at, custom,
	to_char(production_date, 'YYYY-MM-DD'), to_char(expiry_date, 'YYYY-MM-DD')`

func scanLot(sc interface{ Scan(...interface{}) error }) (*Lot, error) {
	var l Lot
	var custom []byte
	var made, expires sql.NullString
	if err := sc.Scan(&l.ID, &l.Code, &l.Item, &l.Kind, &l.Quantity, &l.UOM, &l.Supplier, &l.Status, &l.Notes, &l.CreatedAt, &custom,
		&made, &expires); err != nil {
		return nil, err
	}
	if made.Valid {
		l.ProductionDate = &made.String
	}
	if expires.Valid {
		l.ExpiryDate = &expires.String
	}
	l.Custom = customfields.Decode(custom)
	return &l, nil
}

// LotFilter narrows a list of lots.
type LotFilter struct {
	Query, Kind string
	Code        string // the whole code of one lot
	Limit       int
	// Custom filters and sorts by custom fields; Role is whose fields.
	Custom customfields.Query
	Role   string
	// Cursor continues the list after a page (newest first only).
	Cursor string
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
	after := ""
	if f.Code != "" {
		args = append(args, f.Code)
		after = ` AND l.code = $` + strconv.Itoa(len(args))
	}
	if f.Cursor != "" && cl.Order == "" {
		at, id, ok := pagecursor.Decode(f.Cursor)
		if !ok {
			return nil, invalid("cursor: not one this list gave")
		}
		args = append(args, at, id)
		after += ` AND (l.created_at, l.id) < ($` + strconv.Itoa(len(args)-1) + `, $` + strconv.Itoa(len(args)) + `)`
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+lotCols+` FROM lots l WHERE l.org_id = $1
		AND (`+search+`) AND ($3 = '' OR l.kind = $3)`+cl.Where+after+` ORDER BY `+order+` LIMIT $4`, args...)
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
	var dates [2]time.Time
	for i, d := range []*string{l.ProductionDate, l.ExpiryDate} {
		if d == nil {
			continue
		}
		if *d = strings.TrimSpace(*d); *d == "" {
			continue
		}
		t, err := time.Parse("2006-01-02", *d)
		if err != nil {
			return invalid("production_date and expiry_date: YYYY-MM-DD")
		}
		*d = t.Format("2006-01-02")
		dates[i] = t
	}
	if !dates[0].IsZero() && !dates[1].IsZero() && dates[1].Before(dates[0]) {
		return invalid("expiry_date: before the production date")
	}
	return nil
}

// dateArg is a lot date for SQL (none and "" are no date).
func dateArg(d *string) interface{} {
	if d == nil || *d == "" {
		return nil
	}
	return *d
}

// SaveLot creates (id 0) or changes a lot.
// A change keeps what it does not give (ParseLotChange) and always the
// state and the kind it does not name: correcting the notes of a lot in
// quarantine does not release it.
func (s *Store) SaveLot(ctx context.Context, org int, id int64, l *Lot) (*Lot, error) {
	if id == 0 {
		return s.createLot(ctx, org, l)
	}
	cur, err := s.GetLot(ctx, org, id)
	if err != nil {
		return nil, err
	}
	saved, _, err := s.changeLot(ctx, org, cur, l, nil)
	return saved, err
}

func (s *Store) createLot(ctx context.Context, org int, l *Lot) (*Lot, error) {
	if err := checkLot(l); err != nil {
		return nil, err
	}
	custom, err := s.cf().Check(ctx, org, customfields.Lot, customfields.Write{Actor: actorOr(l.Actor), Creating: true,
		Automatic: l.onTheWay, State: l.Status, Input: l.Custom})
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.DB.QueryRowContext(ctx, `INSERT INTO lots (org_id, code, item, kind, quantity, registered, uom, supplier, status, notes, custom,
		production_date, expiry_date)
		VALUES ($1,$2,$3,$4,$5,$5,$6,$7,$8,$9,$10,$11::date,$12::date) RETURNING id`, org, l.Code, l.Item, l.Kind, l.Quantity, l.UOM, l.Supplier,
		l.Status, l.Notes, customfields.Encode(custom), dateArg(l.ProductionDate), dateArg(l.ExpiryDate)).Scan(&id)
	if err != nil {
		return nil, lotSaved(err, l.Code)
	}
	return s.lotNow(ctx, org, id, "")
}

// changeLot writes what l gives over the lot as it is, if it still is in the
// state cur has (and allow, if any, agrees).
func (s *Store) changeLot(ctx context.Context, org int, cur, l *Lot, allow func(to, was *Lot) error) (saved, was *Lot, err error) {
	if l.SeenStatus != "" && l.SeenStatus != cur.Status {
		return nil, nil, lotMoved(cur.Status)
	}
	var custom map[string]interface{}
	if l.Custom != nil {
		// The state before the change locks a field.
		if custom, err = s.cf().Check(ctx, org, customfields.Lot, customfields.Write{Actor: actorOr(l.Actor),
			State: cur.Status, Current: cur.Custom, Input: l.Custom}); err != nil {
			return nil, nil, err
		}
	}
	return s.writeLot(ctx, org, cur.ID, true, func(_ *sql.Tx, to *Lot) error {
		if to.Status != cur.Status {
			return lotMoved(to.Status)
		}
		now := *to
		*to = *l
		to.over(&now)
		if custom != nil {
			to.Custom = customfields.Rebase(now.Custom, cur.Custom, custom)
		} else {
			to.Custom = nil
		}
		if err := checkLot(to); err != nil || allow == nil {
			return err
		}
		return allow(to, &now)
	})
}

// MoveLot changes a lot held until it is written: change gets it as it is
// and alters what is to change (its state, its quantity, its notes). What it
// writes with tx stands or falls with the lot.
func (s *Store) MoveLot(ctx context.Context, org int, id int64, change func(tx *sql.Tx, l *Lot) error) (*Lot, error) {
	saved, _, err := s.writeLot(ctx, org, id, false, func(tx *sql.Tx, l *Lot) error {
		l.Custom = nil
		if err := change(tx, l); err != nil {
			return err
		}
		return checkLot(l)
	})
	return saved, err
}

// writeLot writes a lot changed by change, which gets it as it is, held.
// Custom values are written when change gives some. counted: somebody counted
// the quantity given. was is the lot before.
func (s *Store) writeLot(ctx context.Context, org int, id int64, counted bool, change func(tx *sql.Tx, l *Lot) error) (saved, was *Lot, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	was, err = scanLot(tx.QueryRowContext(ctx, `SELECT `+lotCols+` FROM lots WHERE id = $1 AND org_id = $2 FOR UPDATE`, id, org))
	if err != nil {
		return nil, nil, notFound(err)
	}
	l := *was
	if err = change(tx, &l); err != nil {
		return nil, nil, err
	}
	// A lot counted owes nothing. Counted before all it was registered with
	// is made: what is still to be made of it is what the count leaves.
	if _, err = tx.ExecContext(ctx, `UPDATE lots l SET code=$2, item=$3, kind=$4, quantity=$5, uom=$6, supplier=$7, status=$8, notes=$9,
		custom = CASE WHEN $10 THEN $11::jsonb ELSE custom END, production_date=$12::date, expiry_date=$13::date,
		registered = CASE WHEN $14 AND `+madeInto+` < registered THEN GREATEST(0, registered + $5 - quantity + owed) ELSE registered END,
		owed = CASE WHEN $14 THEN 0 ELSE owed END
		WHERE id = $1`, id, l.Code, l.Item, l.Kind, l.Quantity, l.UOM, l.Supplier, l.Status, l.Notes,
		l.Custom != nil, customfields.Encode(l.Custom), dateArg(l.ProductionDate), dateArg(l.ExpiryDate), counted); err != nil {
		return nil, nil, lotSaved(err, l.Code)
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	saved, err = s.lotNow(ctx, org, id, was.Status)
	return saved, was, err
}

// madeInto is what was produced into a lot l, in its unit.
const madeInto = `(SELECT COALESCE(SUM(k.quantity), 0) FROM lot_links k WHERE k.lot_id = l.id AND k.kind = 'produced' AND k.counts)`

// lotNow is a lot just written; who follows its state is told when it moved.
func (s *Store) lotNow(ctx context.Context, org int, id int64, previous string) (*Lot, error) {
	l, err := s.GetLot(ctx, org, id)
	if err == nil && s.Hooks.LotStatusChanged != nil && l.Status != previous {
		s.Hooks.LotStatusChanged(ctx, org, l, previous)
	}
	return l, err
}

func lotSaved(err error, code string) error {
	if pqUnique(err) {
		return invalid("a lot with code %q exists already", code)
	}
	return err
}

// DeleteLot deletes a lot and its links, and answers what they were. One
// that a batch recorded stays: the batch record counts on it.
func (s *Store) DeleteLot(ctx context.Context, org int, id int64) (*Lot, []LotLinkView, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	l, err := scanLot(tx.QueryRowContext(ctx, `SELECT `+lotCols+` FROM lots WHERE id = $1 AND org_id = $2 FOR UPDATE`, id, org))
	if err != nil {
		return nil, nil, notFound(err)
	}
	if err = notInBatch(ctx, tx, `m.link_id IN (SELECT id FROM lot_links WHERE lot_id = $1)`, id); err != nil {
		return nil, nil, err
	}
	rows, err := tx.QueryContext(ctx, linkView+` AND k.lot_id = $2 ORDER BY k.id`, org, id)
	if err != nil {
		return nil, nil, err
	}
	links, err := scanLinks(rows)
	if err != nil {
		return nil, nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM lots WHERE id = $1`, id); err != nil {
		return nil, nil, err
	}
	return l, links, tx.Commit()
}

// notInBatch refuses to remove links (where, of batch_materials m) that a
// batch recorded.
func notInBatch(ctx context.Context, tx *sql.Tx, where string, id int64) error {
	// (No batch_materials table: a database the batch module never touched.)
	var batches bool
	if err := tx.QueryRowContext(ctx, `SELECT to_regclass('batch_materials') IS NOT NULL`).Scan(&batches); err != nil || !batches {
		return err
	}
	var code string
	err := tx.QueryRowContext(ctx, `SELECT b.code FROM batch_materials m JOIN batches b ON b.id = m.batch_id WHERE `+where+` LIMIT 1`, id).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &ConflictError{Code: LinkInBatch, Msg: "batch " + code + " recorded this material: its record keeps it"}
}

// LinkInput records a lot consumed or produced by an order.
type LinkInput struct {
	Kind    string `json:"kind"`
	OrderID int64  `json:"order_id"`
	LotID   int64  `json:"lot_id"`
	LotCode string `json:"lot_code"`
	// Item and LotKind are those of a lot made on the way: a produced one
	// whose code is new, or a consumed one with CreateLot (without it a code
	// nobody received is refused: it is a typing mistake).
	Item      string `json:"item"`
	LotKind   string `json:"lot_kind"`
	CreateLot bool   `json:"create_lot"`
	// LotQuantity is what a consumed lot made on the way holds, when known:
	// what is consumed of it first is not.
	LotQuantity float64 `json:"lot_quantity"`
	Quantity    float64 `json:"quantity"`
	UOM         string  `json:"uom"`
	// Override is why a lot the checks refuse is consumed all the same;
	// only quality may (Quality: what the caller is, not what it asks).
	Override string `json:"override"`
	Quality  bool   `json:"-"`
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
	// Override is why quality had it consumed against the checks.
	Override string `json:"override,omitempty"`
}

// AddLink records a consumption or a production. A lot consumed must be
// there to use (consumable).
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
	in.Override = strings.TrimSpace(in.Override)
	if len(in.Override) > 500 {
		return nil, invalid("override: at most 500 characters")
	}
	lot, err := s.linkLot(ctx, org, in)
	if err != nil {
		return nil, err
	}
	today := s.now().In(s.zone(ctx, org)).Format("2006-01-02")
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	id, err := s.link(ctx, tx, org, in, lot.ID, today, by)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return scanLink(s.DB.QueryRowContext(ctx, linkView+` AND k.id = $2`, org, id))
}

// linkLot is the lot a link names, made on the way when it may be.
func (s *Store) linkLot(ctx context.Context, org int, in *LinkInput) (*Lot, error) {
	if in.LotID > 0 {
		lot, err := s.GetLot(ctx, org, in.LotID)
		if errors.Is(err, ErrNotFound) {
			return nil, invalid("lot %d is not a lot of this organization", in.LotID)
		}
		return lot, err
	}
	code := strings.TrimSpace(in.LotCode)
	if code == "" {
		return nil, invalid("lot_id or lot_code")
	}
	lot, err := s.LotByCode(ctx, org, code)
	if !errors.Is(err, ErrNotFound) {
		return lot, err
	}
	kind := in.LotKind
	if in.Kind == LinkConsumed {
		if !in.CreateLot {
			return nil, &ValidationError{Code: LotUnknown, Msg: "no lot " + code + ": check the code, or receive the lot first"}
		}
		if in.LotQuantity < 0 || (in.LotQuantity > 0 && in.LotQuantity < in.Quantity) {
			return nil, invalid("lot_quantity: what the lot holds, at least what is consumed")
		}
		if kind == "" {
			kind = "raw"
		}
	} else if kind == "" {
		kind = "finished"
	}
	// A produced lot is filled by its links, this one first.
	quantity := 0.0
	if in.Kind == LinkConsumed {
		quantity = in.LotQuantity
	}
	return s.SaveLot(ctx, org, 0, &Lot{Code: code, Item: in.Item, Kind: kind, Quantity: quantity, UOM: in.UOM, onTheWay: true})
}

// link records a link with its lot held: what the checks read is what the
// link takes. today is the organization's date.
func (s *Store) link(ctx context.Context, tx *sql.Tx, org int, in *LinkInput, lotID int64, today, by string) (int64, error) {
	// The order first, as whoever deletes it does.
	var order int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM production_orders WHERE id = $1 AND org_id = $2 FOR KEY SHARE`, in.OrderID, org).Scan(&order)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, invalid("order %d is not an order of this organization", in.OrderID)
	}
	if err != nil {
		return 0, err
	}
	lot, err := scanLot(tx.QueryRowContext(ctx, `SELECT `+lotCols+` FROM lots WHERE id = $1 AND org_id = $2 FOR UPDATE`, lotID, org))
	if err != nil {
		return 0, notFound(err)
	}
	same := sameUnit(in.UOM, lot.UOM)
	override := ""
	if in.Kind == LinkConsumed {
		left := math.Inf(1) // nothing to compare with
		if lot.Quantity > 0 && same {
			var used float64
			if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(quantity), 0) FROM lot_links WHERE lot_id = $1 AND kind = 'consumed'
				AND (counts OR LOWER(uom) = LOWER($2))`, lot.ID, lot.UOM).Scan(&used); err != nil {
				return 0, err
			}
			left = lot.Quantity - used
		}
		if err = consumable(lot, in.Quantity, left, today); err != nil {
			if in.Override == "" || !in.Quality {
				return 0, err
			}
			override = in.Override
		}
	} else if same {
		if err = putIn(ctx, tx, lot.ID, in.Quantity); err != nil {
			return 0, err
		}
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO lot_links (org_id, kind, lot_id, order_id, quantity, uom, by_user, override_reason, counts)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, org, in.Kind, lot.ID, in.OrderID, in.Quantity, in.UOM, by, override, same).Scan(&id)
	return id, err
}

func sameUnit(a, b string) bool { return a == "" || b == "" || strings.EqualFold(a, b) }

// Why a lot is refused (the Code of the error).
const (
	LotUnknown      = "lot_not_found"
	LotNotAvailable = "lot_not_available"
	LotExpired      = "lot_expired"
	LotShort        = "lot_quantity"
	LotMoved        = "lot_moved"
	LotInNC         = "lot_in_nc"
	LinkInBatch     = "link_in_batch"
)

// consumable refuses a lot that must not go into an order: held, given back
// or used up, expired (its last day is good), or with less left than asked.
func consumable(l *Lot, quantity, left float64, today string) error {
	switch {
	case l.Status != "available" && l.Status != "released":
		return &ConflictError{Code: LotNotAvailable, Msg: "lot " + l.Code + " is " + l.Status}
	case l.ExpiryDate != nil && *l.ExpiryDate < today:
		return &ConflictError{Code: LotExpired, Msg: "lot " + l.Code + " expired on " + *l.ExpiryDate}
	case quantity > left+1e-9:
		return &ConflictError{Code: LotShort, Msg: strings.TrimSpace(fmt.Sprintf("lot %s has %g %s left", l.Code, math.Max(0, left), l.UOM)) +
			": correct its quantity if there is more"}
	}
	return nil
}

// ErrQualityRole refuses what only quality may do.
var ErrQualityRole = errors.New("only a quality manager or an administrator may do this")

// heldLot: a state production may not use a lot in, until quality says so.
func heldLot(status string) bool {
	switch status {
	case "quarantine", "blocked", "scrapped", "returned":
		return true
	}
	return false
}

// forQuality is what of a change of cur only quality decides: whatever a
// held lot is and how much of it there is, and the date (or the code, for
// another lot to take) of one that expired. "" for nothing.
func (l *Lot) forQuality(cur *Lot, today string) string {
	same := func(d, was *string) bool {
		a, b := "", ""
		if was != nil {
			b = *was
		}
		if d != nil {
			a = *d
		}
		return a == b
	}
	if heldLot(cur.Status) && (l.Status != cur.Status || l.Code != cur.Code || l.Item != cur.Item || l.Kind != cur.Kind ||
		l.Quantity != cur.Quantity || l.UOM != cur.UOM || !same(l.ProductionDate, cur.ProductionDate) || !same(l.ExpiryDate, cur.ExpiryDate)) {
		return "the lot is " + cur.Status
	}
	if cur.ExpiryDate != nil && *cur.ExpiryDate < today && (l.Code != cur.Code ||
		(!same(l.ExpiryDate, cur.ExpiryDate) && (*l.ExpiryDate == "" || *l.ExpiryDate > *cur.ExpiryDate))) {
		return "the lot expired on " + *cur.ExpiryDate
	}
	return ""
}

// ChangeLot is SaveLot for a person: only quality (the caller is) takes a
// lot out of a hold or gives an expired one more time, and one that an open
// non-conformity holds leaves with that one's disposition. was is the lot
// before the change.
func (s *Store) ChangeLot(ctx context.Context, org int, id int64, l *Lot, quality bool) (saved, was *Lot, err error) {
	cur, err := s.GetLot(ctx, org, id)
	if err != nil {
		return nil, nil, err
	}
	if l.SeenStatus != "" && l.SeenStatus != cur.Status {
		return nil, nil, lotMoved(cur.Status)
	}
	if heldLot(cur.Status) && l.Status != "" && !heldLot(l.Status) && modules.Enabled(ctx, s.DB, org, modules.QualityNC) {
		var number string
		err = s.DB.QueryRowContext(ctx, `SELECT number FROM quality_nc WHERE org_id = $1 AND lot_id = $2
			AND status NOT IN ('closed', 'cancelled') ORDER BY id LIMIT 1`, org, id).Scan(&number)
		if err == nil && quality {
			return nil, nil, &ConflictError{Code: LotInNC, Msg: "non-conformity " + number + " holds the lot: dispose it there"}
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, nil, err
		}
	}
	today := s.now().In(s.zone(ctx, org)).Format("2006-01-02")
	return s.changeLot(ctx, org, cur, l, func(to, was *Lot) error {
		if why := to.forQuality(was, today); why != "" && !quality {
			return fmt.Errorf("%s: %w", why, ErrQualityRole)
		}
		return nil
	})
}

func lotMoved(status string) error {
	return &ConflictError{Code: LotMoved, Msg: "the lot is " + status + " now: read it again"}
}

// DeleteLink removes a link recorded by mistake and answers what it was: what
// a production added to its lot leaves with it. One that a batch recorded
// stays: the batch record counts on it.
func (s *Store) DeleteLink(ctx context.Context, org int, id int64) (*LotLinkView, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// The lot first, as whoever records or deletes does.
	if _, err = tx.ExecContext(ctx, `SELECT 1 FROM lots WHERE org_id = $1 AND id = (SELECT lot_id FROM lot_links WHERE id = $2) FOR UPDATE`,
		org, id); err != nil {
		return nil, err
	}
	v, err := scanLink(tx.QueryRowContext(ctx, linkView+` AND k.id = $2 FOR UPDATE OF k`, org, id))
	if err != nil {
		return nil, notFound(err)
	}
	if err = notInBatch(ctx, tx, `m.link_id = $1`, id); err != nil {
		return nil, err
	}
	if err = takeOut(ctx, tx, `k.id = $1`, id); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM lot_links WHERE id = $1`, id); err != nil {
		return nil, err
	}
	return v, tx.Commit()
}

// putIn puts what is being produced into a lot, held, in its unit. Filled in
// several times, it holds all of it: what is made goes into what it was
// registered with first, then adds to it. One that had some and now has 0 is
// one nobody knows the quantity of, unless quality took it all or it owes some.
func putIn(ctx context.Context, tx *sql.Tx, lot int64, quantity float64) error {
	return moveQuantity(ctx, tx, `SELECT l.id, GREATEST(0, m.made + $2::float8 - l.registered) - GREATEST(0, m.made - l.registered) AS more
		FROM lots l, LATERAL (SELECT `+madeInto+` AS made) m
		WHERE l.id = $1 AND (m.made <= 0 OR `+known+`)`, lot, quantity)
}

// takeOut takes productions about to be removed (where, of lot_links k) out
// of their lots, which the caller holds: the reverse of recording them.
func takeOut(ctx context.Context, tx *sql.Tx, where string, id int64) error {
	return moveQuantity(ctx, tx, `SELECT l.id, GREATEST(0, m.made - g.gone - l.registered) - GREATEST(0, m.made - l.registered) AS more
		FROM (SELECT k.lot_id, SUM(k.quantity) AS gone FROM lot_links k WHERE `+where+` AND k.kind = 'produced' AND k.counts GROUP BY k.lot_id) g
		JOIN lots l ON l.id = g.lot_id, LATERAL (SELECT `+madeInto+` AS made) m WHERE `+known, id)
}

// known: how much there is of a lot l is known.
const known = `(l.quantity > 0 OR l.owed > 0 OR l.status IN ('scrapped','returned'))`

// moveQuantity adds to lots what changes answers (id, more): below zero, the
// lot owes it.
func moveQuantity(ctx context.Context, tx *sql.Tx, changes string, args ...interface{}) error {
	//nolint:gosec // G202: changes is one of this package's queries, its values are arguments
	_, err := tx.ExecContext(ctx, `UPDATE lots l SET quantity = GREATEST(0, l.quantity - l.owed + c.more),
		owed = GREATEST(0, l.owed - l.quantity - c.more) FROM (`+changes+`) c WHERE c.id = l.id`, args...)
	return err
}

const linkView = `SELECT k.id, k.kind, k.lot_id, l.code, l.item, k.order_id, o.code, k.quantity, k.uom, k.by_user, k.at, k.override_reason
	FROM lot_links k JOIN lots l ON l.id = k.lot_id JOIN production_orders o ON o.id = k.order_id WHERE k.org_id = $1 `

func scanLink(sc interface{ Scan(...interface{}) error }) (*LotLinkView, error) {
	var v LotLinkView
	err := sc.Scan(&v.ID, &v.Kind, &v.LotID, &v.LotCode, &v.Item, &v.OrderID, &v.OrderCode, &v.Quantity, &v.UOM, &v.By, &v.At, &v.Override)
	return &v, err
}

func scanLinks(rows *sql.Rows) ([]LotLinkView, error) {
	defer func() { _ = rows.Close() }()
	out := []LotLinkView{}
	for rows.Next() {
		v, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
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
	// Truncated: the walk stopped before the end of the genealogy — at
	// TraceMaxNodes lots and orders, or at the depth asked with links
	// beyond it (a trace from a lot reached there goes on).
	Truncated bool `json:"truncated,omitempty"`
}

// The bounds of a trace: the lots and orders it reaches (a raw material
// lot of a large delivery can reach thousands), and the orders whose
// process values it reads from the history.
const (
	TraceMaxNodes       = 2000
	TraceMaxValueOrders = 50
	// TraceDefaultDepth is the depth of a trace that asks none: ten orders
	// up or down the genealogy (two links each, lot to order to lot).
	TraceDefaultDepth = 20
)

// TraceLot walks the genealogy of a lot (Trace) and fills in the lots and
// orders reached, the first TraceMaxValueOrders orders with their process
// values. The walk reads only the links it crosses, a level at a time (one
// query per level, by the indexes on lot_links.lot_id and order_id), never
// the organization's whole genealogy; the lots and orders reached are read
// in one query each.
//
//nolint:gocyclo // walk, then load what it reached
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
	lotEdge, orderEdge := LinkConsumed, LinkProduced
	if dir == Backward {
		lotEdge, orderEdge = LinkProduced, LinkConsumed
	}
	if depth <= 0 {
		depth = TraceDefaultDepth
	}
	var all []LotLinkView
	seenLot, seenOrder := map[int64]bool{lotID: true}, map[int64]bool{}
	frontier, fromLots := []int64{lotID}, true
	truncated := false
	for level := 0; len(frontier) > 0 && level < depth; level++ {
		if len(seenLot)+len(seenOrder) >= TraceMaxNodes {
			truncated = true
			break
		}
		col, kind := "k.lot_id", lotEdge
		if !fromLots {
			col, kind = "k.order_id", orderEdge
		}
		rows, qerr := s.DB.QueryContext(ctx, linkView+` AND `+col+` = ANY($2) AND k.kind = $3 ORDER BY k.id`, org, pq.Array(frontier), kind)
		if qerr != nil {
			return nil, qerr
		}
		links, qerr := scanLinks(rows)
		if qerr != nil {
			return nil, qerr
		}
		var next []int64
		for i := range links {
			l := &links[i]
			all = append(all, *l)
			if fromLots && !seenOrder[l.OrderID] {
				seenOrder[l.OrderID] = true
				next = append(next, l.OrderID)
			} else if !fromLots && !seenLot[l.LotID] {
				seenLot[l.LotID] = true
				next = append(next, l.LotID)
			}
		}
		frontier, fromLots = next, !fromLots
	}
	if len(frontier) > 0 {
		// Stopped at the depth with lots or orders left to follow.
		var more bool
		col, kind := "lot_id", lotEdge
		if !fromLots {
			col, kind = "order_id", orderEdge
		}
		_ = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM lot_links WHERE org_id = $1 AND `+col+` = ANY($2) AND kind = $3)`,
			org, pq.Array(frontier), kind).Scan(&more)
		truncated = truncated || more
	}
	links := make([]Link, len(all))
	byEdge := map[Link][]LotLinkView{}
	for i := range all {
		links[i] = Link{Kind: all[i].Kind, LotID: all[i].LotID, OrderID: all[i].OrderID, Quantity: all[i].Quantity}
		byEdge[links[i]] = append(byEdge[links[i]], all[i])
	}
	res := Trace(links, lotID, dir, depth)
	out := &TraceResponse{Start: start, Direction: dir, Nodes: []TraceNode{}, Links: []LotLinkView{}, Truncated: truncated}
	for _, l := range res.Links {
		out.Links = append(out.Links, byEdge[l]...)
	}
	lotIDs, orderIDs := SortedIDs(res.Lots), SortedIDs(res.Orders)
	lots, err := s.lotsByID(ctx, org, lotIDs)
	if err != nil {
		return nil, err
	}
	for _, id := range lotIDs {
		if l := lots[id]; l != nil {
			out.Nodes = append(out.Nodes, TraceNode{Type: "lot", ID: id, Depth: res.Lots[id], Lot: l})
		}
	}
	orders, err := s.ordersByID(ctx, org, orderIDs)
	if err != nil {
		return nil, err
	}
	valued := 0
	for _, id := range orderIDs {
		o := orders[id]
		if o == nil {
			continue
		}
		n := TraceNode{Type: "order", ID: id, Depth: res.Orders[id], Order: o}
		if withValues && o.AssetID != nil && o.StartedAt != nil && valued < TraceMaxValueOrders {
			end := s.now()
			if o.CompletedAt != nil {
				end = *o.CompletedAt
			}
			n.ProcessValues, _ = s.processValues(ctx, org, *o.AssetID, *o.StartedAt, end)
			valued++
		}
		out.Nodes = append(out.Nodes, n)
	}
	return out, nil
}

// lotsByID reads lots of the organization by id, in one query.
func (s *Store) lotsByID(ctx context.Context, org int, ids []int64) (map[int64]*Lot, error) {
	out := map[int64]*Lot{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+lotCols+` FROM lots WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		l, err := scanLot(rows)
		if err != nil {
			return nil, err
		}
		out[l.ID] = l
	}
	return out, rows.Err()
}

// ordersByID reads orders of the organization by id, in one query (without
// their current operation: a trace lists them).
func (s *Store) ordersByID(ctx context.Context, org int, ids []int64) (map[int64]*Order, error) {
	out := map[int64]*Order{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.org_id = $1 AND o.id = ANY($2)`, org, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out[o.ID] = o
	}
	return out, rows.Err()
}
