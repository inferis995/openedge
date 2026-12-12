package protocolserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// WriteTarget is the tag a protocol server's write goes to.
type WriteTarget struct {
	TagID     int
	GatewayID int
	Code      string
	DataType  string
}

// ErrWriteRefused: the configuration does not allow the write.
var ErrWriteRefused = errors.New("write refused")

// CheckWrite decides, from the database and not from what the
// service says, whether a protocol server may write this tag: the
// organization's server for that protocol is on with writes on, the tag is
// exposed writable on it, and the tag is the organization's.
func CheckWrite(ctx context.Context, db *sql.DB, req *WriteRequest) (WriteTarget, error) {
	var t WriteTarget
	s, err := LoadSettings(ctx, db, req.OrgID)
	if err != nil {
		return t, err
	}
	var on bool
	var column string
	switch req.Protocol {
	case ProtocolBACnet:
		on, column = s.BACnetEnabled && s.BACnetWrites, "p.bacnet_enabled"
	case ProtocolOPCUA:
		on, column = s.OPCUAEnabled && s.OPCUAWrites, "p.opcua_enabled"
	default:
		return t, fmt.Errorf("%w: unknown protocol %q", ErrWriteRefused, req.Protocol)
	}
	if !on {
		return t, fmt.Errorf("%w: writes over %s are off for this organization", ErrWriteRefused, req.Protocol)
	}
	err = db.QueryRowContext(ctx, `
		SELECT t.id, t.gateway_id, t.code, t.data_type
		FROM protocol_server_points p
		JOIN tags t ON t.id = p.tag_id
		JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE p.org_id = $1 AND s.org_id = $1 AND p.tag_id = $2 AND p.writable AND `+column,
		req.OrgID, req.TagID).Scan(&t.TagID, &t.GatewayID, &t.Code, &t.DataType)
	if errors.Is(err, sql.ErrNoRows) {
		return t, fmt.Errorf("%w: tag %d is not exposed writable over %s", ErrWriteRefused, req.TagID, req.Protocol)
	}
	return t, err
}
