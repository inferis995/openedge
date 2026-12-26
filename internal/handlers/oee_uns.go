package handlers

import (
	"context"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// ProfileNow is one OEE profile's figures over its window ending now: what
// core-api publishes, retained, on the namespace topic of the profile's
// machine (…/{machine}/_oee).
type ProfileNow struct {
	OrgID     int
	ProfileID int
	Name      string
	// TagIDs are the profile's produced, run-time and good tags, in that
	// order, those set: the first one's machine is the profile's.
	TagIDs   []int
	Snapshot OEESnapshot
}

// SnapshotsNow is every enabled profile of the organizations that have the
// OEE module on. OEE is a vertical module: an organization without it
// publishes nothing.
func (h *OEEHandler) SnapshotsNow(ctx context.Context) ([]ProfileNow, error) {
	now, err := h.linesOf(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	off := modules.OrgsWithout(ctx, h.db, modules.OEE)
	var out []ProfileNow
	for i := range now.profiles {
		p := &now.profiles[i]
		if off[p.OrgID] || p.OrgID <= 0 {
			continue
		}
		var ids []int
		for _, id := range []*int{p.ProducedTagID, p.RunTimeTagID, p.GoodTagID} {
			if id != nil && *id > 0 {
				ids = append(ids, *id)
			}
		}
		if len(ids) == 0 {
			continue // measures nothing: no machine to put it under
		}
		cfg := p.config()
		out = append(out, ProfileNow{OrgID: p.OrgID, ProfileID: p.ID, Name: p.Name, TagIDs: ids, Snapshot: cfg.live(&now.measures[i])})
	}
	return out, nil
}
