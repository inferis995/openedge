package mesroles

import (
	"context"
	"database/sql"

	"github.com/lib/pq"
)

// Level is what somebody asks to do on orders and stops.
type Level int

const (
	// Operate: start, pause, complete, enter pieces, justify a stop. Every
	// member of the organization, the read-only ones excepted.
	Operate Level = iota
	// Plan: create, change, cancel, take back an order. Planners and
	// production managers.
	Plan
	// Manage: close an order, take back an operation, correct a stop.
	// Production managers.
	Manage
)

// Access is what a user may do on the orders and the stops of an
// organization, each role over its areas.
type Access struct {
	Manager  Scope `json:"manager"`
	Planner  Scope `json:"planner"`
	ReadOnly Scope `json:"read_only"`
}

// AccessOf reads a user's access; admin is the organization's administrator.
// The planners named in the scheduling settings are planners here too.
func AccessOf(ctx context.Context, db *sql.DB, org, userID int, admin bool) (Access, error) {
	none := Scope{Areas: []int{}}
	if admin {
		return Access{Manager: Scope{All: true, Areas: []int{}}, Planner: Scope{All: true, Areas: []int{}}, ReadOnly: none}, nil
	}
	a := Access{Manager: none, Planner: none, ReadOnly: none}
	for _, r := range []struct {
		role string
		to   *Scope
	}{{ProductionManager, &a.Manager}, {Planner, &a.Planner}, {ProductionViewer, &a.ReadOnly}} {
		s, err := ScopeOf(ctx, db, org, userID, r.role, false)
		if err != nil {
			return Access{}, err
		}
		if s.Areas == nil {
			s.Areas = []int{}
		}
		*r.to = s
	}
	if !a.Planner.All && userID > 0 {
		// Without the scheduling module's row nobody is named there.
		_ = db.QueryRowContext(ctx, `SELECT $2 = ANY(planners) FROM sched_settings WHERE org_id = $1`, org, userID).Scan(&a.Planner.All)
	}
	return a, nil
}

// May reports whether the user may do something on what is in these areas
// (an order is where its machine and its operations' machines are; none: only
// a role over the whole organization reaches it).
func (a *Access) May(l Level, areas []int) bool {
	manages := a.Manager.reaches(areas)
	switch l {
	case Manage:
		return manages
	case Plan:
		return manages || a.Planner.reaches(areas)
	default:
		return manages || !a.ReadOnly.reaches(areas)
	}
}

func (s Scope) reaches(areas []int) bool {
	if s.All {
		return true
	}
	for i := range areas {
		if s.Covers(&areas[i]) {
			return true
		}
	}
	return false
}

// OrderAreas are the areas of an order: its machine's and those of its
// operations.
func OrderAreas(ctx context.Context, db *sql.DB, org int, order int64) ([]int, error) {
	return areas(ctx, db, `SELECT DISTINCT a.area_id FROM assets a WHERE a.org_id = $1 AND a.area_id IS NOT NULL AND a.id IN (
		SELECT asset_id FROM production_orders WHERE id = $2 AND org_id = $1
		UNION SELECT asset_id FROM production_order_operations WHERE order_id = $2 AND org_id = $1)`, org, order)
}

// MachineAreas are the areas of some machines.
func MachineAreas(ctx context.Context, db *sql.DB, org int, assets ...int) ([]int, error) {
	return areas(ctx, db, `SELECT DISTINCT area_id FROM assets WHERE org_id = $1 AND area_id IS NOT NULL AND id = ANY($2)`, org, pq.Array(assets))
}

// StopAreas is the area of a stop's machine.
func StopAreas(ctx context.Context, db *sql.DB, org int, event int64) ([]int, error) {
	return areas(ctx, db, `SELECT a.area_id FROM downtime_events e JOIN assets a ON a.id = e.asset_id
		WHERE e.org_id = $1 AND e.id = $2 AND a.area_id IS NOT NULL`, org, event)
}

func areas(ctx context.Context, db *sql.DB, q string, args ...interface{}) ([]int, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
