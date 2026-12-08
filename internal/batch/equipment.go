package batch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

// EquipmentClass is a class of units (ISA-88: reactors, mixers, fillers):
// what a unit procedure needs. Its units are the organization's machines;
// TagKeys are the names a recipe gives the tags of a unit ("sp_temp",
// "done"), and each unit says which of its tags each one is. One master
// recipe then runs on any unit of the class.
type EquipmentClass struct {
	ID          int       `json:"id"`
	OrgID       int       `json:"org_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	TagKeys     []string  `json:"tag_keys"`
	Units       []Unit    `json:"units"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Unit is a machine of a class with its tags by key.
type Unit struct {
	AssetID   int               `json:"asset_id"`
	AssetName string            `json:"asset_name,omitempty"`
	Tags      map[string]int    `json:"tags"`
	TagNames  map[string]string `json:"tag_names,omitempty"`
	// Busy is the code of the active batch on the unit, if any.
	Busy string `json:"busy,omitempty"`
}

const maxTagKeys = 50

// ListClasses lists the organization's equipment classes with their units.
func (s *Store) ListClasses(ctx context.Context, org int) ([]EquipmentClass, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, org_id, name, description, tag_keys, created_at, updated_at
		FROM batch_equipment_classes WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []EquipmentClass{}
	for rows.Next() {
		var c EquipmentClass
		var keys []byte
		if serr := rows.Scan(&c.ID, &c.OrgID, &c.Name, &c.Description, &keys, &c.CreatedAt, &c.UpdatedAt); serr != nil {
			return nil, serr
		}
		_ = json.Unmarshal(keys, &c.TagKeys)
		if c.TagKeys == nil {
			c.TagKeys = []string{}
		}
		out = append(out, c)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	units, err := s.units(ctx, org, 0)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Units = units[out[i].ID]
		if out[i].Units == nil {
			out[i].Units = []Unit{}
		}
	}
	return out, nil
}

// GetClass returns one class.
func (s *Store) GetClass(ctx context.Context, org, id int) (*EquipmentClass, error) {
	list, err := s.ListClasses(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// units reads the units of the organization's classes (one class when
// class > 0), with the machines' and tags' names and the batch busy on each.
func (s *Store) units(ctx context.Context, org, class int) (map[int][]Unit, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT u.class_id, u.asset_id, a.name, u.tags,
			COALESCE((SELECT b.code FROM batches b, jsonb_each_text(b.units) e
				WHERE b.org_id = u.org_id AND b.status IN ('running','held','paused','stopping','aborting')
				AND e.value = u.asset_id::text LIMIT 1), '')
		FROM batch_equipment_units u JOIN assets a ON a.id = u.asset_id
		WHERE u.org_id = $1 AND ($2 = 0 OR u.class_id = $2) ORDER BY a.name`, org, class)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int][]Unit{}
	var tagIDs []int
	for rows.Next() {
		var cid int
		var u Unit
		var tags []byte
		if serr := rows.Scan(&cid, &u.AssetID, &u.AssetName, &tags, &u.Busy); serr != nil {
			return nil, serr
		}
		_ = json.Unmarshal(tags, &u.Tags)
		if u.Tags == nil {
			u.Tags = map[string]int{}
		}
		for _, id := range u.Tags {
			tagIDs = append(tagIDs, id)
		}
		out[cid] = append(out[cid], u)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	names, err := s.tagNames(ctx, tagIDs)
	if err != nil {
		return nil, err
	}
	for _, list := range out {
		for i := range list {
			list[i].TagNames = map[string]string{}
			for k, id := range list[i].Tags {
				list[i].TagNames[k] = names[id]
			}
		}
	}
	return out, nil
}

func (s *Store) tagNames(ctx context.Context, ids []int) (map[int]string, error) {
	out := map[int]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, alias FROM tags WHERE id = ANY($1)`, pqInts(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var alias string
		if err := rows.Scan(&id, &alias); err != nil {
			return nil, err
		}
		out[id] = alias
	}
	return out, rows.Err()
}

// ClassInput is a class as saved: its units replace the ones it had.
type ClassInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	TagKeys     []string `json:"tag_keys"`
	Units       []Unit   `json:"units"`
}

// SaveClass creates (id 0) or replaces a class with its units.
func (s *Store) SaveClass(ctx context.Context, org, id int, in *ClassInput) (*EquipmentClass, error) { //nolint:gocyclo // one check per field, then the transaction
	name, err := trimmed(in.Name, 120, "name")
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, invalid("name is required")
	}
	desc, err := trimmed(in.Description, maxText, "description")
	if err != nil {
		return nil, err
	}
	if len(in.TagKeys) > maxTagKeys {
		return nil, invalid("at most %d tag keys", maxTagKeys)
	}
	keys := map[string]bool{}
	for _, k := range in.TagKeys {
		if !keyRe.MatchString(k) {
			return nil, invalid("tag key %q: lowercase letters, digits and _, starting with a letter", k)
		}
		if keys[k] {
			return nil, invalid("tag key %q twice", k)
		}
		keys[k] = true
	}
	if in.TagKeys == nil {
		in.TagKeys = []string{}
	}
	seenAsset := map[int]bool{}
	var tagIDs []int
	for i := range in.Units {
		u := &in.Units[i]
		if seenAsset[u.AssetID] {
			return nil, invalid("machine %d is a unit twice", u.AssetID)
		}
		seenAsset[u.AssetID] = true
		var owner int
		if qerr := s.DB.QueryRowContext(ctx, `SELECT org_id FROM assets WHERE id = $1`, u.AssetID).Scan(&owner); qerr != nil || owner != org {
			return nil, invalid("machine %d is not a machine of this organization", u.AssetID)
		}
		for k, tid := range u.Tags {
			if !keys[k] {
				return nil, invalid("unit %d: %q is not a tag key of the class", u.AssetID, k)
			}
			tagIDs = append(tagIDs, tid)
		}
	}
	bad, err := tagsOfOrg(ctx, s.DB, org, tagIDs)
	if err != nil {
		return nil, err
	}
	if len(bad) > 0 {
		return nil, invalid("tag %d is not a tag of this organization", bad[0])
	}
	keyJSON, _ := json.Marshal(in.TagKeys)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if id == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO batch_equipment_classes (org_id, name, description, tag_keys)
			VALUES ($1, $2, $3, $4) RETURNING id`, org, name, desc, keyJSON).Scan(&id)
	} else {
		var got int
		err = tx.QueryRowContext(ctx, `UPDATE batch_equipment_classes SET name = $3, description = $4, tag_keys = $5, updated_at = NOW()
			WHERE id = $1 AND org_id = $2 RETURNING id`, id, org, name, desc, keyJSON).Scan(&got)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
	}
	if err != nil {
		if pqUnique(err) {
			return nil, invalid("a class named %q exists", name)
		}
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM batch_equipment_units WHERE class_id = $1`, id); err != nil {
		return nil, err
	}
	for i := range in.Units {
		u := &in.Units[i]
		if u.Tags == nil {
			u.Tags = map[string]int{}
		}
		tags, _ := json.Marshal(u.Tags)
		if _, err = tx.ExecContext(ctx, `INSERT INTO batch_equipment_units (class_id, asset_id, org_id, tags) VALUES ($1, $2, $3, $4)`,
			id, u.AssetID, org, tags); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetClass(ctx, org, id)
}

// DeleteClass removes a class no recipe version still in use names.
func (s *Store) DeleteClass(ctx context.Context, org, id int) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM batch_recipe_versions v
		WHERE v.org_id = $1 AND v.status IN ('draft','review','approved')
		AND EXISTS (SELECT 1 FROM jsonb_array_elements(COALESCE(v.procedure->'unit_procedures', '[]')) up
			WHERE (up->>'equipment_class_id')::int = $2)`, org, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return conflict("class_in_use", "%d recipe versions use this class: make them obsolete or change them first", n)
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM batch_equipment_classes WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	return nil
}

// classInfo is what Validate needs of the organization's classes.
func (s *Store) classInfo(ctx context.Context, org int) (map[int]ClassInfo, error) {
	list, err := s.ListClasses(ctx, org)
	if err != nil {
		return nil, err
	}
	out := map[int]ClassInfo{}
	for i := range list {
		out[list[i].ID] = ClassInfo{Name: list[i].Name, TagKeys: list[i].TagKeys}
	}
	return out, nil
}

// unitOf returns the unit a machine is in a class.
func unitOf(c *EquipmentClass, asset int) (*Unit, bool) {
	for i := range c.Units {
		if c.Units[i].AssetID == asset {
			return &c.Units[i], true
		}
	}
	return nil, false
}

// missingTags lists the keys a unit procedure needs that a unit has no tag for.
func missingTags(up *UnitProcedure, u *Unit) []string {
	var out []string
	for _, k := range up.TagKeys() {
		if u.Tags[k] <= 0 {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func describeUnit(u *Unit) string {
	if u.AssetName != "" {
		return u.AssetName
	}
	return fmt.Sprintf("machine %d", u.AssetID)
}
