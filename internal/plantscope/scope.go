// Package plantscope keeps an account inside the sites and areas it was given.
//
// An administrator may limit a user to some sites, to some areas, or both
// (tables user_sites and user_areas). Such an account sees and commands only
// what is in there: the tags, the values, the history, the alarms and the
// commands of the gateways of those areas. An account with no limit, and a
// global administrator, sees everything its organization has, as before.
//
// The limit is enforced in one place rather than in every handler: the Guard
// runs right after authentication on every request (middleware.RequireAuth).
// For a limited account it checks what the request names, and takes out of the
// answer what belongs elsewhere; a route nobody classified is refused
// (routes.go). Handlers only take part where a query has a LIMIT or an
// aggregate, which cannot be corrected afterwards: they ask for the Scope with
// From and narrow the query with Areas.
package plantscope

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

// DB is what the package needs of a database handle.
type DB interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Scope is the part of the plant an account is limited to. A nil Scope means
// no limit: every method may be called on it.
type Scope struct {
	db     DB
	userID int
	sites  map[int]bool
	full   map[int]bool // the sites with every area of theirs
	areas  map[int]bool
	list   []int64 // the areas, sorted
}

// visible is what a user's limits add up to. No entry in one of the two
// tables means no limit of that kind, and the two narrow each other: "site
// Naples" and "area Filling" is the filling area of Naples. A site with no
// visible area is not shown to who is limited to areas.
const visible = `
	WITH u AS (SELECT id, org_id FROM users WHERE id = $1),
	l AS (SELECT EXISTS (SELECT 1 FROM user_sites WHERE user_id = $1) AS sites,
	             EXISTS (SELECT 1 FROM user_areas WHERE user_id = $1) AS areas),
	s AS (SELECT s.id FROM sites s, u, l WHERE s.org_id = u.org_id
	        AND (NOT l.sites OR s.id IN (SELECT site_id FROM user_sites WHERE user_id = $1))),
	a AS (SELECT a.id, a.site_id FROM areas a JOIN s ON s.id = a.site_id, l
	       WHERE NOT l.areas OR a.id IN (SELECT area_id FROM user_areas WHERE user_id = $1))
	SELECT u.org_id IS NOT NULL AND (l.sites OR l.areas),
	       ARRAY(SELECT s.id FROM s WHERE NOT l.areas OR s.id IN (SELECT site_id FROM a)),
	       ARRAY(SELECT s.id FROM s WHERE NOT EXISTS (SELECT 1 FROM areas x WHERE x.site_id = s.id AND x.id NOT IN (SELECT id FROM a))),
	       ARRAY(SELECT a.id FROM a ORDER BY a.id)
	FROM u, l`

// Load reads the limits of a user: nil when there are none.
func Load(ctx context.Context, db DB, userID int) (*Scope, error) {
	var limited bool
	var sites, full, areas pq.Int64Array
	err := db.QueryRowContext(ctx, visible, userID).Scan(&limited, &sites, &full, &areas)
	if errors.Is(err, sql.ErrNoRows) {
		// A user deleted since: RequireAuth refuses its token. Nothing to see.
		return &Scope{db: db, userID: userID}, nil
	}
	if err != nil {
		return nil, err
	}
	if !limited {
		return nil, nil
	}
	return &Scope{db: db, userID: userID, sites: set(sites), full: set(full), areas: set(areas), list: areas}, nil
}

func set(ids []int64) map[int]bool {
	m := make(map[int]bool, len(ids))
	for _, id := range ids {
		m[int(id)] = true
	}
	return m
}

// Limited reports whether the account is limited to a part of the plant.
func (s *Scope) Limited() bool { return s != nil }

// Area reports whether the account may see an area.
func (s *Scope) Area(id int) bool { return s == nil || s.areas[id] }

// Site reports whether the account may see a site.
func (s *Scope) Site(id int) bool { return s == nil || s.sites[id] }

// Areas is the condition that narrows a query to the account's areas, for the
// column holding the area: TRUE when there is no limit. The ids are inlined:
// they are integers read from the database, never text from the request, and
// the query's numbered parameters stay as they are.
func (s *Scope) Areas(col string) string {
	if s == nil {
		return "TRUE"
	}
	return in(col, s.list)
}

// Sites is Areas for a column holding a site.
func (s *Scope) Sites(col string) string {
	if s == nil {
		return "TRUE"
	}
	ids := make([]int64, 0, len(s.sites))
	for id := range s.sites {
		ids = append(ids, int64(id))
	}
	slices.Sort(ids)
	return in(col, ids)
}

// Tags is Areas for a column holding a tag.
func (s *Scope) Tags(col string) string {
	if s == nil {
		return "TRUE"
	}
	return col + " IN (SELECT pt.id FROM tags pt JOIN gateways pg ON pg.id = pt.gateway_id WHERE " + s.Areas("pg.area_id") + ")"
}

// Row is the condition on a row that names things of the plant in several
// columns, each of which may be empty: none of them may be somebody else's.
func (s *Scope) Row(areaCol, gatewayCol string, tagCols ...string) string {
	if s == nil {
		return "TRUE"
	}
	var conds []string
	or := func(col, cond string) { conds = append(conds, "("+col+" IS NULL OR "+cond+")") }
	if areaCol != "" {
		or(areaCol, s.Areas(areaCol))
	}
	if gatewayCol != "" {
		or(gatewayCol, gatewayCol+" IN (SELECT pg.id FROM gateways pg WHERE "+s.Areas("pg.area_id")+")")
	}
	for _, col := range tagCols {
		or(col, s.Tags(col))
	}
	return "(" + strings.Join(conds, " AND ") + ")"
}

// UserID is the limited account; 0 when there is no limit.
func (s *Scope) UserID() int {
	if s == nil {
		return 0
	}
	return s.userID
}

func in(col string, ids []int64) string {
	if len(ids) == 0 {
		return "FALSE"
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return col + " IN (" + strings.Join(parts, ",") + ")"
}

// Outside picks, among some tags, those the account may not see. A tag that
// does not exist is not among them.
func (s *Scope) Outside(ctx context.Context, tagIDs ...int) ([]int, error) {
	if s == nil || len(tagIDs) == 0 {
		return nil, nil
	}
	r := newRefs()
	for _, id := range tagIDs {
		r.add(Tag, id)
	}
	out, err := s.outside(ctx, r, false)
	if err != nil {
		return nil, err
	}
	var ids []int
	for id := range out[Tag] {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

// MaySee reports whether everything a stored object names is the account's:
// the row id of one of the Documents, or of the tags, gateways, areas and
// sites. For a handler that learns only by itself what a request is about. An
// object that does not exist is not refused: the handler answers for it.
func (s *Scope) MaySee(ctx context.Context, table string, id int) (bool, error) {
	if s == nil {
		return true, nil
	}
	r := newRefs()
	if err := s.addObject(ctx, table, id, r); err != nil {
		return false, err
	}
	out, err := s.outside(ctx, r, false)
	if err != nil {
		return false, err
	}
	return out.empty(), nil
}

// WholeSite reports whether the account may see every area of a site.
func (s *Scope) WholeSite(id int) bool { return s == nil || s.full[id] }

// TagIDs lists the tags the account may see; nil when there is no limit.
func (s *Scope) TagIDs(ctx context.Context) (map[int]bool, error) {
	if s == nil {
		return nil, nil
	}
	ids := map[int]bool{}
	if len(s.list) == 0 {
		return ids, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT t.id FROM tags t JOIN gateways g ON g.id = t.gateway_id WHERE g.area_id = ANY($1)`,
		pq.Array(s.list))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}
