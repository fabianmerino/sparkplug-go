package s7

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseS7Address(t *testing.T) {
	cases := []struct {
		address string
		want    s7Address
	}{
		{"I0.0", s7Address{Area: areaInputs, Start: 0, Bit: 0, Width: 1, IsBit: true}},
		{"I3.7", s7Address{Area: areaInputs, Start: 3, Bit: 7, Width: 1, IsBit: true}},
		{"E1.2", s7Address{Area: areaInputs, Start: 1, Bit: 2, Width: 1, IsBit: true}},
		{"Q1.2", s7Address{Area: areaOutputs, Start: 1, Bit: 2, Width: 1, IsBit: true}},
		{"A0.5", s7Address{Area: areaOutputs, Start: 0, Bit: 5, Width: 1, IsBit: true}},
		{"M10.7", s7Address{Area: areaMarkers, Start: 10, Bit: 7, Width: 1, IsBit: true}},
		{"IB0", s7Address{Area: areaInputs, Start: 0, Width: 1}},
		{"IW2", s7Address{Area: areaInputs, Start: 2, Width: 2}},
		{"ID4", s7Address{Area: areaInputs, Start: 4, Width: 4}},
		{"QB1", s7Address{Area: areaOutputs, Start: 1, Width: 1}},
		{"QW10", s7Address{Area: areaOutputs, Start: 10, Width: 2}},
		{"QD20", s7Address{Area: areaOutputs, Start: 20, Width: 4}},
		{"MB10", s7Address{Area: areaMarkers, Start: 10, Width: 1}},
		{"MW20", s7Address{Area: areaMarkers, Start: 20, Width: 2}},
		{"MD30", s7Address{Area: areaMarkers, Start: 30, Width: 4}},
		{"mw20", s7Address{Area: areaMarkers, Start: 20, Width: 2}}, // case-insensitive
	}

	for _, tc := range cases {
		t.Run(tc.address, func(t *testing.T) {
			got, err := parseS7Address(tc.address)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestParseS7Address_Invalid(t *testing.T) {
	invalid := []string{
		"",       // empty
		"I",      // too short
		"X0.0",   // unknown area
		"I0",     // bit address without bit number
		"I0.8",   // bit out of range
		"I0.-1",  // negative bit
		"IW2.3",  // size letter with bit number
		"MBx",    // non-numeric offset
		"M-1.0",  // negative offset
		"IB-5",   // negative byte offset
		"QW10.1", // word with bit
	}

	for _, address := range invalid {
		t.Run(address, func(t *testing.T) {
			_, err := parseS7Address(address)
			assert.Error(t, err, "expected error for %q", address)
		})
	}
}

func TestEncodeValue(t *testing.T) {
	c := &S7Client{}

	cases := []struct {
		name     string
		value    interface{}
		dataType string
		want     []byte
	}{
		{"bool true", true, "bool", []byte{1}},
		{"bool false", false, "bool", []byte{0}},
		{"byte", uint8(0xAB), "byte", []byte{0xAB}},
		{"int16", int16(-2), "int16", []byte{0xFF, 0xFE}},
		{"uint16", uint16(0x1234), "uint16", []byte{0x12, 0x34}},
		{"int32", int32(0x01020304), "int32", []byte{0x01, 0x02, 0x03, 0x04}},
		{"float32", float32(1.0), "float32", []byte{0x3F, 0x80, 0x00, 0x00}},
		{"float64 into int16", float64(300), "int16", []byte{0x01, 0x2C}},
		{"json number into float32", float64(1.0), "float32", []byte{0x3F, 0x80, 0x00, 0x00}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.encodeValue(tc.value, tc.dataType)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	_, err := c.encodeValue("hello", "string")
	assert.Error(t, err, "string writes are not supported")
}

// TestEncodeParseRoundTrip verifies encodeValue output decodes back with
// parseValue.
func TestEncodeParseRoundTrip(t *testing.T) {
	c := &S7Client{}

	cases := []struct {
		dataType string
		value    interface{}
	}{
		{"bool", true},
		{"int16", int16(-1234)},
		{"uint16", uint16(54321)},
		{"int32", int32(-7654321)},
		{"uint32", uint32(4000000000)},
		{"float32", float32(3.14159)},
	}

	for _, tc := range cases {
		t.Run(tc.dataType, func(t *testing.T) {
			encoded, err := c.encodeValue(tc.value, tc.dataType)
			require.NoError(t, err)

			decoded, err := c.parseValue(encoded, tc.dataType)
			require.NoError(t, err)
			assert.Equal(t, tc.value, decoded)
		})
	}
}
