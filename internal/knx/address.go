// Package knx speaks KNXnet/IP: tunnelling to a KNX IP interface and
// routing on the KNX multicast group, group telegrams (read, response,
// write) in cEMI, and the datapoint types (DPT) that give their bytes a
// meaning. A building's lighting, blinds, heating valves and room
// thermostats are KNX; OpenEdge reads their group addresses and, when
// allowed, writes them.
package knx

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrMalformed is a frame or a value that does not decode.
var ErrMalformed = errors.New("knx: malformed")

// GroupAddress is a KNX group address, 16 bits: main/middle/sub as 5/3/8.
type GroupAddress uint16

// ParseGroupAddress reads "1/2/3" (three levels), "1/515" (two levels) or
// "2563" (free).
func ParseGroupAddress(s string) (GroupAddress, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, "/")
	n := make([]int, len(parts))
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || v < 0 {
			return 0, fmt.Errorf("group address %q: want main/middle/sub, e.g. 1/2/3", s)
		}
		n[i] = v
	}
	switch len(n) {
	case 3:
		if n[0] > 31 || n[1] > 7 || n[2] > 255 {
			return 0, fmt.Errorf("group address %q: main 0-31, middle 0-7, sub 0-255", s)
		}
		return GroupAddress(n[0]<<11 | n[1]<<8 | n[2]), nil
	case 2:
		if n[0] > 31 || n[1] > 2047 {
			return 0, fmt.Errorf("group address %q: main 0-31, sub 0-2047", s)
		}
		return GroupAddress(n[0]<<11 | n[1]), nil
	case 1:
		if n[0] > 65535 {
			return 0, fmt.Errorf("group address %q: 0-65535", s)
		}
		return GroupAddress(n[0]), nil
	}
	return 0, fmt.Errorf("group address %q: want main/middle/sub, e.g. 1/2/3", s)
}

// String is the three-level form, "1/2/3".
func (g GroupAddress) String() string {
	return fmt.Sprintf("%d/%d/%d", g>>11, (g>>8)&0x07, g&0xFF)
}

// IndividualAddress is a device's address on the bus: area.line.device.
type IndividualAddress uint16

// ParseIndividualAddress reads "1.1.10".
func ParseIndividualAddress(s string) (IndividualAddress, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 3 {
		return 0, fmt.Errorf("individual address %q: want area.line.device, e.g. 1.1.250", s)
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return 0, fmt.Errorf("individual address %q: want area.line.device", s)
		}
		n[i] = v
	}
	if n[0] > 15 || n[1] > 15 || n[2] > 255 {
		return 0, fmt.Errorf("individual address %q: area 0-15, line 0-15, device 0-255", s)
	}
	return IndividualAddress(n[0]<<12 | n[1]<<8 | n[2]), nil
}

// String is "1.1.10".
func (a IndividualAddress) String() string {
	return fmt.Sprintf("%d.%d.%d", a>>12, (a>>8)&0x0F, a&0xFF)
}

// PointRef is what a tag reads: a group address in a datapoint type, and
// the address its commands go to when that is another one (KNX often has a
// switching address and a separate status address).
type PointRef struct {
	Status GroupAddress
	DPT    DPT
	Write  GroupAddress
}

// ParsePointRef reads a tag code: "1/2/3:9.001", or "1/4/1:1.001>1/4/0"
// for status 1/4/1 commanded on 1/4/0.
func ParsePointRef(code string) (PointRef, error) {
	var ref PointRef
	main, write, hasWrite := strings.Cut(strings.TrimSpace(code), ">")
	ga, dpt, ok := strings.Cut(main, ":")
	if !ok {
		return ref, fmt.Errorf("tag code %q: want group address and datapoint type, e.g. 1/2/3:9.001", code)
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
		if ref.Write, err = ParseGroupAddress(write); err != nil {
			return ref, err
		}
	}
	return ref, nil
}

// String is the tag code of the reference.
func (r PointRef) String() string {
	s := r.Status.String() + ":" + r.DPT.String()
	if r.Write != r.Status {
		s += ">" + r.Write.String()
	}
	return s
}
