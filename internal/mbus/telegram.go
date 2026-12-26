package mbus

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Header is the fixed part of a meter's answer: who it is, and how it feels.
type Header struct {
	ID           string `json:"id"` // eight digits, the secondary address
	Manufacturer string `json:"manufacturer"`
	Version      byte   `json:"version"`
	Medium       byte   `json:"medium"`
	MediumName   string `json:"medium_name"`
	Access       byte   `json:"access"`
	Status       byte   `json:"status"`
}

// Telegram is what a meter said: all the telegrams of one answer.
type Telegram struct {
	Header  Header   `json:"header"`
	Records []Record `json:"records"`
	// Rest is why the telegrams that were to follow did not arrive.
	Rest error `json:"-"`
}

// mediums are the device types of EN 13757-3 (table 6).
var mediums = map[byte]string{
	0x00: "other", 0x01: "oil", 0x02: "electricity", 0x03: "gas", 0x04: "heat (outlet)",
	0x05: "steam", 0x06: "warm water", 0x07: "water", 0x08: "heat cost allocator",
	0x09: "compressed air", 0x0A: "cooling (outlet)", 0x0B: "cooling (inlet)", 0x0C: "heat (inlet)",
	0x0D: "heat / cooling", 0x0E: "bus / system", 0x14: "calorific value", 0x15: "hot water",
	0x16: "cold water", 0x17: "dual water", 0x18: "pressure", 0x19: "A/D converter",
	0x1A: "smoke detector", 0x1B: "room sensor", 0x1C: "gas detector", 0x20: "breaker (electricity)",
	0x21: "valve", 0x25: "customer unit", 0x28: "waste water", 0x29: "garbage",
	0x31: "communication controller", 0x32: "unidirectional repeater", 0x33: "bidirectional repeater",
	0x36: "radio converter (system side)", 0x37: "radio converter (meter side)",
}

// ManufacturerName is the three letters of a manufacturer code: 0x2C2D is
// "KAM".
func ManufacturerName(m uint16) string {
	return string([]byte{byte(m>>10&0x1F) + 64, byte(m>>5&0x1F) + 64, byte(m&0x1F) + 64})
}

// MediumName names a device type, "0x3b" when it has no name.
func MediumName(b byte) string {
	if s, ok := mediums[b]; ok {
		return s
	}
	return fmt.Sprintf("0x%02x", b)
}

// refusal is what a meter answers in place of its data (CI 0x70).
func refusal(data []byte) error {
	code := byte(0)
	if len(data) > 0 {
		code = data[0]
	}
	if s, ok := map[byte]string{1: "it does not know the request", 8: "it is too busy to be read",
		9: "it has been read too many times, and does not allow more for now"}[code]; ok {
		return errors.New("the meter answers with an error: " + s)
	}
	return fmt.Errorf("the meter answers with the application error %d", code)
}

// parseAnswer decodes the application layer of an answer; more says that the
// meter has another telegram to give.
func parseAnswer(ci byte, data []byte) (t *Telegram, more bool, err error) {
	t = &Telegram{}
	var security byte
	switch ci {
	case 0x72: // the long header: identity, access number, status, configuration
		if len(data) < 12 {
			return nil, false, errors.New("the meter's answer ends within its header")
		}
		t.Header = Header{ID: fmt.Sprintf("%02X%02X%02X%02X", data[3], data[2], data[1], data[0]),
			Manufacturer: ManufacturerName(binary.LittleEndian.Uint16(data[4:])),
			Version:      data[6], Medium: data[7], MediumName: MediumName(data[7]), Access: data[8], Status: data[9]}
		security, data = data[11]&0x1F, data[12:]
	case 0x7A: // the short one
		if len(data) < 4 {
			return nil, false, errors.New("the meter's answer ends within its header")
		}
		t.Header.Access, t.Header.Status = data[0], data[1]
		security, data = data[3]&0x1F, data[4:]
	case 0x78:
	case 0x70:
		return nil, false, refusal(data)
	case 0x73, 0x77:
		return nil, false, errors.New("the meter answers with the fixed data structure of the first M-Bus meters, which is not read")
	default:
		return nil, false, fmt.Errorf("the meter's answer has the format 0x%02X, which is not read", ci)
	}
	if security == 5 || security == 7 { // AES, by the OMS specification
		return nil, false, fmt.Errorf("the meter encrypts its answer (security mode %d), which is not read", security)
	}
	t.Records, more = ParseRecords(data)
	return t, more, nil
}

// Reading is a record as a tag takes it.
type Reading struct {
	Value   interface{}
	Err     error // why there is no value
	Reason  string
	Quality int
	// SourceUs is the time the meter gives the value, 0 if it gives none.
	SourceUs int64
}

// ErrNoRecord is an answer without the record asked for.
var ErrNoRecord = errors.New("the meter's answer does not have it")

// find looks a record up, by its place or by its header.
func (t *Telegram) find(ref *PointRef) *Record {
	if ref.Key == "" {
		if ref.Record < len(t.Records) {
			return &t.Records[ref.Record]
		}
		return nil
	}
	for i := range t.Records {
		if t.Records[i].Key == ref.Key {
			return &t.Records[i]
		}
	}
	return nil
}

// Read is a record with the quality the meter gives it: its status byte is
// about everything it measures, the record's function about the record. Zone is
// where the meter's clock is.
func (t *Telegram) Read(ref *PointRef, zone *time.Location) Reading {
	r := t.find(ref)
	switch {
	case r == nil && t.Rest != nil:
		return Reading{Err: fmt.Errorf("only a part of the meter's answer arrived: %w", t.Rest), Reason: models.ReasonComm}
	case r == nil:
		return Reading{Err: ErrNoRecord, Reason: models.ReasonConfig}
	case r.Error == NotANumber:
		return Reading{Err: errors.New(r.Error), Reason: models.ReasonSensor}
	case r.Error != "":
		return Reading{Err: errors.New(r.Error), Reason: models.ReasonDevice}
	case t.Header.Status&0x08 != 0:
		return Reading{Err: fmt.Errorf("the meter reports a permanent error (status 0x%02X)", t.Header.Status), Reason: models.ReasonDevice}
	}
	out := Reading{Value: r.Value}
	// Busy, an application error, a low battery, a temporary error. An alarm
	// (3 in the first two bits: a leak, a pipe that burst) is not about the
	// measurement.
	if s := t.Header.Status; s&0x14 != 0 || s&3 == 1 || s&3 == 2 || r.Function == ErrorState {
		out.Quality, out.Reason = models.QualityUncertain, models.ReasonDevice
	}
	// A clock ahead of now, or a year behind, is one nobody set.
	if at, ok := timeOf(t.Records, r, zone); ok && time.Until(at) < 10*time.Minute && time.Since(at) < 366*24*time.Hour {
		out.SourceUs = at.UnixMicro()
	}
	return out
}
