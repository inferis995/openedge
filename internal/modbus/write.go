package modbus

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func (c *Client) of(it *Item) (unit byte, order string) {
	unit, order = c.cfg.Unit, c.cfg.Order
	if it.Unit >= 0 {
		unit = byte(it.Unit)
	}
	if it.Order != "" {
		order = it.Order
	}
	return unit, order
}

// ReadItem reads one value in a request of its own.
func (c *Client) ReadItem(ctx context.Context, it *Item) (interface{}, error) {
	unit, order := c.of(it)
	raw, err := c.read(ctx, unit, it.Table, it.Number, it.registers())
	if err != nil {
		return nil, err
	}
	return it.decode(raw, order), nil
}

// Write writes one value.
func (c *Client) Write(ctx context.Context, it *Item, value interface{}) error {
	if why := it.ReadOnly(); why != "" {
		return errors.New(why)
	}
	unit, order := c.of(it)
	c.mu.Lock()
	defer c.mu.Unlock()
	if it.Type.Kind == models.KindBool {
		on, ok := value.(bool)
		if !ok {
			return fmt.Errorf("%v is not a BOOL", value)
		}
		if it.Table == Coils {
			return c.writeCoil(ctx, unit, it.Number, on)
		}
		return c.writeBit(ctx, unit, it.Number, it.Part, on)
	}
	b, err := it.encode(value, order)
	if err != nil {
		return err
	}
	return c.writeRegisters(ctx, unit, it.Number, b)
}

func (c *Client) writeCoil(ctx context.Context, unit byte, at int, on bool) error {
	if c.cfg.WriteFunction == funcWriteRegisters {
		data := []byte{0}
		if on {
			data[0] = 1
		}
		return c.writeMany(ctx, unit, funcWriteCoils, at, 1, data)
	}
	word := uint16(0)
	if on {
		word = 0xFF00
	}
	return c.writeOne(ctx, unit, funcWriteCoil, at, word)
}

// writeRegisters writes a value with the function for one register or the one
// for many.
func (c *Client) writeRegisters(ctx context.Context, unit byte, at int, b []byte) error {
	if c.cfg.WriteFunction == funcWriteRegisters || len(b) > 2 && c.cfg.WriteFunction != funcWriteRegister {
		return c.writeMany(ctx, unit, funcWriteRegisters, at, len(b)/2, b)
	}
	for i := 0; i < len(b); i += 2 {
		if err := c.writeOne(ctx, unit, funcWriteRegister, at+i/2, binary.BigEndian.Uint16(b[i:])); err != nil {
			return err
		}
	}
	return nil
}

// writeBit changes one bit of a register and leaves the others. A device that
// has function 22 does it by itself. For one that does not, the register is
// read and written back with nothing else asked between the two: what the
// device itself changes in that moment is lost, and there is no way around it.
func (c *Client) writeBit(ctx context.Context, unit byte, at, bit int, on bool) error {
	mask, set := uint16(1)<<bit, uint16(0)
	if on {
		set = mask
	}
	if !c.noMask[unit] {
		data := binary.BigEndian.AppendUint16(place(at), ^mask)
		err := c.echoed(ctx, unit, funcMaskWrite, binary.BigEndian.AppendUint16(data, set))
		if !errors.Is(err, Exception{funcMaskWrite, 1}) {
			return err
		}
		c.noMask[unit] = true
	}
	raw, err := c.readLocked(ctx, unit, Holding, at, 1)
	if err != nil {
		return err
	}
	return c.writeRegisters(ctx, unit, at, binary.BigEndian.AppendUint16(nil, binary.BigEndian.Uint16(raw)&^mask|set))
}

func (c *Client) writeOne(ctx context.Context, unit, function byte, at int, word uint16) error {
	return c.echoed(ctx, unit, function, binary.BigEndian.AppendUint16(place(at), word))
}

// echoed sends a request that the device answers by repeating it.
func (c *Client) echoed(ctx context.Context, unit, function byte, data []byte) error {
	answer, err := c.request(ctx, unit, function, data, len(data))
	if err == nil && !bytes.Equal(answer, data) {
		return fmt.Errorf("the device confirmed something else (% X, not % X)", answer, data)
	}
	return err
}

func (c *Client) writeMany(ctx context.Context, unit, function byte, at, count int, b []byte) error {
	data := binary.BigEndian.AppendUint16(place(at), uint16(count))
	answer, err := c.request(ctx, unit, function, append(append(data, byte(len(b))), b...), 4)
	if err == nil && !bytes.Equal(answer, data[:4]) {
		return fmt.Errorf("the device confirmed something else (% X, not % X)", answer, data[:4])
	}
	return err
}

func place(at int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(at)) }
