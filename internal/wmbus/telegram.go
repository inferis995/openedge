package wmbus

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/mbus"
)

// Telegram is a decoded wireless M-Bus telegram.
type Telegram struct {
	ID           string        `json:"id"` // eight digits
	Manufacturer string        `json:"manufacturer"`
	Version      byte          `json:"version"`
	DeviceType   byte          `json:"device_type"`
	MediumName   string        `json:"medium_name"`
	C            byte          `json:"c"`
	CI           byte          `json:"ci"` // the transport layer's
	Access       byte          `json:"access"`
	Status       byte          `json:"status"`
	Security     int           `json:"security"` // TPL security mode (5: AES-CBC), 0 none
	ELLEncrypted bool          `json:"ell_encrypted"`
	Records      []mbus.Record `json:"records"`
}

// Errors a telegram can end with; the identity (ID, manufacturer…) is
// filled in even then.
var (
	// ErrNoKey: the telegram is encrypted and the meter has no key.
	ErrNoKey = errors.New("encrypted: the meter has no key")
	// ErrDecrypt: the key does not decrypt the telegram (a wrong key).
	ErrDecrypt = errors.New("the key does not decrypt the telegram (wrong key?)")
	// ErrUnsupported: a layer the driver does not decode.
	ErrUnsupported = errors.New("not supported")
)

// Decode reads a telegram (the L-field first, no CRCs). key is the meter's
// AES-128 key, nil when it has none. The identity is returned with any
// error after the link layer.
func Decode(frame []byte, key []byte) (*Telegram, error) {
	if len(frame) < 11 {
		return nil, fmt.Errorf("wmbus: a telegram of %d bytes", len(frame))
	}
	t := &Telegram{C: frame[1]}
	t.Manufacturer = mbus.ManufacturerName(binary.LittleEndian.Uint16(frame[2:4]))
	t.ID = bcdID(frame[4:8])
	t.Version, t.DeviceType = frame[8], frame[9]
	t.MediumName = mbus.MediumName(t.DeviceType)
	addr := frame[2:10] // M-field and A-field: the IV's start
	ci, rest, err := t.extendedLinkLayer(frame[10], frame[11:], addr, key)
	if err != nil {
		return t, err
	}
	t.CI = ci
	if rest, err = t.transportLayer(ci, rest, addr, key); err != nil {
		return t, err
	}
	recs, err := mbus.ParseRecords(rest)
	t.Records = recs
	if err != nil {
		return t, fmt.Errorf("wmbus: records: %w", err)
	}
	return t, nil
}

// extendedLinkLayer reads EN 13757-4's extended link layer when there is
// one: CC and ACC, and with 0x8D the session number of an AES-CTR
// encryption of what follows. It returns the next CI and what follows it.
func (t *Telegram) extendedLinkLayer(ci byte, rest, addr, key []byte) (byte, []byte, error) {
	switch ci {
	case 0x8C:
		if len(rest) < 3 {
			return 0, nil, fmt.Errorf("wmbus: extended link layer cut short")
		}
		return rest[2], rest[3:], nil
	case 0x8E, 0x8F:
		return 0, nil, fmt.Errorf("wmbus: extended link layer 0x%02X: %w", ci, ErrUnsupported)
	case 0x8D:
	default:
		return ci, rest, nil
	}
	if len(rest) < 9 {
		return 0, nil, fmt.Errorf("wmbus: extended link layer cut short")
	}
	cc, sn := rest[0], rest[2:6]
	mode := binary.LittleEndian.Uint32(sn) >> 29
	payload := rest[6:]
	switch {
	case mode == 0:
	case mode != 1:
		return 0, nil, fmt.Errorf("wmbus: ELL encryption %d: %w", mode, ErrUnsupported)
	case key == nil:
		t.ELLEncrypted = true
		return 0, nil, ErrNoKey
	default:
		iv := make([]byte, 0, 16)
		iv = append(iv, addr...)
		iv = append(iv, cc)
		iv = append(iv, sn...)
		iv = append(iv, 0, 0, 0) // frame number, block counter
		plain, err := ctr(key, iv, payload)
		if err != nil {
			return 0, nil, err
		}
		t.ELLEncrypted = true
		if len(plain) < 3 || binary.LittleEndian.Uint16(plain) != CRC(plain[2:]) {
			return 0, nil, ErrDecrypt
		}
		payload = plain
	}
	if len(payload) < 3 {
		return 0, nil, fmt.Errorf("wmbus: extended link layer cut short")
	}
	return payload[2], payload[3:], nil
}

// transportLayer reads EN 13757-7's transport layer — a short header, a
// long one (another address: a radio converter's meter), or none — and
// decrypts what security mode 5 encrypted. It returns the records' bytes.
func (t *Telegram) transportLayer(ci byte, rest, addr, key []byte) ([]byte, error) {
	var cfg uint16
	switch ci {
	case 0x7A:
		if len(rest) < 4 {
			return nil, fmt.Errorf("wmbus: short header cut short")
		}
		t.Access, t.Status, cfg = rest[0], rest[1], binary.LittleEndian.Uint16(rest[2:4])
		rest = rest[4:]
	case 0x72:
		if len(rest) < 12 {
			return nil, fmt.Errorf("wmbus: long header cut short")
		}
		h := rest[:12]
		t.ID = bcdID(h[0:4])
		t.Manufacturer = mbus.ManufacturerName(binary.LittleEndian.Uint16(h[4:6]))
		t.Version, t.DeviceType = h[6], h[7]
		t.MediumName = mbus.MediumName(t.DeviceType)
		addr = append(append([]byte{}, h[4:6]...), h[0:4]...)
		addr = append(addr, h[6], h[7])
		t.Access, t.Status, cfg = h[8], h[9], binary.LittleEndian.Uint16(h[10:12])
		rest = rest[12:]
	case 0x78:
	default:
		return nil, fmt.Errorf("wmbus: CI 0x%02X: %w", ci, ErrUnsupported)
	}
	t.Security = int(cfg >> 8 & 0x1F)
	switch t.Security {
	case 0:
		return rest, nil
	case 5:
		return t.decryptMode5(cfg, rest, addr, key)
	}
	return nil, fmt.Errorf("wmbus: security mode %d: %w (5 is)", t.Security, ErrUnsupported)
}

// decryptMode5 decrypts the configuration word's number of blocks with
// AES-128-CBC, IV = address and eight times the access number; the clear
// text starts with 2F 2F.
func (t *Telegram) decryptMode5(cfg uint16, rest, addr, key []byte) ([]byte, error) {
	blocks := int(cfg >> 4 & 0x0F)
	if blocks == 0 {
		return rest, nil
	}
	if key == nil {
		return nil, ErrNoKey
	}
	n := blocks * 16
	if len(rest) < n {
		return nil, fmt.Errorf("wmbus: %d encrypted blocks in %d bytes", blocks, len(rest))
	}
	iv := make([]byte, 0, 16)
	iv = append(iv, addr...)
	for i := 0; i < 8; i++ {
		iv = append(iv, t.Access)
	}
	plain, err := DecryptCBC(key, iv, rest[:n])
	if err != nil {
		return nil, err
	}
	if plain[0] != 0x2F || plain[1] != 0x2F {
		return nil, ErrDecrypt
	}
	return append(plain, rest[n:]...), nil
}

// MeterID is the id of a telegram's link layer (the meter, or the radio
// converter that sent a long header's meter).
func MeterID(frame []byte) string {
	if len(frame) < 8 {
		return ""
	}
	return bcdID(frame[4:8])
}

// bcdID is the eight digits of a BCD address (least significant byte
// first).
func bcdID(b []byte) string {
	return strings.ToUpper(fmt.Sprintf("%02x%02x%02x%02x", b[3], b[2], b[1], b[0]))
}

// DecryptCBC decrypts AES-128-CBC (security mode 5).
func DecryptCBC(key, iv, data []byte) ([]byte, error) {
	if len(key) != 16 {
		return nil, fmt.Errorf("wmbus: an AES-128 key is 16 bytes, not %d", len(key))
	}
	if len(data)%16 != 0 {
		return nil, fmt.Errorf("wmbus: %d encrypted bytes, not whole blocks", len(data))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	return out, nil
}

func ctr(key, iv, data []byte) ([]byte, error) {
	if len(key) != 16 {
		return nil, fmt.Errorf("wmbus: an AES-128 key is 16 bytes, not %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCTR(block, iv).XORKeyStream(out, data)
	return out, nil
}

// CRC is the CRC of EN 13757-4 (polynomial 0x3D65, complemented).
func CRC(b []byte) uint16 {
	var crc uint16
	for _, x := range b {
		crc ^= uint16(x) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x3D65
			} else {
				crc <<= 1
			}
		}
	}
	return ^crc
}

// ParseKey reads a meter's key: 32 hex digits (spaces, colons and dashes
// allowed between them).
func ParseKey(s string) ([]byte, error) {
	clean := strings.Map(func(r rune) rune {
		if r == ' ' || r == ':' || r == '-' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if len(clean) != 32 {
		return nil, fmt.Errorf("an AES-128 key is 32 hex digits")
	}
	out, err := hex.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("an AES-128 key is 32 hex digits")
	}
	return out, nil
}
