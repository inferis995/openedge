package plantscope

import (
	"context"

	"github.com/lib/pq"
)

// freed are the accounts whose last limit goes with some sites ($1) and areas
// ($2). The rows of user_sites and user_areas go with what they name, and an
// account with none left has no limit at all.
const freed = `
	SELECT ARRAY(SELECT u.username FROM users u
	 WHERE (EXISTS (SELECT 1 FROM user_sites x WHERE x.user_id = u.id)
	        AND NOT EXISTS (SELECT 1 FROM user_sites x WHERE x.user_id = u.id AND x.site_id <> ALL($1)))
	    OR (EXISTS (SELECT 1 FROM user_areas x WHERE x.user_id = u.id)
	        AND NOT EXISTS (SELECT 1 FROM user_areas x WHERE x.user_id = u.id AND x.area_id <> ALL($2)
	            AND x.area_id NOT IN (SELECT id FROM areas WHERE site_id = ANY($1))))
	 ORDER BY 1)`

// FreedWithoutSite answers the accounts that would see the whole organization,
// or more of it, if the site and its areas were deleted: they are limited to
// nothing else. The site stays until somebody says what they may see instead.
func FreedWithoutSite(ctx context.Context, db DB, site int) ([]string, error) {
	return freedWithout(ctx, db, []int64{int64(site)}, []int64{})
}

// FreedWithoutArea is FreedWithoutSite for an area.
func FreedWithoutArea(ctx context.Context, db DB, area int) ([]string, error) {
	return freedWithout(ctx, db, []int64{}, []int64{int64(area)})
}

func freedWithout(ctx context.Context, db DB, sites, areas []int64) ([]string, error) {
	var names []string
	err := db.QueryRowContext(ctx, freed, pq.Array(sites), pq.Array(areas)).Scan(pq.Array(&names))
	return names, err
}
