package modbus

import (
	"context"
	"fmt"
	"math"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	independent "github.com/simonvetter/modbus"

	"github.com/ralph/industrial-edge-middleware/internal/modbus/modbussim"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// device is the memory behind the server of an independent implementation.
type device struct {
	mu    sync.Mutex
	words [100]uint16
	bits  [100]bool
}

func (d *device) HandleHoldingRegisters(r *independent.HoldingRegistersRequest) ([]uint16, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if int(r.Addr)+int(r.Quantity) > len(d.words) {
		return nil, independent.ErrIllegalDataAddress
	}
	if r.IsWrite {
		copy(d.words[r.Addr:], r.Args)
	}
	return append([]uint16(nil), d.words[r.Addr:r.Addr+r.Quantity]...), nil
}

func (d *device) HandleInputRegisters(r *independent.InputRegistersRequest) ([]uint16, error) {
	return d.HandleHoldingRegisters(&independent.HoldingRegistersRequest{Addr: r.Addr, Quantity: r.Quantity})
}

func (d *device) HandleCoils(r *independent.CoilsRequest) ([]bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if int(r.Addr)+int(r.Quantity) > len(d.bits) {
		return nil, independent.ErrIllegalDataAddress
	}
	if r.IsWrite {
		copy(d.bits[r.Addr:], r.Args)
	}
	return append([]bool(nil), d.bits[r.Addr:r.Addr+r.Quantity]...), nil
}

func (d *device) HandleDiscreteInputs(r *independent.DiscreteInputsRequest) ([]bool, error) {
	return d.HandleCoils(&independent.CoilsRequest{Addr: r.Addr, Quantity: r.Quantity})
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

func item(t *testing.T, address, dataType string, order ...string) *Item {
	t.Helper()
	dt, ok := models.ParseDataType(dataType)
	a, err := ParseAddress(address, false)
	if err == nil {
		err = a.Check(dt)
	}
	if err != nil || !ok {
		t.Fatalf("%s as %s: %v", address, dataType, err)
	}
	return &Item{Address: a, Type: dt, Order: strings.Join(order, "")}
}

// Every type and every byte order, with the server of an independent
// implementation: what is written is in its memory as its own client reads it.
//
//nolint:gocyclo // one table of values after the other
func TestTypesWithAnIndependentServer(t *testing.T) {
	port := freePort(t)
	d := &device{}
	server, err := independent.NewServer(&independent.ServerConfiguration{URL: fmt.Sprintf("tcp://127.0.0.1:%d", port)}, d)
	if err != nil {
		t.Fatal(err)
	}
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Stop() }()
	c := NewClient(&Config{Host: "127.0.0.1", Port: port, Unit: 1, Order: "ABCD", MaxRegisters: 125, MaxGap: 10, Timeout: 5 * time.Second})
	defer c.Close()
	other, err := independent.NewClient(&independent.ClientConfiguration{URL: fmt.Sprintf("tcp://127.0.0.1:%d", port), Timeout: 5 * time.Second})
	if err == nil {
		err = other.Open()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()

	type encoding struct {
		bytes independent.Endianness
		words independent.WordOrder
	}
	orders := map[string]encoding{
		"ABCD": {independent.BIG_ENDIAN, independent.HIGH_WORD_FIRST},
		"CDAB": {independent.BIG_ENDIAN, independent.LOW_WORD_FIRST},
		"BADC": {independent.LITTLE_ENDIAN, independent.HIGH_WORD_FIRST},
		"DCBA": {independent.LITTLE_ENDIAN, independent.LOW_WORD_FIRST},
	}
	ctx := context.Background()
	for order, theirs := range orders {
		for _, w := range []struct {
			address, dataType string
			value             interface{}
			theirs            func() (interface{}, error)
		}{
			{"40011", "DINT", int32(-123456789), func() (interface{}, error) {
				v, err := other.ReadUint32(10, independent.HOLDING_REGISTER)
				return int32(v), err
			}},
			{"40011", "UDINT", uint64(4294967294), func() (interface{}, error) {
				v, err := other.ReadUint32(10, independent.HOLDING_REGISTER)
				return uint64(v), err
			}},
			{"40013", "REAL", float32(21.7), func() (interface{}, error) { return other.ReadFloat32(12, independent.HOLDING_REGISTER) }},
			{"40015", "LINT", int64(math.MinInt64 + 5), func() (interface{}, error) {
				v, err := other.ReadUint64(14, independent.HOLDING_REGISTER)
				return int64(v), err
			}},
			{"40015", "ULINT", uint64(math.MaxUint64 - 1), func() (interface{}, error) { return other.ReadUint64(14, independent.HOLDING_REGISTER) }},
			{"40019", "LREAL", -1.0e-300, func() (interface{}, error) { return other.ReadFloat64(18, independent.HOLDING_REGISTER) }},
		} {
			it := item(t, w.address, w.dataType, order)
			if err := c.Write(ctx, it, w.value); err != nil {
				t.Fatalf("%s %s: %v", order, w.dataType, err)
			}
			_ = other.SetEncoding(theirs.bytes, theirs.words)
			if v, err := w.theirs(); err != nil || v != w.value {
				t.Errorf("%s %s: the other implementation reads %v, %v; written %v", order, w.dataType, v, err, w.value)
			}
			if v, err := c.ReadItem(ctx, it); err != nil || v != w.value {
				t.Errorf("%s %s: read back %v (%T), %v; want %v", order, w.dataType, v, v, err, w.value)
			}
		}
	}

	// A register of 16 bits is the same whatever the order, and what is
	// written in one table is read there.
	for _, w := range []struct {
		address, dataType string
		value             interface{}
		word              uint16
	}{
		{"40031", "INT", int16(-25536), 40000},
		{"40031", "UINT", uint64(40000), 40000},
	} {
		it := item(t, w.address, w.dataType, "DCBA")
		if err := c.Write(ctx, it, w.value); err != nil {
			t.Fatal(err)
		}
		d.mu.Lock()
		if d.words[30] != w.word {
			t.Errorf("%v as %s is 0x%04X in the device", w.value, w.dataType, d.words[30])
		}
		d.mu.Unlock()
		if v, err := c.ReadItem(ctx, it); err != nil || v != w.value {
			t.Errorf("%s: %v (%T), %v", w.dataType, v, v, err)
		}
	}
	for _, w := range []struct{ order, text, in string }{
		{"ABCD", "Pompa 1", "Pompa 1\x00"},
		{"CDAB", "Pompa 1", "Pompa 1\x00"},
		{"DCBA", "Pompa 1", "oPpm a\x001"},
	} {
		it := item(t, "40041.8", "STRING", w.order)
		if err := c.Write(ctx, it, w.text); err != nil {
			t.Fatal(err)
		}
		d.mu.Lock()
		in := ""
		for _, r := range d.words[40:44] {
			in += string([]byte{byte(r >> 8), byte(r)})
		}
		d.mu.Unlock()
		if v, err := c.ReadItem(ctx, it); in != w.in || err != nil || v != w.text {
			t.Errorf("%s: %q in the device, read back %q, %v", w.order, in, v, err)
		}
	}
	if err := c.Write(ctx, item(t, "40041.8", "STRING"), "troppo lungo"); err == nil {
		t.Error("a text longer than its place was written")
	}
	coil := item(t, "00006", "BOOL")
	if err := c.Write(ctx, coil, true); err != nil {
		t.Fatal(err)
	}
	if v, err := c.ReadItem(ctx, coil); err != nil || v != true || !d.bits[5] {
		t.Errorf("the coil: %v, %v", v, err)
	}
	if v, err := c.ReadItem(ctx, item(t, "10006", "BOOL")); err != nil || v != true {
		t.Errorf("the discrete input: %v, %v", v, err)
	}
	if v, err := c.ReadItem(ctx, item(t, "30031", "UINT")); err != nil || v != uint64(40000) {
		t.Errorf("the input register: %v, %v", v, err)
	}
	// This server does not have function 22.
	bit := item(t, "40031.0", "BOOL")
	if err := c.Write(ctx, bit, true); err != nil {
		t.Fatal(err)
	}
	if d.words[30] != 40001 {
		t.Errorf("the bit made %d of 40000", d.words[30])
	}
}

// The simulator of the other tests answers as the independent client expects,
// with both kinds of frame.
func TestTheSimulatorWithAnIndependentClient(t *testing.T) {
	for _, scheme := range []string{"tcp", "rtuovertcp"} {
		u := modbussim.NewUnit(200)
		l := modbussim.New(u)
		l.Frames, l.Complain = scheme != "tcp", t.Errorf
		if err := l.Listen("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 20; i++ {
			u.Coils[i], u.Discrete[i], u.Input[i] = false, i%3 == 0, uint16(i*100)
		}
		c, err := independent.NewClient(&independent.ClientConfiguration{URL: fmt.Sprintf("%s://127.0.0.1:%d", scheme, l.Port()), Speed: 115200, Timeout: 5 * time.Second})
		if err == nil {
			err = c.Open()
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetUnitId(1)
		check := func(what string, got interface{}, err error, want interface{}) {
			t.Helper()
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s, %s: %v, %v; want %v", scheme, what, got, err, want)
			}
		}
		check("write a register", nil, c.WriteRegister(3, 0xABCD), nil)
		check("write registers", nil, c.WriteRegisters(4, []uint16{1, 2, 3}), nil)
		words, err := c.ReadRegisters(2, 6, independent.HOLDING_REGISTER)
		check("read registers", words, err, []uint16{0, 0xABCD, 1, 2, 3, 0})
		words, err = c.ReadRegisters(5, 2, independent.INPUT_REGISTER)
		check("read input registers", words, err, []uint16{500, 600})
		check("write a coil", nil, c.WriteCoil(1, true), nil)
		check("write coils", nil, c.WriteCoils(7, []bool{true, false, true}), nil)
		bits, err := c.ReadCoils(0, 11)
		check("read coils", bits, err, []bool{false, true, false, false, false, false, false, true, false, true, false})
		bits, err = c.ReadDiscreteInputs(0, 4)
		check("read discrete inputs", bits, err, []bool{true, false, false, true})
		if _, err = c.ReadRegisters(199, 2, independent.HOLDING_REGISTER); err != independent.ErrIllegalDataAddress {
			t.Errorf("%s: an address that does not exist: %v", scheme, err)
		}
		u.Lacks[4] = true
		if _, err = c.ReadRegisters(0, 1, independent.INPUT_REGISTER); err != independent.ErrIllegalFunction {
			t.Errorf("%s: a function that does not exist: %v", scheme, err)
		}
		_ = c.Close()
		l.Close()
	}
}
