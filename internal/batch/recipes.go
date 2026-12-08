package batch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
)

// Recipe is a master recipe: a code and a product, with its versions.
type Recipe struct {
	ID          int       `json:"id"`
	OrgID       int       `json:"org_id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Product     string    `json:"product"`
	Description string    `json:"description"`
	CreatedBy   string    `json:"created_by,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// Approved is the version batches run; Latest the newest one.
	Approved *VersionInfo  `json:"approved,omitempty"`
	Latest   *VersionInfo  `json:"latest,omitempty"`
	Versions []VersionInfo `json:"versions,omitempty"`
}

// VersionInfo is a version in a list.
type VersionInfo struct {
	ID         int64      `json:"id"`
	Version    int        `json:"version"`
	Status     string     `json:"status"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	ApprovedBy string     `json:"approved_by,omitempty"`
}

// Version is a version of a master recipe: its procedure and batch size,
// where it is in the workflow and who moved it there.
type Version struct {
	ID          int64      `json:"id"`
	OrgID       int        `json:"org_id"`
	RecipeID    int        `json:"recipe_id"`
	RecipeCode  string     `json:"recipe_code"`
	RecipeName  string     `json:"recipe_name"`
	Product     string     `json:"product"`
	Version     int        `json:"version"`
	Status      string     `json:"status"`
	Procedure   Procedure  `json:"procedure"`
	BatchSize   float64    `json:"batch_size"`
	UOM         string     `json:"uom"`
	Notes       string     `json:"notes"`
	ContentHash string     `json:"content_hash"`
	CreatedBy   string     `json:"created_by"`
	AuthorID    *int       `json:"author_id,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	SubmittedBy string     `json:"submitted_by,omitempty"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	ApprovedBy  string     `json:"approved_by,omitempty"`
	ApprovedAt  *time.Time `json:"approved_at,omitempty"`
	SignatureID *int64     `json:"signature_id,omitempty"`
	ObsoletedAt *time.Time `json:"obsoleted_at,omitempty"`
	// Batches is how many batches ran (or will run) this version.
	Batches int `json:"batches"`
	// Problems are what keeps a draft from being submitted (empty: none).
	Problems []string `json:"problems"`
}

// VersionContent is a version as signed and hashed: what a batch of it
// would execute.
type VersionContent struct {
	RecipeID  int       `json:"recipe_id"`
	Code      string    `json:"code"`
	Version   int       `json:"version"`
	Product   string    `json:"product"`
	BatchSize float64   `json:"batch_size"`
	UOM       string    `json:"uom"`
	Procedure Procedure `json:"procedure"`
}

// Content is the version's signed content.
func (v *Version) Content() *VersionContent {
	return &VersionContent{RecipeID: v.RecipeID, Code: v.RecipeCode, Version: v.Version, Product: v.Product,
		BatchSize: v.BatchSize, UOM: v.UOM, Procedure: v.Procedure}
}

// RecipeInput creates a recipe (with its first version) or changes its
// header.
type RecipeInput struct {
	Code        string     `json:"code"`
	Name        string     `json:"name"`
	Product     string     `json:"product"`
	Description string     `json:"description"`
	Procedure   *Procedure `json:"procedure,omitempty"`
	BatchSize   float64    `json:"batch_size,omitempty"`
	UOM         string     `json:"uom,omitempty"`
	Notes       string     `json:"notes,omitempty"`
}

// VersionInput changes a draft.
type VersionInput struct {
	Procedure *Procedure `json:"procedure,omitempty"`
	BatchSize *float64   `json:"batch_size,omitempty"`
	UOM       *string    `json:"uom,omitempty"`
	Notes     *string    `json:"notes,omitempty"`
}

func emptyProcedure() Procedure {
	return Procedure{Formula: []FormulaParam{}, Materials: []Material{}, UnitProcedures: []UnitProcedure{}}
}

func normalize(p *Procedure) {
	if p.Formula == nil {
		p.Formula = []FormulaParam{}
	}
	if p.Materials == nil {
		p.Materials = []Material{}
	}
	if p.UnitProcedures == nil {
		p.UnitProcedures = []UnitProcedure{}
	}
	for i := range p.Formula {
		if p.Formula[i].Type == "" {
			p.Formula[i].Type = "number"
		}
	}
}

// ListRecipes lists the organization's recipes with their approved and
// latest versions.
func (s *Store) ListRecipes(ctx context.Context, org int, q string) ([]Recipe, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.org_id, r.code, r.name, r.product, r.description, r.created_by, r.created_at, r.updated_at,
			a.id, a.version, a.status, a.updated_at, a.approved_at, a.approved_by,
			l.id, l.version, l.status, l.updated_at, l.approved_at, l.approved_by
		FROM batch_recipes r
		LEFT JOIN batch_recipe_versions a ON a.recipe_id = r.id AND a.status = 'approved'
		LEFT JOIN LATERAL (SELECT * FROM batch_recipe_versions v WHERE v.recipe_id = r.id ORDER BY v.version DESC LIMIT 1) l ON true
		WHERE r.org_id = $1 AND ($2 = '' OR r.code ILIKE '%' || $2 || '%' OR r.name ILIKE '%' || $2 || '%' OR r.product ILIKE '%' || $2 || '%')
		ORDER BY r.code`, org, strings.TrimSpace(q))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Recipe{}
	for rows.Next() {
		var r Recipe
		var aID, lID sql.NullInt64
		var aV, lV sql.NullInt32
		var aS, lS, aBy, lBy sql.NullString
		var aU, lU, aAt, lAt sql.NullTime
		if err := rows.Scan(&r.ID, &r.OrgID, &r.Code, &r.Name, &r.Product, &r.Description, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt,
			&aID, &aV, &aS, &aU, &aAt, &aBy, &lID, &lV, &lS, &lU, &lAt, &lBy); err != nil {
			return nil, err
		}
		r.Approved = versionInfo(aID, aV, aS, aU, aAt, aBy)
		r.Latest = versionInfo(lID, lV, lS, lU, lAt, lBy)
		out = append(out, r)
	}
	return out, rows.Err()
}

func versionInfo(id sql.NullInt64, v sql.NullInt32, st sql.NullString, up, at sql.NullTime, by sql.NullString) *VersionInfo {
	if !id.Valid {
		return nil
	}
	vi := &VersionInfo{ID: id.Int64, Version: int(v.Int32), Status: st.String, UpdatedAt: up.Time, ApprovedBy: by.String}
	if at.Valid {
		t := at.Time
		vi.ApprovedAt = &t
	}
	return vi
}

// GetRecipe returns a recipe with every version.
func (s *Store) GetRecipe(ctx context.Context, org, id int) (*Recipe, error) {
	var r Recipe
	err := s.DB.QueryRowContext(ctx, `SELECT id, org_id, code, name, product, description, created_by, created_at, updated_at
		FROM batch_recipes WHERE id = $1 AND org_id = $2`, id, org).
		Scan(&r.ID, &r.OrgID, &r.Code, &r.Name, &r.Product, &r.Description, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, version, status, updated_at, approved_at, approved_by
		FROM batch_recipe_versions WHERE recipe_id = $1 ORDER BY version DESC`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	r.Versions = []VersionInfo{}
	for rows.Next() {
		var v VersionInfo
		var at sql.NullTime
		if err := rows.Scan(&v.ID, &v.Version, &v.Status, &v.UpdatedAt, &at, &v.ApprovedBy); err != nil {
			return nil, err
		}
		if at.Valid {
			t := at.Time
			v.ApprovedAt = &t
		}
		r.Versions = append(r.Versions, v)
		if v.Status == VersionApproved {
			x := v
			r.Approved = &x
		}
	}
	if len(r.Versions) > 0 {
		x := r.Versions[0]
		r.Latest = &x
	}
	return &r, rows.Err()
}

func checkHeader(in *RecipeInput, creating bool) error {
	var err error
	if in.Code, err = trimmed(in.Code, 80, "code"); err != nil {
		return err
	}
	if creating && in.Code == "" {
		return invalid("code is required")
	}
	if in.Name, err = trimmed(in.Name, 120, "name"); err != nil {
		return err
	}
	if in.Name == "" {
		return invalid("name is required")
	}
	if in.Product, err = trimmed(in.Product, 80, "product"); err != nil {
		return err
	}
	if in.Description, err = trimmed(in.Description, maxText, "description"); err != nil {
		return err
	}
	return nil
}

func checkSize(size float64, uom string) error {
	if size <= 0 || math.IsNaN(size) || math.IsInf(size, 0) {
		return invalid("batch size: more than zero")
	}
	if len(uom) > 20 {
		return invalid("unit of measure: at most 20 characters")
	}
	return nil
}

// CreateRecipe creates a recipe and its first version, a draft.
func (s *Store) CreateRecipe(ctx context.Context, org int, in *RecipeInput, by Actor) (*Recipe, *Version, error) {
	if err := checkHeader(in, true); err != nil {
		return nil, nil, err
	}
	proc := emptyProcedure()
	if in.Procedure != nil {
		proc = *in.Procedure
	}
	normalize(&proc)
	if in.BatchSize == 0 {
		in.BatchSize = 1
	}
	if strings.TrimSpace(in.UOM) == "" {
		in.UOM = "kg"
	}
	if err := checkSize(in.BatchSize, in.UOM); err != nil {
		return nil, nil, err
	}
	notes, err := trimmed(in.Notes, maxText, "notes")
	if err != nil {
		return nil, nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int
	if err = tx.QueryRowContext(ctx, `INSERT INTO batch_recipes (org_id, code, name, product, description, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, org, in.Code, in.Name, in.Product, in.Description, by.Name).Scan(&id); err != nil {
		if pqUnique(err) {
			return nil, nil, invalidCode("duplicate_code", "a recipe with code %q exists", in.Code)
		}
		return nil, nil, err
	}
	raw, _ := json.Marshal(proc)
	var vid int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO batch_recipe_versions (org_id, recipe_id, version, procedure, batch_size, uom, notes, created_by, author_id)
		VALUES ($1, $2, 1, $3, $4, $5, $6, $7, $8) RETURNING id`, org, id, raw, in.BatchSize, strings.TrimSpace(in.UOM), notes, by.Name, by.id()).Scan(&vid); err != nil {
		return nil, nil, err
	}
	if err = history(ctx, tx, org, vid, "create", "", VersionDraft, "", "", nil, by); err != nil {
		return nil, nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	if err = s.rehash(ctx, org, vid); err != nil {
		return nil, nil, err
	}
	r, err := s.GetRecipe(ctx, org, id)
	if err != nil {
		return nil, nil, err
	}
	v, err := s.GetVersion(ctx, org, id, 1)
	return r, v, err
}

// UpdateRecipe changes a recipe's name, product and description (its code
// stays: batches carry it).
func (s *Store) UpdateRecipe(ctx context.Context, org, id int, in *RecipeInput) (*Recipe, error) {
	if err := checkHeader(in, false); err != nil {
		return nil, err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE batch_recipes SET name = $3, product = $4, description = $5, updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, id, org, in.Name, in.Product, in.Description)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetRecipe(ctx, org, id)
}

// DeleteRecipe removes a recipe that never had a version approved nor ran a
// batch: what was approved stays, for the batches and the audit.
func (s *Store) DeleteRecipe(ctx context.Context, org, id int) error {
	var approved, batches int
	if err := s.DB.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM batch_recipe_versions WHERE recipe_id = $1 AND status IN ('approved','obsolete')),
			(SELECT count(*) FROM batches WHERE recipe_id = $1)`, id).Scan(&approved, &batches); err != nil {
		return err
	}
	if approved > 0 || batches > 0 {
		return conflict("recipe_in_use", "the recipe has approved versions or batches: make its versions obsolete instead")
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM batch_recipes WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const versionCols = `v.id, v.org_id, v.recipe_id, r.code, r.name, r.product, v.version, v.status, v.procedure, v.batch_size, v.uom, v.notes,
	v.content_hash, v.created_by, v.author_id, v.created_at, v.updated_at, v.submitted_by, v.submitted_at, v.approved_by, v.approved_at,
	v.signature_id, v.obsoleted_at, (SELECT count(*) FROM batches b WHERE b.version_id = v.id)`

func scanVersion(sc interface{ Scan(...interface{}) error }) (*Version, error) {
	var v Version
	var raw []byte
	var author sql.NullInt64
	var sub, app, obs sql.NullTime
	var sig sql.NullInt64
	if err := sc.Scan(&v.ID, &v.OrgID, &v.RecipeID, &v.RecipeCode, &v.RecipeName, &v.Product, &v.Version, &v.Status, &raw, &v.BatchSize,
		&v.UOM, &v.Notes, &v.ContentHash, &v.CreatedBy, &author, &v.CreatedAt, &v.UpdatedAt, &v.SubmittedBy, &sub, &v.ApprovedBy, &app,
		&sig, &obs, &v.Batches); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &v.Procedure); err != nil {
		return nil, err
	}
	normalize(&v.Procedure)
	if author.Valid {
		a := int(author.Int64)
		v.AuthorID = &a
	}
	if sig.Valid {
		x := sig.Int64
		v.SignatureID = &x
	}
	for _, p := range []struct {
		src sql.NullTime
		dst **time.Time
	}{{sub, &v.SubmittedAt}, {app, &v.ApprovedAt}, {obs, &v.ObsoletedAt}} {
		if p.src.Valid {
			t := p.src.Time
			*p.dst = &t
		}
	}
	v.Problems = []string{}
	return &v, nil
}

// GetVersion returns a version of a recipe by its number, with what keeps
// it from being submitted.
func (s *Store) GetVersion(ctx context.Context, org, recipe, version int) (*Version, error) {
	v, err := scanVersion(s.DB.QueryRowContext(ctx, `SELECT `+versionCols+` FROM batch_recipe_versions v
		JOIN batch_recipes r ON r.id = v.recipe_id WHERE v.recipe_id = $1 AND v.version = $2 AND v.org_id = $3`, recipe, version, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.problems(ctx, org, v)
	return v, nil
}

// VersionByID returns a version by its id.
func (s *Store) VersionByID(ctx context.Context, org int, id int64) (*Version, error) {
	v, err := scanVersion(s.DB.QueryRowContext(ctx, `SELECT `+versionCols+` FROM batch_recipe_versions v
		JOIN batch_recipes r ON r.id = v.recipe_id WHERE v.id = $1 AND v.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return v, err
}

func (s *Store) problems(ctx context.Context, org int, v *Version) {
	classes, err := s.classInfo(ctx, org)
	if err != nil {
		return
	}
	if verr := v.Procedure.Validate(classes); verr != nil {
		var ve *ValidationError
		if errors.As(verr, &ve) {
			v.Problems = ve.Problems
		}
	}
}

// Validate checks a procedure against the organization's classes.
func (s *Store) Validate(ctx context.Context, org int, p *Procedure) []string {
	normalize(p)
	classes, err := s.classInfo(ctx, org)
	if err != nil {
		return []string{"the equipment classes could not be read"}
	}
	var ve *ValidationError
	if err := p.Validate(classes); errors.As(err, &ve) {
		return ve.Problems
	}
	return []string{}
}

// rehash stores the hash of a version's content.
func (s *Store) rehash(ctx context.Context, org int, id int64) error {
	v, err := s.VersionByID(ctx, org, id)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE batch_recipe_versions SET content_hash = $2 WHERE id = $1`, id, esign.RecordHash(v.Content()))
	return err
}

// UpdateVersion changes a draft.
func (s *Store) UpdateVersion(ctx context.Context, org, recipe, version int, in *VersionInput, by Actor) (*Version, error) {
	v, err := s.GetVersion(ctx, org, recipe, version)
	if err != nil {
		return nil, err
	}
	if v.Status != VersionDraft {
		return nil, conflict("version_locked", "version %d is %s: only a draft can be changed (make a new version)", v.Version, v.Status)
	}
	if in.Procedure != nil {
		v.Procedure = *in.Procedure
		normalize(&v.Procedure)
	}
	if in.BatchSize != nil {
		v.BatchSize = *in.BatchSize
	}
	if in.UOM != nil {
		v.UOM = strings.TrimSpace(*in.UOM)
	}
	if in.Notes != nil {
		if v.Notes, err = trimmed(*in.Notes, maxText, "notes"); err != nil {
			return nil, err
		}
	}
	if err = checkSize(v.BatchSize, v.UOM); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(v.Procedure)
	if len(raw) > 2<<20 {
		return nil, invalid("the procedure is larger than 2 MB")
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE batch_recipe_versions SET procedure = $2, batch_size = $3, uom = $4, notes = $5,
		author_id = $6, content_hash = $7, updated_at = NOW() WHERE id = $1 AND status = 'draft'`,
		v.ID, raw, v.BatchSize, v.UOM, v.Notes, by.id(), esign.RecordHash(v.Content()))
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, conflict("version_locked", "version %d is no longer a draft", v.Version)
	}
	return s.GetVersion(ctx, org, recipe, version)
}

// NewVersion makes a new draft from a version (the latest when from is 0).
// A recipe has at most one version in the making (draft or review).
func (s *Store) NewVersion(ctx context.Context, org, recipe, from int, by Actor) (*Version, error) {
	if _, err := s.GetRecipe(ctx, org, recipe); err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT id FROM batch_recipes WHERE id = $1 FOR UPDATE`, recipe); err != nil {
		return nil, err
	}
	var open int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM batch_recipe_versions WHERE recipe_id = $1 AND status IN ('draft','review')`,
		recipe).Scan(&open); err != nil {
		return nil, err
	}
	if open > 0 {
		return nil, conflict("version_open", "the recipe already has a version in draft or review: finish it first")
	}
	var next int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(max(version), 0) + 1 FROM batch_recipe_versions WHERE recipe_id = $1`, recipe).Scan(&next); err != nil {
		return nil, err
	}
	if from <= 0 {
		from = next - 1
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO batch_recipe_versions (org_id, recipe_id, version, procedure, batch_size, uom, notes, created_by, author_id)
		SELECT org_id, recipe_id, $3, procedure, batch_size, uom, '', $4, $5 FROM batch_recipe_versions
		WHERE recipe_id = $1 AND version = $2 AND org_id = $6 RETURNING id`, recipe, from, next, by.Name, by.id(), org).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err = history(ctx, tx, org, id, "create", "", VersionDraft, "from version "+itoa(from), "", nil, by); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if err = s.rehash(ctx, org, id); err != nil {
		return nil, err
	}
	return s.GetVersion(ctx, org, recipe, next)
}

// DeleteVersion removes a draft no batch ran.
func (s *Store) DeleteVersion(ctx context.Context, org, recipe, version int) error {
	v, err := s.GetVersion(ctx, org, recipe, version)
	if err != nil {
		return err
	}
	if v.Status != VersionDraft || v.Batches > 0 {
		return conflict("version_locked", "only a draft that ran no batch can be deleted")
	}
	var n int
	if err = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM batch_recipe_versions WHERE recipe_id = $1`, recipe).Scan(&n); err != nil {
		return err
	}
	if n <= 1 {
		return conflict("last_version", "the recipe's only version: delete the recipe instead")
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM batch_recipe_versions WHERE id = $1 AND status = 'draft'`, v.ID)
	return err
}

// VersionAction moves a version through the workflow. Approving a version
// makes the one approved before obsolete. signature is the electronic
// signature that approved it (nil: none was needed).
func (s *Store) VersionAction(ctx context.Context, org, recipe, version int, act, comment string, by Actor, signature *int64) (*Version, error) { //nolint:gocyclo // one branch per workflow step
	v, err := s.GetVersion(ctx, org, recipe, version)
	if err != nil {
		return nil, err
	}
	to, err := VersionTransition(v.Status, act)
	if err != nil {
		return nil, conflict("version_transition", "%s", err.Error())
	}
	if comment, err = trimmed(comment, maxText, "comment"); err != nil {
		return nil, err
	}
	if act == ActSubmit || act == ActApprove {
		if len(v.Problems) > 0 {
			return nil, &InvalidError{Msg: "the version is not complete: " + v.Problems[0], Code: "recipe_invalid", Problems: v.Problems}
		}
	}
	if act == ActReject && comment == "" {
		return nil, invalid("say why the version goes back to draft (comment)")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT id FROM batch_recipes WHERE id = $1 FOR UPDATE`, recipe); err != nil {
		return nil, err
	}
	now := s.now()
	hash := esign.RecordHash(v.Content())
	if act == ActApprove {
		var old sql.NullInt64
		_ = tx.QueryRowContext(ctx, `SELECT id FROM batch_recipe_versions WHERE recipe_id = $1 AND status = 'approved'`, recipe).Scan(&old)
		if old.Valid {
			if _, err = tx.ExecContext(ctx, `UPDATE batch_recipe_versions SET status = 'obsolete', obsoleted_at = $2, updated_at = NOW() WHERE id = $1`,
				old.Int64, now); err != nil {
				return nil, err
			}
			if err = history(ctx, tx, org, old.Int64, ActObsolete, VersionApproved, VersionObsolete,
				"superseded by version "+itoa(v.Version), "", nil, by); err != nil {
				return nil, err
			}
		}
	}
	set := ""
	args := []interface{}{v.ID, v.Status, to, now, by.Name}
	switch act {
	case ActSubmit:
		set = `, submitted_by = $5, submitted_at = $4`
	case ActReject:
		set = `, submitted_by = '', submitted_at = NULL`
		args = args[:4]
	case ActApprove:
		set = `, approved_by = $5, approved_at = $4, signature_id = $6`
		args = append(args, signature)
	case ActObsolete:
		set = `, obsoleted_at = $4`
		args = args[:4]
	}
	res, err := tx.ExecContext(ctx, `UPDATE batch_recipe_versions SET status = $3, updated_at = $4`+set+` WHERE id = $1 AND status = $2`, args...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, conflict("version_transition", "the version changed meanwhile: reload it")
	}
	if err = history(ctx, tx, org, v.ID, act, v.Status, to, comment, hash, signature, by); err != nil {
		return nil, err
	}
	if err = audit(ctx, tx, org, by, "batch.recipe."+act, map[string]interface{}{"recipe_id": recipe, "code": v.RecipeCode,
		"version": v.Version, "from": v.Status, "to": to, "content_hash": hash, "signature_id": signature, "comment": comment}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetVersion(ctx, org, recipe, version)
}

// HistoryEntry is one step of a version's workflow.
type HistoryEntry struct {
	ID          int64     `json:"id"`
	Version     int       `json:"version"`
	Action      string    `json:"action"`
	From        string    `json:"from"`
	To          string    `json:"to"`
	Comment     string    `json:"comment,omitempty"`
	ContentHash string    `json:"content_hash,omitempty"`
	SignatureID *int64    `json:"signature_id,omitempty"`
	By          string    `json:"by"`
	At          time.Time `json:"at"`
}

// RecipeHistory is the workflow of every version of a recipe, newest first.
func (s *Store) RecipeHistory(ctx context.Context, org, recipe int) ([]HistoryEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT h.id, v.version, h.action, h.from_status, h.to_status, h.comment, h.content_hash,
			h.signature_id, h.by_user, h.at
		FROM batch_recipe_history h JOIN batch_recipe_versions v ON v.id = h.version_id
		WHERE v.recipe_id = $1 AND h.org_id = $2 ORDER BY h.at DESC, h.id DESC`, recipe, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []HistoryEntry{}
	for rows.Next() {
		var h HistoryEntry
		var sig sql.NullInt64
		if err := rows.Scan(&h.ID, &h.Version, &h.Action, &h.From, &h.To, &h.Comment, &h.ContentHash, &sig, &h.By, &h.At); err != nil {
			return nil, err
		}
		if sig.Valid {
			x := sig.Int64
			h.SignatureID = &x
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func history(ctx context.Context, tx *sql.Tx, org int, version int64, act, from, to, comment, hash string, sig *int64, by Actor) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO batch_recipe_history (org_id, version_id, action, from_status, to_status, comment, content_hash,
		signature_id, by_user) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, org, version, act, from, to, comment, hash, sig, by.Name)
	return err
}

// audit writes an audit record in the organization's hash chain, in the
// transaction of what it records.
func audit(ctx context.Context, tx *sql.Tx, org int, by Actor, action string, details map[string]interface{}) error {
	details["org_id"] = org
	raw, _ := json.Marshal(details)
	name := by.Name
	if name == "" {
		name = System.Name
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success, org_id)
		VALUES ($1, $2, $3, '0.0.0.0', 'openedge/batch', $4, true, $5)`, by.id(), name, action, raw, org)
	return err
}

func itoa(n int) string { return strconv.Itoa(n) }
