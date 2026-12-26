// Package mesroles is who has a role in the quality and labor modules
// besides the organization's administrators (docs/modules/QUALITY_NC.md,
// docs/modules/LABOR.md):
//
//   - quality_manager: disposes non-conformities, runs CAPA, keeps the
//     defect catalog;
//   - labor_supervisor: sees and corrects the labor entries of an area (or
//     of the whole organization, without an area);
//   - production_manager: orders and stops of an area: creates, corrects,
//     cancels, closes (docs/modules/MES.md);
//   - planner: creates, changes and cancels the orders of an area;
//   - production_viewer: reads the orders and the stops of an area, touches
//     none.
//
// The administrators of an organization have every role everywhere. The
// rows live in mes_user_roles; every query filters on the organization.
package mesroles

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Roles.
const (
	QualityManager  = "quality_manager"
	LaborSupervisor = "labor_supervisor"

	ProductionManager = "production_manager"
	Planner           = "planner"
	ProductionViewer  = "production_viewer"
)

// Valid reports whether r is a role.
func Valid(r string) bool { return r == QualityManager || r == LaborSupervisor || Production(r) }

// Production reports whether r is a role on orders and stops.
func Production(r string) bool {
	return r == ProductionManager || r == Planner || r == ProductionViewer
}

// Assignment is one role of one user, over an area or the organization.
type Assignment struct {
	ID       int    `json:"id"`
	UserID   int    `json:"user_id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	AreaID   *int   `json:"area_id,omitempty"`
	Area     string `json:"area,omitempty"`
}

// Scope is what a user may see of a role: everything (an administrator,
// or the role without an area), some areas, or nothing.
type Scope struct {
	All   bool  `json:"all"`
	Areas []int `json:"areas"`
}

// Any reports whether the scope reaches anything.
func (s Scope) Any() bool { return s.All || len(s.Areas) > 0 }

// Covers reports whether an area is in the scope (an entry without an area
// only for the whole organization).
func (s Scope) Covers(area *int) bool {
	if s.All {
		return true
	}
	if area == nil {
		return false
	}
	for _, a := range s.Areas {
		if a == *area {
			return true
		}
	}
	return false
}

// ScopeOf reads a user's scope for a role; admin is the organization's
// administrator (every role, everywhere).
func ScopeOf(ctx context.Context, db *sql.DB, org, userID int, role string, admin bool) (Scope, error) {
	if admin {
		return Scope{All: true}, nil
	}
	if userID <= 0 {
		return Scope{}, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT area_id FROM mes_user_roles WHERE org_id = $1 AND user_id = $2 AND role = $3`, org, userID, role)
	if err != nil {
		return Scope{}, err
	}
	defer func() { _ = rows.Close() }()
	s := Scope{Areas: []int{}}
	for rows.Next() {
		var a sql.NullInt64
		if err := rows.Scan(&a); err != nil {
			return Scope{}, err
		}
		if !a.Valid {
			s.All = true
		} else {
			s.Areas = append(s.Areas, int(a.Int64))
		}
	}
	return s, rows.Err()
}

// Has reports whether a user has a role anywhere in the organization.
func Has(ctx context.Context, db *sql.DB, org, userID int, role string, admin bool) bool {
	s, err := ScopeOf(ctx, db, org, userID, role, admin)
	return err == nil && s.Any()
}

// List lists the organization's assignments (one role, or all).
func List(ctx context.Context, db *sql.DB, org int, role string) ([]Assignment, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.id, r.user_id, u.username, COALESCE(NULLIF(u.full_name, ''), u.username), r.role,
		r.area_id, COALESCE(a.name, '')
		FROM mes_user_roles r JOIN users u ON u.id = r.user_id LEFT JOIN areas a ON a.id = r.area_id
		WHERE r.org_id = $1 AND ($2 = '' OR r.role = $2) ORDER BY r.role, u.username, a.name`, org, role)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Assignment{}
	for rows.Next() {
		var x Assignment
		var area sql.NullInt64
		if err := rows.Scan(&x.ID, &x.UserID, &x.Username, &x.Name, &x.Role, &area, &x.Area); err != nil {
			return nil, err
		}
		if area.Valid {
			v := int(area.Int64)
			x.AreaID = &v
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ErrInvalid is an assignment refused (unknown role, a user or an area of
// another organization).
var ErrInvalid = errors.New("invalid")

// Add gives a user a role (idempotent).
func Add(ctx context.Context, db *sql.DB, org, userID int, role string, area *int) (int, error) {
	if !Valid(role) {
		return 0, fmt.Errorf("%w: unknown role", ErrInvalid)
	}
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND org_id = $2)`, userID, org).Scan(&ok); err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("%w: user %d is not a user of this organization", ErrInvalid, userID)
	}
	if area != nil {
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM areas a JOIN sites s ON s.id = a.site_id
			WHERE a.id = $1 AND s.org_id = $2)`, *area, org).Scan(&ok); err != nil {
			return 0, err
		}
		if !ok {
			return 0, fmt.Errorf("%w: area %d is not an area of this organization", ErrInvalid, *area)
		}
	}
	var id int
	err := db.QueryRowContext(ctx, `INSERT INTO mes_user_roles (org_id, user_id, role, area_id) VALUES ($1,$2,$3,$4)
		ON CONFLICT (org_id, user_id, role, COALESCE(area_id, 0)) DO UPDATE SET role = EXCLUDED.role RETURNING id`,
		org, userID, role, area).Scan(&id)
	return id, err
}

// Remove takes an assignment away.
func Remove(ctx context.Context, db *sql.DB, org, id int) (bool, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM mes_user_roles WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Users lists the users of a role in the organization, administrators
// included: who an escalation reaches.
func Users(ctx context.Context, db *sql.DB, org int, role string) ([]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT id FROM (
		SELECT user_id AS id FROM mes_user_roles WHERE org_id = $1 AND role = $2
		UNION SELECT id FROM users WHERE org_id = $1 AND role = 'admin') x ORDER BY id`, org, role)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
