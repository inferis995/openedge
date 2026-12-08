package qms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
)

// EntityCAPA is the custom fields entity of the CAPA.
const EntityCAPA = "capa"

// CAPA is a corrective or preventive action plan, after 8D.
type CAPA struct {
	ID                  int64                  `json:"id"`
	Number              string                 `json:"number"`
	Title               string                 `json:"title"`
	Kind                string                 `json:"kind"`
	Status              string                 `json:"status"`
	Problem             string                 `json:"problem"`
	Team                []string               `json:"team"`
	Containment         string                 `json:"containment"`
	Whys                []Why                  `json:"whys"`
	Ishikawa            map[string][]string    `json:"ishikawa"`
	RootCause           string                 `json:"root_cause"`
	OwnerID             *int                   `json:"owner_id,omitempty"`
	Owner               string                 `json:"owner,omitempty"`
	DueAt               *time.Time             `json:"due_at,omitempty"`
	Overdue             bool                   `json:"overdue"`
	EffectivenessDays   int                    `json:"effectiveness_days"`
	EffectivenessDueAt  *time.Time             `json:"effectiveness_due_at,omitempty"`
	EffectivenessResult string                 `json:"effectiveness_result"`
	EffectivenessNotes  string                 `json:"effectiveness_notes"`
	EffectivenessBy     string                 `json:"effectiveness_by,omitempty"`
	EffectivenessAt     *time.Time             `json:"effectiveness_at,omitempty"`
	Recognition         string                 `json:"recognition"`
	CloseSignatureID    *int64                 `json:"close_signature_id,omitempty"`
	ClosedBy            string                 `json:"closed_by,omitempty"`
	ClosedAt            *time.Time             `json:"closed_at,omitempty"`
	CreatedBy           string                 `json:"created_by"`
	CreatedAt           time.Time              `json:"created_at"`
	UpdatedAt           time.Time              `json:"updated_at"`
	Custom              map[string]interface{} `json:"custom"`
	ActionsOpen         int                    `json:"actions_open"`
	ActionsDone         int                    `json:"actions_done"`
	NCs                 []Ref                  `json:"ncs"`
	Actions             []CapaAction           `json:"actions,omitempty"`
	Attachments         []Attachment           `json:"attachments,omitempty"`
}

// CapaAction is a containment, corrective or preventive action of a CAPA.
type CapaAction struct {
	ID          int64        `json:"id"`
	CapaID      int64        `json:"capa_id"`
	Kind        string       `json:"kind"`
	Description string       `json:"description"`
	OwnerID     *int         `json:"owner_id,omitempty"`
	Owner       string       `json:"owner,omitempty"`
	DueAt       *time.Time   `json:"due_at,omitempty"`
	Overdue     bool         `json:"overdue"`
	Status      string       `json:"status"`
	Evidence    string       `json:"evidence"`
	DoneBy      string       `json:"done_by,omitempty"`
	DoneAt      *time.Time   `json:"done_at,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

const capaCols = `c.id, c.number, c.title, c.kind, c.status, c.problem, c.team, c.containment, c.whys, c.ishikawa, c.root_cause,
	c.owner_id, COALESCE(NULLIF(u.full_name, ''), u.username, ''), c.due_at, c.effectiveness_days, c.effectiveness_due_at,
	c.effectiveness_result, c.effectiveness_notes, c.effectiveness_by, c.effectiveness_at, c.recognition, c.close_signature_id,
	c.closed_by, c.closed_at, c.created_by, c.created_at, c.updated_at, c.custom,
	(SELECT count(*) FROM quality_capa_actions x WHERE x.capa_id = c.id AND x.status = 'open'),
	(SELECT count(*) FROM quality_capa_actions x WHERE x.capa_id = c.id AND x.status = 'done' AND x.kind <> 'containment')`

const capaFrom = ` FROM quality_capa c LEFT JOIN users u ON u.id = c.owner_id`

func (s *Store) scanCAPA(sc interface{ Scan(...interface{}) error }) (*CAPA, error) {
	var c CAPA
	var team, whys, fish, custom []byte
	var owner, sig sql.NullInt64
	var due, effDue, effAt, closed sql.NullTime
	if err := sc.Scan(&c.ID, &c.Number, &c.Title, &c.Kind, &c.Status, &c.Problem, &team, &c.Containment, &whys, &fish, &c.RootCause,
		&owner, &c.Owner, &due, &c.EffectivenessDays, &effDue, &c.EffectivenessResult, &c.EffectivenessNotes, &c.EffectivenessBy, &effAt,
		&c.Recognition, &sig, &c.ClosedBy, &closed, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt, &custom, &c.ActionsOpen, &c.ActionsDone); err != nil {
		return nil, err
	}
	c.OwnerID, c.CloseSignatureID = intPtr(owner), int64Ptr(sig)
	c.DueAt, c.EffectivenessDueAt, c.EffectivenessAt, c.ClosedAt = timePtr(due), timePtr(effDue), timePtr(effAt), timePtr(closed)
	c.Team, c.Whys, c.Ishikawa = []string{}, []Why{}, map[string][]string{}
	_ = json.Unmarshal(team, &c.Team)
	_ = json.Unmarshal(whys, &c.Whys)
	_ = json.Unmarshal(fish, &c.Ishikawa)
	c.Custom = customfields.Decode(custom)
	c.Overdue = c.DueAt != nil && c.Status != CapaClosed && c.Status != CapaCancelled && s.now().After(*c.DueAt)
	c.NCs = []Ref{}
	return &c, nil
}

// CapaFilter narrows a list of CAPA.
type CapaFilter struct {
	Status  []string
	OwnerID int
	NCID    int64
	Overdue bool
	Query   string
	Limit   int
	// Cursor continues the list after a page.
	Cursor string
}

// ListCAPA lists CAPA, newest first, with their NCs.
func (s *Store) ListCAPA(ctx context.Context, org int, f *CapaFilter) ([]CAPA, error) {
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 300
	}
	args := []interface{}{org}
	where := []string{"c.org_id = $1"}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if len(f.Status) > 0 {
		add("c.status = ANY(?)", pq.Array(f.Status))
	}
	if f.OwnerID > 0 {
		add("(c.owner_id = ? OR EXISTS (SELECT 1 FROM quality_capa_actions x WHERE x.capa_id = c.id AND x.owner_id = $"+strconv.Itoa(len(args)+1)+"))", f.OwnerID)
	}
	if f.NCID > 0 {
		add("EXISTS (SELECT 1 FROM quality_capa_nc x WHERE x.capa_id = c.id AND x.nc_id = ?)", f.NCID)
	}
	if f.Overdue {
		add("c.due_at < ? AND c.status NOT IN ('closed','cancelled')", s.now())
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		add("(c.number ILIKE '%' || ? || '%' OR c.title ILIKE '%' || $"+strconv.Itoa(len(args)+1)+" || '%')", q)
	}
	if f.Cursor != "" {
		at, id, ok := pagecursor.Decode(f.Cursor)
		if !ok {
			return nil, invalid("cursor: not one this list gave")
		}
		args = append(args, at, id)
		where = append(where, "(c.created_at, c.id) < ($"+strconv.Itoa(len(args)-1)+", $"+strconv.Itoa(len(args))+")")
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+capaCols+capaFrom+` WHERE `+strings.Join(where, " AND ")+
		` ORDER BY c.created_at DESC, c.id DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CAPA{}
	ids := []int64{}
	for rows.Next() {
		c, serr := s.scanCAPA(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *c)
		ids = append(ids, c.ID)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	refs, err := s.capaNCs(ctx, org, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if r, ok := refs[out[i].ID]; ok {
			out[i].NCs = r
		}
	}
	return out, nil
}

func (s *Store) capaNCs(ctx context.Context, org int, ids []int64) (map[int64][]Ref, error) {
	out := map[int64][]Ref{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT x.capa_id, n.id, n.number, n.title, n.status FROM quality_capa_nc x
		JOIN quality_nc n ON n.id = x.nc_id WHERE x.capa_id = ANY($1) AND n.org_id = $2 ORDER BY n.id`, pq.Array(ids), org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var r Ref
		if err := rows.Scan(&id, &r.ID, &r.Number, &r.Title, &r.Status); err != nil {
			return nil, err
		}
		out[id] = append(out[id], r)
	}
	return out, rows.Err()
}

// GetCAPA reads one CAPA with its NCs, actions and attachments.
func (s *Store) GetCAPA(ctx context.Context, org int, id int64) (*CAPA, error) {
	c, err := s.scanCAPA(s.DB.QueryRowContext(ctx, `SELECT `+capaCols+capaFrom+` WHERE c.id = $1 AND c.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	refs, err := s.capaNCs(ctx, org, []int64{id})
	if err != nil {
		return nil, err
	}
	if r := refs[id]; r != nil {
		c.NCs = r
	}
	if c.Actions, err = s.actions(ctx, org, id); err != nil {
		return nil, err
	}
	if c.Attachments, err = s.ListAttachments(ctx, org, "capa", id); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) actions(ctx context.Context, org int, capa int64) ([]CapaAction, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT a.id, a.capa_id, a.kind, a.description, a.owner_id, COALESCE(NULLIF(u.full_name, ''), u.username, ''),
		a.due_at, a.status, a.evidence, a.done_by, a.done_at, a.created_at FROM quality_capa_actions a LEFT JOIN users u ON u.id = a.owner_id
		WHERE a.capa_id = $1 AND a.org_id = $2 ORDER BY CASE a.kind WHEN 'containment' THEN 0 WHEN 'corrective' THEN 1 ELSE 2 END, a.id`, capa, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CapaAction{}
	for rows.Next() {
		var a CapaAction
		var owner sql.NullInt64
		var due, done sql.NullTime
		if err = rows.Scan(&a.ID, &a.CapaID, &a.Kind, &a.Description, &owner, &a.Owner, &due, &a.Status, &a.Evidence, &a.DoneBy, &done, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.OwnerID, a.DueAt, a.DoneAt = intPtr(owner), timePtr(due), timePtr(done)
		a.Overdue = a.DueAt != nil && a.Status == "open" && s.now().After(*a.DueAt)
		out = append(out, a)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Attachments, err = s.ListAttachments(ctx, org, "action", out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// CapaInput opens or changes a CAPA (nil leaves a field as it is).
type CapaInput struct {
	Title             *string                `json:"title"`
	Kind              *string                `json:"kind"`
	Problem           *string                `json:"problem"`
	Team              []string               `json:"team"`
	Containment       *string                `json:"containment"`
	Whys              []Why                  `json:"whys"`
	Ishikawa          map[string][]string    `json:"ishikawa"`
	RootCause         *string                `json:"root_cause"`
	OwnerID           *int                   `json:"owner_id"`
	DueAt             *time.Time             `json:"due_at"`
	EffectivenessDays *int                   `json:"effectiveness_days"`
	Recognition       *string                `json:"recognition"`
	NCIDs             []int64                `json:"nc_ids"`
	Custom            map[string]interface{} `json:"custom"`
}

func checkCapaText(in *CapaInput, creating bool) error {
	if creating || in.Title != nil {
		if t := str(in.Title); t == "" || len(t) > 200 {
			return invalid("title: 1 to 200 characters")
		}
	}
	if in.Kind != nil && *in.Kind != "corrective" && *in.Kind != "preventive" {
		return invalid("kind: corrective or preventive")
	}
	for _, p := range []*string{in.Problem, in.Containment, in.RootCause, in.Recognition} {
		if len(str(p)) > 5000 {
			return invalid("problem, containment, root cause and recognition: at most 5000 characters")
		}
	}
	if len(in.Team) > 30 {
		return invalid("team: at most 30 people")
	}
	for _, m := range in.Team {
		if len(m) > 120 {
			return invalid("team: at most 120 characters a name")
		}
	}
	if in.EffectivenessDays != nil && (*in.EffectivenessDays < 0 || *in.EffectivenessDays > 730) {
		return invalid("effectiveness_days: 0 to 730")
	}
	if len(in.NCIDs) > 100 {
		return invalid("nc_ids: at most 100")
	}
	return nil
}

// CreateCAPA opens a CAPA, from one or many NCs or on its own (a
// preventive one).
//
//nolint:gocyclo // one check per discipline
func (s *Store) CreateCAPA(ctx context.Context, org int, in *CapaInput, by Actor) (*CAPA, error) {
	if !by.Manager {
		return nil, ErrForbidden
	}
	if err := checkCapaText(in, true); err != nil {
		return nil, err
	}
	if err := s.checkUser(ctx, org, in.OwnerID); err != nil {
		return nil, err
	}
	whys, err := CheckWhys(in.Whys)
	if err != nil {
		return nil, invalid("%v", err)
	}
	fish, err := CheckIshikawa(in.Ishikawa)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if err = s.checkNCs(ctx, org, in.NCIDs); err != nil {
		return nil, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	custom, err := s.Fields().Check(ctx, org, EntityCAPA, customfields.Write{Actor: actorOr(by.CF), Creating: true, State: CapaOpen, Input: in.Custom})
	if err != nil {
		return nil, err
	}
	kind := "corrective"
	if in.Kind != nil {
		kind = *in.Kind
	}
	eff := st.EffectivenessDays
	if in.EffectivenessDays != nil {
		eff = *in.EffectivenessDays
	}
	team := in.Team
	if team == nil {
		team = []string{}
	}
	teamJ, _ := json.Marshal(team)
	whysJ, _ := json.Marshal(whys)
	fishJ, _ := json.Marshal(fish)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	number, err := nextNumber(ctx, tx, "quality_capa", "CAPA", org, s.now())
	if err != nil {
		return nil, err
	}
	var id int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO quality_capa (org_id, number, title, kind, problem, team, containment, whys, ishikawa,
		root_cause, owner_id, due_at, effectiveness_days, recognition, created_by, custom)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING id`,
		org, number, str(in.Title), kind, str(in.Problem), teamJ, str(in.Containment), whysJ, fishJ, str(in.RootCause), in.OwnerID,
		nullTime(in.DueAt), eff, str(in.Recognition), by.Name, customfields.Encode(custom)).Scan(&id); err != nil {
		return nil, err
	}
	for _, nc := range in.NCIDs {
		if _, err = tx.ExecContext(ctx, `INSERT INTO quality_capa_nc (capa_id, nc_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, nc); err != nil {
			return nil, err
		}
		if err = ncEvent(ctx, tx, org, nc, by.Name, "capa", "", "", number, map[string]interface{}{"capa_id": id}); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	c, err := s.GetCAPA(ctx, org, id)
	if err == nil && c.OwnerID != nil && *c.OwnerID != by.UserID {
		s.notify(ctx, org, []int{*c.OwnerID}, fmt.Sprintf("%s: %s", c.Number, c.Title),
			fmt.Sprintf("Ti è stata assegnata la CAPA %s (%s), scadenza %s.", c.Number, c.Title, dueText(c.DueAt)), capaLink(c.ID))
	}
	return c, err
}

func (s *Store) checkNCs(ctx context.Context, org int, ids []int64) error {
	for _, id := range ids {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM quality_nc WHERE id = $1 AND org_id = $2)`, id, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return invalid("NC %d is not an NC of this organization", id)
		}
	}
	return nil
}

func canEditCapa(c *CAPA, by Actor) bool {
	return by.Manager || (c.OwnerID != nil && *c.OwnerID == by.UserID)
}

// UpdateCAPA changes a CAPA's content: the 8D disciplines, the owner, the
// due date, its NCs. A closed or cancelled CAPA is not changed.
//
//nolint:gocyclo // nil leaves each field as it is
func (s *Store) UpdateCAPA(ctx context.Context, org int, id int64, in *CapaInput, by Actor) (*CAPA, error) {
	cur, err := s.GetCAPA(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if !canEditCapa(cur, by) {
		return nil, ErrForbidden
	}
	if cur.Status == CapaClosed || cur.Status == CapaCancelled {
		return nil, invalid("a %s CAPA cannot be changed", cur.Status)
	}
	if !by.Manager && (in.OwnerID != nil || in.DueAt != nil) {
		return nil, ErrForbidden
	}
	if err = checkCapaText(in, false); err != nil {
		return nil, err
	}
	if err = s.checkUser(ctx, org, in.OwnerID); err != nil {
		return nil, err
	}
	if err = s.checkNCs(ctx, org, in.NCIDs); err != nil {
		return nil, err
	}
	whys, fish, team := cur.Whys, cur.Ishikawa, cur.Team
	if in.Whys != nil {
		if whys, err = CheckWhys(in.Whys); err != nil {
			return nil, invalid("%v", err)
		}
	}
	if in.Ishikawa != nil {
		if fish, err = CheckIshikawa(in.Ishikawa); err != nil {
			return nil, invalid("%v", err)
		}
	}
	if in.Team != nil {
		team = in.Team
	}
	custom := cur.Custom
	if in.Custom != nil {
		if custom, err = s.Fields().Check(ctx, org, EntityCAPA, customfields.Write{Actor: actorOr(by.CF), State: cur.Status,
			Current: cur.Custom, Input: in.Custom}); err != nil {
			return nil, err
		}
	}
	pick := func(p *string, cur string) string {
		if p == nil {
			return cur
		}
		return str(p)
	}
	kind, owner, due, eff := cur.Kind, cur.OwnerID, cur.DueAt, cur.EffectivenessDays
	if in.Kind != nil {
		kind = *in.Kind
	}
	if in.OwnerID != nil {
		owner = in.OwnerID
	}
	if in.DueAt != nil {
		due = in.DueAt
	}
	if in.EffectivenessDays != nil {
		eff = *in.EffectivenessDays
	}
	teamJ, _ := json.Marshal(team)
	whysJ, _ := json.Marshal(whys)
	fishJ, _ := json.Marshal(fish)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE quality_capa SET title=$3, kind=$4, problem=$5, team=$6, containment=$7, whys=$8, ishikawa=$9,
		root_cause=$10, owner_id=$11, due_at=$12, effectiveness_days=$13, recognition=$14, custom=$15, updated_at=NOW(),
		notified_due_at = CASE WHEN $12::timestamptz IS DISTINCT FROM due_at THEN NULL ELSE notified_due_at END,
		escalated_at = CASE WHEN $12::timestamptz IS DISTINCT FROM due_at THEN NULL ELSE escalated_at END
		WHERE id = $1 AND org_id = $2`, id, org, pick(in.Title, cur.Title), kind, pick(in.Problem, cur.Problem), teamJ,
		pick(in.Containment, cur.Containment), whysJ, fishJ, pick(in.RootCause, cur.RootCause), owner, nullTime(due), eff,
		pick(in.Recognition, cur.Recognition), customfields.Encode(custom)); err != nil {
		return nil, err
	}
	if in.NCIDs != nil {
		if _, err = tx.ExecContext(ctx, `DELETE FROM quality_capa_nc WHERE capa_id = $1 AND NOT (nc_id = ANY($2))`, id, pq.Array(in.NCIDs)); err != nil {
			return nil, err
		}
		for _, nc := range in.NCIDs {
			res, ierr := tx.ExecContext(ctx, `INSERT INTO quality_capa_nc (capa_id, nc_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, nc)
			if ierr != nil {
				return nil, ierr
			}
			if n, _ := res.RowsAffected(); n > 0 {
				if err = ncEvent(ctx, tx, org, nc, by.Name, "capa", "", "", cur.Number, map[string]interface{}{"capa_id": id}); err != nil {
					return nil, err
				}
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	c, err := s.GetCAPA(ctx, org, id)
	if err == nil && owner != nil && (cur.OwnerID == nil || *cur.OwnerID != *owner) && *owner != by.UserID {
		s.notify(ctx, org, []int{*owner}, fmt.Sprintf("%s: %s", c.Number, c.Title),
			fmt.Sprintf("Ti è stata assegnata la CAPA %s (%s), scadenza %s.", c.Number, c.Title, dueText(c.DueAt)), capaLink(c.ID))
	}
	return c, err
}

// CapaActInput is a transition of a CAPA.
type CapaActInput struct {
	Action string `json:"action"`
	// Result and Notes of the effectiveness check.
	Result string `json:"result"`
	Notes  string `json:"notes"`
	// SignatureID is the electronic signature of the closing.
	SignatureID *int64 `json:"-"`
}

// ActCAPA moves a CAPA through its disciplines.
func (s *Store) ActCAPA(ctx context.Context, org int, id int64, in *CapaActInput, by Actor) (*CAPA, error) {
	cur, err := s.GetCAPA(ctx, org, id)
	if err != nil {
		return nil, err
	}
	switch in.Action {
	case CapaActClose, CapaActCancel:
		if !by.Manager {
			return nil, ErrForbidden
		}
	default:
		if !canEditCapa(cur, by) {
			return nil, ErrForbidden
		}
	}
	if len(in.Notes) > 2000 {
		return nil, invalid("notes: at most 2000 characters")
	}
	now := s.now()
	state := &CapaState{Status: cur.Status, RootCause: cur.RootCause, OpenActions: cur.ActionsOpen, DoneActions: cur.ActionsDone,
		Result: cur.EffectivenessResult, ResultToApply: in.Result,
		EffectiveDue: cur.EffectivenessDueAt == nil || !now.Before(*cur.EffectivenessDueAt)}
	to, err := NextCAPA(state, in.Action)
	if err != nil {
		return nil, invalid("%v", err)
	}
	switch in.Action {
	case CapaActVerify:
		due := now.Add(time.Duration(cur.EffectivenessDays) * 24 * time.Hour)
		_, err = s.DB.ExecContext(ctx, `UPDATE quality_capa SET status = $3, effectiveness_due_at = $4, effectiveness_result = '',
			effectiveness_notified_at = NULL, updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org, to, due)
	case CapaActEffectiveness:
		_, err = s.DB.ExecContext(ctx, `UPDATE quality_capa SET status = $3, effectiveness_result = $4, effectiveness_notes = $5,
			effectiveness_by = $6, effectiveness_at = NOW(), updated_at = NOW() WHERE id = $1 AND org_id = $2`,
			id, org, to, in.Result, strings.TrimSpace(in.Notes), by.Name)
	case CapaActClose:
		_, err = s.DB.ExecContext(ctx, `UPDATE quality_capa SET status = $3, closed_by = $4, closed_at = NOW(), close_signature_id = $5,
			updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org, to, by.Name, in.SignatureID)
	default:
		_, err = s.DB.ExecContext(ctx, `UPDATE quality_capa SET status = $3, updated_at = NOW() WHERE id = $1 AND org_id = $2`, id, org, to)
	}
	if err != nil {
		return nil, err
	}
	return s.GetCAPA(ctx, org, id)
}

// ActionInput adds or changes an action of a CAPA.
type ActionInput struct {
	Kind        *string    `json:"kind"`
	Description *string    `json:"description"`
	OwnerID     *int       `json:"owner_id"`
	DueAt       *time.Time `json:"due_at"`
	Status      *string    `json:"status"`
	Evidence    *string    `json:"evidence"`
}

// SaveAction adds (aid 0) or changes an action. The action's owner may
// complete it (status done, with its evidence); the rest is the CAPA's.
//
//nolint:gocyclo // who may change what of an action, field by field
func (s *Store) SaveAction(ctx context.Context, org int, capa, aid int64, in *ActionInput, by Actor) (*CapaAction, error) {
	c, err := s.GetCAPA(ctx, org, capa)
	if err != nil {
		return nil, err
	}
	if c.Status == CapaClosed || c.Status == CapaCancelled {
		return nil, invalid("a %s CAPA cannot be changed", c.Status)
	}
	var cur *CapaAction
	for i := range c.Actions {
		if c.Actions[i].ID == aid {
			cur = &c.Actions[i]
		}
	}
	if aid > 0 && cur == nil {
		return nil, ErrNotFound
	}
	ownerOfAction := cur != nil && cur.OwnerID != nil && *cur.OwnerID == by.UserID
	onlyItsState := in.Kind == nil && in.Description == nil && in.OwnerID == nil && in.DueAt == nil
	if !canEditCapa(c, by) && (!ownerOfAction || !onlyItsState) {
		return nil, ErrForbidden
	}
	if err = s.checkUser(ctx, org, in.OwnerID); err != nil {
		return nil, err
	}
	if in.Kind != nil && *in.Kind != "containment" && *in.Kind != "corrective" && *in.Kind != "preventive" {
		return nil, invalid("kind: containment, corrective or preventive")
	}
	if in.Description != nil && (strings.TrimSpace(*in.Description) == "" || len(*in.Description) > 2000) {
		return nil, invalid("description: 1 to 2000 characters")
	}
	if in.Evidence != nil && len(*in.Evidence) > 5000 {
		return nil, invalid("evidence: at most 5000 characters")
	}
	if in.Status != nil && *in.Status != "open" && *in.Status != "done" && *in.Status != "cancelled" {
		return nil, invalid("status: open, done or cancelled")
	}
	if aid == 0 {
		if in.Kind == nil || in.Description == nil {
			return nil, invalid("kind and description are needed")
		}
		if err = s.DB.QueryRowContext(ctx, `INSERT INTO quality_capa_actions (capa_id, org_id, kind, description, owner_id, due_at, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, capa, org, *in.Kind, strings.TrimSpace(*in.Description), in.OwnerID,
			nullTime(in.DueAt), by.Name).Scan(&aid); err != nil {
			return nil, err
		}
		if in.OwnerID != nil && *in.OwnerID != by.UserID {
			s.notify(ctx, org, []int{*in.OwnerID}, fmt.Sprintf("%s: nuova azione", c.Number),
				fmt.Sprintf("Ti è stata assegnata un'azione della CAPA %s: %s (scadenza %s).", c.Number, strings.TrimSpace(*in.Description), dueText(in.DueAt)),
				capaLink(c.ID))
		}
	} else {
		kind, desc, owner, due, status, evidence := cur.Kind, cur.Description, cur.OwnerID, cur.DueAt, cur.Status, cur.Evidence
		if in.Kind != nil {
			kind = *in.Kind
		}
		if in.Description != nil {
			desc = strings.TrimSpace(*in.Description)
		}
		if in.OwnerID != nil {
			owner = in.OwnerID
		}
		if in.DueAt != nil {
			due = in.DueAt
		}
		if in.Evidence != nil {
			evidence = strings.TrimSpace(*in.Evidence)
		}
		if in.Status != nil {
			status = *in.Status
		}
		if status == "done" && cur.Status != "done" && evidence == "" {
			if n, _ := s.ListAttachments(ctx, org, "action", aid); len(n) == 0 {
				return nil, invalid("an action is done with its evidence: describe what was done or attach it")
			}
		}
		doneBy, doneAt := cur.DoneBy, cur.DoneAt
		if status == "done" && cur.Status != "done" {
			doneBy = by.Name
			t := s.now()
			doneAt = &t
		} else if status != "done" {
			doneBy, doneAt = "", nil
		}
		if _, err = s.DB.ExecContext(ctx, `UPDATE quality_capa_actions SET kind=$3, description=$4, owner_id=$5, due_at=$6, status=$7,
			evidence=$8, done_by=$9, done_at=$10,
			notified_due_at = CASE WHEN $6::timestamptz IS DISTINCT FROM due_at THEN NULL ELSE notified_due_at END,
			escalated_at = CASE WHEN $6::timestamptz IS DISTINCT FROM due_at THEN NULL ELSE escalated_at END
			WHERE id = $1 AND org_id = $2`, aid, org, kind, desc, owner, nullTime(due), status, evidence, doneBy, nullTime(doneAt)); err != nil {
			return nil, err
		}
	}
	list, err := s.actions(ctx, org, capa)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == aid {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteAction removes an action (the CAPA's manager or owner).
func (s *Store) DeleteAction(ctx context.Context, org int, capa, aid int64, by Actor) error {
	c, err := s.GetCAPA(ctx, org, capa)
	if err != nil {
		return err
	}
	if !canEditCapa(c, by) {
		return ErrForbidden
	}
	if c.Status == CapaClosed || c.Status == CapaCancelled {
		return invalid("a %s CAPA cannot be changed", c.Status)
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM quality_capa_actions WHERE id = $1 AND capa_id = $2 AND org_id = $3`, aid, capa, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM quality_attachments WHERE org_id = $1 AND entity = 'action' AND record_id = $2`, org, aid)
	return nil
}
