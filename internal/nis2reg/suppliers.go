package nis2reg

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/nis2"
)

// Relevance of a supplier for the annual update; "" is still to assess.
const (
	RelevanceICT         = "ict"
	RelevanceNonFungible = "non_fungible"
	RelevanceNone        = "none"
)

// Answers on a contract clause; a missing one is unknown.
const (
	ClauseYes = "yes"
	ClauseNo  = "no"
	ClauseNA  = "na"
)

// Outcomes of a risk review.
var reviewOutcomes = []string{"acceptable", "actions", "not_acceptable"}

// Supplier is a supplier with its contract, its access and its reviews.
type Supplier struct {
	ID              int64             `json:"id"`
	Name            string            `json:"name"`
	TaxCode         string            `json:"tax_code"`
	VATNumber       string            `json:"vat_number"`
	Country         string            `json:"country"` // ISO 3166-1, of the registered office
	CPVCodes        []string          `json:"cpv_codes"`
	Relevance       string            `json:"relevance"`
	RelevanceReason string            `json:"relevance_reason"`
	Services        string            `json:"services"`
	RemoteAccess    bool              `json:"remote_access"`
	RemoteNote      string            `json:"remote_note"`
	ContactName     string            `json:"contact_name"`
	ContactEmail    string            `json:"contact_email"`
	ContactPhone    string            `json:"contact_phone"`
	ContractRef     string            `json:"contract_ref"`
	ContractEnd     string            `json:"contract_end"`
	Clauses         map[string]string `json:"clauses"`
	OwnerID         *int              `json:"owner_id"`
	NextReviewOn    string            `json:"next_review_on"`
	Note            string            `json:"note"`
	// Ended: no longer a supplier; the record stays.
	Ended     bool      `json:"ended"`
	CreatedBy string    `json:"created_by,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`

	OwnerName   string  `json:"owner_name"`
	Assets      []Asset `json:"assets"`
	LastReview  *Review `json:"last_review"`
	ClausesDone int     `json:"clauses_done"`
	// ReviewOverdue: the next review's day passed, or a relevant supplier
	// was never reviewed.
	ReviewOverdue bool `json:"review_overdue"`
}

// Relevant says whether the supplier goes in the annual update.
func (x *Supplier) Relevant() bool {
	return x.Relevance == RelevanceICT || x.Relevance == RelevanceNonFungible
}

// Asset is an OT asset the supplier provides or maintains.
type Asset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Review is a risk review of a supplier.
type Review struct {
	ID         int64     `json:"id"`
	ReviewedOn string    `json:"reviewed_on"`
	Outcome    string    `json:"outcome"`
	Note       string    `json:"note"`
	ReviewedBy string    `json:"reviewed_by"`
	CreatedAt  time.Time `json:"created_at"`
}

const supplierCols = `s.id, s.name, s.tax_code, s.vat_number, s.country, s.cpv_codes, s.relevance, s.relevance_reason, s.services, s.remote_access,
	s.remote_note, s.contact_name, s.contact_email, s.contact_phone, s.contract_ref, `

// Suppliers lists the suppliers.
func (s *Store) Suppliers(ctx context.Context, org int, a *Actor) ([]Supplier, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	return s.suppliers(ctx, org, 0)
}

// Supplier is one supplier.
func (s *Store) Supplier(ctx context.Context, org int, id int64, a *Actor) (*Supplier, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	list, err := s.suppliers(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nis2.ErrNotFound
	}
	return &list[0], nil
}

func (s *Store) suppliers(ctx context.Context, org int, id int64) ([]Supplier, error) {
	//nolint:gosec // G202: fixed column names, no text from outside
	rows, err := s.DB.QueryContext(ctx, `SELECT `+supplierCols+day("s.contract_end")+`, s.clauses, s.owner_user_id, `+day("s.next_review_on")+`, s.note, s.ended,
		s.created_by, s.updated_by, s.updated_at, COALESCE(NULLIF(u.full_name, ''), u.username, ''), r.id, `+day("r.reviewed_on")+`,
		COALESCE(r.outcome, ''), COALESCE(r.note, ''), COALESCE(r.reviewed_by, ''), r.created_at
		FROM nis2_suppliers s LEFT JOIN users u ON u.id = s.owner_user_id
		LEFT JOIN LATERAL (SELECT * FROM nis2_supplier_reviews x WHERE x.supplier_id = s.id ORDER BY x.reviewed_on DESC, x.id DESC LIMIT 1) r ON TRUE
		WHERE s.org_id = $1 AND ($2 = 0 OR s.id = $2) ORDER BY lower(s.name), s.id`, org, id)
	if err != nil {
		return nil, err
	}
	today := s.Today(ctx, org)
	clauses := MustCatalog().Clauses
	out := []Supplier{}
	for rows.Next() {
		x := Supplier{Assets: []Asset{}, Clauses: map[string]string{}}
		var cpv pq.StringArray
		var raw []byte
		var rid sql.NullInt64
		var rat sql.NullTime
		var rv Review
		if err := rows.Scan(&x.ID, &x.Name, &x.TaxCode, &x.VATNumber, &x.Country, &cpv, &x.Relevance, &x.RelevanceReason, &x.Services, &x.RemoteAccess,
			&x.RemoteNote, &x.ContactName, &x.ContactEmail, &x.ContactPhone, &x.ContractRef, &x.ContractEnd, &raw, &x.OwnerID, &x.NextReviewOn, &x.Note,
			&x.Ended, &x.CreatedBy, &x.UpdatedBy, &x.UpdatedAt, &x.OwnerName, &rid, &rv.ReviewedOn, &rv.Outcome, &rv.Note, &rv.ReviewedBy, &rat); err != nil {
			_ = rows.Close()
			return nil, err
		}
		x.CPVCodes = append([]string{}, cpv...)
		_ = json.Unmarshal(raw, &x.Clauses)
		for _, cl := range clauses {
			if v := x.Clauses[cl.Key]; v == ClauseYes || v == ClauseNA {
				x.ClausesDone++
			}
		}
		if rid.Valid {
			rv.ID, rv.CreatedAt = rid.Int64, rat.Time
			r := rv
			x.LastReview = &r
		}
		x.ReviewOverdue = !x.Ended && (x.NextReviewOn != "" && x.NextReviewOn < today || x.Relevant() && x.LastReview == nil && x.NextReviewOn == "")
		out = append(out, x)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return out, s.loadAssets(ctx, org, out)
}

// loadAssets reads the linked OT assets' names from the inventory.
func (s *Store) loadAssets(ctx context.Context, org int, list []Supplier) error {
	if len(list) == 0 || !s.hasAssets(ctx, org) {
		return nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT l.supplier_id, a.id, a.name FROM nis2_supplier_assets l JOIN ot_assets a ON a.id = l.asset_id AND a.org_id = l.org_id
		WHERE l.org_id = $1 ORDER BY a.name`, org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	by := map[int64][]Asset{}
	for rows.Next() {
		var sid int64
		var a Asset
		if err := rows.Scan(&sid, &a.ID, &a.Name); err != nil {
			return err
		}
		by[sid] = append(by[sid], a)
	}
	for i := range list {
		if as := by[list[i].ID]; as != nil {
			list[i].Assets = as
		}
	}
	return rows.Err()
}

// hasAssets: the inventory's module is on for the organization.
func (s *Store) hasAssets(ctx context.Context, org int) bool {
	if !modules.Enabled(ctx, s.DB, org, modules.OTAssets) {
		return false
	}
	var ok bool
	return s.DB.QueryRowContext(ctx, `SELECT to_regclass('ot_assets') IS NOT NULL`).Scan(&ok) == nil && ok
}

// AssetChoices are the inventory's assets a supplier can be linked to, empty
// when that module is off.
func (s *Store) AssetChoices(ctx context.Context, org int, a *Actor) ([]Asset, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	out := []Asset{}
	if !s.hasAssets(ctx, org) {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name FROM ot_assets WHERE org_id = $1 ORDER BY name LIMIT 5000`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var x Asset
		if err := rows.Scan(&x.ID, &x.Name); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SupplierInput writes a supplier.
type SupplierInput struct {
	Name            string            `json:"name"`
	TaxCode         string            `json:"tax_code"`
	VATNumber       string            `json:"vat_number"`
	Country         string            `json:"country"`
	CPVCodes        []string          `json:"cpv_codes"`
	Relevance       string            `json:"relevance"`
	RelevanceReason string            `json:"relevance_reason"`
	Services        string            `json:"services"`
	RemoteAccess    bool              `json:"remote_access"`
	RemoteNote      string            `json:"remote_note"`
	ContactName     string            `json:"contact_name"`
	ContactEmail    string            `json:"contact_email"`
	ContactPhone    string            `json:"contact_phone"`
	ContractRef     string            `json:"contract_ref"`
	ContractEnd     string            `json:"contract_end"`
	Clauses         map[string]string `json:"clauses"`
	OwnerID         *int              `json:"owner_id"`
	NextReviewOn    string            `json:"next_review_on"`
	Note            string            `json:"note"`
	Ended           bool              `json:"ended"`
	// AssetIDs: nil leaves the links as they are.
	AssetIDs *[]int64 `json:"asset_ids"`
}

var (
	cpvPattern     = regexp.MustCompile(`^[0-9]{8}(-[0-9])?$`)
	countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)
	taxPattern     = regexp.MustCompile(`^[A-Z0-9][A-Z0-9 ./-]{1,29}$`)
)

//nolint:gocyclo // one check per field
func (in *SupplierInput) check() error {
	for _, f := range []struct {
		p    *string
		max  int
		name string
	}{{&in.Name, 200, "name"}, {&in.TaxCode, 30, "tax_code"}, {&in.VATNumber, 30, "vat_number"}, {&in.Country, 2, "country"},
		{&in.RelevanceReason, 1000, "relevance_reason"}, {&in.Services, 2000, "services"}, {&in.RemoteNote, 1000, "remote_note"},
		{&in.ContactName, 200, "contact_name"}, {&in.ContactEmail, 200, "contact_email"}, {&in.ContactPhone, 60, "contact_phone"},
		{&in.ContractRef, 200, "contract_ref"}, {&in.Note, 4000, "note"}} {
		if err := text(f.p, f.max, f.name); err != nil {
			return err
		}
	}
	if in.Name == "" {
		return invalid("name: required")
	}
	in.TaxCode, in.VATNumber, in.Country = strings.ToUpper(in.TaxCode), strings.ToUpper(in.VATNumber), strings.ToUpper(in.Country)
	if in.TaxCode != "" && !taxPattern.MatchString(in.TaxCode) {
		return invalid("tax_code: letters and digits")
	}
	if in.VATNumber != "" && !taxPattern.MatchString(in.VATNumber) {
		return invalid("vat_number: letters and digits")
	}
	if in.Country != "" && !countryPattern.MatchString(in.Country) {
		return invalid("country: the two-letter code (IT, DE…)")
	}
	seen := map[string]bool{}
	codes := []string{}
	for _, c := range in.CPVCodes {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		if !cpvPattern.MatchString(c) {
			return invalid("cpv_codes: %q is not a CPV code (eight digits, with or without the check digit: 72000000-5)", c)
		}
		seen[c] = true
		codes = append(codes, c)
	}
	if len(codes) > 50 {
		return invalid("cpv_codes: at most 50")
	}
	in.CPVCodes = codes
	if !oneOf(in.Relevance, "", RelevanceICT, RelevanceNonFungible, RelevanceNone) {
		return invalid("relevance: ict, non_fungible, none, or empty (still to assess)")
	}
	known := itemKeys(MustCatalog().Clauses)
	for k, v := range in.Clauses {
		if !oneOf(k, known...) || !oneOf(v, "", ClauseYes, ClauseNo, ClauseNA) {
			return invalid("clauses: %s, each yes, no or na", strings.Join(known, ", "))
		}
		if v == "" {
			delete(in.Clauses, k)
		}
	}
	if in.Clauses == nil {
		in.Clauses = map[string]string{}
	}
	if err := optDay(&in.ContractEnd, "contract_end"); err != nil {
		return err
	}
	return optDay(&in.NextReviewOn, "next_review_on")
}

// explained asks for the reasons a person can give and a list to import may
// not have.
func (in *SupplierInput) explained() error {
	if (in.Relevance == RelevanceNonFungible || in.Relevance == RelevanceNone) && in.RelevanceReason == "" {
		return invalid("relevance_reason: say why the supply is %s", map[string]string{RelevanceNonFungible: "non-fungible", RelevanceNone: "not relevant"}[in.Relevance])
	}
	if in.RemoteAccess && in.RemoteNote == "" {
		return invalid("remote_note: say what the supplier reaches and how (VPN, account, hours)")
	}
	return nil
}

// SaveSupplier adds (id 0) or changes a supplier (managers).
func (s *Store) SaveSupplier(ctx context.Context, org int, id int64, in *SupplierInput, a *Actor) (*Supplier, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	if err := in.explained(); err != nil {
		return nil, err
	}
	if err := s.checkOwner(ctx, org, in.OwnerID); err != nil {
		return nil, err
	}
	// With the inventory off nobody sees the links: they stay as they are.
	if in.AssetIDs != nil && !s.hasAssets(ctx, org) {
		if len(*in.AssetIDs) > 0 {
			return nil, invalid("asset_ids: the OT asset inventory is off for this organization")
		}
		in.AssetIDs = nil
	}
	if in.AssetIDs != nil && len(*in.AssetIDs) > 0 {
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT count(DISTINCT id) FROM ot_assets WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(*in.AssetIDs)).Scan(&n); err != nil {
			return nil, err
		}
		if n != distinct(*in.AssetIDs) {
			return nil, invalid("asset_ids: every asset must be in this organization's inventory")
		}
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if id, err = writeSupplier(ctx, tx, org, id, in, a); err != nil || in.AssetIDs == nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM nis2_supplier_assets WHERE org_id = $1 AND supplier_id = $2`, org, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO nis2_supplier_assets (supplier_id, asset_id, org_id) SELECT DISTINCT $2::bigint, x, $1::int FROM unnest($3::bigint[]) x`,
			org, id, pq.Array(*in.AssetIDs))
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Supplier(ctx, org, id, a)
}

func distinct(ids []int64) int {
	set := map[int64]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return len(set)
}

func writeSupplier(ctx context.Context, q querier, org int, id int64, in *SupplierInput, a *Actor) (int64, error) {
	clauses, _ := json.Marshal(in.Clauses)
	args := []interface{}{org, in.Name, in.TaxCode, in.VATNumber, in.Country, pq.StringArray(in.CPVCodes), in.Relevance, in.RelevanceReason, in.Services,
		in.RemoteAccess, in.RemoteNote, in.ContactName, in.ContactEmail, in.ContactPhone, in.ContractRef, null(in.ContractEnd), clauses, ownerArg(in.OwnerID),
		null(in.NextReviewOn), in.Note, in.Ended, a.Username}
	if id == 0 {
		err := q.QueryRowContext(ctx, `INSERT INTO nis2_suppliers (org_id, name, tax_code, vat_number, country, cpv_codes, relevance, relevance_reason, services,
			remote_access, remote_note, contact_name, contact_email, contact_phone, contract_ref, contract_end, clauses, owner_user_id, next_review_on, note,
			ended, created_by, updated_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$22) RETURNING id`, args...).Scan(&id)
		return id, err
	}
	return id, found(q.ExecContext(ctx, `UPDATE nis2_suppliers SET name = $2, tax_code = $3, vat_number = $4, country = $5, cpv_codes = $6, relevance = $7,
		relevance_reason = $8, services = $9, remote_access = $10, remote_note = $11, contact_name = $12, contact_email = $13, contact_phone = $14,
		contract_ref = $15, contract_end = $16, clauses = $17, owner_user_id = $18, next_review_on = $19, note = $20, ended = $21, updated_by = $22,
		updated_at = NOW() WHERE org_id = $1 AND id = $23`, append(args, id)...))
}

// DeleteSupplier removes a supplier entered by mistake (managers): one with
// a review is ended instead.
func (s *Store) DeleteSupplier(ctx context.Context, org int, id int64, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	x, err := s.Supplier(ctx, org, id, a)
	if err != nil {
		return err
	}
	if x.LastReview != nil {
		return state("this supplier has risk reviews: mark it as ended, its history stays")
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_suppliers WHERE org_id = $1 AND id = $2`, org, id))
}

// Reviews lists a supplier's risk reviews, newest first.
func (s *Store) Reviews(ctx context.Context, org int, id int64, a *Actor) ([]Review, error) {
	if _, err := s.Supplier(ctx, org, id, a); err != nil {
		return nil, err
	}
	//nolint:gosec // G202: fixed column names, no text from outside
	rows, err := s.DB.QueryContext(ctx, `SELECT id, `+day("reviewed_on")+`, outcome, note, reviewed_by, created_at FROM nis2_supplier_reviews
		WHERE org_id = $1 AND supplier_id = $2 ORDER BY reviewed_on DESC, id DESC`, org, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Review{}
	for rows.Next() {
		var r Review
		if err := rows.Scan(&r.ID, &r.ReviewedOn, &r.Outcome, &r.Note, &r.ReviewedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReviewInput is a risk review.
type ReviewInput struct {
	ReviewedOn string `json:"reviewed_on"`
	Outcome    string `json:"outcome"`
	Note       string `json:"note"`
	ReviewedBy string `json:"reviewed_by"`
	// NextReviewOn sets the supplier's next review; empty sets none.
	NextReviewOn string `json:"next_review_on"`
}

// AddReview records a risk review of a supplier (managers). Reviews are not
// changed afterwards: a wrong one is corrected by the next.
func (s *Store) AddReview(ctx context.Context, org int, id int64, in *ReviewInput, a *Actor) (*Supplier, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	if _, err := s.Supplier(ctx, org, id, a); err != nil {
		return nil, err
	}
	today := s.Today(ctx, org)
	if err := optDay(&in.ReviewedOn, "reviewed_on"); err != nil {
		return nil, err
	}
	if in.ReviewedOn == "" {
		in.ReviewedOn = today
	}
	if in.ReviewedOn > today {
		return nil, invalid("reviewed_on: not in the future")
	}
	if !oneOf(in.Outcome, reviewOutcomes...) {
		return nil, invalid("outcome: %s", strings.Join(reviewOutcomes, ", "))
	}
	if err := text(&in.Note, 4000, "note"); err != nil {
		return nil, err
	}
	if in.Outcome != "acceptable" && in.Note == "" {
		return nil, invalid("note: say what must be done, or why the risk is not acceptable")
	}
	if err := text(&in.ReviewedBy, 200, "reviewed_by"); err != nil {
		return nil, err
	}
	if in.ReviewedBy == "" {
		in.ReviewedBy = a.Name
	}
	if err := optDay(&in.NextReviewOn, "next_review_on"); err != nil {
		return nil, err
	}
	if in.NextReviewOn != "" && in.NextReviewOn <= in.ReviewedOn {
		return nil, invalid("next_review_on: after the review")
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO nis2_supplier_reviews (org_id, supplier_id, reviewed_on, outcome, note, reviewed_by)
			VALUES ($1, $2, $3, $4, $5, $6)`, org, id, in.ReviewedOn, in.Outcome, in.Note, in.ReviewedBy); err != nil {
			return err
		}
		// An old review entered later does not move the next one.
		return found(tx.ExecContext(ctx, `UPDATE nis2_suppliers s SET next_review_on = CASE WHEN EXISTS (SELECT 1 FROM nis2_supplier_reviews r
			WHERE r.supplier_id = s.id AND r.reviewed_on > $5) THEN s.next_review_on ELSE $3 END, updated_by = $4, updated_at = NOW()
			WHERE s.org_id = $1 AND s.id = $2`, org, id, null(in.NextReviewOn), a.Username, in.ReviewedOn))
	})
	if err != nil {
		return nil, err
	}
	return s.Supplier(ctx, org, id, a)
}
