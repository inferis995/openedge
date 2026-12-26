// Package wmbus receives wireless M-Bus (EN 13757-4 and -7, OMS): the meters
// that send their values by radio, every few seconds or minutes, whether
// anybody listens or not. The records are those of wired M-Bus
// (internal/mbus).
package wmbus

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mbus"
)

// Telegram is what a meter sent.
type Telegram struct {
	mbus.Telegram
	// Security is how it was encrypted: 0 not at all, else the security mode
	// (5 is AES-CBC), LinkLayer for the encryption of the extended link layer.
	Security int
	// access numbers the telegrams of a meter; numbered is false when it does
	// not say.
	access   byte
	numbered bool
	plain    []byte
}

// LinkLayer is the Security of a telegram encrypted by the extended link
// layer, with AES-CTR.
const LinkLayer = -1

// The errors of a telegram whose meter is known.
var (
	ErrNoKey   = errors.New("encrypted: the meter has no key")
	ErrDecrypt = errors.New("the key does not decrypt the telegram: it is not this meter's")
)

// errNotAMeter is a telegram that no meter sent: a gateway that answers one.
var errNotAMeter = errors.New("not a telegram of a meter")

// Decode reads a telegram, from its length on and without the CRCs of the
// radio, which the receiver has checked. Key gives a meter's key, nil if it has
// none. With an error after the first header the telegram says at least who the
// meter is; without that there is none.
func Decode(frame []byte, key func(id string) []byte) (*Telegram, error) {
	if len(frame) < 11 {
		return nil, errNotAMeter
	}
	switch frame[1] {
	case 0x44, 0x46, 0x47, 0x48, 0x08, 0x18, 0x28, 0x38: // sent by itself, or asked for
	default:
		return nil, errNotAMeter
	}
	t := &Telegram{}
	sender := frame[2:10] // manufacturer, number, version, medium
	t.identify(sender)
	ci, rest, err := t.linkLayer(frame[10], frame[11:], sender, key)
	if err != nil {
		return t, err
	}
	if t.plain, err = t.transportLayer(ci, rest, sender, key); err != nil {
		return t, err
	}
	t.Records, _ = mbus.ParseRecords(t.plain)
	return t, nil
}

var errShort = errors.New("the telegram ends within its headers")

func (t *Telegram) identify(address []byte) {
	t.Header.ID = fmt.Sprintf("%02X%02X%02X%02X", address[5], address[4], address[3], address[2])
	t.Header.Manufacturer = mbus.ManufacturerName(binary.LittleEndian.Uint16(address))
	t.Header.Version, t.Header.Medium, t.Header.MediumName = address[6], address[7], mbus.MediumName(address[7])
}

// linkLayer reads the extended link layer, if there is one, and decrypts what
// it encrypts. It returns the code of the next layer and its bytes.
func (t *Telegram) linkLayer(ci byte, rest, sender []byte, key func(string) []byte) (byte, []byte, error) {
	// The communication control and the access number; whom it is for; the
	// session number.
	size := map[byte]int{0x8C: 2, 0x8D: 6, 0x8E: 10, 0x8F: 14}[ci]
	if size == 0 {
		return ci, rest, nil
	}
	if len(rest) < size+1 {
		return 0, nil, errShort
	}
	t.access, t.numbered = rest[1], true
	if ci == 0x8C || ci == 0x8E {
		return rest[size], rest[size+1:], nil
	}
	session, payload := rest[size-4:size], rest[size:]
	if mode := session[3] >> 5; mode > 1 {
		return 0, nil, fmt.Errorf("the encryption %d of the extended link layer is not read", mode)
	} else if mode == 1 {
		t.Security = LinkLayer
		k := key(t.Header.ID)
		if k == nil {
			return 0, nil, ErrNoKey
		}
		if payload = decryptCTR(k, sender, rest[0], session, payload); payload == nil {
			return 0, nil, ErrDecrypt
		}
	}
	if len(payload) < 3 {
		return 0, nil, errShort
	}
	return payload[2], payload[3:], nil // after the CRC
}

// decryptCTR decrypts what follows the extended link layer, nil if the key is
// wrong. The communication control is a part of the counter, as the meter sent
// it: a repeater changes two of its bits.
func decryptCTR(key, sender []byte, control byte, session, data []byte) []byte {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	plain := make([]byte, len(data))
	for _, repeated := range []byte{0, 0x02, 0x10, 0x12} {
		if control&repeated != repeated {
			continue
		}
		counter := append(append(bytes.Clone(sender), control&^repeated), session...)
		cipher.NewCTR(block, append(counter, 0, 0, 0)).XORKeyStream(plain, data)
		if len(plain) > 2 && binary.LittleEndian.Uint16(plain) == CRC(plain[2:]) {
			return plain
		}
	}
	return nil
}

// transportLayer reads the header of the transport layer, the short one, the
// long one (of another meter: the sender is its radio converter) or none, and
// decrypts what it encrypts. It returns the records.
func (t *Telegram) transportLayer(ci byte, rest, sender []byte, key func(string) []byte) ([]byte, error) {
	address, from := sender, t.Header.ID
	switch ci {
	case 0x78:
		return rest, nil
	case 0x7A:
	case 0x72:
		if len(rest) < 8 {
			return nil, errShort
		}
		address = append(append(bytes.Clone(rest[4:6]), rest[:4]...), rest[6:8]...)
		t.identify(address)
		rest = rest[8:]
	case 0x79:
		return nil, errors.New("a compact telegram: only the meter's full ones are read")
	default:
		return nil, fmt.Errorf("the format 0x%02X of the telegram is not read", ci)
	}
	if len(rest) < 4 {
		return nil, errShort
	}
	t.Header.Access, t.Header.Status = rest[0], rest[1]
	if !t.numbered {
		t.access, t.numbered = rest[0], true
	}
	control := binary.LittleEndian.Uint16(rest[2:])
	rest = rest[4:]
	mode, encrypted := int(control>>8&0x1F), 16*int(control>>4&0x0F)
	if mode != 0 {
		t.Security = mode
	}
	switch {
	case mode == 0, mode == 5 && encrypted == 0:
		return rest, nil
	case mode != 5:
		return nil, fmt.Errorf("the security mode %d of the telegram is not read, only 5 is", mode)
	case len(rest) < encrypted:
		return nil, errShort
	}
	k := key(t.Header.ID)
	if k == nil {
		k = key(from)
	}
	if k == nil {
		return nil, ErrNoKey
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, encrypted)
	cipher.NewCBCDecrypter(block, append(bytes.Clone(address), bytes.Repeat([]byte{t.Header.Access}, 8)...)).CryptBlocks(plain, rest[:encrypted])
	if plain[0] != 0x2F || plain[1] != 0x2F {
		return nil, ErrDecrypt
	}
	return append(plain, rest[encrypted:]...), nil
}

// Order takes the telegrams of a meter once and in their order: a repeater
// sends each of them again, and it can arrive after the next one.
type Order struct {
	at     time.Time
	access byte
	plain  []byte
}

// repeats is how long after a telegram its repetitions arrive. A meter that
// started again counts from anywhere: after this it is believed.
const repeats = 2 * time.Minute

// Next says whether a telegram is a new one.
func (o *Order) Next(t *Telegram, now time.Time) bool {
	if t.numbered && now.Sub(o.at) < repeats {
		step := int8(t.access - o.access)
		if step < 0 || (step == 0 && bytes.Equal(t.plain, o.plain)) {
			return false
		}
	}
	o.at, o.access, o.plain = now, t.access, t.plain
	return true
}

// CRC is the CRC of EN 13757-4.
func CRC(b []byte) uint16 {
	var crc uint16
	for _, x := range b {
		crc ^= uint16(x) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x3D65
			} else {
				crc <<= 1
			}
		}
	}
	return ^crc
}
