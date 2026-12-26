package bacnet

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// Plan is how a list of properties is read from a device: which of them go in
// which request. It keeps what the device teaches: a request it refused as a
// whole is asked in halves from then on, so one point it cannot digest does
// not take the others with it, and costs its search only once.
type Plan struct {
	refs    []PointRef
	batches [][]int // of indexes in refs
	single  bool    // one property at a time
}

// Header sizes of a request and of its answer, and of what surrounds the
// properties of one object in both.
const (
	readHeader    = 5
	objectWrapper = 5 + 2
	smallAPDU     = 480 // of an MS/TP controller; the least certain of a device that has not said
	largestAPDU   = 1476
)

// NewPlan puts as many properties in a request as the answer lets: it has to
// fit the device's longest message, whether or not the device could send it in
// segments, which take a message each all the same.
func NewPlan(dev Device, refs []PointRef) *Plan {
	p := &Plan{refs: refs}
	limit := int(min(dev.MaxAPDU, largestAPDU))
	if limit == 0 {
		limit = smallAPDU
	}
	var batch []int
	request, answer := readHeader, readHeader
	for i, r := range refs {
		in, out := readSize(r)
		if len(batch) == 0 || refs[batch[len(batch)-1]].Object != r.Object {
			in, out = in+objectWrapper, out+objectWrapper
		}
		if len(batch) > 0 && max(request+in, answer+out) > limit {
			p.batches = append(p.batches, batch)
			batch, request, answer = nil, readHeader+objectWrapper, readHeader+objectWrapper
			in, out = readSize(r)
		}
		batch = append(batch, i)
		request, answer = request+in, answer+out
	}
	if len(batch) > 0 {
		p.batches = append(p.batches, batch)
	}
	return p
}

// readSize is how long a property is in a request, and about how long in the
// answer.
func readSize(r PointRef) (in, out int) {
	in = 1 + len(unsignedBytes(r.Property))
	if r.Index != nil {
		in += 1 + len(unsignedBytes(*r.Index))
	}
	value := 20
	switch r.Property {
	case PropPresentValue:
		value = 5
		switch r.Object.Type {
		case ObjectLargeAnalogValue:
			value = 9
		case ObjectCharacterString:
			value = 40
		}
	case PropStatusFlags, PropReliability, PropUnits, PropOutOfService, PropEventState:
		value = 3
	case PropObjectName, PropDescription:
		value = 34
	case PropStateText:
		value = 80
		if r.Index != nil {
			value = 20
		}
	case PropObjectList:
		value = 5
		if r.Index == nil {
			value = largestAPDU
		}
	}
	return in, in + 2 + value
}

// Read reads the properties of a plan and gives a result for each, in their
// order. The error is of the device: it does not answer.
func (c *Client) Read(ctx context.Context, dev Device, p *Plan) ([]PropertyResult, error) {
	out := make([]PropertyResult, len(p.refs))
	for i, r := range p.refs {
		out[i] = PropertyResult{Object: r.Object, Property: r.Property, Index: r.Index}
	}
	n := c.node(dev.Addr)
	for i := 0; i < len(p.batches); {
		if !p.single && c.multiple(n) == refused {
			p.oneByOne(i)
		}
		batch := p.batches[i]
		var err error
		if len(batch) == 1 {
			r := &out[batch[0]]
			r.Value, r.Err = c.ReadProperty(ctx, dev.Addr, r.Object, r.Property, r.Index)
			err = r.Err
		} else {
			err = c.readBatch(ctx, dev.Addr, batch, out)
		}
		switch {
		case err != nil && !isAnswer(err) && (!errors.Is(err, ErrTimeout) || !c.Answers(ctx, dev)):
			return nil, err
		case len(batch) == 1:
			i++
		case err == nil:
			c.setMultiple(n, answered)
			i++
		case IsUnsupported(err), errors.Is(err, ErrTimeout) && c.multiple(n) == untried:
			c.setMultiple(n, refused)
		default:
			half := len(batch) / 2
			p.batches = slices.Replace(p.batches, i, i+1, batch[:half], batch[half:])
		}
	}
	return out, nil
}

// What a device makes of ReadPropertyMultiple. One that has never answered it,
// and answers the rest, does not have it.
const (
	untried = iota
	answered
	refused
)

func (c *Client) multiple(n *node) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return n.multiple
}

func (c *Client) setMultiple(n *node, how int) {
	c.mu.Lock()
	n.multiple = how
	c.mu.Unlock()
}

// oneByOne splits the requests from the given one on into one per property.
func (p *Plan) oneByOne(from int) {
	var out [][]int
	for _, b := range p.batches[from:] {
		for i := range b {
			out = append(out, b[i:i+1])
		}
	}
	p.batches, p.single = append(p.batches[:from:from], out...), true
}

// isAnswer reports whether an error is something the device said, readable or
// not, rather than its silence.
func isAnswer(err error) bool {
	var e *Error
	var r *RejectError
	var a *AbortError
	return errors.As(err, &e) || errors.As(err, &r) || errors.As(err, &a) || errors.Is(err, ErrMalformed)
}

// Answers asks once whether a device that left a request without an answer is
// there at all: some are silent about what they cannot do.
func (c *Client) Answers(ctx context.Context, dev Device) bool {
	e := &encoder{}
	e.ctxObjectID(0, ObjectID{Type: ObjectDevice, Instance: dev.Instance})
	e.ctxUnsigned(1, PropObjectIdentifier)
	_, err := c.ask(ctx, dev.Addr, serviceReadProperty, e.b, 0)
	return err == nil || isAnswer(err)
}

// readBatch reads several properties with one ReadPropertyMultiple.
func (c *Client) readBatch(ctx context.Context, dst Address, batch []int, out []PropertyResult) error {
	var reqs []ReadRequest
	for _, i := range batch {
		r := &out[i]
		if len(reqs) == 0 || reqs[len(reqs)-1].Object != r.Object {
			reqs = append(reqs, ReadRequest{Object: r.Object})
		}
		last := &reqs[len(reqs)-1]
		last.Properties = append(last.Properties, PropertyRef{Property: r.Property, Index: r.Index})
	}
	res, err := c.ReadPropertyMultiple(ctx, dst, reqs)
	if err != nil {
		return err
	}
	type key struct {
		object   ObjectID
		property uint32
		index    int64
	}
	keyOf := func(r *PropertyResult) key {
		k := key{object: r.Object, property: r.Property, index: -1}
		if r.Index != nil {
			k.index = int64(*r.Index)
		}
		return k
	}
	got := make(map[key]*PropertyResult, len(res))
	for i := range res {
		got[keyOf(&res[i])] = &res[i]
	}
	for _, i := range batch {
		if r := got[keyOf(&out[i])]; r != nil {
			out[i].Value, out[i].Err = r.Value, r.Err
		} else {
			out[i].Err = fmt.Errorf("the device's answer leaves out %s of %s", PropertyName(out[i].Property), out[i].Object)
		}
	}
	return nil
}
