package nis2reg

import (
	"context"
	"database/sql"
	"math"
	"strconv"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/nis2"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Service is an activity or a service with its relevance category.
type Service struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MacroArea   string `json:"macro_area"`
	Category    string `json:"category"`
	// Preassigned is the category the entity's model gives to the
	// macro-area; "" while the model is not set and the two differ.
	Preassigned    string   `json:"preassigned"`
	CategoryReason string   `json:"category_reason"`
	RTOHours       *float64 `json:"rto_hours"`
	RPOHours       *float64 `json:"rpo_hours"`
	// LevelName is the name of an expected service level of the incident
	// settings (nis2_settings.service_levels): one list, which the incident
	// form reads to say when a breach is significant (IS-3). Level is that
	// entry, nil when it is no longer there.
	LevelName string             `json:"level_name"`
	Level     *nis2.ServiceLevel `json:"level"`
	Note      string             `json:"note"`
	Sites     []Site             `json:"sites"`
	UpdatedBy string             `json:"updated_by,omitempty"`
	UpdatedAt time.Time          `json:"updated_at"`
}

// Site is a site of the organization.
type Site struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// MacroTitle is the macro-area's name.
func (x *Service) MacroTitle(lang string) string {
	if m := MustCatalog().macroArea(x.MacroArea); m != nil {
		return m.Title.In(lang)
	}
	return x.MacroArea
}

// preassigned is the category of a macro-area in the entity's model; without
// a model, the one the two agree on.
func preassigned(area string, model int) string {
	m := MustCatalog().macroArea(area)
	if m == nil {
		return ""
	}
	if model > 0 {
		return m.Categories[model]
	}
	if m.Categories[1] == m.Categories[2] {
		return m.Categories[1]
	}
	return ""
}

// Services lists the activities and services.
func (s *Store) Services(ctx context.Context, org int, a *Actor) ([]Service, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	return s.services(ctx, org, 0, st)
}

// Service is one activity or service.
func (s *Store) Service(ctx context.Context, org int, id int64, a *Actor) (*Service, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	list, err := s.services(ctx, org, id, st)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nis2.ErrNotFound
	}
	return &list[0], nil
}

func (s *Store) services(ctx context.Context, org int, id int64, st *Settings) ([]Service, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, description, macro_area, category, category_reason, rto_hours, rpo_hours, level_name, note, updated_by, updated_at
		FROM nis2_services WHERE org_id = $1 AND ($2 = 0 OR id = $2) ORDER BY lower(name), id`, org, id)
	if err != nil {
		return nil, err
	}
	out := []Service{}
	index := map[int64]int{}
	for rows.Next() {
		x := Service{Sites: []Site{}}
		if err = rows.Scan(&x.ID, &x.Name, &x.Description, &x.MacroArea, &x.Category, &x.CategoryReason, &x.RTOHours, &x.RPOHours, &x.LevelName, &x.Note,
			&x.UpdatedBy, &x.UpdatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		x.Preassigned = preassigned(x.MacroArea, st.ACNModel)
		x.Level = levelOf(st.ServiceLevels, x.LevelName)
		index[x.ID] = len(out)
		out = append(out, x)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT l.service_id, t.id, t.name FROM nis2_service_sites l
		JOIN sites t ON t.id = l.site_id AND t.org_id = l.org_id WHERE l.org_id = $1 ORDER BY t.name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var sid int64
		var t Site
		if err := rows.Scan(&sid, &t.ID, &t.Name); err != nil {
			return nil, err
		}
		if i, ok := index[sid]; ok {
			out[i].Sites = append(out[i].Sites, t)
		}
	}
	return out, rows.Err()
}

func levelOf(list []nis2.ServiceLevel, name string) *nis2.ServiceLevel {
	for i := range list {
		if name != "" && list[i].Kind == "service" && list[i].Name == name {
			return &list[i]
		}
	}
	return nil
}

// Sites are the organization's sites, for the form.
func (s *Store) Sites(ctx context.Context, org int, a *Actor) ([]Site, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name FROM sites WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Site{}
	for rows.Next() {
		var t Site
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ServiceInput writes an activity or service.
type ServiceInput struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	MacroArea      string   `json:"macro_area"`
	Category       string   `json:"category"` // empty: the pre-assigned one
	CategoryReason string   `json:"category_reason"`
	RTOHours       *float64 `json:"rto_hours"`
	RPOHours       *float64 `json:"rpo_hours"`
	LevelName      string   `json:"level_name"`
	// NewLevel adds an expected level to the incident settings, under the
	// service's name, and links it.
	NewLevel *NewLevel `json:"new_level"`
	Note     string    `json:"note"`
	SiteIDs  []int     `json:"site_ids"`
}

// Input is the record as an input: what a partial change starts from.
func (x *Service) Input() *ServiceInput {
	in := &ServiceInput{Name: x.Name, Description: x.Description, MacroArea: x.MacroArea, Category: x.Category, CategoryReason: x.CategoryReason,
		RTOHours: x.RTOHours, RPOHours: x.RPOHours, LevelName: x.LevelName, Note: x.Note, SiteIDs: []int{}}
	for _, t := range x.Sites {
		in.SiteIDs = append(in.SiteIDs, t.ID)
	}
	return in
}

// NewLevel is an expected level written from the service's form.
type NewLevel struct {
	Measure   string `json:"measure"`
	Threshold string `json:"threshold"`
}

func (s *Store) checkService(ctx context.Context, org int, in *ServiceInput, st *Settings) error {
	for _, f := range []struct {
		p    *string
		max  int
		name string
	}{{&in.Name, 200, "name"}, {&in.Description, 2000, "description"}, {&in.CategoryReason, 2000, "category_reason"}, {&in.LevelName, 200, "level_name"},
		{&in.Note, 4000, "note"}} {
		if err := text(f.p, f.max, f.name); err != nil {
			return err
		}
	}
	if in.Name == "" {
		return invalid("name: required")
	}
	if MustCatalog().macroArea(in.MacroArea) == nil {
		return invalid("macro_area: one of the ten macro-areas")
	}
	pre := preassigned(in.MacroArea, st.ACNModel)
	if in.Category == "" {
		in.Category = pre
	}
	if in.Category == "" {
		return invalid("category: set the entity's categorisation model in the settings, or choose the category")
	}
	if !oneOf(in.Category, itemKeys(MustCatalog().Categories)...) {
		return invalid("category: high, medium, low or minimal")
	}
	if pre != "" && in.Category != pre && in.CategoryReason == "" {
		return invalid("category_reason: a category other than the pre-assigned one rests on your own impact assessment: say which")
	}
	for name, v := range map[string]*float64{"rto_hours": in.RTOHours, "rpo_hours": in.RPOHours} {
		if v != nil && (math.IsNaN(*v) || *v < 0 || *v > 100000) {
			return invalid("%s: hours, 0 to 100000", name)
		}
	}
	if len(in.SiteIDs) > 0 {
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM sites WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(in.SiteIDs)).Scan(&n); err != nil {
			return err
		}
		ids := make([]int64, len(in.SiteIDs))
		for i, id := range in.SiteIDs {
			ids[i] = int64(id)
		}
		if n != distinct(ids) {
			return invalid("site_ids: every site must be of this organization")
		}
	}
	return nil
}

// SaveService adds (id 0) or changes an activity or service (managers).
func (s *Store) SaveService(ctx context.Context, org int, id int64, in *ServiceInput, a *Actor) (*Service, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	if err = s.checkService(ctx, org, in, st); err != nil {
		return nil, err
	}
	var was string
	if id > 0 {
		cur, cerr := s.Service(ctx, org, id, a)
		if cerr != nil {
			return nil, cerr
		}
		was = cur.LevelName
	}
	switch {
	case in.NewLevel != nil && in.NewLevel.Threshold != "":
		if levelOf(st.ServiceLevels, in.Name) != nil {
			return nil, state("an expected level named %q is already in the incident settings: link it, or change it there", in.Name)
		}
		levels := append(append([]nis2.ServiceLevel{}, st.ServiceLevels...),
			nis2.ServiceLevel{Kind: "service", Name: in.Name, Measure: in.NewLevel.Measure, Threshold: in.NewLevel.Threshold})
		if _, err = s.team().SaveSettings(ctx, org, &nis2.SettingsInput{ServiceLevels: &levels}, a); err != nil {
			return nil, err
		}
		in.LevelName = in.Name
	case in.LevelName != "" && in.LevelName != was && levelOf(st.ServiceLevels, in.LevelName) == nil:
		return nil, invalid("level_name: no expected level with this name in the incident settings")
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if id == 0 {
			err = tx.QueryRowContext(ctx, `INSERT INTO nis2_services (org_id, name, description, macro_area, category, category_reason, rto_hours, rpo_hours, level_name, note, created_by, updated_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11) RETURNING id`, org, in.Name, in.Description, in.MacroArea, in.Category, in.CategoryReason,
				in.RTOHours, in.RPOHours, in.LevelName, in.Note, a.Username).Scan(&id)
		} else {
			err = found(tx.ExecContext(ctx, `UPDATE nis2_services SET name = $3, description = $4, macro_area = $5, category = $6, category_reason = $7, rto_hours = $8,
				rpo_hours = $9, level_name = $10, note = $11, updated_by = $12, updated_at = NOW() WHERE org_id = $1 AND id = $2`, org, id, in.Name, in.Description,
				in.MacroArea, in.Category, in.CategoryReason, in.RTOHours, in.RPOHours, in.LevelName, in.Note, a.Username))
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM nis2_service_sites WHERE org_id = $1 AND service_id = $2`, org, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO nis2_service_sites (service_id, site_id, org_id) SELECT $1::bigint, t.id, t.org_id FROM sites t WHERE t.org_id = $2 AND t.id = ANY($3)`,
			id, org, pq.Array(in.SiteIDs))
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Service(ctx, org, id, a)
}

// DeleteService removes an activity or service (managers). The expected
// level stays in the incident settings.
func (s *Store) DeleteService(ctx context.Context, org int, id int64, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_services WHERE org_id = $1 AND id = $2`, org, id))
}
