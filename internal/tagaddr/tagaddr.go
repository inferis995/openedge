// Package tagaddr checks the address of a tag against the protocol of its
// gateway, before the tag is saved.
//
// Every driver has its own way to write an address, and a wrong one used to
// be found out in the driver's log: the tag was saved, and never had a value.
package tagaddr

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/decoder"
	"github.com/ralph/industrial-edge-middleware/internal/dnp3"
	"github.com/ralph/industrial-edge-middleware/internal/enip"
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/lorawan"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/modbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/rediskey"
	"github.com/ralph/industrial-edge-middleware/internal/s7"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus"
)

// Gateway is what of a gateway decides how its addresses are read.
type Gateway struct {
	Driver    string
	ZeroBased bool
}

// Check says what is wrong with a tag's address, or nil.
func Check(g Gateway, t *models.Tag) error {
	address := strings.TrimSpace(t.Code)
	if address == "" {
		return errors.New("the address is empty")
	}
	dt, ok := models.ParseDataType(t.DataType)
	if !ok {
		return fmt.Errorf("unknown data type %q", t.DataType)
	}
	switch strings.ToUpper(g.Driver) {
	case "S7":
		return s7.CheckAddress(address, dt)
	case "MODBUS_TCP":
		return modbus.CheckAddress(address, dt, g.ZeroBased)
	case "OPC_UA":
		return opcua.CheckAddress(address)
	case "MQTT":
		return decoder.CheckAddress(address, t.JsonPath)
	case "REDIS":
		return second(rediskey.Parse(address))
	case "LORAWAN":
		return lorawan.CheckAddress(address, dt)
	case "BACNET_IP":
		return bacnet.CheckAddress(address, dt)
	case "KNX_IP":
		return knx.CheckAddress(address, dt)
	case "MBUS":
		return mbus.CheckAddress(address, dt)
	case "WMBUS":
		return wmbus.CheckAddress(address, dt)
	case "SNMP":
		return snmp.CheckAddress(address, dt)
	case "ETHERNET_IP":
		return enip.CheckAddress(address, dt)
	case "IEC_104":
		return iec104.CheckAddress(address, dt)
	case "DNP3":
		return dnp3.CheckAddress(address, dt)
	}
	return nil // a calculated tag's code is not an address
}

func second[T any](_ T, err error) error { return err }

// Of reads what decides the addresses of a gateway.
func Of(ctx context.Context, db tagstore.DB, gatewayID int) (Gateway, error) {
	var g Gateway
	err := db.QueryRowContext(ctx, `SELECT driver_type, COALESCE(zero_based, false) FROM gateways WHERE id = $1`, gatewayID).
		Scan(&g.Driver, &g.ZeroBased)
	if errors.Is(err, sql.ErrNoRows) {
		return g, tagstore.InvalidError{Err: fmt.Errorf("gateway %d does not exist", gatewayID)}
	}
	return g, err
}

// Fit checks a tag about to be saved on the gateway, and makes read-only the
// one whose address nobody can write.
func (g Gateway) Fit(t *models.Tag) error {
	if err := Check(g, t); err != nil {
		return tagstore.InvalidError{Err: &models.FieldError{Field: "code", Code: models.FieldInvalid, Message: "address: " + err.Error()}}
	}
	if g.readOnly(t.Code) != "" {
		t.WriteAccess = models.WriteAccessNone
	}
	return nil
}

// Moved says whether a tag reads another point than before, or is to be written
// now: its address is to be checked.
func Moved(before, after *models.Tag) bool {
	path := func(t *models.Tag) string {
		if t.JsonPath == nil {
			return ""
		}
		return *t.JsonPath
	}
	return before.Code != after.Code || before.DataType != after.DataType || path(before) != path(after) ||
		before.WriteAccess != after.WriteAccess && after.WriteAccess != models.WriteAccessNone
}

// CheckTag is Fit on the gateway the tag names.
func CheckTag(ctx context.Context, db tagstore.DB, t *models.Tag) error {
	g, err := Of(ctx, db, t.GatewayID)
	if err != nil {
		return err
	}
	return g.Fit(t)
}
