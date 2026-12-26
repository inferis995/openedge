package s7

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Write writes one value. It goes through models.NormalizeWriteValue, which
// refuses what the type cannot hold: a plain cast turned 40000 into -25536.
func (c *Client) Write(it Item, value interface{}) error { //nolint:gocritic // hugeParam: a value
	if why := it.Address.ReadOnly(); why != "" {
		return fmt.Errorf("%s", why)
	}
	if err := it.Address.Check(it.Type); err != nil {
		return err
	}
	v, err := models.NormalizeWriteValue(value, it.Type.Name)
	if err != nil {
		return err
	}
	if it.isString() {
		return c.writeString(&it, fmt.Sprint(v))
	}
	data, err := encode(v, &it)
	if err != nil {
		return err
	}
	size, kind, bits, at := byte(sizeByte), byte(dataByte), len(data)*8, it.Address.Byte*8
	if it.Address.Width == widthBit {
		size, kind, bits, at = sizeBit, dataBit, 1, at+it.Address.Bit
	}
	return c.writeBytes(it.Address, size, kind, bits, at, data)
}

func (c *Client) writeBytes(a Address, size, kind byte, bits, at int, data []byte) error {
	if headerLen+14+4+len(data) > c.PDU()+7 {
		return fmt.Errorf("the value is longer than a message of the controller (%d bytes)", c.PDU())
	}
	return c.locked(func() error {
		params := append([]byte{funcWrite, 1}, itemSpec(size, len(data), a.DB, a.Area, at)...)
		rp, rd, err := c.exchange(params, append([]byte{0, kind, byte(bits >> 8), byte(bits)}, data...))
		if err != nil {
			return err
		}
		if len(rp) < 2 || rp[0] != funcWrite || len(rd) < 1 {
			return fmt.Errorf("%w: it does not confirm the write", errProtocol)
		}
		if rd[0] != 0xFF {
			return ItemError{rd[0]}
		}
		return nil
	})
}

// writeString writes the characters of a STRING and its length, and leaves
// its longest length as it is. It asks the controller for that first: writing
// more would land on the variables after it.
func (c *Client) writeString(it *Item, text string) error {
	b := make([]byte, 0, len(text))
	for _, r := range text {
		if r > 255 {
			return fmt.Errorf("the character %q does not exist in an S7 STRING", r)
		}
		b = append(b, byte(r))
	}
	head := span{area: it.Address.Area, db: it.Address.DB, from: it.Address.Byte, size: 2}
	if err := c.locked(func() error { return c.readParts([]part{{&head, head.from, head.size}}) }); err != nil {
		return err
	}
	if head.errors != nil {
		return head.errors
	}
	if room := int(head.data[0]); len(b) > room {
		return fmt.Errorf("the text is %d characters long and the controller's STRING holds %d", len(b), room)
	}
	data := append([]byte{byte(len(b))}, b...)
	return c.writeBytes(it.Address, sizeByte, dataByte, len(data)*8, (it.Address.Byte+1)*8, data)
}

// encode writes a value in its bytes, the most significant first.
func encode(v interface{}, it *Item) ([]byte, error) {
	if b, ok := v.(bool); ok {
		if b {
			return []byte{1}, nil
		}
		return []byte{0}, nil
	}
	x, err := models.Coerce(v, it.Type)
	if err != nil {
		return nil, err
	}
	var u uint64
	switch n := x.(type) {
	case int64:
		u = uint64(n)
	case uint64:
		u = n
	case float64:
		u = math.Float64bits(n)
		if it.Type.Bits == 32 {
			u = uint64(math.Float32bits(float32(n)))
		}
	default:
		return nil, fmt.Errorf("a %s cannot be written to an S7", it.Type.Name)
	}
	switch it.Address.Width {
	case widthByte:
		if n, ok := x.(int64); !ok || n < 0 || n > 255 {
			return nil, fmt.Errorf("%v does not fit a byte (0 to 255)", v)
		}
		return []byte{byte(u)}, nil
	case widthWord:
		return binary.BigEndian.AppendUint16(nil, uint16(u)), nil
	case widthDouble:
		return binary.BigEndian.AppendUint32(nil, uint32(u)), nil
	case widthLong:
		return binary.BigEndian.AppendUint64(nil, u), nil
	}
	return nil, fmt.Errorf("this address cannot be written")
}
