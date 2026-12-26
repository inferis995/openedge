package customfields

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// Errors a handler turns into status codes.
var (
	ErrNotFound = errors.New("not found")
)

// ConflictError is a change refused because of the data (409).
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// ModuleOffError: the entity's module is switched off for the organization.
type ModuleOffError struct{ Module string }

func (e *ModuleOffError) Error() string {
	return fmt.Sprintf("module %q is switched off for this organization", e.Module)
}

// Service reads and writes definitions and values. Every method is scoped
// to one organization. Safe for concurrent use.
type Service struct {
	DB *sql.DB
	// TTL keeps an organization's definitions in memory (10 s when 0): the
	// runtime publishes an order's values at every counter step. A change
	// made here clears it at once; another core-api sees it within TTL.
	TTL time.Duration

	mu    sync.Mutex
	cache map[cacheKey]cacheEntry
}

type cacheKey struct {
	org    int
	entity string
}

type cacheEntry struct {
	defs []Definition
	at   time.Time
}

// New makes a service on a database.
func New(db *sql.DB) *Service { return &Service{DB: db} }

var (
	sharedMu sync.Mutex
	shared   = map[*sql.DB]*Service{}
)

// For is the process's service on a database: every store and handler of
// core-api shares it, so a definition changed through one is seen at once
// by all of them.
func For(db *sql.DB) *Service {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	s, ok := shared[db]
	if !ok {
		s = New(db)
		shared[db] = s
	}
	return s
}

func (s *Service) ttl() time.Duration {
	if s.TTL > 0 {
		return s.TTL
	}
	return 10 * time.Second
}

func (s *Service) forget(org int, entity string) {
	s.mu.Lock()
	delete(s.cache, cacheKey{org, entity})
	s.mu.Unlock()
}

// EntityEnabled checks the entity's module is on for the organization.
func (s *Service) EntityEnabled(ctx context.Context, org int, e *Entity) error {
	if e.Module != "" && !modules.Enabled(ctx, s.DB, org, e.Module) {
		return &ModuleOffError{Module: e.Module}
	}
	return nil
}

const defCols = `id, org_id, entity, key, label, type, definition, position, version, created_by, created_at, updated_at, deleted_at, deleted_by`

func scanDef(sc interface{ Scan(...interface{}) error }) (*Definition, error) {
	var d Definition
	var doc []byte
	var deleted sql.NullTime
	var id, org int64
	var entity, key, label, typ, by, delBy string
	var pos, ver int
	var created, updated time.Time
	if err := sc.Scan(&id, &org, &entity, &key, &label, &typ, &doc, &pos, &ver, &by, &created, &updated, &deleted, &delBy); err != nil {
		return nil, err
	}
	if len(doc) > 0 {
		_ = json.Unmarshal(doc, &d)
	}
	// The columns are the truth for what is indexed on them.
	d.ID, d.OrgID, d.Entity, d.Key, d.Label, d.Type = id, int(org), entity, key, label, typ
	d.Position, d.Version, d.CreatedBy, d.CreatedAt, d.UpdatedAt, d.DeletedBy = pos, ver, by, created, updated, delBy
	if deleted.Valid {
		t := deleted.Time
		d.DeletedAt = &t
	}
	if d.VisibleRoles == nil {
		d.VisibleRoles = []string{}
	}
	if d.EditableRoles == nil {
		d.EditableRoles = []string{}
	}
	if d.LockedStates == nil {
		d.LockedStates = []string{}
	}
	return &d, nil
}

// document is the definition as stored in the JSON column: what the
// columns do not hold.
func document(d *Definition) []byte {
	c := *d
	c.ID, c.OrgID, c.Position, c.Version = 0, 0, 0, 0
	c.CreatedAt, c.UpdatedAt, c.DeletedAt = time.Time{}, time.Time{}, nil
	c.CreatedBy, c.DeletedBy = "", ""
	b, _ := json.Marshal(c)
	return b
}

// Definitions lists an entity's fields in their order; with deleted, the
// deleted ones too (after the others). The active list is cached.
func (s *Service) Definitions(ctx context.Context, org int, entity string, deleted bool) ([]Definition, error) {
	if Lookup(entity) == nil {
		return nil, defErr("entity: unknown %q", entity)
	}
	if !deleted {
		s.mu.Lock()
		if e, ok := s.cache[cacheKey{org, entity}]; ok && time.Since(e.at) < s.ttl() {
			s.mu.Unlock()
			return copyDefs(e.defs), nil
		}
		s.mu.Unlock()
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+defCols+` FROM custom_field_definitions
		WHERE org_id = $1 AND entity = $2 AND ($3 OR deleted_at IS NULL)
		ORDER BY deleted_at IS NOT NULL, position, id`, org, entity, deleted)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Definition{}
	for rows.Next() {
		d, err := scanDef(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !deleted {
		s.mu.Lock()
		if s.cache == nil {
			s.cache = map[cacheKey]cacheEntry{}
		}
		s.cache[cacheKey{org, entity}] = cacheEntry{defs: copyDefs(out), at: time.Now()}
		s.mu.Unlock()
	}
	return out, nil
}

func copyDefs(in []Definition) []Definition {
	out := make([]Definition, len(in))
	copy(out, in)
	return out
}

// Get reads one definition (deleted or not).
func (s *Service) Get(ctx context.Context, org int, id int64) (*Definition, error) {
	d, err := scanDef(s.DB.QueryRowContext(ctx, `SELECT `+defCols+` FROM custom_field_definitions WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

func (s *Service) snapshot(ctx context.Context, tx *sql.Tx, d *Definition, action, by string) error {
	full, _ := json.Marshal(d)
	_, err := tx.ExecContext(ctx, `INSERT INTO custom_field_definition_versions (definition_id, version, org_id, action, snapshot, changed_by)
		VALUES ($1, $2, $3, $4, $5, $6)`, d.ID, d.Version, d.OrgID, action, full, by)
	return err
}

// Create adds a field at the end of its entity's list.
func (s *Service) Create(ctx context.Context, org int, d *Definition, by string) (*Definition, error) {
	d.OrgID = org
	if err := d.Normalize(); err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// One writer of an entity's list at a time: the count and the position.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('custom_fields:' || $1::text || ':' || $2))`, org, d.Entity); err != nil {
		return nil, err
	}
	var n, last int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(position), 0) FROM custom_field_definitions
		WHERE org_id = $1 AND entity = $2 AND deleted_at IS NULL`, org, d.Entity).Scan(&n, &last); err != nil {
		return nil, err
	}
	if n >= MaxFieldsPerEntity {
		return nil, &ConflictError{Msg: fmt.Sprintf("at most %d fields per entity type", MaxFieldsPerEntity)}
	}
	var deleted sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT deleted_at FROM custom_field_definitions WHERE org_id = $1 AND entity = $2 AND key = $3`,
		org, d.Entity, d.Key).Scan(&deleted)
	switch {
	case err == nil && deleted.Valid:
		return nil, &ConflictError{Msg: fmt.Sprintf("key %q belongs to a deleted field: restore it to get it and its values back", d.Key)}
	case err == nil:
		return nil, &ConflictError{Msg: fmt.Sprintf("a field with key %q exists already", d.Key)}
	case !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}
	d.Position, d.Version = last+1, 1
	row := tx.QueryRowContext(ctx, `INSERT INTO custom_field_definitions (org_id, entity, key, label, type, definition, position, version, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 1, $8) RETURNING `+defCols, org, d.Entity, d.Key, d.Label, d.Type, document(d), d.Position, by)
	out, err := scanDef(row)
	if err != nil {
		return nil, err
	}
	if err = s.snapshot(ctx, tx, out, "create", by); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.forget(org, d.Entity)
	return out, nil
}

// Update changes a field's definition. Its key and entity never change;
// its type only while no record has a value. expectVersion, when given,
// refuses a change made over somebody else's (409).
func (s *Service) Update(ctx context.Context, org int, id int64, d *Definition, expectVersion int, by string) (*Definition, error) {
	cur, err := s.Get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if cur.DeletedAt != nil {
		return nil, &ConflictError{Msg: "the field is deleted: restore it first"}
	}
	if expectVersion > 0 && expectVersion != cur.Version {
		return nil, &ConflictError{Msg: "the field was changed meanwhile: reload it"}
	}
	if d.Key != "" && d.Key != cur.Key {
		return nil, defErr("key: a field's key never changes (rename its label instead)")
	}
	if d.Entity != "" && d.Entity != cur.Entity {
		return nil, defErr("entity: a field stays on its entity type")
	}
	d.Key, d.Entity, d.OrgID = cur.Key, cur.Entity, org
	if err = d.Normalize(); err != nil {
		return nil, err
	}
	if d.Type != cur.Type || (d.Type == TypeLink && d.LinkEntity != cur.LinkEntity) {
		n, uerr := s.Usage(ctx, org, id)
		if uerr != nil {
			return nil, uerr
		}
		if n > 0 {
			return nil, &ConflictError{Msg: fmt.Sprintf("%d records have a value: the type cannot change (make a new field)", n)}
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRowContext(ctx, `UPDATE custom_field_definitions SET label = $3, type = $4, definition = $5, version = version + 1,
		updated_at = NOW() WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL AND version = $6 RETURNING `+defCols,
		id, org, d.Label, d.Type, document(d), cur.Version)
	out, err := scanDef(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &ConflictError{Msg: "the field was changed meanwhile: reload it"}
	}
	if err != nil {
		return nil, err
	}
	if err = s.snapshot(ctx, tx, out, "update", by); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.forget(org, cur.Entity)
	return out, nil
}

// Delete soft-deletes a field: it leaves forms, lists and payloads, its
// values stay on the records, hidden, until it is restored.
func (s *Service) Delete(ctx context.Context, org int, id int64, by string) error {
	return s.setDeleted(ctx, org, id, true, by)
}

// Restore brings a deleted field back, at the end of the list, with its
// values.
func (s *Service) Restore(ctx context.Context, org int, id int64, by string) (*Definition, error) {
	if err := s.setDeleted(ctx, org, id, false, by); err != nil {
		return nil, err
	}
	return s.Get(ctx, org, id)
}

func (s *Service) setDeleted(ctx context.Context, org int, id int64, del bool, by string) error {
	cur, err := s.Get(ctx, org, id)
	if err != nil {
		return err
	}
	if (cur.DeletedAt != nil) == del {
		if del {
			return &ConflictError{Msg: "the field is deleted already"}
		}
		return &ConflictError{Msg: "the field is not deleted"}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('custom_fields:' || $1::text || ':' || $2))`, org, cur.Entity); err != nil {
		return err
	}
	var row *sql.Row
	action := "delete"
	if del {
		row = tx.QueryRowContext(ctx, `UPDATE custom_field_definitions SET deleted_at = NOW(), deleted_by = $3, version = version + 1, updated_at = NOW()
			WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL RETURNING `+defCols, id, org, by)
	} else {
		action = "restore"
		var n int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM custom_field_definitions WHERE org_id = $1 AND entity = $2 AND deleted_at IS NULL`,
			org, cur.Entity).Scan(&n); err != nil {
			return err
		}
		if n >= MaxFieldsPerEntity {
			return &ConflictError{Msg: fmt.Sprintf("at most %d fields per entity type", MaxFieldsPerEntity)}
		}
		row = tx.QueryRowContext(ctx, `UPDATE custom_field_definitions SET deleted_at = NULL, deleted_by = '', version = version + 1, updated_at = NOW(),
			position = (SELECT COALESCE(MAX(position), 0) + 1 FROM custom_field_definitions WHERE org_id = $2 AND entity = $3 AND deleted_at IS NULL)
			WHERE id = $1 AND org_id = $2 AND deleted_at IS NOT NULL RETURNING `+defCols, id, org, cur.Entity)
	}
	out, err := scanDef(row)
	if err != nil {
		return err
	}
	if err = s.snapshot(ctx, tx, out, action, by); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.forget(org, cur.Entity)
	return nil
}

// Reorder sets the order of an entity's active fields: ids, in the order
// wanted, must be exactly those fields. Sections change by editing a field.
func (s *Service) Reorder(ctx context.Context, org int, entity string, ids []int64) ([]Definition, error) {
	if Lookup(entity) == nil {
		return nil, defErr("entity: unknown %q", entity)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('custom_fields:' || $1::text || ':' || $2))`, org, entity); err != nil {
		return nil, err
	}
	var current []int64
	rows, err := tx.QueryContext(ctx, `SELECT id FROM custom_field_definitions WHERE org_id = $1 AND entity = $2 AND deleted_at IS NULL`, org, entity)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			current = append(current, id)
		}
	}
	_ = rows.Close()
	if len(ids) != len(current) {
		return nil, defErr("order: name each of the %d fields once", len(current))
	}
	known := map[int64]bool{}
	for _, id := range current {
		known[id] = true
	}
	for _, id := range ids {
		if !known[id] {
			return nil, defErr("order: field %d is not an active field of %s, or is named twice", id, entity)
		}
		delete(known, id)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE custom_field_definitions d SET position = o.pos, updated_at = NOW()
		FROM unnest($3::bigint[]) WITH ORDINALITY AS o(id, pos) WHERE d.id = o.id AND d.org_id = $1 AND d.entity = $2`,
		org, entity, pq.Array(ids)); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.forget(org, entity)
	return s.Definitions(ctx, org, entity, false)
}

// Usage counts the organization's records that have a value for a field
// (deleted or not): what a deletion hides.
func (s *Service) Usage(ctx context.Context, org int, id int64) (int, error) {
	d, err := s.Get(ctx, org, id)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(DISTINCT record_id) FROM custom_field_values WHERE org_id = $1 AND entity = $2 AND key = $3`,
		org, d.Entity, d.Key).Scan(&n)
	return n, err
}

// UsageByKey counts, per key, the records of an entity with a value.
func (s *Service) UsageByKey(ctx context.Context, org int, entity string) (map[string]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT key, COUNT(DISTINCT record_id) FROM custom_field_values WHERE org_id = $1 AND entity = $2 GROUP BY key`,
		org, entity)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if rows.Scan(&k, &n) == nil {
			out[k] = n
		}
	}
	return out, rows.Err()
}

// Version is one past state of a definition.
type Version struct {
	Version   int             `json:"version"`
	Action    string          `json:"action"`
	Snapshot  json.RawMessage `json:"snapshot"`
	ChangedBy string          `json:"changed_by"`
	ChangedAt time.Time       `json:"changed_at"`
}

// History lists a definition's versions, newest first.
func (s *Service) History(ctx context.Context, org int, id int64) ([]Version, error) {
	if _, err := s.Get(ctx, org, id); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT version, action, snapshot, changed_by, changed_at FROM custom_field_definition_versions
		WHERE definition_id = $1 AND org_id = $2 ORDER BY version DESC LIMIT 200`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Version{}
	for rows.Next() {
		var v Version
		var snap []byte
		if err := rows.Scan(&v.Version, &v.Action, &snap, &v.ChangedBy, &v.ChangedAt); err != nil {
			return nil, err
		}
		v.Snapshot = snap
		out = append(out, v)
	}
	return out, rows.Err()
}

// ── Values ────────────────────────────────────────────────────────────────

// Decode reads a stored custom document.
func Decode(raw []byte) map[string]interface{} {
	out := map[string]interface{}{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// Rebase makes on a document as it is now the change that was checked on one
// read before: from was to next.
func Rebase(now, was, next map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range now {
		out[k] = v
	}
	for k := range was {
		if _, kept := next[k]; !kept {
			delete(out, k)
		}
	}
	for k, v := range next {
		if w, had := was[k]; !had || !reflect.DeepEqual(v, w) {
			out[k] = v
		}
	}
	return out
}

// Encode writes a custom document.
func Encode(v map[string]interface{}) []byte {
	if v == nil {
		return []byte("{}")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// Record reads a record's values and state; ErrNotFound when it is not the
// organization's.
func (s *Service) record(ctx context.Context, q querier, org int, e *Entity, id int64, lock bool) (map[string]interface{}, string, error) {
	state := `''`
	if e.StateColumn != "" {
		state = e.StateColumn
	}
	query := `SELECT custom, ` + state + ` FROM ` + e.Table + ` WHERE id = $1 AND org_id = $2`
	if lock {
		query += ` FOR UPDATE`
	}
	var raw []byte
	var st string
	err := q.QueryRowContext(ctx, query, id, org).Scan(&raw, &st)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	return Decode(raw), st, nil
}

// Prepare checks a write of a record's fields and answers the document to
// store: id 0 for a record being created (in state state), else the stored
// record's values and state are read. A handler stores the answer with Save
// right after its own write, or puts it in its INSERT or UPDATE.
func (s *Service) Prepare(ctx context.Context, org int, entity string, actor Actor, id int64, state string, input map[string]interface{}) (map[string]interface{}, error) {
	e := Lookup(entity)
	if e == nil {
		return nil, defErr("entity: unknown %q", entity)
	}
	defs, err := s.Definitions(ctx, org, entity, false)
	if err != nil {
		return nil, err
	}
	w := Write{Actor: actor, Creating: id == 0, State: state, Input: input}
	if id > 0 {
		if w.Current, w.State, err = s.record(ctx, s.DB, org, e, id, false); err != nil {
			return nil, err
		}
		if state != "" {
			w.State = state
		}
	}
	if len(defs) == 0 && len(input) == 0 {
		return w.Current, nil
	}
	return Apply(defs, w, s.Resolver(ctx, org))
}

// Check runs a write on values given (no record read): a store that has
// the record in hand already.
func (s *Service) Check(ctx context.Context, org int, entity string, w Write) (map[string]interface{}, error) {
	if Lookup(entity) == nil {
		return nil, defErr("entity: unknown %q", entity)
	}
	defs, err := s.Definitions(ctx, org, entity, false)
	if err != nil {
		return nil, err
	}
	if len(defs) == 0 && len(w.Input) == 0 {
		if w.Current == nil {
			return map[string]interface{}{}, nil
		}
		return w.Current, nil
	}
	return Apply(defs, w, s.Resolver(ctx, org))
}

// Save stores a record's document (what Prepare answered).
func (s *Service) Save(ctx context.Context, org int, entity string, id int64, values map[string]interface{}) error {
	e := Lookup(entity)
	if e == nil {
		return defErr("entity: unknown %q", entity)
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE `+e.Table+` SET custom = $3 WHERE id = $1 AND org_id = $2`, id, org, Encode(values))
	return err
}

// Set changes some fields of one record (the record locked meanwhile) and
// answers the values the actor sees.
func (s *Service) Set(ctx context.Context, org int, entity string, actor Actor, id int64, input map[string]interface{}) (map[string]interface{}, error) {
	e := Lookup(entity)
	if e == nil {
		return nil, defErr("entity: unknown %q", entity)
	}
	if err := s.EntityEnabled(ctx, org, e); err != nil {
		return nil, err
	}
	defs, err := s.Definitions(ctx, org, entity, false)
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	cur, state, err := s.record(ctx, tx, org, e, id, true)
	if err != nil {
		return nil, err
	}
	next, err := Apply(defs, Write{Actor: actor, State: state, Current: cur, Input: input}, s.Resolver(ctx, org))
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE `+e.Table+` SET custom = $3 WHERE id = $1 AND org_id = $2`, id, org, Encode(next)); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return Visible(defs, actor.Role, next), nil
}

// Get values: a record's values the actor sees, with its state.
func (s *Service) Values(ctx context.Context, org int, entity string, role string, id int64) (map[string]interface{}, string, error) {
	e := Lookup(entity)
	if e == nil {
		return nil, "", defErr("entity: unknown %q", entity)
	}
	if err := s.EntityEnabled(ctx, org, e); err != nil {
		return nil, "", err
	}
	defs, err := s.Definitions(ctx, org, entity, false)
	if err != nil {
		return nil, "", err
	}
	cur, state, err := s.record(ctx, s.DB, org, e, id, false)
	if err != nil {
		return nil, "", err
	}
	return Visible(defs, role, cur), state, nil
}

// Redact keeps, of a stored document, what a role sees of the active
// fields: what every reader of a record gets.
func (s *Service) Redact(ctx context.Context, org int, entity, role string, raw []byte) map[string]interface{} {
	if len(raw) == 0 || string(raw) == "{}" {
		return map[string]interface{}{}
	}
	defs, err := s.Definitions(ctx, org, entity, false)
	if err != nil {
		return map[string]interface{}{}
	}
	return Visible(defs, role, Decode(raw))
}

// Public keeps the values of the fields everybody sees (the namespace).
func (s *Service) Public(ctx context.Context, org int, entity string, raw []byte) map[string]interface{} {
	if len(raw) == 0 || string(raw) == "{}" {
		return nil
	}
	defs, err := s.Definitions(ctx, org, entity, false)
	if err != nil || len(defs) == 0 {
		return nil
	}
	out := PublicValues(defs, Decode(raw))
	if len(out) == 0 {
		return nil
	}
	return out
}

// ── Links ─────────────────────────────────────────────────────────────────

// Resolver finds the organization's records by id or by code.
func (s *Service) Resolver(ctx context.Context, org int) Resolver {
	return &dbResolver{ctx: ctx, db: s.DB, org: org, seen: map[string]int64{}}
}

type dbResolver struct {
	ctx  context.Context
	db   *sql.DB
	org  int
	seen map[string]int64
}

func (r *dbResolver) Resolve(entity, ref string) (int64, bool) {
	e := Lookup(entity)
	if e == nil || !e.Linkable || ref == "" {
		return 0, false
	}
	k := entity + "\x00" + ref
	if id, ok := r.seen[k]; ok {
		return id, id > 0
	}
	var id int64
	var err error
	if n, perr := strconv.ParseInt(ref, 10, 64); perr == nil && n > 0 {
		err = r.db.QueryRowContext(r.ctx, `SELECT id FROM `+e.Table+` WHERE id = $1 AND org_id = $2`, n, r.org).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			// A numeric code ("0010") names the record too.
			err = r.db.QueryRowContext(r.ctx, `SELECT id FROM `+e.Table+` WHERE org_id = $1 AND `+e.LabelColumn+` = $2 LIMIT 1`, r.org, ref).Scan(&id)
		}
	} else {
		err = r.db.QueryRowContext(r.ctx, `SELECT id FROM `+e.Table+` WHERE org_id = $1 AND lower(`+e.LabelColumn+`) = lower($2)
			ORDER BY id LIMIT 1`, r.org, ref).Scan(&id)
	}
	if err != nil {
		id = 0
	}
	r.seen[k] = id
	return id, id > 0
}

// LinkItem is a record a link can point at.
type LinkItem struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
	Extra string `json:"extra,omitempty"`
}

// extraColumn is the second line of a link's choice.
var extraColumn = map[string]string{
	ProductionOrder: "item", Lot: "item", Machine: "''", Article: "name",
}

// LinkLookup lists the records of a linkable entity: by ids (labels of values
// shown) or matching a text (the picker), at most 50. within is a condition on
// the entity's table that keeps some of them only; "TRUE" keeps all.
func (s *Service) LinkLookup(ctx context.Context, org int, entity, q string, ids []int64, within string) ([]LinkItem, error) {
	e := Lookup(entity)
	if e == nil || !e.Linkable {
		return nil, defErr("entity: %q cannot be linked", entity)
	}
	if err := s.EntityEnabled(ctx, org, e); err != nil {
		return nil, err
	}
	extra := extraColumn[entity]
	if extra == "" {
		extra = "''"
	}
	// Table and columns are the entity's (entity.go), within the caller's code's.
	list := "SELECT id, " + e.LabelColumn + "::text, COALESCE(" + extra + "::text, '') FROM " + e.Table + " WHERE org_id = $1 AND " + within // #nosec G202 -- see above
	var rows *sql.Rows
	var err error
	if len(ids) > 0 {
		if len(ids) > 500 {
			ids = ids[:500]
		}
		rows, err = s.DB.QueryContext(ctx, list+" AND id = ANY($2) ORDER BY 2", org, pq.Array(ids))
	} else {
		match := " AND ($2 = '' OR " + e.LabelColumn + "::text ILIKE '%' || $2 || '%' OR " + extra + "::text ILIKE '%' || $2 || '%')"
		rows, err = s.DB.QueryContext(ctx, list+match+" ORDER BY 2 LIMIT 50", org, strings.TrimSpace(q))
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []LinkItem{}
	for rows.Next() {
		var it LinkItem
		if err := rows.Scan(&it.ID, &it.Label, &it.Extra); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
