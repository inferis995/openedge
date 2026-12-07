// Package orgzone reads the time zone of an organization and of its sites
// (organizations.timezone, sites.timezone: IANA names, NULL when not set).
//
// They are the last fallbacks before the server's own zone, wherever a
// module works out "a day", "a shift" or "a month" for an organization:
// reports (schedule → report site → report organization → site →
// organization → server), the energy days and the MES shifts and ERP
// imports. With neither set, nothing changes: the caller falls back to the
// server's zone as before.
package orgzone

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// MaxLen is the longest zone name accepted (the IANA database's longest is
// about 30 characters).
const MaxLen = 64

// Normalize checks an IANA zone name for an organization or a site and
// returns it trimmed. Empty is accepted: it clears the zone (back to the
// fallback). "Local" is refused, it names the server's zone, not a place.
func Normalize(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	if len(name) > MaxLen || strings.EqualFold(name, "local") {
		return "", fmt.Errorf("timezone %q is not an IANA time zone (e.g. Europe/Rome)", name)
	}
	if _, err := time.LoadLocation(name); err != nil {
		return "", fmt.Errorf("timezone %q is not an IANA time zone (e.g. Europe/Rome)", name)
	}
	return name, nil
}

// Querier is what the package reads with: a *sql.DB or a *sql.Tx.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Zones are the zone names of an organization and of its sites; empty
// where not set.
type Zones struct {
	Org   string
	Sites map[int]string
}

// Names lists, most specific first, the zone names that apply to a site of
// the organization (the site's, then the organization's), leaving out the
// unset ones. siteID 0 is the organization alone.
func (z Zones) Names(siteID int) []string {
	var out []string
	if s := z.Sites[siteID]; siteID > 0 && s != "" {
		out = append(out, s)
	}
	if z.Org != "" {
		out = append(out, z.Org)
	}
	return out
}

// Location is the first valid zone of Names(siteID), or fallback.
func (z Zones) Location(siteID int, fallback *time.Location) *time.Location {
	for _, n := range z.Names(siteID) {
		if loc, err := time.LoadLocation(n); err == nil {
			return loc
		}
	}
	return fallback
}

// Load reads the zones of an organization and of its sites. A database
// without the columns (an older schema, a test's own tables) reads as no
// zone set at all.
func Load(ctx context.Context, q Querier, orgID int) Zones {
	z := Zones{Sites: map[int]string{}}
	var org sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT timezone FROM organizations WHERE id = $1`, orgID).Scan(&org); err != nil {
		return z
	}
	z.Org = strings.TrimSpace(org.String)
	rows, err := q.QueryContext(ctx, `SELECT id, timezone FROM sites WHERE org_id = $1 AND timezone IS NOT NULL AND timezone <> ''`, orgID)
	if err != nil {
		return z
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var tz string
		if rows.Scan(&id, &tz) == nil {
			z.Sites[id] = strings.TrimSpace(tz)
		}
	}
	if rows.Err() != nil {
		return Zones{Org: z.Org, Sites: map[int]string{}}
	}
	return z
}
