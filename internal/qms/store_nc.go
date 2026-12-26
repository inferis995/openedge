package qms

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
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
)

// EntityNC is the custom fields entity of the non-conformities.
const EntityNC = "nonconformity"

// NC is a non-conformity.
type NC struct {
	ID               int64      `json:"id"`
	Number           string     `json:"number"`
	Title            string     `json:"title"`
	Description      string     `json:"description"`
	Source           string     `json:"source"`
	SourceRef        string     `json:"source_ref,omitempty"`
	Severity         string     `json:"severity"`
	Status           string     `json:"status"`
	OrderID          *int64     `json:"order_id,omitempty"`
	OrderCode        string     `json:"order_code,omitempty"`
	OperationID      *int64     `json:"operation_id,omitempty"`
	OperationName    string     `json:"operation_name,omitempty"`
	LotID            *int64     `json:"lot_id,omitempty"`
	LotCode          string     `json:"lot_code,omitempty"`
	LotStatus        string     `json:"lot_status,omitempty"`
	LotQty           float64    `json:"lot_qty,omitempty"`
	AssetID          *int       `json:"asset_id,omitempty"`
	Asset            string     `json:"asset,omitempty"`
	CharacteristicID *int       `json:"characteristic_id,omitempty"`
	Characteristic   string     `json:"characteristic,omitempty"`
	SampleID         *int64     `json:"sample_id,omitempty"`
	Article          string     `json:"article"`
	Supplier         string     `json:"supplier"`
	Customer         string     `json:"customer"`
	QtyAffected      float64    `json:"qty_affected"`
	UOM              string     `json:"uom"`
	UnitCost         float64    `json:"unit_cost"`
	OtherCost        float64    `json:"other_cost"`
	Cost             Cost       `json:"cost"`
	Containment      string     `json:"containment"`
	OwnerID          *int       `json:"owner_id,omitempty"`
	Owner            string     `json:"owner,omitempty"`
	DueAt            *time.Time `json:"due_at,omitempty"`
	Overdue          bool       `json:"overdue"`
	Occurrences      int        `json:"occurrences"`
	LastOccurredAt   time.Time  `json:"last_occurred_at"`
	ProposedByID     *int       `json:"proposed_by_id,omitempty"`
	ApprovedBy       string     `json:"approved_by,omitempty"`
	ApprovedAt       *time.Time `json:"approved_at,omitempty"`
	ApprovalSigID    *int64     `json:"approval_signature_id,omitempty"`
	LotEffect        *LotEffect `json:"lot_effect,omitempty"`
	ClosedBy         string     `json:"closed_by,omitempty"`
	ClosedAt         *time.Time `json:"closed_at,omitempty"`
	CreatedBy        string     `json:"created_by"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	// Custom are the NC's custom fields (every value stored: a handler
	// keeps those the caller sees).
	Custom map[string]interface{} `json:"custom"`
	// The detail.
	Defects      []NCDefect   `json:"defects"`
	Dispositions []Line       `json:"dispositions,omitempty"`
	Attachments  []Attachment `json:"attachments,omitempty"`
	Events       []NCEvent    `json:"events,omitempty"`
	CAPAs        []Ref        `json:"capas,omitempty"`
}

// Cost is the cost of poor quality of an NC, by what was done.
type Cost struct {
	Scrap  float64 `json:"scrap"`
	Rework float64 `json:"rework"`
	Return float64 `json:"return"`
	Other  float64 `json:"other"`
	Total  float64 `json:"total"`
}

// NCDefect is a defect found on an NC, with its quantity.
type NCDefect struct {
	DefectID int     `json:"defect_id"`
	Code     string  `json:"code,omitempty"`
	Name     string  `json:"name,omitempty"`
	Category string  `json:"category,omitempty"`
	Qty      float64 `json:"qty"`
}

// NCEvent is a line of an NC's history.
type NCEvent struct {
	At      time.Time              `json:"at"`
	By      string                 `json:"by"`
	Action  string                 `json:"action"`
	From    string                 `json:"from,omitempty"`
	To      string                 `json:"to,omitempty"`
	Note    string                 `json:"note,omitempty"`
	Details map[string]interface{} `json:"details,omitempty"`
}

// Ref names another record (a CAPA of an NC, an NC of a CAPA).
type Ref struct {
	ID     int64  `json:"id"`
	Number string `json:"number"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// Actor is who acts: a user, or the platform (UserID 0).
type Actor struct {
	Name   string
	UserID int
	// Manager: an administrator or a quality manager.
	Manager bool
	// CF writes the custom values.
	CF customfields.Actor
}

// SystemActor is the platform acting by itself.
var SystemActor = Actor{Name: "system", Manager: true, CF: customfields.SystemActor}

const ncCols = `n.id, n.number, n.title, n.description, n.source, n.source_ref, n.severity, n.status,
	n.order_id, COALESCE(o.code, ''), n.operation_id, COALESCE(op.name, ''), n.lot_id, COALESCE(l.code, ''), COALESCE(l.status, ''), COALESCE(l.quantity, 0),
	n.asset_id, COALESCE(a.name, ''), n.characteristic_id, COALESCE(qc.name, ''), n.sample_id,
	n.article, n.supplier, n.customer, n.qty_affected, n.uom, n.unit_cost, n.other_cost, n.containment,
	n.owner_id, COALESCE(NULLIF(u.full_name, ''), u.username, ''), n.due_at, n.occurrences, n.last_occurred_at,
	n.proposed_by_id, n.approved_by, n.approved_at, n.approval_signature_id, n.lot_effect, n.closed_by, n.closed_at,
	n.created_by, n.created_at, n.updated_at, n.custom,
	COALESCE((SELECT jsonb_object_agg(decision, c) FROM (SELECT decision, SUM(cost) c FROM quality_nc_dispositions d
		WHERE d.nc_id = n.id GROUP BY decision) x), '{}')`

const ncFrom = ` FROM quality_nc n
	LEFT JOIN production_orders o ON o.id = n.order_id
	LEFT JOIN production_order_operations op ON op.id = n.operation_id
	LEFT JOIN lots l ON l.id = n.lot_id
	LEFT JOIN assets a ON a.id = n.asset_id
	LEFT JOIN quality_characteristics qc ON qc.id = n.characteristic_id
	LEFT JOIN users u ON u.id = n.owner_id`

func (s *Store) scanNC(sc interface{ Scan(...interface{}) error }) (*NC, error) {
	var n NC
	var order, op, lot, sample, sig sql.NullInt64
	var asset, char, owner, proposer sql.NullInt64
	var due, approved, closed sql.NullTime
	var effect, custom, costs []byte
	if err := sc.Scan(&n.ID, &n.Number, &n.Title, &n.Description, &n.Source, &n.SourceRef, &n.Severity, &n.Status,
		&order, &n.OrderCode, &op, &n.OperationName, &lot, &n.LotCode, &n.LotStatus, &n.LotQty,
		&asset, &n.Asset, &char, &n.Characteristic, &sample,
		&n.Article, &n.Supplier, &n.Customer, &n.QtyAffected, &n.UOM, &n.UnitCost, &n.OtherCost, &n.Containment,
		&owner, &n.Owner, &due, &n.Occurrences, &n.LastOccurredAt,
		&proposer, &n.ApprovedBy, &approved, &sig, &effect, &n.ClosedBy, &closed,
		&n.CreatedBy, &n.CreatedAt, &n.UpdatedAt, &custom, &costs); err != nil {
		return nil, err
	}
	n.OrderID, n.OperationID, n.LotID, n.SampleID, n.ApprovalSigID = int64Ptr(order), int64Ptr(op), int64Ptr(lot), int64Ptr(sample), int64Ptr(sig)
	n.AssetID, n.CharacteristicID, n.OwnerID, n.ProposedByID = intPtr(asset), intPtr(char), intPtr(owner), intPtr(proposer)
	n.DueAt, n.ApprovedAt, n.ClosedAt = timePtr(due), timePtr(approved), timePtr(closed)
	if len(effect) > 0 && string(effect) != "null" {
		var e LotEffect
		if json.Unmarshal(effect, &e) == nil {
			n.LotEffect = &e
		}
	}
	n.Custom = customfields.Decode(custom)
	var by map[string]float64
	_ = json.Unmarshal(costs, &by)
	n.Cost = Cost{Scrap: by[DecScrap], Rework: by[DecRework] + by[DecRepair], Return: by[DecReturn], Other: n.OtherCost}
	n.Cost.Total = round2(n.Cost.Scrap + n.Cost.Rework + n.Cost.Return + n.Cost.Other + by[DecUseAsIs])
	n.Overdue = n.DueAt != nil && !Final(n.Status) && s.now().After(*n.DueAt)
	n.Defects = []NCDefect{}
	return &n, nil
}

// NCFilter narrows a list of NCs.
type NCFilter struct {
	Status   []string
	Source   string
	Severity string
	AssetID  int
	LotID    int64
	OrderID  int64
	OwnerID  int
	Overdue  bool
	Query    string
	Article  string
	Supplier string
	From, To time.Time
	Limit    int
	Custom   customfields.Query
	Role     string
	// Cursor continues the list after a page (newest first only).
	Cursor string
}

// ListNC lists NCs, newest first.
//
//nolint:gocyclo // one clause per filter
func (s *Store) ListNC(ctx context.Context, org int, f *NCFilter) ([]NC, error) {
	limit := f.Limit
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	args := []interface{}{org}
	where := []string{"n.org_id = $1"}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if len(f.Status) > 0 {
		add("n.status = ANY(?)", pq.Array(f.Status))
	}
	if f.Source != "" {
		add("n.source = ?", f.Source)
	}
	if f.Severity != "" {
		add("n.severity = ?", f.Severity)
	}
	if f.AssetID > 0 {
		add("n.asset_id = ?", f.AssetID)
	}
	if f.LotID > 0 {
		add("n.lot_id = ?", f.LotID)
	}
	if f.OrderID > 0 {
		add("n.order_id = ?", f.OrderID)
	}
	if f.OwnerID > 0 {
		add("n.owner_id = ?", f.OwnerID)
	}
	if f.Article != "" {
		add("n.article = ?", f.Article)
	}
	if f.Supplier != "" {
		add("n.supplier = ?", f.Supplier)
	}
	if f.Overdue {
		add("n.due_at < ? AND n.status NOT IN ('closed','cancelled')", s.now())
	}
	if !f.From.IsZero() {
		add("n.created_at >= ?", f.From)
	}
	if !f.To.IsZero() {
		add("n.created_at < ?", f.To)
	}
	q := strings.TrimSpace(f.Query)
	cq := f.Custom
	cq.Search = q
	var cl customfields.Clause
	if !cq.Empty() {
		defs, err := s.Fields().Definitions(ctx, org, EntityNC, false)
		if err != nil {
			return nil, err
		}
		role := f.Role
		if role == "" {
			role = customfields.RoleAdmin
		}
		if cl, err = customfields.Build(defs, role, EntityNC, "n", "$1", len(args)+1, cq); err != nil {
			return nil, err
		}
		args = append(args, cl.Args...)
	}
	if q != "" {
		args = append(args, q)
		p := "$" + strconv.Itoa(len(args))
		search := `n.number ILIKE '%' || ` + p + ` || '%' OR n.title ILIKE '%' || ` + p + ` || '%' OR n.article ILIKE '%' || ` + p +
			` || '%' OR n.supplier ILIKE '%' || ` + p + ` || '%' OR COALESCE(l.code, '') ILIKE '%' || ` + p + ` || '%'`
		if cl.Search != "" {
			search += ` OR ` + cl.Search
		}
		where = append(where, "("+search+")")
	}
	order := `n.created_at DESC, n.id DESC`
	if cl.Order != "" {
		order = cl.Order + `, n.id DESC`
	} else if f.Cursor != "" {
		at, id, ok := pagecursor.Decode(f.Cursor)
		if !ok {
			return nil, invalid("cursor: not one this list gave")
		}
		args = append(args, at, id)
		where = append(where, fmt.Sprintf("(n.created_at, n.id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+ncCols+ncFrom+` WHERE `+strings.Join(where, " AND ")+cl.Where+
		` ORDER BY `+order+` LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []NC{}
	ids := []int64{}
	for rows.Next() {
		n, err := s.scanNC(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
		ids = append(ids, n.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		defects, err := s.defectsOf(ctx, ids)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if d, ok := defects[out[i].ID]; ok {
				out[i].Defects = d
			}
		}
	}
	return out, nil
}

func (s *Store) defectsOf(ctx context.Context, ids []int64) (map[int64][]NCDefect, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.nc_id, d.defect_id, c.code, c.name, c.category, d.qty
		FROM quality_nc_defects d JOIN quality_defect_codes c ON c.id = d.defect_id WHERE d.nc_id = ANY($1) ORDER BY d.qty DESC, c.code`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64][]NCDefect{}
	for rows.Next() {
		var id int64
		var d NCDefect
		if err := rows.Scan(&id, &d.DefectID, &d.Code, &d.Name, &d.Category, &d.Qty); err != nil {
			return nil, err
		}
		out[id] = append(out[id], d)
	}
	return out, rows.Err()
}

// GetNC reads one NC with its defects, disposition, attachments, history
// and CAPA.
func (s *Store) GetNC(ctx context.Context, org int, id int64) (*NC, error) {
	n, err := s.scanNC(s.DB.QueryRowContext(ctx, `SELECT `+ncCols+ncFrom+` WHERE n.id = $1 AND n.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d, err := s.defectsOf(ctx, []int64{id})
	if err != nil {
		return nil, err
	}
	if d[id] != nil {
		n.Defects = d[id]
	}
	if n.Dispositions, err = s.lines(ctx, id); err != nil {
		return nil, err
	}
	if n.Attachments, err = s.ListAttachments(ctx, org, "nc", id); err != nil {
		return nil, err
	}
	if n.Events, err = s.ncEvents(ctx, id); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT c.id, c.number, c.title, c.status FROM quality_capa_nc x JOIN quality_capa c ON c.id = x.capa_id
		WHERE x.nc_id = $1 AND c.org_id = $2 ORDER BY c.id`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	n.CAPAs = []Ref{}
	for rows.Next() {
		var r Ref
		if err := rows.Scan(&r.ID, &r.Number, &r.Title, &r.Status); err != nil {
			return nil, err
		}
		n.CAPAs = append(n.CAPAs, r)
	}
	return n, rows.Err()
}

func (s *Store) lines(ctx context.Context, id int64) ([]Line, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, decision, qty, cost, notes FROM quality_nc_dispositions WHERE nc_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Line{}
	for rows.Next() {
		var l Line
		if err := rows.Scan(&l.ID, &l.Decision, &l.Qty, &l.Cost, &l.Notes); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) ncEvents(ctx context.Context, id int64) ([]NCEvent, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT at, by_user, action, from_status, to_status, note, details FROM quality_nc_events
		WHERE nc_id = $1 ORDER BY at, id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []NCEvent{}
	for rows.Next() {
		var e NCEvent
		var det []byte
		if err := rows.Scan(&e.At, &e.By, &e.Action, &e.From, &e.To, &e.Note, &det); err != nil {
			return nil, err
		}
		if len(det) > 0 {
			_ = json.Unmarshal(det, &e.Details)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

func ncEvent(ctx context.Context, x execer, org int, id int64, by, action, from, to, note string, details map[string]interface{}) error {
	var det interface{}
	if len(details) > 0 {
		b, _ := json.Marshal(details)
		det = b
	}
	_, err := x.ExecContext(ctx, `INSERT INTO quality_nc_events (nc_id, org_id, by_user, action, from_status, to_status, note, details)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, org, by, action, from, to, note, det)
	return err
}

// DefectQty names a defect of the catalog, by id or code, with a quantity.
type DefectQty struct {
	DefectID int     `json:"defect_id"`
	Code     string  `json:"code"`
	Qty      float64 `json:"qty"`
}

// NCInput opens or changes an NC. On a change, nil leaves a field as it is.
type NCInput struct {
	Title       *string     `json:"title"`
	Description *string     `json:"description"`
	Source      string      `json:"source"`
	SourceRef   string      `json:"source_ref"`
	Severity    *string     `json:"severity"`
	OrderID     *int64      `json:"order_id"`
	OperationID *int64      `json:"operation_id"`
	LotID       *int64      `json:"lot_id"`
	LotCode     string      `json:"lot_code"`
	AssetID     *int        `json:"asset_id"`
	Article     *string     `json:"article"`
	Supplier    *string     `json:"supplier"`
	Customer    *string     `json:"customer"`
	QtyAffected *float64    `json:"qty_affected"`
	UOM         *string     `json:"uom"`
	UnitCost    *float64    `json:"unit_cost"`
	OtherCost   *float64    `json:"other_cost"`
	Containment *string     `json:"containment"`
	OwnerID     *int        `json:"owner_id"`
	DueAt       *time.Time  `json:"due_at"`
	Defects     []DefectQty `json:"defects"`
	// Custom are the NC's custom fields.
	Custom map[string]interface{} `json:"custom"`
	// Set by the platform for an automatic NC.
	characteristicID *int
	sampleID         *int64
	dedupe           string
	note             string
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// refs checks the order, operation, lot and machine an NC names are the
// organization's, and fills what they imply (the order's article and
// machine, the lot's item and supplier).
//
//nolint:gocyclo // one check per record an NC names
func (s *Store) refs(ctx context.Context, org int, in *NCInput) error {
	if in.LotID == nil && strings.TrimSpace(in.LotCode) != "" {
		var id int64
		if err := s.DB.QueryRowContext(ctx, `SELECT id FROM lots WHERE org_id = $1 AND code = $2`, org, strings.TrimSpace(in.LotCode)).Scan(&id); err != nil {
			return invalid("lot %q is not a lot of this organization", in.LotCode)
		}
		in.LotID = &id
	}
	if in.OperationID != nil {
		var order int64
		var asset sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT order_id, asset_id FROM production_order_operations WHERE id = $1 AND org_id = $2`,
			*in.OperationID, org).Scan(&order, &asset); err != nil {
			return invalid("operation %d is not an operation of this organization", *in.OperationID)
		}
		if in.OrderID == nil {
			in.OrderID = &order
		} else if *in.OrderID != order {
			return invalid("operation %d is not an operation of order %d", *in.OperationID, *in.OrderID)
		}
		if in.AssetID == nil && asset.Valid {
			a := int(asset.Int64)
			in.AssetID = &a
		}
	}
	if in.OrderID != nil {
		var item string
		var asset sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT item, asset_id FROM production_orders WHERE id = $1 AND org_id = $2`, *in.OrderID, org).
			Scan(&item, &asset); err != nil {
			return invalid("order %d is not an order of this organization", *in.OrderID)
		}
		if in.Article == nil && item != "" {
			in.Article = &item
		}
		if in.AssetID == nil && asset.Valid {
			a := int(asset.Int64)
			in.AssetID = &a
		}
	}
	if in.LotID != nil {
		var item, supplier, uom string
		var qty float64
		if err := s.DB.QueryRowContext(ctx, `SELECT item, supplier, uom, quantity FROM lots WHERE id = $1 AND org_id = $2`, *in.LotID, org).
			Scan(&item, &supplier, &uom, &qty); err != nil {
			return invalid("lot %d is not a lot of this organization", *in.LotID)
		}
		if in.Article == nil && item != "" {
			in.Article = &item
		}
		if in.Supplier == nil && supplier != "" {
			in.Supplier = &supplier
		}
		if in.UOM == nil && uom != "" {
			in.UOM = &uom
		}
	}
	if in.AssetID != nil {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assets WHERE id = $1 AND org_id = $2)`, *in.AssetID, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return invalid("machine %d is not a machine of this organization", *in.AssetID)
		}
	}
	return s.checkUser(ctx, org, in.OwnerID)
}

func checkNCText(in *NCInput, creating bool) error {
	if creating || in.Title != nil {
		if t := str(in.Title); t == "" || len(t) > 200 {
			return invalid("title: 1 to 200 characters")
		}
	}
	if len(str(in.Description)) > 5000 || len(str(in.Containment)) > 5000 {
		return invalid("description and containment: at most 5000 characters")
	}
	if len(str(in.Article)) > 120 || len(str(in.Supplier)) > 120 || len(str(in.Customer)) > 120 || len(str(in.UOM)) > 20 {
		return invalid("article, supplier and customer: at most 120 characters, uom 20")
	}
	if in.Severity != nil && !validSeverity(*in.Severity) {
		return invalid("severity: minor, major or critical")
	}
	for _, p := range []*float64{in.QtyAffected, in.UnitCost, in.OtherCost} {
		if p != nil && (*p < 0 || math.IsNaN(*p) || math.IsInf(*p, 0)) {
			return invalid("quantities and costs: zero or more")
		}
	}
	return nil
}

// CreateNC opens an NC by hand.
func (s *Store) CreateNC(ctx context.Context, org int, in *NCInput, by Actor) (*NC, error) {
	if in.Source == "" {
		in.Source = SourceOperator
	}
	manual := false
	for _, x := range ManualSources {
		manual = manual || x == in.Source
	}
	if !manual {
		return nil, invalid("source: %s", strings.Join(ManualSources, ", "))
	}
	if len(in.SourceRef) > 120 {
		return nil, invalid("source_ref: at most 120 characters")
	}
	n, _, err := s.open(ctx, org, in, by)
	return n, err
}

// open writes a new NC (or, for an automatic one whose cause has an open
// NC already, adds an occurrence to it) and answers it and whether it is new.
//
//nolint:gocyclo // the NC checked, numbered, deduplicated and written in one transaction
func (s *Store) open(ctx context.Context, org int, in *NCInput, by Actor) (*NC, bool, error) {
	if err := checkNCText(in, true); err != nil {
		return nil, false, err
	}
	if err := s.refs(ctx, org, in); err != nil {
		return nil, false, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, false, err
	}
	sev := "major"
	if in.Severity != nil {
		sev = *in.Severity
	}
	defects, err := s.resolveDefects(ctx, org, in.Defects)
	if err != nil {
		return nil, false, err
	}
	custom, err := s.Fields().Check(ctx, org, EntityNC, customfields.Write{Actor: actorOr(by.CF), Creating: true,
		Automatic: by.UserID == 0, State: StatusOpen, Input: in.Custom})
	if err != nil {
		return nil, false, err
	}
	now := s.now()
	due := in.DueAt
	if due == nil {
		if d, ok := st.DueDays[sev]; ok && d > 0 {
			t := now.Add(time.Duration(d) * 24 * time.Hour)
			due = &t
		}
	}
	uom := "pz"
	if in.UOM != nil && str(in.UOM) != "" {
		uom = str(in.UOM)
	}
	qty, unit, other := 0.0, 0.0, 0.0
	if in.QtyAffected != nil {
		qty = *in.QtyAffected
	}
	if in.UnitCost != nil {
		unit = *in.UnitCost
	}
	if in.OtherCost != nil {
		other = *in.OtherCost
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	// A lot put in quarantine opens an NC only when none is open on it.
	if in.Source == SourceLotQuarantine && in.LotID != nil {
		if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('quality_nc_lot'), $1::int)`, *in.LotID%math.MaxInt32); err != nil {
			return nil, false, err
		}
		var existing int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM quality_nc WHERE org_id = $1 AND lot_id = $2 AND status NOT IN ('closed','cancelled')
			ORDER BY id LIMIT 1`, org, *in.LotID).Scan(&existing)
		if err == nil {
			_ = tx.Rollback()
			n, gerr := s.GetNC(ctx, org, existing)
			return n, false, gerr
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
		}
	}
	number, err := nextNumber(ctx, tx, "quality_nc", "NC", org, now)
	if err != nil {
		return nil, false, err
	}
	var creator interface{}
	if by.UserID > 0 {
		creator = by.UserID
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO quality_nc (org_id, number, title, description, source, source_ref, dedupe_key, severity,
		order_id, operation_id, lot_id, asset_id, characteristic_id, sample_id, article, supplier, customer, qty_affected, uom,
		unit_cost, other_cost, containment, owner_id, due_at, created_by, created_by_id, custom, created_at, last_occurred_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$28)
		ON CONFLICT (org_id, dedupe_key) WHERE dedupe_key <> '' AND status NOT IN ('closed','cancelled') DO NOTHING RETURNING id`,
		org, number, str(in.Title), str(in.Description), in.Source, in.SourceRef, in.dedupe, sev,
		in.OrderID, in.OperationID, in.LotID, in.AssetID, in.characteristicID, in.sampleID, str(in.Article), str(in.Supplier), str(in.Customer),
		qty, uom, unit, other, str(in.Containment), in.OwnerID, nullTime(due), by.Name, creator, customfields.Encode(custom), now).Scan(&id)
	created := true
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// The cause has an open NC: one more occurrence of it.
		created = false
		if err = tx.QueryRowContext(ctx, `UPDATE quality_nc SET occurrences = occurrences + 1, last_occurred_at = $3, updated_at = NOW()
			WHERE org_id = $1 AND dedupe_key = $2 AND status NOT IN ('closed','cancelled') RETURNING id`, org, in.dedupe, now).Scan(&id); err != nil {
			return nil, false, err
		}
		det := map[string]interface{}{}
		if in.sampleID != nil {
			det["sample_id"] = *in.sampleID
		}
		if in.SourceRef != "" {
			det["source_ref"] = in.SourceRef
		}
		if err = ncEvent(ctx, tx, org, id, by.Name, "occurrence", "", "", in.note, det); err != nil {
			return nil, false, err
		}
	case err != nil:
		return nil, false, err
	default:
		if err = ncEvent(ctx, tx, org, id, by.Name, "create", "", StatusOpen, in.note, map[string]interface{}{"source": in.Source}); err != nil {
			return nil, false, err
		}
		for _, d := range defects {
			if _, err = tx.ExecContext(ctx, `INSERT INTO quality_nc_defects (nc_id, defect_id, qty) VALUES ($1,$2,$3)
				ON CONFLICT (nc_id, defect_id) DO UPDATE SET qty = quality_nc_defects.qty + EXCLUDED.qty`, id, d.DefectID, d.Qty); err != nil {
				return nil, false, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, false, err
	}
	n, err := s.GetNC(ctx, org, id)
	if err != nil {
		return nil, false, err
	}
	if created {
		s.afterOpen(ctx, org, n, &st, by)
		if s.Changed != nil {
			s.Changed(org, n, "create", "")
		}
	} else if s.Changed != nil {
		s.Changed(org, n, "occurrence", n.Status)
	}
	return n, created, nil
}

// afterOpen: the lot goes to quarantine (when the organization wants it),
// the owner is told.
func (s *Store) afterOpen(ctx context.Context, org int, n *NC, st *Settings, by Actor) {
	if n.LotID != nil && st.QuarantineOnOpen && s.Lots != nil && (n.LotStatus == "available" || n.LotStatus == "released") {
		var prev string
		l, err := s.Lots.MoveLot(ctx, org, *n.LotID, func(_ *sql.Tx, l *mes.Lot) error {
			if prev = l.Status; prev != "available" && prev != lotReleased {
				return errLotLeft
			}
			l.Status = lotHeld
			return nil
		})
		if err == nil {
			_ = ncEvent(ctx, s.DB, org, n.ID, by.Name, "lot_quarantine", "", "", "",
				map[string]interface{}{"lot_id": l.ID, "lot_code": l.Code, "from": prev, "to": lotHeld})
			n.LotStatus = lotHeld
		}
	}
	if n.OwnerID != nil && *n.OwnerID != by.UserID {
		s.notify(ctx, org, []int{*n.OwnerID}, fmt.Sprintf("%s: %s", n.Number, n.Title),
			fmt.Sprintf("Ti è stata assegnata la non conformità %s (%s), scadenza %s.", n.Number, n.Title, dueText(n.DueAt)), ncLink(n.ID))
	}
}

func dueText(t *time.Time) string {
	if t == nil {
		return "–"
	}
	return t.Format("2006-01-02")
}

func ncLink(id int64) string   { return fmt.Sprintf("/quality/nc?nc=%d", id) }
func capaLink(id int64) string { return fmt.Sprintf("/quality/capa?capa=%d", id) }

func (s *Store) resolveDefects(ctx context.Context, org int, in []DefectQty) ([]DefectQty, error) {
	if len(in) > 50 {
		return nil, invalid("defects: at most 50")
	}
	out := make([]DefectQty, 0, len(in))
	for _, d := range in {
		if d.Qty < 0 || math.IsNaN(d.Qty) {
			return nil, invalid("defects: quantities zero or more")
		}
		var id int
		var err error
		if d.DefectID > 0 {
			err = s.DB.QueryRowContext(ctx, `SELECT id FROM quality_defect_codes WHERE id = $1 AND org_id = $2`, d.DefectID, org).Scan(&id)
		} else {
			err = s.DB.QueryRowContext(ctx, `SELECT id FROM quality_defect_codes WHERE code = $1 AND org_id = $2`, strings.TrimSpace(d.Code), org).Scan(&id)
		}
		if err != nil {
			return nil, invalid("defect %q is not in this organization's catalog", firstNonEmpty(d.Code, strconv.Itoa(d.DefectID)))
		}
		out = append(out, DefectQty{DefectID: id, Qty: d.Qty})
	}
	return out, nil
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" && x != "0" {
			return x
		}
	}
	return ""
}

// UpdateNC changes an NC's terms: what it says, what it affects, its costs,
// defects and custom fields. A closed or cancelled NC is not changed.
//
//nolint:gocyclo // nil leaves each field as it is
func (s *Store) UpdateNC(ctx context.Context, org int, id int64, in *NCInput, by Actor) (*NC, error) {
	cur, err := s.GetNC(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if Final(cur.Status) {
		return nil, invalid("a %s NC cannot be changed", cur.Status)
	}
	if cur.Status == StatusApproved && (in.QtyAffected != nil || in.LotID != nil || in.LotCode != "") {
		return nil, invalid("the disposition is approved: the quantity and the lot cannot change")
	}
	if !by.Manager && (in.OwnerID != nil || in.DueAt != nil) {
		return nil, ErrForbidden
	}
	if err = checkNCText(in, false); err != nil {
		return nil, err
	}
	if err = s.refs(ctx, org, in); err != nil {
		return nil, err
	}
	custom := cur.Custom
	if in.Custom != nil {
		if custom, err = s.Fields().Check(ctx, org, EntityNC, customfields.Write{Actor: actorOr(by.CF), State: cur.Status,
			Current: cur.Custom, Input: in.Custom}); err != nil {
			return nil, err
		}
	}
	var defects []DefectQty
	if in.Defects != nil {
		if defects, err = s.resolveDefects(ctx, org, in.Defects); err != nil {
			return nil, err
		}
	}
	pick := func(p *string, cur string) string {
		if p == nil {
			return cur
		}
		return str(p)
	}
	pickF := func(p *float64, cur float64) float64 {
		if p == nil {
			return cur
		}
		return *p
	}
	sev := cur.Severity
	if in.Severity != nil {
		sev = *in.Severity
	}
	title := pick(in.Title, cur.Title)
	order, op, lot, asset, owner, due := cur.OrderID, cur.OperationID, cur.LotID, cur.AssetID, cur.OwnerID, cur.DueAt
	if in.OrderID != nil {
		order = in.OrderID
	}
	if in.OperationID != nil {
		op = in.OperationID
	}
	if in.LotID != nil {
		lot = in.LotID
	}
	if in.AssetID != nil {
		asset = in.AssetID
	}
	if in.OwnerID != nil {
		owner = in.OwnerID
	}
	if in.DueAt != nil {
		due = in.DueAt
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE quality_nc SET title=$3, description=$4, severity=$5, order_id=$6, operation_id=$7, lot_id=$8,
		asset_id=$9, article=$10, supplier=$11, customer=$12, qty_affected=$13, uom=$14, unit_cost=$15, other_cost=$16, containment=$17,
		owner_id=$18, due_at=$19, custom=$20, updated_at=NOW(),
		notified_due_at = CASE WHEN $19::timestamptz IS DISTINCT FROM due_at THEN NULL ELSE notified_due_at END,
		escalated_at = CASE WHEN $19::timestamptz IS DISTINCT FROM due_at THEN NULL ELSE escalated_at END
		WHERE id=$1 AND org_id=$2`, id, org, title, pick(in.Description, cur.Description), sev, order, op, lot, asset,
		pick(in.Article, cur.Article), pick(in.Supplier, cur.Supplier), pick(in.Customer, cur.Customer),
		pickF(in.QtyAffected, cur.QtyAffected), pick(in.UOM, cur.UOM), pickF(in.UnitCost, cur.UnitCost), pickF(in.OtherCost, cur.OtherCost),
		pick(in.Containment, cur.Containment), owner, nullTime(due), customfields.Encode(custom)); err != nil {
		return nil, err
	}
	if in.Defects != nil {
		if _, err = tx.ExecContext(ctx, `DELETE FROM quality_nc_defects WHERE nc_id = $1`, id); err != nil {
			return nil, err
		}
		for _, d := range defects {
			if _, err = tx.ExecContext(ctx, `INSERT INTO quality_nc_defects (nc_id, defect_id, qty) VALUES ($1,$2,$3)
				ON CONFLICT (nc_id, defect_id) DO UPDATE SET qty = quality_nc_defects.qty + EXCLUDED.qty`, id, d.DefectID, d.Qty); err != nil {
				return nil, err
			}
		}
	}
	if err = ncEvent(ctx, tx, org, id, by.Name, "update", "", "", "", nil); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	n, err := s.GetNC(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if owner != nil && (cur.OwnerID == nil || *cur.OwnerID != *owner) && *owner != by.UserID {
		s.notify(ctx, org, []int{*owner}, fmt.Sprintf("%s: %s", n.Number, n.Title),
			fmt.Sprintf("Ti è stata assegnata la non conformità %s (%s), scadenza %s.", n.Number, n.Title, dueText(n.DueAt)), ncLink(n.ID))
	}
	if s.Changed != nil {
		s.Changed(org, n, "update", cur.Status)
	}
	return n, nil
}

// DispositionInput proposes a disposition.
type DispositionInput struct {
	Lines []Line `json:"lines"`
	Note  string `json:"note"`
}

// ProposeDisposition records the disposition proposed for an NC: it waits
// for approval (state disposition).
func (s *Store) ProposeDisposition(ctx context.Context, org int, id int64, in *DispositionInput, by Actor) (*NC, error) {
	cur, err := s.GetNC(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if !by.Manager && (cur.OwnerID == nil || *cur.OwnerID != by.UserID) {
		return nil, ErrForbidden
	}
	to, err := NextNC(cur.Status, ActPropose, false)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if err = CheckLines(in.Lines, cur.QtyAffected, cur.UnitCost, cur.Supplier); err != nil {
		return nil, invalid("%v", err)
	}
	if len(in.Note) > 1000 {
		return nil, invalid("note: at most 1000 characters")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var proposer interface{}
	if by.UserID > 0 {
		proposer = by.UserID
	}
	if err = moveNC(ctx, tx, org, cur, to, `, proposed_by_id = $6`, proposer); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM quality_nc_dispositions WHERE nc_id = $1`, id); err != nil {
		return nil, err
	}
	for _, l := range in.Lines {
		if _, err = tx.ExecContext(ctx, `INSERT INTO quality_nc_dispositions (nc_id, org_id, decision, qty, cost, notes, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, org, l.Decision, l.Qty, l.Cost, strings.TrimSpace(l.Notes), by.Name); err != nil {
			return nil, err
		}
	}
	if err = ncEvent(ctx, tx, org, id, by.Name, ActPropose, cur.Status, to, in.Note, map[string]interface{}{"lines": Totals(in.Lines)}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	n, err := s.GetNC(ctx, org, id)
	if err == nil && s.Changed != nil {
		s.Changed(org, n, ActPropose, cur.Status)
	}
	return n, err
}

// ActInput is an action on an NC.
type ActInput struct {
	Action  string     `json:"action"`
	Note    string     `json:"note"`
	OwnerID *int       `json:"owner_id"`
	DueAt   *time.Time `json:"due_at"`
	// SignatureID is the electronic signature the approval carries (the
	// handler made it).
	SignatureID *int64 `json:"-"`
}

// Act moves an NC: assign, investigate, approve (the disposition, which
// moves the lot), reject, close (the lot released when the rework is
// done), cancel.
//
//nolint:gocyclo // one branch per action
func (s *Store) Act(ctx context.Context, org int, id int64, in *ActInput, by Actor) (*NC, error) {
	cur, err := s.GetNC(ctx, org, id)
	if err != nil {
		return nil, err
	}
	switch in.Action {
	case ActAssign, ActApprove, ActReject, ActCancel:
		if !by.Manager {
			return nil, ErrForbidden
		}
	case ActInvestigate, ActClose:
		if !by.Manager && (cur.OwnerID == nil || *cur.OwnerID != by.UserID) {
			return nil, ErrForbidden
		}
	case ActPropose:
		return nil, invalid("a disposition is proposed with PUT /api/nc/{id}/disposition")
	}
	nothing := cur.QtyAffected <= eps && cur.LotID == nil
	to, err := NextNC(cur.Status, in.Action, nothing)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if len(in.Note) > 2000 {
		return nil, invalid("note: at most 2000 characters")
	}
	if in.Action == ActCancel && strings.TrimSpace(in.Note) == "" {
		return nil, invalid("say why the NC is cancelled (note)")
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	details := map[string]interface{}{}
	switch in.Action {
	case ActAssign:
		if in.OwnerID == nil {
			return nil, invalid("owner_id: who takes the NC")
		}
		if err = s.checkUser(ctx, org, in.OwnerID); err != nil {
			return nil, err
		}
		due := cur.DueAt
		if in.DueAt != nil {
			due = in.DueAt
		}
		if err = moveNC(ctx, s.DB, org, cur, to, `, owner_id = $6, due_at = $7, notified_due_at = NULL, escalated_at = NULL`,
			*in.OwnerID, nullTime(due)); err != nil {
			return nil, err
		}
		details["owner_id"] = *in.OwnerID
	case ActApprove:
		if st.TwoPerson && cur.ProposedByID != nil && *cur.ProposedByID == by.UserID {
			return nil, &ConflictError{Msg: "two-person rule: whoever proposed the disposition cannot approve it", ID: id}
		}
		effect, aerr := s.approve(ctx, org, cur, to, in, by)
		if aerr != nil {
			return nil, aerr
		}
		if effect != nil {
			details["lot_effect"] = effect
		}
		if in.SignatureID != nil {
			details["signature_id"] = *in.SignatureID
		}
	case ActClose:
		if err = moveNC(ctx, s.DB, org, cur, to, `, closed_by = $6, closed_at = NOW()`, by.Name); err != nil {
			return nil, err
		}
		if rel := s.releaseLot(ctx, org, cur, by); rel != nil {
			details["lot_released"] = rel
		}
	default:
		if err = moveNC(ctx, s.DB, org, cur, to, ""); err != nil {
			return nil, err
		}
	}
	if err = ncEvent(ctx, s.DB, org, id, by.Name, in.Action, cur.Status, to, strings.TrimSpace(in.Note), details); err != nil {
		return nil, err
	}
	n, err := s.GetNC(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if in.Action == ActAssign && *in.OwnerID != by.UserID {
		s.notify(ctx, org, []int{*in.OwnerID}, fmt.Sprintf("%s: %s", n.Number, n.Title),
			fmt.Sprintf("Ti è stata assegnata la non conformità %s (%s), scadenza %s.", n.Number, n.Title, dueText(n.DueAt)), ncLink(n.ID))
	}
	if s.Changed != nil {
		s.Changed(org, n, in.Action, cur.Status)
	}
	return n, nil
}

// errLotLeft: the lot is not in the state to move it from (any more).
var errLotLeft = errors.New("the lot has moved")

// moveNC gives an NC its new state (and set, what goes with it: ", col = $6"
// and its args), if it still is as it was read (cur): what was decided on it
// was decided on that. In one statement: a second one in a transaction would
// wait for the lot (its foreign key) with the NC held.
func moveNC(ctx context.Context, x execer, org int, cur *NC, to, set string, args ...interface{}) error {
	res, err := x.ExecContext(ctx, `UPDATE quality_nc SET status = $5, updated_at = NOW()`+set+`
		WHERE id = $1 AND org_id = $2 AND status = $3 AND updated_at = $4`,
		append([]interface{}{cur.ID, org, cur.Status, cur.UpdatedAt, to}, args...)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &ConflictError{Msg: cur.Number + " has changed: read it again", ID: cur.ID}
	}
	return nil
}

// approve approves the NC's disposition and moves its lot by it, through the
// traceability's lot logic (the lot's quantity and state): both or neither.
func (s *Store) approve(ctx context.Context, org int, n *NC, to string, in *ActInput, by Actor) (*LotEffect, error) {
	approved := func(x execer, effect *LotEffect) error {
		var eff interface{}
		if effect != nil {
			b, _ := json.Marshal(effect)
			eff = b
		}
		return moveNC(ctx, x, org, n, to, `, approved_by = $6, approved_at = NOW(), approval_signature_id = $7, lot_effect = $8`,
			by.Name, in.SignatureID, eff)
	}
	if n.LotID == nil || s.Lots == nil {
		return nil, approved(s.DB, nil)
	}
	other, err := s.otherOpenOnLot(ctx, org, *n.LotID, n.ID)
	if err != nil {
		return nil, err
	}
	var e LotEffect
	var conflict *ConflictError
	_, err = s.Lots.MoveLot(ctx, org, *n.LotID, func(tx *sql.Tx, l *mes.Lot) error {
		e = PlanLotEffect(l.Quantity, l.Status, n.Dispositions, other)
		e.LotID, e.LotCode = l.ID, l.Code
		l.Quantity, l.Status = e.QtyAfter, e.StatusAfter
		l.Notes = appendNote(l.Notes, fmt.Sprintf("%s: %s", n.Number, effectNote(&e)))
		return approved(tx, &e)
	})
	switch {
	case errors.Is(err, mes.ErrNotFound):
		return nil, approved(s.DB, nil)
	case errors.As(err, &conflict):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("lot %s: %w", n.LotCode, err)
	}
	return &e, nil
}

func effectNote(e *LotEffect) string {
	return fmt.Sprintf("%g → %g, %s → %s", e.QtyBefore, e.QtyAfter, e.StatusBefore, e.StatusAfter)
}

func appendNote(notes, line string) string {
	out := strings.TrimSpace(notes + "\n" + line)
	if len(out) > 2000 {
		out = out[len(out)-2000:]
	}
	return out
}

func (s *Store) otherOpenOnLot(ctx context.Context, org int, lot, except int64) (bool, error) {
	var other bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM quality_nc WHERE org_id = $1 AND lot_id = $2 AND id <> $3
		AND status NOT IN ('closed','cancelled'))`, org, lot, except).Scan(&other)
	return other, err
}

// releaseLot releases, when an NC closes, the lot its disposition held for
// rework or repair, unless another open NC holds it.
func (s *Store) releaseLot(ctx context.Context, org int, n *NC, by Actor) map[string]interface{} {
	if n.LotID == nil || s.Lots == nil {
		return nil
	}
	if other, err := s.otherOpenOnLot(ctx, org, *n.LotID, n.ID); err != nil || other {
		return nil
	}
	l, err := s.Lots.MoveLot(ctx, org, *n.LotID, func(_ *sql.Tx, l *mes.Lot) error {
		if l.Status != lotHeld {
			return errLotLeft
		}
		l.Status = lotReleased
		l.Notes = appendNote(l.Notes, fmt.Sprintf("%s: %s → %s", n.Number, lotHeld, lotReleased))
		return nil
	})
	if err != nil {
		return nil
	}
	_ = by
	return map[string]interface{}{"lot_id": l.ID, "lot_code": l.Code, "status": lotReleased}
}

// ---- automatic NCs ---------------------------------------------------------

// SampleInfo is an SPC subgroup just recorded.
type SampleInfo struct {
	CharacteristicID int
	Characteristic   string
	AssetID          *int
	OrderID          *int64
	LotID            *int64
	SampleID         int64
	Violations       []int
	Rules            []string
	Values           []float64
	LSL, USL         *float64
	Unit             string
}

// OnSample opens (or adds an occurrence to) the NC of a subgroup out of
// statistical control and of one out of its specification, as the
// organization wants. Answers the NCs touched.
func (s *Store) OnSample(ctx context.Context, org int, in *SampleInfo) ([]*NC, error) {
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	var out []*NC
	sev := st.AutoSeverity
	ref := strconv.FormatInt(in.SampleID, 10)
	if len(in.Violations) > 0 && st.AutoSPC {
		title := fmt.Sprintf("SPC %s: fuori controllo statistico", in.Characteristic)
		desc := "Regole violate: " + strings.Join(in.Rules, "; ")
		char, sid := in.CharacteristicID, in.SampleID
		n, _, err := s.open(ctx, org, &NCInput{Title: &title, Description: &desc, Source: SourceSPC, SourceRef: ref, Severity: &sev,
			OrderID: in.OrderID, LotID: in.LotID, AssetID: in.AssetID, characteristicID: &char, sampleID: &sid,
			dedupe: fmt.Sprintf("spc:%d", in.CharacteristicID), note: desc}, SystemActor)
		if err != nil {
			return out, err
		}
		out = append(out, n)
	}
	if bad := OutOfSpec(in.Values, in.LSL, in.USL); bad > 0 && st.AutoSampleFailed {
		title := fmt.Sprintf("%s: campione fuori specifica", in.Characteristic)
		desc := fmt.Sprintf("%d valori su %d fuori dai limiti di specifica (LSL %s, USL %s %s).", bad, len(in.Values), limit(in.LSL), limit(in.USL), in.Unit)
		qty := float64(bad)
		char, sid := in.CharacteristicID, in.SampleID
		n, _, err := s.open(ctx, org, &NCInput{Title: &title, Description: &desc, Source: SourceSampleFailed, SourceRef: ref, Severity: &sev,
			OrderID: in.OrderID, LotID: in.LotID, AssetID: in.AssetID, QtyAffected: &qty, characteristicID: &char, sampleID: &sid,
			dedupe: fmt.Sprintf("sample:%d", in.CharacteristicID), note: desc}, SystemActor)
		if err != nil {
			return out, err
		}
		out = append(out, n)
	}
	return out, nil
}

func limit(p *float64) string {
	if p == nil {
		return "–"
	}
	return strconv.FormatFloat(*p, 'g', -1, 64)
}

// LotInfo is a lot whose state changed.
type LotInfo struct {
	ID       int64
	Code     string
	Item     string
	Supplier string
	Qty      float64
	UOM      string
	Status   string
	Previous string
}

// OnLotStatus opens the NC of a lot put in quarantine, unless one is open on
// the lot already (as the organization wants).
func (s *Store) OnLotStatus(ctx context.Context, org int, l *LotInfo) (*NC, error) {
	if l.Status != lotHeld || l.Previous == lotHeld {
		return nil, nil
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil || !st.AutoLotQuarantine {
		return nil, err
	}
	title := fmt.Sprintf("Lotto %s in quarantena", l.Code)
	desc := fmt.Sprintf("Il lotto %s (%s) è passato da %q a quarantena.", l.Code, l.Item, l.Previous)
	sev := st.AutoSeverity
	id := l.ID
	qty := l.Qty
	n, _, err := s.open(ctx, org, &NCInput{Title: &title, Description: &desc, Source: SourceLotQuarantine, SourceRef: strconv.FormatInt(l.ID, 10),
		Severity: &sev, LotID: &id, QtyAffected: &qty, dedupe: fmt.Sprintf("lot:%d", l.ID), note: desc}, SystemActor)
	return n, err
}

// DeleteNC deletes an NC opened by mistake (administrators; never one with
// an approved disposition).
func (s *Store) DeleteNC(ctx context.Context, org int, id int64) error {
	cur, err := s.GetNC(ctx, org, id)
	if err != nil {
		return err
	}
	if cur.ApprovedAt != nil {
		return invalid("an NC with an approved disposition is a record: cancel it instead")
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM quality_attachments WHERE org_id = $1 AND entity = 'nc' AND record_id = $2`, org, id)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM quality_nc WHERE id = $1 AND org_id = $2`, id, org)
	return err
}
