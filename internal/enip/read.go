package enip

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Item is one value to read or to write.
type Item struct {
	Ref  PointRef
	Type models.DataType
}

// Reading is what came back for an item.
type Reading struct {
	Value interface{}
	Err   error
}

// question is one path asked for, for as many items as need it: the bits of
// a word are read once.
type question struct {
	path      []byte
	attribute bool
	expect    int // bytes of data, as far as is known
	shape     shape
	data      []byte
	err       error
}

// Read reads the items in as few messages as the connection allows. An item
// the controller refuses has its error in its place; an error is of the
// connection.
func (c *Client) Read(ctx context.Context, items []Item) ([]Reading, error) {
	out := make([]Reading, len(items))
	todo := make([]int, len(items))
	for i := range todo {
		todo[i] = i
	}
	// What a tag is, the controller says when it is read. Now and then that
	// changes what has to be read: a second round, and a third if the program
	// is being changed right then.
	for round := 0; len(todo) > 0; round++ {
		asked := map[string]*question{}
		var questions []*question
		of, targets := make([]*question, len(todo)), make([]target, len(todo))
		for n, i := range todo {
			targets[n] = c.target(&items[i])
			q := asked[string(targets[n].path)]
			if q == nil {
				q = &question{path: targets[n].path, attribute: items[i].Ref.Generic, expect: 8}
				if items[i].Type.Kind == models.KindString {
					q.expect = 90
				}
				asked[string(q.path)] = q
				questions = append(questions, q)
			}
			of[n] = q
		}
		if err := c.ask(ctx, questions); err != nil {
			return nil, err
		}
		var again []int
		for n, i := range todo {
			v, unsure, err := c.answer(ctx, &items[i], &targets[n], of[n])
			if Lost(err) {
				return nil, err
			}
			if unsure && round < 2 {
				again = append(again, i)
				continue
			}
			out[i] = Reading{Value: v, Err: err}
		}
		todo = again
	}
	return out, nil
}

// target is what to ask for an item.
type target struct {
	path []byte
	bit  int // the bit of it that the item is, or -1
	// array is the array of BOOLs the item may be an element of, and packed
	// whether it is taken for one kept in words, if that is known.
	array         string
	packed, known bool
}

func (c *Client) target(it *Item) target {
	r := &it.Ref
	if r.Generic {
		return target{path: attributePath(r.Class, r.Instance, r.Attribute), bit: -1}
	}
	array, i := it.element()
	if array == "" {
		return target{path: symbolPath(r.Segments), bit: r.Bit}
	}
	t := target{array: array, bit: -1}
	c.knows(func(k *memory) { t.packed, t.known = k.packed[array] })
	switch {
	case !t.known:
		i = 0 // which every array has
	case t.packed:
		i, t.bit = i/32, int(i%32)
	}
	t.path = symbolPath(with(r.Segments, []uint32{i}))
	return t
}

// element is, for a BOOL that may be one of an array of them, the array and
// the index.
func (it *Item) element() (array string, index uint32) {
	r := &it.Ref
	if it.Type.Kind != models.KindBool || r.Generic || r.Bit >= 0 {
		return "", 0
	}
	last := r.Segments[len(r.Segments)-1]
	if len(last.Indexes) != 1 {
		return "", 0
	}
	return string(symbolPath(with(r.Segments, []uint32{}))), last.Indexes[0]
}

// answer is the value of an item in what the controller answered. It is unsure
// when the answer says that something else has to be read.
func (c *Client) answer(ctx context.Context, it *Item, at *target, q *question) (v interface{}, unsure bool, err error) {
	if q.err != nil {
		return nil, false, q.err
	}
	if it.Ref.Generic {
		v, err = decodeAttribute(it, q.data)
		return v, false, err
	}
	if packed := q.shape.typ == TypeDWORD; at.array != "" && (!at.known || packed != at.packed) {
		c.knows(func(k *memory) { k.packed[at.array] = packed })
		return nil, true, fmt.Errorf("the controller's program is being changed")
	}
	t := q.shape.typ
	if t == typeStruct {
		text, terr := c.isText(ctx, it, q.shape.handle)
		if terr != nil {
			return nil, false, terr
		}
		if !text {
			return nil, false, mismatchf("the controller's tag is a structure: write the member to read, as Motor.Speed")
		}
		t = TypeSTRING
	}
	if err = it.agrees(t); err != nil {
		return nil, false, err
	}
	v, err = decode(t, q.data)
	if err == nil && at.bit >= 0 {
		v, err = bit(v, t, at.bit)
	}
	return v, false, err
}

// agrees compares the type written after the address, if one is, with the one
// the controller says the tag has. A bit is of the type of its word, or a BOOL.
func (it *Item) agrees(t Type) error {
	want := it.Ref.Type
	if want == 0 || want == t || want.isText() && t.isText() || want == TypeBOOL && it.Type.Kind == models.KindBool {
		return nil
	}
	return mismatchf("the controller's tag is a %s, not a %s as the address says", t, want)
}

// isText says whether a structure is a string: the predefined one, or one
// defined like it, with a length and the characters.
func (c *Client) isText(ctx context.Context, it *Item, handle uint16) (bool, error) {
	if handle == uint16(TypeSTRING) {
		return true, nil
	}
	room, known := 0, false
	c.knows(func(k *memory) { room, known = k.room[handle] })
	if !known {
		length := &question{path: symbolPath(with(it.Ref.Segments, nil, Segment{Name: "LEN"})), expect: 4}
		first := &question{path: symbolPath(with(it.Ref.Segments, nil, Segment{Name: "DATA", Indexes: []uint32{0}})), expect: 1}
		if err := c.ask(ctx, []*question{length, first}); err != nil {
			return false, err
		}
		if room = notText; length.shape.typ == TypeDINT && first.shape.typ == TypeSINT {
			room = 0
		}
		c.knows(func(k *memory) { k.room[handle] = room })
	}
	return room != notText, nil
}

// notText is the room of a structure that is not a string.
const notText = -1

func decodeAttribute(it *Item, b []byte) (interface{}, error) {
	t := it.Ref.Type
	if t == 0 {
		t = TypeForDataType(it.Type.Name)
		// Without the type the length has to match: the first bytes of
		// something else are not a value.
		if t.Size() != 0 && len(b) != t.Size() {
			return nil, mismatchf("the attribute is %d bytes long, not the %d of a %s: write the type it has after the address, as @1/1/1:UINT", len(b), t.Size(), t)
		}
	}
	if len(b) < t.Size() {
		return nil, mismatchf("the attribute is %d bytes long, not the %d of a %s", len(b), t.Size(), t)
	}
	return decode(t, b)
}

// ask sends the questions: many in a message, those with a long answer by
// themselves, in fragments.
func (c *Client) ask(ctx context.Context, questions []*question) error {
	size, err := c.size(ctx)
	if err != nil {
		return err
	}
	size -= 2 // the sequence number
	var alone bool
	c.knows(func(k *memory) {
		alone = k.alone
		for _, q := range questions {
			if s, ok := k.shapes[string(q.path)]; ok {
				q.expect = s.size
			}
		}
	})
	const (
		requestHead = 8 // service, path to the message router, count
		replyHead   = 6 // service, status, count
		each        = 2 // where it starts
		valueHead   = 8 // service, status, type, handle of a structure
	)
	var batch, long []*question
	request, reply := requestHead, replyHead
	flush := func() error {
		refused, err := c.together(ctx, batch)
		long = append(long, refused...)
		batch, request, reply = nil, requestHead, replyHead
		return err
	}
	for _, q := range questions {
		if q.expect+valueHead > size {
			long = append(long, q)
			continue
		}
		r := q.request()
		up, down := r.size()+each, q.expect+q.expect%2+valueHead+each
		if len(batch) > 0 && (alone || q.attribute || request+up > size || reply+down > size) {
			if err := flush(); err != nil {
				return err
			}
		}
		batch, request, reply = append(batch, q), request+up, reply+down
		if q.attribute {
			// Not every device takes an attribute in a packet, and some
			// close the connection instead of saying so.
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	for _, q := range long {
		if err := c.fragments(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func (q *question) request() request {
	if q.attribute {
		return request{service: svcGetAttributeSingle, path: q.path}
	}
	return request{service: svcReadTag, path: q.path, data: []byte{1, 0}}
}

// together sends a batch in one message. It returns the questions whose answer
// did not fit.
func (c *Client) together(ctx context.Context, batch []*question) (long []*question, err error) {
	if len(batch) == 0 {
		return nil, nil
	}
	replies := make([]reply, 0, len(batch))
	if len(batch) > 1 {
		reqs := make([]request, len(batch))
		for i, q := range batch {
			reqs[i] = q.request()
		}
		packet := pack(reqs)
		r, err := c.send(ctx, &packet)
		if err != nil {
			return nil, err
		}
		switch r.status {
		case 0, statusEmbedded:
			if replies, err = unpack(r.data, len(batch)); err != nil {
				return nil, c.drop(err)
			}
		case statusNoService:
			c.knows(func(k *memory) { k.alone = true })
		}
	}
	for i, q := range batch {
		if len(replies) <= i {
			one := q.request()
			r, err := c.send(ctx, &one)
			if err != nil {
				return nil, err
			}
			replies = append(replies, r)
		}
		r := &replies[i]
		if !q.attribute && (r.status == statusPartial || r.status == statusReplyTooLong) {
			long = append(long, q)
			continue
		}
		if q.err = r.err(); q.err == nil {
			q.err = c.take(q, r.data, q.attribute)
		}
	}
	return long, nil
}

// take keeps the data of an answer: for a tag, after the type.
func (c *Client) take(q *question, b []byte, attribute bool) error {
	if attribute {
		q.data = b
		return nil
	}
	le := binary.LittleEndian
	if len(b) < 2 {
		return fmt.Errorf("the controller sends no type")
	}
	q.shape.typ, b = Type(le.Uint16(b)), b[2:]
	if q.shape.typ&0xF8FF == TypeBOOL {
		q.shape.typ = TypeBOOL // with the bit of its byte
	}
	if q.shape.typ == typeStruct {
		if len(b) < 2 {
			return fmt.Errorf("the controller sends a structure without saying which")
		}
		q.shape.handle, b = le.Uint16(b), b[2:]
	}
	q.data = append(q.data, b...)
	q.shape.size = len(q.data)
	c.knows(func(k *memory) { k.shapes[string(q.path)] = q.shape })
	return nil
}

// fragments reads a value longer than a message.
func (c *Client) fragments(ctx context.Context, q *question) error {
	q.data = nil
	for {
		at := len(q.data)
		r, err := c.send(ctx, &request{service: svcReadTagFragmented, path: q.path, data: binary.LittleEndian.AppendUint32([]byte{1, 0}, uint32(at))})
		if err != nil {
			return err
		}
		if q.err = r.err(); q.err != nil {
			return nil //nolint:nilerr // it is the tag's error
		}
		if q.err = c.take(q, r.data, false); q.err != nil || r.status == 0 {
			return nil //nolint:nilerr // it is the tag's error
		}
		if len(q.data) == at || len(q.data) > 1<<16 {
			q.err = fmt.Errorf("the controller does not come to the end of the value")
			return nil
		}
	}
}
