package enip

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Write writes a value in the type the device has: a tag of the controller, a
// bit with the others left as the program has them meanwhile, an attribute.
func (c *Client) Write(ctx context.Context, it *Item, v interface{}) error {
	if it.Ref.Generic {
		return c.writeAttribute(ctx, it, v)
	}
	err := c.writeTag(ctx, it, v)
	if err != nil && !Lost(err) {
		// The program may have been changed since the tag was read.
		c.forget()
		err = c.writeTag(ctx, it, v)
	}
	return err
}

// learn is where an item is and what it is there, which is read if it is not
// known.
func (c *Client) learn(ctx context.Context, it *Item) (t target, s shape, err error) {
	for range 2 {
		var ok bool
		t = c.target(it)
		c.knows(func(k *memory) { s, ok = k.shapes[string(t.path)] })
		if ok && (t.array == "" || t.known) {
			return t, s, nil
		}
		r, err := c.Read(ctx, []Item{*it})
		if err != nil {
			return t, s, err
		}
		if r[0].Err != nil {
			return t, s, r[0].Err
		}
	}
	return t, s, fmt.Errorf("the controller's program is being changed")
}

func (c *Client) writeAttribute(ctx context.Context, it *Item, v interface{}) error {
	t := it.Ref.Type
	if t == 0 {
		t = TypeForDataType(it.Type.Name)
	}
	b, err := encode(t, v)
	if err != nil {
		return err
	}
	if t.isText() {
		if b, err = withLength(t, b); err != nil {
			return err
		}
	}
	return c.set(ctx, &request{service: svcSetAttributeSingle, path: attributePath(it.Ref.Class, it.Ref.Instance, it.Ref.Attribute), data: b})
}

// set sends a request whose answer is only whether it was accepted.
func (c *Client) set(ctx context.Context, q *request) error {
	r, err := c.send(ctx, q)
	if err != nil {
		return err
	}
	return r.err()
}

func (c *Client) writeTag(ctx context.Context, it *Item, v interface{}) error {
	t, s, err := c.learn(ctx, it)
	if err != nil {
		return err
	}
	if s.typ != typeStruct {
		if err = it.agrees(s.typ); err != nil {
			return err
		}
	}
	if t.bit >= 0 {
		return c.writeBit(ctx, t.path, s.typ, t.bit, v)
	}
	le := binary.LittleEndian
	kind := le.AppendUint16(nil, uint16(s.typ))
	var b []byte
	if s.typ == typeStruct {
		kind = le.AppendUint16(kind, s.handle)
		b, err = c.text(ctx, it, s, v)
	} else if b, err = encode(s.typ, v); err == nil && s.typ.isText() {
		b, err = withLength(s.typ, b)
	}
	if err != nil {
		return err
	}
	if s.typ == TypeBOOL && b[0] == 1 {
		b[0] = 0xFF // as a controller keeps it
	}
	kind = le.AppendUint16(kind, 1)
	q := request{service: svcWriteTag, path: t.path, data: append(kind, b...)}
	size, err := c.size(ctx)
	if err != nil {
		return err
	}
	if size -= 2; q.size() <= size {
		return c.set(ctx, &q)
	}
	room := (size - 2 - len(t.path) - len(kind) - 4) &^ 3
	for at := 0; at < len(b); at += room {
		part := le.AppendUint32(bytes.Clone(kind), uint32(at))
		q = request{service: svcWriteTagFragmented, path: t.path, data: append(part, b[at:min(at+room, len(b))]...)}
		if err := c.set(ctx, &q); err != nil {
			return err
		}
	}
	return nil
}

// writeBit sets or clears a bit in the controller (Read Modify Write), which
// leaves the others to the program.
func (c *Client) writeBit(ctx context.Context, path []byte, t Type, n int, v interface{}) error {
	on, err := models.Coerce(v, TypeBOOL.holds())
	if err != nil {
		return err
	}
	if _, err := bit(uint64(0), t, n); err != nil {
		return err
	}
	size := t.Size()
	or, and := make([]byte, size), bytes.Repeat([]byte{0xFF}, size)
	if on.(bool) {
		or[n/8] = 1 << (n % 8)
	} else {
		and[n/8] &^= 1 << (n % 8)
	}
	b := append(binary.LittleEndian.AppendUint16(nil, uint16(size)), or...)
	return c.set(ctx, &request{service: svcReadModifyWrite, path: path, data: append(b, and...)})
}

// withLength puts the length before the characters.
func withLength(t Type, text []byte) ([]byte, error) {
	if t == TypeShortString {
		if len(text) > 0xFF {
			return nil, fmt.Errorf("the text is %d characters long and a %s holds 255", len(text), t)
		}
		return append([]byte{byte(len(text))}, text...), nil
	}
	if len(text) > 0xFFFF {
		return nil, fmt.Errorf("the text is %d characters long", len(text))
	}
	b := append(binary.LittleEndian.AppendUint16(nil, uint16(len(text))), text...)
	return append(b, make([]byte, len(b)%2)...), nil // in whole words
}

// text is a text as the structure of a controller's string: the length, the
// characters, and nothing after them.
func (c *Client) text(ctx context.Context, it *Item, s shape, v interface{}) ([]byte, error) {
	is, err := c.isText(ctx, it, s.handle)
	if err != nil {
		return nil, err
	}
	if !is {
		return nil, mismatchf("the controller's tag is a structure: write the member to change, as Motor.Speed")
	}
	chars, err := latin1(v)
	if err != nil {
		return nil, err
	}
	room, err := c.room(ctx, it, s)
	if err != nil {
		return nil, err
	}
	if len(chars) > room {
		return nil, fmt.Errorf("the text is %d characters long and the controller's string holds %d", len(chars), room)
	}
	b := binary.LittleEndian.AppendUint32(make([]byte, 0, s.size), uint32(len(chars)))
	return append(b, chars...)[:s.size], nil
}

// room is how many characters a string holds. A structure ends at a multiple
// of four bytes: the last characters may not be there.
func (c *Client) room(ctx context.Context, it *Item, s shape) (int, error) {
	if s.handle == uint16(TypeSTRING) {
		return 82, nil
	}
	room := 0
	c.knows(func(k *memory) { room = k.room[s.handle] })
	if room > 0 {
		return room, nil
	}
	for n := s.size - 4; n > max(0, s.size-8); n-- {
		last := &question{path: symbolPath(with(it.Ref.Segments, nil, Segment{Name: "DATA", Indexes: []uint32{uint32(n - 1)}})), expect: 1}
		if err := c.ask(ctx, []*question{last}); err != nil {
			return 0, err
		}
		if last.err == nil {
			c.knows(func(k *memory) { k.room[s.handle] = n })
			return n, nil
		}
	}
	return 0, fmt.Errorf("the controller does not say how long its string is")
}
