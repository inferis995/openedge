package otident

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// ErrUnsupported is a device that does not offer the identification
// service (a Modbus exception "illegal function", a missing object).
var ErrUnsupported = errors.New("identification not supported by the device")

// ModbusDeviceID reads a Modbus TCP device's identification (function 43,
// MEI type 14) on a connection of its own: the basic objects (vendor,
// product code, revision) and the regular ones (product name, model, user
// application name) when the device has them. Plenty of PLCs answer
// "illegal function": that is ErrUnsupported, not a failure of the device.
func ModbusDeviceID(ctx context.Context, addr string, unit byte) (*Identity, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	objs := map[byte]string{}
	var tid uint16
	for _, code := range []byte{0x01, 0x02} {
		next := byte(0)
		if code == 0x02 {
			next = 0x03
		}
		for i := 0; i < 8; i++ {
			tid++
			more, nxt, err := modbusMEI(conn, tid, unit, code, next, objs)
			if err != nil {
				if code == 0x02 && len(objs) > 0 {
					// The regular category is optional: the basic one stands.
					return modbusIdentity(objs), nil
				}
				return nil, err
			}
			if !more {
				break
			}
			next = nxt
		}
	}
	return modbusIdentity(objs), nil
}

func modbusMEI(conn net.Conn, tid uint16, unit, code, object byte, objs map[byte]string) (bool, byte, error) {
	req := make([]byte, 11)
	binary.BigEndian.PutUint16(req[0:], tid)
	binary.BigEndian.PutUint16(req[4:], 5)
	req[6] = unit
	req[7], req[8], req[9], req[10] = 0x2B, 0x0E, code, object
	if _, err := conn.Write(req); err != nil {
		return false, 0, err
	}
	head := make([]byte, 7)
	if _, err := io.ReadFull(conn, head); err != nil {
		return false, 0, err
	}
	n := int(binary.BigEndian.Uint16(head[4:]))
	if n < 2 || n > 260 {
		return false, 0, fmt.Errorf("modbus: bad length %d", n)
	}
	pdu := make([]byte, n-1)
	if _, err := io.ReadFull(conn, pdu); err != nil {
		return false, 0, err
	}
	return ParseModbusMEI(pdu, objs)
}

// ParseModbusMEI reads a Read Device Identification response PDU into
// objs; it answers whether more objects follow and the next object id.
func ParseModbusMEI(pdu []byte, objs map[byte]string) (bool, byte, error) {
	if len(pdu) >= 2 && pdu[0] == 0xAB {
		if pdu[1] == 0x01 || pdu[1] == 0x02 {
			return false, 0, ErrUnsupported
		}
		return false, 0, fmt.Errorf("modbus exception %d", pdu[1])
	}
	if len(pdu) < 7 || pdu[0] != 0x2B || pdu[1] != 0x0E {
		return false, 0, fmt.Errorf("modbus: unexpected answer")
	}
	more, next, count := pdu[4] == 0xFF, pdu[5], int(pdu[6])
	p := 7
	for i := 0; i < count; i++ {
		if p+2 > len(pdu) {
			return false, 0, fmt.Errorf("modbus: object list cut short")
		}
		id, l := pdu[p], int(pdu[p+1])
		p += 2
		if p+l > len(pdu) {
			return false, 0, fmt.Errorf("modbus: object %d cut short", id)
		}
		objs[id] = string(pdu[p : p+l])
		p += l
	}
	return more, next, nil
}

func modbusIdentity(objs map[byte]string) *Identity {
	id := &Identity{Protocol: "modbus", Raw: map[string]string{}}
	names := map[byte]string{0: "VendorName", 1: "ProductCode", 2: "MajorMinorRevision", 3: "VendorUrl", 4: "ProductName",
		5: "ModelName", 6: "UserApplicationName"}
	for k, v := range objs {
		n := names[k]
		if n == "" {
			n = fmt.Sprintf("object_%d", k)
		}
		id.Raw[n] = v
	}
	id.Vendor = objs[0]
	id.OrderNumber = objs[1]
	id.Firmware = objs[2]
	id.Model = objs[5]
	if id.Model == "" {
		id.Model = objs[4]
	}
	id.ProductFamily = objs[4]
	id.Name = objs[6]
	return id
}
