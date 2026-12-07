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
	MMeNa1 TypeID = 9  // measured value, normalized
	MMeNb1 TypeID = 11 // measured value, scaled
	MMeNc1 TypeID = 13 // measured value, short floating point
	MItNa1 TypeID = 15 // integrated totals
	MSpTb1 TypeID = 30 // single-point with CP56Time2a
	MDpTb1 TypeID = 31 // double-point with CP56Time2a
	MMeTd1 TypeID = 34 // normalized with CP56Time2a
	MMeTe1 TypeID = 35 // scaled with CP56Time2a
	MMeTf1 TypeID = 36 // short float with CP56Time2a
	MItTb1 TypeID = 37 // integrated totals with CP56Time2a
	MEiNa1 TypeID = 70 // end of initialization

	CScNa1 TypeID = 45  // single command
	CDcNa1 TypeID = 46  // double command
	CSeNa1 TypeID = 48  // set point, normalized
	CSeNb1 TypeID = 49  // set point, scaled
	CSeNc1 TypeID = 50  // set point, short float
	CIcNa1 TypeID = 100 // interrogation
	CCiNa1 TypeID = 101 // counter interrogation
	CCsNa1 TypeID = 103 // clock synchronization
)

var typeNames = map[TypeID]string{
	MSpNa1: "M_SP_NA_1", MDpNa1: "M_DP_NA_1", MMeNa1: "M_ME_NA_1", MMeNb1: "M_ME_NB_1",
	MMeNc1: "M_ME_NC_1", MItNa1: "M_IT_NA_1", MSpTb1: "M_SP_TB_1", MDpTb1: "M_DP_TB_1",
	MMeTd1: "M_ME_TD_1", MMeTe1: "M_ME_TE_1", MMeTf1: "M_ME_TF_1", MItTb1: "M_IT_TB_1",
	MEiNa1: "M_EI_NA_1", CScNa1: "C_SC_NA_1", CDcNa1: "C_DC_NA_1", CSeNa1: "C_SE_NA_1",
	CSeNb1: "C_SE_NB_1", CSeNc1: "C_SE_NC_1", CIcNa1: "C_IC_NA_1", CCiNa1: "C_CI_NA_1",
	CCsNa1: "C_CS_NA_1",
}

func (t TypeID) String() string {
	if n, ok := typeNames[t]; ok {
		return n
	}
	return fmt.Sprintf("type %d", byte(t))
}

// Monitor says the type carries process information (monitor direction).
func (t TypeID) Monitor() bool { return t >= 1 && t <= 44 }

// Timed says the type carries a CP56Time2a.
func (t TypeID) Timed() bool {
	switch t {
	case MSpTb1, MDpTb1, MMeTd1, MMeTe1, MMeTf1, MItTb1:
		return true
	}
	return false
}

// Base is the type without its time tag (M_SP_TB_1 → M_SP_NA_1).
func (t TypeID) Base() TypeID {
	switch t {
	case MSpTb1:
		return MSpNa1
	case MDpTb1:
		return MDpNa1
	case MMeTd1:
		return MMeNa1
	case MMeTe1:
		return MMeNb1
	case MMeTf1:
		return MMeNc1
	case MItTb1:
		return MItNa1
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
	CotUnkType  COT = 44
	CotUnkCOT   COT = 45
	CotUnkCA    COT = 46
	CotUnkIOA   COT = 47
)

func (c COT) String() string {
	switch c {
	case CotPer:
		return "periodic"
	case CotBack:
		return "background"
	case CotSpont:
		return "spontaneous"
	case CotInit:
		return "initialized"
	case CotReq:
		return "request"
	case CotAct:
		return "activation"
	case CotActCon:
		return "activation confirmation"
	case CotDeact:
		return "deactivation"
	case CotDeactCon:
		return "deactivation confirmation"
	case CotActTerm:
		return "activation termination"
	case CotRetRem:
		return "return, remote command"
	case CotRetLoc:
		return "return, local command"
	case CotUnkType:
		return "unknown type"
	case CotUnkCOT:
		return "unknown cause"
	case CotUnkCA:
		return "unknown common address"
	case CotUnkIOA:
		return "unknown object address"
	}
	if c >= 20 && c <= 36 {
		return "interrogated"
	}
	if c >= 37 && c <= 41 {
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
	// and 3 indeterminate), a measured value (a normalized one as a
	// fraction, -1 to <1), a counter reading, a set point.
	Value float64
	// Quality is the descriptor octet as sent (SIQ/DIQ/QDS, the BCR's
	// flags for a counter); for a command the qualifier (SCO, DCO, QOS,
	// QOI, QCC).
	Quality byte
	// Time is the CP56Time2a of a time-tagged type, zero otherwise.
	Time        time.Time
	TimeInvalid bool
	// Seq is a counter reading's sequence number (BCR bits 0-4).
	Seq byte
}

// HasTime says the object carried a time tag.
func (o *InfoObject) HasTime() bool { return !o.Time.IsZero() }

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

// elementSize is the size of one object's information element(s), without
// the address.
func elementSize(t TypeID) (int, error) {
	switch t {
	case MSpNa1, MDpNa1:
		return 1, nil
	case MMeNa1, MMeNb1:
		return 3, nil
	case MMeNc1, MItNa1:
		return 5, nil
	case MSpTb1, MDpTb1:
		return 8, nil
	case MMeTd1, MMeTe1:
		return 10, nil
	case MMeTf1, MItTb1:
		return 12, nil
	case MEiNa1:
		return 1, nil
	case CScNa1, CDcNa1, CIcNa1, CCiNa1:
		return 1, nil
	case CSeNa1, CSeNb1:
		return 3, nil
	case CSeNc1:
		return 5, nil
	case CCsNa1:
		return 7, nil
	}
	return 0, fmt.Errorf("unsupported %s", t)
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
	case MEiNa1, CScNa1, CDcNa1, CIcNa1, CCiNa1:
		o.Quality = e[0]
		switch t {
		case CScNa1:
			o.Value = float64(e[0] & 0x01)
		case CDcNa1:
			o.Value = float64(e[0] & 0x03)
		}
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
		tm, inv, err := DecodeCP56(rest, loc)
		if err != nil {
			return err
		}
		o.Time, o.TimeInvalid = tm, inv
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
	b := []byte{byte(a.Type), byte(len(a.Objects)), cot, a.Originator, byte(a.CA), byte(a.CA >> 8)}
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

func clampInt16(v float64) (int16, error) {
	r := math.Round(v)
	if r < math.MinInt16 || r > math.MaxInt16 || math.IsNaN(v) {
		return 0, fmt.Errorf("%v is out of a 16-bit value's range", v)
	}
	return int16(r), nil
}

func encodeElement(t TypeID, o *InfoObject, loc *time.Location) ([]byte, error) {
	var e []byte
	switch t.Base() {
	case MSpNa1:
		e = []byte{o.Quality&0xf0 | byte(o.Value)&0x01}
	case MDpNa1:
		e = []byte{o.Quality&0xf0 | byte(o.Value)&0x03}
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
		e = binary.LittleEndian.AppendUint32(nil, uint32(int32(o.Value)))
		e = append(e, o.Quality&0xe0|o.Seq&0x1f)
	case MEiNa1, CIcNa1, CCiNa1:
		e = []byte{o.Quality}
	case CScNa1:
		e = []byte{o.Quality&0xfe | byte(o.Value)&0x01}
	case CDcNa1:
		e = []byte{o.Quality&0xfc | byte(o.Value)&0x03}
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
	// SelectBit is S/E in SCO, DCO and QOS: 1 select, 0 execute.
	SelectBit byte = 0x80
	// QOIStation is the qualifier of a station interrogation.
	QOIStation byte = 20
	// QCCGeneral reads every counter (RQT 5, FRZ 0).
	QCCGeneral byte = 5
)
