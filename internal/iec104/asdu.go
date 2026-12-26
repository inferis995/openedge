package iec104

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// ASDU (IEC 60870-5-101 clause 7, with the 104 sizes of 60870-5-104 9.1):
//
//	type identification     1 octet
//	variable structure      1 octet: SQ (bit 7), number of objects (0-127)
//	cause of transmission   2 octets: cause (bits 0-5), P/N (6), T test (7); originator address
//	common address          2 octets
//	information objects     3-octet address each (only the first when SQ)

// TypeID is the type identification.
type TypeID byte

// The types the client reads and sends.
const (
	MSpNa1 TypeID = 1  // single-point information
	MDpNa1 TypeID = 3  // double-point information
	MStNa1 TypeID = 5  // step position
	MBoNa1 TypeID = 7  // bitstring of 32 bits
	MMeNa1 TypeID = 9  // measured value, normalized
	MMeNb1 TypeID = 11 // measured value, scaled
	MMeNc1 TypeID = 13 // measured value, short floating point
	MItNa1 TypeID = 15 // integrated totals
	MMeNd1 TypeID = 21 // measured value, normalized, without quality
	MSpTb1 TypeID = 30 // single-point with CP56Time2a
	MDpTb1 TypeID = 31 // double-point with CP56Time2a
	MStTb1 TypeID = 32 // step position with CP56Time2a
	MBoTb1 TypeID = 33 // bitstring with CP56Time2a
	MMeTd1 TypeID = 34 // normalized with CP56Time2a
	MMeTe1 TypeID = 35 // scaled with CP56Time2a
	MMeTf1 TypeID = 36 // short float with CP56Time2a
	MItTb1 TypeID = 37 // integrated totals with CP56Time2a
	MEiNa1 TypeID = 70 // end of initialization

	CScNa1 TypeID = 45  // single command
	CDcNa1 TypeID = 46  // double command
	CRcNa1 TypeID = 47  // regulating step command
	CSeNa1 TypeID = 48  // set point, normalized
	CSeNb1 TypeID = 49  // set point, scaled
	CSeNc1 TypeID = 50  // set point, short float
	CBoNa1 TypeID = 51  // bitstring of 32 bits
	CIcNa1 TypeID = 100 // interrogation
	CCiNa1 TypeID = 101 // counter interrogation
	CCsNa1 TypeID = 103 // clock synchronization
)

// typeInfo is what the client knows of a type: its name, the size of an
// object's information elements without address and time tag, and, of a
// time-tagged type, the same type without the time.
type typeInfo struct {
	name string
	size int
	base TypeID
}

var types = map[TypeID]typeInfo{
	MSpNa1: {"M_SP_NA_1", 1, 0}, MDpNa1: {"M_DP_NA_1", 1, 0}, MStNa1: {"M_ST_NA_1", 2, 0}, MBoNa1: {"M_BO_NA_1", 5, 0},
	MMeNa1: {"M_ME_NA_1", 3, 0}, MMeNb1: {"M_ME_NB_1", 3, 0}, MMeNc1: {"M_ME_NC_1", 5, 0}, MItNa1: {"M_IT_NA_1", 5, 0},
	MMeNd1: {"M_ME_ND_1", 2, 0},
	MSpTb1: {"M_SP_TB_1", 1, MSpNa1}, MDpTb1: {"M_DP_TB_1", 1, MDpNa1}, MStTb1: {"M_ST_TB_1", 2, MStNa1},
	MBoTb1: {"M_BO_TB_1", 5, MBoNa1}, MMeTd1: {"M_ME_TD_1", 3, MMeNa1}, MMeTe1: {"M_ME_TE_1", 3, MMeNb1},
	MMeTf1: {"M_ME_TF_1", 5, MMeNc1}, MItTb1: {"M_IT_TB_1", 5, MItNa1},
	MEiNa1: {"M_EI_NA_1", 1, 0},
	CScNa1: {"C_SC_NA_1", 1, 0}, CDcNa1: {"C_DC_NA_1", 1, 0}, CRcNa1: {"C_RC_NA_1", 1, 0},
	CSeNa1: {"C_SE_NA_1", 3, 0}, CSeNb1: {"C_SE_NB_1", 3, 0}, CSeNc1: {"C_SE_NC_1", 5, 0}, CBoNa1: {"C_BO_NA_1", 4, 0},
	CIcNa1: {"C_IC_NA_1", 1, 0}, CCiNa1: {"C_CI_NA_1", 1, 0}, CCsNa1: {"C_CS_NA_1", 7, 0},
}

func (t TypeID) String() string {
	if i, ok := types[t]; ok {
		return i.name
	}
	return fmt.Sprintf("type %d", byte(t))
}

// Monitor says the type carries process information (monitor direction).
func (t TypeID) Monitor() bool { return t >= 1 && t <= 44 }

// Timed says the type carries a CP56Time2a after its value.
func (t TypeID) Timed() bool { return types[t].base != 0 }

// Base is the type without its time tag (M_SP_TB_1 → M_SP_NA_1).
func (t TypeID) Base() TypeID {
	if b := types[t].base; b != 0 {
		return b
	}
	return t
}

// COT is the cause of transmission.
type COT byte

// Causes of transmission (7.2.3).
const (
	CotPer      COT = 1  // periodic, cyclic
	CotBack     COT = 2  // background scan
	CotSpont    COT = 3  // spontaneous
	CotInit     COT = 4  // initialized
	CotReq      COT = 5  // request
	CotAct      COT = 6  // activation
	CotActCon   COT = 7  // activation confirmation
	CotDeact    COT = 8  // deactivation
	CotDeactCon COT = 9  // deactivation confirmation
	CotActTerm  COT = 10 // activation termination
	CotRetRem   COT = 11 // return information, remote command
	CotRetLoc   COT = 12 // return information, local command
	CotInrogen  COT = 20 // interrogated by station interrogation
	CotReqcogen COT = 37 // requested by general counter request
	cotReqco4   COT = 41 // requested by group 4 counter request
	CotUnkType  COT = 44
	CotUnkCOT   COT = 45
	CotUnkCA    COT = 46
	CotUnkIOA   COT = 47
)

var cotNames = map[COT]string{
	CotPer: "periodic", CotBack: "background", CotSpont: "spontaneous", CotInit: "initialized", CotReq: "request",
	CotAct: "activation", CotActCon: "activation confirmation", CotDeact: "deactivation",
	CotDeactCon: "deactivation confirmation", CotActTerm: "activation termination", CotRetRem: "return, remote command",
	CotRetLoc: "return, local command", CotUnkType: "unknown type", CotUnkCOT: "unknown cause",
	CotUnkCA: "unknown common address", CotUnkIOA: "unknown object address",
}

func (c COT) String() string {
	if n, ok := cotNames[c]; ok {
		return n
	}
	if c >= 20 && c <= 36 {
		return "interrogated"
	}
	if c >= CotReqcogen && c <= cotReqco4 {
		return "counter interrogated"
	}
	return fmt.Sprintf("cause %d", byte(c))
}

// Quality descriptor bits (SIQ, DIQ, QDS; 7.2.6.1-3) and BCR flags (7.2.6.9).
const (
	QualOV byte = 0x01 // overflow (QDS)
	QualBL byte = 0x10 // blocked
	QualSB byte = 0x20 // substituted
	QualNT byte = 0x40 // not topical
	QualIV byte = 0x80 // invalid
	// BCR: CY carry, CA counter adjusted, IV invalid; bits 0-4 sequence.
	BcrCY byte = 0x20
	BcrCA byte = 0x40
	BcrIV byte = 0x80
)

// InfoObject is one information object of an ASDU.
type InfoObject struct {
	IOA uint32
	// Value: a single point 0/1, a double point's DPI 0-3 (1 off, 2 on, 0
	// and 3 neither), a step position -64 to 63, a bitstring as an unsigned
	// number, a measured value (a normalized one as a fraction, -1 to <1), a
	// counter reading, a set point.
	Value float64
	// Quality is the descriptor octet as sent (SIQ/DIQ/QDS, the BCR's
	// flags for a counter); for a command the qualifier (SCO, DCO, QOS,
	// QOI, QCC).
	Quality byte
	// Time is the CP56Time2a of a time-tagged type, zero otherwise and when
	// it is not a date. TimeInvalid: the station says not to believe it.
	Time        time.Time
	TimeInvalid bool
	// Seq is a counter reading's sequence number (BCR bits 0-4).
	Seq byte
	// Moving is a step position's transient bit: the equipment is between
	// two steps.
	Moving bool
}

// ASDU is a decoded application service data unit.
type ASDU struct {
	Type       TypeID
	SQ         bool
	COT        COT
	Negative   bool // P/N: a negative confirmation
	Test       bool
	Originator byte
	CA         uint16
	Objects    []InfoObject
}

func (a *ASDU) String() string {
	neg := ""
	if a.Negative {
		neg = " negative"
	}
	return fmt.Sprintf("%s %s%s CA=%d (%d objects)", a.Type, a.COT, neg, a.CA, len(a.Objects))
}

// elementSize is the size of one object's information elements, without the
// address.
func elementSize(t TypeID) (int, error) {
	i, ok := types[t]
	if !ok {
		return 0, fmt.Errorf("%s is not one of the types this driver reads", t)
	}
	if i.base != 0 {
		return i.size + cp56Size, nil
	}
	return i.size, nil
}

// DecodeASDU reads an ASDU (104 sizes). loc is the zone of its time tags.
func DecodeASDU(b []byte, loc *time.Location) (*ASDU, error) {
	if len(b) < 6 {
		return nil, fmt.Errorf("ASDU of %d bytes", len(b))
	}
	a := &ASDU{
		Type:       TypeID(b[0]),
		SQ:         b[1]&0x80 != 0,
		COT:        COT(b[2] & 0x3f),
		Negative:   b[2]&0x40 != 0,
		Test:       b[2]&0x80 != 0,
		Originator: b[3],
		CA:         binary.LittleEndian.Uint16(b[4:6]),
	}
	n := int(b[1] & 0x7f)
	size, err := elementSize(a.Type)
	if err != nil {
		return a, err
	}
	body := b[6:]
	want := n * (3 + size)
	if a.SQ && n > 0 {
		want = 3 + n*size
	}
	if len(body) != want {
		return a, fmt.Errorf("%s with %d objects: %d bytes, want %d", a.Type, n, len(body), want)
	}
	var ioa uint32
	for i := 0; i < n; i++ {
		if !a.SQ || i == 0 {
			ioa = uint32(body[0]) | uint32(body[1])<<8 | uint32(body[2])<<16
			body = body[3:]
		} else {
			ioa++
		}
		o := InfoObject{IOA: ioa}
		if err := decodeElement(a.Type, body[:size], &o, loc); err != nil {
			return a, fmt.Errorf("%s IOA %d: %w", a.Type, ioa, err)
		}
		body = body[size:]
		a.Objects = append(a.Objects, o)
	}
	return a, nil
}

func decodeElement(t TypeID, e []byte, o *InfoObject, loc *time.Location) error {
	var rest []byte
	switch t.Base() {
	case MSpNa1:
		o.Value, o.Quality = float64(e[0]&0x01), e[0]&0xf0
		rest = e[1:]
	case MDpNa1:
		o.Value, o.Quality = float64(e[0]&0x03), e[0]&0xf0
		rest = e[1:]
	case MStNa1:
		o.Value, o.Moving = float64(int8(e[0]<<1)>>1), e[0]&0x80 != 0
		o.Quality = e[1] & 0xf1
		rest = e[2:]
	case MBoNa1:
		o.Value = float64(binary.LittleEndian.Uint32(e))
		o.Quality = e[4] & 0xf1
		rest = e[5:]
	case MMeNd1:
		o.Value = float64(int16(binary.LittleEndian.Uint16(e))) / 32768
	case MMeNa1:
		o.Value = float64(int16(binary.LittleEndian.Uint16(e))) / 32768
		o.Quality = e[2] & 0xf1
		rest = e[3:]
	case MMeNb1:
		o.Value = float64(int16(binary.LittleEndian.Uint16(e)))
		o.Quality = e[2] & 0xf1
		rest = e[3:]
	case MMeNc1:
		o.Value = float64(math.Float32frombits(binary.LittleEndian.Uint32(e)))
		o.Quality = e[4] & 0xf1
		rest = e[5:]
	case MItNa1:
		o.Value = float64(int32(binary.LittleEndian.Uint32(e)))
		o.Quality, o.Seq = e[4]&0xe0, e[4]&0x1f
		rest = e[5:]
	case MEiNa1, CScNa1, CDcNa1, CRcNa1, CIcNa1, CCiNa1:
		o.Quality = e[0]
		switch t {
		case CScNa1:
			o.Value = float64(e[0] & 0x01)
		case CDcNa1, CRcNa1:
			o.Value = float64(e[0] & 0x03)
		}
		return nil
	case CBoNa1:
		o.Value = float64(binary.LittleEndian.Uint32(e))
		return nil
	case CSeNa1:
		o.Value = float64(int16(binary.LittleEndian.Uint16(e))) / 32768
		o.Quality = e[2]
		return nil
	case CSeNb1:
		o.Value = float64(int16(binary.LittleEndian.Uint16(e)))
		o.Quality = e[2]
		return nil
	case CSeNc1:
		o.Value = float64(math.Float32frombits(binary.LittleEndian.Uint32(e)))
		o.Quality = e[4]
		return nil
	case CCsNa1:
		tm, inv, err := DecodeCP56(e, loc)
		o.Time, o.TimeInvalid = tm, inv
		return err
	default:
		return fmt.Errorf("unsupported %s", t)
	}
	if t.Timed() {
		// A tag that is not a date spoils the time, not the value.
		var err error
		o.Time, o.TimeInvalid, err = DecodeCP56(rest, loc)
		o.TimeInvalid = o.TimeInvalid || err != nil
	}
	return nil
}

// EncodeASDU writes an ASDU (104 sizes, SQ=0).
func EncodeASDU(a *ASDU, loc *time.Location) ([]byte, error) {
	if len(a.Objects) > 127 {
		return nil, fmt.Errorf("%d objects: at most 127", len(a.Objects))
	}
	size, err := elementSize(a.Type)
	if err != nil {
		return nil, err
	}
	cot := byte(a.COT) & 0x3f
	if a.Negative {
		cot |= 0x40
	}
	if a.Test {
		cot |= 0x80
	}
	b := []byte{byte(a.Type), byte(len(a.Objects)), cot, a.Originator}
	b = binary.LittleEndian.AppendUint16(b, a.CA)
	for i := range a.Objects {
		o := &a.Objects[i]
		if o.IOA > 0xffffff {
			return nil, fmt.Errorf("IOA %d: at most 16777215", o.IOA)
		}
		b = append(b, byte(o.IOA), byte(o.IOA>>8), byte(o.IOA>>16))
		e, err := encodeElement(a.Type, o, loc)
		if err != nil {
			return nil, err
		}
		if len(e) != size {
			return nil, fmt.Errorf("%s: element of %d bytes", a.Type, len(e))
		}
		b = append(b, e...)
	}
	if len(b) > MaxASDU {
		return nil, fmt.Errorf("ASDU of %d bytes: at most %d", len(b), MaxASDU)
	}
	return b, nil
}

// whole is the whole number a value stands for, from low to high.
func whole(v float64, low, high float64) (int64, error) {
	r := math.Round(v)
	if r != v || r < low || r > high {
		return 0, fmt.Errorf("%v is not a whole number from %.0f to %.0f", v, low, high)
	}
	return int64(r), nil
}

func clampInt16(v float64) (int16, error) {
	r := math.Round(v)
	if r < math.MinInt16 || r > math.MaxInt16 || math.IsNaN(v) {
		return 0, fmt.Errorf("%v is out of a 16-bit value's range", v)
	}
	return int16(r), nil
}

//nolint:gocyclo // one type after the other
func encodeElement(t TypeID, o *InfoObject, loc *time.Location) ([]byte, error) {
	var e []byte
	switch t.Base() {
	case MSpNa1, CScNa1:
		n, err := whole(o.Value, 0, 1)
		if err != nil {
			return nil, err
		}
		quality := o.Quality & 0xf0
		if t.Base() == CScNa1 {
			quality = o.Quality & 0xfe // the qualifier of the command
		}
		e = []byte{quality | byte(n)}
	case MDpNa1, CDcNa1, CRcNa1:
		n, err := whole(o.Value, 0, 3)
		if err != nil {
			return nil, err
		}
		quality := o.Quality & 0xf0
		if t.Base() != MDpNa1 {
			quality = o.Quality & 0xfc
		}
		e = []byte{quality | byte(n)}
	case MStNa1:
		n, err := whole(o.Value, -64, 63)
		if err != nil {
			return nil, err
		}
		e = []byte{byte(n) & 0x7f, o.Quality}
		if o.Moving {
			e[0] |= 0x80
		}
	case MBoNa1, CBoNa1:
		n, err := whole(o.Value, 0, math.MaxUint32)
		if err != nil {
			return nil, err
		}
		e = binary.LittleEndian.AppendUint32(nil, uint32(n))
		if t.Base() == MBoNa1 {
			e = append(e, o.Quality)
		}
	case MMeNd1:
		e = binary.LittleEndian.AppendUint16(nil, uint16(int16(o.Value*32768)))
	case MMeNa1, CSeNa1:
		if o.Value < -1 || o.Value >= 1 {
			return nil, fmt.Errorf("a normalized value is -1 to <1, not %v", o.Value)
		}
		v, err := clampInt16(o.Value * 32768)
		if err != nil {
			return nil, err
		}
		e = binary.LittleEndian.AppendUint16(nil, uint16(v))
		e = append(e, o.Quality)
	case MMeNb1, CSeNb1:
		v, err := clampInt16(o.Value)
		if err != nil {
			return nil, err
		}
		e = binary.LittleEndian.AppendUint16(nil, uint16(v))
		e = append(e, o.Quality)
	case MMeNc1, CSeNc1:
		e = binary.LittleEndian.AppendUint32(nil, math.Float32bits(float32(o.Value)))
		e = append(e, o.Quality)
	case MItNa1:
		n, err := whole(o.Value, math.MinInt32, math.MaxInt32)
		if err != nil {
			return nil, err
		}
		e = binary.LittleEndian.AppendUint32(nil, uint32(int32(n)))
		e = append(e, o.Quality&0xe0|o.Seq&0x1f)
	case MEiNa1, CIcNa1, CCiNa1:
		e = []byte{o.Quality}
	case CCsNa1:
		return EncodeCP56(o.Time, loc), nil
	default:
		return nil, fmt.Errorf("unsupported %s", t)
	}
	if t.Timed() {
		tb := EncodeCP56(o.Time, loc)
		if o.TimeInvalid {
			tb[2] |= 0x80
		}
		e = append(e, tb...)
	}
	return e, nil
}

// Command qualifiers.
const (
	// SelectBit is S/E in SCO, DCO, RCO and QOS: 1 select, 0 execute.
	SelectBit byte = 0x80
	// QOIStation is the qualifier of a station interrogation.
	QOIStation byte = 20
	// QCCGeneral reads every counter (RQT 5, FRZ 0).
	QCCGeneral byte = 5
)
