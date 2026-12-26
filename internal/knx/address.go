// Package knx speaks KNXnet/IP: tunnelling to a KNX IP interface and routing
// on the KNX multicast group, group telegrams (read, response, write) in cEMI,
// and the datapoint types that give their bytes a meaning.
package knx

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// ErrMalformed is a frame that is not what its own header says.
var ErrMalformed = errors.New("knx: malformed")

// GroupAddress is a KNX group address, 16 bits: main/middle/sub as 5/3/8.
type GroupAddress uint16

// ParseGroupAddress reads "1/2/3" (three levels), "1/515" (two levels) or
// "2563" (free).
func ParseGroupAddress(s string) (GroupAddress, error) {
	var limits []uint64
	parts := strings.Split(strings.TrimSpace(s), "/")
	switch len(parts) {
	case 1:
		limits = []uint64{65535}
	case 2:
		limits = []uint64{31, 2047}
	case 3:
		limits = []uint64{31, 7, 255}
	default:
		return 0, fmt.Errorf("%q is not a group address: write it as 1/2/3", s)
	}
	var g uint64
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return 0, fmt.Errorf("%q is not a group address: write it as 1/2/3", s)
		}
		if n > limits[i] {
			return 0, fmt.Errorf("%q is not a group address: they go from 0/0/1 to 31/7/255 (or 31/2047, or 65535)", s)
		}
		g = g*(limits[i]+1) + n
	}
	if g == 0 {
		return 0, fmt.Errorf("%q is not a group address: 0/0/0 is the broadcast of the bus", s)
	}
	return GroupAddress(g), nil
}

// String is the three-level form, "1/2/3".
func (g GroupAddress) String() string {
	return fmt.Sprintf("%d/%d/%d", g>>11, (g>>8)&0x07, g&0xFF)
}

// IndividualAddress is a device's address on the bus: area.line.device.
type IndividualAddress uint16

// ParseIndividualAddress reads "1.1.10".
func ParseIndividualAddress(s string) (IndividualAddress, error) {
	var a uint64
	parts := strings.Split(strings.TrimSpace(s), ".")
	for i, p := range parts {
		bits := 4
		if i == 2 {
			bits = 8
		}
		n, err := strconv.ParseUint(p, 10, bits)
		if err != nil || len(parts) != 3 {
			return 0, fmt.Errorf("%q is not the address of a device: write it as 1.1.250 (area and line up to 15, device up to 255)", s)
		}
		a = a<<bits | n
	}
	return IndividualAddress(a), nil
}

// String is "1.1.10".
func (a IndividualAddress) String() string {
	return fmt.Sprintf("%d.%d.%d", a>>12, (a>>8)&0x0F, a&0xFF)
}

// PointRef is what a tag reads: a group address in a datapoint type, and the
// address its commands go to when that is another one. An actuator often has a
// switching address and a separate one on which it reports what it did.
type PointRef struct {
	Status GroupAddress
	DPT    DPT
	Write  GroupAddress
}

// ParsePointRef reads a tag's address: "1/2/3:9.001", or "1/4/1:1.001>1/4/0"
// for what is reported on 1/4/1 and commanded on 1/4/0.
func ParsePointRef(code string) (PointRef, error) {
	var ref PointRef
	main, write, hasWrite := strings.Cut(strings.Join(strings.Fields(code), ""), ">")
	ga, dpt, ok := strings.Cut(main, ":")
	if !ok {
		return ref, fmt.Errorf("%q is not a KNX address: write the group address and its datapoint type, as 1/2/3:9.001", code)
	}
	var err error
	if ref.Status, err = ParseGroupAddress(ga); err != nil {
		return ref, err
	}
	if ref.DPT, err = ParseDPT(dpt); err != nil {
		return ref, err
	}
	ref.Write = ref.Status
	if hasWrite {
		ref.Write, err = ParseGroupAddress(write)
	}
	return ref, err
}

// CheckAddress checks a tag's address against its type, for whoever is
// configuring it.
func CheckAddress(address string, dt models.DataType) error {
	ref, err := ParsePointRef(address)
	if err != nil {
		return err
	}
	return ref.DPT.Check(dt)
}

// String is the reference as a tag's address.
func (r PointRef) String() string {
	s := r.Status.String() + ":" + r.DPT.String()
	if r.Write != r.Status {
		s += ">" + r.Write.String()
	}
	return s
}
