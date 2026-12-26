package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// A write speaks engineering units, as every read does: what a person types
// into a setpoint is what they read next to it. deviceValue turns it into
// what the device takes, for every write there is (Writer).

// ErrScalingUnknown reports that a tag's configuration could not be read, so
// whether the value needs converting is unknown.
var ErrScalingUnknown = errors.New("cannot determine the tag's engineering-unit scaling")

// ErrTagReadOnly: the tag's configuration says nobody writes it.
var ErrTagReadOnly = errors.New("the tag is read-only (write access: none)")

// deviceValue decides whether value may be written to a tag (its gateway
// takes writes, the tag is not read-only, the value fits it) and returns it
// as the device takes it. A configuration that cannot be read refuses the
// write: sending the number as it is would command an output with a value
// that may or may not have needed converting.
func deviceValue(ctx context.Context, db *sql.DB, t *models.Tag, value interface{}) (interface{}, error) {
	if err := GatewayAcceptsWrites(ctx, db, t.GatewayID, t.Code); err != nil {
		return nil, err
	}
	if t.WriteAccess == models.WriteAccessNone {
		return nil, ErrTagReadOnly
	}
	cfg := scaling.FromTag(t)
	return scaling.ToDevice(value, t.DataType, &cfg)
}

// CheckWritable is deviceValue for something that will write value later: a
// rule, a sequence, an interlock being saved.
func CheckWritable(ctx context.Context, db *sql.DB, tagID int, value interface{}) error {
	t, err := tagstore.Get(ctx, db, tagID)
	if err != nil {
		return err
	}
	_, err = deviceValue(ctx, db, t, value)
	return err
}

// GatewayAcceptsWrites refuses a write that no driver would execute, so the
// caller hears so instead of "Write command sent". code is the tag's.
func GatewayAcceptsWrites(ctx context.Context, db *sql.DB, gatewayID int, code string) error {
	var gw tagaddr.Gateway
	var connection models.ConnectionConfig
	if err := db.QueryRowContext(ctx, `SELECT driver_type, COALESCE(zero_based, false), connection_config FROM gateways WHERE id = $1`, gatewayID).
		Scan(&gw.Driver, &gw.ZeroBased, &connection); err != nil {
		return fmt.Errorf("%w: %v", ErrScalingUnknown, err)
	}
	return gw.CheckWrite(code, connection)
}
