package nis2reg

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/nis2"
)

// Role groups of the training log.
const (
	GroupManagement = "management"
	GroupStaff      = "staff"
	GroupSpecialist = "specialist"
)

// Training is a course a person took.
type Training struct {
	ID int64 `json:"id"`
	// UserID is the platform's user, when the person is one; the name is
	// kept with the row either way.
	UserID     *int     `json:"user_id"`
	PersonName string   `json:"person_name"`
	RoleGroup  string   `json:"role_group"`
	Course     string   `json:"course"`
	Provider   string   `json:"provider"`
	HeldOn     string   `json:"held_on"`
	ExpiresOn  string   `json:"expires_on"`
	Hours      *float64 `json:"hours"`
	// Verified: how the learning was checked and with what result.
	Verified string `json:"verified"`
	Note     string `json:"note"`
	// Left: the person is no longer with the organization. The row stays,
	// out of the coverage and of the deadlines.
	Left      bool      `json:"left"`
	CreatedBy string    `json:"created_by"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	Files     []File    `json:"files"`
	Valid     bool      `json:"valid"` // not expired today
}

// person is the key that makes one person of the rows with the same user, or
// the same name.
func (t *Training) person() string {
	if t.UserID != nil {
		return "u" + itoa(int64(*t.UserID))
	}
	return "n" + strings.ToLower(strings.Join(strings.Fields(t.PersonName), " "))
}

// Trainings lists the log, newest first.
func (s *Store) Trainings(ctx context.Context, org int, a *Actor) ([]Training, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	return s.trainings(ctx, org, 0)
}

func (s *Store) trainings(ctx context.Context, org int, id int64) ([]Training, error) {
	//nolint:gosec // G202: fixed column names, no text from outside
	rows, err := s.DB.QueryContext(ctx, `SELECT t.id, t.user_id, t.person_name, t.role_group, t.course, t.provider, `+day("t.held_on")+`, `+day("t.expires_on")+`,
		t.hours, t.verified, t.note, t.left_org, t.created_by, t.updated_by, t.updated_at FROM nis2_training t WHERE t.org_id = $1 AND ($2 = 0 OR t.id = $2)
		ORDER BY t.held_on DESC, t.id DESC`, org, id)
	if err != nil {
		return nil, err
	}
	today := s.Today(ctx, org)
	out := []Training{}
	for rows.Next() {
		t := Training{Files: []File{}}
		if err = rows.Scan(&t.ID, &t.UserID, &t.PersonName, &t.RoleGroup, &t.Course, &t.Provider, &t.HeldOn, &t.ExpiresOn, &t.Hours, &t.Verified,
			&t.Note, &t.Left, &t.CreatedBy, &t.UpdatedBy, &t.UpdatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		t.Valid = t.ExpiresOn == "" || t.ExpiresOn >= today
		out = append(out, t)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	files, err := s.filesOf(ctx, org, ownerTraining)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if f := files[out[i].ID]; f != nil {
			out[i].Files = f
		}
	}
	return out, nil
}

// Training is one row of the log.
func (s *Store) Training(ctx context.Context, org int, id int64, a *Actor) (*Training, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	list, err := s.trainings(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nis2.ErrNotFound
	}
	return &list[0], nil
}

// TrainingInput writes a row of the log.
type TrainingInput struct {
	UserID     *int     `json:"user_id"`
	PersonName string   `json:"person_name"`
	RoleGroup  string   `json:"role_group"`
	Course     string   `json:"course"`
	Provider   string   `json:"provider"`
	HeldOn     string   `json:"held_on"`
	ExpiresOn  string   `json:"expires_on"`
	Hours      *float64 `json:"hours"`
	Verified   string   `json:"verified"`
	Note       string   `json:"note"`
	Left       bool     `json:"left"`
}

// Input is the row as an input: what a partial change starts from.
func (t *Training) Input() *TrainingInput {
	return &TrainingInput{UserID: t.UserID, PersonName: t.PersonName, RoleGroup: t.RoleGroup, Course: t.Course, Provider: t.Provider, HeldOn: t.HeldOn,
		ExpiresOn: t.ExpiresOn, Hours: t.Hours, Verified: t.Verified, Note: t.Note, Left: t.Left}
}

// SaveTraining adds (id 0) or changes a row of the log (managers).
//
//nolint:gocyclo // one check per field
func (s *Store) SaveTraining(ctx context.Context, org int, id int64, in *TrainingInput, a *Actor) (*Training, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	if in.UserID != nil && *in.UserID <= 0 {
		in.UserID = nil
	}
	if in.UserID != nil {
		names, err := s.names(ctx, org)
		if err != nil {
			return nil, err
		}
		if name, ok := names[*in.UserID]; ok {
			in.PersonName = name
		} else if cur, err := s.Training(ctx, org, id, a); err != nil || cur.UserID == nil || *cur.UserID != *in.UserID {
			return nil, invalid("user_id: not a user of this organization")
		} else {
			// The person left since: the row keeps the name it had.
			in.PersonName = cur.PersonName
		}
	}
	for _, f := range []struct {
		p    *string
		max  int
		name string
	}{{&in.PersonName, 200, "person_name"}, {&in.Course, 300, "course"}, {&in.Provider, 200, "provider"}, {&in.Verified, 500, "verified"}, {&in.Note, 2000, "note"}} {
		if err := text(f.p, f.max, f.name); err != nil {
			return nil, err
		}
	}
	if in.PersonName == "" {
		return nil, invalid("user_id or person_name: who took the course")
	}
	if in.Course == "" {
		return nil, invalid("course: required")
	}
	if !oneOf(in.RoleGroup, itemKeys(MustCatalog().RoleGroups)...) {
		return nil, invalid("role_group: %s", strings.Join(itemKeys(MustCatalog().RoleGroups), ", "))
	}
	if err := optDay(&in.HeldOn, "held_on"); err != nil {
		return nil, err
	}
	if in.HeldOn == "" {
		return nil, invalid("held_on: required")
	}
	if in.HeldOn > s.Today(ctx, org) {
		return nil, invalid("held_on: not in the future; the log is of the training done")
	}
	if err := optDay(&in.ExpiresOn, "expires_on"); err != nil {
		return nil, err
	}
	if in.ExpiresOn != "" && in.ExpiresOn < in.HeldOn {
		return nil, invalid("expires_on: before held_on")
	}
	if in.Hours != nil && (math.IsNaN(*in.Hours) || *in.Hours < 0 || *in.Hours > 2000) {
		return nil, invalid("hours: 0 to 2000")
	}
	var err error
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO nis2_training (org_id, user_id, person_name, role_group, course, provider, held_on, expires_on, hours, verified, note, left_org, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13) RETURNING id`, org, in.UserID, in.PersonName, in.RoleGroup, in.Course, in.Provider,
			in.HeldOn, null(in.ExpiresOn), in.Hours, in.Verified, in.Note, in.Left, a.Username).Scan(&id)
	} else {
		err = found(s.DB.ExecContext(ctx, `UPDATE nis2_training SET user_id = $3, person_name = $4, role_group = $5, course = $6, provider = $7, held_on = $8,
			expires_on = $9, hours = $10, verified = $11, note = $12, left_org = $13, updated_by = $14, updated_at = NOW() WHERE org_id = $1 AND id = $2`, org, id, in.UserID,
			in.PersonName, in.RoleGroup, in.Course, in.Provider, in.HeldOn, null(in.ExpiresOn), in.Hours, in.Verified, in.Note, in.Left, a.Username))
	}
	if err != nil {
		return nil, err
	}
	return s.Training(ctx, org, id, a)
}

// DeleteTraining removes a row entered by mistake, with its files (managers).
func (s *Store) DeleteTraining(ctx context.Context, org int, id int64, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_training WHERE org_id = $1 AND id = $2`, org, id))
}

// AddTrainingFile keeps a certificate or an attendance sheet (managers).
func (s *Store) AddTrainingFile(ctx context.Context, org int, id int64, filename string, data []byte, a *Actor) (*File, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	if _, err := s.Training(ctx, org, id, a); err != nil {
		return nil, err
	}
	return addFile(ctx, s.DB, org, ownerTraining, id, filename, data, a)
}

// TrainingFile reads a file of a row.
func (s *Store) TrainingFile(ctx context.Context, org int, id, fid int64, a *Actor) (*File, []byte, error) {
	if err := readable(a); err != nil {
		return nil, nil, err
	}
	return s.readFile(ctx, org, ownerTraining, id, fid)
}

// DeleteTrainingFile removes a file uploaded by mistake (managers).
func (s *Store) DeleteTrainingFile(ctx context.Context, org int, id, fid int64, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_register_files WHERE org_id = $1 AND training_id = $2 AND id = $3`, org, id, fid))
}

// GroupCoverage is the training of the people of a group.
type GroupCoverage struct {
	Group  string `json:"group"`
	Title  Text   `json:"title"`
	People int    `json:"people"` // with at least one course in the group
	Valid  int    `json:"valid"`  // of whom with one still valid
	// Expired are the names of the others.
	Expired []string `json:"expired"`
}

// Coverage says who has valid training.
type Coverage struct {
	Groups []GroupCoverage `json:"groups"`
	// Users of the platform, and those among them without valid training: the
	// log cannot know the people who are neither.
	Users   int      `json:"users"`
	Without []string `json:"without"`
}

// coverage works the summary out: pure, tested without a database.
func coverage(list []Training, users map[int]string) *Coverage {
	c := &Coverage{Groups: []GroupCoverage{}, Users: len(users), Without: []string{}}
	validUser := map[int]bool{}
	for _, g := range MustCatalog().RoleGroups {
		names, valid := map[string]string{}, map[string]bool{}
		for i := range list {
			t := &list[i]
			if t.Left {
				continue
			}
			if t.UserID != nil && t.Valid {
				validUser[*t.UserID] = true
			}
			if t.RoleGroup != g.Key {
				continue
			}
			p := t.person()
			if _, ok := names[p]; !ok {
				names[p] = t.PersonName
			}
			valid[p] = valid[p] || t.Valid
		}
		gc := GroupCoverage{Group: g.Key, Title: g.Title, People: len(names), Expired: []string{}}
		for p, name := range names {
			if valid[p] {
				gc.Valid++
			} else {
				gc.Expired = append(gc.Expired, name)
			}
		}
		sort.Strings(gc.Expired)
		c.Groups = append(c.Groups, gc)
	}
	for id, name := range users {
		if !validUser[id] {
			c.Without = append(c.Without, name)
		}
	}
	sort.Strings(c.Without)
	return c
}

// Coverage summarizes the log: who has valid training, by group.
func (s *Store) Coverage(ctx context.Context, org int, a *Actor) (*Coverage, error) {
	list, err := s.Trainings(ctx, org, a)
	if err != nil {
		return nil, err
	}
	users, err := s.names(ctx, org)
	if err != nil {
		return nil, err
	}
	return coverage(list, users), nil
}
