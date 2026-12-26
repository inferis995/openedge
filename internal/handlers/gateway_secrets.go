package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The secrets of a gateway's connection are stored encrypted with a key of the
// gateway's own, the only one its driver is given (crypto.GatewayKey).

// newGatewayID is the id the next gateway will have: its secrets are encrypted
// before it is there.
func newGatewayID(ctx context.Context, db rowQuerier) (id int, err error) {
	err = db.QueryRowContext(ctx, `SELECT nextval(pg_get_serial_sequence('gateways', 'id'))`).Scan(&id)
	return id, err
}

// openConnection is a stored connection with its secrets readable, or which of
// them are not any more.
func openConnection(gateway int, stored models.ConnectionConfig) (models.ConnectionConfig, error) {
	plain, lost := stored.Open(crypto.GatewayKey(gateway))
	if len(lost) > 0 {
		return nil, errors.New(strings.Join(lost, ", ") + ": stored with another ENCRYPTION_KEY than the one in use, it cannot be read: enter it again")
	}
	return plain, nil
}
