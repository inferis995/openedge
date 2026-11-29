package s7

import "testing"

// Writes the PLC would not keep, or that would write something else, are
// refused before a byte is sent.
func TestCheckWritable(t *testing.T) {
	bad := []struct {
		addr string
		typ  DataType
	}{
		{"I0.0", DataTypeBOOL},       // inputs
		{"IW2", DataTypeINT},         // inputs
		{"DB1.DBX0.9", DataTypeBOOL}, // no bit 9
		{"DB1.DBW0", DataTypeDINT},   // DINT on a word: panicked
		{"MW10", DataTypeREAL},       // REAL on a word: panicked
		{"DB1.DBB0", DataTypeINT},    // INT on a byte: panicked
		{"DB1.DBD0", DataTypeINT},    // INT on a dword: malformed
	}
	for _, c := range bad {
		area, _, _, bit, size, err := parseAddress(c.addr, c.typ)
		if err != nil {
			continue // refused already
		}
		if checkWritable(area, bit, size, c.typ) == nil {
			t.Errorf("%s as %s was accepted", c.addr, c.typ)
		}
	}
	good := []struct {
		addr string
		typ  DataType
	}{
		{"DB1.DBX0.7", DataTypeBOOL}, {"DB1.DBW2", DataTypeINT}, {"DB1.DBD4", DataTypeREAL},
		{"MD8", DataTypeDINT}, {"Q0.1", DataTypeBOOL}, {"M5.0", DataTypeBOOL},
	}
	for _, c := range good {
		area, _, _, bit, size, err := parseAddress(c.addr, c.typ)
		if err != nil {
			t.Fatalf("%s: %v", c.addr, err)
		}
		if err := checkWritable(area, bit, size, c.typ); err != nil {
			t.Errorf("%s as %s refused: %v", c.addr, c.typ, err)
		}
	}
}

// The encoder never panics on a buffer too small for the type.
func TestConvertValueToBufferTooSmall(t *testing.T) {
	if _, err := convertValueToBuffer(1.0, DataTypeDINT, 2); err == nil {
		t.Error("DINT into 2 bytes was accepted")
	}
	if _, err := convertValueToBuffer(1.0, DataTypeREAL, 1); err == nil {
		t.Error("REAL into 1 byte was accepted")
	}
	b, err := convertValueToBuffer(-2.0, DataTypeINT, 2)
	if err != nil || b[0] != 0xFF || b[1] != 0xFE {
		t.Errorf("INT -2 = %x, %v", b, err)
	}
}
