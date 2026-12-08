package mes

import (
	"context"
	"database/sql"

	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// LaborTotals is the labor clocked on an order (operationID 0) or one of
// its operations, set by the labor module (internal/labor) when it is
// built in; nil leaves the confirmations without labor. It answers nil for
// an organization without the module.
var LaborTotals func(ctx context.Context, db *sql.DB, org int, orderID, operationID int64) *erp.Labor

// laborOf is the labor a confirmation carries (the mapping decides
// whether it is written).
func (s *Store) laborOf(ctx context.Context, org int, orderID, operationID int64) *erp.Labor {
	if LaborTotals == nil {
		return nil
	}
	return LaborTotals(ctx, s.DB, org, orderID, operationID)
}
