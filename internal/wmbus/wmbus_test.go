package wmbus

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestParseGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"device": "/dev/ttyUSB0"})
	if err != nil || c.Mode != "T1" || c.Stick != "im871a" || c.Baud != 57600 || c.Address() != "/dev/ttyUSB0" {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = ParseGatewayConfig(map[string]interface{}{"transport": "tcp", "host": "10.0.0.4", "port": float64(4001), "mode": "c1"})
	if err != nil || c.Mode != "C1" || c.Address() != "10.0.0.4:4001" {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []map[string]interface{}{{}, {"device": "/dev/../x"}, {"device": "/dev/x", "mode": "N1"},
		{"device": "/dev/x", "stick": "cul"}, {"transport": "tcp", "host": "h"}, {"device": "/dev/x", "stale_s": float64(1)}} {
		if _, err := ParseGatewayConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestPointRef(t *testing.T) {
	r, err := ParsePointRef(" 12345678 / 3 ")
	if err != nil || r.Meter != "12345678" || r.Record != 3 || r.Code() != "12345678/3" {
		t.Errorf("%+v %v", r, err)
	}
	for _, bad := range []string{"5/0", "1234567/0", "12345678", "12345678/x"} {
		if _, err := ParsePointRef(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// CRC-16/EN-13757's check value.
func TestCRC(t *testing.T) {
	if c := CRC([]byte("123456789")); c != 0xC2B7 {
		t.Errorf("%04X", c)
	}
}

func TestParseKey(t *testing.T) {
	k, err := ParseKey("00112233-44556677 8899AABB:CCDDEEFF")
	if err != nil || hex.EncodeToString(k) != "00112233445566778899aabbccddeeff" {
		t.Errorf("%x %v", k, err)
	}
	for _, bad := range []string{"", "0011", strings.Repeat("g", 32)} {
		if _, err := ParseKey(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The example of OMS Specification Volume 2 (security mode 5): the first
// block decrypts to the 2F 2F check and the meter's volume record.
func TestOMSModeFiveExample(t *testing.T) {
	tg, _ := hex.DecodeString("2E4493157856341233037A2A0020255923C95AAA26D1B2E7493B013EC4A6F6D3529B520EDFF0EA6DEFC955B29D6D69EBF3EC8A")
	key, _ := hex.DecodeString("0102030405060708090A0B0C0D0E0F11")
	iv := append(append([]byte{}, tg[2:10]...), bytes.Repeat([]byte{tg[11]}, 8)...)
	plain, err := DecryptCBC(key, iv, tg[15:31])
	if err != nil {
		t.Fatal(err)
	}
	if want := "2f2f0c1427048502046d32371f1502fd"; hex.EncodeToString(plain) != want {
		t.Errorf("%x, want %s", plain, want)
	}
	tel, err := Decode(tg, nil)
	if !errors.Is(err, ErrNoKey) || tel.ID != "12345678" || tel.Manufacturer != "ELS" || tel.Security != 5 || tel.Access != 0x2A {
		t.Errorf("%+v %v", tel, err)
	}
	tel, err = Decode(tg, bytes.Repeat([]byte{7}, 16))
	if !errors.Is(err, ErrDecrypt) {
		t.Errorf("a wrong key: %+v %v", tel, err)
	}
}

// A water meter's telegram: volume 1234.567 m³ and the flow.
var records = []byte{0x0C, 0x13, 0x67, 0x45, 0x23, 0x01, 0x0B, 0x3B, 0x50, 0x01, 0x00}

func linkLayer(ci byte, after []byte) []byte {
	b := []byte{0, 0x44, 0x2D, 0x2C, 0x78, 0x56, 0x34, 0x12, 0x1B, 0x07, ci}
	b = append(b, after...)
	b[0] = byte(len(b) - 1)
	return b
}

func encryptCBC(key, iv, plain []byte) []byte {
	block, _ := aes.NewCipher(key)
	out := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, plain)
	return out
}

func TestDecode(t *testing.T) {
	plain := linkLayer(0x7A, append([]byte{0x11, 0x00, 0x00, 0x00}, records...))
	tel, err := Decode(plain, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tel.ID != "12345678" || tel.Manufacturer != "KAM" || tel.MediumName != "water" || len(tel.Records) != 2 ||
		tel.Records[0].Value != 1234.567 || tel.Records[0].Unit != "m³" {
		t.Errorf("%+v", tel)
	}
	// Mode 5: two blocks, 2F 2F first and fillers at the end.
	key, _ := hex.DecodeString("000102030405060708090A0B0C0D0E0F")
	body := append([]byte{0x2F, 0x2F}, records...)
	for len(body)%16 != 0 {
		body = append(body, 0x2F)
	}
	access := byte(0x21)
	cfg := uint16(5)<<8 | uint16(len(body)/16)<<4
	head := []byte{access, 0x00, byte(cfg), byte(cfg >> 8)}
	f := linkLayer(0x7A, nil)
	iv := append(append([]byte{}, f[2:10]...), bytes.Repeat([]byte{access}, 8)...)
	enc := linkLayer(0x7A, append(head, encryptCBC(key, iv, body)...))
	tel, err = Decode(enc, key)
	if err != nil || tel.Security != 5 || len(tel.Records) != 2 || tel.Records[1].Quantity != "volume_flow" {
		t.Errorf("%+v %v", tel, err)
	}
	if _, err = Decode(enc, nil); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: %v", err)
	}
	// The extended link layer, encrypted with AES-CTR.
	cc, sn := byte(0x20), uint32(1)<<29|0x1234
	payload := append([]byte{0x78}, records...)
	ell := append([]byte{0, 0}, payload...)
	binary.LittleEndian.PutUint16(ell, CRC(payload))
	ivc := append(append([]byte{}, f[2:10]...), cc)
	ivc = binary.LittleEndian.AppendUint32(ivc, sn)
	ivc = append(ivc, 0, 0, 0)
	block, _ := aes.NewCipher(key)
	encELL := make([]byte, len(ell))
	cipher.NewCTR(block, ivc).XORKeyStream(encELL, ell)
	head2 := binary.LittleEndian.AppendUint32([]byte{cc, 0x00}, sn)
	tel, err = Decode(linkLayer(0x8D, append(head2, encELL...)), key)
	if err != nil || !tel.ELLEncrypted || tel.CI != 0x78 || len(tel.Records) != 2 {
		t.Errorf("ELL: %+v %v", tel, err)
	}
	if _, err := Decode(linkLayer(0x8D, append(head2, encELL...)), bytes.Repeat([]byte{1}, 16)); !errors.Is(err, ErrDecrypt) {
		t.Errorf("ELL, wrong key: %v", err)
	}
	if _, err := Decode(linkLayer(0x79, records), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("compact frame: %v", err)
	}
}

func TestIM871A(t *testing.T) {
	s, _ := NewStick("im871a")
	setup, err := s.Setup("C1")
	if err != nil || hex.EncodeToString(setup[0]) != "a5010306000207300100" {
		t.Errorf("% x %v", setup, err)
	}
	if _, err := s.Setup("N1"); err == nil {
		t.Error("N1 accepted")
	}
	link := linkLayer(0x7A, append([]byte{0x11, 0x00, 0x00, 0x00}, records...))
	msg := EncodeIM871A(link[1:], 125)
	ack := []byte{0xA5, 0x01, 0x04, 0x01, 0x00} // SET_CONFIG_RSP
	stream := append(append(append([]byte{0x00, 0x13}, ack...), msg...), msg[:5]...)
	frames, used := s.Decode(stream)
	if len(frames) != 1 || !bytes.Equal(frames[0].Data, link) || frames[0].RSSI == nil || *frames[0].RSSI != -60 {
		t.Fatalf("%+v", frames)
	}
	if used != len(stream)-5 {
		t.Errorf("used %d of %d", used, len(stream))
	}
}
