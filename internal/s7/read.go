package s7

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Item is one value to read.
type Item struct {
	Address Address
	Type    models.DataType
}

// Reading is what came back for an item.
type Reading struct {
	Value interface{}
	Err   error
}

// maxGap is how many bytes nobody asked for are read along with their
// neighbors: less than what another variable costs in the message.
const maxGap = 16

// span is a run of bytes of one area read as one variable.
type span struct {
	area   byte
	db     int
	from   int
	size   int
	how    byte // of the items it covers
	errors error
	data   []byte
	items  []int // indexes of the items it covers
}

// part is what a message asks of a span: all of it, or as much as fits.
type part struct {
	s          *span
	from, size int
}

// Plan is a set of items arranged into as few requests as possible. It keeps
// what it learns: an address the controller refuses is read apart until it is
// there, so that it does not take its neighbors with it, and the length of a
// string is asked once.
type Plan struct {
	items  []Item
	strLen []int // 0: not known yet
	how    []byte
	until  []time.Time     // when to try together again
	rest   []time.Duration // the last that an item was read alone for
	now    func() time.Time
}

// How an item is read.
const (
	together = iota // with its neighbors
	alone           // by itself: the run it was in was refused
	missing         // with the others the controller refuses: what is past the end of a block
)

const (
	// A run that is refused, although each of its items is there, is read item
	// by item for a while: longer each time, up to longestRest.
	firstRest   = 10 * time.Second
	longestRest = 10 * time.Minute
	// lookAgain is after how long the items of a run that is refused are
	// read one by one again: some may be there by now.
	lookAgain = time.Minute
)

// NewPlan arranges the items to read together.
func NewPlan(items []Item) *Plan {
	n := len(items)
	p := &Plan{items: items, strLen: make([]int, n), how: make([]byte, n), until: make([]time.Time, n), rest: make([]time.Duration, n), now: time.Now}
	for i := range items {
		p.strLen[i] = p.declared(i)
	}
	return p
}

// declared is the length of a string its address gives, 0 if it does not.
func (p *Plan) declared(i int) int {
	if p.items[i].isString() {
		return p.items[i].Address.StrLen
	}
	return 0
}

func (it *Item) isString() bool { return it.Type.Kind == models.KindString }

// bytes is how many bytes an item takes; a string whose length is not known
// yet, the two that say it.
func (p *Plan) bytes(i int) int {
	it := &p.items[i]
	switch it.Address.Width {
	case widthBit, widthByte:
		if it.isString() {
			return 2 + p.strLen[i]
		}
		return 1
	case widthWord, widthTimer:
		return 2
	case widthDouble:
		return 4
	case widthLong:
		return 8
	}
	return 2 + p.strLen[i]
}

// spans groups the items named into runs of at most limit bytes.
func (p *Plan) spans(which []int, limit int) []span {
	order := append([]int(nil), which...)
	sort.Slice(order, func(x, y int) bool {
		a, b := &p.items[order[x]].Address, &p.items[order[y]].Address
		if a.Area != b.Area {
			return a.Area < b.Area
		}
		if a.DB != b.DB {
			return a.DB < b.DB
		}
		return a.Byte < b.Byte
	})
	var out []span
	last := -1 // the run the next item may join
	for _, i := range order {
		a, n := &p.items[i].Address, p.bytes(i)
		if last >= 0 && p.how[i] == out[last].how && a.Width != widthTimer {
			s := &out[last]
			end := s.from + s.size
			if s.area == a.Area && s.db == a.DB && a.Byte <= end+maxGap && max(end, a.Byte+n)-s.from <= limit {
				s.size = max(end, a.Byte+n) - s.from
				s.items = append(s.items, i)
				continue
			}
		}
		out = append(out, span{area: a.Area, db: a.DB, from: a.Byte, size: n, how: p.how[i], items: []int{i}})
		last = len(out) - 1
		if p.how[i] == alone || a.Width == widthTimer {
			last = -1
		}
	}
	return out
}

// Read reads the items of a plan. The error is of the connection; what the
// controller says of a single address is in its Reading.
func (c *Client) Read(p *Plan) ([]Reading, error) {
	out := make([]Reading, len(p.items))
	which := make([]int, len(p.items))
	for i := range which {
		which[i] = i
	}
	was := append([]byte(nil), p.how...)
	var refused [][]int
	// The second round is for the neighbors of an address that was refused and
	// for the strings that have just said how long they are; the third for
	// those of them that were refused neighbors.
	for round := 0; len(which) > 0 && round < 3; round++ {
		again, runs, err := c.readRound(p, which, out)
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			for _, k := range run {
				p.how[k] = alone
			}
			again = append(again, run...)
		}
		refused, which = append(refused, runs...), again
	}
	p.learn(was, refused, out)
	return out, nil
}

// learn decides how the next scan reads each item, from what this one gave.
func (p *Plan) learn(was []byte, refused [][]int, out []Reading) {
	bad := func(k int) bool {
		var item ItemError
		return errors.As(out[k].Err, &item)
	}
	now := p.now()
	apart := map[int]bool{}
	for _, run := range refused {
		for _, k := range run {
			apart[k] = true
		}
	}
	for k := range p.items {
		switch {
		case apart[k]:
		case was[k] == together:
			p.rest[k] = 0
		case !now.Before(p.until[k]) || was[k] == missing && !bad(k):
			p.how[k] = together
		}
	}
	for _, run := range refused {
		n := 0
		for _, k := range run {
			if bad(k) {
				n++
			}
		}
		for _, k := range run {
			switch {
			case bad(k):
				p.how[k], p.until[k] = missing, now.Add(lookAgain)
			case n > 0:
				p.how[k] = together
			default:
				// The block was being written, or the controller does not
				// give so much at once: longer each time.
				p.rest[k] = min(max(2*p.rest[k], firstRest), longestRest)
				p.how[k], p.until[k] = alone, now.Add(p.rest[k])
			}
		}
	}
	for k := range p.items {
		if p.items[k].isString() && out[k].Err != nil {
			p.strLen[k] = p.declared(k) // it may have become longer
		}
	}
}

// readRound reads the items named. again are the strings that have just said
// how long they are; refused the runs whose items are to be read one by one.
//
//nolint:gocyclo // one kind of answer after the other
func (c *Client) readRound(p *Plan, which []int, out []Reading) (again []int, refused [][]int, err error) {
	limit := (c.PDU() - 18) &^ 1 // header of the answer, function, item header
	spans := p.spans(which, limit)
	var parts []part
	for i := range spans {
		for at := 0; at < spans[i].size; at += limit {
			parts = append(parts, part{&spans[i], spans[i].from + at, min(limit, spans[i].size-at)})
		}
	}
	for first := 0; first < len(parts); {
		// As many as fit a message: 12 bytes each to ask, 4 and the data
		// (even) each to answer.
		ask, answer, n := 12, 14, 0
		for first+n < len(parts) && n < maxItems {
			size := 4 + (parts[first+n].size+1)&^1
			if n > 0 && (ask+12 > limit+18 || answer+size > limit+18) {
				break
			}
			ask, answer, n = ask+12, answer+size, n+1
		}
		if err := c.locked(func() error { return c.readParts(parts[first : first+n]) }); err != nil {
			var plc PLCError
			if !errors.As(err, &plc) {
				return nil, nil, err
			}
			for i := first; i < first+n; i++ {
				parts[i].s.errors = plc
			}
		}
		first += n
	}
	for i := range spans {
		s := &spans[i]
		var item ItemError
		if errors.As(s.errors, &item) && len(s.items) > 1 && s.how != missing {
			refused = append(refused, s.items)
			continue
		}
		for _, k := range s.items {
			if s.errors != nil {
				out[k] = Reading{Err: s.errors}
				continue
			}
			it := &p.items[k]
			raw := s.data[it.Address.Byte-s.from:]
			if it.isString() && p.strLen[k] == 0 {
				if p.strLen[k] = int(raw[0]); p.strLen[k] == 0 || p.strLen[k] > maxStr {
					p.strLen[k] = 0
					out[k] = Reading{Err: fmt.Errorf("there is no STRING at this address: its first byte, the longest it can be, is %d", raw[0])}
					continue
				}
				again = append(again, k)
				continue
			}
			out[k].Value, out[k].Err = decode(raw[:p.bytes(k)], it)
		}
	}
	return again, refused, nil
}

func (c *Client) readParts(parts []part) error {
	params := []byte{funcRead, byte(len(parts))}
	for i := range parts {
		p := &parts[i]
		size, count, at := byte(sizeByte), p.size, p.from*8
		switch p.s.area {
		case areaTimers:
			size, count, at = sizeTimer, 1, p.from
		case areaCounters:
			size, count, at = sizeCounter, 1, p.from
		}
		params = append(params, itemSpec(size, count, p.s.db, p.s.area, at)...)
	}
	rp, rd, err := c.exchange(params, nil)
	if err != nil {
		return err
	}
	if len(rp) < 2 || rp[0] != funcRead || int(rp[1]) != len(parts) {
		return fmt.Errorf("%w: it has %d parameters", errProtocol, len(rp))
	}
	for i := range parts {
		p := &parts[i]
		if len(rd) < 1 {
			return fmt.Errorf("%w: a variable is missing", errProtocol)
		}
		if rd[0] != 0xFF {
			p.s.errors = ItemError{rd[0]}
			rd = rd[min(4, len(rd)):]
			continue
		}
		if len(rd) < 4 {
			return fmt.Errorf("%w: a variable is cut short", errProtocol)
		}
		n := int(binary.BigEndian.Uint16(rd[2:]))
		switch rd[1] {
		case dataBit, dataByte, dataInt:
			n = (n + 7) / 8
		}
		rd = rd[4:]
		if n != p.size || n > len(rd) {
			return fmt.Errorf("%w: %d bytes were asked and %d came", errProtocol, p.size, n)
		}
		p.s.data = append(p.s.data, rd[:n]...)
		rd = rd[min(n+n%2, len(rd)):] // each variable but the last fills an even number of bytes
	}
	return nil
}

func itemSpec(size byte, count, db int, area byte, at int) []byte {
	return []byte{0x12, 0x0A, 0x10, size, byte(count >> 8), byte(count), byte(db >> 8), byte(db), area, byte(at >> 16), byte(at >> 8), byte(at)}
}

// decode reads a value from its bytes, the most significant first.
func decode(b []byte, it *Item) (interface{}, error) {
	switch it.Address.Width {
	case widthBit:
		return b[0]>>it.Address.Bit&1 == 1, nil
	case widthTimer:
		return decodeTimer(b, it.Address.Area)
	case widthByte:
		if !it.isString() {
			return int64(b[0]), nil
		}
	}
	switch it.Type.Name {
	case "INT":
		return int16(binary.BigEndian.Uint16(b)), nil
	case "UINT":
		return binary.BigEndian.Uint16(b), nil
	case "DINT":
		return int32(binary.BigEndian.Uint32(b)), nil
	case "UDINT":
		return binary.BigEndian.Uint32(b), nil
	case "REAL":
		return math.Float32frombits(binary.BigEndian.Uint32(b)), nil
	case "LINT":
		return int64(binary.BigEndian.Uint64(b)), nil
	case "ULINT":
		return binary.BigEndian.Uint64(b), nil
	case "LREAL":
		return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
	case "STRING":
		n := int(b[1])
		if n > len(b)-2 {
			return nil, fmt.Errorf("the string says it is %d characters long, and there is room for %d", n, len(b)-2)
		}
		return latin1(b[2 : 2+n]), nil
	}
	return nil, fmt.Errorf("a %s cannot be read from an S7", it.Type.Name)
}

// decodeTimer reads the BCD of a timer (S5TIME: three digits and a time base,
// returned in seconds) or of a counter.
func decodeTimer(b []byte, area byte) (interface{}, error) {
	hundreds, tens, units := b[0]&0x0F, b[1]>>4, b[1]&0x0F
	if hundreds > 9 || tens > 9 || units > 9 {
		return nil, fmt.Errorf("% X is not a timer or a counter", b)
	}
	n := float64(hundreds)*100 + float64(tens)*10 + float64(units)
	if area == areaTimers {
		n *= []float64{0.01, 0.1, 1, 10}[b[0]>>4&3]
	}
	return n, nil
}

// latin1 turns the bytes of a STRING, one per character, into text.
func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}
