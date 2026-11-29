package opcua

import "testing"

// A number is a boolean write only for a Boolean node: 42 to an Int16 node
// used to be written as 1.
func TestBoolWriteOnlyForBooleanNodes(t *testing.T) {
	cases := []struct {
		value          interface{}
		opcua, tagType string
		isBool, b      bool
	}{
		{42.0, "Int16", "INT", false, false},
		{42.5, "Double", "REAL", false, false},
		{0.0, "Int32", "DINT", false, false},
		{true, "Int16", "INT", true, true}, // a real bool stays a bool
		{1.0, "Boolean", "BOOL", true, true},
		{0.0, "Boolean", "INT", true, false},
		{"true", "Boolean", "BOOL", true, true},
		{1.0, "Unknown", "BOOL", true, true}, // type unreadable: the tag decides
		{1.0, "Unknown", "INT", false, false},
	}
	for _, c := range cases {
		b, isBool := boolWrite(c.value, c.opcua, c.tagType)
		if isBool != c.isBool || b != c.b {
			t.Errorf("boolWrite(%v, %s, %s) = %v,%v want %v,%v", c.value, c.opcua, c.tagType, b, isBool, c.b, c.isBool)
		}
	}
}

func TestVariantByNodeTypeKeepsTheValue(t *testing.T) {
	ok := []struct {
		value interface{}
		typ   string
		want  interface{}
	}{
		{42.0, "Int16", int16(42)},
		{-1.0, "Int32", int32(-1)},
		{"42", "Int32", int32(42)},
		{65535.0, "UInt16", uint16(65535)},
		{42.5, "Double", 42.5},
		{"3.25", "Float", float32(3.25)},
		{1.0, "Boolean", true},
		{"false", "Boolean", false},
	}
	for _, c := range ok {
		v, err := convertToVariantByOpcUaType(c.value, c.typ)
		if err != nil {
			t.Errorf("%v as %s: %v", c.value, c.typ, err)
			continue
		}
		if v.Value() != c.want {
			t.Errorf("%v as %s = %v (%T), want %v (%T)", c.value, c.typ, v.Value(), v.Value(), c.want, c.want)
		}
	}
	for _, c := range []struct {
		value interface{}
		typ   string
	}{
		{40000.0, "Int16"}, // would wrap to -25536
		{-1.0, "UInt16"},   // would wrap to 65535
		{3.7, "Int32"},     // would be truncated to 3
		{1e40, "Float"},
		{"abc", "Boolean"},
	} {
		if _, err := convertToVariantByOpcUaType(c.value, c.typ); err == nil {
			t.Errorf("%v as %s was accepted", c.value, c.typ)
		}
	}
	if _, err := convertToVariant(40000.0, "INT"); err == nil {
		t.Error("40000 as INT (tag type fallback) was accepted")
	}
}
